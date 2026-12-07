//go:build darwin

package clip

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"time"
)

// NSPasteboard is reached through osascript (JavaScript for Automation) so the
// clipboard code needs no cgo.

const jxaRead = `ObjC.import('AppKit');
function run() {
  var a = $.NSPasteboard.generalPasteboard.propertyListForType('NSFilenamesPboardType');
  var l = ObjC.deepUnwrap(a);
  return (l && l.join) ? l.join('\n') : '';
}`

const jxaWrite = `ObjC.import('AppKit');
function run(argv) {
  var pb = $.NSPasteboard.generalPasteboard;
  pb.clearContents;
  pb.setPropertyListForType($(argv), 'NSFilenamesPboardType');
}`

func osascript(script string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	argv := append([]string{"-l", "JavaScript", "-e", script}, args...)
	out, err := exec.CommandContext(ctx, "osascript", argv...).Output()
	return string(out), err
}

func readFiles() ([]string, error) {
	out, err := osascript(jxaRead)
	if err != nil {
		return nil, nil
	}
	var paths []string
	for _, line := range strings.Split(out, "\n") {
		if line = strings.TrimSpace(line); strings.HasPrefix(line, "/") {
			paths = append(paths, line)
		}
	}
	return paths, nil
}

func writeFiles(paths []string) error {
	if len(paths) == 0 {
		return errors.New("clip: 没有文件")
	}
	_, err := osascript(jxaWrite, paths...)
	return err
}
