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

	"github.com/muesli/termenv"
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
	useMoonshot   bool
	// -m models for providers gollm has a client for, in command-line order; each
	// replaces its provider's DefaultModels entry when the models are called
	modelOverrides []modelOverride
	// -m models whose provider gollm has no client for (e.g. openrouter/openai/gpt-4o);
	// sent as given to LLM Proxy, so they need the proxy
	passthroughModels []string
	modelsImplied     bool // true when no model flags were given, so all but OnRequestProviders were selected
	// true when -i or -r was given with no model flag, so the one provider was picked by
	// GetPreferredProvider (the first with an API key) rather than named by the caller
	providerDefaulted    bool
	bypassLLMProxy       bool
	useLLMProxy          bool
	customOpenAIEndpoint bool // true when OPENAI_BASE_URL is set (bypasses proxy & targets only that endpoint)
	rawMode              bool
	reasoningEffort      string // -t: sent as reasoning_effort; "" sends none
	interactive          bool
	dryRun               bool // --dry-run: print what would be sent, and where, instead of sending it

	printUsage          bool
	printVersion        bool
	printDoctor         bool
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
const moonshotApiKey = "MOONSHOT_API_KEY"

// Suppress output for tests
// ... can be nice in development to turn this off for the full output in tests
const testingSuppressOutput = true

// if raw mode is enabled:
// - markdown is printed as-is rather than rendered with glamour
// - we don't need headers, footers or status lines
var rawMode bool = false

// reasoningEffort is the -t value, sent as reasoning_effort on OpenAI-protocol
// requests (ChatGPT, Cerebras, DeepSeek, Moonshot, OPENAI_BASE_URL, anything through LLM Proxy); "" sends none
var reasoningEffort string

// chatResends is whether the chat's messages will be sent again with later ones, as
// they are unless memory is off (see promptCacheOptions)
var chatResends bool

// version is set at build time via -ldflags "-X main.version=..."
var version = "dev"
var outputRenderMu sync.Mutex

// So we can point this to a noop for testing
var RenderWithGlamourPtr = RenderWithGlamour

// wrapText has RenderWithGlamour wrap lines between words, as interactive mode does.
// Elsewhere long lines are left to the terminal, so that copied text has no line
// breaks in it that the model didn't write.
var wrapText bool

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

// isConnectedToInternet is only consulted by --doctor,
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

func getMoonshotAPIKey() string {
	return os.Getenv(moonshotApiKey)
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

func GetMoonshotAPIKeyOrBail() string {
	ret := getMoonshotAPIKey()
	if ret == "" {
		Fatalf("%s is not set", moonshotApiKey)
	}
	return ret
}

// maskAPIKey hides all but the last four characters of an API key
// so --api-keys output is safe to show on a shared screen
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
	fmtStr := "\nPerplexity API key is: %s\nChatGPT API key is: %s\nGemini API key is: %s\nCerebras API key is: %s\nClaude API key is: %s\nDeepSeek API key is: %s\nMoonshot API key is: %s\n"
	fmt.Printf(fmtStr,
		maskAPIKey(getPerplexityAPIKey()),
		maskAPIKey(getChatGPTAPIKey()),
		maskAPIKey(getGeminiAPIKey()),
		maskAPIKey(getCerebrasAPIKey()),
		maskAPIKey(getClaudeAPIKey()),
		maskAPIKey(getDeepseekAPIKey()),
		maskAPIKey(getMoonshotAPIKey()),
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

	width := 0
	if _, _, ok := stdoutSize(); ok && wrapText {
		width = textWidth()
	}
	render, err := markdownRenderer()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error creating renderer: %v\n", err)
		os.Exit(1)
	}

	out, err := render(text, width)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error rendering markdown: %v\n", err)
		os.Exit(1)
	}

	fmt.Print(out)
}

// fmtDefaultModels lists each provider's model, keeping those a run with no model
// flag calls apart from the on-request ones (OnRequestProviders)
func fmtDefaultModels() string {
	var defaults, others strings.Builder
	var flags []string
	for _, pf := range providerFlags {
		b := &defaults
		if onRequest(pf.provider) {
			b = &others
			flags = append(flags, briefProviderFlag(pf.flag, pf.provider))
		}
		fmt.Fprintf(b, "- %s: %s\n", pf.provider, getDefaultModel(pf.provider))
	}
	s := "Default models:\n" + defaults.String()
	if others.Len() > 0 {
		s += fmt.Sprintf("\nOnly when asked for (%s):\n%s", joinList(append(flags, "-m"), "or"), others.String())
	}
	return s
}

// fmtProviderFlags is the help text's line for each provider flag
func fmtProviderFlags() string {
	var b strings.Builder
	for _, pf := range providerFlags {
		option := longProviderFlag(pf.provider)
		if pf.flag != "" {
			option = pf.flag + ", " + option
		}
		fmt.Fprintf(&b, "%s	use %s", option, pf.label)
		if onRequest(pf.provider) {
			b.WriteString(" (not called unless asked for, here or with -m)")
		}
		b.WriteString("\n")
	}
	return b.String()
}

// helpColumn is where every description in the help text starts: two spaces past
// the longest option, "-m, --model provider/model"
const helpColumn = 28

// alignHelp lines up the help text's descriptions. In the source a tab separates an
// option, its value if it has one, and its description (a continuation line starts
// with a tab); here the description is padded out to helpColumn with spaces, as tab
// stops would put it at a different column after a longer option.
func alignHelp(text string) string {
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		if tab := strings.LastIndex(line, "\t"); tab >= 0 {
			option := strings.ReplaceAll(line[:tab], "\t", " ")
			lines[i] = fmt.Sprintf("%-*s%s", helpColumn, option, line[tab+1:])
		}
	}
	return strings.Join(lines, "\n")
}

// envExamples are the environment variables gollm reads, with an example of how to
// set each, in display order (-h shows the ones not set, --doctor the state of all)
var envExamples = []struct {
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
	{moonshotApiKey, "For Moonshot (Kimi)", "your Moonshot API key here"},
	{llmProxyURLEnvVar, "For LLM Proxy (proxy enabled automatically when set, -b to bypass)", "http://localhost:8000/v1"},
}

// PrintUsage returns the help text. The "export ..." examples are shown only for
// environment variables that are not already set (whoever set them knows how);
// includeAllKeys shows every one regardless, which is how the README's copy is made.
func PrintUsage(includeAllKeys bool) string {
	usageFmt := `%s [options] [model]

options:
-h, --help	show (this) help
-v, --version	show version
-i, --interactive	interactive chat mode (requires single model, auto-selects first available); a prompt, if given, is sent as the first message
-b, --bypass	bypass LLM Proxy (proxy is used automatically when LLM_PROXY_URL is set)
-lg, --list-gemini	list Gemini models
-lo, --list-openai	list OpenAI models
-la, --list-anthropic	list Anthropic models
-r, --raw	raw mode: print only the response, as plain unrendered markdown (for scripts and pipes; one model, auto-selected like -i)
-t, --thinking	level	thinking level: none, minimal, low, medium, high, xhigh or max (sent as reasoning_effort on
	OpenAI-protocol requests: ChatGPT, Cerebras, DeepSeek, Moonshot, OPENAI_BASE_URL, and every model through LLM Proxy)
--dry-run	show which models would be called, by which route and with what prompt, but call none
--api-keys	show your API keys (masked, last four characters only)
--doctor	check your setup: API keys, LLM Proxy, internet connection, and how to use a custom endpoint

model:
%s-m, --model	provider/model	use a specific model, e.g. -m openai/gpt-6.2-sol (repeatable, one model per provider)
	(providers: openai or chatgpt, anthropic or claude, gemini, cerebras, perplexity, deepseek, moonshot;
	any other, e.g. openrouter/openai/gpt-4o, goes through LLM Proxy as given;
	with OPENAI_BASE_URL set, pass the endpoint's model ID directly, e.g. -m my-model)
`
	usage := alignHelp(fmt.Sprintf(usageFmt, "gollm", fmtProviderFlags()))

	var exports strings.Builder
	for _, e := range envExamples {
		if includeAllKeys || os.Getenv(e.name) == "" {
			fmt.Fprintf(&exports, "\n# %s\nexport %s=\"%s\"\n", e.heading, e.name, e.example)
		}
	}
	if exports.Len() > 0 {
		usage += "\nAPI keys should be set using the environment variables below:\n" + exports.String()
	}

	return usage + "\n" + fmtDefaultModels()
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

// prepareModels does everything a run does before it calls a model, for
// callModels and for a dry run alike: it applies the -m models, resolves the
// OPENAI_BASE_URL model and exits, as the run would, when something it needs is
// missing. It returns o with the providers to call; when the providers were
// implied, those with no API key are switched off (unless the proxy, which
// handles auth itself, is in use) and returned as skipped.
func prepareModels(o optionsStruct) (optionsStruct, []Provider) {
	// -m models take effect here, not while parsing arguments (see applyModelOverrides),
	// and pass-through models need the proxy whatever the caller checked
	applyModelOverrides(o)
	prepareCustomOpenAIModel(o)
	requireProxyForPassthrough(o)
	requireKeyForDefaultedProvider(o)

	var skipped []Provider
	if o.modelsImplied && !o.useLLMProxy {
		for _, p := range o.selectedProviders() {
			if !hasAPIKey(p) {
				*providerFlag(&o, p) = false
				skipped = append(skipped, p)
			}
		}
		if o.modelCount() == 0 {
			Fatalf("%s", noDefaultKeysMessage())
		}
	}

	// Check we have API keys as required (skip when using proxy or custom OPENAI_BASE_URL)
	if !o.useLLMProxy && !o.customOpenAIEndpoint {
		for _, p := range o.selectedProviders() {
			if !hasAPIKey(p) {
				Fatalf("Please set environment variable %s to use %s", directAPIs[p].keyEnvVar, p)
			}
		}
	}

	return o, skipped
}

func callModels(o optionsStruct) {
	o, skipped := prepareModels(o)
	for _, p := range skipped {
		fmt.Fprintf(os.Stderr, "Skipping %s (no API key set)\n", p)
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

	if o.useMoonshot {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var output string
			var err error
			if o.useLLMProxy {
				output, err = LLMProxyWrapperForProvider("Moonshot", o.promptText, proxyModelName(ProviderMoonshot, DefaultModels.Moonshot), false, o.rawMode)
			} else {
				output, err = MoonshotWrapper(o.promptText, false, o.rawMode)
			}
			if err != nil {
				fmt.Fprintf(os.Stderr, "Moonshot failed: %v\n", err)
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
		fmt.Println(PrintUsage(false))
		os.Exit(0)
	}

	// Doctor
	if o.printDoctor {
		fmt.Print(Doctor(isConnectedToInternet(), CheckLLMProxyHealth()))
		os.Exit(0)
	}

	// PrintAPIKeys
	if o.printAPIKeys {
		PrintAPIKeys()
		os.Exit(0)
	}

	// The model lists call their provider's API, so a dry run says where each
	// list would come from instead (-h and --api-keys call nothing, so they run as usual)

	// ListGeminiModels
	if o.listGeminiModels {
		if o.dryRun {
			fmt.Print(dryRunListPlan(ProviderGemini))
		} else {
			fmt.Println(ListGeminiModels())
		}
		os.Exit(0)
	}

	// ListOpenAIModels
	if o.listOpenAIModels {
		if o.dryRun {
			fmt.Print(dryRunListPlan(ProviderChatGPT))
		} else {
			fmt.Println(ListOpenAIModels())
		}
		os.Exit(0)
	}

	// ListAnthropicModels
	if o.listAnthropicModels {
		if o.dryRun {
			fmt.Print(dryRunListPlan(ProviderClaude))
		} else {
			fmt.Println(ListAnthropicModels())
		}
		os.Exit(0)
	}

	// Interactive mode
	if o.interactive {
		if o.dryRun {
			provider, model, _ := startInteractive(o)
			fmt.Print(dryRunInteractivePlan(o, provider, model))
		} else {
			InteractiveSession(o)
		}
		os.Exit(0)
	}

	// strip of any whitespace before getting length
	o.promptText = strings.TrimSpace(o.promptText)
	n := len([]rune(o.promptText))

	// A dry run makes the same checks as a run, then says what it would send.
	// It doesn't ask for a missing prompt: the plan says one would be asked for.
	if o.dryRun {
		o, skipped := prepareModels(o)
		fmt.Print(dryRunPlan(o, skipped))
		return
	}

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
		fmt.Println(PrintUsage(false))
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

	// Proxy is on by default when LLM_PROXY_URL is set; -b or OPENAI_BASE_URL bypasses it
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

	// get whatever is being piped in (but not in interactive mode, nor for -h and the
	// like, which use no prompt and would hang on a pipe that never closes)
	// a prompt argument and piped content are joined with a newline
	if !opts.interactive && !opts.singleAction() {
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
