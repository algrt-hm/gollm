package main

import (
	"bufio"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"

	"golang.org/x/term"
)

// ChatMessage represents a single message in the conversation
type ChatMessage struct {
	Role    string // "user" or "assistant"
	Content string
}

// Spinner displays an ASCII spinner while waiting for operations
type Spinner struct {
	frames  []string
	delay   time.Duration
	stop    chan struct{}
	stopped chan struct{}
	mu      sync.Mutex
	running bool
}

// NewSpinner creates a new spinner with default frames
func NewSpinner() *Spinner {
	return &Spinner{
		frames:  []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"},
		delay:   80 * time.Millisecond,
		stop:    make(chan struct{}),
		stopped: make(chan struct{}),
	}
}

// Start begins the spinner animation
func (s *Spinner) Start() {
	s.mu.Lock()
	if s.running {
		s.mu.Unlock()
		return
	}
	s.running = true
	s.stop = make(chan struct{})
	s.stopped = make(chan struct{})
	s.mu.Unlock()

	go func() {
		defer close(s.stopped)
		i := 0
		for {
			select {
			case <-s.stop:
				// Clear the spinner line
				fmt.Print("\r\033[K")
				return
			default:
				fmt.Printf("\r%s ", s.frames[i%len(s.frames)])
				i++
				time.Sleep(s.delay)
			}
		}
	}()
}

// Stop halts the spinner and clears the line
func (s *Spinner) Stop() {
	s.mu.Lock()
	if !s.running {
		s.mu.Unlock()
		return
	}
	s.running = false
	s.mu.Unlock()

	close(s.stop)
	<-s.stopped
}

// MultilineReader handles multiline input with history and line editing.
// Enter adds newlines (Ctrl+D submits), with support for cursor movement,
// input history (Up/Down), and standard terminal editing shortcuts.
type MultilineReader struct {
	fd      int
	history []string
	histIdx int
	saved   string // saved current input when browsing history
}

// NewMultilineReader creates a new multiline reader
func NewMultilineReader() *MultilineReader {
	return &MultilineReader{
		fd: int(os.Stdin.Fd()),
	}
}

// cursorPos returns the display line and column for a cursor position in the buffer
func cursorPos(buf []rune, cursor int) (line, col int) {
	for i := 0; i < cursor && i < len(buf); i++ {
		if buf[i] == '\n' {
			line++
			col = 0
		} else {
			col++
		}
	}
	return
}

// lineStart returns the buffer index of the start of the line containing the cursor
func lineStart(buf []rune, cursor int) int {
	for i := cursor - 1; i >= 0; i-- {
		if buf[i] == '\n' {
			return i + 1
		}
	}
	return 0
}

// lineEnd returns the buffer index of the end of the line containing the cursor
func lineEnd(buf []rune, cursor int) int {
	for i := cursor; i < len(buf); i++ {
		if buf[i] == '\n' {
			return i
		}
	}
	return len(buf)
}

// redraw clears the input area and redraws the buffer, positioning the terminal
// cursor to match the buffer cursor. prevCurLine is the display line the terminal
// cursor was on before this call. Returns the new cursor display line.
func (r *MultilineReader) redraw(buf []rune, cursor int, prevCurLine int) int {
	curLine, curCol := cursorPos(buf, cursor)
	lines := strings.Split(string(buf), "\n")

	var out strings.Builder

	// Move terminal cursor to start of input area
	if prevCurLine > 0 {
		fmt.Fprintf(&out, "\033[%dA", prevCurLine)
	}
	out.WriteString("\r\033[J") // column 0, clear to end of screen

	// Print all lines with prompt/continuation prefixes
	for i, line := range lines {
		if i > 0 {
			out.WriteString("\r\n")
		}
		if i == 0 {
			out.WriteString("> ")
		} else {
			out.WriteString("  ")
		}
		out.WriteString(line)
	}

	// Position terminal cursor at the buffer cursor location
	lastLine := len(lines) - 1
	if lastLine > curLine {
		fmt.Fprintf(&out, "\033[%dA", lastLine-curLine)
	}
	fmt.Fprintf(&out, "\r\033[%dC", curCol+2) // +2 for "> " or "  " prefix

	fmt.Print(out.String())
	return curLine
}

// ReadMultiline reads multiline input from the terminal with full line editing.
// Enter adds a newline, Ctrl+D submits. Supports cursor movement (Left/Right,
// Home/End, Ctrl+A/E), input history (Up/Down), and editing (Ctrl+W, Ctrl+U, Delete).
func (r *MultilineReader) ReadMultiline() (string, error) {
	if !term.IsTerminal(r.fd) {
		return r.readLineFallback()
	}

	oldState, err := term.MakeRaw(r.fd)
	if err != nil {
		fmt.Fprintf(os.Stderr, "[raw mode failed: %v]\n", err)
		return r.readLineFallback()
	}

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	defer signal.Stop(sigCh)

	restore := func() { term.Restore(r.fd, oldState) }
	defer restore()

	// done lets the signal watcher exit when this call returns,
	// otherwise we'd leak one goroutine per prompt
	done := make(chan struct{})
	defer close(done)

	go func() {
		select {
		case <-sigCh:
			restore()
			os.Exit(0)
		case <-done:
		}
	}()

	var buf []rune
	cursor := 0
	curLine := 0 // display line the terminal cursor is on

	r.histIdx = len(r.history)
	r.saved = ""

	// readByte reads a single byte; ok is false on read error/EOF so callers
	// can abandon a partially-read sequence instead of spinning on zero bytes
	readByte := func() (byte, bool) {
		b := make([]byte, 1)
		n, err := os.Stdin.Read(b)
		if err != nil || n == 0 {
			return 0, false
		}
		return b[0], true
	}

	for {
		b := make([]byte, 1)
		_, err := os.Stdin.Read(b)
		if err != nil {
			return string(buf), err
		}

		char := b[0]

		switch {
		case char == 0x1b: // ESC - start of escape sequence
			next, ok := readByte()
			if !ok {
				break
			}
			if next == '[' {
				// CSI sequence: ESC [ <params> <final>
				var params []byte
				for {
					p, ok := readByte()
					if !ok {
						break
					}
					if p >= 0x40 && p <= 0x7E {
						switch p {
						case 'A': // Up - history previous
							if len(r.history) > 0 && r.histIdx > 0 {
								if r.histIdx == len(r.history) {
									r.saved = string(buf)
								}
								r.histIdx--
								buf = []rune(r.history[r.histIdx])
								cursor = len(buf)
								curLine = r.redraw(buf, cursor, curLine)
							}
						case 'B': // Down - history next
							if r.histIdx < len(r.history) {
								r.histIdx++
								if r.histIdx == len(r.history) {
									buf = []rune(r.saved)
								} else {
									buf = []rune(r.history[r.histIdx])
								}
								cursor = len(buf)
								curLine = r.redraw(buf, cursor, curLine)
							}
						case 'C': // Right
							if cursor < len(buf) {
								cursor++
								curLine = r.redraw(buf, cursor, curLine)
							}
						case 'D': // Left
							if cursor > 0 {
								cursor--
								curLine = r.redraw(buf, cursor, curLine)
							}
						case 'H': // Home
							start := lineStart(buf, cursor)
							if cursor != start {
								cursor = start
								curLine = r.redraw(buf, cursor, curLine)
							}
						case 'F': // End
							end := lineEnd(buf, cursor)
							if cursor != end {
								cursor = end
								curLine = r.redraw(buf, cursor, curLine)
							}
						case '~': // Extended keys
							switch string(params) {
							case "3": // Delete
								if cursor < len(buf) {
									buf = append(buf[:cursor], buf[cursor+1:]...)
									curLine = r.redraw(buf, cursor, curLine)
								}
							case "1": // Home (alternate)
								start := lineStart(buf, cursor)
								if cursor != start {
									cursor = start
									curLine = r.redraw(buf, cursor, curLine)
								}
							case "4": // End (alternate)
								end := lineEnd(buf, cursor)
								if cursor != end {
									cursor = end
									curLine = r.redraw(buf, cursor, curLine)
								}
							}
						}
						break
					}
					params = append(params, p)
				}
			} else if next == 'O' {
				// SS3 sequence
				p, ok := readByte()
				if !ok {
					break
				}
				switch p {
				case 'H': // Home
					start := lineStart(buf, cursor)
					if cursor != start {
						cursor = start
						curLine = r.redraw(buf, cursor, curLine)
					}
				case 'F': // End
					end := lineEnd(buf, cursor)
					if cursor != end {
						cursor = end
						curLine = r.redraw(buf, cursor, curLine)
					}
				}
			}

		case char == 0x04: // Ctrl+D - submit
			fmt.Print("\r\n")
			result := string(buf)
			if strings.TrimSpace(result) != "" {
				r.history = append(r.history, result)
			}
			return result, nil

		case char == 0x03: // Ctrl+C - cancel
			fmt.Print("^C\r\n")
			return "", nil

		case char == 0x01: // Ctrl+A - start of line
			start := lineStart(buf, cursor)
			if cursor != start {
				cursor = start
				curLine = r.redraw(buf, cursor, curLine)
			}

		case char == 0x05: // Ctrl+E - end of line
			end := lineEnd(buf, cursor)
			if cursor != end {
				cursor = end
				curLine = r.redraw(buf, cursor, curLine)
			}

		case char == 0x15: // Ctrl+U - clear to start of line
			start := lineStart(buf, cursor)
			if cursor > start {
				buf = append(buf[:start], buf[cursor:]...)
				cursor = start
				curLine = r.redraw(buf, cursor, curLine)
			}

		case char == 0x17: // Ctrl+W - delete word backward
			if cursor > 0 {
				end := cursor
				// Skip spaces backward (stop at newline)
				for cursor > 0 && buf[cursor-1] == ' ' {
					cursor--
				}
				// Skip non-spaces backward (stop at space or newline)
				for cursor > 0 && buf[cursor-1] != ' ' && buf[cursor-1] != '\n' {
					cursor--
				}
				if cursor < end {
					buf = append(buf[:cursor], buf[end:]...)
					curLine = r.redraw(buf, cursor, curLine)
				}
			}

		case char == '\r' || char == '\n': // Enter
			trimmed := strings.TrimSpace(string(buf))
			if isImmediateCommand(trimmed) {
				fmt.Print("\r\n")
				result := string(buf)
				if strings.TrimSpace(result) != "" {
					r.history = append(r.history, result)
				}
				return result, nil
			}
			// Insert newline at cursor position
			buf = append(buf, 0)
			copy(buf[cursor+1:], buf[cursor:])
			buf[cursor] = '\n'
			cursor++
			curLine = r.redraw(buf, cursor, curLine)

		case char == 0x7f || char == 0x08: // Backspace
			if cursor > 0 {
				buf = append(buf[:cursor-1], buf[cursor:]...)
				cursor--
				curLine = r.redraw(buf, cursor, curLine)
			}

		default: // Regular character (possibly the first byte of a multi-byte UTF-8 sequence)
			ch := rune(char)
			if char >= 0x80 {
				// Number of continuation bytes expected after this lead byte
				n := 0
				switch {
				case char&0xE0 == 0xC0:
					n = 1
				case char&0xF0 == 0xE0:
					n = 2
				case char&0xF8 == 0xF0:
					n = 3
				}
				if n == 0 {
					break // invalid UTF-8 lead byte, ignore
				}
				seq := []byte{char}
				for i := 0; i < n; i++ {
					cb, ok := readByte()
					if !ok {
						break
					}
					seq = append(seq, cb)
				}
				decoded, size := utf8.DecodeRune(seq)
				if len(seq) != n+1 || (decoded == utf8.RuneError && size <= 1) {
					break // incomplete or invalid sequence, ignore
				}
				ch = decoded
			}
			buf = append(buf, 0)
			copy(buf[cursor+1:], buf[cursor:])
			buf[cursor] = ch
			cursor++
			curLine = r.redraw(buf, cursor, curLine)
		}
	}
}

// readLineFallback uses simple line reading when raw mode is unavailable
func (r *MultilineReader) readLineFallback() (string, error) {
	reader := bufio.NewReader(os.Stdin)
	input, err := reader.ReadString('\n')
	return strings.TrimSuffix(input, "\n"), err
}

// isExitCommand reports whether input (already trimmed) ends the session. A
// bare "exit" counts too: it is never worth sending to the model.
func isExitCommand(input string) bool {
	switch input {
	case "/exit", "/quit", "exit":
		return true
	}
	return false
}

// isImmediateCommand checks if the input is a command that should submit on Enter
func isImmediateCommand(input string) bool {
	input = strings.TrimSpace(input)
	if input == "" {
		return false
	}
	if isExitCommand(input) {
		return true
	}
	// Slash commands
	if strings.HasPrefix(input, "/") {
		return true
	}
	return false
}

// CommandAction represents the result of processing a command
type CommandAction int

const (
	ActionNone           CommandAction = iota // Not a command, send to LLM
	ActionExit                                // Exit the session
	ActionHelp                                // Show help
	ActionMemory                              // Toggle memory mode
	ActionListModels                          // List available models
	ActionSwitchModel                         // Switch to a different model
	ActionListProviders                       // List available providers
	ActionSwitchProvider                      // Switch to a different provider
	ActionSave                                // Save conversation
	ActionCite                                // Toggle citation display
	ActionEmpty                               // Empty input, ignore
	ActionError                               // Error occurred
)

// CommandResult contains the result of processing a command
type CommandResult struct {
	Action        CommandAction
	Message       string // Message to display to user
	Error         error  // Error if Action is ActionError
	ModelIndex    int    // For ActionSwitchModel
	ProviderIndex int    // For ActionSwitchProvider
}

// SessionState holds the current state of an interactive session
type SessionState struct {
	Provider       Provider
	CurrentModel   string
	History        []ChatMessage
	AmnesiaMode    bool
	ProxyMode      bool
	ShowCitations  bool
	Passthrough    string   // the -m pass-through model the session started on, "" otherwise
	CustomEndpoint string   // OPENAI_BASE_URL when using a custom OpenAI-compatible endpoint, "" otherwise
	CustomModels   []string // live models fetched from CustomEndpoint's /models endpoint
	SessionID      string   // X-Session-Id sent on custom endpoint requests
}

// handleCommand processes user input and returns what action to take
// This function is separated out to make it testable
func handleCommand(input string, state *SessionState) CommandResult {
	input = strings.TrimSpace(input)

	// Empty input
	if input == "" {
		return CommandResult{Action: ActionEmpty}
	}

	if isExitCommand(input) {
		return CommandResult{Action: ActionExit, Message: "*Goodbye!*"}
	}

	// Help command
	if input == "/help" {
		return CommandResult{Action: ActionHelp}
	}

	// Memory toggle
	if input == "/memory" {
		state.AmnesiaMode = !state.AmnesiaMode
		msg := "*Memory enabled* - chat history will be sent to the model"
		if state.AmnesiaMode {
			msg = "*Memory disabled* - chat history will not be sent to the model"
		}
		return CommandResult{Action: ActionMemory, Message: msg}
	}

	// Citation toggle
	if input == "/cite" {
		state.ShowCitations = !state.ShowCitations
		msg := "*Citations enabled* - Perplexity responses will include citations"
		if !state.ShowCitations {
			msg = "*Citations disabled* - Perplexity responses will omit citations"
		}
		return CommandResult{Action: ActionCite, Message: msg}
	}

	// Model commands
	if input == "/model" {
		return CommandResult{Action: ActionListModels}
	}
	if strings.HasPrefix(input, "/model ") {
		parts := strings.SplitN(input, " ", 2)
		if len(parts) == 2 {
			arg := strings.TrimSpace(parts[1])
			if state.CustomEndpoint != "" {
				if arg == "" {
					return CommandResult{Action: ActionError, Message: "*Specify a model number or name.* Use `/model` to list available models."}
				}
				if num, err := strconv.Atoi(arg); err == nil {
					if len(state.CustomModels) == 0 {
						return CommandResult{
							Action:  ActionError,
							Message: fmt.Sprintf("*No models loaded from `%s` yet.* Run `/model` first or use `/model <name>`.", state.CustomEndpoint),
						}
					}
					if num < 1 || num > len(state.CustomModels) {
						return CommandResult{
							Action:  ActionError,
							Message: fmt.Sprintf("*Invalid model number.* Use 1-%d", len(state.CustomModels)),
						}
					}
					state.CurrentModel = state.CustomModels[num-1]
					return CommandResult{
						Action:     ActionSwitchModel,
						Message:    fmt.Sprintf("*Switched to model:* `%s`", state.CurrentModel),
						ModelIndex: num - 1,
					}
				}
				state.CurrentModel = arg
				return CommandResult{
					Action:     ActionSwitchModel,
					Message:    fmt.Sprintf("*Switched to model:* `%s`", state.CurrentModel),
					ModelIndex: -1,
				}
			}
			// A pass-through provider has no list to pick from, whatever was typed
			availableModels := getAvailableModels(state.Provider)
			if len(availableModels) == 0 {
				return CommandResult{Action: ActionError, Message: noModelListMessage(state)}
			}
			num, err := strconv.Atoi(arg)
			if err != nil || num < 1 || num > len(availableModels) {
				return CommandResult{
					Action:  ActionError,
					Message: fmt.Sprintf("*Invalid model number.* Use 1-%d", len(availableModels)),
				}
			}
			state.CurrentModel = availableModels[num-1]
			return CommandResult{
				Action:     ActionSwitchModel,
				Message:    fmt.Sprintf("*Switched to model:* `%s`", state.CurrentModel),
				ModelIndex: num - 1,
			}
		}
	}

	// Provider commands
	if input == "/provider" {
		if state.CustomEndpoint != "" {
			return CommandResult{
				Action:  ActionError,
				Message: fmt.Sprintf("*Provider switching is disabled while `%s` is set* (`%s`).\n\nUnset `%s` to switch between built-in providers.", openAIBaseURLEnvVar, state.CustomEndpoint, openAIBaseURLEnvVar),
			}
		}
		return CommandResult{Action: ActionListProviders}
	}
	if strings.HasPrefix(input, "/provider ") {
		if state.CustomEndpoint != "" {
			return CommandResult{
				Action:  ActionError,
				Message: fmt.Sprintf("*Provider switching is disabled while `%s` is set* (`%s`).\n\nUnset `%s` to switch between built-in providers.", openAIBaseURLEnvVar, state.CustomEndpoint, openAIBaseURLEnvVar),
			}
		}
		parts := strings.SplitN(input, " ", 2)
		if len(parts) == 2 {
			choices := providerChoices(state)
			num, err := strconv.Atoi(strings.TrimSpace(parts[1]))
			if err != nil || num < 1 || num > len(choices) {
				return CommandResult{
					Action:  ActionError,
					Message: fmt.Sprintf("*Invalid provider number.* Use 1-%d", len(choices)),
				}
			}
			newProvider := choices[num-1]
			newModel := getDefaultModel(newProvider)
			if num > len(AllProviders) {
				// back to the pass-through model the session started on
				newModel = state.Passthrough
			} else if !state.ProxyMode && !hasAPIKey(newProvider) {
				return CommandResult{
					Action:  ActionError,
					Message: fmt.Sprintf("*Cannot switch to %s:* API key not set.\n\nSet the environment variable for this provider and restart.", newProvider),
				}
			}
			state.Provider = newProvider
			state.CurrentModel = newModel
			return CommandResult{
				Action:        ActionSwitchProvider,
				Message:       fmt.Sprintf("*Switched to provider:* **%s**\n*Model:* `%s`", state.Provider, state.CurrentModel),
				ProviderIndex: num - 1,
			}
		}
	}

	// Save command (case-insensitive)
	if strings.EqualFold(input, "/save") {
		if len(state.History) == 0 {
			return CommandResult{
				Action:  ActionError,
				Message: "*No conversation to save yet.*",
			}
		}
		return CommandResult{Action: ActionSave}
	}

	// Not a command - will be sent to LLM
	return CommandResult{Action: ActionNone}
}

// noModelListMessage is what /model says for a pass-through provider, which has no
// entry in AvailableModels: the model was named with -m and goes to the proxy as given
func noModelListMessage(state *SessionState) string {
	msg := fmt.Sprintf("*No model list for %s:* `%s` was given with `-m` and goes to the proxy as given. Restart with another `-m` to change it, or `/provider <number>` to switch provider", state.Provider, state.CurrentModel)
	if state.Passthrough != "" {
		msg += " (`/provider` lists this one too, so you can come back)"
	}
	return msg + "."
}

// providerChoices is what /provider offers: the providers gollm has a client for and,
// when the session started on a pass-through model, that model's provider last, so a
// session that has switched away can return to it
func providerChoices(state *SessionState) []Provider {
	if state.Passthrough == "" {
		return AllProviders
	}
	return append(append([]Provider{}, AllProviders...), passthroughProvider(state.Passthrough))
}

// Provider represents a chat provider
type Provider string

const (
	ProviderClaude     Provider = "Claude"
	ProviderChatGPT    Provider = "ChatGPT"
	ProviderGemini     Provider = "Gemini"
	ProviderCerebras   Provider = "Cerebras"
	ProviderPerplexity Provider = "Perplexity"
	ProviderDeepseek   Provider = "DeepSeek"
)

// AllProviders lists all available providers
var AllProviders = []Provider{
	ProviderClaude,
	ProviderChatGPT,
	ProviderGemini,
	ProviderCerebras,
	ProviderPerplexity,
	ProviderDeepseek,
}

// ProviderPreference defines the order of preference for auto-selecting a provider
// The first provider with a valid API key will be used
var ProviderPreference = []Provider{
	ProviderClaude,
	ProviderChatGPT,
	ProviderDeepseek,
	ProviderGemini,
	ProviderPerplexity,
	ProviderCerebras,
}

// hasAPIKey checks if an API key is set for the given provider
func hasAPIKey(provider Provider) bool {
	switch provider {
	case ProviderClaude:
		return getClaudeAPIKey() != ""
	case ProviderChatGPT:
		return getChatGPTAPIKey() != ""
	case ProviderGemini:
		return getGeminiAPIKey() != ""
	case ProviderCerebras:
		return getCerebrasAPIKey() != ""
	case ProviderPerplexity:
		return getPerplexityAPIKey() != ""
	case ProviderDeepseek:
		return getDeepseekAPIKey() != ""
	default:
		return false
	}
}

// GetPreferredProvider returns the first provider from the preference list
// that has an API key set, or falls back to the first in the list
func GetPreferredProvider() Provider {
	for _, p := range ProviderPreference {
		if hasAPIKey(p) {
			return p
		}
	}
	// Fallback to first preference if none have keys (will error later)
	return ProviderPreference[0]
}

// getAvailableModels returns the available models for a provider
func getAvailableModels(provider Provider) []string {
	switch provider {
	case ProviderClaude:
		return AvailableModels.Claude
	case ProviderChatGPT:
		return AvailableModels.ChatGPT
	case ProviderGemini:
		return AvailableModels.Gemini
	case ProviderCerebras:
		return AvailableModels.Cerebras
	case ProviderPerplexity:
		return AvailableModels.Perplexity
	case ProviderDeepseek:
		return AvailableModels.Deepseek
	default:
		return nil
	}
}

// getDefaultModel returns the default model for a provider
func getDefaultModel(provider Provider) string {
	switch provider {
	case ProviderClaude:
		return DefaultModels.Claude
	case ProviderChatGPT:
		return string(DefaultModels.ChatGPT)
	case ProviderGemini:
		return DefaultModels.Gemini
	case ProviderCerebras:
		return DefaultModels.Cerebras
	case ProviderPerplexity:
		return DefaultModels.Perplexity
	case ProviderDeepseek:
		return DefaultModels.Deepseek
	default:
		return ""
	}
}

// callChat calls the appropriate chat function for the provider
// When proxyMode is true, all calls route through the LLM Proxy
func callChat(provider Provider, history []ChatMessage, userInput string, model string, proxyMode bool, showCitations bool, sessionID string) (string, error) {
	if proxyMode {
		return llmproxyChat(history, userInput, proxyModelName(provider, model), showCitations)
	}
	switch provider {
	case ProviderClaude:
		return claudeChat(history, userInput, model)
	case ProviderChatGPT:
		return chatGPTChat(history, userInput, model, sessionID)
	case ProviderGemini:
		return geminiChat(history, userInput, model)
	case ProviderCerebras:
		return cerebrasChat(history, userInput, model)
	case ProviderPerplexity:
		return perplexityChat(history, userInput, model, showCitations)
	case ProviderDeepseek:
		return deepseekChat(history, userInput, model)
	default:
		return "", fmt.Errorf("unknown provider: %s", provider)
	}
}

// formatConversationMarkdown formats the chat history as markdown
func formatConversationMarkdown(history []ChatMessage, provider Provider, model string) string {
	var sb strings.Builder

	sb.WriteString("# Conversation Log\n\n")
	sb.WriteString(fmt.Sprintf("**Provider:** %s\n", provider))
	sb.WriteString(fmt.Sprintf("**Model:** %s\n", model))
	sb.WriteString(fmt.Sprintf("**Date:** %s\n\n", time.Now().Format("2006-01-02 15:04:05")))
	sb.WriteString("---\n\n")

	for _, msg := range history {
		if msg.Role == "user" {
			sb.WriteString("## User\n\n")
		} else {
			sb.WriteString("## Assistant\n\n")
		}
		sb.WriteString(msg.Content)
		sb.WriteString("\n\n---\n\n")
	}

	return sb.String()
}

// saveConversation saves the conversation history to a markdown file
// and returns the final path written
func saveConversation(filename string, history []ChatMessage, provider Provider, model string) (string, error) {
	// If no path separator, prepend $HOME
	if !strings.Contains(filename, string(filepath.Separator)) {
		home := getHomeDir()
		filename = filepath.Join(home, filename)
	}

	// Ensure .md extension
	if !strings.HasSuffix(strings.ToLower(filename), ".md") {
		filename = filename + ".md"
	}

	content := formatConversationMarkdown(history, provider, model)
	err := os.WriteFile(filename, []byte(content), 0644)
	if err != nil {
		return "", err
	}

	return filename, nil
}

// formatCustomModelsList fetches the live model list for a custom endpoint,
// updates state.CustomModels on success, and falls back to the last fetched
// list with a stale-data warning if the refresh fails.
func formatCustomModelsList(state *SessionState, fetch func() ([]string, error)) string {
	models, err := fetch()
	if err == nil {
		state.CustomModels = models
	} else if len(state.CustomModels) == 0 {
		return fmt.Sprintf("*Could not list models from `%s`:* %v\n\nYou can still switch directly with `/model <name>`.", state.CustomEndpoint, err)
	}
	if len(state.CustomModels) == 0 {
		return fmt.Sprintf("*No models reported by `%s`.* You can switch directly with `/model <name>`.", state.CustomEndpoint)
	}
	var sb strings.Builder
	if err != nil {
		sb.WriteString(fmt.Sprintf("*Could not refresh from `%s` (%v); showing the last list fetched.*\n\n", state.CustomEndpoint, err))
	}
	sb.WriteString(fmt.Sprintf("**Available models at %s:**\n\n", state.CustomEndpoint))
	for i, m := range state.CustomModels {
		marker := "  "
		if m == state.CurrentModel {
			marker = "→ "
		}
		sb.WriteString(fmt.Sprintf("%s%d\\. `%s`\n", marker, i+1, m))
	}
	sb.WriteString("\nUse `/model <number>` or `/model <name>` to switch (e.g., `/model 2`)")
	return sb.String()
}

// InteractiveSession runs an interactive chat session with the selected model
func InteractiveSession(o optionsStruct) {
	// -m models take effect here, not while parsing arguments (see applyModelOverrides),
	// and a pass-through model needs the proxy whatever the caller checked
	applyModelOverrides(o)
	prepareCustomOpenAIModel(o)
	requireProxyForPassthrough(o)
	requireKeyForDefaultedProvider(o)

	var provider Provider
	var currentModel string
	// the pass-through model the session started on, if any, so /provider can return to it
	var passthrough string
	var customEndpoint string
	var sessionID string

	proxyMode := o.useLLMProxy
	if o.customOpenAIEndpoint {
		customEndpoint = getOpenAIBaseURL()
		sessionID = newSessionID()
	}

	// Determine which provider to use: a pass-through model names its own (the
	// prefix; the whole spec is the model name the proxy wants, see proxyModelName),
	// otherwise the first selected provider in AllProviders order
	switch selected := o.selectedProviders(); {
	case len(o.passthroughModels) > 0:
		passthrough = o.passthroughModels[0]
		currentModel = passthrough
		provider = passthroughProvider(passthrough)
	case len(selected) > 0:
		provider = selected[0]
		currentModel = getDefaultModel(provider)
	default:
		Fatalf("No model selected for interactive mode")
	}

	// Help text for commands (reused in welcome and /help)
	helpText := `**Input:**
- ` + "`Enter`" + ` - add a new line (multiline input)
- ` + "`Ctrl+D`" + ` - send message to model
- ` + "`Ctrl+C`" + ` - cancel current input
- ` + "`Up/Down`" + ` - cycle through input history
- ` + "`Left/Right`" + ` - move cursor within input
- ` + "`Home/End`" + ` or ` + "`Ctrl+A/E`" + ` - jump to start/end of line
- ` + "`Ctrl+W`" + ` - delete word backward
- ` + "`Ctrl+U`" + ` - clear line to left of cursor

**Commands:**
- ` + "`/help`" + ` - show this help message
- ` + "`/exit`" + `, ` + "`/quit`" + ` or ` + "`exit`" + ` - end the session
- ` + "`/memory`" + ` - toggle memory mode (sends chat history to model)
- ` + "`/model`" + ` - list available models
- ` + "`/model <number>`" + ` - switch to a different model
- ` + "`/provider`" + ` - list available providers
- ` + "`/provider <number>`" + ` - switch to a different provider
- ` + "`/cite`" + ` - toggle citation display in Perplexity responses
- ` + "`/save`" + ` - save conversation to markdown file`

	// Render welcome header with markdown
	providerLabel := string(provider)
	sessionLine := ""
	if customEndpoint != "" {
		providerLabel = fmt.Sprintf("OpenAI-compatible (%s)", customEndpoint)
		sessionLine = fmt.Sprintf("\n**Session:** `%s`", sessionID)
	} else if proxyMode {
		providerLabel += " (via proxy)"
	}
	welcomeHeader := fmt.Sprintf("# Interactive Chat\n\n**Provider:** %s\n**Model:** `%s`%s\n\n%s", providerLabel, currentModel, sessionLine, helpText)
	RenderWithGlamourPtr(welcomeHeader)

	var history []ChatMessage
	mlReader := NewMultilineReader()
	// Memory (chat history sent to the model) and Perplexity citations are both
	// on by default; /memory and /cite toggle them off
	amnesiaMode := false
	showCitations := true
	// Track if we just rendered something with glamour (which adds its own trailing newline)
	justRendered := true

	state := &SessionState{
		Provider:       provider,
		CurrentModel:   currentModel,
		History:        history,
		AmnesiaMode:    amnesiaMode,
		ProxyMode:      proxyMode,
		ShowCitations:  showCitations,
		Passthrough:    passthrough,
		CustomEndpoint: customEndpoint,
		SessionID:      sessionID,
	}

	for {
		if justRendered {
			fmt.Print("> ")
		} else {
			fmt.Print("\n> ")
		}
		justRendered = false

		input, err := mlReader.ReadMultiline()
		if err != nil {
			RenderWithGlamourPtr("\n*Goodbye!*")
			return
		}

		input = strings.TrimSpace(input)

		result := handleCommand(input, state)

		switch result.Action {
		case ActionEmpty:
			continue

		case ActionExit:
			RenderWithGlamourPtr(result.Message)
			return

		case ActionHelp:
			RenderWithGlamourPtr(helpText)
			justRendered = true
			continue

		case ActionMemory:
			RenderWithGlamourPtr(result.Message)
			justRendered = true
			continue

		case ActionCite:
			RenderWithGlamourPtr(result.Message)
			justRendered = true
			continue

		case ActionListModels:
			if state.CustomEndpoint != "" {
				RenderWithGlamourPtr(formatCustomModelsList(state, FetchOpenAIModelIDs))
				justRendered = true
				continue
			}
			availableModels := getAvailableModels(state.Provider)
			if len(availableModels) == 0 {
				RenderWithGlamourPtr(noModelListMessage(state))
				justRendered = true
				continue
			}
			var sb strings.Builder
			sb.WriteString(fmt.Sprintf("**Available %s models:**\n\n", state.Provider))
			for i, m := range availableModels {
				marker := "  "
				if m == state.CurrentModel {
					marker = "→ "
				}
				sb.WriteString(fmt.Sprintf("%s%d\\. `%s`\n", marker, i+1, m))
			}
			sb.WriteString("\nUse `/model <number>` to switch (e.g., `/model 2`)")
			RenderWithGlamourPtr(sb.String())
			justRendered = true
			continue

		case ActionSwitchModel:
			RenderWithGlamourPtr(result.Message)
			justRendered = true
			continue

		case ActionListProviders:
			var sb strings.Builder
			sb.WriteString("**Available providers:**\n\n")
			for i, p := range providerChoices(state) {
				marker := "  "
				if p == state.Provider {
					marker = "→ "
				}
				label := string(p)
				if i >= len(AllProviders) {
					// the pass-through model the session started on
					label += fmt.Sprintf(" (`%s`, via proxy)", state.Passthrough)
				} else if !state.ProxyMode && !hasAPIKey(p) {
					label += " *(no API key)*"
				}
				sb.WriteString(fmt.Sprintf("%s%d\\. %s\n", marker, i+1, label))
			}
			sb.WriteString("\nUse `/provider <number>` to switch (e.g., `/provider 2`)")
			RenderWithGlamourPtr(sb.String())
			justRendered = true
			continue

		case ActionSwitchProvider:
			RenderWithGlamourPtr(result.Message)
			justRendered = true
			continue

		case ActionError:
			RenderWithGlamourPtr(result.Message)
			justRendered = true
			continue

		case ActionSave:
			fmt.Print("Enter filename (will be saved to $HOME if no path given): ")
			lineReader := bufio.NewReader(os.Stdin)
			filename, err := lineReader.ReadString('\n')
			if err != nil {
				RenderWithGlamourPtr("*Error reading filename.*")
				justRendered = true
				continue
			}
			filename = strings.TrimSpace(filename)

			if filename == "" {
				RenderWithGlamourPtr("*No filename provided, save cancelled.*")
				justRendered = true
				continue
			}

			saveProvider := state.Provider
			if state.CustomEndpoint != "" {
				saveProvider = Provider(fmt.Sprintf("OpenAI-compatible (%s)", state.CustomEndpoint))
			}
			savedPath, err := saveConversation(filename, state.History, saveProvider, state.CurrentModel)
			if err != nil {
				RenderWithGlamourPtr(fmt.Sprintf("*Error saving conversation:* %v", err))
				justRendered = true
				continue
			}

			RenderWithGlamourPtr(fmt.Sprintf("*Conversation saved to:* `%s`", savedPath))
			justRendered = true
			continue

		case ActionNone:
			// Not a command — send to LLM
		}

		// Get response from model (use empty history if amnesia mode is on)
		var historyToSend []ChatMessage
		if !state.AmnesiaMode {
			historyToSend = state.History
		}

		// Start spinner while waiting for response
		spinner := NewSpinner()
		spinner.Start()
		response, err := callChat(state.Provider, historyToSend, input, state.CurrentModel, state.ProxyMode, state.ShowCitations, state.SessionID)
		spinner.Stop()

		if err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			continue
		}

		// Add to history (still track it even in amnesia mode, in case user toggles back)
		state.History = append(state.History, ChatMessage{Role: "user", Content: input})
		state.History = append(state.History, ChatMessage{Role: "assistant", Content: response})

		// Display response with markdown rendering
		RenderWithGlamourPtr(response)
		justRendered = true
	}
}
