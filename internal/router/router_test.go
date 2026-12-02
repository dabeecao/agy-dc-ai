package router

import (
	"testing"

	"agy-dc-ai/internal/config"
	"agy-dc-ai/internal/protocol"
)

func testConfig() config.Config {
	cfg := config.DefaultConfig()
	cfg.Providers = []config.ProviderConfig{
		{
			ID:      "minimax",
			Name:    "Minimax",
			Enabled: true,
			API:     "openai-compatible",
			BaseURL: "https://api.minimax.example.com",
			APIKey:  config.NewSecret("sk-mm"),
			Models: []config.ModelConfig{{
				ID:            "MiniMax-M3.1-Flash",
				Alias:         "minimax-m3.1-flash",
				Enabled:       true,
				Inputs:        []string{"text"},
				SupportsTools: true,
			}},
		},
		{
			ID:      "qwen",
			Name:    "Qwen",
			Enabled: true,
			API:     "openai-compatible",
			BaseURL: "https://api.qwen.example.com",
			APIKey:  config.NewSecret("sk-qw"),
			Models: []config.ModelConfig{{
				ID:            "qwen4-max",
				Alias:         "qwen4-max",
				Enabled:       true,
				Inputs:        []string{"text", "image", "video"},
				SupportsTools: true,
			}},
		},
	}
	config.AutoConfigureSmartRouting(&cfg)
	return cfg
}

func TestTierAndMultimodalAndBackgroundRouting(t *testing.T) {
	cfg := testConfig()

	// 1. Flash tier -> MiniMax
	target, err := Resolve(cfg, "flash", protocol.RequestSignals{})
	if err != nil {
		t.Fatalf("resolve flash: %v", err)
	}
	if target.Ref != "minimax/MiniMax-M3.1-Flash" {
		t.Fatalf("expected minimax for flash, got %s", target.Ref)
	}

	// 2. Pro tier -> Qwen
	target, err = Resolve(cfg, "pro", protocol.RequestSignals{})
	if err != nil {
		t.Fatalf("resolve pro: %v", err)
	}
	if target.Ref != "qwen/qwen4-max" {
		t.Fatalf("expected qwen for pro, got %s", target.Ref)
	}

	// 3. Request targeting MiniMax with image -> auto-reroutes to Qwen
	target, err = Resolve(cfg, "minimax-m3.1-flash", protocol.RequestSignals{HasImage: true})
	if err != nil {
		t.Fatalf("resolve multimodal: %v", err)
	}
	if target.Ref != "qwen/qwen4-max" || target.Reason != "multimodal-reroute" {
		t.Fatalf("expected multimodal reroute to qwen, got %s (%s)", target.Ref, target.Reason)
	}

	// 4. Background title generation targeting Pro -> guarded to MiniMax minimal effort
	target, err = Resolve(cfg, "qwen4-max", protocol.RequestSignals{
		SystemPreview: "Generate a short title for this conversation",
	})
	if err != nil {
		t.Fatalf("resolve background: %v", err)
	}
	if target.Ref != "minimax/MiniMax-M3.1-Flash" || target.Reason != "background-guard" || target.EffortOverride != "minimal" {
		t.Fatalf("expected background guard -> minimax minimal, got %+v", target)
	}

	// 4b. A normal interactive turn on the user's chosen model must NOT be
	// rerouted by the background guard (keeps model choice + prompt cache).
	target, err = Resolve(cfg, "qwen4-max", protocol.RequestSignals{
		SystemPreview:   "You are a helpful coding assistant.",
		LastUserPreview: "Please refactor this function and add tests.",
		HasTools:        true,
	})
	if err != nil {
		t.Fatalf("resolve interactive: %v", err)
	}
	if target.Ref != "qwen/qwen4-max" || target.Reason != "direct" {
		t.Fatalf("expected direct qwen route for interactive turn, got %s (%s)", target.Ref, target.Reason)
	}
}

func TestTierStrictMatch(t *testing.T) {
	cfg := testConfig()

	// Substring false-positive regression: "prometheus" must NOT match "pro" tier
	target, err := Resolve(cfg, "prometheus", protocol.RequestSignals{})
	if err != nil {
		t.Fatalf("resolve prometheus: %v", err)
	}
	if target.Reason != "default" {
		t.Fatalf("expected prometheus to fall back to default route, got reason=%s", target.Reason)
	}
}

func TestResolveOrchestratorPlaceholder(t *testing.T) {
	cfg := testConfig()

	cfg.Antigravity.UnlockOrchestrator = true
	target, err := Resolve(cfg, "gemini-pro-orchestrator", protocol.RequestSignals{})
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if target.Reason != "orchestrator-placeholder" {
		t.Fatalf("expected orchestrator-placeholder route, got %q (%s)", target.Reason, target.Ref)
	}
	if target.Ref != "minimax/MiniMax-M3.1-Flash" {
		t.Fatalf("expected first orchestrator-role DCAI model, got %s", target.Ref)
	}

	// Disabled: the placeholder name must not take the placeholder route.
	cfg.Antigravity.UnlockOrchestrator = false
	target, err = Resolve(cfg, "gemini-pro-orchestrator", protocol.RequestSignals{})
	if err == nil && target.Reason == "orchestrator-placeholder" {
		t.Fatalf("placeholder route active while unlock disabled")
	}
}
