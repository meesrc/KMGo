//go:build linux

package input

// Minimal client for the XDG desktop portal (org.freedesktop.portal.Desktop)
// request/response pattern over the D-Bus session bus.

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"

	"KMGo/internal/datadir"
)

const (
	portalBus      = "org.freedesktop.portal.Desktop"
	portalPath     = "/org/freedesktop/portal/desktop"
	portalRequest  = "org.freedesktop.portal.Request"
	portalSession  = "org.freedesktop.portal.Session"
	portalInputCap = "org.freedesktop.portal.InputCapture"
	portalRemote   = "org.freedesktop.portal.RemoteDesktop"

	// A request may wait for the user to answer a permission dialog.
	portalTimeout = 3 * time.Minute
)

type portalResponse struct {
	code    uint32
	results map[string]dbus.Variant
}

type portal struct {
	conn   *dbus.Conn
	obj    dbus.BusObject
	sender string // unique bus name as a path element, ":1.42" -> "1_42"

	mu       sync.Mutex
	seq      int
	pending  map[dbus.ObjectPath]chan portalResponse
	onSignal func(*dbus.Signal) // non Request signals; set before listening
}

// openPortal connects to the session bus. iface is the portal interface whose
// signals should also be delivered to onSignal (may be "").
func openPortal(iface string, onSignal func(*dbus.Signal)) (*portal, error) {
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		return nil, fmt.Errorf("input: 连接 D-Bus 会话总线失败: %w", err)
	}
	names := conn.Names()
	if len(names) == 0 {
		conn.Close()
		return nil, errors.New("input: D-Bus 连接没有名称")
	}
	p := &portal{
		conn:     conn,
		obj:      conn.Object(portalBus, portalPath),
		sender:   strings.ReplaceAll(strings.TrimPrefix(names[0], ":"), ".", "_"),
		pending:  map[dbus.ObjectPath]chan portalResponse{},
		onSignal: onSignal,
	}
	if err := conn.AddMatchSignal(dbus.WithMatchInterface(portalRequest), dbus.WithMatchMember("Response")); err != nil {
		conn.Close()
		return nil, err
	}
	if iface != "" {
		if err := conn.AddMatchSignal(dbus.WithMatchInterface(iface)); err != nil {
			conn.Close()
			return nil, err
		}
	}
	ch := make(chan *dbus.Signal, 64)
	conn.Signal(ch)
	go p.dispatch(ch)
	return p, nil
}

func (p *portal) close() { p.conn.Close() }

func (p *portal) dispatch(ch <-chan *dbus.Signal) {
	for sig := range ch { // closed when the connection closes
		if sig.Name != portalRequest+".Response" {
			if p.onSignal != nil {
				p.onSignal(sig)
			}
			continue
		}
		var r portalResponse
		if len(sig.Body) >= 2 {
			r.code, _ = sig.Body[0].(uint32)
			r.results, _ = sig.Body[1].(map[string]dbus.Variant)
		}
		p.mu.Lock()
		w := p.pending[sig.Path]
		delete(p.pending, sig.Path)
		p.mu.Unlock()
		if w != nil {
			w <- r
		}
	}
}

func (p *portal) token() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.seq++
	return fmt.Sprintf("kmgo_%d_%d", os.Getpid(), p.seq)
}

// version returns the "version" property of a portal interface, 0 if the
// interface is missing.
func (p *portal) version(iface string) uint32 {
	v, err := p.obj.GetProperty(iface + ".version")
	if err != nil {
		return 0
	}
	n, _ := v.Value().(uint32)
	return n
}

// request calls a portal method that answers through a Request object.
// args receives the options vardict (already carrying handle_token) and
// returns the full argument list of the call.
func (p *portal) request(method string, args func(opts map[string]dbus.Variant) []any) (map[string]dbus.Variant, error) {
	tok := p.token()
	path := dbus.ObjectPath(fmt.Sprintf("%s/request/%s/%s", portalPath, p.sender, tok))
	wait := make(chan portalResponse, 1)
	// Subscribe before calling so the response can't be missed.
	p.mu.Lock()
	p.pending[path] = wait
	p.mu.Unlock()
	defer func() {
		p.mu.Lock()
		delete(p.pending, path)
		p.mu.Unlock()
	}()

	opts := map[string]dbus.Variant{"handle_token": dbus.MakeVariant(tok)}
	var handle dbus.ObjectPath
	if err := p.obj.Call(method, 0, args(opts)...).Store(&handle); err != nil {
		return nil, fmt.Errorf("input: %s 调用失败: %w", method, err)
	}
	if handle != path { // very old portals pick their own handle
		p.mu.Lock()
		p.pending[handle] = wait
		p.mu.Unlock()
		defer func() {
			p.mu.Lock()
			delete(p.pending, handle)
			p.mu.Unlock()
		}()
	}
	select {
	case r := <-wait:
		switch r.code {
		case 0:
			return r.results, nil
		case 1:
			return nil, fmt.Errorf("input: %s 被用户拒绝", method)
		default:
			return nil, fmt.Errorf("input: %s 失败 (portal 响应 %d)", method, r.code)
		}
	case <-time.After(portalTimeout):
		return nil, fmt.Errorf("input: %s 等待授权超时", method)
	}
}

// sessionPath extracts the session handle from a response; portals return it
// either as an object path or as a string.
func sessionPath(results map[string]dbus.Variant) (dbus.ObjectPath, error) {
	switch v := results["session_handle"].Value().(type) {
	case dbus.ObjectPath:
		return v, nil
	case string:
		return dbus.ObjectPath(v), nil
	}
	return "", errors.New("input: portal 没有返回会话句柄")
}

func (p *portal) closeSession(session dbus.ObjectPath) {
	if session != "" {
		p.conn.Object(portalBus, session).Call(portalSession+".Close", dbus.FlagNoReplyExpected)
	}
}

func variantUint32(m map[string]dbus.Variant, key string) (uint32, bool) {
	v, ok := m[key]
	if !ok {
		return 0, false
	}
	n, ok := v.Value().(uint32)
	return n, ok
}

// Restore tokens let the portal skip the permission dialog next time.
func tokenFile(name string) string {
	return datadir.Path(name)
}

func loadToken(name string) string {
	data, err := os.ReadFile(tokenFile(name))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}

func saveToken(name, token string) {
	path := tokenFile(name)
	if path == "" || token == "" {
		return
	}
	os.MkdirAll(filepath.Dir(path), 0o700)
	os.WriteFile(path, []byte(token), 0o600)
}
