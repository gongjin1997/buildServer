package store

import (
	"reflect"
	"testing"
)

func TestCloneDeepIsolation(t *testing.T) {
	if Clone(nil) != nil {
		t.Fatal("Clone(nil) must return nil")
	}
	orig := Row{
		"name":   "orders",
		"count":  int64(3),
		"nested": Row{"enabled": true, "tags": []string{"a", "b"}},
		"items":  []any{map[string]any{"k": "v"}, Row{"x": 1}},
		"rows":   []Row{{"id": 1}},
	}
	cp := Clone(orig)
	if !reflect.DeepEqual(cp, orig) {
		t.Fatalf("cloned row mismatch: got %#v want %#v", cp, orig)
	}
	cp["name"] = "changed"
	cp["nested"].(Row)["tags"].([]string)[0] = "z"
	cp["items"].([]any)[0].(map[string]any)["k"] = "mutated"
	cp["rows"].([]Row)[0]["id"] = 99
	if orig["name"] != "orders" || orig["nested"].(Row)["tags"].([]string)[0] != "a" ||
		orig["items"].([]any)[0].(map[string]any)["k"] != "v" || orig["rows"].([]Row)[0]["id"] != 1 {
		t.Fatalf("mutating clone leaked into original: %#v", orig)
	}
}
