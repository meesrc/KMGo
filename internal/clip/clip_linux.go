//go:build linux

package clip

import (
	"context"
	"errors"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"time"
)

// Copied files travel as a text/uri-list on both X11 and Wayland.
const uriList = "text/uri-list"

func useWayland() bool {
	if os.Getenv("WAYLAND_DISPLAY") == "" {
		return false
	}
	_, err1 := exec.LookPath("wl-paste")
	_, err2 := exec.LookPath("wl-copy")
	return err1 == nil && err2 == nil
}

func run(stdin string, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
		return "", cmd.Run()
	}
	out, err := cmd.Output()
	return string(out), err
}

func readFiles() ([]string, error) {
	var out string
	var err error
	if useWayland() {
		out, err = run("", "wl-paste", "--no-newline", "--type", uriList)
	} else if _, e := exec.LookPath("xclip"); e == nil {
		out, err = run("", "xclip", "-selection", "clipboard", "-o", "-t", uriList)
	} else {
		return nil, errors.New("clip: 文件剪贴板需要安装 xclip 或 wl-clipboard")
	}
	if err != nil {
		return nil, nil // the clipboard doesn't hold files
	}
	var paths []string
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		u, err := url.Parse(line)
		if err != nil || u.Scheme != "file" || u.Path == "" {
			continue
		}
		paths = append(paths, u.Path)
	}
	return paths, nil
}

func writeFiles(paths []string) error {
	if len(paths) == 0 {
		return errors.New("clip: 没有文件")
	}
	var b strings.Builder
	for _, p := range paths {
		b.WriteString((&url.URL{Scheme: "file", Path: p}).String())
		b.WriteString("\r\n")
	}
	if useWayland() {
		_, err := run(b.String(), "wl-copy", "--type", uriList)
		return err
	}
	if _, err := exec.LookPath("xclip"); err != nil {
		return errors.New("clip: 文件剪贴板需要安装 xclip 或 wl-clipboard")
	}
	_, err := run(b.String(), "xclip", "-selection", "clipboard", "-i", "-t", uriList)
	return err
}
