package input

import (
	"fmt"
	"strings"
)

// Modifier bits of a Hotkey. Left and right keys count the same.
const (
	ModCtrl uint8 = 1 << iota
	ModAlt
	ModShift
	ModWin
)

// Hotkey is a key combination bound to an action of the server.
type Hotkey struct {
	ID   int    // chosen by the caller, reported back in EvHotkey
	Mods uint8  // exact set of modifiers that must be held
	Key  uint16 // HID usage of the non-modifier key
}

// HotkeySetter is implemented by capturers that detect hotkeys themselves:
// they also see the keys while input is local and keep the combination from
// reaching local programs. Matches are reported as EvHotkey.
type HotkeySetter interface {
	SetHotkeys(keys []Hotkey)
}

// ModOf returns the modifier bit of a modifier key's HID usage, 0 otherwise.
func ModOf(hid uint16) uint8 {
	switch hid {
	case 0xE0, 0xE4:
		return ModCtrl
	case 0xE2, 0xE6:
		return ModAlt
	case 0xE1, 0xE5:
		return ModShift
	case 0xE3, 0xE7:
		return ModWin
	}
	return 0
}

// MatchHotkey returns the hotkey for key pressed with exactly mods.
func MatchHotkey(keys []Hotkey, mods uint8, key uint16) (Hotkey, bool) {
	for _, h := range keys {
		if h.Key == key && h.Mods == mods {
			return h, true
		}
	}
	return Hotkey{}, false
}

var hotkeyNames = map[string]uint16{
	"ENTER": 0x28, "ESC": 0x29, "BACKSPACE": 0x2A, "TAB": 0x2B, "SPACE": 0x2C,
	"-": 0x2D, "=": 0x2E, "[": 0x2F, "]": 0x30, "\\": 0x31, ";": 0x33, "'": 0x34,
	"`": 0x35, ",": 0x36, ".": 0x37, "/": 0x38,
	"CAPSLOCK": 0x39, "PRINTSCREEN": 0x46, "SCROLLLOCK": 0x47, "PAUSE": 0x48,
	"INSERT": 0x49, "HOME": 0x4A, "PAGEUP": 0x4B, "DELETE": 0x4C, "END": 0x4D,
	"PAGEDOWN": 0x4E, "RIGHT": 0x4F, "LEFT": 0x50, "DOWN": 0x51, "UP": 0x52,
}

func init() {
	for c := 'A'; c <= 'Z'; c++ {
		hotkeyNames[string(c)] = 0x04 + uint16(c-'A')
	}
	for d := 1; d <= 9; d++ {
		hotkeyNames[fmt.Sprint(d)] = 0x1E + uint16(d-1)
	}
	hotkeyNames["0"] = 0x27
	for f := 1; f <= 12; f++ {
		hotkeyNames[fmt.Sprintf("F%d", f)] = 0x3A + uint16(f-1)
	}
}

// ParseHotkey reads a combination such as "Ctrl+Alt+L" or "ScrollLock".
// Keys that type text need Ctrl, Alt or Win so the combination can't be hit
// by ordinary typing.
func ParseHotkey(s string) (mods uint8, key uint16, err error) {
	parts := strings.Split(s, "+")
	if strings.HasSuffix(s, "++") || s == "+" { // the "+" key itself can't be bound; "=" is
		return 0, 0, fmt.Errorf("无法识别的快捷键 %q", s)
	}
	for i, p := range parts {
		name := strings.ToUpper(strings.TrimSpace(p))
		if i < len(parts)-1 {
			switch name {
			case "CTRL":
				mods |= ModCtrl
			case "ALT":
				mods |= ModAlt
			case "SHIFT":
				mods |= ModShift
			case "WIN", "CMD", "SUPER":
				mods |= ModWin
			default:
				return 0, 0, fmt.Errorf("无法识别的修饰键 %q", p)
			}
			continue
		}
		k, ok := hotkeyNames[name]
		if !ok {
			return 0, 0, fmt.Errorf("无法识别的按键 %q", p)
		}
		key = k
	}
	standalone := key >= 0x3A && key <= 0x48 // F1-F12, PrintScreen, ScrollLock, Pause
	if mods&(ModCtrl|ModAlt|ModWin) == 0 && !standalone {
		return 0, 0, fmt.Errorf("快捷键 %q 需要包含 Ctrl、Alt 或 Win", s)
	}
	return mods, key, nil
}
