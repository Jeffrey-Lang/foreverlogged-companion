package core

import (
	"strings"
	"testing"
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
