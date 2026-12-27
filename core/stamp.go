package core

import "time"

// The stamp (1.7.0). Fetching the site's whole text every 30 seconds is slow to notice a change and costly for the
// site. GET /api/companion/stamp answers {"stamp": "..."}: a short text that changes whenever something changes that is
// in this account's text. The fast loop asks it (every MarksEvery while the player plays or is around, else every stampQuiet)
// and asks for a round when it is not the one the text was fetched with; a round fetches the text only then, and every
// FullEvery whatever the stamp says (cycle in core.go).
//
// Without a stamp the companion does what it did before 1.7.0: every round fetches the text. That is so on a site
// that has no stamps yet (404: the stamp is asked again after stampRetry), when the ask fails (it is asked again
// after stampWaits: ever longer, until the first answer), and when the stamp kept changing while the text stayed the
// same (stampIdleMax times in a row, each within stampIdleWithin of the one before: it is not asked for stampOffFor).
// A round does not ask the stamp then: the site is not asked more often than before.

// FullEvery is how often the site's whole text is fetched even when its stamp says nothing changed.
const FullEvery = 5 * time.Minute

// stampRetry is how long a site without stamps is left alone before it is asked again.
const stampRetry = 5 * time.Minute

// stampWaits is how long the stamp is left alone after the first, the second and every later ask in a row that failed.
var stampWaits = []time.Duration{time.Minute, 2 * time.Minute, 5 * time.Minute}

// A stamp may change more often than the text does: with every change in the player's guild, say. A change that
// brings the same text costs a fetch, which is still cheaper than doing without the stamp (a fetch every Interval) as
// long as such changes are further apart than that. So only a change within stampIdleWithin of the one before counts:
// after stampIdleMax of those in a row the stamp is not trusted for stampOffFor.
const (
	stampIdleMax    = 5
	stampIdleWithin = 30 * time.Second
	stampOffFor     = 10 * time.Minute
)

// The stamp is asked every MarksEvery only while the game runs (game.go) or there is a sign of the game or the
// player, and for livelyFor after the last sign: the start, the game writing its saved variables or its chat log, and
// Sync now or a click in the window. Otherwise it is asked every stampQuiet. A change on the site is no sign: it says
// nothing about this player, and the prices are refreshed every hour for everybody.
const (
	livelyFor  = 15 * time.Minute
	stampQuiet = 60 * time.Second
)

// lively tells whether somebody plays or is around at that moment: the game runs, or the last sign of the game or the
// player is less than livelyFor ago. It decides how often the stamp is asked, and how fresh the moment of the last
// check is kept in the data file (cycle in core.go). Call with the lock held.
func (e *Engine) lively(at time.Time) bool {
	return e.gameRuns || at.Sub(e.signAt) < livelyFor
}

// stampTimeout is how long the site may take to answer its stamp: much shorter than for the other requests, because
// the fast loop, which also looks at the saved variables, waits for it.
var stampTimeout = 10 * time.Second

// siteText is what the companion keeps of the site between rounds. It lives in memory: a restart fetches again.
type siteText struct {
	text  string    // the site's text as it was fetched last, "" before the first fetch
	stamp string    // the site's stamp right before that fetch, "" when it gave none
	at    time.Time // when it was fetched
}

// getStamp asks the site for its stamp. It returns the stamp ("" when the site gave none) and the HTTP status (0 when
// the site could not be reached, or took longer than stampTimeout).
func getStamp(server, token string) (string, int) {
	var res struct{ Stamp string }
	status, err := callWithin(stampTimeout, "GET", server+"/api/companion/stamp", token, nil, &res)
	if err != nil {
		return "", 0
	}
	if status != 200 {
		return "", status
	}
	return res.Stamp, status
}

// forgetSite drops what the companion remembers of the site, for another account or site. Call with the lock held.
func (e *Engine) forgetSite() {
	e.site, e.stamp, e.noStamps, e.checked = siteText{}, "", false, time.Time{}
	e.stampIdle, e.stampIdleAt, e.stampOff = 0, time.Time{}, time.Time{}
}

// stampTick asks the site's stamp and asks for a round when it is not the one the text was fetched with. It runs on
// the fast loop, every MarksEvery, and asks that often only while the game runs or there is a sign of the game or the
// player; else every stampQuiet. One round is asked per change: when its fetch fails, the next round tries again by
// itself.
func (e *Engine) stampTick(now time.Time) {
	e.mu.Lock()
	wow, server, token := e.cfg.WoW, e.cfg.Server, e.cfg.Token
	off := now.Before(e.stampOff)
	lively := e.lively(now)
	e.mu.Unlock()
	if wow == "" || token == "" || off {
		return
	}
	link := server + "|" + token
	if link != e.stampFor {
		// Another link: start over.
		e.stampFor, e.stampNext, e.stampFailures, e.stampPoked, e.stampAskedAt = link, time.Time{}, 0, "", time.Time{}
	}
	if now.Before(e.stampNext) || (!lively && now.Sub(e.stampAskedAt) < stampQuiet) {
		return
	}
	e.stampAskedAt = now
	stamp, status := getStamp(server, token)
	switch {
	case status == 404:
		e.stampNext, e.stampFailures = now.Add(stampRetry), 0
	case stamp == "":
		wait := stampWaits[len(stampWaits)-1]
		if e.stampFailures < len(stampWaits) {
			wait = stampWaits[e.stampFailures]
		}
		e.stampNext = now.Add(wait)
		e.stampFailures++
	default:
		e.stampFailures = 0
	}
	wake := false
	e.mu.Lock()
	if e.cfg.Server+"|"+e.cfg.Token == link {
		e.stamp, e.noStamps = stamp, stamp == ""
		switch {
		case stamp == "":
		case stamp != e.site.stamp:
			// Remembered with the text's own stamp, so a stamp that comes back later is asked a round for again.
			if ask := stamp + "\x00" + e.site.stamp; ask != e.stampPoked {
				e.stampPoked, wake = ask, true
			}
		case e.state.Status == "ok":
			// Nothing changed on the site: still in sync, and checked just now.
			e.state.LastSync = now.Format(time.RFC3339)
			e.checked = now
		}
	}
	e.mu.Unlock()
	e.onChange() // "Last synced" moved on, or the stamp went away
	if wake {
		e.poke()
	}
}
