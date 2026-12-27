package core

import (
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Actions (addon 3.0): what the player did in the addon's window for the site to carry out, such as a signup with a
// spec and a note, a raid a raid leader plans, or an account setting. The addon keeps them in the saved variable
// ForeverLoggedActions until the site has answered:
//
//	<id>^<kind>^<time>^<field>^<field>...~<id>^<kind>^<time>^...
//
// Actions are split by ~ and fields by ^; the addon takes both out of every text. Signups of addons before 3.0 keep
// coming through ForeverLoggedOutbox (core.go).

var actionsPattern = regexp.MustCompile(`ForeverLoggedActions = "((?:[^"\\]|\\.)*)"`)

// actionWord is what an id and a kind may look like. The id goes into a Lua string and a comma list as it is.
var actionWord = regexp.MustCompile(`^[0-9A-Za-z_.:-]{1,40}$`)

// maxActionBytes is how long one saved action may be: the addon writes nothing near it.
const maxActionBytes = 4000

// action is one saved action as the site takes it.
type action struct {
	ID     string   `json:"id"`
	Kind   string   `json:"kind"`
	At     int64    `json:"at"`
	Fields []string `json:"fields"`
}

// readActions collects the actions the addon saved, from every account's saved variables, each id once and in the
// order the addon wrote them. unread lists the ids of the actions the companion cannot pass on to the site: one
// without a kind or a time it can read, or one that is too long. What a kind means is the site's to judge: every kind
// that is a word goes on. A line without a usable id is skipped: there is nothing to answer.
func readActions(wow string) (actions []action, unread []string) {
	files := savedFiles(wow)
	sort.Strings(files)
	seen := map[string]bool{}
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			continue
		}
		m := actionsPattern.FindSubmatch(data)
		if m == nil {
			continue
		}
		for _, raw := range strings.Split(unescape.Replace(string(m[1])), "~") {
			f := strings.Split(raw, "^")
			id := f[0]
			if !actionWord.MatchString(id) || seen[id] {
				continue
			}
			seen[id] = true
			var at int64
			if len(f) >= 3 {
				at, _ = strconv.ParseInt(f[2], 10, 64)
			}
			if len(raw) > maxActionBytes || len(f) < 3 || !actionWord.MatchString(f[1]) || at <= 0 {
				unread = append(unread, id)
				continue
			}
			actions = append(actions, action{ID: id, Kind: f[1], At: at, Fields: append([]string{}, f[3:]...)})
		}
	}
	return actions, unread
}
