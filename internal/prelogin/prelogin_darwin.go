//go:build darwin

package prelogin

import (
	"encoding/xml"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
)

// macOS: a system-wide LaunchAgent limited to the LoginWindow session.
// launchd runs it as root while the login window is on screen, the only
// context from which input can be posted to that window.
const (
	// Persistent: launchd decides when the worker runs; it only goes idle
	// should it still be alive while a user is on the console.
	Persistent = true

	agentPath = "/Library/LaunchAgents/com.kmgo.prelogin.plist"
)

func Enabled() bool {
	_, err := os.Stat(agentPath)
	return err == nil
}

// asRoot runs a shell command as root, asking for an administrator password
// with the system dialog. cmd must not contain double quotes or backslashes.
func asRoot(cmd string) error {
	if os.Geteuid() == 0 {
		out, err := exec.Command("sh", "-c", cmd).CombinedOutput()
		if err != nil {
			return fmt.Errorf("%v: %s", err, strings.TrimSpace(string(out)))
		}
		return nil
	}
	out, err := exec.Command("osascript", "-e", `do shell script "`+cmd+`" with administrator privileges`).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%v: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func Enable() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	var path strings.Builder
	xml.EscapeText(&path, []byte(exe))
	plist := `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key>
	<string>com.kmgo.prelogin</string>
	<key>ProgramArguments</key>
	<array>
		<string>` + path.String() + `</string>
		<string>` + WorkerArg + `</string>
	</array>
	<key>LimitLoadToSessionType</key>
	<string>LoginWindow</string>
	<key>RunAtLoad</key>
	<true/>
	<key>KeepAlive</key>
	<true/>
</dict>
</plist>
`
	// The temporary name has no characters that need quoting.
	f, err := os.CreateTemp("", "kmgo-*.plist")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.WriteString(plist)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	// launchd picks the agent up the next time the login window appears.
	return asRoot("install -m 644 -o root -g wheel '" + f.Name() + "' " + agentPath)
}

func Disable() error {
	if !Enabled() {
		return nil
	}
	return asRoot("rm -f " + agentPath)
}

// RunService is not used: launchd starts the worker directly.
func RunService() {}

func IsSystem() bool { return os.Geteuid() == 0 }

// UserLoggedOn reports whether a user owns the console; at the login window
// it belongs to root.
func UserLoggedOn() bool {
	fi, err := os.Stat("/dev/console")
	if err != nil {
		return false
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	return ok && st.Uid != 0
}
