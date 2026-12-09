package main

import (
	"context"
	"net/http"
	"net/url"
	"time"
)

// apiTimelineSegment is one stretch of a row. Kind is the service's word:
// queued (runnable, nobody on it), work (one run) or human (waiting on a
// person). To is nil while the segment is still open: it runs to Now.
type apiTimelineSegment struct {
	Kind      string     `json:"kind"`
	Actor     string     `json:"actor"` // work only: agent | human
	RunStatus string     `json:"run_status"`
	From      time.Time  `json:"from"`
	To        *time.Time `json:"to"`
	Seconds   float64    `json:"seconds"`
}

type apiTimelineNode struct {
	NodeID      string               `json:"node_id"`
	Key         string               `json:"key"`
	Title       string               `json:"title"`
	Type        string               `json:"type"`
	Status      string               `json:"status"`
	WorkState   string               `json:"work_state"`
	ReadyAt     *time.Time           `json:"ready_at"`
	StartedAt   *time.Time           `json:"started_at"`
	EndedAt     *time.Time           `json:"ended_at"`
	Live        bool                 `json:"live"`
	Critical    bool                 `json:"critical"`
	NeedsPerson bool                 `json:"needs_person"`
	BlockedBy   []string             `json:"blocked_by"`
	Segments    []apiTimelineSegment `json:"segments"`
}

type apiTimelineSummary struct {
	From                *time.Time `json:"from"`
	To                  *time.Time `json:"to"`
	WallSeconds         float64    `json:"wall_seconds"`
	CriticalPath        []string   `json:"critical_path"`
	CriticalPathSeconds float64    `json:"critical_path_seconds"`
	HumanSeconds        float64    `json:"human_seconds"`
	AgentSeconds        float64    `json:"agent_seconds"`
	QueuedSeconds       float64    `json:"queued_seconds"`
	HumanShare          float64    `json:"human_share"`
	AgentShare          float64    `json:"agent_share"`
	QueuedShare         float64    `json:"queued_share"`
	Nodes               int        `json:"nodes"`
	Started             int        `json:"started"`
	Finished            int        `json:"finished"`
	Live                int        `json:"live"`
}

// apiTimeline is GET /graphs/{id}/timeline: one row per live node on one time
// axis. The service decides the rows, their order, the segments and the
// critical path; the waterfall only draws them.
type apiTimeline struct {
	GraphID   string             `json:"graph_id"`
	Epoch     int                `json:"epoch"`
	Now       time.Time          `json:"now"`
	Truncated bool               `json:"truncated"`
	Nodes     []apiTimelineNode  `json:"nodes"`
	Summary   apiTimelineSummary `json:"summary"`
}

// timeline is a GET, like every read here.
func (c *client) timeline(ctx context.Context, graphID string) (apiTimeline, error) {
	var r struct {
		Data apiTimeline `json:"data"`
	}
	err := c.do(ctx, http.MethodGet, "/graphs/"+url.PathEscape(graphID)+"/timeline", nil, &r)
	return r.Data, err
}
