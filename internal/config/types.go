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
	Catalog       CatalogConfig     `json:"catalog,omitempty"`
	Providers     []ProviderConfig  `json:"providers"`
	Guardrails    GuardrailConfig   `json:"guardrails"`
	Vision        VisionConfig      `json:"vision"`
	Antigravity   AntigravityConfig `json:"antigravity"`
	UpdatedAt     time.Time         `json:"updatedAt,omitempty"`
}

// CatalogConfig controls model capability enrichment.
type CatalogConfig struct {
	UseModelsDev *bool `json:"useModelsDev,omitempty"` // nil = true (enrich from models.dev)
}

// UseModelsDev reports whether models.dev enrichment is enabled (default true).
func (c Config) UseModelsDev() bool {
	return c.Catalog.UseModelsDev == nil || *c.Catalog.UseModelsDev
}

type ServerConfig struct {
	Host             string `json:"host"`
	Port             int    `json:"port"`
	AllowInsecureLAN bool   `json:"allowInsecureLan,omitempty"` // Explicit opt-in for http:// LAN upstreams
	ReadTimeoutSec   int    `json:"readTimeoutSec"`
	WriteTimeoutSec  int    `json:"writeTimeoutSec"`
	UpstreamTimeout  int    `json:"upstreamTimeoutSec"`
}

type ProviderConfig struct {
	ID            string            `json:"id"`
	Name          string            `json:"name"`
	Enabled       bool              `json:"enabled"`
	API           string            `json:"api"`     // One of SupportedAPIs (default "openai-responses")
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

// Upstream DC AI endpoint dialects (aligned with dsh-dc-ai-api).
const (
	APIResponses = "openai-responses"     // POST /v1/responses (default)
	APIChat      = "openai-completions"   // POST /v1/chat/completions
	APIAnthropic = "anthropic-messages"   // POST /v1/messages
	APIGoogle    = "google-generative-ai" // POST /v1beta/models/<id>:...
)

// SupportedAPIs lists the canonical wire protocols in UI display order.
var SupportedAPIs = []string{APIResponses, APIChat, APIAnthropic, APIGoogle}

// IsSupportedAPI reports whether api is one of the canonical wire protocols.
func IsSupportedAPI(api string) bool {
	for _, s := range SupportedAPIs {
		if api == s {
			return true
		}
	}
	return false
}

// NormalizeAPIType maps endpoint aliases to one of SupportedAPIs. Empty
// defaults to APIResponses. Unknown values are returned trimmed so
// ValidateConfig can reject them.
func NormalizeAPIType(api string) string {
	switch strings.ToLower(strings.TrimSpace(api)) {
	case "", "openai-responses", "responses", "response":
		return APIResponses
	case "openai", "openai-compatible", "openai-completions", "chat-completions", "chat", "completions", "dc-ai", "dcai":
		return APIChat
	case "anthropic-messages", "anthropic", "claude", "messages":
		return APIAnthropic
	case "google-generative-ai", "google", "gemini", "google-gemini":
		return APIGoogle
	default:
		return strings.TrimSpace(api)
	}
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

// VisionConfig sends image/video requests aimed at a text-only model (e.g.
// DeepSeek) to a vision-capable model instead of dropping the media.
type VisionConfig struct {
	AutoRoute bool   `json:"autoRoute"`
	Model     string `json:"model"` // "provider/model", alias or id; empty = first enabled vision model
}

type GuardrailConfig struct {
	MaxRequestsPerMinute int `json:"maxRequestsPerMinute"` // Anti-runaway-loop protection per minute
	MaxConcurrent        int `json:"maxConcurrent"`        // Concurrent upstream requests cap
	MaxRetries           int `json:"maxRetries"`           // Transient retry count (5xx/429)
}

type AntigravityConfig struct {
	SettingsPath    string `json:"settingsPath"`              // Default: ~/.gemini/antigravity-cli/settings.json
	IDESettingsPath string `json:"ideSettingsPath,omitempty"` // Antigravity IDE user settings.json (auto-detected when empty)
	ModelPrefix     string `json:"modelPrefix"`               // Prefix in Antigravity model picker, e.g., "dcai/"
	// UnlockOrchestrator injects Antigravity's tier-gated "Orchestrator" mode
	// selector (gemini-pro-orchestrator) into the model catalog so accounts
	// whose catalog lacks it (e.g., free tiers) can use Orchestrator/Executor
	// with DCAI models. Opt-in; off by default. When on, DCAI models also lead
	// the orchestrator/executor role lists so they become the silent defaults.
	UnlockOrchestrator bool `json:"unlockOrchestrator"`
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
		},
		Providers: []ProviderConfig{DefaultDCAIProvider()},
		Guardrails: GuardrailConfig{
			MaxRequestsPerMinute: 120,
			MaxConcurrent:        12,
			MaxRetries:           1,
		},
		Vision: VisionConfig{AutoRoute: true},
		Antigravity: AntigravityConfig{
			ModelPrefix: "",
		},
	}
}

// DefaultDCAIProvider returns the built-in DC AI provider (disabled until an API key is set).
func DefaultDCAIProvider() ProviderConfig {
	return ProviderConfig{
		ID:       DefaultProviderID,
		Name:     DefaultProviderName,
		Enabled:  false,
		API:      APIResponses,
		BaseURL:  DefaultBaseURL,
		AuthType: "bearer",
		Source:   "dc-ai",
		Models:   []ModelConfig{},
	}
}
