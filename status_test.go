package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// --status-file on the Appendix B plan: four things need a person, one step
// runs (capped is drawn over cap, not running), one of eight is done. The
// file is written when what is drawn changes and only then, atomically.
func TestStatusFile(t *testing.T) {
	f := newFakeAPI(t, appendixB("hosted"))
	read, err := collectInbox(context.Background(), newClient(f.URL, apiKey("test-key")), fxGraph)
	if err != nil {
		t.Fatal(err)
	}
	v := appendixBView(t)
	needs := &needsYou{}

	dir := t.TempDir()
	path := filepath.Join(dir, "fx.json")
	clock := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	w := &statusWriter{path: path, now: func() time.Time { clock = clock.Add(time.Second); return clock }}
	load := func() watchSummary {
		t.Helper()
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var s watchSummary
		if err := json.Unmarshal(b, &s); err != nil {
			t.Fatalf("%v: %s", err, b)
		}
		return s
	}

	// Nothing read yet: no file.
	w.write(watchStatus(fxGraph, v, needs, readNone))
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("written before the first read: %v", err)
	}

	// The graph read, the needs-you list not yet: what the header shows.
	w.write(watchStatus(fxGraph, v, needs, readOK))
	if s := load(); s.State != stateRunning || s.NeedsYou != 0 || s.Running != 1 || s.Done != 1 || s.Total != 8 || s.Graph != fxGraph {
		t.Fatalf("before needs-you: %+v", s)
	}

	needs.update(read)
	w.write(watchStatus(fxGraph, v, needs, readOK))
	first := load()
	want := watchSummary{Graph: fxGraph, NeedsYou: 4, Running: 1, Done: 1, Total: 8, State: stateNeedsYou, UpdatedAt: "2026-12-21T10:00:02Z"}
	if first != want {
		t.Fatalf("got %+v\nwant %+v", first, want)
	}

	// The same picture, many frames: not rewritten (updated_at stays).
	for i := 0; i < 50; i++ {
		w.write(watchStatus(fxGraph, v, needs, readOK))
	}
	if s := load(); s != first {
		t.Fatalf("rewritten with nothing changed: %+v", s)
	}

	// The server stops answering: offline, with the counts last drawn.
	w.write(watchStatus(fxGraph, v, needs, readFailed))
	if s := load(); s.State != stateOffline || s.NeedsYou != 4 || s.UpdatedAt == first.UpdatedAt {
		t.Fatalf("offline: %+v", s)
	}

	// Everything finished and nothing waits: done.
	v.apply([]apiNode{{ID: "a", Key: "a", Status: "done"}, {ID: "b", Key: "b", Status: "cancelled"}}, nil)
	needs.update(inboxRead{})
	w.write(watchStatus(fxGraph, v, needs, readOK))
	if s := load(); s.State != stateDone || s.Done != 2 || s.Total != 2 || s.NeedsYou != 0 {
		t.Fatalf("done: %+v", s)
	}
	v.apply([]apiNode{{ID: "a", Key: "a", Status: "done"}, {ID: "b", Key: "b", Status: "open", WorkState: "not_yet_available"}}, nil)
	w.write(watchStatus(fxGraph, v, needs, readOK))
	if s := load(); s.State != stateIdle {
		t.Fatalf("idle: %+v", s)
	}

	// Atomic: the temporary files are renamed away, none is left behind.
	ents, _ := os.ReadDir(dir)
	if len(ents) != 1 || ents[0].Name() != "fx.json" {
		t.Fatalf("directory holds %v", ents)
	}
	if w.errs.Load() != 0 {
		t.Fatalf("%d writes failed", w.errs.Load())
	}

	// A directory that cannot be written is tried again on the next change,
	// not on every frame.
	bad := &statusWriter{path: filepath.Join(dir, "missing", "x.json")}
	for i := 0; i < 10; i++ {
		bad.write(watchStatus(fxGraph, v, needs, readOK))
	}
	if n := bad.errs.Load(); n != 1 {
		t.Fatalf("%d failed writes for one change, want 1", n)
	}
}
