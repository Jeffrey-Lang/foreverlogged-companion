package core

import "time"

// The stamp (1.7.0). Fetching the site's whole text every 30 seconds is slow to notice a change and costly for the
// site. GET /api/companion/stamp answers {"stamp": "..."}: a short text that changes whenever something changes that is
// in this account's text. The fast loop asks it every MarksEvery and asks for a round when it is not the one the text
// was fetched with; a round fetches the text only then, and every FullEvery whatever the stamp says (cycle in core.go).
// A site that has no stamps yet answers 404: then every round fetches the text, as before 1.7.0, and the stamp is asked
// again after stampRetry.

// FullEvery is how often the site's whole text is fetched even when its stamp says nothing changed.
const FullEvery = 5 * time.Minute

// stampRetry is how long a site without stamps is left alone before it is asked again.
const stampRetry = 5 * time.Minute

// siteText is what the companion keeps of the site between rounds. It lives in memory: a restart fetches again.
type siteText struct {
	text  string    // the site's text as it was fetched last, "" before the first fetch
	stamp string    // the site's stamp right before that fetch, "" when it gave none
	at    time.Time // when it was fetched
}

// getStamp asks the site for its stamp. It returns the stamp ("" when the site gave none) and the HTTP status (0 when
// the site could not be reached).
func getStamp(server, token string) (string, int) {
	var res struct{ Stamp string }
	status, err := call("GET", server+"/api/companion/stamp", token, nil, &res)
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
	e.site, e.stamp, e.noStamps = siteText{}, "", false
}

// stampTick asks the site's stamp once and asks for a round when it is not the one the text was fetched with. It runs
// on the fast loop. One round is asked per change: when its fetch fails, the next round tries again by itself. After
// backoffAfter asks without an answer it waits backoffFor.
func (e *Engine) stampTick(now time.Time) {
	e.mu.Lock()
	wow, server, token := e.cfg.WoW, e.cfg.Server, e.cfg.Token
	e.mu.Unlock()
	if wow == "" || token == "" {
		return
	}
	link := server + "|" + token
	if link != e.stampFor {
		// Another link: start over.
		e.stampFor, e.stampNext, e.stampFailures, e.stampPoked = link, time.Time{}, 0, ""
	}
	if now.Before(e.stampNext) {
		return
	}
	stamp, status := getStamp(server, token)
	switch {
	case status == 404:
		e.stampNext, e.stampFailures = now.Add(stampRetry), 0
	case stamp == "":
		e.stampFailures++
		if e.stampFailures >= backoffAfter {
			e.stampNext, e.stampFailures = now.Add(backoffFor), 0
		}
	default:
		e.stampFailures = 0
	}
	wake := false
	e.mu.Lock()
	if e.cfg.Server+"|"+e.cfg.Token == link {
		e.stamp, e.noStamps = stamp, status == 404
		switch {
		case stamp == "":
		case stamp != e.site.stamp:
			// Remembered with the text's own stamp, so a stamp that comes back later is asked a round for again.
			if ask := stamp + "\x00" + e.site.stamp; ask != e.stampPoked {
				e.stampPoked, wake = ask, true
			}
		case e.state.Status == "ok":
			// Nothing changed on the site: still in sync.
			e.state.LastSync = now.Format(time.RFC3339)
		}
	}
	e.mu.Unlock()
	if wake {
		e.poke()
	}
}
