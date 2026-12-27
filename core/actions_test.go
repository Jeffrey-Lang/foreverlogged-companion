package core

import (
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
