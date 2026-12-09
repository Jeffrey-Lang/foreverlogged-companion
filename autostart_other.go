//go:build !windows && !darwin

package main

import "errors"

func autostartEnabled() bool { return false }

func setAutostart(bool) error { return errors.New("not supported on this system") }
