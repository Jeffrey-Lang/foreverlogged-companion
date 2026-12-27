// The console version of the companion: the same syncing as the window app, as lines of text.
// Mostly for testing: go run ./cmd/console -server http://localhost:3000 -wow <folder> -once
package main

import (
	"flag"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"sync"
	"time"

	"foreverlogged/companion/core"
)

func main() {
	server := flag.String("server", "", "address of the ForeverLogged site")
	wow := flag.String("wow", "", "path of the World of Warcraft folder")
	once := flag.Bool("once", false, "sync once and stop")
	noBrowser := flag.Bool("no-browser", false, "do not open the browser when linking")
	flag.Parse()

	fmt.Println("ForeverLogged companion " + core.Version + " (console)")
	var last []core.LogLine // the log as it was when it was printed last
	code := ""
	var engine *core.Engine
	var printMu sync.Mutex // the engine calls back from more than one goroutine
	print := func() {
		printMu.Lock()
		defer printMu.Unlock()
		if engine == nil {
			return
		}
		s := engine.State()
		if s.LinkCode != "" && s.LinkCode != code {
			code = s.LinkCode
			fmt.Println("\n  Your code:  " + s.LinkCode + "\n  Approve it here: " + s.LinkURL + "\n")
		}
		// The log is newest first.
		fresh := newLines(last, s.Log)
		for i := len(fresh) - 1; i >= 0; i-- {
			fmt.Println(time.Now().Format("15:04:05") + "  " + fresh[i].Text)
		}
		last = s.Log
	}
	engine = core.NewEngine(print)
	if *server != "" {
		engine.SetServer(*server)
	}
	if *wow != "" && !engine.SetWoW(*wow) {
		fmt.Println("There is no _forever_ folder with Interface in " + *wow)
		os.Exit(1)
	}
	if !*noBrowser {
		engine.OpenURL = func(url string) {
			name, args := "xdg-open", []string{url}
			switch runtime.GOOS {
			case "windows":
				name, args = "rundll32", []string{"url.dll,FileProtocolHandler", url}
			case "darwin":
				name = "open"
			}
			_ = exec.Command(name, args...).Start()
		}
	}
	s := engine.State()
	if s.WoW == "" {
		fmt.Println("World of Warcraft: Forever was not found. Pass its folder with -wow.")
		os.Exit(1)
	}
	if !s.Linked {
		engine.Link()
		for !engine.State().Linked {
			time.Sleep(time.Second)
			if st := engine.State(); st.Status == "unlinked" {
				fmt.Println(st.Message)
				os.Exit(1)
			}
		}
	}
	if *once {
		if err := engine.Once(); err != nil {
			fmt.Println(err)
			os.Exit(1)
		}
		fmt.Println("In sync.")
		return
	}
	engine.Run()
}

// newLines returns the lines of log (newest first) that came after prev, the log as it was before. The log keeps only
// its newest 40 lines, so its length says nothing once it is full: the new lines are those in front of the line that
// was the newest of prev, with the older ones below it as they were. That line itself may have a new time: the same
// thing happened again, and it counts as new once more.
func newLines(prev, log []core.LogLine) []core.LogLine {
	if len(prev) == 0 {
		return log
	}
	for k := range log {
		rest := log[k+1:]
		if log[k].Kind != prev[0].Kind || log[k].Text != prev[0].Text || len(rest) > len(prev)-1 {
			continue
		}
		same := true
		for i := range rest {
			if rest[i] != prev[i+1] {
				same = false
				break
			}
		}
		if !same {
			continue
		}
		if log[k].At != prev[0].At {
			return log[:k+1]
		}
		return log[:k]
	}
	return log
}
