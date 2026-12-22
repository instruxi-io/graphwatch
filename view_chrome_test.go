package main

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
	"testing"
	"unicode/utf8"
)

// chromeCells writes parts into a row w cells wide and says what went wrong:
// a part outside the row, or one written over another (no cell is written
// twice). It is the row as the canvas will hold it.
func chromeCells(w int, parts []chromePart) (string, error) {
	row := make([]rune, w)
	for i := range row {
		row[i] = ' '
	}
	written := make([]bool, w)
	for _, p := range parts {
		for i, r := range []rune(p.text) {
			x := p.x + i
			if x < 0 || x >= w {
				return "", fmt.Errorf("part %q at %d runs outside %d cells", p.text, p.x, w)
			}
			if written[x] {
				return "", fmt.Errorf("cell %d is written twice (part %q at %d)", x, p.text, p.x)
			}
			written[x], row[x] = true, r
		}
	}
	return string(row), nil
}

// legacyChrome is where the parts were put before chromeRow: at fixed offsets
// from the left, the right-hand parts packed against the right edge, and the
// dispatcher's words cut to the room left between. Kept to pin that a line
// that was right is drawn exactly as it was.
func legacyChrome(w int, in chromeIn) (parts []chromePart, overlaps bool) {
	parts = append(parts, chromePart{chromeBrand, 1, chromeBrandText})
	parts = append(parts, chromePart{chromeTitle, 15, in.title})
	right := fmt.Sprintf("%s · seq %d · %d events", in.link, in.seq, in.events)
	rightX := w - utf8.RuneCountInString(right) - 2
	parts = append(parts, chromePart{chromeLink, rightX, right})
	if in.badge != "" {
		rightX -= utf8.RuneCountInString(in.badge) + 3
		parts = append(parts, chromePart{chromeBadge, rightX, in.badge})
	}
	if in.disp != "" {
		dx := 15 + utf8.RuneCountInString(in.title) + 3
		if t := wfClip(in.disp, rightX-dx-2); t != "" {
			parts = append(parts, chromePart{chromeDisp, dx, t})
		}
	}
	_, err := chromeCells(w, parts)
	return parts, err != nil
}

// chromeInputs are the shapes the top line takes: plan names of every length
// (one with characters that are not ASCII), with and without a dispatcher and
// a needs-you count, a stream that is live and one that is not.
func chromeInputs() []chromeIn {
	var out []chromeIn
	for _, title := range []string{"", "fx", "fx-acc", "graphwatch-herdr", "a-rather-long-plan-name-indeed-yes", "π-plan·ünïcode", strings.Repeat("x", 90)} {
		for _, disp := range []string{"", "no dispatcher", "dispatcher: fixture-host", "dispatcher: a-host-name-that-goes-on-and-on.example.internal"} {
			for _, link := range []string{"live", "reconnecting"} {
				for _, badge := range []string{"", "needs you: 0", "needs you: 4", "needs you: 128"} {
					out = append(out, chromeIn{title: title, disp: disp, link: link, seq: 38, events: 8, badge: badge, badgeHot: badge != "" && badge != "needs you: 0"})
				}
			}
		}
	}
	return out
}

// At every width, whatever the parts: nothing is outside the row, no cell is
// written twice, the parts are given up in the fixed order, and the plan's
// name and the needs-you count are kept from the narrowest width the viewer
// draws (tinyCols) up. The name is whole until everything else is gone.
func TestChromeRowNeverOverprints(t *testing.T) {
	for _, in := range chromeInputs() {
		for w := 1; w <= 160; w++ {
			parts, row := chromeParts(t, w, in)
			if row == "" {
				continue
			}
			byKind := map[chromeKind]chromePart{}
			for _, p := range parts {
				byKind[p.kind] = p
			}
			link, hasLink := byKind[chromeLink]
			_, hasBrand := byKind[chromeBrand]
			disp, hasDisp := byKind[chromeDisp]
			title, hasTitle := byKind[chromeTitle]
			badge, hasBadge := byKind[chromeBadge]
			hasSeq := hasLink && strings.Contains(link.text, " · seq ")
			hasEvents := hasLink && strings.Contains(link.text, " events")
			whole := hasTitle && title.text == in.title

			// The order parts are given up in: a part is there when any part
			// that goes after it is. The stream's word goes after the brand
			// and the dispatcher's words when the stream is down.
			type step struct {
				name string
				has  bool
			}
			ordered := []step{{"events", hasEvents}, {"seq", hasSeq}}
			if in.link == "live" {
				ordered = append(ordered, step{"link", hasLink})
			}
			ordered = append(ordered, step{"brand", hasBrand})
			if in.disp != "" {
				ordered = append(ordered, step{"dispatcher", hasDisp})
			}
			if in.link != "live" {
				ordered = append(ordered, step{"link", hasLink})
			}
			if in.title != "" {
				ordered = append(ordered, step{"whole name", whole})
			}
			for i, o := range ordered {
				if !o.has {
					continue
				}
				for _, later := range ordered[i+1:] {
					if !later.has {
						t.Fatalf("w=%d %+v: %s is there but %s was given up first:\n|%s|", w, in, o.name, later.name, row)
					}
				}
			}
			if hasLink && !strings.HasPrefix(link.text, in.link) {
				t.Fatalf("w=%d %+v: the stream reads %q", w, in, link.text)
			}
			if hasTitle && title.text != in.title && !strings.HasSuffix(title.text, "…") && utf8.RuneCountInString(title.text) > 1 {
				t.Fatalf("w=%d %+v: the name is cut without an ellipsis: %q", w, in, title.text)
			}
			if hasTitle && title.text != in.title && !strings.HasPrefix(in.title, strings.TrimSuffix(title.text, "…")) {
				t.Fatalf("w=%d %+v: %q is not the start of the name", w, in, title.text)
			}
			if hasDisp && !strings.HasPrefix(in.disp, strings.TrimSuffix(disp.text, "…")) {
				t.Fatalf("w=%d %+v: %q is not the start of the dispatcher's words", w, in, disp.text)
			}
			if hasBadge && badge.text != in.badge {
				t.Fatalf("w=%d %+v: the count reads %q", w, in, badge.text)
			}
			if w >= tinyCols {
				if in.title != "" && !hasTitle {
					t.Fatalf("w=%d %+v: the plan's name is gone:\n|%s|", w, in, row)
				}
				if in.badge != "" && !hasBadge {
					t.Fatalf("w=%d %+v: the needs-you count is gone:\n|%s|", w, in, row)
				}
			}
		}
	}
}

// chromeParts places the parts at w and fails the test when a cell is written
// twice or a part is outside the row. row is "" when there is nothing to draw.
func chromeParts(t *testing.T, w int, in chromeIn) ([]chromePart, string) {
	t.Helper()
	parts := chromeRow(w, in)
	row, err := chromeCells(w, parts)
	if err != nil {
		t.Fatalf("w=%d %+v: %v", w, in, err)
	}
	if len(parts) == 0 {
		return nil, ""
	}
	return parts, row
}

// A line that fitted is drawn as it always was: wherever the old placement
// wrote no part over another and left the dispatcher's words their narrowest
// room, chromeRow puts every part at the same cell.
func TestChromeRowKeepsALineThatWasRight(t *testing.T) {
	compared := 0
	for _, in := range chromeInputs() {
		for w := 40; w <= 200; w++ {
			old, overlaps := legacyChrome(w, in)
			rightStart, dispLen := w-2, 0
			for _, p := range old {
				switch p.kind {
				case chromeLink, chromeBadge:
					rightStart = min(rightStart, p.x)
				case chromeDisp:
					dispLen = utf8.RuneCountInString(p.text)
				}
			}
			if overlaps || 15+utf8.RuneCountInString(in.title)+2 > rightStart {
				continue // the old line wrote a part over another or touched the right-hand parts
			}
			if in.disp != "" && dispLen < min(utf8.RuneCountInString(in.disp), chromeDispMin) {
				continue // the old line cut the dispatcher's words to a stub, or lost them
			}
			var want []chromePart
			for _, p := range old {
				if p.text != "" {
					want = append(want, p)
				}
			}
			sortChrome(want)
			got := chromeRow(w, in)
			sortChrome(got)
			if fmt.Sprint(got) != fmt.Sprint(want) {
				t.Fatalf("w=%d %+v:\nold %v\nnew %v", w, in, want, got)
			}
			compared++
		}
	}
	if compared < 1000 {
		t.Fatalf("only %d lines compared", compared)
	}
}

func sortChrome(p []chromePart) {
	sort.Slice(p, func(i, j int) bool { return p[i].x < p[j].x })
}

// The reported case, 50 columns, and its neighbours, as the text of the row.
func TestChromeRowAtNarrowWidths(t *testing.T) {
	in := chromeIn{title: "fx-acc", disp: "no dispatcher", link: "live", seq: 38, events: 8, badge: "needs you: 0"}
	check := func(label string, in chromeIn, cases map[int]string) {
		t.Helper()
		for w, want := range cases {
			_, row := chromeParts(t, w, in)
			if row != want {
				t.Errorf("%s w=%d\n got |%s|\nwant |%s|", label, w, row, want)
			}
		}
	}
	check("live", in, map[int]string{
		120: " ◉ graphwatch  fx-acc   no dispatcher                                          needs you: 0   live · seq 38 · 8 events  ",
		80:  " ◉ graphwatch  fx-acc   no dispatcher  needs you: 0   live · seq 38 · 8 events  ",
		60:  " ◉ graphwatch  fx-acc   no dispatcher  needs you: 0   live  ",
		50:  " fx-acc   no dispatcher             needs you: 0  ",
		40:  " fx-acc   no dispatcher   needs you: 0  ",
		30:  " fx-acc         needs you: 0  ",
	})

	// A stream that is down keeps its word, after the brand and the
	// dispatcher's words are gone.
	down := in
	down.link = "reconnecting"
	check("down", down, map[int]string{
		80: " ◉ graphwatch  fx-acc   no dispatcher     needs you: 0   reconnecting · seq 38  ",
		60: " fx-acc   no dispatcher        needs you: 0   reconnecting  ",
		50: " fx-acc              needs you: 0   reconnecting  ",
		40: " fx-acc    needs you: 0   reconnecting  ",
		34: " fx-acc             needs you: 0  ",
	})

	// A long name is shortened last, with an ellipsis, and keeps its count.
	long := in
	long.title = "a-rather-long-plan-name-indeed-yes"
	check("long", long, map[int]string{
		80: " a-rather-long-plan-name-indeed-yes   no dispatcher               needs you: 0  ",
		50: " a-rather-long-plan-name-indeed-y…  needs you: 0  ",
		40: " a-rather-long-plan-nam…  needs you: 0  ",
		30: " a-rather-lon…  needs you: 0  ",
	})
}

// segments splits a row on runs of two or more blanks: the parts of the line
// are always at least two cells apart, so a part written over another shows
// as a segment that is none of the parts.
var segmentGap = regexp.MustCompile(`\s{2,}`)

func segments(row string) []string {
	var out []string
	for _, s := range segmentGap.Split(strings.TrimSpace(row), -1) {
		if s != "" {
			out = append(out, s)
		}
	}
	return out
}

// every layout at every width: the first row of the frame is what the layout
// meant to draw, whole parts only. For the layered and mycelium layouts that
// is the brand, the plan's name, the dispatcher's words, the needs-you count
// and the stream; the plan's name and the count stay down to 40 columns. The
// tree and the waterfall draw their header from the left, never put a part
// over another and give up whole parts from the right, so their row is the
// header's text cut between two parts.
func TestHeaderRowEveryLayout(t *testing.T) {
	const slug = "fx-acc"
	for _, layout := range []string{"layers", "mycelium", "waterfall", "tree"} {
		for _, w := range []int{30, 40, 50, 60, 80, 120} {
			for _, h := range []int{40, 24} {
				t.Run(fmt.Sprintf("%s/%dx%d", layout, w, h), func(t *testing.T) {
					v := appendixBView(t)
					v.mycelium = layout == "mycelium"
					v.title = slug
					v.link, v.seq, v.events = "live", 38, 8
					n := &needsYou{}
					n.update(inboxRead{Entries: []inboxEntry{{Type: "review", ID: "a"}, {Type: "gate", ID: "b"}, {Type: "held", ID: "c"}, {Type: "held", ID: "d"}}})
					v.ask = &asker{needs: n}
					wf := &waterfallPane{open: layout == "waterfall", stats: &statsBox{}, held: v.heldNow}
					wf.set(wfSample(), nil)
					tr := &treePane{open: layout == "tree"}
					lines, fw, fh := frameCells(watchFrame(v, wf, tr, nil, slug, w, h, 1.0/15))
					if fw != w || fh != h {
						t.Fatalf("the frame is %dx%d", fw, fh)
					}
					row := lines[0]
					if utf8.RuneCountInString(row) != w {
						t.Fatalf("the first row is %d cells in a %d-cell terminal", utf8.RuneCountInString(row), w)
					}
					if tooSmall(w, h) {
						if !strings.HasPrefix(row, tooSmallText[:min(w, len(tooSmallText))]) {
							t.Fatalf("under the floor the row asks for room: |%s|", row)
						}
						return
					}
					switch layout {
					case "layers", "mycelium":
						if !strings.Contains(row, slug) || !strings.Contains(row, "needs you: 4") {
							t.Fatalf("the plan's name or the count is lost:\n|%s|", row)
						}
						ok := map[string]bool{chromeBrandText: true, slug: true, "needs you: 4": true, "no dispatcher": true,
							"live": true, "live · seq 38": true, "live · seq 38 · 8 events": true}
						for _, s := range segments(row) {
							if !ok[s] && !strings.HasPrefix(s, "dispatcher: ") {
								t.Fatalf("a part was written over another: segment %q in\n|%s|", s, row)
							}
						}
					case "tree", "waterfall":
						if !strings.HasPrefix(row, slug+"  "+layout) {
							t.Fatalf("the name or the layout's word is lost:\n|%s|", row)
						}
						// Written once, left to right: the row is the header's
						// text, cut at the width. A frame 300 cells wide has
						// the whole of it.
						// Whole parts only: what follows the cut in the full
						// header is a blank, never the rest of a word.
						wide, _, _ := frameCells(watchFrame(v, wf, tr, nil, slug, 300, h, 1.0/15))
						full, text := []rune(strings.TrimRight(wide[0], " ")), []rune(strings.TrimRight(row, " "))
						if len(text) > len(full) || string(full[:len(text)]) != string(text) {
							t.Fatalf("the row is not the header's text cut at the width:\n|%s|\n|%s|", row, wide[0])
						}
						if len(text) < len(full) && full[len(text)] != ' ' {
							t.Fatalf("the header is cut in the middle of a part:\n|%s|\n|%s|", row, wide[0])
						}
					}
				})
			}
		}
	}
}

// The waterfall's and the tree's first row at every width from the floor:
// whole parts, so a header narrower than its text loses its last parts and
// never half a word.
func TestWaterfallAndTreeHeadersGiveUpWholeParts(t *testing.T) {
	v := appendixBView(t)
	row := func(rows [][]wfCell, w int) string { return strings.TrimRight(wfLines(rows[:1], false)[0], " ") }
	tl := wfSample()
	tl.Truncated = true
	fullWf := row(renderWaterfall(tl, nil, nil, "fx-acc", 300, false), 300)
	fullTree := row(renderTree(v.nodes, v.state, nil, treeHead{title: "fx-acc", dispatcher: "dispatcher: fixture-host"}, 300), 300)
	if !strings.HasSuffix(fullWf, "(truncated)") || !strings.HasSuffix(fullTree, "dispatcher: fixture-host") {
		t.Fatalf("the full headers are |%s| and |%s|", fullWf, fullTree)
	}
	seen := map[string]bool{}
	for w := tinyCols; w <= 120; w++ {
		for name, c := range map[string]struct{ got, full string }{
			"waterfall": {row(renderWaterfall(tl, nil, nil, "fx-acc", w, false), w), fullWf},
			"tree":      {row(renderTree(v.nodes, v.state, nil, treeHead{title: "fx-acc", dispatcher: "dispatcher: fixture-host"}, w), w), fullTree},
		} {
			if !strings.HasPrefix(c.full, c.got) || (len(c.got) < len(c.full) && c.full[len(c.got)] != ' ') {
				t.Fatalf("%s at %d is cut in the middle of a part: |%s|", name, w, c.got)
			}
			if !strings.HasPrefix(c.got, "fx-acc  "+name) {
				t.Fatalf("%s at %d lost the plan's name or its word: |%s|", name, w, c.got)
			}
			seen[c.got] = true
		}
	}
	if len(seen) < 5 {
		t.Fatalf("the header never changed with the width: %d shapes", len(seen))
	}
}
