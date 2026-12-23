package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/openai/openai-go/v2/shared"
)

func TestChatGPTWrapper(t *testing.T) {
	if testingSuppressOutput {
		t.Cleanup(func() { RenderWithGlamourPtr = RenderWithGlamour })
		RenderWithGlamourPtr = func(s string) {}
	}
	rawMode = false

	output, err := ChatGPTWrapper("Mock prompt", true, false)
	if err != nil {
		t.Fatalf("Expected no error, got %v", err)
	}
	if !strings.Contains(output, "# ChatGPT") {
		t.Errorf("Expected ChatGPT header in output, got: %s", output)
	}
	if !strings.Contains(output, "Model:") {
		t.Errorf("Expected 'Model:' status line in output, got: %s", output)
	}
}

func TestChatGPTWrapperRawMode(t *testing.T) {
	output, err := ChatGPTWrapper("Mock prompt", true, true)
	if err != nil {
		t.Fatalf("Expected no error, got %v", err)
	}
	if strings.Contains(output, "# ChatGPT") {
		t.Errorf("Raw mode should not contain header, got: %s", output)
	}
	if output == "" {
		t.Error("Expected non-empty response in raw mode")
	}
}

func TestResolveCustomOpenAIModel(t *testing.T) {
	t.Setenv("OPENAI_BASE_URL", "http://local:8080/v1")

	t.Run("explicit_flag_wins_over_env_and_discovery", func(t *testing.T) {
		t.Setenv("OPENAI_MODEL", "env-model")
		got, err := resolveCustomOpenAIModel("flag-model", func() ([]string, error) {
			t.Fatal("should not fetch models when -m is given")
			return nil, nil
		})
		if err != nil || got != "flag-model" {
			t.Errorf("got (%q, %v), want (%q, nil)", got, err, "flag-model")
		}
	})

	t.Run("env_var_used_when_no_flag", func(t *testing.T) {
		t.Setenv("OPENAI_MODEL", "env-model")
		got, err := resolveCustomOpenAIModel("", func() ([]string, error) {
			t.Fatal("should not fetch models when OPENAI_MODEL is set")
			return nil, nil
		})
		if err != nil || got != "env-model" {
			t.Errorf("got (%q, %v), want (%q, nil)", got, err, "env-model")
		}
	})

	t.Run("single_model_auto_selected", func(t *testing.T) {
		t.Setenv("OPENAI_MODEL", "")
		got, err := resolveCustomOpenAIModel("", func() ([]string, error) {
			return []string{"only-model"}, nil
		})
		if err != nil || got != "only-model" {
			t.Errorf("got (%q, %v), want (%q, nil)", got, err, "only-model")
		}
	})

	t.Run("multiple_models_error_lists_them", func(t *testing.T) {
		t.Setenv("OPENAI_MODEL", "")
		_, err := resolveCustomOpenAIModel("", func() ([]string, error) {
			return []string{"kev-4b", "llm_auto-big"}, nil
		})
		if err == nil {
			t.Fatal("expected error when multiple models exist and none chosen")
		}
		for _, want := range []string{"OPENAI_BASE_URL", "OPENAI_MODEL", "-m", "kev-4b", "llm_auto-big"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("error %q missing %q", err, want)
			}
		}
	})

	t.Run("fetch_failure_gives_helpful_error", func(t *testing.T) {
		t.Setenv("OPENAI_MODEL", "")
		_, err := resolveCustomOpenAIModel("", func() ([]string, error) {
			return nil, errors.New("connection refused")
		})
		if err == nil {
			t.Fatal("expected error when no model and fetch fails")
		}
		if !strings.Contains(err.Error(), "gollm -lo") {
			t.Errorf("error %q should mention gollm -lo", err)
		}
	})
}

func TestCustomOpenAIEndpointHTTP(t *testing.T) {
	savedModel := DefaultModels.ChatGPT
	t.Cleanup(func() { DefaultModels.ChatGPT = savedModel })

	var lastAuth string
	var lastSessionID string
	var lastReqModel string
	var lastStream bool
	var lastMsgCount int
	var lastReasoningEffort string

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lastAuth = r.Header.Get("Authorization")
		lastSessionID = r.Header.Get("X-Session-Id")

		switch r.URL.Path {
		case "/v1/models":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"object":"list","data":[{"id":"llm_auto-big","object":"model","created":100,"owned_by":"llama-swap"},{"id":"kev-4b","object":"model","created":100,"owned_by":"llama-swap"}]}`))
		case "/v1/chat/completions":
			var body struct {
				Model           string        `json:"model"`
				Stream          bool          `json:"stream"`
				Messages        []interface{} `json:"messages"`
				ReasoningEffort string        `json:"reasoning_effort"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			lastReqModel = body.Model
			lastStream = body.Stream
			lastMsgCount = len(body.Messages)
			lastReasoningEffort = body.ReasoningEffort

			w.Header().Set("Content-Type", "text/event-stream")
			// Include a partial reasoning/queue chunk (no id/model/content) like llama-swap emits
			chunks := []string{
				`{"choices":[{"delta":{"reasoning_content":"queue #1"}}]}`,
				`{"id":"cmpl-1","object":"chat.completion.chunk","created":100,"model":"` + body.Model + `","choices":[{"index":0,"delta":{"role":"assistant","content":"hello "},"finish_reason":null}]}`,
				`{"id":"cmpl-1","object":"chat.completion.chunk","created":100,"model":"` + body.Model + `","choices":[{"index":0,"delta":{"content":"from custom"},"finish_reason":"stop"}]}`,
				`{"id":"cmpl-1","object":"chat.completion.chunk","created":100,"model":"` + body.Model + `","choices":[],"usage":{"prompt_tokens":3,"completion_tokens":3,"total_tokens":6}}`,
			}
			for _, c := range chunks {
				_, _ = w.Write([]byte("data: " + c + "\n\n"))
			}
			_, _ = w.Write([]byte("data: [DONE]\n\n"))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	baseURL := server.URL + "/v1"
	t.Setenv("OPENAI_BASE_URL", baseURL)
	// Even with OPENAI_API_KEY set in the environment, it must NOT be sent to OPENAI_BASE_URL
	t.Setenv("OPENAI_API_KEY", "sk-real-openai-key-must-not-leak")
	t.Setenv("OPENAI_CUSTOM_API_KEY", "")

	// Listing models works without OPENAI_CUSTOM_API_KEY and does not leak OPENAI_API_KEY
	ids, err := FetchOpenAIModelIDs()
	if err != nil {
		t.Fatalf("FetchOpenAIModelIDs: %v", err)
	}
	if len(ids) != 2 || ids[0] != "kev-4b" || ids[1] != "llm_auto-big" {
		t.Errorf("unexpected model IDs: %v", ids)
	}
	if lastAuth != "Bearer not-needed" {
		t.Errorf("Authorization = %q, want %q (OPENAI_API_KEY must not leak)", lastAuth, "Bearer not-needed")
	}

	listed := ListOpenAIModels()
	if !strings.Contains(listed, "Available models at "+baseURL) || !strings.Contains(listed, "llm_auto-big") {
		t.Errorf("unexpected ListOpenAIModels output:\n%s", listed)
	}

	// One-shot completion uses SSE streaming and sends an X-Session-Id header
	DefaultModels.ChatGPT = shared.ChatModel("llm_auto-big")
	out, err := ChatGPTWrapper("hi", false, false)
	if err != nil {
		t.Fatalf("ChatGPTWrapper: %v", err)
	}
	if !lastStream {
		t.Error("expected custom endpoint one-shot request to use stream=true")
	}
	if !strings.HasPrefix(lastSessionID, "gollm-") {
		t.Errorf("X-Session-Id = %q, want prefix 'gollm-'", lastSessionID)
	}
	if lastReqModel != "llm_auto-big" {
		t.Errorf("requested model = %q, want %q", lastReqModel, "llm_auto-big")
	}
	if lastReasoningEffort != "" {
		t.Errorf("reasoning_effort = %q, want empty when unset", lastReasoningEffort)
	}
	if !strings.HasPrefix(out, "# OpenAI-compatible\n") || !strings.Contains(out, "(via "+baseURL+")") || !strings.Contains(out, "6 tokens used") || !strings.Contains(out, "hello from custom") {
		t.Errorf("unexpected ChatGPTWrapper output:\n%s", out)
	}

	rawOut, err := ChatGPTWrapper("hi", false, true)
	if err != nil {
		t.Fatalf("ChatGPTWrapper raw: %v", err)
	}
	if rawOut != "hello from custom" {
		t.Errorf("raw output = %q, want %q", rawOut, "hello from custom")
	}

	// Only OPENAI_CUSTOM_API_KEY is forwarded to the custom endpoint, and session ID is preserved
	t.Setenv("OPENAI_CUSTOM_API_KEY", "custom-secret-token")
	reply, err := chatGPTChat([]ChatMessage{{Role: "user", Content: "first"}, {Role: "assistant", Content: "reply"}}, "second", "kev-4b", "gollm-test-session", func(string) {})
	if err != nil {
		t.Fatalf("chatGPTChat: %v", err)
	}
	if reply.Text != "hello from custom" || !lastStream || lastReqModel != "kev-4b" || lastMsgCount != 3 {
		t.Errorf("chatGPTChat: reply=%q stream=%v model=%q msgs=%d", reply.Text, lastStream, lastReqModel, lastMsgCount)
	}
	if lastAuth != "Bearer custom-secret-token" {
		t.Errorf("Authorization = %q, want %q", lastAuth, "Bearer custom-secret-token")
	}
	if lastSessionID != "gollm-test-session" {
		t.Errorf("X-Session-Id = %q, want %q", lastSessionID, "gollm-test-session")
	}

	// Verify reasoning_effort is forwarded when -t is set
	savedEffort := reasoningEffort
	t.Cleanup(func() { reasoningEffort = savedEffort })
	reasoningEffort = "high"
	if _, err := ChatGPTWrapper("hi", false, true); err != nil {
		t.Fatalf("ChatGPTWrapper with reasoningEffort: %v", err)
	}
	if lastReasoningEffort != "high" {
		t.Errorf("reasoning_effort = %q, want %q", lastReasoningEffort, "high")
	}
}
