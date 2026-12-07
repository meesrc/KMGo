package core

import (
	"fmt"
	"os"
	"strconv"
	"sync"
	"testing"
	"time"

	"KMGo/internal/input"
)

// ---- fakes

type fakeCap struct {
	events  chan input.Event
	mu      sync.Mutex
	grab    bool
	warpX   int
	warpY   int
	warped  bool
	grabErr error
}

func (f *fakeCap) Start() (<-chan input.Event, error) { return f.events, nil }
func (f *fakeCap) Stop()                              {}
func (f *fakeCap) Bounds() input.Rect                 { return input.Rect{X: 0, Y: 0, W: 1920, H: 1080} }
func (f *fakeCap) SetGrab(on bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if on && f.grabErr != nil {
		return f.grabErr
	}
	f.grab = on
	return nil
}
func (f *fakeCap) Warp(x, y int) {
	f.mu.Lock()
	f.warpX, f.warpY, f.warped = x, y, true
	f.mu.Unlock()
}
func (f *fakeCap) grabbed() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.grab
}

type fakeInj struct{ calls chan string }

func (f *fakeInj) Bounds() input.Rect { return input.Rect{W: 1280, H: 720} }
func (f *fakeInj) MoveTo(x, y int)    { f.calls <- fmt.Sprintf("move %d %d", x, y) }
func (f *fakeInj) Button(b input.Button, down bool) {
	f.calls <- fmt.Sprintf("button %d %v", b, down)
}
func (f *fakeInj) Wheel(dx, dy int)          { f.calls <- fmt.Sprintf("wheel %d %d", dx, dy) }
func (f *fakeInj) Key(hid uint16, down bool) { f.calls <- fmt.Sprintf("key %#x %v", hid, down) }

type fakeClip struct {
	mu    sync.Mutex
	text  string
	files []string
}

func (f *fakeClip) ReadFiles() ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.files...), nil
}
func (f *fakeClip) WriteFiles(paths []string) error {
	f.mu.Lock()
	f.files = append([]string(nil), paths...)
	f.mu.Unlock()
	return nil
}

func (f *fakeClip) Read() (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.text, nil
}
func (f *fakeClip) Write(s string) error {
	f.mu.Lock()
	f.text = s
	f.mu.Unlock()
	return nil
}

// ---- helpers

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timeout waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func expect(t *testing.T, inj *fakeInj, want string) {
	t.Helper()
	select {
	case got := <-inj.calls:
		if got != want {
			t.Fatalf("injector: got %q want %q", got, want)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("injector: timeout waiting for %q", want)
	}
}

type rig struct {
	srv     *Server
	cli     *Client
	cap     *fakeCap
	inj     *fakeInj
	srvClip *fakeClip
	cliClip *fakeClip
}

func newRig(t *testing.T, srvPass, cliPass string) *rig {
	t.Helper()
	logf := func(f string, a ...any) { t.Logf(f, a...) }
	r := &rig{
		cap:     &fakeCap{events: make(chan input.Event, 64)},
		inj:     &fakeInj{calls: make(chan string, 64)},
		srvClip: &fakeClip{},
		cliClip: &fakeClip{},
	}
	hotkeys, err := ParseHotkeys(DefaultHotkeys())
	if err != nil {
		t.Fatal(err)
	}
	r.srv = NewServer(ServerConfig{Name: "srv", Port: 0, Password: srvPass, Hotkeys: hotkeys,
		Neighbors: map[string]string{EdgeLeft: "laptop"}, SyncText: true, SyncFiles: true}, r.cap, r.srvClip, logf, nil)
	r.srv.recvBase = t.TempDir()
	if err := r.srv.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(r.srv.Stop)
	_, port, _ := splitPort(r.srv.Addr().String())
	r.cli = NewClient(ClientConfig{Name: "laptop", Addr: "127.0.0.1:" + port, Password: cliPass}, r.inj, r.cliClip, logf, nil)
	r.cli.recvBase = t.TempDir()
	if err := r.cli.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(r.cli.Stop)
	return r
}

func splitPort(addr string) (string, string, error) {
	for i := len(addr) - 1; i >= 0; i-- {
		if addr[i] == ':' {
			return addr[:i], addr[i+1:], nil
		}
	}
	return addr, strconv.Itoa(DefaultPort), nil
}

// ---- tests

func TestMain(m *testing.M) {
	minDwell = 0 // the tests cross back and forth faster than a hand could
	os.Exit(m.Run())
}

// A crossing right after entering is a glitch and must not switch back.
func TestNoImmediateBounce(t *testing.T) {
	minDwell = 300 * time.Millisecond
	defer func() { minDwell = 0 }()
	r := newRig(t, "secret", "secret")
	waitFor(t, "client to connect", func() bool { return len(r.srv.State().Clients) == 1 })
	r.cap.events <- input.Event{Kind: input.EvMove, X: 0, Y: 540}
	expect(t, r.inj, "move 1278 359")
	r.cap.events <- input.Event{Kind: input.EvMotion, X: 1280, Y: 331, Grabbed: true}
	expect(t, r.inj, "move 1279 690") // clamped at the edge, still on the client
	time.Sleep(50 * time.Millisecond)
	if !r.cap.grabbed() || r.srv.State().Active != "laptop" {
		t.Fatal("bounced straight back to the server")
	}
	time.Sleep(350 * time.Millisecond)
	r.cap.events <- input.Event{Kind: input.EvMotion, X: 10, Grabbed: true}
	waitFor(t, "ungrab", func() bool { return !r.cap.grabbed() })
}

func TestSwitchAndForward(t *testing.T) {
	r := newRig(t, "secret", "secret")
	waitFor(t, "client to connect", func() bool { return len(r.srv.State().Clients) == 1 })
	if c := r.srv.State().Clients[0]; c.Name != "laptop" || c.W != 1280 || c.H != 720 {
		t.Fatalf("unexpected client info %+v", c)
	}

	r.srvClip.Write("from server")

	// A move in the middle of the screen does nothing.
	r.cap.events <- input.Event{Kind: input.EvMove, X: 500, Y: 540}
	// Touching the left edge enters the client on its right side.
	r.cap.events <- input.Event{Kind: input.EvMove, X: 0, Y: 540}
	expect(t, r.inj, "move 1278 359") // 540/1079 * 719 = 359
	waitFor(t, "grab", r.cap.grabbed)
	// The state is published a moment after the grab.
	waitFor(t, "active state", func() bool { return r.srv.State().Active == "laptop" })
	waitFor(t, "clipboard push", func() bool { s, _ := r.cliClip.Read(); return s == "from server" })
	waitFor(t, "client active", func() bool { return r.cli.State().Active })

	ev := func(e input.Event) { e.Grabbed = true; r.cap.events <- e }
	ev(input.Event{Kind: input.EvMotion, X: -100, Y: 10})
	expect(t, r.inj, "move 1178 369")
	ev(input.Event{Kind: input.EvKey, Key: 0x04, Down: true})
	expect(t, r.inj, "key 0x4 true")
	ev(input.Event{Kind: input.EvKey, Key: 0x04, Down: false})
	expect(t, r.inj, "key 0x4 false")
	ev(input.Event{Kind: input.EvWheel, Y: -120})
	expect(t, r.inj, "wheel 0 -120")

	// While dragging, crossing the edge must not switch back.
	ev(input.Event{Kind: input.EvButton, Button: input.ButtonLeft, Down: true})
	expect(t, r.inj, "button 1 true")
	ev(input.Event{Kind: input.EvMotion, X: 5000})
	expect(t, r.inj, "move 1279 369")
	if !r.cap.grabbed() {
		t.Fatal("switched back during a drag")
	}
	ev(input.Event{Kind: input.EvButton, Button: input.ButtonLeft, Down: false})
	expect(t, r.inj, "button 1 false")

	// Leave a key held, then cross back: the client must release it.
	ev(input.Event{Kind: input.EvKey, Key: 0xE1, Down: true})
	expect(t, r.inj, "key 0xe1 true")
	r.cliClip.Write("from client")
	ev(input.Event{Kind: input.EvMotion, X: 10})
	expect(t, r.inj, "key 0xe1 false")
	waitFor(t, "ungrab", func() bool { return !r.cap.grabbed() })
	waitFor(t, "warp", func() bool { r.cap.mu.Lock(); defer r.cap.mu.Unlock(); return r.cap.warped })
	r.cap.mu.Lock()
	wx, wy, warped := r.cap.warpX, r.cap.warpY, r.cap.warped
	r.cap.mu.Unlock()
	if !warped || wx != 2 || wy != 554 { // 369/719 * 1079 = 553.7 -> 553/554
		if !warped || wx != 2 || (wy != 553 && wy != 554) {
			t.Fatalf("warp = %d,%d warped=%v", wx, wy, warped)
		}
	}
	waitFor(t, "clipboard return", func() bool { s, _ := r.srvClip.Read(); return s == "from client" })
	waitFor(t, "inactive state", func() bool { return r.srv.State().Active == "" })
}

func TestHotkeyReturns(t *testing.T) {
	r := newRig(t, "secret", "secret")
	waitFor(t, "client to connect", func() bool { return len(r.srv.State().Clients) == 1 })
	r.cap.events <- input.Event{Kind: input.EvMove, X: 0, Y: 0}
	expect(t, r.inj, "move 1278 0")
	for _, k := range []uint16{input.KeyLCtrl, input.KeyLAlt, input.KeyLShift} {
		r.cap.events <- input.Event{Kind: input.EvKey, Key: k, Down: true, Grabbed: true}
		expect(t, r.inj, fmt.Sprintf("key %#x true", k))
	}
	r.cap.events <- input.Event{Kind: input.EvKey, Key: input.KeyBackspace, Down: true, Grabbed: true}
	waitFor(t, "ungrab", func() bool { return !r.cap.grabbed() })
	// The three modifiers are released on the client, backspace never arrives.
	seen := map[string]bool{}
	for i := 0; i < 3; i++ {
		seen[<-r.inj.calls] = true
	}
	for _, k := range []uint16{input.KeyLCtrl, input.KeyLAlt, input.KeyLShift} {
		if !seen[fmt.Sprintf("key %#x false", k)] {
			t.Fatalf("modifier %#x not released: %v", k, seen)
		}
	}
}

func TestDisconnectReturns(t *testing.T) {
	r := newRig(t, "secret", "secret")
	waitFor(t, "client to connect", func() bool { return len(r.srv.State().Clients) == 1 })
	r.cap.events <- input.Event{Kind: input.EvMove, X: 0, Y: 100}
	waitFor(t, "grab", r.cap.grabbed)
	r.cli.Stop()
	waitFor(t, "ungrab after disconnect", func() bool { return !r.cap.grabbed() })
	waitFor(t, "client removed", func() bool { return len(r.srv.State().Clients) == 0 })
}

func TestWrongPassword(t *testing.T) {
	r := newRig(t, "secret", "wrong")
	waitFor(t, "auth error", func() bool { return r.cli.State().Error != "" })
	if n := len(r.srv.State().Clients); n != 0 {
		t.Fatalf("client with wrong password was accepted (%d clients)", n)
	}
	if s := r.cli.State(); s.Status != StatusConnecting || s.Error != errAuth.Error() {
		t.Fatalf("unexpected client state %+v", s)
	}
}

func TestGrabFailureStaysLocal(t *testing.T) {
	r := newRig(t, "secret", "secret")
	waitFor(t, "client to connect", func() bool { return len(r.srv.State().Clients) == 1 })
	r.cap.mu.Lock()
	r.cap.grabErr = fmt.Errorf("grab refused")
	r.cap.mu.Unlock()
	r.cap.events <- input.Event{Kind: input.EvMove, X: 0, Y: 100}
	time.Sleep(100 * time.Millisecond) // let the server process the event
	if a := r.srv.State().Active; a != "" {
		t.Fatalf("switched although the grab failed (active=%q)", a)
	}
	select {
	case c := <-r.inj.calls:
		t.Fatalf("client received %q although the grab failed", c)
	default:
	}
	r.cap.mu.Lock()
	r.cap.grabErr = nil
	r.cap.mu.Unlock()
	// Once grabbing works again the same edge switches normally.
	r.cap.events <- input.Event{Kind: input.EvMove, X: 0, Y: 100}
	waitFor(t, "grab", r.cap.grabbed)
}

// Stopping a client that is trying to reach a server which doesn't answer
// returns at once instead of waiting for the connection attempt to time out.
func TestClientStopWhileDialing(t *testing.T) {
	// A non-routable address: the attempt hangs until its timeout.
	cli := NewClient(ClientConfig{Name: "laptop", Addr: "10.255.255.1:24801", Password: "x"},
		&fakeInj{calls: make(chan string, 16)}, &fakeClip{}, func(string, ...any) {}, nil)
	cli.recvBase = t.TempDir()
	if err := cli.Start(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(300 * time.Millisecond) // into the attempt
	start := time.Now()
	cli.Stop()
	if d := time.Since(start); d > time.Second {
		t.Fatalf("Stop took %v", d)
	}
}

// With two clients the keyboard goes to the one the cursor is on and to no
// other, however far the mouse is moved while it is there.
func TestKeysGoToActiveClientOnly(t *testing.T) {
	r := newRig(t, "secret", "secret") // "laptop" on the left
	logf := func(f string, a ...any) { t.Logf(f, a...) }
	_, port, _ := splitPort(r.srv.Addr().String())
	desk := &fakeInj{calls: make(chan string, 64)}
	cli := NewClient(ClientConfig{Name: "desk", Addr: "127.0.0.1:" + port, Password: "secret"}, desk, &fakeClip{}, logf, nil)
	cli.recvBase = t.TempDir()
	if err := cli.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(cli.Stop)
	r.srv.SetNeighbors(map[string]string{EdgeLeft: "laptop", EdgeRight: "desk"})
	waitFor(t, "both clients", func() bool { return len(r.srv.State().Clients) == 2 })
	silent := func(f *fakeInj, who string) {
		t.Helper()
		time.Sleep(100 * time.Millisecond)
		select {
		case c := <-f.calls:
			t.Fatalf("%s got %q", who, c)
		default:
		}
	}
	ev := func(e input.Event) { e.Grabbed = true; r.cap.events <- e }

	r.cap.events <- input.Event{Kind: input.EvMove, X: 0, Y: 540}
	expect(t, r.inj, "move 1278 359")
	// Moving around on the laptop, far past its other three edges.
	for _, m := range [][2]int{{-5000, 0}, {0, -5000}, {0, 5000}, {-5000, 5000}} {
		ev(input.Event{Kind: input.EvMotion, X: m[0], Y: m[1]})
		<-r.inj.calls
	}
	ev(input.Event{Kind: input.EvKey, Key: 0x04, Down: true})
	expect(t, r.inj, "key 0x4 true")
	ev(input.Event{Kind: input.EvKey, Key: 0x04, Down: false})
	expect(t, r.inj, "key 0x4 false")
	if a := r.srv.State().Active; a != "laptop" {
		t.Fatalf("active is %q, want laptop", a)
	}
	silent(desk, "desk")

	// Only the way back across the laptop's right edge leaves it, to the
	// server itself; the other client is reached from the server's own edge.
	ev(input.Event{Kind: input.EvMotion, X: 5000})
	waitFor(t, "back on the server", func() bool { return r.srv.State().Active == "" })
	silent(desk, "desk")
	r.cap.events <- input.Event{Kind: input.EvMove, X: 1919, Y: 540}
	expect(t, desk, "move 1 359")
	ev(input.Event{Kind: input.EvKey, Key: 0x05, Down: true})
	expect(t, desk, "key 0x5 true")
	silent(r.inj, "laptop")
}
