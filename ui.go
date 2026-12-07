package main

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"

	"KMGo/internal/config"
	"KMGo/internal/datadir"
	"KMGo/internal/i18n"
)

//go:embed all:frontend/dist
var assets embed.FS

var errCoreGone = errors.New("后台进程已退出，请重新启动 KMGo")

// App is the window's side: it is the service bound to the frontend and
// passes every call on to the core, which does the work (see ipc.go).
type App struct {
	app     *application.App
	win     *application.WebviewWindow
	in      io.Reader // from the core
	out     io.Writer // to the core
	wmu     sync.Mutex
	pmu     sync.Mutex
	pending map[uint64]chan ipcMsg
	nextID  uint64
	gone    chan struct{} // closed when the core no longer answers
	closed  chan struct{} // closed when the window shuts down

	closeOnce sync.Once
}

func newApp(in io.Reader, out io.Writer) *App {
	return &App{in: in, out: out, pending: map[uint64]chan ipcMsg{},
		gone: make(chan struct{}), closed: make(chan struct{})}
}

func (a *App) call(method string, result any, args ...any) error {
	err := a.callCore(method, result, args...)
	if err == errCoreGone {
		return errors.New(i18n.Translate(err.Error()))
	}
	return err
}

func (a *App) callCore(method string, result any, args ...any) error {
	if args == nil {
		args = []any{}
	}
	raw, err := json.Marshal(args)
	if err != nil {
		return err
	}
	ch := make(chan ipcMsg, 1)
	a.pmu.Lock()
	a.nextID++
	id := a.nextID
	a.pending[id] = ch
	a.pmu.Unlock()
	defer func() {
		a.pmu.Lock()
		delete(a.pending, id)
		a.pmu.Unlock()
	}()
	a.wmu.Lock()
	_, err = a.out.Write(encodeIPC(ipcMsg{ID: id, Method: method, Args: raw}))
	a.wmu.Unlock()
	if err != nil {
		return errCoreGone
	}
	select {
	case m := <-ch:
		if m.Error != "" {
			return errors.New(m.Error)
		}
		if result != nil && len(m.Result) > 0 {
			return json.Unmarshal(m.Result, result)
		}
		return nil
	case <-a.gone:
		return errCoreGone
	}
}

// deliver hands an answer to the call that waits for it.
func (a *App) deliver(m ipcMsg) {
	a.pmu.Lock()
	ch := a.pending[m.ID]
	a.pmu.Unlock()
	if ch != nil {
		ch <- m
	}
}

// listen handles what the core sends until the connection ends, which means
// the core is gone and the window has nothing left to show.
func (a *App) listen() {
	readIPC(a.in, func(m ipcMsg) {
		switch m.Event {
		case "":
			a.deliver(m)
		case "show":
			a.win.Show()
			a.win.UnMinimise()
			a.win.Focus()
		case "quit":
			a.app.Quit()
		default: // "log", "state": for the frontend
			var v any
			json.Unmarshal(m.Result, &v)
			a.app.Event.Emit(m.Event, v)
		}
	})
	close(a.gone)
	select {
	case <-a.closed:
	default:
		a.app.Quit()
	}
}

// ServiceStartup and ServiceShutdown are called by Wails when the application
// starts and ends; they are not offered to the frontend.
func (a *App) ServiceStartup(context.Context, application.ServiceOptions) error {
	go a.listen()
	return nil
}

func (a *App) ServiceShutdown() error {
	a.closeOnce.Do(func() { close(a.closed) })
	return nil
}

// The methods the frontend calls. Their names and types are what the
// generated bindings in frontend/bindings are made from ("wails3 generate
// bindings", see Taskfile.yml).

func (a *App) GetConfig() (c config.Config) {
	a.call("GetConfig", &c)
	return c
}

func (a *App) GetLogs() []string {
	logs := []string{}
	a.call("GetLogs", &logs)
	return logs
}

func (a *App) GetState() (s UIState) {
	a.call("GetState", &s)
	return s
}

func (a *App) ClearLogs() { a.call("ClearLogs", nil) }

// SetLanguage switches the language of the core's messages and tray menu;
// this process follows for the few messages it makes itself.
func (a *App) SetLanguage(code string) error {
	i18n.SetLang(code)
	return a.call("SetLanguage", nil, code)
}

func (a *App) SaveConfig(cfg config.Config) error { return a.call("SaveConfig", nil, cfg) }
func (a *App) Start() error                       { return a.call("Start", nil) }
func (a *App) Stop()                              { a.call("Stop", nil) }
func (a *App) SetAutoStart(on bool) error         { return a.call("SetAutoStart", nil, on) }
func (a *App) SetCloseToTray(on bool) error       { return a.call("SetCloseToTray", nil, on) }
func (a *App) SetNeighbor(edge, name string) error {
	return a.call("SetNeighbor", nil, edge, name)
}
func (a *App) SetSync(text, files bool) error { return a.call("SetSync", nil, text, files) }
func (a *App) SetHotkeys(m map[string]string) error {
	return a.call("SetHotkeys", nil, m)
}

// runUI shows the window and returns when it is closed. in and out connect
// it to the core.
func runUI(in io.Reader, out io.Writer, minimised bool) {
	app := newApp(in, out)
	state := application.WindowStateNormal
	if minimised {
		state = application.WindowStateMinimised
	}
	dist, err := fs.Sub(assets, "frontend/dist")
	if err != nil {
		println("Error:", err.Error())
		return
	}
	app.app = application.New(application.Options{
		Name:     "KMGo",
		Services: []application.Service{application.NewService(app)},
		Assets:   application.AssetOptions{Handler: application.AssetFileServerFS(dist), DisableLogging: true},
		// The browser engine needs a working folder; nothing in it is worth
		// keeping, so it goes to the temporary directory instead of
		// %AppData%. The core removes it once this process is gone: the
		// engine's helper processes hold on to the files until then.
		Windows: application.WindowsOptions{WebviewUserDataPath: webviewDir()},
		// Closing the window ends this process on every platform; whether
		// the program goes on in the tray is the core's business.
		Mac: application.MacOptions{ApplicationShouldTerminateAfterLastWindowClosed: true},
	})
	app.win = app.app.Window.NewWithOptions(application.WebviewWindowOptions{
		Title:            "KMGo",
		Width:            980,
		Height:           760,
		MinWidth:         480,
		MinHeight:        560,
		StartState:       state,
		BackgroundColour: application.NewRGB(17, 20, 26),
		URL:              "/",
	})
	if err := app.app.Run(); err != nil {
		println("Error:", err.Error())
	}
	app.ServiceShutdown() // a failed start never got that far
}

func webviewDir() string { return datadir.Temp("webview") }

// removeWebviewData deletes the browser engine's working folder. The engine
// can't run without one, but nothing in it is worth keeping. Its helper
// processes release the files a moment after the window's process is gone.
func removeWebviewData() {
	dir := webviewDir()
	for range 30 {
		if os.RemoveAll(dir) == nil {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
}
