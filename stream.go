package main

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/openai/openai-go/v2"
)

// Interactive chat streams every reply. The chat functions call an onText with the
// whole reply so far each time more of it arrives, and liveReply puts that on screen.

// chatReply is a finished reply and the tokens the exchange used, 0 if not reported:
// In is the message with the history sent along, Cached the part of In that the
// provider read from its prompt cache, Out the reply and any thinking
type chatReply struct {
	Text            string
	In, Cached, Out int64
}

// newChatReply takes the thinking out of the total, as not every API counts it as
// output
func newChatReply(text string, in int64, cached int64, total int64) chatReply {
	return chatReply{Text: text, In: in, Cached: cached, Out: max(total-in, 0)}
}

// openAIChat sends one chat message with its history to an OpenAI-protocol API,
// streaming the reply through onText. It returns the whole reply and, from
// Perplexity-backed models, its citations. A model that refuses to stream is asked
// again without streaming, so its reply comes in one piece.
func openAIChat(client openai.Client, history []ChatMessage, userInput string, model string, sessionID string, onText func(string, []string)) (chatReply, []string, error) {
	var messages []openai.ChatCompletionMessageParamUnion
	for _, msg := range history {
		if msg.Role == "user" {
			messages = append(messages, openai.UserMessage(msg.Content))
		} else {
			messages = append(messages, openai.AssistantMessage(msg.Content))
		}
	}
	messages = append(messages, openai.UserMessage(userInput))

	completion, citations, err := streamChatCompletion(client, messages, model, sessionID, onText)
	if refusesStreaming(err) {
		completion, err = completeChat(client, messages, model, sessionID)
		if err == nil {
			citations = extractCitations(completion.JSON.ExtraFields)
		}
	}
	if err != nil {
		return chatReply{}, nil, err
	}
	if len(completion.Choices) == 0 {
		return chatReply{}, nil, fmt.Errorf("no response from model")
	}
	usage := completion.Usage
	return newChatReply(completion.Choices[0].Message.Content, usage.PromptTokens, usage.PromptTokensDetails.CachedTokens, usage.TotalTokens), citations, nil
}

// refusesStreaming reports whether err is an API rejecting the request because it
// was to be streamed (e.g. OpenAI's "Your organization must be verified to stream
// this model")
func refusesStreaming(err error) bool {
	var apiErr *openai.Error
	if !errors.As(err, &apiErr) {
		return false
	}
	switch apiErr.StatusCode {
	case http.StatusBadRequest, http.StatusForbidden, http.StatusUnprocessableEntity:
		return strings.Contains(strings.ToLower(apiErr.Param+" "+apiErr.Message), "stream")
	}
	return false
}

// partialCitationRe matches a citation marker cut off at the end of the text so far
var partialCitationRe = regexp.MustCompile(`\[\d*$`)

// undecidedCitationRe matches the first citation marker, whole or cut off
var undecidedCitationRe = regexp.MustCompile(`\[(?:\d+\]|\d*$)`)

// onCitedText adapts onText for replies that may carry citations: their markers look
// the same from the start as in the finished reply (appendCitations), since changing
// them only then would miss text that has already scrolled away. The definitions they
// link to go first, where they show nothing and can't land in an unfinished code
// block; raw mode prints the text itself, so it gets them only at the end.
//
// Raw mode can't change what it has printed, and until the citations arrive there is
// no telling whether a marker will be rewritten. So it stops before the first one
// until then, which may be the end of the reply.
func onCitedText(onText func(string), showCitations bool) func(string, []string) {
	return func(text string, citations []string) {
		switch {
		case !showCitations:
		case len(citations) > 0:
			text = footnoteMarkers(partialCitationRe.ReplaceAllString(text, ""))
			if !rawMode {
				text = footnoteDefinitions(citations) + "\n" + text
			}
		case rawMode:
			if at := undecidedCitationRe.FindStringIndex(text); at != nil {
				text = text[:at[0]]
			}
		}
		onText(text)
	}
}

// citedChat runs a chat whose reply may carry citations, and formats them in the reply.
// If it fails, text that raw mode was still holding back (onCitedText) is shown as it
// came, as no more is coming to decide it.
func citedChat(onText func(string), showCitations bool, chat func(onText func(string, []string)) (chatReply, []string, error)) (chatReply, error) {
	var undecided string
	show := onCitedText(onText, showCitations)
	reply, citations, err := chat(func(text string, citations []string) {
		undecided = ""
		if rawMode && len(citations) == 0 {
			undecided = text
		}
		show(text, citations)
	})
	if err != nil {
		if undecided != "" {
			onText(undecided)
		}
		return chatReply{}, err
	}
	if showCitations {
		reply.Text = appendCitations(reply.Text, citations)
	}
	return reply, nil
}

// liveReply shows a reply as it arrives. On a terminal that is the rendered
// markdown, repainted from the first line that changed; the finished reply looks the
// same as if it had been rendered in one go. Raw mode prints the text itself as it
// comes. Anywhere else there is no going back over printed text, so the reply is
// rendered once, by Finish.
type liveReply struct {
	out     io.Writer
	size    func() (width, height int, ok bool) // the terminal's size, not ok when it isn't one
	render  func(text string, width int) string // width 0 when stdout isn't a terminal
	onStart func()                              // called before the first output (it stops the spinner)

	started  bool
	printed  string    // raw mode: what has been printed
	lines    []string  // rendered lines on screen
	painted  time.Time // when they were last painted
	interval time.Duration
}

func newLiveReply(onStart func()) *liveReply {
	return &liveReply{out: os.Stdout, size: stdoutSize, render: renderReply, onStart: onStart}
}

// renderReply renders markdown, or returns it as it is if that fails
func renderReply(text string, width int) string {
	render, err := markdownRenderer()
	if err != nil {
		return text + "\n"
	}
	out, err := render(text, min(width, maxTextWidth))
	if err != nil {
		return text + "\n"
	}
	return out
}

func (l *liveReply) start() {
	if !l.started {
		l.started = true
		l.onStart()
	}
}

// minPaintInterval keeps repaints to about 20 a second
const minPaintInterval = 50 * time.Millisecond

// Update shows the reply so far
func (l *liveReply) Update(text string) {
	if strings.TrimSpace(text) == "" {
		return
	}
	if rawMode {
		l.start()
		l.printMore(text)
		return
	}
	width, height, ok := l.size()
	if !ok || time.Since(l.painted) < l.interval {
		return
	}
	began := time.Now()
	rendered := l.render(trimUnfinished(text), width)
	l.start()
	l.paint(rendered, width, height)
	l.painted = time.Now()
	// a long reply takes longer to render: spend at most about a fifth of the time on it
	l.interval = max(minPaintInterval, 4*l.painted.Sub(began))
}

// Finish shows the finished reply
func (l *liveReply) Finish(text string) {
	l.start()
	if rawMode {
		l.printMore(text)
		if !strings.HasSuffix(l.printed, "\n") {
			fmt.Fprintln(l.out)
		}
		return
	}
	if width, height, ok := l.size(); ok {
		l.paint(l.render(text, width), width, height)
		return
	}
	fmt.Fprint(l.out, l.render(text, 0))
}

// Abandon leaves what has arrived on screen, with the cursor on a line of its own
func (l *liveReply) Abandon() {
	l.start()
	if l.printed != "" && !strings.HasSuffix(l.printed, "\n") || len(l.lines) > 0 && l.lines[len(l.lines)-1] != "" {
		fmt.Fprintln(l.out)
	}
}

// printMore prints what text adds to what has been printed
func (l *liveReply) printMore(text string) {
	if more, ok := strings.CutPrefix(text, l.printed); ok {
		fmt.Fprint(l.out, more)
	} else {
		fmt.Fprint(l.out, "\n"+text)
	}
	l.printed = text
}

// unfinishedLineRe matches a last line that is only markdown punctuation so far. It
// would be shown as something it probably isn't: the "-" that starts a list item
// turns the line above it into a heading.
var unfinishedLineRe = regexp.MustCompile("(?:^|\n)[ \t]*(?:[-=*+#>`~|_: ]+|\\d+[.)]?)[ \t]*$")

// unfinishedLinkRe matches a link still being written, which would show its markup
var unfinishedLinkRe = regexp.MustCompile(`!?\[[^\]\n]*(?:\]\([^)\n]*)?$`)

// trimUnfinished holds back the end of the text so far until it is clear what it is
func trimUnfinished(text string) string {
	return unfinishedLineRe.ReplaceAllString(unfinishedLinkRe.ReplaceAllString(text, ""), "")
}

// paint replaces the lines on screen with rendered, starting at the first that
// differs. The cursor is always left at the end of the last line.
func (l *liveReply) paint(rendered string, width, height int) {
	lines := strings.Split(rendered, "\n")
	first := 0
	for first < len(lines) && first < len(l.lines) && lines[first] == l.lines[first] {
		first++
	}
	if first == len(lines) && first == len(l.lines) {
		return
	}

	var b strings.Builder
	b.WriteString("\x1b[?2026h") // have the terminal show the repaint in one go, if it can
	if len(l.lines) > 0 {
		// Go back up to the first changed line. With only new lines to add, that
		// is the last one on screen, printed again to get past its line break.
		first = min(first, len(l.lines)-1, len(lines)-1)
		up := -1
		for _, line := range l.lines[first:] {
			up += terminalRows(line, width)
		}
		// Rows that have scrolled off the top can't be reached. Start at the top of
		// the screen instead, that many rows into the line that is there.
		hidden := 0
		for up > height-1 {
			rows := terminalRows(l.lines[first], width)
			if up-rows < height-1 || first == len(lines)-1 {
				hidden = up - (height - 1)
				up = height - 1
				break
			}
			up -= rows
			first++
		}
		b.WriteString("\r")
		if up > 0 {
			fmt.Fprintf(&b, "\x1b[%dA", up)
		}
		b.WriteString("\x1b[J")
		b.WriteString(dropRows(lines[first], hidden, width))
		first++
		if first < len(lines) {
			b.WriteString("\n")
		}
	}
	b.WriteString(strings.Join(lines[min(first, len(lines)):], "\n"))
	b.WriteString("\x1b[?2026l")
	fmt.Fprint(l.out, b.String())
	l.lines = lines
}

// terminalRows is how many rows a terminal of this width wraps a line onto
func terminalRows(line string, width int) int {
	cells, _ := splitCells(line, "")
	row := 0
	walkRows(cells, width, func(_ int, r int) { row = r })
	return row + 1
}

// dropRows is what is left of a line without its first rows
func dropRows(line string, rows int, width int) string {
	if rows == 0 {
		return line
	}
	cells, _ := splitCells(line, "")
	from := len(cells)
	walkRows(cells, width, func(i int, row int) {
		if row >= rows {
			from = min(from, i)
		}
	})
	return joinCells(cells[from:])
}

// walkRows calls visit with the index of each cell and the row it is on
func walkRows(cells []cell, width int, visit func(i int, row int)) {
	row, col := 0, 0
	for i, c := range cells {
		if c.text == "\t" {
			col = min(c.advance(col), width-1) // a tab stops at the edge
		} else {
			if col+c.width > width {
				row++
				col = 0
			}
			col += c.width
		}
		visit(i, row)
	}
}
