package main

import (
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/openai/openai-go/v2/shared"
)

func isFlag(s string, arg string) bool {
	// note this may only work on ascii input

	// first strip whitespace from s
	s2 := strings.TrimSpace(s)

	// test it's the same
	return s2 == arg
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

func handleOpts(argv []string, argc int) (optionsStruct, error) {
	var opts optionsStruct

	opts.useGemini, opts.usePerplexity, opts.useChatGPT, opts.useCerebras, opts.useClaude, opts.useDeepseek = false, false, false, false, false, false
	opts.logToJsonl = false
	opts.readLog = false

	// index of the argument consumed as the value of -m (so it isn't taken as the prompt)
	modelValueIdx := -1

	// loop through each arg
	for idx, each := range argv {
		if isFlag(each, "-m") {
			if idx+1 >= argc {
				return opts, fmt.Errorf("-m requires a model in the form provider/model, e.g. openai/gpt-6.2-sol")
			}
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
			modelValueIdx = idx + 1
		}

		if isFlag(each, "-rl") {
			opts.readLog = true
			// negative means print all
			var logIdx = -1
			// look ahead and see if the next argument can be an integer
			// if it can be, that's our idx for ReadLogIdx

			// if there is a next arg
			if idx+1 < argc {
				// try to atoi the next arg
				intArg, err := strconv.Atoi(argv[idx+1])
				// if successful use it
				if err == nil {
					logIdx = intArg
					// otherwise we need to raise an error
				} else {
					Fatalf("Invalid log index: %s, error is %s", argv[idx+1], err.Error())
				}
			}
			opts.readLogIdx = logIdx
		}

		if isFlag(each, "-h") {
			opts.printUsage = true
		}

		if isFlag(each, "-v") || isFlag(each, "--version") {
			opts.printVersion = true
		}

		if isFlag(each, "-t") {
			opts.printAPIKeys = true
		}

		if isFlag(each, "-lg") {
			opts.listGeminiModels = true
		}

		if isFlag(each, "-lc") {
			opts.listOpenAIModels = true
		}

		if isFlag(each, "-la") {
			opts.listAnthropicModels = true
		}

		if isFlag(each, "-q") {
			opts.quietMode = true

			if opts.logToJsonl {
				opts.logToJsonl = false
			}
		}

		if isFlag(each, "-l") {
			if opts.quietMode {
				fmt.Fprintf(os.Stderr, "Ignoring logging arg as quiet mode activated\n")
			} else if opts.interactive {
				fmt.Fprintf(os.Stderr, "Ignoring logging arg as interactive mode activated\n")
			} else {
				opts.logToJsonl = true
			}
		}

		if isFlag(each, "-c") {
			opts.useChatGPT = true
		}

		if isFlag(each, "-g") {
			opts.useGemini = true
		}

		if isFlag(each, "-p") {
			opts.usePerplexity = true
		}

		if isFlag(each, "-f") {
			opts.useCerebras = true
		}

		if isFlag(each, "-s") {
			opts.useClaude = true
		}

		if isFlag(each, "-d") {
			opts.useDeepseek = true
		}

		if isFlag(each, "-x") {
			opts.bypassLLMProxy = true
		}

		// Claude and ChatGPT combo
		if isFlag(each, "-b") {
			opts.useClaude = true
			opts.useChatGPT = true
		}

		if isFlag(each, "-i") {
			opts.interactive = true
			// Interactive mode is incompatible with logging
			if opts.logToJsonl {
				opts.logToJsonl = false
			}
		}
	}

	// If we specify a model and readlog is set we want an error
	// (-x is a bypass flag, not a model, so it doesn't count)
	if opts.modelCount() > 0 && opts.readLog {
		return opts, fmt.Errorf("-rl provided with a model specifier flag, please provide just one or the other")
	}

	// Interactive mode requires exactly one model
	if opts.interactive {
		switch n := opts.modelCount(); {
		case n == 0:
			// Default to the first preferred provider with an API key
			*providerFlag(&opts, GetPreferredProvider()) = true
		case n > 1:
			return opts, fmt.Errorf("interactive mode (-i) requires exactly one model, got %d", n)
		}
	}

	// Functionality for including the prompt as an argument
	// (unless we have set readLog)
	if !opts.readLog {
		// take the last arg
		// and see if there is the flag character "-" in it
		// if there is not, we assume a prompt
		lastArg := argv[argc-1]
		if argc-1 == modelValueIdx {
			// the last arg is the value of -m, not a prompt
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
	}

	// If none explicitly selected
	if opts.modelCount() == 0 {
		// and we have not set readLog or interactive mode
		if !opts.readLog && !opts.interactive {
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
		if !isKnownModel(ov.provider, ov.model) {
			fmt.Fprintf(os.Stderr, "Note: %s is not in gollm's list of %s models; sending it anyway\n", ov.model, ov.provider)
		}
	}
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
