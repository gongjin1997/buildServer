package server

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"mime/multipart"
	"slices"
	"strings"

	"golang.org/x/sync/errgroup"
	buildengine "swr.local/swr-builder/internal/build"
	"swr.local/swr-builder/internal/store"
)

// erpDestination 返回 ERP 构建的目标仓库：推送连接域名 / 推送组织 / 应用在该环境级别的仓库路径。
func erpDestination(app, env, push store.Row) string {
	return registryHost(store.String(push["server"])) + "/" + store.String(push["organization"]) + "/" + appRepositoryFor(store.Object(app["data"]), store.String(env["tier"]))
}

func (s *Server) erpHistory(ctx context.Context, app store.Row, scope erpBuildScope) ([]store.Row, error) {
	return s.DB.Query(ctx, `SELECT id,new_tag,digest,root_base_digest FROM jobs WHERE build_profile='erp' AND status='success'
		AND app_id=$1 AND environment_id=$2 AND registry_id IS NOT DISTINCT FROM $3
		AND destination_repo=$4 AND platform=$5 ORDER BY id DESC`,
		app["id"], scope.environment["id"], nullable(scope.push["id"]), erpDestination(app, scope.environment, scope.push), store.Object(app["data"])["platform"])
}

func verifiedERPImage(ctx context.Context, registry *buildengine.Registry, repo, ref, platform string) (store.Row, error) {
	info, err := registry.Info(ctx, repo, ref, platform)
	if err != nil {
		return nil, err
	}
	digest := store.String(info["digest"])
	if !imageSHA256.MatchString(digest) || (imageSHA256.MatchString(ref) && ref != digest) {
		return nil, fmt.Errorf("镜像摘要与仓库清单不匹配")
	}
	if !buildengine.PlatformMatches(platform, store.String(info["os"]), store.String(info["architecture"]), store.String(info["variant"])) {
		return nil, fmt.Errorf("镜像架构与应用目标 %s 不一致", platform)
	}
	return info, nil
}

// verifyERPBase checks, just before docker build, that the base version named in FROM still resolves to the digest
// recorded by the preview: the environment base image for full builds, the baseline build for incremental ones.
func (s *Server) verifyERPBase(ctx context.Context, job store.Row, pulling liveSettings) error {
	_, repo, ref, err := buildengine.ERPImageReference(store.String(job["base_image"]))
	if err != nil {
		return err
	}
	if imageSHA256.MatchString(ref) {
		return nil
	}
	want := store.String(job["root_base_digest"])
	if store.String(job["mode"]) == "incremental" {
		base, err := s.DB.One(ctx, "SELECT digest FROM jobs WHERE id=$1", job["base_job_id"])
		if err != nil {
			return fmt.Errorf("增量基线的构建记录不可用，请重新预览构建")
		}
		want = store.String(base["digest"])
	}
	if !imageSHA256.MatchString(want) {
		return fmt.Errorf("基础镜像缺少摘要记录，请重新预览构建")
	}
	got, err := s.registryClient(pulling).ManifestDigest(buildengine.WithRegistryLog(ctx, "credential_purpose", "base_verify"), repo, ref)
	if err != nil {
		return fmt.Errorf("无法核对基础镜像版本 %s：%v", ref, err)
	}
	if got != want {
		return fmt.Errorf("基础镜像版本 %s 已指向其他镜像，与预览时的摘要 %s 不一致，请重新预览构建", ref, want)
	}
	return nil
}

func (s *Server) reservedBuildTags(ctx context.Context, destination string) ([]string, error) {
	active, err := s.DB.Query(ctx, `SELECT new_tag FROM jobs WHERE status IN ('uploading','queued','running','unknown')
		AND (destination_repo=$1 OR (destination_repo IS NULL AND image LIKE $2 ESCAPE '!'))`, destination, strings.NewReplacer("!", "!!", "%", "!%", "_", "!_").Replace(destination)+":%")
	if err != nil {
		return nil, err
	}
	reserved := make([]string, 0, len(active))
	for _, j := range active {
		reserved = append(reserved, store.String(j["new_tag"]))
	}
	return reserved, nil
}

type erpRootImage struct {
	connection store.Row
	digest     string
	// reference is what FROM names: the configured version, or the digest when the environment pins one.
	reference string
}

func (s *Server) readERPRoot(ctx context.Context, scope erpBuildScope, platform string) (erpRootImage, error) {
	if scope.rootErr != nil {
		return erpRootImage{}, scope.rootErr
	}
	rootImage := store.String(scope.environment["erp_base_image"])
	host, repo, ref, err := buildengine.ERPImageReference(rootImage)
	if err != nil {
		return erpRootImage{}, invalid(err.Error())
	}
	root := scope.root
	ctx = root.context(ctx, "root_image")
	info, err := verifiedERPImage(ctx, s.registryClient(root.settings), repo, ref, platform)
	if err != nil {
		return erpRootImage{}, buildReadError(root.source("环境基础镜像"), err, fail(502, "ERP_BASE_IMAGE_UNAVAILABLE", "无法读取环境基础镜像："+err.Error()))
	}
	rootDigest := store.String(info["digest"])
	reference := host + "/" + repo + ":" + ref
	if imageSHA256.MatchString(ref) {
		reference = host + "/" + repo + "@" + ref
	}
	return erpRootImage{root.reference, rootDigest, reference}, nil
}

func erpCandidateTags(history []store.Row, rootDigest string, tags []string) []store.Row {
	candidates := []store.Row{}
	if len(history) == 0 || history[0]["root_base_digest"] != rootDigest {
		return candidates
	}
	available := map[string]store.Row{}
	for _, item := range history {
		if item["root_base_digest"] == rootDigest && imageSHA256.MatchString(store.String(item["digest"])) {
			if tag := store.String(item["new_tag"]); available[tag] == nil {
				available[tag] = item
			}
		}
	}
	for _, tag := range tags {
		if item := available[tag]; item != nil {
			candidates = append(candidates, store.Row{"tag": tag, "id": item["id"]})
		}
	}
	return candidates
}

func (s *Server) erpBuildPlan(q *Request, app, selection store.Row, scope erpBuildScope) (store.Row, error) {
	ctx := q.Context()
	env, push := scope.environment, scope.push
	data := appDataForTier(store.Object(app["data"]), store.String(env["tier"]))
	data["organization"] = push["organization"]
	if err := s.validateERPBuildInput(data, selection); err != nil {
		return nil, err
	}
	if scope.rootErr != nil {
		return nil, scope.rootErr
	}
	platform := store.String(data["platform"])
	destination := erpDestination(app, env, push)
	reader := scope.target
	ctx, cancel := context.WithTimeout(ctx, scope.timeout())
	defer cancel()
	reserved, err := s.reservedBuildTags(ctx, destination)
	if err != nil {
		return nil, err
	}
	// 并行读取目标仓库标签和环境基础镜像清单，减少串行网络往返延迟。
	var versions buildengine.VersionSnapshot
	var base erpRootImage
	var versionErr, rootErr error
	group, readCtx := errgroup.WithContext(ctx)
	group.Go(func() error {
		versions, versionErr = buildengine.ReadVersionSnapshot(reader.context(readCtx, "target_versions"), s.registryClient(reader.settings), data, store.String(push["organization"]), strings.TrimSpace(store.String(selection["mode"])), strings.TrimSpace(store.String(selection["tag"])), reserved)
		if versionErr != nil {
			return versionErr
		}
		return nil
	})
	group.Go(func() error {
		base, rootErr = s.readERPRoot(readCtx, scope, platform)
		if rootErr != nil {
			return rootErr
		}
		return nil
	})
	_ = group.Wait()
	if versionErr != nil {
		if errors.Is(versionErr, buildengine.ErrImageTagTaken) {
			return nil, conflict(versionErr.Error())
		}
		return nil, buildReadError(reader.source("推送仓库"), versionErr, invalid(versionErr.Error()))
	}
	plan := versions.Plan
	requestedBase := strings.TrimSpace(store.String(selection["base_tag"]))
	if requestedBase != "" && !slices.Contains(versions.Tags, requestedBase) {
		return nil, invalid("基础版本在仓库中不存在")
	}
	if plan["image_repo"] != destination {
		return nil, conflict("推送仓库域名已变化，请重新选择")
	}
	if rootErr != nil {
		return nil, rootErr
	}
	root, rootDigest := base.connection, base.digest
	plan["environment_tier"] = env["tier"]
	plan["build_profile"], plan["environment_id"], plan["environment_name"], plan["environment_version"] = buildengine.ERPProfile, env["id"], env["name"], env["version"]
	plan["registry_id"], plan["registry_version"], plan["registry_name"], plan["organization"] = push["id"], push["version"], push["name"], push["organization"]
	plan["root_registry_id"], plan["root_registry_version"] = root["id"], root["version"]
	plan["root_connection"] = scope.root.public()
	plan["root_base_image"], plan["root_base_digest"] = env["erp_base_image"], rootDigest
	plan["base_registry_id"], plan["base_registry_version"], plan["base_registry_name"] = root["id"], root["version"], root["name"]
	plan["base_image"], plan["base_tag"], plan["mode"] = base.reference, "", "full"
	plan["target_path"] = buildengine.ERPArtifactPath

	history, err := s.erpHistory(ctx, app, scope)
	if err != nil {
		return nil, err
	}
	ordered, err := buildengine.OrderedTags(data, versions.Tags)
	if err != nil {
		return nil, invalid(err.Error())
	}
	plan["base_candidates"] = erpCandidateTags(history, rootDigest, ordered)
	notes := []string{}
	if plan["requested_mode"] == "incremental" {
		note, err := s.applyERPBaseline(ctx, scope.target, data, plan, history, versions, requestedBase, rootDigest)
		if err != nil {
			return nil, err
		}
		if note != "" {
			notes = append(notes, note)
		}
	}
	plan["notes"] = notes

	if artifact := store.Object(selection["artifact"]); len(artifact) > 0 {
		name, size := store.String(artifact["name"]), store.Int(artifact["size"])
		dockerfile, err := buildengine.ERPDockerfile(store.String(plan["base_image"]), name)
		if err != nil {
			return nil, invalid(err.Error())
		}
		plan["artifact"] = store.Row{"name": name, "size": size}
		plan["dockerfile"] = dockerfile
		plan["preview_token"] = store.Digest([]any{
			appBuildConfigVersion(app), env["id"], env["version"], destination, push["id"], push["version"], root["id"], root["version"],
			env["erp_base_image"], rootDigest, plan["requested_mode"], requestedBase, plan["mode"], plan["base_job_id"], plan["base_image"],
			plan["image"], plan["base_registry_id"], plan["base_registry_version"], size, dockerfile,
		})
	}
	return plan, nil
}

func (s *Server) validateERPBuildInput(data, selection store.Row) error {
	mode := strings.TrimSpace(store.String(selection["mode"]))
	if mode == "" {
		mode = store.String(data["default_mode"])
	}
	if mode != "" && mode != "full" && mode != "incremental" {
		return invalid("构建方式只能为 full 或 incremental")
	}
	for _, key := range []string{"tag", "base_tag"} {
		if tag := strings.TrimSpace(store.String(selection[key])); tag != "" && !buildengine.ValidTag(tag) {
			return invalid("版本号格式无效")
		}
	}
	if artifact := store.Object(selection["artifact"]); len(artifact) > 0 {
		if !buildengine.ValidERPArtifactName(store.String(artifact["name"])) || store.Int(artifact["size"]) <= 0 || store.Int(artifact["size"]) > s.current().Build.MaxUploadMB<<20 {
			return invalid("请选择一个有效且未超过大小限制的 JAR 文件")
		}
	}
	return nil
}

func (s *Server) applyERPBaseline(ctx context.Context, connection buildReadConnection, data, plan store.Row, history []store.Row, versions buildengine.VersionSnapshot, requestedTag, rootDigest string) (string, error) {
	const absent = "此应用在当前环境、推送目标和架构下没有可用的成功基线，采用全量构建"
	const changed = "环境基础镜像摘要已变化，采用全量构建"
	if len(history) == 0 {
		if requestedTag != "" {
			return "", invalid("所选基线没有当前环境、目标仓库和架构的兼容成功记录")
		}
		return absent, nil
	}
	if history[0]["root_base_digest"] != rootDigest {
		if requestedTag != "" {
			return "", invalid("环境基础镜像摘要已变化，所选基线不再兼容当前基础镜像")
		}
		return changed, nil
	}
	ctx = connection.context(ctx, "incremental_base")
	reader := s.registryClient(connection.settings)
	compatible := map[string]store.Row{}
	for _, candidate := range history {
		tag := store.String(candidate["new_tag"])
		if candidate["root_base_digest"] == rootDigest && compatible[tag] == nil && slices.Contains(versions.Tags, tag) {
			compatible[tag] = candidate
		}
	}
	choices := versions.Candidates
	if requestedTag != "" {
		if compatible[requestedTag] == nil {
			return "", invalid("所选基线没有当前环境、目标仓库和架构的兼容成功记录")
		}
		choices = []string{requestedTag}
	}
	reason := absent
	for _, tag := range choices {
		candidate := compatible[tag]
		if candidate == nil {
			if tag == store.String(plan["latest"]) {
				reason = "最近仓库版本没有兼容的成功记录，采用全量构建"
			}
			continue
		}
		if err := ctx.Err(); err != nil {
			return "", buildReadError("增量基线", err, err)
		}
		digest := store.String(candidate["digest"])
		if !imageSHA256.MatchString(digest) {
			if requestedTag != "" {
				return "", conflict("所选基线缺少有效的镜像摘要，请重新选择")
			}
			reason = "成功基线缺少可用的镜像摘要，采用全量构建"
			continue
		}
		var info store.Row
		var err error
		if cached := versions.InfoByTag[tag]; cached != nil {
			cachedDigest := store.String(cached["digest"])
			if imageSHA256.MatchString(cachedDigest) && buildengine.PlatformMatches(store.String(data["platform"]), store.String(cached["os"]), store.String(cached["architecture"]), store.String(cached["variant"])) {
				info = cached
			}
		}
		if info == nil {
			info, err = verifiedERPImage(ctx, reader, store.String(plan["repo_path"]), tag, store.String(data["platform"]))
		}
		if err != nil {
			var upstream *buildengine.RegistryError
			if errors.As(err, &upstream) {
				return "", buildReadError(connection.source("增量基线"), err, err)
			}
			if requestedTag != "" {
				return "", conflict("所选基线镜像已不可用，请重新选择")
			}
			reason = "成功基线镜像在仓库中已不可用，采用全量构建"
			continue
		}
		if info["digest"] != digest {
			if requestedTag != "" {
				return "", conflict("所选基线标签的摘要已变化，请重新选择")
			}
			reason = "基线标签已指向其他镜像，采用全量构建"
			continue
		}
		if max := store.Int(data["max_layers"]); max > 0 && store.Int(info["layers"]) >= max {
			return fmt.Sprintf("成功基线已达到 %d 层上限，采用全量构建", max), nil
		}
		plan["mode"], plan["base_tag"], plan["base_job_id"] = "incremental", candidate["new_tag"], candidate["id"]
		plan["base_image"] = store.String(plan["image_repo"]) + ":" + tag
		plan["base_registry_id"], plan["base_registry_version"], plan["base_registry_name"] = connection.reference["id"], connection.reference["version"], connection.reference["name"]
		if reason != absent {
			return "最近的基线镜像已不可用，采用较早的兼容成功镜像", nil
		}
		return "", nil
	}
	return reason, nil
}

func erpUploadArtifact(files []*multipart.FileHeader) (store.Row, error) {
	if len(files) != 1 || !buildengine.ValidERPArtifactName(files[0].Filename) {
		return nil, invalid("ERP 构建需要直接上传一个 JAR 文件")
	}
	f := files[0]
	in, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer in.Close()
	digest, err := buildengine.CheckERPArtifact(in, f.Size)
	if err != nil {
		return nil, invalid(err.Error())
	}
	return store.Row{"name": f.Filename, "size": f.Size, "digest": digest}, nil
}

func (s *Server) verifyERPEnqueue(q *Request, tx *sql.Tx, app, selection, plan store.Row) error {
	ctx := q.Context()
	env, err := store.One(ctx, tx, "SELECT * FROM environments WHERE id=$1 AND deleted_at IS NULL FOR UPDATE", plan["environment_id"])
	if err != nil {
		return err
	}
	if !q.User.InTier("project", store.Int(app["project_id"]), "build.run", env["tier"]) {
		return forbidden()
	}
	if env["version"] != plan["environment_version"] || env["erp_base_image"] != plan["root_base_image"] {
		return buildPlanChanged()
	}
	if _, err := store.Query(ctx, tx, "SELECT id FROM resources WHERE id IN ($1,$2) ORDER BY id FOR UPDATE", plan["registry_id"], plan["root_registry_id"]); err != nil {
		return err
	}
	options, err := s.erpPushOptions(ctx, tx, app, env)
	if err != nil {
		return err
	}
	target, err := selectERPPushTarget(options, selection)
	if err != nil || target["id"] != plan["registry_id"] || target["version"] != plan["registry_version"] || erpDestination(app, env, target) != plan["image_repo"] {
		return buildPlanChanged()
	}
	root, err := s.erpBuildRootConnection(ctx, tx, env, target)
	if err != nil || root["id"] != plan["root_registry_id"] || root["version"] != plan["root_registry_version"] {
		return buildPlanChanged()
	}
	return nil
}

func buildPlanChanged() error {
	return fail(409, "BUILD_PLAN_CHANGED", "构建输入或仓库配置已变更，请重新预览")
}
