//go:build windows

package core

import (
	"errors"
	"unsafe"

	"golang.org/x/sys/windows"
)

// runningPrograms lists the name of the program file of every running program, from a snapshot of the system's
// process list. That is all it reads: the name the list itself holds for each program ("Wow.exe"). No program is
// opened or asked anything, so nothing of this can look to the game's own guard like a program reaching into the
// game. The only thing opened and closed here is the snapshot, which is the companion's own.
func runningPrograms() (running, error) {
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return running{}, err
	}
	defer windows.CloseHandle(snapshot)
	var entry windows.ProcessEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	var names []string
	for err = windows.Process32First(snapshot, &entry); err == nil; err = windows.Process32Next(snapshot, &entry) {
		if name := windows.UTF16ToString(entry.ExeFile[:]); name != "" {
			names = append(names, name)
		}
	}
	if !errors.Is(err, windows.ERROR_NO_MORE_FILES) {
		return running{}, err // the list broke off: what it holds says nothing about what it lacks
	}
	if len(names) == 0 {
		return running{}, errNoPrograms
	}
	return running{names: names}, nil
}
