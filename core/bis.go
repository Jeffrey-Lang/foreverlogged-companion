package core

import (
	"errors"
	"fmt"
	"net"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// BIS places set in game: the addon saves them in ForeverLoggedBis ("<item id>^<spec>^<place 0-5>^<time in seconds>^
// <name>^<quality>", lines split by ~, place 0 removes one) until the sync brings them back, and the companion sends
// them to the site (POST /api/companion/bis), once per session per line. Only the site admin's account may set them:
// a 403 is logged once and nothing more is sent on this link until it changes or the companion restarts.

var bisPattern = regexp.MustCompile(`ForeverLoggedBis = "((?:[^"\\]|\\.)*)"`)
var bisSpec = regexp.MustCompile(`^[a-z_]{3,40}$`)

// maxBis is how many BIS places go in one request (the site takes at most 200); maxBisName is how long a name may be.
const (
	maxBis     = 200
	maxBisName = 120
)

// bisOut is one BIS place as the site takes it. At is in milliseconds.
type bisOut struct {
	ItemID  int    `json:"itemId"`
	Spec    string `json:"spec"`
	Place   int    `json:"place"`
	At      int64  `json:"at"`
	Name    string `json:"name"`
	Quality *int   `json:"quality"`
}

// key is what makes a line the same line: it goes once per session.
func (b bisOut) key() string { return fmt.Sprintf("%d^%s^%d^%d", b.ItemID, b.Spec, b.Place, b.At) }

// cutRunes cuts s to at most n characters (not bytes).
func cutRunes(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n])
}

// readSavedBis collects the BIS places the addon saved, from every account's saved variables. A line the site could
// not take (not a number, a place outside 0-5, a spec of the wrong shape) is skipped.
func readSavedBis(wow string) []bisOut {
	var out []bisOut
	for _, file := range savedFiles(wow) {
		data, err := os.ReadFile(file)
		if err != nil {
			continue
		}
		m := bisPattern.FindSubmatch(data)
		if m == nil {
			continue
		}
		for _, raw := range strings.Split(unescape.Replace(string(m[1])), "~") {
			f := strings.Split(raw, "^")
			if len(f) < 4 {
				continue
			}
			id, err1 := strconv.Atoi(f[0])
			place, err2 := strconv.Atoi(f[2])
			at, err3 := strconv.ParseInt(f[3], 10, 64)
			if err1 != nil || err2 != nil || err3 != nil || id <= 0 || id > 2147483647 || place < 0 || place > 5 || at <= 0 || at > 1<<50 || !bisSpec.MatchString(f[1]) {
				continue
			}
			b := bisOut{ItemID: id, Spec: f[1], Place: place, At: at * 1000}
			if len(f) > 4 {
				b.Name = cutRunes(strings.TrimSpace(f[4]), maxBisName)
			}
			if len(f) > 5 {
				if q, err := strconv.Atoi(strings.TrimSpace(f[5])); err == nil && q >= 0 && q <= 8 {
					b.Quality = &q
				}
			}
			out = append(out, b)
		}
	}
	return out
}

// bisResult is the site's answer for one BIS place: taken (OK), refused (Error, final), or Retry: try again later.
type bisResult struct {
	OK    bool   `json:"ok"`
	Error string `json:"error"`
	Retry bool   `json:"retry"`
	// Status is "set", "removed" or "older" (the site already had a newer change) for a taken place.
	Status string `json:"status"`
}

// postBis sends BIS places and returns the site's answer per place, in order, and the HTTP status (0 when the site
// could not be reached). A 403 with the site's JSON error is no error: the status says it. Anything else but a complete 200 is an error (errUnlinked
// on 401); the caller decides from the status.
func postBis(server, token string, entries []bisOut) ([]bisResult, int, error) {
	var res struct {
		Results []bisResult `json:"results"`
		Error   string      `json:"error"`
	}
	status, err := call("POST", server+"/api/companion/bis", token, map[string]any{"entries": entries}, &res)
	if err != nil {
		return nil, status, err
	}
	switch {
	case status == 401:
		return nil, status, errUnlinked
	case status == 403 && res.Error != "":
		return nil, status, nil // the site's own answer: this account may not set BIS places (a proxy's 403 has no such body)
	case status != 200 || len(res.Results) != len(entries):
		return nil, status, fmt.Errorf("the site answered %d", status)
	}
	return res.Results, status, nil
}

// queuedBis is a BIS place waiting to be sent.
type queuedBis struct {
	out   bisOut
	key   string
	told  bool      // the "not sent yet" line is in the log already
	first time.Time // when it was queued
}

func bisLabel(b bisOut) string {
	what := "item " + strconv.Itoa(b.ItemID)
	if b.Name != "" {
		what = b.Name
	}
	if b.Place == 0 {
		return fmt.Sprintf("BIS place removal of %s (%s)", what, b.Spec)
	}
	return fmt.Sprintf("BIS place %d, %s (%s)", b.Place, what, b.Spec)
}

// bisChanged tells whether a saved variables file changed since the last look (the first look: yes, when there is one).
// It keeps its own memory, apart from the real pulls', so neither eats the other's change.
func (e *Engine) bisChanged(wow string) bool {
	changed := false
	for _, f := range savedFiles(wow) {
		st, err := os.Stat(f)
		if err != nil {
			continue
		}
		if !e.bisSeen[f].Equal(st.ModTime()) {
			e.bisSeen[f] = st.ModTime()
			changed = true
		}
	}
	return changed
}

// bisTick looks once for new BIS places in the saved variables and sends what it found. It runs on the goroutine Run
// starts, which owns the queue and what was sent.
func (e *Engine) bisTick(now time.Time) {
	e.mu.Lock()
	wow, server, token := e.cfg.WoW, e.cfg.Server, e.cfg.Token
	e.mu.Unlock()
	if wow == "" || token == "" {
		return
	}
	if link := server + "|" + token; link != e.bisFor {
		e.bisFor = link
		e.bisQueue = nil
		e.bisSent = map[string]bool{}
		e.bisSeen = map[string]time.Time{}
		e.bisRefused = false
		e.bisTrouble = ""
		e.bisFailures = 0
		e.bisNext = time.Time{}
		e.bisSize = maxBis
	}
	if e.bisRefused {
		return
	}
	if e.bisChanged(wow) {
		queued := make(map[string]bool, len(e.bisQueue))
		for _, q := range e.bisQueue {
			queued[q.key] = true
		}
		for _, b := range readSavedBis(wow) {
			key := b.key()
			if e.bisSent[key] || queued[key] {
				continue
			}
			queued[key] = true
			e.bisQueue = append(e.bisQueue, queuedBis{first: now, out: b, key: key})
		}
	}
	if len(e.bisQueue) == 0 || now.Before(e.bisNext) {
		return
	}
	n := len(e.bisQueue)
	if n > e.bisSize {
		n = e.bisSize
	}
	batch := e.bisQueue[:n]
	outs := make([]bisOut, n)
	for i, q := range batch {
		outs[i] = q.out
	}
	results, status, err := postBis(server, token, outs)
	if err == nil && status == 403 {
		e.mu.Lock()
		for _, q := range e.bisQueue {
			e.bisSent[q.key] = true
		}
		e.bisQueue = nil
		e.bisRefused = true
		e.log("warn", "BIS places: only the site admin sets them.")
		e.mu.Unlock()
		e.onChange()
		return
	}
	if err != nil {
		if errors.Is(err, errUnlinked) {
			return // the queue stays; the round handles unlinking
		}
		e.mu.Lock()
		defer func() { e.mu.Unlock(); e.onChange() }()
		var netErr net.Error
		timedOut := errors.As(err, &netErr) && netErr.Timeout()
		switch {
		case (status == 413 || timedOut) && n > 1:
			e.bisSize = (n + 1) / 2 // too much at once (or too slow): halve it, nothing is lost
			return
		case status == 413 || status == 400:
			defer func() {
				if len(e.bisQueue) == 0 {
					e.bisSize = maxBis
				}
			}()
			for _, q := range batch {
				e.bisSent[q.key] = true
			}
			e.bisQueue = e.bisQueue[n:]
			if status == 413 {
				e.log("warn", bisLabel(batch[0].out)+" not sent: the site finds it too much.")
			} else {
				e.log("warn", fmt.Sprintf("Dropped %d BIS place(s) the site could not read (it answered 400).", n))
			}
			return
		}
		e.bisFailures++
		if e.bisFailures >= backoffAfter {
			e.bisNext = now.Add(backoffFor)
			e.bisFailures = 0
		}
		msg := "BIS places are waiting: the site could not be reached."
		if status != 0 {
			msg = fmt.Sprintf("BIS places are waiting: the site answered %d.", status)
		}
		if msg != e.bisTrouble {
			e.bisTrouble = msg
			e.log("warn", msg)
		}
		return
	}
	e.bisTrouble = ""
	e.bisFailures = 0
	e.bisNext = time.Time{}
	e.bisQueue = e.bisQueue[n:]
	var again []queuedBis // the site could not store these now: they go first next time
	taken, older, told, gaveUp, refused := 0, 0, 0, 0, 0
	firstRetry, firstRefusal := "", ""
	e.mu.Lock()
	for i, r := range results {
		q := batch[i]
		if r.Retry {
			if now.Sub(q.first) > giveUpAfter {
				e.bisSent[q.key] = true
				gaveUp++
				continue
			}
			if !q.told {
				told++
				if firstRetry == "" {
					firstRetry = r.Error
				}
				q.told = true
			}
			again = append(again, q)
			continue
		}
		e.bisSent[q.key] = true
		if r.OK {
			if r.Status == "older" {
				older++
			} else {
				taken++
			}
		} else {
			refused++
			if firstRefusal == "" {
				firstRefusal = r.Error
			}
		}
	}
	// One line per kind and batch: a long list must not push everything else out of the log.
	if taken > 0 {
		e.log("ok", fmt.Sprintf("BIS places: %d sent.", taken))
	}
	if older > 0 {
		e.log("ok", fmt.Sprintf("BIS places: %d not changed: the site has a newer change.", older))
	}
	if refused > 0 {
		e.log("warn", fmt.Sprintf("BIS places: %d not accepted: %s", refused, firstRefusal))
	}
	if told > 0 {
		e.log("warn", fmt.Sprintf("BIS places: %d not sent yet: %s Trying again.", told, firstRetry))
	}
	if gaveUp > 0 {
		e.log("warn", fmt.Sprintf("BIS places: %d given up after an hour.", gaveUp))
	}
	e.mu.Unlock()
	e.bisQueue = append(again, e.bisQueue...)
	if len(e.bisQueue) == 0 {
		e.bisSize = maxBis
	}
	e.onChange()
}
