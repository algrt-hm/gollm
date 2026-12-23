package main

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"
)

func TestLayoutInput(t *testing.T) {
	for _, c := range []struct {
		in     string // | is the cursor
		width  int
		rows   string
		row    int
		column int
	}{
		{"|", 13, "", 0, 0},
		{"hello|", 13, "hello", 0, 5},
		{"0123456789|", 13, "0123456789", 0, 10},
		{"0123456789a|", 13, "0123456789/a", 1, 1},
		{"one two three|", 13, "one two /three", 1, 5},
		{"one two |three", 13, "one two /three", 1, 0},
		{"one two| three", 13, "one two /three", 0, 7},
		{"0123456789 |", 13, "0123456789", 0, 10},
		{"0123456789 a|", 13, "0123456789/a", 1, 1},
		{"a\n|\nb", 13, "a//b", 1, 0},
		{"a|\nb", 13, "a/b", 0, 1},
		{"a\n|", 13, "a/", 1, 0},
		{"日本語日本語|", 13, "日本語日本/語", 1, 2},
		{"a\tb|", 13, "a    b", 0, 6},
	} {
		before, after, _ := strings.Cut(c.in, "|")
		l := layoutInput([]rune(before+after), len([]rune(before)), c.width)
		rows := strings.Join(l.rows, "/")
		if rows != c.rows || l.row != c.row || l.col != c.column {
			t.Errorf("%q: rows %q, cursor %d,%d; want %q, %d,%d", c.in, rows, l.row, l.col, c.rows, c.row, c.column)
		}
	}
}

// Whatever is typed, and wherever the cursor goes, the screen shows the input once
func TestDrawInput(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	for _, size := range [][2]int{{80, 24}, {24, 24}, {24, 5}, {10, 3}} {
		ft := &fakeTerm{t: t, width: size[0], height: size[1]}
		fmt.Fprint(ft, "before\n")
		var buf []rune
		cursor, row := 0, 0
		for range 600 {
			switch k := rng.Intn(20); {
			case k == 0:
				cursor = rng.Intn(len(buf) + 1)
			case k == 1 && cursor > 0:
				buf = append(buf[:cursor-1], buf[cursor:]...)
				cursor--
			default:
				r := []rune("abcdefgh  日\n")[rng.Intn(12)]
				if r == '\n' && rng.Intn(4) > 0 {
					r = 'x'
				}
				buf = append(buf[:cursor], append([]rune{r}, buf[cursor:]...)...)
				cursor++
			}
			l := layoutInput(buf, cursor, size[0])
			var out string
			out, row = drawInput(l, row, size[1], false)
			fmt.Fprint(ft, out)

			if ft.col != inputPrefix+l.col {
				t.Fatalf("%v: cursor in column %d, want %d", size, ft.col, inputPrefix+l.col)
			}
			shown := ft.rows[ft.row]
			if got, want := strings.TrimRight(strings.Join(shown, ""), " ")+" ", strings.TrimRight(l.rows[l.row], " ")+" "; !strings.HasSuffix(got, want) {
				t.Fatalf("%v: cursor on row %q, want %q", size, got, want)
			}
		}
		l := layoutInput(buf, cursor, size[0])
		out, _ := drawInput(l, row, size[1], true)
		fmt.Fprint(ft, out)

		var want []string
		for i, r := range l.rows {
			prefix := "  "
			if i == 0 {
				prefix = "> "
			}
			want = append(want, strings.TrimRight(prefix+r, " "))
		}
		if got := ft.text(); size[1] > len(l.rows) && got != "before\n"+strings.TrimRight(strings.Join(want, "\n"), "\n") {
			t.Errorf("%v: screen\n%s\nwant\n%s", size, got, strings.Join(want, "\n"))
		} else if !strings.HasSuffix(got, strings.TrimRight(strings.Join(want, "\n"), "\n")) {
			t.Errorf("%v: the whole input is not on screen at the end", size)
		}
	}
}

// No row is wider than the terminal leaves room for, so the terminal never wraps one
func TestLayoutInputRowWidth(t *testing.T) {
	check := func(buf []rune, width int) {
		t.Helper()
		limit := width - inputPrefix - 1
		for _, row := range layoutInput(buf, len(buf), width).rows {
			if w := inputWidth([]rune(row)); w > limit {
				t.Fatalf("width %d: row %q is %d columns, limit %d", width, row, w, limit)
			}
		}
	}
	check([]rune("a "+strings.Repeat("x", 75)+"\tz"), 80)
	check([]rune(" "+strings.Repeat("x", 76)+"日z"), 80)

	rng := rand.New(rand.NewSource(1))
	for range 20000 {
		keys := []rune("abcdefgh  \t日\n")
		buf := make([]rune, rng.Intn(60))
		for i := range buf {
			buf[i] = keys[rng.Intn(len(keys))]
		}
		check(buf, 12+rng.Intn(30))
	}
}
