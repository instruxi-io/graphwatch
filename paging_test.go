package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// listServer serves n rows {"id": "r0000"...} the way one kind of server
// pages: "cursor" as the hosted review queue (cursor only, offset ignored,
// next_cursor null on the last page), "offset" as the hosted offset lists
// (meta.total, no next_cursor), "both" as Graph Watch Lite's review (a cursor
// that is an offset, and offset too), "ignore" a server that answers every
// request with page one. It records every query it was sent.
type listServer struct {
	*httptest.Server
	mu   sync.Mutex
	reqs []string
}

func (s *listServer) queries() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.reqs...)
}

func newListServer(t *testing.T, mode string, n int) *listServer {
	t.Helper()
	s := &listServer{}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.reqs = append(s.reqs, r.URL.RawQuery)
		s.mu.Unlock()
		q := r.URL.Query()
		limit, _ := strconv.Atoi(q.Get("limit"))
		if limit <= 0 || limit > 200 {
			limit = 200
		}
		start := 0
		switch mode {
		case "cursor":
			if c := q.Get("cursor"); c != "" {
				start, _ = strconv.Atoi(strings.TrimPrefix(c, "c:"))
			}
		case "offset":
			start, _ = strconv.Atoi(q.Get("offset"))
		case "both":
			start, _ = strconv.Atoi(q.Get("offset"))
			if c := q.Get("cursor"); c != "" {
				start, _ = strconv.Atoi(strings.TrimPrefix(c, "o:"))
			}
		}
		rows := []map[string]any{}
		for i := start; i < n && len(rows) < limit; i++ {
			rows = append(rows, map[string]any{"id": fmt.Sprintf("r%04d", i), "node_id": fmt.Sprintf("r%04d", i),
				"graph_id": fmt.Sprintf("r%04d", i)})
		}
		body := map[string]any{"success": true, "data": rows}
		switch mode {
		case "cursor", "both":
			prefix := map[string]string{"cursor": "c:", "both": "o:"}[mode]
			body["next_cursor"] = nil
			if next := start + limit; next < n {
				body["next_cursor"] = prefix + strconv.Itoa(next)
			}
		case "offset":
			body["meta"] = map[string]any{"limit": limit, "offset": start, "total": n}
		}
		json.NewEncoder(w).Encode(body)
	}))
	t.Cleanup(s.Close)
	return s
}

// boundedCtx fails a test that would otherwise hang on an endless page loop.
func boundedCtx(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func wantEveryRowOnce(t *testing.T, got []map[string]any, n int) {
	t.Helper()
	if len(got) != n {
		t.Fatalf("read %d rows, want %d", len(got), n)
	}
	for i, r := range got {
		if want := fmt.Sprintf("r%04d", i); r["id"] != want {
			t.Fatalf("row %d is %v, want %s: repeated or out of order", i, r["id"], want)
		}
	}
}

func TestPageFollowsTheServersCursor(t *testing.T) {
	for _, mode := range []string{"cursor", "both"} {
		t.Run(mode, func(t *testing.T) {
			s := newListServer(t, mode, 450)
			c := newClient(s.URL, apiKey("k"))
			got, err := page[map[string]any](boundedCtx(t), c, "/graphs/g/review")
			if err != nil {
				t.Fatal(err)
			}
			wantEveryRowOnce(t, got, 450)
			qs := s.queries()
			if len(qs) != 3 {
				t.Fatalf("%d requests, want 3: %v", len(qs), qs)
			}
			for _, q := range qs {
				if strings.Contains(q, "offset=") {
					t.Errorf("sent offset to a list that gives a cursor: %s", q)
				}
			}
			if !strings.Contains(qs[1], "cursor=") || !strings.Contains(qs[2], "cursor=") {
				t.Errorf("did not pass next_cursor back: %v", qs)
			}
		})
	}
}

func TestPageFallsBackToOffset(t *testing.T) {
	s := newListServer(t, "offset", 450)
	c := newClient(s.URL, apiKey("k"))
	got, err := page[map[string]any](boundedCtx(t), c, "/graphs/g/epochs")
	if err != nil {
		t.Fatal(err)
	}
	wantEveryRowOnce(t, got, 450)
	if qs := s.queries(); len(qs) != 3 || !strings.Contains(qs[2], "offset=400") {
		t.Errorf("requests %v, want three by offset", qs)
	}
}

func TestReviewQueueReadsAHostedCursorQueueOnce(t *testing.T) {
	s := newListServer(t, "cursor", 450)
	c := newClient(s.URL, apiKey("k"))
	items, err := c.reviewItems(boundedCtx(t), "g")
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, it := range items {
		if seen[it.ID] {
			t.Fatalf("item %s read twice", it.ID)
		}
		seen[it.ID] = true
	}
	if len(items) != 450 {
		t.Fatalf("read %d items, want 450", len(items))
	}
}

func wantPagingError(t *testing.T, err error) {
	t.Helper()
	var pe *pagingError
	if !errors.As(err, &pe) {
		t.Fatalf("err = %v, want a paging error", err)
	}
}

// A server that ignores both offset and cursor answers page one forever; every
// paged list stops with an error instead of looping.
func TestEveryPagedListStopsOnAServerThatIgnoresPaging(t *testing.T) {
	s := newListServer(t, "ignore", 450)
	c := newClient(s.URL, apiKey("k"))
	ctx := boundedCtx(t)
	t.Run("page", func(t *testing.T) {
		_, err := page[map[string]any](ctx, c, "/graphs/g/review")
		wantPagingError(t, err)
	})
	t.Run("pagesParallel", func(t *testing.T) {
		_, err := pagesParallel[map[string]any](ctx, c, "/graphs/g/nodes", 0, nil)
		wantPagingError(t, err)
	})
	t.Run("pagesParallel expecting", func(t *testing.T) {
		_, err := pagesParallel[map[string]any](ctx, c, "/graphs/g/nodes", 450, nil)
		wantPagingError(t, err)
	})
	if n := len(s.queries()); n > 10 {
		t.Errorf("%d requests before stopping", n)
	}
}

// A cursor server that hands back the cursor it was sent.
func TestPageStopsOnARepeatedCursor(t *testing.T) {
	n := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n++
		json.NewEncoder(w).Encode(map[string]any{"success": true,
			"data": []any{map[string]any{"id": strconv.Itoa(n)}}, "next_cursor": "same"})
	}))
	defer srv.Close()
	_, err := page[map[string]any](boundedCtx(t), newClient(srv.URL, apiKey("k")), "/graphs/g/review")
	wantPagingError(t, err)
	if n != 2 {
		t.Errorf("%d requests, want 2", n)
	}
}

// A server that always has a fresh full page is read up to the cap, then
// refused.
func TestPageStopsAtThePageCap(t *testing.T) {
	n := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n++
		rows := make([]any, 200)
		for i := range rows {
			rows[i] = map[string]any{"id": fmt.Sprintf("%d-%d", n, i)}
		}
		json.NewEncoder(w).Encode(map[string]any{"success": true, "data": rows})
	}))
	defer srv.Close()
	_, err := page[map[string]any](boundedCtx(t), newClient(srv.URL, apiKey("k")), "/graphs/g/runs")
	wantPagingError(t, err)
	if n != maxListPages+1 {
		t.Errorf("%d requests, want %d", n, maxListPages+1)
	}
}

func TestStatsAndWorkStopOnAServerThatIgnoresOffset(t *testing.T) {
	full := make([]any, 200)
	for i := range full {
		full[i] = map[string]any{"node_id": fmt.Sprintf("n%d", i), "graph_id": fmt.Sprintf("g%d", i)}
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/stats") {
			json.NewEncoder(w).Encode(map[string]any{"success": true,
				"data": map[string]any{"nodes": full, "total": 450}})
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"success": true,
			"data": map[string]any{"items": full, "total": 450}})
	}))
	defer srv.Close()
	c := newClient(srv.URL, apiKey("k"))
	_, err := c.stats(boundedCtx(t), "g")
	wantPagingError(t, err)
	_, err = c.openWork(boundedCtx(t), nil)
	wantPagingError(t, err)
}

// The hosted recall does not page: every offset answers the same best hits.
// --since reads them once and says so; it neither fails nor lists them twice.
func TestRecallScanStopsWhenTheServerDoesNotPage(t *testing.T) {
	withRecallNow(t, "2026-10-02T12:00:00Z")
	f := &fakeAPI{}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.reqs = append(f.reqs, r.Method+" "+r.URL.Path+"?"+r.URL.RawQuery)
		f.mu.Unlock()
		var hits []any
		for i := 0; i < maxRecallLimit; i++ {
			hits = append(hits, map[string]any{"kind": "note", "node_key": "n" + strconv.Itoa(i),
				"created_at": "2026-10-02T11:30:00Z", "body": "hit-" + strconv.Itoa(i)})
		}
		json.NewEncoder(w).Encode(map[string]any{"success": true, "data": hits})
	}))
	t.Cleanup(f.Close)
	out, errOut, code := runCLI(t, f, "recall", "--since", "1h", "g1")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	if got := strings.Count(out, "hit-0\n"); got != 1 {
		t.Errorf("hit-0 listed %d times: %s", got, out)
	}
	if !strings.Contains(errOut, "at most 50 hits") {
		t.Errorf("stderr %q does not say only the first hits were searched", errOut)
	}
	if n := len(f.requests()); n != 2 {
		t.Errorf("%d requests, want 2", n)
	}
}

// query --all follows the keyset cursor; a server that ignores `after` and
// keeps handing back the same cursor is stopped, not followed to --limit.
func TestQueryAllStopsOnAServerThatIgnoresAfter(t *testing.T) {
	f, reqs := queryServer(t, func(q url.Values) string { return `{"items":[{"id":"a"}],"next":"X"}` })
	_, errOut, code := runCLI(t, f, "query", "nodes", "--all", "--limit", "5000")
	if code == 0 || !strings.Contains(errOut, "stopped reading") {
		t.Fatalf("exit %d, stderr %q", code, errOut)
	}
	if len(*reqs) != 2 {
		t.Errorf("%d requests, want 2", len(*reqs))
	}
}
