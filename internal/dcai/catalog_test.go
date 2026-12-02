package dcai

import (
	"reflect"
	"testing"

	"agy-dc-ai/internal/config"
)

func TestParseModelListFiltersNonChatAndDedupes(t *testing.T) {
	items, err := ParseModelList([]byte(`{"data":[
		{"id":"gpt-5.6"},{"id":"gpt-5.6"},{"id":"text-embedding-3-large"},
		{"id":"tts-1"},{"id":"gpt-image-1"},{"id":"claude-opus-4-6"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, it := range items {
		ids = append(ids, it.ID)
	}
	if want := []string{"claude-opus-4-6", "gpt-5.6"}; !reflect.DeepEqual(ids, want) {
		t.Fatalf("ids = %v, want %v", ids, want)
	}
}

func TestToModelConfigInfersCapabilities(t *testing.T) {
	cases := []struct {
		id         string
		reasoning  bool
		format     string
		efforts    []string
		def        string
		canDisable bool
		vision     bool
	}{
		{"claude-opus-4-6", true, config.ReasoningFormatClaudeAdaptive, []string{"low", "medium", "high", "max"}, "high", true, true},
		{"anthropic/claude-opus-4-7", true, config.ReasoningFormatClaudeAdaptive, []string{"low", "medium", "high", "xhigh", "max"}, "high", false, true},
		{"claude-sonnet-4-5", true, config.ReasoningFormatClaudeManual, []string{"low", "medium", "high", "max"}, "high", true, true},
		{"deepseek-v4-flash", true, config.ReasoningFormatThinking, []string{"low", "high", "max"}, "high", true, false},
		{"mistral-small-latest", true, config.ReasoningFormatEffort, []string{"high"}, "high", true, true},
		{"gemini-3.6-flash", true, config.ReasoningFormatThinking, []string{"minimal", "low", "medium", "high"}, "medium", false, true},
		{"gpt-5.6-luna", true, config.ReasoningFormatThinking, []string{"low", "medium", "high", "xhigh", "max"}, "medium", true, true},
		{"deepseek-v4.1-flash", true, config.ReasoningFormatThinking, []string{"low", "high", "max"}, "low", true, true},
		{"glm-5.3-flash", true, config.ReasoningFormatThinking, []string{"low", "high", "max"}, "low", false, true},
		{"gpt-4o", false, "", nil, "", false, true},
	}
	for _, tc := range cases {
		m := ToModelConfig(ModelItem{ID: tc.id})
		if m.Reasoning != tc.reasoning {
			t.Fatalf("%s: reasoning=%v want %v", tc.id, m.Reasoning, tc.reasoning)
		}
		if m.SupportsMedia("image") != tc.vision {
			t.Fatalf("%s: vision=%v want %v", tc.id, m.SupportsMedia("image"), tc.vision)
		}
		if !tc.reasoning {
			continue
		}
		if m.Thinking.Format != tc.format || !reflect.DeepEqual(m.Thinking.Efforts, tc.efforts) ||
			m.Thinking.DefaultLevel != tc.def || m.Thinking.CanDisable != tc.canDisable {
			t.Fatalf("%s: thinking=%+v", tc.id, m.Thinking)
		}
	}
}

func TestToModelConfigPrefersGatewayMetadata(t *testing.T) {
	f := false
	m := ToModelConfig(ModelItem{
		ID: "custom-model", Name: "Custom", ContextLength: 64000, MaxTokens: 8000, Vision: &f,
		ReasoningOptions: []string{"none", "high", "low"}, DefaultReasoningEffort: "low",
	})
	if m.Name != "Custom" || m.ContextWindow != 64000 || m.MaxTokens != 8000 || m.SupportsMedia("image") {
		t.Fatalf("unexpected limits/vision: %+v", m)
	}
	if !reflect.DeepEqual(m.Thinking.Efforts, []string{"low", "high"}) || m.Thinking.DefaultLevel != "low" || !m.Thinking.CanDisable {
		t.Fatalf("unexpected thinking: %+v", m.Thinking)
	}
}

func TestGatewayMetadataFlags(t *testing.T) {
	f, tr := false, true
	items, _ := ParseModelList([]byte(`{"data":[{"id":"gpt-image-2.6","supported_endpoints":["/v1/images/generations"]},{"id":"dc-ai-model","supports_thinking":false},{"id":"x-chat","supported_endpoints":["/v1/chat/completions","/v1/responses"]}]}`))
	if len(items) != 2 || items[0].ID != "dc-ai-model" || items[1].ID != "x-chat" {
		t.Fatalf("image-only models must be dropped: %+v", items)
	}
	if ToModelConfig(ModelItem{ID: "gpt-6-luna", SupportsThinking: &f}).Reasoning {
		t.Fatal("supports_thinking=false must win over keyword heuristics")
	}
	m := ToModelConfig(ModelItem{ID: "agnes-3.0-flash", SupportsThinking: &tr, SupportsTools: &f, MaxOutputTokens: 4096})
	if !m.Reasoning || m.SupportsTools || m.MaxTokens != 4096 {
		t.Fatalf("gateway flags not honored: %+v", m)
	}
}

func TestMergeModelsKeepsUserChoices(t *testing.T) {
	existing := []config.ModelConfig{
		{ID: "a", Alias: "my-a", Enabled: false, Roles: []string{"executor"}},
		{ID: "gone", Enabled: true},
	}
	fetched := []config.ModelConfig{ToModelConfig(ModelItem{ID: "a"}), ToModelConfig(ModelItem{ID: "b"})}
	out := MergeModels(existing, fetched, false)
	if len(out) != 2 || out[0].Alias != "my-a" || out[0].Enabled || !reflect.DeepEqual(out[0].Roles, []string{"executor"}) {
		t.Fatalf("existing model choices lost: %+v", out[0])
	}
	if out[1].ID != "b" || out[1].Enabled {
		t.Fatalf("new model should follow enableNew=false: %+v", out[1])
	}
}

func TestDisplayName(t *testing.T) {
	for in, want := range map[string]string{
		"claude-opus-4-6":   "Claude Opus 4.6",
		"deepseek-v4-flash": "DeepSeek V4 Flash",
		"gpt-5.6-sol":       "GPT 5.6 Sol",
		"qwen-2.5-72b":      "Qwen 2.5 72B",
	} {
		if got := DisplayName("", in); got != want {
			t.Fatalf("DisplayName(%q) = %q, want %q", in, got, want)
		}
	}
}
