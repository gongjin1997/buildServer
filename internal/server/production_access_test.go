package server

import (
	"fmt"
	"testing"

	"swr.local/swr-builder/internal/access"
	"swr.local/swr-builder/internal/store"
)

func TestProductionActionsUseTargetAndScope(t *testing.T) {
	f := newWorkspaceListFixture(t)
	live, other, dev := f.scope("prod-a"), f.scope("prod-b"), f.scope("dev")
	for _, c := range []workspaceListScope{live, other} {
		f.update("environments", c.environment, store.Row{"tier": "prod"})
		f.update("namespaces", c.namespace, store.Row{"tier": "prod"})
	}
	operator := f.user("env-operator")
	f.grant(operator, "global", 0, "environment.config", "service.deploy", "service.operate", "service.rollback", "secret.view", "app.view", "build.run")
	request := func(method, path string, body store.Row) (int, store.Row) {
		t.Helper()
		code, result, _ := call(t, f.s, method, path, body, operator.cookie, true)
		return code, result
	}
	serviceActions := func(c workspaceListScope, deploy, operate, rollback bool) {
		t.Helper()
		code, row := request("GET", fmt.Sprintf("/api/services/%d", c.service), nil)
		perms := store.Object(row["permissions"])
		if code != 200 || store.Bool(perms["service.deploy"]) != deploy || store.Bool(perms["service.operate"]) != operate || store.Bool(perms["service.rollback"]) != rollback {
			t.Fatalf("unit %d, HTTP %d: %v", c.service, code, perms)
		}
		for kind, allowed := range map[string]bool{"deployments": deploy, "restart": operate, "rollback": rollback} {
			code, _ := request("POST", fmt.Sprintf("/api/services/%d/%s", c.service, kind), store.Row{})
			// An authorized caller reaches idempotency validation; a denied operation ends in authorization.
			if (allowed && code != 400) || (!allowed && code != 403) {
				t.Fatalf("%d %s: %d", c.service, kind, code)
			}
		}
	}
	// Without a production grant a production unit is not even visible, and every action on it is refused.
	hidden := func(c workspaceListScope) {
		t.Helper()
		if code, _ := request("GET", fmt.Sprintf("/api/services/%d", c.service), nil); code != 404 {
			t.Fatalf("unit %d must stay hidden: %d", c.service, code)
		}
		for _, kind := range []string{"deployments", "restart", "rollback"} {
			if code, _ := request("POST", fmt.Sprintf("/api/services/%d/%s", c.service, kind), store.Row{}); code != 403 && code != 404 {
				t.Fatalf("%d %s: %d", c.service, kind, code)
			}
		}
	}
	serviceActions(dev, true, true, true)
	hidden(live)
	f.grant(operator, "namespace", live.namespace, "production.deploy")
	serviceActions(live, true, false, false)
	hidden(other)
	f.grant(operator, "namespace", live.namespace, "production.rollback")
	serviceActions(live, true, false, true)
	for _, c := range []workspaceListScope{live, dev} {
		// Test promoting a test environment as well as downgrading a production environment.
		tier := "prod"
		if c == live {
			tier = "test"
		}
		code, _ := request("PUT", fmt.Sprintf("/api/environments/%d", c.environment), store.Row{"name": "tier change", "base_version": 1, "tier": tier})
		if code != 403 {
			t.Fatalf("changing %s boundary: %d", tier, code)
		}
	}
	f.update("apps", live.app, store.Row{"build_profile": "erp"})
	target := fmt.Sprintf("/api/apps/%d/build-targets?environment_id=%d", live.app, live.environment)
	if code, _ := request("GET", target, nil); code != 403 {
		t.Fatalf("production build target: %d", code)
	}
	f.grant(operator, "project", live.project, "production.build")
	if code, _ := request("GET", target, nil); code != 200 {
		t.Fatalf("authorized build target: %d", code)
	}
	run := store.Row{"project_id": live.project, "environment_id": live.environment}
	u, err := f.s.get(t.Context(), "users", operator.id)
	if err != nil {
		t.Fatal(err)
	}
	p, err := access.Load(t.Context(), f.s.DB, u)
	if err != nil {
		t.Fatal(err)
	}
	f.grant(operator, "namespace", live.namespace, "service.create", "production.config")
	operatorPermissions, err := access.Load(t.Context(), f.s.DB, u)
	if err != nil || !operatorPermissions.In("namespace", live.namespace, "service.create") || operatorPermissions.Any("environment.config") {
		t.Fatal("production registration must retain its scoped operational grant", err)
	}
	if !buildPermission(p, run, "build.run") || buildPermission(p, store.Row{"project_id": dev.project, "environment_id": live.environment}, "build.run") {
		t.Fatal("production build permission escaped its project")
	}
	pending := store.Row{"created_by": operator.id, "namespace_id": live.namespace, "kind": "deploy", "environment": "prod"}
	if err := f.s.releaseSubmitterAuthorized(t.Context(), pending); err != nil {
		t.Fatal(err)
	}
	config := f.user("prod-config")
	f.grant(config, "global", 0, "environment.config", "cluster.manage", "secret.view")
	for _, trial := range []struct {
		scope workspaceListScope
		want  int
	}{{live, 403}, {dev, 403}} {
		code, r, _ := call(t, f.s, "GET", fmt.Sprintf("/api/environments/%d/migration-review", trial.scope.environment), nil, config.cookie, false)
		if code != trial.want {
			t.Fatal("environment access", code, r)
		}
	}
	f.grant(config, "global", 0, "production.config")
	code, _, _ := call(t, f.s, "GET", fmt.Sprintf("/api/environments/%d/migration-review", live.environment), nil, config.cookie, false)
	if code != 403 {
		t.Fatal("production configuration requires platform administrator", code)
	}
	cfgUser, err := f.s.get(t.Context(), "users", config.id)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := access.Load(t.Context(), f.s.DB, cfgUser)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.In("environment", live.environment, "secret.view") || cfg.In("environment", dev.environment, "secret.view") {
		t.Fatal("production config grant revealed a sensitive value")
	}
	f.grant(config, "global", 0, "production.secret")
	cfg, err = access.Load(t.Context(), f.s.DB, cfgUser)
	if err != nil || cfg.In("environment", live.environment, "secret.view") {
		t.Fatal("production sensitive access", err)
	}
	// Production review is independently grantable. Only the matching scope may decide.
	f.grant(operator, "global", 0, "deploy.approve")
	f.grant(operator, "namespace", live.namespace, "production.approve")
	release := f.deployment(live, store.Row{"status": "pending_approval", "environment": "prod"})
	explicit := f.deployment(live, store.Row{"status": "pending_approval", "environment": "prod", "policy_snapshot": `{"require_admin_approval":true}`})
	foreign := f.deployment(other, store.Row{"status": "pending_approval", "environment": "prod"})
	own := f.deployment(live, store.Row{"status": "pending_approval", "created_by": operator.id, "environment": "prod"})
	for id, status := range map[int64]int{own: 403, foreign: 403, explicit: 403, release: 200} {
		code, item := request("POST", fmt.Sprintf("/api/deployments/%d/approve", id), store.Row{"comment": "已核验"})
		if code != status {
			t.Fatalf("review %d: %d %v", id, code, item)
		}
	}
	d, err := f.s.DB.One(t.Context(), "SELECT * FROM deployments WHERE id=$1", release)
	if err != nil {
		t.Fatal(err)
	}
	ns, err := f.s.get(t.Context(), "namespaces", live.namespace)
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := f.s.validApprovals(t.Context(), d, ns); err != nil || !ok {
		t.Fatal("valid production review", ok, err)
	}
	if _, err := f.s.DB.Exec(t.Context(), "UPDATE role_bindings SET revoked_at=CURRENT_TIMESTAMP WHERE subject_id=$1 AND scope_type='namespace' AND scope_id=$2", operator.id, live.namespace); err != nil {
		t.Fatal(err)
	}
	if err := f.s.releaseSubmitterAuthorized(t.Context(), pending); err == nil {
		t.Fatal("continued production dispatch after revocation")
	}
	if ok, err := f.s.validApprovals(t.Context(), d, ns); err != nil || ok {
		t.Fatal("worker accepted a revoked production review", ok, err)
	}
}

func TestCCEUpgradeKeepsUnitsPendingVerification(t *testing.T) {
	f := newWorkspaceListFixture(t)
	c := f.scope("ledger")
	f.update("services", c.service, store.Row{"lifecycle_mode": "inventory", "unit_attributes": `{"containerType":"CaE","serviceCode":"erp","appId":"unchanged"}`})
	migrations, err := store.Migrations()
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range migrations {
		if m.Version == 37 {
			for _, stmt := range m.SQL {
				if _, err := f.s.DB.Exec(t.Context(), stmt); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	row, err := f.s.get(t.Context(), "services", c.service)
	if err != nil {
		t.Fatal(err)
	}
	attrs := store.Object(row["unit_attributes"])
	if row["lifecycle_mode"] != lifecycleDraft || attrs["containerType"] != "cce" || attrs["serviceCode"] != "erp" || attrs["appId"] != "unchanged" || unitReleaseBlock(row) == nil {
		t.Fatal(row)
	}
	if _, err := nativeArchitectureCells(map[string]string{"containerType": "cae"}); err == nil {
		t.Fatal("unsupported architecture workbook accepted")
	}
}
