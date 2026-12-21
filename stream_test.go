package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// fastStream runs the reconnect pacing in milliseconds for one test.
func fastStream(t *testing.T, min, steady time.Duration) {
	t.Helper()
	oldMin, oldMax, oldSteady := streamBackoffMin, streamBackoffMax, streamSteady
	streamBackoffMin, streamBackoffMax, streamSteady = min, 64*min, steady
	t.Cleanup(func() { streamBackoffMin, streamBackoffMax, streamSteady = oldMin, oldMax, oldSteady })
}

// streamServer answers each connect with the frames reply returns for it
// (the n-th connect, from 1, and the key it was sent), then ends the body.
type streamServer struct {
	*httptest.Server
	mu    sync.Mutex
	at    []time.Time
	keys  []string
	reply func(n int, key string) string
}

func newStreamServer(t *testing.T, reply func(n int, key string) string) *streamServer {
	s := &streamServer{reply: reply}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.at = append(s.at, time.Now())
		key := r.Header.Get("X-API-Key")
		s.keys = append(s.keys, key)
		n := len(s.at)
		s.mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		w.Write([]byte(s.reply(n, key)))
	}))
	t.Cleanup(s.Close)
	return s
}

func (s *streamServer) connects() ([]time.Time, []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]time.Time(nil), s.at...), append([]string(nil), s.keys...)
}

const readyFrame = "event: ready\nid: 1\ndata: {\"listener\":\"live\"}\n\n"

// A server that accepts and closes at once is retried less and less often:
// a connection under streamSteady does not reset the back-off. (Before, every
// 200 reset it, so such a server was asked about once a second for good.)
func TestStreamBacksOffOnShortConnections(t *testing.T) {
	fastStream(t, 10*time.Millisecond, time.Hour)
	srv := newStreamServer(t, func(int, string) string { return readyFrame })
	ctx, cancel := context.WithTimeout(context.Background(), 600*time.Millisecond)
	defer cancel()
	newClient(srv.URL, apiKey("k")).streamFrom(ctx, "g", "", func(sseEvent) {}, func(string) {})
	at, _ := srv.connects()
	// 10+20+40+80+160+320 ms of waiting fit 7 connects in 600 ms; without the
	// back-off growing there would be about 60.
	if len(at) < 3 || len(at) > 8 {
		t.Fatalf("%d connects in 600ms", len(at))
	}
	// Each wait is at least double the one before (lower bounds only: a slow
	// machine adds to a gap, never takes from it).
	least := streamBackoffMin
	for i := 1; i < len(at); i++ {
		if gap := at[i].Sub(at[i-1]); gap < least {
			t.Fatalf("connect %d came %v after the one before, want at least %v: the delay did not grow", i+1, gap, least)
		}
		least = min(least*2, streamBackoffMax)
	}
}

// A connection that lasted streamSteady or longer was healthy: the next wait
// starts from the least again.
func TestStreamSteadyConnectionResetsBackoff(t *testing.T) {
	fastStream(t, 10*time.Millisecond, 0)
	srv := newStreamServer(t, func(int, string) string { return readyFrame })
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	newClient(srv.URL, apiKey("k")).streamFrom(ctx, "g", "", func(sseEvent) {}, func(string) {})
	if at, _ := srv.connects(); len(at) < 10 {
		t.Fatalf("only %d connects in 300ms at a steady 10ms", len(at))
	}
}

// After a reconnect the first frame says "live" again, and the closed frame's
// retry: is waited for even when the back-off is shorter.
func TestStreamLiveAgainAndRetryHint(t *testing.T) {
	fastStream(t, 5*time.Millisecond, time.Hour)
	srv := newStreamServer(t, func(n int, _ string) string {
		if n == 1 {
			return readyFrame + "event: closed\nretry: 200\ndata: {\"reason\":\"shutting_down\"}\n\n"
		}
		return readyFrame
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var mu sync.Mutex
	var said []string
	done := make(chan struct{})
	var closedSeen sseEvent
	go func() {
		defer close(done)
		newClient(srv.URL, apiKey("k")).streamFrom(ctx, "g", "", func(ev sseEvent) {
			if ev.Event == "closed" {
				closedSeen = ev
			}
		}, func(s string) {
			mu.Lock()
			said = append(said, s)
			n := len(said)
			mu.Unlock()
			if n >= 3 {
				cancel()
			}
		})
	}()
	<-done
	at, _ := srv.connects()
	if got := strings.Join(said, ","); !strings.HasPrefix(got, "live,reconnecting,live") {
		t.Fatalf("status said %q", got)
	}
	if closedSeen.Retry != 200*time.Millisecond {
		t.Fatalf("closed frame retry %v", closedSeen.Retry)
	}
	if len(at) < 2 || at[1].Sub(at[0]) < 200*time.Millisecond {
		t.Fatalf("reconnected %v after a closed frame asking for 200ms", at[1].Sub(at[0]))
	}
}

// credential_expired: the credential is read again before reconnecting, so a
// key replaced in --api-key-file is the one sent next.
func TestStreamCredentialExpiredRereadsKey(t *testing.T) {
	fastStream(t, 5*time.Millisecond, time.Hour)
	kf := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(kf, []byte("old-key\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	srv := newStreamServer(t, func(n int, key string) string {
		if key == "old-key" {
			if err := os.WriteFile(kf, []byte("new-key\n"), 0o600); err != nil {
				panic(err)
			}
			return readyFrame + "event: closed\nretry: 10\ndata: {\"reason\":\"credential_expired\",\"action\":\"refresh_credential\"}\n\n"
		}
		return readyFrame
	})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	c := newClient(srv.URL, &keyFile{path: kf, key: "old-key"})
	c.streamFrom(ctx, "g", "", func(sseEvent) {}, func(s string) {
		if _, keys := srv.connects(); len(keys) >= 2 {
			cancel()
		}
	})
	_, keys := srv.connects()
	if len(keys) < 2 || keys[0] != "old-key" || keys[1] != "new-key" {
		t.Fatalf("keys sent %v, want old-key then new-key", keys)
	}
}

// access_revoked: the contract says do not reconnect.
func TestStreamAccessRevokedStops(t *testing.T) {
	fastStream(t, 5*time.Millisecond, time.Hour)
	srv := newStreamServer(t, func(int, string) string {
		return readyFrame + "event: closed\nretry: 1000\ndata: {\"reason\":\"access_revoked\"}\n\n"
	})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	var last string
	newClient(srv.URL, apiKey("k")).streamFrom(ctx, "g", "", func(sseEvent) {}, func(s string) { last = s })
	if ctx.Err() != nil {
		t.Fatal("the stream kept reconnecting after access_revoked")
	}
	if at, _ := srv.connects(); len(at) != 1 || !strings.HasPrefix(last, "refused") {
		t.Fatalf("%d connects, last status %q", len(at), last)
	}
}

// The header's stream label is live again after a reconnect even when the
// first frame is a keepalive (which carries no event to say so).
func TestHeaderLiveAfterReconnect(t *testing.T) {
	o := &overlays{}
	o.link("live")
	o.link("reconnecting")
	if s := o.snapshot().Stream; s != "reconnecting" {
		t.Fatalf("after reconnecting: %q", s)
	}
	o.stream(sseEvent{Event: ":"})
	o.link("live")
	if s := o.snapshot().Stream; s != "live" {
		t.Fatalf("after the first frame of a reconnect: %q", s)
	}
}

func TestParseSSERetry(t *testing.T) {
	var got []sseEvent
	_ = parseSSE(strings.NewReader("event: closed\nretry: 5000\ndata: {\"reason\":\"recheck_failed\"}\n\n"), func(ev sseEvent) { got = append(got, ev) })
	if len(got) != 1 || got[0].Retry != 5*time.Second || got[0].Event != "closed" {
		t.Fatalf("%+v", got)
	}
}

// A closed frame's retry: is a hint and never longer than the back-off's own
// ceiling: a server that sent an hour would otherwise stop the view for an hour.
func TestStreamRetryHintIsCapped(t *testing.T) {
	fastStream(t, 5*time.Millisecond, time.Hour) // the ceiling is 320ms
	srv := newStreamServer(t, func(n int, _ string) string {
		if n == 1 {
			return readyFrame + "event: closed\nretry: 3600000\ndata: {\"reason\":\"shutting_down\"}\n\n"
		}
		return readyFrame
	})
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	newClient(srv.URL, apiKey("k")).streamFrom(ctx, "g", "", func(ev sseEvent) {
		if at, _ := srv.connects(); len(at) > 1 {
			cancel()
		}
	}, func(string) {})
	at, _ := srv.connects()
	if len(at) < 2 {
		t.Fatalf("%d connects in 3s after a closed frame asking for an hour", len(at))
	}
	if gap := at[1].Sub(at[0]); gap < streamBackoffMax || gap > 2*time.Second {
		t.Fatalf("reconnected %v after a closed frame asking for an hour, want about %v", gap, streamBackoffMax)
	}
}
