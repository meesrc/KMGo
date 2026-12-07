//go:build darwin

package autostart

import (
	"encoding/xml"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"KMGo/internal/prelogin"
)

// A per-user LaunchAgent; launchd loads it at the next login.
func agentPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, "Library", "LaunchAgents", "com.kmgo.app.plist"), nil
}

func Enabled() bool {
	p, err := agentPath()
	if err != nil {
		return false
	}
	_, err = os.Stat(p)
	return err == nil
}

// writeEntry registers the launch at login for this user.
func writeEntry() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	p, err := agentPath()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	var path strings.Builder
	xml.EscapeText(&path, []byte(exe))
	plist := `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key>
	<string>com.kmgo.app</string>
	<key>ProgramArguments</key>
	<array>
		<string>` + path.String() + `</string>
		<string>` + Arg + `</string>
	</array>
	<key>RunAtLoad</key>
	<true/>
	<key>ProcessType</key>
	<string>Interactive</string>
</dict>
</plist>
`
	return os.WriteFile(p, []byte(plist), 0o644)
}

func Enable() error {
	if err := writeEntry(); err != nil {
		return err
	}
	return loginScreen()
}

// loginScreen adds the system part: running on the login screen before
// anybody has logged in. It asks for an administrator password.
func loginScreen() error {
	if err := prelogin.Enable(); err != nil {
		return fmt.Errorf("登录后的自启已开启，但未能安装登录界面上的运行: %w", err)
	}
	return nil
}

func Disable() error {
	if err := prelogin.Disable(); err != nil {
		return fmt.Errorf("未能移除登录界面上的运行: %w", err)
	}
	p, err := agentPath()
	if err != nil {
		return err
	}
	if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// Migrate moves an entry made under the old program name to the current one.
func Migrate() {
	p, err := agentPath()
	if err != nil {
		return
	}
	old := filepath.Join(filepath.Dir(p), "com.lanlink.app.plist")
	if _, err := os.Stat(old); err == nil && writeEntry() == nil {
		os.Remove(old)
	}
}
