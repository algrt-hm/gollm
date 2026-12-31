package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestFormatConversationMarkdown(t *testing.T) {
	history := []ChatMessage{
		{Role: "user", Content: "Hello"},
		{Role: "assistant", Content: "Hi there!"},
		{Role: "user", Content: "How are you?"},
		{Role: "assistant", Content: "I'm doing well, thanks!"},
	}

	result := formatConversationMarkdown(history, ProviderClaude, "claude-sonnet-4-6")

	// Check header
	if !strings.Contains(result, "# Conversation Log") {
		t.Error("Expected conversation log header")
	}

	// Check provider
	if !strings.Contains(result, "**Provider:** Claude") {
		t.Error("Expected provider in output")
	}

	// Check model
	if !strings.Contains(result, "**Model:** claude-sonnet-4-6") {
		t.Error("Expected model in output")
	}

	// Check messages
	if !strings.Contains(result, "## User") {
		t.Error("Expected User header")
	}
	if !strings.Contains(result, "## Assistant") {
		t.Error("Expected Assistant header")
	}
	if !strings.Contains(result, "Hello") {
		t.Error("Expected user message content")
	}
	if !strings.Contains(result, "Hi there!") {
		t.Error("Expected assistant message content")
	}
}

func TestSaveConversation(t *testing.T) {
	// Create a temp directory for testing
	tmpDir := t.TempDir()

	history := []ChatMessage{
		{Role: "user", Content: "Test message"},
		{Role: "assistant", Content: "Test response"},
	}

	t.Run("saves_with_full_path", func(t *testing.T) {
		filename := filepath.Join(tmpDir, "test_conversation.md")
		savedPath, err := saveConversation(filename, history, ProviderChatGPT, "gpt-4")
		if err != nil {
			t.Errorf("Expected no error, got %v", err)
		}
		if savedPath != filename {
			t.Errorf("Expected saved path %q, got %q", filename, savedPath)
		}

		// Check file exists
		if _, err := os.Stat(filename); os.IsNotExist(err) {
			t.Error("Expected file to be created")
		}

		// Check content
		content, err := os.ReadFile(filename)
		if err != nil {
			t.Errorf("Failed to read file: %v", err)
		}
		if !strings.Contains(string(content), "Test message") {
			t.Error("Expected file to contain test message")
		}
	})

	t.Run("adds_md_extension_if_missing", func(t *testing.T) {
		filename := filepath.Join(tmpDir, "no_extension")
		savedPath, err := saveConversation(filename, history, ProviderChatGPT, "gpt-4")
		if err != nil {
			t.Errorf("Expected no error, got %v", err)
		}

		// Check file with .md extension exists
		expectedPath := filename + ".md"
		if savedPath != expectedPath {
			t.Errorf("Expected saved path %q, got %q", expectedPath, savedPath)
		}
		if _, err := os.Stat(expectedPath); os.IsNotExist(err) {
			t.Error("Expected file with .md extension to be created")
		}
	})

	t.Run("does_not_double_md_extension", func(t *testing.T) {
		filename := filepath.Join(tmpDir, "already_has.md")
		savedPath, err := saveConversation(filename, history, ProviderChatGPT, "gpt-4")
		if err != nil {
			t.Errorf("Expected no error, got %v", err)
		}
		if savedPath != filename {
			t.Errorf("Expected saved path %q, got %q", filename, savedPath)
		}

		// Check file exists without double extension
		if _, err := os.Stat(filename); os.IsNotExist(err) {
			t.Error("Expected file to be created")
		}
		// Check no double extension
		doubleExt := filename + ".md"
		if _, err := os.Stat(doubleExt); !os.IsNotExist(err) {
			t.Error("Should not create file with double .md extension")
		}
	})
}

func TestHandleCommand(t *testing.T) {
	// Helper to create a fresh state for each test
	newState := func() *SessionState {
		return &SessionState{
			Provider:      ProviderClaude,
			CurrentModel:  DefaultModels.Claude,
			History:       []ChatMessage{},
			AmnesiaMode:   true,
			ShowCitations: true,
		}
	}

	t.Run("exit_commands", func(t *testing.T) {
		for _, cmd := range []string{"/exit", "/quit", "exit"} {
			state := newState()
			result := handleCommand(cmd, state)
			if result.Action != ActionExit {
				t.Errorf("%q: expected ActionExit, got %v", cmd, result.Action)
			}
			if !isImmediateCommand(cmd) {
				t.Errorf("%q: should submit immediately", cmd)
			}
		}
		// Other bare words are ordinary input for the model, not commands.
		for _, cmd := range []string{"quit", "exit now"} {
			state := newState()
			result := handleCommand(cmd, state)
			if result.Action != ActionNone {
				t.Errorf("%q: expected ActionNone, got %v", cmd, result.Action)
			}
			if isImmediateCommand(cmd) {
				t.Errorf("%q: should not submit immediately", cmd)
			}
		}
	})

	t.Run("help_command", func(t *testing.T) {
		state := newState()
		result := handleCommand("/help", state)
		if result.Action != ActionHelp {
			t.Errorf("expected ActionHelp, got %v", result.Action)
		}
	})

	t.Run("new_session_clears_history", func(t *testing.T) {
		state := newState()
		state.AmnesiaMode = false
		state.Thinking = "high"
		state.History = []ChatMessage{
			{Role: "user", Content: "Remember the secret word: banana"},
			{Role: "assistant", Content: "Got it, banana."},
		}

		if !isImmediateCommand("/new") {
			t.Error("/new should submit immediately")
		}

		result := handleCommand("/new", state)
		if result.Action != ActionNew {
			t.Errorf("expected ActionNew, got %v", result.Action)
		}
		if len(state.History) != 0 {
			t.Errorf("expected history to be cleared, got %d messages", len(state.History))
		}
		if state.Provider != ProviderClaude || state.CurrentModel != DefaultModels.Claude || state.Thinking != "high" || state.AmnesiaMode || !state.ShowCitations {
			t.Errorf("expected session settings to be preserved, got %+v", state)
		}
		if state.SessionID != "" {
			t.Errorf("expected empty SessionID for non-custom endpoint, got %q", state.SessionID)
		}
		if !strings.Contains(result.Message, "New session") {
			t.Errorf("expected new session message, got %q", result.Message)
		}

		// /save right after /new should report no conversation
		if saveRes := handleCommand("/save", state); saveRes.Action != ActionError {
			t.Errorf("expected ActionError from /save after /new, got %v", saveRes.Action)
		}
	})

	t.Run("new_session_when_already_empty", func(t *testing.T) {
		state := newState()
		result := handleCommand("/new", state)
		if result.Action != ActionNew {
			t.Errorf("expected ActionNew on empty history, got %v", result.Action)
		}
		if len(state.History) != 0 {
			t.Errorf("expected empty history, got %d", len(state.History))
		}
	})

	t.Run("new_session_rotates_custom_endpoint_session_id", func(t *testing.T) {
		state := &SessionState{
			Provider:       ProviderChatGPT,
			CurrentModel:   "my-model",
			CustomEndpoint: "http://127.0.0.1:8080/v1",
			SessionID:      "gollm-oldsession",
			History: []ChatMessage{
				{Role: "user", Content: "Hi"},
				{Role: "assistant", Content: "Hello"},
			},
		}

		result := handleCommand("/new", state)
		if result.Action != ActionNew {
			t.Errorf("expected ActionNew, got %v", result.Action)
		}
		if len(state.History) != 0 {
			t.Errorf("expected history to be cleared, got %d messages", len(state.History))
		}
		if state.SessionID == "gollm-oldsession" || !strings.HasPrefix(state.SessionID, "gollm-") {
			t.Errorf("expected rotated gollm-* SessionID, got %q", state.SessionID)
		}
		if !strings.Contains(result.Message, state.SessionID) {
			t.Errorf("expected new SessionID %q in message %q", state.SessionID, result.Message)
		}
	})

	t.Run("retry", func(t *testing.T) {
		state := newState()
		if !isImmediateCommand("/retry") {
			t.Error("/retry should submit immediately")
		}
		if result := handleCommand("/retry", state); result.Action != ActionError {
			t.Errorf("nothing sent yet: expected ActionError, got %v", result.Action)
		}
		state.LastInput = "hi"
		if result := handleCommand("/retry", state); result.Action != ActionRetry {
			t.Errorf("expected ActionRetry, got %v", result.Action)
		}
		handleCommand("/new", state)
		if result := handleCommand("/retry", state); result.Action != ActionError {
			t.Errorf("after /new: expected ActionError, got %v", result.Action)
		}
	})

	t.Run("memory_toggle", func(t *testing.T) {
		state := newState()

		// First toggle - enable memory (amnesia was on by default)
		result := handleCommand("/memory", state)
		if result.Action != ActionMemory {
			t.Errorf("expected ActionMemory, got %v", result.Action)
		}
		if state.AmnesiaMode {
			t.Error("expected AmnesiaMode to be false (memory enabled)")
		}
		if !strings.Contains(result.Message, "Memory enabled") {
			t.Errorf("expected 'Memory enabled' in message, got %q", result.Message)
		}

		// Second toggle - disable memory (amnesia back on)
		result = handleCommand("/memory", state)
		if !state.AmnesiaMode {
			t.Error("expected AmnesiaMode to be true (memory disabled)")
		}
		if !strings.Contains(result.Message, "Memory disabled") {
			t.Errorf("expected 'Memory disabled' in message, got %q", result.Message)
		}
	})

	t.Run("cite_toggle", func(t *testing.T) {
		state := newState()

		// First toggle - disable citations (on by default)
		result := handleCommand("/cite", state)
		if result.Action != ActionCite {
			t.Errorf("expected ActionCite, got %v", result.Action)
		}
		if state.ShowCitations {
			t.Error("expected ShowCitations to be false (citations disabled)")
		}
		if !strings.Contains(result.Message, "Citations disabled") {
			t.Errorf("expected 'Citations disabled' in message, got %q", result.Message)
		}

		// Second toggle - enable citations
		result = handleCommand("/cite", state)
		if !state.ShowCitations {
			t.Error("expected ShowCitations to be true (citations enabled)")
		}
		if !strings.Contains(result.Message, "Citations enabled") {
			t.Errorf("expected 'Citations enabled' in message, got %q", result.Message)
		}
	})

	t.Run("model_list", func(t *testing.T) {
		state := newState()
		result := handleCommand("/model", state)
		if result.Action != ActionListModels {
			t.Errorf("expected ActionListModels, got %v", result.Action)
		}
	})

	t.Run("model_switch_valid", func(t *testing.T) {
		state := newState()
		result := handleCommand("/model 1", state)
		if result.Action != ActionSwitchModel {
			t.Errorf("expected ActionSwitchModel, got %v", result.Action)
		}
		if result.ModelIndex != 0 {
			t.Errorf("expected ModelIndex 0, got %d", result.ModelIndex)
		}
	})

	t.Run("model_switch_invalid", func(t *testing.T) {
		state := newState()
		result := handleCommand("/model 999", state)
		if result.Action != ActionError {
			t.Errorf("expected ActionError, got %v", result.Action)
		}
		if !strings.Contains(result.Message, "Invalid model number") {
			t.Errorf("expected error message about invalid model number")
		}
	})

	t.Run("model_switch_non_numeric", func(t *testing.T) {
		state := newState()
		result := handleCommand("/model abc", state)
		if result.Action != ActionError {
			t.Errorf("expected ActionError, got %v", result.Action)
		}
	})

	t.Run("provider_list", func(t *testing.T) {
		state := newState()
		result := handleCommand("/provider", state)
		if result.Action != ActionListProviders {
			t.Errorf("expected ActionListProviders, got %v", result.Action)
		}
	})

	t.Run("provider_switch_invalid", func(t *testing.T) {
		state := newState()
		result := handleCommand("/provider 999", state)
		if result.Action != ActionError {
			t.Errorf("expected ActionError, got %v", result.Action)
		}
	})

	t.Run("provider_switch_proxy_mode_skips_key_check", func(t *testing.T) {
		state := newState()
		state.ProxyMode = true
		// Pick a provider index that likely has no local API key set in test env;
		// with ProxyMode the switch should succeed regardless.
		result := handleCommand("/provider 1", state)
		if result.Action != ActionSwitchProvider {
			t.Errorf("expected ActionSwitchProvider in proxy mode, got %v (message: %s)", result.Action, result.Message)
		}
	})

	t.Run("save_with_no_history", func(t *testing.T) {
		state := newState()
		result := handleCommand("/save", state)
		if result.Action != ActionError {
			t.Errorf("expected ActionError (no history), got %v", result.Action)
		}
		if !strings.Contains(result.Message, "No conversation") {
			t.Errorf("expected message about no conversation")
		}
	})

	t.Run("save_with_history", func(t *testing.T) {
		state := newState()
		state.History = []ChatMessage{
			{Role: "user", Content: "hello"},
			{Role: "assistant", Content: "hi"},
		}
		result := handleCommand("/save", state)
		if result.Action != ActionSave {
			t.Errorf("expected ActionSave, got %v", result.Action)
		}
	})

	t.Run("save_case_insensitive", func(t *testing.T) {
		state := newState()
		state.History = []ChatMessage{{Role: "user", Content: "test"}}

		for _, cmd := range []string{"/save", "/Save", "/SAVE", "/sAvE"} {
			result := handleCommand(cmd, state)
			if result.Action != ActionSave {
				t.Errorf("%q: expected ActionSave, got %v", cmd, result.Action)
			}
		}
	})

	t.Run("empty_input", func(t *testing.T) {
		state := newState()
		result := handleCommand("", state)
		if result.Action != ActionEmpty {
			t.Errorf("expected ActionEmpty, got %v", result.Action)
		}

		result = handleCommand("   ", state)
		if result.Action != ActionEmpty {
			t.Errorf("expected ActionEmpty for whitespace, got %v", result.Action)
		}
	})

	t.Run("regular_message", func(t *testing.T) {
		state := newState()
		result := handleCommand("hello world", state)
		if result.Action != ActionNone {
			t.Errorf("expected ActionNone (send to LLM), got %v", result.Action)
		}
	})

	t.Run("unknown_command", func(t *testing.T) {
		state := newState()
		result := handleCommand("/unknown", state)
		if result.Action != ActionNone {
			t.Errorf("expected ActionNone for unknown command, got %v", result.Action)
		}
	})

	// Mid-conversation tests - simulate a conversation then run commands
	t.Run("mid_conversation_help", func(t *testing.T) {
		state := newState()
		// Simulate some conversation history
		state.History = []ChatMessage{
			{Role: "user", Content: "What is Go?"},
			{Role: "assistant", Content: "Go is a programming language."},
			{Role: "user", Content: "Tell me more"},
			{Role: "assistant", Content: "It was created at Google."},
		}

		result := handleCommand("/help", state)
		if result.Action != ActionHelp {
			t.Errorf("expected ActionHelp mid-conversation, got %v", result.Action)
		}
		// History should be preserved
		if len(state.History) != 4 {
			t.Errorf("expected history to be preserved, got %d messages", len(state.History))
		}
	})

	t.Run("mid_conversation_memory_toggle", func(t *testing.T) {
		state := newState()
		state.History = []ChatMessage{
			{Role: "user", Content: "Hello"},
			{Role: "assistant", Content: "Hi!"},
		}

		// Enable memory (amnesia is on by default)
		result := handleCommand("/memory", state)
		if result.Action != ActionMemory {
			t.Errorf("expected ActionMemory, got %v", result.Action)
		}
		if state.AmnesiaMode {
			t.Error("expected memory to be enabled (amnesia off)")
		}
		// History should still be preserved (just not sent to model)
		if len(state.History) != 2 {
			t.Errorf("expected history preserved, got %d", len(state.History))
		}

		// Disable memory (amnesia back on)
		result = handleCommand("/memory", state)
		if !state.AmnesiaMode {
			t.Error("expected memory to be disabled (amnesia on)")
		}
		// History still preserved
		if len(state.History) != 2 {
			t.Errorf("expected history preserved after toggle, got %d", len(state.History))
		}
	})

	t.Run("mid_conversation_model_switch", func(t *testing.T) {
		state := newState()
		state.History = []ChatMessage{
			{Role: "user", Content: "Question 1"},
			{Role: "assistant", Content: "Answer 1"},
		}
		originalModel := state.CurrentModel

		result := handleCommand("/model 2", state)
		if result.Action != ActionSwitchModel {
			t.Errorf("expected ActionSwitchModel, got %v", result.Action)
		}
		// Model should change
		if state.CurrentModel == originalModel {
			t.Error("expected model to change")
		}
		// History should be preserved
		if len(state.History) != 2 {
			t.Errorf("expected history preserved, got %d", len(state.History))
		}
	})

	t.Run("mid_conversation_save", func(t *testing.T) {
		state := newState()
		state.History = []ChatMessage{
			{Role: "user", Content: "First message"},
			{Role: "assistant", Content: "First response"},
			{Role: "user", Content: "Second message"},
			{Role: "assistant", Content: "Second response"},
		}

		result := handleCommand("/save", state)
		if result.Action != ActionSave {
			t.Errorf("expected ActionSave mid-conversation, got %v", result.Action)
		}
	})

	t.Run("mid_conversation_regular_message", func(t *testing.T) {
		state := newState()
		state.History = []ChatMessage{
			{Role: "user", Content: "Hello"},
			{Role: "assistant", Content: "Hi!"},
		}

		result := handleCommand("Another question", state)
		if result.Action != ActionNone {
			t.Errorf("expected ActionNone (send to LLM), got %v", result.Action)
		}
		// History unchanged by handleCommand (actual addition happens in InteractiveSession)
		if len(state.History) != 2 {
			t.Errorf("expected history unchanged by handleCommand, got %d", len(state.History))
		}
	})

	t.Run("multiple_commands_sequence", func(t *testing.T) {
		state := newState()

		// Simulate a full session with multiple commands
		commands := []struct {
			input          string
			expectedAction CommandAction
		}{
			{"hello", ActionNone},           // Message to LLM
			{"/help", ActionHelp},           // Help
			{"/memory", ActionMemory},       // Enable memory
			{"another message", ActionNone}, // Message to LLM
			{"/model", ActionListModels},    // List models
			{"/memory", ActionMemory},       // Disable memory
			{"/provider", ActionListProviders},
		}

		// Add some history to simulate conversation
		state.History = []ChatMessage{
			{Role: "user", Content: "test"},
			{Role: "assistant", Content: "response"},
		}

		for _, cmd := range commands {
			result := handleCommand(cmd.input, state)
			if result.Action != cmd.expectedAction {
				t.Errorf("command %q: expected %v, got %v", cmd.input, cmd.expectedAction, result.Action)
			}
		}

		// After all commands, history should still be intact
		if len(state.History) != 2 {
			t.Errorf("expected history preserved through commands, got %d", len(state.History))
		}
	})
}

func TestSpinner(t *testing.T) {
	t.Run("can_start_and_stop", func(t *testing.T) {
		spinner := NewSpinner()

		// Start should not block
		spinner.Start()

		// Let it run briefly
		time.Sleep(100 * time.Millisecond)

		// Stop should not block or panic
		spinner.Stop()
	})

	t.Run("multiple_stops_are_safe", func(t *testing.T) {
		spinner := NewSpinner()
		spinner.Start()
		time.Sleep(50 * time.Millisecond)

		// Multiple stops should be safe
		spinner.Stop()
		spinner.Stop() // Should not panic
	})

	t.Run("stop_without_start_is_safe", func(t *testing.T) {
		spinner := NewSpinner()
		// Stop without start should not panic
		spinner.Stop()
	})
}

func TestHandleCommandModelPassthroughProvider(t *testing.T) {
	spec := "openrouter/openai/gpt-4o-mini"
	state := &SessionState{Provider: Provider("openrouter"), CurrentModel: spec, Passthrough: spec, ProxyMode: true}
	if r := handleCommand("/model", state); r.Action != ActionListModels {
		t.Errorf("expected ActionListModels, got %v", r.Action)
	}
	// neither a number nor a name can pick a model: there is no list to pick from
	for _, cmd := range []string{"/model 1", "/model gpt-4o"} {
		r := handleCommand(cmd, state)
		if r.Action != ActionError || !strings.Contains(r.Message, "No model list") {
			t.Errorf("%s: expected a no-model-list error, got %v %q", cmd, r.Action, r.Message)
		}
		if state.CurrentModel != spec {
			t.Errorf("%s: model should be unchanged, got %s", cmd, state.CurrentModel)
		}
	}

	// /provider offers the built-in providers plus the pass-through one, so a switch
	// away from it can be undone
	back := len(AllProviders) + 1
	if n := len(providerChoices(state)); n != back {
		t.Fatalf("expected %d provider choices, got %d", back, n)
	}
	if r := handleCommand("/provider 2", state); r.Action != ActionSwitchProvider || state.Provider != AllProviders[1] || state.CurrentModel != getDefaultModel(AllProviders[1]) {
		t.Errorf("expected a switch to %s, got %v %s %s", AllProviders[1], r.Action, state.Provider, state.CurrentModel)
	}
	if r := handleCommand(fmt.Sprintf("/provider %d", back), state); r.Action != ActionSwitchProvider || state.Provider != Provider("openrouter") || state.CurrentModel != spec {
		t.Errorf("expected a switch back to the pass-through model, got %v %s %s", r.Action, state.Provider, state.CurrentModel)
	}
	if r := handleCommand(fmt.Sprintf("/provider %d", back+1), state); r.Action != ActionError || !strings.Contains(r.Message, fmt.Sprintf("1-%d", back)) {
		t.Errorf("expected an invalid-number error listing 1-%d, got %v %q", back, r.Action, r.Message)
	}

	// a session that did not start on a pass-through model offers only the built-ins
	plain := &SessionState{Provider: ProviderClaude, CurrentModel: DefaultModels.Claude, ProxyMode: true}
	if n := len(providerChoices(plain)); n != len(AllProviders) {
		t.Errorf("expected %d provider choices, got %d", len(AllProviders), n)
	}
	if r := handleCommand(fmt.Sprintf("/provider %d", back), plain); r.Action != ActionError {
		t.Errorf("expected an error for a provider number past the built-ins, got %v", r.Action)
	}
}

func TestHandleCommandCustomEndpoint(t *testing.T) {
	state := &SessionState{
		Provider:       ProviderChatGPT,
		CurrentModel:   "llm_auto-big",
		CustomEndpoint: "http://127.0.0.1:8080/v1",
		CustomModels:   []string{"kev-4b", "llm_auto-big", "llm_glm-5.3-flash-pp"},
	}

	if r := handleCommand("/model", state); r.Action != ActionListModels {
		t.Errorf("/model: expected ActionListModels, got %v", r.Action)
	}

	// Switch by 1-based number from the live model list
	if r := handleCommand("/model 3", state); r.Action != ActionSwitchModel || state.CurrentModel != "llm_glm-5.3-flash-pp" || r.ModelIndex != 2 {
		t.Errorf("/model 3: got %+v model=%q", r, state.CurrentModel)
	}

	// Out-of-range number is rejected
	if r := handleCommand("/model 99", state); r.Action != ActionError || !strings.Contains(r.Message, "Use 1-3") {
		t.Errorf("/model 99: got %+v", r)
	}

	// Direct model name also works
	if r := handleCommand("/model custom/other-model", state); r.Action != ActionSwitchModel || state.CurrentModel != "custom/other-model" {
		t.Errorf("/model name: got %+v model=%q", r, state.CurrentModel)
	}

	// Provider switching is disabled while OPENAI_BASE_URL is set
	for _, cmd := range []string{"/provider", "/provider 1"} {
		if r := handleCommand(cmd, state); r.Action != ActionError || !strings.Contains(r.Message, "OPENAI_BASE_URL") {
			t.Errorf("%s: expected error mentioning OPENAI_BASE_URL, got %+v", cmd, r)
		}
	}

	// Empty model list + numeric index explains how to proceed
	empty := &SessionState{
		Provider:       ProviderChatGPT,
		CurrentModel:   "llm_auto-big",
		CustomEndpoint: "http://127.0.0.1:8080/v1",
	}
	if r := handleCommand("/model 1", empty); r.Action != ActionError || !strings.Contains(r.Message, "/model <name>") {
		t.Errorf("empty list /model 1: got %+v", r)
	}
}

func TestFormatCustomModelsList(t *testing.T) {
	t.Run("fresh_list_updates_state", func(t *testing.T) {
		state := &SessionState{
			CurrentModel:   "llm_auto-big",
			CustomEndpoint: "http://127.0.0.1:8080/v1",
		}
		out := formatCustomModelsList(state, func() ([]string, error) {
			return []string{"kev-4b", "llm_auto-big"}, nil
		})
		if len(state.CustomModels) != 2 {
			t.Fatalf("expected 2 cached models, got %v", state.CustomModels)
		}
		if strings.Contains(out, "Could not refresh") {
			t.Errorf("fresh list should not show stale warning:\n%s", out)
		}
		if !strings.Contains(out, "→ 2\\. `llm_auto-big`") {
			t.Errorf("expected current model marker in output:\n%s", out)
		}
	})

	t.Run("stale_list_shows_warning_and_preserves_cache", func(t *testing.T) {
		state := &SessionState{
			CurrentModel:   "kev-4b",
			CustomEndpoint: "http://127.0.0.1:8080/v1",
			CustomModels:   []string{"kev-4b", "llm_auto-big"},
		}
		out := formatCustomModelsList(state, func() ([]string, error) {
			return nil, errors.New("dial tcp: connection refused")
		})
		if !strings.Contains(out, "Could not refresh from `http://127.0.0.1:8080/v1` (dial tcp: connection refused); showing the last list fetched.") {
			t.Errorf("expected stale-list warning in output:\n%s", out)
		}
		if !strings.Contains(out, "→ 1\\. `kev-4b`") || !strings.Contains(out, "2\\. `llm_auto-big`") {
			t.Errorf("expected cached models in output:\n%s", out)
		}
	})

	t.Run("error_with_empty_cache", func(t *testing.T) {
		state := &SessionState{
			CurrentModel:   "kev-4b",
			CustomEndpoint: "http://127.0.0.1:8080/v1",
		}
		out := formatCustomModelsList(state, func() ([]string, error) {
			return nil, errors.New("timeout")
		})
		if !strings.Contains(out, "Could not list models") || !strings.Contains(out, "timeout") {
			t.Errorf("expected error message in output:\n%s", out)
		}
	})

	t.Run("empty_list_from_server", func(t *testing.T) {
		state := &SessionState{
			CurrentModel:   "kev-4b",
			CustomEndpoint: "http://127.0.0.1:8080/v1",
			CustomModels:   []string{"old-model"},
		}
		out := formatCustomModelsList(state, func() ([]string, error) {
			return []string{}, nil
		})
		if len(state.CustomModels) != 0 {
			t.Errorf("expected cache cleared when server returns empty list, got %v", state.CustomModels)
		}
		if !strings.Contains(out, "No models reported") {
			t.Errorf("expected empty-list message in output:\n%s", out)
		}
	})
}

// What the model is sent, and what is kept, when messages fail and are retried
func TestSendMessageRetry(t *testing.T) {
	var sent []string
	var answer string // "" to fail
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Messages []struct {
				Content string `json:"content"`
			} `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		sent = nil
		for _, m := range body.Messages {
			sent = append(sent, m.Content)
		}
		if answer == "" {
			http.Error(w, `{"error":{"message":"no"}}`, http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprintf(w, `data: {"id":"x","object":"chat.completion.chunk","model":"m","choices":[{"index":0,"delta":{"role":"assistant","content":%q},"finish_reason":"stop"}]}`+"\n\ndata: [DONE]\n\n", answer)
	}))
	defer srv.Close()
	t.Setenv(llmProxyURLEnvVar, srv.URL+"/v1")

	state := &SessionState{Provider: ProviderMoonshot, CurrentModel: "kimi-k3.1-pro", ProxyMode: true}
	for _, step := range []struct {
		name, input, answer string
		retry               bool
		sent, kept          string
	}{
		{"first message fails", "q1", "", false, "q1", ""},
		{"retry fails too", "", "", true, "q1", ""},
		{"retry is answered", "", "a1", true, "q1", "q1 a1"},
		{"next message fails", "q2", "", false, "q1 a1 q2", "q1 a1"},
		{"its retry keeps the first exchange", "", "a2", true, "q1 a1 q2", "q1 a1 q2 a2"},
		{"failed retry of an answered message keeps the answer", "", "", true, "q1 a1 q2", "q1 a1 q2 a2"},
		{"retry of an answered message replaces the answer", "", "a2b", true, "q1 a1 q2", "q1 a1 q2 a2b"},
		{"the chat goes on from the new answer", "q3", "a3", false, "q1 a1 q2 a2b q3", "q1 a1 q2 a2b q3 a3"},
	} {
		answer = step.answer
		_, err := sendMessage(state, step.input, step.retry, func(string) {})
		if (err != nil) != (step.answer == "") {
			t.Fatalf("%s: err = %v", step.name, err)
		}
		if got := strings.Join(sent, " "); got != step.sent {
			t.Errorf("%s: sent %q, want %q", step.name, got, step.sent)
		}
		var kept []string
		for _, m := range state.History {
			kept = append(kept, m.Content)
		}
		if got := strings.Join(kept, " "); got != step.kept {
			t.Errorf("%s: kept %q, want %q", step.name, got, step.kept)
		}
	}
}

// gollm -i "question" sends the question first, then the chat carries on from the reply
func TestInteractivePromptArgument(t *testing.T) {
	var sent [][]string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Messages []struct{ Content string }
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("%s: %v", r.URL.Path, err)
		}
		var messages []string
		for _, m := range body.Messages {
			messages = append(messages, m.Content)
		}
		sent = append(sent, messages)
		sse(w, delta(fmt.Sprintf("reply %d", len(sent)), ""), "[DONE]")
	}))
	defer srv.Close()

	for _, c := range []struct {
		prompt string
		want   string
	}{
		{" first question ", "[[first question] [first question reply 1 follow up]]"},
		{"/memory", "[[follow up]]"}, // a command is run, not sent
		{" ", "[[follow up]]"},
	} {
		sent = nil
		cmd := exec.Command(os.Args[0], "-i", "--openai", c.prompt)
		cmd.Env = append(os.Environ(), runAsGollmEnvVar+"=1", openAIBaseURLEnvVar+"="+srv.URL+"/v1", openAIModelEnvVar+"=test-model")
		cmd.Stdin = strings.NewReader("follow up\n")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%q: %v\n%s", c.prompt, err, out)
		}
		if got := fmt.Sprint(sent); got != c.want {
			t.Errorf("%q: sent %s, want %s\n%s", c.prompt, got, c.want, out)
		}
		if p := strings.TrimSpace(c.prompt); p != "" && !strings.Contains(string(out), "> "+p+"\n") {
			t.Errorf("%q isn't shown at the prompt:\n%s", c.prompt, out)
		}
	}
}
