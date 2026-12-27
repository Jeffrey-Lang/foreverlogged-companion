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
	programs = func() ([]string, error) { return nil, errNoPrograms }
	os.Exit(m.Run())
}

func TestWithin(t *testing.T) {
	const win = `C:\Program Files (x86)\World of Warcraft\_forever_`
	const mac = "/Applications/World of Warcraft/_forever_"
	for _, c := range []struct {
		path, folder string
		windows      bool
		want         bool
	}{
		// Windows: either slash separates, and case does not count.
		{win + `\Wow.exe`, win, true, true},
		{`c:/program files (x86)/world of warcraft/_FOREVER_/Utils/Helper.exe`, win, true, true},
		{`\\?\` + win + `\Wow.exe`, win, true, true},
		{win + `\Wow.exe`, win + `\`, true, true},
		{`C:\Program Files (x86)\World of Warcraft\World of Warcraft Launcher.exe`, win, true, false}, // the launcher, a folder higher
		{`C:\Program Files (x86)\World of Warcraft\_forever_old\Wow.exe`, win, true, false},           // a folder that only starts the same
		{`C:\Program Files (x86)\World of Warcraft\_classic_\Wow.exe`, win, true, false},
		{win, win, true, false}, // the folder itself is no program in it
		{`D:\Games\Browser\browser.exe`, win, true, false},
		// macOS: the program sits deep inside the app.
		{mac + "/World of Warcraft.app/Contents/MacOS/World of Warcraft", mac, false, true},
		{"/applications/world of warcraft/_forever_/World of Warcraft.app/Contents/MacOS/World of Warcraft", mac, false, true},
		{mac + "/World of Warcraft.app/Contents/MacOS/World of Warcraft", mac + "/", false, true},
		{"/Applications/World of Warcraft/_forever_2/Game.app/Contents/MacOS/Game", mac, false, false},
		{"/Applications/Browser.app/Contents/MacOS/Browser", mac, false, false},
		{mac + `\Game`, mac, false, false}, // a backslash is part of a name there
		{"-zsh", mac, false, false},
		// No folder is no game folder, and neither is the top of the disk.
		{"/usr/bin/true", "", false, false},
		{"/usr/bin/true", "/", false, false},
	} {
		if got := within(c.path, c.folder, c.windows); got != c.want {
			t.Errorf("within(%q, %q, windows %v) = %v, want %v", c.path, c.folder, c.windows, got, c.want)
		}
	}
}

func TestGameAmong(t *testing.T) {
	const wow = "/Applications/World of Warcraft/_forever_"
	game := wow + "/World of Warcraft.app/Contents/MacOS/World of Warcraft"
	other := []string{"/sbin/launchd", "/Applications/Browser.app/Contents/MacOS/Browser", "-zsh"}
	if gameAmong(other, []string{wow}, nil, false) {
		t.Fatal("a game was found among other programs")
	}
	if !gameAmong(append(other, game), []string{wow}, nil, false) {
		t.Fatal("the game was not found among the running programs")
	}
	// The game folder as the player chose it may be a link: the program may show under either path.
	if !gameAmong([]string{"/Volumes/Games/wow/_forever_/Game"}, []string{wow, "/Volumes/Games/wow/_forever_"}, nil, false) {
		t.Fatal("the game was not found under the folder's other path")
	}
	// The companion itself is never the game, also when somebody put it in the game folder.
	self := wow + "/ForeverLogged.app/Contents/MacOS/ForeverLogged"
	if gameAmong(append(other, self), []string{wow}, []string{self}, false) {
		t.Fatal("the companion took itself for the game")
	}
	if !gameAmong(append(other, self, game), []string{wow}, []string{self}, false) {
		t.Fatal("the game was not found next to the companion")
	}
	if gameAmong(nil, []string{wow}, nil, false) || gameAmong([]string{game}, nil, nil, false) {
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

// Without a sign the stamp is asked once a minute, and a /reload within that minute after a change on the site still
// loads the old data: the moment a raid leader says "I just planned it, reload". So the companion also looks whether
// the game runs (a running program whose file lies in the game folder), at most every 30 seconds: while it does, the
// stamp is asked every five seconds. When it cannot tell, the other signs decide, as before.
func TestTheStampIsAskedEveryFiveSecondsWhileTheGameRuns(t *testing.T) {
	s := newFakeSite(t)
	s.stamp = "A"
	clock := setClock(t, stampNow)
	e, wow := siteEngine(t, s.URL)
	other := []string{"/sbin/launchd", "/Applications/Browser.app/Contents/MacOS/Browser"}
	list, looks := other, 0
	var listErr error
	defer func(old func() ([]string, error)) { programs = old }(programs)
	programs = func() ([]string, error) {
		looks++
		return list, listErr
	}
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
	lively := func(when string) {
		t.Helper()
		if n := turns(time.Minute); n < 12 || e.State().Every != 5 {
			t.Fatalf("%s: %d asks in a minute, every %d", when, n, e.State().Every)
		}
	}
	quiet := func(when string) {
		t.Helper()
		if n := turns(5 * time.Minute); n > 7 || e.State().Every != 60 {
			t.Fatalf("%s: %d asks in five minutes, every %d", when, n, e.State().Every)
		}
	}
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
	// The list cannot be read, or holds nothing: the companion cannot tell, and the other signs decide.
	listErr = errors.New("no list")
	turns(gameEvery)
	quiet("the programs cannot be listed")
	listErr, list = nil, nil
	turns(gameEvery)
	quiet("the list of programs is empty")
	e.Touch()
	lively("a click in the window, without a list of programs")
	// The companion looks at most every 30 seconds.
	before := looks
	turns(5 * time.Minute)
	if got := looks - before; got != 10 {
		t.Fatalf("the programs were listed %d times in five minutes, want 10", got)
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
	defer func(old func() ([]string, error)) { programs = old }(programs)
	programs = func() ([]string, error) {
		looks++
		return nil, errNoPrograms
	}
	e.tick(watchNow)
	e.tick(watchNow.Add(time.Minute))
	if looks != 0 {
		t.Fatalf("an unlinked companion listed the running programs %d times", looks)
	}
}
