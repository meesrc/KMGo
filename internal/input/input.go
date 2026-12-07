// Package input abstracts OS level keyboard/mouse capture and injection.
//
// Everything above this package is platform neutral. To support a new OS,
// implement Capturer and Injector in an input_<goos>.go file and translate
// native key codes to/from USB HID usage codes (keyboard page 0x07).
package input

import "errors"

var ErrUnsupported = errors.New("input: 当前操作系统尚未实现键鼠捕获/注入")

type Rect struct{ X, Y, W, H int }

type Button uint8

const (
	ButtonLeft Button = iota + 1
	ButtonRight
	ButtonMiddle
	ButtonX1
	ButtonX2
)

type EventKind uint8

const (
	// EvMove: absolute cursor position (desktop coordinates). Only emitted
	// while not grabbed; the event is not swallowed.
	EvMove EventKind = iota + 1
	// EvMotion: relative movement (X/Y = delta). Only emitted while grabbed.
	EvMotion
	// EvButton: Grabbed tells whether it was swallowed (meant for the remote).
	EvButton
	// EvWheel: X/Y = horizontal/vertical delta, 120 per notch. Grabbed only.
	EvWheel
	// EvKey: Key = HID usage. Grabbed only.
	EvKey
	// EvGrabLost: the OS ended the grab on its own (e.g. the compositor
	// cancelled the capture); input is local again.
	EvGrabLost
	// EvNotice: Text is a message for the user's log.
	EvNotice
	// EvHotkey: X = ID of a hotkey given to HotkeySetter.SetHotkeys.
	EvHotkey
)

type Event struct {
	Kind    EventKind
	X, Y    int
	Button  Button
	Key     uint16
	Down    bool
	Grabbed bool
	Text    string
}

// Capturer observes local input on the machine that owns the keyboard/mouse.
type Capturer interface {
	// Start begins capturing. The channel is closed by Stop.
	Start() (<-chan Event, error)
	Stop()
	// SetGrab(true) swallows all local input and reports it for forwarding;
	// the local cursor is parked. SetGrab(false) restores normal behaviour.
	// Grabbing can fail (e.g. another X11 client holds a grab); then nothing
	// changed.
	SetGrab(on bool) error
	// Bounds returns the desktop rectangle in the coordinates used by EvMove.
	Bounds() Rect
	// Warp moves the local cursor (desktop coordinates).
	Warp(x, y int)
}

// EdgeSetter is implemented by capturers where the OS, not the core, detects
// the cursor crossing a screen edge (Wayland pointer barriers). The core
// tells them which edges currently lead to a connected client.
type EdgeSetter interface {
	SetEdges(left, right, top, bottom bool)
}

// Resetter is implemented by injectors that only know relative motion and
// have to re-synchronize the cursor position when control enters the screen.
// ButtonQuerier is implemented by capturers that can ask the system whether
// a mouse button is physically held right now.
type ButtonQuerier interface {
	ButtonsHeld() bool
}

type Resetter interface {
	Reset()
}

// Injector synthesizes input on the controlled machine. Implementations that
// hold OS resources also implement io.Closer.
type Injector interface {
	// Bounds returns the desktop rectangle; MoveTo is relative to its origin.
	Bounds() Rect
	MoveTo(x, y int)
	Button(b Button, down bool)
	Wheel(dx, dy int)
	Key(hid uint16, down bool)
}

// HID usages the core needs to know about.
const (
	KeyBackspace uint16 = 0x2A
	KeyLCtrl     uint16 = 0xE0
	KeyLShift    uint16 = 0xE1
	KeyLAlt      uint16 = 0xE2
	KeyRCtrl     uint16 = 0xE4
	KeyRShift    uint16 = 0xE5
	KeyRAlt      uint16 = 0xE6
)
