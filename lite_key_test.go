package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
)

const dummyLiteKey = "dummy-lite-key"

// liteHome is a directory laid out as Lite's, with a dummy key.
func liteHome(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "token"), dummyLiteKey, 0o600)
	writeFile(t, filepath.Join(dir, "core.db"), "", 0o600)
	return dir
}

func writeRun(t *testing.T, dir string, run liteRun) {
	t.Helper()
	b, _ := json.Marshal(run)
	writeFile(t, filepath.Join(dir, "run.json"), string(b), 0o600)
}

func portOf(t *testing.T, base string) int {
	t.Helper()
	u, err := url.Parse(base)
	if err != nil {
		t.Fatal(err)
	}
	n, err := strconv.Atoi(u.Port())
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// litePort answers as Lite does, and records what it was sent.
type litePort struct {
	instance string
	mu       sync.Mutex
	paths    []string
	keys     []string
	conns    map[string]bool
}

func (l *litePort) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	l.mu.Lock()
	l.paths = append(l.paths, r.URL.Path)
	if k := r.Header.Get("X-API-Key"); k != "" {
		l.keys = append(l.keys, k)
	}
	if l.conns == nil {
		l.conns = map[string]bool{}
	}
	l.conns[r.RemoteAddr] = true
	l.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	if r.URL.Path == "/gwlite.v1.SystemService/Health" {
		_, _ = io.WriteString(w, `{"status":"ok","instance":"`+l.instance+`"}`)
		return
	}
	_, _ = io.WriteString(w, `{"success":true,"data":{"id":"g","name":"plan"}}`)
}

func (l *litePort) sent() (paths, keys []string, conns int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]string(nil), l.paths...), append([]string(nil), l.keys...), len(l.conns)
}

// liteClient resolves the credential as a command does.
func liteClient(t *testing.T, base, keyPath string) *client {
	t.Helper()
	cred, _, err := resolveAuth(mapEnv(nil), t.TempDir(), authFlags{apiKeyFile: keyPath, base: base})
	if err != nil {
		t.Fatal(err)
	}
	return newClient(base, cred)
}

func wantNotSent(t *testing.T, err error, why string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), "key was not sent") || !strings.Contains(err.Error(), why) {
		t.Fatalf("err = %v, want a refusal saying %q", err, why)
	}
	if strings.Contains(err.Error(), dummyLiteKey) {
		t.Fatal("the refusal prints the key")
	}
}

func TestLiteGuardOnlyForLitesOwnKeyOnLoopback(t *testing.T) {
	lite := liteHome(t)
	token := filepath.Join(lite, "token")
	link := filepath.Join(t.TempDir(), "my-key")
	if err := os.Symlink(token, link); err != nil {
		t.Skip("no symbolic links here")
	}
	running := t.TempDir() // a run.json is enough
	writeFile(t, filepath.Join(running, "token"), dummyLiteKey, 0o600)
	writeRun(t, running, liteRun{PID: 1, Port: 7000})
	other := t.TempDir() // another program's file of the same name
	writeFile(t, filepath.Join(other, "token"), "k", 0o600)
	writeFile(t, filepath.Join(other, "run.json"), `{"name":"something else"}`, 0o600)
	writeFile(t, filepath.Join(lite, "other"), "k", 0o600)

	for _, c := range []struct {
		key, base string
		want      bool
	}{
		{token, "http://127.0.0.1:7000", true},
		{token, "http://localhost:7000/", true},
		{token, "http://LOCALHOST.:7000", true},
		{token, "http://[::1]:7000", true},
		{token, "http://[::ffff:127.0.0.1]:7000", true},
		{token, "http://0.0.0.0:7000", true},
		{link, "http://127.0.0.1:7000", true},
		{filepath.Join(running, "token"), "http://127.0.0.1:7000", true},
		{token, "https://api.instruxi.dev", false},
		{token, "http://192.0.2.1:7000", false},
		{filepath.Join(other, "token"), "http://127.0.0.1:7000", false},
		{filepath.Join(lite, "other"), "http://127.0.0.1:7000", false},
	} {
		if got := liteGuardFor(c.key, c.base) != nil; got != c.want {
			t.Errorf("guard for %s at %s = %v, want %v", c.key, c.base, got, c.want)
		}
	}
}

// Any other key file still goes to the server it is given with.
func TestOtherKeyFileOnLoopbackIsSent(t *testing.T) {
	l := &litePort{}
	srv := httptest.NewServer(l)
	defer srv.Close()
	kf := filepath.Join(t.TempDir(), "token")
	writeFile(t, kf, "their-key", 0o600)
	if _, err := liteClient(t, srv.URL, kf).graph(context.Background(), "g"); err != nil {
		t.Fatal(err)
	}
	if _, keys, _ := l.sent(); len(keys) != 1 || keys[0] != "their-key" {
		t.Fatalf("keys sent = %v", keys)
	}
}

func TestLiteKeyNotSentWhenLiteIsStoppedOrElsewhere(t *testing.T) {
	l := &litePort{instance: "i"}
	srv := httptest.NewServer(l)
	defer srv.Close()
	home := liteHome(t)
	c := liteClient(t, srv.URL, filepath.Join(home, "token"))

	_, err := c.graph(context.Background(), "g")
	wantNotSent(t, err, "not running")
	port := portOf(t, srv.URL)
	writeRun(t, home, liteRun{PID: os.Getpid(), Port: port%65535 + 1, Instance: "i"})
	_, err = c.graph(context.Background(), "g")
	wantNotSent(t, err, "it runs on port")
	writeFile(t, filepath.Join(home, "run.json"), "{", 0o600)
	_, err = c.graph(context.Background(), "g")
	wantNotSent(t, err, "cannot be read")

	if paths, _, _ := l.sent(); len(paths) != 0 {
		t.Fatalf("the listener was sent %v", paths)
	}
}

// guardedClient has the check of a system that cannot tell who holds a port.
func guardedClient(base, home string, holder func(liteRun, netip.AddrPort, string) (uint64, error), health bool) *client {
	token := filepath.Join(home, "token")
	return newClient(base, &keyFile{path: token, key: dummyLiteKey,
		lite: &liteGuard{token: token, holder: holder, askHealth: health}})
}

func TestLiteHealthIsAskedBeforeTheKeyIsSent(t *testing.T) {
	l := &litePort{instance: "one"}
	srv := httptest.NewServer(l)
	defer srv.Close()
	home := liteHome(t)
	alive := func(liteRun, netip.AddrPort, string) (uint64, error) { return 0, nil }
	c := guardedClient(srv.URL, home, alive, true)

	writeRun(t, home, liteRun{PID: os.Getpid(), Port: portOf(t, srv.URL), Instance: "two"})
	_, err := c.graph(context.Background(), "g")
	wantNotSent(t, err, "not the Lite that wrote run.json")
	if _, keys, _ := l.sent(); len(keys) != 0 {
		t.Fatal("the key went to a program with another instance id")
	}

	writeRun(t, home, liteRun{PID: os.Getpid(), Port: portOf(t, srv.URL), Instance: "one"})
	for range 2 {
		if g, err := c.graph(context.Background(), "g"); err != nil || g.Name != "plan" {
			t.Fatalf("graph = %+v, %v", g, err)
		}
	}
	paths, keys, conns := l.sent()
	// The refused connection and the good one: the requests used the one checked.
	if len(paths) != 4 || len(keys) != 2 || conns != 2 {
		t.Fatalf("paths %v, %d keys, %d connections", paths, len(keys), conns)
	}
}

func TestLitePortChangingHandsWhileConnecting(t *testing.T) {
	l := &litePort{instance: "i"}
	srv := httptest.NewServer(l)
	defer srv.Close()
	home := liteHome(t)
	writeRun(t, home, liteRun{PID: os.Getpid(), Port: portOf(t, srv.URL), Instance: "i"})
	n := uint64(0)
	c := guardedClient(srv.URL, home, func(liteRun, netip.AddrPort, string) (uint64, error) { n++; return n, nil }, false)
	_, err := c.graph(context.Background(), "g")
	wantNotSent(t, err, "changed hands")

	calls := 0
	c = guardedClient(srv.URL, home, func(liteRun, netip.AddrPort, string) (uint64, error) {
		if calls++; calls == 2 {
			return 0, errors.New("gone")
		}
		return 1, nil
	}, false)
	_, err = c.graph(context.Background(), "g")
	wantNotSent(t, err, "gone")
	if paths, _, _ := l.sent(); len(paths) != 0 {
		t.Fatalf("the listener was sent %v", paths)
	}
}

// A port that accepts and never answers must not outlast the request.
func TestLiteHealthStopsWithTheRequest(t *testing.T) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	home := liteHome(t)
	base := "http://" + ln.Addr().String()
	writeRun(t, home, liteRun{PID: os.Getpid(), Port: portOf(t, base), Instance: "i"})
	c := guardedClient(base, home, func(liteRun, netip.AddrPort, string) (uint64, error) { return 0, nil }, true)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := c.graph(ctx, "g"); err == nil {
		t.Fatal("no error")
	}
}
