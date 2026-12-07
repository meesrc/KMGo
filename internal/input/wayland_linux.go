//go:build linux

package input

// Wayland backend built on the XDG desktop portals:
//
//   capture: org.freedesktop.portal.InputCapture. The compositor watches
//            pointer barriers on the screen edges; when the cursor crosses
//            one it hides the cursor and streams the input to us over libei.
//   inject:  org.freedesktop.portal.RemoteDesktop Notify* methods.
//
// Both need a compositor whose portal backend implements them (GNOME 45+,
// KDE Plasma 6.1+). The user confirms a permission dialog on first use.

import (
	"errors"
	"fmt"
	"math"
	"net"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"
	"github.com/jezek/xgb/xproto"
)

const (
	portalCapKeyboard = 1
	portalCapPointer  = 2

	// evdev button codes
	evBtnLeft, evBtnRight, evBtnMiddle, evBtnSide, evBtnExtra = 0x110, 0x111, 0x112, 0x113, 0x114

	// How long the core has to accept a barrier activation before we hand
	// the input back to the compositor.
	activationGrace = 300 * time.Millisecond
	// SetGrab(false) waits this long for a Warp telling where to put the
	// cursor before releasing without a position.
	releaseDelay = 40 * time.Millisecond
	// Pixels of smooth scrolling that count as one wheel click.
	scrollPixelsPerClick = 15.0
)

var errNoPortal = errors.New("input: 当前桌面环境不支持所需的 portal 接口（需要 GNOME 45+ 或 KDE Plasma 6.1+）")

func buttonFromEvdev(code uint32) Button {
	switch code {
	case evBtnLeft:
		return ButtonLeft
	case evBtnRight:
		return ButtonRight
	case evBtnMiddle:
		return ButtonMiddle
	case evBtnSide:
		return ButtonX1
	case evBtnExtra:
		return ButtonX2
	}
	return 0
}

func buttonToEvdev(b Button) int32 {
	switch b {
	case ButtonLeft:
		return evBtnLeft
	case ButtonRight:
		return evBtnRight
	case ButtonMiddle:
		return evBtnMiddle
	case ButtonX1:
		return evBtnSide
	case ButtonX2:
		return evBtnExtra
	}
	return 0
}

// ---------------------------------------------------------------- capture

const (
	edgeLeft = iota
	edgeRight
	edgeTop
	edgeBottom
)

type wlCapturer struct {
	p       *portal
	session dbus.ObjectPath
	ei      *eiConn
	events  chan Event
	quit    chan struct{}
	reconf  chan struct{}
	wg      sync.WaitGroup

	mu           sync.Mutex
	stopped      bool
	bounds       Rect
	edges        [4]bool
	barrierEdge  map[uint32]int // barrier id -> edge
	captured     bool           // the compositor is sending us the input
	grabbed      bool           // ... and the core accepted it
	activation   uint32
	graceTimer   *time.Timer
	releaseTimer *time.Timer
	remoteKeys   map[uint32]bool
	remoteBtns   map[uint32]bool
	fracX, fracY float64 // sub-pixel motion remainder
	scrX, scrY   float64 // smooth scroll remainder (in wheel units)
}

func newWaylandCapturer() (Capturer, error) { return &wlCapturer{}, nil }

func (c *wlCapturer) Start() (<-chan Event, error) {
	p, err := openPortal(portalInputCap, c.onSignal)
	if err != nil {
		return nil, err
	}
	version := p.version(portalInputCap)
	if version == 0 {
		p.close()
		return nil, errNoPortal
	}
	c.p = p
	c.events = make(chan Event, 4096)
	c.quit = make(chan struct{})
	c.reconf = make(chan struct{}, 1)
	c.barrierEdge = map[uint32]int{}
	c.remoteKeys = map[uint32]bool{}
	c.remoteBtns = map[uint32]bool{}

	fail := func(err error) (<-chan Event, error) {
		p.closeSession(c.session)
		p.close()
		return nil, err
	}
	if err := c.createSession(version); err != nil {
		return fail(err)
	}

	var fd dbus.UnixFD
	if err := p.obj.Call(portalInputCap+".ConnectToEIS", 0, c.session, map[string]dbus.Variant{}).Store(&fd); err != nil {
		return fail(fmt.Errorf("input: ConnectToEIS 失败: %w", err))
	}
	f := os.NewFile(uintptr(fd), "eis")
	conn, err := net.FileConn(f) // duplicates the descriptor
	f.Close()
	if err != nil {
		return fail(fmt.Errorf("input: 打开 EIS 连接失败: %w", err))
	}
	c.ei = newEIConn(conn, c)

	if err := c.configure(); err != nil {
		c.ei.close()
		return fail(err)
	}

	c.wg.Add(2)
	go func() {
		defer c.wg.Done()
		c.ei.run()
		// Without the event stream a grab would be a dead end.
		c.lost()
	}()
	go c.reconfLoop()
	return c.events, nil
}

func (c *wlCapturer) createSession(version uint32) error {
	caps := dbus.MakeVariant(uint32(portalCapKeyboard | portalCapPointer))
	if version >= 2 {
		// v2: CreateSession2 answers directly, Start asks the user.
		var res map[string]dbus.Variant
		opts := map[string]dbus.Variant{"session_handle_token": dbus.MakeVariant(c.p.token())}
		if err := c.p.obj.Call(portalInputCap+".CreateSession2", 0, opts).Store(&res); err != nil {
			return fmt.Errorf("input: 创建输入捕获会话失败: %w", err)
		}
		session, err := sessionPath(res)
		if err != nil {
			return err
		}
		c.session = session
		res, err = c.p.request(portalInputCap+".Start", func(o map[string]dbus.Variant) []any {
			o["capabilities"] = caps
			o["persist_mode"] = dbus.MakeVariant(uint32(2))
			if tok := loadToken("input_capture.token"); tok != "" {
				o["restore_token"] = dbus.MakeVariant(tok)
			}
			return []any{c.session, "", o}
		})
		if err != nil {
			return err
		}
		if tok, ok := res["restore_token"].Value().(string); ok {
			saveToken("input_capture.token", tok)
		}
		return nil
	}
	res, err := c.p.request(portalInputCap+".CreateSession", func(o map[string]dbus.Variant) []any {
		o["session_handle_token"] = dbus.MakeVariant(c.p.token())
		o["capabilities"] = caps
		return []any{"", o}
	})
	if err != nil {
		return err
	}
	c.session, err = sessionPath(res)
	return err
}

func (c *wlCapturer) Stop() {
	c.mu.Lock()
	if c.p == nil || c.stopped {
		c.mu.Unlock()
		return
	}
	c.stopped = true
	if c.graceTimer != nil {
		c.graceTimer.Stop()
	}
	if c.releaseTimer != nil {
		c.releaseTimer.Stop()
	}
	close(c.events) // emit checks stopped under the same lock
	c.mu.Unlock()

	close(c.quit)
	c.p.closeSession(c.session) // also ends any active capture
	c.ei.close()
	c.wg.Wait()
	c.p.close()
}

func (c *wlCapturer) emit(e Event) {
	// Held across the send so Stop can't close the channel underneath it.
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.stopped {
		return
	}
	select {
	case c.events <- e:
	default:
	}
}

func (c *wlCapturer) Bounds() Rect {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.bounds
}

// SetEdges selects which screen edges get a pointer barrier.
func (c *wlCapturer) SetEdges(left, right, top, bottom bool) {
	c.mu.Lock()
	c.edges = [4]bool{left, right, top, bottom}
	c.mu.Unlock()
	c.requestReconf()
}

func (c *wlCapturer) requestReconf() {
	select {
	case c.reconf <- struct{}{}:
	default:
	}
}

func (c *wlCapturer) reconfLoop() {
	defer c.wg.Done()
	for {
		select {
		case <-c.quit:
			return
		case <-c.reconf:
			c.mu.Lock()
			busy := c.captured
			c.mu.Unlock()
			if busy {
				// Changing barriers suspends the session; retry afterwards.
				select {
				case <-c.quit:
					return
				case <-time.After(time.Second):
				}
				c.requestReconf()
				continue
			}
			c.configure()
		}
	}
}

// configure reads the zones (screens), installs barriers on the wanted outer
// edges and enables the session.
func (c *wlCapturer) configure() error {
	res, err := c.p.request(portalInputCap+".GetZones", func(o map[string]dbus.Variant) []any {
		return []any{c.session, o}
	})
	if err != nil {
		return err
	}
	var zones [][]any
	if v, ok := res["zones"]; ok {
		zones, _ = v.Value().([][]any)
	}
	zoneSet, _ := variantUint32(res, "zone_set")

	var rects []Rect
	for _, z := range zones { // (width, height, x, y)
		if len(z) != 4 {
			continue
		}
		w, _ := z[0].(uint32)
		h, _ := z[1].(uint32)
		x, _ := z[2].(int32)
		y, _ := z[3].(int32)
		rects = append(rects, Rect{int(x), int(y), int(w), int(h)})
	}
	if len(rects) == 0 {
		return errors.New("input: portal 没有返回任何屏幕区域")
	}
	minX, minY := rects[0].X, rects[0].Y
	maxX, maxY := rects[0].X+rects[0].W, rects[0].Y+rects[0].H
	for _, r := range rects[1:] {
		minX, minY = min(minX, r.X), min(minY, r.Y)
		maxX, maxY = max(maxX, r.X+r.W), max(maxY, r.Y+r.H)
	}

	c.mu.Lock()
	edges := c.edges
	c.mu.Unlock()

	// A barrier must lie on the outer boundary of the union of all zones and
	// inside a single zone: use each zone's side that touches the bounding box.
	type pos struct{ X1, Y1, X2, Y2 int32 }
	barriers := []map[string]dbus.Variant{}
	barrierEdge := map[uint32]int{}
	add := func(edge int, p pos) {
		id := uint32(len(barriers) + 1)
		barrierEdge[id] = edge
		barriers = append(barriers, map[string]dbus.Variant{
			"barrier_id": dbus.MakeVariant(id),
			"position":   dbus.MakeVariant(p),
		})
	}
	for _, r := range rects {
		x1, y1, x2, y2 := int32(r.X), int32(r.Y), int32(r.X+r.W), int32(r.Y+r.H)
		if edges[edgeLeft] && r.X == minX {
			add(edgeLeft, pos{x1, y1, x1, y2 - 1})
		}
		if edges[edgeRight] && r.X+r.W == maxX {
			add(edgeRight, pos{x2, y1, x2, y2 - 1})
		}
		if edges[edgeTop] && r.Y == minY {
			add(edgeTop, pos{x1, y1, x2 - 1, y1})
		}
		if edges[edgeBottom] && r.Y+r.H == maxY {
			add(edgeBottom, pos{x1, y2, x2 - 1, y2})
		}
	}

	if _, err := c.p.request(portalInputCap+".SetPointerBarriers", func(o map[string]dbus.Variant) []any {
		return []any{c.session, o, barriers, zoneSet}
	}); err != nil {
		return err
	}

	c.mu.Lock()
	c.bounds = Rect{minX, minY, maxX - minX, maxY - minY}
	c.barrierEdge = barrierEdge
	c.mu.Unlock()

	// Setting barriers suspends the session; (re-)enable it when there is
	// something to trigger on.
	method := ".Disable"
	if len(barriers) > 0 {
		method = ".Enable"
	}
	if err := c.p.obj.Call(portalInputCap+method, 0, c.session, map[string]dbus.Variant{}).Err; err != nil {
		return fmt.Errorf("input: %s 失败: %w", method[1:], err)
	}
	return nil
}

func (c *wlCapturer) onSignal(sig *dbus.Signal) {
	if len(sig.Body) < 2 {
		return
	}
	if path, _ := sig.Body[0].(dbus.ObjectPath); path != c.session {
		return
	}
	opts, _ := sig.Body[1].(map[string]dbus.Variant)
	switch sig.Name {
	case portalInputCap + ".Activated":
		c.onActivated(opts)
	case portalInputCap + ".Deactivated":
		c.lost()
	case portalInputCap + ".Disabled":
		c.lost()
		// The compositor disabled the session (e.g. screen lock); arm it again.
		time.AfterFunc(time.Second, c.requestReconf)
	case portalInputCap + ".ZonesChanged":
		c.requestReconf()
	}
}

// onActivated: the cursor crossed a barrier and the compositor now sends us
// the input. Report the crossing as a cursor position on that edge so the
// core runs its normal edge logic and calls SetGrab(true).
func (c *wlCapturer) onActivated(opts map[string]dbus.Variant) {
	c.mu.Lock()
	b := c.bounds
	x, y := float64(b.X+b.W/2), float64(b.Y+b.H/2)
	if v, ok := opts["cursor_position"]; ok {
		if pos, ok := v.Value().([]any); ok && len(pos) == 2 {
			if px, ok := pos[0].(float64); ok {
				x = px
			}
			if py, ok := pos[1].(float64); ok {
				y = py
			}
		}
	}
	c.activation, _ = variantUint32(opts, "activation_id")
	id, _ := variantUint32(opts, "barrier_id")
	edge, ok := c.barrierEdge[id]
	if !ok {
		// No barrier id: take the nearest edge that has a barrier.
		best := math.MaxFloat64
		dist := [4]float64{x - float64(b.X), float64(b.X+b.W) - x, y - float64(b.Y), float64(b.Y+b.H) - y}
		for e, d := range dist {
			if c.edges[e] && d < best {
				best, edge = d, e
			}
		}
	}
	c.captured, c.grabbed = true, false
	c.fracX, c.fracY, c.scrX, c.scrY = 0, 0, 0, 0
	c.remoteKeys = map[uint32]bool{}
	c.remoteBtns = map[uint32]bool{}
	if c.graceTimer != nil {
		c.graceTimer.Stop()
	}
	activation := c.activation
	c.graceTimer = time.AfterFunc(activationGrace, func() {
		// The core did not take the grab (no client on that edge, grab
		// refused...): give the input back where the cursor was.
		c.mu.Lock()
		stale := !c.captured || c.grabbed || c.activation != activation
		c.mu.Unlock()
		if !stale {
			c.release(&[2]float64{x, y})
		}
	})
	c.mu.Unlock()

	ev := Event{Kind: EvMove, X: int(x), Y: int(y)}
	switch edge {
	case edgeLeft:
		ev.X = b.X
	case edgeRight:
		ev.X = b.X + b.W - 1
	case edgeTop:
		ev.Y = b.Y
	case edgeBottom:
		ev.Y = b.Y + b.H - 1
	}
	ev.X = min(max(ev.X, b.X), b.X+b.W-1)
	ev.Y = min(max(ev.Y, b.Y), b.Y+b.H-1)
	c.emit(ev)
}

// lost: the compositor ended the capture by itself.
func (c *wlCapturer) lost() {
	c.mu.Lock()
	wasGrabbed := c.grabbed
	c.captured, c.grabbed = false, false
	c.mu.Unlock()
	if wasGrabbed {
		c.emit(Event{Kind: EvGrabLost})
	}
}

// release hands the input back to the compositor, optionally telling it
// where to put the cursor.
func (c *wlCapturer) release(pos *[2]float64) {
	c.mu.Lock()
	if !c.captured {
		c.mu.Unlock()
		return
	}
	c.captured, c.grabbed = false, false
	opts := map[string]dbus.Variant{"activation_id": dbus.MakeVariant(c.activation)}
	c.mu.Unlock()
	if pos != nil {
		opts["cursor_position"] = dbus.MakeVariant(struct{ X, Y float64 }{pos[0], pos[1]})
	}
	c.p.obj.Call(portalInputCap+".Release", 0, c.session, opts)
}

func (c *wlCapturer) SetGrab(on bool) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if on {
		if !c.captured {
			return errors.New("input: 合成器尚未把输入交给 KMGo")
		}
		c.grabbed = true
		if c.graceTimer != nil {
			c.graceTimer.Stop()
		}
		return nil
	}
	if !c.grabbed {
		return nil
	}
	// Stop forwarding now, but give Warp a moment to supply the position
	// before telling the compositor.
	c.grabbed = false
	if c.releaseTimer != nil {
		c.releaseTimer.Stop()
	}
	c.releaseTimer = time.AfterFunc(releaseDelay, func() { c.release(nil) })
	return nil
}

// Warp can only position the cursor as part of releasing a capture.
func (c *wlCapturer) Warp(x, y int) {
	c.mu.Lock()
	pending := c.captured && !c.grabbed
	if pending && c.releaseTimer != nil {
		c.releaseTimer.Stop()
	}
	c.mu.Unlock()
	if pending {
		c.release(&[2]float64{float64(x), float64(y)})
	}
}

// ---- libei events (reader goroutine)

func (c *wlCapturer) eiMotion(dx, dy float64) {
	c.mu.Lock()
	if !c.grabbed {
		c.mu.Unlock()
		return
	}
	c.fracX += dx
	c.fracY += dy
	ix, iy := math.Trunc(c.fracX), math.Trunc(c.fracY)
	c.fracX -= ix
	c.fracY -= iy
	c.mu.Unlock()
	if ix != 0 || iy != 0 {
		c.emit(Event{Kind: EvMotion, X: int(ix), Y: int(iy), Grabbed: true})
	}
}

func (c *wlCapturer) eiButton(code uint32, down bool) {
	btn := buttonFromEvdev(code)
	c.mu.Lock()
	ok := c.grabbed && btn != 0
	if ok {
		if down {
			c.remoteBtns[code] = true
		} else if !c.remoteBtns[code] {
			ok = false // pressed before the capture started
		} else {
			delete(c.remoteBtns, code)
		}
	}
	c.mu.Unlock()
	if ok {
		c.emit(Event{Kind: EvButton, Button: btn, Down: down, Grabbed: true})
	}
}

func (c *wlCapturer) eiKey(code uint32, down bool) {
	hid := evdevToHID[uint16(code)]
	c.mu.Lock()
	ok := c.grabbed && hid != 0 && code <= math.MaxUint16
	if ok {
		if down {
			c.remoteKeys[code] = true
		} else if !c.remoteKeys[code] {
			ok = false // held since before the capture started
		} else {
			delete(c.remoteKeys, code)
		}
	}
	c.mu.Unlock()
	if ok {
		c.emit(Event{Kind: EvKey, Key: hid, Down: down, Grabbed: true})
	}
}

// libei: positive y scrolls down; the wire format uses positive = up.
func (c *wlCapturer) eiScrollDiscrete(dx, dy int32) {
	c.mu.Lock()
	ok := c.grabbed
	c.mu.Unlock()
	if ok && (dx != 0 || dy != 0) {
		c.emit(Event{Kind: EvWheel, X: int(dx), Y: int(-dy), Grabbed: true})
	}
}

func (c *wlCapturer) eiScroll(dx, dy float64) {
	c.mu.Lock()
	if !c.grabbed {
		c.mu.Unlock()
		return
	}
	c.scrX += dx * 120 / scrollPixelsPerClick
	c.scrY += -dy * 120 / scrollPixelsPerClick
	ix, iy := math.Trunc(c.scrX), math.Trunc(c.scrY)
	c.scrX -= ix
	c.scrY -= iy
	c.mu.Unlock()
	if ix != 0 || iy != 0 {
		c.emit(Event{Kind: EvWheel, X: int(ix), Y: int(iy), Grabbed: true})
	}
}

// ---------------------------------------------------------------- inject

type wlInjector struct {
	p       *portal
	session dbus.ObjectPath
	bounds  Rect

	mu             sync.Mutex
	x, y           int
	homed          bool
	wheelX, wheelY int
}

func newWaylandInjector() (Injector, error) {
	bounds, err := waylandScreenSize()
	if err != nil {
		return nil, err
	}
	p, err := openPortal("", nil)
	if err != nil {
		return nil, err
	}
	version := p.version(portalRemote)
	if version == 0 {
		p.close()
		return nil, errNoPortal
	}
	inj := &wlInjector{p: p, bounds: bounds}
	fail := func(err error) (Injector, error) {
		p.closeSession(inj.session)
		p.close()
		return nil, err
	}

	res, err := p.request(portalRemote+".CreateSession", func(o map[string]dbus.Variant) []any {
		o["session_handle_token"] = dbus.MakeVariant(p.token())
		return []any{o}
	})
	if err != nil {
		return fail(err)
	}
	if inj.session, err = sessionPath(res); err != nil {
		return fail(err)
	}
	if _, err = p.request(portalRemote+".SelectDevices", func(o map[string]dbus.Variant) []any {
		o["types"] = dbus.MakeVariant(uint32(portalCapKeyboard | portalCapPointer))
		if version >= 2 { // remember the permission across runs
			o["persist_mode"] = dbus.MakeVariant(uint32(2))
			if tok := loadToken("remote_desktop.token"); tok != "" {
				o["restore_token"] = dbus.MakeVariant(tok)
			}
		}
		return []any{inj.session, o}
	}); err != nil {
		return fail(err)
	}
	res, err = p.request(portalRemote+".Start", func(o map[string]dbus.Variant) []any {
		return []any{inj.session, "", o}
	})
	if err != nil {
		return fail(err)
	}
	if devices, ok := variantUint32(res, "devices"); ok && devices&(portalCapKeyboard|portalCapPointer) == 0 {
		return fail(errors.New("input: 没有被授予键盘或鼠标的控制权限"))
	}
	if tok, ok := res["restore_token"].Value().(string); ok {
		saveToken("remote_desktop.token", tok)
	}
	return inj, nil
}

// waylandScreenSize returns the desktop size in logical pixels. The portal's
// input methods don't expose it, so it comes from KMGO_SCREEN=WxH or from
// XWayland's root window.
func waylandScreenSize() (Rect, error) {
	if s := os.Getenv("KMGO_SCREEN"); s != "" {
		w, h, ok := strings.Cut(strings.ToLower(s), "x")
		wi, err1 := strconv.Atoi(strings.TrimSpace(w))
		hi, err2 := strconv.Atoi(strings.TrimSpace(h))
		if !ok || err1 != nil || err2 != nil || wi < 2 || hi < 2 {
			return Rect{}, fmt.Errorf("input: KMGO_SCREEN 格式应为 宽x高，例如 1920x1080（当前值 %q）", s)
		}
		return Rect{W: wi, H: hi}, nil
	}
	conn, err := openDisplay()
	if err != nil {
		return Rect{}, errors.New("input: 无法确定屏幕尺寸，请设置环境变量 KMGO_SCREEN=宽x高（例如 1920x1080）")
	}
	defer conn.Close()
	screen := xproto.Setup(conn).DefaultScreen(conn)
	return rootBounds(conn, screen.Root, Rect{W: int(screen.WidthInPixels), H: int(screen.HeightInPixels)}), nil
}

func (i *wlInjector) Close() error {
	i.p.closeSession(i.session)
	i.p.close()
	return nil
}

func (i *wlInjector) Bounds() Rect { return i.bounds }

// notify sends a RemoteDesktop Notify* call without waiting for the reply;
// D-Bus keeps the calls in order.
func (i *wlInjector) notify(method string, args ...any) {
	all := append([]any{i.session, map[string]dbus.Variant{}}, args...)
	i.p.obj.Call(portalRemote+"."+method, dbus.FlagNoReplyExpected, all...)
}

// Reset forgets the cursor position; the next MoveTo re-synchronizes.
func (i *wlInjector) Reset() {
	i.mu.Lock()
	i.homed = false
	i.mu.Unlock()
}

// MoveTo: the portal only offers relative motion without a screen cast, so
// the position is tracked here. To synchronize, the cursor is first pushed
// into the top left corner (the compositor clamps it), which is a known
// position.
func (i *wlInjector) MoveTo(x, y int) {
	i.mu.Lock()
	defer i.mu.Unlock()
	if !i.homed {
		i.notify("NotifyPointerMotion", float64(-4*i.bounds.W-1000), float64(-4*i.bounds.H-1000))
		i.x, i.y = 0, 0
		i.homed = true
	}
	x = min(max(x, 0), i.bounds.W-1)
	y = min(max(y, 0), i.bounds.H-1)
	if dx, dy := x-i.x, y-i.y; dx != 0 || dy != 0 {
		i.notify("NotifyPointerMotion", float64(dx), float64(dy))
	}
	i.x, i.y = x, y
}

func (i *wlInjector) Button(b Button, down bool) {
	code := buttonToEvdev(b)
	if code == 0 {
		return
	}
	state := uint32(0)
	if down {
		state = 1
	}
	i.notify("NotifyPointerButton", code, state)
}

func (i *wlInjector) Wheel(dx, dy int) {
	i.mu.Lock()
	i.wheelX += dx
	i.wheelY += dy
	nx, ny := i.wheelX/120, i.wheelY/120
	i.wheelX -= nx * 120
	i.wheelY -= ny * 120
	i.mu.Unlock()
	// Axis 0 = vertical, 1 = horizontal; positive steps scroll down/right.
	if ny != 0 {
		i.notify("NotifyPointerAxisDiscrete", uint32(0), int32(-ny))
	}
	if nx != 0 {
		i.notify("NotifyPointerAxisDiscrete", uint32(1), int32(nx))
	}
}

func (i *wlInjector) Key(hid uint16, down bool) {
	code, ok := hidToEvdev[hid]
	if !ok {
		return
	}
	state := uint32(0)
	if down {
		state = 1
	}
	i.notify("NotifyKeyboardKeycode", int32(code), state)
}
