package server

import (
	"net/http"
	"testing"

	"swr.local/swr-builder/internal/store"
)

// 发布审批 saves a namespace's release policy through PUT /api/namespaces/{id}. Changing only the policy keeps the
// registration, so it works while the cluster connection is still a draft (as on a freshly seeded site); changing the
// registration itself still needs a usable cluster. The overview reports how many approvals each namespace needs.
func TestNamespacePolicyEditKeepsRegistrationWithDraftCluster(t *testing.T) {
	s := testServer(t)
	admin := loginTest(t, s)
	ctx := t.Context()
	hit := func(method, path string, body any, want int) store.Row {
		t.Helper()
		status, out, _ := call(t, s, method, path, body, admin, method != "GET")
		if status != want {
			t.Fatalf("%s %s: got %d, want %d: %v", method, path, status, want, out)
		}
		return out
	}
	newCluster := func(name, tiers string) int64 {
		t.Helper()
		id, err := store.Insert(ctx, s.DB.SQL, "clusters", store.Row{"name": name, "server": "https://unused.invalid", "auth_type": "sa_token",
			"credential_encrypted": "unused", "tiers": tiers, "created_at": now(), "updated_at": now()})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	approvals := func(env any) map[string]store.Row {
		t.Helper()
		out := map[string]store.Row{}
		for _, raw := range store.Array(hit("GET", "/api/environments/"+store.String(env)+"/overview", nil, http.StatusOK)["namespaces"]) {
			out[store.String(store.Object(raw)["name"])] = store.Object(raw)
		}
		return out
	}
	cluster := newCluster("审批集群", `["test"]`)
	env := hit("POST", "/api/environments", store.Row{"code": "approvals", "name": "审批环境", "tier": "test", "selections": store.Row{"cluster": cluster}}, http.StatusOK)["id"]
	ns := hit("POST", "/api/namespaces", store.Row{"name": "apps", "cluster_id": cluster, "environment_id": env}, http.StatusOK)
	if row := approvals(env)["apps"]; store.Int(row["approvals"]) != 1 || store.Bool(row["admin_approval"]) {
		t.Fatal("an unset policy asks for one approval", row)
	}
	if _, err := s.DB.Exec(ctx, "UPDATE clusters SET status='draft' WHERE id=$1", cluster); err != nil {
		t.Fatal(err)
	}
	path := "/api/namespaces/" + store.String(ns["id"]) + "?environment_id=" + store.String(env)
	policy := store.Row{"hpa_enabled": true, "max_replicas": float64(20), "ingress": store.Row{"enabled": true},
		"require_approval": true, "min_approvals": float64(2), "require_admin_approval": true, "rollout_timeout": float64(900)}
	saved := hit("PUT", path, store.Row{"name": "apps", "tier": "test", "cluster_id": cluster, "environment_id": env, "policy": policy}, http.StatusOK)
	if store.JSON(saved["policy"]) != store.JSON(policy) {
		t.Fatal("the policy is stored as sent", saved["policy"])
	}
	if row := approvals(env)["apps"]; store.Int(row["approvals"]) != 2 || !store.Bool(row["admin_approval"]) {
		t.Fatal("two approvals by platform administrators", row)
	}
	hit("PUT", path, store.Row{"name": "apps-renamed", "tier": "test", "cluster_id": cluster, "environment_id": env, "policy": policy}, http.StatusConflict)
	policy["require_approval"], policy["require_admin_approval"] = false, false
	hit("PUT", path, store.Row{"name": "apps", "tier": "test", "cluster_id": cluster, "environment_id": env, "policy": policy}, http.StatusOK)
	if row := approvals(env)["apps"]; store.Int(row["approvals"]) != 0 {
		t.Fatal("approval switched off", row)
	}

	// Production always needs approval, whatever the policy says.
	prodCluster := newCluster("生产审批集群", `["prod"]`)
	prod := hit("POST", "/api/environments", store.Row{"code": "approvals-prod", "name": "生产审批", "tier": "prod", "selections": store.Row{"cluster": prodCluster}}, http.StatusOK)["id"]
	prodNS := hit("POST", "/api/namespaces", store.Row{"name": "prod-apps", "cluster_id": prodCluster, "environment_id": prod}, http.StatusOK)
	hit("PUT", "/api/namespaces/"+store.String(prodNS["id"])+"?environment_id="+store.String(prod),
		store.Row{"name": "prod-apps", "tier": "prod", "cluster_id": prodCluster, "environment_id": prod, "policy": store.Row{"require_approval": false}}, http.StatusOK)
	if row := approvals(prod)["prod-apps"]; store.Int(row["approvals"]) != 1 || row["tier"] != "prod" {
		t.Fatal("production keeps one approval", row)
	}
}
