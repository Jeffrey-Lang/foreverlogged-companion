package core

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Real pulls, part two: the marks the addon saved in ForeverLoggedMarks ("<id>^<character>^<at>^<cancelled 0|1>", split
// by ~), which the game writes at /reload and logout, and sending both kinds to the site (POST /api/companion/marks).
// The site knows a copy it already has (the same path at the same time, or the other path's copy of the same press
// within 10 seconds), so sending one again is harmless.

// MarksEvery is how often the companion looks for real pulls and BIS places and asks the site's stamp (tick in
// watch.go).
const MarksEvery = 5 * time.Second

// maxMarks is how many real pulls go in one request (the site takes at most 20).
const maxMarks = 20

type savedMark struct {
	ID        string
	Character string
	At        time.Time
	Cancelled bool
}

var marksPattern = regexp.MustCompile(`ForeverLoggedMarks = "((?:[^"\\]|\\.)*)"`)

func savedFiles(wow string) []string {
	files, _ := filepath.Glob(filepath.Join(wow, "WTF", "Account", "*", "SavedVariables", "ForeverLogged.lua"))
	return files
}

// readSavedMarks collects the real pulls the addon saved, from every account's saved variables.
func readSavedMarks(wow string) []savedMark {
	var out []savedMark
	for _, file := range savedFiles(wow) {
		b, err := os.ReadFile(file)
		if err != nil {
			continue
		}
		m := marksPattern.FindSubmatch(b)
		if m == nil {
			continue
		}
		for _, raw := range strings.Split(unescape.Replace(string(m[1])), "~") {
			f := strings.Split(raw, "^")
			if len(f) < 4 || f[0] == "" || f[1] == "" {
				continue
			}
			at, err := strconv.ParseInt(f[2], 10, 64)
			if err != nil || at <= 0 {
				continue
			}
			out = append(out, savedMark{ID: f[0], Character: f[1], At: time.Unix(at, 0), Cancelled: f[3] == "1"})
		}
	}
	return out
}

// markOut is one real pull as the site takes it (src/lib/marks.ts on the site).
type markOut struct {
	Character string `json:"character"`
	At        int64  `json:"at"`
	Kind      string `json:"kind"`
	Cancelled bool   `json:"cancelled"`
	Source    string `json:"source"`
}

// markResult is the site's answer for one real pull: taken (Status), refused (Error, final), or Retry: the site could
// not store it now, so it goes again.
type markResult struct {
	OK     bool   `json:"ok"`
	Status string `json:"status"`
	Error  string `json:"error"`
	Retry  bool   `json:"retry"`
}

// postMarks sends real pulls to the site and returns its answer per mark, in order, and the HTTP status (0 when the
// site could not be reached). An error when the site did not answer as expected (errUnlinked on 401): the caller
// decides from the status what to do with the marks.
func postMarks(server, token string, marks []markOut) ([]markResult, int, error) {
	var res struct {
		Results []markResult `json:"results"`
	}
	status, err := call("POST", server+"/api/companion/marks", token, map[string]any{"entries": marks}, &res)
	if err != nil {
		return nil, 0, err
	}
	if status == 401 {
		return nil, status, errUnlinked
	}
	if status != 200 || len(res.Results) != len(marks) {
		return nil, status, fmt.Errorf("the site answered %d", status)
	}
	return res.Results, status, nil
}

// giveUpAfter is how long a real pull the site keeps asking to send again is tried.
const giveUpAfter = time.Hour

// After backoffAfter failed requests in a row the companion waits backoffFor before it tries again.
const (
	backoffAfter = 3
	backoffFor   = 60 * time.Second
)

// markLabel names a real pull in the log: its time, with the date when it is not from today.
func markLabel(atMs int64, cancelled bool, now time.Time) string {
	label := "Real pull "
	if cancelled {
		label = "Cancelled real pull "
	}
	at := time.UnixMilli(atMs).In(now.Location())
	if at.Year() == now.Year() && at.YearDay() == now.YearDay() {
		return label + at.Format("15:04")
	}
	return label + at.Format("2 Jan 15:04")
}

// queuedMark is a real pull waiting to be sent.
type queuedMark struct {
	out   markOut
	key   string    // a saved mark: its id and state, so it goes once per session; "" for one from the chat log
	told  bool      // the "not sent yet" line is in the log already
	first time.Time // when it was queued
}

// officerCharacters lists the player's characters in the guilds where they are owner or officer: only those can mark
// real pulls on the site.
func officerCharacters(guilds []Guild) []string {
	var out []string
	for _, g := range guilds {
		if g.Role == "owner" || g.Role == "officer" {
			out = append(out, g.Characters...)
		}
	}
	return out
}

// savedChanged tells whether a saved variables file changed since the last look (the first look: yes, when there is one).
func (e *Engine) savedChanged(wow string) bool {
	changed := false
	for _, f := range savedFiles(wow) {
		st, err := os.Stat(f)
		if err != nil {
			continue
		}
		if !e.savedSeen[f].Equal(st.ModTime()) {
			e.savedSeen[f] = st.ModTime()
			changed = true
		}
	}
	return changed
}

func (e *Engine) isQueued(key string) bool {
	for _, q := range e.markQueue {
		if q.key == key {
			return true
		}
	}
	return false
}

// marksTick looks once for new real pulls, in the chat log and in the saved marks, and sends what it found. It runs on
// its own goroutine (Run); the chat log position, the queue and what was sent are only touched there.
func (e *Engine) marksTick(now time.Time) {
	e.mu.Lock()
	wow, server, token := e.cfg.WoW, e.cfg.Server, e.cfg.Token
	mine := officerCharacters(e.state.Guilds)
	e.mu.Unlock()
	if wow == "" || token == "" {
		return
	}
	if link := server + "|" + token; link != e.marksFor {
		// Another link: start over.
		e.marksFor = link
		e.chat = chatTail{}
		e.markQueue = nil
		e.marksTrouble = ""
		e.marksFailures = 0
		e.marksNext = time.Time{}
		e.markSent = map[string]bool{}
		e.savedSeen = map[string]time.Time{}
	}
	if len(mine) == 0 {
		return // the first sync has not told which characters can mark real pulls yet
	}
	path := filepath.Join(wow, "Logs", "WoWChatLog.txt")
	if e.chat.path != path {
		e.chat = chatTail{path: path}
	}
	for _, m := range e.chat.next(now) {
		c := ownCharacter(m.Sender, mine)
		if c == "" {
			continue
		}
		kind := "mark"
		if m.Cancel {
			kind = "cancel"
		}
		e.markQueue = append(e.markQueue, queuedMark{first: now, out: markOut{Character: c, At: m.At.UnixMilli(), Kind: kind, Source: "chat"}})
	}
	if e.savedChanged(wow) {
		for _, s := range readSavedMarks(wow) {
			key := s.ID + "^" + strconv.FormatBool(s.Cancelled)
			if e.markSent[key] || e.isQueued(key) {
				continue
			}
			name := strings.TrimSpace(s.Character)
			if name == "" || len(name) > 60 {
				e.markSent[key] = true
				continue
			}
			c := ownCharacter(name, mine)
			if c == "" {
				e.markSent[key] = true
				e.mu.Lock()
				e.log("warn", markLabel(s.At.UnixMilli(), s.Cancelled, now)+" by "+name+" not sent: not one of your characters in a guild where you are owner or officer on the site.")
				e.mu.Unlock()
				e.onChange()
				continue
			}
			e.markQueue = append(e.markQueue, queuedMark{first: now, key: key, out: markOut{Character: c, At: s.At.UnixMilli(), Kind: "mark", Cancelled: s.Cancelled, Source: "saved"}})
		}
	}
	if len(e.markQueue) == 0 || now.Before(e.marksNext) {
		return // nothing to send, or backing off after failures (the chat log was still read)
	}
	batch := e.markQueue
	if len(batch) > maxMarks {
		batch = batch[:maxMarks]
	}
	outs := make([]markOut, len(batch))
	for i, q := range batch {
		outs[i] = q.out
	}
	results, status, err := postMarks(server, token, outs)
	if err != nil {
		if errors.Is(err, errUnlinked) {
			return // the queue stays; the round handles unlinking
		}
		e.marksFailures++
		if e.marksFailures >= backoffAfter {
			e.marksNext = now.Add(backoffFor)
			e.marksFailures = 0
		}
		e.mu.Lock()
		if status == 400 || status == 413 {
			for _, q := range batch {
				if q.key != "" {
					e.markSent[q.key] = true
				}
			}
			e.markQueue = e.markQueue[len(batch):]
			plural := "s"
			if len(batch) == 1 {
				plural = ""
			}
			e.log("warn", fmt.Sprintf("Dropped %d real pull%s the site could not read (it answered %d).", len(batch), plural, status))
		} else {
			msg := "Real pulls are waiting: the site could not be reached."
			if status != 0 {
				msg = fmt.Sprintf("Real pulls are waiting: the site answered %d.", status)
			}
			if msg != e.marksTrouble {
				e.marksTrouble = msg
				e.log("warn", msg)
			}
		}
		e.mu.Unlock()
		e.onChange()
		return
	}
	e.marksTrouble = ""
	e.marksFailures = 0
	e.marksNext = time.Time{}
	e.markQueue = e.markQueue[len(batch):]
	var again []queuedMark // the site could not store these now: they go first next time
	e.mu.Lock()
	for i, r := range results {
		q := batch[i]
		label := markLabel(q.out.At, q.out.Kind == "cancel" || q.out.Cancelled, now)
		if r.Retry {
			if now.Sub(q.first) > giveUpAfter {
				if q.key != "" {
					e.markSent[q.key] = true
				}
				e.log("warn", label+" given up: the site could not store it for an hour.")
				continue
			}
			if !q.told {
				e.log("warn", label+" not sent yet: "+r.Error+" Trying again.")
				q.told = true
			}
			again = append(again, q)
			continue
		}
		if q.key != "" {
			e.markSent[q.key] = true
		}
		switch {
		case !r.OK:
			e.log("warn", label+" not accepted: "+r.Error)
		case r.Status == "new" || r.Status == "cancelled":
			e.log("ok", label+" sent.")
		}
	}
	e.mu.Unlock()
	e.markQueue = append(again, e.markQueue...)
	e.onChange()
}
