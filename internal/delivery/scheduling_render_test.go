package delivery

import (
	"testing"

	"swr.local/swr-builder/internal/store"
)

// OLD-REL-10: spreading is a preference by default; a required anti-affinity replaces one instance at a time so a
// rollout cannot deadlock on a pool with exactly as many nodes as replicas.
func TestSchedulingRulesDoNotDeadlockRollouts(t *testing.T) {
	render := func(scheduling store.Row) store.Row {
		t.Helper()
		profile := Merge(Defaults.Profile, store.Row{"scheduling": scheduling})
		objects, err := Render(RenderInput{Name: "orders", Namespace: "ns", Image: "registry.invalid/app:1", Spec: Defaults.Spec, Profile: profile})
		if err != nil {
			t.Fatal(err)
		}
		for _, o := range objects {
			if IsWorkload(o["kind"]) {
				return o
			}
		}
		t.Fatal("no workload")
		return nil
	}
	pod := func(w store.Row) store.Row {
		return store.Object(store.Object(store.Object(w["spec"])["template"])["spec"])
	}
	w := render(store.Row{})
	anti := store.Object(store.Object(pod(w)["affinity"])["podAntiAffinity"])
	if len(store.Array(anti["preferredDuringSchedulingIgnoredDuringExecution"])) != 1 || anti["requiredDuringSchedulingIgnoredDuringExecution"] != nil {
		t.Fatalf("default anti-affinity is a preference: %v", anti)
	}
	if spread := store.Object(store.Array(pod(w)["topologySpreadConstraints"])[0]); spread["whenUnsatisfiable"] != "ScheduleAnyway" {
		t.Fatalf("default zone spread does not block scheduling: %v", spread)
	}
	if store.Object(store.Object(w["spec"])["strategy"])["rollingUpdate"] != nil {
		t.Fatal("a soft rule keeps the default rolling update")
	}
	w = render(store.Row{"anti_affinity_mode": "required", "zone_spread_mode": "required"})
	anti = store.Object(store.Object(pod(w)["affinity"])["podAntiAffinity"])
	if len(store.Array(anti["requiredDuringSchedulingIgnoredDuringExecution"])) != 1 {
		t.Fatalf("required anti-affinity: %v", anti)
	}
	rolling := store.Object(store.Object(store.Object(w["spec"])["strategy"])["rollingUpdate"])
	if store.Int(rolling["maxSurge"]) != 0 || store.Int(rolling["maxUnavailable"]) != 1 || rolling["maxSurge"] == nil {
		t.Fatalf("required anti-affinity replaces one instance at a time: %v", rolling)
	}
	if spread := store.Object(store.Array(pod(w)["topologySpreadConstraints"])[0]); spread["whenUnsatisfiable"] != "DoNotSchedule" {
		t.Fatalf("required zone spread: %v", spread)
	}
	if w = render(store.Row{"anti_affinity": false, "zone_spread": false}); pod(w)["affinity"] != nil || pod(w)["topologySpreadConstraints"] != nil {
		t.Fatal("switched-off rules render nothing")
	}
}

// OLD-REL-15: a DaemonSet that matches no node fails fast, and progress has a readable summary.
func TestRolloutFailureAndSummary(t *testing.T) {
	ds := store.Row{"kind": "DaemonSet", "metadata": store.Row{"generation": 2}, "status": store.Row{"observedGeneration": 2, "desiredNumberScheduled": 0}}
	if RolloutFailure(ds) == "" {
		t.Fatal("a DaemonSet without schedulable nodes fails fast")
	}
	ds["status"] = store.Row{"observedGeneration": 1, "desiredNumberScheduled": 0}
	if RolloutFailure(ds) != "" {
		t.Fatal("an unobserved generation is not judged")
	}
	dep := store.Row{"kind": "Deployment", "spec": store.Row{"replicas": 2}, "status": store.Row{"updatedReplicas": 1, "readyReplicas": 1, "availableReplicas": 1}}
	if got := RolloutSummary(dep); got != "期望 2，已更新 1，就绪 1，可用 1" {
		t.Fatalf("summary: %q", got)
	}
}
