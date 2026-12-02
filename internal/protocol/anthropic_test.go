package protocol

import (
	"strings"
	"testing"

	"agy-dc-ai/internal/config"
)

func TestGeminiToAnthropicAndReasoning(t *testing.T) {
	req := &GeminiRequest{
		SystemInstruction: &GeminiContent{Parts: []GeminiPart{{Text: "Be concise"}}},
		Tools: []GeminiTool{{
			FunctionDeclarations: []GeminiFunctionDeclaration{{
				Name:        "get_weather",
				Description: "Lookup weather",
				Parameters:  map[string]any{"type": "OBJECT", "properties": map[string]any{"city": map[string]any{"type": "STRING"}}},
			}},
		}},
		Contents: []GeminiContent{
			{Role: "user", Parts: []GeminiPart{{Text: "Weather?"}}},
			{Role: "model", Parts: []GeminiPart{
				{Text: "hidden thought", Thought: true},
				{FunctionCall: &GeminiFunctionCall{ID: "call_1", Name: "get_weather", Args: map[string]any{"city": "Hanoi"}}},
			}},
			{Role: "user", Parts: []GeminiPart{
				{FunctionResponse: &GeminiFunctionResponse{ID: "call_1", Name: "get_weather", Response: map[string]any{"temp": 25}}},
			}},
		},
	}

	m := config.ModelConfig{
		ID:            "claude-opus-4-6",
		MaxTokens:     64000,
		SupportsTools: true,
		Reasoning:     true,
		Thinking: config.ThinkingConfig{
			Mode:         "enabled",
			Efforts:      []string{"low", "medium", "high", "max"},
			DefaultLevel: "high",
			Format:       config.ReasoningFormatClaudeAdaptive,
		},
	}

	antReq, err := GeminiToAnthropic(req, TranslateOptions{Model: m, Stream: true, EffortOverride: "max"})
	if err != nil {
		t.Fatalf("GeminiToAnthropic: %v", err)
	}
	if antReq.System != "Be concise" || len(antReq.Tools) != 1 || antReq.Tools[0].InputSchema["type"] != "object" {
		t.Fatalf("unexpected system/tools: %+v", antReq)
	}
	if antReq.Thinking == nil || antReq.Thinking.Type != "adaptive" || antReq.OutputConfig == nil || antReq.OutputConfig.Effort != "max" {
		t.Fatalf("unexpected adaptive thinking config: thinking=%+v output=%+v", antReq.Thinking, antReq.OutputConfig)
	}
	if len(antReq.Messages) != 3 || antReq.Messages[1].Content[0].Type != "tool_use" || antReq.Messages[2].Content[0].Type != "tool_result" {
		t.Fatalf("unexpected messages: %+v", antReq.Messages)
	}
}

func TestStreamAnthropicToGemini(t *testing.T) {
	sse := strings.Join([]string{
		`data: {"type":"message_start","message":{"id":"msg_1","usage":{"input_tokens":10,"cache_read_input_tokens":4,"output_tokens":1}}}`,
		`data: {"type":"content_block_start","index":0,"content_block":{"type":"thinking"}}`,
		`data: {"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"step 1"}}`,
		`data: {"type":"content_block_stop","index":0}`,
		`data: {"type":"content_block_start","index":1,"content_block":{"type":"text"}}`,
		`data: {"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"OK"}}`,
		`data: {"type":"content_block_stop","index":1}`,
		`data: {"type":"content_block_start","index":2,"content_block":{"type":"tool_use","id":"tu_1","name":"ping"}}`,
		`data: {"type":"content_block_delta","index":2,"delta":{"type":"input_json_delta","partial_json":"{\"ok\":true}"}}`,
		`data: {"type":"content_block_stop","index":2}`,
		`data: {"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"output_tokens":12}}`,
		`data: {"type":"message_stop"}`,
	}, "\n")

	var chunks []*GeminiResponse
	usage, err := StreamAnthropicToGemini(strings.NewReader(sse), "dc-ai/claude-opus-4-6", func(r *GeminiResponse) error {
		chunks = append(chunks, r)
		return nil
	})
	if err != nil {
		t.Fatalf("StreamAnthropicToGemini: %v", err)
	}
	if usage.InputTokens != 10 || usage.CacheReadTokens != 4 || usage.OutputTokens != 12 {
		t.Fatalf("unexpected usage: %+v", usage)
	}
	if len(chunks) != 4 {
		t.Fatalf("expected 4 chunks (thought, text, tool_call, finish), got %d", len(chunks))
	}
	toolPart := chunks[2].Candidates[0].Content.Parts[0]
	if toolPart.FunctionCall == nil || toolPart.FunctionCall.Name != "ping" || toolPart.ThoughtSignature != PlaceholderThoughtSignature {
		t.Fatalf("unexpected tool chunk: %+v", toolPart)
	}
}
