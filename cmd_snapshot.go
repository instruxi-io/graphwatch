package main

import (
	"context"
	"flag"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// snapshot is one read of a graph as the layered view would draw it on opening,
// for a program that draws it itself. Nothing here decides a state, a layer, a
// place or what is folded: the same view the terminal uses is built and asked.

const snapshotUsage = "usage: graphwatch snapshot <graph> [--json] [--condense n] [--open id,...] [--epoch n]"

func init() {
	register("snapshot", "a graph as the layered view draws it: each step's state, layer and place, the edges, counts and what needs you: snapshot <graph> [--json]", runSnapshot)
	commandFlags["snapshot"] = func(fs *flag.FlagSet) {
		fs.Int("condense", defaultCondense, "fold each connected group of at least this many finished steps into one, as the watch view does; 0 keeps every step")
		fs.String("open", "", "ids of finished steps, or of folded groups, to draw unfolded (comma separated)")
		fs.Int("epoch", 0, "draw an earlier epoch from the runs it kept, on the steps the plan has now; 0 is the current one")
	}
}

type snapshotGraph struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}

type snapshotFold struct {
	Count   int      `json:"count"`
	Members []string `json:"members"`
}

type snapshotNode struct {
	ID    string `json:"id"`
	Key   string `json:"key"` // what the view labels it, and what needs_you names it by
	Title string `json:"title"`
	Kind  string `json:"kind"` // task or gate
	State string `json:"state"`
	Layer int    `json:"layer"` // 0 is the top: nothing drawn above it is required
	Order int    `json:"order"` // left to right within the layer, from 0
	// Folded is nil for a single step.
	Folded *snapshotFold `json:"folded"`
}

// snapshotEdge points the way the picture is drawn, prerequisite to
// dependent: the reverse of a stored requires edge.
type snapshotEdge struct {
	From string `json:"from"`
	To   string `json:"to"`
}

type snapshot struct {
	Graph snapshotGraph `json:"graph"`
	Epoch int           `json:"epoch"` // 0 when the server serves no epochs
	// Current is the plan's epoch now; History says Epoch is an earlier one,
	// drawn from its runs, with nothing in it to answer.
	Current int        `json:"current_epoch"`
	History bool       `json:"history"`
	Epochs  []apiEpoch `json:"epochs"` // newest first
	// Timeline is set for an earlier epoch only: the current one has
	// `waterfall`, which no server serves for another epoch.
	Timeline *snapshotTimeline `json:"timeline,omitempty"`
	Counts   map[string]int    `json:"counts"`
	NeedsYou []inboxEntry      `json:"needs_you"`
	Nodes    []snapshotNode    `json:"nodes"` // by layer, then order
	Edges    []snapshotEdge    `json:"edges"`
}

// snapshotState is a step's state word: the class stepLook gives, with
// needs_review said as review.
func snapshotState(class string) string {
	if class == "needs_review" {
		return "review"
	}
	return class
}

// snapshotCounted are the states always present in counts, at zero too.
// verifying and cancelled are added only when a step is in them.
var snapshotCounted = []string{"done", "running", "ready", "waiting", "failed", "review", "decide", "held", "over_cap"}

type snapshotOptions struct {
	condenseAt int
	open       []string // member or group ids not to fold
	epoch      int      // 0: the current one
}

// takeSnapshot reads the graph once. GETs only.
func takeSnapshot(ctx context.Context, c *client, graphID string, o snapshotOptions) (snapshot, error) {
	var s snapshot
	g, err := c.graph(ctx, graphID)
	if err != nil {
		return s, err
	}
	ns, err := c.nodes(ctx, graphID)
	if err != nil {
		return s, err
	}
	es, err := c.edges(ctx, graphID)
	if err != nil {
		return s, err
	}
	epochs, err := c.epochs(ctx, graphID)
	if err != nil && !notServed(err) && !graphNotFound(err) {
		return s, err
	}

	s.Current = currentEpoch(epochs)
	slices.SortFunc(epochs, func(a, b apiEpoch) int { return b.Epoch - a.Epoch })
	s.Epochs = epochs
	if s.Epochs == nil {
		s.Epochs = []apiEpoch{}
	}
	s.History = o.epoch > 0 && o.epoch != s.Current

	var need inboxRead
	var past map[string]string // step id -> state in the earlier epoch
	if s.History {
		i := slices.IndexFunc(epochs, func(e apiEpoch) bool { return e.Epoch == o.epoch })
		if i < 0 {
			return s, fmt.Errorf("this plan has no epoch %d", o.epoch)
		}
		runs, err := epochRuns(ctx, c, g.ID, o.epoch)
		if err != nil {
			return s, err
		}
		ns, es = asOf(ns, es, epochs[i])
		s.Timeline = epochTimeline(g.ID, epochs[i], ns, runs)
		past = pastStates(ns, runs)
		for i := range ns {
			// What folds is what finished then, not what has finished now.
			ns[i].Status, ns[i].WorkState = past[ns[i].ID], ""
			if ns[i].Status == "not_run" {
				ns[i].Status = "active"
			}
		}
	} else if need, err = collectInbox(ctx, c, graphID); err != nil {
		return s, err
	}

	s.Graph = snapshotGraph{ID: g.ID, Title: g.Name}
	if s.Graph.Title == "" {
		s.Graph.Title = g.Slug
	}
	s.Epoch = s.Current
	if s.History {
		s.Epoch = o.epoch
	}
	s.NeedsYou = need.Entries
	if s.NeedsYou == nil {
		s.NeedsYou = []inboxEntry{}
	}

	v := newView()
	v.use(g, o.condenseAt)
	v.apply(ns, es)
	v.setHeld(need.HeldBy)

	v.mu.Lock()
	defer v.mu.Unlock()
	v.recondense("")
	if len(o.open) > 0 {
		for _, id := range o.open {
			if isGroupID(id) {
				for _, m := range v.cd.comp[id[len(groupPrefix):]] {
					v.opened[m] = true
				}
			}
			v.opened[id] = true
		}
		v.gen++
		v.recondense("")
	}
	rows := v.arrange(layers(v.shown))
	// A loop can leave the view's top row empty; layers here start at 0.
	for len(rows) > 0 && len(rows[0]) == 0 {
		rows = rows[1:]
	}

	s.Counts = map[string]int{}
	if s.History {
		for id := range v.nodes {
			s.Counts[past[id]]++
		}
	} else {
		for _, state := range snapshotCounted {
			s.Counts[state] = 0
		}
		classes, _ := v.classCounts()
		for class, n := range classes {
			s.Counts[snapshotState(class)] += n
		}
	}

	titles := map[string]string{}
	for _, n := range ns {
		titles[n.ID] = n.Title
	}
	s.Nodes, s.Edges = []snapshotNode{}, []snapshotEdge{}
	for layer, row := range rows {
		for i, id := range row {
			g := v.shown[id]
			n := snapshotNode{ID: id, Key: g.key, Title: titles[id], Kind: "task", Layer: layer, Order: i}
			if g.typ == "gate" {
				n.Kind = "gate"
			}
			if n.Title == "" {
				n.Title = g.key
			}
			if g.members > 0 { // drawn as ◆: finished work
				members := v.cd.comp[id[len(groupPrefix):]]
				n.State, n.Folded = "done", &snapshotFold{Count: g.members, Members: members}
			} else if s.History {
				n.State = past[id]
			} else {
				n.State = snapshotState(v.state(g).Class)
			}
			s.Nodes = append(s.Nodes, n)

			pre := slices.Clone(g.prereqs)
			sort.Strings(pre)
			for _, p := range slices.Compact(pre) {
				s.Edges = append(s.Edges, snapshotEdge{From: p, To: id})
			}
		}
	}
	return s, nil
}

func runSnapshot(ctx context.Context, env *cliEnv, args []string) int {
	// --json and --condense are accepted after the graph argument too.
	var pos []string
	condenseAt := env.fs.Lookup("condense").Value.String()
	open := env.fs.Lookup("open").Value.String()
	epoch := env.fs.Lookup("epoch").Value.String()
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case a == "--json" || a == "-json":
			env.json = true
		case (a == "--condense" || a == "-condense") && i+1 < len(args):
			i++
			condenseAt = args[i]
		case (a == "--open" || a == "-open") && i+1 < len(args):
			i++
			open = args[i]
		case (a == "--epoch" || a == "-epoch") && i+1 < len(args):
			i++
			epoch = args[i]
		default:
			pos = append(pos, a)
		}
	}
	at, err := strconv.Atoi(condenseAt)
	n, epochErr := strconv.Atoi(epoch)
	if len(pos) != 1 || err != nil || at < 0 || epochErr != nil || n < 0 {
		fmt.Fprintln(env.errOut, snapshotUsage)
		return exitUsage
	}
	if env.limit != 0 {
		fmt.Fprintln(env.errOut, "graphwatch: snapshot is the whole graph and takes no --limit")
		return exitUsage
	}
	o := snapshotOptions{condenseAt: at, epoch: n}
	if open != "" {
		o.open = strings.Split(open, ",")
	}
	s, err := takeSnapshot(ctx, env.client, pos[0], o)
	if err != nil {
		if graphNotFound(err) {
			fmt.Fprintf(env.errOut, "graphwatch: no graph %s\n", pos[0])
			return exitRuntime
		}
		return reportError(env.errOut, err)
	}
	if env.json {
		if err := renderJSON(env.out, s); err != nil {
			return reportError(env.errOut, err)
		}
		return exitOK
	}
	rows := make([][]string, len(s.Nodes))
	for i, n := range s.Nodes {
		rows[i] = []string{strconv.Itoa(n.Layer), strconv.Itoa(n.Order), clean(n.State), clean(n.Key)}
	}
	env.table([]string{"LAYER", "ORDER", "STATE", "STEP"}, rows)
	fmt.Fprintf(env.out, "\nneeds you: %d\n", len(s.NeedsYou))
	return exitOK
}
