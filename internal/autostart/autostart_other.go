//go:build !windows && !linux && !darwin

package autostart

import "errors"

func Enabled() bool  { return false }
func Enable() error  { return errors.New("此系统不支持开机自启") }
func Disable() error { return nil }
func Migrate()       {}
