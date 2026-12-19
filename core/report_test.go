package core

import (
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
	if got := readReport(wow); got != want {
		t.Errorf("readReport = %q, want %q", got, want)
	}
	if got := readReport(t.TempDir()); got != "" {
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
	if n, err := sendReport(&c); err != nil || n != 1 {
		t.Fatalf("first send = %d, %v; want 1, nil", n, err)
	}
	if n, err := sendReport(&c); err != nil || n != 0 || posts != 1 {
		t.Fatalf("second send = %d, %v with %d posts; want 0, nil with 1 post", n, err, posts)
	}
}
