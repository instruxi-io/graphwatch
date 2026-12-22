package main

import (
	"context"
	"encoding/json"
	"net/url"
	"slices"
	"strconv"
	"time"
)

// An earlier epoch is not served as a graph: no server keeps a step's state,
// the plan's shape or its questions as they were. What it keeps is its runs, so
// that is what is drawn: the steps the plan has now, each as its last run of
// that epoch left it, or not_run.

type epochRun struct {
	NodeID    string     `json:"node_id"`
	Attempt   int        `json:"attempt"`
	Status    string     `json:"status"`
	Verdict   string     `json:"verdict"`
	Runner    string     `json:"runner"`
	StartedAt time.Time  `json:"started_at"`
	EndedAt   *time.Time `json:"ended_at"`
	Data      struct {
		Runner string `json:"runner"`
	} `json:"data"`
}

type snapshotTimelineNode struct {
	NodeID   string               `json:"node_id"`
	Key      string               `json:"key"`
	Title    string               `json:"title"`
	Type     string               `json:"type"`
	Segments []apiTimelineSegment `json:"segments"`
}

// snapshotTimeline is the part of the timeline's shape the runs can fill.
type snapshotTimeline struct {
	GraphID string                 `json:"graph_id"`
	Epoch   int                    `json:"epoch"`
	Now     time.Time              `json:"now"` // the epoch's end
	Nodes   []snapshotTimelineNode `json:"nodes"`
}

// runPages bounds a server that ignores offset.
const runPages = 250

// epochRuns is every run of one epoch of a graph. GETs only.
func epochRuns(ctx context.Context, c *client, graphID string, epoch int) ([]epochRun, error) {
	var all []epochRun
	for i := 0; i < runPages; i++ {
		p, _, err := c.query(ctx, "runs", url.Values{"graph_id": {graphID}, "epoch": {strconv.Itoa(epoch)},
			"limit": {"200"}, "offset": {strconv.Itoa(len(all))}})
		if err != nil {
			return nil, err
		}
		for _, raw := range p.Items {
			var r epochRun
			if err := json.Unmarshal(raw, &r); err != nil {
				return nil, err
			}
			all = append(all, r)
		}
		if len(p.Items) == 0 || len(all) >= p.Total {
			break
		}
	}
	slices.SortStableFunc(all, func(a, b epochRun) int { return a.StartedAt.Compare(b.StartedAt) })
	return all, nil
}

// asOf leaves out the steps added after the epoch had ended.
func asOf(ns []apiNode, es []apiEdge, e apiEpoch) ([]apiNode, []apiEdge) {
	var end time.Time
	if e.EndedAt != nil {
		end, _ = time.Parse(time.RFC3339, *e.EndedAt)
	}
	kept := map[string]bool{}
	var nodes []apiNode
	for _, n := range ns {
		if end.IsZero() || !n.CreatedAt.After(end) {
			kept[n.ID] = true
			nodes = append(nodes, n)
		}
	}
	var edges []apiEdge
	for _, x := range es {
		if kept[x.FromNodeID] && kept[x.ToNodeID] {
			edges = append(edges, x)
		}
	}
	return nodes, edges
}

// pastStates is each step as its highest attempt of the epoch ended.
func pastStates(ns []apiNode, runs []epochRun) map[string]string {
	last := map[string]epochRun{}
	for _, r := range runs {
		if old, ok := last[r.NodeID]; !ok || r.Attempt >= old.Attempt {
			last[r.NodeID] = r
		}
	}
	out := map[string]string{}
	for _, n := range ns {
		r, ran := last[n.ID]
		switch {
		case !ran:
			out[n.ID] = "not_run"
		case r.Status == "succeeded" && r.Verdict != "rejected":
			out[n.ID] = "done"
		case r.Status == "cancelled" || r.Status == "running": // the reset ended it
			out[n.ID] = "cancelled"
		default:
			out[n.ID] = "failed"
		}
	}
	return out
}

func epochTimeline(graphID string, e apiEpoch, ns []apiNode, runs []epochRun) *snapshotTimeline {
	t := &snapshotTimeline{GraphID: graphID, Epoch: e.Epoch, Nodes: []snapshotTimelineNode{}}
	if e.EndedAt != nil {
		t.Now, _ = time.Parse(time.RFC3339, *e.EndedAt)
	}
	byNode := map[string][]apiTimelineSegment{}
	var order []string
	for _, r := range runs {
		to := r.EndedAt
		if to == nil {
			end := t.Now
			to = &end
		}
		s := apiTimelineSegment{Kind: "work", Actor: "agent", RunStatus: r.Status, From: r.StartedAt, To: to,
			Seconds: max(0, to.Sub(r.StartedAt).Seconds())}
		if r.Runner == "person" || r.Data.Runner == "person" {
			s.Actor = "human"
		}
		if _, ok := byNode[r.NodeID]; !ok {
			order = append(order, r.NodeID)
		}
		byNode[r.NodeID] = append(byNode[r.NodeID], s)
		if to.After(t.Now) {
			t.Now = *to
		}
	}
	info := map[string]apiNode{}
	for _, n := range ns {
		info[n.ID] = n
	}
	for _, id := range order {
		n, ok := info[id]
		if !ok || isLease(n.Key, n.Type, n.Data) {
			continue
		}
		t.Nodes = append(t.Nodes, snapshotTimelineNode{NodeID: id, Key: n.Key, Title: n.Title, Type: n.Type, Segments: byNode[id]})
	}
	return t
}
