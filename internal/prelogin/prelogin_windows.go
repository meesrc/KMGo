//go:build windows

package prelogin

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"

	"KMGo/internal/i18n"
)

// One system service does all the starting on Windows:
//   - while nobody is logged on it runs the windowless worker on the login
//     screen;
//   - at logon it launches the normal program, elevated and without a UAC
//     prompt, in the user's session.
const (
	// Persistent: the worker exits at logon; the service starts a new one.
	Persistent = false

	svcName = "KMGoPreLogin"

	noSession = 0xFFFFFFFF
	// The login screen lives on this desktop; only SYSTEM may use it.
	loginDesktop = `winsta0\Winlogon`
	userDesktop  = `winsta0\Default`
)

// ---------------------------------------------------------------- install

// Enabled reports whether the service is installed. It needs no elevation.
func Enabled() bool {
	scm, err := windows.OpenSCManager(nil, nil, windows.SC_MANAGER_CONNECT)
	if err != nil {
		return false
	}
	defer windows.CloseServiceHandle(scm)
	name, _ := windows.UTF16PtrFromString(svcName)
	h, err := windows.OpenService(scm, name, windows.SERVICE_QUERY_STATUS)
	if err != nil {
		return false
	}
	windows.CloseServiceHandle(h)
	return true
}

func stop(s *mgr.Service) {
	if _, err := s.Control(svc.Stop); err != nil {
		return // not running
	}
	for range 50 {
		if st, err := s.Query(); err != nil || st.State == svc.Stopped {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// Enable installs and starts the service for the executable at its current
// location; an existing one is pointed at this executable.
func Enable() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	m, err := mgr.Connect()
	if err != nil {
		return fmt.Errorf("无法打开服务管理器（需要管理员权限）: %w", err)
	}
	defer m.Disconnect()
	s, err := m.OpenService(svcName)
	if err == nil {
		stop(s) // it may be running an executable from another place
		var c mgr.Config
		if c, err = s.Config(); err == nil {
			c.BinaryPathName = syscall.EscapeArg(exe) + " " + ServiceArg
			c.StartType = mgr.StartAutomatic
			err = s.UpdateConfig(c)
		}
	} else {
		s, err = m.CreateService(svcName, exe, mgr.Config{
			StartType:   mgr.StartAutomatic,
			DisplayName: i18n.Translate("KMGo 自动启动"),
			Description: i18n.Translate("没有用户登录时让 KMGo 在登录界面上运行，登录时启动 KMGo。"),
		}, ServiceArg)
	}
	if s != nil {
		defer s.Close()
	}
	if err != nil {
		return fmt.Errorf("安装服务失败: %w", err)
	}
	if err := s.Start(); err != nil && !errors.Is(err, windows.ERROR_SERVICE_ALREADY_RUNNING) {
		return fmt.Errorf("启动服务失败: %w", err)
	}
	return nil
}

// Disable stops and removes the service.
func Disable() error {
	m, err := mgr.Connect()
	if err != nil {
		return fmt.Errorf("无法打开服务管理器（需要管理员权限）: %w", err)
	}
	defer m.Disconnect()
	s, err := m.OpenService(svcName)
	if err != nil {
		if errors.Is(err, windows.ERROR_SERVICE_DOES_NOT_EXIST) {
			return nil
		}
		return err
	}
	defer s.Close()
	stop(s)
	return s.Delete()
}

// ---------------------------------------------------------------- session

func enablePrivileges(names ...string) {
	var tok windows.Token
	if windows.OpenProcessToken(windows.CurrentProcess(), windows.TOKEN_ADJUST_PRIVILEGES|windows.TOKEN_QUERY, &tok) != nil {
		return
	}
	defer tok.Close()
	for _, n := range names {
		p, _ := windows.UTF16PtrFromString(n)
		var luid windows.LUID
		if windows.LookupPrivilegeValue(nil, p, &luid) != nil {
			continue
		}
		tp := windows.Tokenprivileges{PrivilegeCount: 1}
		tp.Privileges[0] = windows.LUIDAndAttributes{Luid: luid, Attributes: windows.SE_PRIVILEGE_ENABLED}
		windows.AdjustTokenPrivileges(tok, false, &tp, 0, nil, nil)
	}
}

// sessionUser reports whether a user is logged on to the session. A locked
// session still has its user. Only SYSTEM can ask.
func sessionUser(sid uint32) (bool, error) {
	var tok windows.Token
	err := windows.WTSQueryUserToken(sid, &tok)
	if err == nil {
		tok.Close()
		return true, nil
	}
	if errors.Is(err, windows.ERROR_NO_TOKEN) {
		return false, nil
	}
	return false, err
}

// IsSystem reports whether the process runs as the SYSTEM account.
func IsSystem() bool {
	u, err := windows.GetCurrentProcessToken().GetTokenUser()
	return err == nil && u.User.Sid.IsWellKnown(windows.WinLocalSystemSid)
}

// UserLoggedOn reports whether a user is logged on to the session this
// process runs in; the worker leaves when that happens.
func UserLoggedOn() bool {
	enablePrivileges("SeTcbPrivilege")
	var sid uint32
	if windows.ProcessIdToSessionId(windows.GetCurrentProcessId(), &sid) != nil {
		return false
	}
	on, _ := sessionUser(sid)
	return on
}

// spawn starts this executable with arg under the token, on the desktop.
func spawn(tok windows.Token, arg, desktop string, env *uint16) (windows.Handle, error) {
	exe, err := os.Executable()
	if err != nil {
		return 0, err
	}
	cmd, err := windows.UTF16PtrFromString(syscall.EscapeArg(exe) + " " + arg)
	if err != nil {
		return 0, err
	}
	dir, err := windows.UTF16PtrFromString(filepath.Dir(exe))
	if err != nil {
		return 0, err
	}
	desk, _ := windows.UTF16PtrFromString(desktop)
	si := windows.StartupInfo{Desktop: desk}
	si.Cb = uint32(unsafe.Sizeof(si))
	var flags uint32 = windows.CREATE_NO_WINDOW
	if env != nil {
		flags |= windows.CREATE_UNICODE_ENVIRONMENT
	}
	var pi windows.ProcessInformation
	if err := windows.CreateProcessAsUser(tok, nil, cmd, nil, nil, false, flags, env, dir, &si, &pi); err != nil {
		return 0, fmt.Errorf("CreateProcessAsUser: %w", err)
	}
	windows.CloseHandle(pi.Thread)
	return pi.Process, nil
}

// ---------------------------------------------------------------- service

type service struct {
	log func(string)

	proc    windows.Handle // the login screen worker, 0 when none
	sid     uint32         // session the worker runs in
	killAt  time.Time      // when a worker that should be gone is terminated
	retryAt time.Time      // no new worker start attempt before this

	appSid   uint32 // session whose user got the program launched
	appTries int
	appAt    time.Time

	injProc windows.Handle // the SYSTEM injection helper, 0 when none
	injSid  uint32         // session it runs in
	injAt   time.Time      // no new attempt before this

	lastErr string
}

func (s *service) logf(format string, args ...any) {
	s.log(time.Now().Format("2006-01-02 15:04:05") + "  " + fmt.Sprintf(format, args...))
}

// fail logs an error unless it repeats the previous one.
func (s *service) fail(format string, args ...any) {
	if msg := fmt.Sprintf(format, args...); msg != s.lastErr {
		s.lastErr = msg
		s.logf("%s", msg)
	}
}

// RunService is the service's main function; it returns when the service
// stops.
func RunService() {
	s := &service{log: FileLog("prelogin-service"), appSid: noSession}
	if err := svc.Run(svcName, s); err != nil {
		s.logf("服务未能运行: %v", err)
	}
}

func (s *service) Execute(_ []string, req <-chan svc.ChangeRequest, status chan<- svc.Status) (bool, uint32) {
	status <- svc.Status{State: svc.StartPending}
	enablePrivileges("SeTcbPrivilege", "SeAssignPrimaryTokenPrivilege", "SeIncreaseQuotaPrivilege")
	status <- svc.Status{State: svc.Running, Accepts: svc.AcceptStop | svc.AcceptShutdown | svc.AcceptSessionChange}
	s.logf("服务已启动")

	// Session notifications make the reaction to a logon prompt; the ticker
	// covers everything they don't report, such as a worker that died.
	t := time.NewTicker(time.Second)
	defer t.Stop()
	s.sync()
	for {
		select {
		case c := <-req:
			switch c.Cmd {
			case svc.Interrogate:
				status <- c.CurrentStatus
			case svc.Stop, svc.Shutdown:
				status <- svc.Status{State: svc.StopPending}
				s.kill()
				s.killInject()
				s.logf("服务已停止")
				return false, 0
			case svc.SessionChange:
				s.sync()
			}
		case <-t.C:
			s.sync()
		}
	}
}

// sync looks at the console session and does what its state calls for: the
// worker runs exactly while nobody is logged on, and the program is launched
// once for each logon.
func (s *service) sync() {
	if s.proc != 0 {
		if ev, _ := windows.WaitForSingleObject(s.proc, 0); ev == windows.WAIT_OBJECT_0 {
			s.release()
		}
	}
	sid := windows.WTSGetActiveConsoleSessionId()
	known, on := false, false
	if sid != noSession {
		var err error
		if on, err = sessionUser(sid); err != nil {
			s.fail("无法查询会话 %d 的登录状态: %v", sid, err)
		}
		known = err == nil
	}
	s.syncWorker(sid, known && !on)
	s.syncApp(sid, known && on)
	s.syncInject(sid, known && on)
}

func (s *service) syncWorker(sid uint32, want bool) {
	if s.proc != 0 {
		if want && sid == s.sid {
			s.killAt = time.Time{}
			return
		}
		// The worker leaves by itself when a user logs on, releasing held
		// keys on the way; it gets a moment before it is terminated.
		if s.killAt.IsZero() {
			s.killAt = time.Now().Add(3 * time.Second)
		}
		if time.Now().Before(s.killAt) {
			return
		}
		s.kill()
	}
	if !want || time.Now().Before(s.retryAt) {
		return
	}
	if err := s.startWorker(sid); err != nil {
		s.retryAt = time.Now().Add(3 * time.Second)
		s.fail("无法在会话 %d 的登录界面启动 KMGo: %v", sid, err)
		return
	}
	s.lastErr = ""
	s.logf("无人登录，已在会话 %d 的登录界面启动 KMGo", sid)
}

// syncApp launches the program once after a user logged on. A running
// instance ignores the extra launch, so starting the service while a user is
// already there does no harm.
func (s *service) syncApp(sid uint32, on bool) {
	if !on {
		if sid == s.appSid || sid == noSession {
			s.appSid = noSession // logged off: the next logon counts again
		}
		return
	}
	if sid == s.appSid || time.Now().Before(s.appAt) {
		return
	}
	if err := s.startApp(sid); err != nil {
		s.fail("无法为会话 %d 的用户启动 KMGo: %v", sid, err)
		if s.appTries++; s.appTries < 5 {
			s.appAt = time.Now().Add(3 * time.Second)
			return
		}
		s.logf("已放弃为会话 %d 的用户启动 KMGo", sid)
	} else {
		s.lastErr = ""
		s.logf("用户已登录，已在会话 %d 启动 KMGo", sid)
	}
	s.appSid, s.appTries = sid, 0
}

func (s *service) release() {
	windows.CloseHandle(s.proc)
	s.proc, s.killAt = 0, time.Time{}
	s.logf("登录界面上的 KMGo 已退出")
}

func (s *service) kill() {
	if s.proc == 0 {
		return
	}
	windows.TerminateProcess(s.proc, 0)
	windows.WaitForSingleObject(s.proc, 2000)
	s.release()
}

// systemTokenInSession duplicates the service's own SYSTEM token into a
// primary token bound to the given session, ready for CreateProcessAsUser. The
// caller closes it. A service itself lives in session 0, which has no screen
// and no input, so SYSTEM work with a UI or input has to be placed elsewhere.
func systemTokenInSession(sid uint32) (windows.Token, error) {
	var self windows.Token
	if err := windows.OpenProcessToken(windows.CurrentProcess(), windows.TOKEN_DUPLICATE|windows.TOKEN_QUERY, &self); err != nil {
		return 0, fmt.Errorf("OpenProcessToken: %w", err)
	}
	defer self.Close()
	var tok windows.Token
	if err := windows.DuplicateTokenEx(self, windows.TOKEN_ALL_ACCESS, nil, windows.SecurityIdentification, windows.TokenPrimary, &tok); err != nil {
		return 0, fmt.Errorf("DuplicateTokenEx: %w", err)
	}
	if err := windows.SetTokenInformation(tok, windows.TokenSessionId, (*byte)(unsafe.Pointer(&sid)), uint32(unsafe.Sizeof(sid))); err != nil {
		tok.Close()
		return 0, fmt.Errorf("SetTokenInformation: %w", err)
	}
	return tok, nil
}

// startWorker launches the worker as SYSTEM inside the given session, on the
// login screen's desktop.
func (s *service) startWorker(sid uint32) error {
	tok, err := systemTokenInSession(sid)
	if err != nil {
		return err
	}
	defer tok.Close()
	proc, err := spawn(tok, WorkerArg, loginDesktop, nil)
	if err != nil {
		return err
	}
	s.proc, s.sid, s.killAt = proc, sid, time.Time{}
	return nil
}

// syncInject keeps the SYSTEM injection helper running in the logged-on
// session. Being SYSTEM, it can follow the input desktop onto the UAC secure
// desktop and inject there, which the user-session program cannot.
func (s *service) syncInject(sid uint32, want bool) {
	if s.injProc != 0 {
		if ev, _ := windows.WaitForSingleObject(s.injProc, 0); ev == windows.WAIT_OBJECT_0 {
			windows.CloseHandle(s.injProc)
			s.injProc = 0 // died: the block below starts a new one
		}
	}
	if !want || sid == noSession {
		s.killInject()
		return
	}
	if s.injProc != 0 {
		if sid == s.injSid {
			return
		}
		s.killInject() // the active session changed
	}
	if time.Now().Before(s.injAt) {
		return
	}
	if err := s.startInject(sid); err != nil {
		s.injAt = time.Now().Add(3 * time.Second)
		s.fail("无法为会话 %d 启动注入助手: %v", sid, err)
		return
	}
	s.logf("已为会话 %d 启动注入助手（可控制 UAC 等安全桌面）", sid)
}

// startInject launches the injection helper as SYSTEM in the user's session,
// on the normal desktop; the helper itself follows the input desktop.
func (s *service) startInject(sid uint32) error {
	tok, err := systemTokenInSession(sid)
	if err != nil {
		return err
	}
	defer tok.Close()
	proc, err := spawn(tok, InjectArg, userDesktop, nil)
	if err != nil {
		return err
	}
	s.injProc, s.injSid = proc, sid
	return nil
}

func (s *service) killInject() {
	if s.injProc == 0 {
		return
	}
	windows.TerminateProcess(s.injProc, 0)
	windows.WaitForSingleObject(s.injProc, 2000)
	windows.CloseHandle(s.injProc)
	s.injProc = 0
}

// startApp launches the normal program as the logged-on user. The program
// requires administrator rights: for an administrator, the session's token
// is the filtered one and the full token is linked to it, which is what a
// UAC confirmation would hand out.
func (s *service) startApp(sid uint32) error {
	var user windows.Token
	if err := windows.WTSQueryUserToken(sid, &user); err != nil {
		return fmt.Errorf("WTSQueryUserToken: %w", err)
	}
	defer user.Close()
	src := user
	if !user.IsElevated() {
		linked, err := user.GetLinkedToken()
		if err != nil {
			return fmt.Errorf("该用户不是管理员，无法免确认启动: %w", err)
		}
		defer linked.Close()
		src = linked
	}
	var tok windows.Token
	if err := windows.DuplicateTokenEx(src, windows.TOKEN_ALL_ACCESS, nil, windows.SecurityImpersonation, windows.TokenPrimary, &tok); err != nil {
		return fmt.Errorf("DuplicateTokenEx: %w", err)
	}
	defer tok.Close()
	var env *uint16
	if err := windows.CreateEnvironmentBlock(&env, tok, false); err != nil {
		return fmt.Errorf("CreateEnvironmentBlock: %w", err)
	}
	defer windows.DestroyEnvironmentBlock(env)
	proc, err := spawn(tok, AutostartArg, userDesktop, env)
	if err != nil {
		return err
	}
	windows.CloseHandle(proc)
	return nil
}
