package server

import (
	"strings"
	"testing"

	"swr.local/swr-builder/internal/delivery"
	"swr.local/swr-builder/internal/store"
)

func TestFinalWorkloadLinks(t *testing.T) {
	input := delivery.RenderInput{Name: "orders", Namespace: "test", Image: "orders:1", Profile: delivery.Defaults.Profile, Spec: store.Row{
		"service": store.Row{"enabled": true}, "ingress": store.Row{"enabled": true}, "hpa": store.Row{"enabled": true},
	}}
	for _, tt := range []struct {
		name string
		edit func(service, ingress, workload, hpa store.Row) []store.Row
		want string
	}{
		{"declared numeric backend without containerPort", nil, ""},
		{"Pod labels", func(s, _, _, _ store.Row) []store.Row {
			s["selector"] = store.Row{"app": "wrong"}
			return nil
		}, "spec.selector"},
		{"named Service backend", func(s, i, _, _ store.Row) []store.Row {
			i["defaultBackend"] = store.Row{"service": store.Row{"name": "orders-service", "port": store.Row{"name": "http"}}}
			return nil
		}, ""},
		{"defaultBackend wrong port", func(_, i, _, _ store.Row) []store.Row {
			i["defaultBackend"] = store.Row{"service": store.Row{"name": "orders-service", "port": store.Row{"number": 9080}}}
			return nil
		}, "spec.defaultBackend.service.port"},
		{"quoted numeric backend", func(_, i, _, _ store.Row) []store.Row {
			i["defaultBackend"] = store.Row{"service": store.Row{"name": "orders-service", "port": store.Row{"number": "8080"}}}
			return nil
		}, "spec.defaultBackend.service.port"},
		{"fractional numeric backend", func(_, i, _, _ store.Row) []store.Row {
			i["defaultBackend"] = store.Row{"service": store.Row{"name": "orders-service", "port": store.Row{"number": 8080.5}}}
			return nil
		}, "spec.defaultBackend.service.port"},
		{"path wrong service", func(_, i, _, _ store.Row) []store.Row {
			path := store.Object(store.Array(store.Object(store.Object(store.Array(i["rules"])[0])["http"])["paths"])[0])
			store.Object(store.Object(path["backend"])["service"])["name"] = "missing"
			return nil
		}, "spec.rules[0].http.paths[0].backend.service.name"},
		{"missing named Pod port", func(s, _, _, _ store.Row) []store.Row {
			store.Object(store.Array(s["ports"])[0])["targetPort"] = "web"
			return nil
		}, "spec.ports[0].targetPort"},
		{"matching native sidecar port", func(s, _, w, _ store.Row) []store.Row {
			store.Object(store.Array(s["ports"])[0])["targetPort"] = "web"
			podSpec(w)["initContainers"] = []any{store.Row{"name": "proxy", "restartPolicy": "Always", "ports": []any{store.Row{"name": "web", "containerPort": 8090}}}}
			return nil
		}, ""},
		{"wrong port protocol", func(s, _, w, _ store.Row) []store.Row {
			store.Object(store.Array(s["ports"])[0])["targetPort"] = "web"
			store.Object(store.Array(podSpec(w)["containers"])[0])["ports"] = []any{store.Row{"name": "web", "containerPort": 8090, "protocol": "UDP"}}
			return nil
		}, "TCP 命名端口"},
		{"other API group", func(_, _, _, h store.Row) []store.Row {
			store.Object(store.Object(h["spec"])["scaleTargetRef"])["apiVersion"] = "unrelated/v1"
			return nil
		}, "scaleTargetRef"},
		{"overlapping HPA", func(_, _, _, h store.Row) []store.Row {
			extra := store.Clone(h)
			store.Object(extra["metadata"])["name"] = "other"
			return []store.Row{extra}
		}, "同时控制"},
		{"inverted HPA bounds", func(_, _, _, h store.Row) []store.Row {
			store.Object(h["spec"])["minReplicas"] = 7
			return nil
		}, "副本范围"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			objects, err := delivery.Render(input)
			if err != nil {
				t.Fatal(err)
			}
			byKind := map[string]store.Row{}
			for _, o := range objects {
				byKind[store.String(o["kind"])] = o
			}
			w := byKind["Deployment"]
			store.Object(w["spec"])["replicas"] = 5 // A patch or native takeover can add this after generation.
			if tt.edit != nil {
				objects = append(objects, tt.edit(store.Object(byKind["Service"]["spec"]), store.Object(byKind["Ingress"]["spec"]), w, byKind["HorizontalPodAutoscaler"])...)
			}
			key := objectKey(w)
			trace := delivery.WorkloadSources{key: {{"path": "spec.replicas"}, {"path": "metadata.name"}}}
			err = reconcileWorkloadLinks(input, objects, trace)
			if tt.want == "" {
				if err != nil || store.Object(w["spec"])["replicas"] != nil || len(trace[key]) != 1 || trace[key][0]["path"] != "metadata.name" {
					t.Fatalf("unexpected result for HPA-controlled object: %v, %v", err, trace[key])
				}
			} else if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("wanted field %q, got %v", tt.want, err)
			}
		})
	}
}
