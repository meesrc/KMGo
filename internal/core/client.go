package core

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"KMGo/internal/clip"
	"KMGo/internal/input"
	"KMGo/internal/proto"
)

type ClientConfig struct {
	Name     string
	Addr     string // host or host:port
	Port     int    // used when Addr has no port; 0 means DefaultPort
	Password string
}

const (
	StatusConnecting = "connecting"
	StatusConnected  = "connected"
)

type ClientState struct {
	Status string `json:"status"`
	Server string `json:"server"` // server name once connected
	Active bool   `json:"active"` // this screen currently has the input
	Error  string `json:"error"`  // last connection error
}

type Client struct {
	cfg      ClientConfig
	inj      input.Injector
	clip     clip.Clipboard
	logf     func(format string, args ...any)
	onChange func()

	quit     chan struct{}
	wg       sync.WaitGroup
	stopOnce sync.Once

	mu    sync.Mutex
	conn  net.Conn
	state ClientState

	recvBase string      // where received files are stored
	pushing  atomic.Bool // the clipboard is being read/sent to the server

	clipMu    sync.Mutex
	lastClip  string // what the server is known to have
	lastFiles string // signature of the last file list sent or received

	// Session goroutine only.
	keys map[uint16]bool
	btns map[input.Button]bool
	opts uint8 // proto.Opt* flags announced by the server
}

func NewClient(cfg ClientConfig, inj input.Injector, cb clip.Clipboard, logf func(string, ...any), onChange func()) *Client {
	return &Client{
		cfg: cfg, inj: inj, clip: cb, logf: logf, onChange: onChange,
		quit:     make(chan struct{}),
		keys:     map[uint16]bool{},
		btns:     map[input.Button]bool{},
		state:    ClientState{Status: StatusConnecting},
		recvBase: RecvDir(),
	}
}

// dialAddr completes addr with port unless addr already names one.
func dialAddr(addr string, port int) string {
	if _, _, err := net.SplitHostPort(addr); err == nil {
		return addr
	}
	if port <= 0 || port > 65535 {
		port = DefaultPort
	}
	return net.JoinHostPort(strings.Trim(addr, "[]"), strconv.Itoa(port))
}

func (c *Client) Start() error {
	if c.cfg.Password == "" {
		return errors.New("必须填写配对密码")
	}
	if c.cfg.Addr == "" {
		return errors.New("必须填写服务端地址")
	}
	c.cfg.Addr = dialAddr(c.cfg.Addr, c.cfg.Port)
	os.RemoveAll(c.recvBase) // files received in an earlier run
	c.wg.Add(1)
	go c.run()
	return nil
}

func (c *Client) Stop() {
	c.stopOnce.Do(func() {
		close(c.quit)
		c.mu.Lock()
		if c.conn != nil {
			c.conn.Close()
		}
		c.mu.Unlock()
		c.wg.Wait()
		if cl, ok := c.inj.(io.Closer); ok {
			cl.Close()
		}
	})
}

func (c *Client) State() ClientState {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.state
}

func (c *Client) setState(f func(*ClientState)) {
	c.mu.Lock()
	f(&c.state)
	c.mu.Unlock()
	if c.onChange != nil {
		c.onChange()
	}
}

func (c *Client) run() {
	defer c.wg.Done()
	c.logf("正在连接 %s ...", c.cfg.Addr)
	lastErr := ""
	for {
		err := c.session()
		select {
		case <-c.quit:
			return
		default:
		}
		msg := ""
		if err != nil {
			msg = err.Error()
		}
		if msg != lastErr { // don't spam the log while retrying
			c.logf("连接中断: %s，将自动重试", msg)
			lastErr = msg
		}
		c.setState(func(s *ClientState) {
			*s = ClientState{Status: StatusConnecting, Error: msg}
		})
		select {
		case <-c.quit:
			return
		case <-time.After(2 * time.Second):
		}
	}
}

func (c *Client) session() error {
	// Stop must not wait for a server that doesn't answer.
	ctx, cancel := context.WithTimeout(context.Background(), handshakeTimeout)
	go func() {
		select {
		case <-c.quit:
			cancel()
		case <-ctx.Done():
		}
	}()
	raw, err := (&net.Dialer{}).DialContext(ctx, "tcp", c.cfg.Addr)
	cancel()
	if err != nil {
		return err
	}
	defer raw.Close()
	c.mu.Lock()
	c.conn = raw
	c.mu.Unlock()
	select {
	case <-c.quit:
		return nil
	default:
	}

	raw.SetDeadline(time.Now().Add(handshakeTimeout))
	tc := tls.Client(raw, clientTLSConfig())
	if err := tc.Handshake(); err != nil {
		return err
	}
	if err := clientAuth(tc, c.cfg.Password); err != nil {
		return err
	}
	b := c.inj.Bounds()
	hello := &proto.Msg{Type: proto.THello, Version: proto.Version, X: int32(b.W), Y: int32(b.H), Text: c.cfg.Name}
	if err := proto.Write(tc, hello); err != nil {
		return err
	}
	m, err := proto.Read(tc)
	if err != nil {
		return fmt.Errorf("握手失败: %w", err)
	}
	if m.Type != proto.THelloAck {
		return errors.New("握手失败: 意外的响应")
	}
	raw.SetDeadline(time.Time{})
	c.logf("已连接到服务端 %s (%s)", m.Text, c.cfg.Addr)
	serverName := m.Text
	c.setState(func(s *ClientState) { *s = ClientState{Status: StatusConnected, Server: serverName} })

	defer c.releaseAll()
	var wmu sync.Mutex // the file sender writes concurrently
	sendTimeout := func(m *proto.Msg, d time.Duration) error {
		wmu.Lock()
		defer wmu.Unlock()
		tc.SetWriteDeadline(time.Now().Add(d))
		err := proto.Write(tc, m)
		if err != nil {
			raw.Close() // a partial frame can't be recovered from
		}
		return err
	}
	send := func(m *proto.Msg) error { return sendTimeout(m, writeTimeout) }
	sendFile := func(m *proto.Msg) error { return sendTimeout(m, fileWriteTimeout) }
	c.opts = 0 // nothing is shared until the server says so
	rx := &fileReceiver{base: c.recvBase, from: serverName, logf: c.logf}
	defer rx.abort()
	for {
		tc.SetReadDeadline(time.Now().Add(readTimeout))
		m, err := proto.Read(tc)
		if err != nil {
			return err
		}
		switch m.Type {
		case proto.TPing:
			if err := send(&proto.Msg{Type: proto.TPong}); err != nil {
				return err
			}
		case proto.TEnter:
			if r, ok := c.inj.(input.Resetter); ok {
				r.Reset()
			}
			c.inj.MoveTo(int(m.X), int(m.Y))
			c.setState(func(s *ClientState) { s.Active = true })
		case proto.TMouseMove:
			c.inj.MoveTo(int(m.X), int(m.Y))
		case proto.TMouseButton:
			b := input.Button(m.Button)
			if m.Down {
				c.btns[b] = true
			} else {
				delete(c.btns, b)
			}
			c.inj.Button(b, m.Down)
		case proto.TMouseWheel:
			c.inj.Wheel(int(m.X), int(m.Y))
		case proto.TKey:
			if m.Down {
				c.keys[m.Key] = true
			} else {
				delete(c.keys, m.Key)
			}
			c.inj.Key(m.Key, m.Down)
		case proto.TOptions:
			c.opts = m.Button
			if c.opts&proto.OptFiles == 0 {
				rx.abort()
			}
		case proto.TFileStart, proto.TFileEntry, proto.TFileData, proto.TFileEnd:
			if c.opts&proto.OptFiles == 0 {
				continue
			}
			if paths := rx.handle(m); paths != nil {
				if err := c.clip.WriteFiles(paths); err != nil {
					c.logf("写入文件剪贴板失败: %v", err)
				} else {
					sig := filesSig(paths)
					c.clipMu.Lock()
					c.lastFiles = sig
					c.clipMu.Unlock()
				}
			}
		case proto.TClipboard:
			if c.opts&proto.OptText != 0 && m.Text != "" {
				c.clipMu.Lock()
				c.lastClip = m.Text
				c.clipMu.Unlock()
				if err := c.clip.Write(m.Text); err != nil {
					c.logf("写入剪贴板失败: %v", err)
				}
			}
		case proto.TLeave:
			c.releaseAll()
			c.setState(func(s *ClientState) { s.Active = false })
			// Off this goroutine: reading the clipboard can be slow, and it
			// must not hold up pings or the next input.
			if opts := c.opts; opts&(proto.OptText|proto.OptFiles) != 0 && c.pushing.CompareAndSwap(false, true) {
				c.wg.Add(1)
				go func() {
					defer c.wg.Done()
					defer c.pushing.Store(false)
					c.pushClipboard(opts, serverName, send, sendFile)
				}()
			}
		}
	}
}

// pushClipboard sends what was copied here to the server.
func (c *Client) pushClipboard(opts uint8, to string, send, sendFile func(*proto.Msg) error) {
	if opts&proto.OptFiles != 0 {
		if paths, err := c.clip.ReadFiles(); err == nil && len(paths) > 0 {
			sig := filesSig(paths)
			c.clipMu.Lock()
			same := sig == c.lastFiles
			c.clipMu.Unlock()
			if !same && pushFiles(paths, to, sendFile, c.logf) {
				c.clipMu.Lock()
				c.lastFiles = sig // a failed transfer is tried again next time
				c.clipMu.Unlock()
			}
			return
		}
	}
	if opts&proto.OptText == 0 {
		return
	}
	text, err := c.clip.Read()
	if err != nil || text == "" || len(text) > maxClip {
		return
	}
	c.clipMu.Lock()
	same := text == c.lastClip
	c.lastClip = text
	c.clipMu.Unlock()
	if !same {
		send(&proto.Msg{Type: proto.TClipboard, Text: text}) // a failure closes the connection
	}
}

// releaseAll lifts every key/button the server left pressed so nothing gets
// stuck when control leaves this screen or the connection drops.
func (c *Client) releaseAll() {
	for k := range c.keys {
		c.inj.Key(k, false)
	}
	for b := range c.btns {
		c.inj.Button(b, false)
	}
	c.keys = map[uint16]bool{}
	c.btns = map[input.Button]bool{}
}
