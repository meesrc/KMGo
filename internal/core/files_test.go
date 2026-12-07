package core

import (
	"bytes"
	"crypto/rand"
	"os"
	"path/filepath"
	"testing"
	"time"

	"KMGo/internal/input"
	"KMGo/internal/proto"
)

func mustWrite(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func sameFile(t *testing.T, path string, want []byte) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("%s: content differs (%d vs %d bytes)", path, len(got), len(want))
	}
}

// enter moves onto the client, back moves the cursor home again.
func enter(t *testing.T, r *rig) {
	t.Helper()
	r.cap.events <- input.Event{Kind: input.EvMove, X: 0, Y: 540}
	waitFor(t, "grab", r.cap.grabbed)
}

func back(t *testing.T, r *rig) {
	t.Helper()
	r.cap.events <- input.Event{Kind: input.EvMotion, X: 10, Grabbed: true}
	waitFor(t, "ungrab", func() bool { return !r.cap.grabbed() })
}

func TestFileTransferBothWays(t *testing.T) {
	r := newRig(t, "secret", "secret")
	waitFor(t, "client to connect", func() bool { return len(r.srv.State().Clients) == 1 })

	// Server side: one large file (several chunks), an empty one and a folder.
	src := t.TempDir()
	big := make([]byte, 3*fileChunk+123)
	rand.Read(big)
	mustWrite(t, filepath.Join(src, "big.bin"), big)
	mustWrite(t, filepath.Join(src, "empty.txt"), nil)
	mustWrite(t, filepath.Join(src, "dir", "sub", "名字.txt"), []byte("你好"))
	if err := os.MkdirAll(filepath.Join(src, "dir", "hollow"), 0o755); err != nil {
		t.Fatal(err)
	}
	r.srvClip.WriteFiles([]string{filepath.Join(src, "big.bin"), filepath.Join(src, "empty.txt"), filepath.Join(src, "dir")})

	enter(t, r)
	waitFor(t, "files on client clipboard", func() bool { f, _ := r.cliClip.ReadFiles(); return len(f) == 3 })
	got, _ := r.cliClip.ReadFiles()
	if filepath.Base(got[0]) != "big.bin" || filepath.Base(got[1]) != "empty.txt" || filepath.Base(got[2]) != "dir" {
		t.Fatalf("unexpected paths %v", got)
	}
	sameFile(t, got[0], big)
	sameFile(t, got[1], nil)
	sameFile(t, filepath.Join(got[2], "sub", "名字.txt"), []byte("你好"))
	if fi, err := os.Stat(filepath.Join(got[2], "hollow")); err != nil || !fi.IsDir() {
		t.Fatalf("empty directory not recreated: %v", err)
	}

	// Going back must not echo the received files to the server.
	back(t, r)
	time.Sleep(200 * time.Millisecond)
	if f, _ := r.srvClip.ReadFiles(); len(f) != 3 || filepath.Dir(f[0]) != src {
		t.Fatalf("server clipboard was overwritten: %v", f)
	}

	// Client side: copy a file there, it arrives when the cursor comes home.
	csrc := t.TempDir()
	mustWrite(t, filepath.Join(csrc, "reply.txt"), []byte("from client"))
	enter(t, r)
	waitFor(t, "client active", func() bool { return r.cli.State().Active })
	r.cliClip.WriteFiles([]string{filepath.Join(csrc, "reply.txt")})
	back(t, r)
	waitFor(t, "file on server clipboard", func() bool {
		f, _ := r.srvClip.ReadFiles()
		return len(f) == 1 && filepath.Base(f[0]) == "reply.txt"
	})
	f, _ := r.srvClip.ReadFiles()
	sameFile(t, f[0], []byte("from client"))
}

func TestSyncOptionsOff(t *testing.T) {
	r := newRig(t, "secret", "secret")
	waitFor(t, "client to connect", func() bool { return len(r.srv.State().Clients) == 1 })
	r.srv.SetSync(false, false)
	waitFor(t, "options applied", func() bool { st := r.srv.State(); return !st.SyncText && !st.SyncFiles })

	src := t.TempDir()
	mustWrite(t, filepath.Join(src, "a.txt"), []byte("a"))
	r.srvClip.WriteFiles([]string{filepath.Join(src, "a.txt")})
	r.srvClip.Write("server text")
	enter(t, r)
	waitFor(t, "client active", func() bool { return r.cli.State().Active })
	r.cliClip.Write("client text")
	back(t, r)
	time.Sleep(200 * time.Millisecond)
	if f, _ := r.cliClip.ReadFiles(); len(f) != 0 {
		t.Fatalf("files were sent although disabled: %v", f)
	}
	if s, _ := r.srvClip.Read(); s != "server text" {
		t.Fatalf("text was synced although disabled: %q", s)
	}

	// Text only: the text goes over, the files still don't.
	r.srv.SetSync(true, false)
	waitFor(t, "options applied", func() bool { return r.srv.State().SyncText })
	r.srvClip.WriteFiles(nil)
	enter(t, r)
	waitFor(t, "text on client", func() bool { s, _ := r.cliClip.Read(); return s == "server text" })
}

func TestReceiverRejectsUnsafePaths(t *testing.T) {
	for _, rel := range []string{"../evil.txt", "a/../../evil.txt", "/abs.txt", `..\evil.txt`, "C:/x.txt", ""} {
		base := t.TempDir()
		r := &fileReceiver{base: filepath.Join(base, "in"), logf: t.Logf}
		r.handle(&proto.Msg{Type: proto.TFileStart, X: 1, Size: 1})
		r.handle(&proto.Msg{Type: proto.TFileEntry, Text: rel, Size: 1})
		r.handle(&proto.Msg{Type: proto.TFileData, Data: []byte("x")})
		if paths := r.handle(&proto.Msg{Type: proto.TFileEnd, Down: true}); paths != nil {
			t.Errorf("%q: transfer accepted: %v", rel, paths)
		}
		if _, err := os.Stat(filepath.Join(base, "evil.txt")); err == nil {
			t.Errorf("%q: file escaped the receive directory", rel)
		}
		if left, _ := os.ReadDir(filepath.Join(base, "in")); len(left) != 0 {
			t.Errorf("%q: partial transfer not cleaned up", rel)
		}
	}
}

func TestReceiverEnforcesSizes(t *testing.T) {
	newRx := func() *fileReceiver { return &fileReceiver{base: t.TempDir(), logf: t.Logf} }

	r := newRx() // more data than declared
	r.handle(&proto.Msg{Type: proto.TFileStart, X: 1, Size: 2})
	r.handle(&proto.Msg{Type: proto.TFileEntry, Text: "a", Size: 2})
	r.handle(&proto.Msg{Type: proto.TFileData, Data: []byte("abc")})
	if r.handle(&proto.Msg{Type: proto.TFileEnd, Down: true}) != nil {
		t.Error("oversized data accepted")
	}

	r = newRx() // file bigger than the announced total
	r.handle(&proto.Msg{Type: proto.TFileStart, X: 1, Size: 2})
	r.handle(&proto.Msg{Type: proto.TFileEntry, Text: "a", Size: 3})
	if r.handle(&proto.Msg{Type: proto.TFileEnd, Down: true}) != nil {
		t.Error("entry larger than total accepted")
	}

	r = newRx() // over the global limit
	r.handle(&proto.Msg{Type: proto.TFileStart, X: 1, Size: maxFileTotal + 1})
	r.handle(&proto.Msg{Type: proto.TFileEntry, Text: "a", Size: 0})
	if r.handle(&proto.Msg{Type: proto.TFileEnd, Down: true}) != nil {
		t.Error("transfer over the limit accepted")
	}

	r = newRx() // truncated file
	r.handle(&proto.Msg{Type: proto.TFileStart, X: 1, Size: 2})
	r.handle(&proto.Msg{Type: proto.TFileEntry, Text: "a", Size: 2})
	r.handle(&proto.Msg{Type: proto.TFileData, Data: []byte("a")})
	if r.handle(&proto.Msg{Type: proto.TFileEnd, Down: true}) != nil {
		t.Error("truncated transfer accepted")
	}

	r = newRx() // sender aborted
	r.handle(&proto.Msg{Type: proto.TFileStart, X: 1, Size: 0})
	r.handle(&proto.Msg{Type: proto.TFileEntry, Text: "a", Size: 0})
	if r.handle(&proto.Msg{Type: proto.TFileEnd, Down: false}) != nil {
		t.Error("aborted transfer accepted")
	}
}

func TestScanLimit(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "huge.bin")
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(maxFileTotal + 1); err != nil { // sparse
		f.Close()
		t.Skip("cannot create a sparse file:", err)
	}
	f.Close()
	if _, _, err := scanFiles([]string{p}); err == nil {
		t.Fatal("expected the size limit to apply")
	}
}

func TestReceiverPrunesAcrossConnections(t *testing.T) {
	base := t.TempDir()
	recv := func() string { // one connection, one complete transfer
		r := &fileReceiver{base: base, logf: t.Logf}
		r.handle(&proto.Msg{Type: proto.TFileStart, X: 1, Size: 1})
		r.handle(&proto.Msg{Type: proto.TFileEntry, Text: "a.txt", Size: 1})
		r.handle(&proto.Msg{Type: proto.TFileData, Data: []byte("x")})
		paths := r.handle(&proto.Msg{Type: proto.TFileEnd, Down: true})
		if len(paths) != 1 {
			t.Fatalf("transfer failed: %v", paths)
		}
		return paths[0]
	}
	first := recv()
	// A transfer that is still running elsewhere must survive the pruning.
	busy := &fileReceiver{base: base, logf: t.Logf}
	busy.handle(&proto.Msg{Type: proto.TFileStart, X: 1, Size: 1})
	busy.handle(&proto.Msg{Type: proto.TFileEntry, Text: "b.txt", Size: 1})
	second := recv()
	if _, err := os.Stat(first); err == nil {
		t.Error("the older transfer was not removed")
	}
	if _, err := os.Stat(second); err != nil {
		t.Error("the newest transfer is gone")
	}
	busy.handle(&proto.Msg{Type: proto.TFileData, Data: []byte("y")})
	if paths := busy.handle(&proto.Msg{Type: proto.TFileEnd, Down: true}); len(paths) != 1 {
		t.Error("the running transfer was broken by the pruning")
	}
	if left, _ := os.ReadDir(base); len(left) != 1 {
		t.Errorf("%d receive directories left, want 1", len(left))
	}
}

func TestPathLimits(t *testing.T) {
	deep := "d"
	for i := 0; i < maxRelDepth; i++ {
		deep += "/a"
	}
	if validRel(deep) {
		t.Error("over-deep path accepted")
	}
	long := make([]byte, maxRelLen+1)
	for i := range long {
		long[i] = 'a'
	}
	if validRel(string(long)) {
		t.Error("over-long path accepted")
	}
	if !validRel("dir/sub/文件.txt") {
		t.Error("ordinary path rejected")
	}
}
