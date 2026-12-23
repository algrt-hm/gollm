package main

import (
	"github.com/openai/openai-go/v2/shared"
)

// From Cerebras docs:
//
// See https://inference-docs.cerebras.ai/introduction
// https://inference-docs.cerebras.ai/models/overview
// https://inference-docs.cerebras.ai/api-reference/models/list-models
//
// Available models (from API, 2026-12-20): inkling-2-small, qwen-3.8-27b, gpt-oss-120b

const cerebrasModel = "inkling-2-small"

// Where we store default model info
var DefaultModels = struct {
	Perplexity string
	Gemini     string
	ChatGPT    shared.ChatModel
	Cerebras   string
	Claude     string
	Deepseek   string
	Moonshot   string
}{
	Perplexity: "sonar-pro",
	Gemini:     "models/gemini-3.1-pro-preview",
	ChatGPT:    "gpt-6.2-sol",
	Cerebras:   cerebrasModel,
	Claude:     "claude-opus-5-6",
	Deepseek:   "deepseek-v4-pro",
	Moonshot:   "kimi-k3.1-pro",
}

// AvailableModels lists models available for each provider in interactive mode
// (verified against each provider's models API / docs on 2026-07-21;
// gpt-6.2-sol and claude-opus-5-5 confirmed on the live model lists 2026-11-22;
// claude-opus-5-6 confirmed through LLM Proxy 2026-12-23;
// Cerebras models confirmed on the live API 2026-12-20, Moonshot's 2026-12-23)
var AvailableModels = struct {
	Claude     []string
	ChatGPT    []string
	Gemini     []string
	Cerebras   []string
	Perplexity []string
	Deepseek   []string
	Moonshot   []string
}{
	Claude: []string{
		"claude-opus-5-6",
		"claude-opus-5-5",
		"claude-opus-5",
		"claude-sonnet-5",
		"claude-sonnet-4-6",
		"claude-opus-4-8",
		"claude-opus-4-6",
		"claude-haiku-4-5",
	},
	ChatGPT: []string{
		"gpt-6.2-sol",
		"gpt-5.6-sol",
		"gpt-5.5",
		"gpt-5.4",
		"gpt-5.4-mini",
		"gpt-5.2",
		"gpt-4.1",
		"o3",
		"o4-mini",
	},
	Gemini: []string{
		"models/gemini-3.1-pro-preview",
		"models/gemini-3.5-flash",
		"models/gemini-3.1-flash-lite",
		"models/gemini-2.5-pro",
		"models/gemini-2.5-flash",
	},
	Cerebras: []string{
		"inkling-2-small",
		"qwen-3.8-27b",
		"gpt-oss-120b",
	},
	Perplexity: []string{
		"sonar-pro",
		"sonar",
		"sonar-reasoning-pro",
		"sonar-deep-research",
	},
	Deepseek: []string{
		"deepseek-v4-pro",
		"deepseek-v4-flash",
	},
	Moonshot: []string{
		"kimi-k3.1-pro",
		"kimi-k3.1-pro-highspeed",
		"kimi-k3",
	},
}
