package main

import (
	"os"
	"sync"
	"time"

	"foreverlogged/companion/core"
)

// updater looks for a newer release now and then, and installs it when asked or when
// automatic updates are on.
type updater struct {
	mu       sync.Mutex
	engine   *core.Engine
	quit     func()
	onChange func()
	found    *core.Release
	busy     bool
	problem  string
}

func (u *updater) state() (version string, busy bool, problem string, can bool) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.found != nil {
		version = u.found.Version
	}
	return version, u.busy, u.problem, canSelfUpdate()
}

func (u *updater) check() {
	rel, err := core.CheckUpdate()
	if err != nil || rel == nil {
		return
	}
	u.mu.Lock()
	first := u.found == nil || u.found.Version != rel.Version
	u.found = rel
	u.mu.Unlock()
	if first {
		u.engine.Note("info", "Version "+rel.Version+" is available.")
	}
	u.onChange()
	if auto, _, _ := u.engine.Prefs(); auto && canSelfUpdate() {
		u.install()
	}
}

// install downloads the release, starts the installer (or swaps the app on a Mac) and quits.
func (u *updater) install() {
	u.mu.Lock()
	rel := u.found
	if rel == nil || u.busy {
		u.mu.Unlock()
		return
	}
	u.busy, u.problem = true, ""
	u.mu.Unlock()
	u.onChange()

	fail := func(msg string) {
		u.mu.Lock()
		u.busy, u.problem = false, msg
		u.mu.Unlock()
		u.engine.Note("error", msg)
	}
	path, err := rel.Download()
	if err != nil {
		fail("Downloading version " + rel.Version + " failed: " + err.Error())
		return
	}
	if err := applyUpdate(path); err != nil {
		fail("Installing version " + rel.Version + " failed: " + err.Error())
		return
	}
	u.engine.Note("info", "Installing version "+rel.Version+"...")
	// The installer takes over from here and starts the new version.
	time.Sleep(500 * time.Millisecond)
	u.quit()
}

func (u *updater) run() {
	if os.Getenv("FOREVERLOGGED_NO_UPDATE") != "" {
		return
	}
	time.Sleep(20 * time.Second)
	for {
		u.check()
		time.Sleep(6 * time.Hour)
	}
}
