package main

import (
	"io"
	"strings"
	"testing"
	"time"

	"KMGo/internal/config"
)

// The window's proxy and the core, joined by in-memory pipes the way the two
// processes are joined by the window's standard streams.
func TestWindowCallsCore(t *testing.T) {
	c := &Core{cfg: config.Normalized(config.Config{Name: "probe", Password: "secret12"}), done: make(chan struct{})}
	toUI, coreOut := io.Pipe()
	coreIn, fromUI := io.Pipe()
	c.ui = c.attachUI(coreIn, coreOut, nil)
	app := newApp(toUI, fromUI)
	events := make(chan ipcMsg, 16)
	go readIPC(app.in, func(m ipcMsg) {
		if m.Event == "" {
			app.deliver(m)
		} else {
			events <- m
		}
	})

	if cfg := app.GetConfig(); cfg.Name != "probe" || cfg.Password != "secret12" || cfg.Port != config.DefaultPort {
		t.Fatalf("GetConfig = %+v", cfg)
	}
	if st := app.GetState(); st.Running || st.Mode != "server" {
		t.Fatalf("GetState = %+v", st)
	}
	if logs := app.GetLogs(); logs == nil || len(logs) != 0 {
		t.Fatalf("GetLogs = %#v", logs)
	}
	// An error keeps its text on the way to the frontend.
	if err := app.SetNeighbor("nowhere", "x"); err == nil || !strings.Contains(err.Error(), "无效的方向") {
		t.Fatalf("SetNeighbor error = %v", err)
	}
	if err := app.call("NoSuchMethod", nil); err == nil {
		t.Fatal("unknown method accepted")
	}
	// Stray output on the stream is skipped, even in front of a message.
	go fromUI.Write([]byte("some library printing\nnoise without newline "))
	if cfg := app.GetConfig(); cfg.Name != "probe" {
		t.Fatalf("GetConfig after noise = %+v", cfg)
	}

	// Log lines reach the window as events.
	c.logf("hello %d", 7)
	select {
	case m := <-events:
		if m.Event != "log" || !strings.Contains(string(m.Result), "hello 7") {
			t.Fatalf("event = %+v", m)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no log event")
	}

	// The window going away ends the program when there is no tray to stay in.
	fromUI.Close()
	select {
	case <-c.done:
	case <-time.After(2 * time.Second):
		t.Fatal("core kept running without window or tray")
	}
	if err := app.call("GetConfig", nil); err == nil {
		t.Fatal("call succeeded after the connection closed")
	}
}
