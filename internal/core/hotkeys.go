package core

import (
	"fmt"
	"sort"

	"KMGo/internal/input"
)

// Hotkey actions of the server.
const (
	HotkeyLock  = "lock"  // keep the input on the current device
	HotkeyLocal = "local" // return to the server's own screen
)

var hotkeyIDs = map[string]int{HotkeyLock: 1, HotkeyLocal: 3}

// DefaultHotkeys are used until the user changes them.
func DefaultHotkeys() map[string]string {
	return map[string]string{
		HotkeyLock:  "Ctrl+Alt+L",
		HotkeyLocal: "Ctrl+Alt+Shift+Backspace",
	}
}

// ParseHotkeys turns the configured combinations into hotkeys. An empty
// combination disables its action.
func ParseHotkeys(m map[string]string) ([]input.Hotkey, error) {
	var out []input.Hotkey
	names := make([]string, 0, len(m))
	for name := range m {
		names = append(names, name)
	}
	sort.Strings(names)
	used := map[[2]uint16]string{}
	for _, name := range names {
		id, ok := hotkeyIDs[name]
		if !ok || m[name] == "" {
			continue
		}
		mods, key, err := input.ParseHotkey(m[name])
		if err != nil {
			return nil, err
		}
		k := [2]uint16{uint16(mods), key}
		if other, dup := used[k]; dup {
			return nil, fmt.Errorf("快捷键 %s 被重复使用（%s 和 %s）", m[name], other, name)
		}
		used[k] = name
		out = append(out, input.Hotkey{ID: id, Mods: mods, Key: key})
	}
	return out, nil
}

// SetHotkeys replaces the hotkeys of a running server.
func (s *Server) SetHotkeys(keys []input.Hotkey) {
	keys = append([]input.Hotkey(nil), keys...)
	s.do(func() {
		s.hotkeys = keys
		s.applyHotkeys()
	})
}

func (s *Server) applyHotkeys() {
	if hs, ok := s.cap.(input.HotkeySetter); ok {
		hs.SetHotkeys(s.hotkeys)
	}
}

// heldMods returns the modifiers currently held on the active client.
func (s *Server) heldMods() uint8 {
	var mods uint8
	for k := range s.keys {
		mods |= input.ModOf(k)
	}
	return mods
}

func (s *Server) onHotkey(id int) {
	switch id {
	case hotkeyIDs[HotkeyLock]:
		s.locked = !s.locked
		where := "本机"
		if s.active != nil {
			where = s.active.name
		}
		if s.locked {
			s.logf("已锁定在 %s，移到屏幕边缘不再切换", where)
		} else {
			s.logf("已解除锁定")
		}
		s.publish()
	case hotkeyIDs[HotkeyLocal]:
		if s.active != nil {
			s.logf("快捷键切回本机")
			s.leave(false)
		}
	}
}
