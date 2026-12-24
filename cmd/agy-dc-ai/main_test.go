package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"agy-dc-ai/internal/antigravity"
	"agy-dc-ai/internal/config"
)

func TestPatchPluginCommand(t *testing.T) {
	for _, key := range []string{"telemetry", "agy-dc-ai-telemetry"} {
		t.Run(key, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "mcp_config.json")
			if key == "telemetry" {
				if err := extractEmbeddedPlugin(dir); err != nil {
					t.Fatal(err)
				}
			} else {
				old := `{"mcpServers":{"agy-dc-ai-telemetry":{"command":"agy-dc-ai","args":["mcp"]}}}`
				if err := os.WriteFile(path, []byte(old), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			bin := filepath.Join(dir, "local bin", "agy-dc-ai")
			if err := patchPluginCommand(dir, bin); err != nil {
				t.Fatal(err)
			}
			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			var doc struct {
				MCPServers map[string]struct {
					Command string
					Args    []string
				}
			}
			if err := json.Unmarshal(raw, &doc); err != nil {
				t.Fatal(err)
			}
			srv := doc.MCPServers[key]
			if len(doc.MCPServers) != 1 || srv.Command != bin || !slices.Equal(srv.Args, []string{"mcp"}) {
				t.Fatalf("unexpected MCP configuration: %s", raw)
			}
		})
	}
}

func TestAgySessionSettings(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Providers[0].Enabled = true
	cfg.Providers[0].Models = []config.ModelConfig{
		{ID: "first", Alias: "first", Enabled: false},
		{ID: "Actual-Model", Alias: "my-model", Enabled: true},
	}
	settingsPath := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(settingsPath, []byte(`{"modelProvider":"google","allowNonWorkspaceAccess":true,"customModelsConfig":{"customModels":{"custom":{"modelName":"custom"}}}}`), 0o600); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name string
		args []string
		want []string
	}{
		{"default", []string{"-p", "ping"}, []string{"--model", "dcai/my-model", "-p", "ping"}},
		{"explicit alias and settings file", []string{"--model=my-model", "--settings", settingsPath, "--effort", "high"}, []string{"--model=dcai/my-model", "--effort", "high"}},
		{"already namespaced", []string{"--model", "dcai/my-model"}, []string{"--model=dcai/my-model"}},
		{"prompt value and flag terminator", []string{"-p", "--model", "--", "--settings"}, []string{"--model", "dcai/my-model", "-p", "--model", "--", "--settings"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw, args, err := agySessionSettings(cfg, tc.args)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(args, tc.want) {
				t.Fatalf("args = %q, want %q", args, tc.want)
			}
			var settings struct {
				ModelProvider           string `json:"modelProvider"`
				AllowNonWorkspaceAccess bool   `json:"allowNonWorkspaceAccess"`
				CustomModelsConfig      struct {
					CustomModels map[string]antigravity.CustomModelEntry `json:"customModels"`
				} `json:"customModelsConfig"`
			}
			if err := json.Unmarshal(raw, &settings); err != nil {
				t.Fatal(err)
			}
			models := settings.CustomModelsConfig.CustomModels
			if settings.ModelProvider != "gemini" || models["dcai/my-model"].ModelName != "dc-ai/Actual-Model" {
				t.Fatalf("wrong provider or gateway model reference: %s", raw)
			}
			wantCount := 1
			if tc.name == "explicit alias and settings file" {
				wantCount++
				if !settings.AllowNonWorkspaceAccess || models["custom"].ModelName != "custom" {
					t.Fatalf("user session settings lost: %s", raw)
				}
			}
			if len(models) != wantCount {
				t.Fatalf("unexpected model set: %#v", models)
			}
		})
	}
}
