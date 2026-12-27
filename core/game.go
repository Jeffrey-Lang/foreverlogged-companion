package core

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Does the game run? The site's stamp is asked every few seconds only while there is a sign of the player (stamp.go),
// and somebody who plays for an hour without a /reload gives none: whether the game writes its chat log meanwhile is
// not certain. A /reload then loads data that may be a minute old, right when a raid leader says "I just planned it,
// reload". So the fast loop also looks, at most every gameEvery, whether the game is among the running programs.
// While it is, the stamp is asked every MarksEvery.
//
// The companion never opens or touches another program for this: what the game's own guard makes of that is not
// known, and a player's account is not to be risked on it. It reads what the system lists of the running programs
// and nothing else: no window titles, no arguments, nothing of what a program does.
//
//   - On Windows the process list gives the name of each program file ("Wow.exe") without opening the program. The
//     game is a program with the name of a program file in the game folder (game_windows.go). Another program that
//     happens to have such a name counts too: the companion then asks the site more often than it had to, and
//     nothing else.
//   - On macOS ps gives where the program file of each program of this user lies. The game is a program whose file
//     lies inside the game folder (game_darwin.go).
//
// The list stays in memory for the comparison and is never stored or sent. One look that fails says nothing (the
// system gave no list, or one without a single program, which cannot be right): what the look before it found stays
// for that one look. When the next look fails too, the companion cannot tell any more, and the other signs decide as
// before.

// gameEvery is how often the companion looks whether the game runs. gameNamesEvery is how often it reads which
// program files the game folder holds.
const (
	gameEvery      = 30 * time.Second
	gameNamesEvery = 5 * time.Minute
)

// running is what the system lists of the running programs: where the program file of each lies (paths), or, where
// the system gives no more without the program being opened, only the name of each program file (names).
type running struct {
	paths []string
	names []string
}

// programs lists the running programs, as far as this user may see them. A test puts its own list here.
var programs = runningPrograms

// errNoPrograms says that the running programs could not be listed.
var errNoPrograms = errors.New("the running programs are not known")

// within tells whether the file at path lies inside folder, at any depth. Case does not count: the usual macOS disk
// does not tell it apart.
func within(path, folder string) bool {
	inside := strings.TrimRight(strings.ToLower(folder), "/")
	return inside != "" && strings.HasPrefix(strings.ToLower(path), inside+"/")
}

// gameAmong tells whether one of the running programs is the game: a program whose file lies inside one of folders,
// the game folder under each of its paths. The companion's own program (self) never counts, also when somebody put
// it in the game folder.
func gameAmong(list, folders, self []string) bool {
	for _, p := range list {
		own := false
		for _, s := range self {
			own = own || strings.EqualFold(p, s)
		}
		if own {
			continue
		}
		for _, f := range folders {
			if within(p, f) {
				return true
			}
		}
	}
	return false
}

// gameNamed tells whether one of the running programs has the name of one of the game's program files (exes). Case
// does not count, and only the whole name does.
func gameNamed(names, exes []string) bool {
	for _, n := range names {
		for _, x := range exes {
			if strings.EqualFold(n, x) {
				return true
			}
		}
	}
	return false
}

// exeNames lists the names of the program files (.exe) in the game folder itself, not in the folders inside it. The
// companion's own program (self, a name) is left out, also when somebody put it in the game folder.
func exeNames(dir, self string) []string {
	if dir == "" {
		return nil
	}
	entries, _ := os.ReadDir(dir)
	var names []string
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.EqualFold(filepath.Ext(name), ".exe") || strings.EqualFold(name, self) {
			continue
		}
		names = append(names, name)
	}
	return names
}

// exeList remembers the names of the game's program files for gameNamesEvery, so the game folder is not listed at
// every look.
type exeList struct {
	dir   string
	at    time.Time
	names []string
}

// of gives the names of the program files in dir: read now when dir is another folder than last time or the names
// are gameNamesEvery old, else as they were read.
func (l *exeList) of(dir, self string, now time.Time) []string {
	if dir != l.dir || now.Sub(l.at) >= gameNamesEvery {
		l.dir, l.at, l.names = dir, now, exeNames(dir, self)
	}
	return l.names
}

// psPaths reads the answer of ps: a program file per line. A line that is no full path (a shell shows as "-zsh")
// says nothing here.
func psPaths(out string) []string {
	var list []string
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "/") {
			list = append(list, line)
		}
	}
	return list
}

// bothPaths is a path as it is and, when that is another one, with its links followed.
func bothPaths(p string) []string {
	if p == "" {
		return nil
	}
	if real, err := filepath.EvalSymlinks(p); err == nil && real != p {
		return []string{p, real}
	}
	return []string{p}
}

// gameTick looks whether the game runs, at most every gameEvery. It runs on the fast loop.
func (e *Engine) gameTick(now time.Time) {
	if now.Sub(e.gameAt) < gameEvery {
		return
	}
	e.mu.Lock()
	wow, token, runs := e.cfg.WoW, e.cfg.Token, e.gameRuns
	e.mu.Unlock()
	if wow == "" || token == "" {
		return
	}
	e.gameAt = now
	list, err := programs()
	switch {
	case err == nil:
		own, _ := os.Executable()
		runs = gameAmong(list.paths, bothPaths(wow), bothPaths(own))
		if !runs && len(list.names) > 0 {
			runs = gameNamed(list.names, e.gameExes.of(wow, filepath.Base(own), now))
		}
		e.gameMissed = false
	case e.gameMissed:
		runs = false // the second look in a row that failed: the companion cannot tell any more
	default:
		e.gameMissed = true // one look that failed says nothing: what the look before it found stays
	}
	e.mu.Lock()
	changed := runs != e.gameRuns
	e.gameRuns = runs
	e.mu.Unlock()
	if changed {
		e.onChange() // the window says how often the companion checks
	}
}
