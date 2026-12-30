package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"charm.land/glamour/v2/styles"
	"github.com/charmbracelet/x/ansi"
)

func TestWrapping(t *testing.T) {
	url := "https://example.com/a/very/long/path/that/goes/on/and/on/and/on"
	code := "func aVeryLongFunctionName(argumentOne string, argumentTwo string) error {"
	for name, c := range map[string]struct{ in, want string }{
		"paragraph":  {"one two three four five six seven", "one two three four\nfive six seven"},
		"exact fit":  {"12345678 0123456789a bc", "12345678 0123456789a\nbc"},
		"bullets":    {"- one two three four five\n  - six seven eight nine", "• one two three four\n  five\n  • six seven eight\n    nine"},
		"numbered":   {"10. one two three four five", "10. one two three\n    four five"},
		"quote":      {"> one two three four five", "│ one two three four\n│ five"},
		"long word":  {"see " + url + " for more", "see\n" + url + "\nfor more"},
		"code":       {"```go\n" + code + "\n```", strings.Repeat("─", 20) + "\n" + code + "\n" + strings.Repeat("─", 20)},
		"table":      {"| h | second |\n|---|---|\n| a | b |", " h │ second\n───┼────────\n a │ b"},
		"wide table": {"| h | second |\n|---|---|\n| a | something very long |\n| b | c |", " h │ second\n───┼────────────────\n a │ something very long\n b │ c"},
		"wide text":  {"日本語 日本語 日本語 日本語", "日本語 日本語 日本語\n日本語"},
	} {
		got := ansi.Strip(testRender(t)(c.in, 20))
		lines := strings.Split(strings.Trim(got, "\n"), "\n")
		for i := range lines {
			lines[i] = strings.TrimRight(lines[i], " ")
		}
		want := strings.Split(c.want, "\n")
		for i := range want {
			want[i] = strings.TrimRight(want[i], " ")
		}
		if strings.Join(lines, "\n") != strings.Join(want, "\n") {
			t.Errorf("%s: got\n%s\nwant\n%s", name, strings.Join(lines, "\n"), c.want)
		}
	}

	// Wide terminals are not capped at 100 columns
	wide := strings.TrimSpace(strings.Repeat("word ", 28)) // 139 columns
	got := strings.Trim(ansi.Strip(testRender(t)(wide, 156)), "\n")
	if got != wide {
		t.Errorf("wide terminal (156 cols) wrapped %d-col line:\n%s", len(wide), got)
	}
}

// Only the terminal's 16 colours are used, and every line stands on its own
func TestOwnStyleColours(t *testing.T) {
	out := testRender(t)(streamedReply, 40)
	if strings.Contains(out, "38;5") || strings.Contains(out, "38;2") || strings.Contains(out, "48;") {
		t.Errorf("colours beyond the terminal's 16:\n%q", out)
	}
	if strings.Contains(out, codeStart) || strings.Contains(out, codeEnd) {
		t.Errorf("code block marks left in:\n%q", out)
	}
	for _, line := range strings.Split(out, "\n") {
		if _, style := splitCells(line, ""); style != "" {
			t.Errorf("line leaves a style on: %q", line)
		}
	}

	render, err := newMarkdownRenderer(ownStyle(false, true), true)
	if err != nil {
		t.Fatal(err)
	}
	mono, err := render(streamedReply, 40)
	if err != nil {
		t.Fatal(err)
	}
	for _, colour := range []string{"[3", "[9"} {
		for _, seq := range strings.Split(mono, "\x1b")[1:] {
			if strings.HasPrefix(seq, colour) && !strings.HasPrefix(seq, "[3m") && !strings.HasPrefix(seq, "[9m") {
				t.Errorf("colour in the style without: %q", seq)
			}
		}
	}
}

// Rules around code stay in the quote or list item the code is in
func TestCodeInQuotesAndLists(t *testing.T) {
	rule := func(n int) string { return strings.Repeat("─", n) }
	for name, c := range map[string]struct{ in, want string }{
		"quote":           {"> a\n>\n> ```\n> code\n> ```\n\nafter", "│ a\n│\n│ " + rule(18) + "\n│ code\n│ " + rule(18) + "\n\nafter"},
		"quote at end":    {"> a\n>\n> ```\n> code\n> ```", "│ a\n│\n│ " + rule(18) + "\n│ code\n│ " + rule(18)},
		"quote goes on":   {"> ```\n> code\n> ```\n>\n> b", "│\n│ " + rule(18) + "\n│ code\n│ " + rule(18) + "\n│\n│ b"},
		"bars in code":    {"```\n│ \nx\n│ \n```\n\nafter", rule(20) + "\n│\nx\n│\n" + rule(20) + "\n\nafter"},
		"starts an item":  {"- ```\n  code\n  ```\n- b", "•\n  " + rule(18) + "\n  code\n  " + rule(18) + "\n\n• b"},
		"later in item":   {"1. a\n\n   ```\n   code\n   ```", "1. a\n   " + rule(17) + "\n   code\n   " + rule(17)},
		"item in a quote": {"> a\n>\n> - b\n>\n>   ```\n>   code\n>   ```\n\nafter", "│ a\n│\n│ • b\n│   " + rule(16) + "\n│   code\n│   " + rule(16) + "\n\nafter"},
	} {
		lines := strings.Split(strings.Trim(ansi.Strip(testRender(t)(c.in, 20)), "\n"), "\n")
		for i := range lines {
			lines[i] = strings.TrimRight(lines[i], " ")
		}
		if got := strings.Join(lines, "\n"); got != c.want {
			t.Errorf("%s: got\n%s\nwant\n%s", name, got, c.want)
		}
	}
}

// Links in tables show their whole URL
func TestTableLinks(t *testing.T) {
	out := ansi.Strip(testRender(t)("| a | b |\n|---|---|\n| [docs](https://example.com/docs) | https://example.com/bare |", 20))
	for _, want := range []string{"docs https://example.com/docs", "https://example.com/bare"} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in\n%s", want, out)
		}
	}
}

// Links show their URL and leave no hyperlink sequences behind, which would end up in
// pipes and files
func TestNoHyperlinkSequences(t *testing.T) {
	notty, err := newMarkdownRenderer(*styles.DefaultStyles[styles.NoTTYStyle], false)
	if err != nil {
		t.Fatal(err)
	}
	for name, render := range map[string]func(string, int) (string, error){
		"notty": notty,
		"own":   func(in string, width int) (string, error) { return testRender(t)(in, width), nil },
	} {
		out, err := render("See [the docs](https://example.com/docs) and https://example.com/bare", 30)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(out, "\x1b]") {
			t.Errorf("%s: hyperlink sequence in %q", name, out)
		}
		if text := ansi.Strip(out); !strings.Contains(text, "the docs") || !strings.Contains(text, "https://example.com/docs") || !strings.Contains(text, "https://example.com/bare") {
			t.Errorf("%s: link text or URL missing in %q", name, out)
		}
	}
}

// GLAMOUR_STYLE takes a name or a file, and neither shows the code block marks
func TestGlamourStyleOverride(t *testing.T) {
	file := filepath.Join(t.TempDir(), "style.json")
	if err := os.WriteFile(file, []byte(`{"document":{"margin":3},"code_block":{"margin":1}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"dark", "notty", styles.DraculaStyle, file} {
		t.Setenv("GLAMOUR_STYLE", name)
		style, own, err := markdownStyle()
		if err != nil || own {
			t.Fatalf("%s: own=%v, %v", name, own, err)
		}
		render, err := newMarkdownRenderer(style, own)
		if err != nil {
			t.Fatal(err)
		}
		out, err := render("Text\n\n```\ncode\n```\n\nend", 0)
		if err != nil || !strings.Contains(out, "code") || strings.Contains(out, codeStart) || strings.Contains(out, codeEnd) || strings.Contains(out, "──") {
			t.Errorf("%s: %q, %v", name, out, err)
		}
		if name == file && !strings.HasPrefix(ansi.Strip(out), "   Text") {
			t.Errorf("margin of the style file not kept: %q", out)
		}
	}
	t.Setenv("GLAMOUR_STYLE", "no-such-style")
	if _, _, err := markdownStyle(); err == nil {
		t.Error("expected an error for a style that doesn't exist")
	}
	// glow's default: the same as not set
	t.Setenv("GLAMOUR_STYLE", autoStyle)
	if _, _, err := markdownStyle(); err != nil {
		t.Errorf("auto: %v", err)
	}
}

func TestChatHeader(t *testing.T) {
	state := &SessionState{Provider: ProviderChatGPT, CurrentModel: "gpt-6.2-sol", ProxyMode: true, ShowCitations: true, Thinking: "high"}
	want := "┌ openai/gpt-6.2-sol ─────────────────────────── via proxy ┐\n" +
		"│ Thinking: high | Memory: on                              │\n" +
		"└──────────────────────────────────────────────────────────┘\n" +
		" Ctrl+D:Send  /new  /model  /thinking  /save  /help  /exit\n"
	if got := chatHeader(state, 60, palette{}); got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}

	for model, provider := range map[string]Provider{"sonar-pro": ProviderPerplexity, "openrouter/perplexity/sonar": passthroughProvider("openrouter/perplexity/sonar")} {
		if got := chatHeader(&SessionState{Provider: provider, CurrentModel: model, ShowCitations: true}, 80, palette{}); !strings.Contains(got, "Citations: on") {
			t.Errorf("%s: no citations setting in\n%s", model, got)
		}
	}

	for want, state := range map[string]*SessionState{
		"┌ gemini/gemini-3.1-pro-preview ─": {Provider: ProviderGemini, CurrentModel: "models/gemini-3.1-pro-preview"},
		"┌ openrouter/openai/gpt-4o-mini ─": {Provider: passthroughProvider("openrouter/openai/gpt-4o-mini"), CurrentModel: "openrouter/openai/gpt-4o-mini"},
		"┌ my-model ─":                      {Provider: ProviderChatGPT, CurrentModel: "my-model", CustomEndpoint: "http://localhost:8080/v1"},
	} {
		if got := chatHeader(state, 80, palette{}); !strings.HasPrefix(got, want) {
			t.Errorf("want %q in\n%s", want, got)
		}
	}

	custom := &SessionState{Provider: ProviderChatGPT, CurrentModel: strings.Repeat("long-", 20), CustomEndpoint: "http://localhost:8080/v1", SessionID: "gollm-1234"}
	for _, width := range []int{12, 30, 80, 100, 156} {
		out := chatHeader(custom, width, palette{accent: "1;96", muted: "90"})
		for _, line := range strings.Split(strings.TrimSuffix(out, "\n"), "\n") {
			if w := ansi.StringWidth(line); w > width || strings.ContainsAny(ansi.Strip(line)[:3], "┌│└") && w != width {
				t.Errorf("width %d: line is %d wide: %q", width, w, ansi.Strip(line))
			}
		}
		if width >= 80 && (!strings.Contains(out, "Session: gollm-1234") || !strings.Contains(out, "localhost:8080")) {
			t.Errorf("width %d: %s", width, ansi.Strip(out))
		}
	}
}

func TestReplyStatus(t *testing.T) {
	if got := replyStatus(2.5, newChatReply("", 22, 0, 122)); got != " 2.5s | 100 tokens out, 22 in | 40 tokens/s" {
		t.Errorf("got %q", got)
	}
	if got := replyStatus(2.5, newChatReply("", 22, 20, 122)); got != " 2.5s | 100 tokens out, 22 in (20 cached) | 40 tokens/s" {
		t.Errorf("cached: got %q", got)
	}
	if got := replyStatus(2, newChatReply("", 22, 0, 23)); got != " 2.0s | 1 token out, 22 in | 0.5 tokens/s" {
		t.Errorf("one token: got %q", got)
	}
	if got := replyStatus(2.23, chatReply{}); got != " 2.2s" {
		t.Errorf("no token count: got %q", got)
	}
}

// Characters like those that mark code blocks in glamour's output do no harm in a reply
func TestMarksInReply(t *testing.T) {
	paragraph := strings.TrimSpace(strings.Repeat("word ", 30))
	notty, err := newMarkdownRenderer(*styles.DefaultStyles[styles.NoTTYStyle], false)
	if err != nil {
		t.Fatal(err)
	}
	for _, mark := range []string{"\ue000", "\ue001", "\ufdd0", "\ufdd1", "&#xfdd0;", "&#xfdd1;"} {
		in := "The glyph is " + mark + "\n\n" + paragraph
		out := ansi.Strip(testRender(t)(in, 20))
		if !strings.Contains(out, "The glyph is") {
			t.Errorf("%q: line with the mark is gone:\n%s", mark, out)
		}
		for _, line := range strings.Split(out, "\n") {
			if ansi.StringWidth(line) > 20 {
				t.Errorf("%q: text after the mark is not wrapped: %q", mark, line)
			}
		}
		if strings.Contains(out, "──") {
			t.Errorf("%q: a rule was drawn:\n%s", mark, out)
		}
		plain, err := notty(in, 0)
		if err != nil || !strings.Contains(plain, "The glyph is") {
			t.Errorf("%q: notty: %q, %v", mark, plain, err)
		}
	}
	// a private-use character is kept: it may be an icon
	if out := testRender(t)("icon \ue000 here", 40); !strings.Contains(out, "\ue000") {
		t.Errorf("U+E000 was removed: %q", out)
	}
}
