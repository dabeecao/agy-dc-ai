package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"agy-dc-ai/internal/antigravity"
	"agy-dc-ai/internal/config"
	"agy-dc-ai/internal/dcai"
	"agy-dc-ai/internal/server"
)

// cmdLogin saves the DC AI API key, fetches the model list, and (optionally)
// syncs Antigravity — the one-command setup path.
func cmdLogin(args []string) error {
	fs := flag.NewFlagSet("login", flag.ExitOnError)
	cfgPath := fs.String("config", "", "Path to config.json vault")
	apiKeyFlag := fs.String("api-key", "", "DC AI API key literal (prefer --api-key-env or the interactive prompt)")
	apiKeyEnv := fs.String("api-key-env", "", "Environment variable holding the DC AI API key (e.g. DC_AI_API_KEY)")
	baseURL := fs.String("base-url", "", "DC AI base URL (default "+config.DefaultBaseURL+")")
	apiFlag := fs.String("api", "", "Default endpoint: chat (/v1/chat/completions) or responses (/v1/responses)")
	enableNew := fs.Bool("enable-all", true, "Enable every fetched model (false: add them disabled)")
	syncFlag := fs.Bool("sync", true, "Apply Antigravity sync after saving")
	jsonOut := fs.Bool("json", false, "Emit JSON output")
	_ = fs.Parse(args)

	key, err := resolveAPIKey(*apiKeyFlag, *apiKeyEnv, true)
	if err != nil {
		return err
	}

	store, err := config.NewStore(*cfgPath)
	if err != nil {
		return err
	}
	prov := dcaiProvider(store.Get())
	if strings.TrimSpace(*baseURL) != "" {
		prov.BaseURL = strings.TrimSpace(*baseURL)
	}
	if strings.TrimSpace(*apiFlag) != "" {
		api := config.NormalizeAPIType(*apiFlag)
		if api != config.APIChat && api != config.APIResponses {
			return fmt.Errorf("--api must be chat or responses (got %q)", *apiFlag)
		}
		prov.API = api
	}
	if err := config.ValidateUpstreamURL(prov.BaseURL, store.Get().Server.AllowInsecureLAN); err != nil {
		return err
	}
	if key != "" {
		prov.APIKey = config.NewSecret(key)
	}
	if prov.APIKey.IsEmpty() {
		return errors.New("an API key is required (use --api-key-env DC_AI_API_KEY or run interactively)")
	}
	return refreshAndReport(store, prov, *enableNew, *syncFlag, *jsonOut)
}

// cmdModels lists or refreshes DC AI models.
func cmdModels(args []string) error {
	sub := "list"
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		sub, args = args[0], args[1:]
	}
	fs := flag.NewFlagSet("models "+sub, flag.ExitOnError)
	cfgPath := fs.String("config", "", "Path to config.json vault")
	enableNew := fs.Bool("enable-new", true, "Enable newly discovered models")
	syncFlag := fs.Bool("sync", true, "Apply Antigravity sync after refresh/toggle")
	jsonOut := fs.Bool("json", false, "Emit JSON output")
	positional := parseInterspersed(fs, args)

	store, err := config.NewStore(*cfgPath)
	if err != nil {
		return err
	}
	switch sub {
	case "list", "ls":
		return printModels(store.Get(), *jsonOut)
	case "refresh", "fetch":
		prov := dcaiProvider(store.Get())
		if prov.APIKey.IsEmpty() && prov.AuthType != "none" {
			return errors.New("no DC AI API key saved yet; run `agy-dc-ai login` first")
		}
		return refreshAndReport(store, prov, *enableNew, *syncFlag, *jsonOut)
	case "endpoint", "api":
		if len(positional) == 0 {
			return errors.New("usage: agy-dc-ai models endpoint <chat|responses|default> [model-id|alias ...]  (no ids = provider default)")
		}
		return setEndpoint(store, positional[0], positional[1:])
	case "enable", "disable":
		ids := positional
		if len(ids) == 0 {
			return fmt.Errorf("usage: agy-dc-ai models %s <model-id|alias|all> [...]", sub)
		}
		return toggleModels(store, ids, sub == "enable", *syncFlag)
	default:
		return fmt.Errorf("unknown subcommand %q (use list | refresh | enable | disable | endpoint)", sub)
	}
}

// parseInterspersed parses flags that may appear before or after positional
// arguments (Go's flag package stops at the first positional).
func parseInterspersed(fs *flag.FlagSet, args []string) []string {
	var positional []string
	for {
		_ = fs.Parse(args)
		args = fs.Args()
		if len(args) == 0 {
			return positional
		}
		positional = append(positional, args[0])
		args = args[1:]
	}
}

func endpointLabel(api string) string {
	switch config.NormalizeModelAPI(api) {
	case config.APIResponses:
		return "responses"
	case config.APIChat:
		return "chat"
	default:
		return "default"
	}
}

// setEndpoint sets the provider default endpoint (no ids) or per-model overrides.
func setEndpoint(store *config.Store, value string, ids []string) error {
	api := config.NormalizeModelAPI(value)
	if api != "" && api != config.APIChat && api != config.APIResponses {
		return fmt.Errorf("endpoint must be chat, responses or default (got %q)", value)
	}
	cfg := store.Get()
	changed := 0
	for i := range cfg.Providers {
		p := &cfg.Providers[i]
		if p.ID != config.DefaultProviderID {
			continue
		}
		if len(ids) == 0 {
			if api == "" {
				api = config.APIChat
			}
			p.API = api
			changed++
			break
		}
		want := map[string]bool{}
		for _, id := range ids {
			want[strings.ToLower(strings.TrimPrefix(id, cfg.Antigravity.ModelPrefix))] = true
		}
		all := len(ids) == 1 && strings.EqualFold(ids[0], "all")
		for j := range p.Models {
			m := &p.Models[j]
			if all || want[strings.ToLower(m.ID)] || want[strings.ToLower(m.Alias)] {
				m.API = api
				changed++
			}
		}
	}
	if changed == 0 {
		return errors.New("no matching models (see `agy-dc-ai models list`)")
	}
	if err := store.Save(cfg); err != nil {
		return err
	}
	pushConfigToRunningGateway(store.Get())
	if len(ids) == 0 {
		fmt.Printf("✓ Default DC AI endpoint: %s\n", endpointLabel(api))
	} else {
		fmt.Printf("✓ Set endpoint %s for %d model(s)\n", endpointLabel(api), changed)
	}
	return nil
}

func dcaiProvider(cfg config.Config) config.ProviderConfig {
	for _, p := range cfg.Providers {
		if p.ID == config.DefaultProviderID {
			return p
		}
	}
	return config.DefaultDCAIProvider()
}

func resolveAPIKey(literal, envName string, prompt bool) (string, error) {
	if k := strings.TrimSpace(literal); k != "" {
		return k, nil
	}
	if n := strings.TrimSpace(envName); n != "" {
		k := strings.TrimSpace(os.Getenv(n))
		if k == "" {
			return "", fmt.Errorf("environment variable %q is unset or empty", n)
		}
		return k, nil
	}
	if k := strings.TrimSpace(os.Getenv("DC_AI_API_KEY")); k != "" {
		return k, nil
	}
	if !prompt {
		return "", nil
	}
	if fi, err := os.Stdin.Stat(); err != nil || fi.Mode()&os.ModeCharDevice == 0 {
		return "", nil
	}
	fmt.Print("DC AI API key (get one at https://dc-ai.dabeecao.org; leave empty to keep the saved key): ")
	line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
	return strings.TrimSpace(line), nil
}

func refreshAndReport(store *config.Store, prov config.ProviderConfig, enableNew, doSync, jsonOut bool) error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	key := ""
	if prov.AuthType != "none" {
		key = prov.APIKey.Expose()
	}
	items, err := dcai.FetchModels(ctx, &http.Client{Timeout: 25 * time.Second}, prov.BaseURL, key)
	if err != nil {
		return errors.New(config.RedactText(err.Error(), prov.APIKey))
	}
	fetched := make([]config.ModelConfig, 0, len(items))
	for _, it := range items {
		fetched = append(fetched, dcai.ToModelConfig(it))
	}
	cfg, err := server.ApplyRefreshedModels(store, prov, fetched, enableNew)
	if err != nil {
		return err
	}
	pushConfigToRunningGateway(cfg)

	var st *antigravity.SyncStatus
	if doSync {
		s, serr := antigravity.ApplySync(cfg)
		if serr != nil {
			fmt.Fprintf(os.Stderr, "! Antigravity sync note: %v\n", serr)
		} else {
			st = &s
		}
	}

	if jsonOut {
		out := map[string]any{"ok": true, "providerId": prov.ID, "models": len(fetched), "configPath": store.Path()}
		if st != nil {
			out["antigravity"] = st
		}
		b, _ := json.MarshalIndent(out, "", "  ")
		fmt.Println(string(b))
		return nil
	}
	fmt.Printf("✓ DC AI: %d chat model(s) from %s saved to %s\n", len(fetched), dcai.ModelsURL(prov.BaseURL), store.Path())
	if st != nil {
		fmt.Printf("✓ Synced %d model(s) to Antigravity", len(st.SyncedKeys))
		if st.SettingsChanged {
			fmt.Print(" — restart Antigravity so the model picker reloads")
		}
		fmt.Println()
	}
	return nil
}

func printModels(cfg config.Config, jsonOut bool) error {
	p := dcaiProvider(cfg)
	if jsonOut {
		b, _ := json.MarshalIndent(p.Models, "", "  ")
		fmt.Println(string(b))
		return nil
	}
	if len(p.Models) == 0 {
		fmt.Println("No DC AI models yet. Run `agy-dc-ai login` or `agy-dc-ai models refresh`.")
		return nil
	}
	prefix := cfg.Antigravity.ModelPrefix
	fmt.Printf("Default endpoint: %s\n", endpointLabel(p.API))
	fmt.Printf("%-3s %-40s %-10s %-10s %-44s %s\n", "ON", "ANTIGRAVITY ID", "INPUTS", "ENDPOINT", "REASONING", "CONTEXT")
	for _, m := range p.Models {
		on := " "
		if m.Enabled {
			on = "✓"
		}
		reason := "-"
		if m.Reasoning {
			efforts := m.Thinking.Efforts
			if m.Thinking.CanDisable {
				efforts = append([]string{"none"}, efforts...)
			}
			reason = fmt.Sprintf("%s (default %s)", strings.Join(efforts, "/"), m.Thinking.DefaultLevel)
		}
		ep := endpointLabel(config.EffectiveAPI(p, m))
		if m.API == "" {
			ep += "*"
		}
		fmt.Printf("%-3s %-40s %-10s %-10s %-44s %d\n", on, prefix+m.Alias, strings.Join(m.Inputs, "+"), ep, reason, m.ContextWindow)
	}
	return nil
}

func toggleModels(store *config.Store, ids []string, enable, doSync bool) error {
	cfg := store.Get()
	all := len(ids) == 1 && strings.EqualFold(ids[0], "all")
	want := map[string]bool{}
	for _, id := range ids {
		want[strings.ToLower(strings.TrimPrefix(id, cfg.Antigravity.ModelPrefix))] = true
	}
	changed := 0
	for i := range cfg.Providers {
		if cfg.Providers[i].ID != config.DefaultProviderID {
			continue
		}
		for j := range cfg.Providers[i].Models {
			m := &cfg.Providers[i].Models[j]
			if all || want[strings.ToLower(m.ID)] || want[strings.ToLower(m.Alias)] {
				if m.Enabled != enable {
					m.Enabled = enable
					changed++
				}
			}
		}
	}
	if changed == 0 {
		return errors.New("no matching models changed (see `agy-dc-ai models list`)")
	}
	if err := store.Save(cfg); err != nil {
		return err
	}
	pushConfigToRunningGateway(store.Get())
	fmt.Printf("✓ %s %d model(s)\n", map[bool]string{true: "Enabled", false: "Disabled"}[enable], changed)
	if doSync {
		if st, err := antigravity.ApplySync(store.Get()); err == nil {
			fmt.Printf("✓ Synced %d model(s) to Antigravity\n", len(st.SyncedKeys))
		} else {
			fmt.Fprintf(os.Stderr, "! Antigravity sync note: %v\n", err)
		}
	}
	return nil
}

// pushConfigToRunningGateway reloads the saved vault into a running gateway
// (CLI and gateway are separate processes). Best-effort.
func pushConfigToRunningGateway(cfg config.Config) {
	base := antigravity.EndpointBase(cfg)
	client := &http.Client{Timeout: 3 * time.Second}
	req, err := http.NewRequest(http.MethodPost, base+"/api/v1/config/reload", bytes.NewReader([]byte("{}")))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
}

func cmdTestTools(args []string) error {
	fs := flag.NewFlagSet("test-tools", flag.ExitOnError)
	cfgPath := fs.String("config", "", "Path to config.json vault")
	modelID := fs.String("model", "", "DC AI model ID (defaults to the first model)")
	jsonOut := fs.Bool("json", false, "Emit JSON output")
	_ = fs.Parse(args)
	return callGatewayProbe(*cfgPath, "/api/v1/providers/test-tools", *modelID, *jsonOut, "Tool-calling")
}

func cmdTest(args []string) error {
	fs := flag.NewFlagSet("test", flag.ExitOnError)
	cfgPath := fs.String("config", "", "Path to config.json vault")
	modelID := fs.String("model", "", "DC AI model ID (defaults to the first model)")
	jsonOut := fs.Bool("json", false, "Emit JSON output")
	_ = fs.Parse(args)
	return callGatewayProbe(*cfgPath, "/api/v1/providers/test", *modelID, *jsonOut, "Chat")
}

func callGatewayProbe(cfgPath, path, modelID string, jsonOut bool, label string) error {
	store, err := config.NewStore(cfgPath)
	if err != nil {
		return err
	}
	base := antigravity.EndpointBase(store.Get())
	payload, _ := json.Marshal(map[string]string{
		"providerId": config.DefaultProviderID,
		"modelId":    strings.TrimSpace(modelID),
	})
	client := &http.Client{Timeout: 45 * time.Second}
	resp, err := client.Post(base+path, "application/json", bytes.NewReader(payload))
	if err != nil {
		return fmt.Errorf("gateway offline at %s (start with `agy-dc-ai serve`): %w", base, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 256*1024))
	if jsonOut {
		fmt.Println(string(raw))
		return nil
	}
	var out map[string]any
	_ = json.Unmarshal(raw, &out)
	if ok, _ := out["ok"].(bool); ok {
		fmt.Printf("✓ %s probe passed for %v (%vms)\n", label, out["modelId"], out["latencyMs"])
		return nil
	}
	return fmt.Errorf("%s probe failed: %v", strings.ToLower(label), out["error"])
}

// cmdUsage prints DC AI quota/billing directly from the gateway endpoints
// (does not require the local gateway to be running).
func cmdUsage(args []string) error {
	fs := flag.NewFlagSet("usage", flag.ExitOnError)
	cfgPath := fs.String("config", "", "Path to config.json vault")
	jsonOut := fs.Bool("json", false, "Emit JSON output")
	_ = fs.Parse(args)

	store, err := config.NewStore(*cfgPath)
	if err != nil {
		return err
	}
	prov := dcaiProvider(store.Get())
	if prov.APIKey.IsEmpty() {
		return errors.New("no DC AI API key saved yet; run `agy-dc-ai login` first")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	b, err := dcai.FetchBilling(ctx, &http.Client{Timeout: 12 * time.Second}, prov.BaseURL, prov.APIKey.Expose())
	if err != nil {
		return errors.New(config.RedactText(err.Error(), prov.APIKey))
	}
	if *jsonOut {
		out, _ := json.MarshalIndent(b, "", "  ")
		fmt.Println(string(out))
		return nil
	}

	usd := func(v *float64) string {
		if v == nil {
			return "—"
		}
		s := strings.TrimRight(strings.TrimRight(fmt.Sprintf("%.4f", *v), "0"), ".")
		return "$" + s
	}
	cnt := func(v *float64) string {
		if v == nil {
			return "—"
		}
		return fmtCount(*v)
	}
	pct := func(used, limit *float64) string {
		if used == nil || limit == nil || *limit <= 0 {
			return ""
		}
		p := *used / *limit * 100
		filled := int(min(100, max(0, p)) / 5)
		return fmt.Sprintf("  [%s%s] %.0f%%", strings.Repeat("█", filled), strings.Repeat("░", 20-filled), p)
	}

	title := "DC AI quota & billing"
	if b.AccountName != "" {
		title += " — " + b.AccountName
	}
	fmt.Println(title)
	if b.Plan != "" || b.QuotaPeriod != "" {
		fmt.Printf("  Plan: %s  Period: %s\n", orDash(b.Plan), orDash(b.QuotaPeriod))
	}
	w := b.Window
	fmt.Println("Current window")
	fmt.Printf("  Used %s / Limit %s · Remaining %s%s\n", usd(w.UsedUSD), usd(w.LimitUSD), usd(w.RemainingUSD), pct(w.UsedUSD, w.LimitUSD))
	fmt.Printf("  Requests %s · Tokens %s · Resets %s%s\n", cnt(w.TotalRequests), cnt(w.Tokens), orDash(fmtTime(w.ResetsAt)), resetIn(w.ResetInSeconds))
	fmt.Println("Daily quota")
	fmt.Printf("  Used %s / Limit %s · Remaining %s%s\n", usd(b.DailyUsedUSD), usd(b.DailyLimitUSD), usd(b.DailyRemainingUSD), pct(b.DailyUsedUSD, b.DailyLimitUSD))
	if b.DailyUsedTokens != nil || b.DailyResetsAt != "" {
		fmt.Printf("  Tokens today %s · Resets %s\n", cnt(b.DailyUsedTokens), orDash(fmtTime(b.DailyResetsAt)))
	}
	fmt.Printf("Spendable balance: %s", usd(b.RemainingSpendableUSD))
	if b.HardLimitUSD != nil || b.SoftLimitUSD != nil {
		fmt.Printf("  (hard limit %s, soft limit %s)", usd(b.HardLimitUSD), usd(b.SoftLimitUSD))
	}
	fmt.Println()
	if n := len(b.WindowCosts); n > 0 {
		fmt.Println("Recent windows")
		fmt.Printf("  %-22s %10s %10s %12s\n", "WINDOW", "REQUESTS", "TOKENS", "COST (USD)")
		start := max(0, n-8)
		for i, c := range b.WindowCosts[start:] {
			id := c.ID
			if id == "" {
				id = fmt.Sprintf("#%d", start+i+1)
			}
			if start+i == n-1 {
				id += " (current)"
			}
			fmt.Printf("  %-22s %10s %10s %12s\n", id, cnt(c.Requests), cnt(c.Tokens), usd(c.CostUSD))
		}
	}
	for _, warn := range b.Warnings {
		fmt.Fprintf(os.Stderr, "! %s\n", warn)
	}
	return nil
}

func orDash(s string) string {
	if strings.TrimSpace(s) == "" {
		return "—"
	}
	return s
}

func fmtCount(v float64) string {
	switch {
	case v >= 1e6:
		return fmt.Sprintf("%.2fM", v/1e6)
	case v >= 1e3:
		return fmt.Sprintf("%.1fK", v/1e3)
	default:
		return fmt.Sprintf("%.0f", v)
	}
}

func fmtTime(iso string) string {
	if iso == "" {
		return ""
	}
	t, err := time.Parse(time.RFC3339, iso)
	if err != nil {
		return iso
	}
	return t.Local().Format("2006-01-02 15:04")
}

func resetIn(sec *float64) string {
	if sec == nil || *sec < 0 {
		return ""
	}
	d := time.Duration(*sec) * time.Second
	return fmt.Sprintf(" (in %dh %dm)", int(d.Hours()), int(d.Minutes())%60)
}
