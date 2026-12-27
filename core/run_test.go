package core

import (
	"strings"
	"testing"
	"time"
)

// The real loops with real time, once. Every other test takes the turns of the loops itself, with a clock of its own;
// this one proves that Run ties them together: what the game wrote is on the site within seconds, what changed on the
// site is fetched within seconds, and nothing is fetched while nothing changes. It takes about ten seconds: go test
// -short skips it.
func TestRunWithTheRealLoops(t *testing.T) {
	if testing.Short() {
		t.Skip("about ten seconds of real time")
	}
	s := newFakeSite(t)
	s.stamp = "A"
	e, wow := siteEngine(t, s.URL)
	writeSaved(t, wow, "A", actionsFile())
	done := make(chan struct{})
	go func() {
		e.Run()
		close(done)
	}()
	// Run ends when it is told to, so its loops do not go on under the tests that follow.
	defer func() {
		e.Stop()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Error("Run did not end after Stop")
		}
	}()
	wait := func(what string, ok func() bool, max time.Duration) time.Duration {
		t.Helper()
		start := time.Now()
		for !ok() {
			if time.Since(start) > max {
				t.Fatalf("%s: not within %v; the site was asked %q", what, max, s.asked())
			}
			time.Sleep(20 * time.Millisecond)
		}
		return time.Since(start)
	}
	wait("the round at the start", func() bool { return s.hits(syncPath) == 1 }, 3*time.Second)

	// The player signs up in game and reloads.
	writeSaved(t, wow, "A", actionsFile(signup("a1")))
	took := wait("the signup on the site", func() bool { return s.hits(actionsPath) == 1 }, 5*time.Second)
	t.Logf("on the site %v after the game wrote", took.Round(10*time.Millisecond))
	wait("the site's answer in the data file", func() bool { return strings.Contains(dataOf(t, wow), `ForeverLoggedAcks = "a1"`) }, 2*time.Second)

	// Something changes on the site.
	fetches := s.hits(syncPath)
	s.set(func() { s.stamp, s.text = "B", "FS1^1800000999^Tamsin\ng^ashen-vale^Ashen Vale^officer^1" })
	took = wait("the site's change in the data file", func() bool { return strings.Contains(dataOf(t, wow), "^officer^1") }, 8*time.Second)
	t.Logf("in the data file %v after the site changed", took.Round(10*time.Millisecond))
	if s.hits(syncPath) != fetches+1 {
		t.Fatalf("%d fetches for one change", s.hits(syncPath)-fetches)
	}

	// Nothing changes: the stamp is asked, the text is not fetched.
	fetches, asks := s.hits(syncPath), s.hits(stampPath)
	time.Sleep(6 * time.Second)
	if s.hits(syncPath) != fetches || s.hits(stampPath) == asks {
		t.Fatalf("six quiet seconds: %d fetches and %d stamp asks; the site was asked %q", s.hits(syncPath)-fetches, s.hits(stampPath)-asks, s.asked())
	}
}
