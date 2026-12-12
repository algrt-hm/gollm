package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/openai/openai-go/v2"
	"github.com/openai/openai-go/v2/option"
	"github.com/openai/openai-go/v2/shared"
)

const llmProxyURLEnvVar = "LLM_PROXY_URL"

// providerProxyPrefix maps each provider to its proxy model prefix
var providerProxyPrefix = map[Provider]string{
	ProviderChatGPT:    "openai",
	ProviderClaude:     "anthropic",
	ProviderGemini:     "gemini",
	ProviderCerebras:   "cerebras",
	ProviderPerplexity: "perplexity",
	ProviderDeepseek:   "deepseek",
}

// proxyModelName transforms a provider + model into a proxy-prefixed model name
// (provider/model; llm-proxy deprecated the older provider:model form). A provider
// gollm has no prefix for (a pass-through such as openrouter) already carries its
// prefix in the model, which is returned unchanged.
func proxyModelName(provider Provider, model string) string {
	prefix, ok := providerProxyPrefix[provider]
	if !ok {
		return model
	}
	return prefix + "/" + model
}

// CheckLLMProxyHealth checks if LLM_PROXY_URL is set and the proxy is healthy.
// Returns true only if the env var is set and the proxy responds 200 on /health.
func CheckLLMProxyHealth() bool {
	url := os.Getenv(llmProxyURLEnvVar)
	if url == "" {
		return false
	}

	baseURL := strings.TrimSuffix(url, "/v1")
	client := http.Client{
		Timeout: 500 * time.Millisecond,
	}

	resp, err := client.Get(baseURL + "/health")
	if err != nil {
		return false
	}
	defer resp.Body.Close()

	return resp.StatusCode == http.StatusOK
}

func getLLMProxyURL() string {
	url := os.Getenv(llmProxyURLEnvVar)
	if url == "" {
		return "http://localhost:8000/v1"
	}
	return url
}

func LLMProxyGenChatCompletionMock() *openai.ChatCompletion {
	return &openai.ChatCompletion{
		ID:      "llmproxy-mock-123",
		Object:  "chat.completion",
		Created: 1677652288,
		Model:   "openai/gpt-5.4",
		Choices: []openai.ChatCompletionChoice{
			{
				Index: 0,
				Message: openai.ChatCompletionMessage{
					Role:    "assistant",
					Content: "This is a mocked LLM Proxy response.",
				},
				FinishReason: "stop",
			},
		},
		Usage: openai.CompletionUsage{
			PromptTokens:     10,
			CompletionTokens: 5,
			TotalTokens:      15,
		},
	}
}

// isCachedResponse reports whether llm-proxy served the response from its
// cache, which it marks with an "x-cache: hit" header.
func isCachedResponse(resp *http.Response) bool {
	return resp != nil && strings.EqualFold(resp.Header.Get("X-Cache"), "hit")
}

// LLMProxyLowerWrapper sends a one-shot prompt through the proxy. It also
// reports whether the proxy answered from its cache.
func LLMProxyLowerWrapper(promptText string, mock bool, model string) (*openai.ChatCompletion, bool, error) {
	if mock {
		return LLMProxyGenChatCompletionMock(), false, nil
	}

	var httpResp *http.Response
	reqOpts := []option.RequestOption{option.WithResponseInto(&httpResp)}
	// Only OpenAI itself takes prompt_cache_options; the proxy passes it through.
	if upstream, ok := strings.CutPrefix(model, "openai/"); ok {
		reqOpts = append(reqOpts, oneShotCacheOptions(upstream)...)
	}
	client := openai.NewClient(option.WithAPIKey("not-needed"), option.WithBaseURL(getLLMProxyURL()))
	chatCompletion, err := client.Chat.Completions.New(context.TODO(), openai.ChatCompletionNewParams{
		Messages: []openai.ChatCompletionMessageParamUnion{
			openai.UserMessage(promptText),
		},
		Model:           model,
		ReasoningEffort: shared.ReasoningEffort(reasoningEffort),
	}, reqOpts...)

	if err != nil {
		return nil, false, fmt.Errorf("API error: %w", err)
	}

	return chatCompletion, isCachedResponse(httpResp), nil
}

// extractCitations pulls Perplexity's citations field out of an OpenAI-compatible
// response; the SDK has no field for it but keeps unknown fields in JSON.ExtraFields
func extractCitations(c *openai.ChatCompletion) []string {
	raw := c.JSON.ExtraFields["citations"].Raw()
	if raw == "" || raw == "null" {
		return nil
	}

	var citations []string
	if err := json.Unmarshal([]byte(raw), &citations); err != nil {
		return nil
	}
	return citations
}

// llmproxyChat handles interactive chat with conversation history
func llmproxyChat(history []ChatMessage, userInput string, model string, showCitations bool) (string, error) {
	client := openai.NewClient(option.WithAPIKey("not-needed"), option.WithBaseURL(getLLMProxyURL()))

	// Build messages array from history
	var messages []openai.ChatCompletionMessageParamUnion
	for _, msg := range history {
		if msg.Role == "user" {
			messages = append(messages, openai.UserMessage(msg.Content))
		} else {
			messages = append(messages, openai.AssistantMessage(msg.Content))
		}
	}
	// Add current user message
	messages = append(messages, openai.UserMessage(userInput))

	chatCompletion, err := client.Chat.Completions.New(context.TODO(), openai.ChatCompletionNewParams{
		Messages:        messages,
		Model:           model,
		ReasoningEffort: shared.ReasoningEffort(reasoningEffort),
	})

	if err != nil {
		return "", fmt.Errorf("API error: %w", err)
	}

	if len(chatCompletion.Choices) == 0 {
		return "", fmt.Errorf("no response from model")
	}

	// Citations come back only from Perplexity-backed models, whichever upstream
	// served them (perplexity/… or e.g. openrouter/perplexity/…), so look for them
	// on every response rather than by provider name
	content := chatCompletion.Choices[0].Message.Content
	if showCitations {
		content = appendCitations(content, extractCitations(chatCompletion))
	}

	return content, nil
}

// LLMProxyWrapperForProvider wraps a call through the proxy for a specific provider
func LLMProxyWrapperForProvider(providerName string, promptText string, model string, mock bool, raw bool) (string, error) {
	fromTime := time.Now()

	c, cached, err := LLMProxyLowerWrapper(promptText, mock, model)
	if err != nil {
		return "", err
	}

	duration := time.Since(fromTime)

	if len(c.Choices) == 0 {
		return "", fmt.Errorf("returned no choices")
	}

	// Like the direct Perplexity path, append citations to the displayed output.
	// They come back only from Perplexity-backed models, whichever upstream served
	// them (perplexity/… or e.g. openrouter/perplexity/…), so look on every response
	content := appendCitations(c.Choices[0].Message.Content, extractCitations(c))

	if raw {
		return content, nil
	}

	status := fmt.Sprintf("Model: %s, %d tokens used%s, duration: %.3f seconds", c.Model, c.Usage.TotalTokens, finishedDueTo(string(c.Choices[0].FinishReason)), duration.Seconds())
	if cached {
		status += " (via proxy, cached)"
	} else {
		status += " (via proxy)"
	}

	return fmt.Sprintf("# %s\n\n%s\n\n%s\n\n", providerName, status, content), nil
}
