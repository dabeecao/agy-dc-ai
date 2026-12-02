package protocol

import (
	"strings"
	"testing"

	"agy-dc-ai/internal/config"
)

func TestGeminiToOpenAIRequestAndStream(t *testing.T) {
	model := config.ModelConfig{
		ID:            "gpt-5-mini",
		SupportsTools: true,
		Reasoning:     true,
		MaxTokens:     65536,
		DefaultMaxOut: 16384,
		Thinking:      config.ThinkingConfig{Mode: "anthropic-adaptive", DefaultLevel: "high"},
	}

	req := &GeminiRequest{
		SystemInstruction: &GeminiContent{Parts: []GeminiPart{{Text: "Be concise."}}},
		Tools: []GeminiTool{{
			FunctionDeclarations: []GeminiFunctionDeclaration{{
				Name:       "read_file",
				Parameters: map[string]any{"type": "OBJECT", "properties": map[string]any{"path": map[string]any{"type": "STRING"}}},
			}},
		}},
		Contents: []GeminiContent{
			{Role: "user", Parts: []GeminiPart{{Text: "Check main.go"}}},
		},
	}

	oReq, err := GeminiToOpenAI(req, TranslateOptions{Model: model, Stream: true})
	if err != nil {
		t.Fatalf("GeminiToOpenAI: %v", err)
	}
	if oReq.Model != "gpt-5-mini" || len(oReq.Messages) != 2 || len(oReq.Tools) != 1 || oReq.ReasoningEffort != "high" {
		t.Fatalf("unexpected openai request: %+v", oReq)
	}

	sse := strings.Join([]string{
		`data: {"id":"chatcmpl_1","choices":[{"index":0,"delta":{"reasoning_content":"Thinking..."}}]}`,
		`data: {"id":"chatcmpl_1","choices":[{"index":0,"delta":{"content":"Done"}}]}`,
		`data: {"id":"chatcmpl_1","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"read_file","arguments":"{\"path\":"}}]}}]}`,
		`data: {"id":"chatcmpl_1","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"\"main.go\"}"}}]}}]}`,
		`data: {"id":"chatcmpl_1","choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":100,"completion_tokens":25,"prompt_tokens_details":{"cached_tokens":60}}}`,
		`data: [DONE]`,
	}, "\n")

	var chunks []*GeminiResponse
	usage, err := StreamOpenAIToGemini(strings.NewReader(sse), "oai/gpt-5-mini", func(c *GeminiResponse) error {
		chunks = append(chunks, c)
		return nil
	})
	if err != nil {
		t.Fatalf("StreamOpenAIToGemini: %v", err)
	}
	if len(chunks) != 4 {
		t.Fatalf("expected 4 chunks (thought, text, tool_call, stop), got %d", len(chunks))
	}
	fc := chunks[2].Candidates[0].Content.Parts[0].FunctionCall
	if fc == nil || fc.Name != "read_file" || fc.Args["path"] != "main.go" {
		t.Fatalf("unexpected assembled tool call: %+v", fc)
	}
	if usage.CacheReadTokens != 60 || usage.InputTokens != 40 || usage.OutputTokens != 25 {
		t.Fatalf("unexpected usage split: %+v", usage)
	}
}

func TestOpenAISanitizeToolPairsAndNonContiguousIndices(t *testing.T) {
	model := config.ModelConfig{ID: "gpt-5-mini", SupportsTools: true, MaxTokens: 32768}
	req := &GeminiRequest{
		Contents: []GeminiContent{
			{Role: "user", Parts: []GeminiPart{
				{FunctionResponse: &GeminiFunctionResponse{ID: "orphan_call", Name: "read_file", Response: map[string]any{"output": "ok"}}},
				{InlineData: &GeminiInlineData{MimeType: "video/mp4", Data: "AAAA"}},
			}},
		},
	}
	oReq, err := GeminiToOpenAI(req, TranslateOptions{Model: model})
	if err != nil {
		t.Fatalf("GeminiToOpenAI: %v", err)
	}
	for _, m := range oReq.Messages {
		if m.Role == "tool" {
			t.Fatalf("expected orphan tool response to be neutralized to user prose, got %+v", m)
		}
	}
	if len(oReq.Messages) == 0 {
		t.Fatalf("expected video notice + orphan prose messages, got 0")
	}

	// Non-contiguous tool index (e.g. index 5) must still emit tool call
	sse := strings.Join([]string{
		`data: {"id":"c2","choices":[{"index":0,"delta":{"tool_calls":[{"index":5,"id":"call_5","type":"function","function":{"name":"ping","arguments":"{}"}}]}}]}`,
		`data: {"id":"c2","choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`,
		`data: [DONE]`,
	}, "\n")
	var gotTool *GeminiFunctionCall
	_, err = StreamOpenAIToGemini(strings.NewReader(sse), "oai/gpt-5-mini", func(c *GeminiResponse) error {
		for _, cand := range c.Candidates {
			if cand.Content != nil {
				for _, p := range cand.Content.Parts {
					if p.FunctionCall != nil {
						gotTool = p.FunctionCall
					}
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("stream error: %v", err)
	}
	if gotTool == nil || gotTool.Name != "ping" || gotTool.ID != "call_5" {
		t.Fatalf("expected non-contiguous index 5 tool call to be emitted, got %+v", gotTool)
	}
}
func TestOpenAIStreamUpstreamErrorEvent(t *testing.T) {
	cases := []struct {
		name    string
		sse     string
		wantMsg string
	}{
		{
			name: "error event mid-stream",
			sse: strings.Join([]string{
				`data: {"id":"c1","choices":[{"index":0,"delta":{"content":"partial answer"}}]}`,
				`data: {"error":{"message":"Rate limit reached","type":"rate_limit_error","code":"rate_limit_exceeded"}}`,
				`data: [DONE]`,
			}, "\n"),
			wantMsg: "Rate limit reached",
		},
		{
			name: "error event at stream start",
			sse: strings.Join([]string{
				`data: {"error":{"message":"content filtered","type":"content_filter","code":400}}`,
				`data: [DONE]`,
			}, "\n"),
			wantMsg: "content filtered",
		},
		{
			name:    "error event without DONE sentinel",
			sse:     `data: {"error":{"message":"upstream crashed"}}`,
			wantMsg: "upstream crashed",
		},
		{
			name:    "error event with empty message still fails",
			sse:     `data: {"error":{"type":"server_error"}}`,
			wantMsg: "server_error",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var stopChunks int
			_, err := StreamOpenAIToGemini(strings.NewReader(tc.sse), "oai/gpt-5-mini", func(c *GeminiResponse) error {
				for _, cand := range c.Candidates {
					if cand.FinishReason != "" {
						stopChunks++
					}
				}
				return nil
			})
			if err == nil {
				t.Fatalf("expected error for upstream error event, got nil")
			}
			if !strings.Contains(err.Error(), tc.wantMsg) {
				t.Fatalf("expected error to carry upstream message %q, got %v", tc.wantMsg, err)
			}
			if stopChunks != 0 {
				t.Fatalf("expected no STOP chunk after upstream error, got %d", stopChunks)
			}
		})
	}
}

func TestOpenAIStreamGarbageOnlyFails(t *testing.T) {
	cases := []struct {
		name string
		sse  string
	}{
		{
			name: "only malformed JSON lines",
			sse: strings.Join([]string{
				`data: {"choices":[{"delta":`,
				`data: not json at all`,
				`data: [DONE]`,
			}, "\n"),
		},
		{
			name: "empty stream",
			sse:  "",
		},
		{
			name: "only comments and keepalives",
			sse:  ": keepalive\n\n: ping\n\ndata: [DONE]\n",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var chunks int
			_, err := StreamOpenAIToGemini(strings.NewReader(tc.sse), "oai/gpt-5-mini", func(c *GeminiResponse) error {
				chunks++
				return nil
			})
			if err == nil {
				t.Fatalf("expected error for stream without any valid chunk, got nil (chunks=%d)", chunks)
			}
			if chunks != 0 {
				t.Fatalf("expected no chunks emitted for garbage-only stream, got %d", chunks)
			}
		})
	}
}

func TestOpenAIStreamSkipsMalformedLineButKeepsValidChunks(t *testing.T) {
	sse := strings.Join([]string{
		`: provider keepalive comment`,
		``,
		`data: {"id":"c9","choices":[{"index":0,"delta":{"content":"Hello"}}]}`,
		`data: {"broken json`,
		`data: {"id":"c9","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`,
		`data: [DONE]`,
	}, "\n")
	var text string
	var finish string
	_, err := StreamOpenAIToGemini(strings.NewReader(sse), "oai/gpt-5-mini", func(c *GeminiResponse) error {
		for _, cand := range c.Candidates {
			if cand.FinishReason != "" {
				finish = cand.FinishReason
			}
			if cand.Content != nil {
				for _, p := range cand.Content.Parts {
					text += p.Text
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("expected malformed line to be skipped when valid chunks exist, got %v", err)
	}
	if text != "Hello" || finish != "STOP" {
		t.Fatalf("unexpected stream result: text=%q finish=%q", text, finish)
	}
}

func TestValidateOpenAIUnaryError(t *testing.T) {
	if err := ValidateOpenAIUnary(&OpenAIResponse{
		Error: &OpenAIError{Message: "model overloaded", Type: "server_error", Code: 503},
	}); err == nil || !strings.Contains(err.Error(), "model overloaded") {
		t.Fatalf("expected unary error body to be reported, got %v", err)
	}
	if err := ValidateOpenAIUnary(&OpenAIResponse{ID: "c1", Choices: []OpenAIChoice{{FinishReason: "stop"}}}); err != nil {
		t.Fatalf("expected normal unary response to pass validation, got %v", err)
	}
	if err := ValidateOpenAIUnary(nil); err != nil {
		t.Fatalf("expected nil response to pass validation, got %v", err)
	}
}

func TestDCAIReasoningWireFormats(t *testing.T) {
	gReq := &GeminiRequest{Contents: []GeminiContent{{Role: "user", Parts: []GeminiPart{{Text: "hi"}}}}}
	model := func(id, format string, efforts []string, canDisable bool) config.ModelConfig {
		return config.ModelConfig{ID: id, Reasoning: true, MaxTokens: 32000, DefaultMaxOut: 16000,
			Thinking: config.ThinkingConfig{Mode: "enabled", Efforts: efforts, DefaultLevel: "high", Format: format, CanDisable: canDisable}}
	}
	all := []string{"low", "medium", "high", "xhigh", "max"}

	out, _ := GeminiToOpenAI(gReq, TranslateOptions{Model: model("deepseek-v4-pro", config.ReasoningFormatThinking, []string{"low", "high", "max"}, true), EffortOverride: "medium"})
	if out.Thinking == nil || out.Thinking.Type != "enabled" || out.ReasoningEffort != "high" {
		t.Fatalf("thinking format: medium should clamp to high, got %+v %q", out.Thinking, out.ReasoningEffort)
	}
	out, _ = GeminiToOpenAI(gReq, TranslateOptions{Model: model("deepseek-v4-pro", config.ReasoningFormatThinking, []string{"low", "high", "max"}, true), EffortOverride: "none"})
	if out.Thinking == nil || out.Thinking.Type != "disabled" || out.ReasoningEffort != "" {
		t.Fatalf("thinking format disabled: %+v %q", out.Thinking, out.ReasoningEffort)
	}
	out, _ = GeminiToOpenAI(gReq, TranslateOptions{Model: model("claude-opus-4-7", config.ReasoningFormatClaudeAdaptive, all, false), EffortOverride: "xhigh"})
	if out.Thinking == nil || out.Thinking.Type != "adaptive" || out.OutputConfig == nil || out.OutputConfig.Effort != "xhigh" || out.ReasoningEffort != "" {
		t.Fatalf("claude adaptive: %+v %+v", out.Thinking, out.OutputConfig)
	}
	out, _ = GeminiToOpenAI(gReq, TranslateOptions{Model: model("claude-opus-4-7", config.ReasoningFormatClaudeAdaptive, all, false), EffortOverride: "none"})
	if out.Thinking == nil || out.Thinking.Type != "adaptive" || out.OutputConfig == nil || out.OutputConfig.Effort != "low" {
		t.Fatalf("always-on claude must fall back to lowest effort instead of thinking=disabled: %+v %+v", out.Thinking, out.OutputConfig)
	}
	out, _ = GeminiToOpenAI(gReq, TranslateOptions{Model: model("claude-sonnet-4-5", config.ReasoningFormatClaudeManual, []string{"low", "medium", "high", "max"}, true)})
	if out.Thinking == nil || out.Thinking.Type != "enabled" || out.Thinking.BudgetTokens != 8192 || out.Thinking.BudgetTokens >= out.MaxTokens {
		t.Fatalf("claude manual: %+v max=%d", out.Thinking, out.MaxTokens)
	}
	out, _ = GeminiToOpenAI(gReq, TranslateOptions{Model: model("mistral-small-latest", config.ReasoningFormatEffort, []string{"high"}, true)})
	if out.Thinking != nil || out.ReasoningEffort != "high" {
		t.Fatalf("reasoning_effort format: %+v %q", out.Thinking, out.ReasoningEffort)
	}
}

func TestReasoningContentReplayedOnToolCalls(t *testing.T) {
	gReq := &GeminiRequest{Contents: []GeminiContent{
		{Role: "user", Parts: []GeminiPart{{Text: "list files"}}},
		{Role: "model", Parts: []GeminiPart{{Text: "I should call ls", Thought: true}, {FunctionCall: &GeminiFunctionCall{ID: "c1", Name: "ls", Args: map[string]any{}}}}},
		{Role: "user", Parts: []GeminiPart{{FunctionResponse: &GeminiFunctionResponse{ID: "c1", Name: "ls", Response: map[string]any{"output": "a.go"}}}}},
	}}
	m := config.ModelConfig{ID: "deepseek-v4-pro", Reasoning: true, SupportsTools: true, Thinking: config.ThinkingConfig{Mode: "enabled", Efforts: []string{"high"}}}
	out, _ := GeminiToOpenAI(gReq, TranslateOptions{Model: m})
	if len(out.Messages) != 3 || out.Messages[1].ReasoningContent != "I should call ls" || len(out.Messages[1].ToolCalls) != 1 {
		t.Fatalf("expected reasoning_content replay on assistant tool call: %+v", out.Messages)
	}
}

func TestThinkingBudgetZeroDisablesWhenSupported(t *testing.T) {
	zero := 0
	gReq := &GeminiRequest{
		Contents:         []GeminiContent{{Role: "user", Parts: []GeminiPart{{Text: "hi"}}}},
		GenerationConfig: &GeminiGenConfig{ThinkingConfig: &GeminiThinkingConfig{ThinkingBudget: &zero}},
	}
	m := config.ModelConfig{ID: "deepseek-v4-flash", Reasoning: true, Thinking: config.ThinkingConfig{Mode: "enabled", Efforts: []string{"low", "high", "max"}, DefaultLevel: "high", CanDisable: true}}
	out, _ := GeminiToOpenAI(gReq, TranslateOptions{Model: m})
	if out.Thinking == nil || out.Thinking.Type != "disabled" || out.ReasoningEffort != "" {
		t.Fatalf("thinkingBudget=0 should disable thinking, got %+v %q", out.Thinking, out.ReasoningEffort)
	}
	m.Thinking.CanDisable = false
	out, _ = GeminiToOpenAI(gReq, TranslateOptions{Model: m})
	if out.Thinking == nil || out.Thinking.Type != "enabled" || out.ReasoningEffort != "low" {
		t.Fatalf("non-disablable model should fall back to lowest effort, got %+v %q", out.Thinking, out.ReasoningEffort)
	}
}
