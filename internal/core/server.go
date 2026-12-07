// Package core implements the platform neutral server/client logic.
package core

import (
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"os"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"KMGo/internal/clip"
	"KMGo/internal/input"
	"KMGo/internal/proto"
)

const (
	EdgeLeft   = "left"
	EdgeRight  = "right"
	EdgeTop    = "top"
	EdgeBottom = "bottom"

	DefaultPort = 24801

	pingInterval     = 2 * time.Second
	readTimeout      = 6 * time.Second
	writeTimeout     = 2 * time.Second
	handshakeTimeout = 5 * time.Second
	maxClip          = 4 << 20
)

// maxPending bounds the connections in the handshake, where a peer has
// proven nothing yet.
const maxPending = 32

// minDwell: no edge return this soon after entering a client. Tests shorten it.
var minDwell = 150 * time.Millisecond

type ServerConfig struct {
	Name     string
	Port     int
	Password string
	// Neighbors maps an edge of the server screen to a client name.
	Neighbors map[string]string
	// Clipboard sharing, enforced here for both directions.
	SyncText  bool
	SyncFiles bool
	Hotkeys   []input.Hotkey
}

type ClientInfo struct {
	Name string `json:"name"`
	Addr string `json:"addr"`
	W    int    `json:"w"`
	H    int    `json:"h"`
}

type ServerState struct {
	Clients []ClientInfo `json:"clients"`
	// Active is the client currently receiving input, "" for the local screen.
	Active    string            `json:"active"`
	Neighbors map[string]string `json:"neighbors"`
	SyncText  bool              `json:"syncText"`
	SyncFiles bool              `json:"syncFiles"`
	// Locked: edges don't switch, the input stays on the current device.
	Locked bool `json:"locked"`
}

type peer struct {
	name, addr string
	w, h       int
	conn       net.Conn // TLS, for I/O
	raw        net.Conn // for closing without blocking
	wmu        sync.Mutex

	// Run loop only: what this client is known to have, so the same copy
	// isn't sent to it twice or echoed back to where it came from.
	lastClip  string
	lastFiles string
}

func (p *peer) send(m *proto.Msg) error { return p.sendTimeout(m, writeTimeout) }

func (p *peer) sendTimeout(m *proto.Msg, d time.Duration) error {
	p.wmu.Lock()
	defer p.wmu.Unlock()
	p.conn.SetWriteDeadline(time.Now().Add(d))
	err := proto.Write(p.conn, m)
	if err != nil {
		p.raw.Close() // the read loop notices and removes the client
	}
	return err
}

// sendFile is the sender used for file transfers.
func (p *peer) sendFile(m *proto.Msg) error { return p.sendTimeout(m, fileWriteTimeout) }

func optFlags(text, files bool) uint32 {
	var f uint32
	if text {
		f |= proto.OptText
	}
	if files {
		f |= proto.OptFiles
	}
	return f
}

type Server struct {
	cfg      ServerConfig
	cap      input.Capturer
	clip     clip.Clipboard
	logf     func(format string, args ...any)
	onChange func()

	ln       net.Listener
	cmds     chan func()
	quit     chan struct{}
	wg       sync.WaitGroup
	stopOnce sync.Once

	cmu   sync.Mutex
	conns map[net.Conn]struct{}
	// Slots for connections that haven't authenticated yet.
	pending chan struct{}

	opts     atomic.Uint32 // proto.Opt* flags
	recvBase string        // where received files are stored

	// Owned by the run loop.
	clients    map[string]*peer
	neighbors  map[string]string
	active     *peer
	entry      string // edge of the server screen through which we left
	vx, vy     int    // cursor position on the active client
	localBtns  uint8
	remoteBtns uint8
	keys       map[uint16]bool
	reading    bool   // the clipboard is being read for a client
	sending    bool   // a file transfer to a client is running
	sendingSig string // what is being sent
	hotkeys    []input.Hotkey
	hotkeyKey  uint16 // key of the hotkey being held, its release isn't forwarded
	locked     bool
	grabErrAt  time.Time
	enteredAt  time.Time
	lastDX     int // the motion that was applied last, for diagnostics
	lastDY     int
	edges      [4]bool
	edgesSent  bool

	smu   sync.Mutex
	state ServerState
}

func NewServer(cfg ServerConfig, cap input.Capturer, cb clip.Clipboard, logf func(string, ...any), onChange func()) *Server {
	s := &Server{
		cfg:       cfg,
		cap:       cap,
		clip:      cb,
		logf:      logf,
		onChange:  onChange,
		cmds:      make(chan func(), 64),
		quit:      make(chan struct{}),
		conns:     map[net.Conn]struct{}{},
		pending:   make(chan struct{}, maxPending),
		clients:   map[string]*peer{},
		neighbors: map[string]string{},
		keys:      map[uint16]bool{},
		recvBase:  RecvDir(),
	}
	s.opts.Store(optFlags(cfg.SyncText, cfg.SyncFiles))
	s.hotkeys = append([]input.Hotkey(nil), cfg.Hotkeys...)
	s.state.SyncText, s.state.SyncFiles = cfg.SyncText, cfg.SyncFiles
	for k, v := range cfg.Neighbors {
		s.neighbors[k] = v
	}
	s.state.Neighbors = copyMap(s.neighbors)
	s.state.Clients = []ClientInfo{}
	return s
}

func copyMap(m map[string]string) map[string]string {
	out := make(map[string]string, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

func (s *Server) Start() error {
	if s.cfg.Password == "" {
		return errors.New("必须设置配对密码")
	}
	tlsCfg, err := serverTLSConfig()
	if err != nil {
		return err
	}
	ln, err := net.Listen("tcp", fmt.Sprintf(":%d", s.cfg.Port))
	if err != nil {
		return err
	}
	events, err := s.cap.Start()
	if err != nil {
		ln.Close()
		return err
	}
	os.RemoveAll(s.recvBase) // files received in an earlier run
	s.ln = ln
	s.wg.Add(2)
	go s.acceptLoop(tlsCfg)
	go s.run(events)
	s.do(func() {
		s.applyHotkeys()
		s.publish() // tells edge-aware capturers the initial layout
	})
	s.logf("服务端已启动，监听 %s", ln.Addr())
	return nil
}

func (s *Server) Addr() net.Addr { return s.ln.Addr() }

func (s *Server) Stop() {
	s.stopOnce.Do(func() {
		close(s.quit)
		s.ln.Close()
		s.cmu.Lock()
		for c := range s.conns {
			c.Close()
		}
		s.cmu.Unlock()
		s.wg.Wait()
		s.cap.SetGrab(false)
		s.cap.Stop()
		s.logf("服务端已停止")
	})
}

func (s *Server) State() ServerState {
	s.smu.Lock()
	defer s.smu.Unlock()
	st := s.state
	st.Clients = append([]ClientInfo{}, st.Clients...)
	st.Neighbors = copyMap(st.Neighbors)
	return st
}

// SetNeighbors replaces the screen layout.
func (s *Server) SetNeighbors(n map[string]string) {
	n = copyMap(n)
	s.do(func() {
		s.neighbors = n
		s.publish()
	})
}

// SetSync turns text and file clipboard sharing on or off; connected clients
// are told immediately.
func (s *Server) SetSync(text, files bool) {
	s.do(func() {
		s.opts.Store(optFlags(text, files))
		for _, p := range s.clients {
			p.send(&proto.Msg{Type: proto.TOptions, Button: uint8(s.opts.Load())})
		}
		s.publish()
	})
}

// do runs f on the run loop. Returns false if the server is stopping.
func (s *Server) do(f func()) bool {
	select {
	case s.cmds <- f:
		return true
	case <-s.quit:
		return false
	}
}

func (s *Server) publish() {
	st := ServerState{Neighbors: copyMap(s.neighbors), Clients: []ClientInfo{}}
	o := s.opts.Load()
	st.SyncText, st.SyncFiles = o&proto.OptText != 0, o&proto.OptFiles != 0
	for _, p := range s.clients {
		st.Clients = append(st.Clients, ClientInfo{Name: p.name, Addr: p.addr, W: p.w, H: p.h})
	}
	sort.Slice(st.Clients, func(i, j int) bool { return st.Clients[i].Name < st.Clients[j].Name })
	if s.active != nil {
		st.Active = s.active.name
	}
	st.Locked = s.locked
	if es, ok := s.cap.(input.EdgeSetter); ok {
		var e [4]bool
		for i, edge := range []string{EdgeLeft, EdgeRight, EdgeTop, EdgeBottom} {
			e[i] = s.clients[s.neighbors[edge]] != nil
		}
		if !s.edgesSent || e != s.edges {
			s.edges, s.edgesSent = e, true
			es.SetEdges(e[0], e[1], e[2], e[3])
		}
	}
	s.smu.Lock()
	s.state = st
	s.smu.Unlock()
	if s.onChange != nil {
		s.onChange()
	}
}

// ---------------------------------------------------------------- network

func (s *Server) acceptLoop(tlsCfg *tls.Config) {
	defer s.wg.Done()
	for {
		c, err := s.ln.Accept()
		if err != nil {
			select {
			case <-s.quit:
				return
			default:
			}
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() {
				continue
			}
			s.logf("accept 失败: %v", err)
			return
		}
		s.cmu.Lock()
		select {
		case <-s.quit:
			s.cmu.Unlock()
			c.Close()
			return
		default:
		}
		select {
		case s.pending <- struct{}{}:
		default: // too many unauthenticated connections at once
			s.cmu.Unlock()
			c.Close()
			continue
		}
		s.conns[c] = struct{}{}
		s.wg.Add(1)
		s.cmu.Unlock()
		go s.handleConn(c, tlsCfg)
	}
}

func (s *Server) handleConn(raw net.Conn, tlsCfg *tls.Config) {
	defer s.wg.Done()
	defer func() {
		raw.Close()
		s.cmu.Lock()
		delete(s.conns, raw)
		s.cmu.Unlock()
	}()
	var once sync.Once
	admitted := func() { once.Do(func() { <-s.pending }) }
	defer admitted()
	addr := raw.RemoteAddr().String()
	if host, _, err := net.SplitHostPort(addr); err == nil {
		addr = host
	}

	raw.SetDeadline(time.Now().Add(handshakeTimeout))
	tc := tls.Server(raw, tlsCfg)
	if err := tc.Handshake(); err != nil {
		return
	}
	if err := serverAuth(tc, s.cfg.Password); err != nil {
		s.logf("拒绝来自 %s 的连接: %v", addr, err)
		time.Sleep(500 * time.Millisecond) // slow down password guessing
		return
	}
	admitted()
	m, err := proto.ReadLimit(tc, 4096)
	if err != nil || m.Type != proto.THello {
		return
	}
	if m.Version != proto.Version {
		s.logf("拒绝 %s: 协议版本不一致 (对方 %d, 本机 %d)", addr, m.Version, proto.Version)
		return
	}
	if m.X < 2 || m.Y < 2 {
		return
	}
	p := &peer{name: m.Text, addr: addr, w: int(m.X), h: int(m.Y), conn: tc, raw: raw}
	if p.name == "" {
		p.name = addr
	}
	p.send(&proto.Msg{Type: proto.THelloAck, Text: s.cfg.Name})
	raw.SetDeadline(time.Time{})

	if !s.do(func() { s.addClient(p) }) {
		return
	}
	defer s.do(func() { s.removeClient(p) })

	rx := &fileReceiver{base: s.recvBase, from: p.name, logf: s.logf}
	defer rx.abort()
	for {
		tc.SetReadDeadline(time.Now().Add(readTimeout))
		m, err := proto.Read(tc)
		if err != nil {
			return
		}
		switch m.Type {
		case proto.TClipboard:
			text := m.Text
			s.do(func() { s.onClipboard(p, text) })
		case proto.TFileStart, proto.TFileEntry, proto.TFileData, proto.TFileEnd:
			if s.opts.Load()&proto.OptFiles == 0 {
				rx.abort()
				continue
			}
			if paths := rx.handle(m); paths != nil {
				s.do(func() { s.onFiles(p, paths) })
			}
		}
	}
}

// ---------------------------------------------------------------- run loop

func (s *Server) run(events <-chan input.Event) {
	defer s.wg.Done()
	ping := time.NewTicker(pingInterval)
	defer ping.Stop()
	for {
		select {
		case <-s.quit:
			return
		case f := <-s.cmds:
			f()
		case ev, ok := <-events:
			if !ok {
				events = nil
				continue
			}
			s.handleEvent(ev, events)
		case <-ping.C:
			for _, p := range s.clients {
				p.send(&proto.Msg{Type: proto.TPing})
			}
		}
	}
}

func (s *Server) addClient(p *peer) {
	if old := s.clients[p.name]; old != nil {
		if s.active == old {
			s.leave(false)
			s.unlockGone(old)
		}
		old.raw.Close()
	}
	s.clients[p.name] = p
	p.send(&proto.Msg{Type: proto.TOptions, Button: uint8(s.opts.Load())})
	s.logf("客户端已连接: %s (%s, %dx%d)", p.name, p.addr, p.w, p.h)
	s.publish()
}

func (s *Server) removeClient(p *peer) {
	if s.clients[p.name] != p {
		return // already replaced by a newer connection
	}
	if s.active == p {
		s.leave(false)
		s.unlockGone(p)
	}
	delete(s.clients, p.name)
	s.logf("客户端已断开: %s", p.name)
	s.publish()
}

// unlockGone releases the lock when the device it held the input on went away.
func (s *Server) unlockGone(p *peer) {
	if s.locked {
		s.locked = false
		s.logf("%s 已断开，锁定已解除", p.name)
	}
}

// onClipboard takes over text copied on client p.
func (s *Server) onClipboard(p *peer, text string) {
	if s.opts.Load()&proto.OptText == 0 || text == "" {
		return
	}
	p.lastClip = text
	if err := s.clip.Write(text); err != nil {
		s.logf("写入剪贴板失败: %v", err)
	}
}

// onFiles puts files received from client p on the clipboard.
func (s *Server) onFiles(p *peer, paths []string) {
	if err := s.clip.WriteFiles(paths); err != nil {
		s.logf("写入文件剪贴板失败: %v", err)
		return
	}
	p.lastFiles = filesSig(paths)
}

// pushClipboard sends what was copied here to the client being entered. The
// clipboard is read off the run loop: its owner may answer slowly, and
// copied files may sit on a share that has gone away.
func (s *Server) pushClipboard(p *peer) {
	o := s.opts.Load()
	if o&(proto.OptText|proto.OptFiles) == 0 || s.reading {
		return
	}
	s.reading = true
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		var paths []string
		var sig, text string
		if o&proto.OptFiles != 0 {
			if ps, err := s.clip.ReadFiles(); err == nil && len(ps) > 0 {
				paths, sig = ps, filesSig(ps)
			}
		}
		if paths == nil && o&proto.OptText != 0 {
			text, _ = s.clip.Read()
		}
		s.do(func() {
			s.reading = false
			s.sendClipboard(p, paths, sig, text)
		})
	}()
}

func (s *Server) sendClipboard(p *peer, paths []string, sig, text string) {
	if s.clients[p.name] != p {
		return // gone in the meantime
	}
	if paths != nil {
		if sig == p.lastFiles {
			return
		}
		if s.sending {
			if sig != s.sendingSig {
				s.logf("上一次文件传输还没结束，这次复制的文件暂未发送")
			}
			return
		}
		s.sending, s.sendingSig = true, sig
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			done := pushFiles(paths, p.name, p.sendFile, s.logf)
			s.do(func() {
				s.sending = false
				if done { // a failed transfer is tried again on the next switch
					p.lastFiles = sig
				}
			})
		}()
		return
	}
	if text != "" && text != p.lastClip && len(text) <= maxClip {
		p.lastClip = text
		p.send(&proto.Msg{Type: proto.TClipboard, Text: text})
	}
}

func (s *Server) handleEvent(ev input.Event, events <-chan input.Event) {
	switch ev.Kind {
	case input.EvMove:
		if s.active == nil {
			s.checkEdge(ev.X, ev.Y)
		}
	case input.EvHotkey:
		s.onHotkey(ev.X)
	case input.EvNotice:
		s.logf("%s", ev.Text)
	case input.EvGrabLost:
		if s.active != nil {
			s.logf("系统中断了键鼠接管，已切回本机")
			s.leave(false)
		}
	case input.EvMotion:
		if s.active == nil {
			return
		}
		dx, dy := ev.X, ev.Y
		// Coalesce queued motion so a slow link never lags behind.
	drain:
		for {
			select {
			case next, ok := <-events:
				if !ok {
					break drain
				}
				if next.Kind != input.EvMotion {
					s.motion(dx, dy)
					s.handleEvent(next, events)
					return
				}
				dx += next.X
				dy += next.Y
			default:
				break drain
			}
		}
		s.motion(dx, dy)
	case input.EvButton:
		mask := uint8(1) << ev.Button
		if !ev.Grabbed {
			if ev.Down {
				s.localBtns |= mask
			} else {
				s.localBtns &^= mask
			}
			return
		}
		if s.active == nil {
			return
		}
		if ev.Down {
			s.remoteBtns |= mask
		} else {
			s.remoteBtns &^= mask
		}
		s.active.send(&proto.Msg{Type: proto.TMouseButton, Button: uint8(ev.Button), Down: ev.Down})
	case input.EvWheel:
		if s.active != nil {
			s.active.send(&proto.Msg{Type: proto.TMouseWheel, X: int32(ev.X), Y: int32(ev.Y)})
		}
	case input.EvKey:
		if s.active == nil {
			return
		}
		if ev.Down {
			s.keys[ev.Key] = true
		} else {
			delete(s.keys, ev.Key)
		}
		// Capturers that can't detect hotkeys themselves: match them here.
		// That only covers the time a client is being controlled.
		if _, own := s.cap.(input.HotkeySetter); !own && input.ModOf(ev.Key) == 0 {
			if ev.Down {
				if h, ok := input.MatchHotkey(s.hotkeys, s.heldMods(), ev.Key); ok {
					delete(s.keys, ev.Key) // its release is swallowed below
					s.hotkeyKey = ev.Key
					s.onHotkey(h.ID)
					return
				}
			} else if ev.Key == s.hotkeyKey {
				s.hotkeyKey = 0
				return
			}
		}
		s.active.send(&proto.Msg{Type: proto.TKey, Key: ev.Key, Down: ev.Down})
	}
}

func scale(v, from, to int) int {
	if from <= 1 {
		return 0
	}
	r := v * (to - 1) / (from - 1)
	return clamp(r, 0, to-1)
}

func clamp(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// checkEdge switches to a neighbor when the local cursor touches an edge.
func (s *Server) checkEdge(x, y int) {
	b := s.cap.Bounds()
	var edge string
	switch {
	case x <= b.X:
		edge = EdgeLeft
	case x >= b.X+b.W-1:
		edge = EdgeRight
	case y <= b.Y:
		edge = EdgeTop
	case y >= b.Y+b.H-1:
		edge = EdgeBottom
	default:
		return
	}
	p := s.clients[s.neighbors[edge]]
	if p == nil || s.locked {
		return
	}
	// Never switch in the middle of a drag.
	held := s.localBtns != 0
	if q, ok := s.cap.(input.ButtonQuerier); ok {
		held = q.ButtonsHeld()
		s.localBtns = 0 // the system knows better than the event history
	}
	if held {
		return
	}
	var vx, vy int
	switch edge {
	case EdgeLeft:
		vx, vy = p.w-2, scale(y-b.Y, b.H, p.h)
	case EdgeRight:
		vx, vy = 1, scale(y-b.Y, b.H, p.h)
	case EdgeTop:
		vx, vy = scale(x-b.X, b.W, p.w), p.h-2
	case EdgeBottom:
		vx, vy = scale(x-b.X, b.W, p.w), 1
	}
	s.enter(p, edge, vx, vy)
}

// enter gives the input to client p with the cursor at x, y. entry is the
// edge of the server screen that leads back.
func (s *Server) enter(p *peer, entry string, x, y int) {
	if s.active != nil {
		return
	}
	if err := s.cap.SetGrab(true); err != nil {
		if time.Since(s.grabErrAt) > 3*time.Second { // the cursor may rest on the edge
			s.grabErrAt = time.Now()
			s.logf("无法接管键鼠，未切换: %v", err)
		}
		return
	}
	s.active, s.entry = p, entry
	s.vx, s.vy = clamp(x, 0, p.w-1), clamp(y, 0, p.h-1)
	s.enteredAt = time.Now()
	s.logf("切换到 %s", p.name)
	s.remoteBtns = 0
	s.keys = map[uint16]bool{}
	p.send(&proto.Msg{Type: proto.TEnter, X: int32(s.vx), Y: int32(s.vy)})
	s.pushClipboard(p)
	s.publish()
}

// motion moves the virtual cursor on the active client and switches back
// when it crosses the edge facing the server.
func (s *Server) motion(dx, dy int) {
	p := s.active
	if p == nil {
		return
	}
	s.vx += dx
	s.vy += dy
	s.lastDX, s.lastDY = dx, dy
	if s.remoteBtns == 0 && !s.locked { // never switch in the middle of a drag
		back := false
		switch s.entry {
		case EdgeLeft:
			back = s.vx >= p.w
		case EdgeRight:
			back = s.vx < 0
		case EdgeTop:
			back = s.vy >= p.h
		case EdgeBottom:
			back = s.vy < 0
		}
		// Nobody turns around within a fraction of a second of arriving:
		// a crossing that early is a glitch in the captured motion.
		if back && time.Since(s.enteredAt) < minDwell {
			back = false
		}
		if back {
			s.leave(true)
			return
		}
	}
	s.vx = clamp(s.vx, 0, p.w-1)
	s.vy = clamp(s.vy, 0, p.h-1)
	p.send(&proto.Msg{Type: proto.TMouseMove, X: int32(s.vx), Y: int32(s.vy)})
}

// leave returns control to the local screen. viaEdge places the cursor next
// to the edge it came back through; otherwise it stays where it was parked.
func (s *Server) leave(viaEdge bool) {
	p := s.active
	if p == nil {
		return
	}
	p.send(&proto.Msg{Type: proto.TLeave}) // the client releases held keys/buttons
	s.active = nil
	s.remoteBtns = 0
	s.keys = map[uint16]bool{}
	s.cap.SetGrab(false)
	if viaEdge {
		b := s.cap.Bounds()
		var x, y int
		switch s.entry {
		case EdgeLeft:
			x, y = b.X+2, b.Y+scale(s.vy, p.h, b.H)
		case EdgeRight:
			x, y = b.X+b.W-3, b.Y+scale(s.vy, p.h, b.H)
		case EdgeTop:
			x, y = b.X+scale(s.vx, p.w, b.W), b.Y+2
		case EdgeBottom:
			x, y = b.X+scale(s.vx, p.w, b.W), b.Y+b.H-3
		}
		s.cap.Warp(x, y)
		if d := time.Since(s.enteredAt); d < 300*time.Millisecond {
			// Coming straight back is not something a hand does.
			s.logf("进入 %s 后 %d 毫秒就被弹回本机（位移 %d,%d，光标 %d,%d，屏幕 %dx%d）", p.name, d.Milliseconds(), s.lastDX, s.lastDY, s.vx, s.vy, p.w, p.h)
		} else {
			s.logf("切回本机")
		}
	}
	s.publish()
}
