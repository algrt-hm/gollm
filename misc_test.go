package main

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"reflect"
	"strings"
	"testing"

	"github.com/muesli/termenv"
)

func TestMain(m *testing.M) {
	// runGollm re-runs this test binary as gollm itself, so a test can drive
	// main() end to end against the code under test rather than a stale ./gollm
	if os.Getenv(runAsGollmEnvVar) == "1" {
		os.Args = append([]string{"gollm"}, os.Args[1:]...)
		main()
		os.Exit(0)
	}

	// OPENAI_BASE_URL, OPENAI_MODEL, and OPENAI_CUSTOM_API_KEY are per-command
	// overrides that change how handleOpts and the OpenAI client behave; tests
	// that want them set do so with t.Setenv.
	for _, k := range []string{openAIBaseURLEnvVar, openAIModelEnvVar, openAICustomAPIKeyEnvVar} {
		os.Unsetenv(k)
	}
	os.Exit(m.Run())
}

// checkCarriageReturns reads all the .go files in this directory and reports
// whether any contain ^M (test-support only, so it lives in the test file)
func checkCarriageReturns() bool {
	files, err := os.ReadDir(".")
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error reading directory: %v\n", err)
		return false
	}

	foundCarriageReturns := false

	for _, file := range files {
		if file.IsDir() {
			continue
		}

		filename := file.Name()
		if !strings.HasSuffix(filename, ".go") {
			continue
		}

		data, err := os.ReadFile(filename)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error reading file %s: %v\n", filename, err)
			continue
		}

		if strings.Contains(string(data), "\r") {
			fmt.Printf("%s: has carriage returns\n", filename)
			foundCarriageReturns = true
		}
	}

	return foundCarriageReturns
}

func getReadme() []string {
	data, err := os.ReadFile("README.md")
	if err != nil {
		return []string{}
	}
	return strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n")
}

func filletHelp(lines []string) []string {
	var result []string
	inCodeBlock := false
	capturing := false // only capture content from plain ``` blocks
	var currentBlock []string

	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		// Check if line starts with ``` to handle code blocks
		if strings.HasPrefix(trimmed, "```") {
			if inCodeBlock {
				// End of code block, add to result if capturing and not empty
				if capturing && len(currentBlock) > 0 {
					result = append(result, strings.Join(currentBlock, "\n"))
					currentBlock = []string{}
				}
				inCodeBlock = false
				capturing = false
			} else {
				inCodeBlock = true
				if trimmed == "```" {
					// Plain ``` block (no language specifier) - capture it
					capturing = true
					currentBlock = []string{}
				}
			}
		} else if capturing {
			// Inside a code block, add line to current block
			currentBlock = append(currentBlock, line)
		}
	}

	// Add the last block if it wasn't closed
	if inCodeBlock && len(currentBlock) > 0 {
		result = append(result, strings.Join(currentBlock, "\n"))
	}

	// Filter to only include multi-line code blocks
	var filteredResult []string
	for _, block := range result {
		if strings.Contains(block, "\n") {
			filteredResult = append(filteredResult, block)
		}
	}

	return filteredResult
}

func TestFilletHelp(t *testing.T) {
	// Here we essentially test that the README.md example of gollm -h updated and correct
	// Set all API keys so the dynamic "Setup:" section matches the README
	envVars := map[string]string{
		"PERPLEXITY_API_KEY": "test",
		"OPENAI_API_KEY":     "test",
		"GEMINI_API_KEY":     "test",
		"CEREBRAS_API_KEY":   "test",
		"ANTHROPIC_API_KEY":  "test",
		"DEEPSEEK_API_KEY":   "test",
		"MOONSHOT_API_KEY":   "test",
		"LLM_PROXY_URL":      "http://localhost:8000/v1",
	}
	for k, v := range envVars {
		key := k // capture for closure
		prev, had := os.LookupEnv(key)
		os.Setenv(key, v)
		if had {
			prevVal := prev // capture for closure
			t.Cleanup(func() { os.Setenv(key, prevVal) })
		} else {
			t.Cleanup(func() { os.Unsetenv(key) })
		}
	}

	ret := filletHelp(getReadme())

	// check that ret is a single slice
	if len(ret) != 1 {
		t.Errorf("Expected 1 slice, got %d", len(ret))
	}

	// check that the slice is non-empty
	if len(ret[0]) == 0 {
		t.Errorf("Expected non-empty slice, got empty slice")
	}

	helpFromReadme := ret[0]
	helpFromCode := PrintUsage(true)

	// remove leading and trailing whitespace
	helpFromReadme = strings.TrimSpace(helpFromReadme)
	helpFromCode = strings.TrimSpace(helpFromCode)

	// run through both strings and print the first rune where they differ, with 10 runes of context either side
	runesReadme := []rune(helpFromReadme)
	runesCode := []rune(helpFromCode)

	minLen := len(runesReadme)
	if len(runesCode) < minLen {
		minLen = len(runesCode)
	}

	for i := 0; i < minLen; i++ {
		if runesReadme[i] != runesCode[i] {
			start := i - 10
			if start < 0 {
				start = 0
			}
			end := i + 10
			if end > minLen {
				end = minLen
			}
			fmt.Printf("First difference at rune position %d\n", i)
			// show runes as they are and with integer representation
			fmt.Printf("rune at issue readme: %c code: %c\n", runesReadme[i], runesCode[i])
			fmt.Printf("rune at issue readme: %d code: %d\n", runesReadme[i], runesCode[i])
			fmt.Println("Context:")
			fmt.Printf("Readme:\n%s\n", string(runesReadme[start:end]))
			fmt.Printf("Code:\n%s\n", string(runesCode[start:end]))
			break
		}
	}

	if helpFromReadme != helpFromCode {
		t.Errorf("Expected help from readme to match help from code, help from readme is:\n%s\nhelp from code is:\n%s", helpFromReadme, helpFromCode)
	}
}

func TestHandleOpts(t *testing.T) {
	// utility to print argv for development
	printArgv := func(argv []string) {
		fmt.Printf("argv: %v\n", argv)
	}

	if testingSuppressOutput {
		printArgv = func(argv []string) {
			// don't print
		}
	}

	t.Run("prompt_only_argument", func(t *testing.T) {
		prompt := "Please tell me about yourself"

		// Test that the last argument can be considered a prompt
		expected := optionsStruct{
			useGemini:        false, // only when asked for
			usePerplexity:    false, // only when asked for
			useChatGPT:       true,
			useCerebras:      true,
			useClaude:        true,
			useDeepseek:      true,
			useMoonshot:      true,
			modelsImplied:    true,
			printUsage:       false,
			printAPIKeys:     false,
			listGeminiModels: false,
			listOpenAIModels: false,

			promptText: prompt,
		}

		// Prompt as only arg
		// all models as none selected through args
		argv := []string{prompt}
		printArgv(argv)

		ret, err := handleOpts(argv, len(argv))
		if err != nil {
			t.Errorf("Expected no error, got %v", err)
		}
		if !reflect.DeepEqual(ret, expected) {
			t.Errorf("\nExpected %+v\nGot %+v", expected, ret)
		}
	})

	t.Run("multiple_model_flags_with_prompt", func(t *testing.T) {
		// If we want ChatGPT and Gemini ...
		expectedPrompt := "Expected prompt"

		expected := optionsStruct{
			useGemini:        true,
			usePerplexity:    false,
			useChatGPT:       true,
			useCerebras:      false,
			printUsage:       false,
			printAPIKeys:     false,
			listGeminiModels: false,
			listOpenAIModels: false,

			promptText: expectedPrompt,
		}

		// -o and -g with prompt
		argv := []string{"gollm", "-o", "-g", expectedPrompt}
		printArgv(argv)

		ret, err := handleOpts(argv, len(argv))
		if err != nil {
			t.Errorf("Expected no error, got %v", err)
		}
		if !reflect.DeepEqual(ret, expected) {
			t.Errorf("\nExpected %+v\nGot %+v", expected, ret)
		}
	})

	t.Run("single_string_arg_with_a_dash_is_a_prompt", func(t *testing.T) {
		// this should be handled ok and not regard the dash as a flag
		prompt := "How should I think about objectively researching the best technology start-ups in the UK?"
		argv := []string{prompt}
		printArgv(argv)

		expected := optionsStruct{
			useGemini:        false, // only when asked for
			usePerplexity:    false, // only when asked for
			useChatGPT:       true,
			useCerebras:      true,
			useClaude:        true,
			useDeepseek:      true,
			useMoonshot:      true,
			modelsImplied:    true,
			printUsage:       false,
			printAPIKeys:     false,
			listGeminiModels: false,
			listOpenAIModels: false,

			promptText: prompt,
		}

		ret, err := handleOpts(argv, len(argv))
		if err != nil {
			t.Errorf("Expected no error, got %v", err)
		}
		if !reflect.DeepEqual(ret, expected) {
			t.Errorf("\nExpected %+v\nGot %+v", expected, ret)
		}

	})

	t.Run("potential_flag_in_prompt_as_last_arg", func(t *testing.T) {
		// gollm -c 'How to get not-a-time value for Pandas in python'
		// previously yielded the API keys so this is the test for the fix

		prompt := "How to get not-a-time value for Pandas in python"

		argv := []string{"gollm", "-c", prompt}
		printArgv(argv)

		expected := optionsStruct{
			useGemini:        false,
			usePerplexity:    false,
			useChatGPT:       false,
			useCerebras:      true,
			printUsage:       false,
			printAPIKeys:     false,
			listGeminiModels: false,
			listOpenAIModels: false,

			promptText: prompt,
		}

		ret, err := handleOpts(argv, len(argv))
		if err != nil {
			t.Errorf("Expected no error, got %v", err)
		}
		if !reflect.DeepEqual(ret, expected) {
			t.Errorf("\nExpected %+v\nGot %+v", expected, ret)
		}
	})

	t.Run("use_gemini", func(t *testing.T) {
		// gollm -g 'Does MCP work with load-balancers etc?'

		prompt := "Does MCP work with load-balancers etc?"

		argv := []string{"gollm", "-g", prompt}
		printArgv(argv)

		expected := optionsStruct{
			useGemini:        true,
			usePerplexity:    false,
			useChatGPT:       false,
			useCerebras:      false,
			printUsage:       false,
			printAPIKeys:     false,
			listGeminiModels: false,
			listOpenAIModels: false,

			promptText: prompt,
		}

		ret, err := handleOpts(argv, len(argv))
		if err != nil {
			t.Errorf("Expected no error, got %v", err)
		}
		if !reflect.DeepEqual(ret, expected) {
			t.Errorf("\nExpected %+v\nGot %+v", expected, ret)
		}
	})
}

func TestNoArgsShowsUsage(t *testing.T) {
	// gollm with no arguments should show usage
	// This is handled in main() before handleOpts is called, so we test the
	// built binary directly
	out, err := exec.Command("./gollm").CombinedOutput()
	if err != nil {
		t.Fatalf("Expected gollm with no args to exit cleanly, got error: %v", err)
	}
	output := string(out)
	if !strings.Contains(output, "show (this) help") {
		t.Errorf("Expected usage output, got:\n%s", output)
	}
}

func TestVersionFlag(t *testing.T) {
	for _, flag := range []string{"-v", "--version"} {
		opts, err := handleOpts([]string{"gollm", flag}, 2)
		if err != nil {
			t.Fatalf("handleOpts(%s) returned error: %v", flag, err)
		}
		if !opts.printVersion {
			t.Errorf("Expected %s to set printVersion", flag)
		}
	}
}

func TestCheckCarriageReturns(t *testing.T) {
	// check testSillyWin returns false
	// This test assumes there are no .go files with carriage returns in the current directory.
	got := checkCarriageReturns()
	if got {
		t.Errorf("Expected checkCarriageReturns to return false, got true")
	}
}

func TestInteractiveModeFlags(t *testing.T) {
	t.Run("interactive_with_single_model_flag", func(t *testing.T) {
		// gollm -i -a should use Claude in interactive mode
		argv := []string{"gollm", "-i", "-a"}

		ret, err := handleOpts(argv, len(argv))
		if err != nil {
			t.Errorf("Expected no error, got %v", err)
		}

		if !ret.interactive {
			t.Errorf("Expected interactive to be true")
		}
		if !ret.useClaude {
			t.Errorf("Expected useClaude to be true")
		}
	})

	t.Run("interactive_with_multiple_models_should_error", func(t *testing.T) {
		// gollm -i -a -o should error (multiple models)
		argv := []string{"gollm", "-i", "-a", "-o"}

		_, err := handleOpts(argv, len(argv))
		if err == nil {
			t.Errorf("Expected error for multiple models in interactive mode")
		}
	})
}

func TestIsDarkBackground(t *testing.T) {
	cases := []struct {
		name string
		c    termenv.Color
		want bool
	}{
		// COLORFGBG fallback (tmux/screen): raw ANSI slots, Vim's rule.
		{"ansi 0 black", termenv.ANSIColor(0), true},
		{"ansi 6 cyan", termenv.ANSIColor(6), true},
		{"ansi 7 white", termenv.ANSIColor(7), false},
		{"ansi 8 solarized dark bg", termenv.ANSIColor(8), true},
		{"ansi 15 solarized light bg", termenv.ANSIColor(15), false},
		// OSC 11 query succeeded: real RGB values.
		{"rgb solarized dark base03", termenv.RGBColor("#002b36"), true},
		{"rgb solarized light base3", termenv.RGBColor("#fdf6e3"), false},
		{"rgb black", termenv.RGBColor("#000000"), true},
		{"rgb white", termenv.RGBColor("#ffffff"), false},
		// Unknown: assume dark, the common terminal default.
		{"no colour", termenv.NoColor{}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := isDarkBackground(tc.c); got != tc.want {
				t.Errorf("isDarkBackground(%v) = %v, want %v", tc.c, got, tc.want)
			}
		})
	}
}

func TestPrintUsageHidesSetEnvExamples(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "test")
	t.Setenv("ANTHROPIC_API_KEY", "")

	usage := PrintUsage(false)
	if strings.Contains(usage, `export OPENAI_API_KEY=`) {
		t.Errorf("expected no export example for a set variable, got:\n%s", usage)
	}
	if !strings.Contains(usage, `export ANTHROPIC_API_KEY=`) {
		t.Errorf("expected an export example for an unset variable, got:\n%s", usage)
	}

	all := PrintUsage(true)
	if !strings.Contains(all, `export OPENAI_API_KEY=`) {
		t.Errorf("expected includeAllKeys to show every export example, got:\n%s", all)
	}
}

func TestPrintUsageNoEnvHeadingWhenAllSet(t *testing.T) {
	for _, k := range []string{"PERPLEXITY_API_KEY", "OPENAI_API_KEY", "GEMINI_API_KEY", "CEREBRAS_API_KEY", "ANTHROPIC_API_KEY", "DEEPSEEK_API_KEY", "MOONSHOT_API_KEY", "LLM_PROXY_URL"} {
		t.Setenv(k, "test")
	}
	usage := PrintUsage(false)
	if strings.Contains(usage, "API keys should be set") {
		t.Errorf("expected no environment variable heading when everything is set, got:\n%s", usage)
	}
	if strings.Contains(usage, "You already have") || strings.Contains(usage, "Custom OpenAI-compatible endpoint") {
		t.Errorf("expected the setup details to be left to --doctor, got:\n%s", usage)
	}
}

func TestParseModelSpec(t *testing.T) {
	cases := []struct {
		spec     string
		provider Provider
		model    string
	}{
		{"openai/gpt-6.2-sol", ProviderChatGPT, "gpt-6.2-sol"},
		{"anthropic/claude-sonnet-5", ProviderClaude, "claude-sonnet-5"},
		{"deepseek/deepseek-v4-flash", ProviderDeepseek, "deepseek-v4-flash"},
		{"moonshot/kimi-k3.1-pro", ProviderMoonshot, "kimi-k3.1-pro"},
		// gollm's own provider names work too, in any case
		{"ChatGPT/gpt-5.4", ProviderChatGPT, "gpt-5.4"},
		{"Claude/claude-opus-5", ProviderClaude, "claude-opus-5"},
		{"DeepSeek/deepseek-v4-flash", ProviderDeepseek, "deepseek-v4-flash"},
		{"OPENAI/gpt-5.4", ProviderChatGPT, "gpt-5.4"},
		{" openai/gpt-5.4 ", ProviderChatGPT, "gpt-5.4"},
		// Gemini models get the models/ prefix the SDK, the proxy and AvailableModels use
		{"gemini/gemini-3.5-flash", ProviderGemini, "models/gemini-3.5-flash"},
		{"gemini/models/gemini-3.5-flash", ProviderGemini, "models/gemini-3.5-flash"},
		// anything else is a pass-through: the provider is the lower-cased prefix and
		// the model is the whole spec, which the proxy takes as given
		{"openrouter/openai/gpt-4o", Provider("openrouter"), "openrouter/openai/gpt-4o"},
		{"OpenRouter/openai/gpt-4o", Provider("openrouter"), "openrouter/openai/gpt-4o"},
	}
	for _, c := range cases {
		provider, model, err := parseModelSpec(c.spec)
		if err != nil {
			t.Errorf("parseModelSpec(%q): unexpected error %v", c.spec, err)
			continue
		}
		if provider != c.provider || model != c.model {
			t.Errorf("parseModelSpec(%q) = %s, %q; want %s, %q", c.spec, provider, model, c.provider, c.model)
		}
	}
	for _, bad := range []string{"", "gpt-6.2-sol", "openai/", "/gpt-4o", "/"} {
		if _, _, err := parseModelSpec(bad); err == nil {
			t.Errorf("parseModelSpec(%q): expected an error", bad)
		}
	}
}

func TestHandleOptsModelFlag(t *testing.T) {
	saved := DefaultModels
	t.Cleanup(func() { DefaultModels = saved })

	argv := []string{"gollm", "-m", "openai/gpt-6.2-sol", "hello there"}
	opts, err := handleOpts(argv, len(argv))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !opts.useChatGPT || opts.useClaude || opts.useGemini || opts.modelsImplied {
		t.Errorf("expected only ChatGPT selected, got %+v", opts)
	}
	want := []modelOverride{{ProviderChatGPT, "gpt-6.2-sol"}}
	if !reflect.DeepEqual(opts.modelOverrides, want) {
		t.Errorf("expected overrides %v, got %v", want, opts.modelOverrides)
	}
	if opts.promptText != "hello there" {
		t.Errorf("expected prompt 'hello there', got %q", opts.promptText)
	}

	// parsing changes nothing, so -h still reports the built-in default
	if DefaultModels != saved {
		t.Errorf("handleOpts changed DefaultModels: %+v", DefaultModels)
	}
	// the override takes effect only when the models are about to be called
	applyModelOverrides(opts)
	if string(DefaultModels.ChatGPT) != "gpt-6.2-sol" {
		t.Errorf("expected ChatGPT model gpt-6.2-sol after applyModelOverrides, got %s", DefaultModels.ChatGPT)
	}
	if got := proxyModelName(ProviderChatGPT, string(DefaultModels.ChatGPT)); got != "openai/gpt-6.2-sol" {
		t.Errorf("unexpected proxy model name %q", got)
	}
}

func TestHandleOptsModelFlagGollmProviderName(t *testing.T) {
	// gollm's own provider name as the prefix selects that provider; it is never a
	// pass-through (Provider("Claude") would otherwise collide with ProviderClaude)
	argv := []string{"gollm", "-m", "Claude/claude-sonnet-5", "hi"}
	opts, err := handleOpts(argv, len(argv))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !opts.useClaude || len(opts.passthroughModels) != 0 {
		t.Errorf("expected Claude selected with no pass-through, got %+v", opts)
	}
	if want := []modelOverride{{ProviderClaude, "claude-sonnet-5"}}; !reflect.DeepEqual(opts.modelOverrides, want) {
		t.Errorf("expected overrides %v, got %v", want, opts.modelOverrides)
	}
}

func TestHandleOptsModelFlagLastArgNotPrompt(t *testing.T) {
	// with piped input the model value may be the last arg; it must not become the prompt
	argv := []string{"gollm", "-r", "-m", "gemini/gemini-3.5-flash"}
	opts, err := handleOpts(argv, len(argv))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if opts.promptText != "" {
		t.Errorf("expected no prompt, got %q", opts.promptText)
	}
	if want := []modelOverride{{ProviderGemini, "models/gemini-3.5-flash"}}; !opts.useGemini || !reflect.DeepEqual(opts.modelOverrides, want) {
		t.Errorf("expected Gemini with models/gemini-3.5-flash, got %v %v", opts.useGemini, opts.modelOverrides)
	}
}

func TestHandleOptsModelFlagMultiple(t *testing.T) {
	argv := []string{"gollm", "-m", "anthropic/claude-sonnet-5", "-m", "deepseek/deepseek-v4-flash", "hi"}
	opts, err := handleOpts(argv, len(argv))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !opts.useClaude || !opts.useDeepseek || opts.useChatGPT {
		t.Errorf("expected Claude and DeepSeek only, got %+v", opts)
	}
	want := []modelOverride{{ProviderClaude, "claude-sonnet-5"}, {ProviderDeepseek, "deepseek-v4-flash"}}
	if !reflect.DeepEqual(opts.modelOverrides, want) {
		t.Errorf("expected overrides %v, got %v", want, opts.modelOverrides)
	}
}

func TestHandleOptsModelFlagSameProviderTwice(t *testing.T) {
	// a second -m for the same provider would silently replace the first, so it is refused
	argv := []string{"gollm", "-m", "openai/gpt-5.4", "-m", "ChatGPT/o3", "compare"}
	_, err := handleOpts(argv, len(argv))
	if err == nil {
		t.Fatal("expected an error for two -m models on one provider")
	}
	for _, want := range []string{"ChatGPT", "gpt-5.4", "o3"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("expected the error to name %q, got %q", want, err)
		}
	}
}

func TestHandleOptsModelFlagErrors(t *testing.T) {
	cases := [][]string{
		{"gollm", "-m"},
		{"gollm", "-m", "gpt-6.2-sol", "hi"},
		{"gollm", "-m", "openai/", "hi"},
		{"gollm", "-m", "/gpt-4o", "hi"},
	}
	for _, argv := range cases {
		if _, err := handleOpts(argv, len(argv)); err == nil {
			t.Errorf("expected error for %v", argv)
		}
	}
}

func TestHandleOptsModelFlagPassthrough(t *testing.T) {
	argv := []string{"gollm", "-m", "OpenRouter/openai/gpt-4o-mini", "-m", "openai/gpt-5.4", "hi"}
	opts, err := handleOpts(argv, len(argv))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	// the prefix is lower-cased, so the provider derived from it is consistent everywhere
	if !reflect.DeepEqual(opts.passthroughModels, []string{"openrouter/openai/gpt-4o-mini"}) {
		t.Errorf("unexpected pass-through models %v", opts.passthroughModels)
	}
	if got := passthroughProvider(opts.passthroughModels[0]); got != Provider("openrouter") {
		t.Errorf("expected provider openrouter, got %q", got)
	}
	if !opts.useChatGPT || opts.useClaude || opts.modelsImplied {
		t.Errorf("expected ChatGPT plus the pass-through only, got %+v", opts)
	}
	if opts.promptText != "hi" {
		t.Errorf("expected prompt 'hi', got %q", opts.promptText)
	}

	// interactive mode counts a pass-through model as its one model
	argv = []string{"gollm", "-i", "-m", "openrouter/openai/gpt-4o-mini"}
	if _, err := handleOpts(argv, len(argv)); err != nil {
		t.Errorf("expected interactive with one pass-through model to be accepted, got %v", err)
	}
	argv = []string{"gollm", "-i", "-m", "openrouter/openai/gpt-4o-mini", "-o"}
	if _, err := handleOpts(argv, len(argv)); err == nil {
		t.Errorf("expected interactive with two models to be refused")
	}
}

func TestPassthroughProxyError(t *testing.T) {
	spec := "openrouter/openai/gpt-4o"

	if msg := passthroughProxyError(optionsStruct{passthroughModels: []string{spec}, useLLMProxy: true}); msg != "" {
		t.Errorf("expected no error with the proxy in use, got %q", msg)
	}
	if msg := passthroughProxyError(optionsStruct{useChatGPT: true}); msg != "" {
		t.Errorf("expected no error without pass-through models, got %q", msg)
	}

	// each of the three ways of having no proxy gets its own remedy
	bypassed := optionsStruct{passthroughModels: []string{spec}, bypassLLMProxy: true}
	if msg := passthroughProxyError(bypassed); !strings.Contains(msg, "-b") || !strings.Contains(msg, spec) {
		t.Errorf("expected the -b explanation naming the model, got %q", msg)
	}

	t.Setenv(llmProxyURLEnvVar, "")
	noProxy := optionsStruct{passthroughModels: []string{spec}}
	if msg := passthroughProxyError(noProxy); !strings.Contains(msg, "set "+llmProxyURLEnvVar) {
		t.Errorf("expected to be told to set the variable, got %q", msg)
	}

	t.Setenv(llmProxyURLEnvVar, "http://proxy.test:6969/v1")
	msg := passthroughProxyError(noProxy)
	if !strings.Contains(msg, "http://proxy.test:6969/v1") || strings.Contains(msg, "set "+llmProxyURLEnvVar) {
		t.Errorf("expected the unreachable-proxy explanation, got %q", msg)
	}
}

func TestSelectedProviders(t *testing.T) {
	o := optionsStruct{useClaude: true, useDeepseek: true, passthroughModels: []string{"openrouter/x"}}
	if got := o.selectedProviders(); !reflect.DeepEqual(got, []Provider{ProviderClaude, ProviderDeepseek}) {
		t.Errorf("unexpected selected providers %v", got)
	}
	if o.modelCount() != 3 {
		t.Errorf("expected 3 models, got %d", o.modelCount())
	}
	if providerFlag(&o, Provider("openrouter")) != nil {
		t.Error("expected no flag for a pass-through provider")
	}
	*providerFlag(&o, ProviderGemini) = true
	if !o.useGemini {
		t.Error("expected providerFlag to address the Gemini flag")
	}
}

func TestIsKnownModel(t *testing.T) {
	cases := []struct {
		provider Provider
		model    string
		want     bool
	}{
		{ProviderChatGPT, "gpt-5.4", true},
		{ProviderChatGPT, "gpt-7-sol", false},
		{ProviderGemini, "models/gemini-3.5-flash", true},
		// parseModelSpec adds the models/ prefix, so the bare form is not a listed model
		{ProviderGemini, "gemini-3.5-flash", false},
		{ProviderClaude, "claude-opus-5", true},
		{Provider("openrouter"), "anything", false},
	}
	for _, c := range cases {
		if got := isKnownModel(c.provider, c.model); got != c.want {
			t.Errorf("isKnownModel(%s, %q) = %v, want %v", c.provider, c.model, got, c.want)
		}
	}
}

func TestHandleOptsRawFlag(t *testing.T) {
	argv := []string{"gollm", "-r", "-o", "hello"}
	opts, err := handleOpts(argv, len(argv))
	if err != nil {
		t.Fatalf("handleOpts: %v", err)
	}
	if !opts.rawMode {
		t.Errorf("rawMode = false, want true")
	}
	if opts.promptText != "hello" {
		t.Errorf("promptText = %q, want %q", opts.promptText, "hello")
	}
}

func TestRenderWithGlamourRaw(t *testing.T) {
	old := rawMode
	rawMode = true
	defer func() { rawMode = old }()

	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	stdout := os.Stdout
	os.Stdout = w
	// restore even if RenderWithGlamour panics, or every later test writes to a closed pipe
	defer func() { os.Stdout = stdout }()
	RenderWithGlamour("# Title\n\n**bold**")
	RenderWithGlamour("- item\n")
	w.Close()
	os.Stdout = stdout

	got, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	want := "# Title\n\n**bold**\n- item\n"
	if string(got) != want {
		t.Errorf("raw output = %q, want %q", string(got), want)
	}
}

// Options gollm does not have are refused rather than ignored: the retired -l and
// -rl say so, so an old `gollm -rl 3` can't become the prompt "3" sent to every
// provider (-q lives on as an alias for -r, tested with raw mode below)
func TestHandleOptsUnknownFlag(t *testing.T) {
	cases := []struct {
		argv []string
		want string
	}{
		{[]string{"gollm", "-l"}, "removed"},
		{[]string{"gollm", "-rl", "3"}, "removed"},
		{[]string{"gollm", "-o", "-z", "hi"}, "unknown option -z"},
		{[]string{"gollm", "-o", "--verbose"}, "unknown option --verbose"},
	}
	for _, c := range cases {
		_, err := handleOpts(c.argv, len(c.argv))
		if err == nil {
			t.Errorf("handleOpts(%v): expected an error, got none", c.argv[1:])
			continue
		}
		if !strings.Contains(err.Error(), c.want) {
			t.Errorf("handleOpts(%v): error %q does not mention %q", c.argv[1:], err, c.want)
		}
	}

	// a bare word that isn't last is still ignored, and -m's value is never an option
	for _, argv := range [][]string{
		{"gollm", "word", "-o", "hi"},
		{"gollm", "-m", "openai/gpt-4o", "hi"},
	} {
		if _, err := handleOpts(argv, len(argv)); err != nil {
			t.Errorf("handleOpts(%v): unexpected error %v", argv[1:], err)
		}
	}
}

// singleAction is true for the flags that print something and exit, and for
// nothing else; handleOpts uses it to keep raw mode's "using X" note off those runs
func TestSingleAction(t *testing.T) {
	for _, flag := range []string{"-h", "--help", "-v", "--version", "--api-keys", "-lg", "-lo", "-la", "--list-gemini", "--list-openai", "--list-anthropic"} {
		argv := []string{"gollm", "-r", flag}
		opts, err := handleOpts(argv, len(argv))
		if err != nil {
			t.Fatalf("handleOpts(-r %s): %v", flag, err)
		}
		if !opts.singleAction() {
			t.Errorf("singleAction() with %s = false, want true", flag)
		}
	}
	for _, argv := range [][]string{{"gollm", "-o", "hi"}, {"gollm", "-i", "-o"}, {"gollm", "-m", "openrouter/openai/gpt-4o", "hi"}} {
		opts, err := handleOpts(argv, len(argv))
		if err != nil {
			t.Fatalf("handleOpts(%v): %v", argv[1:], err)
		}
		if opts.singleAction() {
			t.Errorf("singleAction() with %v = true, want false", argv[1:])
		}
	}
}

// Raw mode prints the response with no header, so like -i it needs exactly one model
func TestHandleOptsRawModeModels(t *testing.T) {
	argv := []string{"gollm", "-r", "hi"}
	opts, err := handleOpts(argv, len(argv))
	if err != nil {
		t.Fatalf("handleOpts(-r): %v", err)
	}
	if opts.modelsImplied {
		t.Error("-r alone should pick one provider, not imply all of them")
	}
	if n := opts.modelCount(); n != 1 {
		t.Errorf("-r alone selected %d models, want 1", n)
	}
	if opts.promptText != "hi" {
		t.Errorf("promptText = %q, want %q", opts.promptText, "hi")
	}
	if !opts.providerDefaulted {
		t.Error("-r alone should record that its provider was defaulted")
	}
	argv = []string{"gollm", "-r", "-o", "hi"}
	if opts, err := handleOpts(argv, len(argv)); err != nil {
		t.Fatalf("handleOpts(-r -o): %v", err)
	} else if opts.providerDefaulted {
		t.Error("-r -o names its provider, so providerDefaulted should be false")
	}
	argv = []string{"gollm", "-i"}
	if opts, err := handleOpts(argv, len(argv)); err != nil {
		t.Fatalf("handleOpts(-i): %v", err)
	} else if !opts.providerDefaulted {
		t.Error("-i alone should record that its provider was defaulted")
	}

	opts, err = handleOpts([]string{"gollm", "--interactive", "-a"}, 3)
	if err != nil || !opts.interactive || !opts.useClaude {
		t.Errorf("--interactive -a: interactive=%v useClaude=%v err=%v", opts.interactive, opts.useClaude, err)
	}

	// every spelling of the bypass selects the route only, never a model
	for _, flag := range []string{"-b", "--bypass", "-x"} {
		opts, err := handleOpts([]string{"gollm", flag, "hi"}, 3)
		if err != nil || !opts.bypassLLMProxy || !opts.modelsImplied || opts.promptText != "hi" {
			t.Errorf("%s: bypass=%v implied=%v prompt=%q err=%v", flag, opts.bypassLLMProxy, opts.modelsImplied, opts.promptText, err)
		}
	}

	// --raw is the long form, and -q, raw mode's old name, an alias
	opts, err = handleOpts([]string{"gollm", "--raw", "-o", "hi"}, 4)
	if err != nil || !opts.rawMode || !opts.useChatGPT || opts.promptText != "hi" {
		t.Errorf("--raw -o hi: rawMode=%v useChatGPT=%v promptText=%q err=%v", opts.rawMode, opts.useChatGPT, opts.promptText, err)
	}

	argv = []string{"gollm", "-q", "-o", "hi"}
	if opts, err := handleOpts(argv, len(argv)); err != nil {
		t.Errorf("handleOpts(-q -o): %v", err)
	} else if !opts.rawMode || !opts.useChatGPT || opts.promptText != "hi" {
		t.Errorf("-q -o hi: rawMode=%v useChatGPT=%v promptText=%q, want true/true/hi", opts.rawMode, opts.useChatGPT, opts.promptText)
	}

	for _, argv := range [][]string{
		{"gollm", "-r", "-a", "-o", "hi"},
		{"gollm", "-r", "-o", "-a", "hi"},
		{"gollm", "-r", "-o", "-m", "openrouter/openai/gpt-4o"},
	} {
		if _, err := handleOpts(argv, len(argv)); err == nil {
			t.Errorf("handleOpts(%v): expected an error for more than one model in raw mode", argv[1:])
		} else if !strings.Contains(err.Error(), "raw mode (-r)") {
			t.Errorf("handleOpts(%v): error %q should name raw mode", argv[1:], err)
		}
	}
}

// A provider picked by GetPreferredProvider that has no key means no provider has
// one, so the run should say "no API keys" rather than name that provider's variable.
// The proxy supplies keys itself, and a provider the caller named is their business.
func TestDefaultedProviderKeyError(t *testing.T) {
	t.Setenv("CEREBRAS_API_KEY", "")
	defaulted := optionsStruct{useCerebras: true, providerDefaulted: true}
	if got := defaultedProviderKeyError(defaulted); got != noAPIKeysMessage {
		t.Errorf("defaulted provider with no key: got %q, want the no-API-keys message", got)
	}

	viaProxy := defaulted
	viaProxy.useLLMProxy = true
	if got := defaultedProviderKeyError(viaProxy); got != "" {
		t.Errorf("proxy mode needs no local key, got %q", got)
	}

	named := optionsStruct{useCerebras: true}
	if got := defaultedProviderKeyError(named); got != "" {
		t.Errorf("a provider the caller named is left to its own wrapper, got %q", got)
	}

	t.Setenv("CEREBRAS_API_KEY", "test")
	if got := defaultedProviderKeyError(defaulted); got != "" {
		t.Errorf("defaulted provider with a key is fine, got %q", got)
	}
}

func TestFinishedDueTo(t *testing.T) {
	for _, r := range []string{"stop", "STOP", "end_turn"} {
		if got := finishedDueTo(r); got != "" {
			t.Errorf("finishedDueTo(%q) = %q, want empty", r, got)
		}
	}
	if got, want := finishedDueTo("length"), ", finished due to: length"; got != want {
		t.Errorf("finishedDueTo(\"length\") = %q, want %q", got, want)
	}
}

// Through the proxy no API key is needed, so a defaulted provider becomes the
// top preference; without it the key-based choice from handleOpts stands
func TestSettleDefaultProvider(t *testing.T) {
	viaProxy := optionsStruct{interactive: true, useCerebras: true, providerDefaulted: true, useLLMProxy: true}
	viaProxy.settleDefaultProvider()
	if got := viaProxy.selectedProviders(); len(got) != 1 || got[0] != ProviderPreference[0] {
		t.Errorf("via proxy: selected %v, want [%s]", got, ProviderPreference[0])
	}

	direct := optionsStruct{interactive: true, useCerebras: true, providerDefaulted: true}
	direct.settleDefaultProvider()
	if got := direct.selectedProviders(); len(got) != 1 || got[0] != ProviderCerebras {
		t.Errorf("direct: selected %v, want [Cerebras]", got)
	}

	named := optionsStruct{interactive: true, useCerebras: true, useLLMProxy: true}
	named.settleDefaultProvider()
	if got := named.selectedProviders(); len(got) != 1 || got[0] != ProviderCerebras {
		t.Errorf("named -c: selected %v, want [Cerebras]", got)
	}
}

func TestHandleOptsCustomOpenAIBaseURL(t *testing.T) {
	t.Setenv("OPENAI_BASE_URL", "http://127.0.0.1:8080/v1")

	t.Run("bare_prompt_selects_only_custom_endpoint", func(t *testing.T) {
		argv := []string{"gollm", "hello"}
		opts, err := handleOpts(argv, len(argv))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !opts.customOpenAIEndpoint || !opts.useChatGPT || opts.modelsImplied || opts.providerDefaulted {
			t.Errorf("unexpected flags: %+v", opts)
		}
		if opts.useClaude || opts.useGemini || opts.usePerplexity || opts.useCerebras || opts.useDeepseek || opts.useMoonshot {
			t.Errorf("expected only ChatGPT selected, got %+v", opts)
		}
		if opts.promptText != "hello" {
			t.Errorf("promptText = %q, want %q", opts.promptText, "hello")
		}
	})

	t.Run("bare_and_slashed_model_names_accepted_verbatim", func(t *testing.T) {
		for _, model := range []string{"llm_auto-big", "meta-llama/Llama-3.3-70B-Instruct", "openai/gpt-4o"} {
			argv := []string{"gollm", "-m", model, "hi"}
			opts, err := handleOpts(argv, len(argv))
			if err != nil {
				t.Fatalf("model %q: unexpected error: %v", model, err)
			}
			want := []modelOverride{{ProviderChatGPT, model}}
			if !reflect.DeepEqual(opts.modelOverrides, want) {
				t.Errorf("model %q: overrides = %v, want %v", model, opts.modelOverrides, want)
			}
			if len(opts.passthroughModels) != 0 {
				t.Errorf("model %q: expected no passthroughModels, got %v", model, opts.passthroughModels)
			}
		}
	})

	t.Run("duplicate_model_flag_rejected", func(t *testing.T) {
		argv := []string{"gollm", "-m", "a", "-m", "b", "hi"}
		if _, err := handleOpts(argv, len(argv)); err == nil {
			t.Error("expected error for duplicate -m with OPENAI_BASE_URL")
		}
	})

	t.Run("interactive_and_raw_select_custom_endpoint", func(t *testing.T) {
		for _, argv := range [][]string{{"gollm", "-i"}, {"gollm", "-r", "hi"}, {"gollm", "-o", "hi"}} {
			opts, err := handleOpts(argv, len(argv))
			if err != nil {
				t.Fatalf("handleOpts(%v): unexpected error: %v", argv, err)
			}
			if !opts.customOpenAIEndpoint || !opts.useChatGPT || opts.providerDefaulted {
				t.Errorf("handleOpts(%v): unexpected opts %+v", argv, opts)
			}
		}
	})

	t.Run("non_openai_provider_flags_rejected", func(t *testing.T) {
		for _, flag := range []string{"-g", "-p", "-c", "-a", "-d", "--moonshot"} {
			argv := []string{"gollm", flag, "hi"}
			_, err := handleOpts(argv, len(argv))
			if err == nil {
				t.Errorf("flag %s: expected error while OPENAI_BASE_URL is set", flag)
			} else if !strings.Contains(err.Error(), "OPENAI_BASE_URL") {
				t.Errorf("flag %s: error %q should mention OPENAI_BASE_URL", flag, err)
			}
		}
		if _, err := handleOpts([]string{"gollm", "-g", "-a", "hi"}, 4); err == nil || !strings.Contains(err.Error(), "-g") {
			t.Errorf("expected first offending flag -g in error, got %v", err)
		}
	})

	t.Run("single_action_flags_allowed_with_provider_flags", func(t *testing.T) {
		for _, argv := range [][]string{
			{"gollm", "-g", "-h"},
			{"gollm", "-a", "--api-keys"},
			{"gollm", "-i", "-a", "-h"},
			{"gollm", "-a", "-v"},
			{"gollm", "-c", "-lo"},
		} {
			opts, err := handleOpts(argv, len(argv))
			if err != nil {
				t.Errorf("handleOpts(%v): unexpected error %v", argv, err)
			}
			if !opts.singleAction() {
				t.Errorf("handleOpts(%v): expected singleAction() to be true", argv)
			}
		}
	})
}

func TestHandleOptsEffortFlag(t *testing.T) {
	argv := []string{"gollm", "-r", "-t", "HIGH", "-m", "openai/gpt-6.2-sol"}
	opts, err := handleOpts(argv, len(argv))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if opts.reasoningEffort != "high" {
		t.Errorf("expected effort 'high', got %q", opts.reasoningEffort)
	}
	if opts.promptText != "" {
		t.Errorf("expected no prompt, got %q", opts.promptText)
	}

	// the value of a trailing -t is not the prompt either
	argv = []string{"gollm", "-o", "-t", "low"}
	opts, err = handleOpts(argv, len(argv))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if opts.reasoningEffort != "low" || opts.promptText != "" {
		t.Errorf("expected effort 'low' and no prompt, got %q and %q", opts.reasoningEffort, opts.promptText)
	}

	// the long form, and the old name
	for _, flag := range []string{"--thinking", "-e"} {
		opts, err := handleOpts([]string{"gollm", "-o", flag, "max", "hi"}, 5)
		if err != nil || opts.reasoningEffort != "max" || opts.promptText != "hi" {
			t.Errorf("%s max: got %q, prompt %q, %v", flag, opts.reasoningEffort, opts.promptText, err)
		}
	}

	// -t used to list the API keys, so say where that went
	if _, err := handleOpts([]string{"gollm", "-t"}, 2); err == nil || !strings.Contains(err.Error(), "--api-keys") {
		t.Errorf("bare -t: got %v, want an error naming --api-keys", err)
	}

	for _, argv := range [][]string{{"gollm", "-o", "-t"}, {"gollm", "-o", "-t", "hgih", "hello"}} {
		if _, err := handleOpts(argv, len(argv)); err == nil {
			t.Errorf("%v: expected an error", argv)
		}
	}
}

// the list options have a long form for each name the provider flags have
func TestListFlags(t *testing.T) {
	for want, flags := range map[Provider][]string{
		ProviderGemini:  {"-lg", "--list-gemini"},
		ProviderChatGPT: {"-lo", "--list-openai", "--list-chatgpt"},
		ProviderClaude:  {"-la", "--list-anthropic", "--list-claude"},
	} {
		for _, flag := range flags {
			o, err := handleOpts([]string{"gollm", flag}, 2)
			got := map[Provider]bool{ProviderGemini: o.listGeminiModels, ProviderChatGPT: o.listOpenAIModels, ProviderClaude: o.listAnthropicModels}
			if err != nil || !reflect.DeepEqual(got, map[Provider]bool{ProviderGemini: want == ProviderGemini, ProviderChatGPT: want == ProviderChatGPT, ProviderClaude: want == ProviderClaude}) {
				t.Errorf("%s: got %v, %v, want only %s", flag, got, err, want)
			}
		}
	}
}

func TestPrintAPIKeys(t *testing.T) {
	capture := func(fn func()) string {
		t.Helper()
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		defer r.Close()
		stdout := os.Stdout
		os.Stdout = w
		defer func() { os.Stdout = stdout }()
		fn()
		w.Close()
		os.Stdout = stdout
		out, err := io.ReadAll(r)
		if err != nil {
			t.Fatal(err)
		}
		return string(out)
	}

	t.Run("without_custom_endpoint", func(t *testing.T) {
		t.Setenv(openAIBaseURLEnvVar, "")
		out := capture(PrintAPIKeys)
		if strings.Contains(out, "OPENAI_BASE_URL") {
			t.Errorf("unexpected OPENAI_BASE_URL in output:\n%s", out)
		}
	})

	t.Run("with_custom_endpoint_and_no_custom_key_or_model", func(t *testing.T) {
		t.Setenv(openAIBaseURLEnvVar, "http://127.0.0.1:8080/v1")
		t.Setenv(openAICustomAPIKeyEnvVar, "")
		t.Setenv(openAIModelEnvVar, "")
		out := capture(PrintAPIKeys)
		if !strings.Contains(out, "OPENAI_BASE_URL is: http://127.0.0.1:8080/v1") {
			t.Errorf("missing OPENAI_BASE_URL in output:\n%s", out)
		}
		if !strings.Contains(out, "OPENAI_CUSTOM_API_KEY is: (not set)") {
			t.Errorf("missing unset OPENAI_CUSTOM_API_KEY in output:\n%s", out)
		}
		if strings.Contains(out, "OPENAI_MODEL") {
			t.Errorf("unexpected OPENAI_MODEL in output:\n%s", out)
		}
	})

	t.Run("with_custom_endpoint_key_and_model", func(t *testing.T) {
		t.Setenv(openAIBaseURLEnvVar, "http://127.0.0.1:8080/v1")
		t.Setenv(openAICustomAPIKeyEnvVar, "secret-token-1234")
		t.Setenv(openAIModelEnvVar, "llm_auto-big")
		out := capture(PrintAPIKeys)
		if !strings.Contains(out, "OPENAI_BASE_URL is: http://127.0.0.1:8080/v1") {
			t.Errorf("missing OPENAI_BASE_URL in output:\n%s", out)
		}
		if !strings.Contains(out, "OPENAI_CUSTOM_API_KEY is: ****1234") || strings.Contains(out, "secret-token") {
			t.Errorf("OPENAI_CUSTOM_API_KEY not properly masked in output:\n%s", out)
		}
		if !strings.Contains(out, "OPENAI_MODEL is: llm_auto-big") {
			t.Errorf("missing OPENAI_MODEL in output:\n%s", out)
		}
	})
}

// Every description in the help starts at the same column, and every option
// leaves at least two spaces before it
func TestHelpDescriptionsAlign(t *testing.T) {
	help, _, _ := strings.Cut(PrintUsage(true), "\nAPI keys should be set")
	if strings.Contains(help, "\t") {
		t.Error("help still has tabs, whose width depends on the option before them")
	}
	for _, line := range strings.Split(help, "\n") {
		if !strings.HasPrefix(line, "-") && !strings.HasPrefix(line, " ") {
			continue // a heading or blank line
		}
		if len(line) <= helpColumn || line[helpColumn-2:helpColumn] != "  " || line[helpColumn] == ' ' {
			t.Errorf("description does not start at column %d: %q", helpColumn, line)
		}
	}
}

// Every provider has a long option for each name -m takes, and it does what the
// short one does
func TestLongProviderFlags(t *testing.T) {
	t.Setenv(openAIBaseURLEnvVar, "")
	seen := map[Provider]bool{}
	for _, pf := range providerFlags {
		seen[pf.provider] = true
		long := longProviderFlag(pf.provider)
		names := []string{long, "--" + strings.ToLower(string(pf.provider))}
		if pf.flag != "" {
			names = append(names, pf.flag)
			if pf.flag != long[1:3] {
				t.Errorf("%s: short option is %s, want the first letter", long, pf.flag)
			}
		}
		for _, name := range names {
			got, err := handleOpts([]string{"gollm", name, "hi"}, 3)
			if err != nil || !reflect.DeepEqual(got.selectedProviders(), []Provider{pf.provider}) || got.modelsImplied {
				t.Errorf("%s: selected %v, %v, want only %s", name, got.selectedProviders(), err, pf.provider)
			}
		}
	}
	// the letters retired or moved in December 2026 say what replaced them
	for old, want := range map[string]string{"-s": "--anthropic", "-f": "--openai", "-k": "--moonshot", "-lc": "-lo"} {
		if _, err := handleOpts([]string{"gollm", old, "hi"}, 3); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got %v, want an error naming %s", old, err, want)
		}
	}
	for _, p := range AllProviders {
		if !seen[p] {
			t.Errorf("%s has no entry in providerFlags", p)
		}
	}

	// with a custom endpoint the refusal names the option as typed
	t.Setenv(openAIBaseURLEnvVar, "http://localhost:8080/v1")
	if _, err := handleOpts([]string{"gollm", "--claude", "hi"}, 3); err == nil || !strings.Contains(err.Error(), "--claude") {
		t.Errorf("expected --claude to be refused by name, got %v", err)
	}
	if _, err := handleOpts([]string{"gollm", "--openai", "hi"}, 3); err != nil {
		t.Errorf("--openai should be accepted like -o, got %v", err)
	}
}

// --model and --thinking take their value after a space or an equals sign
func TestLongOptionValues(t *testing.T) {
	t.Setenv(openAIBaseURLEnvVar, "")
	for _, argv := range [][]string{
		{"gollm", "-m", "openai/gpt-6.2-sol", "-t", "high", "a=b"},
		{"gollm", "--model", "openai/gpt-6.2-sol", "--thinking", "high", "a=b"},
		{"gollm", "--model=openai/gpt-6.2-sol", "--thinking=high", "a=b"},
	} {
		opts, err := handleOpts(argv, len(argv))
		if err != nil {
			t.Errorf("%v: %v", argv[1:], err)
			continue
		}
		if len(opts.modelOverrides) != 1 || opts.modelOverrides[0].model != "gpt-6.2-sol" || opts.reasoningEffort != "high" || opts.promptText != "a=b" {
			t.Errorf("%v: models %v, thinking %q, prompt %q", argv[1:], opts.modelOverrides, opts.reasoningEffort, opts.promptText)
		}
	}

	// a value at the end is not the prompt
	opts, err := handleOpts([]string{"gollm", "--model=openai/gpt-6.2-sol"}, 2)
	if err != nil || opts.promptText != "" {
		t.Errorf("trailing --model=: prompt %q, %v", opts.promptText, err)
	}

	for arg, want := range map[string]string{
		"--model=":        "invalid model",
		"--model":         "--model requires",
		"--thinking=":     "--thinking",
		"--thinking=hgih": "hgih",
		"--raw=1":         "unknown option --raw=1",
	} {
		if _, err := handleOpts([]string{"gollm", arg}, 2); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got %v, want an error containing %q", arg, err, want)
		}
	}
}
