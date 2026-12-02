package protocol

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"agy-dc-ai/internal/config"
	"agy-dc-ai/internal/dcai"
)

// AnthropicRequest models an Anthropic `/v1/messages` request.
type AnthropicRequest struct {
	Model         string             `json:"model"`
	System        string             `json:"system,omitempty"`
	Messages      []AnthropicMessage `json:"messages"`
	Tools         []AnthropicTool    `json:"tools,omitempty"`
	ToolChoice    any                `json:"tool_choice,omitempty"`
	MaxTokens     int                `json:"max_tokens"`
	Temperature   *float64           `json:"temperature,omitempty"`
	TopP          *float64           `json:"top_p,omitempty"`
	StopSequences []string           `json:"stop_sequences,omitempty"`
	Stream        bool               `json:"stream,omitempty"`
	Thinking      *DCAIThinking      `json:"thinking,omitempty"`
	OutputConfig  *DCAIOutputConfig  `json:"output_config,omitempty"`
}

type AnthropicMessage struct {
	Role    string           `json:"role"` // user, assistant
	Content []AnthropicBlock `json:"content"`
}

type AnthropicBlock struct {
	Type      string                 `json:"type"` // text, image, thinking, tool_use, tool_result
	Text      string                 `json:"text,omitempty"`
	Thinking  string                 `json:"thinking,omitempty"`
	Source    *AnthropicImageSource  `json:"source,omitempty"`
	ID        string                 `json:"id,omitempty"`
	Name      string                 `json:"name,omitempty"`
	Input     map[string]any         `json:"input,omitempty"`
	ToolUseID string                 `json:"tool_use_id,omitempty"`
	Content   string                 `json:"content,omitempty"`
	IsError   bool                   `json:"is_error,omitempty"`
}

type AnthropicImageSource struct {
	Type      string `json:"type"` // "base64" or "url"
	MediaType string `json:"media_type,omitempty"`
	Data      string `json:"data,omitempty"`
	URL       string `json:"url,omitempty"`
}

type AnthropicTool struct {
	Name        string         `json:"name"`
	Description string         `json:"description,omitempty"`
	InputSchema map[string]any `json:"input_schema"`
}

type AnthropicResponse struct {
	ID         string           `json:"id"`
	Type       string           `json:"type"`
	Role       string           `json:"role"`
	Model      string           `json:"model"`
	Content    []AnthropicBlock `json:"content"`
	StopReason string           `json:"stop_reason"`
	Usage      *AnthropicUsage  `json:"usage,omitempty"`
	Error      *AnthropicError  `json:"error,omitempty"`
}

type AnthropicError struct {
	Type    string `json:"type"`
	Message string `json:"message"`
}

func (e *AnthropicError) Error() string {
	msg := strings.TrimSpace(e.Message)
	if msg == "" {
		msg = "unknown anthropic error"
	}
	if e.Type != "" {
		return fmt.Sprintf("%s: %s", e.Type, msg)
	}
	return msg
}

type AnthropicUsage struct {
	InputTokens              int `json:"input_tokens"`
	OutputTokens             int `json:"output_tokens"`
	CacheCreationInputTokens int `json:"cache_creation_input_tokens,omitempty"`
	CacheReadInputTokens     int `json:"cache_read_input_tokens,omitempty"`
}

type anthropicStreamEvent struct {
	Type         string             `json:"type"`
	Index        int                `json:"index"`
	Message      *AnthropicResponse `json:"message,omitempty"`
	ContentBlock *AnthropicBlock    `json:"content_block,omitempty"`
	Delta        *anthropicDelta    `json:"delta,omitempty"`
	Usage        *AnthropicUsage    `json:"usage,omitempty"`
	Error        *AnthropicError    `json:"error,omitempty"`
}

type anthropicDelta struct {
	Type        string `json:"type"` // text_delta, thinking_delta, input_json_delta
	Text        string `json:"text,omitempty"`
	Thinking    string `json:"thinking,omitempty"`
	PartialJSON string `json:"partial_json,omitempty"`
	StopReason  string `json:"stop_reason,omitempty"`
}

// GeminiToAnthropic translates a Gemini GenerateContentRequest into an
// Anthropic `/v1/messages` request.
func GeminiToAnthropic(req *GeminiRequest, opts TranslateOptions) (*AnthropicRequest, error) {
	if req == nil {
		return nil, fmt.Errorf("empty gemini request")
	}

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

	out := &AnthropicRequest{
		Model:     opts.Model.ID,
		MaxTokens: maxOut,
		Stream:    opts.Stream,
	}

	if sys := req.EffectiveSystem(); sys != nil {
		var texts []string
		for _, p := range sys.Parts {
			if strings.TrimSpace(p.Text) != "" {
				texts = append(texts, p.Text)
			}
		}
		out.System = strings.Join(texts, "\n\n")
	}

	toolChoiceNone := false
	var desiredToolChoice any
	if req.ToolConfig != nil && req.ToolConfig.FunctionCallingConfig != nil {
		switch strings.ToUpper(strings.TrimSpace(req.ToolConfig.FunctionCallingConfig.Mode)) {
		case "NONE":
			toolChoiceNone = true
			desiredToolChoice = map[string]any{"type": "none"}
		case "ANY":
			allowed := req.ToolConfig.FunctionCallingConfig.AllowedFunctionNames
			if len(allowed) == 1 {
				desiredToolChoice = map[string]any{"type": "tool", "name": allowed[0]}
			} else {
				desiredToolChoice = map[string]any{"type": "any"}
			}
		case "AUTO":
			desiredToolChoice = map[string]any{"type": "auto"}
		}
	}

	if opts.Model.SupportsTools && !toolChoiceNone {
		for _, t := range req.Tools {
			for _, fn := range t.FunctionDeclarations {
				if strings.TrimSpace(fn.Name) == "" {
					continue
				}
				schema := normalizeJSONSchema(fn.EffectiveParameters())
				if schema == nil {
					schema = map[string]any{"type": "object", "properties": map[string]any{}}
				}
				out.Tools = append(out.Tools, AnthropicTool{
					Name:        fn.Name,
					Description: fn.Description,
					InputSchema: schema,
				})
			}
		}
	}
	if len(out.Tools) > 0 && desiredToolChoice != nil {
		out.ToolChoice = desiredToolChoice
	}

	pendingCalls := map[string][]string{}
	callSeq := 0
	var messages []AnthropicMessage

	for msgIdx, c := range req.Contents {
		role := normalizeRole(c.Role)
		var content []AnthropicBlock
		var toolResults []AnthropicBlock

		for partIdx, p := range c.Parts {
			switch {
			case p.Thought:
				// Omit unsigned/synthetic thoughts so Anthropic never rejects
				// a modified or missing thinking signature.
				continue
			case p.FunctionCall != nil:
				callSeq++
				cid := strings.TrimSpace(p.FunctionCall.ID)
				if cid == "" {
					cid = deterministicToolID(msgIdx, partIdx, callSeq, p.FunctionCall.Name)
				}
				pendingCalls[p.FunctionCall.Name] = append(pendingCalls[p.FunctionCall.Name], cid)
				args := p.FunctionCall.Args
				if args == nil {
					args = map[string]any{}
				}
				content = append(content, AnthropicBlock{
					Type:  "tool_use",
					ID:    cid,
					Name:  p.FunctionCall.Name,
					Input: args,
				})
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
				toolResults = append(toolResults, AnthropicBlock{
					Type:      "tool_result",
					ToolUseID: cid,
					Content:   serializeToolResponse(p.FunctionResponse.Response),
				})
			case p.InlineData != nil && isMimePrefix(p.InlineData.MimeType, "image/"):
				content = append(content, AnthropicBlock{
					Type: "image",
					Source: &AnthropicImageSource{
						Type:      "base64",
						MediaType: p.InlineData.MimeType,
						Data:      p.InlineData.Data,
					},
				})
			case p.InlineData != nil:
				content = append(content, AnthropicBlock{
					Type: "text",
					Text: fmt.Sprintf("[Attached inline media (%s, %d base64 bytes) — not supported by this transport]", p.InlineData.MimeType, len(p.InlineData.Data)),
				})
			case p.FileData != nil && strings.TrimSpace(p.FileData.FileURI) != "":
				if isMimePrefix(p.FileData.MimeType, "image/") {
					content = append(content, AnthropicBlock{
						Type: "image",
						Source: &AnthropicImageSource{
							Type: "url",
							URL:  p.FileData.FileURI,
						},
					})
				} else {
					content = append(content, AnthropicBlock{
						Type: "text",
						Text: fmt.Sprintf("[Attached file (%s): %s]", p.FileData.MimeType, p.FileData.FileURI),
					})
				}
			case p.Text != "":
				content = append(content, AnthropicBlock{
					Type: "text",
					Text: p.Text,
				})
			}
		}

		if len(content) > 0 {
			messages = append(messages, AnthropicMessage{Role: role, Content: content})
		}
		if len(toolResults) > 0 {
			messages = append(messages, AnthropicMessage{Role: "user", Content: toolResults})
		}
	}

	messages = sanitizeAnthropicMessages(messages)
	if len(messages) == 0 {
		messages = []AnthropicMessage{{
			Role:    "user",
			Content: []AnthropicBlock{{Type: "text", Text: "Hello"}},
		}}
	}
	out.Messages = messages

	if opts.Model.Reasoning && !strings.EqualFold(opts.Model.Thinking.Mode, "off") {
		applyAnthropicReasoning(out, ResolveEffort(req, opts), opts.Model)
	}

	if req.GenerationConfig != nil {
		if len(req.GenerationConfig.StopSequences) > 0 {
			out.StopSequences = req.GenerationConfig.StopSequences
		}
		thinkingActive := out.Thinking != nil && out.Thinking.Type != "disabled"
		if !thinkingActive {
			out.Temperature = req.GenerationConfig.Temperature
			out.TopP = req.GenerationConfig.TopP
		}
	}

	return out, nil
}

func applyAnthropicReasoning(out *AnthropicRequest, effort string, m config.ModelConfig) {
	if effort == "none" {
		if m.Thinking.CanDisable {
			out.Thinking = &DCAIThinking{Type: "disabled"}
		}
		return
	}
	if m.Thinking.Format == config.ReasoningFormatClaudeManual {
		budget := claudeThinkingBudget(effort)
		if m.Thinking.BudgetTokens > 0 {
			budget = m.Thinking.BudgetTokens
		}
		if out.MaxTokens > 0 && budget >= out.MaxTokens {
			budget = max(1024, out.MaxTokens-1024)
			if budget >= out.MaxTokens {
				out.MaxTokens = budget + 1024
			}
		}
		out.Thinking = &DCAIThinking{Type: "enabled", BudgetTokens: budget, Display: "summarized"}
		if dcai.IsClaudeOpus45(m.ID) {
			out.OutputConfig = &DCAIOutputConfig{Effort: effort}
		}
		return
	}
	out.Thinking = &DCAIThinking{Type: "adaptive", Display: "summarized"}
	if effort != "" {
		out.OutputConfig = &DCAIOutputConfig{Effort: effort}
	}
}

// sanitizeAnthropicMessages ensures every tool_result matches a preceding
// tool_use, removes unmatched tool_use blocks (turning them into prose), and
// merges consecutive same-role messages so Anthropic's alternating-role rule holds.
func sanitizeAnthropicMessages(msgs []AnthropicMessage) []AnthropicMessage {
	toolUses := map[string]bool{}
	matched := map[string]bool{}
	for _, msg := range msgs {
		for _, b := range msg.Content {
			switch b.Type {
			case "tool_use":
				if b.ID != "" {
					toolUses[b.ID] = true
				}
			case "tool_result":
				if toolUses[b.ToolUseID] {
					matched[b.ToolUseID] = true
				}
			}
		}
	}

	var merged []AnthropicMessage
	for _, msg := range msgs {
		var clean []AnthropicBlock
		for _, b := range msg.Content {
			switch b.Type {
			case "tool_use":
				if !matched[b.ID] {
					argB, _ := json.Marshal(b.Input)
					clean = append(clean, AnthropicBlock{
						Type: "text",
						Text: fmt.Sprintf("[Earlier tool call %s(%s)]", b.Name, truncate(string(argB), 2000)),
					})
					continue
				}
			case "tool_result":
				if !matched[b.ToolUseID] {
					clean = append(clean, AnthropicBlock{
						Type: "text",
						Text: "[Earlier tool result]\n" + truncate(b.Content, 8000),
					})
					continue
				}
			}
			clean = append(clean, b)
		}
		if len(clean) == 0 {
			continue
		}
		if n := len(merged); n > 0 && merged[n-1].Role == msg.Role {
			merged[n-1].Content = append(merged[n-1].Content, clean...)
		} else {
			merged = append(merged, AnthropicMessage{Role: msg.Role, Content: clean})
		}
	}
	return merged
}

func mapAnthropicStopReason(reason string) string {
	switch strings.ToLower(strings.TrimSpace(reason)) {
	case "max_tokens":
		return "MAX_TOKENS"
	default:
		return "STOP"
	}
}

// AnthropicUnaryToGemini converts a non-streaming Anthropic Messages response
// into a Gemini GenerateContentResponse.
func AnthropicUnaryToGemini(resp *AnthropicResponse, modelLabel string) (*GeminiResponse, UsageSnapshot, error) {
	if resp == nil {
		return nil, UsageSnapshot{}, fmt.Errorf("empty anthropic response")
	}
	if resp.Error != nil {
		return nil, UsageSnapshot{}, fmt.Errorf("upstream anthropic error: %s", resp.Error.Error())
	}
	var usage UsageSnapshot
	usage.ResponseID = resp.ID
	usage.StopReason = resp.StopReason
	if resp.Usage != nil {
		usage.InputTokens = resp.Usage.InputTokens
		usage.OutputTokens = resp.Usage.OutputTokens
		usage.CacheCreationToken = resp.Usage.CacheCreationInputTokens
		usage.CacheReadTokens = resp.Usage.CacheReadInputTokens
	}

	var parts []GeminiPart
	for _, b := range resp.Content {
		switch b.Type {
		case "thinking":
			if b.Thinking != "" {
				parts = append(parts, GeminiPart{Text: b.Thinking, Thought: true})
			}
		case "text":
			if b.Text != "" {
				parts = append(parts, GeminiPart{Text: b.Text})
			}
		case "tool_use":
			args := b.Input
			if args == nil {
				args = map[string]any{}
			}
			parts = append(parts, GeminiPart{
				ThoughtSignature: PlaceholderThoughtSignature,
				FunctionCall: &GeminiFunctionCall{
					ID:   b.ID,
					Name: b.Name,
					Args: args,
				},
			})
		}
	}

	return &GeminiResponse{
		ResponseID:   resp.ID,
		ModelVersion: modelLabel,
		Candidates: []GeminiCandidate{{
			Index:        0,
			FinishReason: mapAnthropicStopReason(resp.StopReason),
			Content:      &GeminiContent{Role: "model", Parts: parts},
		}},
		UsageMetadata: toGeminiUsage(usage),
	}, usage, nil
}

// StreamAnthropicToGemini reads an Anthropic Messages SSE stream and emits
// equivalent Gemini GenerateContentResponse chunks.
func StreamAnthropicToGemini(src io.Reader, modelLabel string, emitChunk func(*GeminiResponse) error) (UsageSnapshot, error) {
	var usage UsageSnapshot
	type accTool struct {
		id   string
		name string
		args strings.Builder
	}
	tools := map[int]*accTool{}
	var stopReason string
	sawValidEvent := false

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
		var ev anthropicStreamEvent
		if err := json.Unmarshal([]byte(payload), &ev); err != nil {
			continue
		}
		sawValidEvent = true
		if ev.Error != nil {
			return usage, fmt.Errorf("upstream anthropic stream error: %s", ev.Error.Error())
		}

		switch ev.Type {
		case "message_start":
			if ev.Message != nil {
				if ev.Message.ID != "" {
					usage.ResponseID = ev.Message.ID
				}
				if ev.Message.Usage != nil {
					usage.InputTokens = ev.Message.Usage.InputTokens
					usage.OutputTokens = ev.Message.Usage.OutputTokens
					usage.CacheCreationToken = ev.Message.Usage.CacheCreationInputTokens
					usage.CacheReadTokens = ev.Message.Usage.CacheReadInputTokens
				}
			}
		case "content_block_start":
			if ev.ContentBlock != nil && ev.ContentBlock.Type == "tool_use" {
				tools[ev.Index] = &accTool{id: ev.ContentBlock.ID, name: ev.ContentBlock.Name}
			}
		case "content_block_delta":
			if ev.Delta == nil {
				continue
			}
			switch ev.Delta.Type {
			case "thinking_delta":
				if ev.Delta.Thinking != "" {
					if err := emitChunk(&GeminiResponse{
						ResponseID:   usage.ResponseID,
						ModelVersion: modelLabel,
						Candidates: []GeminiCandidate{{
							Index:   0,
							Content: &GeminiContent{Role: "model", Parts: []GeminiPart{{Text: ev.Delta.Thinking, Thought: true}}},
						}},
					}); err != nil {
						return usage, err
					}
				}
			case "text_delta":
				if ev.Delta.Text != "" {
					if err := emitChunk(&GeminiResponse{
						ResponseID:   usage.ResponseID,
						ModelVersion: modelLabel,
						Candidates: []GeminiCandidate{{
							Index:   0,
							Content: &GeminiContent{Role: "model", Parts: []GeminiPart{{Text: ev.Delta.Text}}},
						}},
					}); err != nil {
						return usage, err
					}
				}
			case "input_json_delta":
				if at, ok := tools[ev.Index]; ok {
					at.args.WriteString(ev.Delta.PartialJSON)
				}
			}
		case "content_block_stop":
			if at, ok := tools[ev.Index]; ok {
				delete(tools, ev.Index)
				if err := emitChunk(&GeminiResponse{
					ResponseID:   usage.ResponseID,
					ModelVersion: modelLabel,
					Candidates: []GeminiCandidate{{
						Index: 0,
						Content: &GeminiContent{
							Role: "model",
							Parts: []GeminiPart{{
								ThoughtSignature: PlaceholderThoughtSignature,
								FunctionCall: &GeminiFunctionCall{
									ID:   at.id,
									Name: at.name,
									Args: decodeToolArgs(at.args.String()),
								},
							}},
						},
					}},
				}); err != nil {
					return usage, err
				}
			}
		case "message_delta":
			if ev.Delta != nil && ev.Delta.StopReason != "" {
				stopReason = ev.Delta.StopReason
				usage.StopReason = ev.Delta.StopReason
			}
			if ev.Usage != nil {
				usage.OutputTokens = ev.Usage.OutputTokens
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return usage, err
	}
	if !sawValidEvent {
		return usage, fmt.Errorf("upstream anthropic stream ended without any valid SSE event")
	}

	if err := emitChunk(&GeminiResponse{
		ResponseID:   usage.ResponseID,
		ModelVersion: modelLabel,
		Candidates: []GeminiCandidate{{
			Index:        0,
			FinishReason: mapAnthropicStopReason(stopReason),
		}},
		UsageMetadata: toGeminiUsage(usage),
	}); err != nil {
		return usage, err
	}
	return usage, nil
}
