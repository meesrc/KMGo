// Package prelogin runs the program before anybody has logged in, so the
// login screen can be operated from another computer. The system starts a
// windowless worker there (a service on Windows, a systemd unit on Linux, a
// LoginWindow agent on macOS); once a user logs on the worker steps aside
// and the normal program takes over.
package prelogin

import (
	"os"
	"sync"

	"KMGo/internal/datadir"
	"KMGo/internal/i18n"
)

const (
	// ServiceArg is on the command line when the service manager starts us.
	ServiceArg = "--service"
	// WorkerArg is on the command line of the login screen worker.
	WorkerArg = "--prelogin"
	// AutostartArg is on the command line when the system launched the
	// normal program at login (see package autostart).
	AutostartArg = "--autostart"
	// InjectArg is on the command line of the SYSTEM injection helper, which
	// the service runs in the logged-on session so input can reach the UAC
	// secure desktop (Windows only).
	InjectArg = "--inject"
)

// Mode returns ServiceArg or WorkerArg when the process was started as one of
// those, and "" for a normal launch.
func Mode() string {
	for _, a := range os.Args[1:] {
		if a == ServiceArg || a == WorkerArg {
			return a
		}
	}
	return ""
}

const maxLogLines = 2000

// FileLog returns a function that appends lines to data/<name>.log. Nobody
// can read a window before login, so this is the only trace. The file starts
// empty on every run and stops growing after maxLogLines.
func FileLog(name string) func(line string) {
	datadir.Ensure()
	f, err := os.Create(datadir.Path(name + ".log"))
	if err != nil {
		return func(string) {}
	}
	var mu sync.Mutex
	n := 0
	return func(line string) {
		mu.Lock()
		defer mu.Unlock()
		if n++; n <= maxLogLines {
			f.WriteString(i18n.TranslateLine(line) + "\n")
		}
	}
}
