package core

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// Addon 3.0 saves its actions only when the data file names a companion that reads them.
func TestDataFileNamesTheCompanion(t *testing.T) {
	c := Config{Acked: []string{"a1", "a2"}, Errors: map[string]string{"a2": "That raid has already started."}}
	file := dataFile("FS1^1800000000^Tamsin\ng^ashen-vale^Ashen Vale^raider^1", c)
	want := "-- Written by the ForeverLogged companion. Do not edit: it is overwritten.\n" +
		"ForeverLoggedCompanion = \"" + Version + "\"\n" +
		"ForeverLoggedSync = [==[\nFS1^1800000000^Tamsin\ng^ashen-vale^Ashen Vale^raider^1]==]\n" +
		"ForeverLoggedAcks = \"a1,a2\"\n" +
		"ForeverLoggedSyncErrors = [==[\na2^That raid has already started.]==]\n"
	if file != want {
		t.Fatalf("dataFile =\n%s\nwant\n%s", file, want)
	}
	// The version comes from the one place it is defined, and nothing in it can break out of the Lua string.
	defer func(old string) { Version = old }(Version)
	Version = "9.8.7-test\"\n os.exit()"
	if file := dataFile("FS1^1^x", Config{}); !strings.Contains(file, "\nForeverLoggedCompanion = \"9.8.7-testos.exit\"\n") {
		t.Fatalf("dataFile = %q", file)
	}
}

// The same thing happening again gives the newest line of the activity list a new time, instead of filling the list
// with one sentence.
func TestTheSameThingAgainRefreshesTheNewestLogLine(t *testing.T) {
	clock := setClock(t, stampNow)
	gameFolder(t)
	e := NewEngine(nil)
	updated := "Updated the addon. Type /reload in game to see it."
	e.Note("info", updated)
	*clock = stampNow.Add(5 * time.Second)
	e.Note("info", updated)
	log := e.State().Log
	if len(log) != 1 || log[0].Text != updated || log[0].At != stampNow.Add(5*time.Second).Format(time.RFC3339) {
		t.Fatalf("the same line twice: %+v", log)
	}
	// Only the newest line: with something else in between it is a line of its own again, and so is another kind.
	e.Note("ok", "Sent 1 signup to the site.")
	e.Note("info", updated)
	e.Note("warn", updated)
	if log := e.State().Log; len(log) != 4 || log[0].Kind != "warn" || log[1].Kind != "info" || log[3].Text != updated {
		t.Fatalf("after other lines: %+v", log)
	}
}

// The settings hold the token: the link with the account. They are written only when they changed (a round saves them
// several times), and through a file next to them that is moved over them, so a stop halfway never leaves half a file.
func TestSaveConfigWritesOnlyWhatChangedAndNeverHalf(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ForeverLogged", "companion.json")
	t.Setenv("FOREVERLOGGED_CONFIG", path)
	c := Config{Server: "https://example.test", Token: "flc_x", WoW: "/games/wow", Errors: map[string]string{}}
	if err := saveConfig(c); err != nil {
		t.Fatal(err)
	}
	if got := loadConfig(); got.Token != "flc_x" || got.WoW != "/games/wow" {
		t.Fatalf("loaded %+v", got)
	}
	if st, err := os.Stat(path); err != nil || (runtime.GOOS != "windows" && st.Mode().Perm() != 0o600) {
		t.Fatalf("the settings must be readable by this user only: %v, %v", st.Mode().Perm(), err)
	}
	// The same settings again: the file is left alone.
	old := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	if err := saveConfig(c); err != nil {
		t.Fatal(err)
	}
	if st, _ := os.Stat(path); !st.ModTime().Equal(old) {
		t.Fatal("unchanged settings were written again")
	}
	// Other settings are written, and nothing is left next to them.
	c.Token = "flc_y"
	if err := saveConfig(c); err != nil {
		t.Fatal(err)
	}
	st, _ := os.Stat(path)
	if st.ModTime().Equal(old) || loadConfig().Token != "flc_y" || (runtime.GOOS != "windows" && st.Mode().Perm() != 0o600) {
		t.Fatalf("changed settings: token %q, mode %v", loadConfig().Token, st.Mode().Perm())
	}
	if _, err := os.Stat(path + ".tmp"); err == nil {
		t.Fatal("a file was left next to the settings")
	}
	// When the new file cannot be moved over the old one, the old one stays whole: the token is not lost.
	defer func(old func(string, string) error, pause time.Duration) { rename, writePause = old, pause }(rename, writePause)
	rename, writePause = func(string, string) error { return errors.New("in use") }, time.Millisecond
	c.Token = "flc_z"
	if err := saveConfig(c); err == nil {
		t.Fatal("no error when the settings could not be moved into place")
	}
	if got := loadConfig(); got.Token != "flc_y" {
		t.Fatalf("after a failed save the settings hold token %q, want the old one", got.Token)
	}
}

// On Windows a file cannot be moved over one that another program has open, and the game has the addon's data file
// open right after a /reload: the move is tried three times before the round says it could not write.
func TestWriteFileTriesAgainWhenTheMoveFails(t *testing.T) {
	defer func(old func(string, string) error, pause time.Duration) { rename, writePause = old, pause }(rename, writePause)
	writePause = time.Millisecond
	tries, fails := 0, 2
	rename = func(from, to string) error {
		if tries++; tries <= fails {
			return errors.New("in use")
		}
		return os.Rename(from, to)
	}
	path := filepath.Join(t.TempDir(), "CompanionData.lua")
	if err := os.WriteFile(path, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := writeFile(path, "new"); err != nil || tries != 3 {
		t.Fatalf("writeFile: %v after %d tries", err, tries)
	}
	if b, _ := os.ReadFile(path); string(b) != "new" {
		t.Fatalf("the file holds %q", b)
	}
	// Three tries and no more: then the file is as it was.
	tries, fails = 0, 99
	if err := writeFile(path, "newer"); err == nil || tries != 3 {
		t.Fatalf("writeFile: %v after %d tries, want an error after 3", err, tries)
	}
	if b, _ := os.ReadFile(path); string(b) != "new" {
		t.Fatalf("after a failed write the file holds %q", b)
	}
}
