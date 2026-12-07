package core

import (
	"testing"
	"time"

	"KMGo/internal/input"
)

func TestParseHotkeys(t *testing.T) {
	keys, err := ParseHotkeys(DefaultHotkeys())
	if err != nil || len(keys) != 2 {
		t.Fatalf("defaults: %v %v", keys, err)
	}
	if keys, err := ParseHotkeys(map[string]string{HotkeyLock: "", HotkeyLocal: "F8", "bogus": "F9", "next": "F10"}); err != nil || len(keys) != 1 {
		t.Fatalf("empty/unknown entries: %v %v", keys, err)
	}
	if _, err := ParseHotkeys(map[string]string{HotkeyLock: "Ctrl+Alt+L", HotkeyLocal: "ctrl+alt+l"}); err == nil {
		t.Fatal("duplicate combination accepted")
	}
	if _, err := ParseHotkeys(map[string]string{HotkeyLock: "L"}); err == nil {
		t.Fatal("bare letter accepted")
	}
}

// The fake capturer can't detect hotkeys, so the server matches them in the
// key stream while a client is controlled.
func TestLockHotkey(t *testing.T) {
	r := newRig(t, "secret", "secret")
	waitFor(t, "client to connect", func() bool { return len(r.srv.State().Clients) == 1 })
	enter(t, r)
	expect(t, r.inj, "move 1278 359")

	key := func(k uint16, down bool) {
		r.cap.events <- input.Event{Kind: input.EvKey, Key: k, Down: down, Grabbed: true}
	}
	lock := func() {
		key(input.KeyLCtrl, true)
		expect(t, r.inj, "key 0xe0 true")
		key(input.KeyLAlt, true)
		expect(t, r.inj, "key 0xe2 true")
		key(0x0F, true) // L: never forwarded
		key(0x0F, false)
		key(input.KeyLAlt, false)
		expect(t, r.inj, "key 0xe2 false")
		key(input.KeyLCtrl, false)
		expect(t, r.inj, "key 0xe0 false")
	}
	lock()
	waitFor(t, "locked", func() bool { return r.srv.State().Locked })

	// Crossing the edge towards the server no longer switches back.
	r.cap.events <- input.Event{Kind: input.EvMotion, X: 500, Grabbed: true}
	expect(t, r.inj, "move 1279 359")
	if !r.cap.grabbed() {
		t.Fatal("switched back although locked")
	}

	lock()
	waitFor(t, "unlocked", func() bool { return !r.srv.State().Locked })
	back(t, r)

	// Locked on the local screen: the edge doesn't switch.
	r.cap.events <- input.Event{Kind: input.EvHotkey, X: hotkeyIDs[HotkeyLock]}
	waitFor(t, "locked", func() bool { return r.srv.State().Locked })
	r.cap.events <- input.Event{Kind: input.EvMove, X: 0, Y: 540}
	time.Sleep(100 * time.Millisecond)
	if r.cap.grabbed() || r.srv.State().Active != "" {
		t.Fatal("switched to the client although locked")
	}
}

func TestLocalHotkey(t *testing.T) {
	r := newRig(t, "secret", "secret")
	waitFor(t, "client to connect", func() bool { return len(r.srv.State().Clients) == 1 })
	hot := func(name string) { r.cap.events <- input.Event{Kind: input.EvHotkey, X: hotkeyIDs[name]} }

	enter(t, r)
	waitFor(t, "active", func() bool { return r.srv.State().Active == "laptop" })
	hot(HotkeyLocal)
	waitFor(t, "hotkey return", func() bool { return r.srv.State().Active == "" && !r.cap.grabbed() })
	hot(HotkeyLocal) // already local: nothing happens
	time.Sleep(50 * time.Millisecond)
	if r.srv.State().Active != "" || r.cap.grabbed() {
		t.Fatal("unexpected switch")
	}
}
