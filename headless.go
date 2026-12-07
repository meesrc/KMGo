package main

import (
	"os"
	"time"

	"KMGo/internal/config"
	"KMGo/internal/core"
	"KMGo/internal/prelogin"
)

// runHeadless is the login screen worker: the configured mode without a
// window, while no user is logged on. The system starts it as root/SYSTEM
// (see package prelogin).
func runHeadless() {
	if !prelogin.IsSystem() {
		return // only meaningful when started by the system
	}
	a := &Core{done: make(chan struct{}), headless: true, sink: prelogin.FileLog("prelogin")}
	for {
		for prelogin.UserLoggedOn() { // persistent workers idle here
			time.Sleep(time.Second)
		}
		a.cfg = config.Load() // the user may have changed it since
		a.logf("无人登录，在登录界面上运行（%s 模式）", a.cfg.Mode)
		running := false
		for i := 0; !prelogin.UserLoggedOn(); i++ {
			if !running && i%10 == 0 { // a failed start is retried every 3 seconds
				running = a.Start() == nil
			}
			time.Sleep(300 * time.Millisecond)
		}
		a.logf("用户已登录，停止")
		a.Stop()
		os.RemoveAll(core.RecvDir())
		if !prelogin.Persistent {
			return
		}
	}
}
