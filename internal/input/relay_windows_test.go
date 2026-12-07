//go:build windows

package input

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// everyone may open the test pipe: the tests don't run as SYSTEM.
const testSDDL = "D:(A;;GA;;;WD)"

func testRelay(t *testing.T) (*relayInjector, string) {
	name := fmt.Sprintf(`\\.\pipe\KMGo-inject-test-%d-%s`, os.Getpid(), t.Name()+fmt.Sprint(time.Now().UnixNano()))
	r := newRelayInjectorAt(name, testSDDL)
	t.Cleanup(func() { r.Close() })
	return r, name
}

func dialRelay(t *testing.T, name string) windows.Handle {
	p, _ := windows.UTF16PtrFromString(name)
	for range 100 {
		h, err := windows.CreateFile(p, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil, windows.OPEN_EXISTING, 0, 0)
		if err == nil {
			mode := uint32(pipeReadmodeMsg) // as RunInjectHelper does
			procSetNamedPipeHandleS.Call(uintptr(h), uintptr(unsafe.Pointer(&mode)), 0, 0)
			return h
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("the relay pipe never appeared")
	return 0
}

func waitConnected(t *testing.T, r *relayInjector, want bool) {
	for range 200 {
		r.mu.Lock()
		got := r.connected
		r.mu.Unlock()
		if got == want {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("connected never became %v", want)
}

// The messages reach the helper while serve() watches the same pipe for the
// helper going away. With a synchronous pipe the first write never returned.
func TestRelayDelivers(t *testing.T) {
	r, name := testRelay(t)
	if r.send([]byte{opKey, 4, 0, 1}) {
		t.Fatal("send succeeded without a helper")
	}
	h := dialRelay(t, name)
	defer windows.CloseHandle(h)
	waitConnected(t, r, true)

	const count = 2000
	got := make(chan int, 1)
	go func() {
		buf := make([]byte, 32)
		n := 0
		for n < count {
			var read uint32
			if windows.ReadFile(h, buf, &read, nil) != nil {
				break
			}
			n++
		}
		got <- n
	}()
	done := make(chan bool, 1)
	go func() {
		ok := true
		for range count {
			ok = r.send([]byte{opMove, 1, 0, 0, 0, 2, 0, 0, 0}) && ok
		}
		done <- ok
	}()
	select {
	case ok := <-done:
		if !ok {
			t.Fatal("a send failed with the helper connected")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("send blocked")
	}
	if n := <-got; n != count {
		t.Fatalf("helper got %d of %d messages", n, count)
	}
}

// A helper that stops reading must not hold up the caller, and the pipe is
// offered again afterwards.
func TestRelayStalledHelper(t *testing.T) {
	r, name := testRelay(t)
	h := dialRelay(t, name)
	waitConnected(t, r, true)

	start := time.Now()
	failed := false
	for range 5000 { // far more than the pipe buffers
		if !r.send(make([]byte, 9)) {
			failed = true
			break
		}
	}
	if !failed {
		t.Fatal("every send succeeded although nothing was read")
	}
	if d := time.Since(start); d > 3*time.Second {
		t.Fatalf("the stalled helper held send up for %v", d)
	}
	windows.CloseHandle(h)

	h = dialRelay(t, name) // a new helper
	defer windows.CloseHandle(h)
	waitConnected(t, r, true)
	if !r.send([]byte{opKey, 4, 0, 1}) {
		t.Fatal("send failed after the helper came back")
	}
}

// The helper going away is noticed without a send.
func TestRelayHelperGone(t *testing.T) {
	r, name := testRelay(t)
	h := dialRelay(t, name)
	waitConnected(t, r, true)
	windows.CloseHandle(h)
	waitConnected(t, r, false)
}

// Close returns whether a helper is connected, never was, or stopped reading:
// stopping the client waits for it.
func TestRelayClose(t *testing.T) {
	closes := func(r *relayInjector) {
		t.Helper()
		done := make(chan struct{})
		go func() { r.Close(); close(done) }()
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			t.Fatal("Close blocked")
		}
	}
	r, _ := testRelay(t)
	closes(r) // no helper

	r, name := testRelay(t)
	h := dialRelay(t, name)
	defer windows.CloseHandle(h)
	waitConnected(t, r, true)
	closes(r) // helper connected and idle

	r, name = testRelay(t)
	h2 := dialRelay(t, name)
	defer windows.CloseHandle(h2)
	waitConnected(t, r, true)
	go func() {
		for r.send(make([]byte, 9)) { // until the buffers are full
		}
	}()
	time.Sleep(100 * time.Millisecond)
	closes(r) // in the middle of a write that can't finish
}

// The helper refuses a pipe that is not offered by a program with
// administrator rights; here that is this test itself.
func TestRelayPipeServerChecked(t *testing.T) {
	r, name := testRelay(t)
	h := dialRelay(t, name)
	defer windows.CloseHandle(h)
	waitConnected(t, r, true)
	if got, want := pipeServerElevated(h), windows.GetCurrentProcessToken().IsElevated(); got != want {
		t.Fatalf("pipeServerElevated = %v, the process is elevated: %v", got, want)
	}
	if pipeServerElevated(windows.InvalidHandle) {
		t.Fatal("an invalid handle passed the check")
	}
}

// The helper's thread can be moved to another desktop and follows the input
// desktop without an error. (The main thread of the program can not; see
// onNewThread.)
func TestFollowDesktop(t *testing.T) {
	user := windows.NewLazySystemDLL("user32.dll")
	name, _ := windows.UTF16PtrFromString(fmt.Sprintf("KMGoTest%d", os.Getpid()))
	var moved bool
	var moveErr error
	var logged []string
	onNewThread(func() {
		f := follower{logf: func(format string, args ...any) { logged = append(logged, fmt.Sprintf(format, args...)) }}
		defer f.close()
		f.follow()
		f.follow()
		d, _, err := user.NewProc("CreateDesktopW").Call(uintptr(unsafe.Pointer(name)), 0, 0, 0, genericAll, 0)
		if d == 0 {
			moveErr = err
			return
		}
		defer procCloseDesktop.Call(d)
		r, _, err := procSetThreadDesktop.Call(d)
		moved, moveErr = r != 0, err
	})
	if !moved {
		t.Fatalf("the helper's thread could not be moved to a new desktop: %v", moveErr)
	}
	if len(logged) != 1 || !strings.HasPrefix(logged[0], "已切换到桌面 ") {
		t.Fatalf("following the input desktop twice logged %q, want one switch", logged)
	}
}
