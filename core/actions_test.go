package core

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestReadActions(t *testing.T) {
	wow := t.TempDir()
	writeSaved(t, wow, "A", actionsFile(
		signup("a6b2f1c003fa"),
		`a6b2f1c1aa10^account.name^1798300060^Tam \"the Tank\" \\ co`, // the game escapes quotes and backslashes
		"a6b2f1c2bb20^event.cancel^1798300120^7f3c0b52-91aa-4c0e-8c57-0f6d5c1e2a11",
		"a6b2f1c3cc30^account.nights^1798300180^ashen-vale^", // an empty field: every night is fine
		"a6b2f1c4dd40^later.kind^1798300240",                 // no fields at all, and a kind this companion does not know
		"broken",                                             // an id, and no kind or time
		"^signup^1798300000^Bronwyn",                         // no id
		"a6b2f1c5ee50^^1798300000^Bronwyn",                   // no kind
		"a6b2f1c9cc90^sign up^1798300000^Bronwyn",            // a kind that is not a word
		"a6b2f1c6ff60^signup^soon^Bronwyn",                   // the time is not a number
		"a6b2f1cabb00^signup^99999999999999999999^Bronwyn",   // nor is this one: far too big
		`a\"6^signup^1798300000^Bronwyn`,                     // an id that would break the data file
		"a6b2f1c7aa70^account.name^1798300000^"+strings.Repeat("x", maxActionBytes),
		"a6b2f1c003fa^signup^1798300999^Bronwyn^"+raidID+"^absent^^", // the same id again
	))
	writeSaved(t, wow, "B", "ForeverLoggedDB = {\r\n}\r\n") // an account that never opened the window
	writeSaved(t, wow, "C", actionsFile("a6b2f1c8bb80^account.remind^1798300300^ashen-vale^0"))
	want := []action{
		{ID: "a6b2f1c003fa", Kind: "signup", At: 1798300000, Fields: []string{"Bronwyn", raidID, "going", "", "15 min late"}},
		{ID: "a6b2f1c1aa10", Kind: "account.name", At: 1798300060, Fields: []string{`Tam "the Tank" \ co`}},
		{ID: "a6b2f1c2bb20", Kind: "event.cancel", At: 1798300120, Fields: []string{"7f3c0b52-91aa-4c0e-8c57-0f6d5c1e2a11"}},
		{ID: "a6b2f1c3cc30", Kind: "account.nights", At: 1798300180, Fields: []string{"ashen-vale", ""}},
		{ID: "a6b2f1c4dd40", Kind: "later.kind", At: 1798300240, Fields: []string{}},
		{ID: "a6b2f1c8bb80", Kind: "account.remind", At: 1798300300, Fields: []string{"ashen-vale", "0"}},
	}
	got, unread := readActions(savedOf(wow))
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("readActions =\n%+v\nwant\n%+v", got, want)
	}
	// With an id the companion can answer the addon. Without one the line is skipped: so are the line without an id,
	// the one whose id is not a word, and the second line with an id seen before.
	wantUnread := []string{"broken", "a6b2f1c5ee50", "a6b2f1c9cc90", "a6b2f1c6ff60", "a6b2f1cabb00", "a6b2f1c7aa70"}
	if !reflect.DeepEqual(unread, wantUnread) {
		t.Fatalf("unread = %q, want %q", unread, wantUnread)
	}
	writeSaved(t, wow, "A", actionsFile())
	writeSaved(t, wow, "C", "ForeverLoggedOutbox = \"\"\r\n")
	if got, unread := readActions(savedOf(wow)); len(got) != 0 || len(unread) != 0 {
		t.Errorf("nothing saved: %+v, %q", got, unread)
	}
	if got, unread := readActions(savedOf(t.TempDir())); len(got) != 0 || len(unread) != 0 {
		t.Errorf("an empty folder: %+v, %q", got, unread)
	}
}

func TestSendActions(t *testing.T) {
	s := newFakeSite(t)
	s.refuse["a2"] = "That raid has\nalready started."
	c := Config{Server: s.URL, Token: "flc_x"}
	todo := []action{
		{ID: "a1", Kind: "signup", At: 1798300000, Fields: []string{"Bronwyn", raidID, "going", "", "15 min late"}},
		{ID: "a2", Kind: "event.cancel", At: 1798300060, Fields: []string{raidID}},
		{ID: "a3", Kind: "later.kind", At: 1798300120, Fields: []string{}},
	}
	done, notes, trouble, err := sendActions(&c, todo)
	if err != nil || trouble != "" || done != 2 || len(notes) != 1 || notes[0] != "A raid cancellation was not saved: That raid has already started." {
		t.Fatalf("sendActions = %d, %q, %q, %v", done, notes, trouble, err)
	}
	// The request is the contract's: an id, a kind, the time as a number and the fields as a list, also an empty one.
	want := `{"entries":[` +
		`{"id":"a1","kind":"signup","at":1798300000,"fields":["Bronwyn","` + raidID + `","going","","15 min late"]},` +
		`{"id":"a2","kind":"event.cancel","at":1798300060,"fields":["` + raidID + `"]},` +
		`{"id":"a3","kind":"later.kind","at":1798300120,"fields":[]}]}`
	if got := s.body(actionsPath, 0); got != want {
		t.Fatalf("posted\n%s\nwant\n%s", got, want)
	}
	// Every answered id goes to the acks, and the refusal's reason, on one line, to the errors.
	if fmt.Sprint(c.Acked) != "[a1 a2 a3]" || len(c.Errors) != 1 || c.Errors["a2"] != "That raid has already started." {
		t.Fatalf("acked %v, errors %v", c.Acked, c.Errors)
	}
	// At most 50 go in one request, the first ones.
	var many []action
	for i := 1; i <= 120; i++ {
		many = append(many, action{ID: fmt.Sprintf("b%03d", i), Kind: "account.lead", At: 1798300000, Fields: []string{"ashen-vale"}})
	}
	c = Config{Server: s.URL, Token: "flc_x"}
	if done, _, _, err := sendActions(&c, many); err != nil || done != 50 || len(c.Acked) != 50 {
		t.Fatalf("a long list: %d done, %d acked, %v", done, len(c.Acked), err)
	}
	if ids := idsIn(s.body(actionsPath, 1)); len(ids) != 50 || ids[0] != "b001" || ids[49] != "b050" {
		t.Fatalf("a long list: posted %v", ids)
	}
}

func TestSendActionsTrouble(t *testing.T) {
	setClock(t, stampNow)
	todo := []action{{ID: "a1", Kind: "signup", At: 1798300000, Fields: []string{}}}
	s := newFakeSite(t)
	c := Config{Server: s.URL, Token: "flc_x"}
	// A site that does not have the route yet: the actions wait.
	s.status[actionsPath] = 404
	if n, notes, trouble, err := sendActions(&c, todo); n != 0 || notes != nil || err != nil || trouble != "Changes made in game are waiting: this site cannot take them yet." {
		t.Fatalf("404: %d, %q, %q, %v", n, notes, trouble, err)
	}
	s.set(func() { s.status[actionsPath] = 503 })
	if _, _, trouble, err := sendActions(&c, todo); err != nil || trouble != "Changes made in game are waiting: the site answered 503." {
		t.Fatalf("503: %q, %v", trouble, err)
	}
	s.set(func() { s.status[actionsPath] = 401 })
	if _, _, _, err := sendActions(&c, todo); !errors.Is(err, errUnlinked) {
		t.Fatalf("401: err = %v, want errUnlinked", err)
	}
	// An answer that is not the site's (a proxy's page), or one for other ids only.
	s.set(func() { delete(s.status, actionsPath); s.raw[actionsPath] = `<html>Sign in to the hotel wifi</html>` })
	if _, _, trouble, err := sendActions(&c, todo); err != nil || trouble != "Changes made in game are waiting: the site's answer could not be read." {
		t.Fatalf("unreadable: %q, %v", trouble, err)
	}
	if len(c.ActionMissed) != 0 {
		t.Fatalf("an answer that could not be read counted against the action: %v", c.ActionMissed)
	}
	// An answer of the site without an outcome for this id is no trouble with the request: the action goes again, and
	// the log says that it waits.
	s.set(func() { s.raw[actionsPath] = `{"results":[{"id":"zz","ok":true},{"id":"a\"1","ok":true}]}` })
	_, notes, trouble, _ := sendActions(&c, todo)
	if trouble != "" || len(notes) != 1 || notes[0] != "A signup"+waitingAction || len(c.Acked) != 0 || c.ActionMissed["a1"] != stampNow.Unix() {
		t.Fatalf("answers for other ids: %q, %q, acked %v, missed %v", trouble, notes, c.Acked, c.ActionMissed)
	}
	// One answer per id counts, and a refusal without a reason still gets one.
	s.set(func() {
		s.raw[actionsPath] = `{"results":[{"id":"a1","ok":false},{"id":"a1","ok":true},{"id":"zz","ok":true}]}`
	})
	n, notes, trouble, err := sendActions(&c, todo)
	if n != 0 || err != nil || trouble != "" || len(notes) != 1 || notes[0] != "A signup was not saved: The site did not accept this." {
		t.Fatalf("answered twice: %d, %q, %q, %v", n, notes, trouble, err)
	}
	if fmt.Sprint(c.Acked) != "[a1]" || c.Errors["a1"] != "The site did not accept this." || len(c.ActionMissed) != 0 {
		t.Fatalf("acked %v, errors %v, missed %v", c.Acked, c.Errors, c.ActionMissed)
	}
	// A site that cannot be reached.
	c = Config{Server: "http://127.0.0.1:1", Token: "flc_x"}
	if n, notes, trouble, err := sendActions(&c, todo); n != 0 || notes != nil || err != nil || trouble != "Changes made in game are waiting: the site could not be reached." {
		t.Fatalf("unreachable: %d, %q, %q, %v", n, notes, trouble, err)
	}
	// Nothing waiting: no request.
	c = Config{Server: s.URL, Token: "flc_x"}
	before := s.hits(actionsPath)
	if n, _, trouble, err := sendActions(&c, nil); n != 0 || trouble != "" || err != nil || s.hits(actionsPath) != before {
		t.Fatalf("nothing waiting: %d, %q, %v", n, trouble, err)
	}
}

// The site answers the other actions of a request and never this one (it will not take its id, say). The action goes
// again with every request, and the companion remembers when it first got no outcome: an hour later it answers the
// action itself, or it would go for ever. How many requests that takes does not count: a site that answers wrong for a
// moment must not cost every player what they did in game.
func TestSendActionsGivesUpOnAnActionTheSiteNeverAnswersAfterAnHour(t *testing.T) {
	s := newFakeSite(t)
	s.silent["a2"] = true
	clock := setClock(t, stampNow)
	c := Config{Server: s.URL, Token: "flc_x"}
	a1 := action{ID: "a1", Kind: "signup", At: 1798300000, Fields: []string{}}
	a2 := action{ID: "a2", Kind: "event.create", At: 1798300060, Fields: []string{}}
	// The first request without an outcome: the log says that the action waits, or the player would read nothing
	// about it for an hour.
	waits := "A planned raid is waiting: the site gave no answer for it. The companion keeps trying for an hour."
	if done, notes, trouble, err := sendActions(&c, []action{a1, a2}); done != 1 || len(notes) != 1 || notes[0] != waits || trouble != "" || err != nil {
		t.Fatalf("first request: %d, %q, %q, %v", done, notes, trouble, err)
	}
	if fmt.Sprint(c.Acked) != "[a1]" || c.ActionMissed["a2"] != stampNow.Unix() {
		t.Fatalf("after one request: acked %v, missed %v", c.Acked, c.ActionMissed)
	}
	// Twenty requests within seconds: not one of them is a reason to give up, or to say it again.
	for i := 1; i <= 20; i++ {
		*clock = stampNow.Add(time.Duration(i) * time.Second)
		if _, notes, _, _ := sendActions(&c, []action{a2}); notes != nil {
			t.Fatalf("request %d, %d seconds after the first: %q", i+1, i, notes)
		}
	}
	// A request that fails as a whole says nothing about the action, and the first time stays the first.
	s.set(func() { s.status[actionsPath] = 503 })
	*clock = stampNow.Add(30 * time.Minute)
	if _, _, trouble, _ := sendActions(&c, []action{a2}); trouble == "" || c.ActionMissed["a2"] != stampNow.Unix() {
		t.Fatalf("a failed request: %q, missed %v", trouble, c.ActionMissed)
	}
	s.set(func() { delete(s.status, actionsPath) })
	*clock = stampNow.Add(actionGiveUp - time.Second)
	if _, notes, _, _ := sendActions(&c, []action{a2}); notes != nil || len(c.Acked) != 1 || c.ActionMissed["a2"] != stampNow.Unix() {
		t.Fatalf("just within the hour: notes %q, acked %v, missed %v", notes, c.Acked, c.ActionMissed)
	}
	*clock = stampNow.Add(actionGiveUp)
	done, notes, trouble, err := sendActions(&c, []action{a2})
	said := "A planned raid was not saved: The site gave no answer for this change. Try it again."
	if done != 0 || trouble != "" || err != nil || len(notes) != 1 || notes[0] != said {
		t.Fatalf("an hour later: %d, %q, %q, %v", done, notes, trouble, err)
	}
	if fmt.Sprint(c.Acked) != "[a1 a2]" || c.Errors["a2"] != unansweredAction || len(c.ActionMissed) != 0 {
		t.Fatalf("an hour later: acked %v, errors %v, missed %v", c.Acked, c.Errors, c.ActionMissed)
	}
	// An outcome after all ends it: a later miss starts its own hour.
	c = Config{Server: s.URL, Token: "flc_x"}
	*clock = stampNow
	_, _, _, _ = sendActions(&c, []action{a2})
	s.set(func() { delete(s.silent, "a2") })
	if done, _, _, _ := sendActions(&c, []action{a2}); done != 1 || len(c.ActionMissed) != 0 {
		t.Fatalf("an outcome after a miss: %d, missed %v", done, c.ActionMissed)
	}
	// A time from a clock that was ahead is not trusted: the hour starts now.
	c = Config{Server: s.URL, Token: "flc_x", ActionMissed: map[string]int64{"a2": stampNow.Add(48 * time.Hour).Unix()}}
	s.set(func() { s.silent["a2"] = true })
	if _, notes, _, _ := sendActions(&c, []action{a2}); notes != nil || c.ActionMissed["a2"] != stampNow.Unix() {
		t.Fatalf("a first time in the future: notes %q, missed %v", notes, c.ActionMissed)
	}
}

// The first time the site gives no outcome for an action, the log says that it waits. It is said once per action,
// also when the action goes again many times, and actions of one kind that start waiting together share a line: an
// answer of the site without any outcome must not fill the log.
func TestSendActionsSaysOnceThatAnActionWaits(t *testing.T) {
	s := newFakeSite(t)
	s.raw[actionsPath] = `{"results":[]}`
	clock := setClock(t, stampNow)
	c := Config{Server: s.URL, Token: "flc_x"}
	todo := []action{
		{ID: "a1", Kind: "signup", At: 1798300000, Fields: []string{}},
		{ID: "a2", Kind: "account.name", At: 1798300010, Fields: []string{}},
		{ID: "a3", Kind: "signup", At: 1798300020, Fields: []string{}},
		{ID: "a4", Kind: "account.spec", At: 1798300030, Fields: []string{}},
		{ID: "a5", Kind: "signup", At: 1798300040, Fields: []string{}},
	}
	done, notes, trouble, err := sendActions(&c, todo)
	want := []string{"A signup" + waitingAction, "An account change" + waitingAction}
	if done != 0 || trouble != "" || err != nil || !reflect.DeepEqual(notes, want) {
		t.Fatalf("the first request: %d, %q, %q, %v\nwant the notes %q", done, notes, trouble, err, want)
	}
	if len(c.Acked) != 0 || len(c.Errors) != 0 || len(c.ActionMissed) != 5 {
		t.Fatalf("the first request: acked %v, errors %v, missed %v", c.Acked, c.Errors, c.ActionMissed)
	}
	// They go again and again: it was said.
	for i := 1; i <= 3; i++ {
		*clock = stampNow.Add(time.Duration(i) * 30 * time.Second)
		if _, notes, _, _ := sendActions(&c, todo); notes != nil {
			t.Fatalf("request %d: said again: %q", i+1, notes)
		}
	}
	// An action that starts waiting later is said, the others are not said again.
	todo = append(todo, action{ID: "a6", Kind: "event.cancel", At: 1798300050, Fields: []string{}})
	if _, notes, _, _ := sendActions(&c, todo); !reflect.DeepEqual(notes, []string{"A raid cancellation" + waitingAction}) {
		t.Fatalf("a later action: %q", notes)
	}
	// The site gives one of them its outcome after all, and later none again: that is a new wait, and it is said.
	s.set(func() { s.raw[actionsPath] = `{"results":[{"id":"a6","ok":true}]}` })
	if done, notes, _, _ := sendActions(&c, todo); done != 1 || notes != nil {
		t.Fatalf("an outcome after all: %d, %q", done, notes)
	}
}

// A request the site finds too big (413) goes again at half the size, in the same round.
func TestSendActionsHalvesARequestThatIsTooBig(t *testing.T) {
	s := newFakeSite(t)
	s.heavy["b030"] = true
	var many []action
	for i := 1; i <= 60; i++ {
		many = append(many, action{ID: fmt.Sprintf("b%03d", i), Kind: "account.lead", At: 1798300000, Fields: []string{"ashen-vale"}})
	}
	c := Config{Server: s.URL, Token: "flc_x"}
	done, notes, trouble, err := sendActions(&c, many)
	if done != 25 || notes != nil || trouble != "" || err != nil || len(c.Acked) != 25 {
		t.Fatalf("sendActions = %d, %q, %q, %v with %d acked", done, notes, trouble, err, len(c.Acked))
	}
	var sizes []int
	for i := 0; i < s.hits(actionsPath); i++ {
		sizes = append(sizes, len(idsIn(s.body(actionsPath, i))))
	}
	if fmt.Sprint(sizes) != "[50 25]" {
		t.Fatalf("requests of %v actions, want [50 25]", sizes)
	}
	// A 413 for one action alone says nothing about that action (it is at most 4000 bytes): something between the
	// companion and the site turns everything down. Nothing is answered: the actions wait, as after a 503.
	c = Config{Server: s.URL, Token: "flc_x"}
	before := s.hits(actionsPath)
	done, notes, trouble, err = sendActions(&c, many[29:32])
	if done != 0 || notes != nil || err != nil || trouble != "Changes made in game are waiting: the site answered 413." {
		t.Fatalf("too big on its own: %d, %q, %q, %v", done, notes, trouble, err)
	}
	if len(c.Acked) != 0 || len(c.Errors) != 0 {
		t.Fatalf("too big on its own: acked %v, errors %v", c.Acked, c.Errors)
	}
	sizes = nil
	for i := before; i < s.hits(actionsPath); i++ {
		sizes = append(sizes, len(idsIn(s.body(actionsPath, i))))
	}
	if fmt.Sprint(sizes) != "[3 2 1]" {
		t.Fatalf("requests of %v actions, want [3 2 1]", sizes)
	}
}

// Something in front of the site answers 413 to every request, also to one with a single action. No action is to
// blame: they all wait, the player reads it once, and they go when the site takes them again.
func TestRoundWaitsWhenEveryRequestIsTooBig(t *testing.T) {
	s := newFakeSite(t)
	s.stamp = "A"
	s.status[actionsPath] = 413
	e, wow := siteEngine(t, s.URL)
	writeSaved(t, wow, "A", actionsFile(signup("a1"), signup("a2"), signup("a3")))
	for i := 0; i < 5; i++ {
		e.round()
	}
	waiting := "Changes made in game are waiting: the site answered 413."
	if len(e.cfg.Acked) != 0 || len(e.cfg.Errors) != 0 || hasLog(e, waiting) != 1 || e.State().Status != "ok" {
		t.Fatalf("acked %v, errors %v, status %q, log %v", e.cfg.Acked, e.cfg.Errors, e.State().Status, logTexts(e))
	}
	if data := dataOf(t, wow); !strings.Contains(data, "ForeverLoggedAcks = \"\"\n") || !strings.Contains(data, "ForeverLoggedSyncErrors = [==[\n]==]") {
		t.Fatalf("CompanionData.lua = %q", data)
	}
	s.set(func() { delete(s.status, actionsPath) })
	e.round()
	if fmt.Sprint(e.cfg.Acked) != "[a1 a2 a3]" || len(e.cfg.Errors) != 0 || hasLog(e, "Sent 3 changes made in game to the site.") != 1 {
		t.Fatalf("once the site takes them: acked %v, errors %v, log %v", e.cfg.Acked, e.cfg.Errors, logTexts(e))
	}
}

// An action the companion cannot read is answered by the companion: refused, once.
func TestRefuseUnread(t *testing.T) {
	c := Config{Acked: []string{"a1"}}
	said := "A change made in game was not saved: The companion could not read this change. Update the add-on and the companion."
	notes := refuseUnread(&c, []string{"a1", "a2", "a3"})
	if len(notes) != 2 || notes[0] != said || notes[1] != said {
		t.Fatalf("notes = %q", notes)
	}
	if fmt.Sprint(c.Acked) != "[a1 a2 a3]" || len(c.Errors) != 2 || c.Errors["a2"] != unreadAction || c.Errors["a3"] != unreadAction {
		t.Fatalf("acked %v, errors %v", c.Acked, c.Errors)
	}
	if notes := refuseUnread(&c, []string{"a2", "a3"}); notes != nil || len(c.Acked) != 3 {
		t.Fatalf("answered before: notes %q, acked %v", notes, c.Acked)
	}
	if notes := refuseUnread(&c, nil); notes != nil {
		t.Fatalf("nothing unread: %q", notes)
	}
}

func TestActionLabel(t *testing.T) {
	for kind, want := range map[string]string{
		"signup": "A signup", "event.create": "A planned raid", "event.update": "A raid change",
		"event.cancel": "A raid cancellation", "event.later": "A raid change", "account.spec": "An account change",
		"later.kind": "A change made in game", "": "A change made in game",
	} {
		if got := actionLabel(kind); got != want {
			t.Errorf("actionLabel(%q) = %q, want %q", kind, got, want)
		}
	}
}

func TestCycleSendsActionsAndWritesTheAnswers(t *testing.T) {
	s := newFakeSite(t)
	s.stamp = "A"
	s.refuse["a2"] = "That raid has already started."
	wow := gameFolder(t)
	c := Config{Server: s.URL, Token: "flc_x", WoW: wow, Errors: map[string]string{}}
	var site siteText
	if _, err := cycle(&c, &site, plan{}); err != nil {
		t.Fatal(err)
	}
	// The player answers two raids and asks to become a raid leader, then reloads.
	writeSaved(t, wow, "A", actionsFile(signup("a1"), signup("a2"), "a3^account.lead^1798300180^ashen-vale"))
	r, err := cycle(&c, &site, plan{stamp: "A"})
	if err != nil || r.acted != 2 || len(r.actionNotes) != 1 || r.actionNotes[0] != "A signup was not saved: That raid has already started." || r.actionTrouble != "" {
		t.Fatalf("round: %+v, %v", r, err)
	}
	// The site's text is fetched in the same round, after the actions went: it has what they changed.
	if !r.fetched || s.asked() != "stamp sync actions stamp sync" {
		t.Fatalf("fetched %v, asked %q", r.fetched, s.asked())
	}
	// The addon finds every answered id in the acks and the refusal as "<id>^<reason>" in the errors.
	data := dataOf(t, wow)
	if !strings.Contains(data, "\nForeverLoggedAcks = \"a1,a2,a3\"\n") || !strings.Contains(data, "ForeverLoggedSyncErrors = [==[\na2^That raid has already started.]==]") {
		t.Fatalf("CompanionData.lua = %q", data)
	}
	// Answered actions do not go again while the addon still has them.
	if r, err := cycle(&c, &site, plan{stamp: "A"}); err != nil || r.acted != 0 || r.fetched || s.hits(actionsPath) != 1 {
		t.Fatalf("second round: %+v, %v with %d requests", r, err, s.hits(actionsPath))
	}
	if data := dataOf(t, wow); !strings.Contains(data, "ForeverLoggedAcks = \"a1,a2,a3\"") {
		t.Fatalf("the acks left the file: %q", data)
	}
	// The addon read the answers and dropped the actions: the companion forgets them too.
	writeSaved(t, wow, "A", actionsFile())
	if _, err := cycle(&c, &site, plan{stamp: "A"}); err != nil || len(c.Acked) != 0 || len(c.Errors) != 0 {
		t.Fatalf("after the addon dropped them: %v, acked %v, errors %v", err, c.Acked, c.Errors)
	}
	if data := dataOf(t, wow); !strings.Contains(data, "ForeverLoggedAcks = \"\"\n") || strings.Contains(data, "a2^") {
		t.Fatalf("CompanionData.lua = %q", data)
	}
}

func TestCycleSendsFiftyActionsARound(t *testing.T) {
	s := newFakeSite(t)
	wow := gameFolder(t)
	var lines []string
	for i := 1; i <= 120; i++ {
		lines = append(lines, fmt.Sprintf("a%03d^account.lead^1798300000^ashen-vale", i))
	}
	writeSaved(t, wow, "A", actionsFile(lines...))
	c := Config{Server: s.URL, Token: "flc_x", WoW: wow, Errors: map[string]string{}}
	var site siteText
	for round := 0; round < 4; round++ {
		if _, err := cycle(&c, &site, plan{}); err != nil {
			t.Fatal(err)
		}
	}
	var sizes []int
	for i := 0; i < s.hits(actionsPath); i++ {
		sizes = append(sizes, len(idsIn(s.body(actionsPath, i))))
	}
	if fmt.Sprint(sizes) != "[50 50 20]" {
		t.Fatalf("batches = %v, want [50 50 20]", sizes)
	}
	if first, last := idsIn(s.body(actionsPath, 0)), idsIn(s.body(actionsPath, 2)); first[0] != "a001" || first[49] != "a050" || last[19] != "a120" {
		t.Fatalf("the actions go in the addon's order: %v ... %v", first, last)
	}
	if len(c.Acked) != 120 {
		t.Fatalf("acked %d, want 120", len(c.Acked))
	}
}

func TestCycleSendsActionsAgainAfterAFailedRound(t *testing.T) {
	s := newFakeSite(t)
	s.status[actionsPath] = 500
	wow := gameFolder(t)
	writeSaved(t, wow, "A", actionsFile(signup("a1"), signup("a2")))
	c := Config{Server: s.URL, Token: "flc_x", WoW: wow, Errors: map[string]string{}}
	var site siteText
	r, err := cycle(&c, &site, plan{})
	if err != nil || r.acted != 0 || r.actionTrouble != "Changes made in game are waiting: the site answered 500." {
		t.Fatalf("a failed request never stops the round: %+v, %v", r, err)
	}
	if len(c.Acked) != 0 || !strings.Contains(dataOf(t, wow), "ForeverLoggedAcks = \"\"\n") {
		t.Fatalf("nothing was answered: acked %v", c.Acked)
	}
	s.set(func() { delete(s.status, actionsPath) })
	if r, err := cycle(&c, &site, plan{}); err != nil || r.acted != 2 || r.actionTrouble != "" {
		t.Fatalf("the next round: %+v, %v", r, err)
	}
	if s.hits(actionsPath) != 2 || s.body(actionsPath, 0) != s.body(actionsPath, 1) {
		t.Fatalf("the same actions go again: %q then %q", s.body(actionsPath, 0), s.body(actionsPath, 1))
	}
}

// Addons before 3.0 keep their signups in ForeverLoggedOutbox: that keeps working next to the actions.
func TestCycleSendsTheOldOutboxAndTheActions(t *testing.T) {
	s := newFakeSite(t)
	s.refuse["6b2f1c00beef"] = "That raid has already started."
	wow := gameFolder(t)
	old := "6b2f1c00beef^Bronwyn^" + raidID + "^tentative^1798300000"
	writeSaved(t, wow, "A", savedFile([]string{old}, []string{signup("a1")}))
	c := Config{Server: s.URL, Token: "flc_x", WoW: wow, Errors: map[string]string{}}
	var site siteText
	r, err := cycle(&c, &site, plan{})
	if err != nil || r.sent != 0 || len(r.refused) != 1 || r.acted != 1 {
		t.Fatalf("round: %+v, %v", r, err)
	}
	if got := s.asked(); got != "outbox actions stamp sync" {
		t.Fatalf("requests: %s", got)
	}
	if got, want := s.body(outboxPath, 0), `{"entries":[{"id":"6b2f1c00beef","character":"Bronwyn","event":"`+raidID+`","status":"tentative","note":""}]}`; got != want {
		t.Fatalf("the outbox request changed:\n%s\nwant\n%s", got, want)
	}
	data := dataOf(t, wow)
	if !strings.Contains(data, "ForeverLoggedAcks = \"6b2f1c00beef,a1\"") || !strings.Contains(data, "\n6b2f1c00beef^That raid has already started.]==]") {
		t.Fatalf("CompanionData.lua = %q", data)
	}
	// The addon dropped the signup and still has the action: only the signup is forgotten.
	writeSaved(t, wow, "A", savedFile(nil, []string{signup("a1")}))
	if _, err := cycle(&c, &site, plan{}); err != nil || fmt.Sprint(c.Acked) != "[a1]" || len(c.Errors) != 0 {
		t.Fatalf("after the addon dropped the signup: %v, acked %v, errors %v", err, c.Acked, c.Errors)
	}
	if s.hits(outboxPath) != 1 || s.hits(actionsPath) != 1 {
		t.Fatalf("nothing goes twice: %s", s.asked())
	}
}

// An action the companion cannot read (an addon newer than it may write one) never reaches the site: the companion
// answers it itself, so the addon drops it and tells the player.
func TestCycleRefusesAnActionItCannotRead(t *testing.T) {
	s := newFakeSite(t)
	s.stamp = "A"
	wow := gameFolder(t)
	c := Config{Server: s.URL, Token: "flc_x", WoW: wow, Errors: map[string]string{}}
	var site siteText
	if _, err := cycle(&c, &site, plan{}); err != nil {
		t.Fatal(err)
	}
	writeSaved(t, wow, "A", actionsFile("a1^signup^soon^Bronwyn", signup("a2"), "^signup^1798300000^Bronwyn"))
	said := "A change made in game was not saved: The companion could not read this change. Update the add-on and the companion."
	r, err := cycle(&c, &site, plan{stamp: "A"})
	if err != nil || r.acted != 1 || len(r.actionNotes) != 1 || r.actionNotes[0] != said {
		t.Fatalf("round: %+v, %v", r, err)
	}
	if ids := idsIn(s.body(actionsPath, 0)); fmt.Sprint(ids) != "[a2]" {
		t.Fatalf("only the action that can be read goes to the site: %v", ids)
	}
	data := dataOf(t, wow)
	if !strings.Contains(data, "ForeverLoggedAcks = \"a2,a1\"") || !strings.Contains(data, "\na1^The companion could not read this change. Update the add-on and the companion.]==]") {
		t.Fatalf("CompanionData.lua = %q", data)
	}
	// It is said once, and nothing goes again while the addon still has both.
	if r, err := cycle(&c, &site, plan{stamp: "A"}); err != nil || len(r.actionNotes) != 0 || s.hits(actionsPath) != 1 {
		t.Fatalf("second round: %+v, %v with %d requests", r, err, s.hits(actionsPath))
	}
	// Only an action that cannot be read: nothing is asked of the site, and the file is written from the text kept.
	writeSaved(t, wow, "A", actionsFile("a3^signup"))
	r, err = cycle(&c, &site, plan{stamp: "A"})
	if err != nil || r.fetched || !r.changed || len(r.actionNotes) != 1 || s.hits(actionsPath) != 1 {
		t.Fatalf("only an unreadable one: %+v, %v, asked %q", r, err, s.asked())
	}
	if fmt.Sprint(c.Acked) != "[a3]" || len(c.Errors) != 1 || c.Errors["a3"] != unreadAction {
		t.Fatalf("acked %v, errors %v", c.Acked, c.Errors)
	}
	// The addon dropped it: the companion forgets it.
	writeSaved(t, wow, "A", actionsFile())
	if _, err := cycle(&c, &site, plan{stamp: "A"}); err != nil || len(c.Acked) != 0 || len(c.Errors) != 0 {
		t.Fatalf("after the addon dropped it: %v, acked %v, errors %v", err, c.Acked, c.Errors)
	}
}

// What the companion remembers of an action without an outcome goes with the action: in the settings between rounds
// (so a restart does not start the hour again), and away when the addon drops the action.
func TestRoundRemembersAnActionWithoutAnOutcome(t *testing.T) {
	s := newFakeSite(t)
	s.silent["a2"] = true
	clock := setClock(t, stampNow)
	e, wow := siteEngine(t, s.URL)
	writeSaved(t, wow, "A", actionsFile(signup("a1"), signup("a2")))
	said := "A signup was not saved: The site gave no answer for this change. Try it again."
	for i := 0; i < 6; i++ {
		*clock = stampNow.Add(time.Duration(i) * 2 * time.Second)
		e.round()
	}
	if saved := loadConfig(); saved.ActionMissed["a2"] != stampNow.Unix() || fmt.Sprint(saved.Acked) != "[a1]" {
		t.Fatalf("companion.json after six rounds in ten seconds: missed %v, acked %v", saved.ActionMissed, saved.Acked)
	}
	if hasLog(e, said) != 0 || s.hits(actionsPath) != 6 || strings.Contains(dataOf(t, wow), "a2^") {
		t.Fatalf("%d requests, log %v", s.hits(actionsPath), logTexts(e))
	}
	// During that hour the log is not silent about it: it says once that the action waits.
	waits := "A signup is waiting: the site gave no answer for it. The companion keeps trying for an hour."
	if hasLog(e, waits) != 1 {
		t.Fatalf("six requests without an outcome, and the log says %d times that the action waits: %v", hasLog(e, waits), logTexts(e))
	}
	// An hour after the first request without an outcome, the companion answers the action itself.
	*clock = stampNow.Add(actionGiveUp)
	e.round()
	e.round()
	if hasLog(e, said) != 1 || hasLog(e, waits) != 1 || s.hits(actionsPath) != 7 || fmt.Sprint(e.cfg.Acked) != "[a1 a2]" || len(e.cfg.ActionMissed) != 0 {
		t.Fatalf("%d requests, acked %v, missed %v, log %v", s.hits(actionsPath), e.cfg.Acked, e.cfg.ActionMissed, logTexts(e))
	}
	if !strings.Contains(dataOf(t, wow), "\na2^The site gave no answer for this change. Try it again.]==]") {
		t.Fatalf("CompanionData.lua = %q", dataOf(t, wow))
	}
	// The addon dropped an action that was still being remembered: the memory goes too.
	c := Config{Server: s.URL, Token: "flc_x", WoW: wow, Errors: map[string]string{}, ActionMissed: map[string]int64{"a7": 1798300000}}
	var site siteText
	if _, err := cycle(&c, &site, plan{}); err != nil || len(c.ActionMissed) != 1 || c.ActionMissed["a2"] != clock.Unix() {
		t.Fatalf("after a round: %v, missed %v", err, c.ActionMissed)
	}
}

// A 401 on the actions is handled like on the other routes: the companion is unlinked.
func TestRoundUnlinksWhenTheSiteRefusesTheTokenForActions(t *testing.T) {
	s := newFakeSite(t)
	s.status[actionsPath] = 401
	e, wow := siteEngine(t, s.URL)
	writeSaved(t, wow, "A", actionsFile(signup("a1")))
	e.round()
	if st := e.State(); e.cfg.Token != "" || st.Status != "unlinked" || st.Message != "This computer was unlinked on the site. Link it again." {
		t.Fatalf("token %q, state %+v", e.cfg.Token, st)
	}
	if s.hits(syncPath) != 0 {
		t.Fatalf("the round stops there: %s", s.asked())
	}
}

func TestRoundLogsActionsAndSaysOnceThatTheSiteCannotTakeThem(t *testing.T) {
	s := newFakeSite(t)
	s.status[actionsPath] = 404
	clock := setClock(t, stampNow)
	e, wow := siteEngine(t, s.URL)
	writeSaved(t, wow, "A", actionsFile(signup("a1"), signup("a2"), signup("a3")))
	for i := 0; i < 3; i++ {
		e.round()
	}
	waiting := "Changes made in game are waiting: this site cannot take them yet."
	if s.hits(actionsPath) != 3 || hasLog(e, waiting) != 1 {
		t.Fatalf("%d requests, log %v", s.hits(actionsPath), logTexts(e))
	}
	if st := e.State(); st.Status != "ok" || len(e.cfg.Acked) != 0 {
		t.Fatalf("the round goes on and the actions wait: status %q, acked %v", st.Status, e.cfg.Acked)
	}
	// The site got the route: they go, and a refusal is said with what it was.
	s.set(func() { delete(s.status, actionsPath); s.refuse["a2"] = "That raid has already started." })
	e.round()
	if hasLog(e, "Sent 2 changes made in game to the site.") != 1 || hasLog(e, "A signup was not saved: That raid has already started.") != 1 {
		t.Fatalf("log %v", logTexts(e))
	}
	if saved := loadConfig(); len(saved.Acked) != 3 || saved.Errors["a2"] == "" {
		t.Fatalf("companion.json: acked %v, errors %v", saved.Acked, saved.Errors)
	}
	// One action is "1 change". One the companion cannot read is said too, once, however long the addon keeps it.
	unread := "A change made in game was not saved: The companion could not read this change. Update the add-on and the companion."
	writeSaved(t, wow, "A", actionsFile(signup("a4"), "a9^signup"))
	settle(e, clock)
	e.round()
	if hasLog(e, "Sent 1 change made in game to the site.") != 1 || hasLog(e, unread) != 1 {
		t.Fatalf("log %v", logTexts(e))
	}
	// The same trouble with the site later is said again.
	writeSaved(t, wow, "A", actionsFile(signup("a5"), "a9^signup"))
	settle(e, clock)
	s.set(func() { s.status[actionsPath] = 404 })
	e.round()
	e.round()
	if hasLog(e, waiting) != 2 || hasLog(e, unread) != 1 {
		t.Fatalf("log %v", logTexts(e))
	}
}
