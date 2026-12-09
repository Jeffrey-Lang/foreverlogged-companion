//go:build !windows && !darwin

package main

import "errors"

func canSelfUpdate() bool { return false }

func stableLocation() bool { return false }

func applyUpdate(string) error { return errors.New("not supported on this system") }
