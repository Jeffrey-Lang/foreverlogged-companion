package core

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func writeSaved(t *testing.T, wow, account, body string) {
	t.Helper()
	dir := filepath.Join(wow, "WTF", "Account", account, "SavedVariables")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "ForeverLogged.lua"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestReadReport(t *testing.T) {
	wow := t.TempDir()
	writeSaved(t, wow, "A", "ForeverLoggedDB = {}\nForeverLoggedReport = \"FR1^1.6.0~C^Jef Dev^MAGE^60^Exsul^1800000000\"\n")
	writeSaved(t, wow, "B", "ForeverLoggedReport = \"FR1^1.6.0~C^Ann Alt^PRIEST^60^Exsul^1800000000\"\n")
	writeSaved(t, wow, "C", "ForeverLoggedOutbox = \"\"\n")
	want := "FR1^1.6.0~C^Jef Dev^MAGE^60^Exsul^1800000000~FR1^1.6.0~C^Ann Alt^PRIEST^60^Exsul^1800000000"
	if got := readReport(savedOf(wow)); got != want {
		t.Errorf("readReport = %q, want %q", got, want)
	}
	if got := readReport(savedOf(t.TempDir())); got != "" {
		t.Errorf("readReport of an empty folder = %q, want nothing", got)
	}
}

func TestSendReportOnlyWhenChanged(t *testing.T) {
	posts := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/companion/report" || r.Header.Get("Authorization") != "Bearer flc_x" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		posts++
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"saved":["Jef Dev"],"refused":[]}`))
	}))
	defer srv.Close()

	wow := t.TempDir()
	writeSaved(t, wow, "A", "ForeverLoggedReport = \"FR1^1.6.0~C^Jef Dev^MAGE^60^Exsul^1800000000\"\n")
	c := Config{Server: srv.URL, Token: "flc_x", WoW: wow}
	if n, _, err := sendReport(&c, savedOf(c.WoW)); err != nil || n != 1 {
		t.Fatalf("first send = %d, %v; want 1, nil", n, err)
	}
	if n, _, err := sendReport(&c, savedOf(c.WoW)); err != nil || n != 0 || posts != 1 {
		t.Fatalf("second send = %d, %v with %d posts; want 0, nil with 1 post", n, err, posts)
	}
}

const sample = "FR1^1.6.0~C^Jef Dev^MAGE^60^Exsul^1800000000"

// reportServer answers every report with the given status and body, and records the bodies it got.
func reportServer(t *testing.T, status int, body string, got *[]string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Text string }
		_ = json.NewDecoder(r.Body).Decode(&in)
		*got = append(*got, in.Text)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func reportConfig(t *testing.T, srv string) Config {
	wow := t.TempDir()
	writeSaved(t, wow, "A", "ForeverLoggedReport = \""+sample+"\"\n")
	return Config{Server: srv, Token: "flc_x", WoW: wow}
}

func TestSendReportBodyAndChange(t *testing.T) {
	var got []string
	srv := reportServer(t, 200, `{"saved":["Jef Dev"],"refused":[]}`, &got)
	c := reportConfig(t, srv.URL)
	if _, _, err := sendReport(&c, savedOf(c.WoW)); err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0] != sample {
		t.Fatalf("posted texts = %q, want [%q]", got, sample)
	}
	changed := sample + "~FR1^1.6.0~C^Ann Alt^PRIEST^60^Exsul^1800000000"
	writeSaved(t, c.WoW, "A", "ForeverLoggedReport = \""+changed+"\"\n")
	if _, _, err := sendReport(&c, savedOf(c.WoW)); err != nil || len(got) != 2 || got[1] != changed {
		t.Fatalf("changed text: err %v, posts %q", err, got)
	}
}

func TestSendReportUnlinked(t *testing.T) {
	var got []string
	srv := reportServer(t, 401, `{}`, &got)
	c := reportConfig(t, srv.URL)
	if _, _, err := sendReport(&c, savedOf(c.WoW)); !errors.Is(err, errUnlinked) {
		t.Fatalf("err = %v, want errUnlinked", err)
	}
}

func TestSendReportRetriesOn404And500(t *testing.T) {
	for _, status := range []int{404, 429, 503} {
		var got []string
		srv := reportServer(t, status, `{}`, &got)
		c := reportConfig(t, srv.URL)
		for i := 0; i < 2; i++ {
			if n, notes, err := sendReport(&c, savedOf(c.WoW)); n != 0 || notes != nil || err != nil {
				t.Fatalf("%d: send = %d, %v, %v", status, n, notes, err)
			}
		}
		if c.ReportHash != "" || len(got) != 2 {
			t.Errorf("%d: hash %q, posts %d; want empty hash and 2 posts", status, c.ReportHash, len(got))
		}
	}
}

func TestSendReportRefusedByStatusIsNotRepeated(t *testing.T) {
	var got []string
	srv := reportServer(t, 413, `{}`, &got)
	c := reportConfig(t, srv.URL)
	n, notes, err := sendReport(&c, savedOf(c.WoW))
	want := "The site did not take your characters (it answered 413)."
	if n != 0 || err != nil || len(notes) != 1 || notes[0] != want {
		t.Fatalf("send = %d, %q, %v; want 0, [%q], nil", n, notes, err, want)
	}
	if c.ReportHash == "" {
		t.Error("ReportHash not set")
	}
	if _, notes, _ := sendReport(&c, savedOf(c.WoW)); len(got) != 1 || notes != nil {
		t.Errorf("same text again: %d posts, notes %q; want 1 post, no notes", len(got), notes)
	}
}

func TestSendReportRefusedCharacters(t *testing.T) {
	var got []string
	srv := reportServer(t, 200, `{"saved":["A"],"refused":[{"name":"Bob","error":"not in a guild"}]}`, &got)
	c := reportConfig(t, srv.URL)
	n, notes, err := sendReport(&c, savedOf(c.WoW))
	if n != 1 || err != nil || len(notes) != 1 || notes[0] != "A character was not saved: Bob: not in a guild" {
		t.Fatalf("send = %d, %q, %v", n, notes, err)
	}
}

func TestSendReportUnreachable(t *testing.T) {
	c := reportConfig(t, "http://127.0.0.1:1")
	if n, notes, err := sendReport(&c, savedOf(c.WoW)); n != 0 || notes != nil || err != nil {
		t.Fatalf("send = %d, %v, %v; want 0, nil, nil", n, notes, err)
	}
	if c.ReportHash != "" {
		t.Error("ReportHash set after an unreachable site")
	}
}
