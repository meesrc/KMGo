//go:build windows

package clip

import (
	"encoding/binary"
	"errors"
	"runtime"
	"syscall"
	"time"
	"unsafe"
)

const (
	cfHDROP       = 15
	gmemMoveable  = 0x0002
	dropFilesSize = 20 // DROPFILES: pFiles, pt.x, pt.y, fNC, fWide
)

var (
	user32   = syscall.NewLazyDLL("user32.dll")
	kernel32 = syscall.NewLazyDLL("kernel32.dll")
	shell32  = syscall.NewLazyDLL("shell32.dll")

	procOpenClipboard     = user32.NewProc("OpenClipboard")
	procCloseClipboard    = user32.NewProc("CloseClipboard")
	procEmptyClipboard    = user32.NewProc("EmptyClipboard")
	procGetClipboardData  = user32.NewProc("GetClipboardData")
	procSetClipboardData  = user32.NewProc("SetClipboardData")
	procIsFormatAvailable = user32.NewProc("IsClipboardFormatAvailable")
	procRegisterFormat    = user32.NewProc("RegisterClipboardFormatW")
	procGlobalAlloc       = kernel32.NewProc("GlobalAlloc")
	procGlobalFree        = kernel32.NewProc("GlobalFree")
	procGlobalLock        = kernel32.NewProc("GlobalLock")
	procGlobalUnlock      = kernel32.NewProc("GlobalUnlock")
	procMoveMemory        = kernel32.NewProc("RtlMoveMemory")
	procDragQueryFile     = shell32.NewProc("DragQueryFileW")
)

// openClipboard retries: another program may hold the clipboard briefly.
func openClipboard() error {
	deadline := time.Now().Add(time.Second)
	for {
		if r, _, _ := procOpenClipboard.Call(0); r != 0 {
			return nil
		}
		if time.Now().After(deadline) {
			return errors.New("clip: 剪贴板被其他程序占用")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func readFiles() ([]string, error) {
	if r, _, _ := procIsFormatAvailable.Call(cfHDROP); r == 0 {
		return nil, nil
	}
	// The clipboard is owned by the thread that opened it.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := openClipboard(); err != nil {
		return nil, err
	}
	defer procCloseClipboard.Call()
	h, _, _ := procGetClipboardData.Call(cfHDROP)
	if h == 0 {
		return nil, nil
	}
	n, _, _ := procDragQueryFile.Call(h, 0xFFFFFFFF, 0, 0)
	var out []string
	for i := uintptr(0); i < n; i++ {
		l, _, _ := procDragQueryFile.Call(h, i, 0, 0)
		if l == 0 {
			continue
		}
		buf := make([]uint16, l+1)
		procDragQueryFile.Call(h, i, uintptr(unsafe.Pointer(&buf[0])), l+1)
		out = append(out, syscall.UTF16ToString(buf))
	}
	return out, nil
}

// globalFrom copies data into a movable global memory block.
func globalFrom(data []byte) (uintptr, error) {
	h, _, err := procGlobalAlloc.Call(gmemMoveable, uintptr(len(data)))
	if h == 0 {
		return 0, err
	}
	p, _, err := procGlobalLock.Call(h)
	if p == 0 {
		procGlobalFree.Call(h)
		return 0, err
	}
	procMoveMemory.Call(p, uintptr(unsafe.Pointer(&data[0])), uintptr(len(data)))
	procGlobalUnlock.Call(h)
	return h, nil
}

func writeFiles(paths []string) error {
	if len(paths) == 0 {
		return errors.New("clip: 没有文件")
	}
	// DROPFILES header followed by a double-NUL terminated UTF-16 list.
	data := make([]byte, dropFilesSize)
	binary.LittleEndian.PutUint32(data[0:], dropFilesSize) // pFiles
	binary.LittleEndian.PutUint32(data[16:], 1)            // fWide
	for _, p := range paths {
		u, err := syscall.UTF16FromString(p)
		if err != nil {
			return err
		}
		for _, c := range u { // includes the terminating NUL
			data = binary.LittleEndian.AppendUint16(data, c)
		}
	}
	data = append(data, 0, 0)

	hDrop, err := globalFrom(data)
	if err != nil {
		return err
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := openClipboard(); err != nil {
		procGlobalFree.Call(hDrop)
		return err
	}
	defer procCloseClipboard.Call()
	procEmptyClipboard.Call()
	if r, _, err := procSetClipboardData.Call(cfHDROP, hDrop); r == 0 {
		procGlobalFree.Call(hDrop)
		return err
	}
	// Tell Explorer this is a copy, not a cut. Best effort.
	name, _ := syscall.UTF16PtrFromString("Preferred DropEffect")
	if fmtID, _, _ := procRegisterFormat.Call(uintptr(unsafe.Pointer(name))); fmtID != 0 {
		if h, err := globalFrom([]byte{1, 0, 0, 0}); err == nil { // DROPEFFECT_COPY
			if r, _, _ := procSetClipboardData.Call(fmtID, h); r == 0 {
				procGlobalFree.Call(h)
			}
		}
	}
	return nil
}
