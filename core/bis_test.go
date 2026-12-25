package core

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

func qp(q int) *int { return &q }

func TestReadSavedBis(t *testing.T) {
	wow := t.TempDir()
	long := strings.Repeat("é", 130)
	writeSaved(t, wow, "A", "ForeverLoggedDB = {}\n"+`ForeverLoggedBis = "19019^warrior_fury^1^1798000000^Thunderfury^5~19019^mage_fire^0^1798000001^Thunderfury^5~bad~1^no-pe^1^1^x^~2^mage_fire^1^5^^~3^mage_fire^6^5^x^1~4^Mage_Fire^1^5^x^1~5^mage_fire^1^5^Say \"hi\" \\ there^9~6^mage_fire^1^5^`+long+`^3~7^ab^1^5^x^1~0^mage_fire^1^5^x^1"`+"\n")
	got := readSavedBis(wow)
	want := []bisOut{
		{ItemID: 19019, Spec: "warrior_fury", Place: 1, At: 1798000000000, Name: "Thunderfury", Quality: qp(5)},
		{ItemID: 19019, Spec: "mage_fire", Place: 0, At: 1798000001000, Name: "Thunderfury", Quality: qp(5)},
		{ItemID: 2, Spec: "mage_fire", Place: 1, At: 5000},
		{ItemID: 5, Spec: "mage_fire", Place: 1, At: 5000, Name: `Say "hi" \ there`},
		{ItemID: 6, Spec: "mage_fire", Place: 1, At: 5000, Name: strings.Repeat("é", 120), Quality: qp(3)},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v", got)
	}
	if got := readSavedBis(t.TempDir()); len(got) != 0 {
		t.Errorf("an empty folder: %+v", got)
	}
}

type bisServer struct {
	*httptest.Server
	mu     sync.Mutex // a slow handler may still run when the next request comes
	posts  [][]bisOut
	status func(n int, entries []bisOut) int // nil: 200
	answer func(bisOut) bisResult
	plain  bool // a 403 without the site's JSON body (a proxy)
	short  bool // answer 200 with one result too few
}

func newBisServer(t *testing.T) *bisServer {
	t.Helper()
	s := &bisServer{answer: func(bisOut) bisResult { return bisResult{OK: true} }}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/companion/bis" || r.Header.Get("Authorization") != "Bearer flc_x" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		var in struct {
			Entries []bisOut `json:"entries"`
		}
		_ = json.NewDecoder(r.Body).Decode(&in)
		s.mu.Lock()
		s.posts = append(s.posts, in.Entries)
		n := len(s.posts)
		s.mu.Unlock()
		if s.status != nil {
			if st := s.status(n, in.Entries); st != 200 {
				if st == 403 && !s.plain {
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(st)
					_, _ = w.Write([]byte(`{"error":"Only the site admin sets BIS places."}`))
					return
				}
				w.WriteHeader(st)
				return
			}
		}
		out := []bisResult{}
		for _, b := range in.Entries {
			out = append(out, s.answer(b))
		}
		if s.short {
			out = out[:len(out)-1]
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"results": out})
	}))
	t.Cleanup(s.Close)
	return s
}

func bisLines(n int, at int) string {
	var parts []string
	for i := 1; i <= n; i++ {
		parts = append(parts, "100^mage_fire^1^"+strconv.Itoa(at+i)+"^Item^4")
	}
	return `ForeverLoggedBis = "` + strings.Join(parts, "~") + `"` + "\n"
}

func touch(t *testing.T, wow string, d time.Duration) {
	t.Helper()
	at := time.Now().Add(d)
	if err := os.Chtimes(savedPath(wow, "A"), at, at); err != nil {
		t.Fatal(err)
	}
}

func logTexts(e *Engine) []string {
	var out []string
	for _, l := range e.State().Log {
		out = append(out, l.Text)
	}
	return out
}

var bisNow = time.Date(2026, 12, 25, 12, 0, 0, 0, time.Local)

func TestBisTickSendsOncePerSession(t *testing.T) {
	s := newBisServer(t)
	e, wow := marksEngine(t, s.URL)
	writeSaved(t, wow, "A", `ForeverLoggedBis = "19019^warrior_fury^1^1798000000^Thunderfury^5"`+"\n")
	e.bisTick(bisNow)
	e.bisTick(bisNow)
	if len(s.posts) != 1 || len(s.posts[0]) != 1 || s.posts[0][0].At != 1798000000000 {
		t.Fatalf("posts = %+v", s.posts)
	}
	if l := logTexts(e); len(l) != 1 || l[0] != "BIS places: 1 sent." {
		t.Fatalf("log: %v", l)
	}
	// A changed file with the same line and a new one: only the new one goes.
	writeSaved(t, wow, "A", `ForeverLoggedBis = "19019^warrior_fury^1^1798000000^Thunderfury^5~19019^warrior_fury^0^1798000009^Thunderfury^5"`+"\n")
	touch(t, wow, time.Minute)
	e.bisTick(bisNow)
	if len(s.posts) != 2 || len(s.posts[1]) != 1 || s.posts[1][0].Place != 0 {
		t.Fatalf("posts = %+v", s.posts)
	}
	// The real pulls' look at the file does not eat the BIS change.
	writeSaved(t, wow, "A", `ForeverLoggedBis = "19019^warrior_fury^2^1798000100^Thunderfury^5"`+"\n")
	touch(t, wow, 2*time.Minute)
	e.marksTick(bisNow)
	e.bisTick(bisNow)
	if len(s.posts) != 3 {
		t.Fatalf("posts = %d", len(s.posts))
	}
}

func TestBisTick403LogsOnceAndStops(t *testing.T) {
	s := newBisServer(t)
	s.status = func(int, []bisOut) int { return 403 }
	e, wow := marksEngine(t, s.URL)
	writeSaved(t, wow, "A", bisLines(2, 1000))
	e.bisTick(bisNow)
	writeSaved(t, wow, "A", bisLines(3, 1000))
	touch(t, wow, time.Minute)
	e.bisTick(bisNow)
	e.bisTick(bisNow)
	if len(s.posts) != 1 {
		t.Fatalf("posts = %d", len(s.posts))
	}
	if l := logTexts(e); len(l) != 1 || l[0] != "BIS places: only the site admin sets them." {
		t.Fatalf("log: %v", l)
	}
	// Another link starts over.
	e.mu.Lock()
	e.cfg.Token = "flc_y"
	e.mu.Unlock()
	e.bisTick(bisNow)
	// (the test server answers 404 to another token, so the lines wait in the queue)
	if e.bisRefused || len(e.bisQueue) == 0 {
		t.Fatalf("a new link should start over: refused=%v queue=%d", e.bisRefused, len(e.bisQueue))
	}
}

func TestBisTickRetriesAndGivesUp(t *testing.T) {
	s := newBisServer(t)
	s.answer = func(bisOut) bisResult { return bisResult{Retry: true, Error: "Try later."} }
	e, wow := marksEngine(t, s.URL)
	writeSaved(t, wow, "A", bisLines(1, 1000))
	e.bisTick(bisNow)
	e.bisTick(bisNow)
	if len(s.posts) != 2 {
		t.Fatalf("posts = %d", len(s.posts))
	}
	if l := logTexts(e); len(l) != 1 || !strings.HasSuffix(l[0], "not sent yet: Try later. Trying again.") {
		t.Fatalf("log: %v", l)
	}
	e.bisTick(bisNow.Add(giveUpAfter + time.Second))
	if len(s.posts) != 3 || len(e.bisQueue) != 0 {
		t.Fatalf("posts = %d queue = %d", len(s.posts), len(e.bisQueue))
	}
	e.bisTick(bisNow.Add(giveUpAfter + 2*time.Second))
	if len(s.posts) != 3 {
		t.Fatalf("given up: no more posts, got %d", len(s.posts))
	}
	if l := logTexts(e); !strings.Contains(l[0], "given up") {
		t.Fatalf("log: %v", l)
	}
}

func TestBisTickFinalRefusalPerLine(t *testing.T) {
	s := newBisServer(t)
	s.answer = func(b bisOut) bisResult {
		if b.At == 1001000 {
			return bisResult{Error: "Unknown spec."}
		}
		return bisResult{OK: true}
	}
	e, wow := marksEngine(t, s.URL)
	writeSaved(t, wow, "A", bisLines(2, 1000))
	e.bisTick(bisNow)
	e.bisTick(bisNow)
	if len(s.posts) != 1 {
		t.Fatalf("posts = %d", len(s.posts))
	}
	l := logTexts(e)
	if len(l) != 2 || l[1] != "BIS places: 1 sent." || l[0] != "BIS places: 1 not accepted: Unknown spec." {
		t.Fatalf("log: %v", l)
	}
}

func TestBisTick413HalvesAndDropsASingleLine(t *testing.T) {
	s := newBisServer(t)
	s.status = func(_ int, in []bisOut) int {
		if len(in) > 2 {
			return 413
		}
		return 200
	}
	e, wow := marksEngine(t, s.URL)
	writeSaved(t, wow, "A", bisLines(8, 1000))
	for i := 0; i < 6; i++ {
		e.bisTick(bisNow)
	}
	sizes := []int{}
	for _, p := range s.posts {
		sizes = append(sizes, len(p))
	}
	if !reflect.DeepEqual(sizes, []int{8, 4, 2, 2, 2, 2}) || len(e.bisQueue) != 0 {
		t.Fatalf("sizes %v, queue %d", sizes, len(e.bisQueue))
	}
	if len(e.bisSent) != 8 {
		t.Fatalf("sent %d, want 8", len(e.bisSent))
	}

	s2 := newBisServer(t)
	s2.status = func(int, []bisOut) int { return 413 }
	e2, wow2 := marksEngine(t, s2.URL)
	writeSaved(t, wow2, "A", bisLines(1, 1000))
	e2.bisTick(bisNow)
	e2.bisTick(bisNow)
	if len(s2.posts) != 1 || len(e2.bisQueue) != 0 {
		t.Fatalf("a single line that is too much is dropped: posts %d queue %d", len(s2.posts), len(e2.bisQueue))
	}
}

func TestBisTick400DropsTheBatch(t *testing.T) {
	s := newBisServer(t)
	s.status = func(int, []bisOut) int { return 400 }
	e, wow := marksEngine(t, s.URL)
	writeSaved(t, wow, "A", bisLines(3, 1000))
	e.bisTick(bisNow)
	e.bisTick(bisNow)
	if len(s.posts) != 1 || len(e.bisQueue) != 0 {
		t.Fatalf("posts %d queue %d", len(s.posts), len(e.bisQueue))
	}
	if l := logTexts(e); len(l) != 1 || !strings.HasPrefix(l[0], "Dropped 3 BIS place") {
		t.Fatalf("log: %v", l)
	}
}

func TestBisTickBacksOffAfterFailures(t *testing.T) {
	for _, status := range []int{503, 500} {
		s := newBisServer(t)
		s.status = func(int, []bisOut) int { return status }
		e, wow := marksEngine(t, s.URL)
		writeSaved(t, wow, "A", bisLines(1, 1000))
		for i := 0; i < 6; i++ {
			e.bisTick(bisNow)
		}
		if len(s.posts) != backoffAfter || len(e.bisQueue) != 1 {
			t.Fatalf("%d: posts %d queue %d", status, len(s.posts), len(e.bisQueue))
		}
		if l := logTexts(e); len(l) != 1 || !strings.HasPrefix(l[0], "BIS places are waiting") {
			t.Fatalf("%d: the trouble is logged once: %v", status, l)
		}
		s.status = nil
		e.bisTick(bisNow.Add(backoffFor + time.Second))
		if len(s.posts) != backoffAfter+1 || len(e.bisQueue) != 0 {
			t.Fatalf("%d: after the wait it goes: posts %d queue %d", status, len(s.posts), len(e.bisQueue))
		}
	}
}

func TestBisTickSendsMillisecondsAndShortNames(t *testing.T) {
	s := newBisServer(t)
	e, wow := marksEngine(t, s.URL)
	writeSaved(t, wow, "A", `ForeverLoggedBis = "7^mage_fire^3^1798000000^`+strings.Repeat("ß", 200)+`^"`+"\n")
	e.bisTick(bisNow)
	if len(s.posts) != 1 {
		t.Fatalf("posts = %d", len(s.posts))
	}
	b := s.posts[0][0]
	if b.At != 1798000000000 || len([]rune(b.Name)) != 120 || b.Quality != nil {
		t.Fatalf("sent %+v", b)
	}
}

func TestBisTickLogsOncePerBatch(t *testing.T) {
	s := newBisServer(t)
	s.answer = func(b bisOut) bisResult {
		if b.At/1000%2 == 0 {
			return bisResult{Retry: true, Error: "Try later."}
		}
		return bisResult{Error: "Nope."}
	}
	e, wow := marksEngine(t, s.URL)
	writeSaved(t, wow, "A", bisLines(60, 1000))
	e.bisTick(bisNow)
	if l := logTexts(e); len(l) != 2 {
		t.Fatalf("log: %v", l)
	}
	e.bisTick(bisNow)
	if l := logTexts(e); len(l) != 2 {
		t.Fatalf("the retry is told once: %v", l)
	}
	e.bisTick(bisNow.Add(giveUpAfter + time.Second))
	if l := logTexts(e); len(l) != 3 || l[0] != "BIS places: 30 given up after an hour." {
		t.Fatalf("log: %v", l)
	}
}

func TestBisTickOlderIsLoggedSeparately(t *testing.T) {
	s := newBisServer(t)
	calls := 0
	s.answer = func(bisOut) bisResult {
		calls++
		if calls%2 == 0 {
			return bisResult{OK: true, Status: "older"}
		}
		return bisResult{OK: true, Status: "set"}
	}
	e, wow := marksEngine(t, s.URL)
	writeSaved(t, wow, "A", bisLines(4, 1000))
	e.bisTick(bisNow)
	l := logTexts(e)
	if len(l) != 2 || l[1] != "BIS places: 2 sent." || l[0] != "BIS places: 2 not changed: the site has a newer change." {
		t.Fatalf("log: %v", l)
	}
}

func TestBisTickOlderCountsAsSent(t *testing.T) {
	s := newBisServer(t)
	e, wow := marksEngine(t, s.URL) // the site's "older" answer is {ok: true}
	writeSaved(t, wow, "A", bisLines(1, 1000))
	e.bisTick(bisNow)
	e.bisTick(bisNow)
	if len(s.posts) != 1 || len(e.bisSent) != 1 {
		t.Fatalf("posts %d sent %d", len(s.posts), len(e.bisSent))
	}
}

func TestBisTickAPlain403BacksOff(t *testing.T) {
	s := newBisServer(t)
	s.plain = true
	s.status = func(int, []bisOut) int { return 403 }
	e, wow := marksEngine(t, s.URL)
	writeSaved(t, wow, "A", bisLines(1, 1000))
	e.bisTick(bisNow)
	if e.bisRefused || len(e.bisQueue) != 1 {
		t.Fatalf("refused %v queue %d", e.bisRefused, len(e.bisQueue))
	}
	if l := logTexts(e); len(l) != 1 || !strings.Contains(l[0], "answered 403") {
		t.Fatalf("log: %v", l)
	}
}

func TestBisTick401KeepsTheQueue(t *testing.T) {
	s := newBisServer(t)
	s.status = func(int, []bisOut) int { return 401 }
	e, wow := marksEngine(t, s.URL)
	writeSaved(t, wow, "A", bisLines(2, 1000))
	e.bisTick(bisNow)
	if len(e.bisQueue) != 2 || len(e.bisSent) != 0 || e.bisFailures != 0 || len(logTexts(e)) != 0 {
		t.Fatalf("queue %d sent %d failures %d", len(e.bisQueue), len(e.bisSent), e.bisFailures)
	}
}

func TestBisTickACountMismatchKeepsTheQueueAndCountsAFailure(t *testing.T) {
	s := newBisServer(t)
	s.short = true
	e, wow := marksEngine(t, s.URL)
	writeSaved(t, wow, "A", bisLines(2, 1000))
	e.bisTick(bisNow)
	if len(e.bisQueue) != 2 || len(e.bisSent) != 0 || e.bisFailures != 1 {
		t.Fatalf("queue %d sent %d failures %d", len(e.bisQueue), len(e.bisSent), e.bisFailures)
	}
}

func TestBisTickATimeoutHalvesAndTheSizeComesBack(t *testing.T) {
	old := client
	client = &http.Client{Timeout: 100 * time.Millisecond}
	t.Cleanup(func() { client = old })
	s := newBisServer(t)
	s.status = func(_ int, in []bisOut) int {
		if len(in) > 2 {
			time.Sleep(300 * time.Millisecond)
		}
		return 200
	}
	e, wow := marksEngine(t, s.URL)
	writeSaved(t, wow, "A", bisLines(4, 1000))
	e.bisTick(bisNow) // 4: too slow
	if e.bisSize != 2 || e.bisFailures != 0 || len(e.bisQueue) != 4 {
		t.Fatalf("size %d failures %d queue %d", e.bisSize, e.bisFailures, len(e.bisQueue))
	}
	e.bisTick(bisNow)
	e.bisTick(bisNow)
	if len(e.bisQueue) != 0 || e.bisSize != maxBis {
		t.Fatalf("queue %d size %d", len(e.bisQueue), e.bisSize)
	}
}
