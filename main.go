// The ForeverLogged companion as a window app: a dashboard and settings, an icon in the system
// tray, and syncing in the background. The syncing itself lives in the core package.
package main

import (
	"embed"
	_ "embed"
	"log"
	"os"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	"foreverlogged/companion/core"
)

//go:embed all:frontend/dist
var assets embed.FS

//go:embed build/tray.png
var trayIcon []byte

const appID = "nl.jefdev.foreverlogged.companion"

func main() {
	// Started with the computer: stay in the tray.
	hidden := false
	for _, a := range os.Args[1:] {
		if a == "--hidden" {
			hidden = true
		}
	}

	var app *application.App
	var window *application.WebviewWindow
	var engine *core.Engine
	show := func() {
		if window != nil {
			window.Show()
			window.Focus()
		}
		if engine != nil {
			engine.Touch() // the player is looking: check with the site more often for a while
		}
	}

	engine = core.NewEngine(func() {
		if app != nil {
			app.Event.Emit("state")
		}
	})
	// For testing against a local site.
	if s := os.Getenv("FOREVERLOGGED_SERVER"); s != "" {
		engine.SetServer(s)
	}
	up := &updater{engine: engine, quit: func() { app.Quit() }, onChange: func() {
		if app != nil {
			app.Event.Emit("state")
		}
	}}
	service := &Companion{engine: engine, updater: up}

	// First run: start with the computer from now on, in the background. After that the
	// Settings tab decides. After an update, say so.
	_, autostartSet, last := engine.Prefs()
	if !autostartSet && stableLocation() {
		_ = setAutostart(true)
	}
	if last != "" && last != core.Version {
		engine.Note("ok", "Updated to version "+core.Version+".")
	}
	if stableLocation() || autostartSet {
		engine.MarkStarted()
	}

	app = application.New(application.Options{
		Name:        "ForeverLogged",
		Description: "Keeps the ForeverLogged addon in step with the site",
		Services:    []application.Service{application.NewService(service)},
		Assets:      application.AssetOptions{Handler: application.AssetFileServerFS(assets)},
		Mac: application.MacOptions{
			// Closing the window leaves the companion syncing.
			ApplicationShouldTerminateAfterLastWindowClosed: false,
		},
		SingleInstance: &application.SingleInstanceOptions{
			UniqueID:               appID,
			OnSecondInstanceLaunch: func(application.SecondInstanceData) { show() },
		},
	})
	service.app = app
	engine.OpenURL = func(url string) { _ = app.Browser.OpenURL(url) }

	window = app.Window.NewWithOptions(application.WebviewWindowOptions{
		Title:            "ForeverLogged",
		Width:            640,
		Height:           560,
		MinWidth:         560,
		MinHeight:        460,
		BackgroundColour: application.NewRGB(24, 21, 19),
		URL:              "/",
		Hidden:           hidden,
	})
	// The close button hides the window; Quit is in the tray menu and on the Settings tab.
	window.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) {
		window.Hide()
		e.Cancel()
	})

	tray := app.SystemTray.New()
	tray.SetIcon(trayIcon)
	tray.SetTooltip("ForeverLogged companion")
	menu := app.NewMenu()
	menu.Add("Open ForeverLogged").OnClick(func(*application.Context) { show() })
	menu.Add("Sync now").OnClick(func(*application.Context) { engine.SyncNow() })
	menu.AddSeparator()
	menu.Add("Quit").OnClick(func(*application.Context) { app.Quit() })
	tray.SetMenu(menu)
	tray.OnClick(show)

	go engine.Run()
	go up.run()
	if err := app.Run(); err != nil {
		log.Fatal(err)
	}
}
