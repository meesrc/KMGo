package main

import (
	"net"
	"os"
	"path/filepath"
	"time"

	"KMGo/internal/datadir"
)

// Only one core runs per user. The first one listens on a local socket in
// the program's temporary folder; a later launch finds it there, asks it to
// show the window and leaves. That is all the socket is for: it carries no
// commands, so it gives other programs nothing to control.
const (
	instShow  = 's' // bring up the window
	instQuiet = 'q' // launched by the system at login: nothing to do
)

// claimInstance makes this process the running core. It returns false when
// another one already is; that one has then been told what, by this launch,
// was wanted. release frees the claim on exit.
func claimInstance(quiet bool, onShow func()) (release func(), first bool) {
	path := datadir.Temp("kmgo.sock")
	os.MkdirAll(filepath.Dir(path), 0o700)
	for range 2 {
		ln, err := net.Listen("unix", path)
		if err == nil {
			go func() {
				for {
					c, err := ln.Accept()
					if err != nil {
						return
					}
					c.SetDeadline(time.Now().Add(2 * time.Second))
					b := make([]byte, 1)
					if n, _ := c.Read(b); n == 1 && b[0] == instShow {
						onShow()
					}
					c.Close()
				}
			}()
			return func() { ln.Close(); os.Remove(path) }, true
		}
		if c, err := net.DialTimeout("unix", path, 2*time.Second); err == nil {
			what := byte(instShow)
			if quiet {
				what = instQuiet
			}
			c.Write([]byte{what})
			c.Close()
			return nil, false
		}
		os.Remove(path) // left behind by a core that was killed
	}
	// No socket to be had (a system without them, a path too long): run
	// anyway rather than not at all.
	return func() {}, true
}
