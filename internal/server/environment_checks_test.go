package server

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"swr.local/swr-builder/internal/store"
)

// One request checks the cluster requirement and every namespace associated with the environment; the overview then
// reports the namespace requirement as checked only when each namespace passed, and lets the cluster connection test
// stand in for the cluster requirement when no environment check is newer.
func TestEnvironmentRunChecksCoversEveryNamespace(t *testing.T) {
	s := testServer(t)
	admin := loginTest(t, s)
	ctx := t.Context()
	var workersReady atomic.Bool
	var mu sync.Mutex
	reads := map[string]int{}
	peer := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("checks must only read the cluster: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		mu.Lock()
		reads[r.URL.Path]++
		mu.Unlock()
		switch r.URL.Path {
		case "/version":
			_ = json.NewEncoder(w).Encode(store.Row{"gitVersion": "v1.28.3"})
		case "/api/v1/namespaces/apps":
			_ = json.NewEncoder(w).Encode(store.Row{"metadata": store.Row{"name": "apps"}})
		case "/api/v1/namespaces/workers":
			if !workersReady.Load() {
				w.WriteHeader(http.StatusNotFound)
				_ = json.NewEncoder(w).Encode(store.Row{"kind": "Status", "reason": "NotFound", "message": `namespaces "workers" not found`})
				return
			}
			_ = json.NewEncoder(w).Encode(store.Row{"metadata": store.Row{"name": "workers"}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer peer.Close()
	read := func(path string) int {
		mu.Lock()
		defer mu.Unlock()
		return reads[path]
	}
	cipher, err := s.Box.Encrypt(store.JSON(store.Row{"token": "fixture", "insecure_skip_tls_verify": true}))
	if err != nil {
		t.Fatal(err)
	}
	cluster, err := store.Insert(ctx, s.DB.SQL, "clusters", store.Row{"name": "检测集群", "server": peer.URL, "auth_type": "sa_token",
		"credential_encrypted": cipher, "tiers": `["test"]`, "created_at": now(), "updated_at": now()})
	if err != nil {
		t.Fatal(err)
	}
	hit := func(cookie *http.Cookie, method, path string, body any, want int) store.Row {
		t.Helper()
		status, out, _ := call(t, s, method, path, body, cookie, true)
		if status != want {
			t.Fatalf("%s %s: got %d, want %d: %v", method, path, status, want, out)
		}
		return out
	}
	env := hit(admin, "POST", "/api/environments", store.Row{"code": "checks", "name": "检测环境", "tier": "test", "selections": store.Row{"cluster": cluster}}, 200)["id"]
	base := "/api/environments/" + store.String(env)
	apps := hit(admin, "POST", "/api/namespaces", store.Row{"name": "apps", "cluster_id": cluster, "environment_id": env}, 200)["id"]
	workers := hit(admin, "POST", "/api/namespaces", store.Row{"name": "workers", "cluster_id": cluster, "environment_id": env}, 200)["id"]
	overview := func() (map[string]store.Row, map[string]store.Row) {
		t.Helper()
		out := hit(admin, "GET", base+"/overview", nil, 200)
		readiness, namespaces := map[string]store.Row{}, map[string]store.Row{}
		for _, raw := range store.Array(out["readiness"]) {
			readiness[store.String(store.Object(raw)["key"])] = store.Object(raw)
		}
		for _, raw := range store.Array(out["namespaces"]) {
			namespaces[store.String(store.Object(raw)["name"])] = store.Object(raw)
		}
		return readiness, namespaces
	}
	rows, _ := overview()
	if ns := rows["namespace"]; ns["status"] != "configured" || ns["check_status"] != "untested" || store.Int(ns["namespace_count"]) != 2 || store.Int(ns["checked_namespace_count"]) != 0 {
		t.Fatal("two unchecked namespaces", ns)
	}
	if c := rows["cluster"]; c["status"] != "configured" || c["check_status"] != "untested" || c["label"] != "目标 CCE 集群" {
		t.Fatal("an untested cluster connection is not a check", c)
	}

	// Only environment configuration may run checks; nothing is probed for a reader.
	reader := hit(admin, "POST", "/api/users", store.Row{"username": "checks-reader", "password": "FixtureReader1234"}, 200)
	hit(admin, "POST", "/api/bindings", store.Row{"subject_id": reader["id"], "role": "auditor", "scope_type": "global"}, 200)
	_, _, readerCookie := call(t, s, "POST", "/api/auth/login", store.Row{"username": "checks-reader", "password": "FixtureReader1234"}, nil, true)
	if readerCookie == nil {
		t.Fatal("reader login failed")
	}
	hit(readerCookie, "PUT", "/api/account/password", store.Row{"old_password": "FixtureReader1234", "new_password": "FixtureReader5678"}, 200)
	hit(readerCookie, "POST", base+"/checks/run", nil, 403)
	if read("/version") != 0 || read("/api/v1/namespaces/apps") != 0 {
		t.Fatal("a denied run reached the cluster")
	}

	run := hit(admin, "POST", base+"/checks/run", nil, 200)
	results := map[string]store.Row{}
	for _, raw := range store.Array(run["items"]) {
		item := store.Object(raw)
		results[store.String(item["key"])] = item
	}
	appsKey, workersKey := "namespace:"+store.String(apps), "namespace:"+store.String(workers)
	if len(results) != 3 || results["cluster"]["status"] != "success" || results[appsKey]["status"] != "success" || results[appsKey]["target"] != "apps" ||
		store.Int(results[appsKey]["namespace_id"]) != store.Int(apps) || results[workersKey]["status"] != "failed" || !strings.Contains(store.String(results[workersKey]["message"]), "不存在") {
		t.Fatal("one result per required requirement and per namespace", run)
	}
	if store.Int(run["success"]) != 2 || store.Int(run["failed"]) != 1 || store.Int(run["skipped"]) != 0 {
		t.Fatal("wrong tally", run)
	}
	if read("/api/v1/namespaces/apps") != 1 || read("/api/v1/namespaces/workers") != 1 || read("/version") != 1 {
		t.Fatal("each target is read once", reads)
	}
	stored, err := s.DB.Query(ctx, "SELECT requirement,status FROM environment_checks WHERE environment_id=$1 ORDER BY requirement", env)
	if err != nil {
		t.Fatal(err)
	}
	if store.JSON(stored) != store.JSON([]store.Row{{"requirement": "cluster", "status": "success"}, {"requirement": appsKey, "status": "success"}, {"requirement": workersKey, "status": "failed"}}) {
		t.Fatal("per-namespace checks must be recorded", stored)
	}
	audit, err := s.DB.One(ctx, "SELECT detail FROM audit_logs WHERE action='environment.resource.check' AND target=$1 ORDER BY id DESC LIMIT 1", store.String(env))
	if err != nil {
		t.Fatal(err)
	}
	if detail := store.Object(audit["detail"]); detail["mode"] != "all" || store.Int(detail["count"]) != 3 || detail["result"] != "failed" {
		t.Fatal("the run is audited like a single check", audit)
	}
	rows, namespaces := overview()
	if ns := rows["namespace"]; ns["check_status"] != "failed" || store.Int(ns["checked_namespace_count"]) != 1 || store.Int(ns["failed_namespace_count"]) != 1 ||
		!strings.HasPrefix(store.String(ns["check_message"]), "workers：") {
		t.Fatal("a failed namespace fails the requirement", ns)
	}
	if namespaces["apps"]["check_status"] != "success" || namespaces["workers"]["check_status"] != "failed" {
		t.Fatal("each namespace shows its own check", namespaces)
	}
	if c := rows["cluster"]; c["check_status"] != "success" || c["check_source"] != "environment" {
		t.Fatal("the environment check of the cluster", c)
	}
	slots := hit(admin, "GET", base+"/resource-slots", nil, 200)
	for _, raw := range store.Array(slots["items"]) {
		if slot := store.Object(raw); slot["key"] == "namespace" && store.Digest(slot["readiness"]) != store.Digest(rows["namespace"]) {
			t.Fatal("the ledger shows the same namespace readiness", slot["readiness"], rows["namespace"])
		}
	}

	workersReady.Store(true)
	hit(admin, "POST", base+"/checks/run", nil, 200)
	rows, _ = overview()
	if ns := rows["namespace"]; ns["check_status"] != "success" || store.Int(ns["checked_namespace_count"]) != 2 || !strings.Contains(store.String(ns["reason"]), "均已检测通过") {
		t.Fatal("every namespace passed", ns)
	}
	// Renaming a namespace leaves its earlier check behind.
	hit(admin, "PUT", "/api/namespaces/"+store.String(workers)+"?environment_id="+store.String(env), store.Row{"name": "workers-renamed", "cluster_id": cluster, "environment_id": env}, 200)
	if ns, _ := overview(); ns["namespace"]["check_status"] != "untested" || store.Int(ns["namespace"]["checked_namespace_count"]) != 1 {
		t.Fatal("a renamed namespace needs a new check", ns["namespace"])
	}
	hit(admin, "PUT", "/api/namespaces/"+store.String(workers)+"?environment_id="+store.String(env), store.Row{"name": "workers", "cluster_id": cluster, "environment_id": env}, 200)

	// The connection test of 集群连接 stands in for the cluster requirement unless an environment check is newer.
	setTest := func(status string, at time.Time) {
		t.Helper()
		if _, err := s.DB.Exec(ctx, "UPDATE clusters SET status=$1,last_test_at=$2,last_test_message=$3 WHERE id=$4", status, at, "连接测试："+status, cluster); err != nil {
			t.Fatal(err)
		}
	}
	setTest("error", time.Now().Add(time.Hour))
	if c, _ := overview(); c["cluster"]["check_status"] != "failed" || c["cluster"]["check_source"] != "connection" || c["cluster"]["check_message"] != "连接测试：error" {
		t.Fatal("a newer failed connection test fails the cluster", c["cluster"])
	}
	setTest("error", time.Now().Add(-time.Hour))
	if c, _ := overview(); c["cluster"]["check_status"] != "success" || c["cluster"]["check_source"] != "environment" {
		t.Fatal("a newer environment check wins over an old connection test", c["cluster"])
	}
	if _, err := s.DB.Exec(ctx, "DELETE FROM environment_checks WHERE environment_id=$1 AND requirement='cluster'", env); err != nil {
		t.Fatal(err)
	}
	setTest("connected", time.Now().Add(-time.Hour))
	if c, _ := overview(); c["cluster"]["check_status"] != "success" || c["cluster"]["check_source"] != "connection" {
		t.Fatal("a passed connection test counts without an environment check", c["cluster"])
	}
	setTest("unverified", time.Now())
	if c, _ := overview(); c["cluster"]["check_status"] != "untested" {
		t.Fatal("an unverified connection is not a check", c["cluster"])
	}

	// A required registered resource is verified like the ledger does it, and keeps the ledger's status current.
	if _, err := s.DB.Exec(ctx, `UPDATE environments SET required_resources='[{"type":"elb"}]' WHERE id=$1`, env); err != nil {
		t.Fatal(err)
	}
	if err := s.DB.Tx(ctx, func(tx *sql.Tx) error { return seedResourceSlots(ctx, tx, store.Int(env)) }); err != nil {
		t.Fatal(err)
	}
	elb := hit(admin, "POST", "/api/resources", store.Row{"name": "入口 ELB", "type": "elb", "scope_type": "environment", "scope_id": env,
		"attributes": store.Row{"instance_id": "elb-fixture"}}, 200)["id"]
	request := hit(admin, "GET", base+"/resource-request", nil, 200)
	hit(admin, "PUT", base+"/resource-request", store.Row{"base_version": request["version"], "entries": []any{}, "selections": store.Row{"cluster": cluster, "elb": elb}}, 200)
	withELB := hit(admin, "POST", base+"/checks/run", nil, 200)
	if items := store.Array(withELB["items"]); len(items) != 4 || store.Object(items[1])["key"] != "elb" || store.Object(items[1])["status"] != "success" {
		t.Fatal("the required ELB is checked with the cluster and the namespaces", withELB)
	}
	if row, err := s.DB.One(ctx, "SELECT check_status FROM resources WHERE id=$1", elb); err != nil || row["check_status"] != "success" {
		t.Fatal("the ledger status of the resource follows its check", row, err)
	}

	// Each endpoint reached spends one unit of the budget: the cluster API server once for the cluster and all its
	// namespaces, the ELB once. An endpoint beyond the budget is skipped, not probed.
	s.endpointChecks.mu.Lock()
	s.endpointChecks.hits = nil
	s.endpointChecks.mu.Unlock()
	adminID := store.Int(hit(admin, "GET", "/api/auth/me", nil, 200)["id"])
	for range endpointCheckBudget - 1 {
		s.endpointChecks.allow(adminID, time.Now())
	}
	before := read("/api/v1/namespaces/apps") + read("/api/v1/namespaces/workers") + read("/version")
	limited := hit(admin, "POST", base+"/checks/run", nil, 200)
	skipped := store.Object(store.Array(limited["items"])[1])
	if store.Int(limited["skipped"]) != 1 || skipped["key"] != "elb" || skipped["status"] != "skipped" || store.Int(limited["success"])+store.Int(limited["failed"]) != 3 ||
		read("/api/v1/namespaces/apps")+read("/api/v1/namespaces/workers")+read("/version") != before+3 {
		t.Fatal("the cluster API server fits the budget, the ELB does not", limited)
	}
	if n, err := s.DB.One(ctx, "SELECT COUNT(*) AS n FROM environment_checks WHERE environment_id=$1 AND requirement='elb'", env); err != nil || store.Int(n["n"]) != 1 {
		t.Fatal("a skipped probe records nothing", n, err)
	}
	hit(admin, "POST", base+"/checks/run", nil, 429)

	// A namespace whose cluster connection is not configured fails with the reason instead of a database error.
	s.endpointChecks.mu.Lock()
	s.endpointChecks.hits = nil
	s.endpointChecks.mu.Unlock()
	if _, err := s.DB.Exec(ctx, "UPDATE clusters SET status='draft' WHERE id=$1", cluster); err != nil {
		t.Fatal(err)
	}
	drafted := hit(admin, "POST", base+"/checks/run", nil, 200)
	for _, raw := range store.Array(drafted["items"]) {
		if item := store.Object(raw); strings.HasPrefix(store.String(item["key"]), "namespace:") && (item["status"] != "failed" || item["message"] != "集群「检测集群」的连接尚未配置") {
			t.Fatal("draft connection", drafted)
		}
	}
	if store.Int(drafted["failed"]) != 2 || store.Int(drafted["success"]) != 1 {
		t.Fatal("the draft cluster is no longer a configured requirement, its namespaces still are", drafted)
	}

	// Nothing to check: no cluster, no namespace.
	empty := hit(admin, "POST", "/api/environments", store.Row{"code": "nothing", "name": "空环境", "tier": "test"}, 200)["id"]
	hit(admin, "POST", "/api/environments/"+store.String(empty)+"/checks/run", nil, 400)
}

// The single check of the resource ledger keeps working after the refactor and counts for its namespace.
func TestEnvironmentSingleCheckCountsForDefaultNamespace(t *testing.T) {
	s := testServer(t)
	admin := loginTest(t, s)
	ctx := t.Context()
	peer := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/version":
			_ = json.NewEncoder(w).Encode(store.Row{"gitVersion": "v1.28.3"})
		case "/api/v1/namespaces/only":
			_ = json.NewEncoder(w).Encode(store.Row{"metadata": store.Row{"name": "only"}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer peer.Close()
	cipher, err := s.Box.Encrypt(store.JSON(store.Row{"token": "fixture", "insecure_skip_tls_verify": true}))
	if err != nil {
		t.Fatal(err)
	}
	cluster, err := store.Insert(ctx, s.DB.SQL, "clusters", store.Row{"name": "单项检测", "server": peer.URL, "auth_type": "sa_token",
		"credential_encrypted": cipher, "tiers": `["test"]`, "created_at": now(), "updated_at": now()})
	if err != nil {
		t.Fatal(err)
	}
	hit := func(method, path string, body any) store.Row {
		t.Helper()
		status, out, _ := call(t, s, method, path, body, admin, true)
		if status != 200 {
			t.Fatalf("%s %s: %d %v", method, path, status, out)
		}
		return out
	}
	env := hit("POST", "/api/environments", store.Row{"code": "single", "name": "单项", "tier": "test", "selections": store.Row{"cluster": cluster}})["id"]
	base := "/api/environments/" + store.String(env)
	hit("POST", "/api/namespaces", store.Row{"name": "only", "cluster_id": cluster, "environment_id": env})
	if out := hit("POST", base+"/checks", store.Row{"requirement": "namespace"}); out["status"] != "success" || out["message"] != "集群 API 已确认目标" {
		t.Fatal(out)
	}
	if out := hit("POST", base+"/checks", store.Row{"requirement": "cluster"}); out["status"] != "success" {
		t.Fatal(out)
	}
	out := hit("GET", base+"/overview", nil)
	for _, raw := range store.Array(out["readiness"]) {
		row := store.Object(raw)
		if row["required"] == true && row["check_status"] != "success" {
			t.Fatal("the ledger's checks count on the overview", row)
		}
	}
	if ns := store.Object(store.Array(out["namespaces"])[0]); ns["check_status"] != "success" {
		t.Fatal("the default namespace check is that namespace's check", ns)
	}
}
