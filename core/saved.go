package core

import (
	"os"
	"path/filepath"
)

// The game keeps an addon's saved variables per account, in WTF/Account/<account>/SavedVariables/ForeverLogged.lua, and
// writes them at /reload and at logout. The companion reads the file of every account under the game folder.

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
