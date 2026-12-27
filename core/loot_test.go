package core

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// award is an A record of the add-on's loot outbox (addon/ForeverLogged/Loot/Store.lua on the site's repository).
func award(n, version int) string {
	return fmt.Sprintf("A^Jef Dev#1800000000#%d^%d^Jef Dev^Exsul^1800000000^The Barrow Deeps^Sonya Darkhallow^279253^Dreadspinner's Fang^4^74^Mira Vale^need^^2^Jef Dev,Smörgi Rogue^BiS%%2C finally%%3A yes^Torvin Ash:need:72:5:1:^12345:66:8^Jef Dev-1800000000", n, version)
}

func lootKey(n int) string { return fmt.Sprintf("Jef Dev#1800000000#%d", n) }

func lootFile(records ...string) string {
	if len(records) == 0 {
		return "ForeverLoggedLoot = \"\"\n"
	}
	return "ForeverLoggedLoot = \"" + strings.Join(append([]string{"FLA1^2.0.0^1"}, records...), "~") + "\"\n"
}

func TestReadLoot(t *testing.T) {
	wow := t.TempDir()
	writeSaved(t, wow, "A", "ForeverLoggedDB = {}\n"+lootFile(award(1, 1), award(2, 1))+"ForeverLoggedOutbox = \"\"\n")
	// Another account on this computer has a newer version of award 1, and an award whose key needs decoding.
	writeSaved(t, wow, "B", lootFile(award(1, 3), strings.Replace(award(4, 1), "Jef Dev#1800000000#4", "Jef%25Dev#1800000000#4", 1)))
	writeSaved(t, wow, "C", lootFile())
	writeSaved(t, wow, "D", "ForeverLoggedLoot = \"FLA9^3.0.0^2~A^Later#1#1^1\"\n")
	got := readLoot(savedOf(wow))
	var keys []string
	for _, r := range got {
		keys = append(keys, fmt.Sprintf("%s@%d", r.Key, r.Version))
		if r.Header != "FLA1^2.0.0^1" || !strings.HasPrefix(r.Raw, "A^") {
			t.Errorf("record %q: header %q, raw %q", r.Key, r.Header, r.Raw)
		}
	}
	want := []string{lootKey(1) + "@3", lootKey(2) + "@1", "Jef%Dev#1800000000#4@1"}
	if strings.Join(keys, "|") != strings.Join(want, "|") {
		t.Fatalf("readLoot = %q, want %q", keys, want)
	}
	if got[0].Raw != award(1, 3) {
		t.Errorf("the newer version keeps its own text: %q", got[0].Raw)
	}
	if got := readLoot(savedOf(t.TempDir())); len(got) != 0 {
		t.Errorf("readLoot of an empty folder = %v", got)
	}
}

func TestDecodeField(t *testing.T) {
	for in, want := range map[string]string{
		"BiS%2C finally%3A yes": "BiS, finally: yes",
		"off%5espec%7E":         "off^spec~",
		"100%":                  "100%",
		"%G1 Smörgi":            "%G1 Smörgi",
	} {
		if got := decodeField(in); got != want {
			t.Errorf("decodeField(%q) = %q, want %q", in, got, want)
		}
	}
}

// lootServer answers /api/companion/loot per key from answer (key -> status or "refused:reason"; "ok" when missing),
// and records what it got.
type lootServer struct {
	*httptest.Server
	posts  []string
	answer map[string]string
	status int
}

func newLootServer(t *testing.T) *lootServer {
	t.Helper()
	s := &lootServer{answer: map[string]string{}, status: 200}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/companion/loot" || r.Header.Get("Authorization") != "Bearer flc_x" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		var in struct{ Text string }
		_ = json.NewDecoder(r.Body).Decode(&in)
		s.posts = append(s.posts, in.Text)
		w.Header().Set("Content-Type", "application/json")
		if s.status != 200 {
			w.WriteHeader(s.status)
			_, _ = w.Write([]byte(`{"error":"no"}`))
			return
		}
		type result struct {
			Key     string `json:"key"`
			Version int    `json:"version"`
			Status  string `json:"status"`
			Reason  string `json:"reason,omitempty"`
		}
		var out []result
		for _, raw := range strings.Split(in.Text, "~")[1:] {
			f := strings.Split(raw, "^")
			var v int
			_, _ = fmt.Sscan(f[2], &v)
			key := decodeField(f[1])
			res := result{Key: key, Version: v, Status: "ok"}
			if a := s.answer[key]; strings.HasPrefix(a, "refused:") {
				res.Status, res.Reason = "refused", strings.TrimPrefix(a, "refused:")
			} else if a != "" {
				res.Status = a
			}
			out = append(out, res)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"results": out})
	}))
	t.Cleanup(s.Close)
	return s
}

func lootConfig(t *testing.T, server string, records ...string) Config {
	wow := t.TempDir()
	writeSaved(t, wow, "A", lootFile(records...))
	return Config{Server: server, Token: "flc_x", WoW: wow, Errors: map[string]string{}}
}

// keysIn lists the award keys and versions of a posted text.
func keysIn(text string) []string {
	var out []string
	for _, raw := range strings.Split(text, "~")[1:] {
		f := strings.Split(raw, "^")
		out = append(out, f[1]+"@"+f[2])
	}
	return out
}

func TestSendLootPostsNewAndChangedAwardsOnce(t *testing.T) {
	srv := newLootServer(t)
	c := lootConfig(t, srv.URL, award(1, 1), award(2, 1))
	n, notes, err := sendLoot(&c, savedOf(c.WoW))
	if err != nil || n != 2 || notes != nil {
		t.Fatalf("first send = %d, %q, %v; want 2, nil, nil", n, notes, err)
	}
	if len(srv.posts) != 1 || !strings.HasPrefix(srv.posts[0], "FLA1^2.0.0^1~") || srv.posts[0] != "FLA1^2.0.0^1~"+award(1, 1)+"~"+award(2, 1) {
		t.Fatalf("posted %q", srv.posts)
	}
	if n, _, _ := sendLoot(&c, savedOf(c.WoW)); n != 0 || len(srv.posts) != 1 {
		t.Fatalf("unchanged outbox: sent %d, %d posts; want 0 and still 1", n, len(srv.posts))
	}
	// The master looter changed award 2: only that one goes again.
	writeSaved(t, c.WoW, "A", lootFile(award(1, 1), award(2, 2)))
	if n, _, _ := sendLoot(&c, savedOf(c.WoW)); n != 1 || len(srv.posts) != 2 || strings.Join(keysIn(srv.posts[1]), ",") != lootKey(2)+"@2" {
		t.Fatalf("changed award: sent %d, posts %q", n, srv.posts)
	}
}

func TestSendLootRemembersRefusalsAndTellsTheAddon(t *testing.T) {
	srv := newLootServer(t)
	srv.answer[lootKey(2)] = "refused:The master looter is not one of your characters on the site."
	c := lootConfig(t, srv.URL, award(1, 1), award(2, 1))
	n, notes, err := sendLoot(&c, savedOf(c.WoW))
	if err != nil || n != 1 || len(notes) != 1 || notes[0] != "An award was not accepted by the site: "+lootKey(2)+": The master looter is not one of your characters on the site." {
		t.Fatalf("send = %d, %q, %v", n, notes, err)
	}
	if c.Errors["loot:"+lootKey(2)] != "The master looter is not one of your characters on the site." || len(c.Errors) != 1 {
		t.Fatalf("errors = %v", c.Errors)
	}
	if _, ok := c.LootRefused[lootKey(2)+"@1"]; !ok {
		t.Fatalf("refusals = %v", c.LootRefused)
	}
	// The same refused version is not sent again the same day, and the add-on keeps hearing about it.
	for i := 0; i < 2; i++ {
		if n, notes, _ := sendLoot(&c, savedOf(c.WoW)); n != 0 || notes != nil || len(srv.posts) != 1 {
			t.Fatalf("round %d: sent %d, notes %q, %d posts", i, n, notes, len(srv.posts))
		}
	}
	if c.Errors["loot:"+lootKey(2)] == "" {
		t.Fatal("the refusal left the errors")
	}
	// A higher version goes again; taken, the refusal is gone.
	delete(srv.answer, lootKey(2))
	writeSaved(t, c.WoW, "A", lootFile(award(1, 1), award(2, 2)))
	if n, _, _ := sendLoot(&c, savedOf(c.WoW)); n != 1 || len(srv.posts) != 2 {
		t.Fatalf("higher version: sent %d, %d posts", n, len(srv.posts))
	}
	if len(c.Errors) != 0 || len(c.LootRefused) != 0 {
		t.Fatalf("after the site took it: errors %v, refusals %v", c.Errors, c.LootRefused)
	}
}

func TestSendLootForgetsWhatLeftTheOutbox(t *testing.T) {
	srv := newLootServer(t)
	srv.answer[lootKey(2)] = "refused:Broken."
	c := lootConfig(t, srv.URL, award(1, 1), award(2, 1))
	c.Errors["sig1"] = "A signup error stays."
	_, _, _ = sendLoot(&c, savedOf(c.WoW))
	// The sync confirmed award 1 and the master looter removed refused award 2 in game.
	writeSaved(t, c.WoW, "A", lootFile())
	if n, notes, err := sendLoot(&c, savedOf(c.WoW)); n != 0 || notes != nil || err != nil {
		t.Fatalf("empty outbox: %d, %q, %v", n, notes, err)
	}
	if len(c.LootSent) != 0 || len(c.LootRefused) != 0 || len(c.Errors) != 1 || c.Errors["sig1"] == "" {
		t.Fatalf("sent %v, refused %v, errors %v", c.LootSent, c.LootRefused, c.Errors)
	}
}

// What was read is not everything when one account's file could not be read. An award that is not in it may be in
// that file: nothing about it is forgotten, or it would go again (and its refusal would leave the addon) for as long
// as the file cannot be read.
func TestSendLootForgetsNothingWhenNotEverythingWasRead(t *testing.T) {
	srv := newLootServer(t)
	srv.answer[lootKey(2)] = "refused:Broken."
	c := lootConfig(t, srv.URL, award(1, 1), award(2, 1))
	_, _, _ = sendLoot(&c, savedOf(c.WoW))
	// The file with both awards cannot be read; another account's file has a new award.
	part := saved{texts: [][]byte{[]byte(lootFile(award(3, 1)))}, partial: true}
	if n, notes, err := sendLoot(&c, part); n != 1 || notes != nil || err != nil {
		t.Fatalf("a partial read: %d, %q, %v", n, notes, err)
	}
	if len(c.LootSent) != 2 || len(c.LootRefused) != 1 || c.Errors["loot:"+lootKey(2)] != "Broken." {
		t.Fatalf("sent %v, refused %v, errors %v", c.LootSent, c.LootRefused, c.Errors)
	}
	// Everything can be read again: nothing goes twice.
	posts := len(srv.posts)
	writeSaved(t, c.WoW, "B", lootFile(award(3, 1)))
	if n, _, _ := sendLoot(&c, savedOf(c.WoW)); n != 0 || len(srv.posts) != posts {
		t.Fatalf("after the file came back: sent %d, %d more posts", n, len(srv.posts)-posts)
	}
}

func TestSendLootRetriesWhatTheSiteCouldNotStore(t *testing.T) {
	srv := newLootServer(t)
	srv.answer[lootKey(1)] = "retry"
	c := lootConfig(t, srv.URL, award(1, 1))
	for i := 0; i < 2; i++ {
		if n, notes, err := sendLoot(&c, savedOf(c.WoW)); n != 0 || notes != nil || err != nil {
			t.Fatalf("round %d: %d, %q, %v", i, n, notes, err)
		}
	}
	if len(srv.posts) != 2 || len(c.LootSent) != 0 || len(c.LootRefused) != 0 {
		t.Fatalf("posts %d, sent %v, refused %v", len(srv.posts), c.LootSent, c.LootRefused)
	}
}

func TestSendLootServerTrouble(t *testing.T) {
	for _, status := range []int{404, 408, 429, 500, 503} {
		srv := newLootServer(t)
		srv.status = status
		c := lootConfig(t, srv.URL, award(1, 1))
		for i := 0; i < 2; i++ {
			if n, notes, err := sendLoot(&c, savedOf(c.WoW)); n != 0 || notes != nil || err != nil {
				t.Fatalf("%d: send = %d, %q, %v", status, n, notes, err)
			}
		}
		if len(srv.posts) != 2 || len(c.LootSent) != 0 {
			t.Errorf("%d: %d posts, sent %v; want 2 posts and nothing remembered", status, len(srv.posts), c.LootSent)
		}
	}
	srv := newLootServer(t)
	srv.status = 400
	c := lootConfig(t, srv.URL, award(1, 1))
	if _, notes, err := sendLoot(&c, savedOf(c.WoW)); err != nil || len(notes) != 1 || notes[0] != "The site did not take the loot awards (it answered 400)." {
		t.Fatalf("400: notes %q, err %v", notes, err)
	}
	srv.status = 401
	if _, _, err := sendLoot(&c, savedOf(c.WoW)); !errors.Is(err, errUnlinked) {
		t.Fatalf("401: err = %v, want errUnlinked", err)
	}
	c = lootConfig(t, "http://127.0.0.1:1", award(1, 1))
	if n, notes, err := sendLoot(&c, savedOf(c.WoW)); n != 0 || notes != nil || err != nil {
		t.Fatalf("unreachable: %d, %q, %v", n, notes, err)
	}
}

func TestSendLootInBatches(t *testing.T) {
	srv := newLootServer(t)
	var records []string
	for i := 1; i <= 120; i++ {
		records = append(records, award(i, 1))
	}
	c := lootConfig(t, srv.URL, records...)
	if n, _, err := sendLoot(&c, savedOf(c.WoW)); n != 120 || err != nil {
		t.Fatalf("send = %d, %v", n, err)
	}
	var sizes []int
	for _, p := range srv.posts {
		sizes = append(sizes, len(keysIn(p)))
	}
	if fmt.Sprint(sizes) != "[50 50 20]" {
		t.Fatalf("batches = %v, want [50 50 20]", sizes)
	}
}

func TestSendLootNothingToSend(t *testing.T) {
	srv := newLootServer(t)
	c := lootConfig(t, srv.URL)
	if n, notes, err := sendLoot(&c, savedOf(c.WoW)); n != 0 || notes != nil || err != nil || len(srv.posts) != 0 {
		t.Fatalf("send = %d, %q, %v with %d posts", n, notes, err, len(srv.posts))
	}
}

// A refusal the player can fix (claim the master looter on the Roster tab) is tried once more a day later, and every
// day while the site refuses it.
func TestSendLootRetriesARefusalOnceADay(t *testing.T) {
	clock := time.Date(2026, 12, 21, 20, 0, 0, 0, time.UTC)
	defer func(old func() time.Time) { now = old }(now)
	now = func() time.Time { return clock }
	srv := newLootServer(t)
	srv.answer[lootKey(2)] = "refused:The master looter is not one of your characters on the site. Claim it on the Roster tab."
	c := lootConfig(t, srv.URL, award(1, 1), award(2, 1))
	if n, _, _ := sendLoot(&c, savedOf(c.WoW)); n != 1 || len(srv.posts) != 1 {
		t.Fatalf("first round: sent %d, %d posts", n, len(srv.posts))
	}
	clock = clock.Add(23*time.Hour + 59*time.Minute)
	if _, notes, _ := sendLoot(&c, savedOf(c.WoW)); notes != nil || len(srv.posts) != 1 {
		t.Fatalf("within a day: notes %q, %d posts", notes, len(srv.posts))
	}
	// A day later it goes once more, alone; refused again, it waits another day and the add-on keeps the reason.
	clock = clock.Add(2 * time.Minute)
	if n, notes, _ := sendLoot(&c, savedOf(c.WoW)); n != 0 || len(notes) != 1 || len(srv.posts) != 2 || strings.Join(keysIn(srv.posts[1]), ",") != lootKey(2)+"@1" {
		t.Fatalf("a day later: sent %d, notes %q, posts %q", n, notes, srv.posts)
	}
	clock = clock.Add(12 * time.Hour)
	if _, _, _ = sendLoot(&c, savedOf(c.WoW)); len(srv.posts) != 2 || c.Errors["loot:"+lootKey(2)] == "" {
		t.Fatalf("refused again: %d posts, errors %v", len(srv.posts), c.Errors)
	}
	// The player claimed the character: the next day the site takes it, and the refusal is gone.
	delete(srv.answer, lootKey(2))
	clock = clock.Add(12 * time.Hour)
	if n, notes, _ := sendLoot(&c, savedOf(c.WoW)); n != 1 || notes != nil || len(srv.posts) != 3 {
		t.Fatalf("fixed: sent %d, notes %q, %d posts", n, notes, len(srv.posts))
	}
	if len(c.LootRefused) != 0 || len(c.Errors) != 0 || c.LootSent[lootKey(2)].Version != 1 {
		t.Fatalf("after the site took it: refused %v, errors %v, sent %v", c.LootRefused, c.Errors, c.LootSent)
	}
}

// An award the site took stays in the add-on's outbox until a sync confirms it. When that never comes (the sync's a
// records cover 30 days of uploads), the companion posts it again 7 days after the site took it: the site keeps it and
// notes the upload, and the next sync confirms it.
func TestSendLootPostsATakenAwardAgainAfterAWeek(t *testing.T) {
	clock := time.Date(2026, 12, 21, 20, 0, 0, 0, time.UTC)
	defer func(old func() time.Time) { now = old }(now)
	now = func() time.Time { return clock }
	srv := newLootServer(t)
	c := lootConfig(t, srv.URL, award(1, 1), award(2, 1))
	if n, _, _ := sendLoot(&c, savedOf(c.WoW)); n != 2 || len(srv.posts) != 1 {
		t.Fatalf("first round: sent %d, %d posts", n, len(srv.posts))
	}
	if got := c.LootSent[lootKey(1)]; got.Version != 1 || !got.At.Equal(clock) {
		t.Fatalf("remembered %+v, want version 1 at %v", got, clock)
	}
	clock = clock.Add(7*24*time.Hour - time.Minute)
	if n, _, _ := sendLoot(&c, savedOf(c.WoW)); n != 0 || len(srv.posts) != 1 {
		t.Fatalf("within the week: sent %d, %d posts", n, len(srv.posts))
	}
	// The sync confirmed award 2 (the add-on dropped it); award 1 is still in the outbox a week later: it goes again.
	writeSaved(t, c.WoW, "A", lootFile(award(1, 1)))
	clock = clock.Add(2 * time.Minute)
	if n, _, _ := sendLoot(&c, savedOf(c.WoW)); n != 1 || len(srv.posts) != 2 || strings.Join(keysIn(srv.posts[1]), ",") != lootKey(1)+"@1" {
		t.Fatalf("a week later: sent %d, posts %q", n, srv.posts)
	}
	if got := c.LootSent[lootKey(1)]; !got.At.Equal(clock) {
		t.Fatalf("the new post is remembered: %+v", got)
	}
	if n, _, _ := sendLoot(&c, savedOf(c.WoW)); n != 0 || len(srv.posts) != 2 {
		t.Fatalf("right after: sent %d, %d posts", n, len(srv.posts))
	}
}

// Settings from before the time was kept (a bare version per key) still load: such an award goes again once.
func TestLootSentFromOlderSettings(t *testing.T) {
	var c Config
	if err := json.Unmarshal([]byte(`{"lootSent":{"`+lootKey(1)+`":2,"`+lootKey(2)+`":{"version":3,"at":"2026-12-21T20:00:00Z"}}}`), &c); err != nil {
		t.Fatal(err)
	}
	if c.LootSent[lootKey(1)].Version != 2 || !c.LootSent[lootKey(1)].At.IsZero() || c.LootSent[lootKey(2)].Version != 3 {
		t.Fatalf("loaded %+v", c.LootSent)
	}
}

// The add-on reads refused awards from ForeverLoggedSyncErrors with this pattern (Loot/Store.lua: S.Refused), after
// splitting the long string into lines.
var addonRefused = regexp.MustCompile(`^loot:([^\^]+)\^(.*)$`)

func TestDataFileCarriesRefusedAwardsForTheAddon(t *testing.T) {
	c := Config{Errors: map[string]string{
		"loot:" + lootKey(2): "The master looter is not one of your characters on the site.",
		"sig1":               "That raid has already started.",
	}}
	file := dataFile("FS1^1800000000^Jef", c, time.Time{})
	start := strings.Index(file, "ForeverLoggedSyncErrors = [==[\n")
	if start < 0 {
		t.Fatalf("no errors in %q", file)
	}
	body := file[start+len("ForeverLoggedSyncErrors = [==[\n"):]
	body = body[:strings.Index(body, "]==]")]
	var found []string
	for _, line := range strings.Split(body, "\n") {
		if m := addonRefused.FindStringSubmatch(line); m != nil {
			found = append(found, m[1]+" => "+m[2])
		}
	}
	if len(found) != 1 || found[0] != lootKey(2)+" => The master looter is not one of your characters on the site." {
		t.Fatalf("refused awards the add-on reads: %q", found)
	}
}

// A whole round: the signups, the report and the loot go out, and the refusal lands in the add-on's data file.
func TestCycleSendsLootAndWritesRefusals(t *testing.T) {
	var lootPosts int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/companion/loot":
			lootPosts++
			_, _ = w.Write([]byte(`{"results":[{"key":"` + lootKey(1) + `","version":1,"status":"refused","reason":"Not yours."}]}`))
		case "/api/companion/sync":
			_, _ = w.Write([]byte(`{"text":"FS1^1800000000^Jef\ng^exsul^Exsul^officer^1"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	wow := t.TempDir()
	addon := filepath.Join(wow, "Interface", "AddOns", "ForeverLogged")
	if err := os.MkdirAll(addon, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(addon, "ForeverLogged.toc"), []byte("## Title: ForeverLogged\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	writeSaved(t, wow, "A", lootFile(award(1, 1)))
	t.Setenv("FOREVERLOGGED_CONFIG", filepath.Join(t.TempDir(), "companion.json"))
	c := Config{Server: srv.URL, Token: "flc_x", WoW: wow, Errors: map[string]string{}}
	var site siteText
	r, err := cycle(&c, &site, plan{})
	if err != nil || r.looted != 0 || len(r.lootNotes) != 1 || lootPosts != 1 {
		t.Fatalf("cycle = %+v, %v with %d loot posts", r, err, lootPosts)
	}
	data, _ := os.ReadFile(filepath.Join(addon, "CompanionData.lua"))
	if !strings.Contains(string(data), "\nloot:"+lootKey(1)+"^Not yours.") {
		t.Fatalf("CompanionData.lua = %q", data)
	}
	// The next round sends nothing and keeps the line.
	if _, err := cycle(&c, &site, plan{}); err != nil || lootPosts != 1 {
		t.Fatalf("second round: %v with %d loot posts", err, lootPosts)
	}
	data, _ = os.ReadFile(filepath.Join(addon, "CompanionData.lua"))
	if !strings.Contains(string(data), "loot:"+lootKey(1)+"^Not yours.") {
		t.Fatalf("second round lost the refusal: %q", data)
	}
	// Saved with the settings, so a restart does not send it again.
	saved, _ := os.ReadFile(os.Getenv("FOREVERLOGGED_CONFIG"))
	if !strings.Contains(string(saved), `"lootRefused"`) {
		t.Fatalf("companion.json = %s", saved)
	}
}

// lootEngine is an engine linked to server, with a game folder that has the addon and a loot memory to forget.
func lootEngine(t *testing.T, server string) *Engine {
	t.Helper()
	wow := t.TempDir()
	addon := filepath.Join(wow, "Interface", "AddOns", "ForeverLogged")
	if err := os.MkdirAll(addon, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(addon, "ForeverLogged.toc"), []byte("## Title: ForeverLogged\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FOREVERLOGGED_CONFIG", filepath.Join(t.TempDir(), "companion.json"))
	if err := saveConfig(Config{Server: server, Token: "flc_x", WoW: wow}); err != nil {
		t.Fatal(err)
	}
	e := NewEngine(nil)
	e.mu.Lock()
	e.cfg.LootSent = map[string]LootTaken{lootKey(1): {Version: 1, At: now()}}
	e.cfg.LootRefused = map[string]LootRefusal{lootKey(2) + "@1": {Reason: "No.", At: now()}}
	e.cfg.Errors = map[string]string{"loot:" + lootKey(2): "No.", "sig1": "A signup error stays."}
	_ = saveConfig(e.cfg)
	e.mu.Unlock()
	return e
}

// forgotLoot fails unless the engine, and its settings file, forgot the loot outbox but kept the signup error.
func forgotLoot(t *testing.T, e *Engine, when string) {
	t.Helper()
	e.mu.Lock()
	defer e.mu.Unlock()
	if len(e.cfg.LootSent) != 0 || len(e.cfg.LootRefused) != 0 || e.cfg.Errors["loot:"+lootKey(2)] != "" || e.cfg.Errors["sig1"] == "" {
		t.Fatalf("%s: sent %v, refused %v, errors %v", when, e.cfg.LootSent, e.cfg.LootRefused, e.cfg.Errors)
	}
	if saved := loadConfig(); len(saved.LootSent) != 0 || len(saved.LootRefused) != 0 {
		t.Fatalf("%s: companion.json still has sent %v, refused %v", when, saved.LootSent, saved.LootRefused)
	}
}

func TestEngineForgetsLootForAnotherServer(t *testing.T) {
	e := lootEngine(t, "http://127.0.0.1:1")
	e.SetServer("http://127.0.0.1:1/")
	if len(e.cfg.LootSent) != 1 {
		t.Fatalf("the same server forgot the loot: %v", e.cfg.LootSent)
	}
	e.SetServer("http://127.0.0.1:2")
	forgotLoot(t, e, "another server")
}

func TestEngineForgetsLootOnUnlink(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) }))
	defer srv.Close()
	e := lootEngine(t, srv.URL)
	e.Unlink()
	forgotLoot(t, e, "unlink")
}

func TestEngineForgetsLootWhenTheSiteUnlinksIt(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusUnauthorized) }))
	defer srv.Close()
	e := lootEngine(t, srv.URL)
	e.round()
	if e.cfg.Token != "" {
		t.Fatal("still linked after a 401")
	}
	forgotLoot(t, e, "unlinked by the site")
}

func TestEngineForgetsLootOnLink(t *testing.T) {
	defer func(old time.Duration) { linkPoll = old }(linkPoll)
	linkPoll = 10 * time.Millisecond
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/companion/link":
			_, _ = w.Write([]byte(`{"code":"ABCD","secret":"s","url":"http://example.test/link"}`))
		case "/api/companion/token":
			_, _ = w.Write([]byte(`{"token":"flc_new"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	e := lootEngine(t, srv.URL)
	e.mu.Lock()
	e.cfg.Token = ""
	e.mu.Unlock()
	e.Link()
	deadline := time.Now().Add(5 * time.Second)
	for {
		e.mu.Lock()
		linked := e.cfg.Token == "flc_new"
		e.mu.Unlock()
		if linked {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("never linked")
		}
		time.Sleep(5 * time.Millisecond)
	}
	forgotLoot(t, e, "link")
}

// The player points the companion at another site while a round runs: the round does not bring back what the old
// site took.
func TestEngineRoundDuringAServerChangeKeepsNoLoot(t *testing.T) {
	var e *Engine
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/companion/loot":
			e.SetServer("http://127.0.0.1:2")
			_, _ = w.Write([]byte(`{"results":[{"key":"` + lootKey(3) + `","version":1,"status":"ok"}]}`))
		case "/api/companion/sync":
			_, _ = w.Write([]byte(`{"text":"FS1^1800000000^Jef"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	e = lootEngine(t, srv.URL)
	writeSaved(t, e.cfg.WoW, "A", lootFile(award(3, 1)))
	e.round()
	forgotLoot(t, e, "a round during a server change")
}
