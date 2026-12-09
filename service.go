package main

import (
	"strings"

	"github.com/wailsapp/wails/v3/pkg/application"

	"foreverlogged/companion/core"
)

// Companion is what the window can ask of the program.
type Companion struct {
	engine *core.Engine
	app    *application.App
}

// View is the state the window draws.
type View struct {
	State     core.State `json:"state"`
	Autostart bool       `json:"autostart"`
}

func (c *Companion) View() View {
	return View{State: c.engine.State(), Autostart: autostartEnabled()}
}

func (c *Companion) Link()       { c.engine.Link() }
func (c *Companion) CancelLink() { c.engine.CancelLink() }
func (c *Companion) Unlink()     { c.engine.Unlink() }
func (c *Companion) SyncNow()    { c.engine.SyncNow() }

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
