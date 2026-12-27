package core

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// Actions (addon 3.0): what the player did in the addon's window for the site to carry out, such as a signup with a
// spec and a note, a raid a raid leader plans, or an account setting. The addon keeps them in the saved variable
// ForeverLoggedActions until the site has answered:
//
//	<id>^<kind>^<time>^<field>^<field>...~<id>^<kind>^<time>^...
//
// Actions are split by ~ and fields by ^; the addon takes both out of every text. The companion posts the ones the
// site has not answered yet to /api/companion/actions, at most maxActions per round, and puts every answer where the
// addon already looks: the id in ForeverLoggedAcks, and a refusal as "<id>^<reason>" in ForeverLoggedSyncErrors. The
// site keeps its answer per id, so an action that goes twice (the companion stopped between sending and writing) is
// carried out once. Signups of addons before 3.0 keep coming through ForeverLoggedOutbox (core.go).

var actionsPattern = regexp.MustCompile(`ForeverLoggedActions = "((?:[^"\\]|\\.)*)"`)

// actionWord is what an id and a kind may look like. The id goes into a Lua string and a comma list as it is.
var actionWord = regexp.MustCompile(`^[0-9A-Za-z_.:-]{1,40}$`)

const (
	// maxActions is how many actions go in one request (the site reads at most 50); the rest goes next round.
	maxActions = 50
	// maxActionBytes is how long one saved action may be: the addon writes nothing near it.
	maxActionBytes = 4000
)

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
func readActions(s saved) (actions []action, unread []string) {
	seen := map[string]bool{}
	for _, data := range s {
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
				var err error
				if at, err = strconv.ParseInt(f[2], 10, 64); err != nil {
					at = 0 // not a number, or one that is far too big
				}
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

// actionLabel names an action in the log. It only names: every kind goes to the site, also one it has no name for.
func actionLabel(kind string) string {
	switch {
	case kind == "signup":
		return "A signup"
	case kind == "event.create":
		return "A planned raid"
	case kind == "event.cancel":
		return "A raid cancellation"
	case strings.HasPrefix(kind, "event."):
		return "A raid change"
	case strings.HasPrefix(kind, "account."):
		return "An account change"
	}
	return "A change made in game"
}

// sendActions posts the actions the site has not answered yet, the first maxActions of them. Every answered id goes
// into c.Acked and a refusal's reason into c.Errors: the data file takes them from there. It returns how many the site
// carried out, a note per refusal, and the trouble with the request as a whole ("" when there was none). Only an
// unlinked token is an error: trouble with the actions never stops the round, and what was not answered goes again
// next round.
//
// Two things would otherwise go on for ever, so the companion ends them itself. A request the site finds too big
// (413) goes again at half the size, and one action that is too big on its own is answered here, as refused. An
// action the site gives no outcome for while it answers the request goes again, and after actionGiveUp such requests
// it is answered here too (c.ActionMissed counts them).
func sendActions(c *Config, waiting []action) (done int, notes []string, trouble string, err error) {
	if len(waiting) == 0 {
		return 0, nil, "", nil
	}
	if c.Errors == nil {
		c.Errors = map[string]string{}
	}
	if c.ActionMissed == nil {
		c.ActionMissed = map[string]int{}
	}
	n := len(waiting)
	if n > maxActions {
		n = maxActions
	}
	// Results is nil when the answer is not the site's: a proxy's page, or nothing at all.
	var res struct {
		Results *[]struct {
			ID    string
			OK    bool
			Error string
		}
	}
	var status int
	var callErr error
	for {
		res.Results = nil
		status, callErr = call("POST", c.Server+"/api/companion/actions", c.Token, map[string]any{"entries": waiting[:n]}, &res)
		if callErr != nil || status != 413 || n == 1 {
			break
		}
		n = (n + 1) / 2 // too much at once: half of it, and nothing is lost
	}
	batch := waiting[:n]
	switch {
	case callErr != nil:
		return 0, nil, "Changes made in game are waiting: the site could not be reached.", nil
	case status == 401:
		return 0, nil, "", errUnlinked
	case status == 404:
		return 0, nil, "Changes made in game are waiting: this site cannot take them yet.", nil
	case status == 413:
		// One action alone is too much for the site: it would stand in the way of the others for ever.
		return 0, []string{refuse(c, batch[0].ID, batch[0].Kind, tooBigAction)}, "", nil
	case status != 200:
		return 0, nil, fmt.Sprintf("Changes made in game are waiting: the site answered %d.", status), nil
	case res.Results == nil:
		return 0, nil, "Changes made in game are waiting: the site's answer could not be read.", nil
	}
	sent := map[string]action{}
	for _, a := range batch {
		sent[a.ID] = a
	}
	for _, x := range *res.Results {
		a, ok := sent[x.ID]
		if !ok {
			continue // not an id of this request, or answered before
		}
		delete(sent, x.ID)
		delete(c.ActionMissed, x.ID)
		c.Acked = append(c.Acked, x.ID)
		if x.OK {
			done++
			continue
		}
		reason := strings.Join(strings.Fields(x.Error), " ")
		if reason == "" {
			reason = "The site did not accept this."
		}
		c.Errors[x.ID] = reason
		notes = append(notes, actionLabel(a.Kind)+" was not saved: "+reason)
	}
	for _, a := range batch {
		if _, left := sent[a.ID]; !left {
			continue
		}
		if c.ActionMissed[a.ID]++; c.ActionMissed[a.ID] >= actionGiveUp {
			delete(c.ActionMissed, a.ID)
			notes = append(notes, refuse(c, a.ID, a.Kind, unansweredAction))
		}
	}
	return done, notes, "", nil
}

// refuse answers an action in the site's place, as refused: the id goes into c.Acked and the reason into c.Errors, so
// the addon drops the action and tells the player. It returns the note for the log.
func refuse(c *Config, id, kind, reason string) string {
	if c.Errors == nil {
		c.Errors = map[string]string{}
	}
	c.Acked = append(c.Acked, id)
	c.Errors[id] = reason
	return actionLabel(kind) + " was not saved: " + reason
}

// What the addon shows the player for an action the companion answered in the site's place: one it could not pass on,
// one the site kept giving no outcome for, and one the site finds too big on its own.
const (
	unreadAction     = "The companion could not read this change. Update the add-on and the companion."
	unansweredAction = "The site gave no answer for this change. Try it again."
	tooBigAction     = "The site could not take this change: it is too big."
)

// actionGiveUp is how many requests the site may answer without an outcome for an action before the companion answers
// it itself.
const actionGiveUp = 3

// refuseUnread answers the actions the companion cannot read itself, as refused: the id goes into c.Acked and the
// reason into c.Errors, so the addon drops the action and tells the player. One that was answered before is left as it
// is. It returns a note for each new one.
func refuseUnread(c *Config, unread []string) []string {
	acked := map[string]bool{}
	for _, id := range c.Acked {
		acked[id] = true
	}
	var notes []string
	for _, id := range unread {
		if acked[id] {
			continue
		}
		acked[id] = true
		notes = append(notes, refuse(c, id, "", unreadAction))
	}
	return notes
}
