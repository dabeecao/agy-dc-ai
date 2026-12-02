package router

import (
	"fmt"
	"sync"
	"time"

	"agy-dc-ai/internal/config"
)

// Guard enforces a sliding-window rate limit and a concurrency cap so runaway
// agent loops cannot hammer DC AI.
type Guard struct {
	mu           sync.Mutex
	cfg          config.GuardrailConfig
	windowStamps []time.Time
	inFlight     int
}

func NewGuard(cfg config.GuardrailConfig) *Guard {
	return &Guard{cfg: cfg}
}

func (g *Guard) UpdateConfig(cfg config.GuardrailConfig) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.cfg = cfg
}

// Acquire checks global rate-limit and concurrency caps. Returns a release func.
func (g *Guard) Acquire() (func(), error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	now := time.Now()
	// Prune timestamps older than 60s
	cutoff := now.Add(-time.Minute)
	keep := g.windowStamps[:0]
	for _, ts := range g.windowStamps {
		if ts.After(cutoff) {
			keep = append(keep, ts)
		}
	}
	g.windowStamps = keep

	if g.cfg.MaxRequestsPerMinute > 0 && len(g.windowStamps) >= g.cfg.MaxRequestsPerMinute {
		return nil, fmt.Errorf("guardrail: rate limit exceeded (%d req/min) — runaway loop protection active", g.cfg.MaxRequestsPerMinute)
	}
	if g.cfg.MaxConcurrent > 0 && g.inFlight >= g.cfg.MaxConcurrent {
		return nil, fmt.Errorf("guardrail: concurrency limit reached (%d active requests)", g.cfg.MaxConcurrent)
	}

	g.windowStamps = append(g.windowStamps, now)
	g.inFlight++

	released := false
	return func() {
		g.mu.Lock()
		defer g.mu.Unlock()
		if !released {
			released = true
			if g.inFlight > 0 {
				g.inFlight--
			}
		}
	}, nil
}

func (g *Guard) InFlight() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.inFlight
}
