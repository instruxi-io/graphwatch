package main

import (
	"fmt"
	"net/netip"
	"syscall"
)

const liteAskHealth = true

// liteHolder can only tell here that the process run.json names is alive and
// one this user may open. Who holds the port is not something the standard
// library can ask Windows, so a program that takes the port while that process
// lives, and repeats its instance id, passes.
func liteHolder(run liteRun, _ netip.AddrPort, _ string) (uint64, error) {
	gone := fmt.Errorf("Graph Watch Lite is not running (process %d in run.json is gone)", run.PID)
	h, err := syscall.OpenProcess(syscall.SYNCHRONIZE, false, uint32(run.PID))
	if err != nil {
		return 0, gone
	}
	defer syscall.CloseHandle(h)
	// An ended process can still be opened while something holds a handle to
	// it; waiting on it returns at once, and on a live one times out.
	if ev, err := syscall.WaitForSingleObject(h, 0); err != nil || ev != syscall.WAIT_TIMEOUT {
		return 0, gone
	}
	return 0, nil
}
