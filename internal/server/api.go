package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"agy-dc-ai/internal/antigravity"
	"agy-dc-ai/internal/config"
	"agy-dc-ai/internal/dcai"
	"agy-dc-ai/internal/protocol"
)

// protectAdminAPI blocks DNS rebinding (Host check), cross-site browser requests
// (Origin + Sec-Fetch-Site + Content-Type checks), while permitting same-origin
// Web UI calls and non-browser loopback CLI/MCP clients.
func (s *Server) protectAdminAPI(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !isAllowedLoopbackHost(r.Host) {
			writeJSON(w, http.StatusForbidden, map[string]string{
				"error": "non-loopback Host header blocked for security",
			})
			return
		}
		if strings.EqualFold(strings.TrimSpace(r.Header.Get("Sec-Fetch-Site")), "cross-site") {
			writeJSON(w, http.StatusForbidden, map[string]string{
				"error": "cross-site admin API request blocked for security",
			})
			return
		}
		origin := strings.TrimSpace(r.Header.Get("Origin"))
		if origin != "" && !isLoopbackOrigin(origin) {
			writeJSON(w, http.StatusForbidden, map[string]string{
				"error": "cross-origin admin API request blocked for security",
			})
			return
		}
		if origin != "" {
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Vary", "Origin")
		}
		if r.Method == http.MethodOptions {
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE, OPTIONS")
			w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if r.Method == http.MethodPost || r.Method == http.MethodPut || r.Method == http.MethodPatch || r.Method == http.MethodDelete {
			ct := strings.ToLower(strings.TrimSpace(r.Header.Get("Content-Type")))
			if ct != "" && !strings.HasPrefix(ct, "application/json") {
				writeJSON(w, http.StatusUnsupportedMediaType, map[string]string{
					"error": "Content-Type must be application/json",
				})
				return
			}
		}
		next(w, r)
	}
}

func isAllowedLoopbackHost(hostHeader string) bool {
	raw := strings.TrimSpace(hostHeader)
	if raw == "" {
		return false
	}
	host := raw
	if h, _, err := net.SplitHostPort(raw); err == nil {
		host = h
	} else if strings.HasPrefix(raw, "[") && strings.HasSuffix(raw, "]") {
		host = strings.TrimSuffix(strings.TrimPrefix(raw, "["), "]")
	}
	return isLoopbackHostname(host)
}

func isLoopbackOrigin(origin string) bool {
	l := strings.ToLower(origin)
	return strings.HasPrefix(l, "http://127.0.0.1:") ||
		strings.HasPrefix(l, "http://localhost:") ||
		strings.HasPrefix(l, "http://[::1]:") ||
		l == "http://127.0.0.1" ||
		l == "http://localhost" ||
		l == "http://[::1]"
}

func (s *Server) handleOverview(w http.ResponseWriter, _ *http.Request) {
	cfg := s.store.Get()
	type modelBadge struct {
		Ref           string   `json:"ref"`
		Alias         string   `json:"alias"`
		Name          string   `json:"name"`
		ProviderID    string   `json:"providerId"`
		ProviderName  string   `json:"providerName"`
		Enabled       bool     `json:"enabled"`
		Inputs        []string `json:"inputs"`
		ContextWindow int      `json:"contextWindow"`
		MaxTokens     int      `json:"maxTokens"`
		Tags          []string `json:"tags"`
		Reasoning     bool     `json:"reasoning"`
		Efforts       []string `json:"efforts,omitempty"`
		DefaultEffort string   `json:"defaultEffort,omitempty"`
	}
	models := make([]modelBadge, 0)
	for _, p := range cfg.Providers {
		for _, m := range p.Models {
			models = append(models, modelBadge{
				Ref:           p.ID + "/" + m.ID,
				Alias:         m.Alias,
				Name:          m.Name,
				ProviderID:    p.ID,
				ProviderName:  p.Name,
				Enabled:       p.Enabled && m.Enabled,
				Inputs:        m.Inputs,
				ContextWindow: m.ContextWindow,
				MaxTokens:     m.MaxTokens,
				Tags:          m.Tags,
				Reasoning:     m.Reasoning,
				Efforts:       m.Thinking.Efforts,
				DefaultEffort: m.Thinking.DefaultLevel,
			})
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"version":     Version,
		"uptimeSec":   int64(time.Since(s.startedAt).Seconds()),
		"endpoint":    antigravity.EndpointBase(cfg),
		"configPath":  s.store.Path(),
		"inFlight":    s.guard.InFlight(),
		"models":      models,
		"guardrails":  cfg.Guardrails,
		"antigravity": antigravity.GetSyncStatus(cfg),
		"summary":     s.telemetry.Summary(60),
	})
}

func (s *Server) handleGetConfig(w http.ResponseWriter, _ *http.Request) {
	// SecretString.MarshalJSON automatically masks all API keys!
	cfg := s.store.Get()
	writeJSON(w, http.StatusOK, map[string]any{
		"config":     cfg,
		"configPath": s.store.Path(),
		"endpoint":   antigravity.EndpointBase(cfg),
	})
}

func (s *Server) handleUpdateConfig(w http.ResponseWriter, r *http.Request) {
	var incoming config.Config
	if err := json.NewDecoder(io.LimitReader(r.Body, 2<<20)).Decode(&incoming); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON: " + err.Error()})
		return
	}
	updated, err := s.store.UpdateFromAPI(incoming)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	s.guard.UpdateConfig(updated.Guardrails)

	syncParam := strings.TrimSpace(r.URL.Query().Get("sync"))
	if syncParam == "1" || strings.EqualFold(syncParam, "true") {
		st, serr := antigravity.ApplySync(updated)
		if serr != nil {
			writeJSON(w, http.StatusOK, map[string]any{
				"ok":              true,
				"config":          updated,
				"synced":          false,
				"settingsChanged": false,
				"syncError":       serr.Error(),
				"antigravity":     antigravity.GetSyncStatus(updated),
			})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":              true,
			"config":          updated,
			"synced":          true,
			"settingsChanged": st.SettingsChanged,
			"antigravity":     st,
		})
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":          true,
		"config":      updated,
		"antigravity": antigravity.GetSyncStatus(updated),
	})
}

type providerActionReq struct {
	ProviderID    string            `json:"providerId"`
	ModelID       string            `json:"modelId"`
	BaseURL       string            `json:"baseUrl"`
	API           string            `json:"api"`
	AuthType      string            `json:"auth"`
	APIKey        string            `json:"apiKey"`
	CustomHeaders map[string]string `json:"customHeaders"`
}

func isMaskedInput(v string) bool {
	return v == "" || strings.Contains(v, "••••") || v == "[REDACTED]"
}

// resolveActionProvider merges an ad-hoc probe request (possibly carrying a
// masked API key from the Studio UI) with the saved provider of the same id.
// An empty providerId targets the built-in DC AI provider.
func resolveActionProvider(cfg config.Config, req providerActionReq) (config.ProviderConfig, string, error) {
	if strings.TrimSpace(req.ProviderID) == "" {
		req.ProviderID = config.DefaultProviderID
	}
	var saved *config.ProviderConfig
	for i := range cfg.Providers {
		if cfg.Providers[i].ID == req.ProviderID {
			saved = &cfg.Providers[i]
			break
		}
	}

	if strings.TrimSpace(req.BaseURL) == "" && isMaskedInput(req.APIKey) {
		if saved == nil {
			return config.ProviderConfig{}, "", errors.New("provider not found")
		}
		modelID := strings.TrimSpace(req.ModelID)
		if modelID == "" && len(saved.Models) > 0 {
			modelID = saved.Models[0].ID
		}
		if err := config.ValidateUpstreamURL(saved.BaseURL, cfg.Server.AllowInsecureLAN); err != nil {
			return config.ProviderConfig{}, "", err
		}
		return *saved, modelID, nil
	}

	api := config.NormalizeAPIType(req.API)
	if strings.TrimSpace(req.API) == "" && saved != nil {
		api = config.NormalizeAPIType(saved.API)
	}
	if !config.IsSupportedAPI(api) {
		return config.ProviderConfig{}, "", fmt.Errorf("unsupported api type %q", req.API)
	}
	authType := strings.TrimSpace(req.AuthType)
	if authType == "" {
		authType = "bearer"
	}
	baseURL := strings.TrimSpace(req.BaseURL)
	if baseURL == "" {
		if saved != nil {
			baseURL = saved.BaseURL
		} else {
			baseURL = config.DefaultBaseURL
		}
	}
	key := req.APIKey
	if isMaskedInput(key) && saved != nil {
		key = saved.APIKey.Expose()
	} else if strings.Contains(key, "••••") || key == "[REDACTED]" {
		return config.ProviderConfig{}, "", errors.New("replace masked API key placeholder with a real key before testing")
	}

	hdrs := make(map[string]string, len(req.CustomHeaders))
	for hk, hv := range req.CustomHeaders {
		if isMaskedInput(hv) && saved != nil {
			if pv, ok := saved.CustomHeaders[hk]; ok {
				hv = pv
			}
		}
		if strings.TrimSpace(hk) != "" {
			hdrs[hk] = hv
		}
	}

	prov := config.ProviderConfig{
		ID:            req.ProviderID,
		BaseURL:       baseURL,
		API:           api,
		AuthType:      authType,
		APIKey:        config.NewSecret(key),
		CustomHeaders: hdrs,
	}
	if saved != nil {
		prov.Models = saved.Models
	}
	if err := config.ValidateUpstreamURL(prov.BaseURL, cfg.Server.AllowInsecureLAN); err != nil {
		return config.ProviderConfig{}, "", err
	}
	modelID := strings.TrimSpace(req.ModelID)
	if modelID == "" && saved != nil && len(saved.Models) > 0 {
		modelID = saved.Models[0].ID
	}
	return prov, modelID, nil
}

func (s *Server) noRedirectClient() *http.Client {
	c := *s.httpClient
	c.CheckRedirect = func(_ *http.Request, _ []*http.Request) error {
		return errors.New("redirects are disabled for provider connectivity checks")
	}
	return &c
}

// fetchProviderModels lists chat models from DC AI and enriches them with
// models.dev capabilities when enabled.
func (s *Server) fetchProviderModels(ctx context.Context, prov config.ProviderConfig) ([]config.ModelConfig, error) {
	key := ""
	if prov.AuthType != "none" {
		key = prov.APIKey.Expose()
	}
	items, err := dcai.FetchModelsForAPI(ctx, s.noRedirectClient(), prov.BaseURL, key, prov.API)
	if err != nil {
		return nil, errors.New(redactProviderSecrets(err.Error(), prov))
	}
	var idx *dcai.ModelsDevIndex
	if s.store.Get().UseModelsDev() && s.modelsDevFetch != nil {
		idx, _ = s.modelsDevFetch(ctx)
	}
	out := make([]config.ModelConfig, 0, len(items))
	for _, it := range items {
		var dev *dcai.ModelsDevRecord
		if idx != nil {
			dev = idx.Lookup(it.ID)
		}
		if dcai.IsImageModel(it, dev) {
			continue
		}
		out = append(out, dcai.ToModelConfigWithCatalog(it, dev))
	}
	return out, nil
}

// handleDiscoverModels returns DC AI models (with inferred capabilities)
// without persisting them, so the Studio can preview before saving.
func (s *Server) handleDiscoverModels(w http.ResponseWriter, r *http.Request) {
	var req providerActionReq
	if err := json.NewDecoder(io.LimitReader(r.Body, 128*1024)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return
	}
	cfg := s.store.Get()
	prov, _, err := resolveActionProvider(cfg, req)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	models, err := s.fetchProviderModels(ctx, prov)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	urls := dcai.ModelsURLsForAPI(prov.BaseURL, prov.API)
	endpoint := dcai.ModelsURL(prov.BaseURL)
	if len(urls) > 0 {
		endpoint = urls[0]
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":       true,
		"endpoint": endpoint,
		"models":   models,
	})
}

// handleDCAIRefresh fetches DC AI /models, merges them into the saved provider
// (preserving user toggles), saves, and optionally syncs Antigravity.
// Body: {"providerId","apiKey","baseUrl","enableNew":bool,"sync":bool}
func (s *Server) handleDCAIRefresh(w http.ResponseWriter, r *http.Request) {
	var body struct {
		providerActionReq
		EnableNew *bool `json:"enableNew"`
		Sync      bool  `json:"sync"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 128*1024)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return
	}
	cfg := s.store.Get()
	prov, _, err := resolveActionProvider(cfg, body.providerActionReq)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	fetched, err := s.fetchProviderModels(ctx, prov)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	enableNew := true
	if body.EnableNew != nil {
		enableNew = *body.EnableNew
	}
	updated, err := ApplyRefreshedModels(s.store, prov, fetched, enableNew)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	resp := map[string]any{"ok": true, "providerId": prov.ID, "models": len(fetched), "config": updated}
	if body.Sync {
		if st, serr := antigravity.ApplySync(updated); serr != nil {
			resp["syncError"] = serr.Error()
		} else {
			resp["antigravity"] = st
			resp["settingsChanged"] = st.SettingsChanged
		}
	}
	writeJSON(w, http.StatusOK, resp)
}

// ApplyRefreshedModels merges fetched models into the provider identified by
// prov.ID (creating it if missing), enables it, persists the API key/base URL
// from prov.
func ApplyRefreshedModels(store *config.Store, prov config.ProviderConfig, fetched []config.ModelConfig, enableNew bool) (config.Config, error) {
	cfg := store.Get()
	idx := -1
	for i := range cfg.Providers {
		if cfg.Providers[i].ID == prov.ID {
			idx = i
			break
		}
	}
	if idx < 0 {
		np := config.DefaultDCAIProvider()
		np.ID = prov.ID
		if prov.ID != config.DefaultProviderID {
			np.Name = prov.ID
			np.Source = "manual"
		}
		cfg.Providers = append(cfg.Providers, np)
		idx = len(cfg.Providers) - 1
	}
	p := &cfg.Providers[idx]
	p.BaseURL = prov.BaseURL
	p.API = config.NormalizeAPIType(prov.API)
	if prov.AuthType != "" {
		p.AuthType = prov.AuthType
	}
	if !prov.APIKey.IsEmpty() {
		p.APIKey = prov.APIKey
	}
	if len(prov.CustomHeaders) > 0 {
		p.CustomHeaders = prov.CustomHeaders
	}
	p.Models = dcai.MergeModels(p.Models, fetched, enableNew)
	dedupeAliases(&cfg, p.ID)
	p.Enabled = p.AuthType == "none" || !p.APIKey.IsEmpty()
	if err := store.Save(cfg); err != nil {
		return config.Config{}, err
	}
	return store.Get(), nil
}

// dedupeAliases ensures models of providerID don't collide with aliases owned by other providers.
func dedupeAliases(cfg *config.Config, providerID string) {
	used := map[string]bool{}
	for _, p := range cfg.Providers {
		if p.ID == providerID {
			continue
		}
		for _, m := range p.Models {
			used[strings.ToLower(m.Alias)] = true
		}
	}
	for i := range cfg.Providers {
		if cfg.Providers[i].ID != providerID {
			continue
		}
		models := cfg.Providers[i].Models
		for j := range models {
			a := strings.ToLower(strings.TrimSpace(models[j].Alias))
			if a == "" {
				a = strings.ToLower(models[j].ID)
			}
			if used[a] {
				cand := strings.ToLower(providerID) + "-" + a
				for n := 2; used[cand]; n++ {
					cand = fmt.Sprintf("%s-%s-%d", strings.ToLower(providerID), a, n)
				}
				a = cand
			}
			used[a] = true
			models[j].Alias = a
		}
	}
}

// probeResult is the parsed outcome of a unary DC AI probe on either endpoint.
type probeResult struct {
	status    int
	latencyMs int64
	gResp     *protocol.GeminiResponse
	usage     protocol.UsageSnapshot
	endpoint  string
	err       error
}

// runProbe translates gReq for the provider's endpoint, sends it unary, and converts the reply.
func (s *Server) runProbe(ctx context.Context, prov config.ProviderConfig, model config.ModelConfig, gReq *protocol.GeminiRequest, effort string) probeResult {
	api := config.NormalizeAPIType(prov.API)
	opts := protocol.TranslateOptions{Model: model, EffortOverride: effort}
	var payload any
	var endpoint string
	var err error
	res := probeResult{endpoint: endpointTag(api)}
	switch api {
	case config.APIResponses:
		endpoint = dcai.ResponsesURL(prov.BaseURL)
		payload, err = protocol.GeminiToResponses(gReq, opts)
	case config.APIAnthropic:
		endpoint = dcai.AnthropicMessagesURL(prov.BaseURL)
		payload, err = protocol.GeminiToAnthropic(gReq, opts)
	case config.APIGoogle:
		endpoint = dcai.GeminiGenerateURL(prov.BaseURL, model.ID, false)
		payload, err = protocol.PrepareGeminiUpstream(gReq, opts)
	default:
		endpoint = dcai.ChatCompletionsURL(prov.BaseURL)
		payload, err = protocol.GeminiToOpenAI(gReq, opts)
	}
	if err != nil {
		res.err = err
		return res
	}
	b, _ := json.Marshal(payload)
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(b))
	if err != nil {
		res.err = err
		return res
	}
	httpReq.Header.Set("Content-Type", "application/json")
	if prov.AuthType == "" {
		prov.AuthType = "bearer"
	}
	applyProtocolAuth(httpReq, prov, api)

	start := time.Now()
	resp, err := s.noRedirectClient().Do(httpReq)
	res.latencyMs = time.Since(start).Milliseconds()
	if err != nil {
		res.err = errors.New(redactProviderSecrets(err.Error(), prov))
		return res
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 512*1024))
	res.status = resp.StatusCode
	if resp.StatusCode >= 400 {
		msg := redactProviderSecrets(strings.TrimSpace(string(body)), prov)
		if len(msg) > 300 {
			msg = msg[:300]
		}
		res.err = fmt.Errorf("HTTP %d: %s", resp.StatusCode, msg)
		return res
	}
	switch api {
	case config.APIResponses:
		var rResp protocol.ResponsesObject
		if err := json.Unmarshal(body, &rResp); err != nil {
			res.err = fmt.Errorf("upstream /responses did not return JSON: %w", err)
			return res
		}
		res.gResp, res.usage, res.err = protocol.ResponsesUnaryToGemini(&rResp, model.ID)
		return res
	case config.APIAnthropic:
		var aResp protocol.AnthropicResponse
		if err := json.Unmarshal(body, &aResp); err != nil {
			res.err = fmt.Errorf("upstream /v1/messages did not return JSON: %w", err)
			return res
		}
		res.gResp, res.usage, res.err = protocol.AnthropicUnaryToGemini(&aResp, model.ID)
		return res
	case config.APIGoogle:
		res.gResp, res.usage, res.err = protocol.GeminiUnaryPassthrough(body, model.ID)
		return res
	default:
		var oResp protocol.OpenAIResponse
		if err := json.Unmarshal(body, &oResp); err != nil {
			res.err = fmt.Errorf("upstream /chat/completions did not return JSON: %w", err)
			return res
		}
		if err := protocol.ValidateOpenAIUnary(&oResp); err != nil {
			res.err = err
			return res
		}
		res.gResp, res.usage = protocol.OpenAIUnaryToGemini(&oResp, model.ID)
		return res
	}
}

func findModel(prov config.ProviderConfig, modelID string) config.ModelConfig {
	for _, m := range prov.Models {
		if m.ID == modelID {
			return m
		}
	}
	return dcai.ToModelConfig(dcai.ModelItem{ID: modelID})
}

func (s *Server) handleTestProvider(w http.ResponseWriter, r *http.Request) {
	var req providerActionReq
	if err := json.NewDecoder(io.LimitReader(r.Body, 128*1024)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return
	}
	cfg := s.store.Get()
	prov, modelID, err := resolveActionProvider(cfg, req)
	if err != nil {
		status := http.StatusBadRequest
		if err.Error() == "provider not found" {
			status = http.StatusNotFound
		}
		writeJSON(w, status, map[string]string{"error": err.Error()})
		return
	}
	if modelID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "add or select at least one model ID before probing"})
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()

	model := findModel(prov, modelID)
	model.DefaultMaxOut = 256
	model.MaxTokens = max(model.MaxTokens, 256)
	gReq := &protocol.GeminiRequest{
		Contents: []protocol.GeminiContent{{Role: "user", Parts: []protocol.GeminiPart{{Text: "Reply with exactly: OK"}}}},
	}
	// Probe at the lowest effort so reasoning models answer quickly.
	effort := "minimal"
	if model.Thinking.CanDisable {
		effort = "none"
	}
	res := s.runProbe(ctx, prov, model, gReq, effort)
	if res.err != nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok": false, "providerId": prov.ID, "modelId": modelID, "endpoint": res.endpoint,
			"statusCode": res.status, "latencyMs": res.latencyMs, "error": res.err.Error(),
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":           true,
		"providerId":   prov.ID,
		"modelId":      modelID,
		"endpoint":     res.endpoint,
		"statusCode":   res.status,
		"latencyMs":    res.latencyMs,
		"responseId":   res.usage.ResponseID,
		"inputTokens":  res.usage.InputTokens + res.usage.CacheReadTokens,
		"outputTokens": res.usage.OutputTokens,
	})
}

// handleTestTools verifies whether a DC AI model supports Antigravity-style
// function calling end-to-end by requesting a single ping_check tool call.
func (s *Server) handleTestTools(w http.ResponseWriter, r *http.Request) {
	var req providerActionReq
	if err := json.NewDecoder(io.LimitReader(r.Body, 128*1024)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return
	}
	cfg := s.store.Get()
	prov, modelID, err := resolveActionProvider(cfg, req)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if modelID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "add or select at least one model ID before testing tools"})
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 40*time.Second)
	defer cancel()

	gReq := &protocol.GeminiRequest{
		Tools: []protocol.GeminiTool{{
			FunctionDeclarations: []protocol.GeminiFunctionDeclaration{{
				Name:        "ping_check",
				Description: "Echo back a short status check message.",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"message": map[string]any{"type": "string"},
					},
					"required": []string{"message"},
				},
			}},
		}},
		ToolConfig: &protocol.GeminiToolConfig{
			FunctionCallingConfig: &protocol.GeminiFunctionCallingConfig{
				Mode:                 "ANY",
				AllowedFunctionNames: []string{"ping_check"},
			},
		},
		Contents: []protocol.GeminiContent{{
			Role:  "user",
			Parts: []protocol.GeminiPart{{Text: "Call the ping_check tool with message \"ok\"."}},
		}},
	}
	model := findModel(prov, modelID)
	model.SupportsTools = true
	model.DefaultMaxOut = 2048
	model.MaxTokens = max(model.MaxTokens, 2048)
	effort := "low"
	if model.Thinking.CanDisable {
		effort = "none"
	}
	res := s.runProbe(ctx, prov, model, gReq, effort)
	if res.err != nil && res.gResp == nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok": false, "providerId": prov.ID, "modelId": modelID, "endpoint": res.endpoint,
			"statusCode": res.status, "latencyMs": res.latencyMs, "error": res.err.Error(),
		})
		return
	}
	gResp, parseErr, statusCode, latencyMs := res.gResp, res.err, res.status, res.latencyMs

	toolCalled := false
	toolName := ""
	if gResp != nil {
		for _, c := range gResp.Candidates {
			if c.Content == nil {
				continue
			}
			for _, p := range c.Content.Parts {
				if p.FunctionCall != nil {
					toolCalled = true
					toolName = p.FunctionCall.Name
					break
				}
			}
		}
	}

	errMsg := ""
	if !toolCalled {
		errMsg = "upstream accepted request but did not emit a tool call"
		if parseErr != nil {
			errMsg = parseErr.Error()
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":         toolCalled,
		"toolCalled": toolCalled,
		"toolName":   toolName,
		"endpoint":   res.endpoint,
		"providerId": prov.ID,
		"modelId":    modelID,
		"statusCode": statusCode,
		"latencyMs":  latencyMs,
		"error":      errMsg,
	})
}

func (s *Server) handleAntigravitySync(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Action string `json:"action"` // "apply" or "remove"
	}
	_ = json.NewDecoder(io.LimitReader(r.Body, 16384)).Decode(&body)

	cfg := s.store.Get()
	var st antigravity.SyncStatus
	var err error
	if body.Action == "remove" {
		st, err = antigravity.RemoveSync(cfg)
	} else {
		st, err = antigravity.ApplySync(cfg)
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":              true,
		"settingsChanged": st.SettingsChanged,
		"antigravity":     st,
	})
}

func (s *Server) handleLiveEvents(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "streaming unsupported"})
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")

	ch, unsub := s.telemetry.Subscribe()
	defer unsub()

	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()

	_, _ = io.WriteString(w, ": connected\n\n")
	flusher.Flush()

	for {
		select {
		case <-r.Context().Done():
			return
		case ev, open := <-ch:
			if !open {
				return
			}
			b, err := json.Marshal(ev)
			if err != nil {
				continue
			}
			_, _ = fmt.Fprintf(w, "event: request\ndata: %s\n\n", b)
			flusher.Flush()
		case <-ticker.C:
			_, _ = io.WriteString(w, ": ping\n\n")
			flusher.Flush()
		}
	}
}

// handleReloadConfig re-reads the on-disk vault after a CLI change.
func (s *Server) handleReloadConfig(w http.ResponseWriter, _ *http.Request) {
	if err := s.store.Load(); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	cfg := s.store.Get()
	s.guard.UpdateConfig(cfg.Guardrails)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleResetMetrics(w http.ResponseWriter, _ *http.Request) {
	s.telemetry.Reset()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
