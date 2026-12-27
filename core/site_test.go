package core

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	actionsPath = "/api/companion/actions"
	outboxPath  = "/api/companion/outbox"
	syncPath    = "/api/companion/sync"
	stampPath   = "/api/companion/stamp"
)

// fakeSite is a site for the tests: it answers the companion's routes the way the real one does and remembers what it
// was asked. Tests change it through set and read it through the methods, so the handler never races with them.
type fakeSite struct {
	*httptest.Server
	mu     sync.Mutex
	order  []string            // the path of every request, in order
	bodies map[string][]string // the request bodies per path
	// What the site answers:
	text   string            // its text for /sync
	stamp  string            // its stamp; "" makes /stamp a 404, as on a site that has none yet
	refuse map[string]string // an action or signup id it refuses, with the reason
	silent map[string]bool   // an action id it gives no outcome for
	heavy  map[string]bool   // an action id that makes a request too big for it: it answers 413
	status map[string]int    // a path that answers this status instead
	raw    map[string]string // a path that answers 200 with this body instead
	// during, when set, runs while a request is under way, before the site answers it: what happens meanwhile.
	during func(path string)
}

func newFakeSite(t *testing.T) *fakeSite {
	t.Helper()
	s := &fakeSite{
		bodies: map[string][]string{}, refuse: map[string]string{}, status: map[string]int{}, raw: map[string]string{},
		silent: map[string]bool{}, heavy: map[string]bool{},
		text: "FS1^1800000000^Tamsin\ng^ashen-vale^Ashen Vale^raider^1\nc^ashen-vale^Bronwyn^MAGE^60",
	}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		path := r.URL.Path
		s.mu.Lock()
		during := s.during
		s.mu.Unlock()
		if during != nil {
			during(path)
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		s.order = append(s.order, path)
		s.bodies[path] = append(s.bodies[path], string(body))
		w.Header().Set("Content-Type", "application/json")
		if r.Header.Get("Authorization") != "Bearer flc_x" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":"This companion is not linked (any more)."}`))
			return
		}
		if st := s.status[path]; st != 0 {
			w.WriteHeader(st)
			_, _ = w.Write([]byte(`{"error":"no"}`))
			return
		}
		if raw, ok := s.raw[path]; ok {
			_, _ = w.Write([]byte(raw))
			return
		}
		switch path {
		case actionsPath, outboxPath:
			var in struct {
				Entries []struct {
					ID string `json:"id"`
				} `json:"entries"`
			}
			_ = json.Unmarshal(body, &in)
			type answer struct {
				ID    string `json:"id"`
				OK    bool   `json:"ok"`
				Error string `json:"error,omitempty"`
			}
			out := []answer{}
			for i, e := range in.Entries {
				if s.heavy[e.ID] {
					w.WriteHeader(http.StatusRequestEntityTooLarge)
					return
				}
				if i == 50 {
					break // the site reads at most 50
				}
				if s.silent[e.ID] {
					continue
				}
				reason, refused := s.refuse[e.ID]
				out = append(out, answer{ID: e.ID, OK: !refused, Error: reason})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"results": out})
		case syncPath:
			_ = json.NewEncoder(w).Encode(map[string]string{"text": s.text})
		case stampPath:
			if s.stamp == "" {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]string{"stamp": s.stamp})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(s.Close)
	return s
}

// set changes what the site answers.
func (s *fakeSite) set(change func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	change()
}

// hits is how many requests a path got.
func (s *fakeSite) hits(path string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.bodies[path])
}

// asked lists the paths of the requests so far, without the /api/companion/ in front.
func (s *fakeSite) asked() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return strings.ReplaceAll(strings.Join(s.order, " "), "/api/companion/", "")
}

// body is the body of the nth request (from 0) to a path.
func (s *fakeSite) body(path string, n int) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if n >= len(s.bodies[path]) {
		return ""
	}
	return s.bodies[path][n]
}

// idsIn lists the ids of the entries in a request body.
func idsIn(body string) []string {
	var in struct {
		Entries []struct {
			ID string `json:"id"`
		} `json:"entries"`
	}
	_ = json.Unmarshal([]byte(body), &in)
	out := []string{}
	for _, e := range in.Entries {
		out = append(out, e.ID)
	}
	return out
}

// raidID is the id of a planned raid on the site.
const raidID = "15dec0f0-7ade-4994-b93f-2e1e90d00b34"

// savedFile is a saved variables file as the game writes it, with these lines in the old outbox and in the actions.
func savedFile(outbox, actions []string) string {
	return "\r\nForeverLoggedDB = {\r\n[\"hide\"] = false,\r\n}\r\n" +
		"ForeverLoggedOutbox = \"" + strings.Join(outbox, "~") + "\"\r\n" +
		"ForeverLoggedActions = \"" + strings.Join(actions, "~") + "\"\r\n"
}

func actionsFile(actions ...string) string { return savedFile(nil, actions) }

// signup is a signup action for the raid: going, with a note.
func signup(id string) string {
	return id + "^signup^1798300000^Bronwyn^" + raidID + "^going^^15 min late"
}

// savedOf reads the saved variables of a game folder as a round does, for the tests of one reader or sender.
func savedOf(wow string) saved {
	s, _, _ := readSaved(wow, lookAt(wow))
	return s
}

// gameFolder is a game folder with the addon in it, and settings that are saved in a temporary file.
func gameFolder(t *testing.T) string {
	t.Helper()
	wow := t.TempDir()
	addon := filepath.Join(wow, "Interface", "AddOns", "ForeverLogged")
	if err := os.MkdirAll(addon, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(addon, "ForeverLogged.toc"), []byte("## Title: ForeverLogged\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FOREVERLOGGED_CONFIG", filepath.Join(t.TempDir(), "companion.json"))
	return wow
}

// siteEngine is an engine linked to server, with a game folder that has the addon.
func siteEngine(t *testing.T, server string) (*Engine, string) {
	t.Helper()
	wow := gameFolder(t)
	if err := saveConfig(Config{Server: server, Token: "flc_x", WoW: wow}); err != nil {
		t.Fatal(err)
	}
	return NewEngine(nil), wow
}

// dataOf is the data file the companion wrote for the addon.
func dataOf(t *testing.T, wow string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(wow, "Interface", "AddOns", "ForeverLogged", "CompanionData.lua"))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// settle lets the engine find the saved variables changed and, a second later, at rest, as the fast loop does: the
// round after it reads them. The test's clock (setClock) moves that second on.
func settle(e *Engine, clock *time.Time) {
	e.watchTick(*clock)
	*clock = clock.Add(savedSettle)
	e.watchTick(*clock)
	poked(e)
}

// poked tells whether a round was asked for since the last call.
func poked(e *Engine) bool {
	select {
	case <-e.wake:
		return true
	default:
		return false
	}
}
