package core

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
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
	west := time.Date(2026, 12, 24, 20, 14, 3, 123e6, time.FixedZone("", -5*3600))
	const head = "12/24 20:14:03.123  "
	cases := []struct {
		name, line string
		ok         bool
		sender     string
		cancel     bool
		at         time.Time // zero value: the shared at
	}{
		{"raid leader", head + "[Raid Leader] Jef Dev: " + realPullText, true, "Jef Dev", false, time.Time{}},
		{"raid, with a realm", head + "[Raid] Jef Dev-CAMWOWEU4Realm5PvE: " + realPullText, true, "Jef Dev-CAMWOWEU4Realm5PvE", false, time.Time{}},
		{"links and colours", head + "|Hchannel:RAID|h[Raid Leader]|h |Hplayer:Jef Dev:12:RAID|h[Jef Dev]|h: |cffd4a94a" + realPullText + "|r", true, "Jef Dev", false, time.Time{}},
		{"cancel", head + "[Raid Leader] Jef Dev: " + realPullCancelText, true, "Jef Dev", true, time.Time{}},
		{"windows line end", head + "[Raid] Jef Dev: " + realPullText + "\r", true, "Jef Dev", false, time.Time{}},
		{"other text", head + "[Raid] Jef Dev: pots in please", false, "", false, time.Time{}},
		{"whisper", head + "Jef Dev whispers: " + realPullText, false, "", false, time.Time{}},
		{"no time", "[Raid] Jef Dev: " + realPullText, false, "", false, time.Time{}},
		{"another client language", head + "[Schlachtzugsleiter] Jef Dev: " + realPullText, true, "Jef Dev", false, time.Time{}},
		{"numbered channel", head + "[2. Trade] Jef Dev: " + realPullText, false, "", false, time.Time{}},
		{"flag", head + "[Raid] <DND>Jef Dev: " + realPullText, true, "Jef Dev", false, time.Time{}},
		{"year in the date", "12/24/2026 20:14:03.123  [Raid] Jef Dev: " + realPullText, true, "Jef Dev", false, time.Time{}},
		{"more fraction digits", "12/24 20:14:03.1234  [Raid] Jef Dev: " + realPullText, true, "Jef Dev", false, time.Time{}},
		{"zone offset", "12/24 20:14:03.123-5  [Raid] Jef Dev: " + realPullText, true, "Jef Dev", false, west},
		{"byte order mark", "\ufeff" + head + "[Raid] Jef Dev: " + realPullText, true, "Jef Dev", false, time.Time{}},
		{"nul bytes", head + "[Raid] Jef Dev: " + realPullText + "\x00\x00", true, "Jef Dev", false, time.Time{}},
		{"impossible month", "13/45 20:14:03.123  [Raid] Jef Dev: " + realPullText, false, "", false, time.Time{}},
		{"impossible date", "2/30 20:14:03.123  [Raid] Jef Dev: " + realPullText, false, "", false, time.Time{}},
	}
	for _, c := range cases {
		want := at
		if !c.at.IsZero() {
			want = c.at
		}
		m, ok := parseChatLine(c.line, now)
		if ok != c.ok {
			t.Errorf("%s: ok = %v, want %v", c.name, ok, c.ok)
			continue
		}
		if ok && (m.Sender != c.sender || m.Cancel != c.cancel || !m.At.Equal(want)) {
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
	if got := ownCharacter("Jef", []string{"Jef Dev", "Jef Dev"}); got != "Jef Dev" {
		t.Errorf("the same character twice: %q", got)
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

func realPullLine(sec int) string {
	return fmt.Sprintf("12/24 20:14:%02d.000  [Raid Leader] Jef Dev: %s\n", sec, realPullText)
}

func TestChatTailNeverReplaysHistory(t *testing.T) {
	now := time.Date(2026, 12, 24, 20, 15, 0, 0, time.Local)
	path := filepath.Join(t.TempDir(), "WoWChatLog.txt")
	writeChat(t, path, realPullLine(1)+realPullLine(2)+realPullLine(3))
	tail := chatTail{path: path}
	tail.next(now)
	writeChat(t, path, "12/23 20:14:50.000  [Raid Leader] Jef Dev: "+realPullText+"\n12/24 20:14:50.000  [Raid Leader] Jef Dev: "+realPullText+"\n")
	got := tail.next(now)
	if len(got) != 1 || got[0].At.Day() != 24 {
		t.Fatalf("only the recent line: %+v", got)
	}
}

func TestChatTailCatchesUpInChunks(t *testing.T) {
	old := chatReadLimit
	chatReadLimit = 256
	t.Cleanup(func() { chatReadLimit = old })
	now := time.Date(2026, 12, 24, 20, 15, 0, 0, time.Local)
	path := filepath.Join(t.TempDir(), "WoWChatLog.txt")
	writeChat(t, path, "")
	tail := chatTail{path: path}
	tail.next(now)
	for i := 1; i <= 5; i++ {
		appendChat(t, path, realPullLine(i))
	}
	var got []chatMark
	for i := 0; i < 10; i++ {
		got = append(got, tail.next(now)...)
	}
	if len(got) != 5 {
		t.Fatalf("five real pulls: %+v", got)
	}
	for i, m := range got {
		if m.At.Second() != i+1 {
			t.Fatalf("in order, none twice: %+v", got)
		}
	}
}

func TestChatTailStretchWithoutLineEnds(t *testing.T) {
	old := chatReadLimit
	chatReadLimit = 256
	t.Cleanup(func() { chatReadLimit = old })
	now := time.Date(2026, 12, 24, 20, 15, 0, 0, time.Local)
	path := filepath.Join(t.TempDir(), "WoWChatLog.txt")
	writeChat(t, path, "")
	tail := chatTail{path: path}
	tail.next(now)
	appendChat(t, path, strings.Repeat("x", 300)+"\n"+realPullLine(7))
	var got []chatMark
	for i := 0; i < 5; i++ {
		got = append(got, tail.next(now)...)
	}
	if len(got) != 1 || got[0].At.Second() != 7 {
		t.Fatalf("the real pull after the stretch: %+v", got)
	}
}

func TestChatTailOtherStatErrorKeepsState(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs a directory that cannot be searched")
	}
	now := time.Date(2026, 12, 24, 20, 15, 0, 0, time.Local)
	dir := filepath.Join(t.TempDir(), "Logs")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "WoWChatLog.txt")
	writeChat(t, path, realPullLine(1))
	tail := chatTail{path: path}
	tail.next(now)
	if err := os.Chmod(dir, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(dir, 0o755) })
	if got := tail.next(now); got != nil {
		t.Fatalf("unreadable: %+v", got)
	}
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	appendChat(t, path, realPullLine(2))
	got := tail.next(now)
	if len(got) != 1 || got[0].At.Second() != 2 {
		t.Fatalf("only the new line: %+v", got)
	}
}
