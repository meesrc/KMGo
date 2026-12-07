package core

// File clipboard transfer. Copied files are streamed to the other side when
// the cursor switches screens, stored in a temporary directory there and put
// on its clipboard, so a normal paste works.

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"KMGo/internal/datadir"
	"KMGo/internal/proto"
)

const (
	fileChunk      = 64 << 10
	maxFileTotal   = 1 << 30 // per copy
	maxFileEntries = 20000
	maxRelLen      = 1024 // bytes of one relative path
	maxRelDepth    = 32   // path components
	// A chunk may wait for the receiver's disk; input messages keep the
	// short writeTimeout.
	fileWriteTimeout = 10 * time.Second
)

// RecvDir is where received files are stored. It is in the system temporary
// directory: they are only a staging copy for the clipboard.
func RecvDir() string { return datadir.Temp("file") }

func humanSize(n uint64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.2f GB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d B", n)
}

// filesSig identifies a clipboard file list so the same copy isn't sent
// twice and received files aren't echoed back.
func filesSig(paths []string) string {
	var b strings.Builder
	for _, p := range paths {
		b.WriteString(p)
		if fi, err := os.Lstat(p); err == nil {
			fmt.Fprintf(&b, "|%d|%d", fi.Size(), fi.ModTime().UnixNano())
		}
		b.WriteByte('\n')
	}
	return b.String()
}

type fileEntry struct {
	abs, rel string // rel is slash separated, rooted at the copied item's name
	size     uint64
	dir      bool
}

// validRel reports whether a received relative path is safe to create below
// the receive directory.
func validRel(rel string) bool {
	// The length and depth limits bound what a single entry can create:
	// every missing parent directory is made along the way.
	return len(rel) <= maxRelLen && strings.Count(rel, "/") < maxRelDepth &&
		!strings.ContainsAny(rel, "\\:\x00") && filepath.IsLocal(filepath.FromSlash(rel))
}

// Receive directories with a transfer in progress, across all connections.
var (
	recvMu     sync.Mutex
	recvActive = map[string]bool{}
)

func setRecvActive(dir string, on bool) {
	recvMu.Lock()
	defer recvMu.Unlock()
	if on {
		recvActive[dir] = true
	} else {
		delete(recvActive, dir)
	}
}

// pruneRecv removes every finished transfer below base except keep. Only the
// newest one can still be on the clipboard.
func pruneRecv(base, keep string) {
	entries, err := os.ReadDir(base)
	if err != nil {
		return
	}
	recvMu.Lock()
	defer recvMu.Unlock()
	for _, e := range entries {
		if dir := filepath.Join(base, e.Name()); dir != keep && !recvActive[dir] {
			os.RemoveAll(dir)
		}
	}
}

// scanFiles expands the copied items into the list of entries to send.
// Symlinks and special files are skipped.
func scanFiles(paths []string) ([]fileEntry, uint64, error) {
	var entries []fileEntry
	var total uint64
	names := map[string]bool{}
	add := func(e fileEntry) error {
		if !validRel(e.rel) {
			return nil // too deep or too long for the receiver: leave it out
		}
		entries = append(entries, e)
		total += e.size
		if len(entries) > maxFileEntries {
			return fmt.Errorf("文件数量超过上限 %d", maxFileEntries)
		}
		if total > maxFileTotal {
			return fmt.Errorf("总大小超过上限 %s", humanSize(maxFileTotal))
		}
		return nil
	}
	for _, p := range paths {
		fi, err := os.Lstat(p)
		if err != nil {
			continue
		}
		name := filepath.Base(p)
		if !validRel(name) {
			continue
		}
		for i := 2; names[strings.ToLower(name)]; i++ { // same name from two folders
			ext := filepath.Ext(filepath.Base(p))
			name = fmt.Sprintf("%s (%d)%s", strings.TrimSuffix(filepath.Base(p), ext), i, ext)
		}
		names[strings.ToLower(name)] = true
		switch {
		case fi.Mode().IsRegular():
			if err := add(fileEntry{abs: p, rel: name, size: uint64(fi.Size())}); err != nil {
				return nil, 0, err
			}
		case fi.IsDir():
			err := filepath.WalkDir(p, func(path string, d fs.DirEntry, err error) error {
				if err != nil {
					return nil // unreadable: skip
				}
				sub, err := filepath.Rel(p, path)
				if err != nil {
					return nil
				}
				rel := name
				if sub != "." {
					rel = name + "/" + filepath.ToSlash(sub)
				}
				if d.IsDir() {
					return add(fileEntry{abs: path, rel: rel, dir: true})
				}
				if !d.Type().IsRegular() {
					return nil
				}
				info, err := d.Info()
				if err != nil {
					return nil
				}
				return add(fileEntry{abs: path, rel: rel, size: uint64(info.Size())})
			})
			if err != nil {
				return nil, 0, err
			}
		}
	}
	return entries, total, nil
}

// sendFiles streams the entries. A failure after the start is reported to
// the receiver so it discards the partial transfer.
func sendFiles(entries []fileEntry, total uint64, send func(*proto.Msg) error) (err error) {
	if err := send(&proto.Msg{Type: proto.TFileStart, X: int32(len(entries)), Size: total}); err != nil {
		return err
	}
	defer func() {
		if err != nil {
			send(&proto.Msg{Type: proto.TFileEnd, Down: false})
		}
	}()
	buf := make([]byte, fileChunk)
	for _, e := range entries {
		if err := send(&proto.Msg{Type: proto.TFileEntry, Text: e.rel, Size: e.size, Down: e.dir}); err != nil {
			return err
		}
		if e.dir || e.size == 0 {
			continue
		}
		if err := sendFile(e, buf, send); err != nil {
			return err
		}
	}
	return send(&proto.Msg{Type: proto.TFileEnd, Down: true})
}

func sendFile(e fileEntry, buf []byte, send func(*proto.Msg) error) error {
	f, err := os.Open(e.abs)
	if err != nil {
		return err
	}
	defer f.Close()
	left := e.size
	for left > 0 {
		n, err := f.Read(buf[:min(left, uint64(len(buf)))])
		if n > 0 {
			if err := send(&proto.Msg{Type: proto.TFileData, Data: buf[:n]}); err != nil {
				return err
			}
			left -= uint64(n)
		}
		if err != nil && left > 0 {
			if err == io.EOF {
				return fmt.Errorf("%s 在发送过程中变小了", e.rel)
			}
			return err
		}
	}
	return nil
}

// pushFiles scans and sends the copied files; it blocks until done. It
// returns false when the transfer failed on the way and is worth retrying;
// files that can't be sent at all (over the limits) count as done.
func pushFiles(paths []string, to string, send func(*proto.Msg) error, logf func(string, ...any)) bool {
	entries, total, err := scanFiles(paths)
	if err != nil {
		logf("未发送复制的文件: %v", err)
		return true
	}
	if len(entries) == 0 {
		return true
	}
	logf("正在发送 %d 个文件/文件夹 (%s) 到 %s ...", len(entries), humanSize(total), to)
	start := time.Now()
	if err := sendFiles(entries, total, send); err != nil {
		logf("发送文件失败: %v", err)
		return false
	}
	logf("文件发送完成，用时 %s", time.Since(start).Round(100*time.Millisecond))
	return true
}

// fileReceiver rebuilds one incoming transfer at a time. It is used from a
// single goroutine (the connection's read loop).
type fileReceiver struct {
	base string // parent of the per-transfer directories
	from string
	logf func(string, ...any)

	dir     string
	f       *os.File
	left    uint64 // bytes still expected for f
	total   uint64
	got     uint64
	entries int
	seen    int
	tops    []string
	topSet  map[string]bool
	active  bool
	failed  bool
	start   time.Time
}

func (r *fileReceiver) fail(err error) {
	if r.failed {
		return
	}
	r.failed = true
	r.logf("接收文件失败: %v", err)
	r.discard()
}

func (r *fileReceiver) discard() {
	if r.f != nil {
		r.f.Close()
		r.f = nil
	}
	if r.dir != "" {
		os.RemoveAll(r.dir)
		setRecvActive(r.dir, false)
		r.dir = ""
	}
}

// abort drops a transfer in progress (disconnect, or the option was turned
// off). Completed transfers stay: the clipboard may still use the last one.
func (r *fileReceiver) abort() {
	if r.active {
		r.discard()
		r.active = false
	}
}

// handle processes one file message. It returns the received top-level paths
// when a transfer has completed.
func (r *fileReceiver) handle(m *proto.Msg) []string {
	switch m.Type {
	case proto.TFileStart:
		r.abort()
		r.active, r.failed = true, false
		r.total, r.got, r.left = m.Size, 0, 0
		r.entries, r.seen = int(m.X), 0
		r.tops, r.topSet = nil, map[string]bool{}
		r.start = time.Now()
		if m.X < 0 || m.X > maxFileEntries || m.Size > maxFileTotal {
			r.fail(fmt.Errorf("对方发送的内容超过上限 (%d 项, %s)", m.X, humanSize(m.Size)))
			return nil
		}
		if err := os.MkdirAll(r.base, 0o700); err != nil {
			r.fail(err)
			return nil
		}
		dir, err := os.MkdirTemp(r.base, "recv-")
		if err != nil {
			r.fail(err)
			return nil
		}
		r.dir = dir
		setRecvActive(dir, true)
		r.logf("正在接收来自 %s 的 %d 个文件/文件夹 (%s) ...", r.from, r.entries, humanSize(r.total))
	case proto.TFileEntry:
		if !r.active || r.failed {
			return nil
		}
		if err := r.entry(m); err != nil {
			r.fail(err)
		}
	case proto.TFileData:
		if !r.active || r.failed {
			return nil
		}
		if r.f == nil || uint64(len(m.Data)) > r.left {
			r.fail(errors.New("数据与声明的大小不符"))
			return nil
		}
		if _, err := r.f.Write(m.Data); err != nil {
			r.fail(err)
			return nil
		}
		r.left -= uint64(len(m.Data))
		r.got += uint64(len(m.Data))
		if r.left == 0 {
			if err := r.f.Close(); err != nil {
				r.f = nil
				r.fail(err)
				return nil
			}
			r.f = nil
		}
	case proto.TFileEnd:
		if !r.active {
			return nil
		}
		r.active = false
		if r.failed {
			return nil
		}
		if !m.Down || r.left > 0 || len(r.tops) == 0 {
			r.logf("文件传输被对方中止")
			r.discard()
			return nil
		}
		paths := make([]string, len(r.tops))
		for i, t := range r.tops {
			paths[i] = filepath.Join(r.dir, t)
		}
		setRecvActive(r.dir, false)
		pruneRecv(r.base, r.dir)
		r.dir = ""
		r.logf("文件接收完成 (%s，用时 %s)，可以粘贴了", humanSize(r.got), time.Since(r.start).Round(100*time.Millisecond))
		return paths
	}
	return nil
}

func (r *fileReceiver) entry(m *proto.Msg) error {
	if r.left > 0 {
		return errors.New("上一个文件不完整")
	}
	if r.seen++; r.seen > r.entries {
		return errors.New("文件数量与声明不符")
	}
	if !validRel(m.Text) {
		return fmt.Errorf("不安全的路径 %q", m.Text)
	}
	top, _, _ := strings.Cut(m.Text, "/")
	if !r.topSet[top] {
		r.topSet[top] = true
		r.tops = append(r.tops, top)
	}
	path := filepath.Join(r.dir, filepath.FromSlash(m.Text))
	if m.Down {
		return os.MkdirAll(path, 0o755)
	}
	if m.Size > r.total-r.got {
		return errors.New("数据与声明的大小不符")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	if m.Size == 0 {
		return f.Close()
	}
	r.f, r.left = f, m.Size
	return nil
}
