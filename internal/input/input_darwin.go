//go:build darwin

package input

// macOS backend: a CGEventTap for capture and CGEventPost for injection, via
// the C shim in input_darwin.c. Requires the Accessibility permission
// (System Settings > Privacy & Security > Accessibility).

/*
#cgo LDFLAGS: -framework ApplicationServices -framework CoreFoundation
#include "input_darwin.h"
*/
import "C"

import (
	"errors"
	"math"
	"runtime"
	"sync"
	"sync/atomic"
	"time"
)

const Supported = true

var errNotTrusted = errors.New("input: 缺少辅助功能权限，请在 系统设置 > 隐私与安全性 > 辅助功能 中允许 KMGo，然后重新启动")

// CGEventFlags modifier bits.
const (
	macFlagCapsLock = 0x00010000
	macFlagShift    = 0x00020000
	macFlagControl  = 0x00040000
	macFlagOption   = 0x00080000
	macFlagCommand  = 0x00100000
)

const macKeyCapsLock = 57

// Modifier keys arrive as "flags changed" events. The device dependent bits
// (NX_DEVICE*KEYMASK) tell left from right and pressed from released.
var macModifiers = map[uint16]struct {
	device uint64 // device dependent bit in the event flags
	flag   uint64 // device independent CGEventFlags bit
}{
	59: {0x0001, macFlagControl}, // left control
	56: {0x0002, macFlagShift},   // left shift
	60: {0x0004, macFlagShift},   // right shift
	55: {0x0008, macFlagCommand}, // left command
	54: {0x0010, macFlagCommand}, // right command
	58: {0x0020, macFlagOption},  // left option
	61: {0x0040, macFlagOption},  // right option
	62: {0x2000, macFlagControl}, // right control
}

func macBounds() Rect {
	var x, y, w, h C.double
	C.ll_bounds(&x, &y, &w, &h)
	return Rect{int(x), int(y), int(w), int(h)}
}

// CG button number <-> Button.
func buttonFromMac(n int) Button {
	switch n {
	case 0:
		return ButtonLeft
	case 1:
		return ButtonRight
	case 2:
		return ButtonMiddle
	case 3:
		return ButtonX1
	case 4:
		return ButtonX2
	}
	return 0
}

func buttonToMac(b Button) int {
	switch b {
	case ButtonLeft:
		return 0
	case ButtonRight:
		return 1
	case ButtonMiddle:
		return 2
	case ButtonX1:
		return 3
	case ButtonX2:
		return 4
	}
	return -1
}

// ---------------------------------------------------------------- capture

type macCapturer struct {
	events  chan Event
	done    chan struct{}
	grab    atomic.Bool
	grabGen atomic.Uint32

	// Tap thread only.
	seenGen          uint32
	remoteKeys       map[uint16]bool // by virtual keycode
	remoteBtns       uint8
	cx, cy           C.double
	scrollX, scrollY float64 // fractional wheel remainder

	login bool // at the login window: no Accessibility check
}

var activeMacCap atomic.Pointer[macCapturer]

func NewCapturer() (Capturer, error) { return &macCapturer{}, nil }

// NewLoginCapturer and NewLoginInjector are for the worker that launchd runs
// as root at the login window. The Accessibility permission belongs to a
// user and nobody could answer its prompt there; root may tap and post
// events without it.
func NewLoginCapturer() (Capturer, error) { return &macCapturer{login: true}, nil }

func NewLoginInjector() (Injector, error) { return newMacInjector(), nil }

func (c *macCapturer) Start() (<-chan Event, error) {
	if !c.login && C.ll_trusted(1) == 0 {
		return nil, errNotTrusted
	}
	if !activeMacCap.CompareAndSwap(nil, c) {
		return nil, errors.New("input: capturer already running")
	}
	c.events = make(chan Event, 4096)
	c.done = make(chan struct{})
	c.remoteKeys = map[uint16]bool{}
	errc := make(chan error, 1)
	go func() {
		// The tap is serviced by this thread's run loop.
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		defer close(c.done)
		if C.ll_tap_create() != 0 {
			errc <- errNotTrusted
			return
		}
		errc <- nil
		C.ll_tap_run()
	}()
	if err := <-errc; err != nil {
		<-c.done
		activeMacCap.Store(nil)
		return nil, err
	}
	return c.events, nil
}

func (c *macCapturer) Stop() {
	if activeMacCap.Load() != c {
		return
	}
	c.grab.Store(false)
	C.ll_tap_stop()
	<-c.done
	activeMacCap.Store(nil)
	close(c.events)
}

func (c *macCapturer) SetGrab(on bool) error {
	if on {
		// Park the cursor in the middle of the main display.
		var x, y C.double
		C.ll_main_center(&x, &y)
		C.ll_warp(x, y)
		c.grabGen.Add(1)
	}
	c.grab.Store(on)
	return nil
}

func (c *macCapturer) Bounds() Rect { return macBounds() }

func (c *macCapturer) Warp(x, y int) { C.ll_warp(C.double(x), C.double(y)) }

func (c *macCapturer) emit(e Event) {
	select {
	case c.events <- e:
	default:
	}
}

// grabbed reports the grab state and resets per-grab bookkeeping when a new
// grab started. Tap thread only.
func (c *macCapturer) grabbed() bool {
	if g := c.grabGen.Load(); g != c.seenGen {
		c.seenGen = g
		c.remoteKeys = map[uint16]bool{}
		c.remoteBtns = 0
		c.scrollX, c.scrollY = 0, 0
		C.ll_main_center(&c.cx, &c.cy)
	}
	return c.grab.Load()
}

// goTapEvent is called by the C tap callback. Returns 1 to swallow the event.
//
//export goTapEvent
func goTapEvent(kind C.int, x, y C.double, a, b C.int64_t, sy, sx C.double, flags C.uint64_t) C.int {
	c := activeMacCap.Load()
	if c == nil {
		return 0
	}
	if c.onEvent(int(kind), float64(x), float64(y), int(a), int(b), float64(sy), float64(sx), uint64(flags)) {
		return 1
	}
	return 0
}

// wheelUnits converts scroll lines to 120-per-notch units, carrying the
// fractional part (trackpads scroll in fractions of a line).
func wheelUnits(lines float64, rem *float64) int {
	v := lines*120 + *rem
	n := math.Trunc(v)
	*rem = v - n
	return int(n)
}

func (c *macCapturer) onEvent(kind int, x, y float64, a, b int, sy, sx float64, flags uint64) bool {
	grabbed := c.grabbed()
	switch kind {
	case C.LL_EV_MOVE:
		if !grabbed {
			c.emit(Event{Kind: EvMove, X: int(x), Y: int(y)})
			return false
		}
		if a != 0 || b != 0 {
			c.emit(Event{Kind: EvMotion, X: a, Y: b, Grabbed: true})
		}
		// Swallowing the event does not stop the cursor on macOS, so put it
		// back where it was parked.
		C.ll_warp(c.cx, c.cy)
		return true

	case C.LL_EV_BUTTON_DOWN, C.LL_EV_BUTTON_UP:
		btn := buttonFromMac(a)
		if btn == 0 {
			return grabbed
		}
		down := kind == C.LL_EV_BUTTON_DOWN
		mask := uint8(1) << btn
		if !grabbed {
			c.emit(Event{Kind: EvButton, Button: btn, Down: down})
			return false
		}
		if down {
			c.remoteBtns |= mask
		} else if c.remoteBtns&mask == 0 {
			// Pressed before the grab: let the release reach local apps.
			c.emit(Event{Kind: EvButton, Button: btn})
			return false
		} else {
			c.remoteBtns &^= mask
		}
		c.emit(Event{Kind: EvButton, Button: btn, Down: down, Grabbed: true})
		return true

	case C.LL_EV_SCROLL:
		if !grabbed {
			return false
		}
		// CoreGraphics: positive axis 2 scrolls left; the wire format uses
		// positive = right.
		dy := wheelUnits(sy, &c.scrollY)
		dx := wheelUnits(-sx, &c.scrollX)
		if dx != 0 || dy != 0 {
			c.emit(Event{Kind: EvWheel, X: dx, Y: dy, Grabbed: true})
		}
		return true

	case C.LL_EV_KEY_DOWN, C.LL_EV_KEY_UP:
		if !grabbed {
			return false
		}
		return c.onKey(uint16(a), kind == C.LL_EV_KEY_DOWN)

	case C.LL_EV_FLAGS:
		if !grabbed {
			return false
		}
		vk := uint16(a)
		if vk == macKeyCapsLock {
			// Caps Lock reports one event per toggle: forward it as a tap.
			if hid, ok := macToHID[vk]; ok {
				c.emit(Event{Kind: EvKey, Key: hid, Down: true, Grabbed: true})
				c.emit(Event{Kind: EvKey, Key: hid, Down: false, Grabbed: true})
			}
			return true
		}
		m, ok := macModifiers[vk]
		if !ok {
			return false // fn and friends stay local
		}
		return c.onKey(vk, flags&m.device != 0)
	}
	return false
}

func (c *macCapturer) onKey(vk uint16, down bool) bool {
	if !down && !c.remoteKeys[vk] {
		return false // held since before the grab: release it locally
	}
	hid, ok := macToHID[vk]
	if !ok {
		return false // unmapped keys stay local
	}
	if down {
		c.remoteKeys[vk] = true
	} else {
		delete(c.remoteKeys, vk)
	}
	c.emit(Event{Kind: EvKey, Key: hid, Down: down, Grabbed: true})
	return true
}

// ---------------------------------------------------------------- inject

const (
	doubleClickInterval = 500 * time.Millisecond
	doubleClickDistance = 4.0
)

type macInjector struct {
	mu     sync.Mutex
	x, y   float64         // last injected position (global points)
	held   []Button        // buttons currently down, oldest first
	mods   map[uint16]bool // modifier virtual keycodes currently down
	caps   bool
	wheelX int
	wheelY int

	clickBtn   Button
	clickAt    time.Time
	clickX     float64
	clickY     float64
	clickCount int
}

func NewInjector() (Injector, error) {
	if C.ll_trusted(1) == 0 {
		return nil, errNotTrusted
	}
	return newMacInjector(), nil
}

func newMacInjector() *macInjector {
	inj := &macInjector{mods: map[uint16]bool{}}
	var x, y C.double
	C.ll_cursor_pos(&x, &y)
	inj.x, inj.y = float64(x), float64(y)
	return inj
}

func (i *macInjector) Bounds() Rect { return macBounds() }

// flags returns the modifier bits to stamp on injected events; without them
// apps would not see e.g. shift-click or cmd-c.
func (i *macInjector) flags() C.uint64_t {
	var f uint64
	for vk := range i.mods {
		f |= macModifiers[vk].flag
	}
	if i.caps {
		f |= macFlagCapsLock
	}
	return C.uint64_t(f)
}

func (i *macInjector) MoveTo(x, y int) {
	i.mu.Lock()
	defer i.mu.Unlock()
	b := macBounds()
	i.x, i.y = float64(b.X+x), float64(b.Y+y)
	held := -1
	if len(i.held) > 0 {
		held = buttonToMac(i.held[0])
	}
	C.ll_post_mouse(C.LL_MOUSE_MOVE, C.double(i.x), C.double(i.y), C.int(held), 0, i.flags())
}

func (i *macInjector) Button(b Button, down bool) {
	n := buttonToMac(b)
	if n < 0 {
		return
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	kind := C.int(C.LL_MOUSE_UP)
	if down {
		kind = C.LL_MOUSE_DOWN
		now := time.Now()
		if b == i.clickBtn && now.Sub(i.clickAt) < doubleClickInterval &&
			math.Abs(i.x-i.clickX) <= doubleClickDistance && math.Abs(i.y-i.clickY) <= doubleClickDistance {
			i.clickCount++
		} else {
			i.clickCount = 1
		}
		i.clickBtn, i.clickAt, i.clickX, i.clickY = b, now, i.x, i.y
		i.held = append(i.held, b)
	} else {
		for k, h := range i.held {
			if h == b {
				i.held = append(i.held[:k], i.held[k+1:]...)
				break
			}
		}
	}
	C.ll_post_mouse(kind, C.double(i.x), C.double(i.y), C.int(n), C.int(i.clickCount), i.flags())
}

func (i *macInjector) Wheel(dx, dy int) {
	i.mu.Lock()
	i.wheelX += dx
	i.wheelY += dy
	nx, ny := i.wheelX/120, i.wheelY/120
	i.wheelX -= nx * 120
	i.wheelY -= ny * 120
	i.mu.Unlock()
	if nx != 0 || ny != 0 {
		// Positive axis 2 scrolls left in CoreGraphics.
		C.ll_post_scroll(C.int(ny), C.int(-nx))
	}
}

func (i *macInjector) Key(hid uint16, down bool) {
	vk, ok := hidToMac[hid]
	if !ok {
		return
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if _, isMod := macModifiers[vk]; isMod {
		if down {
			i.mods[vk] = true
		} else {
			delete(i.mods, vk)
		}
	} else if vk == macKeyCapsLock && down {
		i.caps = !i.caps
	}
	d := C.int(0)
	if down {
		d = 1
	}
	C.ll_post_key(C.int(vk), d, i.flags())
}
