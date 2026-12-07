package main

import (
	"errors"
	"io"
	"net"
	"os"
	"slices"
	"sync/atomic"
	"time"

	"KMGo/internal/autostart"
	"KMGo/internal/config"
	"KMGo/internal/datadir"
	"KMGo/internal/i18n"
	"KMGo/internal/input"
	"KMGo/internal/prelogin"
)

// One executable, several roles:
//
//	KMGo                the core (engine + tray); also opens the window
//	KMGo --autostart    the core, launched by the system at login
//	KMGo --ui           the window of a running core (started by the core)
//	KMGo --service      the Windows service (package prelogin)
//	KMGo --prelogin     the login screen worker (headless.go)
//	KMGo --inject       the SYSTEM injection relay (reaches the UAC desktop)
func main() {
	i18n.SetLang(config.Language())
	switch prelogin.Mode() {
	case prelogin.ServiceArg:
		prelogin.RunService()
		return
	case prelogin.WorkerArg:
		runHeadless()
		return
	}
	if slices.Contains(os.Args[1:], prelogin.InjectArg) {
		input.RunInjectHelper(prelogin.FileLog("inject")) // returns only when the session ends
		return
	}
	switch {
	case slices.Contains(os.Args[1:], uiArg):
		// Standard output is the line to the core: keep everything else that
		// prints off it.
		out := os.Stdout
		os.Stdout = os.Stderr
		runUI(os.Stdin, out, slices.Contains(os.Args[1:], uiMinArg))
	default:
		runCore()
	}
}

func runCore() {
	// Launched at login: stay out of the way, in the tray when possible.
	background := autostart.Launched()

	var running atomic.Pointer[Core]
	release, first := claimInstance(background, func() {
		if c := running.Load(); c != nil {
			c.showUI(false)
		}
	})
	if !first {
		return // the running core has been told to show its window
	}
	c := NewCore()
	running.Store(c)
	if background {
		go func() {
			// The login screen worker may hold the port for a moment longer.
			// Any other failure (a missing password, say) would only repeat.
			for range 10 {
				var busy *net.OpError
				if err := c.Start(); err == nil || !errors.As(err, &busy) {
					return
				}
				time.Sleep(time.Second)
			}
		}()
	}

	if hasTray() {
		// The window is a process of its own that exists only while it is
		// open. Without "close to tray" there is always one, minimized after
		// a launch at login.
		if !background || !c.hideToTray() {
			c.showUI(background)
		}
		c.runTray() // until quit
	} else {
		// No tray to stay in: the window is there for as long as the program
		// runs, so it may as well share the process.
		toUI, coreOut := io.Pipe()
		coreIn, fromUI := io.Pipe()
		c.uiMu.Lock()
		c.ui = c.attachUI(coreIn, coreOut, nil)
		c.uiMu.Unlock()
		runUI(toUI, fromUI, background)
		fromUI.Close()
		removeWebviewData()
	}
	c.shutdown()
	release()
	os.Remove(datadir.Temp()) // once it is empty
}
