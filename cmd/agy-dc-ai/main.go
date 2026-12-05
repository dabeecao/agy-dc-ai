package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"agy-dc-ai/internal/antigravity"
	"agy-dc-ai/internal/config"
	dcaiplugin "agy-dc-ai/internal/plugin"
	"agy-dc-ai/internal/server"
	"agy-dc-ai/internal/telemetry"
)

var version = "0.2.2"

func main() {
	if len(os.Args) < 2 {
		printUsage()
		os.Exit(0)
	}

	cmd := os.Args[1]
	args := os.Args[2:]

	var err error
	switch cmd {
	case "serve":
		err = cmdServe(args)
	case "login", "set-key":
		err = cmdLogin(args)
	case "models":
		err = cmdModels(args)
	case "usage", "billing", "quota":
		err = cmdUsage(args)
	case "test":
		err = cmdTest(args)
	case "test-tools":
		err = cmdTestTools(args)
	case "sync-antigravity":
		err = cmdSyncAntigravity(args)
	case "status":
		err = cmdStatus(args)
	case "doctor":
		err = cmdDoctor(args)
	case "install":
		err = cmdInstall(args)
	case "uninstall":
		err = cmdUninstall(args)
	case "install-plugin":
		err = cmdInstallPlugin(args)
	case "agy":
		err = cmdLaunchAgy(args)
	case "mcp":
		err = cmdMCP(args)
	case "update", "self-update":
		err = cmdUpdate(args)
	case "version", "-v", "--version":
		fmt.Printf("agy-dc-ai v%s\n", version)
	case "help", "-h", "--help":
		printUsage()
	default:
		fmt.Fprintf(os.Stderr, "Unknown command: %s\n\n", cmd)
		printUsage()
		os.Exit(2)
	}

	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
}

func printUsage() {
	fmt.Printf(`agy-dc-ai v%s — DC AI models inside Google Antigravity (App 2.0 / IDE / CLI)

Usage:
  agy-dc-ai login [--api-key-env DC_AI_API_KEY] [--api openai-responses|openai-completions|anthropic-messages|google-generative-ai]  Save DC AI key, fetch models, sync Antigravity
  agy-dc-ai models [list|refresh|enable|disable] [ids...|all]      Manage DC AI models
  agy-dc-ai models endpoint <openai-responses|openai-completions|anthropic-messages|google-generative-ai>  Choose the DC AI wire protocol for all models
  agy-dc-ai usage [--json]                                         Show DC AI quota, balance & recent costs
  agy-dc-ai test [--model id]                                      Probe a DC AI model via the gateway
  agy-dc-ai test-tools [--model id]                                Verify tool calling for a DC AI model
  agy-dc-ai serve [--port 24190] [--config path]                   Start loopback gateway
  agy-dc-ai agy [--model <alias>] [agy args...]                    Launch an isolated agy CLI session via agy-dc-ai
  agy-dc-ai sync-antigravity [--remove] [--unlock-orchestrator]    Sync DC AI models into Antigravity
  agy-dc-ai status                                                 Show live gateway status (JSON)
  agy-dc-ai doctor [--json]                                        Verify vault, Antigravity sync & live DC AI probe
  agy-dc-ai install [--sync]                                       Install background service (systemd / launchd / Windows)
  agy-dc-ai install-plugin [--source ./plugin]                     Install DC AI Studio plugin (Sidecar UI, MCP, Rules, Skill)
  agy-dc-ai update [--check] [--version vX.Y.Z] [--force] [--json] Check or install the latest release binary
  agy-dc-ai uninstall [--keep-settings] [--purge]                  Remove service (--purge also deletes vault, metrics & plugin)
  agy-dc-ai mcp                                                    Run stdio MCP telemetry server for Antigravity
`, version)
}

func cmdServe(args []string) error {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	cfgPath := fs.String("config", "", "Path to config.json vault")
	portFlag := fs.Int("port", 0, "Override listen port on 127.0.0.1")
	_ = fs.Parse(args)

	store, err := config.NewStore(*cfgPath)
	if err != nil {
		return err
	}

	cfg := store.Get()
	if *portFlag > 0 {
		cfg.Server.Port = *portFlag
		if err := store.Save(cfg); err != nil {
			return fmt.Errorf("apply --port %d: %w", *portFlag, err)
		}
	}

	dataDir, err := config.DefaultDataDir()
	if err != nil {
		return err
	}
	tel := telemetry.NewStore(dataDir)
	server.Version = version
	srv := server.New(store, tel)

	addr := srv.ListenAddr()
	httpServer := &http.Server{
		Addr:              addr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 15 * time.Second,
		ReadTimeout:       time.Duration(max(30, cfg.Server.ReadTimeoutSec)) * time.Second,
		// WriteTimeout=0 so long SSE streams (/api/v1/events & :streamGenerateContent) are never cut off.
		WriteTimeout: 0,
		IdleTimeout:  120 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	go func() {
		<-ctx.Done()
		shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = httpServer.Shutdown(shutCtx)
		tel.Flush()
	}()

	fmt.Printf("agy-dc-ai v%s listening on http://%s\n", version, addr)
	fmt.Printf("  DC AI Studio   : Open the DC AI Studio panel in Antigravity\n")
	fmt.Printf("  Gemini Proxy  : http://%s/v1beta/models\n", addr)
	fmt.Printf("  Config Vault  : %s\n", store.Path())

	if err := httpServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		return err
	}
	return nil
}

func cmdSyncAntigravity(args []string) error {
	fs := flag.NewFlagSet("sync-antigravity", flag.ExitOnError)
	cfgPath := fs.String("config", "", "Path to config.json vault")
	remove := fs.Bool("remove", false, "Remove agy-dc-ai entries from settings.json")
	unlock := fs.Bool("unlock-orchestrator", false, "Unlock Orchestrator/Executor mode for tiers whose catalog lacks it (persists to config; =false to disable)")
	_ = fs.Parse(args)

	store, err := config.NewStore(*cfgPath)
	if err != nil {
		return err
	}
	cfg := store.Get()
	fs.Visit(func(f *flag.Flag) {
		if f.Name != "unlock-orchestrator" {
			return
		}
		cfg.Antigravity.UnlockOrchestrator = *unlock
		if serr := store.Save(cfg); serr != nil {
			fmt.Fprintf(os.Stderr, "! Could not persist unlock-orchestrator: %v\n", serr)
		} else {
			pushConfigToRunningGateway(cfg)
			fmt.Printf("✓ Orchestrator unlock %s (restart Antigravity to apply)\n", map[bool]string{true: "enabled", false: "disabled"}[*unlock])
		}
	})
	var st antigravity.SyncStatus
	if *remove {
		st, err = antigravity.RemoveSync(cfg)
		if err != nil {
			return err
		}
		fmt.Printf("Removed agy-dc-ai models from %s (Google OAuth untouched).\n", st.SettingsPath)
		return nil
	}
	st, err = antigravity.ApplySync(cfg)
	if err != nil {
		return err
	}
	fmt.Printf("Synced %d models into %s (backup saved, Google OAuth untouched):\n", len(st.SyncedKeys), st.SettingsPath)
	for _, k := range st.SyncedKeys {
		fmt.Printf("  - %s\n", k)
	}
	return nil
}

func cmdStatus(args []string) error {
	fs := flag.NewFlagSet("status", flag.ExitOnError)
	cfgPath := fs.String("config", "", "Path to config.json vault")
	_ = fs.Parse(args)

	store, err := config.NewStore(*cfgPath)
	if err != nil {
		return err
	}
	base := antigravity.EndpointBase(store.Get())
	client := &http.Client{Timeout: 3 * time.Second}
	resp, err := client.Get(base + "/api/v1/overview")
	if err != nil {
		return fmt.Errorf("gateway offline at %s (start with `agy-dc-ai serve`): %w", base, err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))

	var ov map[string]any
	if err := json.Unmarshal(body, &ov); err != nil {
		return err
	}
	pretty, _ := json.MarshalIndent(map[string]any{
		"endpoint":    ov["endpoint"],
		"ui":          "DC AI Studio plugin",
		"uptimeSec":   ov["uptimeSec"],
		"inFlight":    ov["inFlight"],
		"antigravity": ov["antigravity"],
	}, "", "  ")
	fmt.Println(string(pretty))
	return nil
}

func cmdDoctor(args []string) error {
	fs := flag.NewFlagSet("doctor", flag.ExitOnError)
	cfgPath := fs.String("config", "", "Path to config.json vault")
	jsonOut := fs.Bool("json", false, "Emit machine-readable JSON diagnostics")
	_ = fs.Parse(args)

	store, err := config.NewStore(*cfgPath)
	if err != nil {
		return err
	}
	cfg := store.Get()
	base := antigravity.EndpointBase(cfg)
	valErr := config.ValidateConfig(&cfg)
	st := antigravity.GetSyncStatus(cfg)

	client := &http.Client{Timeout: 3 * time.Second}
	gatewayOnline := false
	if resp, err := client.Get(base + "/healthz"); err == nil {
		resp.Body.Close()
		gatewayOnline = true
	}

	var probes []map[string]any
	if gatewayOnline {
		for _, p := range cfg.Providers {
			if !p.Enabled || len(p.Models) == 0 {
				continue
			}
			payload := fmt.Sprintf(`{"providerId":%q,"modelId":%q}`, p.ID, p.Models[0].ID)
			tClient := &http.Client{Timeout: 25 * time.Second}
			tResp, terr := tClient.Post(base+"/api/v1/providers/test", "application/json", strings.NewReader(payload))
			if terr != nil {
				probes = append(probes, map[string]any{"providerId": p.ID, "modelId": p.Models[0].ID, "ok": false, "error": terr.Error()})
				continue
			}
			var res map[string]any
			_ = json.NewDecoder(tResp.Body).Decode(&res)
			tResp.Body.Close()
			probes = append(probes, res)
		}
	}

	if *jsonOut {
		out := map[string]any{
			"version":       version,
			"configPath":    store.Path(),
			"configExists":  store.Exists(),
			"providers":     len(cfg.Providers),
			"validationOk":  valErr == nil,
			"antigravity":   st,
			"gatewayOnline": gatewayOnline,
			"endpoint":      base,
			"probes":        probes,
		}
		if valErr != nil {
			out["validationError"] = valErr.Error()
		}
		b, _ := json.MarshalIndent(out, "", "  ")
		fmt.Println(string(b))
		return nil
	}

	fmt.Println("agy-dc-ai Doctor Diagnostics")
	fmt.Println("===========================")
	fmt.Printf("[Config Vault]     %s (exists=%v, providers=%d)\n", store.Path(), store.Exists(), len(cfg.Providers))
	if valErr != nil {
		fmt.Printf("  ✗ Validation error: %v\n", valErr)
	} else {
		fmt.Println("  ✓ Security & SSRF validation passed")
	}
	dp := dcaiProvider(cfg)
	enabledModels := 0
	for _, m := range dp.Models {
		if m.Enabled {
			enabledModels++
		}
	}
	fmt.Printf("[DC AI]            %s (key=%v, enabled=%v, models=%d/%d)\n", dp.BaseURL, !dp.APIKey.IsEmpty(), dp.Enabled, enabledModels, len(dp.Models))
	if dp.APIKey.IsEmpty() {
		fmt.Println("  ! No API key yet — run `agy-dc-ai login`")
	}
	fmt.Printf("[Antigravity App]  %s (inSync=%v, synced=%d, pending=%d)\n", st.SettingsPath, st.InSync, len(st.SyncedKeys), len(st.PendingKeys))
	if st.IDE.Installed {
		fmt.Printf("[Antigravity IDE]  %s (inSync=%v)\n", st.IDE.SettingsPath, st.IDE.InSync)
		if st.IDE.Note != "" {
			fmt.Printf("  ! %s\n", st.IDE.Note)
		}
	} else {
		fmt.Println("[Antigravity IDE]  - Not detected (App 2.0 / CLI integration only)")
	}

	if gatewayOnline {
		fmt.Printf("[Gateway]          ✓ Running at %s (UI: DC AI Studio plugin)\n", base)
		for _, res := range probes {
			if ok, _ := res["ok"].(bool); ok {
				fmt.Printf("  ✓ Probe %v/%v OK (%vms)\n", res["providerId"], res["modelId"], res["latencyMs"])
			} else {
				fmt.Printf("  ✗ Probe %v/%v FAILED: %v\n", res["providerId"], res["modelId"], res["error"])
			}
		}
	} else {
		fmt.Printf("[Gateway]          - Offline at %s (start with `agy-dc-ai serve` or `agy-dc-ai install`)\n", base)
	}
	return nil
}

func cmdInstall(args []string) error {
	fs := flag.NewFlagSet("install", flag.ExitOnError)
	syncAgy := fs.Bool("sync", true, "Also install Antigravity desktop hook & sync customModelsConfig")
	unlock := fs.Bool("unlock-orchestrator", false, "Unlock Orchestrator/Executor mode for tiers whose catalog lacks it (persists to config)")
	_ = fs.Parse(args)

	store, err := config.NewStore("")
	if err == nil && !store.Exists() {
		if serr := store.Save(store.Get()); serr == nil {
			fmt.Printf("✓ Initialized 0600 config vault: %s\n", store.Path())
		}
	}

	msg, err := antigravity.InstallService("")
	if err != nil {
		return err
	}
	fmt.Println("✓", msg)

	if *syncAgy && store != nil {
		cfg := store.Get()
		fs.Visit(func(f *flag.Flag) {
			if f.Name == "unlock-orchestrator" {
				cfg.Antigravity.UnlockOrchestrator = *unlock
				if serr := store.Save(cfg); serr == nil {
					pushConfigToRunningGateway(cfg)
					fmt.Printf("✓ Orchestrator unlock %s\n", map[bool]string{true: "enabled", false: "disabled"}[*unlock])
				}
			}
		})
		if st, serr := antigravity.ApplySync(cfg); serr == nil {
			fmt.Printf("✓ Antigravity integration active (%d models synced, %s)\n", len(st.SyncedKeys), st.SettingsPath)
		} else {
			fmt.Fprintf(os.Stderr, "! Antigravity sync note: %v\n", serr)
		}
	}
	return nil
}

func cmdUninstall(args []string) error {
	fs := flag.NewFlagSet("uninstall", flag.ExitOnError)
	keep := fs.Bool("keep-settings", false, "Keep customModelsConfig in Antigravity settings.json")
	purge := fs.Bool("purge", false, "Delete vault config, telemetry data, and installed Antigravity plugin")
	_ = fs.Parse(args)

	msg, err := antigravity.UninstallService()
	if err != nil {
		return err
	}
	fmt.Println("✓", msg)

	if !*keep {
		if store, err := config.NewStore(""); err == nil {
			if st, rerr := antigravity.RemoveSync(store.Get()); rerr == nil {
				fmt.Printf("✓ Cleaned agy-dc-ai entries from %s\n", st.SettingsPath)
			}
		}
	}

	if *purge {
		if cfgDir, err := config.DefaultConfigDir(); err == nil && cfgDir != "" {
			clean := filepath.Clean(cfgDir)
			if filepath.Base(clean) == "agy-dc-ai" {
				_ = os.RemoveAll(clean)
				fmt.Printf("✓ Purged config & telemetry vault: %s\n", clean)
			} else {
				fmt.Fprintf(os.Stderr, "! Skipped unsafe --purge on non-agy-dc-ai dir %q; remove files manually\n", clean)
			}
		}
		if home, err := os.UserHomeDir(); err == nil {
			plugDir := filepath.Join(home, ".gemini", "config", "plugins", "agy-dc-ai")
			_ = os.RemoveAll(plugDir)
			fmt.Printf("✓ Removed Antigravity plugin: %s\n", plugDir)
		}
	}
	return nil
}

// cmdLaunchAgy launches an isolated `agy` CLI session routed through our local
// gateway without modifying global OAuth settings.
func cmdLaunchAgy(args []string) error {
	store, err := config.NewStore("")
	if err != nil {
		return err
	}
	cfg := store.Get()
	base := antigravity.EndpointBase(cfg)
	settings, finalArgs, err := agySessionSettings(cfg, args)
	if err != nil {
		return err
	}

	client := &http.Client{Timeout: 2 * time.Second}
	resp, err := client.Get(base + "/healthz")
	if err != nil {
		return fmt.Errorf("agy-dc-ai gateway is not running at %s; start it with `agy-dc-ai serve` or `agy-dc-ai install`: %w", base, err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("agy-dc-ai gateway at %s returned %s from /healthz", base, resp.Status)
	}

	agyBin, err := exec.LookPath("agy")
	if err != nil {
		return fmt.Errorf("`agy` CLI not found in PATH: %w", err)
	}

	file, err := os.CreateTemp("", "agy-dc-ai-settings-*.json")
	if err != nil {
		return fmt.Errorf("create agy session settings: %w", err)
	}
	defer os.Remove(file.Name())
	_, writeErr := file.Write(settings)
	closeErr := file.Close()
	if writeErr != nil {
		return fmt.Errorf("write agy session settings: %w", writeErr)
	}
	if closeErr != nil {
		return fmt.Errorf("close agy session settings: %w", closeErr)
	}
	finalArgs = append([]string{"--settings", file.Name()}, finalArgs...)
	cmd := exec.Command(agyBin, finalArgs...)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	cmd.Env = append(os.Environ(),
		"GEMINI_API_KEY=agy-dc-ai-local",
		"GOOGLE_GEMINI_BASE_URL="+base,
		"AGY_DC_AI_ACTIVE=1",
	)
	return cmd.Run()
}

func agySessionSettings(cfg config.Config, args []string) ([]byte, []string, error) {
	models := antigravity.BuildSessionCustomModels(cfg)
	var settingsArg string
	var hasSettings, hasModel bool
	forward := make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			forward = append(forward, args[i:]...)
			break
		}
		name, value, hasValue := strings.Cut(arg, "=")
		switch name {
		case "--settings", "-settings", "--model", "-model":
			if !hasValue {
				if i+1 == len(args) || args[i+1] == "--" {
					return nil, nil, fmt.Errorf("%s requires a value", name)
				}
				i++
				value = args[i]
			}
			if name == "--settings" || name == "-settings" {
				settingsArg, hasSettings = value, true
				continue
			}
			hasModel = true
			if _, ok := models[config.DefaultModelPrefix+value]; ok {
				value = config.DefaultModelPrefix + value
			}
			forward = append(forward, name+"="+value)
		default:
			forward = append(forward, arg)
			// Do not interpret forwarded flag values as launcher options.
			if !hasValue && i+1 < len(args) {
				switch strings.TrimLeft(name, "-") {
				case "add-dir", "agent", "conversation", "effort", "i", "input-format", "json-schema", "log-file", "mode", "output-format", "p", "print", "print-timeout", "project", "prompt", "prompt-interactive", "r", "resume":
					i++
					forward = append(forward, args[i])
				}
			}
		}
	}
	settings := make(map[string]any)
	if hasSettings {
		raw := []byte(strings.TrimSpace(settingsArg))
		if len(raw) == 0 {
			return nil, nil, fmt.Errorf("--settings requires a JSON object or file path")
		}
		if raw[0] != '{' {
			var err error
			raw, err = os.ReadFile(settingsArg)
			if err != nil {
				return nil, nil, fmt.Errorf("read --settings: %w", err)
			}
		}
		if err := json.Unmarshal(raw, &settings); err != nil {
			return nil, nil, fmt.Errorf("parse --settings: %w", err)
		}
		if settings == nil {
			return nil, nil, fmt.Errorf("--settings must be a JSON object")
		}
	}
	settings["modelProvider"] = "gemini"
	if len(models) > 0 {
		cmc, _ := settings["customModelsConfig"].(map[string]any)
		if cmc == nil {
			if settings["customModelsConfig"] != nil {
				return nil, nil, fmt.Errorf("--settings customModelsConfig must be a JSON object")
			}
			cmc = make(map[string]any)
		}
		custom, _ := cmc["customModels"].(map[string]any)
		if custom == nil {
			if cmc["customModels"] != nil {
				return nil, nil, fmt.Errorf("--settings customModelsConfig.customModels must be a JSON object")
			}
			custom = make(map[string]any)
		}
		for key, model := range models {
			custom[key] = model
		}
		cmc["customModels"] = custom
		settings["customModelsConfig"] = cmc
	}
	raw, err := json.Marshal(settings)
	if err != nil {
		return nil, nil, fmt.Errorf("encode agy session settings: %w", err)
	}
	if !hasModel {
		for _, m := range dcaiProvider(cfg).Models {
			key := antigravity.CLIModelKey(m)
			if _, ok := models[key]; m.Enabled && ok {
				forward = append([]string{"--model", key}, forward...)
				break
			}
		}
	}
	return raw, forward, nil
}

func cmdInstallPlugin(args []string) error {
	fset := flag.NewFlagSet("install-plugin", flag.ExitOnError)
	srcDir := fset.String("source", "", "Path to agy-dc-ai plugin directory (default: ./plugin if present, else the copy embedded in this binary)")
	_ = fset.Parse(args)

	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	dstDir := filepath.Join(home, ".gemini", "config", "plugins", "agy-dc-ai")

	// Source resolution: explicit --source > ./plugin (repo checkout) > embedded copy.
	src := *srcDir
	useEmbedded := false
	if src == "" {
		if _, err := os.Stat(filepath.Join("plugin", "plugin.json")); err == nil {
			src = "plugin"
		} else {
			useEmbedded = true
		}
	} else if _, err := os.Stat(filepath.Join(src, "plugin.json")); err != nil {
		return fmt.Errorf("plugin.json not found in %s", src)
	}

	if useEmbedded {
		if err := os.RemoveAll(dstDir); err != nil {
			return err
		}
		if err := extractEmbeddedPlugin(dstDir); err != nil {
			return err
		}
	} else {
		absSrc, err := filepath.Abs(src)
		if err != nil {
			return err
		}
		absDst, err := filepath.Abs(dstDir)
		if err != nil {
			return err
		}
		if absSrc == absDst {
			fmt.Printf("✓ Antigravity plugin already in place at:\n  %s\n", absDst)
			return nil
		}
		if err := os.RemoveAll(dstDir); err != nil {
			return err
		}
		if err := copyDir(src, dstDir); err != nil {
			return err
		}
	}
	patchInstalledPluginBinaryPaths(dstDir)
	fmt.Printf("✓ Installed Antigravity plugin (Sidecar UI, MCP, Rules, Skill) to:\n  %s\n", dstDir)
	return nil
}

func resolveInstalledBinaryPath(home string) string {
	candidates := []string{
		filepath.Join(home, ".local", "bin", "agy-dc-ai"),
		filepath.Join(home, ".local", "bin", "agy-dc-ai.exe"),
	}
	if localApp := os.Getenv("LOCALAPPDATA"); localApp != "" {
		candidates = append([]string{filepath.Join(localApp, "agy-dc-ai", "bin", "agy-dc-ai.exe")}, candidates...)
	}
	if exe, err := os.Executable(); err == nil {
		candidates = append(candidates, exe)
	}
	for _, c := range candidates {
		if c == "" {
			continue
		}
		if info, err := os.Stat(c); err == nil && !info.IsDir() {
			return c
		}
	}
	return ""
}

func patchInstalledPluginBinaryPaths(dstDir string) {
	home, err := os.UserHomeDir()
	if err != nil {
		return
	}
	binPath := resolveInstalledBinaryPath(home)
	if binPath == "" {
		return
	}

	mcpPath := filepath.Join(dstDir, "mcp_config.json")
	if raw, err := os.ReadFile(mcpPath); err == nil {
		var doc map[string]any
		if json.Unmarshal(raw, &doc) == nil {
			if servers, ok := doc["mcpServers"].(map[string]any); ok {
				if srv, ok := servers["agy-dc-ai-telemetry"].(map[string]any); ok {
					srv["command"] = binPath
					if out, err := json.MarshalIndent(doc, "", "  "); err == nil {
						_ = os.WriteFile(mcpPath, append(out, '\n'), 0o644)
					}
				}
			}
		}
	}
}

func copyDir(src, dst string) error {
	return filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, 0o644)
	})
}

// extractEmbeddedPlugin writes the plugin copy embedded in this binary
// (internal/plugin/dist) to dstDir, so release-binary users get the full
// DC AI Studio plugin without cloning the repository.
func extractEmbeddedPlugin(dstDir string) error {
	return fs.WalkDir(dcaiplugin.Assets, "dist", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel("dist", path)
		if err != nil {
			return err
		}
		target := filepath.Join(dstDir, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		data, err := dcaiplugin.Assets.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, 0o644)
	})
}

func cmdMCP(args []string) error {
	fs := flag.NewFlagSet("mcp", flag.ExitOnError)
	cfgPath := fs.String("config", "", "Path to config.json vault")
	_ = fs.Parse(args)

	store, err := config.NewStore(*cfgPath)
	if err != nil {
		return err
	}
	return antigravity.RunMCPServer(antigravity.EndpointBase(store.Get()))
}
