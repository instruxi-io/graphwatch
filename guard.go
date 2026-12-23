package main

import (
	"fmt"
	"io"
	"regexp"
	"strings"
	"unicode/utf8"
)

// plainCells is clean for a drawing, where one rune is one cell: controls and
// bidirectional overrides are dropped rather than spelled out, and a tab or a
// newline, which would move the cursor off its cell, becomes a blank.
func plainCells(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\t' || r == '\n':
			return ' '
		case isControl(r):
			return -1
		}
		return r // a byte that is not UTF-8 arrives here as U+FFFD
	}, s)
}

// guardWriter stands between a command and the terminal. Call sites pass
// server text through clean; this is what holds when one forgets, or when the
// text comes inside an error. It escapes what clean escapes and lets through
// only what the program itself writes: its colours, when color is set, and a
// bell at either end of a write. Each Write must be whole text, as fmt's are.
type guardWriter struct {
	w     io.Writer
	color bool
	json  bool // the output is JSON: escape so that it stays the same JSON
}

// ownStyle is every style the text outputs write (renderTableColor, wfLines).
var ownStyle = regexp.MustCompile(`\x1b\[(?:0|1|(?:1|22);38;2;[0-9]{1,3};[0-9]{1,3};[0-9]{1,3})m`)

func (g *guardWriter) Write(p []byte) (int, error) {
	if _, err := io.WriteString(g.w, g.guard(string(p))); err != nil {
		return 0, err
	}
	return len(p), nil
}

func (g *guardWriter) guard(s string) string {
	if utf8.ValidString(s) && !strings.ContainsFunc(s, isControl) {
		return s
	}
	if g.json {
		return cleanJSON(s)
	}
	head, tail := "", ""
	if strings.HasPrefix(s, "\a") {
		head, s = "\a", s[1:]
	}
	if strings.HasSuffix(s, "\a") {
		tail, s = "\a", s[:len(s)-1]
	}
	if !g.color {
		return head + clean(s) + tail
	}
	var b strings.Builder
	at := 0
	for _, m := range ownStyle.FindAllStringIndex(s, -1) {
		b.WriteString(clean(s[at:m[0]]))
		b.WriteString(s[m[0]:m[1]])
		at = m[1]
	}
	b.WriteString(clean(s[at:]))
	return head + b.String() + tail
}

// cleanJSON makes JSON text safe to print without changing its value. JSON
// allows no raw C0 character inside a string, so one can only be white space
// between tokens (a carriage return) or part of something that is not JSON;
// DEL, C1 and the overrides may stand raw in a string, and there \uXXXX is the
// same character.
func cleanJSON(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case !isControl(r):
			b.WriteRune(r)
		case r < 0x20:
			b.WriteByte(' ')
		default:
			fmt.Fprintf(&b, "\\u%04x", r)
		}
	}
	return b.String()
}
