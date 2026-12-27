package core

import "time"

// The stamp (1.7.0). Fetching the site's whole text every round is slow to notice a change and costly for the site.
// GET /api/companion/stamp answers {"stamp": "..."}: a short text that changes whenever something changes that is in
// this account's text. A round fetches the text only when the stamp is not the one the text was fetched with, and
// every FullEvery whatever the stamp says (cycle in core.go). A site that has no stamps yet answers 404: then every
// round fetches the text, as before 1.7.0.

// FullEvery is how often the site's whole text is fetched even when its stamp says nothing changed.
const FullEvery = 5 * time.Minute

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
