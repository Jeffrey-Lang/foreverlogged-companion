package core

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// Does the game run? The site's stamp is asked every few seconds only while there is a sign of the player (stamp.go),
// and somebody who plays for an hour without a /reload gives none: whether the game writes its chat log meanwhile is
// not certain. A /reload then loads data that may be a minute old, right when a raid leader says "I just planned it,
// reload". So the fast loop also looks, at most every gameEvery, whether a running program's file lies inside the game
// folder the companion already knows. While one does, the stamp is asked every MarksEvery.
//
// The companion asks the system for the path of the program file of each running program, and nothing else: no
// window titles, no arguments, nothing of what a program does (game_windows.go, game_darwin.go). The list stays in
// memory for the comparison and is never stored or sent. When the list cannot be had, or holds nothing, the companion
// cannot tell, and the other signs decide as before.

// gameEvery is how often the companion looks whether the game runs.
const gameEvery = 30 * time.Second

// programs lists the path of the program file of every running program, as far as this user may see it. A test puts
// its own list here.
var programs = runningPrograms

// errNoPrograms says that the running programs could not be listed.
var errNoPrograms = errors.New("the running programs are not known")

// within tells whether the file at path lies inside folder, at any depth. Case does not count: Windows and the usual
// macOS disk do not tell it apart. On Windows either slash separates.
func within(path, folder string, windows bool) bool {
	clean := func(p string) string {
		if windows {
			p = strings.TrimPrefix(strings.ReplaceAll(p, `\`, "/"), "//?/")
		}
		return strings.TrimRight(strings.ToLower(p), "/")
	}
	inside := clean(folder)
	return inside != "" && strings.HasPrefix(clean(path), inside+"/")
}

// gameAmong tells whether one of the running programs is the game: a program whose file lies inside one of folders,
// the game folder under each of its paths. The companion's own program (self) never counts, also when somebody put
// it in the game folder.
func gameAmong(list, folders, self []string, windows bool) bool {
	for _, p := range list {
		own := false
		for _, s := range self {
			own = own || strings.EqualFold(p, s)
		}
		if own {
			continue
		}
		for _, f := range folders {
			if within(p, f, windows) {
				return true
			}
		}
	}
	return false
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
	wow, token := e.cfg.WoW, e.cfg.Token
	e.mu.Unlock()
	if wow == "" || token == "" {
		return
	}
	e.gameAt = now
	runs := false
	if list, err := programs(); err == nil {
		own, _ := os.Executable()
		runs = gameAmong(list, bothPaths(wow), bothPaths(own), runtime.GOOS == "windows")
	}
	e.mu.Lock()
	changed := runs != e.gameRuns
	e.gameRuns = runs
	e.mu.Unlock()
	if changed {
		e.onChange() // the window says how often the companion checks
	}
}
