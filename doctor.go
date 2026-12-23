package main

import (
	"fmt"
	"os"
	"strings"
)

// Doctor returns what --doctor prints: which environment variables are set (never
// their values), whether LLM Proxy and the internet can be reached, and how to use
// a custom endpoint. The caller makes the two checks, so this sends nothing.
func Doctor(connectedToInternet bool, proxyAnswers bool) string {
	var b strings.Builder
	b.WriteString("Setup:\n")

	allSet := true
	for _, e := range envExamples {
		switch {
		case os.Getenv(e.name) == "":
			fmt.Fprintf(&b, "- %s is not set\n", e.name)
			// the proxy is optional, so gollm is ready without it
			allSet = allSet && e.name == llmProxyURLEnvVar
		case e.name == llmProxyURLEnvVar && proxyAnswers:
			fmt.Fprintf(&b, "- You already have %s set, and LLM Proxy at %s is answering\n", e.name, getLLMProxyURL())
		case e.name == llmProxyURLEnvVar:
			fmt.Fprintf(&b, "- You already have %s set, but LLM Proxy at %s is not answering\n", e.name, getLLMProxyURL())
		default:
			fmt.Fprintf(&b, "- You already have %s set\n", e.name)
		}
	}

	// Usually set for one command only, so worth a line only when they are set
	for _, name := range []string{openAIBaseURLEnvVar, openAIModelEnvVar, openAICustomAPIKeyEnvVar} {
		if strings.TrimSpace(os.Getenv(name)) != "" {
			fmt.Fprintf(&b, "- You already have %s set\n", name)
		}
	}

	if connectedToInternet {
		b.WriteString("- You are connected to the internet\n")
	} else {
		b.WriteString("- You are offline (or internet connectivity could not be verified)\n")
	}
	if allSet && connectedToInternet {
		b.WriteString("- We're ready to rumble :)\n")
	}

	b.WriteString("\nCustom OpenAI-compatible endpoint (set per command rather than exporting, as " + openAIBaseURLEnvVar + " bypasses LLM Proxy and refuses other providers):\n" +
		"\n# Route this run to a custom endpoint (API key optional)\n" +
		openAIBaseURLEnvVar + "=\"http://localhost:8080/v1\" gollm -m my-model \"prompt\"\n" +
		"# Optional: " + openAIModelEnvVar + "=\"your-model-name\" (default model, overridden by -m)\n" +
		"# Optional: " + openAICustomAPIKeyEnvVar + "=\"your-token\" (Bearer token if required; " + chatGPTApiKey + " is never sent there)\n")
	return b.String()
}
