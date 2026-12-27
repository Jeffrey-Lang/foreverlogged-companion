package core

import (
	"strings"
	"testing"
	"time"
)

// Addon 3.0 saves its actions only when the data file names a companion that reads them.
func TestDataFileNamesTheCompanion(t *testing.T) {
	c := Config{Acked: []string{"a1", "a2"}, Errors: map[string]string{"a2": "That raid has already started."}}
	file := dataFile("FS1^1800000000^Tamsin\ng^ashen-vale^Ashen Vale^raider^1", c)
	want := "-- Written by the ForeverLogged companion. Do not edit: it is overwritten.\n" +
		"ForeverLoggedCompanion = \"" + Version + "\"\n" +
		"ForeverLoggedSync = [==[\nFS1^1800000000^Tamsin\ng^ashen-vale^Ashen Vale^raider^1]==]\n" +
		"ForeverLoggedAcks = \"a1,a2\"\n" +
		"ForeverLoggedSyncErrors = [==[\na2^That raid has already started.]==]\n"
	if file != want {
		t.Fatalf("dataFile =\n%s\nwant\n%s", file, want)
	}
	// The version comes from the one place it is defined, and nothing in it can break out of the Lua string.
	defer func(old string) { Version = old }(Version)
	Version = "9.8.7-test\"\n os.exit()"
	if file := dataFile("FS1^1^x", Config{}); !strings.Contains(file, "\nForeverLoggedCompanion = \"9.8.7-testos.exit\"\n") {
		t.Fatalf("dataFile = %q", file)
	}
}

// The same thing happening again gives the newest line of the activity list a new time, instead of filling the list
// with one sentence.
func TestTheSameThingAgainRefreshesTheNewestLogLine(t *testing.T) {
	clock := setClock(t, stampNow)
	gameFolder(t)
	e := NewEngine(nil)
	updated := "Updated the addon. Type /reload in game to see it."
	e.Note("info", updated)
	*clock = stampNow.Add(5 * time.Second)
	e.Note("info", updated)
	log := e.State().Log
	if len(log) != 1 || log[0].Text != updated || log[0].At != stampNow.Add(5*time.Second).Format(time.RFC3339) {
		t.Fatalf("the same line twice: %+v", log)
	}
	// Only the newest line: with something else in between it is a line of its own again, and so is another kind.
	e.Note("ok", "Sent 1 signup to the site.")
	e.Note("info", updated)
	e.Note("warn", updated)
	if log := e.State().Log; len(log) != 4 || log[0].Kind != "warn" || log[1].Kind != "info" || log[3].Text != updated {
		t.Fatalf("after other lines: %+v", log)
	}
}
