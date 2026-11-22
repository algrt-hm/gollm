package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

func TestPerplexityWrapper(t *testing.T) {
	if testingSuppressOutput {
		t.Cleanup(func() { RenderWithGlamourPtr = RenderWithGlamour })
		RenderWithGlamourPtr = func(s string) {}
	}
	rawMode = false

	output, err := PerplexityWrapper("Please tell me about Perplexity", true, false)
	if err != nil {
		t.Fatalf("Expected no error, got %v", err)
	}
	if !strings.Contains(output, "# Perplexity") {
		t.Errorf("Expected Perplexity header in output, got: %s", output)
	}
	if !strings.Contains(output, "Model:") {
		t.Errorf("Expected 'Model:' status line in output, got: %s", output)
	}
	if !strings.Contains(output, "Citations:") {
		t.Errorf("Expected 'Citations:' in output, got: %s", output)
	}
}

func TestPerplexityWrapperRawMode(t *testing.T) {
	output, err := PerplexityWrapper("Please tell me about Perplexity", true, true)
	if err != nil {
		t.Fatalf("Expected no error, got %v", err)
	}
	if strings.Contains(output, "# Perplexity") {
		t.Errorf("Raw mode should not contain header, got: %s", output)
	}
	if !strings.Contains(output, "Citations:") {
		t.Errorf("Expected citations even in raw mode, got: %s", output)
	}
}

// A response with no citations gets no "Citations:" heading and no footnote
// rewriting, in either mode: in raw mode a bare heading would be glued onto
// what is meant to be only the response
func TestFmtModelResponseNoCitations(t *testing.T) {
	none := ModelResponse{Model: "sonar", Content: "Hello [1]", FinishReason: "stop"}
	for _, raw := range []bool{false, true} {
		out := FmtModelResponse(none, time.Second, raw)
		if strings.Contains(out, "Citations:") {
			t.Errorf("raw=%v: no citations, but output has a Citations heading: %q", raw, out)
		}
		if !strings.Contains(out, "Hello [1]") {
			t.Errorf("raw=%v: content changed without citations to point at: %q", raw, out)
		}
	}
	if out := FmtModelResponse(none, time.Second, true); out != "\nHello [1]\n\n" {
		t.Errorf("raw output without citations = %q, want %q", out, "\nHello [1]\n\n")
	}

	some := none
	some.Citations = []string{"https://go.dev/"}
	out := FmtModelResponse(some, time.Second, true)
	if !strings.Contains(out, "Citations:") || !strings.Contains(out, "[^1]: https://go.dev/") || !strings.Contains(out, "Hello [^1]") {
		t.Errorf("with a citation, expected the footnote, its definition and the Citations list, got %q", out)
	}
}

func TestCallPerplexityAPIGeminiVersion(t *testing.T) {
	// Set a dummy API key for testing
	os.Setenv("PERPLEXITY_API_KEY", "test-api-key")
	defer os.Unsetenv("PERPLEXITY_API_KEY") // Clean up after test

	// Create a mock server
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Check request method and path
		if r.Method != "POST" {
			t.Errorf("Expected POST request, got %s", r.Method)
		}
		if r.URL.Path != "/chat/completions" {
			t.Errorf("Expected path /chat/completions, got %s", r.URL.Path)
		}

		// Check Authorization header (optional but good practice)
		authHeader := r.Header.Get("Authorization")
		expectedAuth := "Bearer test-api-key"
		if authHeader != expectedAuth {
			t.Errorf("Expected Authorization header %s, got %s", expectedAuth, authHeader)
		}

		// Send a mock response
		w.WriteHeader(http.StatusOK)
		// Use the more detailed JSON structure
		mockResponse := `{
			"id": "mock-id-123",
			"model": "sonar-pro-test",
			"created": 1700000000,
			"usage": {
				"prompt_tokens": 10,
				"completion_tokens": 20,
				"total_tokens": 30,
				"search_context_size": "low"
			},
			"citations": ["http://example.com"],
			"object": "chat.completion.test",
			"choices": [
				{
					"index": 0,
					"finish_reason": "stop",
					"message": {
						"role": "assistant",
						"content": "This is the mocked test response content."
					},
					"delta": {"role":"assistant", "content":""}
				}
			]
		}`
		w.Write([]byte(mockResponse))
	}))
	defer server.Close()

	// Test the mock=true path
	t.Run("Mock=true", func(t *testing.T) {
		prompt := "Test prompt for mock"
		// The mock response in CallPerplexityAPI is hardcoded and different
		// from the one served by our httptest server. This test checks the
		// hardcoded mock response.
		result, _, err := CallPerplexityAPI(prompt, true)
		if err != nil {
			t.Fatalf("Expected no error, got %v", err)
		}

		if result == "" {
			t.Fatal("Expected a non-empty mock response, got empty string")
		}

		// Deserialize the hardcoded mock response
		var response PerplexityResponse
		err = json.Unmarshal([]byte(result), &response)
		if err != nil {
			t.Fatalf("Failed to unmarshal hardcoded mock JSON response: %v\nResponse was: %s", err, result)
		}

		// --- Assertions on the deserialized hardcoded mock response ---
		expectedID := "a83283d7-4307-4c36-850f-56b648ae90a1"
		if response.ID != expectedID {
			t.Errorf("Expected mock response ID '%s', got '%s'", expectedID, response.ID)
		}

		if len(response.Choices) == 0 {
			t.Fatal("Expected at least one choice in mock response, got none")
		}

		expectedContentStart := "## What is Perplexity?"
		if !strings.HasPrefix(response.Choices[0].Message.Content, expectedContentStart) {
			t.Errorf("Expected mock response content to start with '%s', got '%s'", expectedContentStart, response.Choices[0].Message.Content)
		}

		if response.Usage.PromptTokens != 12 {
			t.Errorf("Expected mock usage prompt_tokens %d, got %d", 12, response.Usage.PromptTokens)
		}
	})
}
