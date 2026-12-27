package core

import (
	"os"
	"time"
)

// The game writes an addon's saved variables only at /reload and at logout. The fast loop looks every WatchEvery
// whether a ForeverLogged.lua changed and asks for a round when one did, so what the player did in game is on the site
// a few seconds after the reload instead of at the next 30-second round. The game may still be writing when the change
// shows (it replaces the file and keeps the old one as .bak), so a change counts only once every file has looked the
// same for savedSettle. Until then rounds leave the saved variables alone (plan.busy): a file read half looks like an
// addon that dropped its entries. A round also looks for itself before it reads, and leaves them alone when a file is
// not as the fast loop last saw it. The real pulls and the BIS places keep their own look at these files (marks.go,
// bis.go).

// WatchEvery is how often the companion looks whether the game wrote its saved variables.
const WatchEvery = time.Second

// savedSettle is how long the saved variables must have looked the same before they are read.
const savedSettle = time.Second

// fileLook is how a file looked: when it was written and how big it was.
type fileLook struct {
	mod  time.Time
	size int64
}

// savedWatch remembers how the saved variables files looked. Only the fast loop touches it.
type savedWatch struct {
	looked bool                // false until the first look
	files  map[string]fileLook // how each file looked at the last look
	since  time.Time           // since when they have looked like that
	fresh  bool                // they changed, and no round was asked for it yet
}

// lookAt notes how every account's saved variables file looks now. A file that is not there is not in it.
func lookAt(wow string) map[string]fileLook {
	out := map[string]fileLook{}
	for _, f := range savedFiles(wow) {
		if st, err := os.Stat(f); err == nil {
			out[f] = fileLook{mod: st.ModTime(), size: st.Size()}
		}
	}
	return out
}

func sameLooks(a, b map[string]fileLook) bool {
	if len(a) != len(b) {
		return false
	}
	for f, x := range a {
		y, ok := b[f]
		if !ok || !x.mod.Equal(y.mod) || x.size != y.size {
			return false
		}
	}
	return true
}

// look takes one look at the saved variables. It answers true once per change: when the files have looked the same for
// savedSettle after they changed. The first look only notes what is there: the round at the start reads that anyway.
func (w *savedWatch) look(wow string, now time.Time) bool {
	cur := lookAt(wow)
	switch {
	case !w.looked:
		w.looked, w.files, w.since = true, cur, now
	case !sameLooks(cur, w.files):
		w.files, w.since, w.fresh = cur, now, true
	case w.fresh && now.Sub(w.since) >= savedSettle:
		w.fresh = false
		return true
	}
	return false
}

// watchTick is the fast loop's look at the saved variables: it tells the rounds whether the game is writing them, and
// asks for a round once a change has settled.
func (e *Engine) watchTick(now time.Time) {
	e.mu.Lock()
	wow, token := e.cfg.WoW, e.cfg.Token
	e.mu.Unlock()
	if wow == "" || token == "" {
		return
	}
	settled := e.saved.look(wow, now)
	e.mu.Lock()
	e.savedBusy, e.savedLooks = e.saved.fresh, e.saved.files
	e.mu.Unlock()
	if settled {
		e.poke()
	}
}

// tick is one turn of the fast loop: a look at the saved variables every time, and every MarksEvery the real pulls,
// the BIS places and the site's stamp. What these remember is only touched on the goroutine that calls tick.
func (e *Engine) tick(now time.Time) {
	e.watchTick(now)
	if now.Sub(e.slowAt) < MarksEvery {
		return
	}
	e.slowAt = now
	e.marksTick(now)
	e.bisTick(now)
	e.stampTick(now)
}
