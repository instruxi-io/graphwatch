//go:build !windows

package main

import (
	"os"
	"os/signal"
	"syscall"
)

// stopSignals end a command the way Ctrl-C does. SIGHUP is among them because
// closing a terminal, or a pane in a multiplexer such as Herdr, sends it (Herdr
// 0.9.5 sends it twice, about 40 ms apart, and never SIGTERM): the view must
// leave the alternate screen and exit 0, not die with the terminal still in it.
var stopSignals = []os.Signal{os.Interrupt, syscall.SIGTERM, syscall.SIGHUP}

// keepHangup keeps one SIGHUP subscription for the life of the process. A
// context from signal.NotifyContext unsubscribes when it is stopped, and from
// then on Go's default for SIGHUP (exit at once) would apply again: the second
// SIGHUP of a closing pane could kill the process half way through putting the
// terminal back. While this subscription exists, a SIGHUP never kills.
func keepHangup() {
	sink := make(chan os.Signal, 1) // never read: signal drops what does not fit
	signal.Notify(sink, syscall.SIGHUP)
}

// notifyResize delivers SIGWINCH, the terminal's "my size changed", to ch.
func notifyResize(ch chan<- os.Signal) { signal.Notify(ch, syscall.SIGWINCH) }
