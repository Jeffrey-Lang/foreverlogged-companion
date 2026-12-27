package core

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var stampNow = time.Date(2026, 12, 27, 20, 0, 0, 0, time.UTC)

// setClock makes the companion's clock the test's until the test ends. The test moves it through the pointer.
func setClock(t *testing.T, at time.Time) *time.Time {
	t.Helper()
	clock := at
	old := now
	now = func() time.Time { return clock }
	t.Cleanup(func() { now = old })
	return &clock
}

func TestCycleFetchesTheTextOnlyWhenItIsNeeded(t *testing.T) {
	s := newFakeSite(t)
	s.stamp = "A"
	wow := gameFolder(t)
	clock := setClock(t, stampNow)
	c := Config{Server: s.URL, Token: "flc_x", WoW: wow, Errors: map[string]string{}}
	var site siteText
	// The first round fetches, and asks the stamp first: a change during the fetch then shows as another stamp.
	r, err := cycle(&c, &site, plan{})
	if err != nil || !r.fetched || !r.stampAsked || r.stamp != "A" || site.stamp != "A" || !site.at.Equal(stampNow) || s.asked() != "stamp sync" {
		t.Fatalf("first round: %+v, %v, site %+v, asked %q", r, err, site, s.asked())
	}
	// The same stamp: nothing is asked. The round still knows the account, and the file is as it should be.
	r, err = cycle(&c, &site, plan{stamp: "A"})
	if err != nil || r.fetched || r.stampAsked || r.changed || r.user != "Tamsin" || len(r.guilds) != 1 || s.asked() != "stamp sync" {
		t.Fatalf("the same stamp: %+v, %v, asked %q", r, err, s.asked())
	}
	// Another stamp: the text is fetched again and written.
	s.set(func() { s.stamp, s.text = "B", "FS1^1800000300^Tamsin\ng^ashen-vale^Ashen Vale^officer^1" })
	r, err = cycle(&c, &site, plan{stamp: "B"})
	if err != nil || !r.fetched || !r.changed || site.stamp != "B" || r.guilds[0].Role != "officer" || s.asked() != "stamp sync stamp sync" {
		t.Fatalf("another stamp: %+v, %v, asked %q", r, err, s.asked())
	}
	if !strings.Contains(dataOf(t, wow), "g^ashen-vale^Ashen Vale^officer^1") {
		t.Fatalf("CompanionData.lua = %q", dataOf(t, wow))
	}
	// Every five minutes whatever the stamp says, and not before.
	*clock = stampNow.Add(FullEvery - time.Second)
	if r, _ := cycle(&c, &site, plan{stamp: "B"}); r.fetched {
		t.Fatal("fetched before the five minutes were over")
	}
	*clock = stampNow.Add(FullEvery)
	if r, _ := cycle(&c, &site, plan{stamp: "B"}); !r.fetched || !site.at.Equal(*clock) {
		t.Fatalf("not fetched after five minutes: %+v", site)
	}
	// When the plan says so (Sync now, the round after trouble), and when the site gave no stamp at the last ask.
	if r, _ := cycle(&c, &site, plan{stamp: "B", fetch: true}); !r.fetched {
		t.Fatal("not fetched when asked to")
	}
	if r, _ := cycle(&c, &site, plan{}); !r.fetched {
		t.Fatal("not fetched without a stamp")
	}
}

// The addon shows the player when the companion last checked with the site. That moment is in the data file, and
// while somebody plays (plan.lively) the file is rewritten for it at most once a minute: only that number changes,
// also not the time in the site's text, which stays the time of the last change. Nothing is said in the log for it.
func TestCycleWritesWhenTheCompanionLastChecked(t *testing.T) {
	s := newFakeSite(t)
	s.stamp = "A"
	wow := gameFolder(t)
	clock := setClock(t, stampNow)
	c := Config{Server: s.URL, Token: "flc_x", WoW: wow, Errors: map[string]string{}}
	var site siteText
	checked := func(at time.Time) string { return fmt.Sprintf("\nForeverLoggedChecked = %d\n", at.Unix()) }
	if _, err := cycle(&c, &site, plan{}); err != nil {
		t.Fatal(err)
	}
	first := dataOf(t, wow)
	if !strings.Contains(first, checked(stampNow)) {
		t.Fatalf("CompanionData.lua = %q", first)
	}
	// The fast loop asked the stamp half a minute later: not a minute yet, so the file stays.
	*clock = stampNow.Add(30 * time.Second)
	if r, err := cycle(&c, &site, plan{stamp: "A", checked: *clock, lively: true}); err != nil || r.changed || r.fetched || dataOf(t, wow) != first {
		t.Fatalf("half a minute later: %+v, %v", r, err)
	}
	// A minute after the moment in the file: that number is replaced, and nothing else.
	*clock = stampNow.Add(60 * time.Second)
	r, err := cycle(&c, &site, plan{stamp: "A", checked: *clock, lively: true})
	if err != nil || r.changed || r.fetched {
		t.Fatalf("a minute later: %+v, %v", r, err)
	}
	if got, want := dataOf(t, wow), strings.Replace(first, checked(stampNow), checked(*clock), 1); got != want {
		t.Fatalf("CompanionData.lua =\n%s\nwant\n%s", got, want)
	}
	// The round fetches the text itself (five minutes passed): that is a check too. The site's answer has a new time
	// and nothing else is new, so the text in the file keeps the time of the last change.
	*clock = stampNow.Add(FullEvery)
	s.set(func() { s.text = strings.Replace(s.text, "FS1^1800000000^", "FS1^1800000300^", 1) })
	r, err = cycle(&c, &site, plan{stamp: "A", checked: stampNow.Add(4 * time.Minute), lively: true})
	if err != nil || !r.fetched || r.changed {
		t.Fatalf("a fetch that brought nothing new: %+v, %v", r, err)
	}
	if got := dataOf(t, wow); !strings.Contains(got, checked(*clock)) || !strings.Contains(got, "\nFS1^1800000000^Tamsin\n") {
		t.Fatalf("CompanionData.lua = %q", got)
	}
	// Something did change, seconds later: the file is written at once, with the site's new time.
	*clock = stampNow.Add(FullEvery + 5*time.Second)
	s.set(func() { s.stamp, s.text = "B", "FS1^1800000305^Tamsin\ng^ashen-vale^Ashen Vale^officer^1" })
	r, err = cycle(&c, &site, plan{stamp: "B", checked: *clock})
	if err != nil || !r.fetched || !r.changed {
		t.Fatalf("a change: %+v, %v", r, err)
	}
	if got := dataOf(t, wow); !strings.Contains(got, checked(*clock)) || !strings.Contains(got, "\nFS1^1800000305^Tamsin\ng^ashen-vale^Ashen Vale^officer^1") {
		t.Fatalf("CompanionData.lua = %q", got)
	}
	// Only the display name changed: it is in the site's first line, next to the time, and it comes through.
	*clock = stampNow.Add(FullEvery + 10*time.Second)
	s.set(func() { s.stamp, s.text = "C", "FS1^1800000310^Tamsin the Bold\ng^ashen-vale^Ashen Vale^officer^1" })
	r, err = cycle(&c, &site, plan{stamp: "C", checked: *clock})
	if err != nil || !r.changed || r.textSame || r.user != "Tamsin the Bold" || !strings.Contains(dataOf(t, wow), "\nFS1^1800000310^Tamsin the Bold\n") {
		t.Fatalf("another display name: %+v, %v, CompanionData.lua = %q", r, err, dataOf(t, wow))
	}
}

// A data file that is rewritten every minute, day and night, gives a backup or a cloud folder of the AddOns folder a
// new version every minute, also while the game is closed. So the moment of the last check is kept to the minute only
// while somebody plays (plan.lively: the game runs or there was a sign of the player, which also decides how often the
// stamp is asked). Otherwise the file is rewritten for it once every ten minutes.
func TestCycleWritesTheLastCheckLessOftenWhenNobodyPlays(t *testing.T) {
	s := newFakeSite(t)
	s.stamp = "A"
	wow := gameFolder(t)
	clock := setClock(t, stampNow)
	c := Config{Server: s.URL, Token: "flc_x", WoW: wow, Errors: map[string]string{}}
	var site siteText
	checked := func(d time.Duration) string {
		return fmt.Sprintf("\nForeverLoggedChecked = %d\n", stampNow.Add(d).Unix())
	}
	if _, err := cycle(&c, &site, plan{}); err != nil {
		t.Fatal(err)
	}
	first := dataOf(t, wow)
	// round is a round d after the start that was told the companion checked just now, and whether somebody plays. It
	// answers the data file as it is afterwards.
	round := func(d time.Duration, lively bool) string {
		t.Helper()
		*clock = stampNow.Add(d)
		if r, err := cycle(&c, &site, plan{stamp: "A", checked: *clock, lively: lively}); err != nil || r.changed {
			t.Fatalf("%v after the start: %+v, %v", d, r, err)
		}
		return dataOf(t, wow)
	}
	for _, d := range []time.Duration{time.Minute, 4 * time.Minute, 10*time.Minute - time.Second} {
		if round(d, false) != first {
			t.Fatalf("nobody plays, and the data file was rewritten %v after the start", d)
		}
	}
	// Ten minutes after the moment in the file: that number is replaced, and nothing else.
	if got, want := round(10*time.Minute, false), strings.Replace(first, checked(0), checked(10*time.Minute), 1); got != want {
		t.Fatalf("ten minutes after the start, CompanionData.lua =\n%s\nwant\n%s", got, want)
	}
	tenth := dataOf(t, wow)
	if round(19*time.Minute, false) != tenth {
		t.Fatal("nobody plays, and the data file was rewritten nine minutes after the last time")
	}
	// The player shows up: from then on the moment is a minute old at most.
	if got, want := round(19*time.Minute+time.Second, true), strings.Replace(first, checked(0), checked(19*time.Minute+time.Second), 1); got != want {
		t.Fatalf("with a player, CompanionData.lua =\n%s\nwant\n%s", got, want)
	}
	shown := dataOf(t, wow)
	if round(20*time.Minute, true) != shown {
		t.Fatal("somebody plays, and the data file was rewritten twice within a minute")
	}
	if round(20*time.Minute+time.Second, true) == shown {
		t.Fatal("somebody plays, and the moment in the data file is more than a minute old")
	}
}

// With the turns of both loops, through a day in short: the start, an hour in which nobody plays, and the game being
// started. The moment in the data file is kept to the minute while somebody plays and to ten minutes otherwise, and
// nothing else in the file changes meanwhile.
func TestTheDataFileIsRewrittenLessOftenWhenNobodyPlays(t *testing.T) {
	s := newFakeSite(t)
	s.stamp = "A"
	clock := setClock(t, stampNow)
	e, wow := siteEngine(t, s.URL)
	var list []string
	defer func(old func() (running, error)) { programs = old }(programs)
	programs = func() (running, error) { return running{paths: append([]string{"/sbin/launchd"}, list...)}, nil }
	gameWrites(t, wow, "A", actionsFile(), stampNow.Add(-time.Hour))
	e.round()
	at, last := stampNow, dataOf(t, wow)
	// moments takes a turn of the fast loop every second for a while, and a round when one is asked for and every 30
	// seconds. It answers the moments of the last check that were written into the data file meanwhile, and fails
	// when the moment in the file gets further behind than it may.
	moments := func(d time.Duration, behind time.Duration) []int64 {
		t.Helper()
		var out []int64
		for end := at.Add(d); at.Before(end); {
			at = at.Add(time.Second)
			*clock = at
			e.tick(at)
			if !poked(e) && at.Sub(stampNow)%Interval != 0 {
				continue
			}
			e.round()
			if file := dataOf(t, wow); file != last {
				if withoutTimes(file) != withoutTimes(last) {
					t.Fatalf("more than the moment changed after %v", at.Sub(stampNow))
				}
				out, last = append(out, checkedIn(file)), file
			}
			if got := at.Unix() - checkedIn(last); got < 0 || got > int64(behind/time.Second) {
				t.Fatalf("after %v the moment in the data file is %d seconds behind", at.Sub(stampNow), got)
			}
		}
		return out
	}
	// apart is the least time between two moments that followed each other.
	apart := func(moments []int64) time.Duration {
		least := time.Duration(1 << 62)
		for i := 1; i < len(moments); i++ {
			if d := time.Duration(moments[i]-moments[i-1]) * time.Second; d < least {
				least = d
			}
		}
		return least
	}
	// The start is a sign of the player: for a quarter of an hour the moment is kept to the minute.
	if got := moments(livelyFor, 90*time.Second); len(got) < 12 || apart(got) < time.Minute {
		t.Fatalf("the first quarter of an hour: %d moments, %v apart at least", len(got), apart(got))
	}
	// Then nobody plays, for more than an hour: six times an hour is enough.
	if got := moments(64*time.Minute, 11*time.Minute+30*time.Second); len(got) < 5 || len(got) > 7 || apart(got) < 10*time.Minute {
		t.Fatalf("an hour in which nobody plays: %d moments, %v apart at least", len(got), apart(got))
	}
	// The player starts the game: within a minute the moment is fresh again, and it stays so.
	list = []string{filepath.Join(wow, "Wow")}
	moments(time.Minute, 11*time.Minute+30*time.Second)
	if got := moments(10*time.Minute, 90*time.Second); len(got) < 8 || apart(got) < time.Minute {
		t.Fatalf("ten minutes of play: %d moments, %v apart at least", len(got), apart(got))
	}
	if n := hasLog(e, "Updated the addon. Type /reload in game to see it."); n != 1 {
		t.Fatalf("the log says %d times that the addon was updated, want only for the first write: %v", n, logTexts(e))
	}
}

// With the turns of both loops, while the game runs. As long as the site answers, the moment in the data file is never
// far behind and never later than the site's last answer, the file is rewritten for it at most once a minute, and the
// log says "Updated the addon" only for the first write. While the companion cannot really check, the moment stands
// still, in the file and in what the companion remembers to write next: when the site is down, and when the site's
// stamp answers but its text cannot be fetched.
func TestTheDataFileSaysWhenTheCompanionLastChecked(t *testing.T) {
	s := newFakeSite(t)
	s.stamp = "A"
	clock := setClock(t, stampNow)
	e, wow := siteEngine(t, s.URL)
	defer func(old func() (running, error)) { programs = old }(programs)
	programs = func() (running, error) { return running{paths: []string{filepath.Join(wow, "Wow")}}, nil }
	gameWrites(t, wow, "A", actionsFile(), stampNow.Add(-time.Hour))
	e.round()
	at := stampNow
	answered := stampNow // when the site last answered a request for its stamp or its text
	// turn takes a turn of the fast loop a second later, and a round when one is asked for and every 30 seconds.
	turn := func() {
		at = at.Add(time.Second)
		*clock = at
		asked := s.hits(stampPath) + s.hits(syncPath)
		e.tick(at)
		if poked(e) || at.Sub(stampNow)%Interval == 0 {
			e.round()
		}
		if s.hits(stampPath)+s.hits(syncPath) > asked {
			answered = at
		}
	}
	// remembered is the moment the companion would write next: what it remembers of its last check.
	remembered := func() int64 {
		e.mu.Lock()
		defer e.mu.Unlock()
		return e.checked.Unix()
	}
	// behind is how many seconds the moment in the data file lies before now.
	behind := func() int64 { return at.Unix() - checkedIn(dataOf(t, wow)) }

	// The site answers.
	last := dataOf(t, wow)
	var written []time.Duration // when the file was rewritten, counted from the start
	for end := at.Add(10 * time.Minute); at.Before(end); {
		turn()
		if file := dataOf(t, wow); file != last {
			if withoutTimes(file) != withoutTimes(last) {
				t.Fatalf("more than the moment changed after %v", at.Sub(stampNow))
			}
			written, last = append(written, at.Sub(stampNow)), file
		}
		if got := behind(); got > 90 {
			t.Fatalf("after %v the moment in the data file is %d seconds behind", at.Sub(stampNow), got)
		}
		if late := checkedIn(last) - answered.Unix(); late > 0 {
			t.Fatalf("after %v the data file says the companion checked %d seconds after the site's last answer", at.Sub(stampNow), late)
		}
	}
	for i := 1; i < len(written); i++ {
		if written[i]-written[i-1] < time.Minute {
			t.Fatalf("the file was rewritten twice within a minute: after %v", written)
		}
	}
	if len(written) < 8 || hasLog(e, "Updated the addon. Type /reload in game to see it.") != 1 {
		t.Fatalf("rewritten after %v; log %v", written, logTexts(e))
	}

	// still is a while in which the companion cannot really check: the moment does not move, in the file (nothing in
	// it does) or in what the companion remembers.
	still := func(d time.Duration, when string) {
		t.Helper()
		from, file, memory := at, dataOf(t, wow), remembered()
		for end := at.Add(d); at.Before(end); {
			turn()
			if got := dataOf(t, wow); got != file {
				t.Fatalf("%s: %v later the data file says the companion checked %d seconds after it last did", when, at.Sub(from), checkedIn(got)-checkedIn(file))
			}
			if got := remembered(); got != memory {
				t.Fatalf("%s: %v later the companion remembers a check %d seconds after its last one", when, at.Sub(from), got-memory)
			}
		}
	}
	// The site is down.
	s.set(func() { s.status[stampPath], s.status[syncPath] = 503, 503 })
	still(10*time.Minute, "the site is down")
	if st := e.State(); st.Status != "error" {
		t.Fatalf("the site is down, and the status is %q", st.Status)
	}
	// It is back: the next round checks, and the file says so.
	s.set(func() { delete(s.status, stampPath); delete(s.status, syncPath) })
	for i := 0; i < 30; i++ {
		turn()
	}
	if got := behind(); got < 0 || got > 30 || e.State().Status != "ok" {
		t.Fatalf("half a minute after the site came back the moment in the data file is %d seconds behind (status %q)", got, e.State().Status)
	}
	for i := 0; i < 5*60; i++ { // the stamp is asked again, some minutes after it failed
		turn()
	}
	if e.stamp != "A" || e.site.stamp != "A" || behind() > 90 {
		t.Fatalf("five minutes later: stamp %q, the text's stamp %q, the moment %d seconds behind", e.stamp, e.site.stamp, behind())
	}

	// The site's stamp answers, but its text cannot be fetched. Until the companion wants the text (it fetches it every
	// five minutes, whatever the stamp says) an answer of the stamp is a real check, and the moment goes on.
	s.set(func() { s.status[syncPath] = 503 })
	for from := at; e.State().Status == "ok"; {
		if at.Sub(from) > FullEvery+Interval {
			t.Fatal("the companion never tried to fetch the text")
		}
		turn()
	}
	// From the fetch that failed on, the companion is not in sync: the moment stands still, however often the stamp
	// answers that nothing changed...
	asks := s.hits(stampPath)
	still(5*time.Minute, "the stamp answers and the text cannot be fetched")
	if got := s.hits(stampPath) - asks; got < 50 {
		t.Fatalf("the stamp was asked %d times in those five minutes: it was no part of this", got)
	}
	// ...and also when it answers that something did change.
	s.set(func() { s.stamp, s.text = "B", "FS1^1800000900^Tamsin\ng^ashen-vale^Ashen Vale^officer^1" })
	still(5*time.Minute, "the stamp says that something changed and the text cannot be fetched")
	// The text can be fetched again: the file has what changed, and the moment of that fetch.
	s.set(func() { delete(s.status, syncPath) })
	for i := 0; i < 30; i++ {
		turn()
	}
	if got := behind(); got < 0 || got > 30 || !strings.Contains(dataOf(t, wow), "^officer^1") {
		t.Fatalf("half a minute after the text came back the moment is %d seconds behind; CompanionData.lua = %q", got, dataOf(t, wow))
	}
}

// A round that asks the site nothing (the stamp was the text's, and the text is young) is no check: the moment in the
// data file stays that of the last answer of the site, however many such rounds go by.
func TestARoundThatAsksTheSiteNothingIsNoCheck(t *testing.T) {
	s := newFakeSite(t)
	s.stamp = "A"
	clock := setClock(t, stampNow)
	e, wow := siteEngine(t, s.URL)
	e.round() // the stamp, then the text: a check
	for d := Interval; d <= 4*Interval; d += Interval {
		*clock = stampNow.Add(d)
		e.round()
	}
	if s.asked() != "stamp sync" {
		t.Fatalf("the rounds asked the site: %q", s.asked())
	}
	if got := checkedIn(dataOf(t, wow)); got != stampNow.Unix() {
		t.Fatalf("after two minutes of rounds that asked nothing, the data file says the companion checked %d seconds after it did", got-stampNow.Unix())
	}
	// The stamp answers that nothing changed: that is a check, and the next round writes when it was.
	e.stampTick(stampNow.Add(4*Interval + 5*time.Second))
	*clock = stampNow.Add(5 * Interval)
	e.round()
	if got, want := checkedIn(dataOf(t, wow)), stampNow.Add(4*Interval+5*time.Second).Unix(); got != want {
		t.Fatalf("after the stamp's answer the data file says %d, want the moment of that answer: %d", got, want)
	}
}

func TestCycleFetchesAfterItSentSomething(t *testing.T) {
	s := newFakeSite(t)
	s.stamp = "A"
	wow := gameFolder(t)
	c := Config{Server: s.URL, Token: "flc_x", WoW: wow, Errors: map[string]string{}}
	var site siteText
	if _, err := cycle(&c, &site, plan{}); err != nil {
		t.Fatal(err)
	}
	// A signup made in game: the site's text is fetched in the same round, after the signup went.
	writeSaved(t, wow, "A", savedFile([]string{"6b2f1c00beef^Bronwyn^" + raidID + "^going^1798300000"}, nil))
	r, err := cycle(&c, &site, plan{stamp: "A"})
	if err != nil || r.sent != 1 || !r.fetched || s.asked() != "stamp sync outbox stamp sync" {
		t.Fatalf("round: %+v, %v, asked %q", r, err, s.asked())
	}
	// The addon dropped it: the ack leaves the file without a fetch, written from the text the companion kept.
	writeSaved(t, wow, "A", savedFile(nil, nil))
	r, err = cycle(&c, &site, plan{stamp: "A"})
	if err != nil || r.fetched || !r.changed || s.hits(syncPath) != 2 {
		t.Fatalf("round: %+v, %v", r, err)
	}
	if data := dataOf(t, wow); !strings.Contains(data, "ForeverLoggedAcks = \"\"\n") || !strings.Contains(data, "g^ashen-vale^Ashen Vale^raider^1") {
		t.Fatalf("CompanionData.lua = %q", data)
	}
	// The addon was installed again, which puts its empty data file back: the next round writes it again.
	stub := "ForeverLoggedSync = nil\nForeverLoggedAcks = nil\nForeverLoggedSyncErrors = nil\n"
	if err := writeFile(filepath.Join(wow, "Interface", "AddOns", "ForeverLogged", "CompanionData.lua"), stub); err != nil {
		t.Fatal(err)
	}
	r, err = cycle(&c, &site, plan{stamp: "A"})
	if err != nil || r.fetched || !r.changed || !strings.Contains(dataOf(t, wow), "g^ashen-vale^Ashen Vale^raider^1") {
		t.Fatalf("round: %+v, %v", r, err)
	}
}

func TestCycleOnASiteWithoutStamps(t *testing.T) {
	s := newFakeSite(t) // no stamp: the route answers 404
	wow := gameFolder(t)
	c := Config{Server: s.URL, Token: "flc_x", WoW: wow, Errors: map[string]string{}}
	var site siteText
	r, err := cycle(&c, &site, plan{})
	if err != nil || !r.fetched || !r.stampAsked || r.stamp != "" || site.stamp != "" {
		t.Fatalf("first round: %+v, %v", r, err)
	}
	// Told that the last ask gave no stamp, a round fetches every time, as before 1.7.0, and does not ask for it.
	for i := 0; i < 2; i++ {
		if r, err := cycle(&c, &site, plan{noStamps: true}); err != nil || !r.fetched || r.stampAsked {
			t.Fatalf("round %d: %+v, %v", i, r, err)
		}
	}
	if s.asked() != "stamp sync sync sync" {
		t.Fatalf("asked %q", s.asked())
	}
	// A stamp that could not be asked (the site hiccups) is no stamp: the text is fetched and nothing is remembered.
	s.set(func() { s.stamp, s.status[stampPath] = "A", 500 })
	r, err = cycle(&c, &site, plan{})
	if err != nil || !r.fetched || !r.stampAsked || r.stamp != "" || site.stamp != "" {
		t.Fatalf("a failed ask: %+v, %v", r, err)
	}
}

func TestStampTick(t *testing.T) {
	s := newFakeSite(t)
	s.stamp = "A"
	setClock(t, stampNow)
	e, _ := siteEngine(t, s.URL)
	e.round() // the first round: the stamp, then the text
	if s.asked() != "stamp sync" || e.site.stamp != "A" || e.stamp != "A" || e.noStamps {
		t.Fatalf("first round: asked %q, site stamp %q, stamp %q", s.asked(), e.site.stamp, e.stamp)
	}
	if got, want := e.State().LastSync, stampNow.Format(time.RFC3339); got != want {
		t.Fatalf("after the round LastSync = %q, want the companion's clock: %q", got, want)
	}
	// The same stamp: no round is asked for, a round that comes by fetches nothing, and the companion is in sync.
	e.stampTick(stampNow.Add(5 * time.Second))
	if poked(e) {
		t.Fatal("a round was asked for the same stamp")
	}
	if got, want := e.State().LastSync, stampNow.Add(5*time.Second).Format(time.RFC3339); got != want {
		t.Fatalf("LastSync = %q, want %q", got, want)
	}
	e.round()
	if s.asked() != "stamp sync stamp" {
		t.Fatalf("asked %q", s.asked())
	}
	// Another stamp: one round is asked for, and it fetches the text.
	s.set(func() { s.stamp = "B" })
	e.stampTick(stampNow.Add(10 * time.Second))
	if !poked(e) {
		t.Fatal("no round was asked for another stamp")
	}
	e.stampTick(stampNow.Add(15 * time.Second))
	if poked(e) {
		t.Fatal("a second round was asked for the same change")
	}
	e.round()
	if e.site.stamp != "B" || s.hits(syncPath) != 2 {
		t.Fatalf("site stamp %q, %d fetches", e.site.stamp, s.hits(syncPath))
	}
	e.stampTick(stampNow.Add(20 * time.Second))
	if poked(e) {
		t.Fatal("a round was asked after the text was fetched")
	}
	// The stamp goes back to an earlier one: that is a change too.
	s.set(func() { s.stamp = "A" })
	e.stampTick(stampNow.Add(25 * time.Second))
	if !poked(e) {
		t.Fatal("no round was asked when the stamp went back")
	}
}

func TestStampTickOnASiteWithoutStamps(t *testing.T) {
	s := newFakeSite(t) // no stamp: the route answers 404
	setClock(t, stampNow)
	e, _ := siteEngine(t, s.URL)
	e.round()
	e.stampTick(stampNow)
	if poked(e) || s.hits(stampPath) != 2 || !e.noStamps {
		t.Fatalf("%d asks, noStamps %v", s.hits(stampPath), e.noStamps)
	}
	// Every round fetches the text, as before 1.7.0, without asking the stamp.
	e.round()
	e.round()
	if s.hits(syncPath) != 3 || s.hits(stampPath) != 2 {
		t.Fatalf("asked %q", s.asked())
	}
	// The stamp is asked again five minutes later, not before.
	e.stampTick(stampNow.Add(stampRetry - time.Second))
	if s.hits(stampPath) != 2 {
		t.Fatal("asked again before the five minutes were over")
	}
	e.stampTick(stampNow.Add(stampRetry))
	if s.hits(stampPath) != 3 {
		t.Fatal("not asked again after five minutes")
	}
	// The site got stamps: a round is asked for, and from then on the text is fetched only when it changed.
	s.set(func() { s.stamp = "A" })
	e.stampTick(stampNow.Add(2 * stampRetry))
	if !poked(e) || e.noStamps {
		t.Fatalf("no round asked for the first stamp (noStamps %v)", e.noStamps)
	}
	e.round()
	fetches := s.hits(syncPath)
	e.round()
	if s.hits(syncPath) != fetches || e.site.stamp != "A" {
		t.Fatalf("fetched again with the same stamp: asked %q", s.asked())
	}
}

// stampTicks takes a turn of the fast loop's stamp part every MarksEvery, from the first moment up to and including
// the last (both counted from stampNow).
func stampTicks(e *Engine, first, last time.Duration) {
	for d := first; d <= last; d += MarksEvery {
		e.stampTick(stampNow.Add(d))
	}
}

// When the stamp cannot be asked, the companion is back at what 1.6.0 did: a round every 30 seconds that fetches the
// text. The stamp itself is asked again after 1, 2 and then every 5 minutes, and a round does not ask it either.
func TestStampTickWaitsLongerAfterEveryFailure(t *testing.T) {
	s := newFakeSite(t)
	s.stamp = "A"
	setClock(t, stampNow)
	e, _ := siteEngine(t, s.URL)
	e.round()
	s.set(func() { s.status[stampPath] = 500 })
	stampTicks(e, 5*time.Second, 60*time.Second)
	if s.hits(stampPath) != 2 || e.stamp != "" || !e.noStamps {
		t.Fatalf("the first minute: %d asks, stamp %q, noStamps %v", s.hits(stampPath), e.stamp, e.noStamps)
	}
	// Without a stamp the rounds fetch the text, and leave the stamp to the fast loop.
	e.round()
	e.round()
	if s.hits(syncPath) != 3 || s.hits(stampPath) != 2 {
		t.Fatalf("two rounds without a stamp: asked %q", s.asked())
	}
	stampTicks(e, 65*time.Second, 65*time.Second) // a minute after the first failure
	if s.hits(stampPath) != 3 {
		t.Fatalf("a minute later: %d asks", s.hits(stampPath))
	}
	stampTicks(e, 70*time.Second, 180*time.Second) // two minutes after the second
	if s.hits(stampPath) != 3 {
		t.Fatalf("within two minutes: %d asks", s.hits(stampPath))
	}
	stampTicks(e, 185*time.Second, 185*time.Second)
	if s.hits(stampPath) != 4 {
		t.Fatalf("two minutes later: %d asks", s.hits(stampPath))
	}
	stampTicks(e, 190*time.Second, 480*time.Second) // five minutes after the third, and after every one that follows
	if s.hits(stampPath) != 4 {
		t.Fatalf("within five minutes: %d asks", s.hits(stampPath))
	}
	stampTicks(e, 485*time.Second, 780*time.Second)
	if s.hits(stampPath) != 5 {
		t.Fatalf("five minutes later: %d asks", s.hits(stampPath))
	}
	// The first answer ends it: the stamp is asked every five seconds again.
	s.set(func() { delete(s.status, stampPath) })
	stampTicks(e, 785*time.Second, 795*time.Second)
	if s.hits(stampPath) != 8 || e.stamp != "A" || e.noStamps {
		t.Fatalf("after the first answer: %d asks, stamp %q, noStamps %v", s.hits(stampPath), e.stamp, e.noStamps)
	}
	// And the next failure starts at a minute again: the answer in between ended the row of failures.
	s.set(func() { s.status[stampPath] = 500 })
	stampTicks(e, 800*time.Second, 855*time.Second)
	if s.hits(stampPath) != 9 {
		t.Fatalf("a new failure: %d asks", s.hits(stampPath))
	}
	stampTicks(e, 860*time.Second, 860*time.Second) // a minute after it, not five
	if s.hits(stampPath) != 10 {
		t.Fatalf("a minute after a new failure: %d asks", s.hits(stampPath))
	}
	stampTicks(e, 865*time.Second, 975*time.Second) // then two minutes
	if s.hits(stampPath) != 10 {
		t.Fatalf("within two minutes of the second new failure: %d asks", s.hits(stampPath))
	}
	stampTicks(e, 980*time.Second, 980*time.Second)
	if s.hits(stampPath) != 11 {
		t.Fatalf("two minutes after the second new failure: %d asks", s.hits(stampPath))
	}
}

// A stamp route that hangs must not hold the fast loop, which also looks at the saved variables: the ask has its own
// limit, shorter than that of the other requests.
func TestStampAskHasItsOwnTimeLimit(t *testing.T) {
	defer func(old time.Duration) { stampTimeout = old }(stampTimeout)
	stampTimeout = 50 * time.Millisecond
	s := newFakeSite(t)
	s.stamp = "A"
	s.during = func(path string) {
		if path == stampPath {
			time.Sleep(400 * time.Millisecond)
		}
	}
	start := time.Now()
	stamp, status := getStamp(s.URL, "flc_x")
	if took := time.Since(start); stamp != "" || status != 0 || took > 300*time.Millisecond {
		t.Fatalf("getStamp = %q, %d after %v; want no stamp within the limit", stamp, status, took)
	}
}

// While a round fetches the text, the fast loop may hear a newer stamp. The round does not put the one it asked
// before the fetch back over it: the change behind the newer stamp would wait for the next full fetch.
func TestRoundKeepsANewerStampOfTheFastLoop(t *testing.T) {
	s := newFakeSite(t)
	s.stamp = "A"
	setClock(t, stampNow)
	e, _ := siteEngine(t, s.URL)
	e.round() // the text, with stamp A
	armed := true
	s.set(func() {
		s.during = func(path string) {
			if path != syncPath || !armed {
				return
			}
			armed = false
			// The text is on its way. The site changes, and the fast loop asks the stamp.
			s.set(func() { s.stamp = "B" })
			e.stampTick(stampNow.Add(5 * time.Second))
		}
	})
	e.SyncNow()
	poked(e)
	e.round()
	if e.stamp != "B" || e.site.stamp != "A" {
		t.Fatalf("after the round: stamp %q (want the fast loop's B), the text's stamp %q", e.stamp, e.site.stamp)
	}
	// The round the fast loop asked for fetches what changed.
	if !poked(e) {
		t.Fatal("the fast loop asked for no round")
	}
	e.round()
	if e.site.stamp != "B" || s.hits(syncPath) != 3 {
		t.Fatalf("the text's stamp %q after %d fetches", e.site.stamp, s.hits(syncPath))
	}
}

// restless makes the site's stamp another one at every ask, as a site would whose stamp holds more than this account's
// text. At the asks in fresh, the text changes too.
func restless(s *fakeSite, fresh map[int]bool) {
	asks := 0
	s.during = func(path string) {
		if path != stampPath {
			return
		}
		s.set(func() {
			asks++
			s.stamp = fmt.Sprintf("s%d", asks)
			if fresh[asks] {
				s.text = fmt.Sprintf("FS1^1800000000^Tamsin\ng^ashen-vale^Ashen Vale^raider^%d", asks)
			}
		})
	}
}

// A stamp that is another one at every ask while the text stays the same costs a full fetch every five seconds, and
// nobody would notice. After five of them in a row the stamp is not trusted for ten minutes: the companion is back at
// a round every 30 seconds, as on a site without stamps, and says so once.
func TestAStampThatKeepsChangingIsNotTrustedForAWhile(t *testing.T) {
	s := newFakeSite(t)
	s.stamp = "s0"
	restless(s, nil)
	clock := setClock(t, stampNow)
	e, _ := siteEngine(t, s.URL)
	e.round()
	turn := func(d time.Duration) {
		*clock = stampNow.Add(d)
		e.stampTick(*clock)
		if poked(e) {
			e.round()
		}
	}
	for d := 5 * time.Second; d <= 60*time.Second; d += 5 * time.Second {
		turn(d)
	}
	said := "The site said five times in a row that something changed while nothing had. For ten minutes the companion checks every 30 seconds."
	if s.hits(syncPath) != 6 || hasLog(e, said) != 1 || e.stamp != "" || !e.noStamps || e.State().Every != 30 {
		t.Fatalf("after a minute: %d fetches, stamp %q, every %d, log %v", s.hits(syncPath), e.stamp, e.State().Every, logTexts(e))
	}
	// Until the ten minutes are over the stamp is not asked, and a round fetches the text as before 1.7.0.
	asks := s.hits(stampPath)
	turn(9 * time.Minute)
	e.round()
	if s.hits(stampPath) != asks || s.hits(syncPath) != 7 {
		t.Fatalf("within the ten minutes: asked %q", s.asked())
	}
	// Then it gets another chance.
	turn(25*time.Second + 10*time.Minute)
	if s.hits(stampPath) <= asks || e.stamp == "" {
		t.Fatalf("after the ten minutes: %d asks, stamp %q", s.hits(stampPath)-asks, e.stamp)
	}
}

// A stamp may change more often than one player's text does: with every change in the guild, say. A change that
// brings the same text costs one fetch. That is cheaper than doing without the stamp (a fetch every 30 seconds) as
// long as such changes are more than 30 seconds apart, so only a change that follows the one before within 30
// seconds counts against the stamp.
func TestAStampThatChangesNowAndThenIsTrusted(t *testing.T) {
	s := newFakeSite(t)
	s.stamp = "g0"
	clock := setClock(t, stampNow)
	e, _ := siteEngine(t, s.URL)
	e.round()
	changes := 0
	// change is somebody else in the guild changing something at d: another stamp, the same text for this player.
	change := func(d time.Duration) {
		changes++
		s.set(func() { s.stamp = fmt.Sprintf("g%d", changes) })
		*clock = stampNow.Add(d)
		e.stampTick(*clock)
		if poked(e) {
			e.round()
		}
	}
	said := "The site said five times in a row that something changed while nothing had. For ten minutes the companion checks every 30 seconds."
	trusted := func(when string) {
		t.Helper()
		if e.stamp == "" || e.noStamps || hasLog(e, said) != 0 || s.hits(syncPath) != 1+changes {
			t.Fatalf("%s: stamp %q, %d fetches for %d changes, log %v", when, e.stamp, s.hits(syncPath)-1, changes, logTexts(e))
		}
	}
	for i := 1; i <= 10; i++ {
		change(time.Duration(i) * 31 * time.Second)
	}
	trusted("ten changes, each 31 seconds after the one before")
	// Four within seconds, a pause, and four again: after the pause the count starts over.
	at := 10 * 31 * time.Second
	for i := 0; i < 2; i++ {
		at += 31 * time.Second
		change(at)
		for j := 0; j < 3; j++ {
			at += 5 * time.Second
			change(at)
		}
	}
	trusted("twice four changes in a row")
	// The fifth in a row within 30 seconds: now the stamp costs more than doing without it.
	change(at + 30*time.Second)
	if e.stamp != "" || !e.noStamps || hasLog(e, said) != 1 || e.State().Every != 30 {
		t.Fatalf("five in a row: stamp %q, every %d, log %v", e.stamp, e.State().Every, logTexts(e))
	}
}

// A stamp that changes because something did change is what it is for: that never counts against it.
func TestAStampThatBringsSomethingNewIsTrusted(t *testing.T) {
	s := newFakeSite(t)
	s.stamp = "s0"
	// Every fifth ask of the fast loop brings a new text (a round asks too, right before it fetches).
	restless(s, map[int]bool{10: true, 20: true, 30: true})
	clock := setClock(t, stampNow)
	e, _ := siteEngine(t, s.URL)
	e.round()
	for d := 5 * time.Second; d <= 90*time.Second; d += 5 * time.Second {
		*clock = stampNow.Add(d)
		e.stampTick(*clock)
		if poked(e) {
			e.round()
		}
	}
	if e.stamp == "" || e.noStamps || len(logTexts(e)) > 4 {
		t.Fatalf("stamp %q, log %v", e.stamp, logTexts(e))
	}
	if s.hits(syncPath) != 19 {
		t.Fatalf("%d fetches, want one at the start and one for every turn of the fast loop", s.hits(syncPath))
	}
}

func TestSyncNowFetchesWhateverTheStampSays(t *testing.T) {
	s := newFakeSite(t)
	s.stamp = "A"
	e, _ := siteEngine(t, s.URL)
	e.round()
	e.round()
	if s.hits(syncPath) != 1 {
		t.Fatalf("%d fetches before Sync now", s.hits(syncPath))
	}
	e.SyncNow()
	if !poked(e) {
		t.Fatal("Sync now asked for no round")
	}
	e.round()
	e.round()
	if s.hits(syncPath) != 2 {
		t.Fatalf("%d fetches after Sync now, want 2", s.hits(syncPath))
	}
}

func TestARoundAfterTroubleFetchesAgain(t *testing.T) {
	s := newFakeSite(t)
	s.stamp = "A"
	e, _ := siteEngine(t, s.URL)
	e.round()
	s.set(func() { s.status[syncPath] = 500 })
	e.SyncNow()
	e.round()
	if st := e.State(); st.Status != "error" || e.site.text == "" {
		t.Fatalf("status %q, kept text %q", st.Status, e.site.text)
	}
	s.set(func() { delete(s.status, syncPath) })
	e.round()
	if st := e.State(); st.Status != "ok" || s.hits(syncPath) != 3 {
		t.Fatalf("status %q after %d fetches", st.Status, s.hits(syncPath))
	}
}

func TestEngineForgetsTheSiteForAnotherLink(t *testing.T) {
	s := newFakeSite(t)
	s.stamp = "A"
	e, _ := siteEngine(t, s.URL)
	e.round()
	e.SetServer(s.URL + "/")
	if e.site.text == "" || e.stamp != "A" {
		t.Fatal("the same server forgot the site's text")
	}
	e.SetServer("http://127.0.0.1:2")
	if e.site.text != "" || e.stamp != "" {
		t.Fatalf("another server: text %q, stamp %q", e.site.text, e.stamp)
	}
	e.SetServer(s.URL)
	e.round()
	if e.site.text == "" {
		t.Fatal("no text after the round")
	}
	e.Unlink()
	if e.site.text != "" || e.stamp != "" {
		t.Fatalf("unlinked: text %q, stamp %q", e.site.text, e.stamp)
	}
}

func TestStateSaysHowOftenTheCompanionChecks(t *testing.T) {
	s := newFakeSite(t)
	clock := setClock(t, stampNow)
	e, _ := siteEngine(t, s.URL)
	e.round()
	if got := e.State().Every; got != 30 {
		t.Fatalf("a site without stamps: every %d seconds, want 30", got)
	}
	s.set(func() { s.stamp = "A" })
	e.stampTick(stampNow)
	if got := e.State().Every; got != 5 {
		t.Fatalf("a site with stamps, right after the start: every %d seconds, want 5", got)
	}
	*clock = stampNow.Add(livelyFor)
	if got := e.State().Every; got != 60 {
		t.Fatalf("a site with stamps, when nothing happened for a while: every %d seconds, want 60", got)
	}
}

// After every ask of the stamp the face is told, so "Last synced" in the window does not lag behind.
func TestStampTickTellsTheFace(t *testing.T) {
	s := newFakeSite(t)
	s.stamp = "A"
	setClock(t, stampNow)
	wow := gameFolder(t)
	if err := saveConfig(Config{Server: s.URL, Token: "flc_x", WoW: wow}); err != nil {
		t.Fatal(err)
	}
	told := 0
	e := NewEngine(func() { told++ })
	e.round()
	before := told
	e.stampTick(stampNow.Add(5 * time.Second))
	if told != before+1 || e.State().LastSync != stampNow.Add(5*time.Second).Format(time.RFC3339) {
		t.Fatalf("told %d times, last synced %q", told-before, e.State().LastSync)
	}
}

// The stamp is asked every five seconds only while there is a sign of the game or the player: for a quarter of an hour
// after the start, after the game wrote its saved variables or its chat log, and after Sync now or a click in the
// window. Without a sign it is asked once a minute. What happens on the site is no sign.
func TestTheStampIsAskedLessOftenWhenNothingHappens(t *testing.T) {
	s := newFakeSite(t)
	s.stamp = "A"
	clock := setClock(t, stampNow)
	e, wow := siteEngine(t, s.URL)
	chat := filepath.Join(wow, "Logs", "WoWChatLog.txt")
	if err := os.MkdirAll(filepath.Dir(chat), 0o755); err != nil {
		t.Fatal(err)
	}
	writeChat(t, chat, "12/27 20:00:00.000  [Guild] Bronwyn: hello\n")
	gameWrites(t, wow, "A", actionsFile(), stampNow.Add(-time.Hour))
	e.round()
	at := stampNow
	// turns takes a turn of the fast loop every second for a while, and answers how often the stamp was asked.
	turns := func(d time.Duration) int {
		asks := s.hits(stampPath)
		for end := at.Add(d); at.Before(end); {
			at = at.Add(time.Second)
			*clock = at
			e.tick(at)
			if poked(e) {
				e.round()
			}
		}
		return s.hits(stampPath) - asks
	}
	if n := turns(time.Minute); n != 12 || e.State().Every != 5 {
		t.Fatalf("the first minute: %d asks, every %d", n, e.State().Every)
	}
	turns(livelyFor - time.Minute)
	if n := turns(5 * time.Minute); n != 5 || e.State().Every != 60 {
		t.Fatalf("five quiet minutes: %d asks, every %d", n, e.State().Every)
	}
	// quiet checks that the stamp is asked every five seconds after a sign, and lets it get quiet again.
	quiet := func(sign string) {
		t.Helper()
		turns(time.Minute) // the fast loop notices the sign
		if n := turns(time.Minute); n < 12 || e.State().Every != 5 {
			t.Fatalf("after %s: %d asks in a minute, every %d", sign, n, e.State().Every)
		}
		turns(livelyFor)
		if n := turns(2 * time.Minute); n != 2 || e.State().Every != 60 {
			t.Fatalf("a quarter of an hour after %s: %d asks in two minutes, every %d", sign, n, e.State().Every)
		}
	}
	gameWrites(t, wow, "A", actionsFile(signup("a1")), at)
	quiet("the game wrote its saved variables")
	appendChat(t, chat, "12/27 21:00:00.000  [Guild] Bronwyn: anyone for a dungeon?\n")
	quiet("the game wrote its chat log")
	e.SyncNow()
	quiet("Sync now")
	e.Touch()
	quiet("a click in the window")
	// A change on the site says nothing about this player: the prices are refreshed every hour for everybody, and a
	// guild mate may sign up while nobody is at this computer. The change is fetched, and that is all.
	s.set(func() { s.stamp, s.text = "B", "FS1^1800000300^Tamsin\ng^ashen-vale^Ashen Vale^officer^1" })
	if n := turns(2 * time.Minute); n > 3 || e.State().Every != 60 || !strings.Contains(dataOf(t, wow), "^officer^1") {
		t.Fatalf("after a stamp that brought something new: %d asks in two minutes, every %d", n, e.State().Every)
	}
	// Nor does a stamp that brought nothing new.
	s.set(func() { s.stamp = "C" })
	if n := turns(2 * time.Minute); n > 3 || e.State().Every != 60 {
		t.Fatalf("after a stamp that brought nothing new: %d asks in two minutes, every %d", n, e.State().Every)
	}
}
