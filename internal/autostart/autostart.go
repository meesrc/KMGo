// Package autostart registers the program to launch when the user logs in.
package autostart

import (
	"os"

	"KMGo/internal/prelogin"
)

// Arg is passed on the command line when the system launched the program at
// login; the app then starts working right away and stays in the background.
const Arg = prelogin.AutostartArg

// Launched reports whether this process was started by the login entry.
func Launched() bool {
	for _, a := range os.Args[1:] {
		if a == Arg {
			return true
		}
	}
	return false
}
