//go:build windows

package input

// Injecting into the UAC secure desktop (and the lock screen's) needs a
// process that may switch to it: a normal user session process, even elevated,
// cannot. So injection is relayed to a helper that runs as SYSTEM in the user's
// session and follows the input desktop, the way Synergy/TeamViewer do it.
//
//   - relayInjector (this side, the networked client): hosts a per-session
//     named pipe and forwards each MoveTo/Button/Wheel/Key to the helper. When
//     no helper is connected (e.g. the auto-start service is not installed) it
//     falls back to injecting locally, which works everywhere but the secure
//     desktop.
//   - RunInjectHelper (the SYSTEM side, started by package prelogin as
//     "--inject"): connects to that pipe, and on a dedicated thread that keeps
//     itself attached to whatever desktop currently receives input, injects
//     what it reads. When the secure desktop comes up the thread follows it, so
//     the mouse keeps working on the UAC prompt.

import (
	"encoding/binary"
	"fmt"
	"runtime"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	procOpenInputDesktop      = user32.NewProc("OpenInputDesktop")
	procSetThreadDesktop      = user32.NewProc("SetThreadDesktop")
	procCloseDesktop          = user32.NewProc("CloseDesktop")
	procGetUserObjectInfo     = user32.NewProc("GetUserObjectInformationW")
	procSetNamedPipeHandleS   = kernel32.NewProc("SetNamedPipeHandleState")
	procGetNamedPipeServerPID = kernel32.NewProc("GetNamedPipeServerProcessId")
)

const (
	genericAll = 0x10000000
	uoiName    = 2

	pipeAccessDuplex   = 0x00000003
	pipeTypeMessage    = 0x00000004
	pipeReadmodeMsg    = 0x00000002
	pipeWait           = 0x00000000
	pipeInBufferSize   = 4096
	pipeOutBufferSize  = 4096
	pipeDefaultTimeout = 0

	// Only SYSTEM (the helper) and the local Administrators group (the client,
	// which always runs elevated) may touch the relay pipe.
	pipeSDDL = "D:(A;;GA;;;SY)(A;;GA;;;BA)"

	// Relay opcodes. Each is one pipe message.
	opMove   = 1 // int32 x, int32 y
	opButton = 2 // uint8 button, uint8 down
	opWheel  = 3 // int32 dx, int32 dy
	opKey    = 4 // uint16 hid, uint8 down
)

// injectPipeName is the relay pipe for a session; client and helper share a
// session, so the id is the rendezvous.
func injectPipeName(session uint32) string {
	return fmt.Sprintf(`\\.\pipe\KMGo-inject-%d`, session)
}

func currentSession() uint32 {
	var sid uint32
	windows.ProcessIdToSessionId(windows.GetCurrentProcessId(), &sid)
	return sid
}

// ---------------------------------------------------------------- client side

type relayInjector struct {
	local   winInjector
	name    string // of the pipe
	sddl    string
	stopped chan struct{}
	stop    windows.Handle // event: Close() was called
	broken  windows.Handle // event: a write failed, the connection is to be dropped

	mu        sync.Mutex     // also serializes the writes
	h         windows.Handle // the live pipe instance, 0 when none
	connected bool
	closed    bool
	wov       windows.Overlapped // of the write in progress
}

// newRelayInjector returns an injector that forwards to the SYSTEM helper when
// one is connected and injects locally otherwise.
func newRelayInjector() *relayInjector {
	return newRelayInjectorAt(injectPipeName(currentSession()), pipeSDDL)
}

func newRelayInjectorAt(name, sddl string) *relayInjector {
	r := &relayInjector{local: newLocalInjector(), name: name, sddl: sddl, stopped: make(chan struct{})}
	r.stop, _ = windows.CreateEvent(nil, 1, 0, nil)
	r.broken, _ = windows.CreateEvent(nil, 1, 0, nil)
	r.wov.HEvent, _ = windows.CreateEvent(nil, 1, 0, nil)
	go r.serve()
	return r
}

func (r *relayInjector) Bounds() Rect { return r.local.Bounds() }

func (r *relayInjector) MoveTo(x, y int) {
	var b [9]byte
	b[0] = opMove
	binary.LittleEndian.PutUint32(b[1:], uint32(int32(x)))
	binary.LittleEndian.PutUint32(b[5:], uint32(int32(y)))
	if !r.send(b[:]) {
		r.local.MoveTo(x, y)
	}
}

func (r *relayInjector) Button(btn Button, down bool) {
	b := [3]byte{opButton, byte(btn), b2u(down)}
	if !r.send(b[:]) {
		r.local.Button(btn, down)
	}
}

func (r *relayInjector) Wheel(dx, dy int) {
	var b [9]byte
	b[0] = opWheel
	binary.LittleEndian.PutUint32(b[1:], uint32(int32(dx)))
	binary.LittleEndian.PutUint32(b[5:], uint32(int32(dy)))
	if !r.send(b[:]) {
		r.local.Wheel(dx, dy)
	}
}

func (r *relayInjector) Key(hid uint16, down bool) {
	var b [4]byte
	b[0] = opKey
	binary.LittleEndian.PutUint16(b[1:], hid)
	b[3] = b2u(down)
	if !r.send(b[:]) {
		r.local.Key(hid, down)
	}
}

func b2u(b bool) byte {
	if b {
		return 1
	}
	return 0
}

// sendTimeout bounds a write to the helper. The caller is the loop that
// reads the network: a helper that stopped reading must not stall it, or the
// server sees the client go silent.
const sendTimeout = 250 * time.Millisecond

// send hands msg to the helper and reports whether it did. The pipe is used
// with overlapped I/O: on a synchronous handle Windows runs one operation at
// a time, and the write would wait for ever behind the read in serve() that
// watches for the helper going away.
func (r *relayInjector) send(msg []byte) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.connected {
		return false
	}
	windows.ResetEvent(r.wov.HEvent)
	r.wov.Offset, r.wov.OffsetHigh = 0, 0
	var n uint32
	err := windows.WriteFile(r.h, msg, &n, &r.wov)
	if err == windows.ERROR_IO_PENDING {
		if ev, _ := windows.WaitForSingleObject(r.wov.HEvent, uint32(sendTimeout/time.Millisecond)); ev != windows.WAIT_OBJECT_0 {
			windows.CancelIoEx(r.h, &r.wov)
		}
		err = windows.GetOverlappedResult(r.h, &r.wov, &n, true)
	}
	if err != nil {
		r.connected = false
		windows.SetEvent(r.broken) // serve() drops the connection and waits for the next
		return false
	}
	return true
}

func (r *relayInjector) Close() error {
	r.mu.Lock()
	already := r.closed
	r.closed = true
	r.connected = false
	r.mu.Unlock()
	if already {
		return nil
	}
	windows.SetEvent(r.stop)
	<-r.stopped
	windows.CloseHandle(r.stop)
	windows.CloseHandle(r.broken)
	windows.CloseHandle(r.wov.HEvent)
	return nil
}

func (r *relayInjector) isDone() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.closed
}

// serve hosts the pipe: one connection at a time, re-armed after the helper
// goes away. A pending read detects the helper disconnecting.
func (r *relayInjector) serve() {
	defer close(r.stopped)
	var ov windows.Overlapped
	ov.HEvent, _ = windows.CreateEvent(nil, 1, 0, nil)
	defer windows.CloseHandle(ov.HEvent)
	// pending waits for the operation on ov; false when it failed or the
	// connection is to be given up.
	pending := func(h windows.Handle, err error) bool {
		if err == windows.ERROR_IO_PENDING {
			ev, _ := windows.WaitForMultipleObjects([]windows.Handle{ov.HEvent, r.stop, r.broken}, false, windows.INFINITE)
			if ev != windows.WAIT_OBJECT_0 {
				windows.CancelIoEx(h, &ov)
			}
			var n uint32
			err = windows.GetOverlappedResult(h, &ov, &n, true)
			if ev != windows.WAIT_OBJECT_0 {
				return false
			}
		}
		return err == nil
	}
	for !r.isDone() {
		h, err := createRelayPipe(r.name, r.sddl)
		if err != nil {
			if ev, _ := windows.WaitForSingleObject(r.stop, 1000); ev == windows.WAIT_OBJECT_0 {
				return
			}
			continue
		}
		windows.ResetEvent(r.broken)
		windows.ResetEvent(ov.HEvent)
		err = windows.ConnectNamedPipe(h, &ov)
		if err == windows.ERROR_PIPE_CONNECTED || pending(h, err) {
			r.mu.Lock()
			r.h, r.connected = h, !r.closed
			r.mu.Unlock()
			var b [8]byte
			for { // the helper sends nothing: this ends when it goes away
				windows.ResetEvent(ov.HEvent)
				var n uint32
				if !pending(h, windows.ReadFile(h, b[:], &n, &ov)) {
					break
				}
			}
		}
		r.release(h)
	}
}

// release drops the connection and closes the pipe instance. Taking the
// lock waits for a write in progress to finish.
func (r *relayInjector) release(h windows.Handle) {
	r.mu.Lock()
	r.h, r.connected = 0, false
	r.mu.Unlock()
	windows.DisconnectNamedPipe(h)
	windows.CloseHandle(h)
}

func createRelayPipe(pipe, sddl string) (windows.Handle, error) {
	name, err := windows.UTF16PtrFromString(pipe)
	if err != nil {
		return 0, err
	}
	sd, err := windows.SecurityDescriptorFromString(sddl)
	if err != nil {
		return 0, err
	}
	sa := windows.SecurityAttributes{SecurityDescriptor: sd}
	sa.Length = uint32(unsafe.Sizeof(sa))
	return windows.CreateNamedPipe(name, pipeAccessDuplex|windows.FILE_FLAG_OVERLAPPED,
		pipeTypeMessage|pipeReadmodeMsg|pipeWait, 1,
		pipeOutBufferSize, pipeInBufferSize, pipeDefaultTimeout, &sa)
}

// ---------------------------------------------------------------- helper side

// RunInjectHelper is the "--inject" role: a SYSTEM process in the user's
// session that relays the client's input onto whatever desktop is active,
// including the UAC secure desktop. It returns only if the session ends. log
// takes the lines of its diary.
func RunInjectHelper(log func(string)) {
	logf := func(format string, args ...any) {
		log(time.Now().Format("2006-01-02 15:04:05") + "  " + fmt.Sprintf(format, args...))
	}
	tuneProcess()
	name, err := windows.UTF16PtrFromString(injectPipeName(currentSession()))
	if err != nil {
		return
	}
	logf("注入助手已启动（会话 %d）", currentSession())
	refused := false
	for {
		h, err := windows.CreateFile(name,
			windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil,
			windows.OPEN_EXISTING, 0, 0)
		if err != nil {
			time.Sleep(time.Second) // the client may not be up yet
			continue
		}
		if !pipeServerElevated(h) {
			windows.CloseHandle(h)
			if !refused {
				refused = true
				logf("拒绝了一条不是由管理员权限程序提供的管道")
			}
			time.Sleep(time.Second)
			continue
		}
		refused = false
		mode := uint32(pipeReadmodeMsg)
		procSetNamedPipeHandleS.Call(uintptr(h), uintptr(unsafe.Pointer(&mode)), 0, 0)
		logf("已连接到 KMGo 客户端")
		onNewThread(func() { injectFromPipe(h, logf) })
		logf("与 KMGo 客户端的连接已结束")
		windows.CloseHandle(h)
	}
}

// onNewThread runs f on an operating system thread of its own, one that has
// done nothing else, and waits for it. A thread can only be moved to another
// desktop while it owns no window, and the main thread does own some: the
// libraries that the program is linked with create them at start (COM's, for
// one). On it, following the input desktop fails with "resource in use".
func onNewThread(f func()) {
	done := make(chan struct{})
	go func() {
		defer close(done)
		runtime.LockOSThread() // never unlocked: the thread ends with the goroutine
		f()
	}()
	<-done
}

// pipeServerElevated reports whether the process that offers the pipe has
// administrator rights, as the client always has. The name of a pipe is not
// protected: any program in the session could offer one first, and what the
// helper is told to type reaches the secure desktop with SYSTEM's reach.
func pipeServerElevated(h windows.Handle) bool {
	var pid uint32
	if r, _, _ := procGetNamedPipeServerPID.Call(uintptr(h), uintptr(unsafe.Pointer(&pid))); r == 0 {
		return false
	}
	p, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return false
	}
	defer windows.CloseHandle(p)
	var tok windows.Token
	if windows.OpenProcessToken(p, windows.TOKEN_QUERY, &tok) != nil {
		return false
	}
	defer tok.Close()
	return tok.IsElevated()
}

// injectFromPipe reads relay messages and injects them, keeping its thread on
// the input desktop. It runs until the pipe breaks. One thread does
// everything, SetThreadDesktop and SendInput must share it: see onNewThread.
func injectFromPipe(h windows.Handle, logf func(string, ...any)) {
	f := follower{logf: logf}
	defer f.close()
	var inj winInjector
	buf := make([]byte, 32)
	for {
		var n uint32
		if err := windows.ReadFile(h, buf, &n, nil); err != nil || n == 0 {
			return
		}
		f.follow() // land on the input desktop before injecting
		dispatch(inj, buf[:n])
	}
}

// follower keeps the calling thread on the desktop that receives the input.
type follower struct {
	logf    func(string, ...any)
	cur     uintptr // the desktop the thread is attached to, 0 when none
	name    string
	lastErr string
}

func (f *follower) follow() {
	d, _, err := procOpenInputDesktop.Call(0, 0, genericAll)
	if d == 0 {
		f.fail("无法打开当前的输入桌面: %v", err) // keep whatever we had
		return
	}
	name := desktopName(d)
	if name == f.name {
		procCloseDesktop.Call(d)
		return
	}
	if r, _, err := procSetThreadDesktop.Call(d); r == 0 {
		procCloseDesktop.Call(d)
		f.fail("无法切换到桌面 %s: %v", name, err)
		return
	}
	if f.cur != 0 {
		procCloseDesktop.Call(f.cur)
	}
	f.cur, f.name, f.lastErr = d, name, ""
	f.logf("已切换到桌面 %s", name)
}

// fail logs an error unless it repeats the previous one: follow runs for
// every event.
func (f *follower) fail(format string, args ...any) {
	if msg := fmt.Sprintf(format, args...); msg != f.lastErr {
		f.lastErr = msg
		f.logf("%s", msg)
	}
}

func (f *follower) close() {
	if f.cur != 0 {
		procCloseDesktop.Call(f.cur)
	}
}

func dispatch(inj winInjector, msg []byte) {
	switch msg[0] {
	case opMove:
		if len(msg) >= 9 {
			x := int32(binary.LittleEndian.Uint32(msg[1:]))
			y := int32(binary.LittleEndian.Uint32(msg[5:]))
			inj.MoveTo(int(x), int(y))
		}
	case opButton:
		if len(msg) >= 3 {
			inj.Button(Button(msg[1]), msg[2] != 0)
		}
	case opWheel:
		if len(msg) >= 9 {
			dx := int32(binary.LittleEndian.Uint32(msg[1:]))
			dy := int32(binary.LittleEndian.Uint32(msg[5:]))
			inj.Wheel(int(dx), int(dy))
		}
	case opKey:
		if len(msg) >= 4 {
			inj.Key(binary.LittleEndian.Uint16(msg[1:]), msg[3] != 0)
		}
	}
}

func desktopName(h uintptr) string {
	var buf [256]uint16
	var need uint32
	procGetUserObjectInfo.Call(h, uoiName, uintptr(unsafe.Pointer(&buf[0])),
		uintptr(len(buf)*2), uintptr(unsafe.Pointer(&need)))
	return windows.UTF16ToString(buf[:])
}
