package server

import (
	"context"
	"strings"
	"testing"

	"swr.local/swr-builder/internal/configartifact"
	"swr.local/swr-builder/internal/delivery"
	"swr.local/swr-builder/internal/store"
)

// Comments that earlier releases wrote with the retired product name are rewritten in the editable copies; the
// properties stay as they are.
func TestRetiredNameLeavesArtifactCopies(t *testing.T) {
	ctx := context.Background()
	s := testServer(t)
	files := map[string][]byte{
		"config_global": []byte("# 口令、令牌与密钥类属性在 config_secret 中按 ABC 敏感键引用。\nserver.port=8080\n# 普通注释 ABC 保留\n"),
		"config_secret": []byte("# 平台默认配置制品（config_secret）：口令、令牌与密钥按 ABC 敏感键引用，值只在各环境的敏感配置中维护。\n"),
	}
	pack, err := configartifact.FromFiles(files, "template")
	if err != nil {
		t.Fatal(err)
	}
	cipher, err := s.Box.Encrypt(store.JSON(pack))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.DB.Exec(ctx, "UPDATE config_artifact_template SET content_encrypted=$1 WHERE id=1", cipher); err != nil {
		t.Fatal(err)
	}
	before, _ := s.DB.One(ctx, "SELECT version FROM config_artifact_template WHERE id=1")
	if err = s.retireNameInArtifactCopies(ctx); err != nil {
		t.Fatal(err)
	}
	row, err := s.DB.One(ctx, "SELECT version,content_encrypted FROM config_artifact_template WHERE id=1")
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.decodeDraftPack(row["content_encrypted"])
	if err != nil {
		t.Fatal(err)
	}
	global, secret := string(got.Sources["config_global"]), string(got.Sources["config_secret"])
	if !strings.Contains(global, "中按敏感键引用。") || !strings.Contains(secret, "口令、令牌与密钥按敏感键引用，") || strings.Contains(global+secret, "按 ABC") {
		t.Fatal("comment lines naming the retired product must be rewritten", global, secret)
	}
	if !strings.Contains(global, "# 普通注释 ABC 保留") || got.Global["server.port"] != "8080" || store.Int(row["version"]) != store.Int(before["version"])+1 {
		t.Fatal("other text and the properties must stay", global, got.Global, row["version"])
	}
	// A second start changes nothing.
	if err = s.retireNameInArtifactCopies(ctx); err != nil {
		t.Fatal(err)
	}
	if again, _ := s.DB.One(ctx, "SELECT version FROM config_artifact_template WHERE id=1"); store.Int(again["version"]) != store.Int(row["version"]) {
		t.Fatal("the rewrite runs once", again)
	}
}

// A specification stored with the standard layout's former name still renders as the standard layout.
func TestStandardLayoutKeepsItsFormerName(t *testing.T) {
	former := string([]byte{0x78, 0x61, 0x63}) // the layout's name before 2026-12
	spec := store.Row{"layout": former}
	if !delivery.IsStandardLayout(spec) || delivery.Layout(spec) != delivery.LayoutStandard {
		t.Fatal("the former name must read as the standard layout")
	}
	normalized, err := delivery.NormalizeSpec(store.Row{"layout": former})
	if err != nil || normalized["layout"] != delivery.LayoutStandard {
		t.Fatal("a normalized specification carries the current name", normalized, err)
	}
	if _, err = delivery.NormalizeSpec(store.Row{"layout": "other"}); err == nil {
		t.Fatal("an unknown layout is still rejected")
	}
	if !levelsSnapshot(store.Row{"config_policy": "anything"}) || levelsSnapshot(store.Row{}) {
		t.Fatal("any recorded policy marks a release record of the configuration levels")
	}
}

// 2026-12-03：配置不再有锁定。第 50 版迁移把已锁定的环境配置行与结构参数解锁。
func TestConfigurationWithoutLocksMigration(t *testing.T) {
	ctx := context.Background()
	s := testServer(t)
	c := loginTest(t, s)
	status, env, _ := call(t, s, "POST", "/api/environments", store.Row{"code": "nolock", "name": "无锁定", "tier": "test"}, c, true)
	if status != 200 {
		t.Fatal(status, env)
	}
	row, err := s.DB.One(ctx, "SELECT MIN(id) AS id FROM environment_catalog WHERE environment_id=$1 AND deleted_at IS NULL", env["id"])
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.DB.Exec(ctx, "UPDATE environment_catalog SET locked=TRUE WHERE id=$1", row["id"]); err != nil {
		t.Fatal(err)
	}
	if _, err = store.Insert(ctx, s.DB.SQL, "parameter_sets", store.Row{"scope_type": "platform", "scope_id": 0, "version": 1, "inherit_enabled": false, "updated_at": now(),
		"entries": `[{"key":"replicas","locked":true,"value":2}]`}); err != nil {
		t.Fatal(err)
	}
	migrations, err := store.Migrations()
	if err != nil {
		t.Fatal(err)
	}
	var unlock *store.Migration
	for i := range migrations {
		if migrations[i].Version == 50 {
			unlock = &migrations[i]
		}
	}
	if unlock == nil || unlock.Name != "configuration-without-locks" {
		t.Fatal("migration 50 is the lock removal", unlock)
	}
	for _, statement := range unlock.SQL {
		if _, err = s.DB.Exec(ctx, statement); err != nil {
			t.Fatal(statement, err)
		}
	}
	if locked, _ := s.DB.One(ctx, "SELECT COUNT(*) AS n FROM environment_catalog WHERE locked=TRUE"); store.Int(locked["n"]) != 0 {
		t.Fatal("every configuration row must be unlocked", locked)
	}
	if set, _ := s.DB.One(ctx, "SELECT entries FROM parameter_sets WHERE scope_type='platform' AND scope_id=0"); set["entries"] != `[{"key":"replicas","locked":false,"value":2}]` {
		t.Fatal("parameter entries must be unlocked", set)
	}
}
