package core

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

// Addon 3.0 saves its actions only when the data file names a companion that reads them, and shows the player when
// the companion last checked with the site.
func TestDataFileNamesTheCompanion(t *testing.T) {
	c := Config{Acked: []string{"a1", "a2"}, Errors: map[string]string{"a2": "That raid has already started."}}
	file := dataFile("FS1^1800000000^Tamsin\ng^ashen-vale^Ashen Vale^raider^1", c, time.Unix(1798300000, 0))
	want := "-- Written by the ForeverLogged companion. Do not edit: it is overwritten.\n" +
		"ForeverLoggedCompanion = \"" + Version + "\"\n" +
		"ForeverLoggedChecked = 1798300000\n" +
		"ForeverLoggedSync = [==[\nFS1^1800000000^Tamsin\ng^ashen-vale^Ashen Vale^raider^1]==]\n" +
		"ForeverLoggedAcks = \"a1,a2\"\n" +
		"ForeverLoggedSyncErrors = [==[\na2^That raid has already started.]==]\n"
	if file != want {
		t.Fatalf("dataFile =\n%s\nwant\n%s", file, want)
	}
	// The version comes from the one place it is defined, and nothing in it can break out of the Lua string.
	defer func(old string) { Version = old }(Version)
	Version = "9.8.7-test\"\n os.exit()"
	if file := dataFile("FS1^1^x", Config{}, time.Time{}); !strings.Contains(file, "\nForeverLoggedCompanion = \"9.8.7-testos.exit\"\nForeverLoggedChecked = 0\n") {
		t.Fatalf("dataFile = %q", file)
	}
}

// Two data files are compared without what only says when: the time field of the site's first line, and the moment
// of the last check. The rest of that first line counts: it holds the player's display name.
func TestWithoutTimes(t *testing.T) {
	c := Config{Acked: []string{"a1"}}
	text := "FS1^1800000000^Tamsin\ng^ashen-vale^Ashen Vale^raider^1"
	file := dataFile(text, c, time.Unix(1798300000, 0))
	later := dataFile("FS1^1800000300^Tamsin\ng^ashen-vale^Ashen Vale^raider^1", c, time.Unix(1798300900, 0))
	if file == later || withoutTimes(file) != withoutTimes(later) {
		t.Fatalf("two files that differ in their times only:\n%s\n%s", withoutTimes(file), withoutTimes(later))
	}
	for what, other := range map[string]string{
		"another display name": dataFile("FS1^1800000000^Tamsin the Bold\ng^ashen-vale^Ashen Vale^raider^1", c, time.Unix(1798300000, 0)),
		"another line":         dataFile("FS1^1800000000^Tamsin\ng^ashen-vale^Ashen Vale^officer^1", c, time.Unix(1798300000, 0)),
		"another ack":          dataFile(text, Config{Acked: []string{"a1", "a2"}}, time.Unix(1798300000, 0)),
		"a file without the moment of the last check": strings.Replace(file, "ForeverLoggedChecked = 1798300000\n", "", 1),
	} {
		if withoutTimes(file) == withoutTimes(other) {
			t.Errorf("%s does not count as a difference", what)
		}
	}
	// The site's text on its own, as it is compared after a fetch.
	if withoutTimes(text) != withoutTimes("FS1^1800000300^Tamsin\ng^ashen-vale^Ashen Vale^raider^1") || withoutTimes(text) == withoutTimes("FS1^1800000000^Tamsin the Bold\ng^ashen-vale^Ashen Vale^raider^1") {
		t.Fatal("the site's text: only its time may differ")
	}
	if got := withoutTimes("FS1^1800000000"); got != "FS1^" {
		t.Fatalf("a first line without a name: %q", got)
	}
	// The moment in a file, read back and replaced.
	if got := checkedIn(file); got != 1798300000 {
		t.Fatalf("checkedIn = %d", got)
	}
	if got := checkedIn("ForeverLoggedSync = nil\n"); got != 0 {
		t.Fatalf("checkedIn of a file without the line = %d", got)
	}
	if got, want := withChecked(file, time.Unix(1798300060, 0)), strings.Replace(file, "1798300000\nForeverLoggedSync", "1798300060\nForeverLoggedSync", 1); got != want {
		t.Fatalf("withChecked =\n%s\nwant\n%s", got, want)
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
	if got := filesIn(t, filepath.Dir(path)); got != "companion.json" {
		t.Fatalf("next to the settings: %s", got)
	}
	// When the new file cannot be moved over the old one, the old one stays whole: the token is not lost. And the new
	// one is not left behind: it holds a token too.
	defer func(old func(string, string) error, pause time.Duration) { rename, writePause = old, pause }(rename, writePause)
	rename, writePause = func(string, string) error { return errors.New("in use") }, time.Millisecond
	c.Token = "flc_z"
	if err := saveConfig(c); err == nil {
		t.Fatal("no error when the settings could not be moved into place")
	}
	if got := loadConfig(); got.Token != "flc_y" {
		t.Fatalf("after a failed save the settings hold token %q, want the old one", got.Token)
	}
	if got := filesIn(t, filepath.Dir(path)); got != "companion.json" {
		t.Fatalf("next to the settings after a failed save: %s", got)
	}
}

// filesIn lists the names of what is in a folder, with spaces between them.
func filesIn(t *testing.T, dir string) string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return strings.Join(names, " ")
}

// A round saves the settings without the engine's lock, and the window may save at the same moment. Each save writes
// a file of its own next to the settings: with one shared name, one save would move the other's half-written file into
// place, or find its own gone.
func TestSaveConfigFromTwoSidesAtOnce(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ForeverLogged", "companion.json")
	t.Setenv("FOREVERLOGGED_CONFIG", path)
	if err := saveConfig(Config{Token: "flc_start", Errors: map[string]string{}}); err != nil {
		t.Fatal(err)
	}
	defer func(old func(string, string) error, pause time.Duration) { rename, writePause = old, pause }(rename, writePause)
	writePause = time.Millisecond
	var mu sync.Mutex
	var from []string
	held, release := make(chan struct{}), make(chan struct{})
	rename = func(a, b string) error {
		mu.Lock()
		from = append(from, a)
		first := len(from) == 1
		mu.Unlock()
		if first {
			close(held) // the round's save is about to move its file into place...
			<-release   // ...and the window saves meanwhile
		}
		return os.Rename(a, b)
	}
	round := make(chan error, 1)
	go func() { round <- saveConfig(Config{Token: "flc_round", Errors: map[string]string{}}) }()
	<-held
	if err := saveConfig(Config{Token: "flc_window", Errors: map[string]string{}}); err != nil {
		t.Fatalf("the save that came in between: %v", err)
	}
	if got := loadConfig(); got.Token != "flc_window" {
		t.Fatalf("after the save in between the settings hold token %q", got.Token)
	}
	close(release)
	if err := <-round; err != nil {
		t.Fatalf("the save that was under way: %v", err)
	}
	if len(from) != 2 || from[0] == from[1] {
		t.Fatalf("both saves wrote the same file next to the settings: %q", from)
	}
	if got := loadConfig(); got.Token != "flc_round" {
		t.Fatalf("the settings hold token %q, want those of the save that landed last", got.Token)
	}
	if got := filesIn(t, filepath.Dir(path)); got != "companion.json" {
		t.Fatalf("next to the settings: %s", got)
	}
}

// A save that starts in the window runs with the engine's lock held. When the settings cannot be moved into place at
// once (on Windows another program may hold the file), the save waits half a second for its next try. The lock is let
// go meanwhile, or the window and the fast loop would stand still for a file.
func TestASaveThatWaitsDoesNotHoldTheEngine(t *testing.T) {
	gameFolder(t)
	e := NewEngine(nil)
	defer func(old func(string, string) error, pause time.Duration) { rename, writePause = old, pause }(rename, writePause)
	writePause = 400 * time.Millisecond
	failed := make(chan struct{})
	var once sync.Once
	rename = func(string, string) error {
		once.Do(func() { close(failed) })
		return errors.New("in use")
	}
	saved := make(chan struct{})
	go func() {
		e.SetAutoUpdate(false)
		close(saved)
	}()
	<-failed // the first try failed: the save waits for the next one
	answered := make(chan struct{})
	go func() {
		e.State()
		close(answered)
	}()
	held := false
	select {
	case <-answered:
	case <-time.After(200 * time.Millisecond):
		held = true
	}
	<-saved
	<-answered
	if held {
		t.Fatal("the engine did not answer while a save waited for its next try")
	}
	if auto, _, _ := e.Prefs(); auto {
		t.Fatal("the setting itself was lost")
	}
}

// While a save waits for its next try, a later save may write newer settings. The first one then stops: its older
// settings must not land over the newer ones.
func TestASaveThatWaitedGivesWayToALaterOne(t *testing.T) {
	gameFolder(t)
	e := NewEngine(nil)
	defer func(old func(string, string) error, pause time.Duration) { rename, writePause = old, pause }(rename, writePause)
	writePause = 200 * time.Millisecond
	var mu sync.Mutex
	tries := 0
	failed := make(chan struct{})
	rename = func(a, b string) error {
		mu.Lock()
		tries++
		first := tries == 1
		mu.Unlock()
		if first {
			close(failed)
			return errors.New("in use")
		}
		return os.Rename(a, b)
	}
	waited := make(chan struct{})
	go func() {
		e.SetAutoUpdate(false) // its first try fails, and it waits
		close(waited)
	}()
	<-failed
	e.MarkStarted() // another setting changes meanwhile: saved at once, with both
	<-waited
	if got := loadConfig(); !got.NoAutoUpdate || !got.AutostartSet {
		t.Fatalf("the older settings landed over the newer ones: automatic updates off %v, autostart chosen %v", got.NoAutoUpdate, got.AutostartSet)
	}
	if tries != 2 {
		t.Fatalf("%d tries to move settings into place, want 2: the save that waited has nothing left to do", tries)
	}
	if got := filesIn(t, filepath.Dir(ConfigPath())); got != "companion.json" {
		t.Fatalf("next to the settings: %s", got)
	}
}

// A companion that is stopped between writing the new settings and moving them into place leaves that file behind,
// and it holds the token. The next start removes it. A file of the last minute may be a save that is under way (the
// console program next to the window), and anything else in the folder is not the companion's to touch.
func TestStartRemovesWhatAStoppedSaveLeftBehind(t *testing.T) {
	gameFolder(t)
	dir := filepath.Dir(ConfigPath())
	write := func(name string, age time.Duration) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(`{"token":"flc_old"}`), 0o600); err != nil {
			t.Fatal(err)
		}
		at := time.Now().Add(-age)
		if err := os.Chtimes(filepath.Join(dir, name), at, at); err != nil {
			t.Fatal(err)
		}
	}
	write("companion.json.4071.tmp", time.Hour)
	write("companion.json.tmp", time.Hour) // as an earlier build of 1.7.0 named it
	write("companion.json.5182.tmp", time.Second)
	write("companion.json.bak", time.Hour)
	write("other.tmp", time.Hour)
	NewEngine(nil)
	if got, want := filesIn(t, dir), "companion.json companion.json.5182.tmp companion.json.bak other.tmp"; got != want {
		t.Fatalf("after the start the folder holds: %s\nwant: %s", got, want)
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
