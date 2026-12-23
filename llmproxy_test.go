package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/openai/openai-go/v2"
)

func TestLLMProxyWrapperForProvider(t *testing.T) {
	// To turn off output if we don't want it
	if testingSuppressOutput {
		t.Cleanup(func() { RenderWithGlamourPtr = RenderWithGlamour })
		RenderWithGlamourPtr = func(s string) {}
	}

	t.Run("mock_response_contains_expected_content", func(t *testing.T) {
		result, err := LLMProxyWrapperForProvider("ChatGPT", "Mock prompt", "openai/gpt-5.4", true, true)
		if err != nil {
			t.Fatalf("Expected no error, got %v", err)
		}
		if result != "This is a mocked LLM Proxy response." {
			t.Errorf("Expected mocked response content, got %q", result)
		}
	})

	t.Run("mock_response_has_provider_header_in_normal_mode", func(t *testing.T) {
		result, err := LLMProxyWrapperForProvider("ChatGPT", "Mock prompt", "openai/gpt-5.4", true, false)
		if err != nil {
			t.Fatalf("Expected no error, got %v", err)
		}
		if !strings.HasPrefix(result, "# ChatGPT\n") {
			t.Errorf("Expected '# ChatGPT' header, got %q", result)
		}
		if !strings.Contains(result, "seconds (via proxy)\n") {
			t.Errorf("Expected '(via proxy)' at the end of the status line, got %q", result)
		}
		if !strings.Contains(result, "mocked LLM Proxy response") {
			t.Errorf("Expected mocked response in output, got %q", result)
		}
	})
}

func TestExtractCitations(t *testing.T) {
	raw := `{"id":"x","object":"chat.completion","created":1,"model":"sonar-pro","citations":["https://go.dev/","https://example.com/"],"choices":[{"index":0,"finish_reason":"stop","message":{"role":"assistant","content":"Go was released in 2009[1]."}}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`
	var c openai.ChatCompletion
	if err := c.UnmarshalJSON([]byte(raw)); err != nil {
		t.Fatalf("Failed to unmarshal fixture: %v", err)
	}

	citations := extractCitations(c.JSON.ExtraFields)
	if len(citations) != 2 || citations[0] != "https://go.dev/" {
		t.Errorf("Expected 2 citations starting with go.dev, got %v", citations)
	}

	formatted := appendCitations(c.Choices[0].Message.Content, citations)
	if !strings.Contains(formatted, "2009[^1]") {
		t.Errorf("Expected [1] rewritten to footnote form, got %q", formatted)
	}
	if !strings.Contains(formatted, "Citations:") || !strings.Contains(formatted, "1. https://go.dev/") {
		t.Errorf("Expected citation list in output, got %q", formatted)
	}

	// No citations field -> nil, and content passes through unchanged
	var plain openai.ChatCompletion
	if err := plain.UnmarshalJSON([]byte(`{"id":"y","object":"chat.completion","created":1,"model":"gpt-5.5","choices":[]}`)); err != nil {
		t.Fatalf("Failed to unmarshal fixture: %v", err)
	}
	if got := extractCitations(plain.JSON.ExtraFields); got != nil {
		t.Errorf("Expected nil citations, got %v", got)
	}
	if got := appendCitations("hello", nil); got != "hello" {
		t.Errorf("Expected content unchanged with no citations, got %q", got)
	}
}

func TestGetLLMProxyURL(t *testing.T) {
	t.Run("returns_default_when_env_unset", func(t *testing.T) {
		original := os.Getenv(llmProxyURLEnvVar)
		os.Unsetenv(llmProxyURLEnvVar)
		t.Cleanup(func() {
			if original != "" {
				os.Setenv(llmProxyURLEnvVar, original)
			}
		})

		url := getLLMProxyURL()
		if url != "http://localhost:8000/v1" {
			t.Errorf("Expected default URL, got %q", url)
		}
	})

	t.Run("returns_env_value_when_set", func(t *testing.T) {
		original := os.Getenv(llmProxyURLEnvVar)
		os.Setenv(llmProxyURLEnvVar, "http://custom:9000/v1")
		t.Cleanup(func() {
			if original != "" {
				os.Setenv(llmProxyURLEnvVar, original)
			} else {
				os.Unsetenv(llmProxyURLEnvVar)
			}
		})

		url := getLLMProxyURL()
		if url != "http://custom:9000/v1" {
			t.Errorf("Expected custom URL, got %q", url)
		}
	})
}

func TestLLMProxyFlagParsing(t *testing.T) {
	t.Run("x_flag_sets_bypassLLMProxy", func(t *testing.T) {
		argv := []string{"gollm", "-b", "hello"}
		ret, err := handleOpts(argv, len(argv))
		if err != nil {
			t.Errorf("Expected no error, got %v", err)
		}
		if !ret.bypassLLMProxy {
			t.Error("Expected bypassLLMProxy to be true")
		}
		if ret.promptText != "hello" {
			t.Errorf("Expected prompt 'hello', got %q", ret.promptText)
		}
	})

	t.Run("x_flag_not_in_default_all_models", func(t *testing.T) {
		// When no model flags are specified, all 5 default models are used and bypassLLMProxy is false
		argv := []string{"hello"}
		ret, err := handleOpts(argv, len(argv))
		if err != nil {
			t.Errorf("Expected no error, got %v", err)
		}
		if ret.bypassLLMProxy {
			t.Error("Expected bypassLLMProxy to be false when no flags specified")
		}
		if !ret.useChatGPT || ret.useGemini || ret.usePerplexity || !ret.useCerebras || !ret.useClaude || !ret.useDeepseek || !ret.useMoonshot {
			t.Error("Expected the 5 default models, and not Perplexity or Gemini, to be selected")
		}
	})

	t.Run("x_flag_interactive_mode_auto_selects_provider", func(t *testing.T) {
		// -i -b should auto-select a provider (-b is a bypass flag, not a provider itself)
		argv := []string{"gollm", "-i", "-b"}
		ret, err := handleOpts(argv, len(argv))
		if err != nil {
			t.Errorf("Expected no error, got %v", err)
		}
		if !ret.interactive {
			t.Error("Expected interactive to be true")
		}
		if !ret.bypassLLMProxy {
			t.Error("Expected bypassLLMProxy to be true")
		}
		// Should auto-select a provider since -b is not a model flag
		hasProvider := ret.useChatGPT || ret.useGemini || ret.usePerplexity || ret.useCerebras || ret.useClaude
		if !hasProvider {
			t.Error("Expected a provider to be auto-selected")
		}
	})

	t.Run("x_with_model_interactive_is_valid", func(t *testing.T) {
		// -i -b -o should work: ChatGPT with proxy bypassed
		argv := []string{"gollm", "-i", "-b", "-o"}
		ret, err := handleOpts(argv, len(argv))
		if err != nil {
			t.Errorf("Expected no error, got %v", err)
		}
		if !ret.interactive {
			t.Error("Expected interactive to be true")
		}
		if !ret.bypassLLMProxy {
			t.Error("Expected bypassLLMProxy to be true")
		}
		if !ret.useChatGPT {
			t.Error("Expected useChatGPT to be true")
		}
	})

	t.Run("x_flag_is_bypass_not_model", func(t *testing.T) {
		// -b alone should use all 5 default models (with proxy bypassed)
		argv := []string{"gollm", "-b", "hello"}
		ret, err := handleOpts(argv, len(argv))
		if err != nil {
			t.Errorf("Expected no error, got %v", err)
		}
		if !ret.bypassLLMProxy {
			t.Error("Expected bypassLLMProxy to be true")
		}
		if !ret.useChatGPT || ret.useGemini || ret.usePerplexity || !ret.useCerebras || !ret.useClaude || !ret.useDeepseek || !ret.useMoonshot {
			t.Error("Expected the 5 default models, and not Perplexity or Gemini, to be selected when -b is the only flag")
		}
	})
}

func TestCheckLLMProxyHealth(t *testing.T) {
	t.Run("returns_false_when_env_unset", func(t *testing.T) {
		original := os.Getenv(llmProxyURLEnvVar)
		os.Unsetenv(llmProxyURLEnvVar)
		t.Cleanup(func() {
			if original != "" {
				os.Setenv(llmProxyURLEnvVar, original)
			}
		})

		if CheckLLMProxyHealth() {
			t.Error("Expected false when env var is unset")
		}
	})

	t.Run("returns_true_when_proxy_healthy", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/health" {
				w.WriteHeader(http.StatusOK)
			} else {
				w.WriteHeader(http.StatusNotFound)
			}
		}))
		defer server.Close()

		original := os.Getenv(llmProxyURLEnvVar)
		os.Setenv(llmProxyURLEnvVar, server.URL+"/v1")
		t.Cleanup(func() {
			if original != "" {
				os.Setenv(llmProxyURLEnvVar, original)
			} else {
				os.Unsetenv(llmProxyURLEnvVar)
			}
		})

		if !CheckLLMProxyHealth() {
			t.Error("Expected true when proxy returns 200 on /health")
		}
	})

	t.Run("returns_false_when_proxy_unreachable", func(t *testing.T) {
		original := os.Getenv(llmProxyURLEnvVar)
		os.Setenv(llmProxyURLEnvVar, "http://127.0.0.1:1/v1")
		t.Cleanup(func() {
			if original != "" {
				os.Setenv(llmProxyURLEnvVar, original)
			} else {
				os.Unsetenv(llmProxyURLEnvVar)
			}
		})

		if CheckLLMProxyHealth() {
			t.Error("Expected false when proxy is unreachable")
		}
	})
}

func TestProxyModelName(t *testing.T) {
	tests := []struct {
		provider Provider
		model    string
		expected string
	}{
		{ProviderChatGPT, "gpt-5.4", "openai/gpt-5.4"},
		{ProviderClaude, "claude-sonnet-4-6", "anthropic/claude-sonnet-4-6"},
		{ProviderGemini, "models/gemini-3.1-pro-preview", "gemini/models/gemini-3.1-pro-preview"},
		{ProviderCerebras, "gpt-oss-120b", "cerebras/gpt-oss-120b"},
		{ProviderPerplexity, "sonar-pro", "perplexity/sonar-pro"},
		{ProviderDeepseek, "deepseek-v4-pro", "deepseek/deepseek-v4-pro"},
		{ProviderMoonshot, "kimi-k3.1-pro", "moonshot/kimi-k3.1-pro"},
		{Provider("openrouter"), "openrouter/openai/gpt-4o-mini", "openrouter/openai/gpt-4o-mini"},
	}

	for _, tc := range tests {
		t.Run(string(tc.provider), func(t *testing.T) {
			result := proxyModelName(tc.provider, tc.model)
			if result != tc.expected {
				t.Errorf("proxyModelName(%s, %q) = %q, want %q", tc.provider, tc.model, result, tc.expected)
			}
		})
	}
}

func TestIsCachedResponse(t *testing.T) {
	mk := func(v string) *http.Response {
		r := &http.Response{Header: http.Header{}}
		if v != "" {
			r.Header.Set("X-Cache", v)
		}
		return r
	}
	cases := []struct {
		resp *http.Response
		want bool
	}{
		{nil, false},
		{mk(""), false},
		{mk("miss"), false},
		{mk("hit"), true},
		{mk("HIT"), true},
	}
	for _, c := range cases {
		if got := isCachedResponse(c.resp); got != c.want {
			t.Errorf("isCachedResponse(%v) = %v, want %v", c.resp, got, c.want)
		}
	}
}

func TestSupportsPromptCacheOptions(t *testing.T) {
	cases := map[string]bool{
		"gpt-5.6-sol":   true,
		"gpt-5.6":       true,
		"gpt-6.1-terra": true,
		"gpt-6.2-sol":   true,
		"gpt-6":         true,
		"gpt-10.0-x":    true,
		// Answered with 400 "prompt_cache_options is not supported on this model".
		"gpt-5.5":                false,
		"gpt-5.4-mini":           false,
		"gpt-5-nano":             false,
		"gpt-4o-mini":            false,
		"gpt-4.1":                false,
		"o3":                     false,
		"text-embedding-3-small": false,
	}
	for model, want := range cases {
		if got := supportsPromptCacheOptions(model); got != want {
			t.Errorf("supportsPromptCacheOptions(%q) = %v, want %v", model, got, want)
		}
	}
}

func TestLLMProxyLowerWrapperPromptCacheOptions(t *testing.T) {
	cases := []struct {
		model string
		want  bool
	}{
		{"openai/gpt-6.2-sol", true},
		{"openai/gpt-5.5", false},
		// Only OpenAI takes the option, not an OpenAI model behind another upstream.
		{"openrouter/openai/gpt-6.2-sol", false},
		{"deepseek/deepseek-v4-pro", false},
	}
	for _, tc := range cases {
		t.Run(tc.model, func(t *testing.T) {
			var body map[string]any
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Fatalf("decode request: %v", err)
				}
				w.Header().Set("Content-Type", "application/json")
				fmt.Fprint(w, `{"id":"x","object":"chat.completion","model":"m","choices":[{"index":0,"message":{"role":"assistant","content":"OK"},"finish_reason":"stop"}]}`)
			}))
			defer server.Close()
			t.Setenv(llmProxyURLEnvVar, server.URL+"/v1")

			if _, _, err := LLMProxyLowerWrapper("hi", false, tc.model); err != nil {
				t.Fatalf("LLMProxyLowerWrapper: %v", err)
			}
			opts, present := body["prompt_cache_options"]
			if present != tc.want {
				t.Fatalf("prompt_cache_options present = %v, want %v (body %v)", present, tc.want, body)
			}
			if tc.want {
				if mode := opts.(map[string]any)["mode"]; mode != "explicit" {
					t.Errorf("mode = %v, want explicit", mode)
				}
			}
		})
	}
}
