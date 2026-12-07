package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"time"

	"KMGo/internal/config"
	"KMGo/internal/i18n"
)

// The window talks to the core with one JSON message per line: over the
// window process's standard input and output, or over in-memory pipes when
// both live in one process.
//
//	window -> core:  {id, method, args}       a call
//	core -> window:  {id, result | error}     its answer
//	core -> window:  {event, result}          "log", "state", "show", "quit"
//
// Every line starts with ipcMark, so anything else that ends up on the
// stream (a library printing to standard output) is skipped.
const ipcMark = "\x01KMGo:"

const (
	uiArg    = "--ui"        // this process is the window of a running core
	uiMinArg = "--minimised" // the window starts minimized
)

type ipcMsg struct {
	ID     uint64          `json:"id,omitempty"`
	Method string          `json:"method,omitempty"`
	Args   json.RawMessage `json:"args,omitempty"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  string          `json:"error,omitempty"`
	Event  string          `json:"event,omitempty"`
}

func encodeIPC(m ipcMsg) []byte {
	b, _ := json.Marshal(m)
	return append(append([]byte(ipcMark), b...), '\n')
}

// readIPC calls handle for every message until the stream ends.
func readIPC(r io.Reader, handle func(ipcMsg)) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64<<10), 8<<20)
	for sc.Scan() {
		line := sc.Bytes()
		i := bytes.Index(line, []byte(ipcMark))
		if i < 0 {
			continue
		}
		var m ipcMsg
		if json.Unmarshal(line[i+len(ipcMark):], &m) == nil {
			handle(m)
		}
	}
}

// ---------------------------------------------------------------- core side

// uiLink is the core's end of the connection to a window.
type uiLink struct {
	out    chan []byte   // lines waiting to be written
	closed chan struct{} // closed when the window is gone
}

// event sends without ever blocking: a window that has stopped reading must
// not hold up the engine, so events are dropped once the queue is full.
func (u *uiLink) event(name string, data any) {
	m := ipcMsg{Event: name}
	if data != nil {
		m.Result, _ = json.Marshal(data)
	}
	select {
	case u.out <- encodeIPC(m):
	default:
	}
}

// reply waits for room in the queue: a lost answer would leave the caller
// waiting forever.
func (u *uiLink) reply(m ipcMsg) {
	select {
	case u.out <- encodeIPC(m):
	case <-u.closed:
	}
}

// attachUI serves a window: from carries its calls, to takes answers and
// events. wait, if given, blocks until the window's process has exited.
func (a *Core) attachUI(from io.Reader, to io.WriteCloser, wait func()) *uiLink {
	u := &uiLink{out: make(chan []byte, 256), closed: make(chan struct{})}
	go func() {
		for {
			select {
			case b := <-u.out:
				if _, err := to.Write(b); err != nil {
					return
				}
			case <-u.closed:
				return
			}
		}
	}()
	go func() {
		// Calls run concurrently: Stop can take a moment and the window
		// keeps asking for the state meanwhile.
		readIPC(from, func(m ipcMsg) { go func() { u.reply(a.call(m)) }() })
		if wait != nil {
			wait()
		}
		a.uiMu.Lock()
		if a.ui == u {
			a.ui, a.uiProc = nil, nil
		}
		a.uiMu.Unlock()
		close(u.closed)
		to.Close()
		if !a.hideToTray() {
			a.quit() // without a tray icon, closing the window ends the program
		}
	}()
	return u
}

// showUI brings the window to the front, starting its process when there is
// none.
func (a *Core) showUI(minimised bool) {
	a.uiMu.Lock()
	if u := a.ui; u != nil {
		a.uiMu.Unlock()
		u.event("show", nil)
		return
	}
	err := a.spawnUI(minimised)
	a.uiMu.Unlock()
	if err != nil {
		a.logf("无法打开主窗口: %v", err)
	}
}

// spawnUI starts the window process. Called with uiMu held.
func (a *Core) spawnUI(minimised bool) error {
	if !hasTray() || a.quitting.Load() {
		return nil // the window shares this process and comes with it
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	args := []string{uiArg}
	if minimised {
		args = append(args, uiMinArg)
	}
	cmd := exec.Command(exe, args...)
	in, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	a.uiProc = cmd.Process
	a.ui = a.attachUI(out, in, func() {
		cmd.Wait()
		removeWebviewData() // before a new window can be started
	})
	return nil
}

// closeUI asks the window to close and makes sure its process is gone.
func (a *Core) closeUI() {
	a.uiMu.Lock()
	u, p := a.ui, a.uiProc
	a.uiMu.Unlock()
	if u == nil {
		return
	}
	u.event("quit", nil)
	if p == nil {
		return // same process: it ends with us
	}
	select {
	case <-u.closed:
	case <-time.After(5 * time.Second):
		p.Kill()
	}
}

func (a *Core) emit(event string, data any) {
	a.uiMu.Lock()
	u := a.ui
	a.uiMu.Unlock()
	if u != nil {
		u.event(event, data)
	}
}

// call runs one call of the window.
func (a *Core) call(m ipcMsg) ipcMsg {
	var args []json.RawMessage
	json.Unmarshal(m.Args, &args)
	arg := func(i int, v any) error {
		if i >= len(args) {
			return errors.New("调用缺少参数")
		}
		return json.Unmarshal(args[i], v)
	}
	var res any
	var err error
	switch m.Method {
	case "GetConfig":
		res = a.GetConfig()
	case "GetLogs":
		res = a.GetLogs()
	case "ClearLogs":
		a.ClearLogs()
	case "SetLanguage":
		var code string
		if err = arg(0, &code); err == nil {
			err = a.SetLanguage(code)
		}
	case "GetState":
		res = a.GetState()
	case "Start":
		err = a.Start()
	case "Stop":
		a.Stop()
	case "SaveConfig":
		var c config.Config
		if err = arg(0, &c); err == nil {
			err = a.SaveConfig(c)
		}
	case "SetAutoStart":
		var on bool
		if err = arg(0, &on); err == nil {
			err = a.SetAutoStart(on)
		}
	case "SetCloseToTray":
		var on bool
		if err = arg(0, &on); err == nil {
			err = a.SetCloseToTray(on)
		}
	case "SetHotkeys":
		var keys map[string]string
		if err = arg(0, &keys); err == nil {
			err = a.SetHotkeys(keys)
		}
	case "SetNeighbor":
		var edge, name string
		if err = errors.Join(arg(0, &edge), arg(1, &name)); err == nil {
			err = a.SetNeighbor(edge, name)
		}
	case "SetSync":
		var text, files bool
		if err = errors.Join(arg(0, &text), arg(1, &files)); err == nil {
			err = a.SetSync(text, files)
		}
	default:
		err = fmt.Errorf("未知的调用: %s", m.Method)
	}
	r := ipcMsg{ID: m.ID}
	if err != nil {
		r.Error = i18n.Translate(err.Error())
	} else if res != nil {
		r.Result, _ = json.Marshal(res)
	}
	return r
}
