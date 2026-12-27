//go:build windows

package core

import (
	"errors"
	"unsafe"

	"golang.org/x/sys/windows"
)

// runningPrograms lists the program file of every running program this user may ask it of. The list of programs comes
// from a snapshot of the system's process list; per program the companion asks for the path of its program file and
// nothing else, with the least a program can be asked with (PROCESS_QUERY_LIMITED_INFORMATION: no memory, no
// handles, no command line). A program of another user or of the system does not answer, and is left out.
func runningPrograms() ([]string, error) {
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil, err
	}
	defer windows.CloseHandle(snapshot)
	var entry windows.ProcessEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	var list []string
	buf := make([]uint16, windows.MAX_LONG_PATH)
	for err = windows.Process32First(snapshot, &entry); err == nil; err = windows.Process32Next(snapshot, &entry) {
		if entry.ProcessID == 0 {
			continue // the system's idle process: no program
		}
		process, denied := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, entry.ProcessID)
		if denied != nil {
			continue // not this user's to ask
		}
		size := uint32(len(buf))
		if windows.QueryFullProcessImageName(process, 0, &buf[0], &size) == nil {
			list = append(list, windows.UTF16ToString(buf[:size]))
		}
		_ = windows.CloseHandle(process)
	}
	if !errors.Is(err, windows.ERROR_NO_MORE_FILES) {
		return nil, err // the list broke off: what it holds says nothing about what it lacks
	}
	if len(list) == 0 {
		return nil, errNoPrograms
	}
	return list, nil
}
