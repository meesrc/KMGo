//go:build windows

package input

import (
	"os"
	"testing"
	"time"
	"unsafe"
)

// Drives the real hooks with synthetic input; moves the cursor, so it only
// runs on request: KMGO_HOOK_TEST=1 go test ./internal/input/ -run GrabManual -v
func TestGrabManual(t *testing.T) {
	if os.Getenv("KMGO_HOOK_TEST") == "" {
		t.Skip("set KMGO_HOOK_TEST=1 to run (moves the mouse)")
	}
	// Synthetic input without our tag stands in for the real devices.
	rawMove := func(dx, dy int32) {
		in := mouseInputRec{typ: inputMouse, mi: mouseInput{dx: dx, dy: dy, flags: mouseeventfMove}}
		procSendInput.Call(1, uintptr(unsafe.Pointer(&in)), unsafe.Sizeof(in))
	}
	rawButton := func(flags uint32) {
		in := mouseInputRec{typ: inputMouse, mi: mouseInput{flags: flags}}
		procSendInput.Call(1, uintptr(unsafe.Pointer(&in)), unsafe.Sizeof(in))
	}
	rawKey := func(sc uint16, up bool) {
		in := keybdInputRec{typ: inputKeyboard}
		in.ki.scan, in.ki.flags = sc, keyeventfScancode
		if up {
			in.ki.flags |= keyeventfKeyUp
		}
		procSendInput.Call(1, uintptr(unsafe.Pointer(&in)), unsafe.Sizeof(in))
	}
	var orig point
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&orig)))
	defer procSetCursorPos.Call(uintptr(orig.x), uintptr(orig.y))

	c, _ := NewCapturer()
	ev, err := c.Start()
	if err != nil {
		t.Fatal(err)
	}
	defer c.Stop()
	collect := func(d time.Duration) (out []Event) {
		deadline := time.After(d)
		for {
			select {
			case e := <-ev:
				out = append(out, e)
			case <-deadline:
				return
			}
		}
	}

	// Hotkey Ctrl+Alt+F9 while input is local: reported once, key swallowed.
	c.(*winCapturer).SetHotkeys([]Hotkey{{ID: 7, Mods: ModCtrl | ModAlt, Key: 0x42}})
	chord := func() {
		rawKey(0x1D, false) // LCtrl
		rawKey(0x38, false) // LAlt
		time.Sleep(30 * time.Millisecond)
		rawKey(0x43, false) // F9
		rawKey(0x43, true)
		rawKey(0x38, true)
		rawKey(0x1D, true)
	}
	countHotkeys := func(evs []Event) (n int) {
		for _, e := range evs {
			if e.Kind == EvHotkey && e.X == 7 {
				n++
			}
		}
		return
	}
	chord()
	if n := countHotkeys(collect(300 * time.Millisecond)); n != 1 {
		t.Errorf("local hotkey reported %d times", n)
	}
	rawMove(30, 20)
	moves := 0
	for _, e := range collect(300 * time.Millisecond) {
		if e.Kind == EvMove {
			moves++
		}
	}
	t.Logf("ungrabbed: %d EvMove", moves)
	if moves == 0 {
		t.Error("no EvMove while not grabbed")
	}

	// Reinstalling the hooks (what the watchdog does) must keep them working.
	wc := c.(*winCapturer)
	procPostThreadMessage.Call(uintptr(wc.threadID.Load()), wmReinstall, 0, 0)
	time.Sleep(100 * time.Millisecond)

	// A key held while crossing over: its repeats must not make the local
	// system lose the release.
	rawKey(0x2A, false) // LShift goes down locally
	time.Sleep(30 * time.Millisecond)
	if err := c.SetGrab(true); err != nil {
		t.Fatal(err)
	}
	rawKey(0x2A, false) // auto-repeat while grabbed: forwarded as a press
	rawKey(0x2A, false)
	rawKey(0x2A, true) // release: forwarded and delivered locally
	time.Sleep(30 * time.Millisecond)
	if r, _, _ := procGetAsyncKeyState.Call(0xA0); r&0x8000 != 0 {
		t.Error("Shift is stuck down on the local system")
	}
	shift := 0
	for _, e := range collect(100 * time.Millisecond) {
		if e.Kind == EvKey && e.Key == 0xE1 {
			shift++
		}
	}
	if shift != 2 { // one press (from the first repeat) and the release
		t.Errorf("held Shift forwarded as %d events, want 2", shift)
	}
	collect(100 * time.Millisecond)
	var before, after point
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&before)))
	for i := 0; i < 20; i++ {
		rawMove(10, 5)
		time.Sleep(5 * time.Millisecond)
	}
	chord()             // the same hotkey while grabbed
	rawKey(0x1E, false) // A
	rawKey(0x1E, true)
	rawButton(mouseeventfRightDown)
	rawButton(mouseeventfRightUp)
	if c.(*winCapturer).ButtonsHeld() { // swallowed clicks never reach the system
		t.Error("ButtonsHeld = true although nothing is pressed")
	}
	// Input from our own injector must be ignored by the hooks (and, not
	// being swallowed, it moves the cursor: put it back).
	inj := winInjector{}
	inj.MoveTo(int(before.x), int(before.y))
	dx, dy, keys, btns, hot := 0, 0, 0, 0, 0
	for _, e := range collect(300 * time.Millisecond) {
		switch e.Kind {
		case EvHotkey:
			hot++
		case EvMotion:
			dx += e.X
			dy += e.Y
		case EvKey:
			keys++
		case EvButton:
			btns++
		case EvGrabLost, EvNotice:
			t.Errorf("watchdog fired during normal input: %+v", e)
		}
	}
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&after)))
	// Stay grabbed and idle across several watchdog ticks.
	for _, e := range collect(1500 * time.Millisecond) {
		if e.Kind == EvGrabLost || e.Kind == EvNotice {
			t.Errorf("watchdog fired while idle: %+v", e)
		}
	}
	c.SetGrab(false)
	t.Logf("grabbed: motion %d,%d keys %d buttons %d, cursor %v -> %v", dx, dy, keys, btns, before, after)
	if hot != 1 {
		t.Errorf("grabbed hotkey reported %d times", hot)
	}
	// Ctrl and Alt are forwarded (2 keys, down and up), F9 is not; plus A.
	if dx == 0 || keys != 6 || btns != 2 || before != after {
		t.Error("grab did not capture/swallow as expected")
	}
}
