package main

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/anthropics/anthropic-sdk-go"
	"github.com/anthropics/anthropic-sdk-go/option"
)

// ClaudeResponse holds the accumulated response from streaming
type ClaudeResponse struct {
	Content      string
	Model        string
	StopReason   string
	InputTokens  int64
	OutputTokens int64
}

// ListAnthropicModels will list Anthropic models which are available
func ListAnthropicModels() string {
	var builder strings.Builder

	// --- Get API Key ---
	apiKey := GetClaudeAPIKeyOrBail()

	// --- Set up the Anthropic client ---
	client := anthropic.NewClient(option.WithAPIKey(apiKey))

	// List models using the API
	ctx := context.Background()
	resp, err := client.Models.List(ctx, anthropic.ModelListParams{})

	if err != nil {
		Fatalf("Error listing Anthropic models: %v", err)
	}

	builder.WriteString("Available Anthropic Models:\n")
	for _, model := range resp.Data {
		// Format output with model ID and creation date if available
		builder.WriteString(fmt.Sprintf("- %s", model.ID))
		if model.DisplayName != "" {
			builder.WriteString(fmt.Sprintf(" (%s)", model.DisplayName))
		}
		if !model.CreatedAt.IsZero() {
			builder.WriteString(fmt.Sprintf(", Created: %s", model.CreatedAt.Format("2006-01-02")))
		}
		builder.WriteString("\n")
	}

	return builder.String()
}

// claudeMaxTokens returns a max_tokens value within the model's output limit,
// since the API rejects requests that exceed it (haiku 4.5 caps at 64K;
// current sonnet/opus models support 128K, which requires streaming — which we use)
func claudeMaxTokens(model string) int64 {
	if strings.Contains(model, "haiku") {
		return 64000
	}
	return 128000
}

func ClaudeGenChatCompletionMock() *ClaudeResponse {
	return &ClaudeResponse{
		Content:      "This is a mocked Claude response.",
		Model:        DefaultModels.Claude,
		StopReason:   "end_turn",
		InputTokens:  10,
		OutputTokens: 5,
	}
}

func ClaudeLowerWrapper(promptText string, mock bool) (*ClaudeResponse, error) {
	if mock {
		return ClaudeGenChatCompletionMock(), nil
	}

	client := anthropic.NewClient(option.WithAPIKey(GetClaudeAPIKeyOrBail()))

	// Use streaming API
	stream := client.Messages.NewStreaming(context.TODO(), anthropic.MessageNewParams{
		Model:     anthropic.Model(DefaultModels.Claude),
		MaxTokens: claudeMaxTokens(DefaultModels.Claude),
		Messages: []anthropic.MessageParam{
			anthropic.NewUserMessage(anthropic.NewTextBlock(promptText)),
		},
	})
	defer stream.Close()

	response := &ClaudeResponse{
		Model: DefaultModels.Claude,
	}
	var contentBuilder strings.Builder

	// Process streaming events
	for stream.Next() {
		event := stream.Current()

		switch event.Type {
		case "message_start":
			// Initial message with model info
			msg := event.AsMessageStart()
			response.Model = string(msg.Message.Model)
			response.InputTokens = msg.Message.Usage.InputTokens

		case "content_block_delta":
			// Text content delta
			delta := event.AsContentBlockDelta()
			if delta.Delta.Type == "text_delta" {
				contentBuilder.WriteString(delta.Delta.Text)
			}

		case "message_delta":
			// Final message info with stop reason and output tokens
			msgDelta := event.AsMessageDelta()
			response.StopReason = string(msgDelta.Delta.StopReason)
			response.OutputTokens = msgDelta.Usage.OutputTokens
		}
	}

	if err := stream.Err(); err != nil {
		return nil, fmt.Errorf("streaming error: %w", err)
	}

	response.Content = contentBuilder.String()
	return response, nil
}

// claudeChat handles interactive chat with conversation history
func claudeChat(history []ChatMessage, userInput string, model string, onText func(string)) (chatReply, error) {
	client := anthropic.NewClient(option.WithAPIKey(GetClaudeAPIKeyOrBail()))

	// Build messages array from history
	var messages []anthropic.MessageParam
	for _, msg := range history {
		if msg.Role == "user" {
			messages = append(messages, anthropic.NewUserMessage(anthropic.NewTextBlock(msg.Content)))
		} else {
			messages = append(messages, anthropic.NewAssistantMessage(anthropic.NewTextBlock(msg.Content)))
		}
	}
	// Add current user message
	messages = append(messages, anthropic.NewUserMessage(anthropic.NewTextBlock(userInput)))

	// Use streaming API
	stream := client.Messages.NewStreaming(context.TODO(), anthropic.MessageNewParams{
		Model:     anthropic.Model(model),
		MaxTokens: claudeMaxTokens(model),
		Messages:  messages,
	})
	defer stream.Close()

	var contentBuilder strings.Builder
	var inputTokens, cachedTokens, outputTokens int64

	// Process streaming events
	for stream.Next() {
		event := stream.Current()
		switch event.Type {
		case "message_start":
			usage := event.AsMessageStart().Message.Usage
			cachedTokens = usage.CacheReadInputTokens
			inputTokens = usage.InputTokens + usage.CacheReadInputTokens + usage.CacheCreationInputTokens
		case "content_block_delta":
			delta := event.AsContentBlockDelta()
			if delta.Delta.Type == "text_delta" {
				contentBuilder.WriteString(delta.Delta.Text)
				onText(contentBuilder.String())
			}
		case "message_delta":
			outputTokens = event.AsMessageDelta().Usage.OutputTokens
		}
	}

	if err := stream.Err(); err != nil {
		return chatReply{}, fmt.Errorf("streaming error: %w", err)
	}

	return chatReply{Text: contentBuilder.String(), In: inputTokens, Cached: cachedTokens, Out: outputTokens}, nil
}

// ClaudeWrapper is the top-level function for Claude
func ClaudeWrapper(promptText string, mock bool, raw bool) (string, error) {
	fromTime := time.Now()

	r, err := ClaudeLowerWrapper(promptText, mock)
	if err != nil {
		return "", err
	}

	duration := time.Since(fromTime)

	totalTokens := r.InputTokens + r.OutputTokens

	if raw {
		return r.Content, nil
	}

	status := fmt.Sprintf("Model: %s, %d tokens used%s, duration: %.3f seconds", r.Model, totalTokens, finishedDueTo(string(r.StopReason)), duration.Seconds())

	return fmt.Sprintf("# Claude\n\n%s\n\n%s\n\n", status, r.Content), nil
}
