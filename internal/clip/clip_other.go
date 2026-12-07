//go:build !windows && !linux && !darwin

package clip

import "errors"

var errNoFiles = errors.New("clip: 此系统不支持文件剪贴板")

func readFiles() ([]string, error)    { return nil, nil }
func writeFiles(paths []string) error { return errNoFiles }
