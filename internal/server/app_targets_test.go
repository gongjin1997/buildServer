package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"swr.local/swr-builder/internal/appnames"
	"swr.local/swr-builder/internal/store"
)

// 用户提供的应用中文名称对照（/data/swr/logs/app-name.txt 的格式）。
const appNameSample = `sip (sip-itax)  财务模块集成服务
sip-btp 商旅系统集成服务
sip-ioa 集团ioa系统集成服务
sip-mdm  MDM系统集成服务
sip-nit 司库系统集成服务
sip-ops  采购一体化平台系统集成服务
sip-perm  应用数据权限控制服务
sip-pub  erp公共应用集成服务
enc-dec 加减密服务
hr 人资高码服务
fin 财经高码服务
chc 中核高码应用`

func TestReleaseLocationCandidatesOrderAndPick(t *testing.T) {
	app := store.Row{"repository": "cnnc-coding-sip-pub", "organization": "metaerp_sdk",
		"tier_organizations": store.Row{"prod": "cnnc-erp-pro"}, "tier_repositories": store.Row{"prod": "cnnc-sip-pub-pro"}}
	imageOnly := store.Row{"mode": "image_only", "target": store.Row{"organization": "metaerp_sdk", "repository": "cnnc-coding-sip-pub"}}

	// 测试环境：无分环境配置 → 服务当前位置 > 构建原位置；应用默认组织与服务位置相同被去重。
	got := releaseLocationCandidates(app, imageOnly, "test", "", "metaerp-beta15", "cnnc-coding-sip-pub", true)
	keys := []string{}
	for _, c := range got {
		keys = append(keys, c.Key+":"+c.Organization+"/"+c.Repository)
	}
	want := "service:metaerp_sdk/cnnc-coding-sip-pub,build:metaerp-beta15/cnnc-coding-sip-pub"
	if strings.Join(keys, ",") != want {
		t.Fatalf("test candidates = %v, want %s", keys, want)
	}

	// 生产环境：应用分环境组织与仓库路径优先，构建原位置不可达（不同域名）时不列出。
	got = releaseLocationCandidates(app, store.Row{"mode": "managed"}, "prod", "", "metaerp-beta15", "cnnc-coding-sip-pub", false)
	if len(got) != 2 || got[0].Key != locationAppTier || got[0].Organization != "cnnc-erp-pro" || got[0].Repository != "cnnc-sip-pub-pro" ||
		got[1].Key != locationAppDefault || got[1].Repository != "cnnc-sip-pub-pro" {
		t.Fatalf("prod candidates = %+v", got)
	}

	// 自动选择第一个已授权且符合策略的位置；显式位置必须存在。
	cands := []releaseLocation{{Key: locationAppTier}, {Key: locationBuild, GrantOK: true, PolicyOK: true}}
	if c, err := pickReleaseLocation(cands, ""); err != nil || c.Key != locationBuild {
		t.Fatalf("auto pick = %+v %v", c, err)
	}
	if c, err := pickReleaseLocation(cands, locationAppTier); err != nil || c.Key != locationAppTier {
		t.Fatalf("explicit pick = %+v %v", c, err)
	}
	if _, err := pickReleaseLocation(cands, locationService); err == nil {
		t.Fatal("unknown location must be rejected")
	}
	if c, _ := pickReleaseLocation([]releaseLocation{{Key: locationAppTier}}, ""); c.Key != locationAppTier {
		t.Fatalf("no granted candidate should fall back to the first: %+v", c)
	}
}

func TestDisplayNameParsingAndNormalization(t *testing.T) {
	entries := appnames.Parse(appNameSample + "\n# 注释行\norphan-key\n")
	if len(entries) != 13 {
		t.Fatalf("expected 13 entries, got %d: %+v", len(entries), entries)
	}
	first := entries[0]
	if first.Name != "sip" || len(first.Aliases) != 1 || first.Aliases[0] != "sip-itax" || first.DisplayName != "财务模块集成服务" || first.Err != "" {
		t.Fatalf("alias line parsed wrong: %+v", first)
	}
	if entries[3].Name != "sip-mdm" || entries[3].DisplayName != "MDM系统集成服务" {
		t.Fatalf("double-space line parsed wrong: %+v", entries[3])
	}
	if last := entries[12]; last.Err == "" {
		t.Fatalf("line without display name must be flagged: %+v", last)
	}
	if _, err := normalizeAppDisplayName("名称\n换行"); err == nil {
		t.Fatal("control characters must be rejected")
	}
	if _, err := normalizeAppDisplayName(strings.Repeat("长", 65)); err == nil {
		t.Fatal("display names over 64 runes must be rejected")
	}
	if _, err := normalizeTierRepositories(map[string]any{"uat": "x"}); err == nil {
		t.Fatal("unknown tier must be rejected")
	}
	if _, err := normalizeTierRepositories(map[string]any{"prod": "swr.example.com/org/repo"}); err == nil {
		t.Fatal("repository with registry prefix must be rejected")
	}
	repos, err := normalizeTierRepositories(map[string]any{"prod": " /cnnc-sip-pub-pro/ ", "test": ""})
	if err != nil || repos["prod"] != "cnnc-sip-pub-pro" || repos["test"] != nil {
		t.Fatalf("tier repositories normalized wrong: %v %v", repos, err)
	}
}

func TestERPDestinationUsesTierRepository(t *testing.T) {
	app := store.Row{"data": store.Row{"repository": "cnnc-coding-sip-pub", "tier_repositories": store.Row{"prod": "cnnc-sip-pub-pro"}}}
	push := store.Row{"server": "https://swr.example.com", "organization": "cnnc-erp-pro"}
	if got := erpDestination(app, store.Row{"tier": "prod"}, push); got != "swr.example.com/cnnc-erp-pro/cnnc-sip-pub-pro" {
		t.Fatalf("prod destination = %s", got)
	}
	if got := erpDestination(app, store.Row{"tier": "dev"}, push); got != "swr.example.com/cnnc-erp-pro/cnnc-coding-sip-pub" {
		t.Fatalf("dev destination = %s", got)
	}
}

func TestMaskURLCredentialsAndStatusSets(t *testing.T) {
	in := "spring.datasource.url=jdbc:postgresql://erp_user:Secr3t@db.example.com:5432/erp\nplain=https://example.com/a"
	out := maskURLCredentials(in)
	if strings.Contains(out, "Secr3t") || !strings.Contains(out, "erp_user:〈已隐藏〉@db.example.com") || !strings.Contains(out, "https://example.com/a") {
		t.Fatalf("masked = %q", out)
	}
	if sqlStatusList(activeJobStatuses) != "('uploading','queued','running')" || sqlStatusList(activeDeploymentStatuses) != "('queued','applying','verifying')" {
		t.Fatal("active status sets must follow the state machines")
	}
	if tierRank("prod") <= tierRank("test") || tierRank("test") <= tierRank("dev") {
		t.Fatal("tier ranks must increase dev < test < prod")
	}
}

func TestCrossEnvironmentReleaseLocationsGrantAndPolicy(t *testing.T) {
	s := testServer(t)
	cookie := loginTest(t, s)
	ctx := context.Background()
	digest := "sha256:" + strings.Repeat("c", 64)
	// 同一 SWR 域名：开发构建仅存在于 metaerp-beta15，测试组织 metaerp_sdk 中没有该摘要。
	registry := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/metaerp-beta15/") && strings.Contains(r.URL.Path, "/manifests/") {
			w.Header().Set("Docker-Content-Digest", digest)
			w.Header().Set("Content-Type", "application/vnd.docker.distribution.manifest.v2+json")
			write(w, 200, store.Row{"schemaVersion": 2, "config": store.Row{"digest": "sha256:" + strings.Repeat("d", 64)}, "layers": []any{}})
			return
		}
		if r.URL.Path == "/v2/" {
			w.WriteHeader(200)
			return
		}
		write(w, 404, store.Row{"errors": []any{store.Row{"code": "MANIFEST_UNKNOWN"}}})
	}))
	defer registry.Close()
	host, _ := url.Parse(registry.URL)

	newRegistry := func(name, tier string) store.Row {
		status, reg, _ := call(t, s, "POST", "/api/registries", store.Row{"name": name, "server": registry.URL, "insecure": true, "tiers": []string{tier}}, cookie, true)
		if status != 200 {
			t.Fatalf("create registry %s: %d %v", name, status, reg)
		}
		return reg
	}
	devReg, testReg := newRegistry("SIT镜像仓库", "dev"), newRegistry("UAT镜像仓库", "test")
	status, proj, _ := call(t, s, "POST", "/api/projects", store.Row{"name": "核智枢", "slug": "sip-location"}, cookie, true)
	if status != 200 {
		t.Fatal(status, proj)
	}
	pid := strconv.FormatInt(store.Int(proj["id"]), 10)
	if status, body, _ := call(t, s, "PUT", "/api/projects/"+pid+"/registry-orgs", store.Row{"registry_orgs": []store.Row{
		{"registry_id": devReg["id"], "namespace": "metaerp-beta15", "base_prefixes": []string{}},
		{"registry_id": testReg["id"], "namespace": "metaerp_sdk", "base_prefixes": []string{}},
	}}, cookie, true); status != 200 {
		t.Fatal(status, body)
	}
	status, app, _ := call(t, s, "POST", "/api/apps", store.Row{"project_id": proj["id"], "name": "sip-ioa", "repository": "cnnc-coding-sip-ioa",
		"tier_organizations": store.Row{"test": "metaerp_sdk"}}, cookie, true)
	if status != 200 {
		t.Fatal(status, app)
	}
	kube := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(`{"items":[]}`)) }))
	defer kube.Close()
	kubeYAML := "apiVersion: v1\nkind: Config\ncurrent-context: ctx\nclusters:\n- name: c\n  cluster:\n    server: " + kube.URL + "\n    insecure-skip-tls-verify: true\nusers:\n- name: u\n  user:\n    token: fixture-token\ncontexts:\n- name: ctx\n  context:\n    cluster: c\n    user: u\n"
	status, cluster, _ := call(t, s, "POST", "/api/clusters", store.Row{"name": "UAT集群", "kubeconfig": kubeYAML, "tiers": []string{"test"}}, cookie, true)
	if status != 200 {
		t.Fatal(status, cluster)
	}
	status, env, _ := call(t, s, "POST", "/api/environments", store.Row{"name": "UAT15", "code": "uat15-loc", "tier": "test",
		"selections": store.Row{"cluster": cluster["id"], "swr": testReg["id"]}}, cookie, true)
	if status != 200 {
		t.Fatal(status, env)
	}
	status, ns, _ := call(t, s, "POST", "/api/namespaces", store.Row{"cluster_id": cluster["id"], "environment_id": env["id"], "name": "cnnc-sip-uat15", "tier": "test"}, cookie, true)
	if status != 200 {
		t.Fatal(status, ns)
	}
	nsRow, _ := s.get(ctx, "namespaces", store.Int(ns["id"]))
	devJob := store.Row{"id": 7, "registry_id": devReg["id"], "registry_version": 1, "digest": digest,
		"image": host.Host + "/metaerp-beta15/cnnc-coding-sip-ioa:1.0.8"}
	svc := store.Row{"project_id": proj["id"], "app_id": app["id"], "spec": store.Row{"mode": "managed"}}

	// 自动：应用测试级别组织 metaerp_sdk（已授权）；构建原位置列为未授权候选。
	auto, err := s.releaseImage(ctx, svc, nsRow, devJob, "")
	if err != nil || auto["target_location"] != locationAppTier || auto["image"] != host.Host+"/metaerp_sdk/cnnc-coding-sip-ioa@"+digest {
		t.Fatalf("auto location = %v %v", auto, err)
	}
	cands := store.Array(auto["target_candidates"])
	if len(cands) != 2 || store.Object(cands[1])["location"] != locationBuild || store.Bool(store.Object(cands[1])["grant_ok"]) {
		t.Fatalf("candidates = %v", cands)
	}
	// 预检：目标组织缺镜像 → IMAGE_NOT_IN_TARGET，并探测到构建原位置存在镜像（未授权，暂无推荐）。
	_, err = s.artifactDigest(ctx, store.String(auto["image"]), auto["registry_id"], auto["registry_version"])
	if problem, ok := err.(*APIError); !ok || problem.Code != "IMAGE_NOT_IN_TARGET" {
		t.Fatalf("missing digest must report IMAGE_NOT_IN_TARGET, got %v", err)
	}
	result := store.Row{"candidates": auto["target_candidates"]}
	s.probeReleaseLocations(ctx, auto, result, locationAppTier)
	if !store.Bool(store.Object(store.Array(result["candidates"])[1])["digest_present"]) || result["recommended_location"] != nil {
		t.Fatalf("probe result = %v", result)
	}
	// 显式选择构建原位置：未授权 → REGISTRY_ORGANIZATION_DENIED，仍返回候选。
	denied, err := s.releaseImage(ctx, svc, nsRow, devJob, locationBuild)
	if problem, ok := err.(*APIError); !ok || problem.Code != "REGISTRY_ORGANIZATION_DENIED" || denied == nil || denied["target_candidates"] == nil {
		t.Fatalf("build location without grant = %v %v", denied, err)
	}
	// 授权后可按构建原位置发布，推荐位置指向构建原位置。
	if status, granted, _ := call(t, s, "POST", "/api/projects/"+pid+"/registry-orgs/grant", store.Row{"registry_id": testReg["id"], "organization": "metaerp-beta15"}, cookie, true); status != 200 || !store.Bool(granted["created"]) {
		t.Fatalf("grant = %d %v", status, granted)
	}
	reuse, err := s.releaseImage(ctx, svc, nsRow, devJob, locationBuild)
	if err != nil || reuse["image"] != host.Host+"/metaerp-beta15/cnnc-coding-sip-ioa@"+digest {
		t.Fatalf("build location after grant = %v %v", reuse, err)
	}
	if got, err := s.artifactDigest(ctx, store.String(reuse["image"]), reuse["registry_id"], reuse["registry_version"]); err != nil || got != digest {
		t.Fatalf("reused image digest = %v %v", got, err)
	}
	again, _ := s.releaseImage(ctx, svc, nsRow, devJob, "")
	result = store.Row{"candidates": again["target_candidates"]}
	s.probeReleaseLocations(ctx, again, result, "")
	if result["recommended_location"] != locationBuild {
		t.Fatalf("recommended location = %v", result)
	}
	// 命名空间策略只允许 metaerp_sdk：构建原位置 → REGISTRY_ORGANIZATION_NOT_ALLOWED。
	if _, err = s.DB.Exec(ctx, `UPDATE namespaces SET policy_json='{"allowed_registry_orgs":["metaerp_sdk"]}' WHERE id=$1`, ns["id"]); err != nil {
		t.Fatal(err)
	}
	nsRow, _ = s.get(ctx, "namespaces", store.Int(ns["id"]))
	if _, err = s.releaseImage(ctx, svc, nsRow, devJob, locationBuild); err == nil || err.(*APIError).Code != "REGISTRY_ORGANIZATION_NOT_ALLOWED" {
		t.Fatalf("policy must reject build location, got %v", err)
	}
}

func TestAppTierTargetAndDisplayNameEndpoints(t *testing.T) {
	s := testServer(t)
	cookie := loginTest(t, s)
	status, proj, _ := call(t, s, "POST", "/api/projects", store.Row{"name": "中核-核智枢集成平台", "slug": "sip-names"}, cookie, true)
	if status != 200 {
		t.Fatal(status, proj)
	}
	ids := map[string]int64{}
	for _, name := range []string{"sip", "sip-ioa", "enc-dec"} {
		status, app, _ := call(t, s, "POST", "/api/apps", store.Row{"project_id": proj["id"], "name": name, "repository": "cnnc-" + name}, cookie, true)
		if status != 200 {
			t.Fatal(status, app)
		}
		ids[name] = store.Int(app["id"])
	}
	status, preview, _ := call(t, s, "POST", "/api/apps/display-names", store.Row{"text": appNameSample}, cookie, true)
	counts := store.Object(preview["counts"])
	if status != 200 || store.Int(counts["update"]) != 3 || store.Int(counts["unmatched"]) != 9 || store.Int(preview["applied"]) != 0 {
		t.Fatalf("display name preview = %d %v", status, preview)
	}
	status, applied, _ := call(t, s, "POST", "/api/apps/display-names", store.Row{"text": appNameSample, "apply": true}, cookie, true)
	if status != 200 || store.Int(applied["applied"]) != 3 {
		t.Fatalf("display name apply = %d %v", status, applied)
	}
	status, ioa, _ := call(t, s, "GET", "/api/apps/"+strconv.FormatInt(ids["sip-ioa"], 10), nil, cookie, false)
	if status != 200 || ioa["display_name"] != "集团ioa系统集成服务" {
		t.Fatalf("sip-ioa display name = %v", ioa)
	}
	status, sip, _ := call(t, s, "GET", "/api/apps/"+strconv.FormatInt(ids["sip"], 10), nil, cookie, false)
	if status != 200 || sip["display_name"] != "财务模块集成服务" {
		t.Fatalf("alias line should match app sip: %v", sip)
	}
	status, listed, _ := call(t, s, "GET", "/api/apps?q="+url.QueryEscape("集团ioa"), nil, cookie, false)
	if status != 200 || store.Int(listed["total"]) != 1 {
		t.Fatalf("search by Chinese name = %d %v", status, listed)
	}
	if items := workspaceSearchItems(t, s, cookie, "加减密"); len(items) != 1 || items[0]["display_name"] != "加减密服务" {
		t.Fatalf("workspace search by Chinese name = %v", items)
	}
	status, tree, _ := call(t, s, "GET", "/api/product-tree", nil, cookie, false)
	found := false
	for _, p := range store.Array(tree["items"]) {
		for _, a := range store.Array(store.Object(p)["apps"]) {
			found = found || store.Object(a)["display_name"] == "集团ioa系统集成服务"
		}
	}
	if status != 200 || !found {
		t.Fatalf("product tree should carry display_name: %v", tree)
	}

	appPath := "/api/apps/" + strconv.FormatInt(ids["sip-ioa"], 10)
	status, saved, _ := call(t, s, "PUT", appPath+"/tier-targets/prod", store.Row{"organization": "cnnc-erp-pro", "repository": "cnnc-sip-ioa-pro"}, cookie, true)
	if status != 200 || store.Object(saved["tier_organizations"])["prod"] != "cnnc-erp-pro" || store.Object(saved["tier_repositories"])["prod"] != "cnnc-sip-ioa-pro" || saved["display_name"] != "集团ioa系统集成服务" {
		t.Fatalf("tier target save = %d %v", status, saved)
	}
	status, cleared, _ := call(t, s, "PUT", appPath+"/tier-targets/prod", store.Row{"organization": "", "repository": ""}, cookie, true)
	if status != 200 || cleared["tier_organizations"] != nil || cleared["tier_repositories"] != nil {
		t.Fatalf("tier target clear = %d %v", status, cleared)
	}
	if status, _, _ := call(t, s, "PUT", appPath+"/tier-targets/uat", store.Row{"organization": "x"}, cookie, true); status != 400 {
		t.Fatalf("invalid tier must be rejected, got %d", status)
	}
	// 编辑应用保留并可修改中文名称与分环境仓库路径。
	status, edited, _ := call(t, s, "PUT", appPath, store.Row{"name": "sip-ioa", "project_id": proj["id"], "repository": "cnnc-sip-ioa",
		"display_name": "  集团 IOA 集成  ", "tier_repositories": store.Row{"prod": "cnnc-sip-ioa-pro"}}, cookie, true)
	if status != 200 || edited["display_name"] != "集团 IOA 集成" || store.Object(edited["tier_repositories"])["prod"] != "cnnc-sip-ioa-pro" {
		t.Fatalf("app edit = %d %v", status, edited)
	}

	viewer := workspaceUser(t, s, cookie, "names-viewer", false)
	code, me, _ := call(t, s, "GET", "/api/auth/me", nil, viewer, false)
	if code != 200 {
		t.Fatal(code, me)
	}
	if code, result, _ := call(t, s, "POST", "/api/bindings", store.Row{"subject_id": me["id"], "role": "project_viewer", "scope_type": "project", "scope_id": proj["id"]}, cookie, true); code != 200 {
		t.Fatal(code, result)
	}
	if code, _, _ := call(t, s, "POST", "/api/apps/display-names", store.Row{"text": appNameSample}, viewer, true); code != 403 {
		t.Fatalf("viewer must not import display names, got %d", code)
	}
	if code, _, _ := call(t, s, "PUT", appPath+"/tier-targets/dev", store.Row{"organization": "x"}, viewer, true); code != 403 {
		t.Fatalf("viewer must not save tier targets, got %d", code)
	}
}

func TestServiceBuildScopeAndActiveJobFilter(t *testing.T) {
	s, svc, job, cookie, _ := deploymentFixture(t, false)
	ctx := context.Background()
	envA, err := store.Insert(ctx, s.DB.SQL, "environments", store.Row{"code": "SCOPE-A", "name": "本环境", "tier": "test", "created_at": now(), "updated_at": now()})
	if err != nil {
		t.Fatal(err)
	}
	envB, err := store.Insert(ctx, s.DB.SQL, "environments", store.Row{"code": "SCOPE-B", "name": "其他环境", "tier": "dev", "created_at": now(), "updated_at": now()})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.DB.Exec(ctx, "UPDATE namespaces SET environment_id=$1", envA); err != nil {
		t.Fatal(err)
	}
	path := "/api/services/" + strconv.FormatInt(svc, 10) + "/builds"
	for _, tc := range []struct {
		env   int64
		scope string
	}{{envA, "current"}, {envB, "other"}} {
		if _, err = s.DB.Exec(ctx, "UPDATE jobs SET environment_id=$1,environment_name='x' WHERE id=$2", tc.env, job); err != nil {
			t.Fatal(err)
		}
		status, page, _ := call(t, s, "GET", path, nil, cookie, false)
		items := store.Array(page["items"])
		if status != 200 || len(items) != 1 || store.Object(items[0])["scope"] != tc.scope || store.Int(page["total"]) != 1 {
			t.Fatalf("build scope for env %d = %d %v", tc.env, status, page)
		}
	}
	// “进行中”构建包含上传中的任务，与工作台计数一致。
	if _, err = s.DB.Exec(ctx, "UPDATE jobs SET status='uploading' WHERE id=$1", job); err != nil {
		t.Fatal(err)
	}
	status, active, _ := call(t, s, "GET", "/api/jobs?status=active", nil, cookie, false)
	if status != 200 || store.Int(active["total"]) != 1 {
		t.Fatalf("active jobs should include uploading: %d %v", status, active)
	}
	status, overview, _ := call(t, s, "GET", "/api/workspace/overview", nil, cookie, false)
	if status != 200 || store.Int(store.Object(overview["counts"])["active_builds"]) != 1 {
		t.Fatalf("workbench active builds should include uploading: %d %v", status, overview)
	}
}

func TestConfigCopyBlocksSensitiveDowngradeAndKeepsLockedTargets(t *testing.T) {
	s := testServer(t)
	cookie := loginTest(t, s)
	status, prod, _ := call(t, s, "POST", "/api/environments", store.Row{"name": "生产", "code": "prod-copy", "tier": "prod"}, cookie, true)
	if status != 200 {
		t.Fatal(status, prod)
	}
	status, dev, _ := call(t, s, "POST", "/api/environments", store.Row{"name": "开发", "code": "dev-copy", "tier": "dev"}, cookie, true)
	if status != 200 {
		t.Fatal(status, dev)
	}
	prodID, devID := strconv.FormatInt(store.Int(prod["id"]), 10), strconv.FormatInt(store.Int(dev["id"]), 10)
	for _, field := range []store.Row{
		{"key": "DB_ROOT_PASSWORD", "kind": "secret_env", "value": "prod-only-secret", "enabled": true},
		{"key": "SHARED_SWITCH", "kind": "env", "value": "prod-value", "enabled": true},
	} {
		if status, body, _ := call(t, s, "POST", "/api/environments/"+prodID+"/system-config", field, cookie, true); status != 200 {
			t.Fatal(status, body)
		}
	}
	if status, body, _ := call(t, s, "POST", "/api/environments/"+devID+"/system-config", store.Row{"key": "SHARED_SWITCH", "kind": "env", "value": "dev-value", "enabled": true, "locked": true}, cookie, true); status != 200 {
		t.Fatal(status, body)
	}
	status, denied, _ := call(t, s, "POST", "/api/environments/"+devID+"/config-copy/preview", store.Row{"source_environment_id": prod["id"], "view": "sensitive"}, cookie, true)
	if status != 403 || denied["code"] != "SENSITIVE_COPY_DOWNGRADE" {
		t.Fatalf("prod → dev sensitive copy must be blocked: %d %v", status, denied)
	}
	status, preview, _ := call(t, s, "POST", "/api/environments/"+devID+"/config-copy/preview", store.Row{"source_environment_id": prod["id"], "view": "global", "mode": "overwrite"}, cookie, true)
	if status != 200 {
		t.Fatal(status, preview)
	}
	// Configuration has no lock (2026-12-03): an older client's locked flag is ignored, so overwrite mode replaces the value.
	for _, raw := range store.Array(preview["items"]) {
		if item := store.Object(raw); item["key"] == "SHARED_SWITCH" && (item["action"] != "update" || store.Bool(item["locked"])) {
			t.Fatalf("an unlocked target is overwritten: %v", item)
		}
	}
}
