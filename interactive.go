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
	"unicode"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"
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
	in      *bufio.Reader // kept between prompts, as it may hold what was typed ahead
	history []string
	histIdx int
	saved   string // saved current input when browsing history
}

// NewMultilineReader creates a new multiline reader
func NewMultilineReader() *MultilineReader {
	return &MultilineReader{
		fd: int(os.Stdin.Fd()),
		in: bufio.NewReader(os.Stdin),
	}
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

// inputLayout is where the input goes on screen: its rows, without their prefixes, and
// the row and column of the cursor
type inputLayout struct {
	rows     []string
	row, col int
}

// inputPrefix is the width of "> " and of the "  " that later rows start with
const inputPrefix = 2

// layoutInput lays the input out for a terminal of this width, wrapping between words.
// It does the wrapping itself, as a terminal doesn't say on which row it put something.
func layoutInput(buf []rune, cursor int, width int) inputLayout {
	// the last column is left free for the cursor
	limit := max(width-inputPrefix-1, 1)
	var l inputLayout
	start := 0
	addRow := func(end int) {
		if cursor >= start && (cursor < end || cursor == end && (end == len(buf) || buf[end] == '\n')) {
			l.row, l.col = len(l.rows), min(inputWidth(buf[start:cursor]), limit)
		}
		// spaces between words may run past the edge: they aren't shown there
		var row strings.Builder
		col := 0
		for _, r := range buf[start:end] {
			text, w := inputRune(r)
			if col+w > limit && r == ' ' {
				break
			}
			row.WriteString(text)
			col += w
		}
		l.rows = append(l.rows, row.String())
		start = end
	}

	col, wordStart := 0, 0
	for i, r := range buf {
		if r == '\n' {
			addRow(i)
			start, col, wordStart = i+1, 0, i+1
			continue
		}
		_, w := inputRune(r)
		if r != ' ' && col+w > limit && i > start {
			if wordStart > start {
				addRow(wordStart)
				col = inputWidth(buf[start:i])
			}
			// the word is longer than a row, or what is left of the row it was moved
			// to is too narrow for this character
			if col+w > limit && i > start {
				addRow(i)
				col = 0
			}
		}
		col += w
		if r == ' ' {
			wordStart = i + 1
		}
	}
	addRow(len(buf))
	return l
}

// inputRune is how a character of the input is shown, and its width
func inputRune(r rune) (string, int) {
	switch {
	case r == '\t':
		return "    ", 4
	case r >= ' ' && r < 0x7f:
		return string(r), 1
	case unicode.IsControl(r):
		return "\ufffd", 1 // sent as it is, it could move the cursor
	}
	return string(r), ansi.StringWidth(string(r))
}

func inputWidth(rs []rune) int {
	width := 0
	for _, r := range rs {
		_, w := inputRune(r)
		width += w
	}
	return width
}

// drawInput returns what to print to replace the input on screen, whose cursor is
// cursorRow rows below its first row, and the cursor's new row. Input with more rows
// than the terminal is shown in part, around the cursor. When done is set all of it is
// printed instead, with the cursor left at its end.
func drawInput(l inputLayout, cursorRow int, height int, done bool) (string, int) {
	first, last := 0, len(l.rows)
	if !done && last > height {
		first = min(l.row, last-height)
		last = first + height
	}

	var out strings.Builder
	if cursorRow > 0 {
		fmt.Fprintf(&out, "\033[%dA", cursorRow)
	}
	out.WriteString("\r\033[J") // column 0, clear to end of screen
	for i := first; i < last; i++ {
		if i > first {
			out.WriteString("\r\n")
		}
		if i == 0 {
			out.WriteString("> ")
		} else {
			out.WriteString("  ")
		}
		out.WriteString(l.rows[i])
	}
	if done {
		return out.String(), last - 1
	}
	if up := last - 1 - l.row; up > 0 {
		fmt.Fprintf(&out, "\033[%dA", up)
	}
	fmt.Fprintf(&out, "\r\033[%dC", inputPrefix+l.col)
	return out.String(), l.row - first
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
	curRow := 0    // row of the input the terminal cursor is on
	dirty := false // the input on screen is out of date

	draw := func(done bool) {
		width, height, ok := stdoutSize()
		if !ok {
			width, height = 80, 24
		}
		var out string
		out, curRow = drawInput(layoutInput(buf, cursor, width), curRow, height, done)
		fmt.Print(out)
		dirty = false
	}

	r.histIdx = len(r.history)
	r.saved = ""

	// readByte reads a single byte; ok is false on read error/EOF so callers
	// can abandon a partially-read sequence instead of spinning on zero bytes
	readByte := func() (byte, bool) {
		b, err := r.in.ReadByte()
		return b, err == nil
	}

	for {
		// text pasted in arrives in large pieces: draw once for each
		if dirty && r.in.Buffered() == 0 {
			draw(false)
		}

		char, err := r.in.ReadByte()
		if err != nil {
			return string(buf), err
		}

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
								dirty = true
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
								dirty = true
							}
						case 'C': // Right
							if cursor < len(buf) {
								cursor++
								dirty = true
							}
						case 'D': // Left
							if cursor > 0 {
								cursor--
								dirty = true
							}
						case 'H': // Home
							start := lineStart(buf, cursor)
							if cursor != start {
								cursor = start
								dirty = true
							}
						case 'F': // End
							end := lineEnd(buf, cursor)
							if cursor != end {
								cursor = end
								dirty = true
							}
						case '~': // Extended keys
							switch string(params) {
							case "3": // Delete
								if cursor < len(buf) {
									buf = append(buf[:cursor], buf[cursor+1:]...)
									dirty = true
								}
							case "1": // Home (alternate)
								start := lineStart(buf, cursor)
								if cursor != start {
									cursor = start
									dirty = true
								}
							case "4": // End (alternate)
								end := lineEnd(buf, cursor)
								if cursor != end {
									cursor = end
									dirty = true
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
						dirty = true
					}
				case 'F': // End
					end := lineEnd(buf, cursor)
					if cursor != end {
						cursor = end
						dirty = true
					}
				}
			}

		case char == 0x04: // Ctrl+D - submit
			draw(true)
			fmt.Print("\r\n")
			result := string(buf)
			if strings.TrimSpace(result) != "" {
				r.history = append(r.history, result)
			}
			return result, nil

		case char == 0x03: // Ctrl+C - cancel
			draw(true)
			fmt.Print("^C\r\n")
			return "", nil

		case char == 0x01: // Ctrl+A - start of line
			start := lineStart(buf, cursor)
			if cursor != start {
				cursor = start
				dirty = true
			}

		case char == 0x05: // Ctrl+E - end of line
			end := lineEnd(buf, cursor)
			if cursor != end {
				cursor = end
				dirty = true
			}

		case char == 0x15: // Ctrl+U - clear to start of line
			start := lineStart(buf, cursor)
			if cursor > start {
				buf = append(buf[:start], buf[cursor:]...)
				cursor = start
				dirty = true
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
					dirty = true
				}
			}

		case char == '\r' || char == '\n': // Enter
			trimmed := strings.TrimSpace(string(buf))
			if isImmediateCommand(trimmed) {
				draw(true)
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
			dirty = true

		case char == 0x7f || char == 0x08: // Backspace
			if cursor > 0 {
				buf = append(buf[:cursor-1], buf[cursor:]...)
				cursor--
				dirty = true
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
			dirty = true
		}
	}
}

// enter shows text at the prompt and adds it to the input history, as if it had been
// typed and submitted: it is how a prompt given on the command line starts the chat
func (r *MultilineReader) enter(text string) {
	r.history = append(r.history, text)
	if width, height, ok := stdoutSize(); ok {
		buf := []rune(text)
		text, _ = drawInput(layoutInput(buf, len(buf), width), 0, height, true)
	}
	fmt.Println(text)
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
	ActionNew                                 // Start a new session (clear conversation history)
	ActionRetry                               // Send the last message again
	ActionListModels                          // List available models
	ActionSwitchModel                         // Switch to a different model
	ActionListProviders                       // List available providers
	ActionSwitchProvider                      // Switch to a different provider
	ActionSave                                // Save conversation
	ActionCite                                // Toggle citation display
	ActionThinking                            // List or set the thinking level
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
	Thinking       string   // reasoning_effort sent with each message (/thinking, or -t at the start), "" for the model's default
	LastInput      string   // the last message sent, which /retry sends again, "" if there is none
	LastAnswered   bool     // whether LastInput was answered, i.e. is the last exchange in History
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

	// Start a new session (wipe conversation history)
	if input == "/new" {
		state.History = nil
		state.LastInput, state.LastAnswered = "", false
		msg := "*New session started* - conversation history cleared"
		if state.CustomEndpoint != "" || state.SessionID != "" {
			state.SessionID = newSessionID()
			msg = fmt.Sprintf("*New session started* - conversation history cleared (`%s`)", state.SessionID)
		}
		return CommandResult{Action: ActionNew, Message: msg}
	}

	// Send the last message again
	if input == "/retry" {
		if state.LastInput == "" {
			return CommandResult{Action: ActionError, Message: "*No message to retry yet.*"}
		}
		return CommandResult{Action: ActionRetry}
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
						Message:    switchedMessage(state, fmt.Sprintf("*Switched to model:* `%s`", state.CurrentModel)),
						ModelIndex: num - 1,
					}
				}
				state.CurrentModel = arg
				return CommandResult{
					Action:     ActionSwitchModel,
					Message:    switchedMessage(state, fmt.Sprintf("*Switched to model:* `%s`", state.CurrentModel)),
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
				Message:    switchedMessage(state, fmt.Sprintf("*Switched to model:* `%s`", state.CurrentModel)),
				ModelIndex: num - 1,
			}
		}
	}

	// Thinking level
	if arg, ok := strings.CutPrefix(input, "/thinking"); ok && (arg == "" || arg[0] == ' ') {
		return handleThinking(strings.TrimSpace(arg), state)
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
				Message:       switchedMessage(state, fmt.Sprintf("*Switched to provider:* **%s**\n*Model:* `%s`", state.Provider, state.CurrentModel)),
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
	ProviderMoonshot   Provider = "Moonshot"
)

// AllProviders lists all available providers
var AllProviders = []Provider{
	ProviderClaude,
	ProviderChatGPT,
	ProviderGemini,
	ProviderCerebras,
	ProviderPerplexity,
	ProviderDeepseek,
	ProviderMoonshot,
}

// OnRequestProviders are called only when asked for, by flag or with -m; a run
// with no model flag calls all the others. This list is the one place that is
// decided: handleOpts, the help text and the missing-key messages all read it.
var OnRequestProviders = []Provider{
	ProviderGemini,
	ProviderPerplexity,
}

// ProviderPreference defines the order of preference for auto-selecting a provider
// The first provider with a valid API key will be used
var ProviderPreference = []Provider{
	ProviderClaude,
	ProviderChatGPT,
	ProviderDeepseek,
	ProviderMoonshot,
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
	case ProviderMoonshot:
		return getMoonshotAPIKey() != ""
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
	case ProviderMoonshot:
		return AvailableModels.Moonshot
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
	case ProviderMoonshot:
		return DefaultModels.Moonshot
	default:
		return ""
	}
}

// callChat calls the appropriate chat function for the provider
// When proxyMode is true, all calls route through the LLM Proxy.
// The reply is streamed: onText gets the text so far each time there is more.
func callChat(provider Provider, history []ChatMessage, userInput string, model string, proxyMode bool, showCitations bool, sessionID string, onText func(string)) (chatReply, error) {
	if proxyMode {
		return llmproxyChat(history, userInput, proxyModelName(provider, model), showCitations, onText)
	}
	switch provider {
	case ProviderClaude:
		return claudeChat(history, userInput, model, onText)
	case ProviderChatGPT:
		return chatGPTChat(history, userInput, model, sessionID, onText)
	case ProviderGemini:
		return geminiChat(history, userInput, model, onText)
	case ProviderCerebras:
		return cerebrasChat(history, userInput, model, onText)
	case ProviderPerplexity:
		return perplexityChat(history, userInput, model, showCitations, onText)
	case ProviderDeepseek:
		return deepseekChat(history, userInput, model, onText)
	case ProviderMoonshot:
		return moonshotChat(history, userInput, model, onText)
	default:
		return chatReply{}, fmt.Errorf("unknown provider: %s", provider)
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

// startInteractive does what an interactive session does before its welcome
// header, for InteractiveSession and for a dry run alike: it applies the -m
// models, exits if the chat cannot go ahead, and picks the provider and model
// the chat starts on. passthrough is the pass-through model the session
// starts on, if any, so /provider can return to it.
func startInteractive(o optionsStruct) (provider Provider, model string, passthrough string) {
	// -m models take effect here, not while parsing arguments (see applyModelOverrides),
	// and a pass-through model needs the proxy whatever the caller checked
	applyModelOverrides(o)
	prepareCustomOpenAIModel(o)
	requireProxyForPassthrough(o)
	requireKeyForDefaultedProvider(o)

	// Determine which provider to use: a pass-through model names its own (the
	// prefix; the whole spec is the model name the proxy wants, see proxyModelName),
	// otherwise the first selected provider in AllProviders order
	switch selected := o.selectedProviders(); {
	case len(o.passthroughModels) > 0:
		passthrough = o.passthroughModels[0]
		return passthroughProvider(passthrough), passthrough, passthrough
	case len(selected) > 0:
		return selected[0], getDefaultModel(selected[0]), ""
	default:
		Fatalf("No model selected for interactive mode")
	}
	return "", "", ""
}

// askModel sends one message to the session's model at its thinking level, with the
// chat so far unless memory is off. onText gets the reply so far as it streams in.
func askModel(state *SessionState, input string, onText func(string)) (chatReply, error) {
	var history []ChatMessage
	if !state.AmnesiaMode {
		history = state.History
	}
	// the clients read these from globals; -t sets the level for one-shot runs
	reasoningEffort = state.Thinking
	chatResends = !state.AmnesiaMode
	return callChat(state.Provider, history, input, state.CurrentModel, state.ProxyMode, state.ShowCitations, state.SessionID, onText)
}

// sendMessage sends input to the model and, once it is answered, adds the exchange to
// the history (with memory off too, in case it is turned back on). If it fails, the
// history stays as it was. A retry sends state.LastInput instead of input; if that was
// answered already, the model isn't shown the old exchange, and the new one replaces it.
func sendMessage(state *SessionState, input string, retry bool, onText func(string)) (chatReply, error) {
	history := state.History
	if !retry {
		state.LastInput, state.LastAnswered = input, false
	} else if state.LastAnswered {
		state.History = history[:len(history)-2]
	}
	reply, err := askModel(state, state.LastInput, onText)
	if err != nil {
		state.History = history
		return reply, err
	}
	state.History = append(state.History,
		ChatMessage{Role: "user", Content: state.LastInput},
		ChatMessage{Role: "assistant", Content: reply.Text})
	state.LastAnswered = true
	return reply, nil
}

// InteractiveSession runs an interactive chat session with the selected model. A prompt
// given on the command line is its first input, handled just as if it had been typed.
func InteractiveSession(o optionsStruct) {
	provider, currentModel, passthrough := startInteractive(o)

	var customEndpoint string
	var sessionID string

	proxyMode := o.useLLMProxy
	if o.customOpenAIEndpoint {
		customEndpoint = getOpenAIBaseURL()
		sessionID = newSessionID()
	}

	wrapText = true

	// Help text for commands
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
- ` + "`/new`" + ` - start a new session (clear conversation history)
- ` + "`/retry`" + ` - send the last message again (a new reply replaces the old one)
- ` + "`/memory`" + ` - toggle memory mode (sends chat history to model)
- ` + "`/model`" + ` - list available models
- ` + "`/model <number>`" + ` - switch to a different model
- ` + "`/provider`" + ` - list available providers
- ` + "`/provider <number>`" + ` - switch to a different provider
- ` + "`/thinking`" + ` - list the thinking levels the model takes
- ` + "`/thinking <level>`" + ` - set the thinking level, by number or name (` + "`default`" + ` leaves it to the model)
- ` + "`/cite`" + ` - toggle citation display in Perplexity responses
- ` + "`/save`" + ` - save conversation to markdown file`

	// Memory (chat history sent to the model) and Perplexity citations are both
	// on by default; /memory and /cite toggle them off
	state := &SessionState{
		Provider:       provider,
		CurrentModel:   currentModel,
		AmnesiaMode:    false,
		ProxyMode:      proxyMode,
		ShowCitations:  true,
		Passthrough:    passthrough,
		CustomEndpoint: customEndpoint,
		SessionID:      sessionID,
		Thinking:       o.reasoningEffort,
	}

	// a -t level the model does not take would fail every message
	thinkingLine := dropInvalidThinking(state)

	fmt.Print(chatHeader(state, textWidth(), uiPalette()))
	if thinkingLine != "" {
		RenderWithGlamourPtr(thinkingLine)
	} else {
		fmt.Println()
	}

	mlReader := NewMultilineReader()
	// Track if we just rendered something with glamour (which adds its own trailing newline)
	justRendered := true
	firstInput := strings.TrimSpace(o.promptText)

	for {
		if justRendered {
			fmt.Print("> ")
		} else {
			fmt.Print("\n> ")
		}
		justRendered = false

		var input string
		if firstInput != "" {
			input, firstInput = firstInput, ""
			mlReader.enter(input)
		} else {
			var err error
			input, err = mlReader.ReadMultiline()
			if err != nil {
				RenderWithGlamourPtr("\n*Goodbye!*")
				return
			}
			input = strings.TrimSpace(input)
		}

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

		case ActionNew:
			RenderWithGlamourPtr(result.Message)
			justRendered = true
			continue

		case ActionThinking:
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
			filename, err := mlReader.in.ReadString('\n')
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

		case ActionRetry:
			// Say which message is sent again: it may have scrolled away
			if !rawMode {
				line := " Retrying: " + strings.Join(strings.Fields(state.LastInput), " ")
				fmt.Println(paintText(uiPalette().muted, ansi.Truncate(line, textWidth(), "...")))
			}

		case ActionNone:
			// Not a command — send to LLM
		}

		// Show a spinner until the reply starts to arrive, then the reply as it does
		spinner := NewSpinner()
		spinner.Start()
		reply := newLiveReply(spinner.Stop)
		asked := time.Now()
		response, err := sendMessage(state, input, result.Action == ActionRetry, reply.Update)

		if err != nil {
			// what arrived stays on screen, but the exchange isn't kept in the history
			reply.Abandon()
			fmt.Fprintf(os.Stderr, "Error: %v\nUse /retry to send the message again.\n", err)
			continue
		}

		reply.Finish(response.Text)
		if !rawMode {
			fmt.Print(paintText(uiPalette().muted, replyStatus(time.Since(asked).Seconds(), response)) + "\n\n")
		}
		justRendered = true
	}
}
