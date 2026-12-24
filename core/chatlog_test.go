package core

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func writeChat(t *testing.T, path, s string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(s), 0o644); err != nil {
		t.Fatal(err)
	}
}

func appendChat(t *testing.T, path, s string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteString(s); err != nil {
		t.Fatal(err)
	}
}

func TestParseChatLine(t *testing.T) {
	now := time.Date(2026, 12, 24, 20, 15, 0, 0, time.Local)
	at := time.Date(2026, 12, 24, 20, 14, 3, 123e6, time.Local)
	cases := []struct {
		name, line string
		ok         bool
		sender     string
		cancel     bool
	}{
		{"raid leader", "12/24 20:14:03.123  [Raid Leader] Jef Dev: " + realPullText, true, "Jef Dev", false},
		{"raid, with a realm", "12/24 20:14:03.123  [Raid] Jef Dev-CAMWOWEU4Realm5PvE: " + realPullText, true, "Jef Dev-CAMWOWEU4Realm5PvE", false},
		{"links and colours", "12/24 20:14:03.123  |Hchannel:RAID|h[Raid Leader]|h |Hplayer:Jef Dev:12:RAID|h[Jef Dev]|h: |cffd4a94a" + realPullText + "|r", true, "Jef Dev", false},
		{"cancel", "12/24 20:14:03.123  [Raid Leader] Jef Dev: " + realPullCancelText, true, "Jef Dev", true},
		{"windows line end", "12/24 20:14:03.123  [Raid] Jef Dev: " + realPullText + "\r", true, "Jef Dev", false},
		{"other text", "12/24 20:14:03.123  [Raid] Jef Dev: pots in please", false, "", false},
		{"party", "12/24 20:14:03.123  [Party] Jef Dev: " + realPullText, false, "", false},
		{"whisper", "12/24 20:14:03.123  Jef Dev whispers: " + realPullText, false, "", false},
		{"no time", "[Raid] Jef Dev: " + realPullText, false, "", false},
	}
	for _, c := range cases {
		m, ok := parseChatLine(c.line, now)
		if ok != c.ok {
			t.Errorf("%s: ok = %v, want %v", c.name, ok, c.ok)
			continue
		}
		if ok && (m.Sender != c.sender || m.Cancel != c.cancel || !m.At.Equal(at)) {
			t.Errorf("%s: got %+v", c.name, m)
		}
	}
}

func TestParseChatLineYear(t *testing.T) {
	newYear := time.Date(2027, 1, 1, 0, 10, 0, 0, time.Local)
	m, ok := parseChatLine("12/31 23:59:50.000  [Raid] Jef Dev: "+realPullText, newYear)
	if !ok || m.At.Year() != 2026 {
		t.Fatalf("a line of 31 December read on 1 January: %+v %v", m, ok)
	}
	m, ok = parseChatLine("1/1 00:09:00.000  [Raid] Jef Dev: "+realPullText, newYear)
	if !ok || m.At.Year() != 2027 {
		t.Fatalf("a line of today: %+v %v", m, ok)
	}
}

func TestOwnCharacter(t *testing.T) {
	mine := []string{"Jef Dev", "O'Neil Brave", "Ann Abel"}
	for sender, want := range map[string]string{
		"Jef Dev":                    "Jef Dev",
		"jef dev":                    "Jef Dev",
		"Jef-Dev":                    "Jef Dev",
		"Jef Dev-CAMWOWEU4Realm5PvE": "Jef Dev",
		"Jef-Dev-CAMWOWEU4Realm5PvE": "Jef Dev",
		"Jef":                        "Jef Dev",
		"Jef-CAMWOWEU4Realm5PvE":     "Jef Dev",
		"ONeil Brave":                "O'Neil Brave",
		"Ann":                        "Ann Abel",
		"Anna Bel":                   "",
		"Mira Vale":                  "",
	} {
		if got := ownCharacter(sender, mine); got != want {
			t.Errorf("ownCharacter(%q) = %q, want %q", sender, got, want)
		}
	}
	if got := ownCharacter("Smörgi", []string{"Smörgi Rogue", "Smörgi Hunt"}); got != "" {
		t.Errorf("a first name two characters share: %q", got)
	}
	if got := ownCharacter("Jef Dev", nil); got != "" {
		t.Errorf("no characters: %q", got)
	}
}

func TestChatTailReadsOnlyWhatWasAdded(t *testing.T) {
	now := time.Date(2026, 12, 24, 20, 15, 0, 0, time.Local)
	path := filepath.Join(t.TempDir(), "WoWChatLog.txt")
	line := func(sec int, text string) string {
		return fmt.Sprintf("12/24 20:14:%02d.000  [Raid Leader] Jef Dev: %s\n", sec, text)
	}
	writeChat(t, path, line(1, realPullText))
	tail := chatTail{path: path}
	if got := tail.next(now); len(got) != 0 {
		t.Fatalf("the first look reads nothing old: %+v", got)
	}
	appendChat(t, path, line(2, "pots in")+line(3, realPullText)+"12/24 20:14:04.000  [Raid Leader] Jef Dev: "+realPullCancelText[:10])
	got := tail.next(now)
	if len(got) != 1 || got[0].At.Second() != 3 || got[0].Cancel {
		t.Fatalf("the new real pull: %+v", got)
	}
	appendChat(t, path, realPullCancelText[10:]+"\n")
	got = tail.next(now)
	if len(got) != 1 || !got[0].Cancel || got[0].At.Second() != 4 {
		t.Fatalf("a line finished later: %+v", got)
	}
	if got := tail.next(now); len(got) != 0 {
		t.Fatalf("nothing new: %+v", got)
	}
	writeChat(t, path, line(5, realPullText))
	got = tail.next(now)
	if len(got) != 1 || got[0].At.Second() != 5 {
		t.Fatalf("a new, shorter file is read from the start: %+v", got)
	}
}

func TestChatTailFileThatAppearsLater(t *testing.T) {
	now := time.Date(2026, 12, 24, 20, 15, 0, 0, time.Local)
	path := filepath.Join(t.TempDir(), "Logs", "WoWChatLog.txt")
	tail := chatTail{path: path}
	if got := tail.next(now); len(got) != 0 {
		t.Fatalf("no file: %+v", got)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	writeChat(t, path, "12/24 20:14:01.000  [Raid] Jef Dev: "+realPullText+"\n")
	if got := tail.next(now); len(got) != 1 {
		t.Fatalf("a chat log that appears later is read from the start: %+v", got)
	}
}
