package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync/atomic"
	"time"
)

// --status-file: a small JSON summary of what the watch view draws, rewritten
// whenever it changes, for whatever wants one line about the plan (a tmux
// status line, the Herdr glue's sidebar row). Generic on purpose: nothing in
// it knows who reads it.

// The states, most pressing first; the first that holds is the file's state
// while graphwatch runs. stopped is written once, as it exits.
const (
	stateOffline  = "offline"   // the last read of the graph failed
	stateNeedsYou = "needs_you" // the needs-you list is not empty
	stateRunning  = "running"   // a step is running
	stateDone     = "done"      // every step is finished (done or cancelled)
	stateIdle     = "idle"      // none of those: waiting on nothing the viewer can see
	stateStopped  = "stopped"   // graphwatch has exited: the counts are the last it drew
)

// watchSummary is the file's content. UpdatedAt is when it last changed.
type watchSummary struct {
	Graph     string `json:"graph"`
	NeedsYou  int    `json:"needs_you"`
	Running   int    `json:"running"`
	Done      int    `json:"done"`
	Total     int    `json:"total"`
	State     string `json:"state"`
	UpdatedAt string `json:"updated_at"`
}

// readOutcome is how the watch view's last read of the graph went.
type readOutcome = int32

const (
	readNone readOutcome = iota // nothing read yet: the file is not written
	readOK
	readFailed
)

// tally counts the steps as the picture draws them (the dispatcher's lease is
// not a step): running by its look, done as finished.
func (v *view) tally() (running, done, total int) {
	v.mu.Lock()
	defer v.mu.Unlock()
	for _, g := range v.nodes {
		total++
		if finished(g.status) {
			done++
		} else if v.state(g).Class == "running" {
			running++
		}
	}
	return running, done, total
}

// watchStatus is the summary of what is drawn now; ok is false until the
// graph has been read once (or failed to be) and, unless the graph read is
// what failed, until the needs-you list has been read too: before that the
// list's length is not known, and a file that said needs_you 0 would say
// "running" about a plan that waits on a person. needs_you is the length of
// the one needs-you list, the badge's number.
func watchStatus(graphID string, v *view, n *needsYou, read readOutcome) (watchSummary, bool) {
	if read == readNone {
		return watchSummary{}, false
	}
	s, known := counted(graphID, v, n)
	if !known && read != readFailed {
		return watchSummary{}, false
	}
	switch {
	case read == readFailed:
		s.State = stateOffline
	case s.NeedsYou > 0:
		s.State = stateNeedsYou
	case s.Running > 0:
		s.State = stateRunning
	case s.Total > 0 && s.Done == s.Total:
		s.State = stateDone
	default:
		s.State = stateIdle
	}
	return s, true
}

// watchStopped is the summary written as graphwatch exits, so that a reader
// can tell a viewer that has gone from a plan where nothing moves: the file's
// last state would otherwise stay, and updated_at only moves when the picture
// does. The counts are the last drawn. A viewer that is killed outright (not
// by SIGINT, SIGTERM or SIGHUP) cannot write it.
func watchStopped(graphID string, v *view, n *needsYou) watchSummary {
	s, _ := counted(graphID, v, n)
	s.State = stateStopped
	return s
}

// counted is the summary's numbers; known is false while the needs-you list
// has not been read (needs_you is then 0, not a count). A nil list is known:
// there is none to wait for.
func counted(graphID string, v *view, n *needsYou) (s watchSummary, known bool) {
	s = watchSummary{Graph: graphID}
	s.Running, s.Done, s.Total = v.tally()
	if n == nil {
		return s, true
	}
	items, known := n.snapshot()
	s.NeedsYou = len(items)
	return s, known
}

// statusWriter writes the summary to path when it differs from the last one
// written, never on a frame that changed nothing. The write is atomic (a
// temporary file in the same directory, then a rename), so a reader never
// sees half a file.
type statusWriter struct {
	path string
	now  func() time.Time // nil = time.Now; tests set it
	last *watchSummary    // the last summary written (UpdatedAt aside)
	errs atomic.Int32     // failed writes, for tests
}

func (w *statusWriter) write(s watchSummary, ok bool) {
	if !ok {
		return
	}
	if w.last != nil && *w.last == s {
		return
	}
	// Remembered before the write: a file that cannot be written is tried
	// again on the next change, not on every frame.
	kept := s
	w.last = &kept
	now := time.Now
	if w.now != nil {
		now = w.now
	}
	s.UpdatedAt = now().UTC().Format(time.RFC3339)
	b, _ := json.Marshal(s)
	if err := writeAtomic(w.path, append(b, '\n')); err != nil {
		w.errs.Add(1)
	}
}

// writeAtomic replaces path with data through a temporary file beside it.
func writeAtomic(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	if _, err := f.Write(data); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}
