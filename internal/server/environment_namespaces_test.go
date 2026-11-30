package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync/atomic"
	"testing"

	"swr.local/swr-builder/internal/store"
)

func TestEnvironmentNamespaceCandidatesAndRegistration(t *testing.T) {
	s := testServer(t)
	admin := loginTest(t, s)
	ctx := t.Context()
	var pages, confirmations atomic.Int32
	var denyDiscovery, batchDiscovery atomic.Bool
	remote := func(name, phase string) store.Row {
		return store.Row{"metadata": store.Row{"name": name}, "status": store.Row{"phase": phase}}
	}
	peer := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" {
			t.Errorf("namespace registration must not write Kubernetes objects: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		if r.URL.Path == "/api/v1/namespaces" {
			pages.Add(1)
			if denyDiscovery.Load() {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			const next = "fixture+/page="
			if r.URL.Query().Get("limit") == "" {
				t.Error("discovery should request bounded Kubernetes pages")
			}
			switch r.URL.Query().Get("continue") {
			case "":
				_ = json.NewEncoder(w).Encode(store.Row{"metadata": store.Row{"continue": next}, "items": []store.Row{
					remote("already-associated", "Active"), remote("other-environment", "Active"), remote("ending-local", "Terminating"),
				}})
			case next:
				deleted := remote("being-deleted", "Active")
				store.Object(deleted["metadata"])["deletionTimestamp"] = "2026-01-02T00:00:00Z"
				rows := []store.Row{remote("live-new", "Active"), deleted, remote("ending-live", "Terminating")}
				if batchDiscovery.Load() {
					rows = append(rows, remote("live-batch", "Active"))
				}
				_ = json.NewEncoder(w).Encode(store.Row{"items": rows})
			default:
				t.Error("discovery passed an unexpected pagination cursor")
				w.WriteHeader(http.StatusBadRequest)
			}
			return
		}
		confirmations.Add(1)
		switch r.URL.Path {
		case "/api/v1/namespaces/live-new":
			_ = json.NewEncoder(w).Encode(remote("live-new", "Active"))
		case "/api/v1/namespaces/ending-live":
			_ = json.NewEncoder(w).Encode(remote("ending-live", "Terminating"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer peer.Close()
	cipher, err := s.Box.Encrypt(store.JSON(store.Row{"token": "fixture", "insecure_skip_tls_verify": true}))
	if err != nil {
		t.Fatal(err)
	}
	newCluster := func(name string, tiers []string) int64 {
		t.Helper()
		id, err := store.Insert(ctx, s.DB.SQL, "clusters", store.Row{"name": name, "server": peer.URL, "auth_type": "sa_token",
			"credential_encrypted": cipher, "tiers": store.JSON(tiers), "created_at": now(), "updated_at": now()})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	cluster := newCluster("namespace-fixture", []string{"test"})
	otherCluster := newCluster("another-fixture", []string{"test"})
	prodCluster := newCluster("different-tier-fixture", []string{"prod"})
	hit := func(cookie *http.Cookie, method, path string, input any, want int) store.Row {
		t.Helper()
		status, output, _ := call(t, s, method, path, input, cookie, method != "GET")
		if status != want {
			t.Fatalf("%s %s: got %d, want %d, response %v", method, path, status, want, output)
		}
		return output
	}
	newEnvironment := func(code string, selection store.Row) any {
		t.Helper()
		return hit(admin, "POST", "/api/environments", store.Row{"code": code, "name": code, "tier": "test", "selections": selection}, 200)["id"]
	}
	environment := newEnvironment("namespace-selection", store.Row{"cluster": cluster})
	otherEnvironment := newEnvironment("other-namespace-selection", nil)
	base := "/api/environments/" + store.String(environment)
	newRegistration := func(name string, cluster int64, environment any) any {
		t.Helper()
		return hit(admin, "POST", "/api/namespaces", store.Row{"name": name, "cluster_id": cluster, "environment_id": environment}, 200)["id"]
	}
	newRegistration("already-associated", cluster, environment)
	local := newRegistration("local-only", cluster, nil)
	occupied := newRegistration("other-environment", cluster, otherEnvironment)
	newRegistration("ending-local", cluster, nil)
	foreign := newRegistration("live-new", otherCluster, nil)
	states := func(output store.Row) map[string]string {
		items := map[string]string{}
		for _, value := range store.Array(output["items"]) {
			item := store.Object(value)
			items[store.String(item["name"])] = store.String(item["kind"])
		}
		return items
	}
	candidates := hit(admin, "GET", base+"/namespace-candidates", nil, 200)
	if got := states(candidates); !reflect.DeepEqual(got, map[string]string{
		"already-associated": "associated", "local-only": "associate", "live-new": "register",
	}) || pages.Load() != 2 || candidates["discovery_error"] != nil {
		t.Fatalf("wrong merged candidates or connection: %v", candidates)
	}
	hit(admin, "GET", base+"/namespace-candidates?cluster_id="+store.String(otherCluster), nil, 409)
	hit(admin, "GET", "/api/environments/"+store.String(otherEnvironment)+"/namespace-candidates?cluster_id="+store.String(prodCluster), nil, 409)
	hit(admin, "POST", base+"/namespaces", store.Row{"namespace_id": foreign}, 409)
	hit(admin, "POST", base+"/namespaces", store.Row{"namespace_id": occupied}, 409)
	hit(admin, "POST", "/api/namespaces", store.Row{"name": "wrong-cluster", "cluster_id": otherCluster, "environment_id": environment}, 409)

	environmentOperator := hit(admin, "POST", "/api/users", store.Row{"username": "local-namespace-operator", "password": "FixtureOperator1234"}, 200)
	hit(admin, "POST", "/api/roles", store.Row{"code": "local-namespace-operator", "name": "环境配置", "scope_type": "global", "permissions": []string{"environment.config"}}, 200)
	hit(admin, "POST", "/api/bindings", store.Row{"subject_id": environmentOperator["id"], "role": "local-namespace-operator", "scope_type": "global"}, 200)
	status, login, operator := call(t, s, "POST", "/api/auth/login", store.Row{"username": "local-namespace-operator", "password": "FixtureOperator1234"}, nil, true)
	if status != 200 || operator == nil {
		t.Fatal(status, login)
	}
	hit(operator, "PUT", "/api/account/password", store.Row{"old_password": "FixtureOperator1234", "new_password": "FixtureOperator5678"}, 200)
	operatorCandidates := hit(operator, "GET", base+"/namespace-candidates", nil, 200)
	if got := states(operatorCandidates); got["local-only"] != "associate" || got["live-new"] != "" || got["other-environment"] != "" || pages.Load() != 2 {
		t.Fatalf("local scope queried or exposed remote data: %v", operatorCandidates)
	}
	registration := func(name, mode string, cluster int64) store.Row {
		return store.Row{"cluster_id": cluster, "name": name, "mode": mode}
	}
	registrationPath := base + "/namespace-registrations"
	hit(operator, "POST", registrationPath, registration("live-new", "discover", cluster), 403)
	hit(operator, "POST", registrationPath, registration("manual-new", "manual", cluster), 403)
	hit(operator, "POST", base+"/namespaces", store.Row{"namespace_id": local, "cluster_id": cluster}, 200)
	hit(admin, "POST", registrationPath, registration("wrong-cluster", "manual", otherCluster), 409)
	hit(admin, "POST", registrationPath, registration("ending-live", "discover", cluster), 409)
	hit(admin, "POST", registrationPath, registration("gone", "discover", cluster), 409)
	registered := hit(admin, "POST", registrationPath, registration("live-new", "discover", cluster), 200)
	if store.Int(registered["environment_id"]) != store.Int(environment) || registered["tier"] != "test" || confirmations.Load() != 3 {
		t.Fatalf("live selection did not verify the current target: %v", registered)
	}
	hit(admin, "POST", registrationPath, registration("other-environment", "manual", cluster), 409)
	manual := newRegistration("still-can-associate", cluster, nil)
	denyDiscovery.Store(true)
	fallback := hit(admin, "GET", base+"/namespace-candidates", nil, 200)
	if fallback["discovery_error"] == nil || states(fallback)["still-can-associate"] != "associate" {
		t.Fatalf("failed discovery removed local choices: %v", fallback)
	}
	hit(admin, "POST", base+"/namespaces", store.Row{"namespace_id": manual, "cluster_id": cluster}, 200)
	hit(admin, "POST", registrationPath, registration("future-namespace", "manual", cluster), 200)
	if confirmations.Load() != 3 {
		t.Fatal("manual registration or local association queried Kubernetes")
	}

	t.Run("mixed batch, rollback, and replay", func(t *testing.T) {
		batchPath := base + "/namespaces/batch"
		first := newRegistration("batch-a", cluster, nil)
		second := newRegistration("batch-b", cluster, nil)
		a := store.Row{"name": "batch-a", "namespace_id": first}
		b := store.Row{"name": "batch-b", "namespace_id": second}
		discovered := store.Row{"name": "live-batch"}
		batch := func(items ...store.Row) store.Row { return store.Row{"cluster_id": cluster, "items": items} }
		hit(admin, "POST", batchPath, batch(), 400)
		hit(admin, "POST", batchPath, batch(a, a), 400)
		hit(admin, "POST", batchPath, store.Row{"cluster_id": otherCluster, "items": []store.Row{a}}, 409)
		hit(operator, "POST", batchPath, batch(a, discovered), 403)
		hit(operator, "POST", batchPath, batch(a, store.Row{"name": "other-environment", "namespace_id": occupied}), 409)
		hit(admin, "POST", batchPath, batch(a, discovered), 502)
		owner, err := s.DB.One(ctx, "SELECT environment_id FROM namespaces WHERE id=$1", first)
		if err != nil || owner["environment_id"] != nil {
			t.Fatal("a rejected batch partially attached a namespace", owner, err)
		}
		startPages := pages.Load()
		if saved := hit(operator, "POST", batchPath, batch(a), 200); store.Int(saved["associated"]) != 1 || pages.Load() != startPages {
			t.Fatal("a local-only batch must work without discovery", saved)
		}
		denyDiscovery.Store(false)
		batchDiscovery.Store(true)
		hit(admin, "POST", batchPath, batch(b, store.Row{"name": "ending-live"}), 409)
		if saved := hit(admin, "POST", batchPath, batch(a, b, discovered), 200); store.Int(saved["associated"]) != 2 {
			t.Fatal("mixed batch did not keep the existing association and append both new ones", saved)
		}
		denyDiscovery.Store(true)
		startPages = pages.Load()
		if saved := hit(admin, "POST", batchPath, batch(a, b, discovered), 200); store.Int(saved["associated"]) != 0 || pages.Load() != startPages {
			t.Fatal("replay should reuse the committed associations", saved)
		}
	})
}
