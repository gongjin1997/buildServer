package server

import (
	"context"
	"swr.local/swr-builder/internal/store"
	"testing"
)

func TestNamespaceUsesPinnedPresetProfile(t *testing.T) {
	s, svc, _, _, _ := deploymentFixture(t, false)
	ctx := context.Background()
	service, e := s.service(ctx, svc)
	if e != nil {
		t.Fatal(e)
	}
	preset, e := store.Insert(ctx, s.DB.SQL, "environment_presets", store.Row{"name": "profile-fixture", "version": 2, "default_config_sets": "[]", "required_resources": "[]", "profile_template": `{"defaults":{"replicas":9}}`, "created_at": now(), "updated_at": now()})
	if e != nil {
		t.Fatal(e)
	}
	_, e = store.Insert(ctx, s.DB.SQL, "preset_versions", store.Row{"preset_id": preset, "number": 1, "snapshot": `{"profile_template":{"defaults":{"replicas":2}}}`, "created_at": now()})
	if e != nil {
		t.Fatal(e)
	}
	env, e := store.Insert(ctx, s.DB.SQL, "environments", store.Row{"code": "PINNED", "name": "固定预置测试", "tier": "test", "preset_id": preset, "preset_version": 1, "created_at": now(), "updated_at": now()})
	if e != nil {
		t.Fatal(e)
	}
	nid := store.Int(service["namespace_id"])
	if e = store.Update(ctx, s.DB.SQL, "namespaces", nid, store.Row{"environment_id": env}); e != nil {
		t.Fatal(e)
	}
	profile, e := s.initialProfile(ctx, nid)
	if e != nil || store.Int(store.Object(profile["defaults"])["replicas"]) != 2 {
		t.Fatal("不能随新版预置漂移", profile, e)
	}
	// An environment namespace starts from XAC's profile (delivery.XACProfile).
	if store.Object(profile["naming"])["deployment"] != "{base}" || store.Object(profile["log"])["mount_path"] != "/applog" {
		t.Fatal("基础档案字段丢失")
	}
}
