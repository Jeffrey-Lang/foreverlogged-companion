package core

import (
	"os"
	"strings"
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

// A rewrite of the same size is a change too: the time of writing differs.
func TestSavedWatchSeesARewriteOfTheSameSize(t *testing.T) {
	wow := t.TempDir()
	written := time.Date(2026, 12, 27, 20, 0, 0, 0, time.UTC)
	gameWrites(t, wow, "A", actionsFile("a1^account.remind^1798300000^ashen-vale^1"), written)
	var w savedWatch
	w.look(wow, watchNow)
	gameWrites(t, wow, "A", actionsFile("a2^account.remind^1798300060^ashen-vale^0"), written.Add(time.Minute))
	if w.look(wow, watchNow.Add(time.Second)) || !w.fresh {
		t.Fatal("a rewrite of the same size did not show")
	}
	if !w.look(wow, watchNow.Add(2*time.Second)) {
		t.Fatal("a rewrite of the same size did not count a second later")
	}
}

// see is the look that the fast loop and a round share: whoever looks says how the files look now, and hears whether
// they are at rest.
func TestSavedWatchSee(t *testing.T) {
	written := time.Date(2026, 12, 27, 20, 0, 0, 0, time.UTC)
	before := map[string]fileLook{"A": {mod: written, size: 10}}
	after := map[string]fileLook{"A": {mod: written.Add(time.Hour), size: 10}}
	var w savedWatch
	// At the first look nothing is known of a write: the files count as at rest, so the round at the start reads.
	if rest, settled, changed := w.see(before, watchNow); !rest || settled || changed {
		t.Fatalf("the first look: rest %v, settled %v, changed %v", rest, settled, changed)
	}
	if rest, settled, changed := w.see(before, watchNow.Add(time.Millisecond)); !rest || settled || changed {
		t.Fatalf("a moment later, nothing changed: rest %v, settled %v, changed %v", rest, settled, changed)
	}
	// The game wrote: not at rest until a second went by without another change.
	if rest, settled, changed := w.see(after, watchNow.Add(10*time.Second)); rest || settled || !changed {
		t.Fatalf("a change: rest %v, settled %v, changed %v", rest, settled, changed)
	}
	if rest, settled, changed := w.see(after, watchNow.Add(10*time.Second+savedSettle-time.Millisecond)); rest || settled || changed {
		t.Fatalf("not yet a second: rest %v, settled %v, changed %v", rest, settled, changed)
	}
	// At rest again. That it settled is told once, to whoever looks first.
	if rest, settled, changed := w.see(after, watchNow.Add(10*time.Second+savedSettle)); !rest || !settled || changed {
		t.Fatalf("a second later: rest %v, settled %v, changed %v", rest, settled, changed)
	}
	if rest, settled, _ := w.see(after, watchNow.Add(12*time.Second)); !rest || settled {
		t.Fatalf("the look after that: rest %v, settled %v", rest, settled)
	}
}

// later sets the companion's clock to d after watchNow and returns that time: in a test with rounds and turns of the
// fast loop, both tell the same time.
func later(clock *time.Time, d time.Duration) time.Time {
	*clock = watchNow.Add(d)
	return *clock
}

func TestWatchTickSendsWhatTheGameWroteWithinSeconds(t *testing.T) {
	s := newFakeSite(t)
	s.stamp = "A"
	clock := setClock(t, watchNow)
	e, wow := siteEngine(t, s.URL)
	written := time.Date(2026, 12, 27, 20, 0, 0, 0, time.UTC)
	gameWrites(t, wow, "A", actionsFile(), written)
	e.round() // the round at the start
	e.watchTick(watchNow)
	if poked(e) || e.saved.fresh {
		t.Fatal("the first look asked for a round")
	}
	// The player signs up in game and reloads: the game writes the saved variables.
	gameWrites(t, wow, "A", actionsFile(signup("a1")), written.Add(time.Hour))
	e.watchTick(later(clock, time.Second))
	if poked(e) || !e.saved.fresh {
		t.Fatal("the change was acted on before the file settled")
	}
	// A round that comes by while the game may still be writing leaves the saved variables alone.
	e.round()
	if s.hits(actionsPath) != 0 || e.State().Status != "ok" {
		t.Fatalf("a round read the saved variables while they were being written: %s", s.asked())
	}
	// A second later the file still looks the same: a round is asked for, and it sends the signup.
	e.watchTick(later(clock, 2*time.Second))
	if !poked(e) || e.saved.fresh {
		t.Fatal("no round was asked for once the file settled")
	}
	e.round()
	if s.hits(actionsPath) != 1 || !strings.Contains(s.body(actionsPath, 0), `"id":"a1"`) {
		t.Fatalf("the signup did not go: %s", s.asked())
	}
	if !strings.Contains(dataOf(t, wow), "ForeverLoggedAcks = \"a1\"") || hasLog(e, "Sent 1 change made in game to the site.") != 1 {
		t.Fatalf("log %v", logTexts(e))
	}
	e.watchTick(later(clock, 3*time.Second))
	if poked(e) {
		t.Fatal("a second round was asked for the same change")
	}
}

// A file read half looks like an addon that dropped its entries: the companion would forget its acks and send
// everything again. While the game writes, a round does not look.
func TestARoundKeepsItsAcksWhileTheGameWrites(t *testing.T) {
	s := newFakeSite(t)
	clock := setClock(t, watchNow)
	e, wow := siteEngine(t, s.URL)
	written := time.Date(2026, 12, 27, 20, 0, 0, 0, time.UTC)
	gameWrites(t, wow, "A", actionsFile(signup("a1")), written)
	e.round()
	e.watchTick(watchNow)
	if len(e.cfg.Acked) != 1 || s.hits(actionsPath) != 1 {
		t.Fatalf("acked %v after %s", e.cfg.Acked, s.asked())
	}
	// The game starts writing the file again: for a moment it holds only its beginning.
	gameWrites(t, wow, "A", "ForeverLoggedDB = {\r\n", written.Add(time.Hour))
	e.watchTick(later(clock, time.Second))
	e.round()
	if len(e.cfg.Acked) != 1 || !strings.Contains(dataOf(t, wow), "ForeverLoggedAcks = \"a1\"") {
		t.Fatalf("the ack was forgotten: %v", e.cfg.Acked)
	}
	// The whole file is there, with the action still in it: nothing goes again.
	gameWrites(t, wow, "A", actionsFile(signup("a1")), written.Add(time.Hour))
	e.watchTick(later(clock, 2*time.Second))
	e.watchTick(later(clock, 3*time.Second))
	if !poked(e) {
		t.Fatal("no round was asked for once the file settled")
	}
	e.round()
	if s.hits(actionsPath) != 1 || len(e.cfg.Acked) != 1 {
		t.Fatalf("the action went again: %s", s.asked())
	}
}

// The fast loop looks once a second. A round that comes by in between looks for itself first: when a file is not as it
// was at the look before, the game wrote just now and may not be done.
func TestARoundDoesNotReadWhatWasWrittenJustNow(t *testing.T) {
	s := newFakeSite(t)
	clock := setClock(t, watchNow)
	e, wow := siteEngine(t, s.URL)
	written := time.Date(2026, 12, 27, 20, 0, 0, 0, time.UTC)
	gameWrites(t, wow, "A", actionsFile(), written)
	e.round()
	e.watchTick(watchNow)
	gameWrites(t, wow, "A", actionsFile(signup("a1")), written.Add(time.Hour))
	e.round()
	if s.hits(actionsPath) != 0 {
		t.Fatalf("a round read a file the game had only just written: %s", s.asked())
	}
	// The fast loop finds the file as the round saw it, a second later: it asks for the round that sends.
	e.watchTick(later(clock, time.Second))
	if !poked(e) {
		t.Fatal("no round was asked for once the file settled")
	}
	e.round()
	if s.hits(actionsPath) != 1 {
		t.Fatalf("the signup did not go: %s", s.asked())
	}
}

// The fast loop may be waiting on something, such as a request that hangs. A round does not need it: once it has seen
// the files the same for a second itself, it reads them.
func TestARoundReadsWithoutTheFastLoop(t *testing.T) {
	s := newFakeSite(t)
	s.stamp = "A"
	clock := setClock(t, watchNow)
	e, wow := siteEngine(t, s.URL)
	written := time.Date(2026, 12, 27, 20, 0, 0, 0, time.UTC)
	gameWrites(t, wow, "A", actionsFile(), written)
	e.round()
	e.watchTick(watchNow) // the fast loop's last look
	gameWrites(t, wow, "A", actionsFile(signup("a1")), written.Add(time.Hour))
	later(clock, 30*time.Second)
	e.round() // the first round that sees the change: the game may still be writing
	if s.hits(actionsPath) != 0 {
		t.Fatalf("the first round after the change read the file: %s", s.asked())
	}
	later(clock, 60*time.Second)
	e.round() // the same look half a minute later
	if s.hits(actionsPath) != 1 {
		t.Fatalf("the round did not read without the fast loop: %s", s.asked())
	}
}

// Trouble with a whole request is logged once. A round that left the saved variables alone says nothing about it, so
// the round after it does not log the same trouble again.
func TestARoundThatLeftTheSavedVariablesAloneKeepsWhatWasSaid(t *testing.T) {
	s := newFakeSite(t)
	s.status[actionsPath] = 404
	s.status["/api/companion/loot"] = 400
	clock := setClock(t, watchNow)
	e, wow := siteEngine(t, s.URL)
	written := time.Date(2026, 12, 27, 20, 0, 0, 0, time.UTC)
	gameWrites(t, wow, "A", actionsFile(signup("a1"))+lootFile(award(1, 1)), written)
	e.round()
	e.watchTick(watchNow)
	gameWrites(t, wow, "A", actionsFile(signup("a1"), signup("a2"))+lootFile(award(1, 1)), written.Add(time.Hour))
	e.watchTick(later(clock, time.Second))
	e.round() // the game is writing: this round leaves the saved variables alone
	e.watchTick(later(clock, 2*time.Second))
	e.round()
	if s.hits(actionsPath) != 2 || s.hits("/api/companion/loot") != 2 {
		t.Fatalf("asked %q", s.asked())
	}
	for _, said := range []string{
		"Changes made in game are waiting: this site cannot take them yet.",
		"The site did not take the loot awards (it answered 400).",
	} {
		if hasLog(e, said) != 1 {
			t.Fatalf("%q is in the log %d times: %v", said, hasLog(e, said), logTexts(e))
		}
	}
}

func TestTickLooksEverySecondAndDoesTheRestEveryFive(t *testing.T) {
	s := newFakeSite(t)
	s.stamp = "A"
	clock := setClock(t, watchNow)
	e, wow := siteEngine(t, s.URL)
	written := time.Date(2026, 12, 27, 20, 0, 0, 0, time.UTC)
	gameWrites(t, wow, "A", actionsFile(), written)
	e.round()
	asks := s.hits(stampPath)
	e.tick(watchNow) // the first turn does everything once
	if s.hits(stampPath) != asks+1 {
		t.Fatalf("the first turn did not ask the stamp: %s", s.asked())
	}
	gameWrites(t, wow, "A", actionsFile(signup("a1")), written.Add(time.Hour))
	e.tick(later(clock, 1*time.Second))
	e.tick(later(clock, 2*time.Second))
	if !poked(e) {
		t.Fatal("the saved variables are not looked at every second")
	}
	e.tick(later(clock, 3*time.Second))
	e.tick(later(clock, 4*time.Second))
	if s.hits(stampPath) != asks+1 {
		t.Fatalf("the stamp was asked within five seconds: %s", s.asked())
	}
	e.tick(later(clock, 5*time.Second))
	if s.hits(stampPath) != asks+2 {
		t.Fatalf("the stamp was not asked after five seconds: %s", s.asked())
	}
}

func TestTickWithoutALink(t *testing.T) {
	s := newFakeSite(t)
	e, wow := siteEngine(t, s.URL)
	e.mu.Lock()
	e.cfg.Token = ""
	e.mu.Unlock()
	gameWrites(t, wow, "A", actionsFile(signup("a1")), watchNow)
	e.tick(watchNow)
	e.tick(watchNow.Add(5 * time.Second))
	if poked(e) || s.asked() != "" {
		t.Fatalf("an unlinked companion asked the site: %q", s.asked())
	}
}
