package main

import (
	"fmt"
	"os"
	"os/exec"
	"reflect"
	"strings"
	"testing"

	"github.com/muesli/termenv"
)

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
	helpFromCode := PrintUsage(true, logPathToPrint, true)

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

func TestPrintUsageOfflineStatusLine(t *testing.T) {
	usage := PrintUsage(false, logPathToPrint, false)
	if !strings.Contains(usage, "- You are offline (or internet connectivity could not be verified)") {
		t.Errorf("Expected offline status line in usage output, got:\n%s", usage)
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

		// Test that when no -rl the last argument can be considered a prompt
		expected := optionsStruct{
			useGemini:     true,
			usePerplexity: true,
			useChatGPT:    true,
			useCerebras:   true,
			useClaude:     true,
			useDeepseek:   true,
			modelsImplied: true,
			logToJsonl:    false,
			quietMode:     false,

			readLog:    false,
			readLogIdx: 0,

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

	t.Run("read_log_with_index", func(t *testing.T) {
		// Test that when -rl the last argument can not be considered a prompt
		// we expect
		// readLog to be true
		// readLogIdx == 10
		// promptText == ""

		expected := optionsStruct{
			useGemini:     false,
			usePerplexity: false,
			useChatGPT:    false,
			useCerebras:   false,
			logToJsonl:    false,
			quietMode:     false,

			readLog:    true,
			readLogIdx: 10,

			printUsage:       false,
			printAPIKeys:     false,
			listGeminiModels: false,
			listOpenAIModels: false,

			promptText: "",
		}

		// -rl with idx 10
		argv := []string{"-rl", "10"}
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
			useGemini:     true,
			usePerplexity: false,
			useChatGPT:    true,
			useCerebras:   false,
			logToJsonl:    false,
			quietMode:     false,

			readLog:    false,
			readLogIdx: 0,

			printUsage:       false,
			printAPIKeys:     false,
			listGeminiModels: false,
			listOpenAIModels: false,

			promptText: expectedPrompt,
		}

		// -c and -g with prompt
		argv := []string{"-c", "-g", expectedPrompt}
		printArgv(argv)

		ret, err := handleOpts(argv, len(argv))
		if err != nil {
			t.Errorf("Expected no error, got %v", err)
		}
		if !reflect.DeepEqual(ret, expected) {
			t.Errorf("\nExpected %+v\nGot %+v", expected, ret)
		}
	})

	t.Run("read_log_without_index_is_fine", func(t *testing.T) {
		// -rl on its own should is fine
		argv := []string{"-rl"}
		printArgv(argv)

		expected := optionsStruct{
			useGemini:     false,
			usePerplexity: false,
			useChatGPT:    false,
			useCerebras:   false,
			logToJsonl:    false,
			quietMode:     false,

			readLog:    true,
			readLogIdx: -1,

			printUsage:       false,
			printAPIKeys:     false,
			listGeminiModels: false,
			listOpenAIModels: false,

			promptText: "",
		}

		ret, err := handleOpts(argv, len(argv))
		if err != nil {
			t.Errorf("Expected no error, got %v", err)
		}
		if !reflect.DeepEqual(ret, expected) {
			t.Errorf("\nExpected %+v\nGot %+v", expected, ret)
		}
	})

	t.Run("read_log_with_model_flag_should_error", func(t *testing.T) {
		// -rl with an index with a model is somewhat confusing so should result in an error
		argv := []string{"-rl", "1", "-c"}
		printArgv(argv)

		_, err := handleOpts(argv, len(argv))
		expectedErr := fmt.Errorf("-rl provided with a model specifier flag, please provide just one or the other")
		if err == nil || err.Error() != expectedErr.Error() {
			t.Errorf("\nExpected error %+v\nGot %+v", expectedErr, err)
		}
	})

	t.Run("single_string_arg_with_a_dash_is_a_prompt", func(t *testing.T) {
		// this should be handled ok and not regard the dash as a flag
		prompt := "How should I think about objectively researching the best technology start-ups in the UK?"
		argv := []string{prompt}
		printArgv(argv)

		expected := optionsStruct{
			useGemini:     true,
			usePerplexity: true,
			useChatGPT:    true,
			useCerebras:   true,
			useClaude:     true,
			useDeepseek:   true,
			modelsImplied: true,
			logToJsonl:    false,
			quietMode:     false,

			readLog:    false,
			readLogIdx: 0,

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
		// gollm -f 'How to get not-a-time value for Pandas in python'
		// previously yielded the API keys so this is the test for the fix

		prompt := "How to get not-a-time value for Pandas in python"

		argv := []string{"-f", prompt}
		printArgv(argv)

		expected := optionsStruct{
			useGemini:     false,
			usePerplexity: false,
			useChatGPT:    false,
			useCerebras:   true,
			logToJsonl:    false,
			quietMode:     false,

			readLog:    false,
			readLogIdx: 0,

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

		argv := []string{"-g", prompt}
		printArgv(argv)

		expected := optionsStruct{
			useGemini:     true,
			usePerplexity: false,
			useChatGPT:    false,
			useCerebras:   false,
			logToJsonl:    false,
			quietMode:     false,

			readLog:    false,
			readLogIdx: 0,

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
	t.Run("logging_then_interactive_ignores_logging", func(t *testing.T) {
		// gollm -l -i should enter interactive mode with logging disabled
		argv := []string{"-l", "-i"}

		ret, err := handleOpts(argv, len(argv))
		if err != nil {
			t.Errorf("Expected no error, got %v", err)
		}

		if !ret.interactive {
			t.Errorf("Expected interactive to be true")
		}
		if ret.logToJsonl {
			t.Errorf("Expected logToJsonl to be false in interactive mode")
		}
	})

	t.Run("interactive_then_logging_ignores_logging", func(t *testing.T) {
		// gollm -i -l should also enter interactive mode with logging disabled
		argv := []string{"-i", "-l"}

		ret, err := handleOpts(argv, len(argv))
		if err != nil {
			t.Errorf("Expected no error, got %v", err)
		}

		if !ret.interactive {
			t.Errorf("Expected interactive to be true")
		}
		if ret.logToJsonl {
			t.Errorf("Expected logToJsonl to be false in interactive mode")
		}
	})

	t.Run("interactive_with_single_model_flag", func(t *testing.T) {
		// gollm -i -s should use Claude in interactive mode
		argv := []string{"-i", "-s"}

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
		// gollm -i -s -c should error (multiple models)
		argv := []string{"-i", "-s", "-c"}

		_, err := handleOpts(argv, len(argv))
		if err == nil {
			t.Errorf("Expected error for multiple models in interactive mode")
		}
	})

	t.Run("interactive_with_combo_flag_should_error", func(t *testing.T) {
		// gollm -i -b should error (-b sets both Claude and ChatGPT)
		argv := []string{"-i", "-b"}

		_, err := handleOpts(argv, len(argv))
		if err == nil {
			t.Errorf("Expected error for -b combo flag in interactive mode")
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

	usage := PrintUsage(true, logPathToPrint, false)
	if strings.Contains(usage, `export OPENAI_API_KEY=`) {
		t.Errorf("expected no export example for a set variable, got:\n%s", usage)
	}
	if !strings.Contains(usage, `export ANTHROPIC_API_KEY=`) {
		t.Errorf("expected an export example for an unset variable, got:\n%s", usage)
	}

	all := PrintUsage(true, logPathToPrint, true)
	if !strings.Contains(all, `export OPENAI_API_KEY=`) {
		t.Errorf("expected includeAllKeys to show every export example, got:\n%s", all)
	}
}

func TestPrintUsageNoEnvHeadingWhenAllSet(t *testing.T) {
	for _, k := range []string{"PERPLEXITY_API_KEY", "OPENAI_API_KEY", "GEMINI_API_KEY", "CEREBRAS_API_KEY", "ANTHROPIC_API_KEY", "DEEPSEEK_API_KEY", "LLM_PROXY_URL"} {
		t.Setenv(k, "test")
	}
	if usage := PrintUsage(true, logPathToPrint, false); strings.Contains(usage, "API keys should be set") {
		t.Errorf("expected no environment variable heading when everything is set, got:\n%s", usage)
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
	argv := []string{"gollm", "-q", "-m", "gemini/gemini-3.5-flash"}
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
	argv = []string{"gollm", "-i", "-m", "openrouter/openai/gpt-4o-mini", "-c"}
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
	if msg := passthroughProxyError(bypassed); !strings.Contains(msg, "-x") || !strings.Contains(msg, spec) {
		t.Errorf("expected the -x explanation naming the model, got %q", msg)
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
