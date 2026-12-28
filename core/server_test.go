package core

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// On 28 December 2026 the site moved from its first address to foreverlogged.com. The first address still answers the
// companion, so a companion that keeps it goes on working. From 1.7.1 the companion talks to the site's own address: a
// new one from the start, and one that has the first address in its settings from its next start. It is the same site
// at another address, so the link with the account and what the site already took stay as they are.
func TestTheCompanionTalksToTheSitesOwnAddress(t *testing.T) {
	const own, first = "https://foreverlogged.com", "https://forever-logged.jefdev.nl"
	path := filepath.Join(t.TempDir(), "ForeverLogged", "companion.json")
	t.Setenv("FOREVERLOGGED_CONFIG", path)

	if got := loadConfig().Server; got != own {
		t.Fatalf("a companion without settings talks to %q, want %q", got, own)
	}

	before := Config{Server: first, Token: "flc_x", WoW: "/games/wow", ReportHash: "abc", Acked: []string{"a1"}, Errors: map[string]string{}}
	if err := saveConfig(before); err != nil {
		t.Fatal(err)
	}
	got := loadConfig()
	if got.Server != own {
		t.Fatalf("settings of before the move load with %q, want %q", got.Server, own)
	}
	if got.Token != "flc_x" || got.WoW != "/games/wow" || got.ReportHash != "abc" || strings.Join(got.Acked, ",") != "a1" {
		t.Fatalf("the move must leave the link and what was sent alone: %+v", got)
	}

	// An engine that starts on those settings shows the new address, keeps the link, and writes the new address down.
	e := NewEngine(nil)
	if s := e.State(); s.Server != own {
		t.Fatalf("the window shows %q, want %q", s.Server, own)
	}
	e.MarkStarted()
	saved, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(saved), `"server": "`+own+`"`) || strings.Contains(string(saved), first) || !strings.Contains(string(saved), `"token": "flc_x"`) {
		t.Fatalf("the settings on disk after a start:\n%s", saved)
	}

	// An address somebody chose themselves stays.
	for _, chosen := range []string{"http://127.0.0.1:3000", "https://staging.example.test", first + "/elsewhere"} {
		if err := saveConfig(Config{Server: chosen, Token: "flc_x", Errors: map[string]string{}}); err != nil {
			t.Fatal(err)
		}
		if got := loadConfig().Server; got != chosen {
			t.Fatalf("a chosen address %q loads as %q", chosen, got)
		}
	}
}
