//go:build linux

package prelogin

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/godbus/dbus/v5"
)

// Linux: a systemd system service runs the worker as root from boot on. The
// worker injects through the kernel (uinput), which works on any display
// manager, and stays idle while a user is logged on at the seat: then the
// user's own instance (XDG autostart) is in charge.
const (
	// Persistent: the worker stays alive across logons and logoffs.
	Persistent = true

	unitName = "kmgo-prelogin.service"
	unitPath = "/etc/systemd/system/" + unitName
)

func Enabled() bool {
	_, err := os.Stat(unitPath)
	return err == nil
}

// asRoot runs a shell script as root, asking for the password through
// polkit when necessary.
func asRoot(script string, args ...string) error {
	argv := append([]string{"sh", "-c", script, "sh"}, args...)
	if os.Geteuid() != 0 {
		argv = append([]string{"pkexec"}, argv...)
	}
	out, err := exec.Command(argv[0], argv[1:]...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%v: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// quote follows the systemd rules for a command line.
func quote(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `"`, `\"`, `%`, `%%`, `$`, `$$`)
	return `"` + r.Replace(s) + `"`
}

func Enable() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if real, err := filepath.EvalSymlinks(exe); err == nil {
		exe = real
	}
	unit := "[Unit]\nDescription=KMGo on the login screen\nAfter=systemd-logind.service\n\n" +
		"[Service]\nExecStart=" + quote(exe) + " " + WorkerArg + "\nRestart=on-failure\nRestartSec=3\n\n" +
		"[Install]\nWantedBy=multi-user.target\n"
	f, err := os.CreateTemp("", "kmgo-*.service")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.WriteString(unit)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return asRoot(`install -m 644 "$1" `+unitPath+` && systemctl daemon-reload && systemctl enable `+unitName+
		` && systemctl restart `+unitName, f.Name())
}

func Disable() error {
	if !Enabled() {
		return nil
	}
	return asRoot(`systemctl disable --now ` + unitName + `; rm -f ` + unitPath + ` && systemctl daemon-reload`)
}

// RunService is not used: systemd starts the worker directly.
func RunService() {}

func IsSystem() bool { return os.Geteuid() == 0 }

// UserLoggedOn asks logind whether a user (not the greeter) has a session on
// a seat. Remote logins such as SSH have no seat and don't count.
func UserLoggedOn() bool {
	conn, err := dbus.SystemBus()
	if err != nil {
		return false
	}
	const login1 = "org.freedesktop.login1"
	var sessions []struct {
		ID   string
		UID  uint32
		User string
		Seat string
		Path dbus.ObjectPath
	}
	if conn.Object(login1, "/org/freedesktop/login1").Call(login1+".Manager.ListSessions", 0).Store(&sessions) != nil {
		return false
	}
	for _, s := range sessions {
		if s.Seat == "" {
			continue
		}
		obj := conn.Object(login1, s.Path)
		class, err1 := obj.GetProperty(login1 + ".Session.Class")
		state, err2 := obj.GetProperty(login1 + ".Session.State")
		if err1 == nil && err2 == nil && class.Value() == "user" && state.Value() != "closing" {
			return true
		}
	}
	return false
}
