package config

import (
	"encoding/json"
	"strings"
	"time"
)

const (
	DefaultListenHost = "127.0.0.1"
	DefaultListenPort = 24190
	CurrentSchemaVer  = 1

	// DefaultProviderID is the provider id used for the built-in DC AI endpoint.
	DefaultProviderID   = "dc-ai"
	DefaultProviderName = "DC AI"
	// DefaultBaseURL is the public DC AI OpenAI-compatible endpoint.
	DefaultBaseURL = "https://dc-ai.dabeecao.org/v1"
	// DefaultModelPrefix namespaces DC AI models in the Antigravity model picker.
	DefaultModelPrefix = "dcai/"
)

type Config struct {
	SchemaVersion int               `json:"schemaVersion"`
	Server        ServerConfig      `json:"server"`
	Providers     []ProviderConfig  `json:"providers"`
	Routing       RoutingConfig     `json:"routing"`
	Guardrails    GuardrailConfig   `json:"guardrails"`
	Antigravity   AntigravityConfig `json:"antigravity"`
	UpdatedAt     time.Time         `json:"updatedAt,omitempty"`
}

type ServerConfig struct {
	Host             string `json:"host"`
	Port             int    `json:"port"`
	AllowInsecureLAN bool   `json:"allowInsecureLan,omitempty"` // Explicit opt-in for http:// LAN upstreams
	ReadTimeoutSec   int    `json:"readTimeoutSec"`
	WriteTimeoutSec  int    `json:"writeTimeoutSec"`
	UpstreamTimeout  int    `json:"upstreamTimeoutSec"`
	LogPrompts       bool   `json:"logPrompts"` // Always false by default for privacy
}

type ProviderConfig struct {
	ID            string            `json:"id"`
	Name          string            `json:"name"`
	Enabled       bool              `json:"enabled"`
	API           string            `json:"api"`     // Always "openai-compatible" (DC AI /v1/chat/completions)
	BaseURL       string            `json:"baseUrl"` // e.g., https://dc-ai.dabeecao.org/v1
	AuthType      string            `json:"auth"`    // "bearer" (default), "apiKey", or "none"
	APIKey        SecretString      `json:"apiKey"`  // Redacted on standard MarshalJSON
	CustomHeaders map[string]string `json:"customHeaders,omitempty"`
	Source        string            `json:"source,omitempty"` // "dc-ai" or "manual"
	Models        []ModelConfig     `json:"models"`
}

// MarshalJSON redacts CustomHeaders values alongside SecretString APIKey so
// public API/JSON responses never disclose bearer tokens or custom auth headers.
func (p ProviderConfig) MarshalJSON() ([]byte, error) {
	type providerAlias ProviderConfig
	out := providerAlias(p)
	if len(p.CustomHeaders) > 0 {
		masked := make(map[string]string, len(p.CustomHeaders))
		for k, v := range p.CustomHeaders {
			if strings.TrimSpace(v) != "" {
				masked[k] = NewSecret(v).Masked()
			} else {
				masked[k] = v
			}
		}
		out.CustomHeaders = masked
	}
	return json.Marshal(out)
}

// Upstream DC AI endpoint dialects.
const (
	APIChat      = "openai-compatible" // POST /v1/chat/completions
	APIResponses = "openai-responses"  // POST /v1/responses
)

// NormalizeAPIType maps endpoint aliases to APIChat or APIResponses. Unknown
// values are returned trimmed so ValidateConfig can reject them.
func NormalizeAPIType(api string) string {
	switch strings.ToLower(strings.TrimSpace(api)) {
	case "", "openai", "openai-compatible", "openai-completions", "chat-completions", "chat", "completions", "dc-ai", "dcai":
		return APIChat
	case "openai-responses", "responses", "response":
		return APIResponses
	default:
		return strings.TrimSpace(api)
	}
}

// NormalizeModelAPI is NormalizeAPIType for per-model overrides, where empty
// (or "default"/"inherit") means "use the provider endpoint".
func NormalizeModelAPI(api string) string {
	switch strings.ToLower(strings.TrimSpace(api)) {
	case "", "default", "inherit", "provider":
		return ""
	default:
		return NormalizeAPIType(api)
	}
}

// EffectiveAPI returns the endpoint dialect used for model m on provider p.
func EffectiveAPI(p ProviderConfig, m ModelConfig) string {
	if a := NormalizeModelAPI(m.API); a != "" {
		return a
	}
	return NormalizeAPIType(p.API)
}

// Reasoning request formats understood by the DC AI gateway. They mirror the
// per-family wire shapes used by dc-ai-copilot.
const (
	// ReasoningFormatThinking sends `thinking: {type}` plus `reasoning_effort` (DC AI default).
	ReasoningFormatThinking = "thinking"
	// ReasoningFormatEffort sends only `reasoning_effort` (Mistral reasoning models).
	ReasoningFormatEffort = "reasoning_effort"
	// ReasoningFormatClaudeAdaptive sends `thinking: {type: adaptive}` + `output_config.effort` (Claude 4.6+/5).
	ReasoningFormatClaudeAdaptive = "claude_adaptive"
	// ReasoningFormatClaudeManual sends `thinking: {type: enabled, budget_tokens}` (Claude 4.0–4.5).
	ReasoningFormatClaudeManual = "claude_manual"
)

type ThinkingConfig struct {
	Mode         string   `json:"mode"`         // "enabled" or "off"
	Efforts      []string `json:"efforts"`      // e.g., ["minimal","low","medium","high","xhigh","max"]
	DefaultLevel string   `json:"defaultLevel"` // e.g., "high"
	BudgetTokens int      `json:"budgetTokens,omitempty"`
	// Format selects the DC AI reasoning wire shape (see ReasoningFormat*). Empty = inferred from model id.
	Format string `json:"format,omitempty"`
	// CanDisable reports whether the vendor documents a way to turn thinking off.
	CanDisable bool `json:"canDisable,omitempty"`
}

type ModelConfig struct {
	ID            string         `json:"id"`    // Upstream model ID, e.g., "MiniMax-M3.1-Flash"
	Alias         string         `json:"alias"` // Short alias exposed to Antigravity, e.g., "minimax-m3.1-flash"
	Name          string         `json:"name"`  // Human-readable name
	Enabled       bool           `json:"enabled"`
	Inputs        []string       `json:"inputs"` // ["text"], ["text","image","video"]
	Reasoning     bool           `json:"reasoning"`
	Thinking      ThinkingConfig `json:"thinking"`
	ContextWindow int            `json:"contextWindow"`
	MaxTokens     int            `json:"maxTokens"`
	DefaultMaxOut int            `json:"defaultMaxOut"` // Safe default max_tokens when client omits it
	SupportsTools bool           `json:"supportsTools"`
	Roles         []string       `json:"roles,omitempty"`    // Optional: ["orchestrator","executor"]; empty allows both
	Priority      int            `json:"priority,omitempty"` // Lower = preferred for tie-break
	Tags          []string       `json:"tags,omitempty"`     // e.g., ["unlimited", "fast"]
	// API optionally overrides the provider endpoint for this model
	// ("openai-compatible" or "openai-responses"); empty inherits the provider.
	API string `json:"api,omitempty"`
}

// AllowsRole reports whether the model is permitted in the given Orchestrator
// role ("orchestrator" or "executor"). When Roles is empty, both are allowed.
func (m ModelConfig) AllowsRole(role string) bool {
	if len(m.Roles) == 0 {
		return true
	}
	for _, r := range m.Roles {
		if strings.EqualFold(strings.TrimSpace(r), role) {
			return true
		}
	}
	return false
}

func (m ModelConfig) SupportsMedia(kind string) bool {
	for _, in := range m.Inputs {
		if in == kind {
			return true
		}
	}
	return false
}

type RoutingConfig struct {
	DefaultModel        string            `json:"defaultModel"`        // "provider/model" or alias
	TierMap             map[string]string `json:"tierMap"`             // flash, flash_lite, pro -> "provider/model"
	BackgroundGuard     bool              `json:"backgroundGuard"`     // Detect title/compact/btw -> route to fast model + low effort
	BackgroundModel     string            `json:"backgroundModel"`     // e.g., "minimax/MiniMax-M3.1-Flash"
	BackgroundEffort    string            `json:"backgroundEffort"`    // e.g., "minimal"
	MultimodalAutoRoute bool              `json:"multimodalAutoRoute"` // Auto-route image/video requests to multimodal model
	MultimodalModel     string            `json:"multimodalModel"`     // e.g., "qwen/qwen4-max"
	FallbackEnabled     bool              `json:"fallbackEnabled"`
	FallbackOrder       []string          `json:"fallbackOrder"` // Ordered list of "provider/model"
}

type GuardrailConfig struct {
	MaxRequestsPerMinute int `json:"maxRequestsPerMinute"` // Anti-runaway-loop protection per minute
	MaxConcurrent        int `json:"maxConcurrent"`        // Concurrent upstream requests cap
	BreakerFailureLimit  int `json:"breakerFailureLimit"`  // Consecutive 5xx/network failures before tripping breaker
	BreakerCooldownSec   int `json:"breakerCooldownSec"`   // Cooldown duration before half-open probe
	MaxRetries           int `json:"maxRetries"`           // Transient retry count (5xx/429)
}

type AntigravityConfig struct {
	SettingsPath      string `json:"settingsPath"`              // Default: ~/.gemini/antigravity-cli/settings.json
	IDESettingsPath   string `json:"ideSettingsPath,omitempty"` // Antigravity IDE user settings.json (auto-detected when empty)
	ExposeTierAliases bool   `json:"exposeTierAliases"`         // Also register dcai-fast / dcai-pro smart aliases
	ModelPrefix       string `json:"modelPrefix"`               // Prefix in Antigravity model picker, e.g., "dcai/"
	// UnlockOrchestrator injects Antigravity's tier-gated "Orchestrator" mode
	// selector (gemini-pro-orchestrator) into the model catalog so accounts
	// whose catalog lacks it (e.g., free tiers) can use Orchestrator/Executor
	// with DCAI models. Opt-in; off by default. When on, DCAI models also lead
	// the orchestrator/executor role lists so they become the silent defaults.
	UnlockOrchestrator bool     `json:"unlockOrchestrator"`
	SyncedModels       []string `json:"syncedModels,omitempty"`
}

func DefaultConfig() Config {
	return Config{
		SchemaVersion: CurrentSchemaVer,
		Server: ServerConfig{
			Host:             DefaultListenHost,
			Port:             DefaultListenPort,
			AllowInsecureLAN: false,
			ReadTimeoutSec:   60,
			WriteTimeoutSec:  600,
			UpstreamTimeout:  300,
			LogPrompts:       false,
		},
		Providers: []ProviderConfig{DefaultDCAIProvider()},
		Routing: RoutingConfig{
			TierMap: map[string]string{
				"flash":      "",
				"flash_lite": "",
				"pro":        "",
			},
			BackgroundGuard:     true,
			BackgroundEffort:    "minimal",
			MultimodalAutoRoute: true,
			FallbackEnabled:     true,
			FallbackOrder:       []string{},
		},
		Guardrails: GuardrailConfig{
			MaxRequestsPerMinute: 120,
			MaxConcurrent:        12,
			BreakerFailureLimit:  5,
			BreakerCooldownSec:   30,
			MaxRetries:           1,
		},
		Antigravity: AntigravityConfig{
			ExposeTierAliases: false,
			ModelPrefix:       "",
		},
	}
}

// DefaultDCAIProvider returns the built-in DC AI provider (disabled until an API key is set).
func DefaultDCAIProvider() ProviderConfig {
	return ProviderConfig{
		ID:       DefaultProviderID,
		Name:     DefaultProviderName,
		Enabled:  false,
		API:      "openai-compatible",
		BaseURL:  DefaultBaseURL,
		AuthType: "bearer",
		Source:   "dc-ai",
		Models:   []ModelConfig{},
	}
}

// AutoConfigureSmartRouting picks sensible tier, background, multimodal, and
// fallback routes based on the available enabled models.
func AutoConfigureSmartRouting(cfg *Config) {
	var fastRef, proRef, multiRef string
	var allRefs []string

	for _, p := range cfg.Providers {
		if !p.Enabled {
			continue
		}
		for _, m := range p.Models {
			if !m.Enabled {
				continue
			}
			ref := p.ID + "/" + m.ID
			allRefs = append(allRefs, ref)
			lower := strings.ToLower(m.ID + " " + m.Name)

			if m.SupportsMedia("image") || m.SupportsMedia("video") {
				if multiRef == "" {
					multiRef = ref
				}
			}
			isFast := strings.Contains(lower, "flash") || strings.Contains(lower, "lite") || strings.Contains(lower, "fast") || strings.Contains(lower, "haiku")
			isPro := !isFast && (strings.Contains(lower, "-max") || strings.Contains(lower, " max") || strings.Contains(lower, "pro") || strings.Contains(lower, "opus") || strings.Contains(lower, "sonnet"))
			if isFast {
				if fastRef == "" {
					fastRef = ref
				}
			}
			if isPro {
				if proRef == "" {
					proRef = ref
				}
			}
		}
	}

	if len(allRefs) == 0 {
		return
	}
	if fastRef == "" {
		fastRef = allRefs[0]
	}
	if proRef == "" {
		if len(allRefs) > 1 {
			proRef = allRefs[1]
		} else {
			proRef = allRefs[0]
		}
	}
	if multiRef == "" {
		multiRef = proRef
	}

	if cfg.Routing.TierMap == nil {
		cfg.Routing.TierMap = map[string]string{}
	}
	if cfg.Routing.DefaultModel == "" {
		cfg.Routing.DefaultModel = fastRef
	}
	if cfg.Routing.TierMap["flash"] == "" {
		cfg.Routing.TierMap["flash"] = fastRef
	}
	if cfg.Routing.TierMap["flash_lite"] == "" {
		cfg.Routing.TierMap["flash_lite"] = fastRef
	}
	if cfg.Routing.TierMap["pro"] == "" {
		cfg.Routing.TierMap["pro"] = proRef
	}
	if cfg.Routing.BackgroundModel == "" {
		cfg.Routing.BackgroundModel = fastRef
	}
	if cfg.Routing.BackgroundEffort == "" {
		cfg.Routing.BackgroundEffort = "minimal"
	}
	if cfg.Routing.MultimodalModel == "" {
		cfg.Routing.MultimodalModel = multiRef
	}
	if len(cfg.Routing.FallbackOrder) == 0 {
		cfg.Routing.FallbackOrder = allRefs
	}
}
