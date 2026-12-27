package core

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// The loot council (addon 2.0). The master looter's addon keeps the awards the site has not confirmed yet in the
// saved variable ForeverLoggedLoot:
//
//	FLA1^<addon version>^<loot protocol>~A^<key>^<version>^<master looter>^...~A^...
//
// Records are split by ~, fields by ^, and text fields are %XX-encoded (the full format is in the site's
// src/lib/addon/loot.ts). The companion posts new and changed awards to /api/companion/loot, which answers per
// award: ok (the site has this version), refused with a reason or retry (not now). It remembers both in its
// settings, so an award goes out once per version and an unchanged refused one once a day: some refusals are the
// player's to fix (claim the master looter on the Roster tab), so it posts it again 24 hours after the site refused
// it, and every 24 hours while the site refuses it. A taken award still in the outbox a week later (the sync never
// confirmed it) goes again too: the site keeps it and notes the upload, and the next sync confirms it. It writes the refusals into the addon's data file as
// "loot:<key>^<reason>" lines of ForeverLoggedSyncErrors, which the addon shows on its Loot tab as "Not accepted by
// the site". The addon drops an award once the sync's "a" records confirm it; the companion then forgets it too.

var lootPattern = regexp.MustCompile(`ForeverLoggedLoot = "((?:[^"\\]|\\.)*)"`)

const lootHeader = "FLA1"

// lootBatch is how many awards go in one request (the site reads at most 50), lootBatchBytes how much text.
const lootBatch = 50
const lootBatchBytes = 150_000

// lootRetry is how long a refused award waits before it goes once more.
const lootRetry = 24 * time.Hour

// lootResend is how long an award the site took may stay in the outbox before it goes again.
const lootResend = 7 * 24 * time.Hour

// now is the clock (tests set their own).
var now = time.Now

// LootRefusal is an award version the site refused: its reason and when.
type LootRefusal struct {
	Reason string    `json:"reason"`
	At     time.Time `json:"at"`
}

// LootTaken is the version of an award the site took, and when it was last posted.
type LootTaken struct {
	Version int       `json:"version"`
	At      time.Time `json:"at"`
}

// UnmarshalJSON also reads settings from before the time was kept: a bare version (it then goes again once).
func (t *LootTaken) UnmarshalJSON(b []byte) error {
	var v int
	if err := json.Unmarshal(b, &v); err == nil {
		*t = LootTaken{Version: v}
		return nil
	}
	type plain LootTaken
	var p plain
	if err := json.Unmarshal(b, &p); err != nil {
		return err
	}
	*t = LootTaken(p)
	return nil
}

type lootRecord struct {
	Key     string
	Version int
	// Header is the first record of the outbox the award came from ("FLA1^2.0.0^1").
	Header string
	// Raw is the award's record as the addon wrote it.
	Raw string
}

var percentHex = regexp.MustCompile(`%[0-9A-Fa-f]{2}`)

// decodeField turns the addon's %XX back into bytes.
func decodeField(s string) string {
	if !strings.Contains(s, "%") {
		return s
	}
	return percentHex.ReplaceAllStringFunc(s, func(h string) string {
		b, _ := strconv.ParseUint(h[1:], 16, 8)
		return string([]byte{byte(b)})
	})
}

// readLoot collects the awards of every account's saved variables, each key once at its highest version.
func readLoot(s saved) []lootRecord {
	var out []lootRecord
	at := map[string]int{}
	for _, b := range s.texts {
		m := lootPattern.FindSubmatch(b)
		if m == nil {
			continue
		}
		parts := strings.Split(unescape.Replace(string(m[1])), "~")
		header := parts[0]
		if header != lootHeader && !strings.HasPrefix(header, lootHeader+"^") {
			continue
		}
		for _, raw := range parts[1:] {
			f := strings.Split(raw, "^")
			if len(f) < 3 || f[0] != "A" || f[1] == "" {
				continue
			}
			// An unreadable version is sent as 0: the site refuses it, and the refusal is remembered.
			v, _ := strconv.Atoi(f[2])
			r := lootRecord{Key: decodeField(f[1]), Version: v, Header: header, Raw: raw}
			if i, ok := at[r.Key]; ok {
				if v > out[i].Version {
					out[i] = r
				}
				continue
			}
			at[r.Key] = len(out)
			out = append(out, r)
		}
	}
	return out
}

func refusalID(key string, version int) string { return key + "@" + strconv.Itoa(version) }

// splitRefusal reads a refusalID back. The key itself may contain @, the version never.
func splitRefusal(id string) (string, int) {
	at := strings.LastIndex(id, "@")
	if at < 0 {
		return id, -1
	}
	v, err := strconv.Atoi(id[at+1:])
	if err != nil {
		return id, -1
	}
	return id[:at], v
}

// sendLoot posts the awards the site has not answered yet. It returns how many the site took and notes for the
// player. Only an unlinked token is an error: loot trouble never aborts the round, and what was not answered goes
// again next round. When not every file could be read (s.partial), nothing is forgotten of an award that is not in
// what was read: it may be in the file that could not be read.
func sendLoot(c *Config, s saved) (int, []string, error) {
	if c.LootSent == nil {
		c.LootSent = map[string]LootTaken{}
	}
	if c.LootRefused == nil {
		c.LootRefused = map[string]LootRefusal{}
	}
	if c.Errors == nil {
		c.Errors = map[string]string{}
	}
	records := readLoot(s)
	inOutbox := map[string]int{}
	for _, r := range records {
		inOutbox[r.Key] = r.Version
	}
	// Forget what left the outbox, and refusals of a version the outbox no longer has.
	if !s.partial {
		for key := range c.LootSent {
			if _, ok := inOutbox[key]; !ok {
				delete(c.LootSent, key)
			}
		}
		for id := range c.LootRefused {
			key, v := splitRefusal(id)
			if have, ok := inOutbox[key]; !ok || have != v {
				delete(c.LootRefused, id)
			}
		}
	}

	var send []lootRecord
	for _, r := range records {
		// Taken: not again, until it has stayed in the outbox a week (the sync never confirmed it).
		if x, ok := c.LootSent[r.Key]; ok && x.Version >= r.Version && now().Sub(x.At) < lootResend {
			continue
		}
		// A refused version waits a day, then goes once more (the player may have fixed what the site refused).
		if x, ok := c.LootRefused[refusalID(r.Key, r.Version)]; ok && now().Sub(x.At) < lootRetry {
			continue
		}
		send = append(send, r)
	}

	taken := 0
	var notes []string
	var err error
	for len(send) > 0 {
		batch, size := 0, 0
		for batch < len(send) && batch < lootBatch && (batch == 0 || size+len(send[batch].Raw) <= lootBatchBytes) {
			size += len(send[batch].Raw) + 1
			batch++
		}
		chunk := send[:batch]
		send = send[batch:]
		raws := make([]string, len(chunk))
		for i, r := range chunk {
			raws[i] = r.Raw
		}
		var res struct {
			Results []struct {
				Key     string
				Version int
				Status  string
				Reason  string
			}
		}
		status, callErr := call("POST", c.Server+"/api/companion/loot", c.Token, map[string]string{"text": chunk[0].Header + "~" + strings.Join(raws, "~")}, &res)
		if callErr != nil {
			// The sync after this reports the connection problem.
			break
		}
		if status == 401 {
			err = errUnlinked
			break
		}
		if status == 404 || status == 408 || status == 429 || status >= 500 {
			// A site without loot yet, a timeout, a rate limit or a hiccup: next round.
			break
		}
		if status != 200 {
			notes = append(notes, fmt.Sprintf("The site did not take the loot awards (it answered %d).", status))
			break
		}
		for _, x := range res.Results {
			switch x.Status {
			case "ok":
				got := LootTaken{Version: x.Version, At: now()}
				if old, ok := c.LootSent[x.Key]; ok && old.Version > got.Version {
					got.Version = old.Version
				}
				c.LootSent[x.Key] = got
				delete(c.LootRefused, refusalID(x.Key, x.Version))
				taken++
			case "refused":
				reason := strings.Join(strings.Fields(x.Reason), " ")
				if reason == "" {
					reason = "The site did not accept this award."
				}
				c.LootRefused[refusalID(x.Key, x.Version)] = LootRefusal{Reason: reason, At: now()}
				notes = append(notes, "An award was not accepted by the site: "+x.Key+": "+reason)
			}
		}
	}

	// The addon reads the refused awards still in its outbox from ForeverLoggedSyncErrors.
	for id := range c.Errors {
		if key, loot := strings.CutPrefix(id, "loot:"); loot {
			if _, read := inOutbox[key]; read || !s.partial {
				delete(c.Errors, id)
			}
		}
	}
	for _, r := range records {
		if x, ok := c.LootRefused[refusalID(r.Key, r.Version)]; ok {
			c.Errors["loot:"+r.Key] = x.Reason
		}
	}
	return taken, notes, err
}

// forgetLoot drops what the companion remembers about the loot outbox, for another account or site.
func forgetLoot(c *Config) {
	c.LootSent = map[string]LootTaken{}
	c.LootRefused = map[string]LootRefusal{}
	for id := range c.Errors {
		if strings.HasPrefix(id, "loot:") {
			delete(c.Errors, id)
		}
	}
}
