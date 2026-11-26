package server

import (
	"context"
	"strings"
	"swr.local/swr-builder/internal/delivery"
	"swr.local/swr-builder/internal/store"
	"testing"
)

func TestResourceReferencesAndIngress(t *testing.T) {
	s, serviceID, _, _, _ := deploymentFixture(t, false)
	ctx := context.Background()
	insert := func(kind, alias string, attrs store.Row) int64 {
		t.Helper()
		id, e := store.Insert(ctx, s.DB.SQL, "resources", store.Row{"name": kind, "type": kind, "scope_type": "platform", "scope_id": 0, "created_at": now(), "updated_at": now()})
		if e != nil {
			t.Fatal(e)
		}
		vid, e := store.Insert(ctx, s.DB.SQL, "resource_versions", store.Row{"resource_id": id, "number": 1, "attributes": store.JSON(attrs), "checksum": "fixture", "created_at": now()})
		if e != nil {
			t.Fatal(e)
		}
		if e = store.Update(ctx, s.DB.SQL, "resources", id, store.Row{"current_version_id": vid}); e != nil {
			t.Fatal(e)
		}
		_, e = s.DB.Exec(ctx, "INSERT INTO service_resource_bindings(resource_id,service_id,alias,created_at) VALUES($1,$2,$3,CURRENT_TIMESTAMP)", id, serviceID, alias)
		if e != nil {
			t.Fatal(e)
		}
		return id
	}
	password, _ := s.Box.Encrypt("private-fixture-value")
	insert("redis", "CACHE", store.Row{"host": "cache.invalid", "password": password})
	index, e := s.bindingIndex(ctx, serviceID, nil)
	if e != nil {
		t.Fatal(e)
	}
	if value, e := s.referenceString("redis://${CACHE.host}", index, false); e != nil || value != "redis://cache.invalid" {
		t.Fatal(value, e)
	}
	if _, e := s.referenceString("${CACHE.password}", index, false); e == nil {
		t.Fatal("普通配置不能读取敏感属性")
	}
	if value, e := s.referenceString("${user.home}", index, false); e != nil || value != "${user.home}" {
		t.Fatal(value, e)
	}
	text, _ := s.Box.Encrypt("credential=${CACHE.password}")
	result := store.Row{"secret_env": []any{store.Row{"key": "TOKEN", "ciphertext": text}}}
	if e = s.resolveReferences(ctx, serviceID, nil, result); e != nil {
		t.Fatal(e)
	}
	if strings.Contains(store.JSON(result), "private-fixture-value") {
		t.Fatal("快照不能包含明文敏感属性")
	}
	entry := store.Object(store.Array(result["secret_env"])[0])
	if value, e := s.secretValue(ctx, entry); e != nil || value != "credential=private-fixture-value" {
		t.Fatal(value, e)
	}
	if strings.Contains(store.JSON(delivery.PublicEffective(result)), "binding_ref") {
		t.Fatal("公开接口不能返回引用索引")
	}
	insert("elb", "LB", store.Row{"instance_id": "test-lb-001", "port": 443, "elb_class": "performance", "ingress_class": "cce"})
	insert("elb_certificate", "CERT", store.Row{"instance_id": "test-cert-001"})
	svc, e := s.service(ctx, serviceID)
	if e != nil {
		t.Fatal(e)
	}
	ns, e := s.get(ctx, "namespaces", store.Int(svc["namespace_id"]))
	if e != nil {
		t.Fatal(e)
	}
	entry, pins, e := s.ingressEntry(ctx, svc, ns, store.Row{})
	if e != nil || entry["elb_id"] != "test-lb-001" || len(pins) != 2 {
		t.Fatal(entry, pins, e)
	}
	profile := delivery.Merge(delivery.Defaults.Profile, store.Row{"ingress_entry": entry})
	spec := delivery.Merge(delivery.Defaults.Spec, store.Row{"ingress": store.Row{"enabled": true}})
	objects, e := delivery.Render(delivery.RenderInput{Name: "orders", Namespace: "test", ServiceID: serviceID, Image: "test/app:1", Spec: spec, Profile: profile, Config: store.Row{}})
	if e != nil {
		t.Fatal(e)
	}
	for _, o := range objects {
		if o["kind"] == "Ingress" {
			ann := store.Object(store.Object(o["metadata"])["annotations"])
			if ann["kubernetes.io/elb.id"] != "test-lb-001" || ann["kubernetes.io/elb.tls-certificate-ids"] != "test-cert-001" {
				t.Fatal(ann)
			}
		}
		if o["kind"] == "Deployment" {
			pod := store.Object(store.Object(store.Object(o["spec"])["template"])["spec"])
			if pod["affinity"] == nil {
				t.Fatal("缺少档案中的反亲和策略")
			}
		}
	}
}
