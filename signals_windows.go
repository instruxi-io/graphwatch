//go:build windows

package main

import (
	"os"
	"syscall"
)

// stopSignals: a Windows console has no hang-up or window-change signal; the
// size is re-read once a second instead (signals_unix.go has the rest).
var stopSignals = []os.Signal{os.Interrupt, syscall.SIGTERM}

func keepHangup() {}

func notifyResize(chan<- os.Signal) {}
