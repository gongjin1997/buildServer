package server

import (
	"context"
	"database/sql"
	"encoding/base64"
	"net/http"
	"strings"
	"testing"

	"swr.local/swr-builder/internal/store"
)

// An application's units use the artifact it published last; a unit adjusts its own copy and can follow again.
func TestUnitsFollowAppArtifactAndKeepOwnCopies(t *testing.T) {
	s, sid, _, admin, _ := deploymentFixture(t, false)
	ctx := context.Background()
	svc, err := s.service(ctx, sid)
	if err != nil {
		t.Fatal(err)
	}
	app := store.Int(svc["app_id"])
	draft := "/api/apps/" + store.String(app) + "/config-artifact-draft"
	unitDraft := "/api/services/" + store.String(sid) + "/config-artifact-draft"
	selection := "/api/services/" + store.String(sid) + "/config-artifact"
	hit := func(user *http.Cookie, method, path string, data store.Row, want int) store.Row {
		t.Helper()
		code, r, _ := call(t, s, method, path, data, user, true)
		if code != want {
			t.Fatalf("%s %s got %d, want %d (%v)", method, path, code, want, r["detail"])
		}
		return r
	}
	b64 := func(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }
	rev := func(d store.Row) store.Row {
		return store.Row{"base_version": d["version"], "template_version": d["template_version"]}
	}
	write := func(path string, d store.Row, files store.Row, want int) store.Row {
		m := rev(d)
		m["files"] = files
		return hit(admin, "PUT", path, m, want)
	}
	unit := func() store.Row {
		t.Helper()
		row, err := s.DB.One(ctx, "SELECT config_artifact_version_id,config_artifact_own,unit_version FROM services WHERE id=$1", sid)
		if err != nil {
			t.Fatal(err)
		}
		return row
	}
	if state := hit(admin, "GET", selection, nil, 200); state["mode"] != "follow" || state["artifact"] != nil {
		t.Fatal("新单元应跟随尚未发布配置制品的应用", state)
	}
	// Publishing needs no version: the platform names it and following units use it at once.
	first := write(draft, hit(admin, "GET", draft, nil, 200), store.Row{"config_global": b64("region=east\nendpoint=${API_HOST}\n"), "config_secret": b64("token=qa-unit-secret\n")}, 200)
	published := hit(admin, "POST", draft+"/publish", rev(first), 200)
	if published["version"] != "r1" || published["current"] != true || store.Int(unit()["config_artifact_version_id"]) != store.Int(published["id"]) {
		t.Fatal("发布未成为应用当前制品或单元未跟随", published, unit())
	}
	if again := hit(admin, "POST", draft+"/publish", rev(first), 200); again["id"] != published["id"] {
		t.Fatal("内容未变化的发布产生了新记录", again)
	}
	listed := hit(admin, "GET", "/api/apps/"+store.String(app)+"/config-artifacts", nil, 200)
	if store.Int(listed["total"]) != 1 || store.Object(store.Array(listed["items"])[0])["current"] != true {
		t.Fatal("发布历史未标记当前制品", listed)
	}
	// The unit adjusts its own copy, starting from what it uses now.
	start := hit(admin, "GET", unitDraft, nil, 200)
	if start["origin"] != "应用配置制品" || store.Int(start["template_version"]) != store.Int(published["id"]) {
		t.Fatal("单元编辑未从应用当前制品开始", start)
	}
	if strings.Contains(store.JSON(start), "qa-unit-secret") {
		t.Fatal("单元编辑返回了敏感原文")
	}
	saved := write(unitDraft, start, store.Row{"config_global": b64("region=west\nendpoint=${API_HOST}\n")}, 200)
	state := hit(admin, "GET", selection, nil, 200)
	own := store.Object(state["artifact"])
	if state["mode"] != "own" || own["version"] != "s"+store.String(sid)+".r1" || store.Int(own["service_id"]) != sid || store.Int(saved["template_version"]) != store.Int(own["id"]) {
		t.Fatal("单元保存未成为服务专属配置", state, saved)
	}
	if len(store.Array(state["history"])) != 1 || store.Int(store.Object(state["app_artifact"])["id"]) != store.Int(published["id"]) {
		t.Fatal("服务专属历史或应用当前制品缺失", state)
	}
	write(unitDraft, start, store.Row{}, 409)
	// The application publishes again: the unit keeps its own copy.
	second := write(draft, hit(admin, "GET", draft, nil, 200), store.Row{"config_global": b64("region=north\n")}, 200)
	next := hit(admin, "POST", draft+"/publish", rev(second), 200)
	if next["version"] != "r2" || store.Int(unit()["config_artifact_version_id"]) != store.Int(own["id"]) {
		t.Fatal("应用发布覆盖了服务专属配置", next, unit())
	}
	if listed := hit(admin, "GET", "/api/apps/"+store.String(app)+"/config-artifacts", nil, 200); store.Int(listed["total"]) != 2 {
		t.Fatal("应用发布历史混入了服务专属配置", listed)
	}
	// Sources belong to the application's or the unit's history.
	hit(admin, "GET", unitDraft+"?source=999999", nil, 400)
	hit(admin, "GET", unitDraft+"?source=template", nil, 200)
	// Following again takes the application's current artifact; an own copy can be restored from history.
	state = hit(admin, "PUT", selection, store.Row{"base_version": unit()["unit_version"], "mode": "follow"}, 200)
	if state["mode"] != "follow" || store.Int(unit()["config_artifact_version_id"]) != store.Int(next["id"]) || store.Bool(unit()["config_artifact_own"]) {
		t.Fatal("恢复跟随未改用应用当前制品", state, unit())
	}
	hit(admin, "PUT", selection, store.Row{"base_version": unit()["unit_version"], "config_artifact_version_id": own["id"]}, 200)
	if row := unit(); !store.Bool(row["config_artifact_own"]) || store.Int(row["config_artifact_version_id"]) != store.Int(own["id"]) {
		t.Fatal("恢复服务专属历史失败", row)
	}
	hit(admin, "PUT", selection, store.Row{"base_version": unit()["unit_version"], "mode": "pinned"}, 400)
	// A unit added later follows the application's current artifact.
	err = s.DB.Tx(ctx, func(tx *sql.Tx) error {
		id, err := store.Insert(ctx, tx, "services", store.Row{"name": "late-unit", "project_id": svc["project_id"], "app_id": app, "namespace_id": svc["namespace_id"], "created_at": now(), "updated_at": now()})
		if err != nil {
			return err
		}
		if err = followAppArtifact(ctx, tx, id); err != nil {
			return err
		}
		row, err := store.One(ctx, tx, "SELECT config_artifact_version_id FROM services WHERE id=$1", id)
		if err == nil && store.Int(row["config_artifact_version_id"]) != store.Int(next["id"]) {
			t.Error("新单元未跟随应用当前制品", row)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}
