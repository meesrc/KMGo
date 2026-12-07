//go:build windows

package autostart

import (
	"os"
	"testing"
)

// Installs and removes the real system service, so it only runs on request
// and needs an administrator terminal:
//
//	KMGO_AUTOSTART_TEST=1 go test ./internal/autostart/
//
// The service is pointed at the test binary, which does nothing useful as a
// service; it is removed again before any logon could matter.
func TestServiceRoundTrip(t *testing.T) {
	if os.Getenv("KMGO_AUTOSTART_TEST") == "" {
		t.Skip("set KMGO_AUTOSTART_TEST=1 to run (installs a system service)")
	}
	if !elevated() {
		t.Skip("needs an administrator terminal")
	}
	if Enabled() {
		t.Skip("already enabled on this machine; not touching it")
	}
	// The service fails to start from a test binary; only the registration
	// is checked.
	Enable()
	defer Disable()
	if !Enabled() {
		t.Fatal("not reported as enabled")
	}
	if err := Disable(); err != nil {
		t.Fatal(err)
	}
	if Enabled() {
		t.Fatal("still enabled after Disable")
	}
}
