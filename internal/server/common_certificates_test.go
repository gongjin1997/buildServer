package server

import (
	"encoding/base64"
	"fmt"
	"slices"
	"strings"
	"testing"

	"swr.local/swr-builder/internal/configxlsx"
	"swr.local/swr-builder/internal/delivery"
	"swr.local/swr-builder/internal/store"
)

func TestCommonCertificateKeysAndVersions(t *testing.T) {
	s, sid, _, admin, _ := deploymentFixture(t, false)
	ctx := t.Context()
	hit := func(method, path string, m store.Row, want int) store.Row {
		t.Helper()
		status, r, _ := call(t, s, method, path, m, admin, method != "GET")
		if status != want {
			t.Fatalf("%s %s status %d, want %d: %v", method, path, status, want, r["detail"])
		}
		return r
	}
	env := func(code string) int64 {
		return store.Int(hit("POST", "/api/environments", store.Row{"name": code, "code": code, "tier": "test"}, 200)["id"])
	}
	eid, other := env("cert-keys"), env("cert-isolation")
	base := fmt.Sprintf("/api/environments/%d", eid)
	list := base + "/certificates"
	otherList := fmt.Sprintf("/api/environments/%d/certificates", other)
	keys := strings.Fields("ca.pem cacerts client-key.pem client.pem dcs-redis-ca.crt gauss-ca.pem gaussForRedisCa.crt kafka.client.truststore.jks mqs-ca.pem te.pfx")
	read := func(p string) []any { return store.Array(hit("GET", p, nil, 200)["items"]) }
	for _, path := range []string{list, otherList} {
		var names []string
		for _, raw := range read(path) {
			r := store.Object(raw)
			names = append(names, store.String(r["common_key"]))
			if !store.Bool(r["pending_upload"]) || !store.Bool(r["is_common"]) || r["id"] != nil || r["version"] != nil || r["default_mount_path"] != commonCertificateDir {
				t.Fatalf("invalid pending slot %v", r)
			}
		}
		if !slices.Equal(keys, names) {
			t.Fatalf("common names %v", names)
		}
	}
	versions := func() int64 {
		r, e := s.DB.One(ctx, "SELECT COUNT(*) AS n FROM certificate_versions")
		if e != nil {
			t.Fatal(e)
		}
		return store.Int(r["n"])
	}
	initial := versions()
	if len(read(list+"?versioned_only=1")) != 0 {
		t.Fatal("a missing certificate is selectable")
	}
	workbook := func(params string) []configxlsx.Row {
		t.Helper()
		out := hit("GET", base+"/config-transfer/export?view=certificates"+params, nil, 200)
		data, e := base64.StdEncoding.DecodeString(store.String(out["content_base64"]))
		if e != nil {
			t.Fatal(e)
		}
		book, e := configxlsx.Read(data, "certificates", params != "")
		if e != nil {
			t.Fatal(e)
		}
		return book.Rows
	}
	defaults := workbook("")
	if len(defaults) != len(keys) {
		t.Fatal("workbook omitted a common key")
	}
	for _, r := range defaults {
		if r.Cells["归属"] != "公共证书" || r.Cells["操作"] != "参考" || r.Cells["版本"] != "" || !slices.Contains(keys, r.Cells["文件名"]) {
			t.Fatalf("pending certificate exported as material: %v", r.Cells)
		}
	}
	inputs := hit("GET", base+"/template-inputs", nil, 200)
	if !strings.Contains(store.JSON(inputs), commonCertificateDir+"/gaussForRedisCa.crt") {
		t.Fatal("template inputs missing shared file key")
	}
	service, e := s.service(ctx, sid)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.DB.Exec(ctx, "UPDATE namespaces SET environment_id=$1 WHERE id=$2", eid, service["namespace_id"]); e != nil {
		t.Fatal(e)
	}
	unit := fmt.Sprintf("%s/units/%d", base, sid)
	if len(read(fmt.Sprintf("%s?unit_id=%d", list, sid))) != 0 || len(store.Array(hit("GET", unit, nil, 200)["certificates"])) != 0 || versions() != initial {
		t.Fatal("empty slots created an effective mount or a file version")
	}

	const encoded = "ZmFrZS1jZXJ0aWZpY2F0ZS1mb3ItdGVzdA=="
	private := hit("POST", list, store.Row{"name": "ca.pem", "filename": "ca.pem", "content_base64": encoded, "is_common": false}, 200)
	if len(store.Array(hit("GET", unit, nil, 200)["certificates"])) != 0 {
		t.Fatal("private same-name file became shared")
	}
	upload := store.Row{"name": "ca.pem", "common_key": "ca.pem", "filename": "renamed.pem", "content_base64": encoded}
	statuses := make(chan int, 2)
	for range 2 {
		go func() { st, _, _ := call(t, s, "POST", list, upload, admin, true); statuses <- st }()
	}
	got := []int{<-statuses, <-statuses}
	slices.Sort(got)
	if !slices.Equal(got, []int{200, 409}) {
		t.Fatalf("concurrent first upload: %v", got)
	}
	matching := read(list + "?q=ca.pem")
	var common store.Row
	for _, raw := range matching {
		r := store.Object(raw)
		if r["common_key"] == "ca.pem" {
			common = r
		}
	}
	if common["id"] == nil || common["id"] == private["id"] || common["filename"] != "ca.pem" || !store.Bool(common["is_common"]) || store.Int(common["version"]) != 1 {
		t.Fatal("upload did not fill the shared key")
	}
	cid := store.Int(common["id"])
	path := fmt.Sprintf("%s/%d", list, cid)
	hit("POST", path+"/rotate", store.Row{"filename": "download-2.crt", "base_version": 1, "content_base64": encoded}, 200)
	hit("POST", path+"/rotate", store.Row{"filename": "ca.pem", "base_version": 1, "content_base64": encoded}, 409)
	if len(read(otherList+"?versioned_only=1")) != 0 {
		t.Fatal("version crossed environments")
	}
	if status, _, _ := call(t, s, "GET", fmt.Sprintf("%s/%d", otherList, cid), nil, admin, false); status != 404 {
		t.Fatal("foreign material accessible")
	}
	rec := hit("GET", unit, nil, 200)
	pins := store.Array(rec["certificates"])
	if len(pins) != 1 || !store.Bool(store.Object(pins[0])["is_common"]) || store.Int(store.Object(pins[0])["version"]) != 2 || store.Object(pins[0])["mount_path"] != commonCertificateDir+"/ca.pem" {
		t.Fatal("wrong inherited version or path")
	}
	if rows := read(fmt.Sprintf("%s?unit_id=%d", list, sid)); len(rows) != 1 || store.Int(store.Object(rows[0])["id"]) != cid {
		t.Fatal("unit list disagrees with effective mounts")
	}
	book := workbook(fmt.Sprintf("&unit_id=%d", sid))
	// The sheet names the certificate and its mount; it carries no version column.
	if len(book) != 1 || book[0].Cells["操作"] != "参考" || book[0].Cells["挂载路径"] != commonCertificateDir+"/ca.pem" {
		t.Fatal("export converted inheritance into a pin", book)
	}
	if _, versioned := book[0].Cells["版本"]; versioned {
		t.Fatal("certificate sheet still carries a version", book[0].Cells)
	}

	layers, e := s.certificateLayers(ctx, unitTarget{Environment: eid, Service: sid, Name: "qa-unit", App: store.Int(service["app_id"])})
	if e != nil {
		t.Fatal(e)
	}
	config, e := delivery.Resolve(layers, false)
	if e != nil {
		t.Fatal(e)
	}
	spec, e := fileMounts(delivery.Defaults.Spec, config)
	if e != nil {
		t.Fatal(e)
	}
	objects, e := delivery.Render(delivery.RenderInput{Name: "qa-unit", Namespace: "cert-qa", ServiceID: sid, Image: "example.test/image:1", Spec: spec, Profile: delivery.Defaults.Profile, Config: config})
	if e != nil {
		t.Fatal(e)
	}
	payload := store.JSON(objects)
	if !strings.Contains(payload, commonCertificateDir+"/ca.pem") || !strings.Contains(payload, "certificate_version_id") || strings.Contains(payload, encoded) {
		t.Fatal("render did not retain the shared mount and protected version reference")
	}
	hit("PUT", unit+"/certificates", store.Row{"base_version": rec["version"], "certificates": []any{store.Row{"certificate_id": cid, "version": 1, "mount_path": commonCertificateDir + "/ca.pem"}}}, 200)
	pins = store.Array(hit("GET", unit, nil, 200)["certificates"])
	// The unit's own reference takes precedence over the inherited common mount; like every mount it carries the
	// certificate's current file (the version sent by an older client is ignored).
	if len(pins) != 1 || store.Int(store.Object(pins[0])["version"]) != 2 || store.Bool(store.Object(pins[0])["is_common"]) {
		t.Fatal("explicit reference failed to take precedence", pins)
	}
	if r := hit("POST", path+"/content", nil, 200); r["filename"] != "ca.pem" || r["content_base64"] != encoded {
		t.Fatal("download did not preserve the canonical filename and uploaded bytes")
	}
	hit("POST", list, store.Row{"name": "te.pfx", "filename": "te.pfx", "content_base64": encoded}, 200)
	if filled := read(list + "?kind=pkcs12&versioned_only=1"); len(filled) != 1 || store.Object(filled[0])["common_key"] != "te.pfx" {
		t.Fatal("ordinary upload missed the predefined key")
	}
}

func TestCommonCertificateUpgradePreservesExistingFileOwnership(t *testing.T) {
	s := testServer(t)
	admin := loginTest(t, s)
	ctx := t.Context()
	status, env, _ := call(t, s, "POST", "/api/environments", store.Row{"name": "旧证书环境", "code": "cert-old", "tier": "test"}, admin, true)
	if status != 200 {
		t.Fatal(status)
	}
	base := fmt.Sprintf("/api/environments/%v/certificates", env["id"])
	// Recreate the pre-36 state, where is_common and the current version's
	// filename existed but no certificate could own a catalog key.
	upload := func(name, dir string, common bool) int64 {
		t.Helper()
		code, row, _ := call(t, s, "POST", base, store.Row{"name": name, "filename": "ca.pem", "default_mount_path": dir, "is_common": common, "content_base64": "bGVnYWN5LWZpeHR1cmU="}, admin, true)
		if code != 200 {
			t.Fatalf("certificate fixture %d", code)
		}
		id := store.Int(row["id"])
		if _, err := s.DB.Exec(ctx, "UPDATE certificates SET common_key=NULL WHERE id=$1", id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	private := upload("ca.pem", commonCertificateDir, false)
	shared := upload("现有根证书", commonCertificateDir, true)
	olderDuplicate := upload("其他已登记证书", commonCertificateDir, true)
	customPath := upload("专用路径", "/etc/example", true)
	ms, err := store.Migrations()
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range ms {
		if m.Version == 36 {
			for _, sql := range m.SQL {
				if strings.HasPrefix(sql, "UPDATE certificates SET common_key=") {
					if _, err = s.DB.Exec(ctx, sql); err != nil {
						t.Fatal(err)
					}
				}
			}
		}
	}
	for _, id := range []int64{private, shared, olderDuplicate, customPath} {
		r, err := s.DB.One(ctx, "SELECT c.common_key,c.is_common,v.number AS version FROM certificates c JOIN certificate_versions v ON v.id=c.current_version_id WHERE c.id=$1", id)
		if err != nil || store.Int(r["version"]) != 1 || (id == shared) != (r["common_key"] == "ca.pem") || (id != private) != store.Bool(r["is_common"]) {
			t.Fatalf("incorrect legacy link for %d", id)
		}
	}
}
