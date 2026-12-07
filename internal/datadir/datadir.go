// Package datadir locates the folder that holds everything the program
// keeps, such as the settings. It lives next to the executable. Throwaway
// data (received files, browser cache) goes below Temp instead.
package datadir

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Dir returns the "data" folder beside the program. For a macOS bundle that
// is beside KMGo.app, not inside it.
func Dir() string {
	exe, err := os.Executable()
	if err != nil {
		return "data"
	}
	if real, err := filepath.EvalSymlinks(exe); err == nil {
		exe = real
	}
	dir := filepath.Dir(exe)
	if i := strings.Index(dir, ".app/Contents/MacOS"); i >= 0 {
		dir = filepath.Dir(dir[:i+len(".app")])
	}
	return filepath.Join(dir, "data")
}

// Path joins elem below Dir.
func Path(elem ...string) string {
	return filepath.Join(append([]string{Dir()}, elem...)...)
}

// Temp joins elem below the program's folder in the system temporary
// directory, for things not worth keeping. The uid keeps users apart where
// that directory is shared (it is -1 on Windows, whose one is per user).
func Temp(elem ...string) string {
	name := "KMGo"
	if uid := os.Getuid(); uid >= 0 {
		name += "-" + strconv.Itoa(uid)
	}
	return filepath.Join(append([]string{os.TempDir(), name}, elem...)...)
}

// Ensure creates the folder.
func Ensure() error { return os.MkdirAll(Dir(), 0o700) }
