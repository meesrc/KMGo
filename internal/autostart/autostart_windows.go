//go:build windows

package autostart

import (
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"syscall"

	"golang.org/x/sys/windows"

	"KMGo/internal/prelogin"
	"golang.org/x/sys/windows/registry"
)

// The system service of package prelogin does it all: it runs the program on
// the login screen while nobody is logged on, and launches it at logon. The
// program requires administrator rights, and the service can start it
// elevated without a UAC prompt.
//
// Earlier versions used the per-user Run registry key or a scheduled task
// with the highest run level instead. Those entries are only removed here.
const (
	runKey   = `Software\Microsoft\Windows\CurrentVersion\Run`
	name     = "KMGo"    // Run value and task name of earlier versions
	oldName  = "LanLink" // and before the rename
	taskHint = "旧版本的开机自启计划任务是在管理员权限下创建的，请以管理员身份运行 KMGo 后再操作"
)

func elevated() bool { return windows.GetCurrentProcessToken().IsElevated() }

func schtasks(args ...string) error {
	cmd := exec.Command("schtasks.exe", args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	// The output is in the console code page; only the result is used.
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("计划任务操作 %s 失败: %v", strings.TrimPrefix(args[0], "/"), err)
	}
	return nil
}

// taskTree is where the task scheduler keeps one key per registered task.
const taskTree = `SOFTWARE\Microsoft\Windows NT\CurrentVersion\Schedule\TaskCache\Tree`

// hasTask reports whether a scheduled task of that name exists. It is asked
// on every start, so the registry is looked at first: running schtasks.exe
// takes a noticeable moment, and is only needed when the key can't be read.
func hasTask(task string) bool {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, taskTree+`\`+task, registry.QUERY_VALUE|registry.WOW64_64KEY)
	if err == nil {
		k.Close()
		return true
	}
	if errors.Is(err, registry.ErrNotExist) {
		return false
	}
	return schtasks("/Query", "/TN", task) == nil
}

func runValue(name string) string {
	k, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.QUERY_VALUE)
	if err != nil {
		return ""
	}
	defer k.Close()
	v, _, _ := k.GetStringValue(name)
	return v
}

func deleteRunValue(name string) error {
	k, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	if err := k.DeleteValue(name); err != nil && !errors.Is(err, registry.ErrNotExist) {
		return err
	}
	return nil
}

// legacy reports whether an entry of an earlier version exists.
func legacy() bool {
	for _, n := range []string{name, oldName} {
		if runValue(n) != "" || hasTask(n) {
			return true
		}
	}
	return false
}

// removeLegacy deletes the entries of earlier versions; together with the
// service they would launch the program twice.
func removeLegacy() error {
	var first error
	for _, n := range []string{name, oldName} {
		err := deleteRunValue(n)
		if err == nil && hasTask(n) {
			if err = schtasks("/Delete", "/TN", n, "/F"); err != nil && !elevated() {
				err = errors.New(taskHint)
			}
		}
		if first == nil {
			first = err
		}
	}
	return first
}

func Enabled() bool { return prelogin.Enabled() || legacy() }

func Enable() error {
	if err := prelogin.Enable(); err != nil {
		return err
	}
	return removeLegacy()
}

func Disable() error {
	err := prelogin.Disable()
	if e := removeLegacy(); err == nil {
		err = e
	}
	return err
}

// Migrate replaces the entry of an earlier version with the service.
func Migrate() {
	if elevated() && legacy() {
		Enable()
	}
}
