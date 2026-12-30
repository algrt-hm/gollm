package main

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"os"
	"regexp"
	"strings"
	"sync"

	"charm.land/glamour/v2"
	glamouransi "charm.land/glamour/v2/ansi"
	"charm.land/glamour/v2/styles"
	"github.com/charmbracelet/x/ansi"
	"github.com/muesli/termenv"
	"golang.org/x/term"
)

// The look is that of golms: thin frames, cyan titles, yellow accents and grey for
// what matters less, all from the terminal's own 16 colours. Body text keeps the
// terminal's default colour, so it reads on light and dark backgrounds alike.

// textWidth is the width to lay text out in: the terminal's, or 80 when stdout isn't one
func textWidth() int {
	if width, _, ok := stdoutSize(); ok {
		return width
	}
	return 80
}

// darkBackground is asked of the terminal once, as the query has a timeout
var darkBackground = sync.OnceValue(func() bool { return isDarkBackground(termenv.BackgroundColor()) })

// palette holds the SGR codes the theme uses. Without colours (NO_COLOR) only bold is
// left; on a pipe or in raw mode, nothing.
type palette struct{ accent, muted string }

func uiPalette() palette {
	_, _, isTerminal := stdoutSize()
	switch {
	case rawMode || !isTerminal:
		return palette{}
	case os.Getenv("NO_COLOR") != "":
		return palette{accent: "1"}
	case darkBackground():
		return palette{accent: "1;96", muted: "90"}
	default: // the bright colours are too pale here
		return palette{accent: "1;36", muted: "90"}
	}
}

func paintText(sgr string, s string) string {
	if sgr == "" || s == "" {
		return s
	}
	return "\x1b[" + sgr + "m" + s + "\x1b[0m"
}

// chatHeader is the frame a chat opens with, and the line of key hints under it
func chatHeader(state *SessionState, width int, p palette) string {
	// the title is what -m takes: provider/model, or the model alone for a custom endpoint
	title, route := proxyModelName(state.Provider, strings.TrimPrefix(state.CurrentModel, "models/")), "direct"
	if state.CustomEndpoint != "" {
		title, route = state.CurrentModel, state.CustomEndpoint
	} else if state.ProxyMode {
		route = "via proxy"
	}
	onOff := map[bool]string{true: "on", false: "off"}
	settings := []string{"Thinking: " + thinkingShown(state), "Memory: " + onOff[!state.AmnesiaMode]}
	if givesCitations(state) {
		settings = append(settings, "Citations: "+onOff[state.ShowCitations])
	}
	rows := []string{strings.Join(settings, " | ")}
	if state.SessionID != "" {
		rows = append(rows, "Session: "+state.SessionID)
	}

	inner := max(width-2, 10)
	right := " " + route + " "
	if ansi.StringWidth(right) > inner/2 {
		right = ""
	}
	left := ansi.Truncate(" "+title+" ", inner-ansi.StringWidth(right)-1, "...")
	fill := strings.Repeat("─", max(inner-ansi.StringWidth(left)-ansi.StringWidth(right), 0))

	var b strings.Builder
	b.WriteString(paintText(p.muted, "┌") + paintText(p.accent, left) + paintText(p.muted, fill+right+"┐") + "\n")
	for _, row := range rows {
		row = ansi.Truncate(" "+row, inner, "...")
		b.WriteString(paintText(p.muted, "│") + row + strings.Repeat(" ", inner-ansi.StringWidth(row)) + paintText(p.muted, "│") + "\n")
	}
	b.WriteString(paintText(p.muted, "└"+strings.Repeat("─", inner)+"┘") + "\n")
	hints := ansi.Truncate(" Ctrl+D:Send  /new  /model  /thinking  /save  /help  /exit", width, "...")
	return b.String() + paintText(p.muted, hints) + "\n"
}

// givesCitations reports whether the model is one of Perplexity's, whichever provider
// serves it (e.g. openrouter/perplexity/sonar): no others cite in a way gollm shows
func givesCitations(state *SessionState) bool {
	if state.CustomEndpoint != "" {
		return false
	}
	return state.Provider == ProviderPerplexity || strings.Contains(state.CurrentModel, "perplexity/")
}

// replyStatus is the line under a reply: how long it took, the tokens written and read,
// and the speed. The speed counts the whole wait, as thinking, which is among the
// tokens written, happens before the first text arrives.
func replyStatus(seconds float64, reply chatReply) string {
	status := fmt.Sprintf(" %.1fs", seconds)
	if reply.Out > 0 && seconds > 0 {
		cached := ""
		if reply.Cached > 0 {
			cached = fmt.Sprintf(" (%d cached)", reply.Cached)
		}
		plural, decimals := "s", 0
		if reply.Out == 1 {
			plural = ""
		}
		speed := float64(reply.Out) / seconds
		if speed < 10 {
			decimals = 1
		}
		status += fmt.Sprintf(" | %d token%s out, %d in%s | %.*f tokens/s", reply.Out, plural, reply.In, cached, decimals, speed)
	}
	return status
}

// codeStart and codeEnd mark where a code block begins and ends in glamour's output,
// for finishRender. They are random strings of noncharacters, which Unicode keeps for a
// program's own use, so nothing in a reply can be taken for one, not even an HTML
// entity that glamour turns into a noncharacter.
var codeStart, codeEnd = newMark(0), newMark(1)

// markLength is the number of characters in a mark
const markLength = 12

// newMark makes a mark. Marks made with a different first (0 to 31) are never the same.
func newMark(first int) string {
	mark := []rune{rune(0xfdd0 + first)}
	for len(mark) < markLength {
		mark = append(mark, rune(0xfdd0+rand.IntN(32)))
	}
	return string(mark)
}

// autoStyle is glow's name for choosing a style by the terminal's background
const autoStyle = "auto"

// markdownStyle is the glamour style to render with and whether it is gollm's own.
//
// GLAMOUR_STYLE (as used by glow) overrides it: "dark", "light", "notty", "dracula",
// ... or a path to a style JSON file; "auto", glow's default, is the same as leaving
// it unset. A style file is used as written; glamour's styles have their document
// margin removed so output sits flush against the left edge.
func markdownStyle() (style glamouransi.StyleConfig, own bool, err error) {
	name := os.Getenv("GLAMOUR_STYLE")
	if name == "" || name == autoStyle {
		if _, _, ok := stdoutSize(); ok {
			return ownStyle(os.Getenv("NO_COLOR") == "", darkBackground()), true, nil
		}
		name = styles.NoTTYStyle
	}
	if builtin, ok := styles.DefaultStyles[name]; ok {
		style = *builtin // a copy: don't change glamour's own
		style.Document.Margin = new(uint)
		return style, false, nil
	}
	data, err := os.ReadFile(name)
	if err == nil {
		err = json.Unmarshal(data, &style)
	}
	return style, false, err
}

// ownStyle is gollm's markdown style. Without colour it makes do with bold, italics
// and underlining.
func ownStyle(colour bool, dark bool) glamouransi.StyleConfig {
	pick := func(onDark, onLight string) *string {
		switch {
		case !colour:
			return nil
		case dark:
			return &onDark
		}
		return &onLight
	}
	yes, one, two := true, uint(1), uint(2)
	bar, rule := "│ ", "\n"+strings.Repeat("─", 40)+"\n"
	cyan, yellow, grey := pick("14", "6"), pick("11", "3"), pick("8", "8")

	style := glamouransi.StyleConfig{}
	style.Document.BlockPrefix, style.Document.BlockSuffix = "\n", "\n"
	style.Heading.BlockSuffix, style.Heading.Bold = "\n", &yes
	style.H1.Color, style.H1.Underline = cyan, &yes
	style.H2.Color = cyan
	style.BlockQuote.Indent, style.BlockQuote.IndentToken = &one, &bar
	style.BlockQuote.Color = grey
	style.List.LevelIndent = two
	style.Item.BlockPrefix, style.Item.Color = "• ", cyan
	style.Enumeration.BlockPrefix, style.Enumeration.Color = ". ", cyan
	style.Task.Ticked, style.Task.Unticked = "[x] ", "[ ] "
	style.Emph.Italic, style.Strong.Bold, style.Strikethrough.CrossedOut = &yes, &yes, &yes
	style.HorizontalRule.Color, style.HorizontalRule.Format = grey, rule
	style.LinkText.Color, style.LinkText.Bold = cyan, &yes
	style.Link.Color, style.Link.Underline = grey, &yes
	style.ImageText.Format, style.Image.Color, style.Image.Underline = "Image: {{.text}} →", grey, &yes
	style.Code.Color = yellow
	if !colour {
		style.Code.Prefix, style.Code.Suffix = "`", "`"
	}
	style.DefinitionDescription.BlockPrefix = "\n  "

	if colour {
		// chroma wants RGB: these are the values its 16-colour formatter maps
		// exactly onto the terminal's palette
		rgb := func(onDark, onLight string) glamouransi.StylePrimitive {
			return glamouransi.StylePrimitive{Color: pick(onDark, onLight)}
		}
		cyan, yellow, green, magenta, red, grey := rgb("#00ffff", "#007f7f"), rgb("#ffff00", "#7f7fe0"), rgb("#00ff00", "#007f00"), rgb("#ff00ff", "#7f007f"), rgb("#ff0000", "#7f0000"), rgb("#555555", "#555555")
		style.CodeBlock.Chroma = &glamouransi.Chroma{
			Comment: grey, CommentPreproc: grey,
			Keyword: cyan, KeywordReserved: cyan, KeywordNamespace: cyan, KeywordType: cyan,
			NameBuiltin: cyan, NameTag: cyan, NameAttribute: yellow, NameDecorator: yellow, NameFunction: yellow,
			LiteralNumber: magenta, LiteralString: green, LiteralStringEscape: magenta,
			GenericDeleted: red, GenericInserted: green, GenericSubheading: grey,
		}
	}
	return style
}

// markdownRenderer is made once: the terminal query has a timeout, and a chat renders
// many times
var markdownRenderer = sync.OnceValues(func() (func(text string, width int) (string, error), error) {
	style, own, err := markdownStyle()
	if err != nil {
		return nil, err
	}
	return newMarkdownRenderer(style, own)
})

// newMarkdownRenderer returns a function that renders markdown in a style, wrapped at
// width (0 leaves long lines to the terminal)
func newMarkdownRenderer(style glamouransi.StyleConfig, own bool) (func(string, int) (string, error), error) {
	style.CodeBlock.BlockPrefix = codeStart + "\n" + style.CodeBlock.BlockPrefix
	style.CodeBlock.BlockSuffix += codeEnd + "\n"
	options := []glamour.TermRendererOption{
		glamour.WithStyles(style),
		glamour.WithWordWrap(0),
		// listed under the table, URLs are cut to fit the width, and there is none
		glamour.WithInlineTableLinks(true),
	}
	if own {
		options = append(options, glamour.WithChromaFormatter("terminal16"))
	}
	renderer, err := glamour.NewTermRenderer(options...)
	if err != nil {
		return nil, err
	}
	return func(text string, width int) (string, error) {
		out, err := renderer.Render(text)
		if err != nil {
			return "", err
		}
		rule := ""
		if own {
			rule = strings.Repeat("─", 40)
			if width > 0 {
				rule = strings.Repeat("─", width)
			}
		}
		return finishRender(out, width, rule), nil
	}, nil
}

// cell is a character as the terminal shows it (or a tab), with the SGR sequences in
// force
type cell struct {
	text, style string
	width       int
}

// finishRender does what glamour can't: it wraps lines between words, keeping code,
// tables and URLs whole; puts rule, if any, above and below code blocks; and leaves no
// more than one blank line between blocks. Every line it returns sets its own colours,
// so liveReply can print from any of them.
func finishRender(out string, width int, rule string) string {
	var lines []string
	var style string
	inCode := false
	var before []cell   // what comes before each line of the code block: quote bars, indentation
	emptyQuote := false // the last line is an empty one of a quote
	add := func(cells []cell) {
		blank := strings.TrimSpace(cellText(cells)) == ""
		if blank && !inCode && len(lines) > 0 && lines[len(lines)-1] == "" {
			return
		}
		if blank {
			cells = nil
		}
		// padding only gets in the way: past the edge it would take up a row
		for len(cells) > 0 && cells[len(cells)-1] == (cell{" ", "", 1}) {
			cells = cells[:len(cells)-1]
		}
		lines = append(lines, joinCells(cells))
	}
	addRule := func(before []cell) {
		if rule != "" {
			r := []rune(rule)
			lines = append(lines, joinCells(before)+ruleStyle(string(r[:max(len(r)-cellWidth(before), 1)])))
		}
	}

	for line := range strings.SplitSeq(strings.TrimRight(out, "\n"), "\n") {
		var cells []cell
		cells, style = splitCells(line, style)
		text := cellText(cells)
		bars := len([]rune(quoteRe.FindString(text)))
		if inCode { // the code may have bars of its own
			bars = min(bars, len([]rune(quoteRe.FindString(cellText(before)))))
		}
		if muted := uiPalette().muted; rule != "" && muted != "" {
			for i := range bars {
				cells[i].style = "\x1b[" + muted + "m"
			}
		}
		if emptyQuote && bars == 0 {
			lines[len(lines)-1] = "" // the quote is over: glamour ends one with code in this way
		}
		emptyQuote = !inCode && bars > 0 && strings.TrimSpace(cellText(cells[bars:])) == ""
		switch {
		case strings.HasSuffix(text, codeStart):
			before = cells[:len(cells)-markLength]
			addRule(before)
			inCode = true
		case strings.HasSuffix(text, codeEnd):
			// a block still being written may have no line break after its last line
			cells = cells[:len(cells)-markLength]
			if strings.TrimSpace(cellText(cells[min(bars, len(cells)):])) != "" {
				add(cells)
			}
			inCode = false
			addRule(before)
		case width > 0 && !inCode && !tableLineRe.MatchString(text):
			for _, wrapped := range wrapCells(cells, text, width) {
				add(wrapped)
			}
		case width > 0 && !inCode && tableRuleRe.MatchString(text):
			add(cells[:min(len(cells), width)])
		default:
			add(cells)
		}
	}
	if emptyQuote {
		lines = lines[:len(lines)-1]
	}
	return strings.Join(lines, "\n") + "\n\n"
}

// ruleStyle greys the rules around code blocks
func ruleStyle(s string) string { return paintText(uiPalette().muted, s) }

// quoteRe matches the bars of a quote, and tableRuleRe the line under a table's header
var (
	quoteRe     = regexp.MustCompile(`^(?:│ )+`)
	tableRuleRe = regexp.MustCompile(`^(?:│ )*[─┼]+$`)
)

// tableLineRe matches a line of a table, which may be in a quote
var tableLineRe = regexp.MustCompile(`^(?:│ )*(?:[^│]+│|[─┼]+$)`)

// hangRe matches what the continuation of a wrapped line lines up after: quote bars,
// indentation and a list marker
var hangRe = regexp.MustCompile(`^((?:│ )*) *(?:• |\d+\. |\[.\] )?`)

func splitCells(line string, style string) ([]cell, string) {
	var cells []cell
	var state byte
	for len(line) > 0 {
		seq, width, n, next := ansi.DecodeSequence(line, state, nil)
		line, state = line[n:], next
		switch {
		case seq == "\x1b[0m" || seq == "\x1b[m":
			style = ""
		case strings.HasPrefix(seq, "\x1b[") && strings.HasSuffix(seq, "m"):
			style += seq
		case strings.HasPrefix(seq, "\x1b]8;"):
			// glamour makes links clickable (OSC 8) even when writing to a pipe. The URL is
			// shown as well, so nothing is lost without, and a link that wraps would
			// otherwise be left open at the end of a line.
		default:
			cells = append(cells, cell{seq, style, width})
		}
	}
	return cells, style
}

func cellText(cells []cell) string {
	var b strings.Builder
	for _, c := range cells {
		b.WriteString(c.text)
	}
	return b.String()
}

func cellWidth(cells []cell) int {
	col := 0
	for _, c := range cells {
		col = c.advance(col)
	}
	return col
}

// advance is the column after the cell when it starts in col
func (c cell) advance(col int) int {
	if c.text == "\t" {
		return (col/8 + 1) * 8
	}
	return col + c.width
}

func joinCells(cells []cell) string {
	var b strings.Builder
	style := ""
	for _, c := range cells {
		if c.style != style {
			if style != "" {
				b.WriteString("\x1b[0m")
			}
			b.WriteString(c.style)
			style = c.style
		}
		b.WriteString(c.text)
	}
	if style != "" {
		b.WriteString("\x1b[0m")
	}
	return b.String()
}

// wrapCells breaks a line at spaces so that it fits in width. A word too long for a
// line of its own, such as a URL, is left whole: broken by the terminal it can still
// be clicked and copied.
func wrapCells(cells []cell, text string, width int) [][]cell {
	if cellWidth(cells) <= width {
		return [][]cell{cells}
	}
	match := hangRe.FindStringSubmatch(text)
	bars, start := len([]rune(match[1])), len([]rune(match[0]))
	if start > width/2 || start > len(cells) {
		bars, start = 0, 0
	}
	hang := append([]cell{}, cells[:bars]...)
	for range cellWidth(cells[:start]) - cellWidth(hang) {
		hang = append(hang, cell{text: " ", width: 1})
	}

	var lines [][]cell
	current := append([]cell{}, cells[:start]...)
	empty := true // current has no word yet
	for rest := cells[start:]; len(rest) > 0; {
		spaces := 0
		for spaces < len(rest) && rest[spaces].text == " " {
			spaces++
		}
		end := spaces
		for end < len(rest) && rest[end].text != " " {
			end++
		}
		if end == spaces {
			break // only trailing spaces are left
		}
		if !empty && cellWidth(current)+cellWidth(rest[:end]) > width {
			lines = append(lines, current)
			current = append(append([]cell{}, hang...), rest[spaces:end]...)
		} else {
			current = append(current, rest[:end]...)
		}
		empty = false
		rest = rest[end:]
	}
	return append(lines, current)
}

// stdoutSize is the size of the terminal stdout is on, if it can move its cursor
func stdoutSize() (int, int, bool) {
	width, height, err := term.GetSize(int(os.Stdout.Fd()))
	return width, height, err == nil && width > 0 && height > 1 && os.Getenv("TERM") != "dumb"
}
