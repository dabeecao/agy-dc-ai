// Package dcai knows how to talk to the DC AI gateway
// (https://dc-ai.dabeecao.org/v1): listing models across all 4 supported
// protocols and inferring per-model capabilities (vision, reasoning ladders,
// reasoning wire format) aligned with dsh-dc-ai-api.
package dcai

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"

	"agy-dc-ai/internal/config"
)

// ModelItem is one entry of the DC AI `/models` response. DC AI forwards
// optional capability metadata from upstream vendors; everything except ID is
// best-effort.
type ModelItem struct {
	ID                     string         `json:"id"`
	Name                   string         `json:"name,omitempty"`
	Description            string         `json:"description,omitempty"`
	OwnedBy                string         `json:"owned_by,omitempty"`
	ContextLength          int            `json:"context_length,omitempty"`
	MaxTokens              int            `json:"max_tokens,omitempty"`
	MaxOutputTokens        int            `json:"max_output_tokens,omitempty"`
	Reasoning              *bool          `json:"reasoning,omitempty"`
	Thinking               *bool          `json:"thinking,omitempty"`
	SupportsThinking       *bool          `json:"supports_thinking,omitempty"`
	SupportsTools          *bool          `json:"supports_tools,omitempty"`
	SupportedEndpoints     []string       `json:"supported_endpoints,omitempty"`
	Vision                 *bool          `json:"vision,omitempty"`
	SupportsVision         *bool          `json:"supports_vision,omitempty"`
	ReasoningOptions       []string       `json:"reasoning_options,omitempty"`
	ReasoningEfforts       []string       `json:"reasoning_efforts,omitempty"`
	DefaultReasoningEffort string         `json:"default_reasoning_effort,omitempty"`
	Modalities             *modalities    `json:"modalities,omitempty"`
	Capabilities           map[string]any `json:"capabilities,omitempty"`
}

type modalities struct {
	Input  []string `json:"input,omitempty"`
	Output []string `json:"output,omitempty"`
}

type modelList struct {
	Data   []ModelItem `json:"data"`
	Models []ModelItem `json:"models"`
}

var reTrailingVersion = regexp.MustCompile(`^(.*?)/(v1(?:beta|alpha)?\d*)$`)

// SplitVersion splits a gateway base URL into its root and optional trailing
// version segment (e.g. /v1 or /v1beta).
func SplitVersion(baseURL string) (root, version string) {
	b := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if b == "" {
		b = config.DefaultBaseURL
	}
	lower := strings.ToLower(b)
	m := reTrailingVersion.FindStringSubmatchIndex(lower)
	if m == nil || m[3] == 0 {
		return b, ""
	}
	return b[:m[3]], lower[m[4]:m[5]]
}

// ResolveRouteBaseURL returns the canonical endpoint root for a wire protocol.
// Idempotent: resolving an already-resolved root yields the same string.
func ResolveRouteBaseURL(baseURL, api string) string {
	normAPI := config.NormalizeAPIType(api)
	root, ver := SplitVersion(baseURL)
	switch normAPI {
	case config.APIGoogle:
		return root + "/v1beta"
	case config.APIAnthropic:
		return root
	default:
		if ver == "v1" {
			return root + "/v1"
		}
		return root + "/v1"
	}
}

// ModelsURL returns the default `/v1/models` URL for a DC AI base URL.
func ModelsURL(baseURL string) string {
	b := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if b == "" {
		b = config.DefaultBaseURL
	}
	switch {
	case strings.HasSuffix(b, "/models"):
		return b
	case strings.HasSuffix(b, "/chat/completions"):
		return strings.TrimSuffix(b, "/chat/completions") + "/models"
	case strings.HasSuffix(b, "/responses"):
		return strings.TrimSuffix(b, "/responses") + "/models"
	case HasVersionSuffix(b):
		return b + "/models"
	default:
		return b + "/v1/models"
	}
}

// ModelsURLsForAPI returns the candidate model-listing URLs for api, matching
// dsh-dc-ai-api's fetchEndpointModels contract.
func ModelsURLsForAPI(baseURL, api string) []string {
	b := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if b == "" {
		b = config.DefaultBaseURL
	}
	if strings.HasSuffix(b, "/models") {
		return []string{b}
	}
	root, _ := SplitVersion(b)
	if config.NormalizeAPIType(api) == config.APIGoogle {
		return []string{root + "/v1beta/models"}
	}
	return []string{root + "/v1/models", root + "/models"}
}

// ChatCompletionsURL returns the `/chat/completions` URL for a DC AI base URL.
func ChatCompletionsURL(baseURL string) string {
	b := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if b == "" {
		b = config.DefaultBaseURL
	}
	switch {
	case strings.HasSuffix(b, "/chat/completions"):
		return b
	case HasVersionSuffix(b):
		return b + "/chat/completions"
	default:
		return b + "/v1/chat/completions"
	}
}

// ResponsesURL returns the `/responses` URL for a DC AI base URL.
func ResponsesURL(baseURL string) string {
	b := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if b == "" {
		b = config.DefaultBaseURL
	}
	switch {
	case strings.HasSuffix(b, "/responses"):
		return b
	case strings.HasSuffix(b, "/chat/completions"):
		return strings.TrimSuffix(b, "/chat/completions") + "/responses"
	case HasVersionSuffix(b):
		return b + "/responses"
	default:
		return b + "/v1/responses"
	}
}

// AnthropicMessagesURL returns the `/v1/messages` URL for a DC AI base URL.
func AnthropicMessagesURL(baseURL string) string {
	b := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if b == "" {
		b = config.DefaultBaseURL
	}
	if strings.HasSuffix(b, "/messages") {
		return b
	}
	root, _ := SplitVersion(b)
	return root + "/v1/messages"
}

// GeminiGenerateURL returns the `/v1beta/models/<id>:<action>` URL for a DC AI base URL.
func GeminiGenerateURL(baseURL, modelID string, stream bool) string {
	root, _ := SplitVersion(baseURL)
	action := "generateContent"
	if stream {
		action = "streamGenerateContent?alt=sse"
	}
	escapedID := url.PathEscape(strings.TrimPrefix(strings.TrimSpace(modelID), "models/"))
	return fmt.Sprintf("%s/v1beta/models/%s:%s", root, escapedID, action)
}

// HasVersionSuffix reports base URLs that already end in an API version segment.
func HasVersionSuffix(b string) bool {
	low := strings.ToLower(strings.TrimRight(strings.TrimSpace(b), "/"))
	for _, suf := range []string{"/v1", "/v2", "/v3", "/v4", "/v1beta", "/v1beta/openai", "/openai"} {
		if strings.HasSuffix(low, suf) {
			return true
		}
	}
	return false
}

// FetchModels lists chat-capable models from the DC AI gateway using default auth.
func FetchModels(ctx context.Context, client *http.Client, baseURL, apiKey string) ([]ModelItem, error) {
	return FetchModelsForAPI(ctx, client, baseURL, apiKey, config.APIResponses)
}

// FetchModelsForAPI lists chat-capable models using the protocol-appropriate
// listing path and auth header (Bearer / x-api-key / x-goog-api-key).
func FetchModelsForAPI(ctx context.Context, client *http.Client, baseURL, apiKey, api string) ([]ModelItem, error) {
	if client == nil {
		client = http.DefaultClient
	}
	normAPI := config.NormalizeAPIType(api)
	endpoints := ModelsURLsForAPI(baseURL, normAPI)
	key := strings.TrimSpace(apiKey)

	var lastErr error
	for _, endpoint := range endpoints {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Accept", "application/json")
		if key != "" {
			switch normAPI {
			case config.APIGoogle:
				req.Header.Set("x-goog-api-key", key)
			case config.APIAnthropic:
				req.Header.Set("x-api-key", key)
				req.Header.Set("anthropic-version", "2023-06-01")
			default:
				req.Header.Set("Authorization", "Bearer "+key)
			}
		}
		resp, err := client.Do(req)
		if err != nil {
			return nil, err
		}
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		resp.Body.Close()

		if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
			return nil, fmt.Errorf("DC AI rejected the credential (HTTP %d); check the API key", resp.StatusCode)
		}
		if resp.StatusCode == http.StatusNotFound {
			lastErr = fmt.Errorf("DC AI %s returned HTTP 404", endpoint)
			continue
		}
		if resp.StatusCode >= 400 {
			msg := strings.TrimSpace(string(body))
			if len(msg) > 240 {
				msg = msg[:240]
			}
			return nil, fmt.Errorf("DC AI %s returned HTTP %d: %s", endpoint, resp.StatusCode, msg)
		}
		return ParseModelList(body)
	}
	if lastErr != nil {
		return nil, lastErr
	}
	return nil, fmt.Errorf("DC AI model list is unavailable")
}

// ParseModelList decodes a `/models` payload (OpenAI `{data}`, Google `{models}`,
// or bare array) and keeps only chat models.
func ParseModelList(body []byte) ([]ModelItem, error) {
	var parsed modelList
	if err := json.Unmarshal(body, &parsed); err != nil {
		// Try bare array form.
		var bare []ModelItem
		if bareErr := json.Unmarshal(body, &bare); bareErr != nil {
			return nil, fmt.Errorf("DC AI /models did not return JSON: %w", err)
		}
		parsed.Data = bare
	}
	seen := map[string]bool{}
	combined := append(parsed.Data, parsed.Models...)
	out := make([]ModelItem, 0, len(combined))
	for _, it := range combined {
		it.ID = strings.TrimSpace(it.ID)
		if it.ID == "" && strings.TrimSpace(it.Name) != "" {
			// Google's /v1beta/models lists `name: "models/<id>"` without `id`.
			it.ID = strings.TrimPrefix(strings.TrimSpace(it.Name), "models/")
		}
		if it.ID == "" || seen[it.ID] || !IsChatModel(it.ID) || !servesChat(it.SupportedEndpoints) {
			continue
		}
		seen[it.ID] = true
		out = append(out, it)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

var nonChatKeywords = []string{
	"tts", "whisper", "audio", "speech", "voice", "sound", "music", "transcribe",
	"embed", "bge", "rerank", "vector", "moderation",
	"image", "imagine", "dall-e", "dalle", "flux", "midjourney", "stable-diffusion", "sdxl",
	"imagen", "diffusion", "kolors", "cogview", "img-gen", "veo", "sora",
}

// servesChat reports whether a model advertising supported_endpoints can be
// used for chat (DC AI lists image models as /v1/images/* only).
func servesChat(endpoints []string) bool {
	if len(endpoints) == 0 {
		return true
	}
	for _, e := range endpoints {
		if strings.Contains(e, "chat/completions") || strings.HasSuffix(strings.TrimRight(e, "/"), "/responses") {
			return true
		}
	}
	return false
}

// IsChatModel filters out TTS, embedding, and image-generation models.
func IsChatModel(id string) bool {
	low := strings.ToLower(id)
	for _, k := range nonChatKeywords {
		if strings.Contains(low, k) {
			return false
		}
	}
	return true
}

// IsImageModel checks both the model ID and models.dev output modalities so
// standalone image-generation models are excluded from the chat catalog.
func IsImageModel(it ModelItem, dev *ModelsDevRecord) bool {
	if !IsChatModel(it.ID) {
		return true
	}
	if dev != nil && dev.Modalities != nil && len(dev.Modalities.Output) > 0 {
		for _, m := range dev.Modalities.Output {
			if m == "text" {
				return false
			}
		}
		return true
	}
	return false
}

// NormalizeModelID lowercases and strips any vendor prefix (anthropic/claude-x → claude-x).
func NormalizeModelID(id string) string {
	n := strings.ToLower(strings.TrimSpace(id))
	if i := strings.LastIndex(n, "/"); i >= 0 {
		n = n[i+1:]
	}
	return n
}

var (
	reClaudeAdaptive    = regexp.MustCompile(`^claude-(?:(?:opus|sonnet)-4-(?:6|7|8)|(?:opus|sonnet|fable|mythos)-5|mythos-preview)(?:-|$)`)
	reClaudeManual      = regexp.MustCompile(`^claude-(?:opus|sonnet|haiku)-4(?:-[0-5](?:-|$)|$)`)
	reClaudeXhigh       = regexp.MustCompile(`^claude-(?:opus-4-(?:7|8)|(?:opus|sonnet|fable|mythos)-5|mythos-preview)(?:-|$)`)
	reClaudeOpus45      = regexp.MustCompile(`^claude-opus-4-5(?:-|$)`)
	reMistralReason     = regexp.MustCompile(`^mistral-(?:small-(?:latest|2603)|medium-(?:latest|3-5))(?:-|$)`)
	reDeepSeekText      = regexp.MustCompile(`^deepseek-(?:chat|v3|v4(?:\.\d+)?-(?:flash|pro)|r1|coder|reasoner)(?:-|$)`)
	reGeminiVision      = regexp.MustCompile(`^gemini-(?:2\.5|3|4)(?:[.-]|$)`)
	reTextOnlyDesc      = regexp.MustCompile(`(?i)\btext[- ]only\b|\btext input\b`)
	reVisionDescription = regexp.MustCompile(`(?i)\b(vision|visual|multimodal|image input|input images?|accepts? images?|image understanding|image reasoning|text and image)\b`)
)

// IsClaudeOpus45 reports Claude Opus 4.5, which also accepts output_config.effort.
func IsClaudeOpus45(id string) bool { return reClaudeOpus45.MatchString(NormalizeModelID(id)) }

// DefaultReasoningFormat infers the DC AI reasoning wire shape from a model id.
func DefaultReasoningFormat(id string) string {
	n := NormalizeModelID(id)
	switch {
	case reClaudeAdaptive.MatchString(n):
		return config.ReasoningFormatClaudeAdaptive
	case reClaudeManual.MatchString(n):
		return config.ReasoningFormatClaudeManual
	case reMistralReason.MatchString(n):
		return config.ReasoningFormatEffort
	default:
		return config.ReasoningFormatThinking
	}
}

var effortOrder = []string{"minimal", "low", "medium", "high", "xhigh", "max"}

// Vendor-documented effort ladders (aligned with dsh-dc-ai-api lib/catalog.js).
var familyEfforts = map[string][]string{
	"deepseek": {"low", "high", "max"},
	"openai":   {"low", "medium", "high", "xhigh", "max"},
	"gemini":   {"low", "medium", "high"},
	"claude":   {"low", "medium", "high", "xhigh", "max"},
	"grok":     {"low", "medium", "high", "xhigh"},
	"glm":      {"low", "high", "max"},
	"qwen":     {"high"},
	"other":    {"high"},
}

var modelEffortOverrides = map[string][]string{
	"claude-opus-4-6":   {"low", "medium", "high", "max"},
	"claude-sonnet-4-6": {"low", "medium", "high", "max"},
	"grok-4.5":          {"low", "medium", "high"},
}

var geminiLevels = map[string][]string{
	"gemini-4-carbon":              {"low", "medium", "high"},
	"gemini-4-argon":               {"low", "medium", "high"},
	"gemini-4-neon":                {"low", "medium", "high", "xhigh"},
	"gemini-4-hydrogen":            {"low", "medium", "high", "xhigh"},
	"gemini-3.8-flash":             {"low", "medium", "high"},
	"gemini-3.6-flash":             {"minimal", "low", "medium", "high"},
	"gemini-3.5-flash-lite":        {"minimal", "low", "medium", "high"},
	"gemini-3.1-pro-preview":       {"low", "medium", "high"},
	"gemini-3.1-flash-lite":        {"minimal", "low", "medium", "high"},
	"gemini-3.1-flash-lite-image":  {"minimal", "high"},
	"gemini-3-flash-preview":       {"minimal", "low", "medium", "high"},
	"gemini-3-pro-preview":         {"low", "high"},
	"gemini-2.5-pro":               {"low", "medium", "high"},
	"gemini-2.5-flash":             {"low", "medium", "high"},
	"gemini-2.5-flash-lite":        {"low", "medium", "high"},
	"gemini-robotics-er-2-preview": {"minimal", "low", "medium", "high"},
}

var geminiDefaults = map[string]string{
	"gemini-4-carbon":              "medium",
	"gemini-4-argon":               "medium",
	"gemini-4-neon":                "high",
	"gemini-4-hydrogen":            "high",
	"gemini-3.8-flash":             "medium",
	"gemini-3.6-flash":             "medium",
	"gemini-3.5-flash-lite":        "minimal",
	"gemini-3.1-pro-preview":       "high",
	"gemini-3.1-flash-lite":        "minimal",
	"gemini-3.1-flash-lite-image":  "minimal",
	"gemini-3-flash-preview":       "high",
	"gemini-3-pro-preview":         "high",
	"gemini-2.5-pro":               "high",
	"gemini-2.5-flash":             "medium",
	"gemini-2.5-flash-lite":        "medium",
	"gemini-robotics-er-2-preview": "high",
}

// ModelFamily classifies a model id into the vendor family that decides its effort ladder.
func ModelFamily(id string) string {
	return ModelFamilyWithProvider(id, "")
}

// ModelFamilyWithProvider classifies a model id using an optional models.dev
// provider fallback when the model id alone is unrecognised.
func ModelFamilyWithProvider(id, provider string) string {
	n := NormalizeModelID(id)
	prov := strings.ToLower(strings.TrimSpace(provider))
	switch {
	case strings.Contains(n, "deepseek") || strings.HasPrefix(n, "r1") || strings.Contains(n, "-r1") || prov == "deepseek":
		return "deepseek"
	case strings.HasPrefix(n, "gpt-") || strings.Contains(n, "-gpt-") || strings.HasPrefix(n, "o1") || strings.HasPrefix(n, "o3") || strings.HasPrefix(n, "o4") || prov == "openai":
		return "openai"
	case strings.Contains(n, "gemini") || prov == "google":
		return "gemini"
	case strings.Contains(n, "claude") || prov == "anthropic":
		return "claude"
	case strings.Contains(n, "grok") || prov == "xai":
		return "grok"
	case strings.Contains(n, "glm") || prov == "zhipuai" || prov == "z-ai":
		return "glm"
	case strings.Contains(n, "qwen") || strings.Contains(n, "qwq") || prov == "alibaba":
		return "qwen"
	default:
		return "other"
	}
}

func lookupGeminiMap[T any](table map[string]T, n string) (T, bool) {
	if v, ok := table[n]; ok {
		return v, true
	}
	best := ""
	for k := range table {
		if strings.HasPrefix(n, k+"-") && len(k) > len(best) {
			best = k
		}
	}
	if best != "" {
		return table[best], true
	}
	var zero T
	return zero, false
}

func geminiLadder(n string) []string {
	if l, ok := lookupGeminiMap(geminiLevels, n); ok {
		return l
	}
	return familyEfforts["gemini"]
}

// VendorEfforts returns the documented reasoning ladder for a model id.
func VendorEfforts(id string) []string {
	return VendorEffortsWithProvider(id, "")
}

// VendorEffortsWithProvider returns the documented reasoning ladder using an
// optional models.dev provider fallback.
func VendorEffortsWithProvider(id, provider string) []string {
	n := NormalizeModelID(id)
	fam := ModelFamilyWithProvider(n, provider)
	if fam == "gemini" {
		return geminiLadder(n)
	}
	if o, ok := modelEffortOverrides[n]; ok {
		return o
	}
	if reClaudeManual.MatchString(n) {
		return []string{"low", "medium", "high", "max"}
	}
	return familyEfforts[fam]
}

// VendorCanDisable reports whether the vendor documents a spelling or toggle
// that disables thinking (DeepSeek via `none`, Qwen/Other via toggle).
func VendorCanDisable(id string) bool {
	return VendorCanDisableWithProvider(id, "")
}

// VendorCanDisableWithProvider reports whether thinking can be disabled for id,
// using an optional models.dev provider fallback.
func VendorCanDisableWithProvider(id, provider string) bool {
	fam := ModelFamilyWithProvider(id, provider)
	return fam == "deepseek" || fam == "qwen" || fam == "other"
}

// AdaptEffortsForAPI normalizes a vendor reasoning ladder for catalog display.
// agy-dc-ai forwards full vendor efforts natively across all four wire protocols
// (including xhigh and max on google-generative-ai) without DSH's llm-pi-ai cap.
func AdaptEffortsForAPI(efforts []string, canDisable bool, _ string) ([]string, bool) {
	return FilterEfforts(efforts), canDisable
}

// FilterEfforts keeps known effort tokens in canonical order.
func FilterEfforts(values []string) []string {
	present := map[string]bool{}
	for _, v := range values {
		present[strings.ToLower(strings.TrimSpace(v))] = true
	}
	out := make([]string, 0, len(values))
	for _, e := range effortOrder {
		if present[e] {
			out = append(out, e)
		}
	}
	return out
}

var reasoningKeywords = []string{
	"think", "reason", "r1", "qwq", "qvq", "o1", "o3", "o4", "gpt-5", "gpt-6",
	"gemini-2.5", "gemini-3", "gemini-4", "claude-opus-4", "claude-sonnet-4", "claude-opus-5",
	"claude-sonnet-5", "claude-haiku-4", "claude-haiku-5", "claude-fable", "claude-mythos",
	"deepseek-v4", "grok-4", "glm-5", "mistral-small-latest", "mistral-small-2603",
	"mistral-medium-3-5", "mistral-medium-latest", "sol", "terra", "luna", "astra",
}

// IsReasoningModel reports whether a model supports a reasoning effort control.
func IsReasoningModel(it ModelItem) bool {
	return IsReasoningModelWithDev(it, nil)
}

// IsReasoningModelWithDev checks gateway flags, models.dev reasoning flag, and
// vendor/id heuristics in priority order.
func IsReasoningModelWithDev(it ModelItem, dev *ModelsDevRecord) bool {
	for _, b := range []*bool{it.Reasoning, it.Thinking, it.SupportsThinking} {
		if b != nil {
			return *b
		}
	}
	if len(it.ReasoningOptions) > 0 || len(it.ReasoningEfforts) > 0 {
		return true
	}
	if v, ok := capabilityBool(it.Capabilities, "thinking", "reasoning"); ok {
		return v
	}
	target := strings.ToLower(it.ID + " " + it.Name + " " + it.Description)
	for _, neg := range []string{"nothink", "non-reasoning", "no-reasoning", "gpt-5-chat"} {
		if strings.Contains(target, neg) {
			return false
		}
	}
	if dev != nil && dev.Reasoning != nil {
		return *dev.Reasoning
	}
	n := NormalizeModelID(it.ID)
	if reClaudeAdaptive.MatchString(n) || reClaudeManual.MatchString(n) || reMistralReason.MatchString(n) {
		return true
	}
	for _, k := range reasoningKeywords {
		if strings.Contains(target, k) {
			return true
		}
	}
	return false
}

// IsVisionModel reports whether a model accepts image input (without models.dev).
func IsVisionModel(it ModelItem) bool {
	return IsVisionModelWithDev(it, nil)
}

// IsVisionModelWithDev checks gateway flags, text-only descriptions, models.dev
// modalities, and vendor heuristics.
func IsVisionModelWithDev(it ModelItem, dev *ModelsDevRecord) bool {
	if it.Vision != nil {
		return *it.Vision
	}
	if it.SupportsVision != nil {
		return *it.SupportsVision
	}
	if v, ok := capabilityBool(it.Capabilities, "imageInput", "image_input", "vision"); ok {
		return v
	}
	if reTextOnlyDesc.MatchString(it.Description) {
		return false
	}
	if it.Modalities != nil && len(it.Modalities.Input) > 0 {
		for _, m := range it.Modalities.Input {
			if m == "image" || m == "vision" {
				return true
			}
		}
		return false
	}
	if dev != nil && dev.Modalities != nil && len(dev.Modalities.Input) > 0 {
		for _, m := range dev.Modalities.Input {
			if m == "image" || m == "vision" {
				return true
			}
		}
		return false
	}
	n := NormalizeModelID(it.ID)
	target := strings.ToLower(it.ID + " " + it.Name + " " + it.Description)
	for _, neg := range []string{"no-vision", "text-only", "non-vision"} {
		if strings.Contains(target, neg) {
			return false
		}
	}
	if reDeepSeekText.MatchString(n) || strings.Contains(n, "hunyuan") || strings.HasPrefix(n, "hy3") {
		return false
	}
	if reMistralReason.MatchString(n) || reGeminiVision.MatchString(n) || reVisionDescription.MatchString(it.Description) {
		return true
	}
	// Unknown models default to vision so image attachments are not silently dropped.
	return true
}

func capabilityBool(caps map[string]any, keys ...string) (bool, bool) {
	if caps == nil {
		return false, false
	}
	for _, k := range keys {
		switch v := caps[k].(type) {
		case bool:
			return v, true
		case map[string]any:
			if b, ok := v["supported"].(bool); ok {
				return b, true
			}
		}
	}
	return false, false
}

// DefaultContext returns conservative context/output limits when /models omits them.
func DefaultContext(id string) (contextWindow, maxOut int) {
	n := NormalizeModelID(id)
	switch {
	case strings.HasPrefix(n, "claude-opus-4-6"), strings.HasPrefix(n, "claude-sonnet-4-6"),
		reClaudeXhigh.MatchString(n):
		return 1000000, 128000
	case strings.HasPrefix(n, "claude"):
		return 200000, 64000
	case strings.HasPrefix(n, "deepseek-v4"):
		return 1000000, 384000
	case strings.HasPrefix(n, "gemini"):
		return 1048576, 65536
	case strings.HasPrefix(n, "gpt-5.6"), strings.HasPrefix(n, "gpt-6"):
		return 1050000, 128000
	case strings.HasPrefix(n, "gpt-5"):
		return 1050000, 65536
	case strings.HasPrefix(n, "mistral"):
		return 262144, 65536
	case strings.HasPrefix(n, "qwq"):
		return 32768, 16384
	default:
		return 262144, 32768
	}
}

// ToModelConfig maps a DC AI model entry to an agy-dc-ai model config.
func ToModelConfig(it ModelItem) config.ModelConfig {
	return ToModelConfigWithCatalog(it, nil)
}

// ToModelConfigWithCatalog maps a DC AI model entry enriched with an optional
// models.dev record into an agy-dc-ai model config.
func ToModelConfigWithCatalog(it ModelItem, dev *ModelsDevRecord) config.ModelConfig {
	ctxWin, maxOut := DefaultContext(it.ID)
	if dev != nil && dev.Limit != nil {
		if dev.Limit.Context > 0 {
			ctxWin = dev.Limit.Context
		}
		if dev.Limit.Output > 0 {
			maxOut = dev.Limit.Output
		}
	}
	if it.ContextLength > 0 {
		ctxWin = it.ContextLength
	}
	if it.MaxOutputTokens > 0 {
		maxOut = it.MaxOutputTokens
	} else if it.MaxTokens > 0 {
		maxOut = it.MaxTokens
	}
	if maxOut > ctxWin {
		maxOut = ctxWin / 2
	}
	inputs := []string{"text"}
	if IsVisionModelWithDev(it, dev) {
		inputs = append(inputs, "image")
	}
	rawName := it.Name
	if strings.TrimSpace(rawName) == "" && dev != nil {
		rawName = dev.Name
	}
	mc := config.ModelConfig{
		ID:            it.ID,
		Alias:         strings.ToLower(strings.ReplaceAll(it.ID, "/", "-")),
		Name:          DisplayName(rawName, it.ID),
		Enabled:       true,
		Inputs:        inputs,
		ContextWindow: ctxWin,
		MaxTokens:     maxOut,
		DefaultMaxOut: min(32768, maxOut),
		SupportsTools: it.SupportsTools == nil || *it.SupportsTools,
	}
	if IsReasoningModelWithDev(it, dev) {
		devProv := ""
		if dev != nil {
			devProv = dev.Provider
		}
		efforts, def, canDisable := ThinkingCapabilityWithProvider(it, devProv)
		mc.Reasoning = true
		mc.Thinking = config.ThinkingConfig{
			Mode:         "enabled",
			Efforts:      efforts,
			DefaultLevel: def,
			Format:       DefaultReasoningFormat(it.ID),
			CanDisable:   canDisable,
		}
	}
	return mc
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if strings.EqualFold(x, v) {
			return true
		}
	}
	return false
}

var brandWords = map[string]string{
	"dc": "DC", "ai": "AI", "gpt": "GPT", "deepseek": "DeepSeek", "gemini": "Gemini",
	"claude": "Claude", "qwen": "Qwen", "qwq": "QwQ", "llama": "Llama", "mistral": "Mistral",
	"openai": "OpenAI", "glm": "GLM", "grok": "Grok", "pro": "Pro", "flash": "Flash",
	"lite": "Lite", "mini": "Mini", "nano": "Nano", "opus": "Opus", "sonnet": "Sonnet",
	"haiku": "Haiku", "preview": "Preview", "latest": "Latest", "max": "Max",
}

var (
	reVersionPair = regexp.MustCompile(`([a-zA-Z]+)-(\d+)-(\d+)\b`)
	reParamSize   = regexp.MustCompile(`^\d+[bkm]$`)
	reVersionTok  = regexp.MustCompile(`^[vr]\d+(\.\d+)?$`)
)

// DisplayName prettifies a model id (claude-opus-4-6 → Claude Opus 4.6) unless
// the gateway already supplied a human-readable name.
func DisplayName(name, id string) string {
	if src := strings.TrimSpace(name); src != "" && src != id {
		return src
	}
	src := id
	if i := strings.LastIndex(src, "/"); i >= 0 {
		src = src[i+1:]
	}
	src = reVersionPair.ReplaceAllString(src, "$1-$2.$3")
	parts := strings.FieldsFunc(src, func(r rune) bool { return r == '-' || r == '_' || r == ' ' })
	for i, p := range parts {
		low := strings.ToLower(p)
		switch {
		case brandWords[low] != "":
			parts[i] = brandWords[low]
		case reVersionTok.MatchString(low), reParamSize.MatchString(low):
			parts[i] = strings.ToUpper(p)
		default:
			parts[i] = strings.ToUpper(p[:1]) + p[1:]
		}
	}
	return strings.Join(parts, " ")
}

// MergeModels merges freshly fetched models into an existing list, keeping the
// user's enabled flag, alias, roles, tags and display name for
// models that already exist (reasoning capabilities are always re-inferred).
func MergeModels(existing []config.ModelConfig, fetched []config.ModelConfig, enableNew bool) []config.ModelConfig {
	byID := make(map[string]config.ModelConfig, len(existing))
	for _, m := range existing {
		byID[m.ID] = m
	}
	out := make([]config.ModelConfig, 0, len(fetched))
	for _, f := range fetched {
		if old, ok := byID[f.ID]; ok {
			f.Enabled = old.Enabled
			if old.Alias != "" {
				f.Alias = old.Alias
			}
			f.Roles = old.Roles
			f.Priority = old.Priority
			f.Tags = old.Tags
			if old.Name != "" {
				f.Name = old.Name
			}
		} else {
			f.Enabled = enableNew
		}
		out = append(out, f)
	}
	return out
}

func defaultEffortForModel(id, provider string, efforts []string) string {
	n := NormalizeModelID(id)
	fam := ModelFamilyWithProvider(n, provider)
	preferred := ""
	switch fam {
	case "gemini":
		if d, ok := lookupGeminiMap(geminiDefaults, n); ok {
			preferred = d
		}
	case "claude":
		if strings.Contains(n, "sonnet-4-6") {
			preferred = "medium"
		} else {
			preferred = "high"
		}
	case "deepseek":
		preferred = "high"
	}
	if preferred != "" && contains(efforts, preferred) {
		return preferred
	}
	if contains(efforts, "medium") {
		return "medium"
	}
	if len(efforts) > 0 {
		return efforts[0]
	}
	return "high"
}

// ThinkingCapability resolves (efforts, defaultEffort, canDisable) with the
// same precedence as dsh-dc-ai-api: explicit gateway metadata → vendor ladder.
func ThinkingCapability(it ModelItem) ([]string, string, bool) {
	return ThinkingCapabilityWithProvider(it, "")
}

// ThinkingCapabilityWithProvider resolves thinking capabilities using an
// optional models.dev provider fallback.
func ThinkingCapabilityWithProvider(it ModelItem, provider string) ([]string, string, bool) {
	raw := append(append([]string{}, it.ReasoningOptions...), it.ReasoningEfforts...)
	if declared := FilterEfforts(raw); len(declared) > 0 {
		canDisable := contains(raw, "none")
		def := strings.ToLower(strings.TrimSpace(it.DefaultReasoningEffort))
		switch {
		case def == "none" && canDisable:
		case contains(declared, def):
		default:
			def = defaultEffortForModel(it.ID, provider, declared)
		}
		return declared, def, canDisable
	}
	efforts := VendorEffortsWithProvider(it.ID, provider)
	if len(efforts) == 0 {
		return []string{"high"}, "high", true
	}
	return efforts, defaultEffortForModel(it.ID, provider, efforts), VendorCanDisableWithProvider(it.ID, provider)
}
