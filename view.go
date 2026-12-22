package main

import (
	"encoding/json"
	"fmt"
	"math"
	"math/rand/v2"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
)

// Heat is how busy something is right now. An event sets it to 1 and it cools
// with this time constant; a running node never cools below a pulse.
const cool = 2.2 // seconds

type viewNode struct {
	x, y     float64 // animated cell position
	placed   bool
	heat     float64
	phase    float64
	lastEmit time.Time
	flared   bool    // the finale wave has reached it
	grow     float64 // mycelium: how far its hyphae have been revealed, 0..1
	doneRank int     // mycelium: completion order (0 = done before we watched); older is dimmer
}

// particle is a pulse of work travelling down an edge, prerequisite to
// dependent: into a node when it starts, out of it when it finishes.
type particle struct {
	from, to string
	t, speed float64
	heat     float64
}

type tick struct {
	at   time.Time
	text string
	col  rgb
}

type view struct {
	mu      sync.Mutex
	title   string
	edgeT   string
	nodes   map[string]*gnode
	vis     map[string]*viewNode
	byKey   map[string]string
	parts   []particle
	ticker  []tick
	link    string // live | polling | reconnecting | connecting
	seq     int64
	events  int
	arrived int
	finale  time.Time
	prevX   map[string]float64
	runNode map[string]string // run id -> node key, learned from run.started
	rng     *rand.Rand
	started time.Time
	// continuous keeps running nodes pulsing and streaming particles every
	// frame. Off (the default), motion follows events and a quiet graph
	// settles to a static frame, which the screen then sends nothing for.
	continuous bool
	clock      func() time.Time // time.Now; tests advance it per frame
	// mycelium switches the layout from layers to the radial growth view.
	mycelium bool
	topo     int // bumped by apply; keys the cached mycelium layout
	mycKey   [3]int
	myc      myc
	grown    *grown // the hyphae, grown once per mycKey
	// rows is the layered view's layer order, computed once per topo. Re-run
	// every frame, seeded from the frame before, the barycenter sweeps on a
	// big graph never reach a fixed point: on a 255-node plan ~100 nodes
	// cycled between three orders for good, so the view never stopped
	// gliding and the terminal never stopped repainting.
	rows     [][]string
	rowsTopo int
	// Condensing (condense.go): shown is the graph the layered view draws,
	// rebuilt when gen moves (apply, the group keys) or the setting does.
	condenseAt  int
	condenseOff bool
	opened      map[string]bool // members of groups the user opened
	cd          condensed
	shown       map[string]*gnode
	gen         int
	built       int
	builtAt     int
	shownSig    string
	shownTopo   int
	// loaded is set by the first whole read; until then load is drawn.
	loaded  bool
	load    loadState
	topoSig string // nodes and dependency edges; topo moves only when it does
	doneSeq int
	insp    *inspector // the node inspector; nil draws nothing
	ov      *overlays  // plan-level header; nil keeps the plain header
	ask     *asker     // needs-you badge, panel and answer flow; nil draws nothing
	// Scrolling the layered view when the graph is deeper than the screen.
	// pin is the layer held a third of the way down, or -1 to follow the
	// busiest layer. lastFocus, lastRows and lastPage are what the previous
	// frame drew, so a scroll key moves from what is on screen.
	pin       int
	lastSel   string
	lastFocus int
	lastRows  int
	lastPage  int
	lastGap   int
	cam       camera // pan and zoom; the zero value is the automatic layout
	clipped   bool   // this frame's layout overflows its band
	// held is the frontier's held list by node id (the reason), from the
	// needs-you read; nil until one is read or when the server sends none.
	held map[string]string
	// lease is the dispatcher's lease as last read (look.go); hasLease says
	// whether the plan has one at all.
	lease    *leaseHolder
	hasLease bool
}

func newView() *view {
	return &view{nodes: map[string]*gnode{}, vis: map[string]*viewNode{}, byKey: map[string]string{},
		prevX: map[string]float64{}, opened: map[string]bool{}, runNode: map[string]string{}, link: "connecting", edgeT: "requires",
		rng: rand.New(rand.NewPCG(1, 2)), started: time.Now(), clock: time.Now, pin: -1}
}

func (v *view) setLink(s string) { v.mu.Lock(); v.link = s; v.mu.Unlock() }

func (v *view) completed() (time.Time, bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.finale, !v.finale.IsZero()
}

// use takes from the graph what the layered view draws it by.
func (v *view) use(g apiGraph, condenseAt int) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.title = g.Slug
	if g.DependencyEdgeType != "" {
		v.edgeT = g.DependencyEdgeType
	}
	v.condenseAt = condenseAt
}

// arrange is the layered view's rows, top to bottom, each left to right. They
// are worked out once per shape of the shown graph. The caller holds v.mu.
func (v *view) arrange(depth map[string]int) [][]string {
	if v.rows == nil || v.rowsTopo != v.shownTopo {
		v.rows, v.rowsTopo = order(v.shown, depth, v.prevX), v.shownTopo
	}
	return v.rows
}

// classCounts is how many steps are in each state, counted over the real
// nodes (a condensed group is many done nodes), and whether any ready or
// waiting among them was worked out here. The caller holds v.mu.
func (v *view) classCounts() (counts map[string]int, derived bool) {
	counts = map[string]int{}
	for _, g := range v.nodes {
		st := v.state(g)
		counts[st.Class]++
		derived = derived || st.Derived
	}
	return counts, derived
}

// apply replaces the graph with a fresh read, turning every status change
// since the last one into heat and particles.
func (v *view) apply(ns []apiNode, es []apiEdge) {
	v.mu.Lock()
	defer v.mu.Unlock()
	next := make(map[string]*gnode, len(ns))
	v.lease, v.hasLease = nil, false
	for _, n := range ns {
		if isLease(n.Key, n.Type, n.Data) { // bookkeeping, not a step: the header names its holder
			v.lease, v.hasLease = n.Data.Dispatcher, true
			continue
		}
		g := &gnode{id: n.ID, key: n.Key, status: n.Status, typ: n.Type, work: n.WorkState}
		if old, ok := v.nodes[n.ID]; ok {
			g.created = old.created
		} else {
			v.arrived++
			g.created = v.arrived
		}
		next[n.ID] = g
	}
	for _, e := range es {
		if e.Type != v.edgeT {
			continue
		}
		dep, pre := next[e.FromNodeID], next[e.ToNodeID]
		if dep == nil || pre == nil {
			continue
		}
		dep.prereqs = append(dep.prereqs, pre.id)
		pre.children = append(pre.children, dep.id)
	}
	old := v.nodes
	if sig := topoSignature(next); sig != v.topoSig {
		v.topoSig = sig
		v.topo++
	}
	v.nodes = next
	v.byKey = map[string]string{}
	for id, g := range next {
		v.byKey[g.key] = id
		vn, ok := v.vis[id]
		if !ok {
			vn = &viewNode{heat: 1, grow: 1, phase: v.rng.Float64() * 2 * math.Pi}
			v.vis[id] = vn
		}
		if o, ok := old[id]; ok && o.status != g.status {
			v.transition(g, o.status)
		}
	}
	for id := range v.vis {
		if _, ok := next[id]; !ok && !isGroupID(id) {
			delete(v.vis, id)
		}
	}
	v.gen++ // statuses or edges may have moved a node into or out of a group
	// A plan that completed and then grew is not complete any more: the
	// graph.completed event was true when it was sent, and new work undid it.
	if !v.finale.IsZero() {
		for _, g := range next {
			if g.status != "done" && g.status != "cancelled" {
				v.finale = time.Time{}
				for _, vn := range v.vis {
					vn.flared = false
				}
				break
			}
		}
	}
}

func (v *view) transition(g *gnode, from string) {
	vn := v.vis[g.id]
	vn.heat = 1
	switch g.status {
	case "running":
		for _, p := range g.prereqs {
			v.parts = append(v.parts, particle{from: p, to: g.id, speed: 0.9 + v.rng.Float64()*0.5, heat: 1})
		}
	case "done":
		vn.grow = 0 // mycelium: the hyphae are revealed once, in growth order
		v.doneSeq++
		vn.doneRank = v.doneSeq
		for _, c := range g.children {
			v.parts = append(v.parts, particle{from: g.id, to: c, speed: 0.7 + v.rng.Float64()*0.4, heat: 0.95})
		}
	}
}

// event records one stream frame: the ticker, the link state, and a jolt of
// heat on the node it names when the frame says which one.
func (v *view) event(ev sseEvent) {
	v.mu.Lock()
	defer v.mu.Unlock()
	switch ev.Event {
	case ":":
		return
	case "ready":
		var d struct{ Listener string }
		_ = json.Unmarshal(ev.Data, &d)
		v.link = d.Listener
		return
	case "closed", "reset":
		v.say(ev.Event+" "+string(ev.Data), rgb{250, 200, 80})
		return
	}
	var row streamRow
	if json.Unmarshal(ev.Data, &row) != nil {
		return
	}
	v.events++
	v.seq = max(v.seq, row.Seq)
	name := ""
	id := ""
	if row.ResourceID != nil {
		if _, ok := v.nodes[*row.ResourceID]; ok {
			id = *row.ResourceID
		}
	}
	for _, k := range []string{"node_id"} {
		if s := row.Metadata[k]; s != "" {
			if _, ok := v.nodes[s]; ok {
				id = s
			}
		}
	}
	for _, k := range []string{"node", "key"} {
		if s := row.Metadata[k]; s != "" {
			if nid, ok := v.byKey[s]; ok {
				id = nid
			}
			name = s
		}
	}
	if v.insp != nil && id != "" {
		v.insp.notify(id) // the hook point: every event for a node refetches its panel
	}
	// A run row names its node only on run.started; remember it, so the
	// finish can say what finished.
	if row.ResourceID != nil && strings.HasPrefix(row.Verb, "run.") {
		if name != "" {
			v.runNode[*row.ResourceID] = name
		} else if k, ok := v.runNode[*row.ResourceID]; ok {
			name = k
			if nid, ok := v.byKey[k]; ok && id == "" {
				id = nid
			}
		}
	}
	if id != "" {
		v.vis[id].heat = max(v.vis[id].heat, 0.8)
		name = v.nodes[id].key
	}
	if row.Verb == "run.judged" && row.Metadata["state"] == "skipped" {
		return // judgment is off: heat, but not worth a ticker line
	}
	col := rgb{150, 160, 190}
	switch {
	case strings.HasPrefix(row.Verb, "run.started"):
		col = rgb{252, 186, 30}
	case row.Verb == "run.finished" && row.Metadata["status"] == "failed":
		col = rgb{240, 80, 64}
	case row.Verb == "run.finished":
		col = rgb{90, 210, 170}
	case row.Verb == "graph.completed":
		col = rgb{255, 250, 190}
		v.finale = v.clock()
	case strings.HasPrefix(row.Verb, "observation."):
		col = rgb{170, 140, 250}
	}
	text := row.Verb
	if name != "" {
		text += "  " + name
	}
	if s := row.Metadata["status"]; s != "" {
		text += "  " + s
	}
	v.say(text, col)
}

func (v *view) say(text string, col rgb) {
	v.ticker = append(v.ticker, tick{at: v.clock(), text: text, col: col})
	if len(v.ticker) > 8 {
		v.ticker = v.ticker[len(v.ticker)-8:]
	}
}

// setHeld records the frontier's held list (node id to reason); nil when the
// server sent none, so nothing is drawn as held.
func (v *view) setHeld(held map[string]string) {
	v.mu.Lock()
	v.held = held
	v.mu.Unlock()
}

// heldNow is the held list as last read, for the waterfall pane.
func (v *view) heldNow() map[string]string {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.held
}

// state is how g is drawn: stepLook over what the server said about it.
func (v *view) state(g *gnode) stepState {
	return stepLook(stepFacts{Type: g.typ, Status: g.status, WorkState: g.work, HeldWhy: v.held[g.id],
		Ready: func() bool { return v.ready(g) }})
}

// marked says whether g carries the held marker ⟨ ⟩ and the panel's HELD
// line: it waits on a person or a verdict. It reads the class stepLook gives,
// so the frontier's held entry (a gate held by its decision, a step over its
// cap) marks as the statuses verifying and needs_review do, and the marker
// agrees with the glyph, the word and the count. The caller holds v.mu.
func (v *view) marked(g *gnode) bool {
	switch v.state(g).Class {
	case "held", "over_cap", "needs_review", "verifying":
		return true
	}
	return false
}

func (v *view) ready(g *gnode) bool {
	for _, p := range g.prereqs {
		if q := v.node(p); q != nil && q.status != "done" && q.status != "cancelled" {
			return false
		}
	}
	return true
}

// look is a node's glyph and colour: the shading of the dot IS the state.
// What the state is comes from stepLook; this adds the heat and the spinner.
func (v *view) look(g *gnode, vn *viewNode, now float64) (string, rgb, bool) {
	h := vn.heat
	if g.members > 0 { // a condensed group of finished work: enter opens it
		return "◆", rgb{64, 196, 160}.mix(thermal(0.75+0.25*h), h*0.85), true
	}
	st := v.state(g)
	switch st.Class {
	case "done":
		return st.Glyph, st.Col.mix(thermal(0.75+0.25*h), h*0.85), h > 0.5
	case "running":
		// One step a second, every spinner on the same beat, so a plan with
		// many running nodes repaints once a second rather than on as many
		// frames as it has spinners.
		rate, phase := 1.0, 0.0
		if v.continuous {
			rate, phase = 7, vn.phase
		}
		spin := []string{"◐", "◓", "◑", "◒"}[int(now*rate+phase)%4]
		return spin, thermal(0.58 + 0.42*h), true
	case "failed":
		return st.Glyph, st.Col.mix(rgb{255, 230, 200}, h*0.6), true
	case "ready":
		return st.Glyph, st.Col.mix(thermal(0.9), h*0.6), false
	case "waiting":
		if v.mycelium {
			return "∙", rgb{78, 84, 104}.mix(thermal(0.8), h*0.7), false // a faint spore
		}
		return st.Glyph, st.Col.mix(thermal(0.8), h*0.7), false
	}
	// Held for a person, or between hands (review, decide, held, over cap,
	// verifying, cancelled): static (not animated), so it never repaints.
	return st.Glyph, st.Col, needsWord(st)
}

// label is the name drawn under a step: its key, and for a step a person acts
// on the word that says so (decide, held, over cap), kept when space is short.
func label(key string, st stepState, room int) string {
	if !needsWord(st) {
		return key
	}
	word := " " + st.Word
	k := []rune(key)
	if keep := room - len([]rune(word)); keep < len(k) {
		if keep < 1 {
			return st.Word
		}
		k = append(k[:max(keep-1, 0)], '…')
	}
	return string(k) + word
}

// edgeLook colours an edge by what it is carrying.
func (v *view) edgeLook(from, to *gnode) (rgb, float64, int) {
	switch {
	case to.status == "running":
		return thermal(0.5), 0.5, 1 // work being fed in: solid and warm
	case from.status == "done" && to.status == "done":
		return rgb{40, 100, 90}, 0.2, 2 // settled: cool and dotted
	case from.status == "done":
		return rgb{120, 126, 150}, 0.3, 2 // released, waiting to be taken
	}
	return rgb{58, 60, 78}, 0.1, 3
}

func bezier(x0, y0, x1, y1, t float64) (float64, float64) {
	dy := y1 - y0
	c1x, c1y, c2x, c2y := x0, y0+dy*0.5, x1, y1-dy*0.5
	u := 1 - t
	x := u*u*u*x0 + 3*u*u*t*c1x + 3*u*t*t*c2x + t*t*t*x1
	y := u*u*u*y0 + 3*u*u*t*c1y + 3*u*t*t*c2y + t*t*t*y1
	return x, y
}

// frame advances the animation by dt and draws it at w×h cells.
func (v *view) frame(w, h int, dt float64) string {
	v.mu.Lock()
	defer v.mu.Unlock()
	wall := v.clock()
	now := wall.Sub(v.started).Seconds()
	c := newCanvas(w, h)
	v.recondense(v.selected())

	depth := layers(v.shown)
	var pl placement
	if v.mycelium {
		// The layout depends only on the graph and the screen size, so it is
		// computed when either changes and is the same object every frame.
		if key := [3]int{v.topo, w, h}; v.myc.x == nil || key != v.mycKey {
			v.myc, v.mycKey = mycelium(v.shown, depth, w, 4, h-6), key
			pl = placement{x: v.myc.x, y: v.myc.y, slot: v.myc.slot}
			v.grown = grow(v.shown, depth, pl, w, 3, h-5)
		}
		pl = placement{x: v.myc.x, y: v.myc.y, slot: v.myc.slot}
	} else {
		rows := v.arrange(depth)
		focus := 0
		for d, row := range rows {
			busy := false
			for _, id := range row {
				if c := v.state(v.shown[id]).Class; c == "running" || c == "ready" || c == "decide" {
					busy = true
				}
			}
			if busy {
				focus = d
				break
			}
		}
		// A new selection scrolls to its layer, so the arrow keys (and a
		// mouse wheel, which terminals send as arrows on this screen) reach
		// nodes below the bottom edge.
		sel := v.selected()
		moved := sel != "" && sel != v.lastSel
		if moved {
			for d, row := range rows {
				if slices.Contains(row, sel) {
					v.pin = d
				}
			}
			v.lastSel, v.cam.panY = sel, 0
		}
		if v.pin >= 0 {
			v.pin = min(v.pin, max(len(rows)-1, 0))
			focus = v.pin
		}
		pl = placeCam(rows, w, 4, h-6, focus, v.cam)
		// Zoomed in past the screen's width, a selection off the side pans
		// the view to it too.
		if x, ok := pl.x[sel]; moved && ok && (x < 3 || x > float64(w-3)) {
			v.cam.panX += int(x) - w/2
			pl = placeCam(rows, w, 4, h-6, focus, v.cam)
		}
		v.lastFocus, v.lastRows, v.lastGap = focus, len(rows), pl.rowGap
		v.lastPage = max(1, (h-10)/max(pl.rowGap, 1)-1)
		v.clipped = false
		for id, y := range pl.y {
			if y < 4 || y > float64(h-6) || pl.x[id] < 0 || pl.x[id] > float64(w) {
				v.clipped = true
				break
			}
		}
		for id, x := range pl.x {
			v.prevX[id] = x
		}
	}

	// Animate: glide to target, cool down, keep running nodes pulsing and
	// feeding particles down their incoming edges.
	glide := 1 - math.Exp(-dt*5)
	// Draw in a fixed order: overlapping labels and tied edge dots are won by
	// whoever draws last, and map order changes every frame.
	ids := make([]string, 0, len(v.shown))
	for id := range v.shown {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		g := v.shown[id]
		vn := v.vis[id]
		tx, ty := pl.x[id], pl.y[id]
		if !vn.placed {
			vn.x, vn.y = tx, ty
			for _, p := range g.prereqs { // born out of its prerequisite
				if pv := v.vis[p]; pv != nil && pv.placed {
					vn.x, vn.y = pv.x, pv.y
					break
				}
			}
			vn.placed = true
		}
		vn.x += (tx - vn.x) * glide
		vn.y += (ty - vn.y) * glide
		if v.mycelium { // the hyphae were grown to the target: sit on their ends
			vn.x, vn.y = tx, ty
		}
		vn.heat *= math.Exp(-dt / cool)
		vn.grow = min(1, vn.grow+dt/revealSeconds)
		if g.status == "running" && !v.continuous {
			vn.heat = max(vn.heat, 0.55) // a steady glow; transitions still flare it
		}
		if g.status == "running" && v.continuous {
			vn.heat = max(vn.heat, 0.45+0.2*math.Sin(now*4+vn.phase))
			if len(g.prereqs) > 0 && wall.Sub(vn.lastEmit) > 700*time.Millisecond {
				vn.lastEmit = wall
				p := g.prereqs[v.rng.IntN(len(g.prereqs))]
				v.parts = append(v.parts, particle{from: p, to: id, speed: 0.6 + v.rng.Float64()*0.3, heat: 0.7})
			}
		}
		if !v.finale.IsZero() && !vn.flared && wall.Sub(v.finale) > time.Duration(depth[id])*140*time.Millisecond {
			vn.flared, vn.heat = true, 1
			for _, ch := range g.children {
				v.parts = append(v.parts, particle{from: id, to: ch, speed: 1.4, heat: 1})
			}
		}
	}

	px := func(id string) (float64, float64) {
		vn := v.vis[id]
		return vn.x*2 + 1, vn.y*4 + 2
	}

	if v.mycelium {
		v.drawGrowth(c, ids, now)
	}
	// Edges: prerequisite above, dependent below.
	for _, id := range ids {
		if v.mycelium {
			break
		}
		g := v.shown[id]
		for _, p := range g.prereqs {
			x0, y0 := px(p)
			x1, y1 := px(id)
			if pl.rowGap >= 3 {
				y0, y1 = y0+6, y1-3 // below the label, into the top of the dot
			} else {
				y0, y1 = y0+2, y1-2 // zoomed out: no label row to clear
			}
			col, pri, stride := v.edgeLook(v.shown[p], g)
			n := int(math.Hypot(x1-x0, y1-y0)*1.4) + 2
			for i := 0; i <= n; i++ {
				if i%stride != 0 {
					continue
				}
				x, y := bezier(x0, y0, x1, y1, float64(i)/float64(n))
				c.dot(int(x+0.5), int(y+0.5), col, pri)
			}
		}
	}

	// Particles, each with a short cooling trail.
	live := v.parts[:0]
	for _, pt := range v.parts {
		pt.t += pt.speed * dt
		// Members of a closed group are drawn as the group.
		from, to := v.drawnAs(pt.from), v.drawnAs(pt.to)
		if pt.t >= 1 || from == to || v.vis[from] == nil || v.vis[to] == nil {
			if pt.t >= 1 {
				if vn := v.vis[to]; vn != nil {
					vn.heat = max(vn.heat, pt.heat*0.6)
				}
			}
			continue
		}
		x0, y0 := px(from)
		x1, y1 := px(to)
		var path []int32
		if v.mycelium {
			path = v.grown.path[[2]string{pt.from, pt.to}]
		} else {
			y0, y1 = y0+6, y1-3
		}
		for k := 0; k < 5; k++ {
			t := pt.t - float64(k)*0.035
			if t < 0 {
				break
			}
			var x, y float64
			if v.mycelium {
				if len(path) == 0 {
					break
				}
				q := path[min(len(path)-1, int(t*float64(len(path))))]
				x, y = float64(q&0xffff), float64(q>>16)
			} else {
				x, y = bezier(x0, y0, x1, y1, t)
			}
			heat := pt.heat * (1 - float64(k)*0.18)
			c.dot(int(x+0.5), int(y+0.5), thermal(heat), 1+heat)
		}
		live = append(live, pt)
	}
	v.parts = live

	// Halos, then the dots themselves and their labels.
	for _, id := range ids {
		vn := v.vis[id]
		if vn.heat < 0.12 || v.mycelium {
			continue
		}
		cx, cy := px(id)
		r := 3 + vn.heat*3.5
		col := thermal(vn.heat * 0.85).scale(0.35 + 0.65*vn.heat)
		for a := 0; a < 20; a++ {
			th := float64(a) / 20 * 2 * math.Pi
			c.dot(int(cx+r*math.Cos(th)+0.5), int(cy+r*0.9*math.Sin(th)+0.5), col, vn.heat*0.9)
		}
	}
	// A step a person acts on is labelled after the rest, so a neighbour's dot
	// or name never covers its word (decide, held, over cap).
	var urgent []func()
	for _, id := range ids {
		g := v.shown[id]
		vn := v.vis[id]
		glyph, col, bold := v.look(g, vn, now)
		cx, cy := int(vn.x+0.5), int(vn.y+0.5)
		c.put(cx, cy, glyph, col, bold)
		labelCol := rgb{120, 126, 146}.mix(col, 0.35+0.5*vn.heat)
		var st stepState
		if g.members == 0 {
			st = v.state(g)
		}
		switch {
		case (!v.mycelium || pl.slot[id] >= 4) && (v.mycelium || pl.rowGap >= 2):
			room := min(pl.slot[id], 18)
			draw := func() { c.putCentered(cx, cy+1, label(g.key, st, room), room, labelCol, vn.heat > 0.6) }
			if needsWord(st) {
				urgent = append(urgent, draw)
			} else {
				draw()
			}
		case needsWord(st) && (v.mycelium || pl.rowGap >= 2):
			// Too cramped for names, but a step a person acts on still says
			// so: its word alone.
			urgent = append(urgent, func() { c.putCentered(cx, cy+1, st.Word, len(st.Word), labelCol, true) })
		}
	}
	for _, draw := range urgent {
		draw()
	}
	counts, derived := v.classCounts()

	if v.clipped {
		c.clearRows(0, 3)
		c.clearRows(h-4, h)
	}

	// Chrome: title, link state and counts on top; the event ticker below.
	dim := rgb{110, 116, 136}
	in := chromeIn{title: v.title, link: v.link, seq: v.seq, events: v.events}
	if v.ask != nil {
		if items, ok := v.ask.needs.snapshot(); ok {
			in.badge, in.badgeHot = fmt.Sprintf("needs you: %d", len(items)), len(items) > 0
		}
	}
	// Who serves the plan, from the dispatcher's lease: between the title and
	// the right-hand side, given up before the title is cut.
	if v.loaded || len(v.nodes) > 0 {
		in.disp = dispatcherText(v.lease, wall)
	}
	for _, p := range chromeRow(w, in) {
		switch p.kind {
		case chromeBrand:
			c.put(p.x, 0, p.text, thermal(0.85), true)
		case chromeTitle:
			c.put(p.x, 0, p.text, rgb{210, 214, 228}, true)
		case chromeDisp:
			c.put(p.x, 0, p.text, dim, false)
		case chromeLink:
			linkCol := rgb{90, 210, 170}
			if v.link != "live" {
				linkCol = rgb{250, 190, 60}
			}
			c.put(p.x, 0, p.text, linkCol, false)
		case chromeBadge:
			col := rgb{120, 126, 146}
			if in.badgeHot {
				col = rgb{250, 190, 60}
			}
			c.put(p.x, 0, p.text, col, in.badgeHot)
		}
	}
	x := 1
	plain := v.ov == nil
	if !plain {
		line := headerLine(v.ov.snapshot(), w-2)
		c.put(1, 1, line, rgb{200, 206, 222}, false)
	}
	if plain {
		type part struct {
			text string
			col  rgb
			zero bool
		}
		var parts []part
		width := 0
		for _, s := range stateLegend {
			if !s.always && counts[s.Class] == 0 {
				continue
			}
			col := s.Col
			switch s.Class {
			case "running":
				col = thermal(0.8)
			case "waiting":
				col = rgb{120, 126, 146}
			}
			p := part{fmt.Sprintf("%s %d %s", s.Glyph, counts[s.Class], s.Label), col, counts[s.Class] == 0}
			parts = append(parts, p)
			width += len([]rune(p.text)) + 3
		}
		// Too wide for the screen: the zeros go first, so a step a person
		// acts on is never the count that is cut off.
		dropZeros := 1+width-3 > w
		for _, p := range parts {
			if dropZeros && p.zero {
				continue
			}
			c.put(x, 1, p.text, p.col, false)
			x += len([]rune(p.text)) + 3
		}
	}
	if derived {
		c.put(1, 2, derivedNote, dim, false)
	}
	if !v.finale.IsZero() {
		c.putCentered(w/2, 2, "✦ plan complete ✦", w, thermal(0.9+0.1*math.Sin(now*6)), true)
	}
	for i, t := range v.ticker[max(0, len(v.ticker)-4):] {
		row := h - 4 + i
		age := wall.Sub(t.at).Seconds()
		fade := clamp01(1 - age/12)
		c.put(2, row, t.at.Format("15:04:05"), dim.scale(0.5+0.5*fade), false)
		c.put(12, row, t.text, rgb{70, 72, 90}.mix(t.col, 0.3+0.7*fade), age < 1.5)
	}

	v.drawLoad(c, w, h, now)
	v.drawInspector(c, w, h, ids)
	v.drawAsk(c, w, h)

	var b strings.Builder
	c.render(&b)
	return b.String()
}

// revealSeconds is how long a newly done node takes to reveal its hyphae.
const revealSeconds = 1.5

// topoSignature names the nodes and dependency edges, so a refresh that only
// changed statuses keeps the grown hyphae.
func topoSignature(nodes map[string]*gnode) string {
	ids := make([]string, 0, len(nodes))
	for id := range nodes {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	var b strings.Builder
	for _, id := range ids {
		b.WriteString(id)
		pre := append([]string(nil), nodes[id].prereqs...)
		sort.Strings(pre)
		for _, p := range pre {
			b.WriteByte('<')
			b.WriteString(p)
		}
		b.WriteByte('\n')
	}
	return b.String()
}

// Hypha colours: mature mycelium is tan to brown; the primary filaments
// between nodes are the palest, laterals and germ tubes darker.
var (
	hyphaPrimary = rgb{222, 190, 142}
	hyphaLateral = rgb{176, 140, 100}
	hyphaGerm    = rgb{150, 114, 82}
	hyphaTip     = rgb{255, 242, 210}
)

// drawGrowth reveals the cached hyphae. A done node shows all of its own
// (dimmer the longer ago it finished), after playing them back in growth
// order once when it has just finished; a running node advances a few bright
// tips on the shared one-second beat; anything else shows none. Nothing here
// allocates or draws randomly, so a settled graph draws the same frame.
func (v *view) drawGrowth(c *canvas, ids []string, now float64) {
	if v.grown == nil {
		return
	}
	for _, id := range ids {
		ds := v.grown.owner[id]
		if len(ds) == 0 {
			continue
		}
		g, vn := v.nodes[id], v.vis[id]
		last := v.grown.maxStep[id]
		reveal, bright, running := last, 1.0, false
		switch g.status {
		case "done":
			if vn.grow < 1 {
				reveal = int(vn.grow * float64(last))
			}
			if vn.doneRank > 0 {
				bright = 1 - 0.09*float64(min(v.doneSeq-vn.doneRank, 4))
			} else {
				bright = 0.6
			}
		case "cancelled":
			bright = 0.3
		case "running":
			running = true
			reveal = last * (int(now)%5 + 1) / 8
		default:
			continue
		}
		for _, d := range ds {
			s := int(d.step)
			if s > reveal {
				break // dots are in step order
			}
			col := hyphaPrimary
			switch d.kind {
			case kindLateral:
				col = hyphaLateral
			case kindGerm:
				col = hyphaGerm
			}
			k := bright * math.Pow(0.86, float64(d.gen))
			pri := k
			switch {
			case running && s > reveal-4:
				col, pri = thermal(0.95), 2
			case running:
				col = thermal(0.62).scale(0.7)
			case reveal < last && s > reveal-5:
				col, pri = hyphaTip, 2
			case g.status == "cancelled":
				col = rgb{120, 120, 128}.scale(k)
			default:
				col = col.scale(k)
			}
			c.dot(int(d.x), int(d.y), col, pri)
		}
	}
}

// selected is the inspector's selection, or "" without one.
func (v *view) selected() string {
	if v.insp == nil {
		return ""
	}
	v.insp.mu.Lock()
	defer v.insp.mu.Unlock()
	return v.insp.sel
}

// scrollKey moves the layered view for page, pan and zoom keys and reports
// whether k was one. The view stays where it is put until the selection moves
// or `f` returns it to following the busiest layer.
func (v *view) scrollKey(k string) bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.mycelium {
		return false // the radial view always fits the screen
	}
	last := max(v.lastRows-1, 0)
	gap := max(v.lastGap, 1)
	if v.cam.gap > 0 && !v.cam.fit {
		gap = v.cam.gap // keys between frames each count
	}
	hz := v.cam.hz
	if hz <= 0 {
		hz = 1
	}
	switch k {
	case "pgdown", " ":
		v.pin, v.cam.panY = min(v.lastFocus+v.lastPage, last), 0
	case "pgup":
		v.pin, v.cam.panY = max(v.lastFocus-v.lastPage, 0), 0
	case "end", "G":
		v.pin, v.cam.panY = last, 0
	case "home", "g":
		v.pin, v.cam.panY = 0, 0
	case "f":
		v.pin, v.cam = -1, camera{}
	case "ctrl-up":
		v.cam.panY -= 3
	case "ctrl-down":
		v.cam.panY += 3
	case "ctrl-left":
		v.cam.panX -= 8
	case "ctrl-right":
		v.cam.panX += 8
	case "shift-up", "+", "=":
		v.cam.fit, v.cam.gap, v.cam.hz = false, min(gap+1, 12), min(hz*1.25, 4)
	case "shift-down", "-", "_":
		if gap <= 1 {
			v.cam.fit = true // below one row a layer: squeeze the rest in
		} else {
			v.cam.gap = gap - 1
		}
		v.cam.hz = max(hz/1.25, 0.3)
	case "shift-right":
		v.cam.hz = min(hz*1.25, 4)
	case "shift-left":
		v.cam.hz = max(hz/1.25, 0.3)
	case "0":
		// Fit: every layer on screen at once, labels dropped if they must be.
		v.pin, v.cam = 0, camera{fit: true}
	default:
		return false
	}
	return true
}
