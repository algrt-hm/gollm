package main

import (
	"bufio"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/charmbracelet/glamour"
	"github.com/charmbracelet/glamour/styles"
	"github.com/muesli/termenv"
	"golang.org/x/term"
)

// Types etc
type ModelResponse struct {
	Model        string
	TotalTokens  int
	Citations    []string
	Content      string
	FinishReason string
}

// struct for options
type optionsStruct struct {
	useGemini     bool
	usePerplexity bool
	useChatGPT    bool
	useCerebras   bool
	useClaude     bool
	useDeepseek   bool
	// -m models for providers gollm has a client for, in command-line order; each
	// replaces its provider's DefaultModels entry when the models are called
	modelOverrides []modelOverride
	// -m models whose provider gollm has no client for (e.g. openrouter/openai/gpt-4o);
	// sent as given to LLM Proxy, so they need the proxy
	passthroughModels []string
	modelsImplied     bool // true when no model flags were given and all providers defaulted on
	// true when -i or -r was given with no model flag, so the one provider was picked by
	// GetPreferredProvider (the first with an API key) rather than named by the caller
	providerDefaulted    bool
	bypassLLMProxy       bool
	useLLMProxy          bool
	customOpenAIEndpoint bool // true when OPENAI_BASE_URL is set (bypasses proxy & targets only that endpoint)
	rawMode              bool
	reasoningEffort      string // -e: sent as reasoning_effort; "" sends none
	interactive          bool

	printUsage          bool
	printVersion        bool
	printAPIKeys        bool
	listGeminiModels    bool
	listOpenAIModels    bool
	listAnthropicModels bool

	// Our promptText text will go in here
	promptText string
}

// Globals with various environment variable names for API keys
const perplexityApiKey = "PERPLEXITY_API_KEY"
const geminiApiKey = "GEMINI_API_KEY"
const chatGPTApiKey = "OPENAI_API_KEY"
const cerebrasApiKey = "CEREBRAS_API_KEY"
const claudeApiKey = "ANTHROPIC_API_KEY"
const deepseekApiKey = "DEEPSEEK_API_KEY"

// Suppress output for tests
// ... can be nice in development to turn this off for the full output in tests
const testingSuppressOutput = true

// if raw mode is enabled:
// - markdown is printed as-is rather than rendered with glamour
// - we don't need headers, footers or status lines
var rawMode bool = false

// reasoningEffort is the -e value, sent as reasoning_effort on OpenAI-protocol
// requests (ChatGPT, Cerebras, DeepSeek, OPENAI_BASE_URL, anything through LLM Proxy); "" sends none
var reasoningEffort string

// version is set at build time via -ldflags "-X main.version=..."
var version = "dev"
var outputRenderMu sync.Mutex

// So we can point this to a noop for testing
var RenderWithGlamourPtr = RenderWithGlamour

// CheckInternetHTTP attempts to make an HTTP GET request to a reliable server.
// It uses a timeout to avoid hanging indefinitely.
func CheckInternetHTTP() (bool, error) {
	// Use a short timeout to prevent hanging
	client := http.Client{
		// Half second
		Timeout: 500 * time.Millisecond, // Adjust timeout as needed
	}

	// Try reaching Google's generate_204 endpoint, known for reliability
	// You can also use "https://www.google.com/generate_204"
	resp, err := client.Get("http://clients3.google.com/generate_204")
	if err != nil {
		// Check if the error is network-related (optional, could be too broad)
		// if netErr, ok := err.(net.Error); ok && netErr.Timeout() {
		//  return false, fmt.Errorf("timeout checking internet connection: %w", err)
		// }
		// Consider any error here as a potential lack of connectivity
		return false, fmt.Errorf("failed to make HTTP request: %w", err)
	}
	defer resp.Body.Close()

	// Check for the expected 204 No Content status code
	// If you use a different URL (like google.com), check for 200 OK
	if resp.StatusCode == http.StatusNoContent {
		return true, nil
	}

	// Unexpected status code might indicate an issue (like a captive portal)
	return false, fmt.Errorf("unexpected status code: %d", resp.StatusCode)
}

// isConnectedToInternet is only consulted when printing the usage screen,
// so the (up to 500ms) check is done lazily rather than on every invocation
func isConnectedToInternet() bool {
	ok, err := CheckInternetHTTP()
	return err == nil && ok
}

// Render prints markdown: rendered by glamour, or as-is in rawMode. Both cases
// live in RenderWithGlamour, so raw output gets one trailing-newline rule
// whichever provider produced it (and the test-time no-op pointer covers both)
func Render(s string) {
	RenderWithGlamourPtr(s)
}

// renderAtomically ensures one provider's rendered output is emitted as a
// single contiguous block when running providers concurrently.
func renderAtomically(renderedOutput string) {
	outputRenderMu.Lock()
	defer outputRenderMu.Unlock()

	Render(renderedOutput)
}

func strSliceContains(s []string, str string) bool {
	for _, v := range s {
		if v == str {
			return true // Found!
		}
	}
	return false // Not found after checking all elements
}

func Fatalf(format string, a ...any) {
	msg := fmt.Sprintf(format, a...)
	if !strings.HasSuffix(msg, "\n") {
		msg += "\n"
	}
	fmt.Fprint(os.Stderr, msg)
	os.Exit(1)
}

func getPerplexityAPIKey() string {
	return os.Getenv(perplexityApiKey)
}

func getGeminiAPIKey() string {
	return os.Getenv(geminiApiKey)
}

func getChatGPTAPIKey() string {
	return os.Getenv(chatGPTApiKey)
}

func getCerebrasAPIKey() string {
	return os.Getenv(cerebrasApiKey)
}

func getClaudeAPIKey() string {
	return os.Getenv(claudeApiKey)
}

func getDeepseekAPIKey() string {
	return os.Getenv(deepseekApiKey)
}

func GetPerplexityAPIKeyOrBail() string {
	ret := getPerplexityAPIKey()
	if ret == "" {
		Fatalf("%s is not set", perplexityApiKey)
	}
	return ret
}

func GetGeminiAPIKeyOrBail() string {
	ret := getGeminiAPIKey()
	if ret == "" {
		Fatalf("%s is not set", geminiApiKey)
	}
	return ret
}

func GetChatGPTAPIKeyOrBail() string {
	ret := getChatGPTAPIKey()
	if ret == "" {
		Fatalf("%s is not set", chatGPTApiKey)
	}
	return ret
}

func GetCerebrasAPIKeyOrBail() string {
	ret := getCerebrasAPIKey()
	if ret == "" {
		Fatalf("%s is not set", cerebrasApiKey)
	}
	return ret
}

func GetClaudeAPIKeyOrBail() string {
	ret := getClaudeAPIKey()
	if ret == "" {
		Fatalf("%s is not set", claudeApiKey)
	}
	return ret
}

func GetDeepseekAPIKeyOrBail() string {
	ret := getDeepseekAPIKey()
	if ret == "" {
		Fatalf("%s is not set", deepseekApiKey)
	}
	return ret
}

// maskAPIKey hides all but the last four characters of an API key
// so -t output is safe to show on a shared screen
func maskAPIKey(key string) string {
	if key == "" {
		return "(not set)"
	}
	runes := []rune(key)
	if len(runes) <= 4 {
		return "****"
	}
	return "****" + string(runes[len(runes)-4:])
}

func PrintAPIKeys() {
	fmtStr := "\nPerplexity API key is: %s\nChatGPT API key is: %s\nGemini API key is: %s\nCerebras API key is: %s\nClaude API key is: %s\nDeepSeek API key is: %s\n"
	fmt.Printf(fmtStr,
		maskAPIKey(getPerplexityAPIKey()),
		maskAPIKey(getChatGPTAPIKey()),
		maskAPIKey(getGeminiAPIKey()),
		maskAPIKey(getCerebrasAPIKey()),
		maskAPIKey(getClaudeAPIKey()),
		maskAPIKey(getDeepseekAPIKey()),
	)
	if baseURL := getOpenAIBaseURL(); baseURL != "" {
		fmt.Printf("OPENAI_BASE_URL is: %s\nOPENAI_CUSTOM_API_KEY is: %s\n", baseURL, maskAPIKey(getOpenAICustomAPIKey()))
		if model := getOpenAIModel(); model != "" {
			fmt.Printf("OPENAI_MODEL is: %s\n", model)
		}
	}
}

// isDarkBackground reports whether a terminal background colour, as returned
// by termenv.BackgroundColor(), should be treated as dark.
//
// When termenv can query the terminal (OSC 11) it returns an RGB colour and
// the lightness test is reliable. Under tmux/screen it cannot query, so it
// falls back to the COLORFGBG environment variable and returns a raw ANSI
// palette index instead. Themes such as Solarized remap those 16 slots
// (Solarized Dark's background is slot 8, "bright black"), so converting the
// index through the standard xterm palette gives the wrong answer: slot 8 is
// #808080, lightness 0.502, which termenv classes as light. Vim's rule for
// COLORFGBG is used instead: slots 0-6 and 8 are dark, everything else light.
func isDarkBackground(c termenv.Color) bool {
	switch v := c.(type) {
	case termenv.ANSIColor:
		return v <= 6 || v == 8
	case termenv.NoColor:
		return true
	default:
		_, _, l := termenv.ConvertToRGB(c).Hsl()
		return l < 0.5
	}
}

// glamourStyleOption picks the glamour style once and caches it: the
// terminal query has a timeout and interactive mode renders many times.
//
// GLAMOUR_STYLE (as used by glow) overrides detection: "dark", "light",
// "notty", "dracula", ... or a path to a style JSON file. A style file is
// used as written; the built-in styles have their document margin removed so
// output sits flush against the left edge.
var glamourStyleOption = sync.OnceValue(func() glamour.TermRendererOption {
	name := os.Getenv("GLAMOUR_STYLE")
	switch {
	case name != "":
		if _, ok := styles.DefaultStyles[name]; !ok {
			return glamour.WithStylePath(name)
		}
	case !term.IsTerminal(int(os.Stdout.Fd())):
		name = styles.NoTTYStyle
	case isDarkBackground(termenv.BackgroundColor()):
		name = styles.DarkStyle
	default:
		name = styles.LightStyle
	}
	cfg := *styles.DefaultStyles[name] // copy: don't mutate glamour's globals
	noMargin := uint(0)
	cfg.Document.Margin = &noMargin
	return glamour.WithStyles(cfg)
})

func RenderWithGlamour(text string) {
	if rawMode {
		// keep the trailing newline glamour would have given us
		if strings.HasSuffix(text, "\n") {
			fmt.Print(text)
		} else {
			fmt.Println(text)
		}
		return
	}

	// Use Glamour for rendering
	renderer, err := glamour.NewTermRenderer(glamourStyleOption(), glamour.WithWordWrap(0))

	if err != nil {
		fmt.Fprintf(os.Stderr, "Error creating renderer: %v\n", err)
		os.Exit(1)
	}

	out, err := renderer.Render(text)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error rendering markdown: %v\n", err)
		os.Exit(1)
	}

	fmt.Print(out)
}

func fmtDefaultModels() string {
	s := `Default models:
- Perplexity: %s
- ChatGPT: %s
- Gemini: %s
- Cerebras: %s
- Claude: %s
- DeepSeek: %s`

	return fmt.Sprintf(s,
		DefaultModels.Perplexity,
		DefaultModels.ChatGPT,
		DefaultModels.Gemini,
		DefaultModels.Cerebras,
		DefaultModels.Claude,
		DefaultModels.Deepseek,
	) + "\n"
}

// PrintUsage returns the help text. The "export ..." examples are shown only for
// environment variables that are not already set (whoever set them knows how);
// includeAllKeys shows every one regardless, which is how the README's copy is made.
func PrintUsage(connectedToInternet bool, includeAllKeys bool) string {
	usageFmt := `%s [options] [model]

options:
-h	show (this) help
-v	show version
-i	interactive chat mode (requires single model, auto-selects first available)
-x	bypass LLM Proxy (proxy is used automatically when LLM_PROXY_URL is set)
-lg	list Gemini models
-lc	list OpenAI models
-la	list Anthropic models
-t	test API keys (shown masked, last four characters only)
-r	raw mode: print only the response, as plain unrendered markdown (for scripts and pipes; one model, auto-selected like -i)
-e	effort	reasoning effort: none, minimal, low, medium, high or xhigh (sent as reasoning_effort on
	OpenAI-protocol requests: ChatGPT, Cerebras, DeepSeek, OPENAI_BASE_URL, and every model through LLM Proxy)

model:
-c	use ChatGPT
-g	use Gemini
-f	use Cerebras
-p	use Perplexity
-s	use Claude
-d	use DeepSeek
-m	provider/model	use a specific model, e.g. -m openai/gpt-6.2-sol (repeatable, one model per provider)
	(providers: openai or chatgpt, anthropic or claude, gemini, cerebras, perplexity, deepseek;
	any other, e.g. openrouter/openai/gpt-4o, goes through LLM Proxy as given;
	with OPENAI_BASE_URL set, pass the endpoint's model ID directly, e.g. -m my-model)
`
	usage := fmt.Sprintf(usageFmt, "gollm")

	// Examples of how to set each environment variable, in display order
	envExamples := []struct {
		name    string
		heading string
		example string
	}{
		{perplexityApiKey, "For Perplexity", "your Perplexity API key here"},
		{chatGPTApiKey, "For ChatGPT", "your OpenAI API key here"},
		{geminiApiKey, "For Gemini", "your Gemini API key here"},
		{cerebrasApiKey, "For Cerebras", "your Cerebras API key here"},
		{claudeApiKey, "For Claude", "your Anthropic API key here"},
		{deepseekApiKey, "For DeepSeek", "your DeepSeek API key here"},
		{llmProxyURLEnvVar, "For LLM Proxy (proxy enabled automatically when set, -x to bypass)", "http://localhost:8000/v1"},
	}

	var exports strings.Builder
	for _, e := range envExamples {
		if includeAllKeys || os.Getenv(e.name) == "" {
			fmt.Fprintf(&exports, "\n# %s\nexport %s=\"%s\"\n", e.heading, e.name, e.example)
		}
	}
	if exports.Len() > 0 {
		usage += "\nAPI keys should be set using the environment variables below:\n" + exports.String()
	}

	usage += "\nCustom OpenAI-compatible endpoint (set per command rather than exporting, as " + openAIBaseURLEnvVar + " bypasses LLM Proxy and refuses other providers):\n" +
		"\n# Route this run to a custom endpoint (API key optional)\n" +
		openAIBaseURLEnvVar + "=\"http://localhost:8080/v1\" gollm -m my-model \"prompt\"\n" +
		"# Optional: " + openAIModelEnvVar + "=\"your-model-name\" (default model, overridden by -m)\n" +
		"# Optional: " + openAICustomAPIKeyEnvVar + "=\"your-token\" (Bearer token if required; " + chatGPTApiKey + " is never sent there)\n"

	setup := ""
	apiKeyExtendo := "- You already have %s set\n"

	haveGeminiAPIKey := getGeminiAPIKey() != ""
	havePerplexityAPIKey := getPerplexityAPIKey() != ""
	haveChatGPTAPIKey := getChatGPTAPIKey() != ""
	haveCerebrasAPIKey := getCerebrasAPIKey() != ""
	haveClaudeAPIKey := getClaudeAPIKey() != ""
	haveDeepseekAPIKey := getDeepseekAPIKey() != ""
	haveLLMProxyURL := os.Getenv(llmProxyURLEnvVar) != ""
	haveOpenAIBaseURL := hasCustomOpenAIBaseURL()
	haveOpenAIModel := getOpenAIModel() != ""
	haveOpenAICustomAPIKey := getOpenAICustomAPIKey() != ""

	// If we have any of the keys
	if haveGeminiAPIKey || havePerplexityAPIKey || haveChatGPTAPIKey || haveCerebrasAPIKey || haveClaudeAPIKey || haveDeepseekAPIKey || haveLLMProxyURL || haveOpenAIBaseURL || haveOpenAIModel || haveOpenAICustomAPIKey {
		setup += "\nSetup:\n"

		if havePerplexityAPIKey {
			setup += fmt.Sprintf(apiKeyExtendo, perplexityApiKey)
		}

		if haveChatGPTAPIKey {
			setup += fmt.Sprintf(apiKeyExtendo, chatGPTApiKey)
		}

		if haveGeminiAPIKey {
			setup += fmt.Sprintf(apiKeyExtendo, geminiApiKey)
		}

		if haveCerebrasAPIKey {
			setup += fmt.Sprintf(apiKeyExtendo, cerebrasApiKey)
		}

		if haveClaudeAPIKey {
			setup += fmt.Sprintf(apiKeyExtendo, claudeApiKey)
		}

		if haveDeepseekAPIKey {
			setup += fmt.Sprintf(apiKeyExtendo, deepseekApiKey)
		}

		if haveLLMProxyURL {
			setup += fmt.Sprintf(apiKeyExtendo, llmProxyURLEnvVar)
		}

		if haveOpenAIBaseURL {
			setup += fmt.Sprintf(apiKeyExtendo, openAIBaseURLEnvVar)
		}

		if haveOpenAIModel {
			setup += fmt.Sprintf(apiKeyExtendo, openAIModelEnvVar)
		}

		if haveOpenAICustomAPIKey {
			setup += fmt.Sprintf(apiKeyExtendo, openAICustomAPIKeyEnvVar)
		}

	}
	// TODO: should we do something if impliedly we have none?

	if connectedToInternet {
		setup += "- You are connected to the internet\n"
	} else {
		setup += "- You are offline (or internet connectivity could not be verified)\n"
	}

	if haveChatGPTAPIKey && haveGeminiAPIKey && havePerplexityAPIKey && haveCerebrasAPIKey && haveClaudeAPIKey && haveDeepseekAPIKey && connectedToInternet {
		setup += "- We're ready to rumble :)\n"
	}

	setup += "\n"

	return usage + setup + fmtDefaultModels()
}

func readStdin(showPrompt bool) string {
	reader := bufio.NewReader(os.Stdin)

	if showPrompt {
		// Interactive mode, display prompt
		fmt.Print("Prompt (press Ctrl+D when done) > ")
	}

	inputBytes, err := io.ReadAll(reader) // Read until EOF

	if err != nil {
		Fatalf("Failed to read input: %v", err)
	}
	// impliedly input is good

	return strings.TrimSpace(string(inputBytes)) // Convert bytes to string
}

func readPipe() string {
	// Check if stdin is coming from a pipe or redirection
	fileInfo, _ := os.Stdin.Stat()
	isPipe := (fileInfo.Mode() & os.ModeCharDevice) == 0

	// Empty string if there's nothing coming in through stdin
	if !isPipe {
		return ""
	}

	return readStdin(false)
}

func callModels(o optionsStruct) {
	// -m models take effect here, not while parsing arguments (see applyModelOverrides),
	// and pass-through models need the proxy whatever the caller checked
	applyModelOverrides(o)
	prepareCustomOpenAIModel(o)
	requireProxyForPassthrough(o)
	requireKeyForDefaultedProvider(o)

	// When no models were explicitly requested we default to all providers;
	// skip any without an API key rather than exiting (the proxy handles auth itself)
	if o.modelsImplied && !o.useLLMProxy {
		skip := func(name string) { fmt.Fprintf(os.Stderr, "Skipping %s (no API key set)\n", name) }

		if o.useChatGPT && getChatGPTAPIKey() == "" {
			o.useChatGPT = false
			skip("ChatGPT")
		}

		if o.useGemini && getGeminiAPIKey() == "" {
			o.useGemini = false
			skip("Gemini")
		}

		if o.usePerplexity && getPerplexityAPIKey() == "" {
			o.usePerplexity = false
			skip("Perplexity")
		}

		if o.useCerebras && getCerebrasAPIKey() == "" {
			o.useCerebras = false
			skip("Cerebras")
		}

		if o.useClaude && getClaudeAPIKey() == "" {
			o.useClaude = false
			skip("Claude")
		}

		if o.useDeepseek && getDeepseekAPIKey() == "" {
			o.useDeepseek = false
			skip("DeepSeek")
		}

		if !(o.useChatGPT || o.useGemini || o.usePerplexity || o.useCerebras || o.useClaude || o.useDeepseek) {
			Fatalf("%s", noAPIKeysMessage)
		}
	}

	// Check we have API keys as required (skip when using proxy or custom OPENAI_BASE_URL)
	if !o.useLLMProxy && !o.customOpenAIEndpoint {
		if o.useChatGPT && getChatGPTAPIKey() == "" {
			Fatalf("Please set environment variable %s to use ChatGPT", chatGPTApiKey)
		}

		if o.useGemini && getGeminiAPIKey() == "" {
			Fatalf("Please set environment variable %s to use Gemini", geminiApiKey)
		}

		if o.usePerplexity && getPerplexityAPIKey() == "" {
			Fatalf("Please set environment variable %s to use Perplexity", perplexityApiKey)
		}

		if o.useCerebras && getCerebrasAPIKey() == "" {
			Fatalf("Please set environment variable %s to use Cerebras", cerebrasApiKey)
		}

		if o.useClaude && getClaudeAPIKey() == "" {
			Fatalf("Please set environment variable %s to use Claude", claudeApiKey)
		}

		if o.useDeepseek && getDeepseekAPIKey() == "" {
			Fatalf("Please set environment variable %s to use DeepSeek", deepseekApiKey)
		}
	}

	// --- Run API calls concurrently ---
	var wg sync.WaitGroup

	if o.usePerplexity {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var output string
			var err error
			if o.useLLMProxy {
				output, err = LLMProxyWrapperForProvider("Perplexity", o.promptText, proxyModelName(ProviderPerplexity, DefaultModels.Perplexity), false, o.rawMode)
			} else {
				output, err = PerplexityWrapper(o.promptText, false, o.rawMode)
			}
			if err != nil {
				fmt.Fprintf(os.Stderr, "Perplexity failed: %v\n", err)
				return
			}
			renderAtomically(output)
		}()
	}

	if o.useChatGPT {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var output string
			var err error
			if o.useLLMProxy {
				output, err = LLMProxyWrapperForProvider("ChatGPT", o.promptText, proxyModelName(ProviderChatGPT, string(DefaultModels.ChatGPT)), false, o.rawMode)
			} else {
				output, err = ChatGPTWrapper(o.promptText, false, o.rawMode)
			}
			if err != nil {
				label := "ChatGPT"
				if o.customOpenAIEndpoint {
					label = string(DefaultModels.ChatGPT)
				}
				fmt.Fprintf(os.Stderr, "%s failed: %v\n", label, err)
				return
			}
			renderAtomically(output)
		}()
	}

	if o.useGemini {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var output string
			var err error
			if o.useLLMProxy {
				output, err = LLMProxyWrapperForProvider("Gemini", o.promptText, proxyModelName(ProviderGemini, DefaultModels.Gemini), false, o.rawMode)
			} else {
				output, err = GeminiWrapper(o.promptText, false, o.rawMode)
			}
			if err != nil {
				fmt.Fprintf(os.Stderr, "Gemini failed: %v\n", err)
				return
			}
			renderAtomically(output)
		}()
	}

	if o.useCerebras {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var output string
			var err error
			if o.useLLMProxy {
				output, err = LLMProxyWrapperForProvider("Cerebras", o.promptText, proxyModelName(ProviderCerebras, DefaultModels.Cerebras), false, o.rawMode)
			} else {
				output, err = CerebrasWrapper(o.promptText, false, o.rawMode)
			}
			if err != nil {
				fmt.Fprintf(os.Stderr, "Cerebras failed: %v\n", err)
				return
			}
			renderAtomically(output)
		}()
	}

	if o.useClaude {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var output string
			var err error
			if o.useLLMProxy {
				output, err = LLMProxyWrapperForProvider("Claude", o.promptText, proxyModelName(ProviderClaude, DefaultModels.Claude), false, o.rawMode)
			} else {
				output, err = ClaudeWrapper(o.promptText, false, o.rawMode)
			}
			if err != nil {
				fmt.Fprintf(os.Stderr, "Claude failed: %v\n", err)
				return
			}
			renderAtomically(output)
		}()
	}

	if o.useDeepseek {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var output string
			var err error
			if o.useLLMProxy {
				output, err = LLMProxyWrapperForProvider("DeepSeek", o.promptText, proxyModelName(ProviderDeepseek, DefaultModels.Deepseek), false, o.rawMode)
			} else {
				output, err = DeepseekWrapper(o.promptText, false, o.rawMode)
			}
			if err != nil {
				fmt.Fprintf(os.Stderr, "DeepSeek failed: %v\n", err)
				return
			}
			renderAtomically(output)
		}()
	}

	// Pass-through models (requireProxyForPassthrough above has checked the proxy is
	// in use); the header names the provider, the prefix, and the status line the model
	for _, model := range o.passthroughModels {
		wg.Add(1)
		go func(model string) {
			defer wg.Done()
			output, err := LLMProxyWrapperForProvider(string(passthroughProvider(model)), o.promptText, model, false, o.rawMode)
			if err != nil {
				fmt.Fprintf(os.Stderr, "%s failed: %v\n", model, err)
				return
			}
			renderAtomically(output)
		}(model)
	}

	// Wait here ensures main doesn't exit before goroutines finish
	wg.Wait()
}

func core(o optionsStruct) {
	// Run any of the single option bits first: `gollm -i -h` asks for help, not a chat

	// PrintUsage
	if o.printUsage {
		fmt.Println(PrintUsage(isConnectedToInternet(), false))
		os.Exit(0)
	}

	// PrintAPIKeys
	if o.printAPIKeys {
		PrintAPIKeys()
		os.Exit(0)
	}

	// ListGeminiModels
	if o.listGeminiModels {
		fmt.Println(ListGeminiModels())
		os.Exit(0)
	}

	// ListOpenAIModels
	if o.listOpenAIModels {
		fmt.Println(ListOpenAIModels())
		os.Exit(0)
	}

	// ListAnthropicModels
	if o.listAnthropicModels {
		fmt.Println(ListAnthropicModels())
		os.Exit(0)
	}

	// Interactive mode
	if o.interactive {
		InteractiveSession(o)
		os.Exit(0)
	}

	// strip of any whitespace before getting length
	o.promptText = strings.TrimSpace(o.promptText)
	n := len([]rune(o.promptText))

	// Ask for input if we don't have any from stdin
	if n == 0 {
		o.promptText = readStdin(true)
	}

	callModels(o)
}

func main() {
	// handle args
	argc := len(os.Args)
	argv := os.Args

	// No arguments provided — show usage
	if argc <= 1 {
		fmt.Println(PrintUsage(isConnectedToInternet(), false))
		os.Exit(0)
	}

	opts, err := handleOpts(argv, argc)

	if err != nil {
		Fatalf("Issue reading arguments: %s", err)
	}

	if opts.printVersion {
		fmt.Println("gollm", version)
		os.Exit(0)
	}

	// various bits of functionality use the rawMode global so we update this here
	rawMode = opts.rawMode
	reasoningEffort = opts.reasoningEffort

	// Proxy is on by default when LLM_PROXY_URL is set; -x or OPENAI_BASE_URL bypasses it
	if opts.bypassLLMProxy || opts.customOpenAIEndpoint {
		opts.useLLMProxy = false
	} else if os.Getenv(llmProxyURLEnvVar) != "" {
		if CheckLLMProxyHealth() {
			opts.useLLMProxy = true
		} else {
			fmt.Fprintf(os.Stderr, "LLM Proxy at %s is unreachable, falling back to direct API calls.\n", getLLMProxyURL())
		}
	}
	opts.settleDefaultProvider()

	// get whatever is being piped in (but not in interactive mode)
	// a prompt argument and piped content are joined with a newline
	if !opts.interactive {
		if piped := readPipe(); piped != "" {
			if opts.promptText != "" {
				opts.promptText += "\n" + piped
			} else {
				opts.promptText = piped
			}
		}
	}

	// main bit of functionality
	core(opts)
}
