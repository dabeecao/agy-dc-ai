package main

import (
	"bytes"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"agy-dc-ai/internal/antigravity"
	"agy-dc-ai/internal/config"
)

func maintenanceHome(t *testing.T) (string, *config.Store) {
	t.Helper()
	home := t.TempDir()
	for _, key := range []string{"HOME", "USERPROFILE", "APPDATA", "LOCALAPPDATA", "XDG_CONFIG_HOME", "ZDOTDIR"} {
		t.Setenv(key, home)
	}
	t.Setenv("SHELL", "/bin/zsh")
	t.Setenv("AGY_DC_AI_CONFIG_DIR", filepath.Join(home, "agy-dc-ai"))
	store, err := config.NewStore("")
	if err != nil {
		t.Fatal(err)
	}
	return home, store
}

func TestMaintenanceLifecycle(t *testing.T) {
	home, store := maintenanceHome(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/healthz" {
			t.Errorf("unexpected request: %s", r.URL.Path)
		}
		_, _ = w.Write([]byte(`{"ok":true,"service":"agy-dc-ai"}`))
	}))
	defer server.Close()
	cfg := store.Get()
	cfg.Server.Port = server.Listener.Addr().(*net.TCPAddr).Port
	cfg.Antigravity.SettingsPath = filepath.Join(home, "settings.json")
	cfg.Antigravity.IDESettingsPath = filepath.Join(home, "ide.json")
	cfg.Antigravity.ModelPrefix = "custom/"
	if err := store.Save(cfg); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(store.Path())
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{cfg.Antigravity.SettingsPath, cfg.Antigravity.IDESettingsPath} {
		if err := os.WriteFile(path, []byte(`{"user":true}`), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	plugin := pluginPath(home)
	other := filepath.Join(filepath.Dir(plugin), "other")
	if err := os.MkdirAll(other, 0o755); err != nil {
		t.Fatal(err)
	}
	install := func(string) (string, error) { return "installed", nil }
	stop := func() (string, error) { return "stopped", nil }
	for range 2 {
		if err := repair(install); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(filepath.Join(plugin, "mcp_config.json")); err != nil {
			t.Fatal(err)
		}
	}
	if err := uninstall(false, false, stop); err != nil {
		t.Fatal(err)
	}
	if after, err := os.ReadFile(store.Path()); err != nil || !bytes.Equal(before, after) {
		t.Fatal("maintenance changed the vault")
	}
	if _, err := os.Stat(plugin); !os.IsNotExist(err) || antigravity.GetDesktopHookStatus().Installed {
		t.Fatal("plugin or hook left installed")
	}
	if err := repair(install); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := uninstall(false, true, stop); err != nil {
			t.Fatal(err)
		}
	}
	for _, path := range append(antigravity.SyncBackupPaths(cfg), plugin, filepath.Dir(store.Path())) {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Errorf("unexpected leftover: %s", path)
		}
	}
	if _, err := os.Stat(other); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{cfg.Antigravity.SettingsPath, cfg.Antigravity.IDESettingsPath} {
		if data, err := os.ReadFile(path); err != nil || !bytes.Contains(data, []byte(`"user"`)) {
			t.Fatalf("lost user settings: %s", path)
		}
	}
}

func TestPurgeGuards(t *testing.T) {
	home, store := maintenanceHome(t)
	if err := store.Save(store.Get()); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"--purge"}, {"--yes"}, {"--purge", "--yes", "--keep-settings"}, {"unexpected"}} {
		if err := cmdUninstall(args); err == nil {
			t.Fatalf("accepted %v", args)
		}
	}
	failed := errors.New("stop failed")
	if err := uninstall(false, true, func() (string, error) { return "", failed }); !errors.Is(err, failed) || !store.Exists() {
		t.Fatalf("unsafe cleanup after stop failed: %v", err)
	}
	t.Setenv("AGY_DC_AI_CONFIG_DIR", home)
	if err := uninstall(false, true, func() (string, error) { t.Fatal("unexpected stop"); return "", nil }); err == nil {
		t.Fatal("accepted non-project directory")
	}
}
