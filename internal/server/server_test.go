package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agy-dc-ai/internal/config"
	"agy-dc-ai/internal/dcai"
	"agy-dc-ai/internal/protocol"
	"agy-dc-ai/internal/telemetry"
	"agy-dc-ai/internal/updater"
)

func TestEndToEndGeminiToDCAIProxyAndUI(t *testing.T) {
	// 1. Spin up mock DC AI (OpenAI chat completions) upstream (unary and SSE)
	var lastReq protocol.OpenAIRequest
	mockUpstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		if r.Header.Get("Authorization") != "Bearer sk-secret-unit-test" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		var req protocol.OpenAIRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		lastReq = req
		if req.Stream {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, `data: {"id":"c1","choices":[{"index":0,"delta":{"reasoning_content":"thinking"}}]}`+"\n\n")
			_, _ = io.WriteString(w, `data: {"id":"c1","choices":[{"index":0,"delta":{"content":"Hello from `+req.Model+`"}}]}`+"\n\n")
			_, _ = io.WriteString(w, `data: {"id":"c1","choices":[{"index":0,"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":50,"completion_tokens":12,"prompt_tokens_details":{"cached_tokens":40}}}`+"\n\n")
			_, _ = io.WriteString(w, "data: [DONE]\n\n")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"c2","model":"`+req.Model+`","choices":[{"index":0,"message":{"role":"assistant","content":"Unary reply from `+req.Model+`"},"finish_reason":"stop"}],"usage":{"prompt_tokens":30,"completion_tokens":10}}`)
	}))
	defer mockUpstream.Close()

	// 2. Configure agy-dc-ai server pointing to mock loopback upstream
	dir := t.TempDir()
	store, err := config.NewStore(filepath.Join(dir, "config.json"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	cfg := store.Get()
	flash := dcaiModel("deepseek-v4-flash")
	flash.Alias = "minimax-m3.1-flash"
	flash.ID = "MiniMax-M3.1-Flash"
	cfg.Providers = []config.ProviderConfig{
		{
			ID:       "minimax",
			Name:     "Minimax",
			Enabled:  true,
			API:      "openai-compatible",
			BaseURL:  mockUpstream.URL,
			AuthType: "bearer",
			APIKey:   config.NewSecret("sk-secret-unit-test"),
			Models:   []config.ModelConfig{flash},
		},
		{
			ID:       "qwen",
			Name:     "Qwen",
			Enabled:  true,
			API:      "openai-compatible",
			BaseURL:  mockUpstream.URL,
			AuthType: "bearer",
			APIKey:   config.NewSecret("sk-secret-unit-test"),
			Models: []config.ModelConfig{{
				ID:            "qwen4-max",
				Alias:         "qwen4-max",
				Name:          "Qwen 4 Max",
				Enabled:       true,
				Inputs:        []string{"text", "image", "video"},
				SupportsTools: true,
				ContextWindow: 1000000,
				MaxTokens:     393216,
			}},
		},
	}
	if err := store.Save(cfg); err != nil {
		t.Fatalf("Save: %v", err)
	}

	tel := telemetry.NewStore(filepath.Join(dir, "data"))
	srv := New(store, tel)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// 3. SSE streaming request to MiniMax-M3.1-Flash by alias
	reqBody := `{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`
	res, err := http.Post(ts.URL+"/v1beta/models/minimax-m3.1-flash:streamGenerateContent?alt=sse", "application/json", strings.NewReader(reqBody))
	if err != nil {
		t.Fatalf("SSE post: %v", err)
	}
	bodyBytes, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", res.StatusCode, string(bodyBytes))
	}
	if !strings.Contains(string(bodyBytes), "MiniMax-M3.1-Flash") || !strings.Contains(string(bodyBytes), `"thought":true`) {
		t.Fatalf("expected SSE output with thought + MiniMax-M3.1-Flash, got: %s", string(bodyBytes))
	}
	if lastReq.Thinking == nil || lastReq.Thinking.Type != "enabled" || lastReq.ReasoningEffort != "high" {
		t.Fatalf("expected DC AI thinking+reasoning_effort=high on upstream request, got thinking=%+v effort=%q", lastReq.Thinking, lastReq.ReasoningEffort)
	}

	// 4. Image sent to a text-only model goes to the vision model (vision.autoRoute)
	imgReq := `{"contents":[{"role":"user","parts":[{"text":"describe"},{"inlineData":{"mimeType":"image/png","data":"iVBORw0KGgo="}}]}]}`
	res2, err := http.Post(ts.URL+"/models/minimax-m3.1-flash:generateContent", "application/json", strings.NewReader(imgReq))
	if err != nil {
		t.Fatalf("unary post: %v", err)
	}
	var gResp protocol.GeminiResponse
	_ = json.NewDecoder(res2.Body).Decode(&gResp)
	res2.Body.Close()
	if res2.Header.Get("X-DCAI-Route") != "vision-reroute" || res2.Header.Get("X-DCAI-Model") != "qwen4-max" {
		t.Fatalf("expected vision reroute to qwen4-max, got headers route=%s model=%s", res2.Header.Get("X-DCAI-Route"), res2.Header.Get("X-DCAI-Model"))
	}

	// Unknown models are rejected instead of being swapped for another model.
	res3, err := http.Post(ts.URL+"/models/flash:generateContent", "application/json", strings.NewReader(reqBody))
	if err != nil {
		t.Fatalf("unknown post: %v", err)
	}
	res3.Body.Close()
	if res3.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 for unknown model, got %d", res3.StatusCode)
	}

	// 5. Verify Admin API never leaks raw API keys and blocks cross-origin CSRF
	cfgReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/v1/config", nil)
	cfgRes, err := http.DefaultClient.Do(cfgReq)
	if err != nil {
		t.Fatalf("GET config: %v", err)
	}
	cfgBody, _ := io.ReadAll(cfgRes.Body)
	cfgRes.Body.Close()
	if strings.Contains(string(cfgBody), "sk-secret-unit-test") {
		t.Fatalf("raw API key leaked in /api/v1/config response!")
	}

	evilReq, _ := http.NewRequest(http.MethodPut, ts.URL+"/api/v1/config", bytes.NewReader([]byte(`{}`)))
	evilReq.Header.Set("Origin", "https://evil.example.com")
	evilRes, err := http.DefaultClient.Do(evilReq)
	if err != nil {
		t.Fatalf("CSRF test: %v", err)
	}
	evilRes.Body.Close()
	if evilRes.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 CSRF block, got %d", evilRes.StatusCode)
	}

	// 6. Verify root serves service JSON and the removed web dashboard is gone
	rootRes, err := http.Get(ts.URL + "/")
	if err != nil || rootRes.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on /, got err=%v", err)
	}
	rootBody, _ := io.ReadAll(rootRes.Body)
	rootRes.Body.Close()
	if !strings.Contains(string(rootBody), "agy-dc-ai") {
		t.Fatalf("expected service JSON on /, got %s", rootBody)
	}
	uiRes, err := http.Get(ts.URL + "/ui/")
	if err != nil {
		t.Fatalf("GET /ui/: %v", err)
	}
	uiRes.Body.Close()
	if uiRes.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 on removed /ui/, got %d", uiRes.StatusCode)
	}

	// 7. Verify telemetry recorded both requests
	sum := tel.Summary(10)
	if sum.TotalRequests != 2 {
		t.Fatalf("expected 2 recorded requests, got %d", sum.TotalRequests)
	}
}

func TestAdminSecurityHardeningAndTelemetryRedaction(t *testing.T) {
	echoUpstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/redirect-meta/v1/chat/completions" {
			http.Redirect(w, r, "https://169.254.169.254/latest/meta-data", http.StatusFound)
			return
		}
		http.Error(w, `invalid request echoing SECRET_PROMPT_CANARY_XYZ`, http.StatusBadRequest)
	}))
	defer echoUpstream.Close()

	dir := t.TempDir()
	store, err := config.NewStore(filepath.Join(dir, "config.json"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	cfg := store.Get()
	cfg.Providers = []config.ProviderConfig{{
		ID:            "mm",
		Name:          "MM",
		Enabled:       true,
		API:           "openai-compatible",
		BaseURL:       echoUpstream.URL,
		AuthType:      "bearer",
		APIKey:        config.NewSecret("sk-mm-secret-9999"),
		CustomHeaders: map[string]string{"X-Gateway-Token": "tok-super-secret-header-123"},
		Models: []config.ModelConfig{{
			ID:      "MiniMax-M3.1-Flash",
			Alias:   "minimax-m3.1-flash",
			Enabled: true,
		}},
	}}
	if err := store.Save(cfg); err != nil {
		t.Fatalf("Save: %v", err)
	}

	tel := telemetry.NewStore(filepath.Join(dir, "data"))
	srv := New(store, tel)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// 1. DNS rebinding protection: non-loopback Host header rejected
	hostReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/v1/config", nil)
	hostReq.Host = "evil.example.com:24190"
	hostRes, err := http.DefaultClient.Do(hostReq)
	if err != nil {
		t.Fatalf("host check req: %v", err)
	}
	hostRes.Body.Close()
	if hostRes.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for non-loopback Host, got %d", hostRes.StatusCode)
	}

	// 2. Sec-Fetch-Site: cross-site rejected even without Origin
	sfsReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/v1/overview", nil)
	sfsReq.Header.Set("Sec-Fetch-Site", "cross-site")
	sfsRes, err := http.DefaultClient.Do(sfsReq)
	if err != nil {
		t.Fatalf("sec-fetch-site req: %v", err)
	}
	sfsRes.Body.Close()
	if sfsRes.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for Sec-Fetch-Site cross-site, got %d", sfsRes.StatusCode)
	}

	// 3. GET on destructive/state-changing endpoints rejected (405)
	for _, path := range []string{"/api/v1/metrics/reset", "/api/v1/antigravity/sync", "/api/v1/dcai/refresh"} {
		res, err := http.Get(ts.URL + path)
		if err != nil {
			t.Fatalf("GET %s: %v", path, err)
		}
		res.Body.Close()
		if res.StatusCode != http.StatusMethodNotAllowed {
			t.Fatalf("expected 405 on GET %s, got %d", path, res.StatusCode)
		}
	}

	// 4. Non-JSON Content-Type rejected on mutation (415)
	putReq, _ := http.NewRequest(http.MethodPut, ts.URL+"/api/v1/config", strings.NewReader(`{}`))
	putReq.Header.Set("Content-Type", "text/plain")
	putRes, err := http.DefaultClient.Do(putReq)
	if err != nil {
		t.Fatalf("text/plain PUT: %v", err)
	}
	putRes.Body.Close()
	if putRes.StatusCode != http.StatusUnsupportedMediaType {
		t.Fatalf("expected 415 for text/plain PUT, got %d", putRes.StatusCode)
	}

	// 5. CustomHeaders masked in /api/v1/config
	cfgRes, err := http.Get(ts.URL + "/api/v1/config")
	if err != nil {
		t.Fatalf("GET config: %v", err)
	}
	cfgBody, _ := io.ReadAll(cfgRes.Body)
	cfgRes.Body.Close()
	if strings.Contains(string(cfgBody), "tok-super-secret-header-123") {
		t.Fatalf("raw CustomHeaders value leaked in /api/v1/config: %s", string(cfgBody))
	}

	// 6. Upstream 400 prompt echo never reaches persisted telemetry
	proxyRes, err := http.Post(ts.URL+"/v1beta/models/minimax-m3.1-flash:generateContent", "application/json",
		strings.NewReader(`{"contents":[{"role":"user","parts":[{"text":"SECRET_PROMPT_CANARY_XYZ"}]}]}`))
	if err != nil {
		t.Fatalf("proxy post: %v", err)
	}
	proxyRes.Body.Close()
	sum := tel.Summary(10)
	if len(sum.RecentRequests) != 1 || strings.Contains(sum.RecentRequests[0].Error, "SECRET_PROMPT_CANARY_XYZ") {
		t.Fatalf("prompt text leaked into telemetry error: %+v", sum.RecentRequests)
	}

	// 7. Outbound redirect SSRF blocked
	cfg.Providers[0].BaseURL = echoUpstream.URL + "/redirect-meta"
	_ = store.Save(cfg)
	redirRes, err := http.Post(ts.URL+"/v1beta/models/minimax-m3.1-flash:generateContent", "application/json",
		strings.NewReader(`{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`))
	if err != nil {
		t.Fatalf("redirect test: %v", err)
	}
	redirBody, _ := io.ReadAll(redirRes.Body)
	redirRes.Body.Close()
	if !strings.Contains(string(redirBody), "blocked unsafe redirect") {
		t.Fatalf("expected blocked unsafe redirect error, got %s", string(redirBody))
	}
}

func TestDiscoverModelsDraftProbeAndSyncSave(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("AGY_DC_AI_CONFIG_DIR", filepath.Join(home, ".config", "agy-dc-ai"))
	t.Setenv("SHELL", "/bin/sh")
	t.Setenv("ZDOTDIR", "")

	mockAPI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer sk-draft-123456" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/models":
			_, _ = io.WriteString(w, `{"data":[{"id":"gpt-4.1","name":"GPT 4.1"},{"id":"o4-mini"}]}`)
		case "/v1/chat/completions":
			_, _ = io.WriteString(w, `{"id":"chatcmpl-1","choices":[{"message":{"role":"assistant","content":"OK"}}],"usage":{"prompt_tokens":5,"completion_tokens":2}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer mockAPI.Close()

	store, err := config.NewStore(filepath.Join(home, ".config", "agy-dc-ai", "config.json"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	tel := telemetry.NewStore(t.TempDir())
	srv := New(store, tel)
	srv.modelsDevFetch = nil
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// 1. Discover models on unsaved draft provider
	discRes, err := http.Post(ts.URL+"/api/v1/providers/models", "application/json", strings.NewReader(`{
		"providerId":"openai-1",
		"baseUrl":"`+mockAPI.URL+`/v1",
		"api":"openai-compatible",
		"auth":"bearer",
		"apiKey":"sk-draft-123456"
	}`))
	if err != nil {
		t.Fatalf("discover POST: %v", err)
	}
	var discOut struct {
		OK     bool `json:"ok"`
		Models []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"models"`
	}
	_ = json.NewDecoder(discRes.Body).Decode(&discOut)
	discRes.Body.Close()
	if !discOut.OK || len(discOut.Models) != 2 || discOut.Models[0].ID != "gpt-4.1" {
		t.Fatalf("unexpected discover response: %+v", discOut)
	}

	// 2. Discover rejects SSRF metadata host
	ssrfRes, err := http.Post(ts.URL+"/api/v1/providers/models", "application/json", strings.NewReader(`{
		"baseUrl":"http://169.254.169.254/latest",
		"api":"openai-compatible",
		"auth":"none"
	}`))
	if err != nil {
		t.Fatalf("ssrf discover: %v", err)
	}
	ssrfRes.Body.Close()
	if ssrfRes.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for SSRF metadata discover, got %d", ssrfRes.StatusCode)
	}

	// 3. Probe unsaved draft model directly
	probeRes, err := http.Post(ts.URL+"/api/v1/providers/test", "application/json", strings.NewReader(`{
		"providerId":"openai-1",
		"modelId":"gpt-4.1",
		"baseUrl":"`+mockAPI.URL+`/v1",
		"api":"openai-compatible",
		"auth":"bearer",
		"apiKey":"sk-draft-123456"
	}`))
	if err != nil {
		t.Fatalf("draft probe: %v", err)
	}
	var probeOut struct {
		OK bool `json:"ok"`
	}
	_ = json.NewDecoder(probeRes.Body).Decode(&probeOut)
	probeRes.Body.Close()
	if !probeOut.OK {
		t.Fatalf("expected draft probe OK")
	}

	// 4. PUT /api/v1/config?sync=1 saves vault AND applies Antigravity sync
	cfg := config.DefaultConfig()
	cfg.Providers = []config.ProviderConfig{{
		ID:       "openai-1",
		Name:     "OpenAI 1",
		Enabled:  true,
		API:      "openai-compatible",
		BaseURL:  mockAPI.URL + "/v1",
		AuthType: "bearer",
		Models: []config.ModelConfig{{
			ID: "gpt-4.1", Alias: "gpt-4.1", Name: "GPT 4.1", Enabled: true,
			Inputs: []string{"text"}, ContextWindow: 128000, MaxTokens: 16384, SupportsTools: true,
		}},
	}}
	body, _ := json.Marshal(cfg)
	// Inject raw apiKey into JSON (ProviderConfig.MarshalJSON masks it for API responses)
	var bodyMap map[string]any
	_ = json.Unmarshal(body, &bodyMap)
	bodyMap["providers"].([]any)[0].(map[string]any)["apiKey"] = "sk-draft-123456"
	body, _ = json.Marshal(bodyMap)
	req, _ := http.NewRequest(http.MethodPut, ts.URL+"/api/v1/config?sync=1", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	saveRes, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("sync save PUT: %v", err)
	}
	var saveOut struct {
		OK              bool   `json:"ok"`
		Synced          bool   `json:"synced"`
		SettingsChanged bool   `json:"settingsChanged"`
		Error           string `json:"error"`
		SyncError       string `json:"syncError"`
	}
	_ = json.NewDecoder(saveRes.Body).Decode(&saveOut)
	saveRes.Body.Close()
	if !saveOut.OK || !saveOut.Synced || !saveOut.SettingsChanged {
		t.Fatalf("expected ok=true synced=true settingsChanged=true, got %+v", saveOut)
	}
}

func dcaiModel(id string) config.ModelConfig {
	return dcai.ToModelConfig(dcai.ModelItem{ID: id})
}

func TestDCAIRefreshTestToolsAndClaudeReasoning(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("AGY_DC_AI_CONFIG_DIR", filepath.Join(home, ".config", "agy-dc-ai"))
	t.Setenv("SHELL", "/bin/sh")
	t.Setenv("ZDOTDIR", "")

	var lastChat map[string]any
	mockAPI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer sk-dcai-test" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/models":
			_, _ = io.WriteString(w, `{"data":[{"id":"claude-opus-4-6"},{"id":"deepseek-v4-pro"},{"id":"gpt-image-1"},{"id":"text-embedding-3"}]}`)
		case "/v1/chat/completions":
			lastChat = map[string]any{}
			_ = json.NewDecoder(r.Body).Decode(&lastChat)
			_, _ = io.WriteString(w, `{"id":"c1","choices":[{"message":{"role":"assistant","tool_calls":[{"id":"call_1","type":"function","function":{"name":"ping_check","arguments":"{\"message\":\"ok\"}"}}]},"finish_reason":"tool_calls"}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer mockAPI.Close()

	store, err := config.NewStore(filepath.Join(home, ".config", "agy-dc-ai", "config.json"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	srv := New(store, telemetry.NewStore(filepath.Join(home, "data")))
	srv.modelsDevFetch = nil
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// 1. Refresh fetches /models, drops non-chat models, enables the provider.
	refRes, err := http.Post(ts.URL+"/api/v1/dcai/refresh", "application/json", strings.NewReader(`{
		"baseUrl":"`+mockAPI.URL+`/v1","api":"openai-completions","apiKey":"sk-dcai-test"
	}`))
	if err != nil {
		t.Fatalf("refresh: %v", err)
	}
	var refOut struct {
		OK     bool   `json:"ok"`
		Models int    `json:"models"`
		Error  string `json:"error"`
	}
	_ = json.NewDecoder(refRes.Body).Decode(&refOut)
	refRes.Body.Close()
	if !refOut.OK || refOut.Models != 2 {
		t.Fatalf("unexpected refresh response: %+v", refOut)
	}
	cfg := store.Get()
	p := cfg.Providers[0]
	if p.ID != config.DefaultProviderID || !p.Enabled || p.APIKey.Expose() != "sk-dcai-test" || len(p.Models) != 2 {
		t.Fatalf("unexpected saved DC AI provider: %+v", p)
	}
	if p.Models[0].ID != "claude-opus-4-6" || p.Models[0].Thinking.Format != config.ReasoningFormatClaudeAdaptive {
		t.Fatalf("expected claude-opus-4-6 with claude_adaptive format, got %+v", p.Models[0])
	}

	// 2. Tool-calling probe uses the saved key.
	ttRes, err := http.Post(ts.URL+"/api/v1/providers/test-tools", "application/json", strings.NewReader(`{"modelId":"deepseek-v4-pro"}`))
	if err != nil {
		t.Fatalf("test-tools: %v", err)
	}
	var ttOut struct {
		OK       bool   `json:"ok"`
		ToolName string `json:"toolName"`
		Error    string `json:"error"`
	}
	_ = json.NewDecoder(ttRes.Body).Decode(&ttOut)
	ttRes.Body.Close()
	if !ttOut.OK || ttOut.ToolName != "ping_check" {
		t.Fatalf("expected tool probe OK, got %+v", ttOut)
	}

	// 3. Proxying a Claude adaptive model with @max sends thinking.adaptive + output_config.effort.
	gRes, err := http.Post(ts.URL+"/v1beta/models/dcai/claude-opus-4-6@max:generateContent", "application/json", strings.NewReader(`{
		"contents":[{"role":"user","parts":[{"text":"Ping"}]}]
	}`))
	if err != nil {
		t.Fatalf("proxy: %v", err)
	}
	gRes.Body.Close()
	if gRes.StatusCode != http.StatusOK || gRes.Header.Get("X-DCAI-Route") != "direct" || gRes.Header.Get("X-DCAI-Model") != "claude-opus-4-6" {
		t.Fatalf("expected direct route to claude-opus-4-6, got %d route=%s model=%s", gRes.StatusCode, gRes.Header.Get("X-DCAI-Route"), gRes.Header.Get("X-DCAI-Model"))
	}
	thinking, _ := lastChat["thinking"].(map[string]any)
	outCfg, _ := lastChat["output_config"].(map[string]any)
	if thinking["type"] != "adaptive" || outCfg["effort"] != "max" || lastChat["reasoning_effort"] != nil {
		t.Fatalf("unexpected Claude adaptive payload: %v", lastChat)
	}
}

func TestURLBuildersAndGeminiPathParsing(t *testing.T) {
	m, act, ok := parseGeminiActionPath("/v1beta/models/accounts/fireworks/models/deepseek-v3:streamGenerateContent")
	if !ok || m != "accounts/fireworks/models/deepseek-v3" || act != "streamGenerateContent" {
		t.Fatalf("parseGeminiActionPath fireworks = (%q, %q, %v)", m, act, ok)
	}
	cases := []struct {
		base       string
		wantChat   string
		wantModels string
	}{
		{"https://dc-ai.dabeecao.org/v1", "https://dc-ai.dabeecao.org/v1/chat/completions", "https://dc-ai.dabeecao.org/v1/models"},
		{"https://dc-ai.dabeecao.org/v1/", "https://dc-ai.dabeecao.org/v1/chat/completions", "https://dc-ai.dabeecao.org/v1/models"},
		{"https://custom.example.com", "https://custom.example.com/v1/chat/completions", "https://custom.example.com/v1/models"},
		{"", config.DefaultBaseURL + "/chat/completions", config.DefaultBaseURL + "/models"},
	}
	for _, tc := range cases {
		if got := dcai.ChatCompletionsURL(tc.base); got != tc.wantChat {
			t.Fatalf("ChatCompletionsURL(%q) = %q, want %q", tc.base, got, tc.wantChat)
		}
		if got := dcai.ModelsURL(tc.base); got != tc.wantModels {
			t.Fatalf("ModelsURL(%q) = %q, want %q", tc.base, got, tc.wantModels)
		}
	}
}

func TestSyncEndpointsExposeSettingsChanged(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("AGY_DC_AI_CONFIG_DIR", filepath.Join(home, ".config", "agy-dc-ai"))
	t.Setenv("SHELL", "/bin/sh")
	t.Setenv("ZDOTDIR", "")

	cliSettingsPath := filepath.Join(home, ".gemini", "antigravity-cli", "settings.json")
	ideSettingsPath := filepath.Join(home, ".config", "Antigravity IDE", "User", "settings.json")
	if err := os.MkdirAll(filepath.Dir(ideSettingsPath), 0o755); err != nil {
		t.Fatalf("mkdir IDE settings dir: %v", err)
	}
	if err := os.WriteFile(ideSettingsPath, []byte(`{"editor.fontSize":14}`), 0o600); err != nil {
		t.Fatalf("write initial IDE settings: %v", err)
	}

	store, err := config.NewStore(filepath.Join(home, ".config", "agy-dc-ai", "config.json"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	srv := New(store, telemetry.NewStore(filepath.Join(home, "telemetry")))
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	putConfig := func(cfg config.Config, apiKey string, query string) map[string]any {
		t.Helper()
		raw, err := json.Marshal(cfg)
		if err != nil {
			t.Fatalf("marshal cfg: %v", err)
		}
		var payload map[string]any
		if err := json.Unmarshal(raw, &payload); err != nil {
			t.Fatalf("unmarshal payload: %v", err)
		}
		if providers, ok := payload["providers"].([]any); ok && len(providers) > 0 && apiKey != "" {
			providers[0].(map[string]any)["apiKey"] = apiKey
		}
		body, _ := json.Marshal(payload)
		req, _ := http.NewRequest(http.MethodPut, ts.URL+"/api/v1/config"+query, bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("PUT /api/v1/config%s: %v", query, err)
		}
		defer res.Body.Close()
		if res.StatusCode != http.StatusOK {
			b, _ := io.ReadAll(res.Body)
			t.Fatalf("PUT /api/v1/config%s status %d: %s", query, res.StatusCode, b)
		}
		var out map[string]any
		if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
			t.Fatalf("decode PUT response: %v", err)
		}
		return out
	}

	postSync := func(action string) map[string]any {
		t.Helper()
		payload := `{}`
		if action != "" {
			payload = `{"action":"` + action + `"}`
		}
		res, err := http.Post(ts.URL+"/api/v1/antigravity/sync", "application/json", strings.NewReader(payload))
		if err != nil {
			t.Fatalf("POST /api/v1/antigravity/sync: %v", err)
		}
		defer res.Body.Close()
		if res.StatusCode != http.StatusOK {
			b, _ := io.ReadAll(res.Body)
			t.Fatalf("POST /api/v1/antigravity/sync status %d: %s", res.StatusCode, b)
		}
		var out map[string]any
		if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
			t.Fatalf("decode sync response: %v", err)
		}
		return out
	}

	assertBoolField := func(obj map[string]any, key string, want bool) {
		t.Helper()
		v, exists := obj[key]
		if !exists {
			t.Fatalf("expected key %q in %v", key, obj)
		}
		b, ok := v.(bool)
		if !ok || b != want {
			t.Fatalf("key %q = %#v, want %v", key, v, want)
		}
	}

	cfg := config.DefaultConfig()
	cfg.Antigravity.SettingsPath = cliSettingsPath
	cfg.Antigravity.IDESettingsPath = ideSettingsPath
	cfg.Providers = []config.ProviderConfig{{
		ID:       "p1",
		Name:     "Provider 1",
		Enabled:  true,
		API:      "openai-compatible",
		BaseURL:  "https://api.example.com/v1",
		AuthType: "bearer",
		Models: []config.ModelConfig{{
			ID:      "model-a",
			Alias:   "model-a",
			Name:    "Model A",
			Enabled: true,
		}},
	}}

	// 1. First PUT /api/v1/config?sync=1 changes files on disk -> settingsChanged=true.
	r1 := putConfig(cfg, "sk-key-1", "?sync=1")
	assertBoolField(r1, "ok", true)
	assertBoolField(r1, "synced", true)
	assertBoolField(r1, "settingsChanged", true)
	if _, ok := r1["config"].(map[string]any); !ok {
		t.Fatalf("expected config field preserved in %v", r1)
	}
	agy1, ok := r1["antigravity"].(map[string]any)
	if !ok {
		t.Fatalf("expected antigravity field in %v", r1)
	}
	assertBoolField(agy1, "inSync", true)
	assertBoolField(agy1, "settingsChanged", true)

	// 2. Idempotent PUT /api/v1/config?sync=1 -> top-level settingsChanged=false, antigravity omits it.
	r2 := putConfig(cfg, "sk-key-1", "?sync=1")
	assertBoolField(r2, "ok", true)
	assertBoolField(r2, "synced", true)
	assertBoolField(r2, "settingsChanged", false)
	agy2 := r2["antigravity"].(map[string]any)
	assertBoolField(agy2, "inSync", true)
	if _, exists := agy2["settingsChanged"]; exists {
		t.Fatalf("expected antigravity.settingsChanged omitted when false, got %v", agy2["settingsChanged"])
	}

	// 3. Updating non-sync fields (API key + guardrails) stays settingsChanged=false.
	cfg.Guardrails.MaxConcurrent = 9
	r3 := putConfig(cfg, "sk-key-rotated", "?sync=1")
	assertBoolField(r3, "ok", true)
	assertBoolField(r3, "synced", true)
	assertBoolField(r3, "settingsChanged", false)

	// 4. Adding/enabling a model via PUT /api/v1/config?sync=1 -> settingsChanged=true.
	cfg.Providers[0].Models = append(cfg.Providers[0].Models, config.ModelConfig{
		ID:      "model-b",
		Alias:   "model-b",
		Name:    "Model B",
		Enabled: true,
	})
	r4 := putConfig(cfg, "sk-key-rotated", "?sync=1")
	assertBoolField(r4, "ok", true)
	assertBoolField(r4, "synced", true)
	assertBoolField(r4, "settingsChanged", true)
	assertBoolField(r4["antigravity"].(map[string]any), "settingsChanged", true)

	// 5. POST /api/v1/antigravity/sync when already synced -> top-level settingsChanged=false.
	s1 := postSync("apply")
	assertBoolField(s1, "ok", true)
	assertBoolField(s1, "settingsChanged", false)
	s1Agy := s1["antigravity"].(map[string]any)
	assertBoolField(s1Agy, "inSync", true)
	if _, exists := s1Agy["settingsChanged"]; exists {
		t.Fatalf("expected antigravity.settingsChanged omitted on idempotent POST sync, got %v", s1Agy["settingsChanged"])
	}

	// 6. POST /api/v1/antigravity/sync remove -> true on first remove, false on repeat.
	sRem1 := postSync("remove")
	assertBoolField(sRem1, "ok", true)
	assertBoolField(sRem1, "settingsChanged", true)
	assertBoolField(sRem1["antigravity"].(map[string]any), "settingsChanged", true)

	sRem2 := postSync("remove")
	assertBoolField(sRem2, "ok", true)
	assertBoolField(sRem2, "settingsChanged", false)

	// 7. POST /api/v1/antigravity/sync apply after remove -> true again.
	sReapply := postSync("apply")
	assertBoolField(sReapply, "ok", true)
	assertBoolField(sReapply, "settingsChanged", true)
	assertBoolField(sReapply["antigravity"].(map[string]any), "settingsChanged", true)

	// 8. PUT /api/v1/config?sync=1 when sync errors preserves synced=false, syncError, settingsChanged=false.
	if err := os.WriteFile(cliSettingsPath, []byte("{not valid json"), 0o600); err != nil {
		t.Fatalf("corrupt CLI settings: %v", err)
	}
	rErr := putConfig(cfg, "sk-key-rotated", "?sync=1")
	assertBoolField(rErr, "ok", true)
	assertBoolField(rErr, "synced", false)
	assertBoolField(rErr, "settingsChanged", false)
	if msg, _ := rErr["syncError"].(string); msg == "" {
		t.Fatalf("expected non-empty syncError, got %v", rErr)
	}
}

func TestDCAIBillingEndpointCachesAndForces(t *testing.T) {
	calls := 0
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer sk-bill-1234" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/v1/dashboard/billing/subscription":
			calls++
			_, _ = io.WriteString(w, `{"plan":{"title":"Pro"},"remaining_spendable_usd":12.5,"window_limit":{"limit_usd":10,"used_usd":4}}`)
		case "/v1/usage":
			_, _ = io.WriteString(w, `{"used_today_usd":1,"daily_limit_usd":4,"window_costs":[{"window_id":"w1","cost":250}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer mock.Close()

	dir := t.TempDir()
	store, err := config.NewStore(filepath.Join(dir, "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	srv := New(store, telemetry.NewStore(filepath.Join(dir, "data")))
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	get := func(q string) map[string]any {
		t.Helper()
		res, err := http.Get(ts.URL + "/api/v1/dcai/billing" + q)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var out map[string]any
		_ = json.NewDecoder(res.Body).Decode(&out)
		return out
	}
	if out := get(""); out["ok"] != false || out["hasKey"] != false {
		t.Fatalf("expected no-key response, got %v", out)
	}

	cfg := store.Get()
	cfg.Providers[0].BaseURL = mock.URL + "/v1"
	cfg.Providers[0].APIKey = config.NewSecret("sk-bill-1234")
	cfg.Server.AllowInsecureLAN = true
	if err := store.Save(cfg); err != nil {
		t.Fatal(err)
	}

	out := get("")
	b, _ := out["billing"].(map[string]any)
	win, _ := b["window"].(map[string]any)
	costs, _ := b["windowCosts"].([]any)
	if out["ok"] != true || b["plan"] != "Pro" || win["usedUsd"] != 4.0 || b["dailyRemainingUsd"] != 3.0 || len(costs) != 1 {
		t.Fatalf("unexpected billing payload: %v", out)
	}
	if strings.Contains(fmt.Sprint(out), "sk-bill-1234") {
		t.Fatal("API key leaked in billing response")
	}
	if out := get(""); out["cached"] != true || calls != 1 {
		t.Fatalf("expected cached response, calls=%d out=%v", calls, out)
	}
	if out := get("?force=1"); out["cached"] != false || calls != 2 {
		t.Fatalf("expected forced refresh, calls=%d out=%v", calls, out)
	}
}

func TestResponsesEndpointSelection(t *testing.T) {
	var paths []string
	var lastBody map[string]any
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		lastBody = map[string]any{}
		_ = json.NewDecoder(r.Body).Decode(&lastBody)
		switch r.URL.Path {
		case "/v1/responses":
			if lastBody["stream"] == true {
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = io.WriteString(w, "data: {\"type\":\"response.output_text.delta\",\"delta\":\"via responses\"}\n\n")
				_, _ = io.WriteString(w, "data: {\"type\":\"response.completed\",\"response\":{\"id\":\"r1\",\"status\":\"completed\",\"output\":[],\"usage\":{\"input_tokens\":3,\"output_tokens\":2}}}\n\n")
				return
			}
			_, _ = io.WriteString(w, `{"id":"r2","status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"OK"}]}],"usage":{"input_tokens":3,"output_tokens":1}}`)
		case "/v1/chat/completions":
			_, _ = io.WriteString(w, `{"id":"c","choices":[{"message":{"role":"assistant","content":"via chat"},"finish_reason":"stop"}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer mock.Close()

	dir := t.TempDir()
	store, err := config.NewStore(filepath.Join(dir, "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	cfg := store.Get()
	luna := dcaiModel("gpt-6-luna")
	ds := dcaiModel("deepseek-v4.1-flash")
	cfg.Server.AllowInsecureLAN = true
	cfg.Providers = []config.ProviderConfig{{ID: "dc-ai", Name: "DC AI", Enabled: true, API: config.APIResponses, BaseURL: mock.URL + "/v1",
		AuthType: "bearer", APIKey: config.NewSecret("sk-resp-1234"), Models: []config.ModelConfig{luna, ds}}}
	if err := store.Save(cfg); err != nil {
		t.Fatal(err)
	}
	srv := New(store, telemetry.NewStore(filepath.Join(dir, "data")))
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	res, err := http.Post(ts.URL+"/v1beta/models/dcai/gpt-6-luna@xhigh:streamGenerateContent?alt=sse", "application/json", strings.NewReader(`{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(res.Body)
	res.Body.Close()
	reasoning, _ := lastBody["reasoning"].(map[string]any)
	if res.Header.Get("X-DCAI-Endpoint") != "responses" || !strings.Contains(string(body), "via responses") || reasoning["effort"] != "xhigh" {
		t.Fatalf("provider default responses: endpoint=%s body=%s req=%v", res.Header.Get("X-DCAI-Endpoint"), body, lastBody)
	}

	pr, err := http.Post(ts.URL+"/api/v1/providers/test", "application/json", strings.NewReader(`{"modelId":"gpt-6-luna"}`))
	if err != nil {
		t.Fatal(err)
	}
	var probe map[string]any
	_ = json.NewDecoder(pr.Body).Decode(&probe)
	pr.Body.Close()
	if probe["ok"] != true || probe["endpoint"] != "responses" {
		t.Fatalf("probe should use responses: %v", probe)
	}
	if paths[len(paths)-1] != "/v1/responses" {
		t.Fatalf("unexpected upstream paths %v", paths)
	}

	// Switching the provider endpoint routes every model through chat completions.
	cfg = store.Get()
	cfg.Providers[0].API = config.APIChat
	if err := store.Save(cfg); err != nil {
		t.Fatal(err)
	}
	res, err = http.Post(ts.URL+"/v1beta/models/deepseek-v4.1-flash:generateContent", "application/json", strings.NewReader(`{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	body, _ = io.ReadAll(res.Body)
	res.Body.Close()
	if res.Header.Get("X-DCAI-Endpoint") != "chat" || !strings.Contains(string(body), "via chat") {
		t.Fatalf("chat endpoint: endpoint=%s body=%s", res.Header.Get("X-DCAI-Endpoint"), body)
	}
}

func TestAnthropicAndGoogleProtocols(t *testing.T) {
	var antHeaderAuth, antHeaderVer, gemHeaderAuth string
	var lastGemReq map[string]any
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/messages":
			antHeaderAuth = r.Header.Get("x-api-key")
			antHeaderVer = r.Header.Get("anthropic-version")
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, "data: {\"type\":\"message_start\",\"message\":{\"id\":\"m1\",\"usage\":{\"input_tokens\":5,\"output_tokens\":1}}}\n\n")
			_, _ = io.WriteString(w, "data: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"via anthropic\"}}\n\n")
			_, _ = io.WriteString(w, "data: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"},\"usage\":{\"output_tokens\":2}}\n\n")
		case "/v1beta/models/gemini-4-neon:streamGenerateContent":
			gemHeaderAuth = r.Header.Get("x-goog-api-key")
			lastGemReq = map[string]any{}
			_ = json.NewDecoder(r.Body).Decode(&lastGemReq)
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, "data: {\"responseId\":\"g1\",\"candidates\":[{\"finishReason\":\"STOP\",\"content\":{\"role\":\"model\",\"parts\":[{\"text\":\"via gemini\"}]}}]}\n\n")
		case "/v1beta/models/gemini-4-neon:generateContent":
			gemHeaderAuth = r.Header.Get("x-goog-api-key")
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"responseId":"g2","candidates":[{"finishReason":"STOP","content":{"role":"model","parts":[{"text":"OK"}]}}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer mock.Close()

	dir := t.TempDir()
	store, err := config.NewStore(filepath.Join(dir, "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	cfg := store.Get()
	cfg.Server.AllowInsecureLAN = true
	cfg.Providers = []config.ProviderConfig{{
		ID:       "dc-ai",
		Name:     "DC AI",
		Enabled:  true,
		API:      config.APIAnthropic,
		BaseURL:  mock.URL + "/v1",
		AuthType: "bearer",
		APIKey:   config.NewSecret("sk-proto-1234"),
		Models:   []config.ModelConfig{dcaiModel("claude-opus-4-6"), dcaiModel("gemini-4-neon")},
	}}
	if err := store.Save(cfg); err != nil {
		t.Fatal(err)
	}
	srv := New(store, telemetry.NewStore(filepath.Join(dir, "data")))
	srv.modelsDevFetch = nil
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// 1. Anthropic Messages streaming
	res, err := http.Post(ts.URL+"/v1beta/models/dcai/claude-opus-4-6@high:streamGenerateContent?alt=sse", "application/json", strings.NewReader(`{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.Header.Get("X-DCAI-Endpoint") != "anthropic" || !strings.Contains(string(body), "via anthropic") || antHeaderAuth != "sk-proto-1234" || antHeaderVer != "2023-06-01" {
		t.Fatalf("anthropic proxy failed: endpoint=%s auth=%s ver=%s body=%s", res.Header.Get("X-DCAI-Endpoint"), antHeaderAuth, antHeaderVer, body)
	}

	// 2. Switch to Google Gemini native protocol
	cfg = store.Get()
	cfg.Providers[0].API = config.APIGoogle
	if err := store.Save(cfg); err != nil {
		t.Fatal(err)
	}
	res, err = http.Post(ts.URL+"/v1beta/models/dcai/gemini-4-neon@xhigh:streamGenerateContent?alt=sse", "application/json", strings.NewReader(`{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	body, _ = io.ReadAll(res.Body)
	res.Body.Close()
	genCfg, _ := lastGemReq["generationConfig"].(map[string]any)
	thinkCfg, _ := genCfg["thinkingConfig"].(map[string]any)
	if res.Header.Get("X-DCAI-Endpoint") != "gemini" || !strings.Contains(string(body), "via gemini") || gemHeaderAuth != "sk-proto-1234" || thinkCfg["thinkingLevel"] != "XHIGH" {
		t.Fatalf("google proxy failed: endpoint=%s auth=%s req=%v body=%s", res.Header.Get("X-DCAI-Endpoint"), gemHeaderAuth, lastGemReq, body)
	}

	// 3. Probe on Google Gemini protocol
	pr, err := http.Post(ts.URL+"/api/v1/providers/test", "application/json", strings.NewReader(`{"modelId":"gemini-4-neon"}`))
	if err != nil {
		t.Fatal(err)
	}
	var probe map[string]any
	_ = json.NewDecoder(pr.Body).Decode(&probe)
	pr.Body.Close()
	if probe["ok"] != true || probe["endpoint"] != "gemini" {
		t.Fatalf("expected gemini probe OK, got %v", probe)
	}
}

func TestUpdateCheckEndpoint(t *testing.T) {
	dir := t.TempDir()
	store, err := config.NewStore(filepath.Join(dir, "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	srv := New(store, telemetry.NewStore(filepath.Join(dir, "data")))
	calls := 0
	var nextErr error
	srv.updateCheck = func(_ context.Context) (updater.CheckResult, error) {
		calls++
		if nextErr != nil {
			return updater.CheckResult{}, nextErr
		}
		return updater.CheckResult{
			CurrentVersion:  "v0.2.0",
			LatestVersion:   "v0.3.0",
			UpdateAvailable: true,
			AssetName:       "agy-dc-ai-darwin-arm64",
			ReleaseURL:      "https://github.com/dabeecao/agy-dc-ai/releases/tag/v0.3.0",
			PublishedAt:     "2026-12-03T00:00:00Z",
		}, nil
	}
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// 1. First GET invokes updateCheck and caches result.
	res, err := http.Get(ts.URL + "/api/v1/update")
	if err != nil {
		t.Fatal(err)
	}
	var body map[string]any
	_ = json.NewDecoder(res.Body).Decode(&body)
	res.Body.Close()
	if calls != 1 || body["ok"] != true || body["cached"] != false || body["updateAvailable"] != true || body["latestVersion"] != "v0.3.0" {
		t.Fatalf("unexpected first GET /api/v1/update: calls=%d body=%v", calls, body)
	}

	// 2. Second GET hits cache.
	res2, err := http.Get(ts.URL + "/api/v1/update")
	if err != nil {
		t.Fatal(err)
	}
	var body2 map[string]any
	_ = json.NewDecoder(res2.Body).Decode(&body2)
	res2.Body.Close()
	if calls != 1 || body2["cached"] != true || body2["latestVersion"] != "v0.3.0" {
		t.Fatalf("expected cached second GET: calls=%d body=%v", calls, body2)
	}

	// 3. POST bypasses cache and surfaces errors cleanly.
	nextErr = fmt.Errorf("github api unreachable")
	res3, err := http.Post(ts.URL+"/api/v1/update", "application/json", strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}
	var body3 map[string]any
	_ = json.NewDecoder(res3.Body).Decode(&body3)
	res3.Body.Close()
	if calls != 2 || body3["ok"] != false || body3["cached"] != false || body3["error"] != "github api unreachable" {
		t.Fatalf("unexpected POST error response: calls=%d body=%v", calls, body3)
	}

	// 4. Unsupported HTTP method returns 405.
	req, _ := http.NewRequest(http.MethodDelete, ts.URL+"/api/v1/update", nil)
	res4, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res4.Body.Close()
	if res4.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("expected 405 for DELETE /api/v1/update, got %d", res4.StatusCode)
	}
}
