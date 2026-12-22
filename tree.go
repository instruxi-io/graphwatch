package main

import (
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// The tree layout: the plan as a git-style graph, one node per line, read top
// to bottom. A node that others wait on owns a rail that runs down to the
// last of them; a dependent's line joins every rail it waits on, the way a
// merge commit joins its parents. Nodes that unblock exactly the same work
// share one rail, so a fan-in reads as one branch.

// treeMaxLanes caps the rails drawn side by side. A rail past the cap is
// not drawn; its dependents say how many of their prerequisites are hidden.
const treeMaxLanes = 12

// treeHeaderRows is how many rows renderTree draws above the first step.
const treeHeaderRows = 4

// treeStatCols are the figure columns drawn after a node's state.
var treeStatCols = []string{"run", "wait", "tokens", "cost", "model"}

var treeLaneCols = []rgb{
	{64, 196, 160}, {120, 170, 250}, {250, 190, 60}, {206, 140, 250},
	{240, 112, 80}, {110, 200, 240}, {180, 210, 90}, {240, 130, 190},
}

type treeRail struct {
	members    []string // the nodes whose dependents this rail carries
	deps       map[string]bool
	start, end int // row of its first member, row of its last dependent
	lane       int // -1: not drawn (no lane was free)
}

type treeLine struct {
	id   string // "" for a step header
	step int
	done int // header: finished nodes in the step
	n    int // header: nodes in the step
}

// treeBox picks the box-drawing rune for a rail cell from the sides it touches.
func treeBox(up, down, left, right bool) rune {
	switch {
	case up && down && left && right:
		return '┼'
	case up && down && right:
		return '├'
	case up && down && left:
		return '┤'
	case up && left && right:
		return '┴'
	case down && left && right:
		return '┬'
	case up && right:
		return '╰'
	case up && left:
		return '╯'
	case up || down:
		return '│'
	case left || right:
		return '─'
	}
	return ' '
}

// treeHead is what the tree's first row says beside the counts: who holds
// the plan ("" leaves it out).
type treeHead struct {
	title, dispatcher string
}

// renderTree draws nodes as a git-style graph into w columns. look is how a
// node is drawn (the view's stepLook). It returns every row (the header rows
// first); the caller clips and scrolls.
func renderTree(nodes map[string]*gnode, look func(*gnode) stepState, st *graphStats, hd treeHead, w int) [][]wfCell {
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
	depth := layers(nodes)
	steps := order(nodes, depth, nil)

	// Lines, top to bottom: a header per step, then its nodes.
	var lines []treeLine
	rowOf := map[string]int{}
	doneAll := 0
	for s, ids := range steps {
		if len(ids) == 0 {
			continue
		}
		done := 0
		for _, id := range ids {
			if finished(nodes[id].status) {
				done++
			}
		}
		doneAll += done
		lines = append(lines, treeLine{step: s, done: done, n: len(ids)})
		for _, id := range ids {
			rowOf[id] = len(lines)
			lines = append(lines, treeLine{id: id, step: s})
		}
	}

	// Rails: one per distinct set of dependents.
	bySig := map[string]*treeRail{}
	var rails []*treeRail
	railOf := map[string]*treeRail{}
	for _, ln := range lines {
		if ln.id == "" {
			continue
		}
		var deps []string
		for _, d := range nodes[ln.id].children {
			if _, ok := rowOf[d]; ok {
				deps = append(deps, d)
			}
		}
		if len(deps) == 0 {
			continue
		}
		sort.Strings(deps)
		sig := strings.Join(deps, "|")
		r := bySig[sig]
		if r == nil {
			r = &treeRail{deps: map[string]bool{}, start: rowOf[ln.id], lane: -1}
			for _, d := range deps {
				r.deps[d] = true
				r.end = max(r.end, rowOf[d])
			}
			bySig[sig] = r
			rails = append(rails, r)
		}
		r.members = append(r.members, ln.id)
		railOf[ln.id] = r
	}

	// Lanes, in start order. A rail that starts on the row another ends on
	// takes that lane, so a chain is one straight line.
	maxLanes := min(treeMaxLanes, max(2, (w-36)/2))
	laneEnd := make([]int, maxLanes)
	for i := range laneEnd {
		laneEnd[i] = -1
	}
	used := 0
	for _, r := range rails { // already in start order: built walking the lines
		lane := -1
		for i := 0; i < maxLanes; i++ {
			if laneEnd[i] == r.start {
				lane = i
				break
			}
		}
		if lane < 0 {
			for i := 0; i < maxLanes; i++ {
				if laneEnd[i] < r.start {
					lane = i
					break
				}
			}
		}
		if lane < 0 {
			continue
		}
		r.lane, laneEnd[lane] = lane, r.end
		used = max(used, lane+1)
	}
	// active[row] is the rail on each lane at that row.
	activeAt := func(row int) []*treeRail {
		a := make([]*treeRail, maxLanes)
		for _, r := range rails {
			if r.lane >= 0 && r.start <= row && row <= r.end {
				// Two rails can share a lane on the row one hands over to the
				// other; the one arriving from above wins the cell above the dot.
				if a[r.lane] == nil || r.start < a[r.lane].start {
					a[r.lane] = r
				}
			}
		}
		return a
	}
	// A node sits on its own rail; a leaf sits where a rail it waits on ends,
	// or on the first empty lane.
	colOf := func(id string, row int, active []*treeRail) int {
		if r := railOf[id]; r != nil && r.lane >= 0 {
			return r.lane
		}
		for l, r := range active {
			if r != nil && r.deps[id] && r.end == row {
				return l
			}
		}
		for l, r := range active {
			if r == nil {
				return l
			}
		}
		return maxLanes
	}
	for _, ln := range lines { // a leaf on a spare lane still needs its column drawn
		if ln.id != "" {
			used = max(used, min(colOf(ln.id, rowOf[ln.id], activeAt(rowOf[ln.id])), maxLanes)+1)
		}
	}
	gutter := 2*used + 1
	keyW := 12
	for id := range nodes {
		keyW = max(keyW, utf8.RuneCountInString(nodes[id].key))
	}
	keyW = min(keyW, max(12, w-gutter-12))
	// Figures sit in fixed columns right of the state, as many as fit.
	const stateW, colW = 9, 8
	stat0 := gutter + keyW + 2 + stateW
	var cols []string
	if st != nil {
		for i, c := range treeStatCols {
			if stat0+colW*(i+1) <= w {
				cols = append(cols, c)
			}
		}
	}

	looks := make(map[string]stepState, len(rowOf))
	derived := false
	for id := range rowOf {
		looks[id] = look(nodes[id])
		derived = derived || looks[id].Derived
	}
	var out [][]wfCell
	head := blank()
	x := wfPut(head, 0, wfClip(clean(hd.title), w/3), wfText, true)
	parts := []wfPart{{"  tree", wfDim, false}, {fmt.Sprintf("  %d nodes", len(rowOf)), wfDim, false},
		{fmt.Sprintf("  %d done", doneAll), wfDim, false}, {fmt.Sprintf("  %d steps", len(steps)), wfDim, false}}
	if hd.dispatcher != "" {
		parts = append(parts, wfPart{"  " + hd.dispatcher, wfDim, false})
	}
	if derived {
		parts = append(parts, wfPart{"  · " + derivedNote, wfDim, false})
	}
	wfPutParts(head, x, parts...)
	out = append(out, head)
	spent := blank()
	if line := st.totalsLine(); line != "" {
		wfPut(spent, 0, wfClip(line, w), wfText, false)
	} else {
		wfPut(spent, 0, "run time and tokens: not loaded", wfDim, false)
	}
	out = append(out, spent)
	legend := blank()
	x = 0
	inUse := map[string]bool{}
	for _, l := range looks {
		inUse[l.Class] = true
	}
	for _, s := range stateLegend {
		if !s.always && !inUse[s.Class] {
			continue
		}
		word := s.Label
		if s.Class == "needs_review" {
			word = "review"
		}
		x = wfPut(legend, x, s.Glyph+" "+word+"  ", s.Col, false)
	}
	wfPut(legend, x+1, "a line down from a node runs to everything that waits on it", wfDim, false)
	out = append(out, legend)
	titles := blank()
	wfPut(titles, gutter, "node", wfDim, false)
	wfPut(titles, gutter+keyW+2, "state", wfDim, false)
	for i, c := range cols {
		wfPutR(titles, stat0+colW*(i+1), c, wfDim)
	}
	out = append(out, titles)

	laneCol := func(l int) rgb { return treeLaneCols[l%len(treeLaneCols)] }
	for row, ln := range lines {
		cells := blank()
		active := activeAt(row)
		if ln.id == "" {
			for l, r := range active {
				if r != nil && r.start < row && row < r.end {
					cells[2*l] = wfCell{'│', laneCol(l), false}
				}
			}
			wfPut(cells, gutter, fmt.Sprintf("step %d · %d/%d done", ln.step+1, ln.done, ln.n), wfDim, false)
			out = append(out, cells)
			continue
		}
		n := nodes[ln.id]
		c := colOf(ln.id, row, active)
		type side struct {
			up, down, left, right bool
			col                   rgb
		}
		sides := make([]side, used+1)
		gapCol := make([]rgb, used+1) // the filler cell right of lane l
		gapOn := make([]bool, used+1)
		hidden := 0
		for _, p := range n.prereqs {
			if r := railOf[p]; r != nil && r.lane < 0 {
				hidden++
			}
		}
		for l, r := range active {
			if r == nil || l > used {
				continue
			}
			if r == railOf[ln.id] || l == c {
				continue // the node's own rail, or a rail ending straight into the dot
			}
			s := &sides[l]
			s.col = laneCol(l)
			if !r.deps[ln.id] {
				if r.start < row {
					s.up, s.down = true, true
				}
				continue
			}
			s.up, s.down = true, r.end > row
			lo, hi := l, c
			if l > c {
				lo, hi = c, l
				s.left = true
			} else {
				s.right = true
			}
			for k := lo; k < hi && k <= used; k++ {
				gapOn[k], gapCol[k] = true, laneCol(l)
				if k > lo {
					sides[k].left, sides[k].right = true, true
					if !sides[k].up {
						sides[k].col = laneCol(l)
					}
				}
			}
		}
		for l := 0; l <= used && 2*l < w; l++ {
			if r := treeBox(sides[l].up, sides[l].down, sides[l].left, sides[l].right); l != c && r != ' ' {
				cells[2*l] = wfCell{r, sides[l].col, false}
			}
			if gapOn[l] && 2*l+1 < w {
				cells[2*l+1] = wfCell{'─', gapCol[l], false}
			}
		}
		lk := looks[ln.id]
		dot, dotCol, state := []rune(lk.Glyph)[0], lk.Col, lk.Word
		if 2*c < w {
			cells[2*c] = wfCell{dot, dotCol, n.status == "running"}
		}
		x := wfPut(cells, gutter, wfClip(clean(n.key), keyW), wfText, n.status == "running")
		x = max(x, gutter+keyW) + 2
		wfPut(cells, x, state, dotCol, false)
		for i, c := range cols {
			col := wfDim
			if c == "tokens" || c == "cost" {
				col = wfText
			}
			wfPutR(cells, stat0+colW*(i+1), wfClip(wfStatValue(st, ln.id, c), colW-1), col)
		}
		if hidden > 0 {
			wfPut(cells, stat0+colW*len(cols)+2, fmt.Sprintf("+%d not drawn", hidden), wfDim, false)
		}
		out = append(out, cells)
	}
	if len(rowOf) == 0 {
		row := blank()
		wfPut(row, 2, "no nodes yet", wfDim, false)
		out = append(out, row)
	}
	return out
}

// treePane is the tree layout as a scrolling pane of the watch view.
type treePane struct {
	mu     sync.Mutex
	open   bool
	scroll int
}

func (p *treePane) isOpen() bool   { p.mu.Lock(); defer p.mu.Unlock(); return p.open }
func (p *treePane) setOpen(o bool) { p.mu.Lock(); p.open = o; p.mu.Unlock() }

// key scrolls the pane and says whether it took the key.
func (p *treePane) key(k string, page int) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.open {
		return false
	}
	page = max(page, 1)
	switch k {
	case "up", "k":
		p.scroll--
	case "down", "j":
		p.scroll++
	case "pgup":
		p.scroll -= page
	case "pgdown", " ":
		p.scroll += page
	case "home", "g":
		p.scroll = 0
	case "end", "G":
		p.scroll = 1 << 30
	default:
		return false
	}
	p.scroll = max(p.scroll, 0)
	return true
}

// treeRows draws the view's current nodes as the tree layout. It reads every
// node, not the condensed ones: a folded group would hide the branches.
func (v *view) treeRows(st *graphStats, title string, w int, now time.Time) [][]wfCell {
	v.mu.Lock()
	defer v.mu.Unlock()
	return renderTree(v.nodes, v.state, st, treeHead{title: title, dispatcher: dispatcherText(v.lease, now)}, w)
}

func (p *treePane) frame(v *view, st *graphStats, title string, w, h int, keys string) string {
	rows := v.treeRows(st, title, w, time.Now())
	p.mu.Lock()
	defer p.mu.Unlock()
	win, scroll := wfWindowHead(rows, h-1, p.scroll, treeHeaderRows)
	p.scroll = scroll
	return wfFrame(win, w, h, keys)
}
