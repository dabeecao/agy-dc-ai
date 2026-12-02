package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func sampleProviders() []ProviderConfig {
	return []ProviderConfig{
		{
			ID:       "minimax",
			Name:     "Minimax",
			Enabled:  true,
			API:      "openai-compatible",
			BaseURL:  "https://api.minimax.example.com",
			AuthType: "apiKey",
			APIKey:   NewSecret("sk-test-minimax-secret-123456"),
			Source:   "manual",
			Models: []ModelConfig{
				{
					ID:        "MiniMax-M3.1-Flash",
					Alias:     "minimax-m3.1-flash",
					Name:      "MiniMax M3.1 Flash",
					Enabled:   true,
					Inputs:    []string{"text"},
					Reasoning: true,
					Thinking: ThinkingConfig{
						Mode:         "anthropic-adaptive",
						Efforts:      []string{"minimal", "low", "medium", "high", "xhigh", "max"},
						DefaultLevel: "high",
					},
					ContextWindow: 1000000,
					MaxTokens:     512000,
					SupportsTools: true,
				},
			},
		},
		{
			ID:       "qwen",
			Name:     "Qwen",
			Enabled:  true,
			API:      "openai-compatible",
			BaseURL:  "https://api.qwen.example.com",
			AuthType: "apiKey",
			APIKey:   NewSecret("sk-test-qwen-secret-987654"),
			Source:   "manual",
			Models: []ModelConfig{
				{
					ID:        "qwen4-max",
					Alias:     "qwen4-max",
					Name:      "Qwen 4 Max",
					Enabled:   true,
					Inputs:    []string{"text", "image", "video"},
					Reasoning: true,
					Thinking: ThinkingConfig{
						Mode:         "anthropic-adaptive",
						Efforts:      []string{"low", "high", "xhigh"},
						DefaultLevel: "high",
					},
					ContextWindow: 1000000,
					MaxTokens:     393216,
					SupportsTools: true,
				},
			},
		},
	}
}

func TestSecretRedactionAndVaultRoundTrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	store, err := NewStore(path)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}

	cfg := store.Get()
	cfg.Providers = sampleProviders()
	if err := store.Save(cfg); err != nil {
		t.Fatalf("Save: %v", err)
	}

	// Verify standard JSON marshaling never leaks raw secrets
	publicJSON, err := json.Marshal(store.Get())
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if strings.Contains(string(publicJSON), "sk-test-minimax-secret-123456") {
		t.Fatalf("raw secret leaked in public JSON: %s", string(publicJSON))
	}

	// Verify UpdateFromAPI preserves stored secret when UI sends masked placeholder
	incoming := store.Get()
	incoming.Providers[0].APIKey = NewSecret(incoming.Providers[0].APIKey.Masked())
	updated, err := store.UpdateFromAPI(incoming)
	if err != nil {
		t.Fatalf("UpdateFromAPI: %v", err)
	}
	if updated.Providers[0].APIKey.Expose() != "sk-test-minimax-secret-123456" {
		t.Fatalf("secret was lost during masked UI update")
	}

	// Verify file permissions are 0600 on Unix (Windows has no POSIX mode bits;
	// vault protection there relies on the user-profile ACL).
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("expected 0600 permissions, got %o", info.Mode().Perm())
	}
}

func TestSSRFValidation(t *testing.T) {
	if err := ValidateUpstreamURL("https://api.minimax.example.com", false); err != nil {
		t.Fatalf("expected valid https url: %v", err)
	}
	if err := ValidateUpstreamURL("http://127.0.0.1:8080", false); err != nil {
		t.Fatalf("expected valid localhost url: %v", err)
	}
	if err := ValidateUpstreamURL("http://192.168.1.50:8080", false); err == nil {
		t.Fatalf("expected LAN http url to be rejected when allowInsecureLan=false")
	}
	if err := ValidateUpstreamURL("http://192.168.1.50:8080", true); err != nil {
		t.Fatalf("expected LAN http url allowed when opt-in enabled: %v", err)
	}
	if err := ValidateUpstreamURL("https://169.254.169.254/latest/meta-data", true); err == nil {
		t.Fatalf("expected metadata endpoint to be blocked")
	}
	if err := ValidateListenHost("0.0.0.0"); err == nil {
		t.Fatalf("expected 0.0.0.0 bind to be rejected")
	}
}

func TestStoreLoadValidatesAndCustomHeadersMasked(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")

	// Hand-edited 0.0.0.0 host must be rejected on Store.Load()
	badJSON := `{"schemaVersion":1,"server":{"host":"0.0.0.0","port":24190}}`
	if err := os.WriteFile(path, []byte(badJSON), 0o600); err != nil {
		t.Fatalf("write bad config: %v", err)
	}
	if _, err := NewStore(path); err == nil {
		t.Fatalf("expected NewStore to reject hand-edited 0.0.0.0 host")
	}

	// CustomHeaders masked on JSON marshal and preserved across UpdateFromAPI
	path2 := filepath.Join(dir, "config2.json")
	store, err := NewStore(path2)
	if err != nil {
		t.Fatalf("NewStore2: %v", err)
	}
	cfg := store.Get()
	cfg.Providers = []ProviderConfig{{
		ID:            "p1",
		Name:          "P1",
		Enabled:       true,
		API:           "openai-compatible",
		BaseURL:       "https://api.minimax.example.com",
		AuthType:      "apiKey",
		APIKey:        NewSecret("sk-real-secret-9999"),
		CustomHeaders: map[string]string{"X-Gateway": "gw-secret-value-8888"},
		Models:        []ModelConfig{{ID: "m1", Alias: "m1", Enabled: true}},
	}}
	if err := store.Save(cfg); err != nil {
		t.Fatalf("Save: %v", err)
	}
	pub, _ := json.Marshal(store.Get())
	if strings.Contains(string(pub), "gw-secret-value-8888") {
		t.Fatalf("CustomHeaders raw value leaked in public JSON: %s", string(pub))
	}

	incoming := store.Get()
	incoming.Providers[0].APIKey = NewSecret(incoming.Providers[0].APIKey.Masked())
	incoming.Providers[0].CustomHeaders["X-Gateway"] = NewSecret("gw-secret-value-8888").Masked()
	updated, err := store.UpdateFromAPI(incoming)
	if err != nil {
		t.Fatalf("UpdateFromAPI: %v", err)
	}
	if updated.Providers[0].CustomHeaders["X-Gateway"] != "gw-secret-value-8888" {
		t.Fatalf("expected CustomHeaders secret preserved, got %q", updated.Providers[0].CustomHeaders["X-Gateway"])
	}

	// New provider cannot persist masked placeholder as key
	incoming.Providers = append(incoming.Providers, ProviderConfig{
		ID:       "p2",
		Enabled:  true,
		BaseURL:  "https://api.minimax.example.com",
		AuthType: "apiKey",
		APIKey:   NewSecret("sk-a••••9f2e"),
		Models:   []ModelConfig{{ID: "m2", Alias: "m2", Enabled: true}},
	})
	if _, err := store.UpdateFromAPI(incoming); err == nil {
		t.Fatalf("expected masked placeholder for new provider to be rejected")
	}

	// Generic provider API dialect aliases must normalize cleanly
	if got := NormalizeAPIType(""); got != APIResponses {
		t.Fatalf("expected empty -> openai-responses, got %q", got)
	}
	if got := NormalizeAPIType("openai-compatible"); got != APIChat {
		t.Fatalf("expected openai-compatible -> openai-completions, got %q", got)
	}
	if got := NormalizeAPIType("dc-ai"); got != APIChat {
		t.Fatalf("expected dc-ai -> openai-completions, got %q", got)
	}
	if got := NormalizeAPIType("responses"); got != APIResponses {
		t.Fatalf("expected responses -> openai-responses, got %q", got)
	}
	if got := NormalizeAPIType("anthropic"); got != APIAnthropic {
		t.Fatalf("expected anthropic -> anthropic-messages, got %q", got)
	}
	if got := NormalizeAPIType("gemini"); got != APIGoogle {
		t.Fatalf("expected gemini -> google-generative-ai, got %q", got)
	}
	if got := NormalizeAPIType("unknown-dialect"); got != "unknown-dialect" {
		t.Fatalf("expected unsupported dialect to pass through for validation, got %q", got)
	}
}

func TestVisionDefaultsAndPersistence(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte(`{"schemaVersion":1,"providers":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := NewStore(path)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	if !store.Get().Vision.AutoRoute {
		t.Fatalf("configs without a vision block should default to autoRoute=true")
	}
	cfg := store.Get()
	cfg.Vision.AutoRoute = false
	if err := store.Save(cfg); err != nil {
		t.Fatalf("Save: %v", err)
	}
	reloaded, err := NewStore(path)
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	if reloaded.Get().Vision.AutoRoute {
		t.Fatalf("autoRoute=false was not persisted")
	}
}
