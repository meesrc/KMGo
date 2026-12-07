//go:build linux

package autostart

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"KMGo/internal/prelogin"
)

// XDG autostart entry, honoured by GNOME, KDE and most other desktops.
func entryPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "autostart", "kmgo.desktop"), nil
}

func Enabled() bool {
	p, err := entryPath()
	if err != nil {
		return false
	}
	_, err = os.Stat(p)
	return err == nil
}

// quote follows the desktop entry Exec rules.
func quote(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "`", "\\`", `$`, `\$`, `%`, `%%`)
	return `"` + r.Replace(s) + `"`
}

// writeEntry registers the launch at login for this user.
func writeEntry() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	p, err := entryPath()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	entry := "[Desktop Entry]\nType=Application\nName=KMGo\nExec=" + quote(exe) + " " + Arg +
		"\nTerminal=false\nX-GNOME-Autostart-enabled=true\n"
	return os.WriteFile(p, []byte(entry), 0o644)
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
	p, err := entryPath()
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
	p, err := entryPath()
	if err != nil {
		return
	}
	old := filepath.Join(filepath.Dir(p), "lanlink.desktop")
	if _, err := os.Stat(old); err == nil && writeEntry() == nil {
		os.Remove(old)
	}
}
