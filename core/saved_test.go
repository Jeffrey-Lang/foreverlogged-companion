package core

import (
	"errors"
	"fmt"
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

func TestReadSaved(t *testing.T) {
	wow := t.TempDir()
	writeSaved(t, wow, "B", "second")
	writeSaved(t, wow, "A", "first")
	looks := lookAt(wow)
	s, err := readSaved(wow, looks)
	if err != nil || len(s) != 2 || string(s[0]) != "first" || string(s[1]) != "second" {
		t.Fatalf("readSaved = %q, %v", s, err)
	}
	// The game wrote after the look: what was read may be half a file, and is thrown away.
	gameWrites(t, wow, "A", "first, written again", time.Now().Add(time.Hour))
	if s, err := readSaved(wow, looks); !errors.Is(err, errMoved) || s != nil {
		t.Fatalf("a file that changed since the look: %q, %v", s, err)
	}
	// So is it when another account's file appeared.
	looks = lookAt(wow)
	writeSaved(t, wow, "C", "third")
	if s, err := readSaved(wow, looks); !errors.Is(err, errMoved) || s != nil {
		t.Fatalf("a new file since the look: %q, %v", s, err)
	}
	// No saved variables at all is no trouble.
	if s, err := readSaved(t.TempDir(), nil); err != nil || len(s) != 0 {
		t.Fatalf("an empty folder: %q, %v", s, err)
	}
	// A file that cannot be read (on Windows: another program holds it) is trouble, never an empty file.
	if runtime.GOOS == "windows" {
		return // a file cannot be made unreadable this way there
	}
	looks = lookAt(wow)
	if err := os.Chmod(savedPath(wow, "B"), 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(savedPath(wow, "B"), 0o644) })
	if s, err := readSaved(wow, looks); err == nil || errors.Is(err, errMoved) || s != nil {
		t.Fatalf("a file that cannot be read: %q, %v", s, err)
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
	unreadable := "The saved variables of a game account cannot be read (permission denied). Nothing made in game is sent until they can."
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
	r, err := cycle(&c, &site, plan{})
	if err != nil || !r.busy || r.unread != "permission denied" || !r.fetched || s.hits(actionsPath) != 0 {
		t.Fatalf("round: %+v, %v, asked %q", r, err, s.asked())
	}
	if err := os.Chmod(savedPath(wow, "A"), 0o644); err != nil {
		t.Fatal(err)
	}
	if r, err := cycle(&c, &site, plan{}); err != nil || r.busy || r.unread != "" || r.acted != 1 {
		t.Fatalf("the next round: %+v, %v", r, err)
	}
}
