// Package dcai knows how to talk to the DC AI OpenAI-compatible gateway
// (https://dc-ai.dabeecao.org/v1): listing models and inferring per-model
// capabilities (vision, reasoning ladders, reasoning wire format) the same way
// the dc-ai-copilot VS Code extension does.
package dcai

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"sort"
	"strings"

	"agy-dc-ai/internal/config"
)

// ModelItem is one entry of the DC AI `/v1/models` response. DC AI forwards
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
	Input []string `json:"input,omitempty"`
}

type modelList struct {
	Data   []ModelItem `json:"data"`
	Models []ModelItem `json:"models"`
}

// ModelsURL returns the `/models` URL for a DC AI base URL.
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
	case HasVersionSuffix(b):
		return b + "/models"
	default:
		return b + "/v1/models"
	}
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

// FetchModels lists chat-capable models from the DC AI gateway.
func FetchModels(ctx context.Context, client *http.Client, baseURL, apiKey string) ([]ModelItem, error) {
	endpoint := ModelsURL(baseURL)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	if k := strings.TrimSpace(apiKey); k != "" {
		req.Header.Set("Authorization", "Bearer "+k)
	}
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode >= 400 {
		msg := strings.TrimSpace(string(body))
		if len(msg) > 240 {
			msg = msg[:240]
		}
		return nil, fmt.Errorf("DC AI %s returned HTTP %d: %s", endpoint, resp.StatusCode, msg)
	}
	return ParseModelList(body)
}

// ParseModelList decodes a `/models` payload and keeps only chat models.
func ParseModelList(body []byte) ([]ModelItem, error) {
	var parsed modelList
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, fmt.Errorf("DC AI /models did not return JSON: %w", err)
	}
	seen := map[string]bool{}
	out := make([]ModelItem, 0, len(parsed.Data)+len(parsed.Models))
	for _, it := range append(parsed.Data, parsed.Models...) {
		it.ID = strings.TrimSpace(it.ID)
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
	"image", "dall-e", "dalle", "flux", "midjourney", "stable-diffusion", "sdxl",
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

// NormalizeModelID lowercases and strips any vendor prefix (anthropic/claude-x → claude-x).
func NormalizeModelID(id string) string {
	n := strings.ToLower(strings.TrimSpace(id))
	if i := strings.LastIndex(n, "/"); i >= 0 {
		n = n[i+1:]
	}
	return n
}

var (
	reClaudeAdaptive   = regexp.MustCompile(`^claude-(?:(?:opus|sonnet)-4-(?:6|7|8)|(?:opus|sonnet|fable|mythos)-5|mythos-preview)(?:-|$)`)
	reClaudeManual     = regexp.MustCompile(`^claude-(?:opus|sonnet|haiku)-4(?:-[0-5](?:-|$)|$)`)
	reClaudeXhigh      = regexp.MustCompile(`^claude-(?:opus-4-(?:7|8)|(?:opus|sonnet|fable|mythos)-5|mythos-preview)(?:-|$)`)
	reClaudeAlwaysOn   = regexp.MustCompile(`^claude-(?:opus|sonnet)-5(?:-|$)`)
	reClaudeOpus45     = regexp.MustCompile(`^claude-opus-4-5(?:-|$)`)
	reClaudeDisablable = regexp.MustCompile(`^claude-(?:opus|sonnet)-4-6(?:-|$)|^claude-sonnet-5(?:-|$)`)
	reMistralReason    = regexp.MustCompile(`^mistral-(?:small-(?:latest|2603)|medium-(?:latest|3-5))(?:-|$)`)
	reDeepSeekText     = regexp.MustCompile(`^deepseek-(?:chat|v3|v4-(?:flash|pro)|r1|coder|reasoner)(?:-|$)`)
	reGeminiVision     = regexp.MustCompile(`^gemini-(?:2\.5|3|4)(?:[.-]|$)`)
	reGPT5Base         = regexp.MustCompile(`^gpt-5(?:-|$)`)
	reGPT5Mid          = regexp.MustCompile(`^gpt-5\.(?:1|2|4|5)(?:-|$)`)
)

// IsClaudeAlwaysOn reports Claude models whose adaptive thinking cannot be disabled.
func IsClaudeAlwaysOn(id string) bool { return reClaudeAlwaysOn.MatchString(NormalizeModelID(id)) }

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

// Vendor-documented effort ladders (ported from dc-ai-copilot reasoningLadders.ts).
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
	"gpt-5.5-pro":       {"medium", "high", "xhigh"},
}

var geminiLevels = map[string][]string{
	"gemini-4-carbon":       {"low", "medium", "high"},
	"gemini-4-argon":        {"low", "medium", "high"},
	"gemini-4-neon":         {"low", "medium", "high", "xhigh"},
	"gemini-4-hydrogen":     {"low", "medium", "high", "xhigh"},
	"gemini-3.8-flash":      {"low", "medium", "high"},
	"gemini-3.7-flash":      {"low", "medium", "high"},
	"gemini-3.6-flash":      {"minimal", "low", "medium", "high"},
	"gemini-3.5-flash":      {"minimal", "low", "medium", "high"},
	"gemini-3.5-flash-lite": {"minimal", "low", "medium", "high"},
	"gemini-3.1-pro":        {"low", "medium", "high"},
	"gemini-3.1-flash-lite": {"minimal", "low", "medium", "high"},
	"gemini-3-flash":        {"minimal", "low", "medium", "high"},
	"gemini-3-pro":          {"low", "high"},
	"gemini-2.5-pro":        {"low", "medium", "high"},
	"gemini-2.5-flash":      {"low", "medium", "high"},
	"gemini-2.5-flash-lite": {"low", "medium", "high"},
}

// ModelFamily classifies a model id into the vendor family that decides its effort ladder.
func ModelFamily(id string) string {
	n := NormalizeModelID(id)
	switch {
	case strings.Contains(n, "deepseek") || strings.HasPrefix(n, "r1") || strings.Contains(n, "-r1"):
		return "deepseek"
	case strings.HasPrefix(n, "gpt-") || strings.Contains(n, "-gpt-") || strings.HasPrefix(n, "o1") || strings.HasPrefix(n, "o3") || strings.HasPrefix(n, "o4"):
		return "openai"
	case strings.Contains(n, "gemini"):
		return "gemini"
	case strings.Contains(n, "claude"):
		return "claude"
	case strings.Contains(n, "grok"):
		return "grok"
	case strings.Contains(n, "glm"):
		return "glm"
	case strings.Contains(n, "qwen") || strings.Contains(n, "qwq"):
		return "qwen"
	default:
		return "other"
	}
}

func geminiLadder(n string) []string {
	if l, ok := geminiLevels[n]; ok {
		return l
	}
	// Match dated / suffixed snapshots (gemini-3.6-flash-preview-0425) by longest known prefix.
	best := ""
	for k := range geminiLevels {
		if strings.HasPrefix(n, k+"-") && len(k) > len(best) {
			best = k
		}
	}
	if best != "" {
		return geminiLevels[best]
	}
	return familyEfforts["gemini"]
}

// VendorEfforts returns the documented reasoning ladder for a model id.
func VendorEfforts(id string) []string {
	n := NormalizeModelID(id)
	if ModelFamily(n) == "gemini" {
		return geminiLadder(n)
	}
	if o, ok := modelEffortOverrides[n]; ok {
		return o
	}
	switch {
	case reClaudeManual.MatchString(n):
		return []string{"low", "medium", "high", "max"}
	case reClaudeAdaptive.MatchString(n) && !reClaudeXhigh.MatchString(n):
		return []string{"low", "medium", "high", "max"}
	case reMistralReason.MatchString(n):
		return []string{"high"}
	case reGPT5Base.MatchString(n):
		return []string{"minimal", "low", "medium", "high"}
	case reGPT5Mid.MatchString(n):
		return []string{"low", "medium", "high", "xhigh"}
	}
	return familyEfforts[ModelFamily(n)]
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

// CanDisableThinking reports whether the vendor documents a way to turn thinking off.
func CanDisableThinking(id string) bool {
	n := NormalizeModelID(id)
	switch {
	case ModelFamily(n) == "deepseek",
		reClaudeManual.MatchString(n),
		reClaudeDisablable.MatchString(n),
		reMistralReason.MatchString(n),
		strings.HasPrefix(n, "gemini-2.5-flash"):
		return true
	}
	return false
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
	target := strings.ToLower(it.ID + " " + it.Name)
	for _, neg := range []string{"nothink", "non-reasoning", "no-reasoning", "gpt-5-chat"} {
		if strings.Contains(target, neg) {
			return false
		}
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

// IsVisionModel reports whether a model accepts image input.
func IsVisionModel(it ModelItem) bool {
	if it.Vision != nil {
		return *it.Vision
	}
	if it.SupportsVision != nil {
		return *it.SupportsVision
	}
	if v, ok := capabilityBool(it.Capabilities, "imageInput", "image_input", "vision"); ok {
		return v
	}
	if it.Modalities != nil && len(it.Modalities.Input) > 0 {
		for _, m := range it.Modalities.Input {
			if m == "image" || m == "vision" {
				return true
			}
		}
		return false
	}
	n := NormalizeModelID(it.ID)
	target := strings.ToLower(it.ID + " " + it.Name)
	for _, neg := range []string{"no-vision", "text-only", "non-vision"} {
		if strings.Contains(target, neg) {
			return false
		}
	}
	if reDeepSeekText.MatchString(n) || strings.Contains(n, "hunyuan") || strings.HasPrefix(n, "hy3") {
		return false
	}
	if reMistralReason.MatchString(n) || reGeminiVision.MatchString(n) {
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
		return 128000, 16384
	}
}

// ToModelConfig maps a DC AI model entry to an agy-dc-ai model config with
// inferred inputs, reasoning ladder, wire format, and limits.
func ToModelConfig(it ModelItem) config.ModelConfig {
	ctxWin, maxOut := DefaultContext(it.ID)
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
	if IsVisionModel(it) {
		inputs = append(inputs, "image")
	}
	mc := config.ModelConfig{
		ID:            it.ID,
		Alias:         strings.ToLower(strings.ReplaceAll(it.ID, "/", "-")),
		Name:          DisplayName(it.Name, it.ID),
		Enabled:       true,
		Inputs:        inputs,
		ContextWindow: ctxWin,
		MaxTokens:     maxOut,
		DefaultMaxOut: min(32768, maxOut),
		SupportsTools: it.SupportsTools == nil || *it.SupportsTools,
	}
	if IsReasoningModel(it) {
		efforts, def, canDisable := ThinkingCapability(it)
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
// user's enabled flag, alias, roles, endpoint override and display name for
// models that already exist (reasoning capabilities are always re-inferred). New models are added with enableNew. Models no longer
// served by DC AI are dropped.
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
			f.API = old.API
		} else {
			f.Enabled = enableNew
		}
		out = append(out, f)
	}
	return out
}

type knownThinking struct {
	efforts    []string
	def        string
	canDisable bool
}

var (
	reDeepSeekV4   = regexp.MustCompile(`^deepseek-v4-(?:flash|pro)(?:-|$)`)
	reMistralSmall = regexp.MustCompile(`^mistral-small-(?:latest|2603)(?:-|$)`)
	reMistralMed   = regexp.MustCompile(`^mistral-medium-(?:latest|3-5)(?:-|$)`)
	reGPT5Older    = regexp.MustCompile(`^gpt-5\.(?:1|2|4)(?:-|$)`)
)

// knownThinkingCapability ports dc-ai-copilot getKnownThinkingCapability:
// curated per-model ladders that win over the generic vendor ladder.
func knownThinkingCapability(id string) (knownThinking, bool) {
	n := NormalizeModelID(id)
	if reClaudeAdaptive.MatchString(n) {
		efforts := []string{"low", "medium", "high", "max"}
		if reClaudeXhigh.MatchString(n) {
			efforts = []string{"low", "medium", "high", "xhigh", "max"}
		}
		def := "high"
		if strings.Contains(n, "sonnet-4-6") {
			def = "medium"
		}
		return knownThinking{efforts, def, reClaudeDisablable.MatchString(n)}, true
	}
	if reClaudeManual.MatchString(n) {
		return knownThinking{[]string{"low", "medium", "high", "max"}, "high", true}, true
	}
	gem := func(efforts []string, def string, canDisable bool) (knownThinking, bool) {
		return knownThinking{efforts, def, canDisable}, true
	}
	switch {
	case reDeepSeekV4.MatchString(n):
		return gem([]string{"low", "high", "max"}, "high", true)
	case reMistralSmall.MatchString(n), reMistralMed.MatchString(n):
		return gem([]string{"high"}, "high", true)
	case strings.HasPrefix(n, "gemini-3.7-flash"):
		return gem([]string{"low", "medium", "high"}, "medium", false)
	case strings.HasPrefix(n, "gemini-3.6-flash"):
		return gem([]string{"minimal", "low", "medium", "high"}, "medium", false)
	case strings.HasPrefix(n, "gemini-3.5-flash-lite"):
		return gem([]string{"minimal", "low", "medium", "high"}, "minimal", false)
	case strings.HasPrefix(n, "gemini-3.5-flash"):
		return gem([]string{"minimal", "low", "medium", "high"}, "medium", false)
	case strings.HasPrefix(n, "gemini-3.1-pro"):
		return gem([]string{"low", "medium", "high"}, "high", false)
	case strings.HasPrefix(n, "gemini-3.1-flash-lite"):
		return gem([]string{"minimal", "low", "medium", "high"}, "minimal", false)
	case strings.HasPrefix(n, "gemini-3-flash"):
		return gem([]string{"minimal", "low", "medium", "high"}, "high", false)
	case strings.HasPrefix(n, "gemini-3-pro"):
		return gem([]string{"low", "high"}, "high", false)
	case strings.HasPrefix(n, "gemini-2.5-pro"):
		return gem([]string{"low", "medium", "high"}, "high", false)
	case strings.HasPrefix(n, "gemini-2.5-flash-lite"):
		return gem([]string{"low", "medium", "high"}, "none", true)
	case strings.HasPrefix(n, "gemini-2.5-flash"):
		return gem([]string{"low", "medium", "high"}, "medium", true)
	case strings.Contains(n, "gpt-5.6"):
		return gem([]string{"low", "medium", "high", "xhigh", "max"}, "medium", true)
	case strings.Contains(n, "gpt-5.5-pro"):
		return gem([]string{"medium", "high", "xhigh"}, "high", false)
	case strings.Contains(n, "gpt-5.5"), reGPT5Older.MatchString(n):
		return gem([]string{"low", "medium", "high", "xhigh"}, "medium", true)
	case reGPT5Base.MatchString(n):
		return gem([]string{"minimal", "low", "medium", "high"}, "medium", false)
	}
	return knownThinking{}, false
}

// ThinkingCapability resolves (efforts, defaultEffort, canDisable) with the
// same precedence as dc-ai-copilot getThinkingCapability: explicit gateway
// metadata → curated per-model table → vendor ladder.
func ThinkingCapability(it ModelItem) ([]string, string, bool) {
	known, hasKnown := knownThinkingCapability(it.ID)
	raw := append(append([]string{}, it.ReasoningOptions...), it.ReasoningEfforts...)
	if declared := FilterEfforts(raw); len(declared) > 0 {
		canDisable := contains(raw, "none")
		def := strings.ToLower(strings.TrimSpace(it.DefaultReasoningEffort))
		switch {
		case def == "none" && canDisable:
		case contains(declared, def):
		case hasKnown && contains(declared, known.def):
			def = known.def
		case contains(declared, "medium"):
			def = "medium"
		default:
			def = declared[0]
		}
		return declared, def, canDisable
	}
	if hasKnown {
		return known.efforts, known.def, known.canDisable
	}
	efforts := VendorEfforts(it.ID)
	if len(efforts) == 0 {
		return []string{"low", "medium", "high", "max"}, "high", true
	}
	def := efforts[0]
	if contains(efforts, "medium") {
		def = "medium"
	}
	return efforts, def, ModelFamily(it.ID) == "deepseek"
}
