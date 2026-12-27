package core

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"
)

// oldSignup is a signup as an addon before 3.0 saves it in its outbox.
const oldSignup = "6b2f1c00beef^Bronwyn^" + raidID + "^going^1798300000"

// A game folder whose path holds a character that means something in a file pattern, such as "Games [SSD]": the saved
// variables are found all the same.
func TestSavedFilesInAFolderWithBrackets(t *testing.T) {
	wow := filepath.Join(t.TempDir(), "Games [SSD]", "World of Warcraft", "_forever_")
	everything := savedFile([]string{oldSignup}, []string{signup("a1")}) +
		"ForeverLoggedReport = \"FR1^3.0.0~C^Bronwyn^MAGE^60^Ashen Vale^1800000000\"\r\n" +
		"ForeverLoggedMarks = \"Bronwyn-1800000000^Bronwyn^1800000000^0\"\r\n" +
		"ForeverLoggedBis = \"19019^warrior_fury^1^1798000000^Thunderfury^5\"\r\n" +
		lootFile(award(1, 1))
	writeSaved(t, wow, "B", everything)
	writeSaved(t, wow, "A", actionsFile())
	// An account that never loaded the addon, and a file where an account's folder is expected.
	if err := os.MkdirAll(filepath.Join(wow, "WTF", "Account", "C", "SavedVariables"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wow, "WTF", "Account", "notes.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	want := []string{savedPath(wow, "A"), savedPath(wow, "B")}
	if got := savedFiles(wow); !reflect.DeepEqual(got, want) {
		t.Fatalf("savedFiles = %q, want %q", got, want)
	}
	actions, _ := readActions(savedOf(wow))
	if len(readOutbox(savedOf(wow))) != 1 || len(actions) != 1 || readReport(savedOf(wow)) == "" || len(readLoot(savedOf(wow))) != 1 || len(readSavedMarks(wow)) != 1 || len(readSavedBis(wow)) != 1 || len(lookAt(wow)) != 2 {
		t.Fatalf("outbox %d, actions %d, report %q, loot %d, marks %d, bis %d, looks %d", len(readOutbox(savedOf(wow))), len(actions), readReport(savedOf(wow)),
			len(readLoot(savedOf(wow))), len(readSavedMarks(wow)), len(readSavedBis(wow)), len(lookAt(wow)))
	}
	// A folder without the game's accounts has none.
	if got := savedFiles(t.TempDir()); len(got) != 0 {
		t.Fatalf("an empty folder: %q", got)
	}
}

// What may be an account's folder: a folder, and also a link to one. On Windows a junction, which players use to share
// one account folder between two installations, shows as neither a folder nor a symlink: it is looked into as well.
// Only a plain file is certainly no account.
func TestWhatMayBeAnAccountsFolder(t *testing.T) {
	for mode, want := range map[fs.FileMode]bool{
		fs.ModeDir:       true,
		fs.ModeSymlink:   true,
		fs.ModeIrregular: true, // a junction on Windows
		0:                false,
	} {
		if got := mayBeAccount(mode); got != want {
			t.Errorf("mayBeAccount(%v) = %v, want %v", mode, got, want)
		}
	}
	if runtime.GOOS == "windows" {
		return // making a link needs special rights there
	}
	// An account folder that is a link to a folder elsewhere is read like any other.
	wow := t.TempDir()
	elsewhere := filepath.Join(t.TempDir(), "SHARED")
	if err := os.MkdirAll(filepath.Join(elsewhere, "SavedVariables"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(elsewhere, "SavedVariables", "ForeverLogged.lua"), []byte(actionsFile(signup("a1"))), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(wow, "WTF", "Account"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(elsewhere, filepath.Join(wow, "WTF", "Account", "SHARED")); err != nil {
		t.Fatal(err)
	}
	if got := savedFiles(wow); !reflect.DeepEqual(got, []string{savedPath(wow, "SHARED")}) {
		t.Fatalf("savedFiles = %q", got)
	}
	if actions, _ := readActions(savedOf(wow)); len(actions) != 1 {
		t.Fatalf("the actions of a linked account folder: %+v", actions)
	}
}

func TestReadSaved(t *testing.T) {
	wow := t.TempDir()
	writeSaved(t, wow, "B", "second")
	writeSaved(t, wow, "A", "first")
	looks := lookAt(wow)
	s, unread, err := readSaved(wow, looks)
	if err != nil || unread != nil || s.partial || len(s.texts) != 2 || string(s.texts[0]) != "first" || string(s.texts[1]) != "second" {
		t.Fatalf("readSaved = %q, %v, %v", s.texts, unread, err)
	}
	// The game wrote after the look: what was read may be half a file, and is thrown away.
	gameWrites(t, wow, "A", "first, written again", time.Now().Add(time.Hour))
	if s, unread, err := readSaved(wow, looks); !errors.Is(err, errMoved) || unread != nil || len(s.texts) != 0 {
		t.Fatalf("a file that changed since the look: %q, %v, %v", s.texts, unread, err)
	}
	// So is it when another account's file appeared.
	looks = lookAt(wow)
	writeSaved(t, wow, "C", "third")
	if s, _, err := readSaved(wow, looks); !errors.Is(err, errMoved) || len(s.texts) != 0 {
		t.Fatalf("a new file since the look: %q, %v", s.texts, err)
	}
	// No saved variables at all is no trouble.
	if s, unread, err := readSaved(t.TempDir(), nil); err != nil || unread != nil || s.partial || len(s.texts) != 0 {
		t.Fatalf("an empty folder: %q, %v, %v", s.texts, unread, err)
	}
	// A file that cannot be read (on Windows: another program holds it) is never an empty file: it is named, with
	// why, and what was read of the others is marked as not everything.
	if runtime.GOOS == "windows" {
		return // a file cannot be made unreadable this way there
	}
	looks = lookAt(wow)
	if err := os.Chmod(savedPath(wow, "B"), 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(savedPath(wow, "B"), 0o644) })
	s, unread, err = readSaved(wow, looks)
	if err != nil || !reflect.DeepEqual(unread, []unreadFile{{account: "B", why: "permission denied"}}) {
		t.Fatalf("a file that cannot be read: %+v, %v", unread, err)
	}
	if !s.partial || len(s.texts) != 2 || string(s.texts[0]) != "first, written again" || string(s.texts[1]) != "third" {
		t.Fatalf("the files that can be read: %q, partial %v", s.texts, s.partial)
	}
}

// The log and the window name the account's folder, so the player knows where to look.
func TestUnreadText(t *testing.T) {
	one := []unreadFile{{account: "OLD", why: "permission denied"}}
	if got, want := unreadText(one), "The saved variables of game account OLD cannot be read (permission denied). What was done in game on that account is not sent until they can."; got != want {
		t.Errorf("one account:\n%s\nwant\n%s", got, want)
	}
	two := append(one, unreadFile{account: "SECOND", why: "access is denied"})
	if got, want := unreadText(two), "The saved variables of game accounts OLD and SECOND cannot be read (permission denied). What was done in game on those accounts is not sent until they can."; got != want {
		t.Errorf("two accounts:\n%s\nwant\n%s", got, want)
	}
}

// A saved variables file that cannot be read for a moment is not an addon that dropped everything: the round sends
// nothing and forgets nothing, of the signups, the actions and the loot.
func TestARoundForgetsNothingWhenAFileCannotBeRead(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a file cannot be made unreadable this way on Windows")
	}
	s := newFakeSite(t)
	s.stamp = "A"
	s.raw["/api/companion/loot"] = `{"results":[{"key":"` + lootKey(1) + `","version":1,"status":"ok"}]}`
	e, wow := siteEngine(t, s.URL)
	writeSaved(t, wow, "A", savedFile([]string{oldSignup}, []string{signup("a1")})+lootFile(award(1, 1)))
	e.round()
	if fmt.Sprint(e.cfg.Acked) != "[6b2f1c00beef a1]" || len(e.cfg.LootSent) != 1 {
		t.Fatalf("after the first round: acked %v, loot %v", e.cfg.Acked, e.cfg.LootSent)
	}
	if err := os.Chmod(savedPath(wow, "A"), 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(savedPath(wow, "A"), 0o644) })
	unreadable := "The saved variables of game account A cannot be read (permission denied). What was done in game on that account is not sent until they can."
	e.round()
	e.round()
	if fmt.Sprint(e.cfg.Acked) != "[6b2f1c00beef a1]" || len(e.cfg.LootSent) != 1 || !strings.Contains(dataOf(t, wow), "ForeverLoggedAcks = \"6b2f1c00beef,a1\"") {
		t.Fatalf("while the file cannot be read: acked %v, loot %v", e.cfg.Acked, e.cfg.LootSent)
	}
	if e.State().Status != "ok" || hasLog(e, unreadable) != 0 {
		t.Fatalf("status %q, log %v", e.State().Status, logTexts(e))
	}
	// It lasts: the player hears it once.
	e.round()
	e.round()
	if hasLog(e, unreadable) != 1 {
		t.Fatalf("log %v", logTexts(e))
	}
	if err := os.Chmod(savedPath(wow, "A"), 0o644); err != nil {
		t.Fatal(err)
	}
	e.round()
	if s.hits(outboxPath) != 1 || s.hits(actionsPath) != 1 || s.hits("/api/companion/loot") != 1 {
		t.Fatalf("something went twice: %s", s.asked())
	}
}

// A folder that cannot be looked into is not a folder without saved variables: the file may be there. Only "it is not
// there" means there is none. Anything else counts as a file that cannot be read.
func TestLookAtKeepsWhatItCannotLookInto(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a folder cannot be closed this way on Windows")
	}
	wow := t.TempDir()
	writeSaved(t, wow, "A", "first")
	writeSaved(t, wow, "B", "second")
	accounts := filepath.Join(wow, "WTF", "Account")
	// The folder of account B cannot be entered.
	closed := filepath.Join(accounts, "B")
	if err := os.Chmod(closed, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(closed, 0o755) })
	looks := lookAt(wow)
	if len(looks) != 2 || looks[savedPath(wow, "A")].unread != "" || looks[savedPath(wow, "B")].unread != "permission denied" {
		t.Fatalf("lookAt = %+v", looks)
	}
	// That it cannot be looked into is how it looks: when it opens, that is a change.
	if sameLooks(looks, map[string]fileLook{savedPath(wow, "A"): looks[savedPath(wow, "A")], savedPath(wow, "B"): {}}) {
		t.Fatal("a file that cannot be looked at looks the same as one that can")
	}
	s, unread, err := readSaved(wow, looks)
	if err != nil || !reflect.DeepEqual(unread, []unreadFile{{account: "B", why: "permission denied"}}) || !s.partial || len(s.texts) != 1 || string(s.texts[0]) != "first" {
		t.Fatalf("readSaved = %q, %+v, %v", s.texts, unread, err)
	}
	// The real pulls and the BIS places read the files that can be looked at, as before.
	if got := savedFiles(wow); !reflect.DeepEqual(got, []string{savedPath(wow, "A")}) {
		t.Fatalf("savedFiles = %q", got)
	}
	if err := os.Chmod(closed, 0o755); err != nil {
		t.Fatal(err)
	}
	// The folder with the accounts itself cannot be listed.
	if err := os.Chmod(accounts, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(accounts, 0o755) })
	looks = lookAt(wow)
	if len(looks) != 1 || looks[accounts].unread != "permission denied" {
		t.Fatalf("lookAt = %+v", looks)
	}
	s, unread, err = readSaved(wow, looks)
	if err != nil || !reflect.DeepEqual(unread, []unreadFile{{account: "", why: "permission denied"}}) || !s.partial || len(s.texts) != 0 {
		t.Fatalf("readSaved = %q, %+v, %v", s.texts, unread, err)
	}
	if got, want := unreadText(unread), "The folder with the game's accounts cannot be read (permission denied). Nothing made in game is sent until it can."; got != want {
		t.Fatalf("unreadText =\n%s\nwant\n%s", got, want)
	}
	if got := savedFiles(wow); len(got) != 0 {
		t.Fatalf("savedFiles = %q", got)
	}
}

// The folder with the accounts cannot be listed for a while (a backup or a sync program has it, or its rights are
// wrong). That is not an addon that dropped everything: the round keeps its acks, and nothing goes twice afterwards.
func TestARoundForgetsNothingWhenTheAccountsCannotBeListed(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a folder cannot be closed this way on Windows")
	}
	s := newFakeSite(t)
	s.stamp = "A"
	clock := setClock(t, watchNow)
	e, wow := siteEngine(t, s.URL)
	gameWrites(t, wow, "A", savedFile([]string{oldSignup}, []string{signup("a1")}), watchNow.Add(-time.Hour))
	e.round()
	e.watchTick(watchNow)
	accounts := filepath.Join(wow, "WTF", "Account")
	if err := os.Chmod(accounts, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(accounts, 0o755) })
	said := "The folder with the game's accounts cannot be read (permission denied). Nothing made in game is sent until it can."
	settle(e, clock)
	for i := 1; i <= 4; i++ {
		e.round()
		if fmt.Sprint(e.cfg.Acked) != "[6b2f1c00beef a1]" || !strings.Contains(dataOf(t, wow), "ForeverLoggedAcks = \"6b2f1c00beef,a1\"") {
			t.Fatalf("round %d while the folder cannot be listed: acked %v", i, e.cfg.Acked)
		}
		if want := map[bool]string{true: said}[i >= unreadTold]; e.State().Message != want {
			t.Fatalf("round %d: message %q, want %q", i, e.State().Message, want)
		}
	}
	if err := os.Chmod(accounts, 0o755); err != nil {
		t.Fatal(err)
	}
	settle(e, clock)
	e.round()
	if s.hits(outboxPath) != 1 || s.hits(actionsPath) != 1 || e.State().Message != "" || hasLog(e, said) != 1 {
		t.Fatalf("after the folder came back: asked %q, message %q, log %v", s.asked(), e.State().Message, logTexts(e))
	}
}

// One account's file that stays unreadable (the folder of an account the player no longer uses, say) must not stop
// what the other accounts do in game for ever. After three rounds the companion goes on with the files it can read.
// It forgets nothing meanwhile: what looks dropped may be in the file it cannot read. And the window says so while it
// lasts, with the name of the account's folder.
func TestARoundGoesOnWithTheAccountsItCanRead(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a file cannot be made unreadable this way on Windows")
	}
	s := newFakeSite(t)
	s.stamp = "A"
	s.raw["/api/companion/loot"] = `{"results":[{"key":"` + lootKey(1) + `","version":1,"status":"ok"}]}`
	clock := setClock(t, watchNow)
	e, wow := siteEngine(t, s.URL)
	written := time.Date(2026, 12, 27, 20, 0, 0, 0, time.UTC)
	gameWrites(t, wow, "OLD", savedFile([]string{oldSignup}, []string{signup("b1")})+lootFile(award(1, 1)), written)
	gameWrites(t, wow, "MAIN", actionsFile(signup("a1")), written)
	e.round()
	if fmt.Sprint(e.cfg.Acked) != "[6b2f1c00beef a1 b1]" || len(e.cfg.LootSent) != 1 {
		t.Fatalf("after the first round: acked %v, loot %v", e.cfg.Acked, e.cfg.LootSent)
	}
	if err := os.Chmod(savedPath(wow, "OLD"), 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(savedPath(wow, "OLD"), 0o644) })
	said := "The saved variables of game account OLD cannot be read (permission denied). What was done in game on that account is not sent until they can."
	// For a moment it is nothing to tell: two rounds leave everything alone and say nothing.
	e.round()
	e.round()
	if st := e.State(); st.Status != "ok" || st.Message != "" || hasLog(e, said) != 0 {
		t.Fatalf("after two rounds: status %q, message %q, log %v", st.Status, st.Message, logTexts(e))
	}
	// It lasts: the third round says so, in the log once and in the window while it lasts.
	e.round()
	if st := e.State(); st.Status != "ok" || st.Message != said || hasLog(e, said) != 1 {
		t.Fatalf("after three rounds: status %q, message %q, log %v", st.Status, st.Message, logTexts(e))
	}
	// The player signs up on the other account and reloads: that goes to the site.
	gameWrites(t, wow, "MAIN", actionsFile(signup("a1"), signup("a2")), written.Add(time.Hour))
	settle(e, clock)
	e.round()
	if s.hits(actionsPath) != 2 || fmt.Sprint(idsIn(s.body(actionsPath, 1))) != "[a2]" {
		t.Fatalf("the signup of the account that can be read did not go: %s", s.asked())
	}
	// Nothing is forgotten of what may be in the file that cannot be read.
	if fmt.Sprint(e.cfg.Acked) != "[6b2f1c00beef a1 b1 a2]" || len(e.cfg.LootSent) != 1 || !strings.Contains(dataOf(t, wow), "ForeverLoggedAcks = \"6b2f1c00beef,a1,b1,a2\"") {
		t.Fatalf("while one file cannot be read: acked %v, loot %v", e.cfg.Acked, e.cfg.LootSent)
	}
	// Nor of the other account, while it lasts: the main account dropped a1, and its ack stays.
	gameWrites(t, wow, "MAIN", actionsFile(signup("a2")), written.Add(2*time.Hour))
	settle(e, clock)
	e.round()
	e.round()
	if fmt.Sprint(e.cfg.Acked) != "[6b2f1c00beef a1 b1 a2]" || e.State().Message != said || hasLog(e, said) != 1 {
		t.Fatalf("a later round: acked %v, message %q, log %v", e.cfg.Acked, e.State().Message, logTexts(e))
	}
	// The file can be read again: nothing goes twice, the window is plain "in sync" again, and what was dropped is
	// forgotten after all.
	if err := os.Chmod(savedPath(wow, "OLD"), 0o644); err != nil {
		t.Fatal(err)
	}
	e.round()
	if s.hits(outboxPath) != 1 || s.hits(actionsPath) != 2 || s.hits("/api/companion/loot") != 1 {
		t.Fatalf("something went twice: %s", s.asked())
	}
	if st := e.State(); st.Status != "ok" || st.Message != "" || fmt.Sprint(e.cfg.Acked) != "[6b2f1c00beef b1 a2]" {
		t.Fatalf("once it can be read again: status %q, message %q, acked %v", st.Status, st.Message, e.cfg.Acked)
	}
}

func TestCycleSaysWhenItLeftTheSavedVariablesAlone(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a file cannot be made unreadable this way on Windows")
	}
	s := newFakeSite(t)
	wow := gameFolder(t)
	writeSaved(t, wow, "A", actionsFile(signup("a1")))
	if err := os.Chmod(savedPath(wow, "A"), 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(savedPath(wow, "A"), 0o644) })
	c := Config{Server: s.URL, Token: "flc_x", WoW: wow, Errors: map[string]string{}}
	var site siteText
	writeSaved(t, wow, "B", actionsFile(signup("b1")))
	unread := []unreadFile{{account: "A", why: "permission denied"}}
	r, err := cycle(&c, &site, plan{})
	if err != nil || !r.busy || !reflect.DeepEqual(r.unread, unread) || !r.fetched || s.hits(actionsPath) != 0 {
		t.Fatalf("round: %+v, %v, asked %q", r, err, s.asked())
	}
	// Asked to go on with what can be read, the round sends the other account's action, and still names the file.
	r, err = cycle(&c, &site, plan{partial: true})
	if err != nil || r.busy || !reflect.DeepEqual(r.unread, unread) || r.acted != 1 || fmt.Sprint(idsIn(s.body(actionsPath, 0))) != "[b1]" {
		t.Fatalf("a round that goes on: %+v, %v, asked %q", r, err, s.asked())
	}
	if err := os.Chmod(savedPath(wow, "A"), 0o644); err != nil {
		t.Fatal(err)
	}
	if r, err := cycle(&c, &site, plan{}); err != nil || r.busy || r.unread != nil || r.acted != 1 {
		t.Fatalf("the next round: %+v, %v", r, err)
	}
}
