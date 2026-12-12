package main

import (
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/openai/openai-go/v2/shared"
)

// unknownFlag is the error for an option handleOpts has no case for. The retired
// logging flags say so: ignoring them silently would turn an old `gollm -rl 3`
// into the prompt "3" sent to every provider
func unknownFlag(arg string) error {
	switch arg {
	case "-l", "-rl":
		return fmt.Errorf("%s was removed: gollm keeps no log of its own, LLM Proxy traces every call it routes", arg)
	}
	return fmt.Errorf("unknown option %s (gollm -h lists them)", arg)
}

// providerFlag returns the use* flag in o for a provider gollm has a client for,
// or nil for any other provider (a pass-through such as openrouter). It is the one
// place the six flags are mapped to their providers.
func providerFlag(o *optionsStruct, p Provider) *bool {
	switch p {
	case ProviderChatGPT:
		return &o.useChatGPT
	case ProviderClaude:
		return &o.useClaude
	case ProviderGemini:
		return &o.useGemini
	case ProviderCerebras:
		return &o.useCerebras
	case ProviderPerplexity:
		return &o.usePerplexity
	case ProviderDeepseek:
		return &o.useDeepseek
	default:
		return nil
	}
}

// settleDefaultProvider finishes the choice handleOpts made for -i or -r with no
// model flag, once the proxy decision is known. handleOpts took the first
// provider in ProviderPreference with an API key; through the proxy no key is
// needed, so the proxy gets the top preference whichever keys are set.
func (o *optionsStruct) settleDefaultProvider() {
	if !o.providerDefaulted {
		return
	}
	if o.useLLMProxy {
		for _, p := range AllProviders {
			*providerFlag(o, p) = false
		}
		*providerFlag(o, ProviderPreference[0]) = true
	}
	if !o.interactive && !o.singleAction() {
		// interactive mode names its provider in the welcome header; raw mode
		// prints nothing else (and -h, -v, -t, -l* call no model, so no note)
		fmt.Fprintf(os.Stderr, "raw mode (-r) with no model selected: using %s\n", o.selectedProviders()[0])
	}
}

// selectedProviders returns the providers whose use* flag is set, in AllProviders order
func (o *optionsStruct) selectedProviders() []Provider {
	var out []Provider
	for _, p := range AllProviders {
		if *providerFlag(o, p) {
			out = append(out, p)
		}
	}
	return out
}

// modelCount is how many models a run would call: one per selected provider plus
// each pass-through model
func (o *optionsStruct) modelCount() int {
	return len(o.selectedProviders()) + len(o.passthroughModels)
}

// singleAction reports whether a flag that prints something and exits is set
// (-h, -v, -t, -lg, -lc, -la), so the run will call no model
func (o *optionsStruct) singleAction() bool {
	return o.printUsage || o.printVersion || o.printAPIKeys || o.listGeminiModels || o.listOpenAIModels || o.listAnthropicModels
}

// reasoningEfforts are the values -e accepts
var reasoningEfforts = []string{"none", "minimal", "low", "medium", "high", "xhigh"}

func handleOpts(argv []string, argc int) (optionsStruct, error) {
	var opts optionsStruct

	opts.useGemini, opts.usePerplexity, opts.useChatGPT, opts.useCerebras, opts.useClaude, opts.useDeepseek = false, false, false, false, false, false
	opts.customOpenAIEndpoint = hasCustomOpenAIBaseURL()

	// index of the argument consumed as the value of -m or -e (so it isn't taken as the prompt)
	valueIdx := -1
	var rejectedProviderFlag string

	// loop through each arg; argv[0] is the program name, which never starts with
	// a dash, so it falls through the default case untouched
	for idx, each := range argv {
		if idx == valueIdx {
			continue
		}

		arg := strings.TrimSpace(each)
		if opts.customOpenAIEndpoint {
			switch arg {
			case "-g", "-p", "-f", "-s", "-d", "-b":
				if rejectedProviderFlag == "" {
					rejectedProviderFlag = arg
				}
				continue
			}
		}

		switch arg {
		case "-m":
			if idx+1 >= argc {
				if opts.customOpenAIEndpoint {
					return opts, fmt.Errorf("-m requires a model name")
				}
				return opts, fmt.Errorf("-m requires a model in the form provider/model, e.g. openai/gpt-6.2-sol")
			}
			if opts.customOpenAIEndpoint {
				model := strings.TrimSpace(argv[idx+1])
				if model == "" {
					return opts, fmt.Errorf("-m requires a model name")
				}
				if len(opts.modelOverrides) > 0 {
					return opts, fmt.Errorf("-m given twice (%s and %s): gollm calls one model per provider, so run it once for each", opts.modelOverrides[0].model, model)
				}
				opts.modelOverrides = append(opts.modelOverrides, modelOverride{provider: ProviderChatGPT, model: model})
				opts.useChatGPT = true
			} else {
				provider, model, err := parseModelSpec(argv[idx+1])
				if err != nil {
					return opts, err
				}
				if flag := providerFlag(&opts, provider); flag != nil {
					// a second model for the same provider would silently replace the first
					for _, ov := range opts.modelOverrides {
						if ov.provider == provider {
							return opts, fmt.Errorf("-m given twice for %s (%s and %s): gollm calls one model per provider, so run it once for each", provider, ov.model, model)
						}
					}
					opts.modelOverrides = append(opts.modelOverrides, modelOverride{provider: provider, model: model})
					*flag = true
				} else {
					opts.passthroughModels = append(opts.passthroughModels, model)
				}
			}
			valueIdx = idx + 1
		case "-e":
			if idx+1 >= argc {
				return opts, fmt.Errorf("-e requires an effort: %s", strings.Join(reasoningEfforts, ", "))
			}
			effort := strings.ToLower(strings.TrimSpace(argv[idx+1]))
			if !slices.Contains(reasoningEfforts, effort) {
				return opts, fmt.Errorf("-e %q is not an effort gollm knows (%s)", argv[idx+1], strings.Join(reasoningEfforts, ", "))
			}
			opts.reasoningEffort = effort
			valueIdx = idx + 1
		case "-h":
			opts.printUsage = true
		case "-v", "--version":
			opts.printVersion = true
		case "-t":
			opts.printAPIKeys = true
		case "-lg":
			opts.listGeminiModels = true
		case "-lc":
			opts.listOpenAIModels = true
		case "-la":
			opts.listAnthropicModels = true
		case "-r", "-q": // -q is raw mode's old name, kept as an alias
			opts.rawMode = true
		case "-c":
			opts.useChatGPT = true
		case "-g":
			opts.useGemini = true
		case "-p":
			opts.usePerplexity = true
		case "-f":
			opts.useCerebras = true
		case "-s":
			opts.useClaude = true
		case "-d":
			opts.useDeepseek = true
		case "-x":
			opts.bypassLLMProxy = true
		case "-b":
			// Claude and ChatGPT combo
			opts.useClaude = true
			opts.useChatGPT = true
		case "-i":
			opts.interactive = true
		default:
			// anything else that looks like an option is one gollm doesn't have;
			// a bare word is left for the prompt check below
			if strings.HasPrefix(arg, "-") {
				return opts, unknownFlag(arg)
			}
		}
	}

	if rejectedProviderFlag != "" && !opts.singleAction() {
		return opts, fmt.Errorf("cannot use %s while %s is set (unset %s to call built-in providers)", rejectedProviderFlag, openAIBaseURLEnvVar, openAIBaseURLEnvVar)
	}

	// Interactive mode and raw mode each need exactly one model: a chat has one
	// partner, and raw output has no header to say which model answered
	if opts.interactive || opts.rawMode {
		switch n := opts.modelCount(); {
		case n == 0:
			if opts.customOpenAIEndpoint {
				opts.useChatGPT = true
			} else {
				// Default to the first preferred provider with an API key
				p := GetPreferredProvider()
				*providerFlag(&opts, p) = true
				opts.providerDefaulted = true
			}
		case n > 1:
			mode := "interactive mode (-i)"
			if !opts.interactive {
				mode = "raw mode (-r)"
			}
			return opts, fmt.Errorf("%s requires exactly one model, got %d", mode, n)
		}
	}

	// Functionality for including the prompt as an argument
	// take the last arg
	// and see if there is the flag character "-" in it
	// if there is not, we assume a prompt
	lastArg := argv[argc-1]
	if argc-1 == valueIdx {
		// the last arg is the value of -m or -e, not a prompt
		lastArg = "-"
	}
	lastArgContainsDash := strings.Contains(lastArg, "-")

	if !lastArgContainsDash {
		opts.promptText = lastArg
	} else {
		// impliedly there is a dash
		// the last arg may or may not be a prompt
		// let's see if the first rune is a dash
		lastArgAsRunes := []rune(lastArg)

		// if it's not, we can assume it's a prompt
		if len(lastArgAsRunes) > 0 && lastArgAsRunes[0] != '-' {
			opts.promptText = lastArg
		}
	}

	// If none explicitly selected
	if opts.modelCount() == 0 {
		if opts.customOpenAIEndpoint {
			opts.useChatGPT = true
		} else if !opts.interactive {
			// then use all models; providers without API keys are skipped later in callModels
			opts.modelsImplied = true
			opts.useChatGPT, opts.useGemini, opts.usePerplexity, opts.useCerebras, opts.useClaude, opts.useDeepseek = true, true, true, true, true, true
		}
	}

	// success
	return opts, nil
}

// modelOverride is a -m model for a provider gollm has a client for; it replaces
// that provider's entry in DefaultModels when the models are called (applyModelOverrides)
type modelOverride struct {
	provider Provider
	model    string
}

// providerForPrefix maps the lower-cased prefix of a -m spec to a provider gollm has
// a client for: the LLM Proxy prefixes (openai, anthropic, ...) and gollm's own
// provider names (chatgpt, claude, ...) both work. Anything else is a pass-through.
func providerForPrefix(prefix string) (Provider, bool) {
	for p, proxyPrefix := range providerProxyPrefix {
		if prefix == proxyPrefix || prefix == strings.ToLower(string(p)) {
			return p, true
		}
	}
	return "", false
}

// gollmProviderPrefixes lists the -m prefixes gollm has a client for, in AllProviders order
func gollmProviderPrefixes() []string {
	var out []string
	for _, p := range AllProviders {
		out = append(out, providerProxyPrefix[p])
	}
	return out
}

// parseModelSpec parses a provider/model spec (e.g. openai/gpt-6.2-sol). Only the
// first slash splits, so gemini/models/gemini-3.5-flash works, and the prefix is
// case-insensitive. For a provider gollm has a client for it returns that provider
// and the model (a Gemini model gets the models/ prefix the SDK, the proxy and
// AvailableModels all use). For any other prefix (e.g. openrouter) it returns
// Provider(prefix) and the whole spec, with the prefix lower-cased, which is sent
// to LLM Proxy as the model name. It changes nothing and prints nothing.
func parseModelSpec(spec string) (Provider, string, error) {
	prefix, model, found := strings.Cut(strings.TrimSpace(spec), "/")
	if !found || prefix == "" || model == "" {
		return "", "", fmt.Errorf("invalid model %q: expected provider/model, e.g. openai/gpt-6.2-sol", spec)
	}
	prefix = strings.ToLower(prefix)

	provider, ok := providerForPrefix(prefix)
	if !ok {
		return Provider(prefix), prefix + "/" + model, nil
	}
	if provider == ProviderGemini && !strings.HasPrefix(model, "models/") {
		model = "models/" + model
	}
	return provider, model, nil
}

// passthroughProvider is the provider a pass-through model spec names: its prefix
// (parseModelSpec has already lower-cased it, so this can never collide with one
// of the capitalised Provider constants)
func passthroughProvider(spec string) Provider {
	prefix, _, _ := strings.Cut(spec, "/")
	return Provider(strings.ToLower(prefix))
}

// applyModelOverrides makes each -m model its provider's default for this run.
// It runs just before the models are called (callModels, InteractiveSession), not
// while parsing arguments, so -h still reports the built-in defaults and nothing is
// printed for a run that sends nothing.
func applyModelOverrides(o optionsStruct) {
	for _, ov := range o.modelOverrides {
		switch ov.provider {
		case ProviderChatGPT:
			DefaultModels.ChatGPT = shared.ChatModel(ov.model)
		case ProviderClaude:
			DefaultModels.Claude = ov.model
		case ProviderGemini:
			DefaultModels.Gemini = ov.model
		case ProviderCerebras:
			DefaultModels.Cerebras = ov.model
		case ProviderPerplexity:
			DefaultModels.Perplexity = ov.model
		case ProviderDeepseek:
			DefaultModels.Deepseek = ov.model
		}
		// New models appear faster than gollm's list, so an unknown one is only a note
		// (skipped for custom OpenAI-compatible endpoints, whose models aren't OpenAI's list)
		if !o.customOpenAIEndpoint && !isKnownModel(ov.provider, ov.model) {
			fmt.Fprintf(os.Stderr, "Note: %s is not in gollm's list of %s models; sending it anyway\n", ov.model, ov.provider)
		}
	}
}

// prepareCustomOpenAIModel resolves the model to send when OPENAI_BASE_URL is
// set (-m wins, then OPENAI_MODEL, then auto-pick if /models lists a single model).
func prepareCustomOpenAIModel(o optionsStruct) {
	if !o.customOpenAIEndpoint {
		return
	}
	explicit := ""
	if len(o.modelOverrides) > 0 {
		explicit = o.modelOverrides[0].model
	}
	model, err := resolveCustomOpenAIModel(explicit, FetchOpenAIModelIDs)
	if err != nil {
		Fatalf("%s", err)
	}
	DefaultModels.ChatGPT = shared.ChatModel(model)
}

// isKnownModel reports whether model is in AvailableModels for provider
func isKnownModel(provider Provider, model string) bool {
	for _, m := range getAvailableModels(provider) {
		if m == model {
			return true
		}
	}
	return false
}

// passthroughProxyError explains why a run with pass-through models cannot go ahead
// without LLM Proxy, or returns "" when it can
func passthroughProxyError(o optionsStruct) string {
	if len(o.passthroughModels) == 0 || o.useLLMProxy {
		return ""
	}
	var why string
	switch {
	case o.bypassLLMProxy:
		why = "but -x bypasses it"
	case os.Getenv(llmProxyURLEnvVar) == "":
		why = "so set " + llmProxyURLEnvVar
	default:
		why = "but the proxy at " + getLLMProxyURL() + " is not answering"
	}
	return fmt.Sprintf("%s can only be reached through LLM Proxy, %s; gollm itself calls only %s",
		strings.Join(o.passthroughModels, ", "), why, strings.Join(gollmProviderPrefixes(), ", "))
}

// requireProxyForPassthrough exits when pass-through models were given without LLM
// Proxy. callModels and InteractiveSession each call it, so the rule holds whatever
// the caller checked; the single-action flags (-h, -t, -l*) never reach it.
func requireProxyForPassthrough(o optionsStruct) {
	if msg := passthroughProxyError(o); msg != "" {
		Fatalf("%s", msg)
	}
}

// noAPIKeysMessage is what a run with no usable API key and no proxy dies with
const noAPIKeysMessage = "No API keys set — set at least one of the environment variables listed in gollm -h"

// defaultedProviderKeyError is the message for a run whose one provider was picked
// by GetPreferredProvider (so -i or -r with no model flag) but has no API key and no
// proxy to supply one. GetPreferredProvider returns the first provider with a key,
// so if the one it picked has none, none has: say that, rather than letting the
// provider's own wrapper complain about its particular variable. "" when fine.
func defaultedProviderKeyError(o optionsStruct) string {
	if !o.providerDefaulted || o.useLLMProxy {
		return ""
	}
	for _, p := range o.selectedProviders() {
		if !hasAPIKey(p) {
			return noAPIKeysMessage
		}
	}
	return ""
}

// requireKeyForDefaultedProvider exits with defaultedProviderKeyError's message
// when there is one; callModels and InteractiveSession call it after
// requireProxyForPassthrough, once the proxy decision is known
func requireKeyForDefaultedProvider(o optionsStruct) {
	if msg := defaultedProviderKeyError(o); msg != "" {
		Fatalf("%s", msg)
	}
}

func getHomeDir() string {
	homeDir, err := os.UserHomeDir()

	if err != nil {
		Fatalf("failed to get user home directory: %s", err)
	}

	return homeDir
}

// finishedDueTo returns the ", finished due to: <reason>" part of a status line,
// or nothing when the model simply finished: "stop" (OpenAI-compatible APIs and
// Gemini's STOP) or "end_turn" (Anthropic). Only unusual endings, such as
// hitting the length limit, are worth a mention.
func finishedDueTo(reason string) string {
	switch strings.ToLower(strings.TrimSpace(reason)) {
	case "stop", "end_turn":
		return ""
	}
	return ", finished due to: " + reason
}
