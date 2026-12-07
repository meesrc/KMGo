//go:build windows || linux

package main

import (
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"

	"KMGo/internal/i18n"
)

const traySupported = true

// runTray shows the tray icon and runs its event loop on the calling (main)
// thread until the program quits. For that the core is a Wails application
// of its own, one without a window: no browser engine is loaded here.
//
// The icon survives a restart of the shell, and one that could not be added
// because the taskbar was not there yet (the service launches the program
// the moment a user logs on) is added when it appears: Wails does both.
func (a *Core) runTray() {
	app := application.New(application.Options{
		Name: "KMGo",
		// There never is a window in this process; nothing may end it but quit.
		Windows: application.WindowsOptions{DisableQuitOnLastWindowClosed: true},
		Linux:   application.LinuxOptions{DisableQuitOnLastWindowClosed: true},
	})
	menu := application.NewMenu()
	show := menu.Add(i18n.Translate("显示主窗口")).OnClick(func(*application.Context) { a.showUI(false) })
	menu.AddSeparator()
	quit := menu.Add(i18n.Translate("退出")).OnClick(func(*application.Context) { a.quit() })
	a.mu.Lock()
	a.onLang = func() {
		application.InvokeAsync(func() {
			show.SetLabel(i18n.Translate("显示主窗口"))
			quit.SetLabel(i18n.Translate("退出"))
			menu.Update()
		})
	}
	a.mu.Unlock()

	tray := app.SystemTray.New()
	tray.SetIcon(trayIcon())
	tray.SetTooltip("KMGo")
	tray.SetMenu(menu) // opened by a right click
	tray.OnClick(func() { a.showUI(false) })

	ended := make(chan struct{})
	go func() {
		<-a.done
		// Quit does nothing while the application is still starting, so it is
		// repeated until the event loop has ended.
		for {
			app.Quit()
			select {
			case <-ended:
				return
			case <-time.After(200 * time.Millisecond):
			}
		}
	}()
	err := app.Run()
	close(ended)
	if err != nil {
		// No tray after all (no display, say): the program still runs, and
		// launching it again brings up the window.
		a.logf("托盘图标不可用: %v", err)
		<-a.done
	}
}
