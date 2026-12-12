package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"agy-dc-ai/internal/antigravity"
	"agy-dc-ai/internal/config"
)

func pluginPath(home string) string {
	return filepath.Join(home, ".gemini", "config", "plugins", "agy-dc-ai")
}

// Missing manifests can be repaired, but never replace another plugin or a link.
func checkPlugin(dir string) error {
	info, err := os.Lstat(dir)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("not a plugin directory: %s", dir)
	}
	var manifest struct{ Name string }
	raw, err := os.ReadFile(filepath.Join(dir, "plugin.json"))
	if err == nil && json.Unmarshal(raw, &manifest) == nil && manifest.Name == "agy-dc-ai" {
		return nil
	}
	if os.IsNotExist(err) {
		entries, readErr := os.ReadDir(dir)
		if readErr == nil && len(entries) == 0 {
			return nil
		}
		if _, statErr := os.Stat(filepath.Join(dir, "sidecars", "dcai_studio", "main.mjs")); statErr == nil {
			return nil
		}
	}
	return fmt.Errorf("unrecognized plugin at %s; move it aside before retrying", dir)
}

func restorePlugin(dir, binary string) error {
	if err := checkPlugin(dir); err != nil {
		return err
	}
	parent := filepath.Dir(dir)
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return err
	}
	stage, err := os.MkdirTemp(parent, ".agy-dc-ai-repair-*")
	if err != nil {
		return err
	}
	next, old := filepath.Join(stage, "new"), filepath.Join(stage, "old")
	defer os.Remove(stage)
	defer os.RemoveAll(next)
	if err := extractEmbeddedPlugin(next); err != nil {
		return err
	}
	if err := patchPluginCommand(next, binary); err != nil {
		return err
	}
	err = os.Rename(dir, old)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	if moveErr := os.Rename(next, dir); moveErr != nil {
		if err == nil {
			return errors.Join(moveErr, os.Rename(old, dir))
		}
		return moveErr
	}
	return os.RemoveAll(old)
}

func cmdRepair(args []string) error {
	if len(args) != 0 {
		return errors.New("usage: agy-dc-ai repair")
	}
	return repair(antigravity.InstallService)
}

func repair(install func(string) (string, error)) error {
	store, err := config.NewStore("")
	if err != nil {
		return err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	bin, err := os.Executable()
	if err != nil {
		return err
	}
	if !store.Exists() {
		if err := store.Save(store.Get()); err != nil {
			return err
		}
	}
	cfg := store.Get()
	if err := restorePlugin(pluginPath(home), bin); err != nil {
		return fmt.Errorf("restore plugin: %w", err)
	}
	msg, err := install(bin)
	if err != nil {
		return err
	}
	fmt.Println(msg)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := waitGateway(ctx, antigravity.EndpointBase(cfg)); err != nil {
		return err
	}
	st, err := antigravity.ApplySync(cfg)
	if err != nil {
		return err
	}
	if !st.DesktopHook.Installed || len(st.PendingKeys) != 0 || (st.IDE.Installed && !st.IDE.InSync) {
		return errors.New("Antigravity settings still pending; run agy-dc-ai doctor")
	}
	fmt.Printf("Gateway healthy. Plugin restored, %d models synced. Restart Antigravity.\n", len(st.SyncedKeys))
	return nil
}

func waitGateway(ctx context.Context, base string) error {
	client := http.Client{Timeout: time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	tick := time.NewTicker(200 * time.Millisecond)
	defer tick.Stop()
	for {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/healthz", nil)
		if err != nil {
			return err
		}
		if resp, err := client.Do(req); err == nil {
			var health struct {
				OK      bool
				Service string
			}
			err := json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&health)
			resp.Body.Close()
			if err == nil && resp.StatusCode == http.StatusOK && health.OK && health.Service == "agy-dc-ai" {
				return nil
			}
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("gateway health check failed at %s: %w", base, ctx.Err())
		case <-tick.C:
		}
	}
}

func uninstall(keep, purge bool, stop func() (string, error)) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	plugin := pluginPath(home)
	if err := checkPlugin(plugin); err != nil {
		return err
	}
	var cfg config.Config
	if !keep {
		store, err := config.NewStore("")
		if err != nil {
			return err
		}
		cfg = store.Get()
	}
	var vault string
	if purge {
		vault, err = config.DefaultConfigDir()
		if err != nil {
			return err
		}
		if !filepath.IsAbs(vault) || filepath.Base(filepath.Clean(vault)) != "agy-dc-ai" {
			return fmt.Errorf("refusing purge of custom vault %q", vault)
		}
		for _, path := range []string{vault, filepath.Join(vault, "data")} {
			if info, err := os.Lstat(path); !os.IsNotExist(err) && (err != nil || !info.IsDir()) {
				return fmt.Errorf("unsafe vault path: %s", path)
			}
		}
	}
	msg, err := stop()
	if err != nil {
		return err
	}
	fmt.Println(msg)
	if !keep {
		if _, err := antigravity.RemoveSync(cfg); err != nil {
			return fmt.Errorf("incomplete settings cleanup; backups retained: %w", err)
		}
	}
	if err := os.RemoveAll(plugin); err != nil {
		return err
	}
	if purge {
		if err := purgeData(home, vault, cfg); err != nil {
			return err
		}
	}
	fmt.Println("Uninstalled. Fully quit and reopen Antigravity.")
	return nil
}

func purgeData(home, vault string, cfg config.Config) error {
	paths := antigravity.SyncBackupPaths(cfg)
	if runtime.GOOS == "darwin" {
		paths = append(paths, filepath.Join(home, "Library", "Logs", "agy-dc-ai.log"))
	}
	// Never recursively delete a user-selected config directory.
	for _, name := range []string{"data/metrics.json", "settings-sync.lock", "config.json"} {
		paths = append(paths, filepath.Join(vault, name))
	}
	for _, path := range paths {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	for _, path := range []string{filepath.Join(vault, "data"), vault} {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("vault not empty or inaccessible; review remaining files: %w", err)
		}
	}
	bin, err := os.Executable()
	if err != nil {
		return err
	}
	if runtime.GOOS == "windows" || bin != filepath.Join(home, ".local", "bin", "agy-dc-ai") {
		fmt.Printf("Remove this binary manually if no longer needed: %s\n", bin)
		return nil
	}
	return os.Remove(bin)
}
