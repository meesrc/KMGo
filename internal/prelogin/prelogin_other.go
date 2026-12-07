//go:build !windows && !linux && !darwin

package prelogin

import "errors"

const Persistent = false

func Enabled() bool      { return false }
func Enable() error      { return errors.New("此系统不支持登录前运行") }
func Disable() error     { return nil }
func RunService()        {}
func IsSystem() bool     { return false }
func UserLoggedOn() bool { return true }
