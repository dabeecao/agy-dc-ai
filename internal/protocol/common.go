package protocol

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"agy-dc-ai/internal/config"
)

// TranslateOptions customizes how a Gemini request is mapped to a DC AI
// OpenAI-compatible chat completions request.
type TranslateOptions struct {
	Model          config.ModelConfig
	Stream         bool
	EffortOverride string // Non-empty overrides model/client effort (e.g., background guard -> "minimal")
}

// UsageSnapshot captures normalized token accounting for telemetry & Gemini usageMetadata.
type UsageSnapshot struct {
	InputTokens        int
	OutputTokens       int
	CacheCreationToken int
	CacheReadTokens    int
	ThoughtTokens      int
	StopReason         string
	ResponseID         string
}

// InspectRequestSignals extracts lightweight routing signals (media presence,
// approximate character length, background-request markers) without storing body.
type RequestSignals struct {
	HasImage          bool
	HasVideo          bool
	HasTools          bool
	MessageCount      int
	ApproxInputTokens int
	SystemPreview     string
	LastUserPreview   string
}

func ExtractRequestSignals(req *GeminiRequest) RequestSignals {
	var sig RequestSignals
	if req == nil {
		return sig
	}
	sig.MessageCount = len(req.Contents)
	for _, t := range req.Tools {
		if len(t.FunctionDeclarations) > 0 {
			sig.HasTools = true
		}
	}

	totalChars := 0
	if sys := req.EffectiveSystem(); sys != nil {
		for _, p := range sys.Parts {
			totalChars += len(p.Text)
			if sig.SystemPreview == "" && p.Text != "" {
				sig.SystemPreview = truncate(p.Text, 300)
			}
		}
	}

	for _, c := range req.Contents {
		for _, p := range c.Parts {
			totalChars += len(p.Text)
			if p.InlineData != nil {
				if isMimePrefix(p.InlineData.MimeType, "image/") {
					sig.HasImage = true
				} else if isMimePrefix(p.InlineData.MimeType, "video/") {
					sig.HasVideo = true
				}
			}
			if p.FileData != nil {
				if isMimePrefix(p.FileData.MimeType, "image/") {
					sig.HasImage = true
				} else if isMimePrefix(p.FileData.MimeType, "video/") {
					sig.HasVideo = true
				}
			}
			if p.FunctionCall != nil {
				if b, err := json.Marshal(p.FunctionCall); err == nil {
					totalChars += len(b)
				}
			}
			if p.FunctionResponse != nil {
				if b, err := json.Marshal(p.FunctionResponse); err == nil {
					totalChars += len(b)
				}
			}
			if (c.Role == "" || c.Role == "user") && p.Text != "" {
				sig.LastUserPreview = truncate(p.Text, 300)
			}
		}
	}

	if totalChars > 0 {
		sig.ApproxInputTokens = max(1, totalChars/4)
	}
	return sig
}

func truncate(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	cut := s[:maxLen]
	for len(cut) > 0 && !utf8.ValidString(cut) {
		cut = cut[:len(cut)-1]
	}
	return cut
}

func isMimePrefix(mime, prefix string) bool {
	if len(mime) < len(prefix) {
		return false
	}
	for i := 0; i < len(prefix); i++ {
		a := mime[i]
		if a >= 'A' && a <= 'Z' {
			a += 'a' - 'A'
		}
		if a != prefix[i] {
			return false
		}
	}
	return true
}

func clampEffort(desired string, supported []string) string {
	desired = strings.ToLower(strings.TrimSpace(desired))
	if len(supported) == 0 {
		return desired
	}
	for _, s := range supported {
		if strings.EqualFold(s, desired) {
			return s
		}
	}
	// Rank ordering to pick nearest supported level
	rank := map[string]int{
		"minimal": 1,
		"low":     2,
		"medium":  3,
		"high":    4,
		"xhigh":   5,
		"max":     6,
	}
	wantRank, ok := rank[desired]
	if !ok {
		return supported[len(supported)/2]
	}
	best := supported[0]
	bestDist := 999
	for _, s := range supported {
		r := rank[strings.ToLower(s)]
		d := r - wantRank
		if d < 0 {
			d = -d
		}
		// Ties round up so a requested level never silently thinks less.
		if d < bestDist || (d == bestDist && r > rank[strings.ToLower(best)]) {
			bestDist = d
			best = s
		}
	}
	return best
}

func normalizeRole(role string) string {
	switch strings.ToLower(strings.TrimSpace(role)) {
	case "model", "assistant":
		return "assistant"
	default:
		return "user"
	}
}

func deterministicToolID(msgIdx, partIdx, seq int, name string) string {
	h := sha256.Sum256([]byte(fmt.Sprintf("%d:%d:%d:%s", msgIdx, partIdx, seq, name)))
	return "call_" + hex.EncodeToString(h[:8])
}

func serializeToolResponse(resp map[string]any) string {
	if resp == nil {
		return "{}"
	}
	if s, ok := resp["output"].(string); ok && len(resp) == 1 {
		return s
	}
	if s, ok := resp["result"].(string); ok && len(resp) == 1 {
		return s
	}
	b, err := json.Marshal(resp)
	if err != nil {
		return fmt.Sprintf("%v", resp)
	}
	return string(b)
}

// normalizeJSONSchema converts Gemini uppercase schema types (OBJECT, STRING, ...)
// and string-encoded integer keywords recursively to standard JSON Schema.
func normalizeJSONSchema(in map[string]any) map[string]any {
	if in == nil {
		return nil
	}
	out := make(map[string]any, len(in))
	for k, v := range in {
		if k == "$schema" {
			continue
		}
		if k == "type" {
			if s, ok := v.(string); ok {
				out[k] = strings.ToLower(s)
				continue
			}
		}
		if isSchemaIntKeyword(k) {
			if s, ok := v.(string); ok {
				if n, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64); err == nil {
					out[k] = n
					continue
				}
			}
		}
		switch typed := v.(type) {
		case map[string]any:
			out[k] = normalizeJSONSchema(typed)
		case []any:
			arr := make([]any, len(typed))
			for i, elem := range typed {
				if m, ok := elem.(map[string]any); ok {
					arr[i] = normalizeJSONSchema(m)
				} else {
					arr[i] = elem
				}
			}
			out[k] = arr
		default:
			out[k] = v
		}
	}
	if t, _ := out["type"].(string); t == "object" {
		if _, hasProps := out["properties"]; !hasProps {
			out["properties"] = map[string]any{}
		}
	}
	return out
}

func isSchemaIntKeyword(key string) bool {
	switch key {
	case "minItems", "maxItems", "minLength", "maxLength", "minProperties", "maxProperties":
		return true
	default:
		return false
	}
}

// decodeToolArgs parses tool-call argument JSON into a non-nil map. Upstream
// models occasionally emit a literal `null` or malformed JSON for tool input;
// json.Unmarshal("null", &m) sets m to nil, which would serialize as args:null
// and trip Antigravity's "expected a JSON object, got null" validation. Always
// return an object so a degraded tool call surfaces as a missing-field error
// the model can recover from, never a null-args hard rejection.
func decodeToolArgs(raw string) map[string]any {
	args := map[string]any{}
	if raw = strings.TrimSpace(raw); raw != "" {
		_ = json.Unmarshal([]byte(raw), &args)
	}
	if args == nil {
		args = map[string]any{}
	}
	return args
}

func toGeminiUsage(u UsageSnapshot) *GeminiUsageMetadata {
	promptTotal := u.InputTokens + u.CacheCreationToken + u.CacheReadTokens
	return &GeminiUsageMetadata{
		PromptTokenCount:        promptTotal,
		CandidatesTokenCount:    u.OutputTokens,
		TotalTokenCount:         promptTotal + u.OutputTokens + u.ThoughtTokens,
		CachedContentTokenCount: u.CacheReadTokens,
		ThoughtsTokenCount:      u.ThoughtTokens,
	}
}
