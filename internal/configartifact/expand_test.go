package configartifact

import (
	"fmt"
	"testing"
	"time"
)

// OLD-CFG-05: values that reference each other repeatedly expand in linear time.
func TestResolvePrivateMemoizesLookups(t *testing.T) {
	values := map[string]string{"K40": ""}
	for i := 39; i >= 0; i-- {
		values[fmt.Sprintf("K%d", i)] = fmt.Sprintf("${K%d}${K%d}", i+1, i+1)
	}
	calls := 0
	lookup := func(k string) (Value, bool, error) {
		calls++
		v, ok := values[k]
		return Value{Text: v}, ok, nil
	}
	p := &Package{Global: map[string]string{}, Secret: map[string]string{"TOP": "${K0}"}}
	start := time.Now()
	out, err := ResolvePrivate(p, []string{"TOP"}, lookup)
	if err != nil {
		t.Fatal(err)
	}
	if out["TOP"] != "" || time.Since(start) > 2*time.Second || calls > 200 {
		t.Fatalf("expansion: %d chars, %d lookups, %s", len(out["TOP"]), calls, time.Since(start))
	}
}
