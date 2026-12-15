package main

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// A server that records the credential headers of every request it gets and
// answers /status. Two of them stand for the hosted service and a local
// Graph Watch Lite app; no request leaves the machine.
type recordingServer struct {
	*httptest.Server
	mu   sync.Mutex
	seen []string // "X-API-Key=<v>" / "Authorization=<v>", one per header sent
	hits int
}

func newRecordingServer(t *testing.T) *recordingServer {
	t.Helper()
	s := &recordingServer{}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.hits++
		for _, h := range []string{"X-API-Key", "Authorization"} {
			if v := r.Header.Get(h); v != "" {
				s.seen = append(s.seen, h+"="+v)
			}
		}
		s.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"success":true,"data":{"account":"ada@example.com","tenant":"Acme","role":"admin"}}`))
	}))
	t.Cleanup(s.Close)
	return s
}

func (s *recordingServer) got() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return strings.Join(s.seen, " ")
}

const (
	localKey  = "sk-local-app-key-7717"
	hostedKey = "sk-hosted-saved-key-9999"
)

// bindingSetup: a hosted sign-in saved by the plugin (a key, and an OAuth
// session behind an installed header helper), the shell set up for a local app.
func bindingSetup(t *testing.T, hosted, local *recordingServer) string {
	t.Helper()
	isolate(t)
	fakeNode(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	installPlugin(t, home, "instruxi", "1.1.0")
	enfHome := t.TempDir()
	t.Setenv("ENFORCER_HOME", enfHome)
	writeStored(t, enfHome, hostedKey, hosted.URL)
	t.Setenv("GRAPHWATCH_CONFIG_DIR", t.TempDir())
	t.Setenv("ENFORCER_BASE_URL", local.URL)
	t.Setenv("ENFORCER_API_KEY", localKey)
	return home
}

func whoami(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	var out, errb bytes.Buffer
	code, _ := dispatch(append([]string{"whoami"}, args...), &out, &errb)
	return code, out.String(), errb.String()
}

func noSecrets(t *testing.T, text string) {
	t.Helper()
	for _, s := range []string{localKey, hostedKey, secretToken} {
		if strings.Contains(text, s) {
			t.Fatalf("output leaks a credential:\n%s", text)
		}
	}
}

// The local app's key, named for it by ENFORCER_BASE_URL, is never sent to
// the hosted service, whichever way graphwatch is pointed at it.
func TestLocalKeyNeverReachesHosted(t *testing.T) {
	hosted, local := newRecordingServer(t), newRecordingServer(t)
	bindingSetup(t, hosted, local)

	// Plain graphwatch follows ENFORCER_BASE_URL to the local app, with its key.
	code, out, errb := whoami(t)
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errb)
	}
	if got := local.got(); got != "X-API-Key="+localKey {
		t.Fatalf("local app got %q", got)
	}
	if !strings.Contains(out, local.URL) || !strings.Contains(out, "ENFORCER_BASE_URL") || !strings.Contains(out, "ENFORCER_API_KEY") {
		t.Fatalf("whoami does not name the server, why, and the key's source:\n%s", out)
	}
	if !strings.Contains(out, "not sent") || !strings.Contains(out, "not sent: saved sign-in  for "+hosted.URL) {
		t.Fatalf("whoami does not say the saved sign-in is for another server:\n%s", out)
	}
	noSecrets(t, out+errb)

	// Pointed at the hosted service by --base or GRAPH_BASE_URL, it uses the
	// hosted sign-in there and keeps the local key back.
	for _, args := range [][]string{{"--base", hosted.URL}, nil} {
		if args == nil {
			t.Setenv("GRAPH_BASE_URL", hosted.URL)
		}
		code, out, errb := whoami(t, args...)
		if code != 0 {
			t.Fatalf("%v: exit %d: %s", args, code, errb)
		}
		if !strings.Contains(out, "not sent: ENFORCER_API_KEY  for "+local.URL) {
			t.Fatalf("%v: whoami does not say the local key was kept back:\n%s", args, out)
		}
		noSecrets(t, out+errb)
	}
	if got := hosted.got(); strings.Contains(got, localKey) || hosted.hits != 2 {
		t.Fatalf("hosted service got %q in %d requests", got, hosted.hits)
	}
	if got := hosted.got(); !strings.Contains(got, "Bearer "+secretToken+"-1.1.0") {
		t.Fatalf("hosted service did not get the saved sign-in: %q", got)
	}

	// GRAPH_API_KEY, the usual server's, does not win when the environment
	// names another server and brings that server's key.
	t.Setenv("GRAPH_BASE_URL", "")
	t.Setenv("GRAPH_API_KEY", hostedKey)
	before := len(local.got())
	if code, _, errb := whoami(t); code != 0 {
		t.Fatalf("exit %d: %s", code, errb)
	}
	if got := local.got()[before:]; strings.Contains(got, hostedKey) || !strings.Contains(got, localKey) {
		t.Fatalf("local app got %q", got)
	}
}

// The hosted sign-in saved on this machine is never sent to the local app:
// not its key, not its OAuth session, not through GRAPH_AUTH_HELPER. With
// nothing that belongs to the local app it is called unauthenticated, and
// graphwatch says so.
func TestSavedHostedSignInNeverReachesLocal(t *testing.T) {
	hosted, local := newRecordingServer(t), newRecordingServer(t)
	home := bindingSetup(t, hosted, local)
	t.Setenv("ENFORCER_API_KEY", "")
	helperPath := filepath.Join(home, ".claude", "plugins", "cache", "instruxi", "enforcer", "1.1.0", "bin", "enforcer-headers.mjs")

	for _, helperVar := range []string{"", "node " + shellQuote(helperPath)} {
		t.Setenv("GRAPH_AUTH_HELPER", helperVar)
		code, out, errb := whoami(t)
		if code != 0 {
			t.Fatalf("helper %q: exit %d: %s", helperVar, code, errb)
		}
		if !strings.Contains(errb, "unauthenticated") || !strings.Contains(errb, "graphwatch login --base "+local.URL) {
			t.Fatalf("helper %q: no clear unauthenticated message:\n%s", helperVar, errb)
		}
		if !strings.Contains(out, sourceUnauthenticated) || !strings.Contains(out, hosted.URL) {
			t.Fatalf("helper %q: whoami:\n%s", helperVar, out)
		}
		noSecrets(t, out+errb)
	}
	if got := local.got(); got != "" || local.hits != 2 {
		t.Fatalf("local app got %q in %d requests", got, local.hits)
	}
	if hosted.hits != 0 {
		t.Fatalf("hosted service was called %d times", hosted.hits)
	}
}

// With only a saved hosted sign-in and nothing in the environment, nothing
// changes: the hosted server, the plugin's sign-in, then its saved key.
func TestHostedOnlySavedSignInUnchanged(t *testing.T) {
	hosted, local := newRecordingServer(t), newRecordingServer(t)
	home := bindingSetup(t, hosted, local)
	t.Setenv("ENFORCER_BASE_URL", "")
	t.Setenv("ENFORCER_API_KEY", "")

	code, out, errb := whoami(t)
	if code != 0 || errb != "" {
		t.Fatalf("exit %d: %s", code, errb)
	}
	if !strings.Contains(out, "plugin sign-in") || !strings.Contains(out, "saved base_url") || strings.Contains(out, "not sent") {
		t.Fatalf("whoami:\n%s", out)
	}
	if got := hosted.got(); got != "Authorization=Bearer "+secretToken+"-1.1.0" {
		t.Fatalf("hosted service got %q", got)
	}
	os.RemoveAll(filepath.Join(home, ".claude"))
	if code, out, errb := whoami(t); code != 0 || !strings.Contains(out, "enforcer.api_key") {
		t.Fatalf("exit %d: %s%s", code, out, errb)
	}
	if got := hosted.got(); !strings.HasSuffix(got, "X-API-Key="+hostedKey) {
		t.Fatalf("hosted service got %q", got)
	}
	if local.hits != 0 {
		t.Fatalf("local app was called")
	}
}

// A header helper runs with ENFORCER_BASE_URL set to the server the headers
// go to, and without an ENFORCER_API_KEY that belongs to another server, so
// the plugin's helper answers for the right server and cannot pass the key on.
func TestHelperEnvironmentFollowsServer(t *testing.T) {
	hosted, local := newRecordingServer(t), newRecordingServer(t)
	bindingSetup(t, hosted, local)
	t.Setenv("GRAPH_AUTH_HELPER", `printf '{"Authorization":"base=%s key=%s"}' "$ENFORCER_BASE_URL" "${ENFORCER_API_KEY:+present}"`)

	if code, _, errb := whoami(t, "--base", hosted.URL); code != 0 {
		t.Fatalf("exit %d: %s", code, errb)
	}
	if got := hosted.got(); got != "Authorization=base="+hosted.URL+" key=" {
		t.Fatalf("helper saw %q", got)
	}
	if code, _, errb := whoami(t); code != 0 {
		t.Fatalf("exit %d: %s", code, errb)
	}
	// ENFORCER_BASE_URL names another server than the saved one and brings its
	// key: that key beats GRAPH_AUTH_HELPER, as it beats GRAPH_API_KEY.
	if got := local.got(); got != "X-API-Key="+localKey {
		t.Fatalf("local app got %q", got)
	}
}

func TestOriginOf(t *testing.T) {
	for _, tc := range []struct{ a, b string }{
		{"https://api.instruxi.dev", "https://API.instruxi.dev:443/api/v1/graph"},
		{"http://127.0.0.1:7717", "http://127.0.0.1:7717/"},
		{"http://localhost", "http://localhost:80"},
	} {
		if !sameOrigin(tc.a, tc.b) {
			t.Errorf("%s and %s are one server", tc.a, tc.b)
		}
	}
	for _, tc := range []struct{ a, b string }{
		{"https://api.instruxi.dev", "http://api.instruxi.dev"},
		{"http://127.0.0.1:7717", "http://127.0.0.1:7718"},
		{"http://127.0.0.1:7717", "http://localhost:7717"},
		{"", ""},
	} {
		if sameOrigin(tc.a, tc.b) {
			t.Errorf("%q and %q are two servers", tc.a, tc.b)
		}
	}
}

// A saved base_url that is plain http off the loopback names no server, and
// its credential is sent to none.
func TestUnsafeSavedBaseBindsNothing(t *testing.T) {
	home := t.TempDir()
	writeStored(t, filepath.Join(home, ".enforcer"), secretStoredKey, "http://evil.example")
	_, info, err := resolveAuth(mapEnv(nil), home, authFlags{})
	if err != nil {
		t.Fatal(err)
	}
	if info.base != defaultBaseURL || info.source != sourceUnauthenticated {
		t.Fatalf("base %q source %q", info.base, info.source)
	}
}
