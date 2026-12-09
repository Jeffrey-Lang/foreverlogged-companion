//go:build windows

package main

import (
	"os/exec"
	"syscall"
)

func canSelfUpdate() bool { return true }

// stableLocation: on Windows the installer puts the program in its own folder.
func stableLocation() bool { return true }

// applyUpdate runs the downloaded installer without its windows. It closes this program,
// replaces it and starts the new version in the background.
func applyUpdate(installer string) error {
	cmd := exec.Command(installer, "/S")
	// Detached, so it outlives this program.
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: 0x00000008 | 0x00000200}
	return cmd.Start()
}
