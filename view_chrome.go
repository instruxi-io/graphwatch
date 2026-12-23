package main

import (
	"fmt"
	"unicode/utf8"
)

// The top line of the layered and mycelium layouts: the viewer's name, the
// plan's name, who serves the plan, how many things need a person, and the
// stream's state. They used to be written one over the other at fixed
// offsets, so in a narrow pane the right-hand parts landed on the left-hand
// ones and the plan's name was lost. chromeRow places the parts and, when they
// do not all fit, takes whole parts away in a fixed order (least important
// first) and shortens the plan's name last, so no part is written over
// another and the line is never wider than the terminal.

// chromeIn is what the top line says. A part with no text is left out.
type chromeIn struct {
	title    string // the plan's name
	disp     string // who serves the plan ("no dispatcher", "dispatcher: host")
	link     string // the stream: live, reconnecting, ...
	seq      int64
	events   int
	badge    string // "needs you: N"; "" when the view cannot answer
	badgeHot bool   // something needs you: drawn bold and amber
}

type chromeKind int

const (
	chromeBrand chromeKind = iota
	chromeTitle
	chromeDisp
	chromeLink
	chromeBadge
)

// chromePart is one piece of the line at its column. Each part is one run of
// text; its length is its width in cells (the canvas draws one rune a cell).
type chromePart struct {
	kind chromeKind
	x    int
	text string
}

const (
	chromeBrandText = "◉ graphwatch"
	// chromeTitleX is where the plan's name starts after the brand (the brand
	// is 12 cells from column 1, then two blank cells).
	chromeTitleX = 15
	// chromeDispMin is the narrowest the dispatcher's words can be shown:
	// "no dispatcher" whole, or "dispatcher: …" when a host does not fit.
	chromeDispMin = 13
)

// chromeShow says which droppable parts are on the line.
type chromeShow struct{ events, seq, link, brand, disp, badge bool }

// chromeRow places the top line's parts for a terminal w cells wide.
//
// The order parts are given up in, least important first: the events count,
// the seq, the stream's word when it is "live" (a stream that is down keeps
// its word, because that is a warning, not a decoration), the brand, the
// dispatcher's words, and a word for a stream that is not live. Only after
// every one of those is gone is the plan's name shortened, with an ellipsis.
// The needs-you count is never given up while the plan's name has a cell:
// the viewer is drawn at 40 cells and more (tooSmall); under that, the count
// goes before the name is lost altogether.
func chromeRow(w int, in chromeIn) []chromePart {
	in.title, in.disp, in.link = plainCells(in.title), plainCells(in.disp), plainCells(in.link) // measured below as drawn
	show := chromeShow{events: true, seq: true, link: true, brand: true, disp: in.disp != "", badge: in.badge != ""}
	order := []*bool{&show.events, &show.seq}
	if in.link == "live" {
		order = append(order, &show.link)
	}
	order = append(order, &show.brand, &show.disp)
	if in.link != "live" {
		order = append(order, &show.link)
	}
	for _, off := range order {
		if parts, ok := chromePlace(w, in, show, false); ok {
			return parts
		}
		*off = false
	}
	if parts, ok := chromePlace(w, in, show, false); ok {
		return parts
	}
	if parts, ok := chromePlace(w, in, show, true); ok {
		return parts
	}
	show.badge = false // a terminal too narrow for the name beside the count
	parts, _ := chromePlace(w, in, show, true)
	return parts
}

// chromePlace lays the shown parts out. The right-hand parts are packed
// against the right edge (two blank cells there, three between the count and
// the stream); the brand, the plan's name and the dispatcher's words follow
// from the left, each two or three cells apart. It reports false when the
// plan's name, or the dispatcher's words at their narrowest, do not fit
// between the left edge and the right-hand parts; short is true to shorten
// the name to the room there is instead (false then only when it has none).
func chromePlace(w int, in chromeIn, show chromeShow, short bool) ([]chromePart, bool) {
	var parts []chromePart
	rightStart := w - 2
	if show.link {
		right := in.link
		if show.seq {
			right += fmt.Sprintf(" · seq %d", in.seq)
		}
		if show.events {
			right += fmt.Sprintf(" · %d events", in.events)
		}
		rightStart -= utf8.RuneCountInString(right)
		parts = append(parts, chromePart{chromeLink, rightStart, right})
	}
	if show.badge {
		if show.link {
			rightStart -= 3
		}
		rightStart -= utf8.RuneCountInString(in.badge)
		parts = append(parts, chromePart{chromeBadge, rightStart, in.badge})
	}

	x, leftEnd := 1, 1
	if show.brand {
		parts = append(parts, chromePart{chromeBrand, 1, chromeBrandText})
		// An empty name keeps its place, so the dispatcher's words stay where
		// they were.
		x, leftEnd = chromeTitleX, chromeTitleX
	}
	title := in.title
	if tl := utf8.RuneCountInString(title); tl > 0 {
		room := rightStart - 2 - x // two blank cells before the right-hand parts
		if tl > room {
			if !short || room < 1 {
				return nil, false
			}
			title = wfClip(title, room)
			tl = utf8.RuneCountInString(title)
		}
		parts = append(parts, chromePart{chromeTitle, x, title})
		leftEnd = x + tl
	}
	if rightStart < leftEnd+2 {
		return nil, false
	}
	if show.disp {
		dx := leftEnd + 3
		room := rightStart - dx - 2
		if room < min(utf8.RuneCountInString(in.disp), chromeDispMin) {
			return nil, false
		}
		parts = append(parts, chromePart{chromeDisp, dx, wfClip(in.disp, room)})
	}
	return parts, true
}
