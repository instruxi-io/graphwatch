// Command graphwatch draws a graph in the terminal and animates it from its
// activity stream (GET /graphs/{id}/stream): nodes are dots whose shading is
// their state, prerequisites sit above what they unblock so the DAG fans out
// downward, and work shows as heat — pulses flow down an edge into a node when
// it starts and out of it when it finishes, and everything cools when idle.
//
//	GRAPH_AUTH_HELPER='node …/enforcer/<v>/bin/enforcer-headers.mjs' go run . --graph <id>
//	GRAPH_API_KEY=… go run . --graph <id>
//	GRAPH_API_KEY=… go run . --demo          # grow a plan and work it
//	go run . --demo --layout mycelium         # offline: a colony grows, no API needed
//	go run . --graph <id> --layout waterfall  # the plan's timeline as bars on one time axis
//	go run . --graph <id> --layout tree       # a git-style graph: branch and merge rails
//
// GRAPH_AUTH_HELPER (preferred) runs a command that prints the auth headers as
// JSON (the Enforcer plugin's OAuth session from /enforcer:login, refreshed as
// it expires) and wins over GRAPH_API_KEY when both are set.
//
// It reads with the ordinary endpoints (/nodes, /edges) and only uses the
// stream as its clock: every event means "refetch", exactly as a browser would.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"math/rand/v2"
)

func main() {
	keepHangup() // before anything subscribes: a second SIGHUP must never kill half way through a restore
	if code, ok := dispatch(os.Args[1:], os.Stdout, os.Stderr); ok {
		os.Exit(code)
	}
	watchMain()
}

// watchFlags holds the bare-flag form's options. They are defined on a flag set
// passed in so a test can list them against the help and the README.
type watchFlags struct {
	base, keyFile, graphID, motion, layout *string
	statusFile                             *string
	demoMode, stay, json, noColor          *bool
	size, workers, fps, limit              *int
	failRate                               *float64
	timeout                                *time.Duration
}

func defineWatchFlags(fs *flag.FlagSet) *watchFlags {
	o := &watchFlags{}
	o.base = fs.String("base", "", "api origin (default: GRAPH_BASE_URL, the plugin's saved base_url, then https://api.instruxi.dev)")
	o.keyFile = fs.String("api-key-file", "", "read the API key from this file (first in the credential order)")
	o.graphID = fs.String("graph", "", "graph id to watch")
	o.demoMode = fs.Bool("demo", false, "create a graph, grow it and work it while watching; with --layout mycelium, an offline demo that needs no API")
	o.size = fs.Int("size", 36, "demo: nodes to plan")
	o.workers = fs.Int("workers", 4, "demo: concurrent harnesses")
	o.failRate = fs.Float64("fail", 0.08, "demo: chance a run fails (and is retried)")
	o.stay = fs.Bool("stay", false, "keep watching after the plan completes")
	o.fps = fs.Int("fps", 15, "frames per second (only changed cells are sent)")
	o.motion = fs.String("motion", "events", "events: motion follows graph events and a quiet graph stops drawing; continuous: running nodes pulse and stream particles every frame")
	o.layout = fs.String("layout", "auto", "auto: layers when the terminal is at least 80x24, the tree below that, following the terminal as it is resized; layers: top-to-bottom layers; mycelium: a radial growth view with roots at the centre; waterfall: the plan's timeline, one bar per node on a shared time axis; tree: a git-style graph, one node per line with branch and merge rails. tab switches layout while watching")
	o.statusFile = fs.String("status-file", "", "write a small JSON summary of what is drawn to this file whenever it changes: {graph, needs_you, running, done, total, state, updated_at}; state is needs_you, running, idle, done or offline")
	fs.BoolVar(&watchReadOnly, "read-only", false, "write nothing: hide the answer keys (a) so the watch view only reads; the needs-you panel (n) still lists")
	fs.BoolVar(&watchNoBell, "no-bell", false, "do not ring the terminal bell when a new item needs you")
	fs.IntVar(&watchCondense, "condense", defaultCondense, "layered view: draw each connected group of at least this many finished nodes as one node (enter opens it, x folds it, X folds every opened group, c toggles); 0 draws every node")
	fs.BoolVar(&noOverlays, "no-overlays", false, "plain header: no epoch, held or work_state counts, review count, recruiting or stream cursor")
	// The table commands' global flags are accepted so a script can pass one set
	// of flags to every form; the watch view says what it does with each.
	o.noColor = fs.Bool("no-color", false, "the watch view needs colour and refuses to draw without it (NO_COLOR is also respected)")
	o.json = fs.Bool("json", false, "table commands only: rejected by the watch view")
	o.limit = fs.Int("limit", 0, "table commands only: rejected by the watch view")
	o.timeout = fs.Duration("timeout", defaultTimeout, "per-request timeout for API calls")
	return o
}

// watchMain is the bare-flag form (--graph, --demo): the default command.
func watchMain() {
	o := defineWatchFlags(flag.CommandLine)
	flag.Usage = func() {
		fmt.Fprintln(os.Stderr, "usage: graphwatch --graph <id> | --demo [flags]   (watch; the default command)")
		fmt.Fprintln(os.Stderr, "       graphwatch <command> [flags]               (graphwatch help lists the commands)")
		fmt.Fprintln(os.Stderr, "\nkeys: arrows/hjkl select a node, enter inspect, n needs-you panel (enter goes to the node),")
		fmt.Fprintln(os.Stderr, "      a answer the selected item or node: choose, note, then a y/N confirm; q/esc quit")
		fmt.Fprintln(os.Stderr, "      enter on a ◆ group opens it, x folds it back, X folds every opened group, c condensing on/off,")
		fmt.Fprintln(os.Stderr, "      layouts switch in place: tab cycles layers, mycelium, waterfall, tree; m mycelium, w waterfall, t tree (again returns)")
		fmt.Fprintln(os.Stderr, "\nflags:")
		flag.PrintDefaults()
	}
	flag.Parse()
	base, keyFile, graphID, demoMode, size, workers := o.base, o.keyFile, o.graphID, o.demoMode, o.size, o.workers
	failRate, stay, fps, motion, layout := o.failRate, o.stay, o.fps, o.motion, o.layout
	if *o.json || *o.limit != 0 {
		fmt.Fprintln(os.Stderr, "graphwatch: --json and --limit apply to the table commands, not the watch view (see graphwatch help)")
		os.Exit(2)
	}
	if *o.timeout <= 0 {
		fmt.Fprintln(os.Stderr, "graphwatch: --timeout must be positive")
		os.Exit(2)
	}
	clientTimeout = *o.timeout
	if *layout != "auto" && *layout != "layers" && *layout != "mycelium" && *layout != "waterfall" && *layout != "tree" {
		fmt.Fprintln(os.Stderr, "graphwatch: --layout must be auto, layers, mycelium, waterfall or tree")
		os.Exit(2)
	}
	if *graphID == "" && !*demoMode && !isTerminal(os.Stdin) {
		runHelp(nil, os.Stderr, os.Stderr)
		os.Exit(exitUsage)
	}
	if msg := watchTermProblem(isTerminal(os.Stdout), *o.noColor || os.Getenv("NO_COLOR") != "", os.Getenv("TERM") == "dumb"); msg != "" {
		fmt.Fprintln(os.Stderr, msg)
		os.Exit(exitUsage)
	}

	// The mycelium demo needs no graph: it works a plan in-process.
	if *demoMode && *layout == "mycelium" {
		ctx, cancel := signal.NotifyContext(context.Background(), stopSignals...)
		defer cancel()
		v := newView()
		v.mycelium = true
		v.continuous = *motion == "continuous"
		runLocalDemo(ctx, v, *workers, *fps, *stay)
		return
	}

	if *graphID == "" && !*demoMode {
		// Bare command: a picker on a terminal, help (exit 2) otherwise.
		if !isTerminal(os.Stdin) {
			runHelp(nil, os.Stderr, os.Stderr)
			os.Exit(exitUsage)
		}
		os.Exit(runPicker(*keyFile, *base, *fps, *motion == "continuous", nil))
	}

	cred, info, err := resolveFromProcess(*keyFile, *base, os.Stderr)
	baseURL := info.base
	if err != nil {
		fmt.Fprintln(os.Stderr, strings.TrimPrefix(err.Error(), "graphwatch: "))
		os.Exit(2)
	}
	ctx, cancel := signal.NotifyContext(context.Background(), stopSignals...)
	defer cancel()
	c := newClient(baseURL, cred)
	c.slowNote = os.Stderr // only until the first read: after that the alternate screen owns the terminal
	v := newView()
	v.continuous = *motion == "continuous"
	watchPane, watchAuto, watchStatusFile = "", *layout == "auto", *o.statusFile
	if *layout == "waterfall" || *layout == "tree" {
		watchPane = *layout
	}
	if v.mycelium = *layout == "mycelium"; v.mycelium {
		fmt.Fprintln(os.Stderr, "graphwatch: mycelium mode")
		v.say("mycelium mode", rgb{90, 210, 170}) // the alt screen hides stderr
	}

	var d *demo
	if *demoMode {
		d = &demo{c: c, size: *size, workers: *workers, failRate: *failRate,
			rng:  rand.New(rand.NewPCG(uint64(time.Now().UnixNano()), 7)),
			logf: func(s string, col rgb) { v.mu.Lock(); v.say(s, col); v.mu.Unlock() }}
		if err := d.create(ctx); err != nil {
			fmt.Fprintln(os.Stderr, "graphwatch:", err)
			os.Exit(1)
		}
		*graphID = d.graphID
	}

	g, err := c.graph(ctx, *graphID)
	if err != nil {
		fmt.Fprintln(os.Stderr, "graphwatch:", err)
		os.Exit(1)
	}
	c.slowNote = nil
	// The keys are read here, not in the loop, so going back to the list hands
	// the picker the same reader: a second reader on stdin would steal keys.
	var keys <-chan string
	undo := func() {}
	if isTerminal(os.Stdin) {
		if u, err := sttyRaw(); err == nil {
			undo, keys = u, readKeys(context.Background(), os.Stdin)
		}
	}
	back := watchLoop(ctx, cancel, c, g, v, d, *fps, *stay, keys, false)
	if back && keys != nil {
		code := runPicker(*keyFile, *base, *fps, *motion == "continuous", keys)
		undo()
		os.Exit(code)
	}
	undo()
	fmt.Printf("graphwatch: %s (%s)\n", g.Slug, *graphID)
}

// watchNeedsRead is what the watch view does with every needs-you read: the
// picture takes the frontier's held list from it (so a step is drawn held
// exactly when the panel lists it), and the header, when there is one, takes
// its held and review counts.
func watchNeedsRead(v *view, ov *overlays) func(inboxRead) {
	return func(r inboxRead) {
		v.setHeld(r.HeldBy)
		if ov != nil {
			ov.needs(r)
		}
	}
}

// watchLoop is the frame loop: read, listen, diff, draw. keys is nil unless the
// picker started the view; then q or Esc ends the loop and it reports back=true
// so the caller returns to the picker instead of exiting.
func watchLoop(ctx context.Context, cancel context.CancelFunc, c *client, g apiGraph, v *view, d *demo, fps int, stay bool, keys <-chan string, picker bool) (back bool) {
	graphID := &g.ID
	stayP, fpsP := &stay, &fps
	v.title = g.Slug
	if g.DependencyEdgeType != "" {
		v.edgeT = g.DependencyEdgeType
	}
	v.mu.Lock()
	v.condenseAt = watchCondense
	v.mu.Unlock()

	// Refetch on every event, coalesced: a burst of events is one read.
	refresh := make(chan struct{}, 1)
	poke := func() {
		select {
		case refresh <- struct{}{}:
		default:
		}
	}
	pace := newPacer()
	graphTick := pace.subscribe()
	var lastRead atomic.Int32 // a readOutcome, for --status-file
	go func() {
		var seen [2]int // last read's node and edge counts: how many pages to send at once
		for {
			if n, e, err := loadGraph(ctx, c, v, *graphID, seen); err == nil {
				seen = [2]int{n, e}
				lastRead.Store(readOK)
			} else if ctx.Err() == nil {
				lastRead.Store(readFailed)
			}
			select {
			case <-ctx.Done():
				return
			case <-refresh:
			case <-graphTick: // a safety net, not the clock
			}
		}
	}()
	var ov *overlays
	ovPoke := func() {}
	if !noOverlays {
		ov = &overlays{}
		v.ov = ov
		ovPoke = startOverlays(ctx, c, *graphID, ov, pace.subscribe())
	}
	// What needs you: the badge, the panel, the bell and the answer flow.
	needs := &needsYou{}
	var ring func()
	if !watchNoBell {
		ring = bellWriter(os.Stdout)
	}
	// The header's held and review counts come from the same read as the
	// badge, so "needs you" and "held" cannot disagree with the panel.
	// The same read gives the picture the frontier's held list, so a held
	// step is drawn held exactly when the panel lists it.
	needsPoke := startNeeds(ctx, c, *graphID, needs, pace.subscribe(), ring, watchNeedsRead(v, ov))
	// The waterfall: w swaps the graph for the timeline. It reads only while open.
	stats := &statsBox{}
	wf := &waterfallPane{open: watchPane == "waterfall", stats: stats, held: v.heldNow}
	tr := &treePane{open: watchPane == "tree"}
	statsPoke := startStats(ctx, c, *graphID, stats, func() bool { return wf.isOpen() || tr.isOpen() }, pace.subscribe())
	wfPoke := startWaterfall(ctx, c, *graphID, wf, pace.subscribe())
	v.insp = newInspector()
	v.ask = newWatchAsker(ctx, c, *graphID, v, needs, func() { poke(); ovPoke(); needsPoke() })
	go c.stream(ctx, *graphID, func(ev sseEvent) {
		pace.frame()
		v.event(ev)
		if ev.Event != ":" {
			poke()
			needsPoke()
			wfPoke()
			statsPoke()
			if ov != nil {
				ov.stream(ev)
				ovPoke()
			}
		}
	}, func(s string) {
		pace.linkStatus(s)
		v.setLink(s)
		if ov != nil {
			ov.link(s)
		}
	})

	// The inspector reads its own keys when no picker feeds them.
	startInspector(ctx, c, *graphID, v, pace.subscribe())
	go pace.run(ctx)
	if keys == nil {
		if undo, err := sttyRaw(); err == nil {
			defer undo()
			keys = readKeys(ctx, os.Stdin)
		}
	}

	var wg sync.WaitGroup
	if d != nil {
		finished := func() bool { _, ok := v.completed(); return ok && d.planned.Load() }
		wg.Add(1)
		go func() { defer wg.Done(); d.plan(ctx) }()
		for i := 0; i < d.workers; i++ {
			wg.Add(1)
			go func(i int) { defer wg.Done(); d.work(ctx, i, finished) }(i + 1)
		}
	}

	// The terminal: alternate screen, no cursor, restored on every exit path
	// (q, Ctrl-C, SIGTERM and the SIGHUP of a closing pane all end the loop).
	os.Stdout.WriteString(altOn)
	restore := func() { os.Stdout.WriteString(altOff) }
	defer restore()

	// What is drawn in auto (the default): the layered picture when it fits,
	// the tree when it does not, following the terminal as it is resized,
	// until a layout key chooses one.
	auto := watchAuto && watchPane == "" && !v.isMycelium()
	var scr screen
	setLayout := func(name string) {
		wf.setOpen(name == "waterfall")
		tr.setOpen(name == "tree")
		switch name {
		case "layers":
			v.setMycelium(false)
		case "mycelium":
			v.setMycelium(true)
		case "waterfall":
			wfPoke()
		}
		statsPoke()
		scr.reset()
	}
	w, h := termSize()
	fit := func() {
		if auto && !tooSmall(w, h) {
			if want := autoLayout(w, h); want != layoutNow(v, wf, tr) {
				setLayout(want)
			}
		}
	}
	fit()
	winch, stopWinch := resizeSignals()
	defer stopWinch()
	resized := func() {
		if nw, nh := termSize(); nw != w || nh != h {
			w, h = nw, nh
			scr.reset()
			fit()
		}
	}
	var status *statusWriter
	if watchStatusFile != "" {
		status = &statusWriter{path: watchStatusFile}
	}
	sizeT := time.NewTicker(time.Second) // the fallback: Windows has no SIGWINCH, and a lost signal heals here
	defer sizeT.Stop()
	frameT := time.NewTicker(time.Second / time.Duration(max(*fpsP, 1)))
	defer frameT.Stop()
	last := time.Now()
loop:
	for {
		select {
		case <-ctx.Done():
			break loop
		case k, ok := <-keys:
			if !ok { // stdin ended (a hung-up terminal): stop reading, keep drawing until told to stop
				keys = nil
				continue
			}
			// Layouts switch in place: tab cycles them; m, w and t go straight
			// to mycelium, the waterfall and the tree (again returns). Any of
			// them is a choice, so auto stops following the size.
			cur := layoutNow(v, wf, tr)
			choose := func(name string) { auto = false; setLayout(name) }
			closePanes := func() { auto = false; wf.setOpen(false); tr.setOpen(false); scr.reset() }
			if cur == "waterfall" || cur == "tree" { // a pane covers the graph: it owns the keys
				switch k {
				case "tab":
					choose(nextLayout(cur))
				case "m":
					choose("mycelium")
				case "w":
					if cur == "waterfall" {
						closePanes()
					} else {
						choose("waterfall")
					}
				case "t":
					if cur == "tree" {
						closePanes()
					} else {
						choose("tree")
					}
				case "esc":
					closePanes()
				case "q", "ctrl-c":
					if leave, b := watchExit(k, picker); leave {
						back = b
						break loop
					}
				default:
					wf.key(k, h-wfHeaderRows-2)
					tr.key(k, h-treeHeaderRows-2)
				}
				continue
			}
			if v.ask.key(k, v.selectedKey()) { // first, so a letter typed into a note stays in the note
				continue
			}
			switch k {
			case "tab":
				choose(nextLayout(cur))
				continue
			case "m":
				choose(map[bool]string{true: "layers", false: "mycelium"}[cur == "mycelium"])
				continue
			case "w":
				choose("waterfall")
				continue
			case "t":
				choose("tree")
				continue
			}
			if v.groupKey(k) {
				continue
			}
			if k != "q" && k != "ctrl-c" && v.insp.key(k) {
				continue
			}
			if v.scrollKey(k) {
				continue
			}
			if leave, b := watchExit(k, picker); leave {
				back = b
				break loop
			}
		case <-winch: // the terminal says its size changed: re-measure now, not at the next tick
			resized()
		case <-sizeT.C:
			resized()
		case now := <-frameT.C:
			dt := now.Sub(last).Seconds()
			last = now
			if out := scr.diff(watchFrame(v, wf, tr, stats.get(), g.Slug, w, h, dt)); out != "" {
				os.Stdout.WriteString(out)
			}
			if status != nil {
				status.write(watchStatus(g.ID, v, needs, lastRead.Load()))
			}
			if at, ok := v.completed(); ok && !*stayP && (d == nil || d.planned.Load()) && time.Since(at) > 6*time.Second {
				break loop
			}
		}
	}
	if status != nil { // the viewer is going: a reader must not take the last state for a live one
		status.write(watchStopped(g.ID, v, needs), true)
	}
	cancel()
	wg.Wait()
	restore()
	return back
}

// Footers of the panes as the watch view draws them.
const (
	waterfallFooter = "tab next layout · w back to the graph · " + waterfallKeys
	treeFooter      = "tab next layout · t back to the graph · arrows/jk scroll · q quit"
)

// watchFrame is one frame of the watch view at w by h: the line asking for
// room when the terminal is under tinyCols by tinyRows, else the open pane
// over the graph, else the graph.
func watchFrame(v *view, wf *waterfallPane, tr *treePane, st *graphStats, slug string, w, h int, dt float64) string {
	if tooSmall(w, h) {
		return tinyFrame(w, h)
	}
	frame := v.frame(w, h, dt) // always advanced, so the graph is current when a pane closes
	switch {
	case wf.isOpen():
		frame = wf.frame(slug, w, h, waterfallFooter)
	case tr.isOpen():
		frame = tr.frame(v, st, slug, w, h, treeFooter)
	}
	return frame
}

// watchExit says whether k leaves the watch view and, if so, whether it goes
// back to the list of graphs. Esc, b and backspace go back even when the view
// was opened with --graph; q goes back only from the picker and otherwise
// quits; Ctrl-C always quits.
func watchExit(k string, picker bool) (leave, back bool) {
	switch k {
	case "esc", "b", "backspace":
		return true, true
	case "q":
		return true, picker
	case "ctrl-c":
		return true, false
	}
	return false, false
}

func envOr(k, d string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return d
}
