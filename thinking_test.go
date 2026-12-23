package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

// Every model gollm lists needs an entry, or /thinking would offer it guesses, and
// every level must be one -t accepts, in the same order
func TestThinkingLevelsCoverAvailableModels(t *testing.T) {
	for _, p := range AllProviders {
		if p == ProviderGemini {
			continue
		}
		models := getAvailableModels(p)
		for _, m := range append([]string{getDefaultModel(p)}, models...) {
			levels, ok := ThinkingLevels[p][m]
			if !ok {
				t.Errorf("%s model %s has no ThinkingLevels entry", p, m)
			}
			last := -1
			for _, l := range levels {
				i := slices.Index(reasoningEfforts, l)
				if i <= last {
					t.Errorf("%s: level %q is unknown to -t or out of order", m, l)
				}
				last = i
			}
		}
		for m := range ThinkingLevels[p] {
			if !slices.Contains(models, m) {
				t.Errorf("ThinkingLevels has %s, which is not in AvailableModels", m)
			}
		}
	}
}

func TestThinkingCommand(t *testing.T) {
	state := &SessionState{Provider: ProviderChatGPT, CurrentModel: "gpt-6.2-sol", ProxyMode: true}

	r := handleCommand("/thinking", state)
	if r.Action != ActionThinking || !strings.Contains(r.Message, "→ 1\\. `default (medium)`") || !strings.Contains(r.Message, "5\\. `xhigh`") {
		t.Errorf("unexpected list: %v %s", r.Action, r.Message)
	}
	if strings.Contains(r.Message, "`max`") || strings.Contains(r.Message, "`none`") || strings.Contains(r.Message, "does not know") {
		t.Errorf("list offers levels gpt-6.2-sol refuses, or doubts the ones it knows: %s", r.Message)
	}

	for _, c := range []struct{ input, want string }{
		{"/thinking 2", "low"}, {"/thinking HIGH", "high"}, {"/thinking default", ""}, {"/thinking xhigh", "xhigh"}, {"/thinking 1", ""}, {"/thinking  medium ", "medium"},
	} {
		if r := handleCommand(c.input, state); r.Action != ActionThinking || state.Thinking != c.want {
			t.Errorf("%q: action %v, thinking %q, want %q", c.input, r.Action, state.Thinking, c.want)
		}
	}
	for _, bad := range []string{"/thinking max", "/thinking none", "/thinking 0", "/thinking 6", "/thinking lots"} {
		if r := handleCommand(bad, state); r.Action != ActionError || state.Thinking != "medium" {
			t.Errorf("%q: action %v, thinking %q, want an error and no change", bad, r.Action, state.Thinking)
		}
	}
	if r := handleCommand("/thinkingx", state); r.Action != ActionNone {
		t.Errorf("/thinkingx should not be taken for /thinking, got %v", r.Action)
	}
}

func TestThinkingUnavailable(t *testing.T) {
	for _, c := range []struct {
		name  string
		state SessionState
		want  string
	}{
		{"no levels", SessionState{Provider: ProviderChatGPT, CurrentModel: "gpt-4.1", ProxyMode: true}, "no thinking levels"},
		{"gemini", SessionState{Provider: ProviderGemini, CurrentModel: "models/gemini-3.5-flash", ProxyMode: true}, "Gemini"},
		{"claude direct", SessionState{Provider: ProviderClaude, CurrentModel: "claude-opus-5-6"}, "only through LLM Proxy"},
	} {
		if r := handleCommand("/thinking", &c.state); r.Action != ActionError || !strings.Contains(r.Message, c.want) {
			t.Errorf("%s: got %v %s", c.name, r.Action, r.Message)
		}
	}
}

// A model gollm has no entry for is offered everything, with a warning
func TestThinkingUnknownModel(t *testing.T) {
	for _, state := range []*SessionState{
		{Provider: "openrouter", CurrentModel: "openrouter/openai/gpt-4o", Passthrough: "openrouter/openai/gpt-4o", ProxyMode: true},
		{Provider: ProviderChatGPT, CurrentModel: "gpt-6.3-astra", ProxyMode: true},
		{Provider: ProviderChatGPT, CurrentModel: "gpt-4.1", CustomEndpoint: "http://localhost:8080/v1"},
	} {
		r := handleCommand("/thinking", state)
		if r.Action != ActionThinking || !strings.Contains(r.Message, "`max`") || !strings.Contains(r.Message, "does not know") {
			t.Errorf("%s: got %v %s", state.CurrentModel, r.Action, r.Message)
		}
	}
}

func TestThinkingAcrossSwitches(t *testing.T) {
	state := &SessionState{Provider: ProviderClaude, CurrentModel: "claude-opus-5-6", ProxyMode: true, Thinking: "max"}
	provider := func(p Provider) string {
		return "/provider " + string(rune('1'+slices.Index(AllProviders, p)))
	}

	r := handleCommand(provider(ProviderMoonshot), state)
	if state.Thinking != "max" || !strings.Contains(r.Message, "`max`") {
		t.Errorf("max is valid for Kimi and should be kept: %q %s", state.Thinking, r.Message)
	}
	r = handleCommand(provider(ProviderChatGPT), state)
	if state.Thinking != "" || !strings.Contains(r.Message, "does not take `max`") {
		t.Errorf("max should be dropped for gpt-6.2-sol, and said so: %q %s", state.Thinking, r.Message)
	}

	state.Thinking = "high"
	n := slices.Index(AvailableModels.ChatGPT, "gpt-4.1") + 1
	r = handleCommand("/model "+string(rune('0'+n)), state)
	if state.CurrentModel != "gpt-4.1" || state.Thinking != "" || !strings.Contains(r.Message, "no thinking levels") {
		t.Errorf("gpt-4.1 has no levels: %q %q %s", state.CurrentModel, state.Thinking, r.Message)
	}
}

// The chosen level is what goes on the wire, and default sends no field at all
func TestThinkingReachesRequest(t *testing.T) {
	var body map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body = nil
		_ = json.NewDecoder(r.Body).Decode(&body)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte(`data: {"id":"x","object":"chat.completion.chunk","model":"m","choices":[{"index":0,"delta":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}` + "\n\ndata: [DONE]\n\n"))
	}))
	defer srv.Close()
	t.Setenv(llmProxyURLEnvVar, srv.URL+"/v1")
	saved := reasoningEffort
	t.Cleanup(func() { reasoningEffort = saved })

	state := &SessionState{Provider: ProviderMoonshot, CurrentModel: "kimi-k3.1-pro", ProxyMode: true}
	for _, c := range []struct {
		input string
		want  any
	}{{"/thinking low", "low"}, {"/thinking default", nil}} {
		handleCommand(c.input, state)
		if _, err := askModel(state, "hi", func(string) {}); err != nil {
			t.Fatalf("%s: %v", c.input, err)
		}
		if got := body["reasoning_effort"]; got != c.want {
			t.Errorf("%s: reasoning_effort = %v, want %v", c.input, got, c.want)
		}
	}
}

// A dry run of a chat reports the level the chat would really start at
func TestDryRunInteractiveThinking(t *testing.T) {
	for effort, want := range map[string]string{
		"high": "Reasoning effort: high\n",
		"max":  "Reasoning effort: default (-t max cannot be used here)\n",
	} {
		o := optionsStruct{dryRun: true, interactive: true, useLLMProxy: true, useChatGPT: true, reasoningEffort: effort}
		if plan := dryRunInteractivePlan(o, ProviderChatGPT, "gpt-6.2-sol"); !strings.Contains(plan, want) {
			t.Errorf("-t %s: plan lacks %q:\n%s", effort, want, plan)
		}
	}
}

// A model with levels to choose from says which of them is its default
func TestDefaultLevels(t *testing.T) {
	unknown := []string{"o3", "o4-mini", "sonar-reasoning-pro", "sonar-deep-research"}
	for _, models := range ThinkingLevels {
		for model, levels := range models {
			level, ok := defaultLevels[model]
			if want := len(levels) > 0 && !slices.Contains(unknown, model); ok != want {
				t.Errorf("%s: has a default level: %v, want %v", model, ok, want)
			}
			if ok && !slices.Contains(levels, level) {
				t.Errorf("%s: default %q is not one of its levels %v", model, level, levels)
			}
		}
	}

	for want, state := range map[string]*SessionState{
		"default (medium)": {CurrentModel: "gpt-6.2-sol"},
		"high":             {CurrentModel: "gpt-6.2-sol", Thinking: "high"},
		"default":          {CurrentModel: "gpt-6.2-sol", CustomEndpoint: "http://localhost:8080/v1"},
	} {
		if got := thinkingShown(state); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}
