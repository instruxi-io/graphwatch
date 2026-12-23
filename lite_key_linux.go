package main

import (
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

// The kernel names the holder of the port, which no program can imitate, so
// the Health call would add nothing.
const liteAskHealth = false

// liteHolder checks that the listener on addr belongs to the user who owns
// Lite's key and is held by the process run.json names. It returns the
// socket's inode.
//
// The table is this process's own (/proc/self), not the other's: a process in
// another network namespace can hold the same port number there.
func liteHolder(run liteRun, addr netip.AddrPort, token string) (uint64, error) {
	owner, err := fileOwner(token)
	if err != nil {
		return 0, err
	}
	runOwner, err := fileOwner(filepath.Join(filepath.Dir(token), "run.json"))
	if err != nil {
		return 0, err
	}
	if runOwner != owner {
		return 0, errors.New("run.json and the key belong to different users")
	}
	return heldBy(run, addr, owner)
}

// heldBy is liteHolder for a known owner of the key.
func heldBy(run liteRun, addr netip.AddrPort, owner uint32) (uint64, error) {
	proc := "/proc/" + strconv.Itoa(run.PID)
	if _, err := os.Stat(proc); err != nil {
		return 0, fmt.Errorf("Graph Watch Lite is not running (process %d in run.json is gone)", run.PID)
	}
	l, err := listenerOn(addr)
	if err != nil {
		return 0, err
	}
	if l.uid != owner {
		return 0, fmt.Errorf("port %d is held by another user's program", run.Port)
	}
	held, err := holdsSocket(proc, l.inode)
	if errors.Is(err, fs.ErrPermission) {
		// A process can keep its files from its own user too (a binary with
		// capabilities). The listener is still that user's, by the kernel.
		return l.inode, nil
	}
	if err != nil {
		return 0, fmt.Errorf("process %d in run.json cannot be read: %w", run.PID, err)
	}
	if !held {
		return 0, fmt.Errorf("port %d is held by another program, not the Lite that wrote run.json", run.Port)
	}
	return l.inode, nil
}

func fileOwner(path string) (uint32, error) {
	fi, err := os.Stat(path)
	if err != nil {
		return 0, err
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, fmt.Errorf("the owner of %s cannot be read", path)
	}
	return st.Uid, nil
}

type listener struct {
	addr  netip.Addr
	uid   uint32
	inode uint64
}

// listenerOn finds the socket that a connection to addr reaches: one bound to
// that address, else one bound to every address, as the kernel chooses.
func listenerOn(addr netip.AddrPort) (listener, error) {
	var wide *listener
	read := false
	for _, name := range []string{"tcp", "tcp6"} {
		b, err := os.ReadFile("/proc/self/net/" + name)
		if err != nil {
			continue // no IPv6 in the kernel, or no /proc
		}
		read = true
		for _, l := range parseListeners(string(b), addr.Port()) {
			if l.addr == addr.Addr() {
				return l, nil
			}
			if l.addr.IsUnspecified() && wide == nil {
				wide = &l
			}
		}
	}
	switch {
	case wide != nil:
		return *wide, nil
	case !read:
		return listener{}, errors.New("who holds its port cannot be told: /proc/self/net/tcp cannot be read")
	}
	return listener{}, fmt.Errorf("nothing listens on %s", addr)
}

// parseListeners reads the listening sockets on port from /proc/net/tcp or
// tcp6: "sl local rem st tx:rx tr:when retrnsmt uid timeout inode ...".
func parseListeners(table string, port uint16) []listener {
	var out []listener
	for _, line := range strings.Split(table, "\n") {
		f := strings.Fields(line)
		if len(f) < 10 || f[3] != "0A" { // TCP_LISTEN
			continue
		}
		host, p, _ := strings.Cut(f[1], ":")
		if n, err := strconv.ParseUint(p, 16, 16); err != nil || uint16(n) != port {
			continue
		}
		a, ok := procAddr(host)
		uid, err1 := strconv.ParseUint(f[7], 10, 32)
		inode, err2 := strconv.ParseUint(f[9], 10, 64)
		if ok && err1 == nil && err2 == nil && inode != 0 {
			out = append(out, listener{a, uint32(uid), inode})
		}
	}
	return out
}

// procAddr reads an address as /proc prints it: 32-bit words, each in the
// machine's own byte order.
func procAddr(s string) (netip.Addr, bool) {
	b, err := hex.DecodeString(s)
	if err != nil || len(b)%4 != 0 {
		return netip.Addr{}, false
	}
	for i := 0; i < len(b); i += 4 {
		binary.NativeEndian.PutUint32(b[i:], binary.BigEndian.Uint32(b[i:]))
	}
	a, ok := netip.AddrFromSlice(b)
	return a.Unmap(), ok
}

// holdsSocket says whether the process has the socket open.
func holdsSocket(proc string, inode uint64) (bool, error) {
	fds, err := os.ReadDir(proc + "/fd")
	if err != nil {
		return false, err
	}
	want := "socket:[" + strconv.FormatUint(inode, 10) + "]"
	for _, fd := range fds {
		to, err := os.Readlink(proc + "/fd/" + fd.Name())
		if errors.Is(err, fs.ErrPermission) {
			return false, err
		}
		if err == nil && to == want {
			return true, nil
		}
	}
	return false, nil
}
