//go:build darwin

package core

import (
	"context"
	"os/exec"
	"time"
)

// runningPrograms lists where the program file of every running program of this user lies, as ps gives it. ps is
// asked for that one column: -o comm= prints the path of the program file and nothing else, -x adds the programs
// without a terminal (a game is one), and without -a the programs of other users stay out. -ww keeps a long path
// whole. No program is opened or asked anything.
func runningPrograms() (running, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "/bin/ps", "-x", "-ww", "-o", "comm=").Output()
	if err != nil {
		return running{}, err
	}
	list := psPaths(string(out))
	if len(list) == 0 {
		return running{}, errNoPrograms
	}
	return running{paths: list}, nil
}
