//go:build !windows

package input

// RunInjectHelper is the SYSTEM injection relay, used only on Windows to reach
// the UAC secure desktop. Elsewhere it does nothing.
func RunInjectHelper(func(string)) {}
