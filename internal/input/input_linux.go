//go:build linux

package input

// Linux has two backends, both pure Go (no cgo):
//   - X11 (this file): core protocol grabs for capture, XTEST for injection.
//   - Wayland (wayland_*_linux.go): the InputCapture and RemoteDesktop desktop
//     portals, because a Wayland compositor does not let a normal client
//     observe, grab or synthesize global input directly.

import (
	"errors"
	"fmt"
	"os"
	"sync"
	"time"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xproto"
	"github.com/jezek/xgb/xtest"
)

const Supported = true

const (
	// X11 keycode = evdev code + 8 with the evdev/libinput drivers.
	xKeycodeOffset = 8

	// Core pointer button numbers.
	xBtnLeft, xBtnMiddle, xBtnRight          = 1, 2, 3
	xBtnWheelUp, xBtnWheelDown               = 4, 5
	xBtnWheelLeft, xBtnWheelRight            = 6, 7
	xBtnX1, xBtnX2                           = 8, 9
	xMaskButton1, xMaskButton2, xMaskButton3 = 0x100, 0x200, 0x400

	pollInterval = 8 * time.Millisecond
)

// isWayland reports whether this is a Wayland session. KMGO_FORCE_X11=1
// forces the X11 backend (which then only sees XWayland clients).
func isWayland() bool {
	if os.Getenv("KMGO_FORCE_X11") != "" {
		return false
	}
	return os.Getenv("XDG_SESSION_TYPE") == "wayland" || os.Getenv("WAYLAND_DISPLAY") != ""
}

func NewCapturer() (Capturer, error) {
	if isWayland() {
		return newWaylandCapturer()
	}
	return &x11Capturer{}, nil
}

func NewInjector() (Injector, error) {
	if isWayland() {
		return newWaylandInjector()
	}
	return newX11Injector()
}

func openDisplay() (*xgb.Conn, error) {
	if os.Getenv("DISPLAY") == "" {
		return nil, errors.New("input: 未设置 DISPLAY，找不到 X11 显示")
	}
	conn, err := xgb.NewConn()
	if err != nil {
		return nil, fmt.Errorf("input: 连接 X server 失败: %w", err)
	}
	return conn, nil
}

func rootBounds(conn *xgb.Conn, root xproto.Window, fallback Rect) Rect {
	g, err := xproto.GetGeometry(conn, xproto.Drawable(root)).Reply()
	if err != nil || g.Width == 0 || g.Height == 0 {
		return fallback
	}
	return Rect{W: int(g.Width), H: int(g.Height)}
}

func buttonFromX(detail xproto.Button) Button {
	switch detail {
	case xBtnLeft:
		return ButtonLeft
	case xBtnMiddle:
		return ButtonMiddle
	case xBtnRight:
		return ButtonRight
	case xBtnX1:
		return ButtonX1
	case xBtnX2:
		return ButtonX2
	}
	return 0
}

func buttonToX(b Button) byte {
	switch b {
	case ButtonLeft:
		return xBtnLeft
	case ButtonMiddle:
		return xBtnMiddle
	case ButtonRight:
		return xBtnRight
	case ButtonX1:
		return xBtnX1
	case ButtonX2:
		return xBtnX2
	}
	return 0
}

// ---------------------------------------------------------------- capture

type x11Capturer struct {
	conn   *xgb.Conn
	root   xproto.Window
	cursor xproto.Cursor
	events chan Event
	quit   chan struct{}
	wg     sync.WaitGroup

	mu           sync.Mutex
	grab         bool
	cx, cy       int16 // parking position (screen centre)
	lastX, lastY int16
	warping      bool // a warp to the centre is in flight
	remoteKeys   map[xproto.Keycode]bool
	remoteBtns   map[xproto.Button]bool
	bounds       Rect
	boundsAt     time.Time
	pending      xgb.Event // one event of look-ahead (event loop only)
}

func (c *x11Capturer) Start() (<-chan Event, error) {
	conn, err := openDisplay()
	if err != nil {
		return nil, err
	}
	screen := xproto.Setup(conn).DefaultScreen(conn)
	c.conn, c.root = conn, screen.Root
	c.bounds = Rect{W: int(screen.WidthInPixels), H: int(screen.HeightInPixels)}
	c.remoteKeys = map[xproto.Keycode]bool{}
	c.remoteBtns = map[xproto.Button]bool{}
	c.events = make(chan Event, 4096)
	c.quit = make(chan struct{})
	if err := c.createBlankCursor(); err != nil {
		conn.Close()
		return nil, err
	}
	c.wg.Add(2)
	go c.eventLoop()
	go c.pollLoop()
	return c.events, nil
}

// createBlankCursor builds a fully transparent cursor shown while grabbed.
func (c *x11Capturer) createBlankCursor() error {
	pix, err := xproto.NewPixmapId(c.conn)
	if err != nil {
		return err
	}
	gc, err := xproto.NewGcontextId(c.conn)
	if err != nil {
		return err
	}
	cur, err := xproto.NewCursorId(c.conn)
	if err != nil {
		return err
	}
	xproto.CreatePixmap(c.conn, 1, pix, xproto.Drawable(c.root), 1, 1)
	xproto.CreateGC(c.conn, gc, xproto.Drawable(pix), xproto.GcForeground, []uint32{0})
	xproto.PolyFillRectangle(c.conn, xproto.Drawable(pix), gc, []xproto.Rectangle{{X: 0, Y: 0, Width: 1, Height: 1}})
	// An all-zero mask makes every pixel transparent.
	if err := xproto.CreateCursorChecked(c.conn, cur, pix, pix, 0, 0, 0, 0, 0, 0, 0, 0).Check(); err != nil {
		return fmt.Errorf("input: 创建隐藏光标失败: %w", err)
	}
	xproto.FreeGC(c.conn, gc)
	xproto.FreePixmap(c.conn, pix)
	c.cursor = cur
	return nil
}

func (c *x11Capturer) Stop() {
	if c.conn == nil {
		return
	}
	c.SetGrab(false)
	close(c.quit)
	c.conn.Close()
	c.wg.Wait()
	close(c.events)
	c.conn = nil
}

func (c *x11Capturer) emit(e Event) {
	select {
	case c.events <- e:
	default:
	}
}

func (c *x11Capturer) Bounds() Rect {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.boundsLocked()
}

// boundsLocked re-reads the root window size at most once per second so
// resolution changes (xrandr) are picked up.
func (c *x11Capturer) boundsLocked() Rect {
	if time.Since(c.boundsAt) > time.Second {
		c.bounds = rootBounds(c.conn, c.root, c.bounds)
		c.boundsAt = time.Now()
	}
	return c.bounds
}

func (c *x11Capturer) Warp(x, y int) {
	xproto.WarpPointer(c.conn, 0, c.root, 0, 0, 0, 0, int16(x), int16(y))
}

func (c *x11Capturer) SetGrab(on bool) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if on == c.grab {
		return nil
	}
	if !on {
		xproto.UngrabPointer(c.conn, xproto.TimeCurrentTime)
		xproto.UngrabKeyboard(c.conn, xproto.TimeCurrentTime)
		c.grab = false
		return nil
	}

	const mask = xproto.EventMaskButtonPress | xproto.EventMaskButtonRelease | xproto.EventMaskPointerMotion
	p, err := xproto.GrabPointer(c.conn, false, c.root, mask, xproto.GrabModeAsync, xproto.GrabModeAsync,
		0, c.cursor, xproto.TimeCurrentTime).Reply()
	if err != nil {
		return fmt.Errorf("input: 抓取鼠标失败: %w", err)
	}
	if p.Status != xproto.GrabStatusSuccess {
		return fmt.Errorf("input: 鼠标正被其他程序占用 (状态 %d)", p.Status)
	}
	k, err := xproto.GrabKeyboard(c.conn, false, c.root, xproto.TimeCurrentTime,
		xproto.GrabModeAsync, xproto.GrabModeAsync).Reply()
	if err != nil || k.Status != xproto.GrabStatusSuccess {
		xproto.UngrabPointer(c.conn, xproto.TimeCurrentTime)
		if err != nil {
			return fmt.Errorf("input: 抓取键盘失败: %w", err)
		}
		return fmt.Errorf("input: 键盘正被其他程序占用 (状态 %d)", k.Status)
	}

	b := c.boundsLocked()
	c.cx, c.cy = int16(b.W/2), int16(b.H/2)
	c.lastX, c.lastY = c.cx, c.cy
	if q, err := xproto.QueryPointer(c.conn, c.root).Reply(); err == nil {
		c.lastX, c.lastY = q.RootX, q.RootY
	}
	c.remoteKeys = map[xproto.Keycode]bool{}
	c.remoteBtns = map[xproto.Button]bool{}
	c.warping = true
	xproto.WarpPointer(c.conn, 0, c.root, 0, 0, 0, 0, c.cx, c.cy)
	c.grab = true
	return nil
}

// pollLoop reports the cursor position while not grabbed. Polling avoids
// selecting motion events on every window of the desktop.
func (c *x11Capturer) pollLoop() {
	defer c.wg.Done()
	t := time.NewTicker(pollInterval)
	defer t.Stop()
	lastX, lastY := int16(-1), int16(-1)
	var lastMask uint16
	buttons := []struct {
		mask uint16
		btn  Button
	}{{xMaskButton1, ButtonLeft}, {xMaskButton2, ButtonMiddle}, {xMaskButton3, ButtonRight}}
	for {
		select {
		case <-c.quit:
			return
		case <-t.C:
		}
		c.mu.Lock()
		grabbed := c.grab
		c.mu.Unlock()
		if grabbed {
			lastX, lastY = -1, -1
			continue
		}
		q, err := xproto.QueryPointer(c.conn, c.root).Reply()
		if err != nil {
			continue
		}
		// Local button state lets the core avoid switching during a drag.
		for _, b := range buttons {
			if now, was := q.Mask&b.mask != 0, lastMask&b.mask != 0; now != was {
				c.emit(Event{Kind: EvButton, Button: b.btn, Down: now})
			}
		}
		lastMask = q.Mask
		if q.RootX != lastX || q.RootY != lastY {
			lastX, lastY = q.RootX, q.RootY
			c.emit(Event{Kind: EvMove, X: int(q.RootX), Y: int(q.RootY)})
		}
	}
}

// next returns the next event, honouring the look-ahead slot. ok is false
// once the connection is closed.
func (c *x11Capturer) next() (ev xgb.Event, ok bool) {
	if c.pending != nil {
		ev, c.pending = c.pending, nil
		return ev, true
	}
	for {
		ev, err := c.conn.WaitForEvent()
		if ev == nil && err == nil {
			return nil, false
		}
		if ev != nil {
			return ev, true
		}
		// X errors of unchecked requests end up here; nothing to do.
	}
}

// eventLoop receives the grabbed input.
func (c *x11Capturer) eventLoop() {
	defer c.wg.Done()
	for {
		ev, ok := c.next()
		if !ok {
			return
		}
		switch e := ev.(type) {
		case xproto.MotionNotifyEvent:
			c.onMotion(e.RootX, e.RootY)
		case xproto.ButtonPressEvent:
			c.onButton(e.Detail, true)
		case xproto.ButtonReleaseEvent:
			c.onButton(e.Detail, false)
		case xproto.KeyPressEvent:
			c.onKey(e.Detail, true)
		case xproto.KeyReleaseEvent:
			// X auto-repeat is a release immediately followed by a press
			// with the same timestamp; forward it as a repeated press only.
			if nxt, _ := c.conn.PollForEvent(); nxt != nil {
				if p, isPress := nxt.(xproto.KeyPressEvent); isPress && p.Detail == e.Detail && p.Time == e.Time {
					c.onKey(e.Detail, true)
					continue
				}
				c.pending = nxt
			}
			c.onKey(e.Detail, false)
		}
	}
}

func abs16(v int16) int16 {
	if v < 0 {
		return -v
	}
	return v
}

func (c *x11Capturer) onMotion(x, y int16) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.grab {
		return
	}
	if c.warping && x == c.cx && y == c.cy {
		// Our own warp arrived: positions are relative to the centre again.
		c.warping = false
		c.lastX, c.lastY = x, y
		return
	}
	dx, dy := int(x-c.lastX), int(y-c.lastY)
	c.lastX, c.lastY = x, y
	if dx != 0 || dy != 0 {
		c.emit(Event{Kind: EvMotion, X: dx, Y: dy, Grabbed: true})
	}
	// Re-centre before the cursor can reach a screen edge and get clipped.
	if !c.warping && (abs16(x-c.cx) > c.cx/2 || abs16(y-c.cy) > c.cy/2) {
		c.warping = true
		xproto.WarpPointer(c.conn, 0, c.root, 0, 0, 0, 0, c.cx, c.cy)
	}
}

func (c *x11Capturer) onButton(detail xproto.Button, down bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.grab {
		return
	}
	if detail >= xBtnWheelUp && detail <= xBtnWheelRight {
		if !down {
			return
		}
		e := Event{Kind: EvWheel, Grabbed: true}
		switch detail {
		case xBtnWheelUp:
			e.Y = 120
		case xBtnWheelDown:
			e.Y = -120
		case xBtnWheelLeft:
			e.X = -120
		case xBtnWheelRight:
			e.X = 120
		}
		c.emit(e)
		return
	}
	btn := buttonFromX(detail)
	if btn == 0 {
		return
	}
	if down {
		c.remoteBtns[detail] = true
	} else if !c.remoteBtns[detail] {
		return // pressed before the grab
	} else {
		delete(c.remoteBtns, detail)
	}
	c.emit(Event{Kind: EvButton, Button: btn, Down: down, Grabbed: true})
}

func (c *x11Capturer) onKey(detail xproto.Keycode, down bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.grab || detail < xKeycodeOffset {
		return
	}
	hid := evdevToHID[uint16(detail)-xKeycodeOffset]
	if hid == 0 {
		return
	}
	if down {
		c.remoteKeys[detail] = true
	} else if !c.remoteKeys[detail] {
		return // held since before the grab
	} else {
		delete(c.remoteKeys, detail)
	}
	c.emit(Event{Kind: EvKey, Key: hid, Down: down, Grabbed: true})
}

// ---------------------------------------------------------------- inject

type x11Injector struct {
	conn *xgb.Conn
	root xproto.Window

	mu             sync.Mutex
	bounds         Rect
	boundsAt       time.Time
	wheelX, wheelY int // accumulated wheel delta below one notch
}

func newX11Injector() (Injector, error) {
	conn, err := openDisplay()
	if err != nil {
		return nil, err
	}
	if err := xtest.Init(conn); err != nil {
		conn.Close()
		return nil, fmt.Errorf("input: X server 不支持 XTEST 扩展: %w", err)
	}
	screen := xproto.Setup(conn).DefaultScreen(conn)
	inj := &x11Injector{
		conn:   conn,
		root:   screen.Root,
		bounds: Rect{W: int(screen.WidthInPixels), H: int(screen.HeightInPixels)},
	}
	// Drain asynchronous errors so the connection's queue never fills up.
	go func() {
		for {
			if ev, err := conn.WaitForEvent(); ev == nil && err == nil {
				return
			}
		}
	}()
	return inj, nil
}

func (i *x11Injector) Close() error {
	i.conn.Close()
	return nil
}

func (i *x11Injector) Bounds() Rect {
	i.mu.Lock()
	defer i.mu.Unlock()
	if time.Since(i.boundsAt) > time.Second {
		i.bounds = rootBounds(i.conn, i.root, i.bounds)
		i.boundsAt = time.Now()
	}
	return i.bounds
}

func (i *x11Injector) fake(typ, detail byte, x, y int16) {
	xtest.FakeInput(i.conn, typ, detail, 0, i.root, x, y, 0)
}

func (i *x11Injector) MoveTo(x, y int) {
	// Detail 0 = absolute position.
	i.fake(xproto.MotionNotify, 0, int16(x), int16(y))
}

func (i *x11Injector) click(detail byte) {
	i.fake(xproto.ButtonPress, detail, 0, 0)
	i.fake(xproto.ButtonRelease, detail, 0, 0)
}

func (i *x11Injector) Button(b Button, down bool) {
	detail := buttonToX(b)
	if detail == 0 {
		return
	}
	if down {
		i.fake(xproto.ButtonPress, detail, 0, 0)
	} else {
		i.fake(xproto.ButtonRelease, detail, 0, 0)
	}
}

// Wheel turns 120-per-notch deltas into X11 wheel button clicks.
func (i *x11Injector) Wheel(dx, dy int) {
	i.mu.Lock()
	i.wheelX += dx
	i.wheelY += dy
	nx, ny := i.wheelX/120, i.wheelY/120
	i.wheelX -= nx * 120
	i.wheelY -= ny * 120
	i.mu.Unlock()
	for ; ny > 0; ny-- {
		i.click(xBtnWheelUp)
	}
	for ; ny < 0; ny++ {
		i.click(xBtnWheelDown)
	}
	for ; nx > 0; nx-- {
		i.click(xBtnWheelRight)
	}
	for ; nx < 0; nx++ {
		i.click(xBtnWheelLeft)
	}
}

func (i *x11Injector) Key(hid uint16, down bool) {
	ev, ok := hidToEvdev[hid]
	if !ok {
		return
	}
	typ := byte(xproto.KeyRelease)
	if down {
		typ = xproto.KeyPress
	}
	i.fake(typ, byte(ev+xKeycodeOffset), 0, 0)
}
