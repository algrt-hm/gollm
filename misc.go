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
	case "-s":
		return fmt.Errorf("-s is now -a (or --anthropic)")
	case "-f":
		return fmt.Errorf("-f is now -c (or --cerebras); ChatGPT, which was -c, is -o (or --openai)")
	case "-lc":
		return fmt.Errorf("-lc is now -lo (or --list-openai)")
	case "-k":
		return fmt.Errorf("-k was removed: use --moonshot")
	}
	return fmt.Errorf("unknown option %s (gollm -h lists them)", arg)
}

// providerFlag returns the use* flag in o for a provider gollm has a client for,
// or nil for any other provider (a pass-through such as openrouter). It is the one
// place the seven flags are mapped to their providers.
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
	case ProviderMoonshot:
		return &o.useMoonshot
	default:
		return nil
	}
}

// providerFlags gives each provider's short option and its name in the help text, in
// the order the help lists them. The short option is the first letter of the long one
// (longProviderFlag); Moonshot has none, as -m names a model.
var providerFlags = []struct {
	provider Provider
	flag     string
	label    string
}{
	{ProviderChatGPT, "-o", "ChatGPT"},
	{ProviderGemini, "-g", "Gemini"},
	{ProviderCerebras, "-c", "Cerebras"},
	{ProviderPerplexity, "-p", "Perplexity"},
	{ProviderClaude, "-a", "Claude"},
	{ProviderDeepseek, "-d", "DeepSeek"},
	{ProviderMoonshot, "", "Moonshot (Kimi)"},
}

// onRequest reports whether p is called only when asked for (OnRequestProviders)
func onRequest(p Provider) bool {
	return slices.Contains(OnRequestProviders, p)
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
		// prints nothing else (and -h, -v, --api-keys, -l* call no model, so no note)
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
// (-h, -v, --api-keys, -lg, -lo, -la, --doctor), so the run will call no model
func (o *optionsStruct) singleAction() bool {
	return o.printUsage || o.printVersion || o.printDoctor || o.printAPIKeys || o.listGeminiModels || o.listOpenAIModels || o.listAnthropicModels
}

// reasoningEfforts are the values -t accepts
var reasoningEfforts = []string{"none", "minimal", "low", "medium", "high", "xhigh", "max"}

// longProviderFlag is a provider's long option as the help shows it: the name -m and
// LLM Proxy use for it, e.g. --anthropic
func longProviderFlag(p Provider) string {
	return "--" + providerProxyPrefix[p]
}

// briefProviderFlag is the shortest option for a provider: its short one if it has one
func briefProviderFlag(short string, p Provider) string {
	if short == "" {
		return longProviderFlag(p)
	}
	return short
}

// providerForFlag returns the provider an option selects: by its short option, or by
// a long one, whose names are those -m takes as a prefix: LLM Proxy's (--anthropic)
// and gollm's own (--claude)
func providerForFlag(arg string) (Provider, bool) {
	if name, isLong := strings.CutPrefix(arg, "--"); isLong {
		return providerForPrefix(name)
	}
	for _, pf := range providerFlags {
		if pf.flag != "" && pf.flag == arg {
			return pf.provider, true
		}
	}
	return "", false
}

// splitValues turns --model=x and --thinking=x into the two arguments the parser
// takes, --model x and --thinking x. No other option has a value, so --raw=1 is left
// to be refused as unknown.
func splitValues(argv []string) []string {
	var split []string
	for _, arg := range argv {
		name, value, found := strings.Cut(strings.TrimSpace(arg), "=")
		if found && (name == "--model" || name == "--thinking") {
			split = append(split, name, value)
		} else {
			split = append(split, arg)
		}
	}
	return split
}

func handleOpts(argv []string, argc int) (optionsStruct, error) {
	var opts optionsStruct
	argv = splitValues(argv[:argc])
	argc = len(argv)

	opts.useGemini, opts.usePerplexity, opts.useChatGPT, opts.useCerebras, opts.useClaude, opts.useDeepseek, opts.useMoonshot = false, false, false, false, false, false, false
	opts.customOpenAIEndpoint = hasCustomOpenAIBaseURL()

	// index of the argument consumed as the value of -m or -t (so it isn't taken as the prompt)
	valueIdx := -1
	var rejectedProviderFlag string

	// loop through each arg; argv[0] is the program name, which never starts with
	// a dash, so it falls through the default case untouched
	for idx, each := range argv {
		if idx == valueIdx {
			continue
		}

		arg := strings.TrimSpace(each)
		provider, isProvider := providerForFlag(arg)
		if opts.customOpenAIEndpoint && isProvider && provider != ProviderChatGPT {
			if rejectedProviderFlag == "" {
				rejectedProviderFlag = arg
			}
			continue
		}
		if isProvider {
			*providerFlag(&opts, provider) = true
			continue
		}

		switch arg {
		case "-m", "--model":
			if idx+1 >= argc {
				if opts.customOpenAIEndpoint {
					return opts, fmt.Errorf("%s requires a model name", arg)
				}
				return opts, fmt.Errorf("%s requires a model in the form provider/model, e.g. openai/gpt-6.2-sol", arg)
			}
			if opts.customOpenAIEndpoint {
				model := strings.TrimSpace(argv[idx+1])
				if model == "" {
					return opts, fmt.Errorf("%s requires a model name", arg)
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
		case "-t", "--thinking", "-e": // -e is the old name, kept as an alias (git-tidy uses it)
			if idx+1 >= argc {
				return opts, fmt.Errorf("%s requires a thinking level: %s (to list your API keys, use --api-keys)", arg, strings.Join(reasoningEfforts, ", "))
			}
			effort := strings.ToLower(strings.TrimSpace(argv[idx+1]))
			if !slices.Contains(reasoningEfforts, effort) {
				return opts, fmt.Errorf("%s %q is not a thinking level gollm knows (%s)", arg, argv[idx+1], strings.Join(reasoningEfforts, ", "))
			}
			opts.reasoningEffort = effort
			valueIdx = idx + 1
		case "-h", "--help":
			opts.printUsage = true
		case "-v", "--version":
			opts.printVersion = true
		case "--doctor":
			opts.printDoctor = true
		case "--api-keys":
			opts.printAPIKeys = true
		case "-lg", "--list-gemini":
			opts.listGeminiModels = true
		case "-lo", "--list-openai", "--list-chatgpt":
			opts.listOpenAIModels = true
		case "-la", "--list-anthropic", "--list-claude":
			opts.listAnthropicModels = true
		case "-r", "--raw", "-q": // -q is raw mode's old name, kept as an alias
			opts.rawMode = true
		case "-b", "--bypass", "-x": // -x is the old name, kept as an alias
			opts.bypassLLMProxy = true
		case "-i", "--interactive":
			opts.interactive = true
		case "--dry-run":
			opts.dryRun = true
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
		// the last arg is the value of -m or -t, not a prompt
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
			// then use every provider not in OnRequestProviders; those without API
			// keys are skipped later in prepareModels
			opts.modelsImplied = true
			for _, p := range AllProviders {
				if !onRequest(p) {
					*providerFlag(&opts, p) = true
				}
			}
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
		case ProviderMoonshot:
			DefaultModels.Moonshot = ov.model
		}
		// New models appear faster than gollm's list, so an unknown one is only a note
		// (skipped for custom OpenAI-compatible endpoints, whose models aren't OpenAI's list)
		if !o.customOpenAIEndpoint && !isKnownModel(ov.provider, ov.model) {
			sending := "sending it anyway"
			if o.dryRun {
				sending = "a run would send it anyway"
			}
			fmt.Fprintf(os.Stderr, "Note: %s is not in gollm's list of %s models; %s\n", ov.model, ov.provider, sending)
		}
	}
}

// prepareCustomOpenAIModel resolves the model to send when OPENAI_BASE_URL is
// set (-m wins, then OPENAI_MODEL, then auto-pick if /models lists a single model).
// A dry run never asks /models; with no model to name, its plan says so.
func prepareCustomOpenAIModel(o optionsStruct) {
	if !o.customOpenAIEndpoint || customModelDeferred(o) {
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
		why = "but -b bypasses it"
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
// the caller checked; the single-action flags (-h, --api-keys, -l*) never reach it.
func requireProxyForPassthrough(o optionsStruct) {
	if msg := passthroughProxyError(o); msg != "" {
		Fatalf("%s", msg)
	}
}

// noAPIKeysMessage is what a run with no usable API key and no proxy dies with
const noAPIKeysMessage = "No API keys set — set at least one of the environment variables listed in gollm -h"

// noDefaultKeysMessage is what a run with no model flag dies with when no default
// provider has an API key: it names any on-request providers that do have one, and
// the flags that call them, or is noAPIKeysMessage when none has
func noDefaultKeysMessage() string {
	var keys, names, flags []string
	for _, pf := range providerFlags {
		if onRequest(pf.provider) && hasAPIKey(pf.provider) {
			keys = append(keys, directAPIs[pf.provider].keyEnvVar)
			names = append(names, string(pf.provider))
			flags = append(flags, briefProviderFlag(pf.flag, pf.provider))
		}
	}
	switch len(keys) {
	case 0:
		return noAPIKeysMessage
	case 1:
		return fmt.Sprintf("Only %s is set, and %s is not called by default — add %s to use it", keys[0], names[0], flags[0])
	}
	return fmt.Sprintf("Only %s are set, and none of those providers is called by default — add %s to use one",
		joinList(keys, "and"), joinList(flags, "or"))
}

// joinList joins items as "a", "a or b" or "a, b or c"
func joinList(items []string, conjunction string) string {
	if len(items) < 2 {
		return strings.Join(items, "")
	}
	last := len(items) - 1
	return strings.Join(items[:last], ", ") + " " + conjunction + " " + items[last]
}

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
