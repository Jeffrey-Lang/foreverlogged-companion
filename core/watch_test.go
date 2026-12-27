package core

import (
	"os"
	"testing"
	"time"
)

var watchNow = time.Date(2026, 12, 27, 21, 0, 0, 0, time.UTC)

// gameWrites puts body in an account's saved variables file, as written at the given time.
func gameWrites(t *testing.T, wow, account, body string, at time.Time) {
	t.Helper()
	writeSaved(t, wow, account, body)
	if err := os.Chtimes(savedPath(wow, account), at, at); err != nil {
		t.Fatal(err)
	}
}

func TestSavedWatchWaitsUntilTheFilesSettled(t *testing.T) {
	wow := t.TempDir()
	written := time.Date(2026, 12, 27, 20, 0, 0, 0, time.UTC)
	gameWrites(t, wow, "A", actionsFile(), written)
	var w savedWatch
	// What is there at the first look is not a change: the round at the start reads it anyway.
	if w.look(wow, watchNow) || w.fresh {
		t.Fatal("the first look reported a change")
	}
	if w.look(wow, watchNow.Add(time.Second)) || w.fresh {
		t.Fatal("an untouched file reported a change")
	}
	// The game writes: the change shows, but it only counts once the file has looked the same for a second.
	gameWrites(t, wow, "A", actionsFile(signup("a1")), written.Add(time.Hour))
	if w.look(wow, watchNow.Add(2*time.Second)) || !w.fresh {
		t.Fatal("a change counted at once (or did not show)")
	}
	if w.look(wow, watchNow.Add(2*time.Second+savedSettle-time.Millisecond)) || !w.fresh {
		t.Fatal("a change counted before it settled")
	}
	if !w.look(wow, watchNow.Add(2*time.Second+savedSettle)) || w.fresh {
		t.Fatal("a settled change did not count")
	}
	if w.look(wow, watchNow.Add(4*time.Second)) {
		t.Fatal("the same change counted twice")
	}
}

func TestSavedWatchStartsOverWhileTheGameKeepsWriting(t *testing.T) {
	wow := t.TempDir()
	written := time.Date(2026, 12, 27, 20, 0, 0, 0, time.UTC)
	gameWrites(t, wow, "A", actionsFile(), written)
	var w savedWatch
	w.look(wow, watchNow)
	// Half a file, then the whole one: the wait starts over with every look that finds it different.
	gameWrites(t, wow, "A", "ForeverLoggedDB = {\r\n", written.Add(time.Hour))
	if w.look(wow, watchNow.Add(time.Second)) {
		t.Fatal("half a file counted")
	}
	gameWrites(t, wow, "A", actionsFile(signup("a1")), written.Add(time.Hour))
	if w.look(wow, watchNow.Add(2*time.Second)) || !w.fresh {
		t.Fatal("a file that grew (at the same time of writing) counted as settled")
	}
	if !w.look(wow, watchNow.Add(3*time.Second)) {
		t.Fatal("the whole file did not count a second later")
	}
	// The game replaces the file: gone for a moment, then back.
	if err := os.Remove(savedPath(wow, "A")); err != nil {
		t.Fatal(err)
	}
	if w.look(wow, watchNow.Add(4*time.Second)) || !w.fresh {
		t.Fatal("a file that is gone counted as settled")
	}
	gameWrites(t, wow, "A", actionsFile(signup("a1"), signup("a2")), written.Add(2*time.Hour))
	if w.look(wow, watchNow.Add(5*time.Second)) {
		t.Fatal("a file that just came back counted as settled")
	}
	if !w.look(wow, watchNow.Add(6*time.Second)) {
		t.Fatal("the file that came back did not count a second later")
	}
	// Another account logs out for the first time: its new file is a change too.
	gameWrites(t, wow, "B", actionsFile(), written.Add(3*time.Hour))
	if w.look(wow, watchNow.Add(7*time.Second)) || !w.look(wow, watchNow.Add(8*time.Second)) {
		t.Fatal("a new account's file did not count a second later")
	}
	// A folder without saved variables never reports one.
	var empty savedWatch
	dir := t.TempDir()
	if empty.look(dir, watchNow) || empty.look(dir, watchNow.Add(time.Minute)) {
		t.Fatal("an empty folder reported a change")
	}
}
