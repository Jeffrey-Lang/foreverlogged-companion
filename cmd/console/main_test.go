package main

import (
	"fmt"
	"testing"

	"foreverlogged/companion/core"
)

func lines(from, to int) []core.LogLine { // newest first, like the engine's log
	var out []core.LogLine
	for i := to; i >= from; i-- {
		out = append(out, core.LogLine{At: fmt.Sprint(i), Text: fmt.Sprint("line ", i)})
	}
	return out
}

func TestNewLines(t *testing.T) {
	if got := newLines(nil, lines(1, 3)); len(got) != 3 {
		t.Errorf("first look: %d", len(got))
	}
	if got := newLines(lines(1, 3), lines(1, 5)); len(got) != 2 || got[0].Text != "line 5" {
		t.Errorf("growing: %+v", got)
	}
	if got := newLines(lines(1, 3), lines(1, 3)); len(got) != 0 {
		t.Errorf("nothing new: %+v", got)
	}
	// The log is full (40 lines): a new line pushes the oldest out.
	if got := newLines(lines(1, 40), lines(2, 41)); len(got) != 1 || got[0].Text != "line 41" {
		t.Errorf("full: %+v", got)
	}
	if got := newLines(lines(1, 40), lines(4, 43)); len(got) != 3 {
		t.Errorf("full, three new: %+v", got)
	}
	// The same thing happened again: the newest line only got a new time. It is printed again, and nothing else.
	again := lines(1, 3)
	again[0].At = "later"
	if got := newLines(lines(1, 3), again); len(got) != 1 || got[0].Text != "line 3" || got[0].At != "later" {
		t.Errorf("the newest line again: %+v", got)
	}
	// And a new line came after that.
	more := append(lines(4, 4), again...)
	if got := newLines(lines(1, 3), more); len(got) != 2 || got[0].Text != "line 4" || got[1].At != "later" {
		t.Errorf("the newest line again, and a new one: %+v", got)
	}
	// The same with a full log.
	full := lines(1, 40)
	full[0].At = "later"
	if got := newLines(lines(1, 40), full); len(got) != 1 || got[0].Text != "line 40" {
		t.Errorf("full, the newest line again: %+v", got)
	}
}
