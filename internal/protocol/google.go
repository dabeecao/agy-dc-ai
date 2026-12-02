package protocol

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"strings"
)

// PrepareGeminiUpstream clones a Gemini request for direct upstream forwarding
// to `/v1beta/models/<id>:generateContent`, stripping synthetic bridge
// thoughtSignatures and adapting thinkingConfig to the model's Google ladder.
func PrepareGeminiUpstream(req *GeminiRequest, opts TranslateOptions) (*GeminiRequest, error) {
	if req == nil {
		return nil, fmt.Errorf("empty gemini request")
	}
	raw, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	var out GeminiRequest
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}

	for i := range out.Contents {
		var clean []GeminiPart
		for _, p := range out.Contents[i].Parts {
			if p.ThoughtSignature == PlaceholderThoughtSignature || IsDCAISyntheticThoughtSignature(p.ThoughtSignature) {
				p.ThoughtSignature = ""
			}
			if p.Thought && p.ThoughtSignature == "" {
				// Unsigned synthetic thoughts are skipped to avoid native Gemini
				// rejecting unverified thought blocks.
				continue
			}
			clean = append(clean, p)
		}
		out.Contents[i].Parts = clean
	}

	if out.GenerationConfig == nil {
		out.GenerationConfig = &GeminiGenConfig{}
	}
	if opts.Model.MaxTokens > 0 {
		if out.GenerationConfig.MaxOutputTokens <= 0 {
			def := opts.Model.DefaultMaxOut
			if def <= 0 {
				def = min(16384, opts.Model.MaxTokens)
			}
			out.GenerationConfig.MaxOutputTokens = def
		} else if out.GenerationConfig.MaxOutputTokens > opts.Model.MaxTokens {
			out.GenerationConfig.MaxOutputTokens = opts.Model.MaxTokens
		}
	}

	if opts.Model.Reasoning && !strings.EqualFold(opts.Model.Thinking.Mode, "off") {
		effort := ResolveEffort(req, opts)
		out.GenerationConfig.ThinkingConfig = buildGoogleThinkingConfig(effort, opts.Model.Thinking.CanDisable)
	}

	return &out, nil
}

func buildGoogleThinkingConfig(effort string, canDisable bool) *GeminiThinkingConfig {
	switch strings.ToLower(strings.TrimSpace(effort)) {
	case "none", "off", "disabled":
		if canDisable {
			zero := 0
			return &GeminiThinkingConfig{ThinkingBudget: &zero}
		}
		return &GeminiThinkingConfig{IncludeThoughts: true, ThinkingLevel: "MINIMAL"}
	case "minimal":
		return &GeminiThinkingConfig{IncludeThoughts: true, ThinkingLevel: "MINIMAL"}
	case "low":
		return &GeminiThinkingConfig{IncludeThoughts: true, ThinkingLevel: "LOW"}
	case "medium":
		return &GeminiThinkingConfig{IncludeThoughts: true, ThinkingLevel: "MEDIUM"}
	case "high":
		return &GeminiThinkingConfig{IncludeThoughts: true, ThinkingLevel: "HIGH"}
	case "xhigh":
		return &GeminiThinkingConfig{IncludeThoughts: true, ThinkingLevel: "XHIGH"}
	case "max":
		return &GeminiThinkingConfig{IncludeThoughts: true, ThinkingLevel: "MAX"}
	default:
		return nil
	}
}

type geminiErrorEnvelope struct {
	Error *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Status  string `json:"status"`
	} `json:"error,omitempty"`
}

func normalizeGeminiResponse(resp *GeminiResponse, modelLabel string) UsageSnapshot {
	if resp.ModelVersion == "" {
		resp.ModelVersion = modelLabel
	}
	for i := range resp.Candidates {
		if resp.Candidates[i].Content == nil {
			continue
		}
		for j := range resp.Candidates[i].Content.Parts {
			p := &resp.Candidates[i].Content.Parts[j]
			if p.FunctionCall != nil && strings.TrimSpace(p.ThoughtSignature) == "" {
				p.ThoughtSignature = PlaceholderThoughtSignature
			}
		}
	}
	var usage UsageSnapshot
	usage.ResponseID = resp.ResponseID
	if len(resp.Candidates) > 0 && resp.Candidates[0].FinishReason != "" {
		usage.StopReason = resp.Candidates[0].FinishReason
	}
	if resp.UsageMetadata != nil {
		usage.CacheReadTokens = resp.UsageMetadata.CachedContentTokenCount
		usage.ThoughtTokens = resp.UsageMetadata.ThoughtsTokenCount
		usage.OutputTokens = resp.UsageMetadata.CandidatesTokenCount
		input := resp.UsageMetadata.PromptTokenCount
		if usage.CacheReadTokens > 0 && input >= usage.CacheReadTokens {
			input -= usage.CacheReadTokens
		}
		usage.InputTokens = input
	}
	return usage
}

// GeminiUnaryPassthrough parses a native Gemini unary response, rejects any
// upstream error envelope, and normalizes tool-call signatures + usage.
func GeminiUnaryPassthrough(body []byte, modelLabel string) (*GeminiResponse, UsageSnapshot, error) {
	var errEnv geminiErrorEnvelope
	if err := json.Unmarshal(body, &errEnv); err == nil && errEnv.Error != nil {
		return nil, UsageSnapshot{}, fmt.Errorf("upstream gemini error (%d): %s", errEnv.Error.Code, errEnv.Error.Message)
	}
	var resp GeminiResponse
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, UsageSnapshot{}, fmt.Errorf("decode gemini unary response: %w", err)
	}
	usage := normalizeGeminiResponse(&resp, modelLabel)
	return &resp, usage, nil
}

// StreamGeminiToGemini reads a native Gemini SSE stream and forwards normalized
// GeminiResponse chunks while tracking usage.
func StreamGeminiToGemini(src io.Reader, modelLabel string, emitChunk func(*GeminiResponse) error) (UsageSnapshot, error) {
	var usage UsageSnapshot
	sawValid := false

	scanner := bufio.NewScanner(src)
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if payload == "" || payload == "[DONE]" {
			continue
		}
		var errEnv geminiErrorEnvelope
		if err := json.Unmarshal([]byte(payload), &errEnv); err == nil && errEnv.Error != nil {
			return usage, fmt.Errorf("upstream gemini stream error (%d): %s", errEnv.Error.Code, errEnv.Error.Message)
		}
		var chunk GeminiResponse
		if err := json.Unmarshal([]byte(payload), &chunk); err != nil {
			continue
		}
		sawValid = true
		chunkUsage := normalizeGeminiResponse(&chunk, modelLabel)
		if chunkUsage.ResponseID != "" {
			usage.ResponseID = chunkUsage.ResponseID
		}
		if chunkUsage.StopReason != "" {
			usage.StopReason = chunkUsage.StopReason
		}
		if chunk.UsageMetadata != nil {
			usage.InputTokens = chunkUsage.InputTokens
			usage.OutputTokens = chunkUsage.OutputTokens
			usage.CacheReadTokens = chunkUsage.CacheReadTokens
			usage.ThoughtTokens = chunkUsage.ThoughtTokens
		}
		if err := emitChunk(&chunk); err != nil {
			return usage, err
		}
	}
	if err := scanner.Err(); err != nil {
		return usage, err
	}
	if !sawValid {
		return usage, fmt.Errorf("upstream gemini stream ended without any valid SSE event")
	}
	return usage, nil
}
