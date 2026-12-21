package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"sync"
	"time"
)

func init() {
	register("waterfall", "a graph's timeline as a waterfall: one bar per node on a shared time axis; --follow keeps it live", runWaterfall)
	commandFlags["waterfall"] = func(fs *flag.FlagSet) {
		fs.Bool("follow", false, "stay open and redraw as the plan moves (arrows scroll, l linear axis, q quits)")
		fs.Bool("linear", false, "keep idle stretches at their real width instead of folding each to one column")
		fs.Int("interval", 5, "with --follow: seconds between reads")
		fs.Int("width", 0, "columns to draw (default: the terminal's width, or 120 when piped)")
	}
}

// watchPane is --layout waterfall or tree (and w or T in the picker): the
// watch view opens on that pane instead of the graph. "" opens on the graph.
var watchPane string

// watchAuto is --layout auto (the default): the watch view picks layers or
// the tree by the terminal's size until a layout key chooses one.
var watchAuto bool

// watchStatusFile is --status-file: "" writes none.
var watchStatusFile string

func (p *waterfallPane) setOpen(o bool) { p.mu.Lock(); p.open = o; p.mu.Unlock() }

const waterfallUsage = "usage: graphwatch waterfall [--json] [--follow] [--linear] [--interval <s>] [--width <n>] <graph>"

// waterfallPane is the waterfall as a live view: the last timeline read, the
// scroll, and whether it is showing. The watch view and --follow share it.
type waterfallPane struct {
	mu    sync.Mutex
	open  bool
	have  bool
	tl    apiTimeline
	stats *statsBox // run time and tokens per node; nil draws without them
	// held is the frontier's held list by node id: the watch view hands its
	// own; --follow sets readHeld and the pane reads it with the timeline.
	held     func() map[string]string
	readHeld bool
	heldMap  map[string]string
	err      string
	scroll   int
	linear   bool
}

func (p *waterfallPane) isOpen() bool { p.mu.Lock(); defer p.mu.Unlock(); return p.open }

func (p *waterfallPane) set(tl apiTimeline, err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if err != nil {
		p.err = reportMsg(err)
		return
	}
	p.tl, p.have, p.err = tl, true, ""
}

// key handles a keystroke while the pane is showing and says whether it took
// it. w and esc close the pane; q is left for the caller.
func (p *waterfallPane) key(k string, page int) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.open {
		return false
	}
	if page < 1 {
		page = 1
	}
	switch k {
	case "w", "esc":
		p.open = false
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
	case "l":
		p.linear = !p.linear
	default:
		return false
	}
	if p.scroll < 0 {
		p.scroll = 0
	}
	return true
}

// frame is the pane as a full frame for the diffing screen.
func (p *waterfallPane) frame(title string, w, h int, keys string) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	footer := keys
	if p.err != "" {
		footer = "last read failed: " + p.err + "   " + keys
	}
	if !p.have {
		row := make([]wfCell, 0, 24)
		for _, r := range "reading the timeline…" {
			row = append(row, wfCell{r, wfDim, false})
		}
		return wfFrame([][]wfCell{row}, w, h, footer)
	}
	held := p.heldMap
	if p.held != nil {
		held = p.held()
	}
	rows, scroll := wfWindow(renderWaterfall(p.tl, p.stats.get(), held, title, w, p.linear), h-1, p.scroll)
	p.scroll = scroll
	return wfFrame(rows, w, h, footer)
}

// startWaterfall reads the timeline while the pane is open: on every poke and
// on the shared tick. Closed, it reads nothing.
func startWaterfall(ctx context.Context, c *client, graphID string, p *waterfallPane, tick <-chan struct{}) (poke func()) {
	refresh := make(chan struct{}, 1)
	poke = func() {
		select {
		case refresh <- struct{}{}:
		default:
		}
	}
	go func() {
		for {
			if p.isOpen() {
				tl, err := c.timeline(ctx, graphID)
				if ctx.Err() != nil {
					return
				}
				p.set(tl, err)
				if p.readHeld {
					held := heldOnce(ctx, c, graphID)
					p.mu.Lock()
					p.heldMap = held
					p.mu.Unlock()
				}
			}
			select {
			case <-ctx.Done():
				return
			case <-refresh:
			case <-tick:
			}
		}
	}()
	return poke
}

// statsBox holds the last stats read for the panes that draw run time and
// tokens. A nil box, or one never filled, draws the views without figures.
type statsBox struct {
	mu sync.Mutex
	st *graphStats
}

func (b *statsBox) get() *graphStats {
	if b == nil {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.st
}

// startStats reads the stats while want() says a pane that draws them is
// open: on every poke and on the shared tick. A failed read keeps the last one.
func startStats(ctx context.Context, c *client, graphID string, b *statsBox, want func() bool, tick <-chan struct{}) (poke func()) {
	refresh := make(chan struct{}, 1)
	poke = func() {
		select {
		case refresh <- struct{}{}:
		default:
		}
	}
	go func() {
		for {
			if want() {
				if st, err := c.stats(ctx, graphID); err == nil {
					b.mu.Lock()
					b.st = st
					b.mu.Unlock()
				}
			}
			select {
			case <-ctx.Done():
				return
			case <-refresh:
			case <-tick:
			}
		}
	}()
	return poke
}

func runWaterfall(ctx context.Context, env *cliEnv, args []string) int {
	if len(args) != 1 {
		fmt.Fprintln(env.errOut, waterfallUsage)
		return exitUsage
	}
	id, code := resolveGraph(ctx, env, args[0])
	if code != exitOK {
		return code
	}
	flagOn := func(name string) bool { return env.fs.Lookup(name).Value.String() == "true" }
	linear := flagOn("linear")
	width := 0
	fmt.Sscan(env.fs.Lookup("width").Value.String(), &width)
	interval := 5
	fmt.Sscan(env.fs.Lookup("interval").Value.String(), &interval)
	if interval < 1 {
		interval = 1
	}
	if flagOn("follow") {
		if env.json {
			fmt.Fprintln(env.errOut, "graphwatch: --follow draws a live view; it cannot be combined with --json")
			return exitUsage
		}
		if !env.isTTY {
			fmt.Fprintln(env.errOut, "graphwatch: --follow needs a terminal; drop it to print the waterfall once")
			return exitUsage
		}
		return followWaterfall(ctx, env.client, id, args[0], linear, time.Duration(interval)*time.Second)
	}
	tl, err := env.client.timeline(ctx, id)
	if err != nil {
		return reportError(env.errOut, err)
	}
	if env.json {
		if err := renderJSON(env.out, tl); err != nil {
			return reportError(env.errOut, err)
		}
		return exitOK
	}
	if width <= 0 {
		width = 120
		if env.isTTY {
			width, _ = termSize()
		}
	}
	st, err := env.client.stats(ctx, id)
	if err != nil { // the bars are still worth printing without the figures
		fmt.Fprintln(env.errOut, "graphwatch: run time and tokens not loaded:", reportMsg(err))
	}
	held := heldOnce(ctx, env.client, id)
	for _, line := range wfLines(renderWaterfall(tl, st, held, args[0], width, linear), env.useColor()) {
		fmt.Fprintln(env.out, line)
	}
	return exitOK
}

const waterfallKeys = "arrows/jk scroll · l linear axis · q quit"

// followWaterfall is the waterfall alone on the alternate screen, re-read on
// a timer. Read-only: it issues GETs and nothing else.
func followWaterfall(ctx context.Context, c *client, graphID, title string, linear bool, every time.Duration) int {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	p := &waterfallPane{open: true, linear: linear, stats: &statsBox{}, readHeld: true}
	tick := make(chan struct{}, 1)
	statTick := make(chan struct{}, 1)
	go func() {
		t := time.NewTicker(every)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				for _, ch := range []chan struct{}{tick, statTick} {
					select {
					case ch <- struct{}{}:
					default:
					}
				}
			}
		}
	}()
	startWaterfall(ctx, c, graphID, p, tick)
	startStats(ctx, c, graphID, p.stats, func() bool { return true }, statTick)
	var keys <-chan string
	if undo, err := sttyRaw(); err == nil {
		defer undo()
		keys = readKeys(ctx, os.Stdin)
	}
	os.Stdout.WriteString(altOn)
	defer os.Stdout.WriteString(altOff)
	w, h := termSize()
	frameT := time.NewTicker(250 * time.Millisecond)
	defer frameT.Stop()
	winch, stopWinch := resizeSignals()
	defer stopWinch()
	var scr screen
	for {
		select {
		case <-ctx.Done():
			return exitOK
		case <-winch:
			if nw, nh := termSize(); nw != w || nh != h {
				w, h = nw, nh
				scr.reset()
			}
		case k, ok := <-keys:
			if !ok {
				return exitOK
			}
			if k == "q" || k == "ctrl-c" || k == "esc" {
				return exitOK
			}
			if k != "w" { // w closes the pane inside watch; here there is nothing behind it
				p.key(k, h-wfHeaderRows-2)
			}
		case <-frameT.C:
			if nw, nh := termSize(); nw != w || nh != h {
				w, h = nw, nh
				scr.reset()
			}
			frame := tinyFrame(w, h)
			if !tooSmall(w, h) {
				frame = p.frame(title, w, h, waterfallKeys)
			}
			if out := scr.diff(frame); out != "" {
				os.Stdout.WriteString(out)
			}
		}
	}
}
