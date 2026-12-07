//go:build windows

package core

import (
	"os"
	"strconv"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"KMGo/internal/input"
)

type countInj struct{ moves, keys atomic.Int64 }

func (c *countInj) Bounds() input.Rect        { return input.Rect{W: 1280, H: 720} }
func (c *countInj) MoveTo(x, y int)           { c.moves.Add(1) }
func (c *countInj) Button(input.Button, bool) {}
func (c *countInj) Wheel(dx, dy int)          {}
func (c *countInj) Key(hid uint16, down bool) { c.keys.Add(1) }

var (
	u32           = syscall.NewLazyDLL("user32.dll")
	pSendInput    = u32.NewProc("SendInput")
	pShowWindow   = u32.NewProc("ShowWindow")
	pSetCursorPos = u32.NewProc("SetCursorPos")
)

type mi struct {
	typ, _          uint32
	dx, dy          int32
	data, flags, tm uint32
	extra           uintptr
}

type ki struct {
	typ, _    uint32
	vk, scan  uint16
	flags, tm uint32
	extra     uintptr
	_         [8]byte
}

func mouse(dx, dy int32) {
	in := mi{dx: dx, dy: dy, flags: 1}
	pSendInput.Call(1, uintptr(unsafe.Pointer(&in)), unsafe.Sizeof(in))
}

func key(sc uint16, up bool) {
	in := ki{typ: 1, scan: sc, flags: 8}
	if up {
		in.flags |= 2
	}
	pSendInput.Call(1, uintptr(unsafe.Pointer(&in)), unsafe.Sizeof(in))
}

// Drives a running KMGo server (KMGO_PROBE=<hwnd of its window>).
func TestProbe(t *testing.T) {
	v, _ := strconv.ParseUint(os.Getenv("KMGO_PROBE"), 10, 64)
	if v == 0 {
		t.Skip()
	}
	hwnd := uintptr(v)
	inj := &countInj{}
	cli := NewClient(ClientConfig{Name: "probe", Addr: "127.0.0.1:24877", Password: "probe123"}, inj, &fakeClip{}, func(string, ...any) {}, nil)
	cli.recvBase = t.TempDir()
	if err := cli.Start(); err != nil {
		t.Fatal(err)
	}
	defer cli.Stop()
	waitFor(t, "connected", func() bool { return cli.State().Status == StatusConnected })
	time.Sleep(500 * time.Millisecond)

	round := func(name string) {
		pSetCursorPos.Call(300, 400)
		time.Sleep(100 * time.Millisecond)
		m0, k0 := inj.moves.Load(), inj.keys.Load()
		for i := 0; i < 60 && !cli.State().Active; i++ {
			mouse(-40, 0)
			time.Sleep(10 * time.Millisecond)
		}
		entered := cli.State().Active
		for i := 0; i < 30; i++ {
			mouse(-5, 3)
			time.Sleep(10 * time.Millisecond)
		}
		key(0x1E, false)
		key(0x1E, true)
		time.Sleep(600 * time.Millisecond) // across a watchdog tick
		still := cli.State().Active
		moves, keys := inj.moves.Load()-m0, inj.keys.Load()-k0
		for i := 0; i < 200 && cli.State().Active; i++ {
			mouse(40, 0)
			time.Sleep(10 * time.Millisecond)
		}
		time.Sleep(200 * time.Millisecond)
		t.Logf("%-22s entered=%v stayed=%v moves=%d keys=%d returned=%v", name, entered, still, moves, keys, !cli.State().Active)
		if !entered || !still || moves < 8 || keys != 2 || cli.State().Active {
			t.Errorf("%s: control did not work", name)
		}
	}
	lock := func() {
		key(0x1D, false) // LCtrl
		key(0x38, false) // LAlt
		time.Sleep(30 * time.Millisecond)
		key(0x26, false) // L
		key(0x26, true)
		key(0x38, true)
		key(0x1D, true)
		time.Sleep(200 * time.Millisecond)
	}
	edge := func() bool {
		pSetCursorPos.Call(300, 400)
		time.Sleep(100 * time.Millisecond)
		for i := 0; i < 60 && !cli.State().Active; i++ {
			mouse(-40, 0)
			time.Sleep(10 * time.Millisecond)
		}
		return cli.State().Active
	}
	round("window visible")
	lock()
	if edge() {
		t.Error("locked: the edge still switched")
	} else {
		t.Log("locked on local: edge ignored")
	}
	lock()
	if !edge() {
		t.Error("unlocked: the edge did not switch")
	}
	lock() // locked on the client: moving back must not return
	for i := 0; i < 60; i++ {
		mouse(40, 0)
		time.Sleep(10 * time.Millisecond)
	}
	if !cli.State().Active {
		t.Error("locked on the client: moved back to the server")
	} else {
		t.Log("locked on client: stays")
	}
	// Ctrl+Alt+Shift+Backspace returns even while locked.
	key(0x1D, false)
	key(0x38, false)
	key(0x2A, false)
	time.Sleep(30 * time.Millisecond)
	key(0x0E, false)
	key(0x0E, true)
	key(0x2A, true)
	key(0x38, true)
	key(0x1D, true)
	time.Sleep(300 * time.Millisecond)
	if cli.State().Active {
		t.Error("return hotkey did not work")
	} else {
		t.Log("return hotkey works while locked")
	}
	lock()                    // unlock again for the remaining rounds
	pShowWindow.Call(hwnd, 6) // minimize (hides to tray when enabled)
	time.Sleep(1500 * time.Millisecond)
	round("minimized")
	time.Sleep(8 * time.Second)
	round("minimized +8s")
}
