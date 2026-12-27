package core

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// No test looks at the programs of the computer it runs on: by default the companion cannot tell whether the game
// runs, and falls back on the other signs. A test that needs a game puts its own list in programs.
func TestMain(m *testing.M) {
	programs = func() (running, error) { return running{}, errNoPrograms }
	os.Exit(m.Run())
}

func TestWithin(t *testing.T) {
	const wow = "/Applications/World of Warcraft/_forever_"
	for _, c := range []struct {
		path, folder string
		want         bool
	}{
		// The program sits deep inside the app, and case does not count.
		{wow + "/World of Warcraft.app/Contents/MacOS/World of Warcraft", wow, true},
		{"/applications/world of warcraft/_forever_/World of Warcraft.app/Contents/MacOS/World of Warcraft", wow, true},
		{wow + "/World of Warcraft.app/Contents/MacOS/World of Warcraft", wow + "/", true},
		{"/Applications/World of Warcraft/Launcher.app/Contents/MacOS/Launcher", wow, false}, // the launcher, a folder higher
		{"/Applications/World of Warcraft/_forever_2/Game.app/Contents/MacOS/Game", wow, false},
		{"/Applications/World of Warcraft/_classic_/Game.app/Contents/MacOS/Game", wow, false},
		{"/Applications/Browser.app/Contents/MacOS/Browser", wow, false},
		{wow, wow, false}, // the folder itself is no program in it
		{"-zsh", wow, false},
		// No folder is no game folder, and neither is the top of the disk.
		{"/usr/bin/true", "", false},
		{"/usr/bin/true", "/", false},
	} {
		if got := within(c.path, c.folder); got != c.want {
			t.Errorf("within(%q, %q) = %v, want %v", c.path, c.folder, got, c.want)
		}
	}
}

func TestGameAmong(t *testing.T) {
	const wow = "/Applications/World of Warcraft/_forever_"
	game := wow + "/World of Warcraft.app/Contents/MacOS/World of Warcraft"
	other := []string{"/sbin/launchd", "/Applications/Browser.app/Contents/MacOS/Browser", "-zsh"}
	if gameAmong(other, []string{wow}, nil) {
		t.Fatal("a game was found among other programs")
	}
	if !gameAmong(append(other, game), []string{wow}, nil) {
		t.Fatal("the game was not found among the running programs")
	}
	// The game folder as the player chose it may be a link: the program may show under either path.
	if !gameAmong([]string{"/Volumes/Games/wow/_forever_/Game"}, []string{wow, "/Volumes/Games/wow/_forever_"}, nil) {
		t.Fatal("the game was not found under the folder's other path")
	}
	// The companion itself is never the game, also when somebody put it in the game folder.
	self := wow + "/ForeverLogged.app/Contents/MacOS/ForeverLogged"
	if gameAmong(append(other, self), []string{wow}, []string{self}) {
		t.Fatal("the companion took itself for the game")
	}
	if !gameAmong(append(other, self, game), []string{wow}, []string{self}) {
		t.Fatal("the game was not found next to the companion")
	}
	if gameAmong(nil, []string{wow}, nil) || gameAmong([]string{game}, nil, nil) {
		t.Fatal("a game was found in no programs, or in no folder")
	}
}

// ps answers a program file per line. Lines that are no full path (a shell shows as "-zsh") say nothing.
func TestPsPaths(t *testing.T) {
	out := "/sbin/launchd\n/Applications/World of Warcraft/_forever_/World of Warcraft.app/Contents/MacOS/World of Warcraft\n-zsh\nlogin\n\n/usr/bin/some tool \n"
	want := []string{"/sbin/launchd", "/Applications/World of Warcraft/_forever_/World of Warcraft.app/Contents/MacOS/World of Warcraft", "/usr/bin/some tool "}
	if got := psPaths(out); !reflect.DeepEqual(got, want) {
		t.Fatalf("psPaths = %q, want %q", got, want)
	}
	if got := psPaths("-zsh\n\n"); len(got) != 0 {
		t.Fatalf("psPaths of no paths = %q", got)
	}
}

// emptyFile makes an empty file, and the folders it lies in.
func emptyFile(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, nil, 0o644); err != nil {
		t.Fatal(err)
	}
}

// On Windows the companion opens no other program, not even to ask where its file lies: what the game's own guard
// makes of that is not known. The process list gives the name of each program without touching it, and the names to
// look for are those of the program files in the game folder itself.
func TestExeNames(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"Wow.exe", "WOWCLASSIC.EXE", "notes.txt", "Wow.exe.bak", "exe", "ForeverLogged.exe"} {
		emptyFile(t, filepath.Join(dir, name))
	}
	emptyFile(t, filepath.Join(dir, "Utils", "Helper.exe")) // a program deeper down is not the game
	if err := os.Mkdir(filepath.Join(dir, "Tools.exe"), 0o755); err != nil {
		t.Fatal(err) // a folder with a program's name is no program
	}
	// The companion's own program never counts, also when somebody put it in the game folder.
	if got, want := exeNames(dir, "foreverlogged.EXE"), []string{"WOWCLASSIC.EXE", "Wow.exe"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("exeNames = %q, want %q", got, want)
	}
	if got := exeNames(filepath.Join(dir, "no such folder"), ""); got != nil {
		t.Fatalf("exeNames of a folder that is not there = %q", got)
	}
	if got := exeNames("", ""); got != nil {
		t.Fatalf("exeNames of no folder = %q", got)
	}
}

func TestGameNamed(t *testing.T) {
	exes := []string{"Wow.exe", "WowClassic.exe"}
	if gameNamed([]string{"System", "explorer.exe", "browser.exe"}, exes) {
		t.Fatal("a game was found among other programs")
	}
	// The process list spells a name its own way: case does not count.
	if !gameNamed([]string{"explorer.exe", "WOW.EXE"}, exes) || !gameNamed([]string{"wowclassic.exe"}, exes) {
		t.Fatal("the game was not found by its name")
	}
	// Only the whole name counts.
	if gameNamed([]string{"Wow.exe.bak", "MyWow.exe", "Wow", "ow.exe"}, exes) {
		t.Fatal("a program was taken for the game by a part of its name")
	}
	if gameNamed(nil, exes) || gameNamed([]string{"Wow.exe"}, nil) {
		t.Fatal("a game was found in no programs, or without a name to look for")
	}
}

// The names of the game's program files are read from the game folder at most once every few minutes, and at once
// for another folder.
func TestExeListIsReadEveryFewMinutes(t *testing.T) {
	dir := t.TempDir()
	emptyFile(t, filepath.Join(dir, "Wow.exe"))
	var l exeList
	if got := l.of(dir, "", watchNow); !reflect.DeepEqual(got, []string{"Wow.exe"}) {
		t.Fatalf("the first look: %q", got)
	}
	emptyFile(t, filepath.Join(dir, "WowB.exe"))
	if got := l.of(dir, "", watchNow.Add(gameNamesEvery-time.Second)); !reflect.DeepEqual(got, []string{"Wow.exe"}) {
		t.Fatalf("the folder was read again within a few minutes: %q", got)
	}
	if got := l.of(dir, "", watchNow.Add(gameNamesEvery)); !reflect.DeepEqual(got, []string{"Wow.exe", "WowB.exe"}) {
		t.Fatalf("the folder was not read again after a few minutes: %q", got)
	}
	other := t.TempDir()
	emptyFile(t, filepath.Join(other, "Other.exe"))
	if got := l.of(other, "", watchNow.Add(gameNamesEvery+time.Second)); !reflect.DeepEqual(got, []string{"Other.exe"}) {
		t.Fatalf("another game folder: %q", got)
	}
}

// stampTurns gives a test the turns of the fast loop from stampNow on. turns takes a turn every second for a while
// (and a round when one is asked for) and answers how often the stamp was asked; lively and quiet check how often
// that is during the next minute or five minutes.
func stampTurns(t *testing.T, e *Engine, s *fakeSite, clock *time.Time) (turns func(time.Duration) int, lively, quiet func(when string)) {
	at := stampNow
	turns = func(d time.Duration) int {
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
	lively = func(when string) {
		t.Helper()
		if n := turns(time.Minute); n < 12 || e.State().Every != 5 {
			t.Fatalf("%s: %d asks in a minute, every %d", when, n, e.State().Every)
		}
	}
	quiet = func(when string) {
		t.Helper()
		if n := turns(5 * time.Minute); n > 7 || e.State().Every != 60 {
			t.Fatalf("%s: %d asks in five minutes, every %d", when, n, e.State().Every)
		}
	}
	return turns, lively, quiet
}

// Without a sign the stamp is asked once a minute, and a /reload within that minute after a change on the site still
// loads the old data: the moment a raid leader says "I just planned it, reload". So the companion also looks whether
// the game runs, at most every 30 seconds: while it does, the stamp is asked every five seconds. When it cannot tell,
// the other signs decide, as before. Here the system says where each program's file lies, as macOS does: the game is
// a program whose file lies in the game folder.
func TestTheStampIsAskedEveryFiveSecondsWhileTheGameRuns(t *testing.T) {
	s := newFakeSite(t)
	s.stamp = "A"
	clock := setClock(t, stampNow)
	e, wow := siteEngine(t, s.URL)
	other := []string{"/sbin/launchd", "/Applications/Browser.app/Contents/MacOS/Browser"}
	list, looks := other, 0
	var listErr error
	defer func(old func() (running, error)) { programs = old }(programs)
	programs = func() (running, error) {
		looks++
		return running{paths: list}, listErr
	}
	gameWrites(t, wow, "A", actionsFile(), stampNow.Add(-time.Hour))
	e.round()
	turns, lively, quiet := stampTurns(t, e, s, clock)
	turns(livelyFor) // the start's quarter of an hour
	quiet("no game, and no sign for a quarter of an hour")
	// The player starts the game: within half a minute the companion sees it, and it stays lively for as long as the
	// game runs, however long ago the last other sign was.
	game := filepath.Join(wow, "World of Warcraft.app", "Contents", "MacOS", "World of Warcraft")
	list = append(other, game)
	turns(gameEvery)
	lively("the game was started")
	turns(2 * livelyFor)
	lively("the game has run for half an hour")
	// What changes on the site is on the player's disk within seconds, ready for the reload.
	s.set(func() { s.stamp, s.text = "B", "FS1^1800000300^Tamsin\ng^ashen-vale^Ashen Vale^officer^1" })
	turns(6 * time.Second)
	if !strings.Contains(dataOf(t, wow), "^officer^1") {
		t.Fatalf("six seconds after a change on the site the data file is still the old one; asked %q", s.asked())
	}
	// The game is closed (this one leaves without writing anything): quiet again.
	list = other
	turns(gameEvery)
	quiet("the game was closed")
	// The game folder may be a link: the program then shows under the folder's real path.
	real, err := filepath.EvalSymlinks(wow)
	if err != nil {
		t.Fatal(err)
	}
	list = append(other, filepath.Join(real, "Wow"))
	turns(gameEvery)
	lively("the game runs under the folder's real path")
	// The list cannot be read. One look that fails says nothing: what the look before it found stays for that one
	// look. When the next look fails too, the companion cannot tell any more, and the other signs decide.
	listErr = errors.New("no list")
	turns(gameEvery)
	if got := e.State().Every; got != 5 {
		t.Fatalf("one failed look at the programs counted as \"the game does not run\": every %d", got)
	}
	turns(gameEvery)
	quiet("the programs cannot be listed")
	// The list can be read again, and the game is not in it: that is an answer.
	listErr, list = nil, other
	turns(gameEvery)
	quiet("the programs can be listed again, without the game")
	e.Touch()
	lively("a click in the window, without a list of programs")
	// The companion looks at most every 30 seconds.
	before := looks
	turns(5 * time.Minute)
	if got := looks - before; got != 10 {
		t.Fatalf("the programs were listed %d times in five minutes, want 10", got)
	}
}

// Where the system gives only the name of each running program, as the process list of Windows does, the game is a
// program with the name of a program file in the game folder. No path of a running program is asked for.
func TestTheGameIsFoundByItsNameWhereOnlyNamesAreGiven(t *testing.T) {
	s := newFakeSite(t)
	s.stamp = "A"
	clock := setClock(t, stampNow)
	e, wow := siteEngine(t, s.URL)
	emptyFile(t, filepath.Join(wow, "Wow.exe"))
	other := []string{"[System Process]", "System", "explorer.exe", "browser.exe"}
	names := other
	defer func(old func() (running, error)) { programs = old }(programs)
	programs = func() (running, error) { return running{names: names}, nil }
	gameWrites(t, wow, "A", actionsFile(), stampNow.Add(-time.Hour))
	e.round()
	turns, lively, quiet := stampTurns(t, e, s, clock)
	turns(livelyFor)
	quiet("no game, and no sign for a quarter of an hour")
	names = append(other, "WOW.EXE") // the process list spells the name its own way
	turns(gameEvery)
	lively("the game was started")
	turns(2 * livelyFor)
	lively("the game has run for half an hour")
	names = other
	turns(gameEvery)
	quiet("the game was closed")
	// A program that happens to have the name of a program file in the game folder counts too: the companion then
	// asks more often than it had to, and nothing else.
	emptyFile(t, filepath.Join(wow, "browser.exe"))
	turns(gameNamesEvery) // the folder is read again after a few minutes
	lively("another program with the name of a file in the game folder")
}

// One look at the running programs that fails (ps did not answer in time, say) says nothing about the game: what the
// look before it found stays for that one look. When the next look fails too, the companion cannot tell any more: the
// game does not count as running, and the other signs decide.
func TestOneFailedLookAtTheProgramsSaysNothing(t *testing.T) {
	s := newFakeSite(t)
	e, wow := siteEngine(t, s.URL)
	game := []string{"/sbin/launchd", filepath.Join(wow, "Wow")}
	other := []string{"/sbin/launchd"}
	var list []string
	failing := false
	defer func(old func() (running, error)) { programs = old }(programs)
	programs = func() (running, error) {
		if failing {
			return running{}, errors.New("no list")
		}
		return running{paths: list}, nil
	}
	looks := 0
	// look is the fast loop's next look, half a minute after the one before, at a list of programs or (nil) at a list
	// that cannot be had. It answers whether the game counts as running afterwards.
	look := func(paths []string) bool {
		failing, list = paths == nil, paths
		looks++
		e.gameTick(watchNow.Add(time.Duration(looks) * gameEvery))
		e.mu.Lock()
		defer e.mu.Unlock()
		return e.gameRuns
	}
	if !look(game) {
		t.Fatal("the game was not found")
	}
	if !look(nil) {
		t.Fatal("one failed look counted as: the game does not run")
	}
	if look(nil) || look(nil) {
		t.Fatal("after two failed looks in a row the game still counts as running")
	}
	// A look that works counts at once, whatever went before.
	if !look(game) {
		t.Fatal("the game was not found after failed looks")
	}
	// Failed looks with good ones in between: every good one counts, and every single failed one keeps its answer.
	if !look(nil) || !look(game) || !look(nil) {
		t.Fatal("a single failed look between good ones counted as: the game does not run")
	}
	// What stays is the answer of the look before, also when that was "no game": a failed look never makes one.
	if look(other) || look(nil) || look(nil) {
		t.Fatal("a failed look after \"no game\" made a game")
	}
}

// An unlinked companion looks at nothing.
func TestGameTickWithoutALink(t *testing.T) {
	s := newFakeSite(t)
	e, _ := siteEngine(t, s.URL)
	e.mu.Lock()
	e.cfg.Token = ""
	e.mu.Unlock()
	looks := 0
	defer func(old func() (running, error)) { programs = old }(programs)
	programs = func() (running, error) {
		looks++
		return running{}, errNoPrograms
	}
	e.tick(watchNow)
	e.tick(watchNow.Add(time.Minute))
	if looks != 0 {
		t.Fatalf("an unlinked companion listed the running programs %d times", looks)
	}
}
