package router

import (
	"errors"
	"testing"

	"agy-dc-ai/internal/config"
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
	return cfg
}

func TestResolveDirectOnly(t *testing.T) {
	cfg := testConfig()
	for _, req := range []string{"minimax-m3.1-flash", "MiniMax-M3.1-Flash", "minimax/MiniMax-M3.1-Flash", "dcai/minimax-m3.1-flash", "models/qwen4-max"} {
		target, err := Resolve(cfg, req, Media{})
		if err != nil || target.Reason != "direct" {
			t.Fatalf("Resolve(%q) = %+v, %v", req, target, err)
		}
	}
	// Unknown or tier-style names are errors, never silently rerouted.
	for _, req := range []string{"flash", "pro", "prometheus", "gemini-3.5-flash"} {
		if _, err := Resolve(cfg, req, Media{}); !errors.Is(err, ErrUnknownModel) {
			t.Fatalf("Resolve(%q) should be ErrUnknownModel, got %v", req, err)
		}
	}
	cfg.Providers[1].Models[0].Enabled = false
	if _, err := Resolve(cfg, "qwen4-max", Media{}); !errors.Is(err, ErrUnknownModel) {
		t.Fatalf("disabled model must not resolve, got %v", err)
	}
	cfg.Providers[0].Enabled = false
	if _, err := Resolve(cfg, "minimax-m3.1-flash", Media{}); !errors.Is(err, ErrNoModels) {
		t.Fatalf("expected ErrNoModels, got %v", err)
	}
}

func TestResolveOrchestratorPlaceholder(t *testing.T) {
	cfg := testConfig()

	cfg.Antigravity.UnlockOrchestrator = true
	target, err := Resolve(cfg, "gemini-pro-orchestrator", Media{})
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
	target, err = Resolve(cfg, "gemini-pro-orchestrator", Media{})
	if err == nil && target.Reason == "orchestrator-placeholder" {
		t.Fatalf("placeholder route active while unlock disabled")
	}
}

func TestVisionReroute(t *testing.T) {
	cfg := testConfig()
	img := Media{Image: true}

	target, err := Resolve(cfg, "minimax-m3.1-flash", img)
	if err != nil || target.Reason != "vision-reroute" || target.Ref != "qwen/qwen4-max" {
		t.Fatalf("expected vision reroute to qwen4-max, got %+v, %v", target, err)
	}
	// Text-only request and vision-capable target stay direct.
	if target, _ := Resolve(cfg, "minimax-m3.1-flash", Media{}); target.Reason != "direct" {
		t.Fatalf("text request rerouted: %+v", target)
	}
	if target, _ := Resolve(cfg, "qwen4-max", img); target.Reason != "direct" {
		t.Fatalf("vision model rerouted: %+v", target)
	}
	// Disabled -> stays on the picked model.
	cfg.Vision.AutoRoute = false
	if target, _ := Resolve(cfg, "minimax-m3.1-flash", img); target.Reason != "direct" {
		t.Fatalf("reroute while disabled: %+v", target)
	}
	// Configured model that is not vision-capable falls back to the first vision model.
	cfg.Vision = config.VisionConfig{AutoRoute: true, Model: "minimax/MiniMax-M3.1-Flash"}
	if target, _ := Resolve(cfg, "minimax-m3.1-flash", img); target.Ref != "qwen/qwen4-max" {
		t.Fatalf("expected fallback to first vision model, got %+v", target)
	}
}
