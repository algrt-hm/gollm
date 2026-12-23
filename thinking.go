package main

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// thinkingDefault is what /thinking calls sending no reasoning_effort at all,
// which leaves the model at its own default level
const thinkingDefault = "default"

// ThinkingLevels lists the reasoning_effort values each model in AvailableModels
// accepts, lowest first ("none" turns thinking off). An empty list means the model
// has no levels to choose from; a model that is missing is one gollm knows nothing
// about. Gemini is left out because no route sends it a level (see thinkingBlocked).
//
// OpenAI, Cerebras, DeepSeek and Moonshot were each tried on the live chat
// completions APIs on 2026-12-23. OpenAI refuses "max" there, although models.dev
// lists it for the Sol models. DeepSeek and Moonshot accept every value, so theirs
// are the levels they document plus "none", which did turn thinking off. o3 and
// o4-mini have been withdrawn by OpenAI, so theirs, like Claude's and Perplexity's,
// come from documentation.
var ThinkingLevels = map[Provider]map[string][]string{
	ProviderClaude: {
		"claude-opus-5-6":   {"low", "medium", "high", "xhigh", "max"},
		"claude-opus-5-5":   {"low", "medium", "high", "xhigh", "max"},
		"claude-opus-5":     {"low", "medium", "high", "xhigh", "max"},
		"claude-sonnet-5":   {"low", "medium", "high", "xhigh", "max"},
		"claude-sonnet-4-6": {"low", "medium", "high", "max"},
		"claude-opus-4-8":   {"low", "medium", "high", "xhigh", "max"},
		"claude-opus-4-6":   {"low", "medium", "high", "max"},
		"claude-haiku-4-5":  {},
	},
	ProviderChatGPT: {
		"gpt-6.2-sol":  {"low", "medium", "high", "xhigh"},
		"gpt-5.6-sol":  {"none", "low", "medium", "high", "xhigh"},
		"gpt-5.5":      {"none", "low", "medium", "high", "xhigh"},
		"gpt-5.4":      {"none", "low", "medium", "high", "xhigh"},
		"gpt-5.4-mini": {"none", "low", "medium", "high", "xhigh"},
		"gpt-5.2":      {"none", "low", "medium", "high", "xhigh"},
		"gpt-4.1":      {},
		"o3":           {"low", "medium", "high"},
		"o4-mini":      {"low", "medium", "high"},
	},
	ProviderCerebras: {
		"inkling-2-small": {"none", "minimal", "low", "medium", "high", "xhigh", "max"},
		"qwen-3.8-27b":    {"none", "low", "medium", "high"},
		"gpt-oss-120b":    {"low", "medium", "high"},
	},
	ProviderPerplexity: {
		"sonar-pro":           {},
		"sonar":               {},
		"sonar-reasoning-pro": {"minimal", "low", "medium", "high"},
		"sonar-deep-research": {"minimal", "low", "medium", "high"},
	},
	ProviderDeepseek: {
		"deepseek-v4-pro":   {"none", "low", "high", "max"},
		"deepseek-v4-flash": {"none", "low", "high", "max"},
	},
	ProviderMoonshot: {
		"kimi-k3.1-pro":           {"none", "low", "high", "max"},
		"kimi-k3.1-pro-highspeed": {"none", "low", "high", "max"},
		"kimi-k3":                 {"none", "low", "high", "max"},
	},
}

// defaultLevels is the level each model works at when it is sent none. OpenAI's were
// read from its Responses API, which reports the level it used, on 2026-12-23; the
// rest are documented (Claude Code, which llm-proxy uses for Claude, has the same
// defaults as Anthropic's API for these models). Perplexity documents none, and o3 and
// o4-mini could not be checked, so they are left out.
var defaultLevels = map[string]string{
	"claude-opus-5-6":         "medium",
	"claude-opus-5-5":         "medium",
	"claude-opus-5":           "high",
	"claude-sonnet-5":         "high",
	"claude-sonnet-4-6":       "high",
	"claude-opus-4-8":         "high",
	"claude-opus-4-6":         "high",
	"gpt-6.2-sol":             "medium",
	"gpt-5.6-sol":             "medium",
	"gpt-5.5":                 "medium",
	"gpt-5.4":                 "none",
	"gpt-5.4-mini":            "none",
	"gpt-5.2":                 "none",
	"inkling-2-small":         "high",
	"qwen-3.8-27b":            "high",
	"gpt-oss-120b":            "medium",
	"deepseek-v4-pro":         "high",
	"deepseek-v4-flash":       "high",
	"kimi-k3.1-pro":           "max",
	"kimi-k3.1-pro-highspeed": "max",
	"kimi-k3":                 "max",
}

// thinkingLevels returns the levels to offer for the session's model, and whether
// they are known to be the ones it takes. A model gollm has no entry for (on a
// custom endpoint, passed through, or newer than the list) is offered every level.
func thinkingLevels(state *SessionState) (levels []string, known bool) {
	if state.CustomEndpoint == "" {
		if levels, ok := ThinkingLevels[state.Provider][state.CurrentModel]; ok {
			return levels, true
		}
	}
	return reasoningEfforts, false
}

// thinkingBlocked says why the session's model cannot be given a thinking level, or
// returns "" when it can: either nothing on the way to it sends one, or it has none
func thinkingBlocked(state *SessionState) string {
	if state.CustomEndpoint == "" {
		if state.Provider == ProviderGemini {
			return "gollm cannot set a thinking level for Gemini"
		}
		if api, ok := directAPIs[state.Provider]; ok && !state.ProxyMode && !api.sendsEffort {
			return fmt.Sprintf("gollm sends %s a thinking level only through LLM Proxy, which this session is not using", state.Provider)
		}
	}
	if levels, _ := thinkingLevels(state); len(levels) == 0 {
		return fmt.Sprintf("`%s` has no thinking levels to choose from", state.CurrentModel)
	}
	return ""
}

// thinkingName is the session's level as shown to the user
func thinkingName(state *SessionState) string {
	if state.Thinking == "" {
		return thinkingDefault
	}
	return state.Thinking
}

// thinkingShown is thinkingName with the level that "default" stands for, if known:
// "default (medium)"
func thinkingShown(state *SessionState) string {
	name := thinkingName(state)
	if name == thinkingDefault && state.CustomEndpoint == "" {
		if level := defaultLevels[state.CurrentModel]; level != "" {
			name += " (" + level + ")"
		}
	}
	return name
}

// dropInvalidThinking puts the session back to the model's default level when the
// one in force cannot be used with the current model, and returns a line saying so
// ("" when nothing changed). It runs at the start and after each switch of model.
func dropInvalidThinking(state *SessionState) string {
	if state.Thinking == "" {
		return ""
	}
	why := thinkingBlocked(state)
	if why == "" {
		levels, _ := thinkingLevels(state)
		if slices.Contains(levels, state.Thinking) {
			return ""
		}
		why = fmt.Sprintf("`%s` does not take `%s`", state.CurrentModel, state.Thinking)
	}
	state.Thinking = ""
	return fmt.Sprintf("*Thinking set to* `%s`: %s.", thinkingShown(state), why)
}

// switchedMessage adds the thinking level's fate to the message for a switch of
// model or provider: reset if the new model does not take it, otherwise kept
func switchedMessage(state *SessionState, msg string) string {
	if note := dropInvalidThinking(state); note != "" {
		return msg + "\n\n" + note
	}
	if state.Thinking != "" {
		return msg + fmt.Sprintf("\n\n*Thinking:* `%s`", state.Thinking)
	}
	return msg
}

// handleThinking runs /thinking: with no argument it lists the levels, otherwise
// it sets one by number or name
func handleThinking(arg string, state *SessionState) CommandResult {
	if why := thinkingBlocked(state); why != "" {
		return CommandResult{Action: ActionError, Message: "*Thinking cannot be changed here:* " + why + "."}
	}
	levels, known := thinkingLevels(state)
	choices := append([]string{thinkingDefault}, levels...)

	if arg == "" {
		var sb strings.Builder
		sb.WriteString(fmt.Sprintf("**Thinking levels** for `%s`:\n\n", state.CurrentModel))
		for i, c := range choices {
			marker := "  "
			if c == thinkingName(state) {
				marker = "→ "
			}
			label := "`" + c + "`"
			switch c {
			case thinkingDefault:
				label = "`" + thinkingShown(&SessionState{CurrentModel: state.CurrentModel, CustomEndpoint: state.CustomEndpoint}) + "`: no level is sent, so the model uses its own"
			case "none":
				label += " (thinking off)"
			}
			sb.WriteString(fmt.Sprintf("%s%d\\. %s\n", marker, i+1, label))
		}
		if !known {
			sb.WriteString("\n*gollm does not know which levels this model takes; one it does not will come back as an error.*\n")
		}
		sb.WriteString("\nUse `/thinking <number>` or `/thinking <level>` to change it (e.g., `/thinking 2`)")
		return CommandResult{Action: ActionThinking, Message: sb.String()}
	}

	choice := strings.ToLower(arg)
	if num, err := strconv.Atoi(arg); err == nil && num >= 1 && num <= len(choices) {
		choice = choices[num-1]
	}
	if !slices.Contains(choices, choice) {
		return CommandResult{
			Action:  ActionError,
			Message: fmt.Sprintf("*Invalid thinking level for `%s`.* Use 1-%d or one of: %s", state.CurrentModel, len(choices), strings.Join(choices, ", ")),
		}
	}
	state.Thinking = choice
	if choice == thinkingDefault {
		state.Thinking = ""
	}
	return CommandResult{Action: ActionThinking, Message: fmt.Sprintf("*Thinking set to:* `%s`", thinkingShown(state))}
}
