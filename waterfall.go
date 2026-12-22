package main

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// The waterfall: one row per node, one shared time axis, a bar per segment,
// the way a browser's network panel draws requests. Everything drawn comes
// from the service's timeline; nothing here re-derives a state.

// wfCell is one drawn character. The same cells go to the canvas (watch and
// --follow) and to plain text (the one-shot command).
type wfCell struct {
	r    rune
	col  rgb
	bold bool
}

var (
	wfDim    = rgb{92, 98, 118}
	wfText   = rgb{200, 206, 222}
	wfQueued = rgb{92, 98, 118}
	wfAgent  = rgb{64, 196, 160}
	wfPerson = rgb{120, 170, 250}
	wfWait   = rgb{250, 190, 60}
	wfFailed = rgb{235, 64, 52}
	wfCrit   = rgb{255, 250, 190}
)

// wfScale maps an instant to a column. Stretches where no row had a segment
// open (a plan left overnight) are folded to one column each, unless linear:
// otherwise a long idle gap squeezes every bar to a sliver.
type wfScale struct {
	spans []wfSpan
	cols  int
}

type wfSpan struct {
	from, to time.Time
	col0     float64 // first column of the span
	width    float64 // columns it covers
	gap      bool    // a folded idle stretch, one column wide
}

func (tl apiTimeline) segEnd(s apiTimelineSegment) time.Time {
	if s.To != nil {
		return *s.To
	}
	return tl.Now
}

// newWfScale builds the axis for cols columns.
func newWfScale(tl apiTimeline, cols int, linear bool) wfScale {
	sc := wfScale{cols: cols}
	if cols < 1 {
		return sc
	}
	type iv struct{ a, b time.Time }
	var ivs []iv
	for _, n := range tl.Nodes {
		for _, s := range n.Segments {
			if e := tl.segEnd(s); e.After(s.From) {
				ivs = append(ivs, iv{s.From, e})
			}
		}
	}
	if len(ivs) == 0 {
		return sc
	}
	sort.Slice(ivs, func(i, j int) bool { return ivs[i].a.Before(ivs[j].a) })
	merged := []iv{ivs[0]}
	for _, v := range ivs[1:] {
		last := &merged[len(merged)-1]
		if !v.a.After(last.b) {
			if v.b.After(last.b) {
				last.b = v.b
			}
			continue
		}
		merged = append(merged, v)
	}
	var active time.Duration
	for _, m := range merged {
		active += m.b.Sub(m.a)
	}
	// A gap is folded when it is long both absolutely and next to the work.
	fold := func(d time.Duration) bool {
		return !linear && d > time.Minute && float64(d) > 0.15*float64(active)
	}
	var spans []wfSpan
	cur := merged[0]
	for _, m := range merged[1:] {
		if g := m.a.Sub(cur.b); fold(g) {
			spans = append(spans, wfSpan{from: cur.a, to: cur.b}, wfSpan{from: cur.b, to: m.a, gap: true})
			cur = m
			continue
		}
		cur.b = m.b
	}
	spans = append(spans, wfSpan{from: cur.a, to: cur.b})
	gaps := 0
	var shown time.Duration
	for _, s := range spans {
		if s.gap {
			gaps++
		} else {
			shown += s.to.Sub(s.from)
		}
	}
	if gaps >= cols { // too narrow to fold anything: fall back to one linear span
		spans = []wfSpan{{from: merged[0].a, to: merged[len(merged)-1].b}}
		gaps, shown = 0, spans[0].to.Sub(spans[0].from)
	}
	free := float64(cols - gaps)
	col := 0.0
	for i := range spans {
		spans[i].col0 = col
		if spans[i].gap {
			spans[i].width = 1
		} else if shown > 0 {
			spans[i].width = free * float64(spans[i].to.Sub(spans[i].from)) / float64(shown)
		}
		col += spans[i].width
	}
	sc.spans = spans
	return sc
}

// at is the (fractional) column of t, clamped to the axis.
func (sc wfScale) at(t time.Time) float64 {
	if len(sc.spans) == 0 {
		return 0
	}
	if !t.After(sc.spans[0].from) {
		return 0
	}
	for _, s := range sc.spans {
		if t.After(s.to) {
			continue
		}
		d := s.to.Sub(s.from)
		if d <= 0 {
			return s.col0
		}
		return s.col0 + s.width*float64(t.Sub(s.from))/float64(d)
	}
	return float64(sc.cols)
}

// gapCols are the columns that stand for a folded idle stretch.
func (sc wfScale) gapCols() map[int]time.Duration {
	out := map[int]time.Duration{}
	for _, s := range sc.spans {
		if s.gap {
			out[int(s.col0)] = s.to.Sub(s.from)
		}
	}
	return out
}

// wfDur prints a duration the way the rest of graphwatch prints waits: two
// units at most, no fractions past the first minute.
func wfDur(sec float64) string {
	d := time.Duration(sec * float64(time.Second))
	switch {
	case d <= 0:
		return "0s"
	case d < 10*time.Second:
		return strconv.FormatFloat(d.Seconds(), 'f', 1, 64) + "s"
	case d < time.Minute:
		return strconv.Itoa(int(d.Seconds())) + "s"
	case d < time.Hour:
		return fmt.Sprintf("%dm%02ds", int(d.Minutes()), int(d.Seconds())%60)
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh%02dm", int(d.Hours()), int(d.Minutes())%60)
	}
	return fmt.Sprintf("%dd%02dh", int(d.Hours())/24, int(d.Hours())%24)
}

func wfSegLook(s apiTimelineSegment) (rune, rgb) {
	switch s.Kind {
	case "queued":
		return '░', wfQueued
	case "human":
		return '▒', wfWait
	}
	if s.RunStatus == "failed" || s.RunStatus == "cancelled" {
		return '█', wfFailed
	}
	if s.Actor == "human" {
		return '█', wfPerson
	}
	return '█', wfAgent
}

// wfStateLook is a row's state word and colour: stepLook over the row's own
// status and work_state and the frontier's held list (held, nil when unread).
// With no work_state, a row nothing blocks counts as ready.
func wfStateLook(n apiTimelineNode, held map[string]string) (string, rgb) {
	lk := stepLook(stepFacts{Type: n.Type, Status: n.Status, WorkState: n.WorkState, HeldWhy: held[n.NodeID],
		Ready: func() bool { return len(n.BlockedBy) == 0 }})
	return lk.Word, lk.Col
}

func wfPut(row []wfCell, x int, s string, col rgb, bold bool) int {
	for _, r := range s {
		if x >= 0 && x < len(row) {
			row[x] = wfCell{r, col, bold}
		}
		x++
	}
	return x
}

// wfPart is one piece of a header line: it is written whole or not at all.
type wfPart struct {
	text string
	col  rgb
	bold bool
}

// wfPutParts writes the parts left to right from x and stops at the first one
// that does not fit in the row whole, so a header narrower than its text loses
// its last parts and never half a word. It returns the column after the last
// part written.
func wfPutParts(row []wfCell, x int, parts ...wfPart) int {
	for _, p := range parts {
		if x+utf8.RuneCountInString(p.text) > len(row) {
			break
		}
		x = wfPut(row, x, p.text, p.col, p.bold)
	}
	return x
}

func wfClip(s string, n int) string {
	if n <= 0 {
		return ""
	}
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	if n == 1 {
		return string(r[:1])
	}
	return string(r[:n-1]) + "…"
}

// wfRowTime is how long a row took on the wall: its first segment to its last.
func (tl apiTimeline) wfRowTime(n apiTimelineNode) float64 {
	if len(n.Segments) == 0 {
		return 0
	}
	return tl.segEnd(n.Segments[len(n.Segments)-1]).Sub(n.Segments[0].From).Seconds()
}

// wfHeaderRows is how many rows renderWaterfall draws above the first node.
const wfHeaderRows = 4

// wfStatCols picks the figure columns that fit beside the bars: the row's
// wall time always, then what it ran, spent and waited as the terminal widens.
func wfStatCols(w int, st *graphStats) []string {
	cols := []string{"wall"}
	if st == nil {
		return cols
	}
	if w >= 96 {
		cols = append(cols, "run", "tokens")
	}
	if w >= 118 {
		cols = append(cols, "wait", "cost")
	}
	if w >= 134 {
		cols = append(cols, "model")
	}
	return cols
}

// wfPutR writes s so that it ends just before column end.
func wfPutR(row []wfCell, end int, s string, col rgb) {
	wfPut(row, end-utf8.RuneCountInString(s), s, col, false)
}

// wfStatValue is one node's text for a figure column.
func wfStatValue(st *graphStats, id, col string) string {
	wait, run, tok, cost, model := st.statCells(id)
	return map[string]string{"wait": wait, "run": run, "tokens": tok, "cost": cost, "model": model}[col]
}

// withoutLease is the timeline with the dispatcher's lease taken out: its row
// is not a step, and the service's own counts (every live node, the lease
// included) lose it too, so the title row never says more nodes than there
// are rows. The seconds in the summary are the service's and are left as sent.
func withoutLease(tl apiTimeline) apiTimeline {
	steps := make([]apiTimelineNode, 0, len(tl.Nodes))
	for _, n := range tl.Nodes {
		if !isLease(n.Key, n.Type, nodeLeaseData{}) {
			steps = append(steps, n)
			continue
		}
		s := &tl.Summary
		s.Nodes = max(s.Nodes-1, 0)
		if n.EndedAt != nil {
			s.Finished = max(s.Finished-1, 0)
		}
		if n.Live {
			s.Live = max(s.Live-1, 0)
		}
		for _, seg := range n.Segments { // started: some segment is not just queued
			if seg.Kind != "queued" {
				s.Started = max(s.Started-1, 0)
				break
			}
		}
	}
	tl.Nodes = steps
	return tl
}

// renderWaterfall draws the timeline into w columns. It returns every row
// (header first); the caller clips to its height and scrolls the node rows.
// held is the frontier's held list by node id (nil when unread). The
// dispatcher's lease, which the hosted service keeps as a node, is not a row.
func renderWaterfall(tl apiTimeline, st *graphStats, held map[string]string, title string, w int, linear bool) [][]wfCell {
	tl = withoutLease(tl)
	if w < 40 {
		w = 40
	}
	blank := func() []wfCell {
		r := make([]wfCell, w)
		for i := range r {
			r[i] = wfCell{r: ' '}
		}
		return r
	}
	keyW := 12
	for _, n := range tl.Nodes {
		if l := utf8.RuneCountInString(n.Key); l > keyW {
			keyW = l
		}
	}
	if keyW > 28 {
		keyW = 28
	}
	if keyW > w/3 {
		keyW = w / 3
	}
	const stateW, colW = 9, 8
	cols := wfStatCols(w, st)
	bar0 := 2 + keyW + 1 + stateW + 1
	barW := w - bar0 - colW*len(cols)
	if barW < 8 {
		barW = 8
	}
	sc := newWfScale(tl, barW, linear)
	gaps := sc.gapCols()

	var rows [][]wfCell
	s := tl.Summary
	// Row 1: what this is and how it stands.
	head := blank()
	x := wfPut(head, 0, wfClip(clean(title), w/3), wfText, true)
	parts := []wfPart{{"  waterfall", wfDim, false}, {fmt.Sprintf("  %d nodes", s.Nodes), wfDim, false},
		{fmt.Sprintf("  %d started", s.Started), wfDim, false}, {fmt.Sprintf("  %d finished", s.Finished), wfDim, false},
		{fmt.Sprintf("  %d live", s.Live), wfDim, false}}
	if tl.Truncated {
		parts = append(parts, wfPart{"  (truncated)", wfWait, false})
	}
	wfPutParts(head, x, parts...)
	rows = append(rows, head)
	// Row 2: where the time went.
	sum := blank()
	x = wfPut(sum, 0, "wall "+wfDur(s.WallSeconds), wfText, false)
	x = wfPut(sum, x, "  critical path "+wfDur(s.CriticalPathSeconds), wfCrit, false)
	x = wfPut(sum, x, "   █ agent "+wfDur(s.AgentSeconds), wfAgent, false)
	x = wfPut(sum, x, "  █", wfPerson, false)
	x = wfPut(sum, x, "▒ person "+wfDur(s.HumanSeconds), wfWait, false)
	x = wfPut(sum, x, "  ░ queued "+wfDur(s.QueuedSeconds), wfQueued, false)
	if len(gaps) > 0 {
		wfPut(sum, x, "  ┊ idle folded", wfDim, false)
	}
	rows = append(rows, sum)
	// Row 3: what it cost, from the service's own totals.
	spent := blank()
	if line := st.totalsLine(); line != "" {
		wfPut(spent, 0, wfClip(line, w), wfText, false)
	} else {
		wfPut(spent, 0, "run time and tokens: not loaded", wfDim, false)
	}
	rows = append(rows, spent)
	// Row 4: the axis, labelled with elapsed time at each end and in the middle.
	axis := blank()
	wfPut(axis, 2, "node", wfDim, false)
	wfPut(axis, 2+keyW+1, "state", wfDim, false)
	for i := 0; i < barW; i++ {
		r := '─'
		if _, ok := gaps[i]; ok {
			r = '┊'
		}
		axis[bar0+i] = wfCell{r, wfDim, false}
	}
	if s.From != nil {
		wfPut(axis, bar0, s.From.Local().Format("15:04"), wfDim, false)
		end := tl.Now
		if s.To != nil {
			end = *s.To
		}
		lbl := end.Local().Format("15:04")
		if end.Sub(*s.From) > 20*time.Hour {
			lbl = end.Local().Format("Jan 2 15:04")
		}
		if l := utf8.RuneCountInString(lbl); barW > l+8 {
			wfPut(axis, bar0+barW-l, lbl, wfDim, false)
		}
	}
	for i, c := range cols {
		wfPutR(axis, bar0+barW+colW*(i+1), c, wfDim)
	}
	rows = append(rows, axis)

	for _, n := range tl.Nodes {
		row := blank()
		mark, keyCol := ' ', wfText
		if n.Critical {
			mark, keyCol = '◆', wfCrit
		}
		row[0] = wfCell{mark, wfCrit, false}
		wfPut(row, 2, wfClip(clean(n.Key), keyW), keyCol, n.Live)
		state, stateCol := wfStateLook(n, held)
		wfPut(row, 2+keyW+1, wfClip(clean(state), stateW), stateCol, false)
		for g := range gaps {
			row[bar0+g] = wfCell{'┊', wfDim, false}
		}
		if len(n.Segments) == 0 {
			note := "not runnable yet"
			if len(n.BlockedBy) > 0 {
				note = "waits on " + clean(strings.Join(n.BlockedBy, ", "))
			}
			wfPut(row, bar0, wfClip(note, barW), wfDim, false)
		}
		for _, seg := range n.Segments {
			r, col := wfSegLook(seg)
			a := int(sc.at(seg.From))
			b := int(sc.at(tl.segEnd(seg)) + 0.999)
			if b <= a { // every segment is at least one cell, or short work vanishes
				b = a + 1
			}
			if b > barW {
				b = barW
			}
			if a >= barW {
				a = barW - 1
			}
			for i := a; i < b; i++ {
				// Work wins a shared cell over waiting, so a short run stays visible.
				if cur := row[bar0+i]; cur.r == '█' && r != '█' {
					continue
				}
				row[bar0+i] = wfCell{r, col, false}
			}
		}
		for i, c := range cols {
			val, col := "", wfDim
			if c == "wall" {
				if t := tl.wfRowTime(n); t > 0 {
					val = wfDur(t)
				}
			} else if val = wfStatValue(st, n.NodeID, c); c == "tokens" || c == "cost" {
				col = wfText
			}
			wfPutR(row, bar0+barW+colW*(i+1), wfClip(val, colW-1), col)
		}
		rows = append(rows, row)
	}
	if len(tl.Nodes) == 0 {
		row := blank()
		wfPut(row, 2, "nothing on the timeline yet", wfDim, false)
		rows = append(rows, row)
	}
	return rows
}

// wfWindow clips rows to h lines: the header stays, the node rows scroll.
// It returns the lines and the scroll it settled on.
func wfWindow(rows [][]wfCell, h, scroll int) ([][]wfCell, int) {
	return wfWindowHead(rows, h, scroll, wfHeaderRows)
}

// wfWindowHead is wfWindow for a pane whose first head rows stay put.
func wfWindowHead(rows [][]wfCell, h, scroll, head int) ([][]wfCell, int) {
	if h <= 0 || len(rows) <= h {
		return rows, 0
	}
	body := rows[head:]
	room := h - head
	if room < 1 {
		return rows[:h], 0
	}
	if scroll > len(body)-room {
		scroll = len(body) - room
	}
	if scroll < 0 {
		scroll = 0
	}
	out := append([][]wfCell{}, rows[:head]...)
	return append(out, body[scroll:scroll+room]...), scroll
}

// wfLines renders rows as lines, with 24-bit colour when color is set.
func wfLines(rows [][]wfCell, color bool) []string {
	out := make([]string, 0, len(rows))
	for _, row := range rows {
		var b strings.Builder
		var last rgb
		var lastBold, have bool
		for _, c := range row {
			if color && c.r != ' ' && (!have || c.col != last || c.bold != lastBold) {
				weight := "22"
				if c.bold {
					weight = "1"
				}
				fmt.Fprintf(&b, "\x1b[%s;38;2;%d;%d;%dm", weight, c.col.r, c.col.g, c.col.b)
				last, lastBold, have = c.col, c.bold, true
			}
			b.WriteRune(c.r)
		}
		line := b.String()
		if color {
			line += "\x1b[0m"
		} else {
			line = strings.TrimRight(line, " ")
		}
		out = append(out, line)
	}
	return out
}

// wfFrame draws rows onto a canvas-sized frame for the diffing screen.
func wfFrame(rows [][]wfCell, w, h int, footer string) string {
	c := newCanvas(w, h)
	for y, row := range rows {
		if y >= h {
			break
		}
		for x, cell := range row {
			if cell.r != ' ' {
				c.put(x, y, string(cell.r), cell.col, cell.bold)
			}
		}
	}
	if footer != "" && h > 0 {
		c.put(0, h-1, wfClip(footer, w), wfDim, false)
	}
	var b strings.Builder
	c.render(&b)
	return b.String()
}
