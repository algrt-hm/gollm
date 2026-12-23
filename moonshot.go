package main

import (
	"context"
	"fmt"
	"time"

	"github.com/openai/openai-go/v2"
	"github.com/openai/openai-go/v2/option"
	"github.com/openai/openai-go/v2/shared"
)

// Moonshot AI (Kimi) API uses an OpenAI-compatible format.
// See https://platform.kimi.ai/docs/api/chat
const moonshotBaseURL = "https://api.moonshot.ai/v1"

func MoonshotGenChatCompletionMock() *openai.ChatCompletion {
	return &openai.ChatCompletion{
		ID:      "moonshot-mock-123",
		Object:  "chat.completion",
		Created: 1677652288,
		Model:   DefaultModels.Moonshot,
		Choices: []openai.ChatCompletionChoice{
			{
				Index: 0,
				Message: openai.ChatCompletionMessage{
					Role:    "assistant",
					Content: "This is a mocked Moonshot response.",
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

func MoonshotLowerWrapper(promptText string, mock bool) (*openai.ChatCompletion, error) {
	if mock {
		return MoonshotGenChatCompletionMock(), nil
	}

	client := openai.NewClient(option.WithAPIKey(GetMoonshotAPIKeyOrBail()), option.WithBaseURL(moonshotBaseURL))
	chatCompletion, err := client.Chat.Completions.New(context.TODO(), openai.ChatCompletionNewParams{
		Messages: []openai.ChatCompletionMessageParamUnion{
			openai.UserMessage(promptText),
		},
		Model:           DefaultModels.Moonshot,
		ReasoningEffort: shared.ReasoningEffort(reasoningEffort),
	})

	if err != nil {
		return nil, fmt.Errorf("API error: %w", err)
	}

	return chatCompletion, nil
}

// moonshotChat handles interactive chat with conversation history
func moonshotChat(history []ChatMessage, userInput string, model string, onText func(string)) (chatReply, error) {
	client := openai.NewClient(option.WithAPIKey(GetMoonshotAPIKeyOrBail()), option.WithBaseURL(moonshotBaseURL))
	reply, _, err := openAIChat(client, history, userInput, model, "", onCitedText(onText, false))
	return reply, err
}

// MoonshotWrapper is the top-level function for Moonshot
func MoonshotWrapper(promptText string, mock bool, raw bool) (string, error) {
	fromTime := time.Now()

	c, err := MoonshotLowerWrapper(promptText, mock)
	if err != nil {
		return "", err
	}

	duration := time.Since(fromTime)

	if len(c.Choices) == 0 {
		return "", fmt.Errorf("response contained no choices")
	}

	if raw {
		return c.Choices[0].Message.Content, nil
	}

	status := fmt.Sprintf("Model: %s, %d tokens used%s, duration: %.3f seconds", c.Model, c.Usage.TotalTokens, finishedDueTo(string(c.Choices[0].FinishReason)), duration.Seconds())

	return fmt.Sprintf("# Moonshot\n\n%s\n\n%s\n\n", status, c.Choices[0].Message.Content), nil
}
