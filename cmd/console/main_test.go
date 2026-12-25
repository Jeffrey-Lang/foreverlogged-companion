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
}
