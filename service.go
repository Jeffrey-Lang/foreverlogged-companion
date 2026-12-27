package main

import (
	"strings"

	"github.com/wailsapp/wails/v3/pkg/application"

	"foreverlogged/companion/core"
)

// Companion is what the window can ask of the program.
type Companion struct {
	engine  *core.Engine
	app     *application.App
	updater *updater
}

// View is the state the window draws.
type View struct {
	State     core.State `json:"state"`
	Autostart bool       `json:"autostart"`
	// AutoUpdate: install new versions without asking.
	AutoUpdate bool `json:"autoUpdate"`
	// Update is the newer version that was found, if any.
	Update string `json:"update"`
	// Updating: that version is being downloaded and installed right now.
	Updating bool `json:"updating"`
	// CanUpdate is false when the program sits somewhere it cannot replace itself.
	CanUpdate bool `json:"canUpdate"`
}

func (c *Companion) View() View {
	auto, _, _ := c.engine.Prefs()
	version, busy, _, can := c.updater.state()
	return View{State: c.engine.State(), Autostart: autostartEnabled(), AutoUpdate: auto, Update: version, Updating: busy, CanUpdate: can}
}

func (c *Companion) SetAutoUpdate(on bool) { c.engine.SetAutoUpdate(on) }

// InstallUpdate installs the version that was found and restarts.
func (c *Companion) InstallUpdate() { go c.updater.install() }

func (c *Companion) Link()       { c.engine.Link() }
func (c *Companion) CancelLink() { c.engine.CancelLink() }
func (c *Companion) Unlink()     { c.engine.Unlink() }
func (c *Companion) SyncNow()    { c.engine.SyncNow() }

// Touch tells the engine that the player clicked in the window: it checks with the site more often for a while.
func (c *Companion) Touch() { c.engine.Touch() }

// OpenLink opens the page to approve the code again.
func (c *Companion) OpenLink() {
	if url := c.engine.State().LinkURL; url != "" {
		_ = c.app.Browser.OpenURL(url)
	}
}

// OpenSite opens a page of the ForeverLogged site, such as /addon.
func (c *Companion) OpenSite(path string) {
	if strings.HasPrefix(path, "/") && !strings.HasPrefix(path, "//") {
		_ = c.app.Browser.OpenURL(c.engine.State().Server + path)
	}
}

// ChooseFolder asks for the World of Warcraft folder. It answers "ok", "cancelled" or "invalid".
func (c *Companion) ChooseFolder() string {
	path, err := c.app.Dialog.OpenFile().
		SetTitle("Choose your World of Warcraft folder").
		CanChooseDirectories(true).
		CanChooseFiles(false).
		PromptForSingleSelection()
	if err != nil || path == "" {
		return "cancelled"
	}
	if !c.engine.SetWoW(path) {
		return "invalid"
	}
	return "ok"
}

// SetAutostart turns starting with the computer on or off. It answers an error text, or "".
func (c *Companion) SetAutostart(on bool) string {
	if err := setAutostart(on); err != nil {
		return "Could not change this setting: " + err.Error()
	}
	return ""
}

func (c *Companion) Quit() { c.app.Quit() }
