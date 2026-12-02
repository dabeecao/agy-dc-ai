package protocol

import (
	"strings"
	"testing"

	"agy-dc-ai/internal/config"
)

func TestPrepareGeminiUpstreamStripsSyntheticSignaturesAndAdaptsThinking(t *testing.T) {
	req := &GeminiRequest{
		Contents: []GeminiContent{
			{Role: "user", Parts: []GeminiPart{{Text: "hi"}}},
			{Role: "model", Parts: []GeminiPart{
				{Text: "internal thought", Thought: true},
				{ThoughtSignature: PlaceholderThoughtSignature, FunctionCall: &GeminiFunctionCall{ID: "c1", Name: "fn", Args: map[string]any{}}},
			}},
		},
	}
	m := config.ModelConfig{
		ID:        "gemini-4-neon",
		MaxTokens: 65536,
		Reasoning: true,
		Thinking: config.ThinkingConfig{
			Mode:         "enabled",
			Efforts:      []string{"low", "medium", "high", "xhigh"},
			DefaultLevel: "high",
		},
	}

	out, err := PrepareGeminiUpstream(req, TranslateOptions{Model: m, EffortOverride: "xhigh"})
	if err != nil {
		t.Fatalf("PrepareGeminiUpstream: %v", err)
	}
	if len(out.Contents[1].Parts) != 1 || out.Contents[1].Parts[0].ThoughtSignature != "" {
		t.Fatalf("expected unsigned thought stripped and synthetic signature cleared: %+v", out.Contents[1].Parts)
	}
	if out.GenerationConfig == nil || out.GenerationConfig.ThinkingConfig == nil || out.GenerationConfig.ThinkingConfig.ThinkingLevel != "XHIGH" {
		t.Fatalf("expected thinkingLevel XHIGH, got %+v", out.GenerationConfig)
	}

	// Models without xhigh in their ladder clamp xhigh -> HIGH; max-capable models emit MAX.
	argon := m
	argon.ID = "gemini-4-argon"
	argon.Thinking.Efforts = []string{"low", "medium", "high"}
	clampedOut, err := PrepareGeminiUpstream(req, TranslateOptions{Model: argon, EffortOverride: "xhigh"})
	if err != nil {
		t.Fatalf("PrepareGeminiUpstream(argon): %v", err)
	}
	if clampedOut.GenerationConfig.ThinkingConfig.ThinkingLevel != "HIGH" {
		t.Fatalf("expected argon xhigh override clamped to HIGH, got %+v", clampedOut.GenerationConfig.ThinkingConfig)
	}

	maxModel := m
	maxModel.ID = "deepseek-v4"
	maxModel.Thinking.Efforts = []string{"low", "high", "max"}
	maxOut, err := PrepareGeminiUpstream(req, TranslateOptions{Model: maxModel, EffortOverride: "max"})
	if err != nil {
		t.Fatalf("PrepareGeminiUpstream(max): %v", err)
	}
	if maxOut.GenerationConfig.ThinkingConfig.ThinkingLevel != "MAX" {
		t.Fatalf("expected thinkingLevel MAX, got %+v", maxOut.GenerationConfig.ThinkingConfig)
	}
}

func TestStreamGeminiToGeminiAddsPlaceholderSignatureAndTracksUsage(t *testing.T) {
	sse := strings.Join([]string{
		`data: {"responseId":"g1","candidates":[{"content":{"role":"model","parts":[{"functionCall":{"name":"ping","args":{"x":1}}}]}}]}`,
		`data: {"responseId":"g1","candidates":[{"finishReason":"STOP","content":{"role":"model","parts":[{"text":"done"}]}}],"usageMetadata":{"promptTokenCount":15,"cachedContentTokenCount":5,"candidatesTokenCount":4,"thoughtsTokenCount":2}}`,
	}, "\n")

	var chunks []*GeminiResponse
	usage, err := StreamGeminiToGemini(strings.NewReader(sse), "dc-ai/gemini-4-neon", func(r *GeminiResponse) error {
		chunks = append(chunks, r)
		return nil
	})
	if err != nil {
		t.Fatalf("StreamGeminiToGemini: %v", err)
	}
	if len(chunks) != 2 {
		t.Fatalf("expected 2 chunks, got %d", len(chunks))
	}
	if chunks[0].Candidates[0].Content.Parts[0].ThoughtSignature != PlaceholderThoughtSignature {
		t.Fatalf("expected placeholder signature added on functionCall")
	}
	if usage.InputTokens != 10 || usage.CacheReadTokens != 5 || usage.OutputTokens != 4 || usage.ThoughtTokens != 2 {
		t.Fatalf("unexpected usage: %+v", usage)
	}
}
