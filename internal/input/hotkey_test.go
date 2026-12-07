package input

import "testing"

func TestParseHotkey(t *testing.T) {
	good := []struct {
		s    string
		mods uint8
		key  uint16
	}{
		{"Ctrl+Alt+L", ModCtrl | ModAlt, 0x0F},
		{"ctrl + alt + shift + backspace", ModCtrl | ModAlt | ModShift, KeyBackspace},
		{"ScrollLock", 0, 0x47},
		{"Shift+F12", ModShift, 0x45},
		{"Win+1", ModWin, 0x1E},
		{"Ctrl+0", ModCtrl, 0x27},
		{"Alt+Left", ModAlt, 0x50},
		{"Ctrl+=", ModCtrl, 0x2E},
	}
	for _, c := range good {
		mods, key, err := ParseHotkey(c.s)
		if err != nil || mods != c.mods || key != c.key {
			t.Errorf("%q: got mods=%d key=%#x err=%v", c.s, mods, key, err)
		}
	}
	for _, s := range []string{"", "L", "Shift+A", "Ctrl+", "Ctrl+Foo", "Foo+L", "Ctrl+Alt", "Ctrl++", "Space"} {
		if _, _, err := ParseHotkey(s); err == nil {
			t.Errorf("%q: expected an error", s)
		}
	}
}

func TestMatchHotkey(t *testing.T) {
	keys := []Hotkey{{ID: 1, Mods: ModCtrl | ModAlt, Key: 0x0F}, {ID: 2, Key: 0x47}}
	if h, ok := MatchHotkey(keys, ModCtrl|ModAlt, 0x0F); !ok || h.ID != 1 {
		t.Fatal("exact combination not matched")
	}
	if _, ok := MatchHotkey(keys, ModCtrl|ModAlt|ModShift, 0x0F); ok {
		t.Fatal("extra modifier must not match")
	}
	if _, ok := MatchHotkey(keys, ModCtrl, 0x47); ok {
		t.Fatal("bare key hotkey must not match with a modifier")
	}
	if ModOf(KeyRAlt) != ModAlt || ModOf(0xE7) != ModWin || ModOf(0x04) != 0 {
		t.Fatal("ModOf")
	}
}
