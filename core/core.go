// Package core is the companion without a face: linking to an account, reading what the addon
// saved, fetching from the site and writing the addon's data file. The window app and the
// console program both drive it through Engine.
//
// A WoW addon cannot reach the internet. The companion writes what the site knows (consumable
// list, teams, planned raids, the loot council) into the addon's folder, where the game reads it at
// login and at /reload, and it reads what the addon saved (signups and the other actions, the character
// report, the master looter's awards) and sends it to the site.
package core

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Version is a variable so a test build can pretend to be an older one (-ldflags "-X ...core.Version=1.0.0").
var Version = "1.7.1"

// DefaultServer is the site's own address. FirstServer is where the site lived until 28 December 2026: it still
// answers the companion, and a companion that has it in its settings moves to DefaultServer at its next start
// (loadConfig).
const DefaultServer = "https://foreverlogged.com"
const FirstServer = "https://forever-logged.jefdev.nl"
const Interval = 30 * time.Second

// linkPoll is how often a waiting link asks the site whether its code was approved.
var linkPoll = 3 * time.Second

type Config struct {
	Server string            `json:"server"`
	Token  string            `json:"token"`
	WoW    string            `json:"wow"`
	Acked  []string          `json:"acked"`
	Errors map[string]string `json:"errors"`
	// NoAutoUpdate is set when the player turned automatic updates off.
	NoAutoUpdate bool `json:"noAutoUpdate"`
	// AutostartSet is set once the companion has made its first choice about starting with the computer.
	AutostartSet bool `json:"autostartSet"`
	// LastVersion is the version that ran last, to tell the player after an update.
	LastVersion string `json:"lastVersion"`
	// ReportHash is the hash of the character report the site took last, so it is sent only when it changed.
	ReportHash string `json:"reportHash,omitempty"`
	// LootSent is the version of each loot award the site took and when it was posted, so it goes out once per
	// version (and again when it is still in the outbox a week later). LootRefused holds the awards it refused,
	// "key@version" with the reason and when, so an unchanged refused award goes again only a day later. Both forget
	// an award once the addon dropped it from its outbox (loot.go).
	LootSent    map[string]LootTaken   `json:"lootSent,omitempty"`
	LootRefused map[string]LootRefusal `json:"lootRefused,omitempty"`
	// ActionMissed holds, per action, when the site first answered a request without an outcome for it (in seconds
	// since 1970). When that is still so actionGiveUp later, the companion answers the action itself (actions.go). It
	// forgets an action once the site gave its outcome or the addon dropped it.
	ActionMissed map[string]int64 `json:"actionMissedAt,omitempty"`
}

// Guild is one guild of the linked account, as the dashboard shows it.
type Guild struct {
	Name       string   `json:"name"`
	Role       string   `json:"role"`
	Characters []string `json:"characters"`
	Teams      int      `json:"teams"`
	Raids      int      `json:"raids"`
}

type LogLine struct {
	At   string `json:"at"`
	Kind string `json:"kind"` // info, ok, warn, error
	Text string `json:"text"`
}

// State is everything a face needs to draw.
type State struct {
	Version string `json:"version"`
	Server  string `json:"server"`
	// starting, nogame, unlinked, linking, noaddon, ok, error. With ok the message is empty, or says what is left out
	// of the sync: a game account whose saved variables cannot be read.
	Status   string    `json:"status"`
	Message  string    `json:"message"`
	Linked   bool      `json:"linked"`
	User     string    `json:"user"`
	LinkCode string    `json:"linkCode"`
	LinkURL  string    `json:"linkUrl"`
	WoW      string    `json:"wow"`
	LastSync string    `json:"lastSync"`
	Guilds   []Guild   `json:"guilds"`
	Log      []LogLine `json:"log"`
	// Every is how many seconds lie between two checks with the site: 5 while the game runs or the player is around,
	// 60 when nothing shows that, and 30 on a site without a stamp.
	Every int `json:"every"`
}

var errUnlinked = errors.New("not linked")
var errNoAddon = errors.New("addon not installed")
var client = &http.Client{Timeout: 30 * time.Second}

func ConfigPath() string {
	if p := os.Getenv("FOREVERLOGGED_CONFIG"); p != "" {
		return p
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		dir = "."
	}
	return filepath.Join(dir, "ForeverLogged", "companion.json")
}

func loadConfig() Config {
	var c Config
	if b, err := os.ReadFile(ConfigPath()); err == nil {
		_ = json.Unmarshal(b, &c)
	}
	if c.Errors == nil {
		c.Errors = map[string]string{}
	}
	if c.LootSent == nil {
		c.LootSent = map[string]LootTaken{}
	}
	if c.LootRefused == nil {
		c.LootRefused = map[string]LootRefusal{}
	}
	// The site moved (FirstServer). It is the same site at another address, so the link with the account and what was
	// already sent stay valid: only the address changes, and nothing is forgotten as SetServer does for another site.
	if c.Server == "" || c.Server == FirstServer {
		c.Server = DefaultServer
	}
	return c
}

func saveConfig(c Config) error { return storeConfig(c, nil) }

// storeConfig is saveConfig with a say in what a move that failed does before its next try: again waits, and tells
// whether there is a next try (nil: wait writePause, and go on).
func storeConfig(c Config, again func() bool) error {
	p := ConfigPath()
	b, _ := json.MarshalIndent(c, "", "  ")
	// A round saves the settings several times: what did not change is not written again.
	if old, err := os.ReadFile(p); err == nil && bytes.Equal(old, b) {
		return nil
	}
	_ = os.MkdirAll(filepath.Dir(p), 0o700)
	// The settings are written next to the file and moved over it, so whoever stops the companion halfway keeps the
	// settings, and with them the link to the account. A round saves without the engine's lock while the window may
	// save too, so every save writes a file of its own. The token is a login: os.CreateTemp makes the file readable
	// by this user only, and a file that could not be moved into place is not left behind.
	f, err := os.CreateTemp(filepath.Dir(p), filepath.Base(p)+".*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	_, err = f.Write(b)
	if closed := f.Close(); err == nil {
		err = closed
	}
	if err == nil {
		err = moveOver(tmp, p, again)
	}
	if err != nil {
		_ = os.Remove(tmp)
	}
	return err
}

// sweepConfig removes what a save that was stopped halfway left next to the settings: such a file holds the token. A
// file of the last minute may be a save that is under way, in another companion on this computer.
func sweepConfig() {
	p := ConfigPath()
	entries, _ := os.ReadDir(filepath.Dir(p))
	for _, e := range entries {
		if name := e.Name(); strings.HasPrefix(name, filepath.Base(p)+".") && strings.HasSuffix(name, ".tmp") {
			if info, err := e.Info(); err == nil && time.Since(info.ModTime()) > time.Minute {
				_ = os.Remove(filepath.Join(filepath.Dir(p), name))
			}
		}
	}
}

// ---------------------------------------------------------------------------
// Finding the game

// FlavourDir turns what the player points at (the World of Warcraft folder or the _forever_
// folder inside it) into the folder that holds Interface and WTF. Empty when it is neither.
func FlavourDir(p string) string {
	p = strings.Trim(strings.TrimSpace(p), "\"'")
	if p == "" {
		return ""
	}
	for _, c := range []string{filepath.Join(p, "_forever_"), p} {
		if st, err := os.Stat(filepath.Join(c, "Interface")); err == nil && st.IsDir() {
			return c
		}
	}
	return ""
}

func findWoW() string {
	var roots []string
	if runtime.GOOS == "windows" {
		for _, d := range "CDEFGH" {
			drive := string(d) + ":\\"
			roots = append(roots,
				drive+"Program Files (x86)\\World of Warcraft", drive+"Program Files\\World of Warcraft",
				drive+"World of Warcraft", drive+"Games\\World of Warcraft")
		}
	} else {
		home, _ := os.UserHomeDir()
		roots = append(roots, "/Applications/World of Warcraft", filepath.Join(home, "Applications", "World of Warcraft"))
	}
	for _, r := range roots {
		if st, err := os.Stat(filepath.Join(r, "_forever_", "Interface")); err == nil && st.IsDir() {
			return filepath.Join(r, "_forever_")
		}
	}
	return ""
}

// ---------------------------------------------------------------------------
// Talking to the site

func call(method, url, token string, body any, out any) (int, error) {
	return callWithin(0, method, url, token, body, out)
}

// callWithin is call with its own limit on how long the site may take; 0 leaves it to the client's.
func callWithin(limit time.Duration, method, url, token string, body any, out any) (int, error) {
	var r io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		r = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, url, r)
	if err != nil {
		return 0, err
	}
	if limit > 0 {
		ctx, cancel := context.WithTimeout(context.Background(), limit)
		defer cancel()
		req = req.WithContext(ctx)
	}
	req.Header.Set("User-Agent", "ForeverLogged-Companion/"+Version)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	res, err := client.Do(req)
	if err != nil {
		return 0, err
	}
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, 8<<20))
	if err != nil {
		return res.StatusCode, err
	}
	if out != nil && len(data) > 0 {
		_ = json.Unmarshal(data, out)
	}
	return res.StatusCode, nil
}

// ---------------------------------------------------------------------------
// The addon's files

type entry struct {
	ID        string `json:"id"`
	Character string `json:"character"`
	Event     string `json:"event"`
	Status    string `json:"status"`
	Note      string `json:"note"`
}

var outboxPattern = regexp.MustCompile(`ForeverLoggedOutbox = "((?:[^"\\]|\\.)*)"`)
var unescape = strings.NewReplacer(`\"`, `"`, `\\`, `\`)

// readOutbox collects the signups the addon saved, from every account's saved variables.
func readOutbox(s saved) []entry {
	var out []entry
	for _, b := range s.texts {
		m := outboxPattern.FindSubmatch(b)
		if m == nil {
			continue
		}
		for _, raw := range strings.Split(unescape.Replace(string(m[1])), "~") {
			f := strings.Split(raw, "^")
			if len(f) < 4 || f[0] == "" {
				continue
			}
			e := entry{ID: f[0], Character: f[1], Event: f[2], Status: f[3]}
			if len(f) > 5 {
				e.Note = f[5]
			}
			out = append(out, e)
		}
	}
	return out
}

var reportPattern = regexp.MustCompile(`ForeverLoggedReport = "((?:[^"\\]|\\.)*)"`)

// readReport joins the character reports of every account's saved variables (the addon's Report.lua).
func readReport(s saved) string {
	var parts []string
	for _, b := range s.texts {
		m := reportPattern.FindSubmatch(b)
		if m == nil {
			continue
		}
		if text := unescape.Replace(string(m[1])); strings.HasPrefix(text, "FR1^") {
			parts = append(parts, text)
		}
	}
	return strings.Join(parts, "~")
}

// sendReport posts the character report when it changed since the site last took it. It returns how many
// characters the site stored and notes for the player. Only an unlinked token is an error: a report
// problem must never abort the round.
func sendReport(c *Config, s saved) (int, []string, error) {
	report := readReport(s)
	if report == "" {
		return 0, nil, nil
	}
	sum := fmt.Sprintf("%x", sha256.Sum256([]byte(report)))
	if sum == c.ReportHash {
		return 0, nil, nil
	}
	var res struct {
		Saved   []string
		Refused []struct{ Name, Error string }
	}
	status, err := call("POST", c.Server+"/api/companion/report", c.Token, map[string]string{"text": report}, &res)
	if err != nil {
		// The sync after this reports the connection problem. Try again next round.
		return 0, nil, nil
	}
	if status == 401 {
		return 0, nil, errUnlinked
	}
	if status == 404 || status == 408 || status == 429 || status >= 500 {
		// A site without this route yet, a timeout, a rate limit or a hiccup: try again next round. Signups keep working.
		return 0, nil, nil
	}
	c.ReportHash = sum
	if status != 200 {
		// The site will not take this text: do not send it again until it changes.
		return 0, []string{fmt.Sprintf("The site did not take your characters (it answered %d).", status)}, nil
	}
	var notes []string
	for _, x := range res.Refused {
		notes = append(notes, "A character was not saved: "+x.Name+": "+x.Error)
	}
	return len(res.Saved), notes, nil
}

func luaLong(s string) string {
	return "[==[\n" + strings.ReplaceAll(s, "]==]", " ") + "]==]"
}

// notVersion is what a version must not carry into the data file's Lua string.
var notVersion = regexp.MustCompile(`[^0-9A-Za-z.+-]`)

// dataFile is the Lua file the addon loads. ForeverLoggedCompanion tells the addon which companion wrote it: addon 3.0
// saves its actions (actions.go) only when it sees a companion that reads them. ForeverLoggedChecked is the moment the
// companion last checked with the site with success (its stamp or its text), in seconds since 1970: the addon shows it
// to the player. The time in the site's own text is the time of the last change (cycle).
func dataFile(text string, c Config, checked time.Time) string {
	var errs []string
	for id, msg := range c.Errors {
		errs = append(errs, id+"^"+strings.ReplaceAll(msg, "\n", " "))
	}
	sort.Strings(errs)
	var at int64
	if !checked.IsZero() {
		at = checked.Unix()
	}
	return "-- Written by the ForeverLogged companion. Do not edit: it is overwritten.\n" +
		"ForeverLoggedCompanion = \"" + notVersion.ReplaceAllString(Version, "") + "\"" +
		checkedKey + strconv.FormatInt(at, 10) + "\n" +
		"ForeverLoggedSync = " + luaLong(text) + "\n" +
		"ForeverLoggedAcks = \"" + strings.Join(c.Acked, ",") + "\"\n" +
		"ForeverLoggedSyncErrors = " + luaLong(strings.Join(errs, "\n")) + "\n"
}

// checkedKey is what stands in front of the moment of the last check in the data file, from the end of the line
// before it. checkedEvery is how old that moment may get before the file is rewritten for it alone, while the game
// runs or there was a sign of the player; checkedQuiet is how old otherwise. A file that is rewritten every minute, day
// and night, gives a backup or a cloud folder of the AddOns folder a new version every minute for nobody.
const (
	checkedKey   = "\nForeverLoggedChecked = "
	checkedEvery = time.Minute
	checkedQuiet = 10 * time.Minute
)

// digits finds the run of digits that starts at from.
func digits(s string, from int) (to int) {
	for to = from; to < len(s) && s[to] >= '0' && s[to] <= '9'; to++ {
	}
	return to
}

// withoutTimes drops from a data file (or from the site's text) what only says when: the time field of the site's
// first line ("FS1^<time>^<display name>") and the moment of the last check. Two files that are the same without
// them hold the same for the addon. The display name stays in: it is something that can change.
func withoutTimes(file string) string {
	if at := strings.Index(file, checkedKey); at >= 0 {
		from := at + len(checkedKey)
		file = file[:from] + file[digits(file, from):]
	}
	if at := strings.Index(file, "FS1^"); at >= 0 {
		from := at + len("FS1^")
		file = file[:from] + file[digits(file, from):]
	}
	return file
}

// checkedIn reads the moment of the last check from a data file, 0 when it has none.
func checkedIn(file string) int64 {
	at := strings.Index(file, checkedKey)
	if at < 0 {
		return 0
	}
	from := at + len(checkedKey)
	n, _ := strconv.ParseInt(file[from:digits(file, from)], 10, 64)
	return n
}

// withChecked puts another moment of the last check into a data file and leaves the rest as it is.
func withChecked(file string, checked time.Time) string {
	at := strings.Index(file, checkedKey)
	if at < 0 {
		return file
	}
	from := at + len(checkedKey)
	return file[:from] + strconv.FormatInt(checked.Unix(), 10) + file[digits(file, from):]
}

// rename moves a file over another one (a test makes it fail); writePause is how long a move that failed waits for the
// next try.
var rename = os.Rename
var writePause = 500 * time.Millisecond

// writeFile writes content next to path and moves it over path, so that path never holds half a file. It is for the
// addon's data file, which only the round writes: the file next to it has one name, so nothing piles up in the addon's
// folder when the companion is stopped halfway.
func writeFile(path, content string) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(content), 0o644); err != nil {
		return err
	}
	return moveOver(tmp, path, nil)
}

// errGaveWay says that a move was not tried again: something newer took its place.
var errGaveWay = errors.New("a later save took over")

// moveOver moves the file tmp over path. On Windows that fails while another program has path open, and the game has
// the addon's data file open right after a /reload: the move is tried three times. Before every further try again
// waits and tells whether to go on (nil: wait writePause, and go on).
func moveOver(tmp, path string, again func() bool) error {
	var err error
	for try := 0; try < 3; try++ {
		if try > 0 {
			if again == nil {
				time.Sleep(writePause)
			} else if !again() {
				return errGaveWay
			}
		}
		if err = rename(tmp, path); err == nil {
			return nil
		}
	}
	return err
}

// summary reads the account's name and guilds out of the site's text (src/lib/addon/sync.ts).
func summary(text string) (string, []Guild) {
	user := ""
	guilds := []Guild{}
	at := map[string]int{}
	for _, line := range strings.Split(text, "\n") {
		if strings.HasPrefix(line, "R^") {
			continue
		}
		f := strings.Split(line, "^")
		switch {
		case f[0] == "FS1" && len(f) > 2:
			user = f[2]
		case f[0] == "g" && len(f) > 3:
			at[f[1]] = len(guilds)
			guilds = append(guilds, Guild{Name: f[2], Role: f[3], Characters: []string{}})
		case len(f) > 2:
			i, ok := at[f[1]]
			if !ok {
				continue
			}
			switch f[0] {
			case "c":
				guilds[i].Characters = append(guilds[i].Characters, f[2])
			case "t":
				guilds[i].Teams++
			case "e":
				guilds[i].Raids++
			}
		}
	}
	return user, guilds
}

type result struct {
	sent        int
	refused     []string
	changed     bool
	user        string
	guilds      []Guild
	reported    int
	reportNotes []string
	looted      int
	lootNotes   []string
	// The actions (actions.go): how many the site carried out, a note per refusal, the trouble with the request.
	acted         int
	actionNotes   []string
	actionTrouble string
	// busy: this round left the saved variables alone, because the game was writing them or a file could not be read.
	// unread: the files that could not be read, also when the round went on with the others (plan.partial).
	busy   bool
	unread []unreadFile
	// fetched: this round fetched the site's text. When it asked the site's stamp first (stampAsked): what the site
	// answered ("" for none).
	fetched    bool
	stampAsked bool
	stamp      string
	// stampMoved: the text was fetched while the site's stamp was another one than the text's. textSame: what came
	// was the text the companion had already (the time of the answer aside).
	stampMoved bool
	textSame   bool
}

// plan is what the engine asks of one round.
type plan struct {
	// fetch: fetch the site's text whatever its stamp says (the first round, "Sync now", the round after trouble).
	fetch bool
	// busy: the game is writing its saved variables, so this round leaves them alone (watch.go). looks is how the files
	// looked when that was judged: the round reads them as long as they still look like that (nil: it looks itself).
	busy  bool
	looks map[string]fileLook
	// partial: a file has been unreadable for a while (unreadTold rounds). The round goes on with the files it can
	// read, and forgets nothing.
	partial bool
	// stamp is the site's stamp as it answered last, "" when it gave none: then every round fetches, as before 1.7.0.
	// noStamps: the last ask gave no stamp (the site has none, or it failed), so the round does not ask for one
	// either: the fast loop asks again when its wait is over.
	stamp    string
	noStamps bool
	// checked is when the companion last checked with the site with success, as far as the engine knows: the data file
	// tells the addon. A fetch in this round is later still.
	checked time.Time
	// lively: the game runs or there was a sign of the player (stamp.go). The moment of the last check in the data file
	// is then kept to the minute (checkedEvery), and else to ten minutes (checkedQuiet).
	lively bool
}

// sendSaved is the game-to-site half of a round: the signups of the old outbox, the actions, the character report and
// the loot awards, all from the saved variables as they were read once for this round. When not every file could be
// read (s.partial), nothing is forgotten: an entry that is not there may be in the file that could not be read. It
// returns an error only for what stops the round.
func sendSaved(c *Config, s saved, r *result) error {
	acked := map[string]bool{}
	for _, id := range c.Acked {
		acked[id] = true
	}
	have := map[string]bool{} // the ids the addon still has, in its outbox or in its actions
	var send []entry
	for _, e := range readOutbox(s) {
		have[e.ID] = true
		if !acked[e.ID] {
			send = append(send, e)
		}
	}
	if len(send) > 0 {
		var res struct {
			Results []struct {
				ID    string
				OK    bool
				Error string
			}
		}
		status, err := call("POST", c.Server+"/api/companion/outbox", c.Token, map[string]any{"entries": send}, &res)
		if err != nil {
			return fmt.Errorf("The site could not be reached. Check your internet connection.")
		}
		if status == 401 {
			return errUnlinked
		}
		if status != 200 {
			return fmt.Errorf("Sending signups failed (the site answered %d).", status)
		}
		for _, x := range res.Results {
			c.Acked = append(c.Acked, x.ID)
			have[x.ID] = true
			if x.OK {
				r.sent++
			} else {
				c.Errors[x.ID] = x.Error
				r.refused = append(r.refused, x.Error)
			}
		}
	}

	actions, unread := readActions(s)
	var todo []action
	for _, a := range actions {
		have[a.ID] = true
		if !acked[a.ID] {
			todo = append(todo, a)
		}
	}
	for _, id := range unread {
		have[id] = true
	}
	acted, actionNotes, trouble, err := sendActions(c, todo)
	if err != nil {
		return err
	}
	// An action the companion cannot read never reaches the site: the companion answers it itself, as refused.
	r.acted, r.actionNotes, r.actionTrouble = acted, append(actionNotes, refuseUnread(c, unread)...), trouble

	// Forget acks and errors once the addon has dropped the entry from its outbox or its actions.
	if !s.partial {
		var keep []string
		for _, id := range c.Acked {
			if have[id] {
				keep = append(keep, id)
			} else {
				delete(c.Errors, id)
			}
		}
		c.Acked = keep
		for id := range c.ActionMissed {
			if !have[id] {
				delete(c.ActionMissed, id)
			}
		}
	}
	_ = saveConfig(*c)

	reported, notes, err := sendReport(c, s)
	if err != nil {
		return err
	}
	r.reported, r.reportNotes = reported, notes
	_ = saveConfig(*c)

	looted, lootNotes, err := sendLoot(c, s)
	if err != nil {
		return err
	}
	r.looted, r.lootNotes = looted, lootNotes
	_ = saveConfig(*c)
	return nil
}

// cycle is one round: send what the addon saved, fetch what the site has when that is needed, write it for the addon.
// The site's text is fetched in the first round and when the plan says so, when this round sent the site something,
// when the site's stamp is not the one the text was fetched with (or the site gave none), and every FullEvery.
func cycle(c *Config, site *siteText, p plan) (result, error) {
	var r result
	addon := filepath.Join(c.WoW, "Interface", "AddOns", "ForeverLogged")
	if _, err := os.Stat(filepath.Join(addon, "ForeverLogged.toc")); err != nil {
		return r, errNoAddon
	}
	r.busy = p.busy
	if !r.busy {
		// Every file is read once, for all the readers. When the game was writing meanwhile, nothing of it is used: the
		// round sends nothing and forgets nothing. So it is when a file could not be read, until that has lasted a
		// while (p.partial): then the round goes on with the other files, and forgets nothing.
		looks := p.looks
		if looks == nil {
			looks = lookAt(c.WoW)
		}
		s, unread, err := readSaved(c.WoW, looks)
		r.unread = unread
		switch {
		case err != nil, len(unread) > 0 && !p.partial:
			r.busy = true
		default:
			if err := sendSaved(c, s, &r); err != nil {
				return r, err
			}
		}
	}

	told := r.sent+r.acted+r.reported+r.looted > 0
	if p.fetch || site.text == "" || told || p.stamp == "" || p.stamp != site.stamp || !now().Before(site.at.Add(FullEvery)) {
		// The stamp is asked before the text: a change during the fetch then shows as another stamp.
		stamp := ""
		if !p.noStamps {
			stamp, _ = getStamp(c.Server, c.Token)
			r.stampAsked, r.stamp = true, stamp
		}
		var sync struct{ Text string }
		status, err := call("GET", c.Server+"/api/companion/sync", c.Token, nil, &sync)
		if err != nil {
			return r, fmt.Errorf("The site could not be reached. Check your internet connection.")
		}
		if status == 401 {
			return r, errUnlinked
		}
		if status != 200 || !strings.HasPrefix(sync.Text, "FS1^") {
			return r, fmt.Errorf("Reading from the site failed (the site answered %d).", status)
		}
		r.stampMoved = p.stamp != "" && site.stamp != "" && p.stamp != site.stamp
		r.textSame = site.text != "" && withoutTimes(site.text) == withoutTimes(sync.Text)
		*site = siteText{text: sync.Text, stamp: stamp, at: now()}
		r.fetched = true
	}
	r.user, r.guilds = summary(site.text)
	// The last check is the last stamp the engine heard that matched, or the fetch of this text when that is later.
	checked := p.checked
	if site.at.After(checked) {
		checked = site.at
	}
	path := filepath.Join(addon, "CompanionData.lua")
	fresh := dataFile(site.text, *c, checked)
	old, _ := os.ReadFile(path)
	// Only the times differ: leave the file, or it would be rewritten every round.
	r.changed = withoutTimes(string(old)) != withoutTimes(fresh)
	stale := checkedQuiet
	if p.lively {
		stale = checkedEvery
	}
	switch {
	case r.changed:
		if err := writeFile(path, fresh); err != nil {
			return r, fmt.Errorf("Could not write to the addon folder: %v", err)
		}
	case checked.Unix()-checkedIn(string(old)) >= int64(stale/time.Second):
		// Nothing changed, and the moment of the last check in the file is a minute old while somebody plays, or ten
		// minutes while nobody does: only that number is replaced. The time in the site's text stays the time of the
		// last change. When the file cannot be written now, the next round tries again: nothing is lost.
		_ = writeFile(path, withChecked(string(old), checked))
	}
	return r, nil
}

// ---------------------------------------------------------------------------
// Engine

// Engine runs the rounds in the background and keeps the State a face draws.
type Engine struct {
	mu       sync.Mutex
	cfg      Config
	state    State
	onChange func()
	// OpenURL opens the link page; a face may set its own way of opening a browser.
	OpenURL func(url string)
	wake    chan struct{}
	linking chan struct{} // closed to stop the link that is waiting
	// stop is closed by Stop to end Run.
	stop     chan struct{}
	stopOnce sync.Once
	// lootTrouble is the last problem with the loot upload as a whole, so the same one is logged once.
	lootTrouble string
	// Real pulls (marks.go), only touched by the goroutine Run starts: how far the chat log was read, what is still to
	// send, the saved marks sent this session, and the time each saved variables file last changed.
	chat      chatTail
	markQueue []queuedMark
	markSent  map[string]bool
	savedSeen map[string]time.Time
	// marksFor is the link (server and token) the above belongs to; marksTrouble the last whole-request problem, so it is
	// logged once.
	marksFor     string
	marksTrouble string
	// After repeated failed requests the next try waits (marksNext).
	marksFailures int
	marksNext     time.Time
	// BIS places (bis.go), the same way, with their own memory of when the saved variables changed. bisRefused: the
	// site said only its admin sets them, so nothing more is sent on this link; bisSize: how many go in one request.
	bisFor      string
	bisQueue    []queuedBis
	bisSent     map[string]bool
	bisSeen     map[string]time.Time
	bisRefused  bool
	bisTrouble  string
	bisFailures int
	bisNext     time.Time
	bisSize     int
	// actionsTrouble is the last problem with the actions request as a whole (actions.go), so the same one is logged
	// once.
	actionsTrouble string
	// unreadRounds is how many rounds in a row could not read a saved variables file. When it lasts (unreadTold), the
	// rounds go on with the files that can be read, and the player hears which cannot: unreadSaid is that sentence,
	// in the log once and in the window while it lasts.
	unreadRounds int
	unreadSaid   string
	// What the site said last (stamp.go), read and written with the lock held: its text with the stamp it was fetched
	// with (site), its stamp as it answered last ("" when it gave none; stamp), that the last ask gave none
	// (noStamps), and that the next round fetches the text whatever the stamp says (fetchNext).
	site      siteText
	stamp     string
	noStamps  bool
	fetchNext bool
	// checked is when the companion last checked with the site with success: a stamp that matched the text, or a fetch
	// of the text. With the lock held. The data file tells the addon (dataFile).
	checked time.Time
	// The fast loop's own memory of the stamp: the link it belongs to, when to ask again, how many asks failed in a
	// row, and the change a round was last asked for.
	stampFor      string
	stampNext     time.Time
	stampFailures int
	stampPoked    string
	// A stamp that keeps changing while the text stays the same (stamp.go), with the lock held: how often in a row
	// that happened and when last, and until when the stamp is not trusted for it.
	stampIdle   int
	stampIdleAt time.Time
	stampOff    time.Time
	// signAt is when the game or the player last gave a sign (stamp.go), with the lock held. stampAskedAt is when the
	// fast loop last asked the stamp, and chatLooked and chatLook how the chat log looked to it: all three are its own.
	signAt       time.Time
	stampAskedAt time.Time
	chatLooked   bool
	chatLook     fileLook
	// Whether the game runs (game.go): gameAt is when the fast loop last looked, gameExes the names of the game's
	// program files as it last read them, and gameMissed that its last look failed, all three its own; gameRuns is
	// what it found, with the lock held, and false also when it could not tell.
	gameAt     time.Time
	gameExes   exeList
	gameMissed bool
	gameRuns   bool
	// saved remembers how the saved variables looked (watch.go). The fast loop and the rounds both look, with the
	// lock held.
	saved savedWatch
	// slowAt is when the fast loop last did its five-second work (tick).
	slowAt time.Time
	// saves counts the saves of the settings that started with the lock held (save), so one that had to wait knows
	// whether a later one came.
	saves int
}

func NewEngine(onChange func()) *Engine {
	sweepConfig()
	e := &Engine{cfg: loadConfig(), onChange: onChange, wake: make(chan struct{}, 1), stop: make(chan struct{}), markSent: map[string]bool{}, savedSeen: map[string]time.Time{}}
	if e.onChange == nil {
		e.onChange = func() {}
	}
	if FlavourDir(e.cfg.WoW) == "" {
		e.cfg.WoW = findWoW()
		_ = saveConfig(e.cfg)
	}
	e.state = State{Version: Version, Server: e.cfg.Server, Status: "starting", Guilds: []Guild{}, Log: []LogLine{}}
	e.signAt = now() // the start is a sign that the player is around
	e.settle()
	return e
}

// save writes the settings as they are now. Call it with the lock held, as the last thing before the lock is let go.
// When the file cannot be moved into place at once (on Windows another program may hold it), the lock is let go while
// the next try waits: the window and the fast loop do not stand still for a file. A later save meanwhile wrote newer
// settings: this one then stops.
func (e *Engine) save() {
	e.saves++
	mine := e.saves
	_ = storeConfig(e.cfg, func() bool {
		e.mu.Unlock()
		time.Sleep(writePause)
		e.mu.Lock()
		return e.saves == mine
	})
}

// Note adds a line to the activity list.
func (e *Engine) Note(kind, text string) {
	e.mu.Lock()
	e.log(kind, text)
	e.mu.Unlock()
	e.onChange()
}

// Prefs reads the settings that are not about syncing.
func (e *Engine) Prefs() (autoUpdate bool, autostartSet bool, lastVersion string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return !e.cfg.NoAutoUpdate, e.cfg.AutostartSet, e.cfg.LastVersion
}

func (e *Engine) SetAutoUpdate(on bool) {
	e.mu.Lock()
	e.cfg.NoAutoUpdate = !on
	e.save()
	e.mu.Unlock()
	e.onChange()
}

// MarkStarted records that this version ran and that the autostart choice was made.
func (e *Engine) MarkStarted() {
	e.mu.Lock()
	e.cfg.AutostartSet = true
	e.cfg.LastVersion = Version
	e.save()
	e.mu.Unlock()
}

// SetServer points the companion at another site (for testing).
func (e *Engine) SetServer(server string) {
	e.mu.Lock()
	if v := strings.TrimRight(server, "/"); v != e.cfg.Server {
		e.cfg.Server = v
		e.cfg.ReportHash = ""
		forgetLoot(&e.cfg)
		e.forgetSite()
	}
	e.state.Server = e.cfg.Server
	e.save()
	e.mu.Unlock()
}

// settle sets the status that follows from the settings alone. Call with the lock held or at start.
func (e *Engine) settle() {
	e.state.WoW = e.cfg.WoW
	e.state.Linked = e.cfg.Token != ""
	switch {
	case e.cfg.WoW == "":
		e.state.Status, e.state.Message = "nogame", "Choose your World of Warcraft folder."
	case e.cfg.Token == "" && e.state.Status != "linking":
		e.state.Status, e.state.Message = "unlinked", "Link this computer to your ForeverLogged account."
	}
}

func (e *Engine) log(kind, text string) {
	at := now().Format(time.RFC3339)
	// The same thing again: the newest line gets the new time, or one sentence would fill the list.
	if len(e.state.Log) > 0 && e.state.Log[0].Kind == kind && e.state.Log[0].Text == text {
		e.state.Log[0].At = at
		return
	}
	e.state.Log = append([]LogLine{{At: at, Kind: kind, Text: text}}, e.state.Log...)
	if len(e.state.Log) > 40 {
		e.state.Log = e.state.Log[:40]
	}
}

func (e *Engine) State() State {
	e.mu.Lock()
	defer e.mu.Unlock()
	s := e.state
	// Without a stamp a round fetches the text every Interval. With one the stamp is asked: every MarksEvery while
	// the game runs or there is a sign of the player, else every stampQuiet.
	s.Every = int(Interval / time.Second)
	if e.stamp != "" {
		s.Every = int(stampQuiet / time.Second)
		if e.lively(now()) {
			s.Every = int(MarksEvery / time.Second)
		}
	}
	s.Guilds = append([]Guild{}, e.state.Guilds...)
	s.Log = append([]LogLine{}, e.state.Log...)
	return s
}

func (e *Engine) poke() {
	select {
	case e.wake <- struct{}{}:
	default:
	}
}

// Touch notes a sign that the player is around, such as a click in the window: for livelyFor the site's stamp is
// asked every few seconds again (stamp.go).
func (e *Engine) Touch() {
	e.mu.Lock()
	e.signAt = now()
	e.mu.Unlock()
}

// SyncNow runs a round right away, and has it fetch the site's text whatever the stamp says.
func (e *Engine) SyncNow() {
	e.mu.Lock()
	e.fetchNext = true
	e.signAt = now()
	e.mu.Unlock()
	e.poke()
}

// SetWoW takes the folder the player chose. It reports false when the game is not in it.
func (e *Engine) SetWoW(path string) bool {
	dir := FlavourDir(path)
	if dir == "" {
		return false
	}
	e.mu.Lock()
	if dir != e.cfg.WoW {
		e.cfg.ReportHash = ""
	}
	e.cfg.WoW = dir
	e.fetchNext = true
	e.signAt = now()
	e.settle()
	e.log("info", "Game folder set to "+dir)
	e.save()
	e.mu.Unlock()
	e.onChange()
	e.poke()
	return true
}

// Link asks the site for a code, opens the page to approve it and waits for the token.
func (e *Engine) Link() {
	e.mu.Lock()
	if e.linking != nil || e.cfg.Token != "" {
		e.mu.Unlock()
		return
	}
	stop := make(chan struct{})
	e.linking = stop
	e.signAt = now()
	server := e.cfg.Server
	e.state.Status, e.state.Message = "linking", "Asking the site for a code..."
	e.state.LinkCode, e.state.LinkURL = "", ""
	e.mu.Unlock()
	e.onChange()

	go func() {
		fail := func(msg string) {
			e.mu.Lock()
			if e.linking == stop {
				e.linking = nil
				e.state.Status = "unlinked"
				e.state.Message = msg
				e.state.LinkCode, e.state.LinkURL = "", ""
				e.log("error", msg)
			}
			e.mu.Unlock()
			e.onChange()
		}
		host, _ := os.Hostname()
		var start struct{ Code, Secret, URL, Error string }
		status, err := call("POST", server+"/api/companion/link", "", map[string]string{"device": host}, &start)
		if err != nil {
			fail("The site could not be reached. Check your internet connection and try again.")
			return
		}
		if status != 200 || start.Code == "" {
			if start.Error != "" {
				fail(start.Error)
			} else {
				fail(fmt.Sprintf("Linking could not start (the site answered %d).", status))
			}
			return
		}
		e.mu.Lock()
		if e.linking != stop {
			e.mu.Unlock()
			return
		}
		e.state.LinkCode, e.state.LinkURL = start.Code, start.URL
		e.state.Message = "Approve this code on the site."
		open := e.OpenURL
		e.mu.Unlock()
		e.onChange()
		if open != nil {
			open(start.URL)
		}

		deadline := time.After(15 * time.Minute)
		tick := time.NewTicker(linkPoll)
		defer tick.Stop()
		for {
			select {
			case <-stop:
				return
			case <-deadline:
				fail("The code expired before it was approved. Try again.")
				return
			case <-tick.C:
			}
			var got struct{ Token string }
			status, err := call("POST", server+"/api/companion/token", "", map[string]string{"code": start.Code, "secret": start.Secret}, &got)
			if err != nil {
				continue
			}
			if status == 410 {
				fail("The code expired before it was approved. Try again.")
				return
			}
			if status == 200 && got.Token != "" {
				e.mu.Lock()
				if e.linking == stop {
					e.linking = nil
					e.cfg.Token = got.Token
					e.cfg.ReportHash = ""
					forgetLoot(&e.cfg)
					e.forgetSite()
					e.state.LinkCode, e.state.LinkURL = "", ""
					e.state.Status, e.state.Message = "starting", "Linked. Syncing..."
					e.state.Linked = true
					e.log("ok", "Linked to your account.")
					e.save()
				}
				e.mu.Unlock()
				e.onChange()
				e.poke()
				return
			}
		}
	}()
}

// CancelLink stops waiting for the code to be approved.
func (e *Engine) CancelLink() {
	e.mu.Lock()
	if e.linking != nil {
		close(e.linking)
		e.linking = nil
	}
	e.state.Status = ""
	e.state.LinkCode, e.state.LinkURL = "", ""
	e.settle()
	e.mu.Unlock()
	e.onChange()
}

// Unlink forgets the account on this computer and tells the site to drop the token.
func (e *Engine) Unlink() {
	e.mu.Lock()
	token, server := e.cfg.Token, e.cfg.Server
	e.cfg.Token = ""
	e.cfg.ReportHash = ""
	forgetLoot(&e.cfg)
	e.forgetSite()
	e.state.User, e.state.Guilds, e.state.LastSync = "", []Guild{}, ""
	e.state.Status = ""
	e.settle()
	e.log("info", "This computer is unlinked.")
	e.save()
	e.mu.Unlock()
	e.onChange()
	if token != "" {
		go func() { _, _ = call("POST", server+"/api/companion/unlink", token, map[string]string{}, nil) }()
	}
}

// Once runs a single round and returns its trouble, for the console program.
func (e *Engine) Once() error {
	e.round()
	s := e.State()
	if s.Status != "ok" {
		return errors.New(s.Message)
	}
	return nil
}

func (e *Engine) round() {
	e.mu.Lock()
	if e.cfg.WoW == "" || e.cfg.Token == "" {
		e.settle()
		e.mu.Unlock()
		e.onChange()
		return
	}
	cfg := e.cfg
	cfg.Acked = append([]string{}, e.cfg.Acked...)
	cfg.Errors = map[string]string{}
	for k, v := range e.cfg.Errors {
		cfg.Errors[k] = v
	}
	cfg.LootSent = map[string]LootTaken{}
	for k, v := range e.cfg.LootSent {
		cfg.LootSent[k] = v
	}
	cfg.LootRefused = map[string]LootRefusal{}
	for k, v := range e.cfg.LootRefused {
		cfg.LootRefused[k] = v
	}
	cfg.ActionMissed = map[string]int64{}
	for k, v := range e.cfg.ActionMissed {
		cfg.ActionMissed[k] = v
	}
	site := e.site
	// The first round, and one that follows trouble, fetches the site's text whatever the stamp says.
	p := plan{fetch: e.fetchNext || e.state.Status != "ok", stamp: e.stamp, noStamps: e.noStamps, partial: e.unreadRounds >= unreadTold, checked: e.checked}
	e.fetchNext = false
	e.mu.Unlock()
	// The round looks at the saved variables itself. When they are not at rest (the game wrote just now and may not be
	// done), it leaves them alone: the fast loop asks for a round once they have settled, and when that loop is held
	// up, the next round finds them at rest by its own look.
	p.looks = lookAt(cfg.WoW)
	e.mu.Lock()
	rest, _, changed := e.saved.see(p.looks, now())
	if changed {
		e.signAt = now() // the game wrote: the player is around
	}
	p.lively = e.lively(now())
	e.mu.Unlock()
	p.busy = !rest

	r, err := cycle(&cfg, &site, p)

	e.mu.Lock()
	// The player may have unlinked, changed folder or pointed the companion at another site while the round ran: then
	// what this round learned (the old site's loot answers too) is not kept.
	write := false // the engine's own settings are to be written when the round is done
	if e.cfg.Token == cfg.Token && e.cfg.WoW == cfg.WoW && e.cfg.Server == cfg.Server {
		e.cfg.Acked, e.cfg.Errors = cfg.Acked, cfg.Errors
		e.cfg.ReportHash = cfg.ReportHash
		e.cfg.LootSent, e.cfg.LootRefused = cfg.LootSent, cfg.LootRefused
		e.cfg.ActionMissed = cfg.ActionMissed
		e.site = site
		if r.fetched && site.at.After(e.checked) {
			e.checked = site.at
		}
		// The round's own stamp is from before its fetch. When the fast loop heard another one meanwhile, that one is
		// newer and stays.
		if r.stampAsked && e.stamp == p.stamp {
			e.stamp, e.noStamps = r.stamp, r.stamp == ""
		}
		// A stamp that keeps changing while the text stays the same costs a full fetch every few seconds. After
		// stampIdleMax of those in a row, each within stampIdleWithin of the one before, it is not trusted for
		// stampOffFor: a round every 30 seconds fetches the text, as on a site without stamps. A stamp may change more
		// often than this account's text does; changes further apart cost less than doing without the stamp.
		if r.fetched && r.stampMoved {
			switch {
			case !r.textSame:
				e.stampIdle = 0
			default:
				if now().Sub(e.stampIdleAt) > stampIdleWithin {
					e.stampIdle = 0
				}
				e.stampIdle, e.stampIdleAt = e.stampIdle+1, now()
				if e.stampIdle >= stampIdleMax {
					e.stampIdle, e.stampOff = 0, now().Add(stampOffFor)
					e.stamp, e.noStamps = "", true
					e.log("warn", "The site said five times in a row that something changed while nothing had. For ten minutes the companion checks every 30 seconds.")
				}
			}
		}
		if r.acted > 0 {
			e.log("ok", fmt.Sprintf("Sent %d change%s made in game to the site.", r.acted, map[bool]string{true: "", false: "s"}[r.acted == 1]))
		}
		for _, msg := range r.actionNotes {
			e.log("warn", msg)
		}
		// Trouble with the request as a whole is noted when it changes, not every round. A round that left the saved
		// variables alone says nothing about it.
		if !r.busy {
			if r.actionTrouble != "" && r.actionTrouble != e.actionsTrouble {
				e.log("warn", r.actionTrouble)
			}
			e.actionsTrouble = r.actionTrouble
		}
		// A file that cannot be read for a moment is nothing to tell. When it lasts, the player hears which account it
		// is, and the next rounds go on with the files that can be read (plan.partial).
		switch {
		case len(r.unread) > 0:
			e.unreadRounds++
			if said := unreadText(r.unread); e.unreadRounds >= unreadTold && said != e.unreadSaid {
				e.unreadSaid = said
				e.log("warn", said)
			}
		case !r.busy:
			e.unreadRounds, e.unreadSaid = 0, ""
		}
		if r.reported > 0 {
			e.log("ok", fmt.Sprintf("Sent %d character%s to the site.", r.reported, map[bool]string{true: "", false: "s"}[r.reported == 1]))
		}
		for _, msg := range r.reportNotes {
			e.log("warn", msg)
		}
		if r.looted > 0 {
			e.log("ok", fmt.Sprintf("Sent %d loot award%s to the site.", r.looted, map[bool]string{true: "", false: "s"}[r.looted == 1]))
		}
		// A refusal is noted when the site gives it (an unchanged refused award goes again once a day); trouble with the
		// whole request only when it changes.
		lootTrouble := ""
		for _, msg := range r.lootNotes {
			if strings.HasPrefix(msg, "The site did not take the loot awards") {
				lootTrouble = msg
				continue
			}
			e.log("warn", msg)
		}
		if !r.busy {
			if lootTrouble != "" && lootTrouble != e.lootTrouble {
				e.log("warn", lootTrouble)
			}
			e.lootTrouble = lootTrouble
		}
		before := e.state.Status + "|" + e.state.Message
		switch {
		case errors.Is(err, errUnlinked):
			e.cfg.Token = ""
			e.cfg.ReportHash = ""
			forgetLoot(&e.cfg)
			e.forgetSite()
			write = true
			e.state.User, e.state.Guilds = "", []Guild{}
			e.state.Status = ""
			e.settle()
			e.state.Message = "This computer was unlinked on the site. Link it again."
			e.log("warn", e.state.Message)
		case errors.Is(err, errNoAddon):
			e.state.Status = "noaddon"
			e.state.Message = "The ForeverLogged addon is not in your AddOns folder yet."
		case err != nil:
			e.state.Status, e.state.Message = "error", err.Error()
		default:
			// In sync, except for what is in a file that cannot be read: the window says so while it lasts.
			e.state.Status, e.state.Message = "ok", e.unreadSaid
			e.state.LastSync = now().Format(time.RFC3339)
			e.state.User, e.state.Guilds = r.user, r.guilds
			if r.sent > 0 {
				e.log("ok", fmt.Sprintf("Sent %d signup%s to the site.", r.sent, map[bool]string{true: "", false: "s"}[r.sent == 1]))
			}
			for _, msg := range r.refused {
				e.log("warn", "A signup was not saved: "+msg)
			}
			if r.changed {
				e.log("info", "Updated the addon. Type /reload in game to see it.")
			}
		}
		// The same trouble every round is logged once.
		if after := e.state.Status + "|" + e.state.Message; after != before && (e.state.Status == "error" || e.state.Status == "noaddon") {
			e.log("error", e.state.Message)
		}
	} else {
		// The round saved the settings it started with: write the current ones again.
		write = true
	}
	if write {
		e.save()
	}
	e.mu.Unlock()
	e.onChange()
}

// Stop ends Run: both loops finish what they are doing and stop.
func (e *Engine) Stop() {
	e.stopOnce.Do(func() { close(e.stop) })
}

// Run keeps syncing until Stop (or the end of the program): a round every Interval, and at once when something asks
// for one. Next to it runs the fast loop (tick in watch.go). Run returns when both have stopped.
func (e *Engine) Run() {
	fast := make(chan struct{})
	go func() {
		defer close(fast)
		for {
			select {
			case <-e.stop:
				return
			case <-time.After(WatchEvery):
			}
			e.tick(time.Now())
		}
	}()
	for {
		e.round()
		select {
		case <-e.stop:
			<-fast
			return
		case <-e.wake:
		case <-time.After(Interval):
		}
	}
}
