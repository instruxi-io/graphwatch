//go:build !windows

package main

import (
	"os"
	"os/signal"
	"syscall"
)

// hangupIgnored is whether SIGHUP was ignored when the process started: under
// nohup, or after a shell's trap with an empty command. It is read here, in a
// variable initialiser, because signal.Notify turns an ignored signal back on
// and from then on signal.Ignored says false. A command that was told to
// outlive its terminal (`nohup graphwatch tail <graph> > log &`) must: so it
// never subscribes to SIGHUP, and the signal stays ignored.
var hangupIgnored = signal.Ignored(syscall.SIGHUP)

// stopSignals end a command the way Ctrl-C does. SIGHUP is among them because
// closing a terminal, or a pane in a multiplexer such as Herdr, sends it (Herdr
// 0.9.5 sends it twice, about 40 ms apart, and never SIGTERM): the view must
// leave the alternate screen and exit 0, not die with the terminal still in it.
// When SIGHUP was ignored at start it is left out, so it stays ignored.
var stopSignals = stopSignalsFor(hangupIgnored)

func stopSignalsFor(ignored bool) []os.Signal {
	s := []os.Signal{os.Interrupt, syscall.SIGTERM}
	if !ignored {
		s = append(s, syscall.SIGHUP)
	}
	return s
}

// keepHangup keeps one SIGHUP subscription for the life of the process. A
// context from signal.NotifyContext unsubscribes when it is stopped, and from
// then on Go's default for SIGHUP (exit at once) would apply again: the second
// SIGHUP of a closing pane could kill the process half way through putting the
// terminal back. While this subscription exists, a SIGHUP never kills. When
// SIGHUP is ignored it does nothing: ignored is already never-kills.
func keepHangup() {
	if hangupIgnored {
		return
	}
	sink := make(chan os.Signal, 1) // never read: signal drops what does not fit
	signal.Notify(sink, syscall.SIGHUP)
}

// notifyResize delivers SIGWINCH, the terminal's "my size changed", to ch.
func notifyResize(ch chan<- os.Signal) { signal.Notify(ch, syscall.SIGWINCH) }
