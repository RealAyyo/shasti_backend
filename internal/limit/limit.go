// Package limit provides bounded per-process request counters.
package limit

import (
	"sync"
	"time"
)

// Window counts requests in fixed one-minute windows. Its zero value is usable.
type Window struct {
	mu       sync.Mutex
	reset    time.Time
	counters map[string]int
}

func (a *Window) Allow(key string, maximum int) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := time.Now()
	if !now.Before(a.reset) {
		a.reset = now.Add(time.Minute)
		a.counters = make(map[string]int)
	}
	n, seen := a.counters[key]
	if n >= maximum || !seen && len(a.counters) >= 65536 {
		return false
	}
	a.counters[key] = n + 1
	return true
}
