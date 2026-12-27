//go:build !windows && !darwin

package core

// runningPrograms is not there on other systems: the game runs on Windows and macOS. The companion then cannot tell
// whether the game runs, and the other signs decide.
func runningPrograms() (running, error) { return running{}, errNoPrograms }
