package contracts

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestWithEmptySlices(t *testing.T) {
	page := RestorePreview{}
	raw, _ := json.Marshal(WithEmptySlices(page))
	if !strings.Contains(string(raw), `"items":[]`) || !strings.Contains(string(raw), `"online_checks":[]`) {
		t.Fatalf("required arrays must be empty, not null: %s", raw)
	}
	if page.Items != nil {
		t.Fatal("the original value is not modified")
	}
	pointer := &RestorePreview{}
	raw, _ = json.Marshal(WithEmptySlices(pointer))
	if !strings.Contains(string(raw), `"items":[]`) || pointer.Items != nil {
		t.Fatalf("pointers are normalised on a copy: %s", raw)
	}
	if WithEmptySlices(nil) != nil {
		t.Fatal("nil stays nil")
	}
	if got := WithEmptySlices(map[string]any{"a": nil}); got.(map[string]any)["a"] != nil {
		t.Fatal("non-contract values are untouched")
	}
}
