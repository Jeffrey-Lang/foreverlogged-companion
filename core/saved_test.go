package core

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// oldSignup is a signup as an addon before 3.0 saves it in its outbox.
const oldSignup = "6b2f1c00beef^Bronwyn^" + raidID + "^going^1798300000"

// A game folder whose path holds a character that means something in a file pattern, such as "Games [SSD]": the saved
// variables are found all the same.
func TestSavedFilesInAFolderWithBrackets(t *testing.T) {
	wow := filepath.Join(t.TempDir(), "Games [SSD]", "World of Warcraft", "_forever_")
	everything := savedFile([]string{oldSignup}, []string{signup("a1")}) +
		"ForeverLoggedReport = \"FR1^3.0.0~C^Bronwyn^MAGE^60^Ashen Vale^1800000000\"\r\n" +
		"ForeverLoggedMarks = \"Bronwyn-1800000000^Bronwyn^1800000000^0\"\r\n" +
		"ForeverLoggedBis = \"19019^warrior_fury^1^1798000000^Thunderfury^5\"\r\n" +
		lootFile(award(1, 1))
	writeSaved(t, wow, "B", everything)
	writeSaved(t, wow, "A", actionsFile())
	// An account that never loaded the addon, and a file where an account's folder is expected.
	if err := os.MkdirAll(filepath.Join(wow, "WTF", "Account", "C", "SavedVariables"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wow, "WTF", "Account", "notes.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	want := []string{savedPath(wow, "A"), savedPath(wow, "B")}
	if got := savedFiles(wow); !reflect.DeepEqual(got, want) {
		t.Fatalf("savedFiles = %q, want %q", got, want)
	}
	actions, _ := readActions(wow)
	if len(readOutbox(wow)) != 1 || len(actions) != 1 || readReport(wow) == "" || len(readLoot(wow)) != 1 || len(readSavedMarks(wow)) != 1 || len(readSavedBis(wow)) != 1 || len(lookAt(wow)) != 2 {
		t.Fatalf("outbox %d, actions %d, report %q, loot %d, marks %d, bis %d, looks %d", len(readOutbox(wow)), len(actions), readReport(wow),
			len(readLoot(wow)), len(readSavedMarks(wow)), len(readSavedBis(wow)), len(lookAt(wow)))
	}
	// A folder without the game's accounts has none.
	if got := savedFiles(t.TempDir()); len(got) != 0 {
		t.Fatalf("an empty folder: %q", got)
	}
}
