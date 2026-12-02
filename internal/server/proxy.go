package server

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"agy-dc-ai/internal/config"
	"agy-dc-ai/internal/dcai"
	"agy-dc-ai/internal/protocol"
	"agy-dc-ai/internal/router"
	"agy-dc-ai/internal/telemetry"
)

func (s *Server) handleGeminiProxy(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Path

	// Model discovery: GET /v1beta/models or GET /models
	if r.Method == http.MethodGet && (path == "/v1beta/models" || path == "/models" || path == "/v1beta/models/" || path == "/models/") {
		s.handleListModels(w, r)
		return
	}

	if r.Method != http.MethodPost {
		writeGeminiError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	requestedModel, action, ok := parseGeminiActionPath(path)
	if !ok {
		writeGeminiError(w, http.StatusNotFound, "unsupported Gemini endpoint: "+path)
		return
	}

	// Support explicit variant effort encoded as "<model>@<effort>" (e.g. "qwen4-max@high")
	explicitEffort := ""
	if at := strings.LastIndex(requestedModel, "@"); at > 0 && at < len(requestedModel)-1 {
		explicitEffort = strings.ToLower(strings.TrimSpace(requestedModel[at+1:]))
		requestedModel = strings.TrimSpace(requestedModel[:at])
	}

	// Read bounded body (32MB max for multimodal image/video uploads)
	rawBody, err := io.ReadAll(io.LimitReader(r.Body, 32<<20))
	if err != nil {
		writeGeminiError(w, http.StatusBadRequest, "failed to read request body")
		return
	}

	var gReq protocol.GeminiRequest
	if err := json.Unmarshal(rawBody, &gReq); err != nil {
		writeGeminiError(w, http.StatusBadRequest, "invalid Gemini JSON request: "+err.Error())
		return
	}

	// Fast local token estimation for :countTokens
	if action == "countTokens" {
		writeJSON(w, http.StatusOK, map[string]int{
			"totalTokens": protocol.EstimateTokens(&gReq),
		})
		return
	}

	release, err := s.guard.Acquire()
	if err != nil {
		writeGeminiError(w, http.StatusTooManyRequests, err.Error())
		return
	}
	defer release()

	cfg := s.store.Get()
	hasImage, hasVideo := protocol.DetectMedia(&gReq)
	target, err := router.Resolve(cfg, requestedModel, router.Media{Image: hasImage, Video: hasVideo})
	if err != nil {
		status := http.StatusServiceUnavailable
		if errors.Is(err, router.ErrUnknownModel) {
			status = http.StatusNotFound
		}
		writeGeminiError(w, status, err.Error())
		return
	}
	// Explicit "@effort" from the Antigravity thinking-level picker.
	if explicitEffort != "" {
		target.EffortOverride = explicitEffort
	}

	isStream := action == "streamGenerateContent"
	wantSSE := strings.EqualFold(r.URL.Query().Get("alt"), "sse")
	if isStream && !wantSSE {
		// Default to SSE when Accept asks for event-stream
		if strings.Contains(r.Header.Get("Accept"), "text/event-stream") {
			wantSSE = true
		}
	}

	reqID := newRequestID()
	start := time.Now()
	statusCode, ttftMs, usage, callErr := s.executeTarget(r.Context(), w, cfg, &gReq, target, isStream, wantSSE)
	ev := telemetry.RequestEvent{
		ID:             reqID,
		Timestamp:      time.Now().UTC(),
		RequestedModel: requestedModel,
		ProviderID:     target.Provider.ID,
		ModelID:        target.Model.ID,
		ModelRef:       target.Ref,
		RouteReason:    target.Reason,
		Stream:         isStream,
		StatusCode:     statusCode,
		LatencyMs:      time.Since(start).Milliseconds(),
	}
	if callErr == nil {
		ev.Effort = resolveLoggedEffort(&gReq, target)
		ev.TTFTMs = ttftMs
		ev.InputTokens = usage.InputTokens
		ev.OutputTokens = usage.OutputTokens + usage.ThoughtTokens
		ev.CacheReadTokens = usage.CacheReadTokens
		ev.ContextWindow = target.Model.ContextWindow
		s.telemetry.Record(ev)
		return
	}

	safeErr := redactProviderSecrets(callErr.Error(), target.Provider)
	if ev.StatusCode == 0 {
		ev.StatusCode = http.StatusBadGateway
	}
	ev.Error = sanitizeTelemetryError(ev.StatusCode, safeErr)
	s.telemetry.Record(ev)
	// Headers were already sent mid-stream; nothing more can be written.
	if errors.Is(callErr, errStreamCommitted) {
		return
	}
	status := statusCode
	if status < 400 {
		status = http.StatusBadGateway
	}
	writeGeminiError(w, status, safeErr)
}

var errStreamCommitted = errors.New("stream already committed to client")

func (s *Server) handleListModels(w http.ResponseWriter, _ *http.Request) {
	cfg := s.store.Get()
	list := protocol.GeminiModelList{
		Models: make([]protocol.GeminiModelInfo, 0),
	}
	for _, p := range cfg.Providers {
		if !p.Enabled {
			continue
		}
		for _, m := range p.Models {
			if !m.Enabled {
				continue
			}
			alias := m.Alias
			if alias == "" {
				alias = strings.ToLower(m.ID)
			}
			list.Models = append(list.Models, protocol.GeminiModelInfo{
				Name:                       "models/" + alias,
				DisplayName:                fmt.Sprintf("%s [%s]", m.Name, p.Name),
				Description:                fmt.Sprintf("DC AI via %s — inputs: %s", p.ID, strings.Join(m.Inputs, ",")),
				InputTokenLimit:            m.ContextWindow,
				OutputTokenLimit:           m.MaxTokens,
				SupportedGenerationMethods: []string{"generateContent", "streamGenerateContent", "countTokens"},
			})
		}
	}
	writeJSON(w, http.StatusOK, list)
}

func parseGeminiActionPath(path string) (model string, action string, ok bool) {
	// Support:
	//   /v1beta/models/<model>:<action>
	//   /v1/models/<model>:<action>
	//   /models/<model>:<action>
	//   /models/<prefix>/v1beta/models/<model>:<action>
	//   including model IDs containing "models/" (e.g. accounts/fireworks/models/deepseek-v3)
	p := strings.TrimPrefix(path, "/")
	var rest string
	switch {
	case strings.Contains(p, "v1beta/models/"):
		idx := strings.Index(p, "v1beta/models/")
		rest = p[idx+len("v1beta/models/"):]
	case strings.Contains(p, "v1/models/"):
		idx := strings.Index(p, "v1/models/")
		rest = p[idx+len("v1/models/"):]
	case strings.HasPrefix(p, "models/"):
		rest = strings.TrimPrefix(p, "models/")
	default:
		idx := strings.Index(p, "models/")
		if idx < 0 {
			return "", "", false
		}
		rest = p[idx+len("models/"):]
	}
	colon := strings.LastIndex(rest, ":")
	if colon <= 0 || colon == len(rest)-1 {
		return "", "", false
	}
	model = strings.TrimSpace(rest[:colon])
	action = strings.TrimSpace(rest[colon+1:])
	switch action {
	case "generateContent", "streamGenerateContent", "countTokens":
		return model, action, true
	default:
		return "", "", false
	}
}

func endpointTag(api string) string {
	switch config.NormalizeAPIType(api) {
	case config.APIResponses:
		return "responses"
	case config.APIAnthropic:
		return "anthropic"
	case config.APIGoogle:
		return "gemini"
	default:
		return "chat"
	}
}

func (s *Server) executeTarget(
	ctx context.Context,
	w http.ResponseWriter,
	cfg config.Config,
	gReq *protocol.GeminiRequest,
	target router.ResolvedTarget,
	isStream bool,
	wantSSE bool,
) (int, int64, protocol.UsageSnapshot, error) {
	api := config.NormalizeAPIType(target.Provider.API)
	topts := protocol.TranslateOptions{
		Model:          target.Model,
		Stream:         isStream,
		EffortOverride: target.EffortOverride,
	}
	var upstreamReq any
	var endpoint string
	var err error
	switch api {
	case config.APIResponses:
		endpoint = dcai.ResponsesURL(target.Provider.BaseURL)
		upstreamReq, err = protocol.GeminiToResponses(gReq, topts)
	case config.APIAnthropic:
		endpoint = dcai.AnthropicMessagesURL(target.Provider.BaseURL)
		upstreamReq, err = protocol.GeminiToAnthropic(gReq, topts)
	case config.APIGoogle:
		endpoint = dcai.GeminiGenerateURL(target.Provider.BaseURL, target.Model.ID, isStream)
		upstreamReq, err = protocol.PrepareGeminiUpstream(gReq, topts)
	default:
		endpoint = dcai.ChatCompletionsURL(target.Provider.BaseURL)
		upstreamReq, err = protocol.GeminiToOpenAI(gReq, topts)
	}
	if err != nil {
		return http.StatusBadRequest, 0, protocol.UsageSnapshot{}, err
	}
	payload, err := json.Marshal(upstreamReq)
	if err != nil {
		return http.StatusInternalServerError, 0, protocol.UsageSnapshot{}, err
	}

	reqStart := time.Now()
	retries := max(0, cfg.Guardrails.MaxRetries)

	var resp *http.Response
	var reqErr error
	for try := 0; try <= retries; try++ {
		httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
		if err != nil {
			return http.StatusBadRequest, 0, protocol.UsageSnapshot{}, err
		}
		httpReq.Header.Set("Content-Type", "application/json")
		if isStream {
			httpReq.Header.Set("Accept", "text/event-stream")
		}
		p := target.Provider
		if p.AuthType == "" {
			p.AuthType = "bearer"
		}
		applyProtocolAuth(httpReq, p, api)

		resp, reqErr = s.httpClient.Do(httpReq)
		if reqErr == nil && resp.StatusCode < 500 && resp.StatusCode != http.StatusTooManyRequests {
			break
		}
		if resp != nil && (reqErr != nil || try < retries) {
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
			_ = resp.Body.Close()
			resp = nil
		}
		if try < retries {
			select {
			case <-ctx.Done():
				return http.StatusGatewayTimeout, 0, protocol.UsageSnapshot{}, ctx.Err()
			case <-time.After(time.Duration(250*(try+1)) * time.Millisecond):
			}
		}
	}
	if reqErr != nil {
		return http.StatusBadGateway, 0, protocol.UsageSnapshot{}, fmt.Errorf("upstream network error (%s): %w", target.Provider.ID, reqErr)
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		errBody, _ := io.ReadAll(io.LimitReader(resp.Body, 8192))
		msg := strings.TrimSpace(string(errBody))
		if len(msg) > 400 {
			msg = msg[:400]
		}
		return resp.StatusCode, 0, protocol.UsageSnapshot{}, fmt.Errorf("upstream %s HTTP %d: %s", target.Provider.ID, resp.StatusCode, msg)
	}

	if !isStream {
		ttft := time.Since(reqStart).Milliseconds()
		var gResp *protocol.GeminiResponse
		var usage protocol.UsageSnapshot
		switch api {
		case config.APIResponses:
			var rResp protocol.ResponsesObject
			if err := json.NewDecoder(io.LimitReader(resp.Body, 32<<20)).Decode(&rResp); err != nil {
				return http.StatusBadGateway, ttft, protocol.UsageSnapshot{}, fmt.Errorf("decode responses unary response: %w", err)
			}
			gResp, usage, err = protocol.ResponsesUnaryToGemini(&rResp, target.Ref)
			if err != nil {
				return http.StatusBadGateway, ttft, protocol.UsageSnapshot{}, err
			}
		case config.APIAnthropic:
			var aResp protocol.AnthropicResponse
			if err := json.NewDecoder(io.LimitReader(resp.Body, 32<<20)).Decode(&aResp); err != nil {
				return http.StatusBadGateway, ttft, protocol.UsageSnapshot{}, fmt.Errorf("decode anthropic unary response: %w", err)
			}
			gResp, usage, err = protocol.AnthropicUnaryToGemini(&aResp, target.Ref)
			if err != nil {
				return http.StatusBadGateway, ttft, protocol.UsageSnapshot{}, err
			}
		case config.APIGoogle:
			rawResp, rErr := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
			if rErr != nil {
				return http.StatusBadGateway, ttft, protocol.UsageSnapshot{}, fmt.Errorf("read gemini unary response: %w", rErr)
			}
			gResp, usage, err = protocol.GeminiUnaryPassthrough(rawResp, target.Ref)
			if err != nil {
				return http.StatusBadGateway, ttft, protocol.UsageSnapshot{}, err
			}
		default:
			var oResp protocol.OpenAIResponse
			if err := json.NewDecoder(io.LimitReader(resp.Body, 32<<20)).Decode(&oResp); err != nil {
				return http.StatusBadGateway, ttft, protocol.UsageSnapshot{}, fmt.Errorf("decode openai unary response: %w", err)
			}
			if err := protocol.ValidateOpenAIUnary(&oResp); err != nil {
				return http.StatusBadGateway, ttft, protocol.UsageSnapshot{}, err
			}
			gResp, usage = protocol.OpenAIUnaryToGemini(&oResp, target.Ref)
		}
		setRouteHeaders(w, target, api)
		writeJSON(w, http.StatusOK, gResp)
		return http.StatusOK, ttft, usage, nil
	}

	setRouteHeaders(w, target, api)
	return s.writeGeminiStreamResponse(w, reqStart, wantSSE, target, func(emit func(*protocol.GeminiResponse) error) (protocol.UsageSnapshot, error) {
		switch api {
		case config.APIResponses:
			return protocol.StreamResponsesToGemini(resp.Body, target.Ref, emit)
		case config.APIAnthropic:
			return protocol.StreamAnthropicToGemini(resp.Body, target.Ref, emit)
		case config.APIGoogle:
			return protocol.StreamGeminiToGemini(resp.Body, target.Ref, emit)
		default:
			return protocol.StreamOpenAIToGemini(resp.Body, target.Ref, emit)
		}
	})
}

func setRouteHeaders(w http.ResponseWriter, target router.ResolvedTarget, api string) {
	w.Header().Set("X-DCAI-Provider", target.Provider.ID)
	w.Header().Set("X-DCAI-Model", target.Model.ID)
	w.Header().Set("X-DCAI-Route", target.Reason)
	w.Header().Set("X-DCAI-Endpoint", endpointTag(api))
}

func (s *Server) writeGeminiStreamResponse(
	w http.ResponseWriter,
	reqStart time.Time,
	wantSSE bool,
	target router.ResolvedTarget,
	run func(emit func(*protocol.GeminiResponse) error) (protocol.UsageSnapshot, error),
) (int, int64, protocol.UsageSnapshot, error) {
	flusher, _ := w.(http.Flusher)
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-DCAI-Provider", target.Provider.ID)
	w.Header().Set("X-DCAI-Model", target.Model.ID)
	w.Header().Set("X-DCAI-Route", target.Reason)
	if wantSSE {
		w.Header().Set("Content-Type", "text/event-stream")
	} else {
		w.Header().Set("Content-Type", "application/json")
	}
	w.WriteHeader(http.StatusOK)

	var firstChunk bool
	var ttftMs int64
	var arrayStarted bool
	if !wantSSE {
		_, _ = io.WriteString(w, "[")
	}
	usage, streamErr := run(func(chunk *protocol.GeminiResponse) error {
		if !firstChunk {
			firstChunk = true
			ttftMs = time.Since(reqStart).Milliseconds()
		}
		b, err := json.Marshal(chunk)
		if err != nil {
			return err
		}
		if wantSSE {
			if _, err := fmt.Fprintf(w, "data: %s\n\n", b); err != nil {
				return err
			}
		} else {
			if arrayStarted {
				if _, err := io.WriteString(w, ",\n"); err != nil {
					return err
				}
			}
			arrayStarted = true
			if _, err := w.Write(b); err != nil {
				return err
			}
		}
		if flusher != nil {
			flusher.Flush()
		}
		return nil
	})
	if !wantSSE && streamErr == nil {
		_, _ = io.WriteString(w, "]")
		if flusher != nil {
			flusher.Flush()
		}
	}
	if streamErr != nil {
		return http.StatusOK, ttftMs, usage, fmt.Errorf("%w: %v", errStreamCommitted, streamErr)
	}
	return http.StatusOK, ttftMs, usage, nil
}

func applyProtocolAuth(req *http.Request, p config.ProviderConfig, api string) {
	// Apply custom headers first so explicit AuthType / APIKey cannot be silently overridden.
	for k, v := range p.CustomHeaders {
		tk := strings.TrimSpace(k)
		if tk == "" || strings.EqualFold(tk, "host") || strings.EqualFold(tk, "content-length") {
			continue
		}
		req.Header.Set(tk, v)
	}
	key := p.APIKey.Expose()
	if key == "" || p.AuthType == "none" {
		return
	}
	switch config.NormalizeAPIType(api) {
	case config.APIAnthropic:
		req.Header.Set("x-api-key", key)
		req.Header.Set("anthropic-version", "2023-06-01")
	case config.APIGoogle:
		req.Header.Set("x-goog-api-key", key)
	default:
		if p.AuthType == "apiKey" {
			req.Header.Set("x-api-key", key)
		} else {
			req.Header.Set("Authorization", "Bearer "+key)
		}
	}
}

func redactProviderSecrets(input string, p config.ProviderConfig) string {
	secrets := make([]config.SecretString, 0, 1+len(p.CustomHeaders))
	secrets = append(secrets, p.APIKey)
	for _, v := range p.CustomHeaders {
		if len(strings.TrimSpace(v)) >= 6 {
			secrets = append(secrets, config.NewSecret(v))
		}
	}
	return config.RedactText(input, secrets...)
}

// sanitizeTelemetryError strips echoed upstream request/JSON bodies before persisting
// errors to metrics.json so prompt or tool content never leaks into telemetry.
func sanitizeTelemetryError(statusCode int, safeErr string) string {
	if safeErr == "" {
		return ""
	}
	if strings.Contains(safeErr, "stream already committed") {
		return "stream interrupted mid-response"
	}
	if strings.Contains(safeErr, "upstream network error") {
		return "upstream network error"
	}
	if statusCode >= 400 {
		return fmt.Sprintf("upstream HTTP %d", statusCode)
	}
	if len(safeErr) > 120 {
		return safeErr[:120]
	}
	return safeErr
}

func writeGeminiError(w http.ResponseWriter, code int, msg string) {
	status := "INTERNAL"
	switch code {
	case http.StatusBadRequest:
		status = "INVALID_ARGUMENT"
	case http.StatusUnauthorized, http.StatusForbidden:
		status = "PERMISSION_DENIED"
	case http.StatusNotFound:
		status = "NOT_FOUND"
	case http.StatusTooManyRequests:
		status = "RESOURCE_EXHAUSTED"
	case http.StatusServiceUnavailable, http.StatusBadGateway, http.StatusGatewayTimeout:
		status = "UNAVAILABLE"
	}
	writeJSON(w, code, map[string]any{
		"error": map[string]any{
			"code":    code,
			"message": msg,
			"status":  status,
		},
	})
}

func newRequestID() string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return "req_" + hex.EncodeToString(b[:])
}

func resolveLoggedEffort(gReq *protocol.GeminiRequest, target router.ResolvedTarget) string {
	if !target.Model.Reasoning {
		return ""
	}
	return protocol.ResolveEffort(gReq, protocol.TranslateOptions{Model: target.Model, EffortOverride: target.EffortOverride})
}
