package protocol

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"agy-dc-ai/internal/config"
)

// ResponsesRequest models a DC AI `/v1/responses` request.
type ResponsesRequest struct {
	Model             string              `json:"model"`
	Instructions      string              `json:"instructions,omitempty"`
	Input             []any               `json:"input"`
	Tools             []ResponsesTool     `json:"tools,omitempty"`
	ToolChoice        any                 `json:"tool_choice,omitempty"`
	ParallelToolCalls *bool               `json:"parallel_tool_calls,omitempty"`
	Reasoning         *ResponsesReasoning `json:"reasoning,omitempty"`
	Store             *bool               `json:"store,omitempty"`
	Stream            bool                `json:"stream"`
	MaxOutputTokens   int                 `json:"max_output_tokens,omitempty"`
	Temperature       *float64            `json:"temperature,omitempty"`
	TopP              *float64            `json:"top_p,omitempty"`
	// Claude-family extras understood by the DC AI gateway (mirrors chat completions).
	Thinking     *DCAIThinking     `json:"thinking,omitempty"`
	OutputConfig *DCAIOutputConfig `json:"output_config,omitempty"`
}

type ResponsesReasoning struct {
	Effort  string `json:"effort,omitempty"`
	Summary string `json:"summary,omitempty"`
}

type ResponsesTool struct {
	Type        string         `json:"type"` // "function"
	Name        string         `json:"name"`
	Description string         `json:"description,omitempty"`
	Parameters  map[string]any `json:"parameters,omitempty"`
	Strict      *bool          `json:"strict,omitempty"`
}

type ResponsesInputMessage struct {
	Type    string `json:"type,omitempty"`
	Role    string `json:"role"`
	Content any    `json:"content"`
}

type ResponsesInputPart struct {
	Type     string `json:"type"` // input_text, input_image, output_text
	Text     string `json:"text,omitempty"`
	ImageURL string `json:"image_url,omitempty"`
	Detail   string `json:"detail,omitempty"`
}

type ResponsesFunctionCallItem struct {
	Type      string `json:"type"` // function_call
	CallID    string `json:"call_id"`
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

type ResponsesFunctionOutputItem struct {
	Type   string `json:"type"` // function_call_output
	CallID string `json:"call_id"`
	Output string `json:"output"`
}

type ResponsesObject struct {
	ID                string                   `json:"id"`
	Model             string                   `json:"model"`
	Status            string                   `json:"status"`
	IncompleteDetails *ResponsesIncompleteInfo `json:"incomplete_details,omitempty"`
	Error             *ResponsesErrorInfo      `json:"error,omitempty"`
	Output            []ResponsesOutputItem    `json:"output"`
	Usage             *ResponsesUsage          `json:"usage,omitempty"`
}

type ResponsesIncompleteInfo struct {
	Reason string `json:"reason"`
}

type ResponsesErrorInfo struct {
	Code    any    `json:"code,omitempty"`
	Message string `json:"message"`
}

type ResponsesOutputItem struct {
	Type      string                `json:"type"` // message, reasoning, function_call
	ID        string                `json:"id,omitempty"`
	Role      string                `json:"role,omitempty"`
	CallID    string                `json:"call_id,omitempty"`
	Name      string                `json:"name,omitempty"`
	Arguments string                `json:"arguments,omitempty"`
	Content   []ResponsesOutputPart `json:"content,omitempty"`
	Summary   []ResponsesOutputPart `json:"summary,omitempty"`
}

type ResponsesOutputPart struct {
	Type    string `json:"type"` // output_text, refusal, summary_text, reasoning_text
	Text    string `json:"text,omitempty"`
	Refusal string `json:"refusal,omitempty"`
}

type ResponsesUsage struct {
	InputTokens        int `json:"input_tokens"`
	OutputTokens       int `json:"output_tokens"`
	TotalTokens        int `json:"total_tokens"`
	InputTokensDetails *struct {
		CachedTokens int `json:"cached_tokens"`
	} `json:"input_tokens_details,omitempty"`
	OutputTokensDetails *struct {
		ReasoningTokens int `json:"reasoning_tokens"`
	} `json:"output_tokens_details,omitempty"`
}

type responsesStreamEvent struct {
	Type     string               `json:"type"`
	Delta    string               `json:"delta,omitempty"`
	Item     *ResponsesOutputItem `json:"item,omitempty"`
	Response *ResponsesObject     `json:"response,omitempty"`
	Error    *ResponsesErrorInfo  `json:"error,omitempty"`
	Message  string               `json:"message,omitempty"`
}

// GeminiToResponses translates a Gemini GenerateContentRequest into a DC AI
// `/v1/responses` request. Reasoning uses `reasoning.effort` (plus the
// Claude-family `thinking`/`output_config` extras, like chat completions).
func GeminiToResponses(req *GeminiRequest, opts TranslateOptions) (*ResponsesRequest, error) {
	if req == nil {
		return nil, fmt.Errorf("empty gemini request")
	}
	storeFalse := false
	out := &ResponsesRequest{Model: opts.Model.ID, Store: &storeFalse, Stream: opts.Stream}

	maxOut := opts.Model.DefaultMaxOut
	if maxOut <= 0 {
		maxOut = 16384
	}
	if req.GenerationConfig != nil && req.GenerationConfig.MaxOutputTokens > 0 {
		maxOut = req.GenerationConfig.MaxOutputTokens
	}
	if opts.Model.MaxTokens > 0 && maxOut > opts.Model.MaxTokens {
		maxOut = opts.Model.MaxTokens
	}
	out.MaxOutputTokens = maxOut

	if sys := req.EffectiveSystem(); sys != nil {
		var texts []string
		for _, p := range sys.Parts {
			if strings.TrimSpace(p.Text) != "" {
				texts = append(texts, p.Text)
			}
		}
		out.Instructions = strings.Join(texts, "\n\n")
	}

	toolChoiceNone := false
	var desiredToolChoice any
	if req.ToolConfig != nil && req.ToolConfig.FunctionCallingConfig != nil {
		switch strings.ToUpper(strings.TrimSpace(req.ToolConfig.FunctionCallingConfig.Mode)) {
		case "NONE":
			toolChoiceNone = true
		case "ANY":
			allowed := req.ToolConfig.FunctionCallingConfig.AllowedFunctionNames
			if len(allowed) == 1 {
				desiredToolChoice = map[string]any{"type": "function", "name": allowed[0]}
			} else {
				desiredToolChoice = "required"
			}
		case "AUTO":
			desiredToolChoice = "auto"
		}
	}
	if opts.Model.SupportsTools && !toolChoiceNone {
		strictFalse := false
		for _, t := range req.Tools {
			for _, fn := range t.FunctionDeclarations {
				if strings.TrimSpace(fn.Name) == "" {
					continue
				}
				schema := normalizeJSONSchema(fn.EffectiveParameters())
				if schema == nil {
					schema = map[string]any{"type": "object", "properties": map[string]any{}}
				}
				out.Tools = append(out.Tools, ResponsesTool{Type: "function", Name: fn.Name, Description: fn.Description, Parameters: schema, Strict: &strictFalse})
			}
		}
	}
	if len(out.Tools) > 0 {
		out.ToolChoice = desiredToolChoice
		parallelFalse := false
		out.ParallelToolCalls = &parallelFalse
	}

	var input []any
	pendingCalls := map[string][]string{}
	callSeq := 0
	for msgIdx, c := range req.Contents {
		role := normalizeRole(c.Role)
		var textParts []string
		var multiParts []ResponsesInputPart
		hasMedia := false
		var toolOutputs []ResponsesFunctionOutputItem
		flush := func() {
			if hasMedia && len(multiParts) > 0 {
				input = append(input, ResponsesInputMessage{Type: "message", Role: role, Content: multiParts})
			} else if len(textParts) > 0 {
				input = append(input, ResponsesInputMessage{Type: "message", Role: role, Content: strings.Join(textParts, "\n")})
			}
			textParts, multiParts, hasMedia = nil, nil, false
		}
		textType := "input_text"
		if role == "assistant" {
			textType = "output_text"
		}
		for partIdx, p := range c.Parts {
			switch {
			case p.Thought:
				continue
			case p.FunctionCall != nil:
				flush()
				callSeq++
				cid := strings.TrimSpace(p.FunctionCall.ID)
				if cid == "" {
					cid = deterministicToolID(msgIdx, partIdx, callSeq, p.FunctionCall.Name)
				}
				pendingCalls[p.FunctionCall.Name] = append(pendingCalls[p.FunctionCall.Name], cid)
				argBytes, _ := json.Marshal(p.FunctionCall.Args)
				if len(argBytes) == 0 || string(argBytes) == "null" {
					argBytes = []byte("{}")
				}
				input = append(input, ResponsesFunctionCallItem{Type: "function_call", CallID: cid, Name: p.FunctionCall.Name, Arguments: string(argBytes)})
			case p.FunctionResponse != nil:
				cid := strings.TrimSpace(p.FunctionResponse.ID)
				if cid == "" {
					if q := pendingCalls[p.FunctionResponse.Name]; len(q) > 0 {
						cid = q[0]
						pendingCalls[p.FunctionResponse.Name] = q[1:]
					} else {
						callSeq++
						cid = deterministicToolID(msgIdx, partIdx, callSeq, p.FunctionResponse.Name)
					}
				}
				toolOutputs = append(toolOutputs, ResponsesFunctionOutputItem{Type: "function_call_output", CallID: cid, Output: serializeToolResponse(p.FunctionResponse.Response)})
			case p.InlineData != nil && isMimePrefix(p.InlineData.MimeType, "image/"):
				hasMedia = true
				multiParts = append(multiParts, ResponsesInputPart{Type: "input_image", ImageURL: fmt.Sprintf("data:%s;base64,%s", p.InlineData.MimeType, p.InlineData.Data), Detail: "auto"})
			case p.InlineData != nil:
				note := fmt.Sprintf("[Attached inline media (%s, %d base64 bytes) — not supported by this transport]", p.InlineData.MimeType, len(p.InlineData.Data))
				textParts = append(textParts, note)
				multiParts = append(multiParts, ResponsesInputPart{Type: textType, Text: note})
			case p.FileData != nil && strings.TrimSpace(p.FileData.FileURI) != "":
				if isMimePrefix(p.FileData.MimeType, "image/") {
					hasMedia = true
					multiParts = append(multiParts, ResponsesInputPart{Type: "input_image", ImageURL: p.FileData.FileURI, Detail: "auto"})
				} else {
					note := fmt.Sprintf("[Attached file (%s): %s]", p.FileData.MimeType, p.FileData.FileURI)
					textParts = append(textParts, note)
					multiParts = append(multiParts, ResponsesInputPart{Type: textType, Text: note})
				}
			case p.Text != "":
				textParts = append(textParts, p.Text)
				multiParts = append(multiParts, ResponsesInputPart{Type: textType, Text: p.Text})
			}
		}
		flush()
		for _, to := range toolOutputs {
			input = append(input, to)
		}
	}
	input = sanitizeResponsesInput(input)
	if len(input) == 0 {
		input = append(input, ResponsesInputMessage{Type: "message", Role: "user", Content: "Hello"})
	}
	out.Input = input

	if req.GenerationConfig != nil {
		out.Temperature = req.GenerationConfig.Temperature
		out.TopP = req.GenerationConfig.TopP
	}

	if opts.Model.Reasoning && !strings.EqualFold(opts.Model.Thinking.Mode, "off") {
		applyResponsesReasoning(out, ResolveEffort(req, opts), opts.Model)
	}
	return out, nil
}

// applyResponsesReasoning maps the resolved effort onto `reasoning.effort`,
// adding the Claude-family `thinking`/`output_config` the gateway expects.
func applyResponsesReasoning(out *ResponsesRequest, effort string, m config.ModelConfig) {
	shadow := &OpenAIRequest{MaxTokens: out.MaxOutputTokens}
	applyDCAIReasoning(shadow, effort, m)
	out.Thinking = shadow.Thinking
	out.OutputConfig = shadow.OutputConfig
	if shadow.MaxTokens > out.MaxOutputTokens {
		out.MaxOutputTokens = shadow.MaxTokens
	}
	if effort == "none" {
		if m.Thinking.CanDisable {
			out.Reasoning = &ResponsesReasoning{Effort: "none"}
		}
		return
	}
	if effort != "" {
		out.Reasoning = &ResponsesReasoning{Effort: effort, Summary: "auto"}
	}
}

// sanitizeResponsesInput drops function_call_output items without a matching
// preceding function_call and converts dangling calls to prose, mirroring
// sanitizeOpenAIMessages for the Responses item list.
func sanitizeResponsesInput(items []any) []any {
	calls := map[string]bool{}
	outputs := map[string]bool{}
	for _, it := range items {
		switch v := it.(type) {
		case ResponsesFunctionCallItem:
			calls[v.CallID] = true
		case ResponsesFunctionOutputItem:
			if calls[v.CallID] {
				outputs[v.CallID] = true
			}
		}
	}
	out := make([]any, 0, len(items))
	for _, it := range items {
		switch v := it.(type) {
		case ResponsesFunctionCallItem:
			if !outputs[v.CallID] {
				out = append(out, ResponsesInputMessage{Type: "message", Role: "assistant", Content: fmt.Sprintf("[Earlier tool call %s(%s)]", v.Name, truncate(v.Arguments, 2000))})
				continue
			}
		case ResponsesFunctionOutputItem:
			if !outputs[v.CallID] {
				out = append(out, ResponsesInputMessage{Type: "message", Role: "user", Content: "[Earlier tool result]\n" + truncate(v.Output, 8000)})
				continue
			}
		}
		out = append(out, it)
	}
	return out
}

func responsesUsage(resp *ResponsesObject) UsageSnapshot {
	var u UsageSnapshot
	if resp == nil {
		return u
	}
	u.ResponseID = resp.ID
	if resp.Usage != nil {
		u.InputTokens = resp.Usage.InputTokens
		u.OutputTokens = resp.Usage.OutputTokens
		if resp.Usage.InputTokensDetails != nil {
			u.CacheReadTokens = resp.Usage.InputTokensDetails.CachedTokens
		}
		if resp.Usage.OutputTokensDetails != nil {
			u.ThoughtTokens = resp.Usage.OutputTokensDetails.ReasoningTokens
		}
		// Responses output_tokens includes reasoning; Gemini candidates must not.
		if u.ThoughtTokens > 0 && u.OutputTokens >= u.ThoughtTokens {
			u.OutputTokens -= u.ThoughtTokens
		}
		if u.CacheReadTokens > 0 && u.InputTokens >= u.CacheReadTokens {
			u.InputTokens -= u.CacheReadTokens
		}
	}
	return u
}

func responsesFinish(resp *ResponsesObject) string {
	if resp != nil && resp.Status == "incomplete" && resp.IncompleteDetails != nil && resp.IncompleteDetails.Reason == "max_output_tokens" {
		return "MAX_TOKENS"
	}
	return "STOP"
}

func reasoningText(it ResponsesOutputItem) string {
	var b strings.Builder
	for _, p := range it.Content {
		b.WriteString(p.Text)
	}
	if b.Len() == 0 {
		for _, p := range it.Summary {
			b.WriteString(p.Text)
		}
	}
	return b.String()
}

func functionCallPart(it ResponsesOutputItem) GeminiPart {
	id := it.CallID
	if id == "" {
		id = it.ID
	}
	return GeminiPart{
		ThoughtSignature: PlaceholderThoughtSignature,
		FunctionCall:     &GeminiFunctionCall{ID: id, Name: it.Name, Args: decodeToolArgs(it.Arguments)},
	}
}

// ResponsesUnaryToGemini converts a completed `/v1/responses` object.
func ResponsesUnaryToGemini(resp *ResponsesObject, modelLabel string) (*GeminiResponse, UsageSnapshot, error) {
	if resp == nil {
		return nil, UsageSnapshot{}, fmt.Errorf("empty responses object")
	}
	if resp.Status == "failed" || resp.Error != nil && resp.Error.Message != "" {
		msg := "upstream responses request failed"
		if resp.Error != nil && resp.Error.Message != "" {
			msg = resp.Error.Message
		}
		return nil, UsageSnapshot{}, fmt.Errorf("%s", msg)
	}
	var parts []GeminiPart
	for _, it := range resp.Output {
		switch it.Type {
		case "reasoning":
			if t := reasoningText(it); t != "" {
				parts = append(parts, GeminiPart{Text: t, Thought: true})
			}
		case "message":
			for _, c := range it.Content {
				switch {
				case c.Text != "":
					parts = append(parts, GeminiPart{Text: c.Text})
				case c.Refusal != "":
					parts = append(parts, GeminiPart{Text: c.Refusal})
				}
			}
		case "function_call":
			parts = append(parts, functionCallPart(it))
		}
	}
	usage := responsesUsage(resp)
	return &GeminiResponse{
		ResponseID:   resp.ID,
		ModelVersion: modelLabel,
		Candidates: []GeminiCandidate{{
			Index:        0,
			FinishReason: responsesFinish(resp),
			Content:      &GeminiContent{Role: "model", Parts: parts},
		}},
		UsageMetadata: toGeminiUsage(usage),
	}, usage, nil
}

// StreamResponsesToGemini converts a `/v1/responses` SSE stream: text and
// reasoning deltas stream through; function calls are emitted from
// `response.output_item.done` (or the completed payload as a fallback).
func StreamResponsesToGemini(src io.Reader, modelLabel string, emitChunk func(*GeminiResponse) error) (UsageSnapshot, error) {
	var usage UsageSnapshot
	finish := "STOP"
	sawValid := false
	sawText, sawReasoning := false, false
	emittedCalls := map[string]bool{}

	emit := func(parts ...GeminiPart) error {
		return emitChunk(&GeminiResponse{
			ResponseID:   usage.ResponseID,
			ModelVersion: modelLabel,
			Candidates:   []GeminiCandidate{{Index: 0, Content: &GeminiContent{Role: "model", Parts: parts}}},
		})
	}
	emitCall := func(it ResponsesOutputItem) error {
		key := it.CallID + "|" + it.ID + "|" + it.Name
		if emittedCalls[key] || it.Name == "" {
			return nil
		}
		emittedCalls[key] = true
		return emit(functionCallPart(it))
	}

	scanner := bufio.NewScanner(src)
	scanner.Buffer(make([]byte, 64*1024), 8*1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if payload == "" {
			continue
		}
		if payload == "[DONE]" {
			break
		}
		var ev responsesStreamEvent
		if err := json.Unmarshal([]byte(payload), &ev); err != nil {
			continue
		}
		sawValid = true
		switch ev.Type {
		case "response.created", "response.in_progress":
			if ev.Response != nil && ev.Response.ID != "" {
				usage.ResponseID = ev.Response.ID
			}
		case "response.output_text.delta", "response.refusal.delta":
			if ev.Delta != "" {
				sawText = true
				if err := emit(GeminiPart{Text: ev.Delta}); err != nil {
					return usage, err
				}
			}
		case "response.reasoning_text.delta", "response.reasoning_summary_text.delta", "response.reasoning.delta":
			if ev.Delta != "" {
				sawReasoning = true
				if err := emit(GeminiPart{Text: ev.Delta, Thought: true}); err != nil {
					return usage, err
				}
			}
		case "response.output_item.done":
			if ev.Item != nil && ev.Item.Type == "function_call" {
				if err := emitCall(*ev.Item); err != nil {
					return usage, err
				}
			}
		case "response.completed", "response.incomplete":
			if ev.Response == nil {
				continue
			}
			id := usage.ResponseID
			usage = responsesUsage(ev.Response)
			if usage.ResponseID == "" {
				usage.ResponseID = id
			}
			finish = responsesFinish(ev.Response)
			// Fill in anything the gateway only reported in the final payload.
			for _, it := range ev.Response.Output {
				switch it.Type {
				case "function_call":
					if err := emitCall(it); err != nil {
						return usage, err
					}
				case "reasoning":
					if !sawReasoning {
						if t := reasoningText(it); t != "" {
							if err := emit(GeminiPart{Text: t, Thought: true}); err != nil {
								return usage, err
							}
						}
					}
				case "message":
					if !sawText {
						for _, c := range it.Content {
							if t := c.Text + c.Refusal; t != "" {
								if err := emit(GeminiPart{Text: t}); err != nil {
									return usage, err
								}
							}
						}
					}
				}
			}
		case "response.failed", "error":
			msg := "upstream responses stream error"
			switch {
			case ev.Response != nil && ev.Response.Error != nil && ev.Response.Error.Message != "":
				msg = ev.Response.Error.Message
			case ev.Error != nil && ev.Error.Message != "":
				msg = ev.Error.Message
			case ev.Message != "":
				msg = ev.Message
			}
			return usage, fmt.Errorf("upstream responses stream error: %s", msg)
		}
	}
	if err := scanner.Err(); err != nil {
		return usage, err
	}
	if !sawValid {
		return usage, fmt.Errorf("upstream responses stream ended without any valid events")
	}
	err := emitChunk(&GeminiResponse{
		ResponseID:   usage.ResponseID,
		ModelVersion: modelLabel,
		Candidates: []GeminiCandidate{{
			Index:        0,
			FinishReason: finish,
			Content:      &GeminiContent{Role: "model", Parts: []GeminiPart{}},
		}},
		UsageMetadata: toGeminiUsage(usage),
	})
	return usage, err
}
