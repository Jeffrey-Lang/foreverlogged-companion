package core

import (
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
	if err != nil || !r.fetched || !r.stampAsked || r.stamp != "A" || r.noStamps || site.stamp != "A" || !site.at.Equal(stampNow) || s.asked() != "stamp sync" {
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
	if err != nil || !r.fetched || !r.stampAsked || !r.noStamps || r.stamp != "" || site.stamp != "" {
		t.Fatalf("first round: %+v, %v", r, err)
	}
	// Told that the site has none, a round fetches every time, as before 1.7.0, and does not ask for the stamp.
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
	if err != nil || !r.fetched || !r.stampAsked || r.noStamps || r.stamp != "" || site.stamp != "" {
		t.Fatalf("a failed ask: %+v, %v", r, err)
	}
}
