package server

import (
	"testing"
	"time"
)

// OLD-REL-19: endpoint checks have a per-user budget.
func TestEndpointCheckBudget(t *testing.T) {
	var l endpointCheckLimiter
	start := time.Now()
	for i := range endpointCheckBudget {
		if !l.allow(1, start.Add(time.Duration(i)*time.Millisecond)) {
			t.Fatalf("check %d within the budget was refused", i)
		}
	}
	if l.allow(1, start.Add(time.Second)) {
		t.Fatal("the budget is enforced")
	}
	if !l.allow(2, start.Add(time.Second)) {
		t.Fatal("budgets are per user")
	}
	if !l.allow(1, start.Add(endpointCheckWindow+time.Second)) {
		t.Fatal("the window slides")
	}
}
