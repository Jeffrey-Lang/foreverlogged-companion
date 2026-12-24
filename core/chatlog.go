package core

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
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

// chatLine is a chat line of the log once the codes are out, e.g. "12/24 20:14:03.123  [Raid Leader] Jef Dev: text".
// The date may carry a year ("12/24/2026"), the seconds more digits, and the time a zone offset ("-5", "+01:00"). The
// channel is any bracketed name that does not start with a digit (raid and raid leader in every client language;
// numbered custom channels are left out): the exact text decides, and only the player's own characters count. The
// sender may be in brackets (a player link leaves them) and carry a flag ("<DND>", "<AFK>").
var chatLine = regexp.MustCompile(`^(\d{1,2})/(\d{1,2})(?:/(\d{4}))? (\d{1,2}):(\d{2}):(\d{2})(?:\.(\d+))?(?:\s*([+-]\d{1,2})(?::?(\d{2}))?)?\s+\[([^\]\d][^\]]*)\]\s+(?:<[^>]*>)?\[?(?:<[^>]*>)?([^:\]]+?)\]?: (.*)$`)

// chatReadLimit is how much of the chat log one call reads (a variable so that tests can lower it).
var chatReadLimit int64 = 4 << 20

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
	if !strings.Contains(line, "[ForeverLogged] Real pull") {
		return chatMark{}, false
	}
	line = strings.TrimPrefix(line, "\ufeff")
	line = strings.TrimRight(chatCodes.ReplaceAllString(line, ""), "\r\n \x00")
	m := chatLine.FindStringSubmatch(line)
	if m == nil {
		return chatMark{}, false
	}
	var cancel bool
	switch strings.TrimSpace(m[12]) {
	case realPullText:
	case realPullCancelText:
		cancel = true
	default:
		return chatMark{}, false
	}
	month, day, hour, min, sec := atoi(m[1]), atoi(m[2]), atoi(m[4]), atoi(m[5]), atoi(m[6])
	if month < 1 || month > 12 || day < 1 || day > 31 || hour > 23 || min > 59 || sec > 59 {
		return chatMark{}, false
	}
	ms := 0
	if m[7] != "" {
		ms = atoi((m[7] + "00")[:3])
	}
	loc := now.Location()
	if m[8] != "" {
		off := atoi(m[8][1:])*3600 + atoi(m[9])*60
		if m[8][0] == '-' {
			off = -off
		}
		loc = time.FixedZone("", off)
	}
	year := now.Year()
	if m[3] != "" {
		year = atoi(m[3])
	}
	at := time.Date(year, time.Month(month), day, hour, min, sec, ms*int(time.Millisecond), loc)
	if int(at.Month()) != month || at.Day() != day {
		return chatMark{}, false
	}
	if m[3] == "" && at.After(now.Add(24*time.Hour)) {
		at = at.AddDate(-1, 0, 0)
	}
	return chatMark{Sender: strings.TrimSpace(m[11]), At: at, Cancel: cancel}, true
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
		match := ""
		seen := map[string]bool{}
		for _, c := range characters {
			ck := nameKey(c)
			if strings.SplitN(ck, " ", 2)[0] == k && !seen[ck] {
				seen[ck] = true
				match = c
			}
		}
		if len(seen) == 1 {
			return match
		}
	}
	return ""
}

// chatTail remembers how far the chat log was read.
type chatTail struct {
	path   string
	offset int64
	ready  bool      // false until the first look, which starts at the end of the file
	since  time.Time // the time of the first look: older real pulls come through the saved marks
}

// next reads the lines added since the last call and returns the real pulls in them. The first call only notes the end
// of the file; a file that is not there yet is read from its start once it appears. A file shorter than what was read is
// a new one: it is read from the start. Real pulls from before the first look (a minute of slack) are dropped, so a reset
// never resends history. A line still being written (no newline yet) waits for the next call; a stretch of chatReadLimit
// bytes without a line end is skipped. Any error other than "not there" keeps the state.
func (t *chatTail) next(now time.Time) []chatMark {
	if t.since.IsZero() {
		t.since = now
	}
	st, err := os.Stat(t.path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			t.ready, t.offset = true, 0
		}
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
	data, err := io.ReadAll(io.LimitReader(f, chatReadLimit))
	if err != nil {
		return nil
	}
	end := bytes.LastIndexByte(data, '\n')
	if end < 0 {
		if int64(len(data)) >= chatReadLimit {
			t.offset += int64(len(data))
		}
		return nil
	}
	t.offset += int64(end + 1)
	var out []chatMark
	for _, line := range strings.Split(string(data[:end]), "\n") {
		if m, ok := parseChatLine(line, now); ok && !m.At.Before(t.since.Add(-time.Minute)) {
			out = append(out, m)
		}
	}
	return out
}
