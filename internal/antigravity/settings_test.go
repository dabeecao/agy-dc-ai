package antigravity

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"agy-dc-ai/internal/config"
)

func writeSyncFixture(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestRemoveSyncAggregatesFailures(t *testing.T) {
	_, cfg := isolateSyncEnv(t)
	hook, err := envScriptPath()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(hook, 0o700); err != nil {
		t.Fatal(err)
	}
	writeSyncFixture(t, cfg.Antigravity.IDESettingsPath, `{broken`)
	writeSyncFixture(t, cfg.Antigravity.SettingsPath, `{"customModelsConfig":{"customModels":{"dcai/x":{"modelName":"`+gatewayModelURLPrefix(cfg)+`p/x"}}}}`)
	if runtime.GOOS != "windows" {
		home := os.Getenv("HOME")
		if err := os.MkdirAll(filepath.Join(home, ".profile"), 0o700); err != nil {
			t.Fatal(err)
		}
		writeSyncFixture(t, filepath.Join(home, ".zshrc"), "keep\n\n"+hookMarkerBegin+"\nold\n"+hookMarkerEnd+"\nend\n")
	}
	st, err := RemoveSync(cfg)
	if err == nil || !strings.Contains(err.Error(), hook) || !strings.Contains(err.Error(), cfg.Antigravity.IDESettingsPath) || !st.SettingsChanged {
		t.Fatalf("partial cleanup: %+v, %v", st, err)
	}
	if runtime.GOOS != "windows" {
		raw, readErr := os.ReadFile(filepath.Join(os.Getenv("HOME"), ".zshrc"))
		if readErr != nil || string(raw) != "keep\n\nend\n" || !strings.Contains(err.Error(), ".profile") {
			t.Fatalf("RC cleanup: %q, %v, %v", raw, readErr, err)
		}
	}
	if raw, err := os.ReadFile(cfg.Antigravity.SettingsPath); err != nil || strings.TrimSpace(string(raw)) != "{}" {
		t.Fatalf("CLI cleanup skipped: %s, %v", raw, err)
	}
	writeSyncFixture(t, cfg.Antigravity.SettingsPath, `null`)
	st, err = RemoveSync(cfg)
	if err == nil || st.SettingsChanged {
		t.Fatalf("failed-only cleanup: %+v, %v", st, err)
	}
	for _, path := range []string{hook, cfg.Antigravity.IDESettingsPath, cfg.Antigravity.SettingsPath} {
		if !strings.Contains(err.Error(), path) {
			t.Errorf("missing %s: %v", path, err)
		}
	}
}

func TestRemoveSyncLegacyAndForeignHooks(t *testing.T) {
	_, cfg := isolateSyncEnv(t)
	hook, err := envScriptPath()
	if err != nil {
		t.Fatal(err)
	}
	writeSyncFixture(t, hook, "user script\n")
	legacy := `{"customModelsConfig":{"customModels":[{"modelName":"gemini-api://http://localhost:43210/models/mine"}]}}`
	writeSyncFixture(t, cfg.Antigravity.SettingsPath, legacy)
	if st, err := RemoveSync(cfg); err != nil || st.SettingsChanged {
		t.Fatalf("foreign files: %+v %v", st, err)
	}
	for path, want := range map[string]string{hook: "user script\n", cfg.Antigravity.SettingsPath: legacy} {
		if raw, err := os.ReadFile(path); err != nil || string(raw) != want {
			t.Fatalf("%s: %q %v", path, raw, err)
		}
	}
	if !localGatewayOrigin("http://[::1]:41000") || !localGatewayOrigin("http://::1:41000") {
		t.Fatal("expected IPv6 loopback origins")
	}
}

func TestRemoveSyncPreviousPort(t *testing.T) {
	_, cfg := isolateSyncEnv(t)
	cfg.Server.Port = 41001
	old := gatewayModelURLPrefix(cfg)
	base := EndpointBase(cfg)
	writeSyncFixture(t, cfg.Antigravity.SettingsPath, `{"id":9007199254740993,"customModelsConfig":{"customModels":{
		"dcai/old":{"modelName":"`+old+`p/x"},"mine":{"modelName":"`+old+`p/x"},
		"dcai/external":{"modelName":"gemini-api://http://127.0.0.1:41@other/models/p/x"}}}}`)
	writeSyncFixture(t, cfg.Antigravity.IDESettingsPath, `{"jetski.cloudCodeUrl":"`+base+`","codeiumDev.disableOneLS":true,
		"codeiumDev.languageServerEnv":{"GEMINI_API_KEY":"agy-dc-ai-local","GOOGLE_GEMINI_BASE_URL":"`+base+`","KEEP":"value"}}`)
	cfg.Server.Port++
	if st, err := RemoveSync(cfg); err != nil || !st.SettingsChanged {
		t.Fatalf("remove: %+v %v", st, err)
	}
	cli, err := os.ReadFile(cfg.Antigravity.SettingsPath)
	if err != nil || strings.Contains(string(cli), "dcai/old") || !strings.Contains(string(cli), "mine") || !strings.Contains(string(cli), "dcai/external") || !strings.Contains(string(cli), "9007199254740993") {
		t.Fatalf("unexpected CLI: %s %v", cli, err)
	}
	ide, err := os.ReadFile(cfg.Antigravity.IDESettingsPath)
	if err != nil || strings.Contains(string(ide), base) || strings.Contains(string(ide), ideDisableOneLSKey) || !strings.Contains(string(ide), "KEEP") {
		t.Fatalf("unexpected IDE: %s %v", ide, err)
	}
	foreign := `{// user proxy
		"jetski.cloudCodeUrl":"` + base + `","codeiumDev.disableOneLS":true,
		"codeiumDev.languageServerEnv":{"GEMINI_API_KEY":"real","GOOGLE_GEMINI_BASE_URL":"` + base + `"}}`
	writeSyncFixture(t, cfg.Antigravity.IDESettingsPath, foreign)
	if st, err := RemoveSync(cfg); err != nil || st.SettingsChanged {
		t.Fatalf("unexpected rewrite: %+v %v", st, err)
	}
	if raw, err := os.ReadFile(cfg.Antigravity.IDESettingsPath); err != nil || string(raw) != foreign {
		t.Fatalf("foreign settings changed: %s %v", raw, err)
	}
}

func TestApplyAndRemoveSyncPreservesUserSettings(t *testing.T) {
	_, cfg := isolateSyncEnv(t)
	t.Setenv("ZDOTDIR", "")
	settingsPath := cfg.Antigravity.SettingsPath

	initial := `{
  "allowNonWorkspaceAccess": true,
  "model": "Gemini 4 Neon (High)",
  "modelProvider": "google",
  "customModelsConfig": {"customModels": [
    {"modelName":"gemini-api://https://example.com/models/user-model","label":"User Model","thinkingLevel":"high"},
    {"modelName":"` + gatewayModelURLPrefix(cfg) + `stale-model","label":"Old gateway model"}
  ]}
}`
	if err := os.WriteFile(settingsPath, []byte(initial), 0o600); err != nil {
		t.Fatalf("write initial settings: %v", err)
	}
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
				Name:          "MiniMax M3.1 Flash",
				Enabled:       true,
				ContextWindow: 1000000,
				MaxTokens:     512000,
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
				Name:          "Qwen 4 Max",
				Enabled:       true,
				Inputs:        []string{"text", "image", "video"},
				ContextWindow: 1000000,
				MaxTokens:     393216,
			}},
		},
	}

	if err := applyCLISettings(cfg); err != nil {
		t.Fatalf("applyCLISettings: %v", err)
	}
	st := GetSyncStatus(cfg)
	if !st.BackupExists || len(st.SyncedKeys) != 2 || len(st.PendingKeys) != 0 {
		t.Fatalf("expected 2 synced models (MiniMax & Qwen) and backup, got %+v", st)
	}

	readSettings := func() map[string]any {
		t.Helper()
		raw, err := os.ReadFile(settingsPath)
		if err != nil {
			t.Fatal(err)
		}
		var doc map[string]any
		if err := json.Unmarshal(raw, &doc); err != nil {
			t.Fatal(err)
		}
		return doc
	}
	doc := readSettings()
	if doc["model"] != "Gemini 4 Neon (High)" || doc["modelProvider"] != "google" {
		t.Fatalf("user model or provider setting was clobbered: %+v", doc)
	}
	cmc := doc["customModelsConfig"].(map[string]any)
	models, ok := cmc["customModels"].(map[string]any)
	userKey := "gemini-api://https://example.com/models/user-model"
	if !ok || len(models) != 3 {
		t.Fatalf("expected two gateway models and the migrated user model in an object, got %#v", cmc["customModels"])
	}
	entry, _ := models["dcai/minimax-m3.1-flash"].(map[string]any)
	if entry["modelName"] != gatewayModelURLPrefix(cfg)+"minimax/MiniMax-M3.1-Flash" || entry["label"] != "MiniMax M3.1 Flash" {
		t.Fatalf("wrong model entry: %#v", entry)
	}
	backup, err := os.ReadFile(settingsPath + ".agy-dc-ai.bak")
	if err != nil || string(backup) != initial {
		t.Fatalf("legacy settings backup did not preserve original bytes: %v", err)
	}

	// Remove sync and verify cleanup
	st2, err := RemoveSync(cfg)
	if err != nil {
		t.Fatalf("RemoveSync: %v", err)
	}
	if len(st2.SyncedKeys) != 0 {
		t.Fatalf("expected 0 synced keys after remove, got %+v", st2)
	}
	doc2 := readSettings()
	if doc2["allowNonWorkspaceAccess"] != true {
		t.Fatalf("user setting lost after remove")
	}
	remaining := doc2["customModelsConfig"].(map[string]any)["customModels"].(map[string]any)
	userModel, _ := remaining[userKey].(map[string]any)
	if len(remaining) != 1 || userModel["label"] != "User Model" || userModel["thinkingLevel"] != "high" {
		t.Fatalf("user model was lost or altered, or a gateway model survived removal: %#v", remaining)
	}
}

func TestCrossPlatformServiceTemplates(t *testing.T) {
	plist := buildLaunchAgentPlist(`/Users/dev/My & Apps/agy-dc-ai`, `/Users/dev/Library/Logs/agy-dc-ai.log`)
	if !strings.Contains(plist, `My &amp; Apps`) || !strings.Contains(plist, `<key>StandardOutPath</key>`) {
		t.Fatalf("unexpected LaunchAgent plist: %s", plist)
	}
	if err := xmlEscape(`/Users/dev/My & Apps/agy-dc-ai`); err != `/Users/dev/My &amp; Apps/agy-dc-ai` {
		t.Fatalf("unexpected xmlEscape: %s", err)
	}
	if q := quoteSystemdArg(`/opt/My "Apps"/agy-dc-ai`); q != `"/opt/My \"Apps\"/agy-dc-ai"` {
		t.Fatalf("unexpected quoteSystemdArg: %s", q)
	}
	vbs := buildWindowsStartupVBS(`C:\Program Files\agy-dc-ai\agy-dc-ai.exe`)
	if !strings.Contains(vbs, "\r\n") || !strings.Contains(vbs, `C:\Program Files\agy-dc-ai\agy-dc-ai.exe`) {
		t.Fatalf("unexpected Windows VBS: %q", vbs)
	}
}

func TestApplyAndRemoveSyncSettingsChanged(t *testing.T) {
	_, cfg := isolateSyncEnv(t)
	t.Setenv("ZDOTDIR", "")

	if err := os.WriteFile(cfg.Antigravity.SettingsPath, []byte(`{"model":"Gemini 4 Neon (High)"}`), 0o600); err != nil {
		t.Fatalf("write CLI settings: %v", err)
	}
	if err := os.WriteFile(cfg.Antigravity.IDESettingsPath, []byte(`{"editor.fontSize":14}`), 0o600); err != nil {
		t.Fatalf("write IDE settings: %v", err)
	}

	addModel(&cfg, "alpha")

	// 1. First apply must report SettingsChanged=true across fresh surfaces.
	st, err := ApplySync(cfg)
	if err != nil {
		t.Fatalf("first ApplySync: %v", err)
	}
	if !st.InSync || !st.SettingsChanged {
		t.Fatalf("expected first apply inSync=true settingsChanged=true, got %+v", st)
	}
	rawJSON, err := json.Marshal(st)
	if err != nil {
		t.Fatalf("marshal SyncStatus: %v", err)
	}
	if !strings.Contains(string(rawJSON), `"settingsChanged":true`) {
		t.Fatalf("expected settingsChanged:true in JSON, got %s", rawJSON)
	}

	// Rewind mtimes on CLI and IDE settings to verify idempotent apply does not rewrite them.
	past := time.Now().Add(-2 * time.Hour).Truncate(time.Second)
	if err := os.Chtimes(cfg.Antigravity.SettingsPath, past, past); err != nil {
		t.Fatalf("chtimes CLI settings: %v", err)
	}
	if err := os.Chtimes(cfg.Antigravity.IDESettingsPath, past, past); err != nil {
		t.Fatalf("chtimes IDE settings: %v", err)
	}

	// 2. Idempotent second apply must report SettingsChanged=false and leave JSON files untouched.
	st2, err := ApplySync(cfg)
	if err != nil {
		t.Fatalf("second ApplySync: %v", err)
	}
	if !st2.InSync || st2.SettingsChanged {
		t.Fatalf("expected idempotent apply inSync=true settingsChanged=false, got %+v", st2)
	}
	rawJSON2, err := json.Marshal(st2)
	if err != nil {
		t.Fatalf("marshal idempotent SyncStatus: %v", err)
	}
	if strings.Contains(string(rawJSON2), "settingsChanged") {
		t.Fatalf("expected settingsChanged omitted when false, got %s", rawJSON2)
	}
	if info, err := os.Stat(cfg.Antigravity.SettingsPath); err != nil || !info.ModTime().Equal(past) {
		t.Fatalf("CLI settings.json rewritten on idempotent apply: mtime=%v want %v (err=%v)", info.ModTime(), past, err)
	}
	if info, err := os.Stat(cfg.Antigravity.IDESettingsPath); err != nil || !info.ModTime().Equal(past) {
		t.Fatalf("IDE settings.json rewritten on idempotent apply: mtime=%v want %v (err=%v)", info.ModTime(), past, err)
	}

	// 3. Config change that does not affect Antigravity files stays SettingsChanged=false.
	cfg.Providers[0].APIKey = config.NewSecret("sk-rotated-key")
	cfg.Guardrails.MaxConcurrent = 7
	stNoop, err := ApplySync(cfg)
	if err != nil {
		t.Fatalf("non-sync config ApplySync: %v", err)
	}
	if stNoop.SettingsChanged {
		t.Fatalf("expected settingsChanged=false when only API key/guardrails changed, got %+v", stNoop)
	}

	// 4. Adding a model changes CLI settings.json -> SettingsChanged=true, then false on re-apply.
	addModel(&cfg, "beta")
	stAdd, err := ApplySync(cfg)
	if err != nil {
		t.Fatalf("add model ApplySync: %v", err)
	}
	if !stAdd.SettingsChanged || len(stAdd.SyncedKeys) != 2 {
		t.Fatalf("expected settingsChanged=true with 2 synced models, got %+v", stAdd)
	}
	if stAddAgain, err := ApplySync(cfg); err != nil || stAddAgain.SettingsChanged {
		t.Fatalf("expected settingsChanged=false after re-apply, got st=%+v err=%v", stAddAgain, err)
	}

	// 5. Renaming a model label changes CLI settings.json -> SettingsChanged=true.
	cfg.Providers[1].Models[0].Name = "Beta Renamed"
	if stRename, err := ApplySync(cfg); err != nil || !stRename.SettingsChanged {
		t.Fatalf("expected settingsChanged=true on model label rename, got st=%+v err=%v", stRename, err)
	}
	if stRenameAgain, err := ApplySync(cfg); err != nil || stRenameAgain.SettingsChanged {
		t.Fatalf("expected settingsChanged=false after rename re-apply, got st=%+v err=%v", stRenameAgain, err)
	}

	// 6. Disabling a model changes CLI settings.json -> SettingsChanged=true.
	cfg.Providers[1].Models[0].Enabled = false
	if stDisable, err := ApplySync(cfg); err != nil || !stDisable.SettingsChanged || len(stDisable.SyncedKeys) != 1 {
		t.Fatalf("expected settingsChanged=true with 1 model after disable, got st=%+v err=%v", stDisable, err)
	}
	if stDisableAgain, err := ApplySync(cfg); err != nil || stDisableAgain.SettingsChanged {
		t.Fatalf("expected settingsChanged=false after disable re-apply, got st=%+v err=%v", stDisableAgain, err)
	}

	// 7. IDE-only drift is detected -> SettingsChanged=true, then false.
	if err := os.WriteFile(cfg.Antigravity.IDESettingsPath, []byte(`{"editor.fontSize":14}`), 0o600); err != nil {
		t.Fatalf("reset IDE settings: %v", err)
	}
	if stIDE, err := ApplySync(cfg); err != nil || !stIDE.SettingsChanged {
		t.Fatalf("expected settingsChanged=true on IDE-only change, got st=%+v err=%v", stIDE, err)
	}
	if stIDEAgain, err := ApplySync(cfg); err != nil || stIDEAgain.SettingsChanged {
		t.Fatalf("expected settingsChanged=false after IDE re-apply, got st=%+v err=%v", stIDEAgain, err)
	}

	// 8. Desktop-hook-only drift is detected -> SettingsChanged=true, then false.
	if err := os.Remove(st.DesktopHook.EnvFile); err != nil {
		t.Fatalf("remove env hook: %v", err)
	}
	if stHook, err := ApplySync(cfg); err != nil || !stHook.SettingsChanged {
		t.Fatalf("expected settingsChanged=true on desktop-hook-only change, got st=%+v err=%v", stHook, err)
	}
	if stHookAgain, err := ApplySync(cfg); err != nil || stHookAgain.SettingsChanged {
		t.Fatalf("expected settingsChanged=false after desktop-hook re-apply, got st=%+v err=%v", stHookAgain, err)
	}

	// 9. RemoveSync reports true on first cleanup and false when already clean.
	stRem, err := RemoveSync(cfg)
	if err != nil {
		t.Fatalf("first RemoveSync: %v", err)
	}
	if !stRem.SettingsChanged {
		t.Fatalf("expected first RemoveSync settingsChanged=true, got %+v", stRem)
	}
	stRemAgain, err := RemoveSync(cfg)
	if err != nil {
		t.Fatalf("second RemoveSync: %v", err)
	}
	if stRemAgain.SettingsChanged {
		t.Fatalf("expected second RemoveSync settingsChanged=false, got %+v", stRemAgain)
	}
}

func TestEndpointBaseIPv6(t *testing.T) {
	var cfg config.Config
	cfg.Server.Host = "::1"
	cfg.Server.Port = 41000
	if got := EndpointBase(cfg); got != "http://[::1]:41000" {
		t.Fatalf("invalid IPv6 gateway URL: %s", got)
	}
}
