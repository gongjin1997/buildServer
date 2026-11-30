package server

import (
	"context"
	"fmt"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"swr.local/swr-builder/internal/config"
	"swr.local/swr-builder/internal/store"
)

// OLD-CFG-04: binding references accept Spring defaults and hyphenated attribute names.
func TestBindingReferencesWithDefaults(t *testing.T) {
	s := &Server{}
	index := store.Row{"aliases": store.Row{"CACHE": store.Row{"host": store.Row{"value": "redis.local"}}}, "types": store.Row{}}
	cases := map[string]string{
		"${CACHE.host}":            "redis.local",
		"${CACHE.host:localhost}":  "redis.local",
		"${CACHE.port:6379}":       "${CACHE.port:6379}",
		"${OTHER.host:fallback}":   "${OTHER.host:fallback}",
		"${spring.datasource.url}": "${spring.datasource.url}",
	}
	for in, want := range cases {
		got, err := s.referenceString(in, index, false)
		if err != nil || got != want {
			t.Fatalf("%s → %q %v, want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"${CACHE.jdbc-url}", "${OTHER.host}"} {
		if _, err := s.referenceString(bad, index, false); err == nil {
			t.Fatalf("%s must be reported", bad)
		}
	}
}

// OLD-CFG-06: transient submission errors are retried a bounded number of times before the item fails.
func TestConfigItemRetryBudget(t *testing.T) {
	b := &retryBudget{limit: 3, seen: map[int64]int{}}
	for i := 0; i < 3; i++ {
		if !b.retry(7) {
			t.Fatalf("attempt %d within budget", i)
		}
	}
	if b.retry(7) {
		t.Fatal("budget exhausted")
	}
	if !b.retry(8) {
		t.Fatal("budgets are per item")
	}
}

// OLD-CFG-08: a check that passes through a related resource the caller cannot see neither names it nor echoes its error.
func TestCheckHidesInvisibleRelatedResource(t *testing.T) {
	s := testServer(t)
	cookie := loginTest(t, s)
	register := func(kind, name string, attrs store.Row, deps []any) store.Row {
		t.Helper()
		m := store.Row{"scope_type": "platform", "scope_id": 0, "type": kind, "name": name, "attributes": attrs, "dependency_ids": deps}
		status, result, _ := call(t, s, "POST", "/api/resources", m, cookie, true)
		if status != 200 {
			t.Fatal(status, result)
		}
		return result
	}
	cluster := register("gauss_cluster", "dbs", store.Row{"servers": "127.0.0.1:1"}, nil)
	db := register("gauss_db", "secret-cluster-name", store.Row{"host": "127.0.0.1", "port": 1}, []any{cluster["id"]})
	user := register("gauss_user", "app-user", store.Row{"user": "app", "password": "qa-value"}, []any{db["id"]})
	r, err := s.resource(context.Background(), store.Int(user["id"]))
	if err != nil {
		t.Fatal(err)
	}
	status, msg, _ := s.verifyRegisteredResource(context.Background(), r, store.Int(r["version"]), store.Object(r["attributes"]), nil, func(store.Row) bool { return false })
	if status != "failed" || strings.Contains(msg, "secret-cluster-name") || strings.Contains(msg, "127.0.0.1") {
		t.Fatalf("hidden related resource leaked: %s %s", status, msg)
	}
	_, shown, _ := s.verifyRegisteredResource(context.Background(), r, store.Int(r["version"]), store.Object(r["attributes"]), nil, nil)
	if !strings.Contains(shown, "secret-cluster-name") {
		t.Fatalf("visible related resources are named: %s", shown)
	}
}

// OLD-CFG-10: a sensitive entry keeps only the binding attributes it references.
func TestReferencedIndexKeepsOnlyUsedAttributes(t *testing.T) {
	index := store.Row{"aliases": store.Row{
		"DB":    store.Row{"password": store.Row{"value": "enc", "secret": true}, "host": store.Row{"value": "db"}},
		"CACHE": store.Row{"password": store.Row{"value": "enc2", "secret": true}},
	}, "types": store.Row{}}
	got := referencedIndex("jdbc:${DB.password}", index)
	aliases := store.Object(got["aliases"])
	if len(aliases) != 1 || len(store.Object(aliases["DB"])) != 1 || store.Object(aliases["DB"])["password"] == nil {
		t.Fatalf("only DB.password is kept: %v", got)
	}
	s := &Server{}
	if _, err := s.referenceString("${DB.host}", got, false); err == nil {
		t.Fatal("unreferenced attributes are not carried")
	}
}

// OLD-CFG-13: integer structural parameters accept whole JSON numbers only.
func TestJSONInteger(t *testing.T) {
	for _, ok := range []any{float64(3), int64(4), 5} {
		if _, whole := jsonInteger(ok); !whole {
			t.Fatalf("%v is an integer", ok)
		}
	}
	for _, bad := range []any{"3", 1.5, true, nil} {
		if _, whole := jsonInteger(bad); whole {
			t.Fatalf("%v is not an integer", bad)
		}
	}
}

// OLD-ENV-03: changing a registry's address requires new credentials or an explicit clear.
func TestRegistryAddressChangeDropsOldCredentials(t *testing.T) {
	s := testServer(t)
	c := loginTest(t, s)
	row, err := s.DB.One(context.Background(), "SELECT resource_id FROM registry_connections WHERE preset_key='test'")
	if err != nil {
		t.Fatal(err)
	}
	path := "/api/registries/" + store.String(row["resource_id"])
	status, reg, _ := call(t, s, "PUT", path, store.Row{"server": "old.example.com", "username": "pusher", "password": "old-secret-value", "tiers": []string{"test"}}, c, true)
	if status != 200 {
		t.Fatal(status, reg)
	}
	status, body, _ := call(t, s, "PUT", path, store.Row{"base_version": reg["version"], "server": "new.example.com"}, c, true)
	if status != 400 {
		t.Fatalf("old credentials must not follow a new address: %d %v", status, body)
	}
	status, cleared, _ := call(t, s, "PUT", path, store.Row{"base_version": reg["version"], "server": "new.example.com", "clear_credentials": true}, c, true)
	if status != 200 || store.Bool(cleared["password_set"]) {
		t.Fatalf("an explicit clear saves the new address without credentials: %d %v", status, cleared)
	}
}

// OLD-ENV-12: a namespace whose resources the environment still selects cannot be detached.
func TestNamespaceDetachChecksScopedResources(t *testing.T) {
	s := testServer(t)
	c := loginTest(t, s)
	ctx := context.Background()
	status, env, _ := call(t, s, "POST", "/api/environments", store.Row{"name": "解绑检查", "code": "detach-check", "tier": "test"}, c, true)
	if status != 200 {
		t.Fatal(status, env)
	}
	cluster, err := s.DB.One(ctx, "SELECT id FROM clusters WHERE deleted_at IS NULL LIMIT 1")
	if err != nil {
		t.Fatal(err)
	}
	ns, err := store.Insert(ctx, s.DB.SQL, "namespaces", store.Row{"name": "detach-ns", "cluster_id": cluster["id"], "environment_id": env["id"], "tier": "test", "policy_json": "{}", "created_at": now(), "updated_at": now()})
	if err != nil {
		t.Fatal(err)
	}
	res, err := store.Insert(ctx, s.DB.SQL, "resources", store.Row{"name": "ns-elb", "type": "elb", "scope_type": "namespace", "scope_id": ns, "created_at": now(), "updated_at": now()})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.DB.Exec(ctx, "INSERT INTO environment_selections(environment_id,requirement,target_type,target_id) VALUES($1,'elb','elb',$2)", env["id"], res); err != nil {
		t.Fatal(err)
	}
	path := "/api/environments/" + store.String(env["id"]) + "/namespaces/" + store.String(ns)
	if status, body, _ := call(t, s, "DELETE", path, nil, c, true); status != 409 || !strings.Contains(store.String(body["detail"]), "elb") {
		t.Fatalf("selected namespace resources block the detach: %d %v", status, body)
	}
	if _, err = s.DB.Exec(ctx, "DELETE FROM environment_selections WHERE environment_id=$1", env["id"]); err != nil {
		t.Fatal(err)
	}
	if status, body, _ := call(t, s, "DELETE", path, nil, c, true); status != 204 && status != 200 {
		t.Fatalf("detach after clearing: %d %v", status, body)
	}
}

// OLD-ENV-14: the catalog upgrade preview lists deployment specifications an environment is missing.
func TestCatalogDiffListsMissingDeploymentSpecs(t *testing.T) {
	s := testServer(t)
	c := loginTest(t, s)
	ctx := context.Background()
	status, env, _ := call(t, s, "POST", "/api/environments", store.Row{"name": "规格补齐", "code": "spec-diff", "tier": "test"}, c, true)
	if status != 200 {
		t.Fatal(status, env)
	}
	row, err := s.DB.One(ctx, "SELECT key_name FROM environment_catalog WHERE environment_id=$1 AND category='deployment' ORDER BY id LIMIT 1", env["id"])
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.DB.Exec(ctx, "DELETE FROM environment_catalog WHERE environment_id=$1 AND category='deployment' AND key_name=$2", env["id"], row["key_name"]); err != nil {
		t.Fatal(err)
	}
	stored, err := s.get(ctx, "environments", store.Int(env["id"]))
	if err != nil {
		t.Fatal(err)
	}
	diff, err := catalogDiff(ctx, s.DB.SQL, stored)
	if err != nil || !strings.Contains(store.JSON(diff["added"]), "deployment/"+store.String(row["key_name"])) {
		t.Fatalf("missing deployment spec is listed: %v %v", diff["added"], err)
	}
}

// OLD-ENV-10: a narrow account finds the object it may see even behind many invisible matches.
func TestSearchFindsVisibleBehindInvisibleMatches(t *testing.T) {
	s := testServer(t)
	admin := loginTest(t, s)
	ctx := context.Background()
	var target int64
	for i := 0; i < 260; i++ {
		id, err := store.Insert(ctx, s.DB.SQL, "projects", store.Row{"name": fmt.Sprintf("needle-%03d", i), "slug": fmt.Sprintf("needle-%03d", i), "created_at": now(), "updated_at": now()})
		if err != nil {
			t.Fatal(err)
		}
		target = id
	}
	code, user, _ := call(t, s, "POST", "/api/users", store.Row{"username": "search-narrow", "password": "ReviewTest1234", "enabled": true}, admin, true)
	if code != 200 {
		t.Fatal(code, user)
	}
	if err := store.Update(ctx, s.DB.SQL, "users", store.Int(user["id"]), store.Row{"must_change_password": false}); err != nil {
		t.Fatal(err)
	}
	if code, body, _ := call(t, s, "POST", "/api/bindings", store.Row{"subject_id": user["id"], "role": "project_viewer", "scope_type": "project", "scope_id": target}, admin, true); code != 200 {
		t.Fatal(code, body)
	}
	_, _, narrow := call(t, s, "POST", "/api/auth/login", store.Row{"username": "search-narrow", "password": "ReviewTest1234"}, nil, true)
	code, result, _ := call(t, s, "GET", "/api/workspace/search?q=needle", nil, narrow, false)
	if code != 200 || !strings.Contains(store.JSON(result["items"]), "needle-259") {
		t.Fatalf("the visible project is found: %d %v", code, result)
	}
}

// OLD-ENV-02: a binding resolves the resource graph it was pinned with, even after links or versions change.
func TestBindingResolvesPinnedGraph(t *testing.T) {
	s := testServer(t)
	c := loginTest(t, s)
	ctx := context.Background()
	register := func(kind, name string, attrs store.Row, deps []any) store.Row {
		t.Helper()
		status, result, _ := call(t, s, "POST", "/api/resources", store.Row{"scope_type": "platform", "scope_id": 0, "type": kind, "name": name, "attributes": attrs, "dependency_ids": deps}, c, true)
		if status != 200 {
			t.Fatal(status, result)
		}
		return result
	}
	cluster := register("gauss_cluster", "pin-cluster", store.Row{"servers": "old-db:5432"}, nil)
	db := register("gauss_db", "pin-db", store.Row{"host": "old-db", "port": 5432, "database": "orders"}, []any{cluster["id"]})
	root, err := s.resource(ctx, store.Int(db["id"]))
	if err != nil {
		t.Fatal(err)
	}
	chain, err := catalogChain(ctx, s.DB.SQL, root, 0)
	if err != nil {
		t.Fatal(err)
	}
	pins := []any{store.Row{"resource_id": db["id"], "version": root["version"], "alias": "DB", "chain": chain}}
	before, err := s.bindingIndex(ctx, 0, pins)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.DB.Exec(ctx, "DELETE FROM resource_dependencies WHERE resource_id=$1", db["id"]); err != nil {
		t.Fatal(err)
	}
	after, err := s.bindingIndex(ctx, 0, pins)
	if err != nil {
		t.Fatal(err)
	}
	if store.JSON(before) != store.JSON(after) || !strings.Contains(store.JSON(after), "old-db:5432") {
		t.Fatalf("pinned graph drifted: %v → %v", before, after)
	}
}

// OLD-SEC-15: logged errors drop ciphertexts, DSN passwords and tokens.
func TestRedactError(t *testing.T) {
	got := redactError(fmt.Errorf("dial postgres://app:hunter2@db:5432/x failed; value enc:v2:QUJDREVG; header Bearer abc.def; token swrb_123456"))
	for _, leak := range []string{"hunter2", "QUJDREVG", "abc.def", "123456"} {
		if strings.Contains(got, leak) {
			t.Fatalf("leaked %q in %q", leak, got)
		}
	}
}

func TestClientIPHonoursOnlyTrustedProxies(t *testing.T) {
	var c config.Config
	c.Server.TrustedProxies = []string{"10.0.0.0/8", "192.168.1.5"}
	nets, err := c.TrustedProxyNets()
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{trustedProxies: nets}
	cases := []struct{ remote, forwarded, want string }{
		{"203.0.113.9:4000", "198.51.100.1", "203.0.113.9"},
		{"10.1.2.3:4000", "198.51.100.1", "198.51.100.1"},
		{"10.1.2.3:4000", "6.6.6.6, 198.51.100.1, 192.168.1.5", "198.51.100.1"},
		{"10.1.2.3:4000", "", "10.1.2.3"},
		{"10.1.2.3:4000", "garbage, 10.9.9.9", "10.9.9.9"},
	}
	for _, c := range cases {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = c.remote
		if c.forwarded != "" {
			r.Header.Set("X-Forwarded-For", c.forwarded)
		}
		if got := s.clientIP(r); got != c.want {
			t.Fatalf("%s via %q: %s, want %s", c.remote, c.forwarded, got, c.want)
		}
	}
	c.Server.TrustedProxies = []string{"not-an-ip"}
	if _, err := c.TrustedProxyNets(); err == nil {
		t.Fatal("invalid proxy entries are rejected")
	}
}

// Concurrent wrong passwords are counted as they arrive, so a burst cannot get more guesses than the limit.
func TestConcurrentLoginFailuresRespectTheLimit(t *testing.T) {
	s := testServer(t)
	limit := s.current().Security.MaxLoginFailures
	if limit <= 0 {
		t.Skip("lockout disabled in this configuration")
	}
	var wg sync.WaitGroup
	var guesses atomic.Int32
	for range limit * 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r := httptest.NewRequest("POST", "/api/auth/login", strings.NewReader(`{"username":"admin","password":"WrongFixture1234"}`))
			r.Header.Set("X-Requested-With", "XMLHttpRequest")
			w := httptest.NewRecorder()
			s.ServeHTTP(w, r)
			if w.Code == 401 {
				guesses.Add(1)
			}
		}()
	}
	wg.Wait()
	if n := int(guesses.Load()); n > limit {
		t.Fatalf("%d password checks ran, limit %d", n, limit)
	}
}

// Audit records past the configured retention are removed in batches and the purge itself is audited.
func TestAuditRetentionSweep(t *testing.T) {
	s := testServer(t)
	ctx := context.Background()
	for _, age := range []string{"400 days", "10 days"} {
		if _, err := s.DB.Exec(ctx, "INSERT INTO audit_logs(created_at,username,action,target,detail,ip) VALUES(CURRENT_TIMESTAMP-INTERVAL '"+age+"','fixture','user.update','1','','127.0.0.1')"); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.sweepAuditLogs(ctx); err != nil {
		t.Fatal(err)
	}
	if r, _ := s.DB.One(ctx, "SELECT COUNT(*) AS n FROM audit_logs WHERE username='fixture'"); store.Int(r["n"]) != 2 {
		t.Fatalf("retention 0 keeps everything: %v", r)
	}
	next := s.current()
	next.Security.AuditRetentionDays = 180
	s.settings.Store(&next)
	if err := s.sweepAuditLogs(ctx); err != nil {
		t.Fatal(err)
	}
	if r, _ := s.DB.One(ctx, "SELECT COUNT(*) AS n FROM audit_logs WHERE username='fixture'"); store.Int(r["n"]) != 1 {
		t.Fatalf("only the old record is removed: %v", r)
	}
	if r, _ := s.DB.One(ctx, "SELECT COUNT(*) AS n FROM audit_logs WHERE action='audit.purge'"); store.Int(r["n"]) != 1 {
		t.Fatalf("the purge is audited: %v", r)
	}
}
