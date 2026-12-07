//go:build windows

package input

import (
	"testing"
	"time"
	"unsafe"
)

func TestInputStructLayout(t *testing.T) {
	// sizeof(INPUT): 40 on 64-bit, 28 on 32-bit.
	want := uintptr(40)
	if unsafe.Sizeof(uintptr(0)) == 4 {
		want = 28
	}
	if s := unsafe.Sizeof(mouseInputRec{}); s != want {
		t.Errorf("mouse INPUT size = %d, want %d", s, want)
	}
	if s := unsafe.Sizeof(keybdInputRec{}); s != want {
		t.Errorf("keyboard INPUT size = %d, want %d", s, want)
	}
}

func TestKeymapConsistent(t *testing.T) {
	if len(scToHID) != len(scTable) || len(hidToSC) != len(scTable) {
		t.Fatalf("duplicate entries: table=%d scToHID=%d hidToSC=%d", len(scTable), len(scToHID), len(hidToSC))
	}
	if got := toHID(0x41, 0x1E, false); got != 0x04 { // 'A'
		t.Errorf("A -> %#x", got)
	}
	if got := toHID(0xA3, 0x1D, true); got != 0xE4 { // right ctrl
		t.Errorf("RCtrl -> %#x", got)
	}
	if got := toHID(0x41, 0, false); got != 0x04 { // scancode missing: derive from VK
		t.Errorf("A without scancode -> %#x", got)
	}
}

// Installs and removes the real hooks, and moves the cursor to where it
// already is (so the test doesn't disturb the desktop).
func TestHooksAndInject(t *testing.T) {
	c, _ := NewCapturer()
	events, err := c.Start()
	if err != nil {
		t.Fatal(err)
	}

	var cur point
	if r, _, _ := procGetCursorPos.Call(uintptr(unsafe.Pointer(&cur))); r == 0 {
		c.Stop()
		t.Skip("no interactive desktop")
	}
	inj, _ := NewInjector()
	b := inj.Bounds()
	inj.MoveTo(int(cur.x)-b.X, int(cur.y)-b.Y)
	time.Sleep(50 * time.Millisecond)
	var after point
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&after)))
	if d := after.x - cur.x; d < -1 || d > 1 {
		t.Errorf("cursor x moved from %d to %d", cur.x, after.x)
	}
	if d := after.y - cur.y; d < -1 || d > 1 {
		t.Errorf("cursor y moved from %d to %d", cur.y, after.y)
	}

	c.Stop()
	// Stop closes the channel. (Events here would be real mouse movement by
	// whoever is at the machine; injected input is filtered.)
	for range events {
	}

	// The capturer can be started again after Stop.
	c2, _ := NewCapturer()
	if _, err := c2.Start(); err != nil {
		t.Fatal(err)
	}
	c2.Stop()
}
