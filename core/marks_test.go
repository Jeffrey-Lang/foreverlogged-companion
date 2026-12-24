package core

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func savedPath(wow, account string) string {
	return filepath.Join(wow, "WTF", "Account", account, "SavedVariables", "ForeverLogged.lua")
}

func TestReadSavedMarks(t *testing.T) {
	wow := t.TempDir()
	writeSaved(t, wow, "A", "ForeverLoggedDB = {}\n"+`ForeverLoggedMarks = "Jef Dev-1800000000^Jef Dev^1800000000^0~Jef Dev-1800000600^Jef Dev^1800000600^1~broken~^x^1^0"`+"\n")
	writeSaved(t, wow, "B", "ForeverLoggedDB = {}\n")
	got := readSavedMarks(wow)
	if len(got) != 2 {
		t.Fatalf("readSavedMarks = %+v", got)
	}
	if got[0].ID != "Jef Dev-1800000000" || got[0].Character != "Jef Dev" || got[0].At.Unix() != 1800000000 || got[0].Cancelled {
		t.Errorf("first: %+v", got[0])
	}
	if !got[1].Cancelled || got[1].At.Unix() != 1800000600 {
		t.Errorf("second: %+v", got[1])
	}
	if got := readSavedMarks(t.TempDir()); len(got) != 0 {
		t.Errorf("an empty folder: %+v", got)
	}
}

type marksServer struct {
	*httptest.Server
	posts  [][]markOut
	answer func(markOut) markResult
	status int
}

func newMarksServer(t *testing.T) *marksServer {
	t.Helper()
	s := &marksServer{status: 200, answer: func(markOut) markResult { return markResult{OK: true, Status: "new"} }}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/companion/marks" || r.Header.Get("Authorization") != "Bearer flc_x" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		var in struct {
			Entries []markOut `json:"entries"`
		}
		_ = json.NewDecoder(r.Body).Decode(&in)
		s.posts = append(s.posts, in.Entries)
		if s.status != 200 {
			w.WriteHeader(s.status)
			return
		}
		out := []markResult{}
		for _, m := range in.Entries {
			out = append(out, s.answer(m))
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"results": out})
	}))
	t.Cleanup(s.Close)
	return s
}

// marksEngine is an engine linked to server, with a game folder that has a Logs folder, and the guilds of the last
// sync: Jef Dev in a guild where the player is an officer, Alt Char in one where they are a raider.
func marksEngine(t *testing.T, server string) (*Engine, string) {
	t.Helper()
	wow := t.TempDir()
	for _, dir := range []string{filepath.Join(wow, "Interface", "AddOns", "ForeverLogged"), filepath.Join(wow, "Logs")} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("FOREVERLOGGED_CONFIG", filepath.Join(t.TempDir(), "companion.json"))
	if err := saveConfig(Config{Server: server, Token: "flc_x", WoW: wow}); err != nil {
		t.Fatal(err)
	}
	e := NewEngine(nil)
	e.mu.Lock()
	e.state.Guilds = []Guild{
		{Name: "Exsul", Role: "officer", Characters: []string{"Jef Dev"}},
		{Name: "Other", Role: "raider", Characters: []string{"Alt Char"}},
	}
	e.mu.Unlock()
	return e, wow
}

func TestMarksTickSendsOwnChatMarksAndSavedMarksOnce(t *testing.T) {
	s := newMarksServer(t)
	e, wow := marksEngine(t, s.URL)
	now := time.Date(2026, 12, 24, 20, 15, 0, 0, time.Local)
	chat := filepath.Join(wow, "Logs", "WoWChatLog.txt")
	writeChat(t, chat, "")
	e.marksTick(now) // the first look: the end of the chat log
	appendChat(t, chat, "12/24 20:14:03.000  [Raid Leader] Jef Dev: "+realPullText+"\n"+
		"12/24 20:14:04.000  [Raid] Mira Vale: "+realPullText+"\n"+ // not one of the player's characters
		"12/24 20:14:05.000  [Raid] Alt Char: "+realPullText+"\n") // theirs, but not an officer in that guild
	e.marksTick(now)
	if len(s.posts) != 1 || len(s.posts[0]) != 1 {
		t.Fatalf("posts = %+v", s.posts)
	}
	want := markOut{Character: "Jef Dev", At: time.Date(2026, 12, 24, 20, 14, 3, 0, time.Local).UnixMilli(), Kind: "mark", Source: "chat"}
	if s.posts[0][0] != want {
		t.Fatalf("sent %+v, want %+v", s.posts[0][0], want)
	}
	if l := e.State().Log; len(l) == 0 || l[0].Text != "Real pull 20:14 sent." {
		t.Fatalf("log: %+v", l)
	}

	// The saved mark goes too (the site takes it as the same one), once per session; when the addon cancels it, again.
	writeSaved(t, wow, "A", `ForeverLoggedMarks = "Jef Dev-1800000000^Jef Dev^1800000000^0"`+"\n")
	s.answer = func(markOut) markResult { return markResult{OK: true, Status: "merged"} }
	e.marksTick(now)
	if len(s.posts) != 2 || s.posts[1][0].Source != "saved" || s.posts[1][0].At != 1800000000000 || s.posts[1][0].Character != "Jef Dev" {
		t.Fatalf("saved: %+v", s.posts)
	}
	e.marksTick(now)
	if len(s.posts) != 2 {
		t.Fatalf("an unchanged saved file is not read again: %d posts", len(s.posts))
	}
	later := time.Now().Add(time.Minute)
	if err := os.Chtimes(savedPath(wow, "A"), later, later); err != nil {
		t.Fatal(err)
	}
	e.marksTick(now)
	if len(s.posts) != 2 {
		t.Fatalf("a saved mark goes once per session: %d posts", len(s.posts))
	}
	writeSaved(t, wow, "A", `ForeverLoggedMarks = "Jef Dev-1800000000^Jef Dev^1800000000^1"`+"\n")
	if err := os.Chtimes(savedPath(wow, "A"), later.Add(time.Minute), later.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	e.marksTick(now)
	if len(s.posts) != 3 || !s.posts[2][0].Cancelled {
		t.Fatalf("the cancelled mark goes again: %+v", s.posts)
	}
}

func TestMarksTickTriesAgainWhenTheSiteIsDownAndLogsARefusal(t *testing.T) {
	s := newMarksServer(t)
	e, wow := marksEngine(t, s.URL)
	now := time.Date(2026, 12, 24, 20, 15, 0, 0, time.Local)
	chat := filepath.Join(wow, "Logs", "WoWChatLog.txt")
	writeChat(t, chat, "")
	e.marksTick(now)
	s.status = 500
	appendChat(t, chat, "12/24 20:14:03.000  [Raid Leader] Jef Dev: "+realPullText+"\n")
	e.marksTick(now)
	if len(s.posts) != 1 {
		t.Fatalf("posts = %d", len(s.posts))
	}
	s.status = 200
	s.answer = func(markOut) markResult {
		return markResult{OK: false, Error: "Only an owner or officer can mark real pulls."}
	}
	e.marksTick(now)
	if len(s.posts) != 2 || len(s.posts[1]) != 1 {
		t.Fatalf("the mark goes again: %+v", s.posts)
	}
	if l := e.State().Log; len(l) == 0 || l[0].Text != "Real pull 20:14 not accepted: Only an owner or officer can mark real pulls." {
		t.Fatalf("log: %+v", l)
	}
	e.marksTick(now)
	if len(s.posts) != 2 {
		t.Fatalf("a refused mark does not go again: %d posts", len(s.posts))
	}
}

func TestMarksTickKeepsAMarkTheSiteAsksToSendAgain(t *testing.T) {
	s := newMarksServer(t)
	e, wow := marksEngine(t, s.URL)
	now := time.Date(2026, 12, 24, 20, 15, 0, 0, time.Local)
	chat := filepath.Join(wow, "Logs", "WoWChatLog.txt")
	writeChat(t, chat, "")
	e.marksTick(now)
	s.answer = func(markOut) markResult {
		return markResult{OK: false, Retry: true, Error: "The site could not store this real pull yet."}
	}
	appendChat(t, chat, "12/24 20:14:03.000  [Raid Leader] Jef Dev: "+realPullText+"\n")
	e.marksTick(now)
	e.marksTick(now)
	if len(s.posts) != 2 {
		t.Fatalf("a mark the site asks to send again goes again: %d posts", len(s.posts))
	}
	told := 0
	for _, l := range e.State().Log {
		if l.Text == "Real pull 20:14 not sent yet: The site could not store this real pull yet. Trying again." {
			told++
		}
	}
	if told != 1 {
		t.Fatalf("the retry is logged once, not %d times", told)
	}
	s.answer = func(markOut) markResult { return markResult{OK: true, Status: "new"} }
	e.marksTick(now)
	if l := e.State().Log; len(l) == 0 || l[0].Text != "Real pull 20:14 sent." {
		t.Fatalf("log: %+v", l)
	}
	e.marksTick(now)
	if len(s.posts) != 3 {
		t.Fatalf("once taken it does not go again: %d posts", len(s.posts))
	}
}

func TestMarksTickWithoutALink(t *testing.T) {
	s := newMarksServer(t)
	e, wow := marksEngine(t, s.URL)
	e.mu.Lock()
	e.cfg.Token = ""
	e.mu.Unlock()
	writeSaved(t, wow, "A", `ForeverLoggedMarks = "Jef Dev-1800000000^Jef Dev^1800000000^0"`+"\n")
	e.marksTick(time.Now())
	if len(s.posts) != 0 {
		t.Fatalf("an unlinked companion sends nothing: %+v", s.posts)
	}
}

func hasLog(e *Engine, text string) int {
	n := 0
	for _, l := range e.State().Log {
		if l.Text == text {
			n++
		}
	}
	return n
}

const chatLeader = "[Raid Leader] Jef Dev: "

func TestMarksTickWaitsForTheFirstSync(t *testing.T) {
	s := newMarksServer(t)
	e, wow := marksEngine(t, s.URL)
	e.mu.Lock()
	e.state.Guilds = nil
	e.mu.Unlock()
	writeSaved(t, wow, "A", `ForeverLoggedMarks = "Jef Dev-1800000000^jef dev^1800000000^0"`+"\n")
	e.marksTick(time.Now())
	if len(s.posts) != 0 {
		t.Fatalf("posts before the sync: %+v", s.posts)
	}
	e.mu.Lock()
	e.state.Guilds = []Guild{{Name: "Exsul", Role: "officer", Characters: []string{"Jef Dev"}}}
	e.mu.Unlock()
	e.marksTick(time.Now())
	if len(s.posts) != 1 || s.posts[0][0].Character != "Jef Dev" || s.posts[0][0].Source != "saved" {
		t.Fatalf("posts = %+v", s.posts)
	}
}

func TestMarksTickSendsBatchesOfTwenty(t *testing.T) {
	s := newMarksServer(t)
	e, wow := marksEngine(t, s.URL)
	now := time.Date(2026, 12, 24, 20, 15, 0, 0, time.Local)
	chat := filepath.Join(wow, "Logs", "WoWChatLog.txt")
	writeChat(t, chat, "")
	e.marksTick(now)
	var lines strings.Builder
	for i := 0; i < 25; i++ {
		fmt.Fprintf(&lines, "12/24 20:14:%02d.000  %s%s\n", i, chatLeader, realPullText)
	}
	appendChat(t, chat, lines.String())
	e.marksTick(now)
	e.marksTick(now)
	if len(s.posts) != 2 || len(s.posts[0]) != 20 || len(s.posts[1]) != 5 {
		t.Fatalf("posts = %d", len(s.posts))
	}
	all := append(append([]markOut{}, s.posts[0]...), s.posts[1]...)
	for i, m := range all {
		if want := time.Date(2026, 12, 24, 20, 14, i, 0, time.Local).UnixMilli(); m.At != want {
			t.Fatalf("entry %d at %d, want %d", i, m.At, want)
		}
	}
}

func TestMarksTickMixedAnswers(t *testing.T) {
	s := newMarksServer(t)
	e, wow := marksEngine(t, s.URL)
	now := time.Date(2026, 12, 24, 20, 15, 0, 0, time.Local)
	chat := filepath.Join(wow, "Logs", "WoWChatLog.txt")
	writeChat(t, chat, "")
	e.marksTick(now)
	first := time.Date(2026, 12, 24, 20, 14, 1, 0, time.Local).UnixMilli()
	second := time.Date(2026, 12, 24, 20, 14, 31, 0, time.Local).UnixMilli()
	s.answer = func(m markOut) markResult {
		switch m.At {
		case first:
			return markResult{OK: false, Retry: true, Error: "later"}
		case second:
			return markResult{OK: true, Status: "new"}
		}
		return markResult{OK: false, Error: "no"}
	}
	appendChat(t, chat, "12/24 20:14:01.000  "+chatLeader+realPullText+"\n12/24 20:14:31.000  "+chatLeader+realPullText+"\n12/24 20:15:01.000  "+chatLeader+realPullText+"\n")
	e.marksTick(now)
	e.marksTick(now)
	if len(s.posts) != 2 || len(s.posts[1]) != 1 || s.posts[1][0].At != first {
		t.Fatalf("posts = %+v", s.posts)
	}
	if hasLog(e, "Real pull 20:15 not accepted: no") != 1 {
		t.Fatalf("log: %+v", e.State().Log)
	}
}

func TestMarksTickSavedMarkOfAnotherCharacterIsNotSent(t *testing.T) {
	s := newMarksServer(t)
	e, wow := marksEngine(t, s.URL)
	writeSaved(t, wow, "A", `ForeverLoggedMarks = "Alt Char-1800000000^Alt Char^1800000000^0"`+"\n")
	now := time.Date(2026, 12, 24, 20, 15, 0, 0, time.Local)
	e.marksTick(now)
	if len(s.posts) != 0 {
		t.Fatalf("posts = %+v", s.posts)
	}
	text := markLabel(1800000000000, false, now) + " by Alt Char not sent: not one of your characters in a guild where you are owner or officer on the site."
	if hasLog(e, text) != 1 {
		t.Fatalf("log: %+v", e.State().Log)
	}
	later := time.Now().Add(time.Hour)
	if err := os.Chtimes(savedPath(wow, "A"), later, later); err != nil {
		t.Fatal(err)
	}
	e.marksTick(now)
	if hasLog(e, text) != 1 || len(s.posts) != 0 {
		t.Fatalf("logged twice or sent: %+v", e.State().Log)
	}
}

func TestMarksTickDropsABatchTheSiteCannotRead(t *testing.T) {
	s := newMarksServer(t)
	e, wow := marksEngine(t, s.URL)
	now := time.Date(2026, 12, 24, 20, 15, 0, 0, time.Local)
	chat := filepath.Join(wow, "Logs", "WoWChatLog.txt")
	writeChat(t, chat, "")
	e.marksTick(now)
	s.status = 400
	appendChat(t, chat, "12/24 20:14:03.000  "+chatLeader+realPullText+"\n")
	e.marksTick(now)
	e.marksTick(now)
	if len(s.posts) != 1 {
		t.Fatalf("posts = %d", len(s.posts))
	}
	if hasLog(e, "Dropped 1 real pull the site could not read (it answered 400).") != 1 {
		t.Fatalf("log: %+v", e.State().Log)
	}
}

func TestMarksTickLogsAWholeRequestFailureOnce(t *testing.T) {
	s := newMarksServer(t)
	e, wow := marksEngine(t, s.URL)
	now := time.Date(2026, 12, 24, 20, 15, 0, 0, time.Local)
	chat := filepath.Join(wow, "Logs", "WoWChatLog.txt")
	writeChat(t, chat, "")
	e.marksTick(now)
	s.status = 404
	appendChat(t, chat, "12/24 20:14:03.000  "+chatLeader+realPullText+"\n")
	e.marksTick(now)
	e.marksTick(now)
	if len(s.posts) != 2 || hasLog(e, "Real pulls are waiting: the site answered 404.") != 1 {
		t.Fatalf("posts %d, log %+v", len(s.posts), e.State().Log)
	}
	s.status = 200
	e.marksTick(now)
	if hasLog(e, "Real pull 20:14 sent.") != 1 {
		t.Fatalf("log: %+v", e.State().Log)
	}
	s.status = 404
	appendChat(t, chat, "12/24 20:14:40.000  "+chatLeader+realPullText+"\n")
	e.marksTick(now)
	if hasLog(e, "Real pulls are waiting: the site answered 404.") != 2 {
		t.Fatalf("log: %+v", e.State().Log)
	}
}

func TestMarksTickStartsOverForAnotherLink(t *testing.T) {
	s := newMarksServer(t)
	e, wow := marksEngine(t, s.URL)
	now := time.Date(2026, 12, 24, 20, 15, 0, 0, time.Local)
	chat := filepath.Join(wow, "Logs", "WoWChatLog.txt")
	writeChat(t, chat, "")
	e.marksTick(now)
	s.status = 500
	appendChat(t, chat, "12/24 20:14:03.000  "+chatLeader+realPullText+"\n")
	e.marksTick(now)
	if len(s.posts) != 1 {
		t.Fatalf("posts = %d", len(s.posts))
	}
	s.status = 200
	e.mu.Lock()
	e.cfg.Token = "flc_x"
	e.cfg.Server = s.URL + "/"
	e.mu.Unlock()
	e.marksTick(now)
	if len(s.posts) != 1 {
		t.Fatalf("the old mark went with the new link: %+v", s.posts)
	}
}

func TestMarksTickGivesUpAfterAnHour(t *testing.T) {
	s := newMarksServer(t)
	e, wow := marksEngine(t, s.URL)
	now := time.Date(2026, 12, 24, 20, 15, 0, 0, time.Local)
	chat := filepath.Join(wow, "Logs", "WoWChatLog.txt")
	writeChat(t, chat, "")
	e.marksTick(now)
	s.answer = func(markOut) markResult { return markResult{OK: false, Retry: true, Error: "later"} }
	appendChat(t, chat, "12/24 20:14:03.000  "+chatLeader+realPullText+"\n")
	e.marksTick(now)
	e.marksTick(now.Add(61 * time.Minute))
	if len(s.posts) != 2 {
		t.Fatalf("posts = %d", len(s.posts))
	}
	if hasLog(e, "Real pull 20:14 given up: the site could not store it for an hour.") != 1 {
		t.Fatalf("log: %+v", e.State().Log)
	}
	e.marksTick(now.Add(62 * time.Minute))
	if len(s.posts) != 2 {
		t.Fatalf("posts = %d", len(s.posts))
	}
}

func TestMarksTickCancelLabel(t *testing.T) {
	s := newMarksServer(t)
	e, wow := marksEngine(t, s.URL)
	now := time.Date(2026, 12, 24, 20, 15, 0, 0, time.Local)
	chat := filepath.Join(wow, "Logs", "WoWChatLog.txt")
	writeChat(t, chat, "")
	e.marksTick(now)
	s.answer = func(markOut) markResult { return markResult{OK: true, Status: "cancelled"} }
	appendChat(t, chat, "12/24 20:14:03.000  "+chatLeader+realPullCancelText+"\n")
	e.marksTick(now)
	if hasLog(e, "Cancelled real pull 20:14 sent.") != 1 {
		t.Fatalf("log: %+v", e.State().Log)
	}
}

func TestMarkLabel(t *testing.T) {
	now := time.Date(2026, 12, 24, 20, 30, 0, 0, time.Local)
	at := time.Date(2026, 12, 24, 20, 14, 0, 0, time.Local).UnixMilli()
	if got := markLabel(at, false, now); got != "Real pull 20:14" {
		t.Errorf("same day: %q", got)
	}
	day := time.Date(2026, 12, 23, 20, 14, 0, 0, time.Local).UnixMilli()
	if got := markLabel(day, false, now); got != "Real pull 23 Dec 20:14" {
		t.Errorf("day before: %q", got)
	}
	if got := markLabel(at, true, now); got != "Cancelled real pull 20:14" {
		t.Errorf("cancelled: %q", got)
	}
}

func TestMarksTickBacksOffAfterThreeFailures(t *testing.T) {
	s := newMarksServer(t)
	e, wow := marksEngine(t, s.URL)
	now := time.Date(2026, 12, 24, 20, 15, 0, 0, time.Local)
	chat := filepath.Join(wow, "Logs", "WoWChatLog.txt")
	writeChat(t, chat, "")
	e.marksTick(now)
	s.status = 500
	appendChat(t, chat, "12/24 20:14:03.000  "+chatLeader+realPullText+"\n")
	for i := 0; i < 3; i++ {
		e.marksTick(now)
	}
	if len(s.posts) != 3 {
		t.Fatalf("posts = %d", len(s.posts))
	}
	e.marksTick(now)
	if len(s.posts) != 3 {
		t.Fatalf("a post during the back-off: %d", len(s.posts))
	}
	e.marksTick(now.Add(61 * time.Second))
	if len(s.posts) != 4 {
		t.Fatalf("no post after the back-off: %d", len(s.posts))
	}
}
