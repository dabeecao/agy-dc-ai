package protocol

import (
	"encoding/json"
	"strings"
	"testing"

	"agy-dc-ai/internal/config"
)

func TestGeminiToResponsesToolsReasoningAndPairs(t *testing.T) {
	gReq := &GeminiRequest{
		SystemInstruction: &GeminiContent{Parts: []GeminiPart{{Text: "be brief"}}},
		Tools: []GeminiTool{{FunctionDeclarations: []GeminiFunctionDeclaration{{
			Name: "ls", Parameters: map[string]any{"type": "OBJECT", "properties": map[string]any{"path": map[string]any{"type": "STRING"}}},
		}}}},
		Contents: []GeminiContent{
			{Role: "user", Parts: []GeminiPart{{Text: "list"}}},
			{Role: "model", Parts: []GeminiPart{{Text: "thinking", Thought: true}, {FunctionCall: &GeminiFunctionCall{ID: "c1", Name: "ls", Args: map[string]any{"path": "."}}}}},
			{Role: "user", Parts: []GeminiPart{{FunctionResponse: &GeminiFunctionResponse{ID: "c1", Name: "ls", Response: map[string]any{"output": "a.go"}}}}},
			{Role: "user", Parts: []GeminiPart{{FunctionResponse: &GeminiFunctionResponse{ID: "orphan", Name: "ls", Response: map[string]any{"output": "x"}}}}},
		},
	}
	m := config.ModelConfig{ID: "deepseek-v4.1-flash", Reasoning: true, SupportsTools: true, MaxTokens: 8000, DefaultMaxOut: 4000,
		Thinking: config.ThinkingConfig{Mode: "enabled", Efforts: []string{"low", "high", "max"}, DefaultLevel: "low", CanDisable: true}}
	out, err := GeminiToResponses(gReq, TranslateOptions{Model: m, Stream: true, EffortOverride: "max"})
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(out)
	s := string(raw)
	for _, want := range []string{`"instructions":"be brief"`, `"type":"function_call","call_id":"c1"`, `"type":"function_call_output","call_id":"c1","output":"a.go"`,
		`"reasoning":{"effort":"max","summary":"auto"}`, `"type":"string"`, `"max_output_tokens":4000`, `[Earlier tool result]`} {
		if !strings.Contains(s, want) {
			t.Fatalf("missing %s in %s", want, s)
		}
	}
	if strings.Contains(s, `"thinking"`) && !strings.Contains(s, `"thinking":{"type":"enabled"}`) {
		t.Fatalf("unexpected thinking block: %s", s)
	}

	out, _ = GeminiToResponses(gReq, TranslateOptions{Model: m, EffortOverride: "none"})
	if out.Reasoning == nil || out.Reasoning.Effort != "none" {
		t.Fatalf("expected reasoning none for disablable model, got %+v", out.Reasoning)
	}
	claude := config.ModelConfig{ID: "claude-opus-5-5", Reasoning: true, Thinking: config.ThinkingConfig{Mode: "enabled", Efforts: []string{"low", "medium", "high", "xhigh", "max"}, Format: config.ReasoningFormatClaudeAdaptive}}
	out, _ = GeminiToResponses(gReq, TranslateOptions{Model: claude, EffortOverride: "xhigh"})
	if out.Reasoning.Effort != "xhigh" || out.Thinking == nil || out.Thinking.Type != "adaptive" || out.OutputConfig.Effort != "xhigh" {
		t.Fatalf("claude responses reasoning: %+v %+v %+v", out.Reasoning, out.Thinking, out.OutputConfig)
	}
}

func TestStreamResponsesToGemini(t *testing.T) {
	sse := strings.Join([]string{
		`data: {"type":"response.created","response":{"id":"resp_1"}}`,
		`data: {"type":"response.reasoning_text.delta","delta":"hmm"}`,
		`data: {"type":"response.output_text.delta","delta":"Hello"}`,
		`data: {"type":"response.output_item.done","item":{"type":"function_call","call_id":"call_1","name":"ping","arguments":"{\"message\":\"ok\"}"}}`,
		`data: {"type":"response.completed","response":{"id":"resp_1","status":"completed","output":[{"type":"function_call","call_id":"call_1","name":"ping","arguments":"{}"}],"usage":{"input_tokens":20,"output_tokens":7,"input_tokens_details":{"cached_tokens":5},"output_tokens_details":{"reasoning_tokens":3}}}}`,
		`data: [DONE]`,
	}, "\n\n")
	var chunks []*GeminiResponse
	usage, err := StreamResponsesToGemini(strings.NewReader(sse), "dc-ai/x", func(g *GeminiResponse) error { chunks = append(chunks, g); return nil })
	if err != nil {
		t.Fatal(err)
	}
	var thought, text string
	calls := 0
	for _, c := range chunks {
		for _, p := range c.Candidates[0].Content.Parts {
			switch {
			case p.FunctionCall != nil:
				calls++
				if p.FunctionCall.Args["message"] != "ok" || p.ThoughtSignature != PlaceholderThoughtSignature {
					t.Fatalf("bad call part: %+v", p)
				}
			case p.Thought:
				thought += p.Text
			default:
				text += p.Text
			}
		}
	}
	if thought != "hmm" || text != "Hello" || calls != 1 {
		t.Fatalf("thought=%q text=%q calls=%d", thought, text, calls)
	}
	last := chunks[len(chunks)-1]
	if last.Candidates[0].FinishReason != "STOP" || usage.InputTokens != 15 || usage.CacheReadTokens != 5 || usage.OutputTokens != 4 || usage.ThoughtTokens != 3 {
		t.Fatalf("finish/usage: %+v %+v", last.Candidates[0], usage)
	}
	if um := last.UsageMetadata; um.CandidatesTokenCount != 4 || um.ThoughtsTokenCount != 3 || um.TotalTokenCount != 27 {
		t.Fatalf("reasoning tokens must not be double counted: %+v", um)
	}

	_, err = StreamResponsesToGemini(strings.NewReader(`data: {"type":"response.failed","response":{"error":{"message":"boom"}}}`), "x", func(*GeminiResponse) error { return nil })
	if err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("expected failure, got %v", err)
	}
}

func TestResponsesUnaryToGemini(t *testing.T) {
	var obj ResponsesObject
	_ = json.Unmarshal([]byte(`{"id":"r","status":"incomplete","incomplete_details":{"reason":"max_output_tokens"},"output":[
		{"type":"reasoning","summary":[{"type":"summary_text","text":"sum"}]},
		{"type":"message","content":[{"type":"output_text","text":"4"}]},
		{"type":"function_call","call_id":"c","name":"n","arguments":"null"}]}`), &obj)
	g, _, err := ResponsesUnaryToGemini(&obj, "m")
	if err != nil {
		t.Fatal(err)
	}
	p := g.Candidates[0].Content.Parts
	if len(p) != 3 || !p[0].Thought || p[0].Text != "sum" || p[1].Text != "4" || p[2].FunctionCall.Args == nil || g.Candidates[0].FinishReason != "MAX_TOKENS" {
		t.Fatalf("unexpected unary conversion: %+v", g.Candidates[0])
	}
}
