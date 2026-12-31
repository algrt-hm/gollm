package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
)

// runAsGollmEnvVar makes TestMain run main() instead of the tests (see runGollm)
const runAsGollmEnvVar = "GOLLM_TEST_RUN_AS_GOLLM"

// runGollm runs gollm with args and the extra environment variables in env,
// stdin closed, and returns its combined output and exit error
func runGollm(t *testing.T, env []string, args ...string) (string, error) {
	t.Helper()
	cmd := exec.Command(os.Args[0], args...)
	cmd.Env = append(os.Environ(), append([]string{runAsGollmEnvVar + "=1"}, env...)...)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// recordingServer stands in for LLM Proxy or an OPENAI_BASE_URL endpoint: it
// records the path of every request and answers /health, /v1/models and
// /v1/chat/completions as the real thing would
func recordingServer(t *testing.T) (*httptest.Server, func() []string) {
	t.Helper()
	var mu sync.Mutex
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		paths = append(paths, r.URL.Path)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/health":
		case "/v1/models":
			w.Write([]byte(`{"object":"list","data":[{"id":"only-model","object":"model","created":0,"owned_by":"test"}]}`))
		case "/v1/chat/completions":
			w.Write([]byte(`{"id":"x","object":"chat.completion","created":0,"model":"openai/gpt-6.2-sol",` +
				`"choices":[{"index":0,"message":{"role":"assistant","content":"hello from the fake proxy"},"finish_reason":"stop"}],` +
				`"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), paths...)
	}
}

// The point of --dry-run: through LLM Proxy it makes the health check (which
// decides the route) and nothing else. The run without --dry-run shows the
// fake proxy really is where gollm would send the prompt.
func TestDryRunSendsNothingThroughProxy(t *testing.T) {
	srv, paths := recordingServer(t)
	env := []string{llmProxyURLEnvVar + "=" + srv.URL + "/v1"}

	out, err := runGollm(t, env, "-o", "hi")
	if err != nil {
		t.Fatalf("control run failed: %v\n%s", err, out)
	}
	if got := strings.Join(paths(), " "); got != "/health /v1/chat/completions" {
		t.Fatalf("control run: requests %q, want the health check then a chat completion", got)
	}

	srv2, paths2 := recordingServer(t)
	env = []string{llmProxyURLEnvVar + "=" + srv2.URL + "/v1"}
	out, err = runGollm(t, env, "--dry-run", "-o", "-a", "-m", "openrouter/openai/gpt-4o", "hi")
	if err != nil {
		t.Fatalf("dry run failed: %v\n%s", err, out)
	}
	if got := strings.Join(paths2(), " "); got != "/health" {
		t.Errorf("dry run: requests %q, want only the health check", got)
	}
	for _, want := range []string{
		"Dry run: nothing will be sent.",
		"Route: LLM Proxy at " + srv2.URL + "/v1",
		"- ChatGPT: openai/gpt-6.2-sol",
		"- Claude: anthropic/claude-opus-5-6",
		"- openrouter: openrouter/openai/gpt-4o",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("dry run output lacks %q:\n%s", want, out)
		}
	}
}

// Against OPENAI_BASE_URL with no model named, a run asks /models; a dry run
// sends nothing at all, -lo included
func TestDryRunSendsNothingToCustomEndpoint(t *testing.T) {
	srv, paths := recordingServer(t)
	env := []string{openAIBaseURLEnvVar + "=" + srv.URL + "/v1"}

	for _, args := range [][]string{{"--dry-run", "hi"}, {"--dry-run", "-i"}, {"--dry-run", "-lo"}} {
		out, err := runGollm(t, env, args...)
		if err != nil {
			t.Fatalf("%v failed: %v\n%s", args, err, out)
		}
		if !strings.Contains(out, srv.URL+"/v1/models") {
			t.Errorf("%v: output does not say /models would be asked:\n%s", args, out)
		}
	}
	if got := paths(); len(got) != 0 {
		t.Errorf("dry runs sent %v, want nothing", got)
	}
}

// A dry run makes the run's checks and exits as the run would when one fails
func TestDryRunFailsLikeTheRun(t *testing.T) {
	out, err := runGollm(t, []string{claudeApiKey + "="}, "--dry-run", "-b", "-a", "hi")
	if err == nil {
		t.Fatalf("expected a failure, got:\n%s", out)
	}
	if !strings.Contains(out, "Please set environment variable "+claudeApiKey+" to use Claude") {
		t.Errorf("unexpected output:\n%s", out)
	}
}

func TestHandleOptsDryRunFlag(t *testing.T) {
	argv := []string{"gollm", "--dry-run", "-o", "hi"}
	opts, err := handleOpts(argv, len(argv))
	if err != nil {
		t.Fatalf("handleOpts: %v", err)
	}
	if !opts.dryRun || !opts.useChatGPT || opts.promptText != "hi" {
		t.Errorf("got dryRun=%v useChatGPT=%v prompt=%q, want true, true, \"hi\"", opts.dryRun, opts.useChatGPT, opts.promptText)
	}
	if opts.singleAction() {
		t.Error("--dry-run should not count as a single action: it reports on the run")
	}
}

func TestPrepareModelsSkipsProvidersWithoutKeys(t *testing.T) {
	saved := DefaultModels
	t.Cleanup(func() { DefaultModels = saved })
	for _, p := range AllProviders {
		t.Setenv(directAPIs[p].keyEnvVar, "")
	}
	t.Setenv(chatGPTApiKey, "test")
	t.Setenv(deepseekApiKey, "test")

	argv := []string{"gollm", "--dry-run", "hi"}
	opts, err := handleOpts(argv, len(argv))
	if err != nil {
		t.Fatalf("handleOpts: %v", err)
	}
	got, skipped := prepareModels(opts)
	if sel := joinProviders(got.selectedProviders()); sel != "ChatGPT, DeepSeek" {
		t.Errorf("selected %s, want ChatGPT, DeepSeek", sel)
	}
	if s := joinProviders(skipped); s != "Claude, Cerebras, Moonshot" {
		t.Errorf("skipped %s, want Claude, Cerebras, Moonshot", s)
	}

	// through the proxy no key is needed, so nothing is skipped
	opts.useLLMProxy = true
	if got, skipped := prepareModels(opts); len(skipped) != 0 || got.modelCount() != len(AllProviders)-2 {
		t.Errorf("via proxy: %d models, skipped %v; want all but Perplexity and Gemini, none", got.modelCount(), skipped)
	}
}

// Perplexity is called only when asked for, so its key alone is not enough for a
// run with no model flag, and the message says how to use it
func TestPerplexityOnlyWhenAskedFor(t *testing.T) {
	env := []string{perplexityApiKey + "=test"}
	for _, p := range AllProviders {
		if p != ProviderPerplexity {
			env = append(env, directAPIs[p].keyEnvVar+"=")
		}
	}
	out, err := runGollm(t, env, "--dry-run", "-b", "hi")
	if err == nil || !strings.Contains(out, "Only PERPLEXITY_API_KEY is set, and Perplexity is not called by default — add -p to use it") {
		t.Errorf("no flag: err %v, output:\n%s", err, out)
	}
	for _, args := range [][]string{{"-p"}, {"-m", "perplexity/sonar-pro"}} {
		out, err := runGollm(t, env, append(append([]string{"--dry-run", "-b"}, args...), "hi")...)
		if err != nil || !strings.Contains(out, "- Perplexity: sonar-pro") {
			t.Errorf("%v: err %v, output:\n%s", args, err, out)
		}
	}
}

// Gemini follows the same rule, and with both keys set the message names both flags
func TestGeminiOnlyWhenAskedFor(t *testing.T) {
	env := []string{geminiApiKey + "=test"}
	for _, p := range AllProviders {
		if p != ProviderGemini {
			env = append(env, directAPIs[p].keyEnvVar+"=")
		}
	}
	out, err := runGollm(t, env, "--dry-run", "-b", "hi")
	if err == nil || !strings.Contains(out, "Only GEMINI_API_KEY is set, and Gemini is not called by default — add -g to use it") {
		t.Errorf("no flag: err %v, output:\n%s", err, out)
	}
	for _, args := range [][]string{{"-g"}, {"-m", "gemini/gemini-3.1-pro-preview"}} {
		out, err := runGollm(t, env, append(append([]string{"--dry-run", "-b"}, args...), "hi")...)
		if err != nil || !strings.Contains(out, "- Gemini: models/gemini-3.1-pro-preview") {
			t.Errorf("%v: err %v, output:\n%s", args, err, out)
		}
	}

	out, err = runGollm(t, append(env, perplexityApiKey+"=test"), "--dry-run", "-b", "hi")
	if err == nil || !strings.Contains(out, "Only GEMINI_API_KEY and PERPLEXITY_API_KEY are set, and none of those providers is called by default — add -g or -p to use one") {
		t.Errorf("both keys: err %v, output:\n%s", err, out)
	}
}

func TestDryRunPlanDirect(t *testing.T) {
	t.Setenv(chatGPTApiKey, "test")
	t.Setenv(claudeApiKey, "test")
	o := optionsStruct{dryRun: true, bypassLLMProxy: true, useChatGPT: true, useClaude: true, reasoningEffort: "high", promptText: "hi"}
	plan := dryRunPlan(o, []Provider{ProviderGemini})
	for _, want := range []string{
		"Prompt: \"hi\" (2 characters, 1 line)\n",
		"Route: direct to each provider's API (-b bypasses LLM Proxy)\n",
		"Reasoning effort: high\n",
		"Output: rendered markdown",
		"Models (2, called at the same time):\n",
		"- Claude: claude-opus-5-6 (Anthropic API, ANTHROPIC_API_KEY, -t is not sent)\n",
		"- ChatGPT: gpt-6.2-sol (OpenAI API, OPENAI_API_KEY)\n",
		"Skipped (no API key set): Gemini\n",
	} {
		if !strings.Contains(plan, want) {
			t.Errorf("plan lacks %q:\n%s", want, plan)
		}
	}
}

func TestDryRunRoute(t *testing.T) {
	t.Setenv(llmProxyURLEnvVar, "")
	if got := dryRunRoute(optionsStruct{}); !strings.Contains(got, llmProxyURLEnvVar+" is not set") {
		t.Errorf("no proxy: %q", got)
	}
	t.Setenv(llmProxyURLEnvVar, "http://proxy.test/v1")
	if got := dryRunRoute(optionsStruct{}); !strings.Contains(got, "LLM Proxy at http://proxy.test/v1 is not answering") {
		t.Errorf("proxy down: %q", got)
	}
	if got := dryRunRoute(optionsStruct{useLLMProxy: true}); !strings.HasPrefix(got, "LLM Proxy at http://proxy.test/v1") {
		t.Errorf("proxy up: %q", got)
	}
	t.Setenv(openAIBaseURLEnvVar, "http://local.test/v1")
	t.Setenv(openAICustomAPIKeyEnvVar, "secret-1234")
	got := dryRunRoute(optionsStruct{customOpenAIEndpoint: true, bypassLLMProxy: true})
	if !strings.Contains(got, "http://local.test/v1") || !strings.Contains(got, "****1234") || strings.Contains(got, "secret") {
		t.Errorf("custom endpoint: %q", got)
	}
}

func TestDryRunPrompt(t *testing.T) {
	long := strings.Repeat("a", 70)
	cases := map[string]string{
		"":              "none given, so gollm would ask for one on the terminal",
		"hi":            `"hi" (2 characters, 1 line)`,
		"first\nsecond": `"first…" (12 characters, 2 lines)`,
		long:            `"` + strings.Repeat("a", 60) + `…" (70 characters, 1 line)`,
		"é":             `"é" (1 character, 1 line)`,
	}
	for prompt, want := range cases {
		if got := dryRunPrompt(prompt); got != want {
			t.Errorf("dryRunPrompt(%q) = %q, want %q", prompt, got, want)
		}
	}
}

func TestDryRunInteractivePlan(t *testing.T) {
	t.Setenv(claudeApiKey, "")
	o := optionsStruct{dryRun: true, interactive: true, bypassLLMProxy: true, useClaude: true}
	plan := dryRunInteractivePlan(o, ProviderClaude, "claude-opus-5-6")
	for _, want := range []string{"Mode: interactive chat (not started)\n", "- Claude: claude-opus-5-6 (Anthropic API, ANTHROPIC_API_KEY is not set)\n"} {
		if !strings.Contains(plan, want) {
			t.Errorf("plan lacks %q:\n%s", want, plan)
		}
	}
	if strings.Contains(plan, "First message") {
		t.Errorf("plan names a first message, but none was given:\n%s", plan)
	}
	o.promptText = "hi"
	if plan := dryRunInteractivePlan(o, ProviderClaude, "claude-opus-5-6"); !strings.Contains(plan, "First message: \"hi\" (2 characters, 1 line)\n") {
		t.Errorf("plan lacks the first message:\n%s", plan)
	}
}

func TestDryRunListPlan(t *testing.T) {
	t.Setenv(geminiApiKey, "")
	if got := dryRunListPlan(ProviderGemini); !strings.Contains(got, "Gemini API offers (GEMINI_API_KEY is not set, so this would fail)") {
		t.Errorf("Gemini: %q", got)
	}
	t.Setenv(openAIBaseURLEnvVar, "http://local.test/v1")
	if got := dryRunListPlan(ProviderChatGPT); !strings.Contains(got, "the models at http://local.test/v1/models (no API key)") {
		t.Errorf("custom endpoint: %q", got)
	}
}

// providerFlags feeds the help text, so each flag in it must select its provider,
// and it must cover them all
func TestProviderFlagsMatchHandleOpts(t *testing.T) {
	if len(providerFlags) != len(AllProviders) {
		t.Errorf("providerFlags has %d entries, AllProviders %d", len(providerFlags), len(AllProviders))
	}
	for _, pf := range providerFlags {
		flag := briefProviderFlag(pf.flag, pf.provider)
		opts, err := handleOpts([]string{"gollm", flag, "hi"}, 3)
		if err != nil {
			t.Fatalf("%s: %v", flag, err)
		}
		if got := opts.selectedProviders(); len(got) != 1 || got[0] != pf.provider {
			t.Errorf("%s selects %v, want [%s]", flag, got, pf.provider)
		}
	}
}

// Changing OnRequestProviders changes both what a bare run calls and what the
// help says about it
func TestOnRequestProvidersDrivesHelpAndSelection(t *testing.T) {
	saved := OnRequestProviders
	t.Cleanup(func() { OnRequestProviders = saved })

	OnRequestProviders = []Provider{ProviderClaude}
	opts, err := handleOpts([]string{"gollm", "hi"}, 2)
	if err != nil {
		t.Fatal(err)
	}
	if opts.useClaude || opts.modelCount() != len(AllProviders)-1 {
		t.Errorf("selected %v, want all but Claude", opts.selectedProviders())
	}
	if help := fmtDefaultModels(); !strings.Contains(help, "\nOnly when asked for (-a or -m):\n- Claude: ") {
		t.Errorf("default models:\n%s", help)
	}
	if help := fmtProviderFlags(); !strings.Contains(help, "-a, --anthropic	use Claude (not called") || !strings.Contains(help, "-g, --gemini	use Gemini\n") {
		t.Errorf("flags:\n%s", help)
	}

	OnRequestProviders = nil
	if help := fmtDefaultModels(); strings.Contains(help, "Only when") {
		t.Errorf("empty on-request section shown:\n%s", help)
	}
}
