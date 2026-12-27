//go:build darwin

package core

import (
	"os"
	"path/filepath"
	"testing"
)

// The real list, once: this test is a running program itself, so its own program file must be in the list, and a
// folder it lies in counts as a folder with a running program.
func TestRunningProgramsListsThisProgram(t *testing.T) {
	r, err := runningPrograms()
	if err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	folders := []string{filepath.Dir(exe)}
	if real, err := filepath.EvalSymlinks(exe); err == nil {
		folders = append(folders, filepath.Dir(real))
	}
	// The list itself is not printed: it is what runs on this computer.
	if !gameAmong(r.paths, folders, nil) {
		t.Fatalf("%d programs listed, and this test (%s) is not among them", len(r.paths), filepath.Base(exe))
	}
	if gameAmong(r.paths, []string{filepath.Join(filepath.Dir(exe), "no such folder")}, nil) {
		t.Fatal("a program was found in a folder that does not exist")
	}
	if len(r.names) != 0 {
		t.Fatalf("ps gives paths: %d bare names were listed next to them", len(r.names))
	}
}
