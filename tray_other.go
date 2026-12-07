//go:build !windows && !linux

package main

// No tray icon here (on macOS the Dock icon brings the window back).
const traySupported = false

func (a *Core) runTray() { <-a.done }
