package core

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"time"
)

// The game keeps an addon's saved variables per account, in WTF/Account/<account>/SavedVariables/ForeverLogged.lua, and
// writes them at /reload and at logout. The companion reads the file of every account under the game folder. A round
// reads each file once and hands that text to all its readers (the signups, the actions, the report, the loot). The
// game may be writing a file at that very moment, so the round looks at the files before and after: when one could
// not be read or looks different afterwards, what was read is thrown away and the round sends nothing and forgets
// nothing. A file read half would look like an addon that dropped its entries.

// savedFiles lists the saved variables file of every account that has one, in the order of the account names. The
// accounts are listed, not matched with a pattern: a game folder may have a [ or a ] in its path.
func savedFiles(wow string) []string {
	accounts, _ := os.ReadDir(filepath.Join(wow, "WTF", "Account"))
	var out []string
	for _, a := range accounts {
		file := filepath.Join(wow, "WTF", "Account", a.Name(), "SavedVariables", "ForeverLogged.lua")
		if st, err := os.Stat(file); err == nil && !st.IsDir() {
			out = append(out, file)
		}
	}
	return out
}

// fileLook is how a file looked: when it was written and how big it was.
type fileLook struct {
	mod  time.Time
	size int64
}

// lookAt notes how every account's saved variables file looks now. A file that is not there is not in it.
func lookAt(wow string) map[string]fileLook {
	out := map[string]fileLook{}
	for _, f := range savedFiles(wow) {
		if st, err := os.Stat(f); err == nil {
			out[f] = fileLook{mod: st.ModTime(), size: st.Size()}
		}
	}
	return out
}

func sameLooks(a, b map[string]fileLook) bool {
	if len(a) != len(b) {
		return false
	}
	for f, x := range a {
		y, ok := b[f]
		if !ok || !x.mod.Equal(y.mod) || x.size != y.size {
			return false
		}
	}
	return true
}

// saved is what a round read of the saved variables: the text of every account's file, in the order of the accounts.
type saved [][]byte

// errMoved says that the saved variables did not look the same after they were read as before.
var errMoved = errors.New("the saved variables changed while they were read")

// readSaved reads every account's saved variables once. looks is how the files looked just before. It returns an
// error, and nothing of what it read, when the game may be writing them: a file could not be read, or the files do
// not look the same afterwards (errMoved).
func readSaved(wow string, looks map[string]fileLook) (saved, error) {
	files := make([]string, 0, len(looks))
	for f := range looks {
		files = append(files, f)
	}
	sort.Strings(files)
	var out saved
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			return nil, err
		}
		out = append(out, data)
	}
	if !sameLooks(lookAt(wow), looks) {
		return nil, errMoved
	}
	return out, nil
}

// unreadTold is after how many rounds in a row that could not read a file the player is told.
const unreadTold = 3

// whyUnread says in a few words why a saved variables file could not be read, without its path.
func whyUnread(err error) string {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return pe.Err.Error()
	}
	return err.Error()
}
