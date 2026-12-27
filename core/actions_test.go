package core

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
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
	got, unread := readActions(wow)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("readActions =\n%+v\nwant\n%+v", got, want)
	}
	// With an id the companion can answer the addon. Without one the line is skipped: so are the line without an id,
	// the one whose id is not a word, and the second line with an id seen before.
	wantUnread := []string{"broken", "a6b2f1c5ee50", "a6b2f1c9cc90", "a6b2f1c6ff60", "a6b2f1c7aa70"}
	if !reflect.DeepEqual(unread, wantUnread) {
		t.Fatalf("unread = %q, want %q", unread, wantUnread)
	}
	writeSaved(t, wow, "A", actionsFile())
	writeSaved(t, wow, "C", "ForeverLoggedOutbox = \"\"\r\n")
	if got, unread := readActions(wow); len(got) != 0 || len(unread) != 0 {
		t.Errorf("nothing saved: %+v, %q", got, unread)
	}
	if got, unread := readActions(t.TempDir()); len(got) != 0 || len(unread) != 0 {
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
	s.set(func() { s.raw[actionsPath] = `{"results":[{"id":"zz","ok":true},{"id":"a\"1","ok":true}]}` })
	if _, _, trouble, _ := sendActions(&c, todo); trouble == "" || len(c.Acked) != 0 {
		t.Fatalf("answers for other ids: %q, acked %v", trouble, c.Acked)
	}
	// One answer per id counts, and a refusal without a reason still gets one.
	s.set(func() {
		s.raw[actionsPath] = `{"results":[{"id":"a1","ok":false},{"id":"a1","ok":true},{"id":"zz","ok":true}]}`
	})
	n, notes, trouble, err := sendActions(&c, todo)
	if n != 0 || err != nil || trouble != "" || len(notes) != 1 || notes[0] != "A signup was not saved: The site did not accept this." {
		t.Fatalf("answered twice: %d, %q, %q, %v", n, notes, trouble, err)
	}
	if fmt.Sprint(c.Acked) != "[a1]" || c.Errors["a1"] != "The site did not accept this." {
		t.Fatalf("acked %v, errors %v", c.Acked, c.Errors)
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
