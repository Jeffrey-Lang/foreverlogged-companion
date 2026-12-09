//go:build darwin

package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
)

// bundle is the .app this program runs from, or "" when it runs as a bare binary.
func bundle() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	if real, err := filepath.EvalSymlinks(exe); err == nil {
		exe = real
	}
	app := filepath.Dir(filepath.Dir(filepath.Dir(exe)))
	if !strings.HasSuffix(app, ".app") {
		return ""
	}
	return app
}

// canSelfUpdate: the app must sit somewhere we can replace it. macOS runs a freshly
// downloaded app from a read-only copy until it is moved to Applications.
func canSelfUpdate() bool {
	app := bundle()
	if app == "" || strings.Contains(app, "/AppTranslocation/") {
		return false
	}
	return syscall.Access(filepath.Dir(app), 2) == nil
}

// stableLocation: only start with the computer from a place the app will stay.
func stableLocation() bool {
	app := bundle()
	home, _ := os.UserHomeDir()
	return app != "" && (strings.HasPrefix(app, "/Applications/") || strings.HasPrefix(app, filepath.Join(home, "Applications")+"/"))
}

// applyUpdate unpacks the downloaded zip and swaps the app once this program has quit.
func applyUpdate(zip string) error {
	app := bundle()
	if app == "" {
		return errors.New("not running from an app")
	}
	dir := filepath.Dir(zip)
	if out, err := exec.Command("/usr/bin/ditto", "-x", "-k", zip, dir).CombinedOutput(); err != nil {
		return errors.New(strings.TrimSpace(string(out)))
	}
	fresh := filepath.Join(dir, filepath.Base(app))
	if _, err := os.Stat(filepath.Join(fresh, "Contents", "MacOS")); err != nil {
		return errors.New("the download holds no app")
	}
	script := `sleep 1
rm -rf "$1.old"
mv "$1" "$1.old" && mv "$2" "$1" && rm -rf "$1.old" || mv "$1.old" "$1"
open -n "$1" --args --hidden
`
	cmd := exec.Command("/bin/sh", "-c", script, "sh", app, fresh)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	return cmd.Start()
}
