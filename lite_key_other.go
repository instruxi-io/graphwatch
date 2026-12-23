//go:build !linux && !windows

package main

import (
	"fmt"
	"net/netip"
	"syscall"
)

const liteAskHealth = true

// liteHolder can only tell here that the process run.json names is alive and
// this user's (signal 0 is refused for another's). Who holds the port is not
// something the standard library can ask macOS or a BSD, so a program that
// takes the port while that process lives, and repeats its instance id, passes.
func liteHolder(run liteRun, _ netip.AddrPort, _ string) (uint64, error) {
	if err := syscall.Kill(run.PID, 0); err != nil {
		return 0, fmt.Errorf("Graph Watch Lite is not running (process %d in run.json: %w)", run.PID, err)
	}
	return 0, nil
}
