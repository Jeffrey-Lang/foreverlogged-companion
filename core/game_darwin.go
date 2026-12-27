//go:build darwin

package core

import (
	"context"
	"os/exec"
	"time"
)

// runningPrograms lists the program file of every running program of this user, as ps gives it. ps is asked for that
// one column: -o comm= prints the path of the program file and nothing else, -x adds the programs without a terminal
// (a game is one), and without -a the programs of other users stay out. -ww keeps a long path whole.
func runningPrograms() ([]string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "/bin/ps", "-x", "-ww", "-o", "comm=").Output()
	if err != nil {
		return nil, err
	}
	list := psPaths(string(out))
	if len(list) == 0 {
		return nil, errNoPrograms
	}
	return list, nil
}
