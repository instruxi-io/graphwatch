package main

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
)

// apiUsage is a node's token rollup. Every total is nil, not 0, when no run
// reported usage: "not reported" must never be drawn as zero.
type apiUsage struct {
	RunsReporting    int                      `json:"runs_reporting"`
	RunsWithoutUsage int                      `json:"runs_without_usage"`
	Input            *int64                   `json:"input_tokens"`
	Output           *int64                   `json:"output_tokens"`
	CacheRead        *int64                   `json:"cache_read_input_tokens"`
	CacheWrite       *int64                   `json:"cache_creation_input_tokens"`
	Cost             *float64                 `json:"cost_usd"`
	ByModel          map[string]apiModelUsage `json:"by_model"`
}

type apiModelUsage struct {
	Runs   int   `json:"runs"`
	Input  int64 `json:"input_tokens"`
	Output int64 `json:"output_tokens"`
}

type apiNodeStat struct {
	NodeID      string    `json:"node_id"`
	Key         string    `json:"key"`
	WaitSeconds *float64  `json:"wait_seconds"`
	RunSeconds  *float64  `json:"run_seconds"`
	Usage       *apiUsage `json:"usage"`
}

type apiGraphTotals struct {
	apiUsage
	WaitSecondsTotal *float64 `json:"wait_seconds_total"`
	RunSecondsTotal  *float64 `json:"run_seconds_total"`
}

// graphStats is GET /graphs/{id}/stats, every page: what each node waited,
// ran and spent, and the graph's totals. The views draw it; they do not add
// it up themselves, so a total here is the service's.
type graphStats struct {
	byID   map[string]apiNodeStat
	totals apiGraphTotals
}

func (c *client) stats(ctx context.Context, graphID string) (*graphStats, error) {
	out := &graphStats{byID: map[string]apiNodeStat{}}
	g := pageGuard{path: "/graphs/" + graphID + "/stats"}
	for off := 0; ; off += 200 {
		var r struct {
			Data struct {
				Nodes  []apiNodeStat  `json:"nodes"`
				Total  int            `json:"total"`
				Totals apiGraphTotals `json:"totals"`
			} `json:"data"`
		}
		path := "/graphs/" + url.PathEscape(graphID) + "/stats?limit=200&offset=" + strconv.Itoa(off)
		if err := c.do(ctx, http.MethodGet, path, nil, &r); err != nil {
			return nil, err
		}
		first := ""
		if len(r.Data.Nodes) > 0 {
			first = r.Data.Nodes[0].NodeID
		}
		if err := g.check(first, ""); err != nil {
			return nil, err
		}
		for _, n := range r.Data.Nodes {
			out.byID[n.NodeID] = n
		}
		out.totals = r.Data.Totals
		if len(r.Data.Nodes) < 200 || len(out.byID) >= r.Data.Total {
			return out, nil
		}
	}
}

// tokens is every token a rollup counted: fresh input, output, and both
// cache directions. ok is false when nothing was reported.
func (u *apiUsage) tokens() (n int64, ok bool) {
	if u == nil {
		return 0, false
	}
	for _, p := range []*int64{u.Input, u.Output, u.CacheRead, u.CacheWrite} {
		if p != nil {
			n, ok = n+*p, true
		}
	}
	return n, ok
}

// model is the short name of the model that did most of a node's runs.
func (u *apiUsage) model() string {
	if u == nil || len(u.ByModel) == 0 {
		return ""
	}
	names := make([]string, 0, len(u.ByModel))
	for m := range u.ByModel {
		names = append(names, m)
	}
	sort.Slice(names, func(i, j int) bool {
		a, b := u.ByModel[names[i]], u.ByModel[names[j]]
		if a.Runs != b.Runs {
			return a.Runs > b.Runs
		}
		return names[i] < names[j]
	})
	short := names[0]
	for _, fam := range []string{"opus", "sonnet", "haiku", "fable", "mythos"} {
		if strings.Contains(short, fam) {
			short = fam
			break
		}
	}
	if len(names) > 1 {
		short += "+" + strconv.Itoa(len(names)-1)
	}
	return short
}

// fmtTokens prints a token count in three significant figures: 950, 12.3k, 4.36M.
func fmtTokens(n int64) string {
	switch {
	case n < 1000:
		return strconv.FormatInt(n, 10)
	case n < 1_000_000:
		return trim3(float64(n)/1e3) + "k"
	case n < 1_000_000_000:
		return trim3(float64(n)/1e6) + "M"
	}
	return trim3(float64(n)/1e9) + "B"
}

func trim3(f float64) string {
	switch {
	case f >= 100:
		return strconv.FormatFloat(f, 'f', 0, 64)
	case f >= 10:
		return strconv.FormatFloat(f, 'f', 1, 64)
	}
	return strconv.FormatFloat(f, 'f', 2, 64)
}

func fmtCost(c float64) string {
	if c >= 100 {
		return fmt.Sprintf("$%.0f", c)
	}
	return fmt.Sprintf("$%.2f", c)
}

// statCells is one node's figures as text, "" where the service has none.
// A node with runs that reported no usage reads "n/r" (not reported), never 0.
func (s *graphStats) statCells(id string) (wait, run, tok, cost, model string) {
	if s == nil {
		return
	}
	n, ok := s.byID[id]
	if !ok {
		return
	}
	if n.WaitSeconds != nil {
		wait = wfDur(*n.WaitSeconds)
	}
	if n.RunSeconds != nil {
		run = wfDur(*n.RunSeconds)
	}
	if n.Usage != nil {
		if t, ok := n.Usage.tokens(); ok {
			tok = fmtTokens(t)
		} else if n.Usage.RunsWithoutUsage > 0 {
			tok = "n/r"
		}
		if n.Usage.Cost != nil {
			cost = fmtCost(*n.Usage.Cost)
		}
		model = n.Usage.model()
	}
	return
}

// totalsLine is the graph's totals as one phrase for a view's header.
func (s *graphStats) totalsLine() string {
	if s == nil {
		return ""
	}
	var parts []string
	t := s.totals
	if t.RunSecondsTotal != nil {
		parts = append(parts, "ran "+wfDur(*t.RunSecondsTotal))
	}
	if t.WaitSecondsTotal != nil {
		parts = append(parts, "waited "+wfDur(*t.WaitSecondsTotal))
	}
	if n, ok := t.tokens(); ok {
		tok := "tokens " + fmtTokens(n)
		if t.Output != nil {
			tok += " (out " + fmtTokens(*t.Output) + ")"
		}
		parts = append(parts, tok)
	} else {
		parts = append(parts, "tokens not reported")
	}
	if t.Cost != nil {
		parts = append(parts, fmtCost(*t.Cost))
	}
	if t.RunsWithoutUsage > 0 {
		parts = append(parts, fmt.Sprintf("%d run(s) reported no usage, so totals are a floor", t.RunsWithoutUsage))
	}
	return strings.Join(parts, "  ")
}
