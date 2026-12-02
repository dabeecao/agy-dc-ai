package telemetry

import (
	"sync"
	"testing"
)

func TestTelemetryAggregationAndPersistence(t *testing.T) {
	dir := t.TempDir()
	store := NewStore(dir)

	store.Record(RequestEvent{
		ID:              "req_1",
		ModelRef:        "minimax/MiniMax-M3.1-Flash",
		ProviderID:      "minimax",
		ModelID:         "MiniMax-M3.1-Flash",
		StatusCode:      200,
		LatencyMs:       420,
		TTFTMs:          110,
		InputTokens:     200,
		OutputTokens:    100,
		CacheReadTokens: 800,
	})
	store.Record(RequestEvent{
		ID:           "req_2",
		ModelRef:     "qwen/qwen4-max",
		ProviderID:   "qwen",
		ModelID:      "qwen4-max",
		StatusCode:   200,
		LatencyMs:    980,
		TTFTMs:       240,
		InputTokens:  500,
		OutputTokens: 300,
	})

	sum := store.Summary(10)
	if sum.TotalRequests != 2 || sum.TotalOutputTokens != 400 {
		t.Fatalf("unexpected totals: %+v", sum)
	}
	if sum.OverallCacheHitPct < 50.0 || sum.OverallCacheHitPct > 55.0 {
		t.Fatalf("expected ~53.3%% cache hit, got %.2f", sum.OverallCacheHitPct)
	}

	// Flush pending debounced write, reload from disk, and verify persistence
	store.Flush()
	reloaded := NewStore(dir)
	sum2 := reloaded.Summary(10)
	if sum2.TotalRequests != 2 || len(sum2.ByModel) != 2 {
		t.Fatalf("persistence reload failed: %+v", sum2)
	}
	if sum2.ByModel[0].AvgLatencyMs == 0 || sum2.ByModel[1].AvgLatencyMs == 0 {
		t.Fatalf("persisted latency averages were lost after reload: %+v", sum2.ByModel)
	}
	if sum2.LatestContext == nil || sum2.LatestContext.PromptTokens != 500 {
		t.Fatalf("expected latestContext snapshot: ctx=%+v", sum2.LatestContext)
	}
}

func TestTelemetryConcurrentSubscribeUnsubscribe(t *testing.T) {
	store := NewStore("")
	var wg sync.WaitGroup
	for w := 0; w < 6; w++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < 200; i++ {
				store.Record(RequestEvent{ID: "req", ProviderID: "p", ModelID: "m", StatusCode: 200})
			}
		}(w)
	}
	for s := 0; s < 6; s++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 100; i++ {
				ch, unsub := store.Subscribe()
				select {
				case <-ch:
				default:
				}
				unsub()
				unsub() // verify idempotent unsubscribe
			}
		}()
	}
	wg.Wait()
}

func TestTelemetryResetPreventsStaleFlush(t *testing.T) {
	dir := t.TempDir()
	store := NewStore(dir)
	store.Record(RequestEvent{ID: "req_1", ProviderID: "p", ModelID: "m", StatusCode: 200})
	store.Reset()
	store.Flush()

	reloaded := NewStore(dir)
	if sum := reloaded.Summary(10); sum.TotalRequests != 0 {
		t.Fatalf("expected 0 requests after Reset+Flush, got %d", sum.TotalRequests)
	}
}

func TestTelemetryByProvider(t *testing.T) {
	dir := t.TempDir()
	store := NewStore(dir)
	store.Record(RequestEvent{ID: "r1", ProviderID: "dc-ai", ModelID: "gpt-6-luna", ModelRef: "dc-ai/gpt-6-luna", StatusCode: 200, LatencyMs: 500, InputTokens: 1000, OutputTokens: 400, CacheReadTokens: 3000})
	store.Record(RequestEvent{ID: "r2", ProviderID: "dc-ai", ModelID: "claude-opus-5-5", ModelRef: "dc-ai/claude-opus-5-5", StatusCode: 429, LatencyMs: 200, Error: "rate limited", InputTokens: 100})
	store.Record(RequestEvent{ID: "r3", ProviderID: "other", ModelID: "m", ModelRef: "other/m", StatusCode: 200, LatencyMs: 300, InputTokens: 250, OutputTokens: 150})
	store.Flush()

	sum := NewStore(dir).Summary(10)
	if len(sum.ByProvider) != 2 {
		t.Fatalf("expected 2 providers, got %+v", sum.ByProvider)
	}
	p := sum.ByProvider[0]
	if p.ProviderID != "dc-ai" || p.Requests != 2 || p.Errors != 1 || p.ModelCount != 2 || p.CacheReadTokens != 3000 {
		t.Fatalf("unexpected dc-ai provider stats: %+v", p)
	}
}
