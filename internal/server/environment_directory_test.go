package server

import (
	"net/http"
	"testing"

	"swr.local/swr-builder/internal/store"
)

// The environment directory shows administrators how many units each environment holds, how many still wait for
// online verification, and when it last released.
func TestEnvironmentDirectoryCountsUnitsAndReleases(t *testing.T) {
	s := testServer(t)
	admin := loginTest(t, s)
	ctx := t.Context()
	hit := func(c *http.Cookie, method, path string, body store.Row, want int) store.Row {
		t.Helper()
		code, res, _ := call(t, s, method, path, body, c, true)
		if code != want {
			t.Fatal(method, path, code, res)
		}
		return res
	}
	env := hit(admin, "POST", "/api/environments", store.Row{"name": "目录统计", "code": "directory-figures", "tier": "test"}, 200)
	empty := hit(admin, "POST", "/api/environments", store.Row{"name": "空环境", "code": "directory-empty", "tier": "dev"}, 200)
	proj := hit(admin, "POST", "/api/projects", store.Row{"name": "目录项目", "slug": "directory-figures"}, 200)
	app := hit(admin, "POST", "/api/apps", store.Row{"project_id": proj["id"], "name": "figures-api", "repository": "figures-api"}, 200)
	kubeYAML := "apiVersion: v1\nkind: Config\ncurrent-context: ctx\nclusters:\n- name: c\n  cluster:\n    server: https://10.0.0.1:6443\n    insecure-skip-tls-verify: true\nusers:\n- name: u\n  user:\n    token: fixture-token\ncontexts:\n- name: ctx\n  context:\n    cluster: c\n    user: u\n"
	cluster := hit(admin, "POST", "/api/clusters", store.Row{"name": "directory-cluster", "kubeconfig": kubeYAML, "tiers": []string{"test"}}, 200)
	ns := hit(admin, "POST", "/api/namespaces", store.Row{"cluster_id": cluster["id"], "environment_id": env["id"], "name": "directory-ns", "tier": "test"}, 200)
	hit(admin, "POST", "/api/projects/"+store.String(proj["id"])+"/namespaces", store.Row{"namespace_id": ns["id"]}, 200)
	hit(admin, "PUT", "/api/namespaces/"+store.String(ns["id"])+"/profile", store.Row{"profile": store.Row{"defaults": store.Row{"replicas": 1}}}, 200)
	eid := store.String(env["id"])
	first := createEnvironmentUnit(t, s, admin, eid, store.Row{"project_id": proj["id"], "app_id": app["id"], "namespace_id": ns["id"], "name": "figures-a"}, store.Row{"mode": "managed", "replicas": 1})
	createEnvironmentUnit(t, s, admin, eid, store.Row{"project_id": proj["id"], "app_id": app["id"], "namespace_id": ns["id"], "name": "figures-b"}, store.Row{"mode": "managed", "replicas": 1})
	if _, err := s.DB.Exec(ctx, "UPDATE services SET lifecycle_mode='draft' WHERE id=$1", first); err != nil {
		t.Fatal(err)
	}
	rows := map[string]store.Row{}
	for _, raw := range store.Array(hit(admin, "GET", "/api/environments", nil, 200)["items"]) {
		row := store.Object(raw)
		rows[store.String(row["code"])] = row
	}
	figures := rows["directory-figures"]
	if store.Int(figures["unit_count"]) != 2 || store.Int(figures["draft_unit_count"]) != 1 || figures["last_release_at"] != nil {
		t.Fatal("目录应统计部署单元与待核验数量", figures)
	}
	if blank := rows[store.String(empty["code"])]; store.Int(blank["unit_count"]) != 0 || blank["last_release_at"] != nil {
		t.Fatal("没有部署单元的环境计为 0", blank)
	}
	// The directory is a platform management page.
	hit(workspaceUser(t, s, admin, "directory-viewer", false), "GET", "/api/environments", nil, 403)
}
