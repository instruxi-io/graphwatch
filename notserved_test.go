package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// liteLikeAPI answers the way Graph Watch Lite does: the routes it serves
// return data, any other route under the API answers 404 with the code
// route_not_supported, and a path in wrongMethod answers 405 (a served path
// under another method). Nothing here is about a graph being missing.
func liteLikeAPI(t *testing.T, served map[string]any, wrongMethod ...string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := strings.TrimPrefix(r.URL.Path, "/api/v1/graph")
		w.Header().Set("Content-Type", "application/json")
		for _, m := range wrongMethod {
			if p == m {
				w.WriteHeader(http.StatusMethodNotAllowed)
				json.NewEncoder(w).Encode(map[string]any{"error": "method_not_allowed"})
				return
			}
		}
		if d, ok := served[p]; ok && r.Method == http.MethodGet {
			json.NewEncoder(w).Encode(map[string]any{"success": true, "data": d})
			return
		}
		w.WriteHeader(http.StatusNotFound)
		json.NewEncoder(w).Encode(map[string]any{"error": "route_not_supported",
			"detail": "Graph Watch Lite does not serve " + r.Method + " on this path"})
	}))
	t.Cleanup(srv.Close)
	return srv
}

func runAgainst(t *testing.T, base string, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	isolate(t)
	t.Setenv("GRAPH_API_KEY", "test-key")
	var out, errb bytes.Buffer
	args = append(args[:1:1], append([]string{"--base", base}, args[1:]...)...)
	code, handled := dispatch(args, &out, &errb)
	if !handled {
		t.Fatalf("%v was not dispatched", args)
	}
	return out.String(), errb.String(), code
}

// A route the server does not serve is never reported as a missing graph.
func TestRouteNotServedIsNotGraphNotFound(t *testing.T) {
	srv := liteLikeAPI(t, map[string]any{"/graphs/g1/nodes": []any{}, "/graphs/g1/review": []any{}})
	for _, tc := range []struct {
		args  []string
		route string
	}{
		{[]string{"access", "g1"}, "GET /graphs/g1/access"},
		{[]string{"recall", "g1", "--q", "x"}, "GET /graphs/g1/recall"},
		{[]string{"inbox", "g1"}, "GET /graphs/g1/edges"},
		{[]string{"epochs", "g1"}, "GET /graphs/g1/epochs"},
		{[]string{"recruiting", "g1"}, "GET /graphs/g1/recruiting"},
		{[]string{"graphs"}, "GET /graphs"},
	} {
		_, stderr, code := runAgainst(t, srv.URL, tc.args...)
		want := srv.URL + " does not serve " + tc.route + " (route_not_supported)"
		if code != exitRuntime || !strings.Contains(stderr, want) {
			t.Errorf("%v: exit %d, stderr %q; want %q", tc.args, code, stderr, want)
		}
		if strings.Contains(stderr, "not found") || strings.Contains(stderr, "no graph") {
			t.Errorf("%v: read a missing route as a missing graph: %q", tc.args, stderr)
		}
	}
}

// The service's own 404 for a graph the caller cannot see still says so.
func TestGraphNotFoundStillSaysSo(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		w.Write([]byte(`{"success":false,"error":{"code":"not_found","message":"graph not found"}}`))
	}))
	defer srv.Close()
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"access", "g1"}, "graphwatch: graph not found"},
		{[]string{"recall", "g1", "--q", "x"}, "graphwatch: no graph g1"},
	} {
		_, stderr, code := runAgainst(t, srv.URL, tc.args...)
		if code != exitRuntime || !strings.Contains(stderr, tc.want) || strings.Contains(stderr, "does not serve") {
			t.Errorf("%v: exit %d, stderr %q", tc.args, code, stderr)
		}
	}
}

func TestMethodNotAllowedIsNotServed(t *testing.T) {
	srv := liteLikeAPI(t, nil, "/graphs/g1/access")
	_, stderr, code := runAgainst(t, srv.URL, "access", "g1")
	want := srv.URL + " does not serve GET /graphs/g1/access (405 method not allowed)"
	if code != exitRuntime || !strings.Contains(stderr, want) {
		t.Errorf("exit %d, stderr %q", code, stderr)
	}
}

// The watch view shows err.Error() and the picker reportError: both carry
// the same sentence, and the query is left out of it.
func TestNotServedReachesTheWatchView(t *testing.T) {
	srv := liteLikeAPI(t, nil)
	c := newClient(srv.URL, apiKey("k"))
	_, err := c.graphData(context.Background(), "/graphs/g1/timeline?limit=5")
	want := srv.URL + " does not serve GET /graphs/g1/timeline (route_not_supported)"
	if err == nil || err.Error() != want {
		t.Fatalf("got %v, want %q", err, want)
	}
	if msg := reportMsg(err); msg != "graphwatch: "+want {
		t.Errorf("picker line %q", msg)
	}
}

func TestTailSaysStreamNotServed(t *testing.T) {
	srv := liteLikeAPI(t, map[string]any{"/graphs/g1/nodes": []any{}})
	_, stderr, code := runAgainst(t, srv.URL, "tail", "g1")
	want := srv.URL + " does not serve GET /graphs/g1/stream (route_not_supported)"
	if code != exitRuntime || !strings.Contains(stderr, want) {
		t.Errorf("exit %d, stderr %q", code, stderr)
	}
}

// whoami against a server without GET /status shows what this machine knows
// and one line about the rest; it is not a failure.
func TestWhoamiWithoutStatusRoute(t *testing.T) {
	srv := liteLikeAPI(t, nil)
	stdout, stderr, code := runAgainst(t, srv.URL, "whoami")
	if code != exitOK || stderr != "" {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
	want := srv.URL + " does not serve GET /status (route_not_supported), so the account behind the credential is not known"
	if !strings.Contains(stdout, want) || !strings.Contains(stdout, "GRAPH_API_KEY") || !strings.Contains(stdout, srv.URL) {
		t.Errorf("stdout %q", stdout)
	}
	stdout, _, code = runAgainst(t, srv.URL, "whoami", "--json")
	var m map[string]any
	if code != exitOK || json.Unmarshal([]byte(stdout), &m) != nil || m["status_not_served"] != want {
		t.Errorf("exit %d, json %q", code, stdout)
	}
}

// login pointed at a server that takes a key (no OAuth metadata: Lite answers
// the discovery read with 401 or 404) says to use a key, not "sign-in failed".
func TestLoginWithoutOAuthSaysUseAKey(t *testing.T) {
	for _, status := range []int{http.StatusUnauthorized, http.StatusNotFound} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "404 page not found", status)
		}))
		isolate(t)
		t.Setenv("GRAPHWATCH_CONFIG_DIR", t.TempDir())
		var out, errb bytes.Buffer
		code := runLogin([]string{"--base", srv.URL, "--no-browser"}, &out, &errb)
		srv.Close()
		e := errb.String()
		if code != exitRuntime || !strings.Contains(e, "has no OAuth sign-in") ||
			!strings.Contains(e, "ENFORCER_API_KEY") || strings.Contains(e, "sign-in failed") {
			t.Errorf("HTTP %d: exit %d, stderr %q", status, code, e)
		}
	}
}
