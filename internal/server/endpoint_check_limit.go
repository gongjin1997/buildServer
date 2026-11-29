package server

import (
	"sync"
	"time"
)

// Resource checks dial registered endpoints from the server. A per-user budget keeps them from becoming a quick
// way to probe internal hosts and ports; the results never echo the dialed address either.
const (
	endpointCheckBudget = 30
	endpointCheckWindow = time.Minute
)

type endpointCheckLimiter struct {
	mu   sync.Mutex
	hits map[int64][]time.Time
}

func (l *endpointCheckLimiter) allow(user int64, at time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.hits == nil {
		l.hits = map[int64][]time.Time{}
	}
	recent := l.hits[user][:0]
	for _, t := range l.hits[user] {
		if at.Sub(t) < endpointCheckWindow {
			recent = append(recent, t)
		}
	}
	if len(recent) >= endpointCheckBudget {
		l.hits[user] = recent
		return false
	}
	l.hits[user] = append(recent, at)
	return true
}

func (s *Server) allowEndpointCheck(q *Request) error {
	if !s.endpointChecks.allow(q.User.ID(), time.Now()) {
		return fail(429, "RATE_LIMITED", "资源检测过于频繁，请一分钟后再试")
	}
	return nil
}
