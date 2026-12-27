package core

import (
	"os"
	"path/filepath"
	"time"
)

// The game writes an addon's saved variables only at /reload and at logout. The fast loop looks every WatchEvery
// whether a ForeverLogged.lua changed and asks for a round when one did, so what the player did in game is on the site
// a few seconds after the reload instead of at the next 30-second round. The game may still be writing when the change
// shows (it replaces the file and keeps the old one as .bak), so a change counts only once every file has looked the
// same for savedSettle. Until then rounds leave the saved variables alone (plan.busy): a file read half looks like an
// addon that dropped its entries. A round looks too, before it reads, into the same memory: it does not depend on the
// fast loop, which may be held up, to find the files at rest. The real pulls and the BIS places keep their own look at
// these files (marks.go, bis.go).

// WatchEvery is how often the companion looks whether the game wrote its saved variables.
const WatchEvery = time.Second

// savedSettle is how long the saved variables must have looked the same before they are read.
const savedSettle = time.Second

// savedWatch remembers how the saved variables files looked. The fast loop and the rounds share it.
type savedWatch struct {
	looked bool                // false until the first look
	files  map[string]fileLook // how each file looked at the last look
	since  time.Time           // since when they have looked like that
	fresh  bool                // they changed, and nobody was told yet that they settled
}

// see takes in how the files look now. It answers whether they are at rest (rest): the same as at an earlier look,
// and for savedSettle when they changed. That they settled after a change is told once (settled), and so is the
// change itself (changed). At the first look nothing is known of a write, so the files count as at rest: the round at
// the start reads them.
func (w *savedWatch) see(looks map[string]fileLook, now time.Time) (rest, settled, changed bool) {
	switch {
	case !w.looked:
		w.looked, w.files, w.since = true, looks, now
		return true, false, false
	case !sameLooks(looks, w.files):
		w.files, w.since, w.fresh = looks, now, true
		return false, false, true
	case !w.fresh:
		return true, false, false
	case now.Sub(w.since) < savedSettle:
		return false, false, false
	}
	w.fresh = false
	return true, true, false
}

// look takes one look at the saved variables for see, and answers whether they settled.
func (w *savedWatch) look(wow string, now time.Time) bool {
	_, settled, _ := w.see(lookAt(wow), now)
	return settled
}

// watchTick is the fast loop's look at the saved variables: it asks for a round once a change has settled. A change of
// the saved variables or of the game's chat log is also a sign that the player is around (stamp.go). The chat log is
// only looked at here (its time and size), never opened.
func (e *Engine) watchTick(now time.Time) {
	e.mu.Lock()
	wow, token := e.cfg.WoW, e.cfg.Token
	e.mu.Unlock()
	if wow == "" || token == "" {
		return
	}
	looks := lookAt(wow)
	var chat fileLook
	if st, err := os.Stat(filepath.Join(wow, "Logs", "WoWChatLog.txt")); err == nil {
		chat = fileLook{mod: st.ModTime(), size: st.Size()}
	}
	chatted := e.chatLooked && (!chat.mod.Equal(e.chatLook.mod) || chat.size != e.chatLook.size)
	e.chatLooked, e.chatLook = true, chat
	e.mu.Lock()
	_, settled, changed := e.saved.see(looks, now)
	if changed || chatted {
		e.signAt = now
	}
	e.mu.Unlock()
	if settled {
		e.poke()
	}
}

// tick is one turn of the fast loop: a look at the saved variables every time, and every MarksEvery the real pulls,
// the BIS places and the site's stamp, after a look (every gameEvery) whether the game runs. What these remember is
// only touched on the goroutine that calls tick.
func (e *Engine) tick(now time.Time) {
	e.watchTick(now)
	if now.Sub(e.slowAt) < MarksEvery {
		return
	}
	e.slowAt = now
	e.gameTick(now)
	e.marksTick(now)
	e.bisTick(now)
	e.stampTick(now)
}
