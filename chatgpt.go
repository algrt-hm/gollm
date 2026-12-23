package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/openai/openai-go/v2"
	"github.com/openai/openai-go/v2/option"
	"github.com/openai/openai-go/v2/shared"
)

const openAIBaseURLEnvVar = "OPENAI_BASE_URL"
const openAIModelEnvVar = "OPENAI_MODEL"
const openAICustomAPIKeyEnvVar = "OPENAI_CUSTOM_API_KEY"

func getOpenAIBaseURL() string {
	return strings.TrimSpace(os.Getenv(openAIBaseURLEnvVar))
}

func hasCustomOpenAIBaseURL() bool {
	return getOpenAIBaseURL() != ""
}

func getOpenAIModel() string {
	return strings.TrimSpace(os.Getenv(openAIModelEnvVar))
}

func getOpenAICustomAPIKey() string {
	return strings.TrimSpace(os.Getenv(openAICustomAPIKeyEnvVar))
}

// newSessionID returns a unique session identifier sent as X-Session-Id to
// custom OpenAI-compatible endpoints to aid server-side request correlation.
func newSessionID() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("gollm-%x", time.Now().UnixNano())
	}
	return "gollm-" + hex.EncodeToString(b[:])
}

// newOpenAIClient returns an OpenAI SDK client. When OPENAI_BASE_URL is set it
// targets that endpoint and never forwards OPENAI_API_KEY (preventing accidental
// credential leakage to local/third-party endpoints); set OPENAI_CUSTOM_API_KEY
// if the custom endpoint requires authentication. opts are added to each request, but
// not to a custom endpoint's, which may refuse what only OpenAI knows.
func newOpenAIClient(opts ...option.RequestOption) openai.Client {
	if baseURL := getOpenAIBaseURL(); baseURL != "" {
		apiKey := getOpenAICustomAPIKey()
		if apiKey == "" {
			apiKey = "not-needed"
		}
		return openai.NewClient(option.WithAPIKey(apiKey), option.WithBaseURL(baseURL))
	}
	return openai.NewClient(append(opts, option.WithAPIKey(GetChatGPTAPIKeyOrBail()))...)
}

// FetchOpenAIModelIDs returns the sorted list of model IDs reported by the
// OpenAI (or OPENAI_BASE_URL) /models endpoint.
func FetchOpenAIModelIDs() ([]string, error) {
	client := newOpenAIClient()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	resp, err := client.Models.List(ctx)
	if err != nil {
		return nil, err
	}

	ids := make([]string, 0, len(resp.Data))
	for _, model := range resp.Data {
		ids = append(ids, model.ID)
	}
	sort.Strings(ids)
	return ids, nil
}

// resolveCustomOpenAIModel determines which model to send when OPENAI_BASE_URL
// is set: explicit -m wins, then OPENAI_MODEL, then auto-selecting if the
// endpoint advertises a single model on /models.
func resolveCustomOpenAIModel(explicitModel string, fetchModels func() ([]string, error)) (string, error) {
	if m := strings.TrimSpace(explicitModel); m != "" {
		return m, nil
	}
	if m := getOpenAIModel(); m != "" {
		return m, nil
	}
	if fetchModels != nil {
		if ids, err := fetchModels(); err == nil {
			if len(ids) == 1 {
				return ids[0], nil
			}
			if len(ids) > 1 {
				var sb strings.Builder
				fmt.Fprintf(&sb, "%s is set, but no model was specified (pass -m <model> or set %s).\nAvailable models at %s:\n",
					openAIBaseURLEnvVar, openAIModelEnvVar, getOpenAIBaseURL())
				for _, id := range ids {
					fmt.Fprintf(&sb, "- %s\n", id)
				}
				return "", fmt.Errorf("%s", strings.TrimRight(sb.String(), "\n"))
			}
		}
	}
	return "", fmt.Errorf("%s is set, but no model was specified — pass -m <model> or set %s (run gollm -lo to list models)",
		openAIBaseURLEnvVar, openAIModelEnvVar)
}

func ListOpenAIModels() string {
	client := newOpenAIClient()

	// context.TODO() is appropriate for simple short-lived API calls
	// where e.g. no timeout is needed
	resp, err := client.Models.List(context.TODO())

	if err != nil {
		Fatalf("Error listing models: %v", err)
	}

	// Sort models by creation timestamp (descending), breaking ties alphabetically by ID
	sort.SliceStable(resp.Data, func(i, j int) bool {
		if resp.Data[i].Created != resp.Data[j].Created {
			return resp.Data[i].Created > resp.Data[j].Created
		}
		return resp.Data[i].ID < resp.Data[j].ID
	})

	// strings.Builder is an efficient way to build strings incrementally
	// It minimizes memory copying and is more efficient than string concatenation
	// The zero value is ready to use; no initialization needed
	var builder strings.Builder
	if baseURL := getOpenAIBaseURL(); baseURL != "" {
		builder.WriteString(fmt.Sprintf("Available models at %s:\n", baseURL))
	} else {
		builder.WriteString("Available OpenAI Models:\n")
	}
	for _, model := range resp.Data {
		// Convert Unix timestamp to a readable time format
		createdTime := time.Unix(int64(model.Created), 0).Format(time.RFC1123)
		// Only print Owned by: if not "system"
		if model.OwnedBy != "system" {
			builder.WriteString(fmt.Sprintf("- %s: Owned by: %s, Created: %s\n", model.ID, model.OwnedBy, createdTime))
		} else {
			builder.WriteString(fmt.Sprintf("- %s: Created: %s\n", model.ID, createdTime))
		}
	}
	return builder.String()
}

func ChatGPTGenChatCompletionMock() *openai.ChatCompletion {
	return &openai.ChatCompletion{
		ID:      "chatcmpl-mock-123",
		Object:  "chat.completion",
		Created: 1677652288, // Example timestamp
		Model:   openai.ChatModelGPT4o,
		Choices: []openai.ChatCompletionChoice{
			{
				Index: 0,
				Message: openai.ChatCompletionMessage{
					Role:    "assistant",
					Content: "This is a mocked ChatGPT response.",
				},
				FinishReason: "stop",
			},
			{
				Index: 1,
				Message: openai.ChatCompletionMessage{
					Role:    "assistant",
					Content: "This is another mocked ChatGPT response.",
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

// streamChatCompletion calls Chat Completions with SSE streaming, for interactive
// chat and so that custom OpenAI-compatible servers flush tokens incrementally
// rather than buffering the whole response. onText (nil for none) gets the first
// choice's text so far whenever there is more, and the citations seen so far, which
// are also returned. It tolerates partial/non-standard chunks (such as queue
// status or reasoning-only deltas without id/model fields).
func streamChatCompletion(client openai.Client, messages []openai.ChatCompletionMessageParamUnion, model string, sessionID string, onText func(string, []string)) (*openai.ChatCompletion, []string, error) {
	var reqOpts []option.RequestOption
	if sessionID != "" {
		reqOpts = append(reqOpts, option.WithHeader("X-Session-Id", sessionID))
	}

	stream := client.Chat.Completions.NewStreaming(context.TODO(), openai.ChatCompletionNewParams{
		Messages:        messages,
		Model:           model,
		ReasoningEffort: shared.ReasoningEffort(reasoningEffort),
		StreamOptions: openai.ChatCompletionStreamOptionsParam{
			IncludeUsage: openai.Bool(true),
		},
	}, reqOpts...)
	defer stream.Close()

	var respModel string
	var usage openai.CompletionUsage
	var contents []*strings.Builder
	var finishReasons []string
	var citations []string

	for stream.Next() {
		chunk := stream.Current()
		if chunk.Model != "" {
			respModel = chunk.Model
		}
		if chunk.Usage.TotalTokens > 0 {
			usage = chunk.Usage
		}
		if c := extractCitations(chunk.JSON.ExtraFields); len(c) > 0 {
			citations = c
		}
		for _, ch := range chunk.Choices {
			idx := int(ch.Index)
			if idx < 0 {
				continue
			}
			for len(contents) <= idx {
				contents = append(contents, &strings.Builder{})
				finishReasons = append(finishReasons, "")
			}
			if ch.Delta.Content != "" {
				contents[idx].WriteString(ch.Delta.Content)
				if idx == 0 && onText != nil {
					onText(contents[0].String(), citations)
				}
			}
			if ch.FinishReason != "" {
				finishReasons[idx] = ch.FinishReason
			}
		}
	}

	if err := stream.Err(); err != nil {
		return nil, nil, fmt.Errorf("API error: %w", err)
	}

	if respModel == "" {
		respModel = model
	}

	choices := make([]openai.ChatCompletionChoice, len(contents))
	for i, sb := range contents {
		choices[i] = openai.ChatCompletionChoice{
			Index: int64(i),
			Message: openai.ChatCompletionMessage{
				Role:    "assistant",
				Content: sb.String(),
			},
			FinishReason: finishReasons[i],
		}
	}

	return &openai.ChatCompletion{
		Model:   respModel,
		Choices: choices,
		Usage:   usage,
	}, citations, nil
}

// completeChat is streamChatCompletion without the streaming
func completeChat(client openai.Client, messages []openai.ChatCompletionMessageParamUnion, model string, sessionID string) (*openai.ChatCompletion, error) {
	var reqOpts []option.RequestOption
	if sessionID != "" {
		reqOpts = append(reqOpts, option.WithHeader("X-Session-Id", sessionID))
	}
	completion, err := client.Chat.Completions.New(context.TODO(), openai.ChatCompletionNewParams{
		Messages:        messages,
		Model:           model,
		ReasoningEffort: shared.ReasoningEffort(reasoningEffort),
	}, reqOpts...)
	if err != nil {
		return nil, fmt.Errorf("API error: %w", err)
	}
	return completion, nil
}

// gptVersionRe matches gpt-<major>[.<minor>] at the start of an OpenAI model id.
var gptVersionRe = regexp.MustCompile(`^gpt-(\d+)(?:\.(\d+))?(?:-|$)`)

// supportsPromptCacheOptions reports whether an OpenAI model takes
// prompt_cache_options: GPT-5.6 and later. Older models answer 400
// "prompt_cache_options is not supported on this model".
func supportsPromptCacheOptions(model string) bool {
	m := gptVersionRe.FindStringSubmatch(model)
	if m == nil {
		return false
	}
	major, _ := strconv.Atoi(m[1])
	minor := 0
	if m[2] != "" {
		minor, _ = strconv.Atoi(m[2])
	}
	return major > 5 || (major == 5 && minor >= 6)
}

// promptCacheOptions says whether OpenAI should write the prompt to its cache. By
// default ("implicit") GPT-5.6 and later write every prompt of 1,024+ tokens, at
// 1.25x the input rate, for 30 minutes, and a later request that starts with the same
// text reads it at a tenth of the rate. That pays in a chat, which resends its history
// with each message. A prompt sent alone (a commit message for a fresh diff) is rarely
// read back, so it asks for "explicit", which caches only up to breakpoints the
// request marks, and this marks none. Both are said outright, as only gollm knows
// which it is: llm-proxy may apply a default of its own to requests that don't say.
func promptCacheOptions(model string, resent bool) []option.RequestOption {
	if !supportsPromptCacheOptions(model) {
		return nil
	}
	mode := "explicit"
	if resent {
		mode = "implicit"
	}
	return []option.RequestOption{option.WithJSONSet("prompt_cache_options", map[string]string{"mode": mode})}
}

// proxyCacheOptions is promptCacheOptions for a model named as llm-proxy takes it.
// Only OpenAI itself takes the option; the proxy passes it through.
func proxyCacheOptions(model string, resent bool) []option.RequestOption {
	upstream, ok := strings.CutPrefix(model, "openai/")
	if !ok {
		return nil
	}
	return promptCacheOptions(upstream, resent)
}

func ChatGPTLowerWrapper(promptText string, mock bool) (*openai.ChatCompletion, error) {
	if mock {
		return ChatGPTGenChatCompletionMock(), nil
	}

	client := newOpenAIClient()
	messages := []openai.ChatCompletionMessageParamUnion{
		openai.UserMessage(promptText),
	}
	if hasCustomOpenAIBaseURL() {
		completion, _, err := streamChatCompletion(client, messages, string(DefaultModels.ChatGPT), newSessionID(), nil)
		return completion, err
	}

	chatCompletion, err := client.Chat.Completions.New(context.TODO(), openai.ChatCompletionNewParams{
		Messages:        messages,
		Model:           DefaultModels.ChatGPT,
		ReasoningEffort: shared.ReasoningEffort(reasoningEffort),
	}, promptCacheOptions(string(DefaultModels.ChatGPT), false)...)

	if err != nil {
		return nil, fmt.Errorf("API error: %w", err)
	}

	return chatCompletion, nil
}

// chatGPTChat handles interactive chat with conversation history
func chatGPTChat(history []ChatMessage, userInput string, model string, sessionID string, onText func(string)) (chatReply, error) {
	if !hasCustomOpenAIBaseURL() {
		sessionID = "" // only custom endpoints are sent one
	} else if sessionID == "" {
		sessionID = newSessionID()
	}
	reply, _, err := openAIChat(newOpenAIClient(promptCacheOptions(model, chatResends)...), history, userInput, model, sessionID, onCitedText(onText, false))
	return reply, err
}

func ChatGPTWrapper(promptText string, mock bool, raw bool) (string, error) {
	fromTime := time.Now()

	c, err := ChatGPTLowerWrapper(promptText, mock)
	if err != nil {
		return "", err
	}

	duration := time.Since(fromTime)

	// Use the finish reason from the first choice as representative
	finishReason := "N/A"
	if len(c.Choices) > 0 {
		finishReason = string(c.Choices[0].FinishReason) // Convert FinishReason type to string
	}

	var contentBuilder strings.Builder
	firstFinishReason := finishReason // Store the first reason for comparison
	for i, choice := range c.Choices {
		if i > 0 {
			contentBuilder.WriteString("\n---\n") // Add separator for multiple choices
		}
		contentBuilder.WriteString(choice.Message.Content)

		// Check if finish reason is different from the first one
		currentFinishReason := string(choice.FinishReason)
		if currentFinishReason != firstFinishReason {
			// Append if different and not already added (to avoid duplicates if many differ)
			if !strings.Contains(finishReason, currentFinishReason) {
				finishReason += ", " + currentFinishReason
			}
		}
	}

	if raw {
		return contentBuilder.String(), nil
	}

	// Update status string *after* the loop in case finishReason was modified
	status := fmt.Sprintf("Model: %s, %d tokens used%s, duration: %.3f seconds", c.Model, c.Usage.TotalTokens, finishedDueTo(finishReason), duration.Seconds())
	header := "ChatGPT"
	if baseURL := getOpenAIBaseURL(); baseURL != "" {
		header = "OpenAI-compatible"
		status += fmt.Sprintf(" (via %s)", baseURL)
	}

	return fmt.Sprintf("# %s\n\n%s\n\n%s\n\n", header, status, contentBuilder.String()), nil
}
