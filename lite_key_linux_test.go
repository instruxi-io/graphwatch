package main

import (
	"bufio"
	"context"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestLiteStandIn is not a test: it is the process the tests below start to
// stand in for Lite, on the address in LITE_STAND_IN.
func TestLiteStandIn(t *testing.T) {
	addr := os.Getenv("LITE_STAND_IN")
	if addr == "" {
		t.Skip("started by the other tests")
	}
	ln, err := net.Listen("tcp4", addr)
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout.WriteString("listening " + ln.Addr().String() + "\n")
	_ = http.Serve(ln, &litePort{instance: "i"})
}

// startLite starts the stand-in and writes its run.json, as Lite does.
func startLite(t *testing.T, home, addr string) (base string, stop func()) {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestLiteStandIn$")
	cmd.Env = append(os.Environ(), "LITE_STAND_IN="+addr)
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	stop = func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }
	t.Cleanup(stop)
	line, _ := bufio.NewReader(out).ReadString('\n')
	at, ok := strings.CutPrefix(strings.TrimSpace(line), "listening ")
	if !ok {
		t.Fatalf("the stand-in said %q", line)
	}
	base = "http://" + at
	writeRun(t, home, liteRun{PID: cmd.Process.Pid, Port: portOf(t, base), Instance: "i"})
	return base, stop
}

// One client outlives Lite, as a view does: Lite dies, another program takes
// the port and repeats the instance id, and Lite comes back.
func TestLiteKeyStaysWithLiteAcrossALongRun(t *testing.T) {
	home := liteHome(t)
	base, stop := startLite(t, home, "127.0.0.1:0")
	addr := strings.TrimPrefix(base, "http://")
	c := liteClient(t, base, filepath.Join(home, "token"))
	ctx := context.Background()
	if _, err := c.graph(ctx, "g"); err != nil {
		t.Fatalf("Lite itself was refused: %v", err)
	}
	byName := liteClient(t, "http://localhost:"+strings.Split(addr, ":")[1], filepath.Join(home, "token"))
	if _, err := byName.graph(ctx, "g"); err != nil {
		t.Fatalf("Lite by the name localhost was refused: %v", err)
	}

	stop() // a crash: run.json stays
	ln, err := net.Listen("tcp4", addr)
	if err != nil {
		t.Fatal(err)
	}
	impostor := &litePort{instance: "i"}
	srv := &http.Server{Handler: impostor}
	go func() { _ = srv.Serve(ln) }()
	defer srv.Close()

	_, err = c.graph(ctx, "g")
	wantNotSent(t, err, "is gone")

	// The dead process's number goes to another program.
	other := exec.Command("sleep", "60")
	if err := other.Start(); err != nil {
		t.Skip("no sleep here")
	}
	defer func() { _ = other.Process.Kill(); _ = other.Wait() }()
	writeRun(t, home, liteRun{PID: other.Process.Pid, Port: portOf(t, base), Instance: "i"})
	_, err = c.graph(ctx, "g")
	wantNotSent(t, err, "held by another program")

	// The stream reconnects by itself, so it has to refuse by itself.
	sctx, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
	defer cancel()
	c.stream(sctx, "g", func(sseEvent) { t.Error("an event from the impostor") }, func(string) {})

	if paths, _, _ := impostor.sent(); len(paths) != 0 {
		t.Fatalf("the impostor was sent %v", paths)
	}

	srv.Close()
	startLite(t, home, addr)
	if _, err := c.graph(ctx, "g"); err != nil {
		t.Fatalf("Lite back on its port was refused: %v", err)
	}
}

func TestHeldByIsTheKeysOwner(t *testing.T) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	addr := netip.MustParseAddrPort(ln.Addr().String())
	run := liteRun{PID: os.Getpid(), Port: int(addr.Port())}
	me := uint32(os.Getuid())
	if n, err := heldBy(run, addr, me); err != nil || n == 0 {
		t.Fatalf("heldBy = %d, %v", n, err)
	}
	if _, err := heldBy(run, addr, me+1); err == nil || !strings.Contains(err.Error(), "another user") {
		t.Fatalf("err = %v, want another user's program refused", err)
	}
}

func TestParseListeners(t *testing.T) {
	// 7717 is 1E25. Little-endian words, so only checked where /proc prints them so.
	if a, ok := procAddr("0100007F"); !ok || a.String() != "127.0.0.1" {
		t.Skip("another byte order")
	}
	const table = `  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode
   0: 0100007F:1E25 00000000:0000 0A 00000000:00000000 00:00000000 00000000  1001        0 111 1 0 100 0 0 10 0
   1: 0100007F:1E25 0100007F:9C40 01 00000000:00000000 00:00000000 00000000  1002        0 222 1 0 20 4 30 10 -1
   2: 0100007F:1E26 00000000:0000 0A 00000000:00000000 00:00000000 00000000  1003        0 333 1 0 100 0 0 10 0
   3: 0000000000000000FFFF00000100007F:1E25 00000000000000000000000000000000:0000 0A 00000000:00000000 00:00000000 00000000  1004        0 444 1 0 100 0 0 10 0
   4: 00000000000000000000000001000000:1E25 00000000000000000000000000000000:0000 0A 00000000:00000000 00:00000000 00000000  1005        0 555 1 0 100 0 0 10 0
   short line
`
	got := parseListeners(table, 7717)
	lo := netip.MustParseAddr("127.0.0.1")
	want := []listener{{lo, 1001, 111}, {lo, 1004, 444}, {netip.MustParseAddr("::1"), 1005, 555}}
	if len(got) != len(want) {
		t.Fatalf("got %+v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("listener %d = %+v, want %+v", i, got[i], want[i])
		}
	}
}
