package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

// fakeTerm is a terminal just capable enough for liveReply: it wraps, scrolls and
// obeys the cursor movements paint uses. rows holds the scrollback too; the screen
// is the last height rows.
type fakeTerm struct {
	t             *testing.T
	width, height int
	rows          [][]string
	row, col      int
	style         string
}

func (f *fakeTerm) top() int { return max(0, len(f.rows)-f.height) }

func (f *fakeTerm) Write(p []byte) (int, error) {
	s := string(p)
	var state byte
	for len(s) > 0 {
		seq, w, n, next := ansi.DecodeSequence(s, state, nil)
		s, state = s[n:], next
		for len(f.rows) <= f.row {
			f.rows = append(f.rows, nil)
		}
		switch {
		case seq == "\r":
			f.col = 0
		case seq == "\n": // the tty turns this into CR LF
			f.row, f.col = f.row+1, 0
			if f.row == len(f.rows) {
				f.rows = append(f.rows, nil)
			}
		case seq == "\t":
			f.col = min((f.col/8+1)*8, f.width-1)
		case w > 0:
			if f.col+w > f.width {
				f.row, f.col = f.row+1, 0
				if f.row == len(f.rows) {
					f.rows = append(f.rows, nil)
				}
			}
			for len(f.rows[f.row]) < f.col+w {
				f.rows[f.row] = append(f.rows[f.row], " ")
			}
			f.rows[f.row][f.col] = f.style + seq
			for i := 1; i < w; i++ {
				f.rows[f.row][f.col+i] = ""
			}
			f.col += w
		case seq == "\x1b[J":
			f.rows[f.row] = f.rows[f.row][:min(f.col, len(f.rows[f.row]))]
			for i := f.row + 1; i < len(f.rows); i++ {
				f.rows[i] = nil // erased, but the screen does not scroll back
			}
		case strings.HasSuffix(seq, "C"):
			right, _ := strconv.Atoi(strings.Trim(seq, "\x1b[C"))
			f.col = min(f.col+right, f.width-1)
		case strings.HasSuffix(seq, "A"):
			up, _ := strconv.Atoi(strings.Trim(seq, "\x1b[A"))
			if f.row-up < f.top() {
				f.t.Errorf("moved up %d rows from row %d, past the top of the screen (%d)", up, f.row, f.top())
			}
			f.row = max(f.row-up, f.top())
		case seq == "\x1b[0m":
			f.style = ""
		case strings.HasSuffix(seq, "m"):
			f.style += seq
		case strings.HasPrefix(seq, "\x1b[?2026"):
		default:
			f.t.Errorf("unexpected sequence %q", seq)
		}
	}
	return len(p), nil
}

func (f *fakeTerm) text() string {
	var b strings.Builder
	for _, row := range f.rows {
		b.WriteString(strings.TrimRight(strings.Join(row, ""), " ") + "\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

// plain is text without its styles
func (f *fakeTerm) plain() string { return ansi.Strip(f.text()) }

const streamedReply = `# Heading

A paragraph with **bold text**, ` + "`code`" + ` and a [link](https://example.com), long enough to wrap on a narrow terminal, 日本語 too.

Items:
- first
- second, which is **long enough** to need more than one row on the screen
  - nested

1. one

2. two

` + "```go\nfunc main() {\n\tfmt.Println(\"hi\")\n\n\t/* a comment\n\t   on two lines */\n\treturn\n}\n```" + `

| Planet | Moons |
|--------|------:|
| Mars | 2 |


> quoted

Last line.`

// testRender renders in gollm's own style, as on a dark terminal
func testRender(t *testing.T) func(string, int) string {
	render, err := newMarkdownRenderer(ownStyle(true, true), true)
	if err != nil {
		t.Fatal(err)
	}
	return func(text string, width int) string {
		out, err := render(text, width)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
}

func newTestReply(ft *fakeTerm) *liveReply {
	return &liveReply{out: ft, size: func() (int, int, bool) { return ft.width, ft.height, true }, render: testRender(ft.t), onStart: func() {}}
}

// However a reply is cut up, once finished it must look as if it had been printed in
// one go, and with each piece the screen must show the text so far
func TestLiveReplyMatchesOneGo(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	for _, size := range [][2]int{{80, 50}, {40, 50}, {80, 10}, {30, 6}, {23, 4}} {
		for _, repeat := range []int{1, 4} {
			t.Run(fmt.Sprintf("%dx%d_x%d", size[0], size[1], repeat), func(t *testing.T) {
				text := strings.TrimSpace(strings.Repeat(streamedReply+"\n\n", repeat))
				live := &fakeTerm{t: t, width: size[0], height: size[1]}
				reply := newTestReply(live)
				fmt.Fprint(live, "> question\n")
				for runes, end := []rune(text), 0; end < len(runes); {
					end = min(end+1+rng.Intn(12), len(runes))
					reply.interval = 0
					reply.Update(string(runes[:end]))
				}
				reply.Finish(text)

				oneGo := &fakeTerm{t: t, width: size[0], height: size[1]}
				fmt.Fprint(oneGo, "> question\n"+testRender(t)(text, size[0]))
				got, want := live.text(), oneGo.text()
				if size[1] < 6 {
					// text can scroll off before it is known to be, say, a comment
					got, want = live.plain(), oneGo.plain()
				}
				if got != want {
					t.Errorf("streamed:\n%s\n\nin one go:\n%s", got, want)
				}
				if live.row != oneGo.row || live.col != oneGo.col {
					t.Errorf("cursor at %d,%d, want %d,%d", live.row, live.col, oneGo.row, oneGo.col)
				}
			})
		}
	}
}

// The spinner goes when there is something to show, and only then
func TestLiveReplyStart(t *testing.T) {
	ft := &fakeTerm{t: t, width: 80, height: 24}
	reply := newTestReply(ft)
	starts := 0
	reply.onStart = func() { starts++ }
	reply.Update("\n")
	if starts != 0 || ft.text() != "" {
		t.Errorf("blank text: %d starts, screen %q", starts, ft.text())
	}
	reply.Update("Hel")
	reply.Update("Hello")
	reply.Abandon()
	if starts != 1 {
		t.Errorf("onStart called %d times, want 1", starts)
	}
	if !strings.Contains(ft.plain(), "Hel") || ft.col != 0 {
		t.Errorf("abandoned reply: screen %q, cursor in column %d", ft.text(), ft.col)
	}
}

// With stdout not a terminal the reply is printed once, with no cursor movements
func TestLiveReplyNotATerminal(t *testing.T) {
	var out strings.Builder
	reply := &liveReply{out: &out, size: func() (int, int, bool) { return 0, 0, false }, render: func(s string, _ int) string { return "<" + s + ">\n" }, onStart: func() {}}
	reply.Update("Hel")
	reply.Finish("Hello")
	if out.String() != "<Hello>\n" {
		t.Errorf("got %q", out.String())
	}
}

func TestLiveReplyRaw(t *testing.T) {
	rawMode = true
	t.Cleanup(func() { rawMode = false })
	var out strings.Builder
	reply := &liveReply{out: &out, onStart: func() {}}
	reply.Update("**He")
	reply.Update("**Hello**")
	reply.Finish("**Hello**, you")
	if out.String() != "**Hello**, you\n" {
		t.Errorf("got %q", out.String())
	}
}

// A cited reply taller than the screen also ends up as if printed in one go, though
// its citation list is only added at the end
func TestLiveReplyCitations(t *testing.T) {
	citations := []string{"https://a.example/one", "https://b.example/two"}
	text := strings.TrimSpace(strings.Repeat("Some **cited** text[1], and more of it[2].\n\n", 12))
	live := &fakeTerm{t: t, width: 40, height: 8}
	reply := newTestReply(live)
	onText := onCitedText(reply.Update, true)
	for end := 1; end <= len(text); end++ {
		reply.interval = 0
		onText(text[:end], citations)
	}
	reply.Finish(appendCitations(text, citations))

	oneGo := &fakeTerm{t: t, width: 40, height: 8}
	fmt.Fprint(oneGo, testRender(t)(appendCitations(text, citations), 40))
	if got, want := live.text(), oneGo.text(); got != want {
		t.Errorf("streamed:\n%s\n\nin one go:\n%s", got, want)
	}
}

func TestTrimUnfinished(t *testing.T) {
	for in, want := range map[string]string{
		"Items:\n-":                  "Items:",
		"Items:\n1":                  "Items:",
		"Items:\n  12.":              "Items:",
		"Code:\n``":                  "Code:",
		"Items:\n- a":                "Items:\n- a",
		"In 2026":                    "In 2026",
		"See [the docs](https://exa": "See ",
		"See [the":                   "See ",
		"See [a](b) and":             "See [a](b) and",
		"An [aside] here":            "An [aside] here",
		"a - ":                       "a - ",
		"Rule\n\n---\n\nx":           "Rule\n\n---\n\nx",
	} {
		if got := trimUnfinished(in); got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
}

// sse writes the chunks as server-sent events
func sse(w http.ResponseWriter, chunks ...string) {
	w.Header().Set("Content-Type", "text/event-stream")
	for _, c := range chunks {
		fmt.Fprintf(w, "data: %s\n\n", c)
	}
}

func delta(content string, extra string) string {
	return fmt.Sprintf(`{"model":"m"%s,"choices":[{"index":0,"delta":{"content":%q}}]}`, extra, content)
}

func proxyServer(t *testing.T, handler http.HandlerFunc) {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	t.Setenv(llmProxyURLEnvVar, srv.URL+"/v1")
}

// Through the proxy the text so far reaches onText as it comes, with citation
// markers rewritten from the start and never half of one
func TestProxyChatStreams(t *testing.T) {
	cites := `,"citations":["https://a.example"]`
	proxyServer(t, func(w http.ResponseWriter, r *http.Request) {
		sse(w, delta("Paris", cites), delta("[", cites), delta("1", cites), delta("].", cites), "[DONE]")
	})
	for show, want := range map[bool][]string{
		true:  {"Paris", "Paris", "Paris", "Paris[^1]."},
		false: {"Paris", "Paris[", "Paris[1", "Paris[1]."},
	} {
		var got []string
		reply, err := llmproxyChat(nil, "hi", "perplexity/sonar", show, func(s string) { got = append(got, s) })
		if err != nil {
			t.Fatal(err)
		}
		for i := range got {
			got[i] = strings.TrimPrefix(got[i], "[^1]: https://a.example\n\n")
		}
		if strings.Join(got, "|") != strings.Join(want, "|") {
			t.Errorf("citations %v: updates %q, want %q", show, got, want)
		}
		if !strings.HasPrefix(reply.Text, want[3]) || strings.Contains(reply.Text, "https://a.example") != show {
			t.Errorf("citations %v: reply %q", show, reply.Text)
		}
	}
}

// A model that won't stream is asked again without; other errors are not retried
func TestChatFallsBackWithoutStreaming(t *testing.T) {
	for _, c := range []struct {
		refusal string
		calls   int
		reply   string
	}{
		{`{"error":{"message":"Your organization must be verified to stream this model.","param":"stream"}}`, 2, "whole"},
		{`{"error":{"message":"invalid model ID"}}`, 1, ""},
	} {
		calls := 0
		proxyServer(t, func(w http.ResponseWriter, r *http.Request) {
			calls++
			var body struct{ Stream bool }
			_ = json.NewDecoder(r.Body).Decode(&body)
			w.Header().Set("Content-Type", "application/json")
			if body.Stream {
				w.WriteHeader(http.StatusBadRequest)
				fmt.Fprint(w, c.refusal)
				return
			}
			fmt.Fprint(w, `{"model":"m","choices":[{"index":0,"message":{"role":"assistant","content":"whole"}}]}`)
		})
		reply, err := llmproxyChat(nil, "hi", "openai/m", true, func(string) {})
		if calls != c.calls || reply.Text != c.reply || (err == nil) != (c.reply != "") {
			t.Errorf("%s: %d calls, reply %q, err %v", c.refusal, calls, reply.Text, err)
		}
	}
}

// An error partway through is an error, not a short reply
func TestChatErrorMidStream(t *testing.T) {
	proxyServer(t, func(w http.ResponseWriter, r *http.Request) {
		sse(w, delta("Hel", ""), `{"error":{"message":"upstream went away"}}`)
	})
	if reply, err := llmproxyChat(nil, "hi", "openai/m", true, func(string) {}); err == nil || !strings.Contains(err.Error(), "upstream went away") {
		t.Errorf("reply %q, err %v", reply.Text, err)
	}
}

func TestReadPerplexityStream(t *testing.T) {
	body := "data: " + `{"citations":["u"],"choices":[{"delta":{"content":"a"}}]}` + "\r\n\r\ndata: " + `{"citations":["u"],"choices":[{"delta":{"content":"b"}}]}` + "\n\ndata: [DONE]\n"
	var updates []string
	text, cites, err := readPerplexityStream(strings.NewReader(body), func(s string, _ []string) { updates = append(updates, s) })
	if err != nil || text.Text != "ab" || len(cites) != 1 || strings.Join(updates, " ") != "a ab" {
		t.Errorf("text %q, citations %v, updates %q, err %v", text.Text, cites, updates, err)
	}
	if _, _, err := readPerplexityStream(strings.NewReader(`data: {"error":{"message":"nope"}}`), func(string, []string) {}); err == nil || !strings.Contains(err.Error(), "nope") {
		t.Errorf("error chunk: %v", err)
	}
}

// A chat asks OpenAI to cache what it will send again, whatever the proxy's own
// default is, and with memory off asks it not to
func TestChatPromptCache(t *testing.T) {
	saved := chatResends
	t.Cleanup(func() { chatResends = saved })
	var body map[string]any
	handler := func(w http.ResponseWriter, r *http.Request) {
		body = nil
		_ = json.NewDecoder(r.Body).Decode(&body)
		sse(w, delta("ok", ""), "[DONE]")
	}
	proxyServer(t, handler)
	for _, c := range []struct {
		provider  Provider
		model     string
		memoryOff bool
		want      string
	}{
		{ProviderChatGPT, "gpt-6.2-sol", false, "map[mode:implicit]"},
		{ProviderChatGPT, "gpt-6.2-sol", true, "map[mode:explicit]"},
		{ProviderChatGPT, "gpt-5.5", false, "<nil>"},
		{ProviderDeepseek, "deepseek-v4-pro", false, "<nil>"},
		{passthroughProvider("openrouter/openai/gpt-6.2-sol"), "openrouter/openai/gpt-6.2-sol", false, "<nil>"},
	} {
		state := &SessionState{Provider: c.provider, CurrentModel: c.model, ProxyMode: true, AmnesiaMode: c.memoryOff}
		if _, err := askModel(state, "hi", func(string) {}); err != nil {
			t.Fatal(err)
		}
		if got := fmt.Sprint(body["prompt_cache_options"]); got != c.want {
			t.Errorf("%s, memory off %v: prompt_cache_options %s, want %s", c.model, c.memoryOff, got, c.want)
		}
		if body["messages"] == nil || body["stream"] != true {
			t.Errorf("%s: the rest of the request is missing: %v", c.model, body)
		}
	}

	// a custom endpoint is not sent it
	srv := httptest.NewServer(http.HandlerFunc(handler))
	defer srv.Close()
	t.Setenv("OPENAI_BASE_URL", srv.URL+"/v1")
	state := &SessionState{Provider: ProviderChatGPT, CurrentModel: "gpt-6.2-sol", CustomEndpoint: srv.URL}
	if _, err := askModel(state, "hi", func(string) {}); err != nil {
		t.Fatal(err)
	}
	if got, ok := body["prompt_cache_options"]; ok || body["messages"] == nil {
		t.Errorf("custom endpoint: prompt_cache_options %v in %v", got, body)
	}
}

// Raw mode prints a reply once, whenever its citations arrive
func TestLiveReplyRawCitations(t *testing.T) {
	rawMode = true
	t.Cleanup(func() { rawMode = false })
	text := "Paris [1] is the capital[2]. See a[0] too."
	citations := []string{"https://a.example/one", "https://b.example/two"}
	for name, c := range map[string]struct {
		from int // the citations arrive with this much of the text
		want string
	}{
		"from the start":  {0, appendCitations(text, citations)},
		"after a marker":  {12, appendCitations(text, citations)},
		"in a marker":     {7, appendCitations(text, citations)},
		"with the end":    {len(text), appendCitations(text, citations)},
		"only afterwards": {len(text) + 1, appendCitations(text, citations)},
		"never":           {-1, text + "\n"},
	} {
		var out strings.Builder
		reply := &liveReply{out: &out, onStart: func() {}}
		onText := onCitedText(reply.Update, true)
		for end := 1; end <= len(text); end++ {
			if c.from >= 0 && end >= c.from {
				onText(text[:end], citations)
			} else {
				onText(text[:end], nil)
			}
		}
		if c.from >= 0 {
			reply.Finish(appendCitations(text, citations))
		} else {
			reply.Finish(text)
		}
		if out.String() != c.want {
			t.Errorf("%s: got\n%q\nwant\n%q", name, out.String(), c.want)
		}
	}
}

// Text held back from a marker on is still shown when the reply breaks off
func TestCitedChatRawFailure(t *testing.T) {
	rawMode = true
	t.Cleanup(func() { rawMode = false })
	var out strings.Builder
	reply := &liveReply{out: &out, onStart: func() {}}
	_, err := citedChat(reply.Update, true, func(onText func(string, []string)) (chatReply, []string, error) {
		onText("Paris ", nil)
		onText("Paris [1] is the", nil)
		if out.String() != "Paris " {
			t.Errorf("before the failure: got %q", out.String())
		}
		return chatReply{}, nil, errors.New("connection lost")
	})
	reply.Abandon()
	if err == nil {
		t.Error("the error was lost")
	}
	if want := "Paris [1] is the\n"; out.String() != want {
		t.Errorf("got %q, want %q", out.String(), want)
	}
}
