package core

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"
)

// The game keeps an addon's saved variables per account, in WTF/Account/<account>/SavedVariables/ForeverLogged.lua, and
// writes them at /reload and at logout. The companion reads the file of every account under the game folder. A round
// reads each file once and hands that text to all its readers (the signups, the actions, the report, the loot). The
// game may be writing a file at that very moment, so the round looks at the files before and after: when they look
// different afterwards, what was read is thrown away and the round sends nothing and forgets nothing. A file read half
// would look like an addon that dropped its entries.
//
// A file that cannot be read is never an empty file either, and a folder that cannot be looked into is never a
// folder without files: only "it is not there" means there is nothing. For unreadTold rounds the round leaves all the
// saved variables alone: on Windows the game may hold the file for a moment. When it lasts, the rounds go on with the
// files that can be read, so one account's file does not stop the others for ever, and they forget nothing meanwhile:
// what looks dropped may be in the file that cannot be read. The window says so while it lasts.

// accountsDir is the folder that holds a folder per game account.
func accountsDir(wow string) string { return filepath.Join(wow, "WTF", "Account") }

// notThere tells whether an error says that a file is not there: it does not exist, or a part of its path is not a
// folder. Every other error leaves open that the file is there.
func notThere(err error) bool {
	return errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR)
}

// fileLook is how a file looked: when it was written and how big it was. unread: it could not be looked at, and
// why in a few words. Such a file may be there, so it counts as one that cannot be read.
type fileLook struct {
	mod    time.Time
	size   int64
	unread string
}

// accountFiles looks at the saved variables file of every account. files lists the ones that are there, in the order
// of the account names, and looks holds how each of them looks. A file that is not there is in neither. One that may
// be there but could not be looked at (its folder cannot be entered) is in looks only, with why; when the folder
// with the accounts itself cannot be listed, that folder is. The accounts are listed, not matched with a pattern: a
// game folder may have a [ or a ] in its path.
func accountFiles(wow string) (files []string, looks map[string]fileLook) {
	looks = map[string]fileLook{}
	dir := accountsDir(wow)
	accounts, err := os.ReadDir(dir)
	if err != nil && !notThere(err) {
		looks[dir] = fileLook{unread: whyUnread(err)}
	}
	for _, a := range accounts {
		if !mayBeAccount(a.Type()) {
			continue
		}
		file := filepath.Join(dir, a.Name(), "SavedVariables", "ForeverLogged.lua")
		st, err := os.Stat(file)
		switch {
		case err == nil && !st.IsDir():
			files = append(files, file)
			looks[file] = fileLook{mod: st.ModTime(), size: st.Size()}
		case err != nil && !notThere(err):
			looks[file] = fileLook{unread: whyUnread(err)}
		}
	}
	return files, looks
}

// mayBeAccount tells whether an entry of the folder with the accounts may be an account's folder, by its type: a
// folder, or anything that may lead to one (a link; on Windows a junction, which shows as neither a folder nor a
// link). A plain file is none, and is not looked into.
func mayBeAccount(entry fs.FileMode) bool { return !entry.IsRegular() }

// savedFiles lists the saved variables file of every account that has one, in the order of the account names.
func savedFiles(wow string) []string {
	files, _ := accountFiles(wow)
	return files
}

// lookAt notes how every account's saved variables file looks now. A file that is not there is not in it.
func lookAt(wow string) map[string]fileLook {
	_, looks := accountFiles(wow)
	return looks
}

func sameLooks(a, b map[string]fileLook) bool {
	if len(a) != len(b) {
		return false
	}
	for f, x := range a {
		y, ok := b[f]
		if !ok || !x.mod.Equal(y.mod) || x.size != y.size || x.unread != y.unread {
			return false
		}
	}
	return true
}

// saved is what a round read of the saved variables: the text of every account's file it could read, in the order of
// the accounts. partial: a file could not be read and is not in it. What the texts do not hold may still be in that
// file, so nothing may be forgotten because it is missing here.
type saved struct {
	texts   [][]byte
	partial bool
}

// unreadFile is a saved variables file that could not be read: the name of its account's folder ("" for the folder
// with the accounts itself), and why in a few words.
type unreadFile struct{ account, why string }

// errMoved says that the saved variables did not look the same after they were read as before.
var errMoved = errors.New("the saved variables changed while they were read")

// readSaved reads every account's saved variables once. looks is how the files looked just before. A file that could
// not be read, or not even be looked at, is listed in unread, and what was read is then marked partial. It returns
// errMoved, and nothing of what it read, when the files do not look the same afterwards: the game may be writing them.
func readSaved(wow string, looks map[string]fileLook) (s saved, unread []unreadFile, err error) {
	files := make([]string, 0, len(looks))
	for f := range looks {
		files = append(files, f)
	}
	sort.Strings(files)
	for _, f := range files {
		if why := looks[f].unread; why != "" {
			account := ""
			if f != accountsDir(wow) {
				account = accountOf(f)
			}
			unread = append(unread, unreadFile{account: account, why: why})
			continue
		}
		data, err := os.ReadFile(f)
		if err != nil {
			unread = append(unread, unreadFile{account: accountOf(f), why: whyUnread(err)})
			continue
		}
		s.texts = append(s.texts, data)
	}
	if !sameLooks(lookAt(wow), looks) {
		return saved{}, nil, errMoved
	}
	s.partial = len(unread) > 0
	return s, unread, nil
}

// accountOf is the name of the account's folder a saved variables file lies in.
func accountOf(file string) string {
	return filepath.Base(filepath.Dir(filepath.Dir(file)))
}

// unreadTold is after how many rounds in a row that could not read a file the player is told, and the rounds go on
// with the files that can be read.
const unreadTold = 3

// whyUnread says in a few words why a saved variables file could not be read, without its path.
func whyUnread(err error) string {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return pe.Err.Error()
	}
	return err.Error()
}

// unreadText says which saved variables cannot be read, for the log and the window: by the name of the account's
// folder, so the player knows where to look.
func unreadText(unread []unreadFile) string {
	names := make([]string, len(unread))
	for i, u := range unread {
		if u.account == "" {
			return "The folder with the game's accounts cannot be read (" + u.why + "). Nothing made in game is sent until it can."
		}
		names[i] = u.account
	}
	which, whose := "game account "+names[0], "that account"
	if len(names) > 1 {
		which, whose = "game accounts "+strings.Join(names[:len(names)-1], ", ")+" and "+names[len(names)-1], "those accounts"
	}
	return "The saved variables of " + which + " cannot be read (" + unread[0].why + "). What was done in game on " + whose + " is not sent until they can."
}
