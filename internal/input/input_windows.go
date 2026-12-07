//go:build windows

package input

import (
	"errors"
	"fmt"
	"runtime"
	"sync"
	"sync/atomic"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

const Supported = true

var (
	user32   = windows.NewLazySystemDLL("user32.dll")
	kernel32 = windows.NewLazySystemDLL("kernel32.dll")

	procSetWindowsHookEx    = user32.NewProc("SetWindowsHookExW")
	procUnhookWindowsHookEx = user32.NewProc("UnhookWindowsHookEx")
	procCallNextHookEx      = user32.NewProc("CallNextHookEx")
	procGetMessage          = user32.NewProc("GetMessageW")
	procPostThreadMessage   = user32.NewProc("PostThreadMessageW")
	procGetCursorPos        = user32.NewProc("GetCursorPos")
	procSetCursorPos        = user32.NewProc("SetCursorPos")
	procGetSystemMetrics    = user32.NewProc("GetSystemMetrics")
	procSendInput           = user32.NewProc("SendInput")
	procMapVirtualKey       = user32.NewProc("MapVirtualKeyW")
	procSetDpiAwarenessCtx  = user32.NewProc("SetProcessDpiAwarenessContext")
	procGetModuleHandle     = kernel32.NewProc("GetModuleHandleW")
	procGetAsyncKeyState    = user32.NewProc("GetAsyncKeyState")
	procSetTimer            = user32.NewProc("SetTimer")
	procKillTimer           = user32.NewProc("KillTimer")
	procGetLastInputInfo    = user32.NewProc("GetLastInputInfo")
	procGetForegroundWindow = user32.NewProc("GetForegroundWindow")
	procGetWindowThreadPID  = user32.NewProc("GetWindowThreadProcessId")
	procGetTickCount        = kernel32.NewProc("GetTickCount")
	procSetThreadPriority   = kernel32.NewProc("SetThreadPriority")
	procSetProcessInfo      = kernel32.NewProc("SetProcessInformation")
)

const (
	whKeyboardLL = 13
	whMouseLL    = 14

	wmQuit        = 0x0012
	wmTimer       = 0x0113
	wmReinstall   = 0x8000 + 1 // WM_APP+1: reinstall the hooks (tests)
	wmKeyDown     = 0x0100
	wmSysKeyDown  = 0x0104
	wmMouseMove   = 0x0200
	wmLButtonDown = 0x0201
	wmLButtonUp   = 0x0202
	wmRButtonDown = 0x0204
	wmRButtonUp   = 0x0205
	wmMButtonDown = 0x0207
	wmMButtonUp   = 0x0208
	wmMouseWheel  = 0x020A
	wmXButtonDown = 0x020B
	wmXButtonUp   = 0x020C
	wmMouseHWheel = 0x020E

	llkhfExtended = 0x01
	llkhfInjected = 0x10
	llmhfInjected = 0x01

	smCXScreen        = 0
	smCYScreen        = 1
	smXVirtualScreen  = 76
	smYVirtualScreen  = 77
	smCXVirtualScreen = 78
	smCYVirtualScreen = 79

	inputMouse    = 0
	inputKeyboard = 1

	mouseeventfMove        = 0x0001
	mouseeventfLeftDown    = 0x0002
	mouseeventfLeftUp      = 0x0004
	mouseeventfRightDown   = 0x0008
	mouseeventfRightUp     = 0x0010
	mouseeventfMiddleDown  = 0x0020
	mouseeventfMiddleUp    = 0x0040
	mouseeventfXDown       = 0x0080
	mouseeventfXUp         = 0x0100
	mouseeventfWheel       = 0x0800
	mouseeventfHWheel      = 0x1000
	mouseeventfVirtualDesk = 0x4000
	mouseeventfAbsolute    = 0x8000

	keyeventfExtended = 0x0001
	keyeventfKeyUp    = 0x0002
	keyeventfScancode = 0x0008
)

type point struct{ x, y int32 }

type msllHook struct {
	pt        point
	mouseData uint32
	flags     uint32
	time      uint32
	extra     uintptr
}

type kbdllHook struct {
	vkCode   uint32
	scanCode uint32
	flags    uint32
	time     uint32
	extra    uintptr
}

type winMsg struct {
	hwnd    uintptr
	message uint32
	wParam  uintptr
	lParam  uintptr
	time    uint32
	pt      point
	private uint32
}

// INPUT layouts. The nested struct is pointer aligned, which reproduces the
// C union offset on both 386 and amd64.
type mouseInput struct {
	dx, dy    int32
	mouseData uint32
	flags     uint32
	time      uint32
	extra     uintptr
}

type keybdInput struct {
	vk, scan uint16
	flags    uint32
	time     uint32
	extra    uintptr
	_        [8]byte
}

type mouseInputRec struct {
	typ uint32
	mi  mouseInput
}

type keybdInputRec struct {
	typ uint32
	ki  keybdInput
}

func init() {
	// Per-monitor-v2 so hook coordinates, metrics and SetCursorPos all use
	// physical pixels. Fails harmlessly if the manifest already set it.
	if procSetDpiAwarenessCtx.Find() == nil {
		procSetDpiAwarenessCtx.Call(^uintptr(3)) // DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2 (-4)
	}
}

func tick() uint32 {
	r, _, _ := procGetTickCount.Call()
	return uint32(r)
}

var tuneOnce sync.Once

// tuneProcess keeps input handling responsive while the window is minimized
// or in the background: Windows may otherwise throttle the process, and a low
// level hook that answers too slowly is silently removed.
func tuneProcess() {
	tuneOnce.Do(func() {
		windows.SetPriorityClass(windows.CurrentProcess(), windows.ABOVE_NORMAL_PRIORITY_CLASS)
		if procSetProcessInfo.Find() != nil {
			return
		}
		// PROCESS_POWER_THROTTLING_STATE: opt out of execution speed (EcoQoS)
		// and, on Windows 11, timer resolution throttling.
		const processPowerThrottling = 4
		for _, mask := range []uint32{0x1 | 0x4, 0x1} { // older systems reject 0x4
			st := struct{ version, controlMask, stateMask uint32 }{1, mask, 0}
			r, _, _ := procSetProcessInfo.Call(uintptr(windows.CurrentProcess()), processPowerThrottling,
				uintptr(unsafe.Pointer(&st)), unsafe.Sizeof(st))
			if r != 0 {
				break
			}
		}
	})
}

// foregroundElevated reports whether the foreground window belongs to a
// process with higher privileges than ours. Windows (UIPI) hides the input
// going to such windows from our hooks and blocks SendInput into them.
func foregroundElevated() bool {
	if windows.GetCurrentProcessToken().IsElevated() {
		return false
	}
	hwnd, _, _ := procGetForegroundWindow.Call()
	if hwnd == 0 {
		return false
	}
	var pid uint32
	procGetWindowThreadPID.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
	if pid == 0 || pid == windows.GetCurrentProcessId() {
		return false
	}
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return errors.Is(err, windows.ERROR_ACCESS_DENIED)
	}
	defer windows.CloseHandle(h)
	var tok windows.Token
	if err := windows.OpenProcessToken(h, windows.TOKEN_QUERY, &tok); err != nil {
		return errors.Is(err, windows.ERROR_ACCESS_DENIED)
	}
	defer tok.Close()
	return tok.IsElevated()
}

const elevatedHint = "当前前台窗口是以管理员身份运行的程序，Windows 不允许普通权限的 KMGo 接管它的键鼠；请以管理员身份运行 KMGo，或先切到其他窗口"

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

func metric(i int) int {
	r, _, _ := procGetSystemMetrics.Call(uintptr(i))
	return int(int32(r))
}

func virtualBounds() Rect {
	return Rect{metric(smXVirtualScreen), metric(smYVirtualScreen), metric(smCXVirtualScreen), metric(smCYVirtualScreen)}
}

// ---------------------------------------------------------------- capture

type winCapturer struct {
	events   chan Event
	done     chan struct{}
	threadID atomic.Uint32
	grab     atomic.Bool
	grabGen  atomic.Uint32

	parkX, parkY atomic.Int32  // where the cursor rests while grabbed
	jumpLimit    atomic.Int32  // larger deltas right after a grab are discarded
	lastHook     atomic.Uint32 // tick of the last hook call
	hookCalls    atomic.Uint32

	hotkeys atomic.Pointer[[]Hotkey]

	// Hook thread only.
	hkDown       [256]bool // keys whose press triggered a hotkey
	localDown    [256]bool // keys the local system saw go down before the grab
	grabTick     uint32    // when the current grab was first seen
	seenCalls    uint32
	missed       int
	noticeAt     uint32
	elevatedSaid bool
	seenGen      uint32
	remoteKeys   [256]bool
	remoteBtns   uint8
}

// injectTag marks the input our own injector produces (dwExtraInfo) so the
// hooks can skip exactly that. Other synthetic input is treated like real
// input: mouse/keyboard utilities, remote desktop tools and some drivers
// re-inject everything the user does, and it must still be forwarded.
const injectTag = 0x4C4C4E4B // "LLNK"

var (
	activeCap  atomic.Pointer[winCapturer]
	cbOnce     sync.Once
	kbCallback uintptr
	msCallback uintptr
)

func NewCapturer() (Capturer, error) {
	tuneProcess()
	return &winCapturer{}, nil
}

func (c *winCapturer) Start() (<-chan Event, error) {
	if !activeCap.CompareAndSwap(nil, c) {
		return nil, errors.New("input: capturer already running")
	}
	cbOnce.Do(func() {
		kbCallback = syscall.NewCallback(keyboardProc)
		msCallback = syscall.NewCallback(mouseProc)
	})
	c.events = make(chan Event, 4096)
	c.done = make(chan struct{})
	errc := make(chan error, 1)
	go c.loop(errc)
	if err := <-errc; err != nil {
		<-c.done
		activeCap.Store(nil)
		return nil, err
	}
	return c.events, nil
}

// loop owns the hooks: low level hooks are called on the installing thread,
// which must pump messages.
func (c *winCapturer) loop(errc chan<- error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer close(c.done)

	hmod, _, _ := procGetModuleHandle.Call(0)
	var kb, ms uintptr
	uninstall := func() {
		if kb != 0 {
			procUnhookWindowsHookEx.Call(kb)
		}
		if ms != 0 {
			procUnhookWindowsHookEx.Call(ms)
		}
		kb, ms = 0, 0
	}
	install := func() error {
		var err error
		if kb, _, err = procSetWindowsHookEx.Call(whKeyboardLL, kbCallback, hmod, 0); kb == 0 {
			return fmt.Errorf("input: SetWindowsHookEx(keyboard): %w", err)
		}
		if ms, _, err = procSetWindowsHookEx.Call(whMouseLL, msCallback, hmod, 0); ms == 0 {
			uninstall()
			return fmt.Errorf("input: SetWindowsHookEx(mouse): %w", err)
		}
		return nil
	}
	if err := install(); err != nil {
		errc <- err
		return
	}
	defer func() { uninstall() }()

	// The hook must answer within the system timeout whatever else is busy.
	const threadPriorityHighest = 2
	procSetThreadPriority.Call(^uintptr(1), threadPriorityHighest) // current thread
	defer procSetThreadPriority.Call(^uintptr(1), 0)

	c.lastHook.Store(tick())
	timer, _, _ := procSetTimer.Call(0, 0, 500, 0)
	defer procKillTimer.Call(0, timer)

	c.threadID.Store(windows.GetCurrentThreadId())
	errc <- nil

	var m winMsg
	for {
		r, _, _ := procGetMessage.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) <= 0 {
			return
		}
		switch m.message {
		case wmReinstall:
			uninstall()
			install()
		case wmTimer:
			if !c.missedInput() {
				continue
			}
			// The system saw input that never reached the hooks: either they
			// were removed (hook timeout) or the input went to an elevated
			// window. Reinstalling fixes the first case.
			if foregroundElevated() {
				// Expected while an elevated window is in use and nothing a
				// reinstall can fix: say it once per episode.
				if !c.elevatedSaid {
					c.elevatedSaid = true
					c.emit(Event{Kind: EvNotice, Text: elevatedHint})
				}
			} else {
				uninstall()
				if err := install(); err != nil {
					c.notice(err.Error())
				} else {
					c.notice("键鼠钩子没有收到系统输入，已重新安装")
				}
			}
			if c.grab.CompareAndSwap(true, false) {
				c.emit(Event{Kind: EvGrabLost}) // local input is not being swallowed
			}
		}
	}
}

// missedInput reports whether the system keeps receiving input that the
// hooks don't see. Hook thread only.
func (c *winCapturer) missedInput() bool {
	if n := c.hookCalls.Load(); n != c.seenCalls {
		c.seenCalls, c.missed = n, 0
		c.elevatedSaid = false
	}
	li := struct{ size, time uint32 }{size: 8}
	if r, _, _ := procGetLastInputInfo.Call(uintptr(unsafe.Pointer(&li))); r == 0 {
		return false
	}
	if int32(li.time-c.lastHook.Load()) < 300 {
		return false
	}
	c.lastHook.Store(li.time) // count each stretch of unseen input once
	if c.missed++; c.missed < 2 {
		return false
	}
	c.missed = 0
	return true
}

// notice sends a log line, at most one every 30 seconds. Hook thread only.
func (c *winCapturer) notice(text string) {
	if now := tick(); c.noticeAt == 0 || now-c.noticeAt > 30000 {
		c.noticeAt = now | 1
		c.emit(Event{Kind: EvNotice, Text: text})
	}
}

func (c *winCapturer) Stop() {
	if activeCap.Load() != c {
		return
	}
	c.grab.Store(false)
	procPostThreadMessage.Call(uintptr(c.threadID.Load()), wmQuit, 0, 0)
	<-c.done
	activeCap.Store(nil)
	close(c.events)
}

func (c *winCapturer) SetGrab(on bool) error {
	if on {
		if foregroundElevated() {
			return errors.New(elevatedHint)
		}
		// Park the cursor in the middle of the primary monitor so relative
		// movement is never clipped by a screen edge.
		px, py := metric(smCXScreen)/2, metric(smCYScreen)/2
		c.parkX.Store(int32(px))
		c.parkY.Store(int32(py))
		c.jumpLimit.Store(int32(max(64, min(px, py)/4))) // an eighth of the smaller screen side
		procSetCursorPos.Call(uintptr(px), uintptr(py))
		c.grabGen.Add(1)
	}
	c.grab.Store(on)
	return nil
}

func (c *winCapturer) Bounds() Rect { return virtualBounds() }

// ButtonsHeld asks the system instead of trusting the hook history: a button
// release the hooks never saw must not block switching forever.
func (c *winCapturer) ButtonsHeld() bool {
	for _, vk := range []uintptr{0x01, 0x02, 0x04, 0x05, 0x06} { // L, R, M, X1, X2
		if r, _, _ := procGetAsyncKeyState.Call(vk); r&0x8000 != 0 {
			return true
		}
	}
	return false
}

func (c *winCapturer) Warp(x, y int) {
	procSetCursorPos.Call(uintptr(int32(x)), uintptr(int32(y)))
}

// emit never blocks: the hook must return quickly or Windows removes it.
func (c *winCapturer) emit(e Event) {
	select {
	case c.events <- e:
	default:
	}
}

// grabbed reports the grab state and resets per-grab bookkeeping when a new
// grab started. Hook thread only.
func (c *winCapturer) grabbed() bool {
	if g := c.grabGen.Load(); g != c.seenGen {
		c.seenGen = g
		c.remoteKeys = [256]bool{}
		c.remoteBtns = 0
		c.grabTick = tick()
		// Keys that are down right now were pressed locally; their release
		// has to reach the local system too.
		for vk := uintptr(8); vk < 256; vk++ {
			r, _, _ := procGetAsyncKeyState.Call(vk)
			c.localDown[vk] = r&0x8000 != 0
		}
	}
	return c.grab.Load()
}

func mouseProc(nCode, wParam, lParam uintptr) uintptr {
	if c := activeCap.Load(); c != nil && int32(nCode) == 0 {
		c.lastHook.Store(tick())
		c.hookCalls.Add(1)
		info := *(**msllHook)(unsafe.Pointer(&lParam))
		// Injected events (including our own injector on a loopback setup)
		// are never forwarded.
		if info.extra != injectTag && c.onMouse(uint32(wParam), info) {
			return 1
		}
	}
	r, _, _ := procCallNextHookEx.Call(0, nCode, wParam, lParam)
	return r
}

// onMouse returns true to swallow the event.
func (c *winCapturer) onMouse(msg uint32, info *msllHook) bool {
	grabbed := c.grabbed()
	hiword := int(int16(info.mouseData >> 16))

	var btn Button
	var down bool
	switch msg {
	case wmMouseMove:
		if !grabbed {
			c.emit(Event{Kind: EvMove, X: int(info.pt.x), Y: int(info.pt.y)})
			return false
		}
		// Swallowed moves leave the cursor where it is, so the delta is the
		// proposed position minus the current one.
		var cur point
		if r, _, _ := procGetCursorPos.Call(uintptr(unsafe.Pointer(&cur))); r == 0 {
			return true // no reference position: drop rather than send garbage
		}
		// The move that parks the cursor (SetCursorPos in SetGrab) can reach
		// the hook after the grab is on, while the cursor is still at the
		// edge. It must go through, or the cursor never gets parked, and it
		// must not count as motion: that jump would throw the remote cursor
		// across the screen and straight back over the edge. A real move
		// can only propose the park position when its delta is zero.
		if int(info.pt.x) == int(c.parkX.Load()) && int(info.pt.y) == int(c.parkY.Load()) {
			return false
		}
		// While the cursor is being parked, the event and the position read
		// here can disagree: either may still refer to the place at the edge.
		// The reference that fits gives a hand-sized delta, the other one a
		// jump of about half the screen, so take the smaller.
		dx, dy := int(info.pt.x-cur.x), int(info.pt.y-cur.y)
		if px, py := int(info.pt.x-c.parkX.Load()), int(info.pt.y-c.parkY.Load()); abs(px)+abs(py) < abs(dx)+abs(dy) {
			dx, dy = px, py
		}
		// If neither fits, the event was computed from a position that no
		// longer exists. Right after the switch a jump can only be that.
		if lim := int(c.jumpLimit.Load()); tick()-c.grabTick < 200 && (abs(dx) > lim || abs(dy) > lim) {
			return true
		}
		if dx != 0 || dy != 0 {
			c.emit(Event{Kind: EvMotion, X: dx, Y: dy, Grabbed: true})
		}
		return true
	case wmMouseWheel:
		if grabbed {
			c.emit(Event{Kind: EvWheel, Y: hiword, Grabbed: true})
		}
		return grabbed
	case wmMouseHWheel:
		if grabbed {
			c.emit(Event{Kind: EvWheel, X: hiword, Grabbed: true})
		}
		return grabbed
	case wmLButtonDown, wmLButtonUp:
		btn, down = ButtonLeft, msg == wmLButtonDown
	case wmRButtonDown, wmRButtonUp:
		btn, down = ButtonRight, msg == wmRButtonDown
	case wmMButtonDown, wmMButtonUp:
		btn, down = ButtonMiddle, msg == wmMButtonDown
	case wmXButtonDown, wmXButtonUp:
		btn, down = ButtonX1, msg == wmXButtonDown
		if hiword == 2 {
			btn = ButtonX2
		}
	default:
		return false
	}

	mask := uint8(1) << btn
	if grabbed {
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
	}
	c.emit(Event{Kind: EvButton, Button: btn, Down: down})
	return false
}

func keyboardProc(nCode, wParam, lParam uintptr) uintptr {
	if c := activeCap.Load(); c != nil && int32(nCode) == 0 {
		c.lastHook.Store(tick())
		c.hookCalls.Add(1)
		info := *(**kbdllHook)(unsafe.Pointer(&lParam))
		if info.extra != injectTag && c.onKey(uint32(wParam), info) {
			return 1
		}
	}
	r, _, _ := procCallNextHookEx.Call(0, nCode, wParam, lParam)
	return r
}

// SetHotkeys makes the hook watch for the combinations in both states and
// keep them away from local programs and clients.
func (c *winCapturer) SetHotkeys(keys []Hotkey) {
	keys = append([]Hotkey(nil), keys...)
	c.hotkeys.Store(&keys)
}

// heldMods returns the modifiers that are down. Keys swallowed during a grab
// never reach the system's key state, so the hook's own record is added.
func (c *winCapturer) heldMods() uint8 {
	var mods uint8
	for _, m := range [...]struct {
		bit    uint8
		vk, vr uintptr
	}{{ModCtrl, 0xA2, 0xA3}, {ModAlt, 0xA4, 0xA5}, {ModShift, 0xA0, 0xA1}, {ModWin, 0x5B, 0x5C}} {
		for _, vk := range [...]uintptr{m.vk, m.vr} {
			if r, _, _ := procGetAsyncKeyState.Call(vk); r&0x8000 != 0 || c.remoteKeys[vk] {
				mods |= m.bit
			}
		}
	}
	return mods
}

// onHotkey handles hotkey presses; it returns true to swallow the event.
func (c *winCapturer) onHotkey(vk uint32, down bool, info *kbdllHook) bool {
	keys := c.hotkeys.Load()
	if keys == nil || len(*keys) == 0 {
		return false
	}
	if !down {
		if c.hkDown[vk] {
			c.hkDown[vk] = false
			return true // the release belongs to the swallowed press
		}
		return false
	}
	if c.hkDown[vk] {
		return true // auto-repeat of the swallowed press, whatever is held by now
	}
	hid := toHID(info.vkCode, info.scanCode, info.flags&llkhfExtended != 0)
	used := false
	for _, h := range *keys {
		used = used || h.Key == hid
	}
	if hid == 0 || !used {
		return false
	}
	h, ok := MatchHotkey(*keys, c.heldMods(), hid)
	if !ok {
		return false
	}
	c.hkDown[vk] = true
	c.emit(Event{Kind: EvHotkey, X: h.ID})
	return true
}

// onKey returns true to swallow the event. A key belongs to whichever side
// saw it go down, and that side must also get the release:
//   - localDown: pressed before the grab, the local system has it down;
//   - remoteKeys: pressed (or repeated) during the grab, the client has it.
//
// A key held across the switch auto-repeats on the other side; those repeats
// must not be mistaken for a fresh press.
func (c *winCapturer) onKey(msg uint32, info *kbdllHook) bool {
	grabbed := c.grabbed()
	down := msg == wmKeyDown || msg == wmSysKeyDown
	vk := info.vkCode & 0xff
	if c.onHotkey(vk, down, info) {
		return true
	}
	hid := toHID(info.vkCode, info.scanCode, info.flags&llkhfExtended != 0)

	if !grabbed {
		if c.localDown[vk] {
			if !down {
				c.localDown[vk], c.remoteKeys[vk] = false, false
			}
			return false
		}
		if c.remoteKeys[vk] {
			// Still held from the time on the client, which has already
			// released it: neither the repeats nor the release are local.
			if !down {
				c.remoteKeys[vk] = false
			}
			return true
		}
		return false
	}

	if c.localDown[vk] {
		if down {
			// Repeat of a key held since before the grab: the client now
			// gets it as pressed, the local system has it already.
			if hid != 0 && !c.remoteKeys[vk] {
				c.remoteKeys[vk] = true
				c.emit(Event{Kind: EvKey, Key: hid, Down: true, Grabbed: true})
			}
			return true
		}
		c.localDown[vk] = false
		if c.remoteKeys[vk] {
			c.remoteKeys[vk] = false
			c.emit(Event{Kind: EvKey, Key: hid, Down: false, Grabbed: true})
		}
		return false // the local system needs this release
	}
	if !down && !c.remoteKeys[vk] {
		return false // a release nobody is waiting for
	}
	if hid == 0 {
		return false // unmapped (media keys etc.) stay local
	}
	c.remoteKeys[vk] = down
	c.emit(Event{Kind: EvKey, Key: hid, Down: down, Grabbed: true})
	return true
}

// ---------------------------------------------------------------- inject

type winInjector struct{}

func newLocalInjector() winInjector {
	tuneProcess()
	return winInjector{}
}

// NewInjector returns the networked client's injector. It relays input to a
// SYSTEM helper that follows the input desktop (so the UAC secure desktop works
// too), falling back to local injection when no helper is connected.
func NewInjector() (Injector, error) {
	return newRelayInjector(), nil
}

// The login screen is another desktop of the same kind, and the worker there
// already runs as SYSTEM on it: it injects directly, without the relay.
func NewLoginInjector() (Injector, error) { return newLocalInjector(), nil }
func NewLoginCapturer() (Capturer, error) { return NewCapturer() }

func (winInjector) Bounds() Rect { return virtualBounds() }

func sendMouse(flags, data uint32, dx, dy int32) {
	in := mouseInputRec{typ: inputMouse, mi: mouseInput{dx: dx, dy: dy, mouseData: data, flags: flags, extra: injectTag}}
	procSendInput.Call(1, uintptr(unsafe.Pointer(&in)), unsafe.Sizeof(in))
}

func (winInjector) MoveTo(x, y int) {
	b := virtualBounds()
	if b.W < 2 || b.H < 2 {
		return
	}
	nx := int32(x * 65535 / (b.W - 1))
	ny := int32(y * 65535 / (b.H - 1))
	sendMouse(mouseeventfMove|mouseeventfAbsolute|mouseeventfVirtualDesk, 0, nx, ny)
}

func (winInjector) Button(b Button, down bool) {
	var flags, data uint32
	switch b {
	case ButtonLeft:
		flags = mouseeventfLeftUp
		if down {
			flags = mouseeventfLeftDown
		}
	case ButtonRight:
		flags = mouseeventfRightUp
		if down {
			flags = mouseeventfRightDown
		}
	case ButtonMiddle:
		flags = mouseeventfMiddleUp
		if down {
			flags = mouseeventfMiddleDown
		}
	case ButtonX1, ButtonX2:
		flags = mouseeventfXUp
		if down {
			flags = mouseeventfXDown
		}
		data = uint32(b - ButtonX1 + 1)
	default:
		return
	}
	sendMouse(flags, data, 0, 0)
}

func (winInjector) Wheel(dx, dy int) {
	if dy != 0 {
		sendMouse(mouseeventfWheel, uint32(int32(dy)), 0, 0)
	}
	if dx != 0 {
		sendMouse(mouseeventfHWheel, uint32(int32(dx)), 0, 0)
	}
}

func (winInjector) Key(hid uint16, down bool) {
	in := keybdInputRec{typ: inputKeyboard}
	in.ki.extra = injectTag
	switch hid {
	case hidPause:
		in.ki.vk = vkPause
	case hidNumLock:
		in.ki.vk = vkNumLock
	default:
		e, ok := hidToSC[hid]
		if !ok {
			return
		}
		in.ki.scan = e.sc
		in.ki.flags = keyeventfScancode
		if e.ext {
			in.ki.flags |= keyeventfExtended
		}
	}
	if !down {
		in.ki.flags |= keyeventfKeyUp
	}
	procSendInput.Call(1, uintptr(unsafe.Pointer(&in)), unsafe.Sizeof(in))
}
