package dcai

import (
	"context"
	"net/http"
	"net/http/httptest"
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

func TestParseModelListSupportsGoogleFormat(t *testing.T) {
	items, err := ParseModelList([]byte(`{"models":[
		{"name":"models/gemini-4-neon","displayName":"Gemini 4 Neon"},
		{"name":"models/imagen-4","displayName":"Imagen 4"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].ID != "gemini-4-neon" {
		t.Fatalf("expected gemini-4-neon only, got %+v", items)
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
		{"claude-opus-4-6", true, config.ReasoningFormatClaudeAdaptive, []string{"low", "medium", "high", "max"}, "high", false, true},
		{"anthropic/claude-opus-4-7", true, config.ReasoningFormatClaudeAdaptive, []string{"low", "medium", "high", "xhigh", "max"}, "high", false, true},
		{"claude-sonnet-4-5", true, config.ReasoningFormatClaudeManual, []string{"low", "medium", "high", "max"}, "high", false, true},
		{"deepseek-v4-flash", true, config.ReasoningFormatThinking, []string{"low", "high", "max"}, "high", true, false},
		{"deepseek-v4.1-flash", true, config.ReasoningFormatThinking, []string{"low", "high", "max"}, "high", true, false},
		{"mistral-small-latest", true, config.ReasoningFormatEffort, []string{"high"}, "high", true, true},
		{"gemini-3.6-flash", true, config.ReasoningFormatThinking, []string{"minimal", "low", "medium", "high"}, "medium", false, true},
		{"gemini-4-neon", true, config.ReasoningFormatThinking, []string{"low", "medium", "high", "xhigh"}, "high", false, true},
		{"gemini-helium", true, config.ReasoningFormatThinking, []string{"low", "medium", "high", "xhigh"}, "high", false, true},
		{"gemini-4-helium", true, config.ReasoningFormatThinking, []string{"low", "medium", "high", "xhigh"}, "high", false, true},
		{"google/gemini-helium-preview", true, config.ReasoningFormatThinking, []string{"low", "medium", "high", "xhigh"}, "high", false, true},
		{"gpt-5.6-luna", true, config.ReasoningFormatThinking, []string{"low", "medium", "high", "xhigh", "max"}, "medium", false, true},
		{"glm-5.3-flash", true, config.ReasoningFormatThinking, []string{"low", "high", "max"}, "low", false, true},
		{"grok-4.5", true, config.ReasoningFormatThinking, []string{"low", "medium", "high"}, "medium", false, true},
		{"grok-4.6", true, config.ReasoningFormatThinking, []string{"low", "medium", "high", "xhigh"}, "medium", false, true},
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
			t.Fatalf("%s: thinking=%+v (want format=%s efforts=%v def=%s canDisable=%v)", tc.id, m.Thinking, tc.format, tc.efforts, tc.def, tc.canDisable)
		}
	}
}

func TestHeliumGatewayOverrides(t *testing.T) {
	it := ModelItem{ID: "gemini-helium", DefaultReasoningEffort: "LOW"}
	m := ToModelConfig(it)
	if m.Thinking.DefaultLevel != "low" || !contains(m.Thinking.Efforts, "xhigh") {
		t.Fatalf("default-only metadata: %+v", m.Thinking)
	}
	it.ReasoningEfforts = []string{"medium", "low"}
	it.DefaultReasoningEffort = "xhigh"
	m = ToModelConfig(it)
	if !reflect.DeepEqual(m.Thinking.Efforts, []string{"low", "medium"}) || m.Thinking.DefaultLevel != "medium" {
		t.Fatalf("gateway limits ignored: %+v", m.Thinking)
	}
	it.SupportsThinking = new(false)
	if ToModelConfig(it).Reasoning {
		t.Fatal("gateway disabled thinking")
	}
}

func TestToModelConfigPrefersGatewayMetadata(t *testing.T) {
	f := false
	tr := true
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

	// Verify DC AI gateway native /v1/models schema (modalities, max_output_tokens, supports_tools, supports_thinking)
	enriched := ToModelConfig(ModelItem{
		ID:               "custom-reasoner",
		ContextLength:    200000,
		MaxOutputTokens:  32000,
		SupportsThinking: &tr,
		SupportsTools:    &f,
		Modalities:       &modalities{Input: []string{"text", "image"}, Output: []string{"text"}},
	})
	if enriched.ContextWindow != 200000 || enriched.MaxTokens != 32000 || enriched.SupportsTools || !enriched.Reasoning || !enriched.SupportsMedia("image") {
		t.Fatalf("unexpected enriched gateway model config: %+v", enriched)
	}

	// Standalone image output modality is filtered by ParseModelList / IsImageModel.
	items, err := ParseModelList([]byte(`{"data":[
		{"id":"custom-render","modalities":{"input":["text"],"output":["image"]}},
		{"id":"custom-chat","modalities":{"input":["text"],"output":["text"]}}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].ID != "custom-chat" {
		t.Fatalf("expected non-text output model filtered, got %+v", items)
	}
}

func TestAdaptEffortsForGoogleProtocol(t *testing.T) {
	// google-generative-ai preserves the full vendor ladder including xhigh and max.
	got, canDisable := AdaptEffortsForAPI([]string{"low", "medium", "high", "xhigh"}, false, config.APIGoogle)
	if !reflect.DeepEqual(got, []string{"low", "medium", "high", "xhigh"}) || canDisable {
		t.Fatalf("unexpected google adaptation: %v canDisable=%v", got, canDisable)
	}
	full, canDisableFull := AdaptEffortsForAPI([]string{"low", "medium", "high", "xhigh", "max"}, true, config.APIGoogle)
	if !reflect.DeepEqual(full, []string{"low", "medium", "high", "xhigh", "max"}) || !canDisableFull {
		t.Fatalf("expected full ladder preserved on google protocol, got %v canDisable=%v", full, canDisableFull)
	}
}

func TestProtocolURLsAndAuthHeaders(t *testing.T) {
	if got := ResolveRouteBaseURL("https://dc-ai.dabeecao.org/v1", config.APIAnthropic); got != "https://dc-ai.dabeecao.org" {
		t.Fatalf("anthropic root = %q", got)
	}
	if got := ResolveRouteBaseURL("https://dc-ai.dabeecao.org/v1", config.APIGoogle); got != "https://dc-ai.dabeecao.org/v1beta" {
		t.Fatalf("google root = %q", got)
	}
	if got := AnthropicMessagesURL("https://dc-ai.dabeecao.org/v1"); got != "https://dc-ai.dabeecao.org/v1/messages" {
		t.Fatalf("anthropic url = %q", got)
	}
	if got := GeminiGenerateURL("https://dc-ai.dabeecao.org/v1", "gemini-4-neon", true); got != "https://dc-ai.dabeecao.org/v1beta/models/gemini-4-neon:streamGenerateContent?alt=sse" {
		t.Fatalf("gemini stream url = %q", got)
	}

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/models":
			if r.Header.Get("x-api-key") != "sk-ant" || r.Header.Get("anthropic-version") != "2023-06-01" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_, _ = w.Write([]byte(`{"data":[{"id":"claude-opus-4-6"}]}`))
		case "/v1beta/models":
			if r.Header.Get("x-goog-api-key") != "sk-gem" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_, _ = w.Write([]byte(`{"models":[{"name":"models/gemini-4-neon"}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()

	antModels, err := FetchModelsForAPI(context.Background(), ts.Client(), ts.URL, "sk-ant", config.APIAnthropic)
	if err != nil || len(antModels) != 1 || antModels[0].ID != "claude-opus-4-6" {
		t.Fatalf("anthropic listing failed: %+v err=%v", antModels, err)
	}
	gemModels, err := FetchModelsForAPI(context.Background(), ts.Client(), ts.URL, "sk-gem", config.APIGoogle)
	if err != nil || len(gemModels) != 1 || gemModels[0].ID != "gemini-4-neon" {
		t.Fatalf("google listing failed: %+v err=%v", gemModels, err)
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
