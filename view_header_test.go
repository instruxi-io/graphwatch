package main

import (
	"context"
	"strings"
	"testing"
)

func ip(n int) *int { return &n }

func fullState() headerState {
	rec := &recruitingInfo{}
	rec.Recruiting.Open, rec.Recruiting.Audience, rec.Recruiting.MaxParallel = true, "workspace", 3
	return headerState{
		Counts: map[string]int{"looking_for_work": 4, "claimed": 2, "looking_for_validation": 1, "finished": 0},
		Held:   ip(3), Review: ip(0), Epoch: ip(2), Epochs: ip(2), Recruiting: rec, Stream: "live", Cursor: "1235@snap",
	}
}

func TestHeaderLineSegments(t *testing.T) {
	line := headerLine(fullState(), 400)
	for _, want := range []string{"epoch 2", "3 held · 4 looking for work · 2 claimed · 1 looking for validation", "recruiting workspace (max 3)", "live seq 1235"} {
		if !strings.Contains(line, want) {
			t.Errorf("%q missing from %q", want, line)
		}
	}
	// A count the server did not send is not drawn, nor is a zero; a state
	// graphwatch has not heard of is drawn in the server's words.
	if strings.Contains(line, "finished") || strings.Contains(line, "arbitration") {
		t.Errorf("unsent or zero count drawn: %q", line)
	}
	s0 := fullState()
	s0.Counts = map[string]int{"claimed": 1, "brand_new_state": 2}
	if l := headerLine(s0, 400); !strings.Contains(l, "3 held · 1 claimed · 2 brand new state") {
		t.Errorf("unknown state: %q", l)
	}
	// No held list from the server: no held count, unless the summary sent one.
	s0.Held, s0.Counts = nil, map[string]int{"claimed": 1}
	if l := headerLine(s0, 400); strings.Contains(l, "held") {
		t.Errorf("held drawn without a held list: %q", l)
	}
	s := fullState()
	s.Epochs = ip(5)
	if l := headerLine(s, 400); !strings.Contains(l, "epoch 2 of 5") {
		t.Errorf("replayed epoch: %q", l)
	}
	if l := headerLine(fullState(), 20); len([]rune(l)) > 20 {
		t.Errorf("not clipped: %q", l)
	}
}

// Open review items are shown as what they are. They are not holds: the held
// count is the server's work_state segment (2026-11-04: a finished graph with
// nine observation-dedupe items read "HELD 9").
func TestHeaderReviewIsNotHeld(t *testing.T) {
	s := fullState()
	s.Review = ip(9)
	l := headerLine(s, 400)
	if !strings.Contains(l, "9 to review") {
		t.Errorf("no review count: %q", l)
	}
	if strings.Contains(l, "HELD") {
		t.Errorf("review items shown as held: %q", l)
	}
}

func TestHeaderStreamStates(t *testing.T) {
	o := &overlays{}
	o.stream(sseEvent{Event: "node.updated", ID: "7@abc"})
	if l := headerLine(o.snapshot(), 400); !strings.Contains(l, "live seq 7") {
		t.Errorf("live: %q", l)
	}
	o.link("reconnecting")
	if l := headerLine(o.snapshot(), 400); !strings.Contains(l, "reconnecting") || strings.Contains(l, "live") {
		t.Errorf("reconnecting: %q", l)
	}
	o.stream(sseEvent{Event: "reset"})
	if l := headerLine(o.snapshot(), 400); !strings.Contains(l, "reset") {
		t.Errorf("reset: %q", l)
	}
}

func TestHeaderDegradesOnFetchError(t *testing.T) {
	// Only the summary and epochs routes exist; review and recruiting 404.
	f := newFakeAPI(t, map[string]any{
		"/graphs/g1/summary": map[string]any{"by_work_state": map[string]any{"claimed": 2}},
		"/graphs/g1/epochs":  map[string]any{"items": []any{map[string]any{"epoch": 1, "current": true}}, "total": 1},
	})
	t.Setenv("GRAPH_API_KEY", "k")
	t.Setenv("GRAPH_AUTH_HELPER", "")
	c := newClient(f.URL, apiKey("k"))
	o := &overlays{}
	o.refresh(context.Background(), c, "g1")
	st := o.snapshot()
	if st.Counts["claimed"] != 2 || st.Review != nil || st.Held != nil || st.Recruiting != nil {
		t.Fatalf("state %+v", st)
	}
	l := headerLine(st, 400)
	if !strings.Contains(l, "2 claimed") || strings.Contains(l, "HELD") || strings.Contains(l, "recruiting") {
		t.Errorf("line %q", l)
	}
	f.onlyReads(t)
}

func TestHeaderNoOverlaysFlag(t *testing.T) {
	// A view without overlays keeps today's plain header: no overlay line.
	v := newView()
	v.title = "slug"
	if v.ov != nil {
		t.Fatal("overlays default on in a bare view")
	}
	plain := v.frame(120, 30, 0.1)
	v.ov = &overlays{}
	v.ov.set(func(s *headerState) { s.Review = ip(2) })
	if with := v.frame(120, 30, 0.1); with == plain || !strings.Contains(with, "2 to review") {
		t.Error("overlay line not drawn")
	}
	if strings.Contains(plain, "to review") {
		t.Error("plain header has overlay")
	}
}

func TestHeaderShowsLoopProgress(t *testing.T) {
	s := fullState()
	s.Epoch, s.Epochs, s.Completed, s.Scheduled, s.Looping = ip(3), ip(3), ip(2), ip(20), true
	if l := headerLine(s, 400); !strings.Contains(l, "epoch 3 of 20 · 2 completed") {
		t.Errorf("a capped loop says where it is, of how many, and how many finished: %q", l)
	}
	s.Scheduled = nil
	if l := headerLine(s, 400); !strings.Contains(l, "epoch 3 · 2 completed · looping, no cap") {
		t.Errorf("an uncapped loop says so: %q", l)
	}
	// No loop and nothing finished: the plain header it always was.
	s = fullState()
	s.Completed = ip(0)
	if l := headerLine(s, 400); strings.Contains(l, "completed") || !strings.Contains(l, "epoch 2") {
		t.Errorf("no loop, nothing completed: %q", l)
	}
	// Replaying an old epoch of a graph with no loop keeps its "of" count.
	s = fullState()
	s.Epochs, s.Completed = ip(5), ip(4)
	if l := headerLine(s, 400); !strings.Contains(l, "epoch 2 of 5 · 4 completed") {
		t.Errorf("replay: %q", l)
	}
}

func TestCompletedEpochs(t *testing.T) {
	es := []apiEpoch{
		{Epoch: 1, StartReason: "created", Stats: &apiEpochStats{Nodes: 21, Done: 21}},
		{Epoch: 2, StartReason: "loop_completion", Stats: &apiEpochStats{Nodes: 21, Done: 20}}, // the loop reset it: epoch 1 completed
		{Epoch: 3, StartReason: "manual", Stats: &apiEpochStats{Nodes: 21, Done: 1}},           // a manual reset: epoch 2 did not complete
		{Epoch: 4, StartReason: "loop_completion", Current: true},
	}
	// 1 completed (all done); 2 ran (its successor was a manual reset, 20 of 21 done) = not; 3 completed by the loop
	// starting epoch 4. The current epoch is still running.
	if got := completedEpochs(es, apiGraph{Lifecycle: "terminal", Idle: false}); got != 2 {
		t.Errorf("running: completed = %d, want 2", got)
	}
	// Once the terminal graph has nothing left, the current epoch counts too.
	if got := completedEpochs(es, apiGraph{Lifecycle: "terminal", Idle: true}); got != 3 {
		t.Errorf("served: completed = %d, want 3", got)
	}
	if got := completedEpochs(nil, apiGraph{}); got != 0 {
		t.Errorf("no epochs: %d", got)
	}
}

// The refresh path end to end: the graph's loop and the epoch list, as the
// server sends them, become the header's "epoch N of M · K completed".
func TestOverlaysRefreshReadsLoopProgress(t *testing.T) {
	routes := map[string]any{
		"/graphs/g1": map[string]any{"id": "g1", "slug": "g1", "lifecycle": "terminal", "idle": false,
			"loop": map[string]any{"on": "completion", "cooldown_seconds": 60, "force": false, "max_epochs": 20}},
		"/graphs/g1/epochs": []map[string]any{
			{"epoch": 3, "current": true, "ended_at": nil, "start_reason": "loop_completion", "stats": map[string]any{"nodes": 0, "done": 0, "failed": 0}},
			{"epoch": 2, "current": false, "ended_at": "2026-12-09T16:30:00Z", "start_reason": "loop_completion", "stats": map[string]any{"nodes": 21, "done": 20, "failed": 0}},
			{"epoch": 1, "current": false, "ended_at": "2026-12-09T16:20:00Z", "start_reason": "created", "stats": map[string]any{"nodes": 21, "done": 21, "failed": 0}},
		},
	}
	f := newFakeAPI(t, routes)
	t.Setenv("GRAPH_API_KEY", "test-key")
	c := newClient(f.URL, apiKey("test-key"))
	o := &overlays{}
	o.refresh(context.Background(), c, "g1")
	if l := headerLine(o.snapshot(), 400); !strings.Contains(l, "epoch 3 of 20 · 2 completed") {
		t.Fatalf("header = %q", l)
	}
}
