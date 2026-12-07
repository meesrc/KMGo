package input

import "testing"

func TestKeyTables(t *testing.T) {
	// Every HID usage must map to a distinct native code on each platform.
	n := len(scTable) + 2 // + pause, num lock
	if len(hidToEvdev) != n || len(evdevToHID) != n {
		t.Errorf("evdev: %d/%d entries, want %d", len(hidToEvdev), len(evdevToHID), n)
	}
	if len(hidToMac) != len(macTable) || len(macToHID) != len(macTable) {
		t.Errorf("mac: %d/%d entries, table has %d", len(hidToMac), len(macToHID), len(macTable))
	}
	for hid, ev := range hidToEvdev {
		if ev == 0 {
			t.Errorf("HID %#x has no evdev code", hid)
		}
		if _, ok := hidToMac[hid]; !ok {
			t.Errorf("HID %#x has no mac keycode", hid)
		}
	}
	for hid := range hidToMac {
		if _, ok := hidToEvdev[hid]; !ok {
			t.Errorf("HID %#x (mac) has no evdev code", hid)
		}
	}
	// Spot checks against the well known native values.
	checks := []struct{ hid, evdev, mac uint16 }{
		{0x04, 30, 0},    // A
		{0x1D, 44, 6},    // Z
		{0x28, 28, 36},   // Enter
		{0x2C, 57, 49},   // Space
		{0x3A, 59, 122},  // F1
		{0x45, 88, 111},  // F12
		{0x4C, 111, 117}, // Delete
		{0x50, 105, 123}, // Left
		{0x52, 103, 126}, // Up
		{0x58, 96, 76},   // KP Enter
		{0xE0, 29, 59},   // LCtrl
		{0xE3, 125, 55},  // LGUI
		{0xE6, 100, 61},  // RAlt
	}
	for _, c := range checks {
		if hidToEvdev[c.hid] != c.evdev {
			t.Errorf("HID %#x: evdev %d, want %d", c.hid, hidToEvdev[c.hid], c.evdev)
		}
		if hidToMac[c.hid] != c.mac {
			t.Errorf("HID %#x: mac %d, want %d", c.hid, hidToMac[c.hid], c.mac)
		}
	}
}
