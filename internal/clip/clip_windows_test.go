//go:build windows

package clip

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// Touches the real clipboard, so it only runs on request:
//
//	KMGO_CLIP_TEST=1 go test ./internal/clip/
func TestFilesRoundTrip(t *testing.T) {
	if os.Getenv("KMGO_CLIP_TEST") == "" {
		t.Skip("set KMGO_CLIP_TEST=1 to run (overwrites the clipboard)")
	}
	c := System()
	oldText, _ := c.Read()
	oldFiles, _ := c.ReadFiles()
	defer func() {
		if len(oldFiles) > 0 {
			c.WriteFiles(oldFiles)
		} else if oldText != "" {
			c.Write(oldText)
		}
	}()

	dir := t.TempDir()
	want := []string{filepath.Join(dir, "a.txt"), filepath.Join(dir, "中文 名.txt"), filepath.Join(dir, "sub")}
	os.WriteFile(want[0], []byte("a"), 0o644)
	os.WriteFile(want[1], []byte("b"), 0o644)
	os.Mkdir(want[2], 0o755)

	if err := c.WriteFiles(want); err != nil {
		t.Fatal(err)
	}
	got, err := c.ReadFiles()
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q want %q", got, want)
	}

	// Text replaces the files.
	if err := c.Write("plain"); err != nil {
		t.Fatal(err)
	}
	if got, _ := c.ReadFiles(); len(got) != 0 {
		t.Fatalf("files still on the clipboard after writing text: %q", got)
	}
}
