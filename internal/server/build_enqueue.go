package server

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	buildengine "swr.local/swr-builder/internal/build"
	"swr.local/swr-builder/internal/store"
)

func findBuildRequest(ctx context.Context, db store.Queryer, actor any, key, hash string) (int64, error) {
	if key == "" {
		return 0, nil
	}
	rows, err := store.Query(ctx, db, "SELECT id,request_hash FROM jobs WHERE created_by=$1 AND request_key=$2", actor, key)
	if err != nil || len(rows) == 0 {
		return 0, err
	}
	if rows[0]["request_hash"] != hash {
		return 0, conflict("构建请求标识已使用")
	}
	return store.Int(rows[0]["id"]), nil
}

func (s *Server) enqueueBuild(q *Request) (any, error) {
	ctx := q.Context()
	uploadLimit := s.current().Build.MaxUploadMB << 20
	// Authorize against the application named in the query before accepting up to the upload limit.
	if raw := q.R.URL.Query().Get("app_id"); raw != "" {
		target, err := s.get(ctx, "apps", store.Int(raw))
		if err != nil {
			return nil, err
		}
		if !q.User.In("project", store.Int(target["project_id"]), "build.run") {
			return nil, forbidden()
		}
	}
	// 配额限制制品字节；multipart 边界和预览参数不计入制品大小。
	q.R.Body = http.MaxBytesReader(q.W, q.R.Body, uploadLimit+(1<<20))
	if err := q.R.ParseMultipartForm(16 << 20); err != nil {
		return nil, invalid("上传格式无效或超过大小限制")
	}
	defer q.R.MultipartForm.RemoveAll()
	form := q.R.MultipartForm.Value
	aid := store.Int(q.R.FormValue("app_id"))
	if raw := q.R.URL.Query().Get("app_id"); raw != "" && store.Int(raw) != aid {
		return nil, invalid("上传的应用与请求地址不一致")
	}
	app, err := s.get(ctx, "apps", aid)
	if err != nil {
		return nil, err
	}
	if !q.User.In("project", store.Int(app["project_id"]), "build.run") {
		return nil, forbidden()
	}
	selection := store.Row{}
	for _, key := range []string{"mode", "tag", "base_tag", "registry_id", "registry_version", "organization", "environment_id"} {
		if values := form[key]; len(values) > 0 {
			selection[key] = values[0]
		}
	}
	files := q.R.MultipartForm.File["files"]
	if len(files) == 0 {
		return nil, invalid("请选择至少一个构建文件")
	}
	var uploaded int64
	for _, file := range files {
		if file.Size < 0 || file.Size > uploadLimit-uploaded {
			return nil, invalid("构建制品总大小超过限制")
		}
		uploaded += file.Size
	}
	if len([]rune(q.R.FormValue("remark"))) > 1000 {
		return nil, invalid("备注不能超过 1000 个字符")
	}
	erp := app["build_profile"] == buildengine.ERPProfile
	var plan, artifact store.Row
	var baselines erpBuildScope
	requestKey := q.R.Header.Get("Idempotency-Key")
	if requestKey == "" {
		requestKey = q.R.FormValue("request_key")
	}
	if requestKey != "" && (len(requestKey) < 8 || len(requestKey) > 128) {
		return nil, invalid("构建请求标识无效")
	}
	var requestHash string
	if erp {
		if len(q.R.MultipartForm.File) != 1 {
			return nil, invalid("ERP 构建需要直接上传一个 JAR 文件")
		}
		artifact, err = erpUploadArtifact(files)
		if err != nil {
			return nil, err
		}
		selection["artifact"] = artifact
		token := q.R.FormValue("preview_token")
		requestHash = store.Digest([]any{aid, selection, token, q.R.FormValue("remark")})
		if id, err := findBuildRequest(ctx, s.DB.SQL, q.User.ID(), requestKey, requestHash); id > 0 || err != nil {
			return store.Row{"id": id}, err
		}
		if token == "" {
			return nil, buildPlanChanged()
		}
		baselines, err = s.erpBuildScope(q, app, selection)
		if err != nil {
			return nil, err
		}
		plan, err = s.erpBuildPlan(q, app, selection, baselines)
		if err != nil {
			if id, retryErr := findBuildRequest(ctx, s.DB.SQL, q.User.ID(), requestKey, requestHash); id > 0 || retryErr != nil {
				return store.Row{"id": id}, retryErr
			}
			return nil, err
		}
		if token != plan["preview_token"] {
			return nil, buildPlanChanged()
		}
	} else {
		// Legacy uploads are idempotent too: the same key with the same files returns the first job instead of
		// planning a second version (BLD-07).
		uploads := []any{}
		for _, file := range files {
			uploads = append(uploads, []any{file.Filename, file.Size})
		}
		requestHash = store.Digest([]any{aid, selection, uploads, q.R.FormValue("remark"), q.R.FormValue("extract_zip")})
		if id, err := findBuildRequest(ctx, s.DB.SQL, q.User.ID(), requestKey, requestHash); id > 0 || err != nil {
			return store.Row{"id": id}, err
		}
		plan, err = s.buildPlan(q, app, selection)
		if err != nil {
			return nil, err
		}
	}

	var id int64
	alreadyExists := false
	err = s.DB.Tx(ctx, func(tx *sql.Tx) error {
		if _, err := store.One(ctx, tx, "SELECT id FROM projects WHERE id=$1 AND deleted_at IS NULL FOR UPDATE", app["project_id"]); err != nil {
			return err
		}
		locked, err := store.One(ctx, tx, "SELECT * FROM apps WHERE id=$1 AND deleted_at IS NULL FOR UPDATE", aid)
		if err != nil {
			return err
		}
		if appBuildConfigVersion(locked) != appBuildConfigVersion(app) {
			return buildPlanChanged()
		}
		if erp {
			if err := s.verifyERPEnqueue(q, tx, app, selection, plan); err != nil {
				return err
			}
		} else if err := lockBuildRegistry(ctx, tx, plan); err != nil {
			return err
		}
		grant, err := store.One(ctx, tx, "SELECT base_prefixes_json FROM project_registry_orgs WHERE project_id=$1 AND registry_id=$2 AND namespace=$3 FOR UPDATE", app["project_id"], plan["registry_id"], plan["organization"])
		repository := store.String(store.Object(app["data"])["repository"])
		if _, planned, ok := strings.Cut(store.String(plan["repo_path"]), "/"); ok && planned != "" {
			repository = planned // ERP 按环境级别仓库路径校验授权前缀
		}
		if err != nil || !repositoryAllowed(repository, grant["base_prefixes_json"]) {
			return forbiddenOrg(store.String(plan["organization"]))
		}
		if _, err := tx.ExecContext(ctx, "LOCK TABLE jobs IN EXCLUSIVE MODE"); err != nil {
			return err
		}
		existing, err := findBuildRequest(ctx, tx, q.User.ID(), requestKey, requestHash)
		if err != nil {
			return err
		}
		if existing > 0 {
			id, alreadyExists = existing, true
			return nil
		}
		taken, err := store.Query(ctx, tx, "SELECT id FROM jobs WHERE image=$1 AND status IN ('uploading','queued','running','unknown') LIMIT 1", plan["image"])
		if err != nil {
			return err
		}
		if len(taken) != 0 {
			return buildPlanChanged()
		}
		snapshot := store.Clone(store.Object(app["data"]))
		if !erp {
			if rawExtract := strings.TrimSpace(q.R.FormValue("extract_zip")); rawExtract != "" {
				snapshot["extract_zip"] = strings.EqualFold(rawExtract, "true") || rawExtract == "1"
			}
		}
		delete(snapshot, "expected_arch")
		if plan["environment_tier"] == "prod" || q.User.ProductionRegistries[store.Int(plan["registry_id"])] {
			snapshot["production_target"] = true
		}
		if arch := store.String(plan["expected_arch"]); arch != "" {
			snapshot["expected_arch"] = arch
		}
		// 本版本起构建产物都带 swr-builder.job-marker，核对时据此要求标记必须存在。
		snapshot["build_marker"] = true
		fields := store.Row{
			"project_id": app["project_id"], "app_id": aid, "app_name": app["name"],
			"repository": plan["repo_path"], "destination_repo": plan["image_repo"], "platform": plan["platform"],
			"mode": plan["mode"], "requested_mode": plan["requested_mode"], "requested_tag": selection["tag"], "requested_base_tag": selection["base_tag"],
			"base_image": plan["base_image"], "base_tag": plan["base_tag"], "prev_tag": plan["latest"], "new_tag": plan["new_tag"], "image": plan["image"],
			"registry_id": nullable(plan["registry_id"]), "registry_version": plan["registry_version"], "target_registry_name": plan["registry_name"],
			"status": "uploading", "step": "upload", "lease_owner": s.WorkerID, "fencing_token": 1, "operator": q.User.User["username"], "created_by": q.User.ID(), "created_at": now(),
			"app_snapshot": store.JSON(snapshot), "notes": store.JSON(plan["notes"]), "remark": q.R.FormValue("remark"),
		}
		if erp {
			for _, name := range []string{"build_profile", "environment_id", "environment_name", "environment_version", "root_base_image", "root_base_digest", "base_job_id", "base_registry_version", "base_registry_name", "dockerfile"} {
				fields[name] = plan[name]
			}
			fields["base_registry_id"] = nullable(plan["base_registry_id"])
		}
		if requestKey != "" {
			fields["request_key"], fields["request_hash"] = requestKey, requestHash
		}
		id, err = store.Insert(ctx, tx, "jobs", fields)
		if err == nil {
			_, err = tx.ExecContext(ctx, "UPDATE jobs SET lease_until="+buildLeaseDurationSQL+" WHERE id=$1", id)
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	if alreadyExists {
		return store.Row{"id": id}, nil
	}
	jobDir := filepath.Join(s.Config.DataDir, "jobs", fmt.Sprint(id))
	dir := filepath.Join(jobDir, "files")
	lease := buildLease{s, id, 1}
	ctx, cancel := context.WithCancel(ctx)
	s.mu.Lock()
	s.cancelBuild[id] = cancel
	s.mu.Unlock()
	defer func() {
		cancel()
		s.mu.Lock()
		delete(s.cancelBuild, id)
		s.mu.Unlock()
	}()
	stop := lease.watch(ctx, cancel)
	defer stop()
	success := false
	defer func() {
		if !success {
			_ = os.RemoveAll(dir)
			lease.failed("制品上传未完成")
		}
	}()
	names, err := persistBuildUploads(ctx, dir, files, artifact)
	if errors.Is(err, context.Canceled) {
		return nil, conflict("构建上传已取消")
	}
	if err != nil {
		return nil, err
	}
	if err = lease.update(ctx, "files=$4,status='queued',step='queued',lease_owner=NULL,lease_until=NULL", " AND status='uploading' AND cancel_requested=FALSE", store.JSON(names)); err != nil {
		return nil, conflict("构建上传已取消或执行权已变化")
	}
	success = true
	slog.Info("构建任务已入队", "job_id", id, "app_id", aid, "request_id", q.W.Header().Get("X-Request-ID"))
	q.AuditContext("build.create", id, store.Row{"object_name": plan["image"], "scope_type": "project", "scope_id": app["project_id"], "project_id": app["project_id"], "environment_id": plan["environment_id"], "build_id": id})
	return store.Row{"id": id}, nil
}

func lockBuildRegistry(ctx context.Context, tx *sql.Tx, plan store.Row) error {
	if store.Int(plan["registry_id"]) <= 0 {
		return nil
	}
	r, err := store.One(ctx, tx, "SELECT p.enabled,p.status,v.number FROM resources r JOIN registry_connections p ON p.resource_id=r.id JOIN resource_versions v ON v.id=r.current_version_id WHERE r.id=$1 AND r.deleted_at IS NULL FOR UPDATE OF r", plan["registry_id"])
	if err != nil || !store.Bool(r["enabled"]) || r["status"] == "draft" || store.Int(r["number"]) != store.Int(plan["registry_version"]) {
		return conflict("推送仓库已变化，请重新预览")
	}
	return nil
}

func persistBuildUploads(ctx context.Context, dir string, files []*multipart.FileHeader, artifact store.Row) ([]any, error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	names := []any{}
	seen := map[string]bool{}
	for _, f := range files {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		name := f.Filename
		if name == "" || len(name) > 255 || name == "." || name == ".." || filepath.Base(name) != name || strings.ContainsAny(name, "\\:\x00\r\n\t\x1b\"") || seen[name] {
			return nil, invalid("文件名无效或重复")
		}
		seen[name] = true
		in, err := f.Open()
		if err != nil {
			return nil, err
		}
		out, err := os.OpenFile(filepath.Join(dir, name), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			in.Close()
			return nil, err
		}
		_, err = io.Copy(out, in)
		in.Close()
		closeErr := out.Close()
		if err != nil {
			return nil, err
		}
		if closeErr != nil {
			return nil, closeErr
		}
		if artifact != nil {
			names = append(names, artifact)
		} else {
			names = append(names, store.Row{"name": name, "size": f.Size})
		}
	}
	return names, nil
}
