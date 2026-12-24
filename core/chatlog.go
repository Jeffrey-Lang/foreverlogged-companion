package core

import (
	"bytes"
	"io"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Real pulls (the site's docs/superpowers/specs/2026-12-24-real-pull-marking-design.md, part 2). The raid leader's
// addon posts a line in raid chat, and the game writes it to Logs/WoWChatLog.txt when chat logging is on (the addon
// turns it on). Every few seconds the companion reads what was added to that file and sends a real pull of one of the
// player's own characters to the site (marks.go). Nothing else from the chat log is used or sent.

// The addon's lines (addon/ForeverLogged/RealPull.lua, P.LINE and P.CANCEL_LINE): change them only together.
const realPullText = "[ForeverLogged] Real pull: consumables count from this pull."
const realPullCancelText = "[ForeverLogged] Real pull cancelled."

// chatCodes are the colour and link codes a chat line may carry ("|cffd4a94a", "|r", "|Hplayer:...|h", "|h").
var chatCodes = regexp.MustCompile(`\|c[0-9a-fA-F]{8}|\|r|\|H[^|]*\|h|\|h`)

// chatLine is a raid chat line of the log once the codes are out: "12/24 20:14:03.123  [Raid Leader] Jef Dev: text".
// The sender may be in brackets ("[Jef Dev]"), which a player link leaves behind.
var chatLine = regexp.MustCompile(`^(\d{1,2})/(\d{1,2}) (\d{1,2}):(\d{2}):(\d{2})(?:\.(\d{1,3}))?\s+\[(Raid|Raid Leader)\]\s+\[?([^:\]]+?)\]?: (.*)$`)

// chatMark is a real pull (or its cancel) read from the chat log.
type chatMark struct {
	Sender string
	At     time.Time
	Cancel bool
}

func atoi(s string) int {
	n, _ := strconv.Atoi(s)
	return n
}

// parseChatLine reads a real pull from one line of the chat log; ok is false for every other line. The log has the
// local date and time without a year: the year is now's, or the one before when that date lies more than a day ahead
// (a line of 31 December read on 1 January).
func parseChatLine(line string, now time.Time) (chatMark, bool) {
	line = strings.TrimRight(chatCodes.ReplaceAllString(line, ""), "\r\n ")
	m := chatLine.FindStringSubmatch(line)
	if m == nil {
		return chatMark{}, false
	}
	var cancel bool
	switch strings.TrimSpace(m[9]) {
	case realPullText:
	case realPullCancelText:
		cancel = true
	default:
		return chatMark{}, false
	}
	ms := 0
	if m[6] != "" {
		ms = atoi((m[6] + "00")[:3])
	}
	at := time.Date(now.Year(), time.Month(atoi(m[1])), atoi(m[2]), atoi(m[3]), atoi(m[4]), atoi(m[5]), ms*int(time.Millisecond), now.Location())
	if at.After(now.Add(24 * time.Hour)) {
		at = at.AddDate(-1, 0, 0)
	}
	return chatMark{Sender: strings.TrimSpace(m[8]), At: at, Cancel: cancel}, true
}

// nameKey is a character name as a key: case and apostrophes do not matter, a hyphen counts as the space (as in the
// addon and on the site).
func nameKey(s string) string {
	s = strings.NewReplacer("'", "", "’", "", "-", " ").Replace(strings.ToLower(s))
	return strings.Join(strings.Fields(s), " ")
}

// ownCharacter finds which of the player's characters (the site's spelling) a chat sender is, "" when none. The sender
// may carry a realm ("Jef Dev-Realm"), have a hyphen for the space ("Jef-Dev"), or be the first name alone when only one
// of the characters has it.
func ownCharacter(sender string, characters []string) string {
	candidates := []string{sender}
	for s := sender; strings.Contains(s, "-"); {
		s = s[:strings.LastIndex(s, "-")]
		candidates = append(candidates, s)
	}
	for _, cand := range candidates {
		k := nameKey(cand)
		for _, c := range characters {
			if nameKey(c) == k {
				return c
			}
		}
	}
	for _, cand := range candidates {
		k := nameKey(cand)
		match, n := "", 0
		for _, c := range characters {
			if strings.SplitN(nameKey(c), " ", 2)[0] == k {
				match, n = c, n+1
			}
		}
		if n == 1 {
			return match
		}
	}
	return ""
}

// chatTail remembers how far the chat log was read.
type chatTail struct {
	path   string
	offset int64
	ready  bool // false until the first look, which starts at the end of the file
}

// next reads the lines added since the last call and returns the real pulls in them. The first call only notes the end
// of the file (older real pulls come through the saved marks); a file that is not there yet is read from its start
// once it appears. A file shorter than what was read is a new one: it is read from the start. A line still being
// written (no newline yet) waits for the next call.
func (t *chatTail) next(now time.Time) []chatMark {
	st, err := os.Stat(t.path)
	if err != nil {
		t.ready, t.offset = true, 0
		return nil
	}
	if !t.ready {
		t.ready, t.offset = true, st.Size()
		return nil
	}
	if st.Size() < t.offset {
		t.offset = 0
	}
	if st.Size() == t.offset {
		return nil
	}
	f, err := os.Open(t.path)
	if err != nil {
		return nil
	}
	defer f.Close()
	if _, err := f.Seek(t.offset, io.SeekStart); err != nil {
		return nil
	}
	data, err := io.ReadAll(io.LimitReader(f, 4<<20))
	if err != nil {
		return nil
	}
	end := bytes.LastIndexByte(data, '\n')
	if end < 0 {
		return nil
	}
	t.offset += int64(end + 1)
	var out []chatMark
	for _, line := range strings.Split(string(data[:end]), "\n") {
		if m, ok := parseChatLine(line, now); ok {
			out = append(out, m)
		}
	}
	return out
}
