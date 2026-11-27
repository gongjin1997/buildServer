package delivery

import (
	"context"
	"errors"
	"strings"
	"testing"

	"swr.local/swr-builder/internal/store"
)

func TestRolloutReadyAndFailure(t *testing.T) {
	// Deployment with omitted spec.replicas defaults to 1.
	omittedZero := store.Row{
		"kind":     "Deployment",
		"metadata": store.Row{"generation": int64(2)},
		"spec":     store.Row{},
		"status":   store.Row{"observedGeneration": int64(2), "updatedReplicas": int64(0), "availableReplicas": int64(0), "replicas": int64(0)},
	}
	if RolloutReady(omittedZero) {
		t.Fatal("expected Deployment with omitted replicas and 0 ready to be NOT ready")
	}
	omittedOne := store.Row{
		"kind":     "Deployment",
		"metadata": store.Row{"generation": int64(2)},
		"spec":     store.Row{},
		"status":   store.Row{"observedGeneration": int64(2), "updatedReplicas": int64(1), "availableReplicas": int64(1), "replicas": int64(1)},
	}
	if !RolloutReady(omittedOne) {
		t.Fatal("expected Deployment with omitted replicas and 1 ready to be ready")
	}

	// DaemonSet with numberUnavailable > 0 must NOT be ready.
	ds := store.Row{
		"kind":     "DaemonSet",
		"metadata": store.Row{"generation": int64(3)},
		"status": store.Row{
			"observedGeneration":     int64(3),
			"desiredNumberScheduled": int64(3),
			"updatedNumberScheduled": int64(3),
			"numberReady":            int64(3),
			"numberAvailable":        int64(3),
			"numberUnavailable":      int64(1),
			"numberMisscheduled":     int64(0),
		},
	}
	if RolloutReady(ds) {
		t.Fatal("expected DaemonSet with numberUnavailable > 0 to be NOT ready")
	}

	// RolloutFailure fast-fails on ProgressDeadlineExceeded and ReplicaFailure when generation matches.
	timedOut := store.Row{
		"kind":     "Deployment",
		"metadata": store.Row{"generation": int64(4)},
		"status": store.Row{
			"observedGeneration": int64(4),
			"conditions": []any{
				store.Row{"type": "Progressing", "status": "False", "reason": "ProgressDeadlineExceeded", "message": "ReplicaSet has timed out"},
			},
		},
	}
	if msg := RolloutFailure(timedOut); !strings.Contains(msg, "ProgressDeadlineExceeded") || !strings.Contains(msg, "ReplicaSet has timed out") {
		t.Fatalf("unexpected ProgressDeadlineExceeded message: %q", msg)
	}
	// Stale observedGeneration should not fast-fail on old conditions.
	stale := store.Row{
		"kind":     "Deployment",
		"metadata": store.Row{"generation": int64(5)},
		"status": store.Row{
			"observedGeneration": int64(4),
			"conditions": []any{
				store.Row{"type": "ReplicaFailure", "status": "True", "message": "quota exceeded"},
			},
		},
	}
	if msg := RolloutFailure(stale); msg != "" {
		t.Fatalf("expected empty failure for stale observedGeneration, got %q", msg)
	}
	replicaFail := store.Row{
		"kind":     "Deployment",
		"metadata": store.Row{"generation": int64(5)},
		"status": store.Row{
			"observedGeneration": int64(5),
			"conditions": []any{
				store.Row{"type": "ReplicaFailure", "status": "True", "message": "quota exceeded"},
			},
		},
	}
	if msg := RolloutFailure(replicaFail); !strings.Contains(msg, "ReplicaFailure") || !strings.Contains(msg, "quota exceeded") {
		t.Fatalf("unexpected ReplicaFailure message: %q", msg)
	}
}

func TestCheckEndpointBlocksSSRFTargets(t *testing.T) {
	t.Setenv("SWR_ALLOW_LOOPBACK_CHECK", "")
	for _, target := range []string{"http://169.254.169.254/latest/meta-data", "http://127.0.0.1:8080", "http://[::1]:8080"} {
		err := CheckEndpoint(context.Background(), "endpoint", store.Row{"url": target})
		if !errors.Is(err, errBlockedEndpoint) {
			t.Fatalf("expected SSRF block for %s, got %v", target, err)
		}
	}
}
