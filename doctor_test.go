package main

import (
	"strings"
	"testing"
)

func TestDoctor(t *testing.T) {
	for _, e := range envExamples {
		t.Setenv(e.name, "secret-value")
	}
	for _, name := range []string{openAIBaseURLEnvVar, openAIModelEnvVar, openAICustomAPIKeyEnvVar} {
		t.Setenv(name, "")
	}
	t.Setenv(llmProxyURLEnvVar, "http://proxy.test/v1")

	check := func(name, out string, want, unwanted []string) {
		t.Helper()
		for _, w := range want {
			if !strings.Contains(out, w) {
				t.Errorf("%s: output lacks %q:\n%s", name, w, out)
			}
		}
		for _, u := range unwanted {
			if strings.Contains(out, u) {
				t.Errorf("%s: output should not have %q:\n%s", name, u, out)
			}
		}
	}

	check("all set", Doctor(true, true),
		[]string{"You already have MOONSHOT_API_KEY set", "LLM Proxy at http://proxy.test/v1 is answering", "connected to the internet", "ready to rumble", "Custom OpenAI-compatible endpoint"},
		[]string{"not set", "secret-value", "already have OPENAI_BASE_URL"})
	check("offline, proxy down", Doctor(false, false),
		[]string{"but LLM Proxy at http://proxy.test/v1 is not answering", "You are offline"},
		[]string{"ready to rumble"})

	t.Setenv(llmProxyURLEnvVar, "")
	check("no proxy", Doctor(true, false), []string{"LLM_PROXY_URL is not set", "ready to rumble"}, nil)

	t.Setenv(claudeApiKey, "")
	t.Setenv(openAIBaseURLEnvVar, "http://localhost:8080/v1")
	check("a key missing", Doctor(true, false),
		[]string{"ANTHROPIC_API_KEY is not set", "already have OPENAI_BASE_URL set"},
		[]string{"ready to rumble"})
}

func TestHandleOptsDoctorFlag(t *testing.T) {
	argv := []string{"gollm", "--doctor"}
	opts, err := handleOpts(argv, len(argv))
	if err != nil {
		t.Fatalf("handleOpts: %v", err)
	}
	if !opts.printDoctor || !opts.singleAction() {
		t.Errorf("got printDoctor=%v singleAction=%v, want both true", opts.printDoctor, opts.singleAction())
	}
}
