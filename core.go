package main

import (
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"KMGo/internal/autostart"
	"KMGo/internal/clip"
	"KMGo/internal/config"
	"KMGo/internal/core"
	"KMGo/internal/i18n"
	"KMGo/internal/input"
)

// UIState is everything the frontend renders.
type UIState struct {
	Running   bool              `json:"running"`
	Mode      string            `json:"mode"`
	Supported bool              `json:"supported"` // input backend exists for this OS
	AutoStart bool              `json:"autoStart"` // registered to start with the system
	Tray      bool              `json:"tray"`      // the program can stay in the tray
	Addrs     []string          `json:"addrs"`
	Server    *core.ServerState `json:"server"`
	Client    *core.ClientState `json:"client"`
}

// Core is the background part of the program: the engine, the settings and
// the tray icon. It has no window; the window (ui.go) is a client that comes
// and goes, usually as a process of its own, so that the browser engine only
// costs memory while somebody is looking at it.
type Core struct {
	mu  sync.Mutex
	cfg config.Config
	srv *core.Server
	cli *core.Client

	autoStart bool // cached: asking the system is slow

	headless bool         // login screen worker: no window, no clipboard
	sink     func(string) // receives every log line (headless: a file)

	logMu sync.Mutex
	logs  []string // recent lines, for a window that opens later

	uiMu   sync.Mutex
	ui     *uiLink     // the window, nil while there is none
	uiProc *os.Process // its process, when it is one of its own

	onLang func() // relabels the tray menu after a change of language

	quitting atomic.Bool
	done     chan struct{} // closed by quit
}

func NewCore() *Core {
	autostart.Migrate()
	return &Core{cfg: config.Load(), autoStart: autostart.Enabled(), done: make(chan struct{})}
}

// hasTray reports whether the program can stay in the tray without a window.
func hasTray() bool { return traySupported }

// hideToTray reports whether closing/minimizing the window leaves the
// program running in the tray.
func (a *Core) hideToTray() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return hasTray() && a.cfg.CloseToTray
}

// quit ends the program; the main goroutine does the cleanup.
func (a *Core) quit() {
	if a.quitting.CompareAndSwap(false, true) {
		close(a.done)
	}
}

// shutdown runs once on the way out.
func (a *Core) shutdown() {
	a.quit()
	a.closeUI()
	a.Stop()
	// Received files are only a staging copy for the clipboard; whatever was
	// not pasted yet is gone with the program.
	os.RemoveAll(core.RecvDir())
}

// logf records a line. The lines are kept as written (in Chinese) and
// translated on the way out, so a change of language applies to the earlier
// ones as well.
func (a *Core) logf(format string, args ...any) {
	line := time.Now().Format("15:04:05") + "  " + fmt.Sprintf(format, args...)
	a.logMu.Lock()
	if a.logs = append(a.logs, line); len(a.logs) > 300 {
		a.logs = a.logs[len(a.logs)-300:]
	}
	a.logMu.Unlock()
	if a.sink != nil {
		a.sink(line) // a log file: translates by itself
	}
	a.emit("log", i18n.TranslateLine(line))
}

func (a *Core) emitState() {
	a.emit("state", a.GetState())
}

// GetLogs returns the recent log lines; the frontend misses the ones emitted
// before it loaded (e.g. when started at login).
func (a *Core) GetLogs() []string {
	a.logMu.Lock()
	defer a.logMu.Unlock()
	out := make([]string, len(a.logs))
	for i, l := range a.logs {
		out[i] = i18n.TranslateLine(l)
	}
	return out
}

// ClearLogs forgets the recent log lines.
func (a *Core) ClearLogs() {
	a.logMu.Lock()
	a.logs = nil
	a.logMu.Unlock()
}

// SetLanguage switches the language of the messages and the tray menu and
// stores it.
func (a *Core) SetLanguage(code string) error {
	if !i18n.Valid(code) {
		return fmt.Errorf("unknown language: %s", code)
	}
	i18n.SetLang(code)
	a.mu.Lock()
	a.cfg.Language = code
	cfg, onLang := a.cfg, a.onLang
	a.mu.Unlock()
	if onLang != nil {
		onLang()
	}
	return config.Save(cfg)
}

func (a *Core) GetConfig() config.Config {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.cfg
}

func (a *Core) SaveConfig(cfg config.Config) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if cfg.Neighbors == nil {
		cfg.Neighbors = a.cfg.Neighbors
	}
	cfg.Hotkeys = a.cfg.Hotkeys  // changed through SetHotkeys only
	cfg.Language = a.cfg.Language // changed through SetLanguage only
	cfg = config.Normalized(cfg) // e.g. an emptied port field becomes the default
	a.cfg = cfg
	return config.Save(cfg)
}

func (a *Core) GetState() UIState {
	a.mu.Lock()
	defer a.mu.Unlock()
	st := UIState{Mode: a.cfg.Mode, Supported: input.Supported, Addrs: localAddrs(),
		AutoStart: a.autoStart, Tray: hasTray()}
	if a.srv != nil {
		s := a.srv.State()
		st.Running, st.Server = true, &s
	}
	if a.cli != nil {
		c := a.cli.State()
		c.Error = i18n.Translate(c.Error)
		st.Running, st.Client = true, &c
	}
	return st
}

// Start runs the configured mode.
func (a *Core) Start() error {
	a.mu.Lock()
	if a.srv != nil || a.cli != nil {
		a.mu.Unlock()
		return errors.New("已在运行")
	}
	cfg := a.cfg
	cb := clip.System()
	if a.headless {
		// Nothing to share on the login screen, and the worker is SYSTEM:
		// it should not handle clipboard content or files from the network.
		cb = clip.None()
		cfg.SyncText, cfg.SyncFiles = false, false
	}
	var err error
	if cfg.Mode == "client" {
		var inj input.Injector
		newInjector := input.NewInjector
		if a.headless {
			newInjector = input.NewLoginInjector
		}
		if inj, err = newInjector(); err == nil {
			cli := core.NewClient(core.ClientConfig{Name: cfg.Name, Addr: cfg.ServerAddr, Port: cfg.Port, Password: cfg.Password},
				inj, cb, a.logf, a.emitState)
			if err = cli.Start(); err == nil {
				a.cli = cli
			} else if c, ok := inj.(io.Closer); ok {
				c.Close() // the worker retries: don't pile up injectors
			}
		}
	} else {
		var cap input.Capturer
		var hotkeys []input.Hotkey
		if hotkeys, err = core.ParseHotkeys(cfg.Hotkeys); err != nil {
			a.logf("快捷键设置无效，已忽略: %v", err)
			hotkeys, err = nil, nil
		}
		newCapturer := input.NewCapturer
		if a.headless {
			newCapturer = input.NewLoginCapturer
		}
		if cap, err = newCapturer(); err == nil {
			srv := core.NewServer(core.ServerConfig{Name: cfg.Name, Port: cfg.Port, Password: cfg.Password, Neighbors: cfg.Neighbors,
				SyncText: cfg.SyncText, SyncFiles: cfg.SyncFiles, Hotkeys: hotkeys},
				cap, cb, a.logf, a.emitState)
			if err = srv.Start(); err == nil {
				a.srv = srv
			}
		}
	}
	a.mu.Unlock()
	if err != nil {
		a.logf("启动失败: %v", err)
		return err
	}
	a.emitState()
	return nil
}

func (a *Core) Stop() {
	a.mu.Lock()
	srv, cli := a.srv, a.cli
	a.srv, a.cli = nil, nil
	a.mu.Unlock()
	// Stop outside the lock: shutdown triggers state callbacks.
	if srv != nil {
		srv.Stop()
	}
	if cli != nil {
		cli.Stop()
		a.logf("客户端已停止")
	}
	a.emitState()
}

// SetNeighbor assigns a client to an edge of the server screen ("" clears).
func (a *Core) SetNeighbor(edge, name string) error {
	switch edge {
	case core.EdgeLeft, core.EdgeRight, core.EdgeTop, core.EdgeBottom:
	default:
		return fmt.Errorf("无效的方向: %s", edge)
	}
	a.mu.Lock()
	n := map[string]string{}
	for k, v := range a.cfg.Neighbors {
		if name == "" || v != name { // a client sits on one edge only
			n[k] = v
		}
	}
	if name == "" {
		delete(n, edge)
	} else {
		n[edge] = name
	}
	a.cfg.Neighbors = n
	cfg, srv := a.cfg, a.srv
	a.mu.Unlock()
	if srv != nil {
		srv.SetNeighbors(n)
	} else {
		a.emitState()
	}
	return config.Save(cfg)
}

// SetSync switches text and file clipboard sharing; it applies immediately
// when the server is running.
func (a *Core) SetSync(text, files bool) error {
	a.mu.Lock()
	a.cfg.SyncText, a.cfg.SyncFiles = text, files
	cfg, srv := a.cfg, a.srv
	a.mu.Unlock()
	if srv != nil {
		srv.SetSync(text, files)
	}
	return config.Save(cfg)
}

// SetHotkeys changes the key combinations of the server actions; "" disables
// one. It applies immediately when the server is running.
func (a *Core) SetHotkeys(m map[string]string) error {
	keys, err := core.ParseHotkeys(m)
	if err != nil {
		return err
	}
	a.mu.Lock()
	a.cfg.Hotkeys = map[string]string{}
	for name := range core.DefaultHotkeys() {
		a.cfg.Hotkeys[name] = m[name]
	}
	cfg, srv := a.cfg, a.srv
	a.mu.Unlock()
	if srv != nil {
		srv.SetHotkeys(keys)
	}
	return config.Save(cfg)
}

// SetAutoStart registers or removes the automatic start: on the login
// screen before anybody has logged in, and as the normal program at login.
func (a *Core) SetAutoStart(on bool) error {
	var err error
	if on {
		// The login screen worker reads the settings from the file; without
		// one it would make up a pairing password of its own.
		a.mu.Lock()
		cfg := a.cfg
		a.mu.Unlock()
		if err = config.Save(cfg); err == nil {
			err = autostart.Enable()
		}
	} else {
		err = autostart.Disable()
	}
	enabled := autostart.Enabled()
	a.mu.Lock()
	a.autoStart = enabled
	a.mu.Unlock()
	a.emitState()
	return err
}

// SetCloseToTray switches staying in the tray when the window is closed.
func (a *Core) SetCloseToTray(on bool) error {
	a.mu.Lock()
	a.cfg.CloseToTray = on
	cfg := a.cfg
	a.mu.Unlock()
	return config.Save(cfg)
}

func localAddrs() []string {
	out := []string{}
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return out
	}
	for _, addr := range addrs {
		ipn, ok := addr.(*net.IPNet)
		if !ok || ipn.IP.IsLoopback() || ipn.IP.IsLinkLocalUnicast() {
			continue
		}
		if ip4 := ipn.IP.To4(); ip4 != nil {
			out = append(out, ip4.String())
		}
	}
	return out
}
