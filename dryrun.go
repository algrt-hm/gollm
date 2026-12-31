package main

import (
	"fmt"
	"os"
	"strings"
)

// A dry run (--dry-run) does everything a run does before it calls a model:
// it parses the arguments, reads piped input, checks LLM Proxy's health,
// applies the -m models and checks the API keys, exiting just as the run
// would if one of those fails. Then it prints what it would send, and where,
// instead of sending it. The proxy health check is the only request it makes,
// because that check decides the route. The functions here build the text and
// send nothing.

// directAPI describes how gollm reaches a provider without LLM Proxy: the
// API's name, the variable that holds its key, and whether -t is sent there
// (only the OpenAI-protocol clients send reasoning_effort)
type directAPI struct {
	name        string
	keyEnvVar   string
	sendsEffort bool
}

var directAPIs = map[Provider]directAPI{
	ProviderChatGPT:    {"OpenAI API", chatGPTApiKey, true},
	ProviderClaude:     {"Anthropic API", claudeApiKey, false},
	ProviderGemini:     {"Gemini API", geminiApiKey, false},
	ProviderCerebras:   {"Cerebras API", cerebrasApiKey, true},
	ProviderPerplexity: {"Perplexity API", perplexityApiKey, false},
	ProviderDeepseek:   {"DeepSeek API", deepseekApiKey, true},
	ProviderMoonshot:   {"Moonshot API", moonshotApiKey, true},
}

const dryRunHeading = "Dry run: nothing will be sent.\n\n"

// customModelDeferred reports whether a dry run against OPENAI_BASE_URL has
// no model to name: with neither -m nor OPENAI_MODEL a run asks the
// endpoint's /models, which a dry run does not do
func customModelDeferred(o optionsStruct) bool {
	return o.dryRun && o.customOpenAIEndpoint && len(o.modelOverrides) == 0 && getOpenAIModel() == ""
}

// customEndpointAuth says what credentials go to OPENAI_BASE_URL
func customEndpointAuth() string {
	if key := getOpenAICustomAPIKey(); key != "" {
		return "Bearer token from " + openAICustomAPIKeyEnvVar + " " + maskAPIKey(key)
	}
	return "no API key"
}

// dryRunRoute says how the run's requests would travel. Its order matches the
// proxy decision in main(): OPENAI_BASE_URL first, then -b, then the health check.
func dryRunRoute(o optionsStruct) string {
	switch {
	case o.customOpenAIEndpoint:
		return fmt.Sprintf("the %s endpoint %s (streamed, with an X-Session-Id header; %s)",
			openAIBaseURLEnvVar, getOpenAIBaseURL(), customEndpointAuth())
	case o.useLLMProxy:
		return fmt.Sprintf("LLM Proxy at %s (it answered its health check)", getLLMProxyURL())
	case o.bypassLLMProxy:
		return "direct to each provider's API (-b bypasses LLM Proxy)"
	case os.Getenv(llmProxyURLEnvVar) != "":
		return fmt.Sprintf("direct to each provider's API (LLM Proxy at %s is not answering)", getLLMProxyURL())
	default:
		return "direct to each provider's API (" + llmProxyURLEnvVar + " is not set)"
	}
}

// dryRunModel describes one model the run would call: the model name it would
// send and, for a direct call, which API and key it would use
func dryRunModel(o optionsStruct, p Provider, model string) string {
	switch {
	case o.customOpenAIEndpoint:
		if customModelDeferred(o) {
			return fmt.Sprintf("- whichever model %s/models lists, if it lists exactly one (a dry run does not ask)", getOpenAIBaseURL())
		}
		return "- " + model
	case o.useLLMProxy:
		// a pass-through model already carries its prefix, which proxyModelName keeps
		return fmt.Sprintf("- %s: %s", p, proxyModelName(p, model))
	}
	// without the proxy every model is one gollm has a client for:
	// requireProxyForPassthrough has already refused any pass-through model
	api := directAPIs[p]
	notes := []string{api.name, api.keyEnvVar}
	if os.Getenv(api.keyEnvVar) == "" {
		// a batch run has already exited over this; an interactive chat would fail on its first message
		notes[1] += " is not set"
	}
	if o.reasoningEffort != "" && !api.sendsEffort {
		notes = append(notes, "-t is not sent")
	}
	return fmt.Sprintf("- %s: %s (%s)", p, model, strings.Join(notes, ", "))
}

// dryRunPrompt describes the prompt: its first line, cut short, and its size
func dryRunPrompt(prompt string) string {
	if prompt == "" {
		return "none given, so gollm would ask for one on the terminal"
	}
	const maxPreview = 60
	first, _, more := strings.Cut(prompt, "\n")
	if r := []rune(first); len(r) > maxPreview {
		first, more = string(r[:maxPreview]), true
	}
	if more {
		first += "…"
	}
	return fmt.Sprintf("%q (%s, %s)", first,
		plural(len([]rune(prompt)), "character"), plural(strings.Count(prompt, "\n")+1, "line"))
}

func plural(n int, word string) string {
	if n == 1 {
		return fmt.Sprintf("1 %s", word)
	}
	return fmt.Sprintf("%d %ss", n, word)
}

func joinProviders(ps []Provider) string {
	names := make([]string, len(ps))
	for i, p := range ps {
		names[i] = string(p)
	}
	return strings.Join(names, ", ")
}

// dryRunPlan is what a dry run prints in place of calling the models. o is as
// prepareModels left it, and skipped holds the providers it switched off
// because they have no API key.
func dryRunPlan(o optionsStruct, skipped []Provider) string {
	var b strings.Builder
	b.WriteString(dryRunHeading)
	fmt.Fprintf(&b, "Prompt: %s\n", dryRunPrompt(o.promptText))
	fmt.Fprintf(&b, "Route: %s\n", dryRunRoute(o))
	if o.reasoningEffort != "" {
		fmt.Fprintf(&b, "Reasoning effort: %s\n", o.reasoningEffort)
	}
	if o.rawMode {
		b.WriteString("Output: raw, the response text only as plain markdown\n")
	} else {
		b.WriteString("Output: rendered markdown under a header for each model\n")
	}
	if n := o.modelCount(); n == 1 {
		b.WriteString("Model:\n")
	} else {
		fmt.Fprintf(&b, "Models (%d, called at the same time):\n", n)
	}
	for _, p := range o.selectedProviders() {
		b.WriteString(dryRunModel(o, p, getDefaultModel(p)) + "\n")
	}
	for _, m := range o.passthroughModels {
		b.WriteString(dryRunModel(o, passthroughProvider(m), m) + "\n")
	}
	if len(skipped) > 0 {
		fmt.Fprintf(&b, "Skipped (no API key set): %s\n", joinProviders(skipped))
	}
	return b.String()
}

// dryRunInteractivePlan is what a dry run prints in place of starting a chat
// on provider p with model, as startInteractive chose them
func dryRunInteractivePlan(o optionsStruct, p Provider, model string) string {
	var b strings.Builder
	b.WriteString(dryRunHeading)
	b.WriteString("Mode: interactive chat (not started)\n")
	if prompt := strings.TrimSpace(o.promptText); prompt != "" {
		fmt.Fprintf(&b, "First message: %s\n", dryRunPrompt(prompt))
	}
	fmt.Fprintf(&b, "Route: %s\n", dryRunRoute(o))
	if o.reasoningEffort != "" {
		// the chat starts at the model's default instead when it does not take the -t level
		state := &SessionState{Provider: p, CurrentModel: model, ProxyMode: o.useLLMProxy, Thinking: o.reasoningEffort}
		if o.customOpenAIEndpoint {
			state.CustomEndpoint = getOpenAIBaseURL()
		}
		if dropInvalidThinking(state) == "" {
			fmt.Fprintf(&b, "Reasoning effort: %s\n", o.reasoningEffort)
		} else {
			fmt.Fprintf(&b, "Reasoning effort: %s (-t %s cannot be used here)\n", thinkingDefault, o.reasoningEffort)
		}
	}
	b.WriteString("Model:\n" + dryRunModel(o, p, model) + "\n")
	return b.String()
}

// dryRunListPlan says where -lg (Gemini), -lo (ChatGPT) or -la (Claude) would
// get its list of models. Those lists never go through LLM Proxy.
func dryRunListPlan(p Provider) string {
	if p == ProviderChatGPT && hasCustomOpenAIBaseURL() {
		return fmt.Sprintf("%sWould list the models at %s/models (%s)\n", dryRunHeading, getOpenAIBaseURL(), customEndpointAuth())
	}
	api := directAPIs[p]
	key := api.keyEnvVar
	if os.Getenv(key) == "" {
		key += " is not set, so this would fail"
	}
	return fmt.Sprintf("%sWould list the models the %s offers (%s)\n", dryRunHeading, api.name, key)
}
