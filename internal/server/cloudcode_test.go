package server

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"agy-dc-ai/internal/config"
	"agy-dc-ai/internal/telemetry"
)

func TestCloudCodeFetchAvailableModelsInjection(t *testing.T) {
	// Mock Google Cloud Code upstream returning native Gemini models
	mockCC := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1internal:fetchAvailableModels" {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		if r.Header.Get("Authorization") != "Bearer test-oauth-token" {
			http.Error(w, "missing oauth", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"models": {
				"gemini-4-neon-high": {"model": "MODEL_PLACEHOLDER_M1", "displayName": "Gemini 4 Neon (High)"}
			},
			"groupedModels": {
				"gemini-4-neon": {"displayName": "Gemini 4 Neon", "supportedThinkingLevels": [{"thinkingSuffix": "high", "thinkingDisplayName": "High"}]}
			},
			"agentModelSorts": [
				{"displayName": "Recommended", "groups": [{"displayName": "Models", "modelIds": ["gemini-4-neon-high"]}]}
			]
		}`))
	}))
	defer mockCC.Close()

	dir := t.TempDir()
	store, err := config.NewStore(filepath.Join(dir, "config.json"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	cfg := store.Get()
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
				Reasoning:     true,
				Inputs:        []string{"text"},
				ContextWindow: 1000000,
				MaxTokens:     512000,
				Thinking:      config.ThinkingConfig{Mode: "anthropic-adaptive", Efforts: []string{"low", "medium", "high"}, DefaultLevel: "high"},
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
				Reasoning:     true,
				Inputs:        []string{"text", "image", "video"},
				ContextWindow: 1000000,
				MaxTokens:     393216,
				Thinking:      config.ThinkingConfig{Mode: "anthropic-adaptive", Efforts: []string{"low", "high", "xhigh"}, DefaultLevel: "high"},
			}},
		},
	}
	if err := store.Save(cfg); err != nil {
		t.Fatalf("Save: %v", err)
	}

	srv := New(store, telemetry.NewStore(filepath.Join(dir, "data")))
	srv.cloudCode.overrideURL = mockCC.URL
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/v1internal:fetchAvailableModels", strings.NewReader(`{}`))
	req.Header.Set("Authorization", "Bearer test-oauth-token")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200, got %d", resp.StatusCode)
	}

	var doc map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&doc); err != nil {
		t.Fatalf("decode: %v", err)
	}

	models := doc["models"].(map[string]any)
	// Native Gemini model must remain intact
	if _, ok := models["gemini-4-neon-high"]; !ok {
		t.Fatalf("native Gemini model was lost")
	}
	// Real models injected cleanly with @effort suffix (no dcai/fast or dcai/pro!)
	mm, ok := models["dcai/minimax-m3.1-flash-high"].(map[string]any)
	if !ok || mm["modelUrl"] != "gemini-api://MiniMax-M3.1-Flash@high" {
		t.Fatalf("expected MiniMax-M3.1-Flash@high injected cleanly, got: %+v", models)
	}
	qw, ok := models["dcai/qwen4-max-high"].(map[string]any)
	if !ok || qw["modelUrl"] != "gemini-api://qwen4-max@high" {
		t.Fatalf("expected qwen4-max@high injected cleanly, got: %+v", models)
	}
	if _, hasFast := models["dcai/fast"]; hasFast {
		t.Fatalf("unexpected dcai/fast alias present")
	}

	grouped := doc["groupedModels"].(map[string]any)
	mmGroup, ok := grouped["dcai/minimax-m3.1-flash"].(map[string]any)
	if !ok || mmGroup["defaultThinkingSuffix"] != "high" {
		t.Fatalf("expected groupedModels entry for MiniMax with defaultThinkingSuffix=high, got %+v", mmGroup)
	}
	qwGroup, ok := grouped["dcai/qwen4-max"].(map[string]any)
	if !ok || qwGroup["defaultThinkingSuffix"] != "high" {
		t.Fatalf("expected groupedModels entry for Qwen with defaultThinkingSuffix=high, got %+v", qwGroup)
	}
}

func TestCloudCodeListExperimentsInjectsDCAIExecutors(t *testing.T) {
	mockCC := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1internal:listExperiments" {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"experimentIds": [123],
			"flags": [
				{"name": "some-other-flag", "boolValue": true},
				{"name": "orchestrator-model-roles", "stringValue": "{\"orchestrators\":[\"gemini-4-neon\"],\"executors\":[\"gemini-4-hydrogen\",\"claude-sonnet-5-5\"]}"}
			]
		}`))
	}))
	defer mockCC.Close()

	dir := t.TempDir()
	store, err := config.NewStore(filepath.Join(dir, "config.json"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	cfg := store.Get()
	cfg.Providers = []config.ProviderConfig{{
		ID:      "qwen",
		Name:    "Qwen",
		Enabled: true,
		API:     "openai-compatible",
		BaseURL: "https://api.qwen.example.com",
		APIKey:  config.NewSecret("sk-qw"),
		Models: []config.ModelConfig{{
			ID: "qwen4-max", Alias: "qwen4-max", Name: "Qwen 4 Max", Enabled: true,
		}},
	}}
	if err := store.Save(cfg); err != nil {
		t.Fatalf("Save: %v", err)
	}

	srv := New(store, telemetry.NewStore(filepath.Join(dir, "data")))
	srv.cloudCode.overrideURL = mockCC.URL
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	resp, err := http.Post(ts.URL+"/v1internal:listExperiments", "application/json", strings.NewReader(`{}`))
	if err != nil {
		t.Fatalf("post: %v", err)
	}
	defer resp.Body.Close()

	var doc struct {
		Flags []struct {
			Name        string `json:"name"`
			StringValue string `json:"stringValue"`
		} `json:"flags"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&doc); err != nil {
		t.Fatalf("decode: %v", err)
	}
	var rolesRaw string
	for _, f := range doc.Flags {
		if f.Name == "orchestrator-model-roles" {
			rolesRaw = f.StringValue
		}
	}
	if rolesRaw == "" {
		t.Fatalf("missing orchestrator-model-roles flag in %+v", doc.Flags)
	}
	var roles struct {
		Orchestrators []string `json:"orchestrators"`
		Executors     []string `json:"executors"`
	}
	if err := json.Unmarshal([]byte(rolesRaw), &roles); err != nil {
		t.Fatalf("unmarshal roles: %v", err)
	}
	wantOrch := []string{"gemini-4-neon", "dcai/qwen4-max"}
	if strings.Join(roles.Orchestrators, ",") != strings.Join(wantOrch, ",") {
		t.Fatalf("expected orchestrators %v, got %v", wantOrch, roles.Orchestrators)
	}
	wantExec := []string{"gemini-4-hydrogen", "claude-sonnet-5-5", "dcai/qwen4-max"}
	if strings.Join(roles.Executors, ",") != strings.Join(wantExec, ",") {
		t.Fatalf("expected executors %v, got %v", wantExec, roles.Executors)
	}
}

func TestAICodeFetchConfigInjectsDCAIExecutors(t *testing.T) {
	mockAI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/v1alpha:fetchConfig" {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"experimentConfig": {
				"enabledExperimentIds": [42],
				"experimentFlags": [
					{"name": "orchestrator-model-roles", "stringValue": "{\"orchestrators\":[\"gemini-4-neon\"],\"executors\":[\"gemini-4-hydrogen\"]}"}
				]
			}
		}`))
	}))
	defer mockAI.Close()

	dir := t.TempDir()
	store, err := config.NewStore(filepath.Join(dir, "config.json"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	cfg := store.Get()
	cfg.Providers = []config.ProviderConfig{{
		ID:      "minimax",
		Name:    "Minimax",
		Enabled: true,
		API:     "openai-compatible",
		BaseURL: "https://api.minimax.example.com",
		APIKey:  config.NewSecret("sk-mm"),
		Models: []config.ModelConfig{{
			ID: "MiniMax-M3.1-Flash", Alias: "minimax-m3.1-flash", Name: "MiniMax M3.1 Flash", Enabled: true,
		}},
	}}
	if err := store.Save(cfg); err != nil {
		t.Fatalf("Save: %v", err)
	}

	srv := New(store, telemetry.NewStore(filepath.Join(dir, "data")))
	srv.cloudCode.aiCodeOverride = mockAI.URL
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	resp, err := http.Get(ts.URL + "/v1alpha:fetchConfig")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200, got %d", resp.StatusCode)
	}

	var doc struct {
		ExperimentConfig struct {
			ExperimentFlags []struct {
				Name        string `json:"name"`
				StringValue string `json:"stringValue"`
			} `json:"experimentFlags"`
		} `json:"experimentConfig"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&doc); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(doc.ExperimentConfig.ExperimentFlags) != 1 {
		t.Fatalf("expected 1 flag, got %+v", doc.ExperimentConfig.ExperimentFlags)
	}
	var roles struct {
		Orchestrators []string `json:"orchestrators"`
		Executors     []string `json:"executors"`
	}
	if err := json.Unmarshal([]byte(doc.ExperimentConfig.ExperimentFlags[0].StringValue), &roles); err != nil {
		t.Fatalf("unmarshal roles: %v", err)
	}
	wantOrch := "gemini-4-neon,dcai/minimax-m3.1-flash"
	if strings.Join(roles.Orchestrators, ",") != wantOrch {
		t.Fatalf("expected orchestrators %s, got %v", wantOrch, roles.Orchestrators)
	}
	want := "gemini-4-hydrogen,dcai/minimax-m3.1-flash"
	if strings.Join(roles.Executors, ",") != want {
		t.Fatalf("expected executors %s, got %v", want, roles.Executors)
	}
}

func TestSanitizeCloudCodeRequestBody(t *testing.T) {
	synthetic := "YWd5LW9wZW5haS1yZWFzb25pbmctdjE6ZXhhbXBsZQ==" // agy-openai-reasoning-v1:example
	anthropic := "YWd5LWFudGhyb3BpYy1zaWctdjE6c2ln"             // agy-anthropic-sig-v1:sig
	tests := []struct {
		name string
		body string
		want map[string]any
	}{
		{
			name: "cloud code function call signature replaced",
			body: `{"request":{"contents":[{"role":"model","parts":[{"functionCall":{"name":"run","args":{}},"thoughtSignature":"` + synthetic + `"}]}]}}`,
			want: map[string]any{"request": map[string]any{"contents": []any{map[string]any{"role": "model", "parts": []any{map[string]any{"functionCall": map[string]any{"name": "run", "args": map[string]any{}}, "thoughtSignature": "c2tpcF90aG91Z2h0X3NpZ25hdHVyZV92YWxpZGF0b3I="}}}}}},
		},
		{
			name: "thought signature removed and thought preserved",
			body: `{"messages":[{"content":[{"type":"thinking","thinking":"ponder","thought_signature":"` + anthropic + `"},{"type":"text","text":"hello","thought_signature":"` + synthetic + `"}]}]}`,
			want: map[string]any{"messages": []any{map[string]any{"content": []any{map[string]any{"type": "thinking", "thinking": "ponder"}, map[string]any{"type": "text", "text": "hello"}}}}},
		},
		{
			name: "snake case function call",
			body: `{"request":{"contents":[{"parts":[{"function_call":{"name":"run"},"thought_signature":"` + synthetic + `"}]}]}}`,
			want: map[string]any{"request": map[string]any{"contents": []any{map[string]any{"parts": []any{map[string]any{"function_call": map[string]any{"name": "run"}, "thought_signature": "c2tpcF90aG91Z2h0X3NpZ25hdHVyZV92YWxpZGF0b3I="}}}}}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out, stripped, modified := sanitizeCloudCodeRequestBody([]byte(tt.body), "")
			if stripped || !modified {
				t.Fatalf("want modified without stripping encoding; got stripped=%v modified=%v", stripped, modified)
			}
			var got map[string]any
			if err := json.Unmarshal(out, &got); err != nil {
				t.Fatalf("unmarshal output: %v", err)
			}
			wantBytes, _ := json.Marshal(tt.want)
			gotBytes, _ := json.Marshal(got)
			if string(gotBytes) != string(wantBytes) {
				t.Fatalf("sanitized JSON mismatch\n got: %s\nwant: %s", gotBytes, wantBytes)
			}
		})
	}
}

func TestSanitizeCloudCodeRequestBodyPreservesNativeSignatureAndFastPath(t *testing.T) {
	raw := []byte(` { "parts" : [{"thoughtSignature":"native-google-signature"}] } `)
	out, stripped, modified := sanitizeCloudCodeRequestBody(raw, "")
	if stripped || modified || string(out) != string(raw) {
		t.Fatalf("native or unchanged body should be forwarded byte-for-byte: stripped=%v modified=%v out=%q", stripped, modified, out)
	}
	plain := []byte(`{"prompt":"no signature"}`)
	out, stripped, modified = sanitizeCloudCodeRequestBody(plain, "")
	if stripped || modified || string(out) != string(plain) {
		t.Fatalf("signature-free fast path changed body: stripped=%v modified=%v out=%q", stripped, modified, out)
	}
}

func TestCloudCodeGzipGenerationRequestSanitizedAndEncodingRemoved(t *testing.T) {
	const synthetic = "YWd5LW9wZW5haS1yZWFzb25pbmctdjE6ZXhhbXBsZQ=="
	var upstreamBody []byte
	var gotEncoding string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamBody, _ = io.ReadAll(r.Body)
		gotEncoding = r.Header.Get("Content-Encoding")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{}`))
	}))
	defer upstream.Close()

	dir := t.TempDir()
	store, err := config.NewStore(filepath.Join(dir, "config.json"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	srv := New(store, telemetry.NewStore(filepath.Join(dir, "data")))
	srv.cloudCode.overrideURL = upstream.URL
	plain := []byte(`{"request":{"contents":[{"parts":[{"functionCall":{"name":"run"},"thoughtSignature":"` + synthetic + `"}]}]}}`)
	var compressed bytes.Buffer
	gz := gzip.NewWriter(&compressed)
	if _, err := gz.Write(plain); err != nil {
		t.Fatalf("gzip write: %v", err)
	}
	if err := gz.Close(); err != nil {
		t.Fatalf("gzip close: %v", err)
	}

	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()
	req, err := http.NewRequest(http.MethodPost, ts.URL+"/v1internal:generateContent", bytes.NewReader(compressed.Bytes()))
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Content-Encoding", "gzip")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected upstream 200, got %d", resp.StatusCode)
	}
	if gotEncoding != "" {
		t.Fatalf("upstream Content-Encoding should be removed, got %q", gotEncoding)
	}
	if bytes.Contains(upstreamBody, []byte(synthetic)) || !bytes.Contains(upstreamBody, []byte("c2tpcF90aG91Z2h0X3NpZ25hdHVyZV92YWxpZGF0b3I=")) {
		t.Fatalf("upstream body wasn't sanitized: %s", upstreamBody)
	}
}

func TestUnlockOrchestratorPlaceholderInjection(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Providers = []config.ProviderConfig{{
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
			Reasoning:     true,
			Inputs:        []string{"text"},
			ContextWindow: 1000000,
			MaxTokens:     393216,
			Roles:         []string{"orchestrator", "executor"},
			Thinking:      config.ThinkingConfig{Mode: "enabled", Efforts: []string{"low", "high"}, DefaultLevel: "high"},
		}},
	}}

	newDoc := func() map[string]any {
		return map[string]any{
			"models": map[string]any{
				"gemini-4-hydrogen-high": map[string]any{"model": "MODEL_PLACEHOLDER_M1", "displayName": "Gemini 4 Hydrogen"},
			},
			"groupedModels": map[string]any{},
		}
	}
	rolesFlag := func() []any {
		return []any{map[string]any{"name": "orchestrator-model-roles", "stringValue": `{"orchestrators":["gemini-4-neon"],"executors":["gemini-4-hydrogen"]}`}}
	}
	decodeRoles := func(t *testing.T, flags []any) (orch, exec string) {
		t.Helper()
		var roles struct {
			Orchestrators []string `json:"orchestrators"`
			Executors     []string `json:"executors"`
		}
		raw, _ := flags[0].(map[string]any)["stringValue"].(string)
		if err := json.Unmarshal([]byte(raw), &roles); err != nil {
			t.Fatalf("unmarshal roles: %v", err)
		}
		return strings.Join(roles.Orchestrators, ","), strings.Join(roles.Executors, ",")
	}

	// Off (default): no placeholder; DCAI appended after native role keys.
	cfg.Antigravity.UnlockOrchestrator = false
	doc := newDoc()
	InjectDCAIModelsIntoCatalog(doc, cfg)
	if _, ok := doc["models"].(map[string]any)["gemini-pro-orchestrator"]; ok {
		t.Fatalf("placeholder injected while unlock disabled")
	}
	orch, exec := decodeRoles(t, injectOrchestratorRolesFlagList(rolesFlag(), cfg))
	if orch != "gemini-4-neon,dcai/qwen4-max" || exec != "gemini-4-hydrogen,dcai/qwen4-max" {
		t.Fatalf("expected native-first roles when disabled, got orch=%s exec=%s", orch, exec)
	}

	// On: enabled placeholder backed by the DCAI model; DCAI leads both lists.
	cfg.Antigravity.UnlockOrchestrator = true
	doc = newDoc()
	InjectDCAIModelsIntoCatalog(doc, cfg)
	ph, ok := doc["models"].(map[string]any)["gemini-pro-orchestrator"].(map[string]any)
	if !ok {
		t.Fatalf("placeholder missing while unlock enabled")
	}
	if ph["modelUrl"] != "gemini-api://qwen4-max@high" {
		t.Fatalf("placeholder modelUrl = %v", ph["modelUrl"])
	}
	if _, disabled := ph["disabled"]; disabled {
		t.Fatalf("placeholder must be enabled")
	}
	orch, exec = decodeRoles(t, injectOrchestratorRolesFlagList(rolesFlag(), cfg))
	if orch != "dcai/qwen4-max,gemini-4-neon" || exec != "dcai/qwen4-max,gemini-4-hydrogen" {
		t.Fatalf("expected DCAI-first roles when enabled, got orch=%s exec=%s", orch, exec)
	}
}

func TestCatalogExposesEveryThinkingLevel(t *testing.T) {
	doc := map[string]any{"models": map[string]any{}, "groupedModels": map[string]any{"gemini-4-neon": map[string]any{}}}
	cfg := config.DefaultConfig()
	cfg.Providers = []config.ProviderConfig{{ID: "dc-ai", Enabled: true, Models: []config.ModelConfig{{
		ID: "deepseek-v4.1-flash", Alias: "deepseek-v4.1-flash", Name: "DeepSeek V4.1 Flash", Enabled: true, Reasoning: true,
		Thinking: config.ThinkingConfig{Mode: "enabled", Efforts: []string{"low", "high", "max"}, DefaultLevel: "high", CanDisable: true},
	}}}}
	InjectDCAIModelsIntoCatalog(doc, cfg)
	g := doc["groupedModels"].(map[string]any)["dcai/deepseek-v4.1-flash"].(map[string]any)
	var got []string
	for _, l := range g["supportedThinkingLevels"].([]map[string]any) {
		got = append(got, l["thinkingSuffix"].(string))
	}
	if strings.Join(got, ",") != "none,low,high,max" || g["defaultThinkingSuffix"] != "high" {
		t.Fatalf("levels=%v default=%v", got, g["defaultThinkingSuffix"])
	}
	models := doc["models"].(map[string]any)
	if e, ok := models["dcai/deepseek-v4.1-flash-max"].(map[string]any); !ok || e["modelUrl"] != "gemini-api://deepseek-v4.1-flash@max" {
		t.Fatalf("missing max variant: %v", models["dcai/deepseek-v4.1-flash-max"])
	}
	first := doc["agentModelSorts"].([]any)[0].(map[string]any)["groups"].([]any)[0].(map[string]any)["modelIds"].([]any)[0]
	if first != "dcai/deepseek-v4.1-flash-high" {
		t.Fatalf("default effort should be listed first, got %v", first)
	}
}

func TestCatalogPreservesXhighAcrossProtocols(t *testing.T) {
	for _, api := range config.SupportedAPIs {
		t.Run(api, func(t *testing.T) {
			models := map[string]any{}
			groups := map[string]any{"existing": map[string]any{}}
			doc := map[string]any{"models": models, "groupedModels": groups}
			cfg := config.DefaultConfig()
			p := &cfg.Providers[0]
			p.Enabled, p.API = true, api
			p.Models = []config.ModelConfig{dcaiModel("gemini-4-neon"), dcaiModel("gemini-helium"), dcaiModel("gemini-4-helium")}
			InjectDCAIModelsIntoCatalog(doc, cfg)
			for _, m := range p.Models {
				key := "dcai/" + m.ID
				group, ok := groups[key].(map[string]any)
				if !ok || group["defaultThinkingSuffix"] != "high" {
					t.Fatalf("%s: missing group or wrong default: %v", key, group)
				}
				var got []string
				for _, level := range group["supportedThinkingLevels"].([]map[string]any) {
					suffix := level["thinkingSuffix"].(string)
					got = append(got, suffix)
					entry, ok := models[key+"-"+suffix].(map[string]any)
					if !ok || entry["modelUrl"] != "gemini-api://"+m.ID+"@"+suffix {
						t.Fatalf("%s: invalid %s variant: %v", key, suffix, entry)
					}
				}
				if strings.Join(got, ",") != "low,medium,high,xhigh" {
					t.Fatalf("%s: unexpected levels %v", key, got)
				}
			}
		})
	}
}
