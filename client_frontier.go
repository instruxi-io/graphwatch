package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
)

// apiHeld is one entry of the frontier's held list: a node nothing can run
// until a person answers (enforcer-dag rule 5). Why is gate_held (a gate held
// by its decision: decide it again), needs_review or over_cap (answered
// through its review item); a word this client has not heard of is kept.
type apiHeld struct {
	NodeID string `json:"node_id"`
	Key    string `json:"key"`
	Why    string `json:"why"`
}

// apiWaiting is a node that would be on the frontier but for a not_before
// still ahead (the hosted service sends these; Graph Watch Lite does not yet).
type apiWaiting struct {
	NodeID    string `json:"node_id"`
	Key       string `json:"key"`
	NotBefore string `json:"not_before"`
}

// apiFrontier is GET /graphs/{id}/frontier. A list the server did not send
// is nil and its flag false: an absent held list means an older server that
// does not say what a person holds, which is not the same as "nothing held".
type apiFrontier struct {
	Data        []apiNodeFull
	Held        []apiHeld
	Waiting     []apiWaiting
	HeldSent    bool
	WaitingSent bool
}

// frontier reads the frontier once, the request the dispatcher makes
// (frontierRead in the enforcer plugin): no rank, no for=, so every node is
// listed whoever it is assigned to. GET only.
func (c *client) frontier(ctx context.Context, graphID string) (apiFrontier, error) {
	var r struct {
		Data    []apiNodeFull   `json:"data"`
		Held    json.RawMessage `json:"held"`
		Waiting json.RawMessage `json:"waiting"`
	}
	var f apiFrontier
	if err := c.do(ctx, http.MethodGet, "/graphs/"+url.PathEscape(graphID)+"/frontier", nil, &r); err != nil {
		return f, err
	}
	f.Data = r.Data
	if sentList(r.Held) {
		if err := json.Unmarshal(r.Held, &f.Held); err != nil {
			return f, err
		}
		f.HeldSent = true
	}
	if sentList(r.Waiting) {
		if err := json.Unmarshal(r.Waiting, &f.Waiting); err != nil {
			return f, err
		}
		f.WaitingSent = true
	}
	return f, nil
}

// sentList is true for a JSON array, empty or not; absent and null are not sent.
func sentList(b json.RawMessage) bool {
	for _, ch := range b {
		switch ch {
		case ' ', '\t', '\r', '\n':
			continue
		}
		return ch == '['
	}
	return false
}

// frontierMissing says the server has no frontier to give: the route is not
// served (Graph Watch Lite's route_not_supported, a 405) or a bare 404 from a
// server that predates it. The caller has already read the graph's review
// queue, so a 404 here is about the route, not the graph.
func frontierMissing(err error) bool {
	var ae *apiError
	return notServed(err) || (errors.As(err, &ae) && ae.status == http.StatusNotFound)
}

// frontierNotAcyclic says the graph has no frontier because it is not a dag:
// both servers answer 409 graph_not_acyclic to a graph whose mode is "graph"
// (loops allowed), however many edges it has. The graph is fine and its
// review queue and gates can be read; there is just no held list to read.
func frontierNotAcyclic(err error) bool {
	var ae *apiError
	return errors.As(err, &ae) && ae.status == http.StatusConflict &&
		(ae.code == "graph_not_acyclic" || ae.detail == "graph_not_acyclic")
}

// heldMap is a frontier's held list by node id (the reason); nil when the
// server sent no held list.
func heldMap(f apiFrontier) map[string]string {
	if !f.HeldSent {
		return nil
	}
	m := make(map[string]string, len(f.Held))
	for _, h := range f.Held {
		m[h.NodeID] = h.Why
	}
	return m
}

// heldOnce reads the frontier for the drawings that print once (tree,
// waterfall). A server or graph with no frontier draws nothing as held, as
// does a failed read: the picture is still worth printing without it.
func heldOnce(ctx context.Context, c *client, graphID string) map[string]string {
	f, err := c.frontier(ctx, graphID)
	if err != nil {
		return nil
	}
	return heldMap(f)
}
