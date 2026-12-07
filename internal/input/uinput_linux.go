//go:build linux

package input

// Login screen backend: virtual devices created through /dev/uinput. The
// kernel hands their events to whatever owns the screen, so this works on
// every display manager, X11 or Wayland, where no session exists yet that
// the other backends could talk to. It needs root and can only inject.

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"unsafe"
)

const (
	evSyn, evKey, evRel, evAbs = 0, 1, 2, 3
	relHWheel, relWheel        = 6, 8
	absX, absY                 = 0, 1
	busVirtual                 = 0x06
)

// ioctl numbers of linux/uinput.h for the common architectures (x86, ARM,
// RISC-V); MIPS, PowerPC and SPARC encode the direction differently.
func uiIOW(nr, size uintptr) uintptr { return 1<<30 | size<<16 | 'U'<<8 | nr }

var (
	uiDevCreate  = uintptr('U'<<8 | 1)
	uiDevSetup   = uiIOW(3, unsafe.Sizeof(uinputSetup{}))
	uiAbsSetup   = uiIOW(4, unsafe.Sizeof(uinputAbsSetup{}))
	uiSetEvBit   = uiIOW(100, 4)
	uiSetKeyBit  = uiIOW(101, 4)
	uiSetRelBit  = uiIOW(102, 4)
	uiSetAbsBit  = uiIOW(103, 4)
	errNoUinput  = errors.New("input: 无法使用 /dev/uinput（需要 root 权限和内核的 uinput 模块）")
	errLoginGrab = errors.New("input: Linux 的登录界面上只支持客户端模式")
)

type uinputSetup struct {
	bustype, vendor, product, version uint16
	name                              [80]byte
	ffEffectsMax                      uint32
}

type uinputAbsSetup struct {
	code                                            uint16
	_                                               uint16
	value, minimum, maximum, fuzz, flat, resolution int32
}

type inputEvent struct {
	time      syscall.Timeval
	typ, code uint16
	value     int32
}

func uiIoctl(f *os.File, req, arg uintptr) error {
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, f.Fd(), req, arg); e != 0 {
		return e
	}
	return nil
}

// newUinput creates a virtual device; bits declares what it can send.
func newUinput(name string, product uint16, bits func(f *os.File) error) (*os.File, error) {
	f, err := os.OpenFile("/dev/uinput", os.O_WRONLY, 0)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", errNoUinput, err)
	}
	setup := uinputSetup{bustype: busVirtual, vendor: 0x4B4D, product: product, version: 1}
	copy(setup.name[:79], name)
	err = bits(f)
	if err == nil {
		err = uiIoctl(f, uiDevSetup, uintptr(unsafe.Pointer(&setup)))
	}
	if err != nil {
		f.Close()
		return nil, fmt.Errorf("%w: %v", errNoUinput, err)
	}
	return f, nil
}

// send writes the events followed by a sync report.
func send(f *os.File, evs ...inputEvent) {
	evs = append(evs, inputEvent{typ: evSyn})
	f.Write(unsafe.Slice((*byte)(unsafe.Pointer(&evs[0])), len(evs)*int(unsafe.Sizeof(evs[0]))))
}

// loginScreenSize returns the size of the screen in pixels: KMGO_SCREEN
// (WxH) when set, else the current mode of the first connected display.
func loginScreenSize() (w, h int) {
	if n, _ := fmt.Sscanf(os.Getenv("KMGO_SCREEN"), "%dx%d", &w, &h); n == 2 && w > 1 && h > 1 {
		return w, h
	}
	conns, _ := filepath.Glob("/sys/class/drm/card*-*")
	for _, c := range conns {
		if st, _ := os.ReadFile(filepath.Join(c, "status")); strings.TrimSpace(string(st)) != "connected" {
			continue
		}
		f, err := os.Open(filepath.Join(c, "modes"))
		if err != nil {
			continue
		}
		sc := bufio.NewScanner(f)
		ok := sc.Scan() // the preferred mode comes first
		f.Close()
		if n, _ := fmt.Sscanf(sc.Text(), "%dx%d", &w, &h); ok && n == 2 && w > 1 && h > 1 {
			return w, h
		}
	}
	return 1920, 1080
}

type uinputInjector struct {
	mu             sync.Mutex
	kbd, ptr       *os.File
	w, h           int
	wheelX, wheelY int
}

// NewLoginInjector returns the injector for the login screen.
func NewLoginInjector() (Injector, error) {
	w, h := loginScreenSize()
	kbd, err := newUinput("KMGo keyboard", 1, func(f *os.File) error {
		if err := uiIoctl(f, uiSetEvBit, evKey); err != nil {
			return err
		}
		for _, code := range hidToEvdev {
			if err := uiIoctl(f, uiSetKeyBit, uintptr(code)); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	// An absolute pointer with mouse buttons, like the tablet of a virtual
	// machine: the position can be set directly, no acceleration applies.
	ptr, err := newUinput("KMGo pointer", 2, func(f *os.File) error {
		for _, b := range [][2]uintptr{
			{uiSetEvBit, evKey}, {uiSetEvBit, evRel}, {uiSetEvBit, evAbs},
			{uiSetKeyBit, evBtnLeft}, {uiSetKeyBit, evBtnRight}, {uiSetKeyBit, evBtnMiddle},
			{uiSetKeyBit, evBtnSide}, {uiSetKeyBit, evBtnExtra},
			{uiSetRelBit, relWheel}, {uiSetRelBit, relHWheel},
			{uiSetAbsBit, absX}, {uiSetAbsBit, absY},
		} {
			if err := uiIoctl(f, b[0], b[1]); err != nil {
				return err
			}
		}
		return nil
	})
	if err == nil {
		for _, a := range []uinputAbsSetup{{code: absX, maximum: int32(w - 1)}, {code: absY, maximum: int32(h - 1)}} {
			if err = uiIoctl(ptr, uiAbsSetup, uintptr(unsafe.Pointer(&a))); err != nil {
				ptr.Close()
				err = fmt.Errorf("%w: %v", errNoUinput, err)
				break
			}
		}
	}
	if err != nil {
		kbd.Close()
		return nil, err
	}
	for _, f := range []*os.File{kbd, ptr} {
		if err := uiIoctl(f, uiDevCreate, 0); err != nil {
			kbd.Close()
			ptr.Close()
			return nil, fmt.Errorf("%w: %v", errNoUinput, err)
		}
	}
	return &uinputInjector{kbd: kbd, ptr: ptr, w: w, h: h}, nil
}

// NewLoginCapturer: capturing would mean taking the input devices away from
// the display manager and tracking the cursor without it; not implemented.
func NewLoginCapturer() (Capturer, error) { return nil, errLoginGrab }

// Close removes the devices; the kernel releases whatever is still held.
func (i *uinputInjector) Close() error {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.kbd.Close()
	return i.ptr.Close()
}

func (i *uinputInjector) Bounds() Rect { return Rect{0, 0, i.w, i.h} }

func (i *uinputInjector) MoveTo(x, y int) {
	i.mu.Lock()
	defer i.mu.Unlock()
	x, y = max(0, min(x, i.w-1)), max(0, min(y, i.h-1))
	send(i.ptr, inputEvent{typ: evAbs, code: absX, value: int32(x)}, inputEvent{typ: evAbs, code: absY, value: int32(y)})
}

func value(down bool) int32 {
	if down {
		return 1
	}
	return 0
}

func (i *uinputInjector) Button(b Button, down bool) {
	code := buttonToEvdev(b)
	if code == 0 {
		return
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	send(i.ptr, inputEvent{typ: evKey, code: uint16(code), value: value(down)})
}

func (i *uinputInjector) Wheel(dx, dy int) {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.wheelX += dx
	i.wheelY += dy
	nx, ny := i.wheelX/120, i.wheelY/120
	i.wheelX -= nx * 120
	i.wheelY -= ny * 120
	var evs []inputEvent
	if ny != 0 {
		evs = append(evs, inputEvent{typ: evRel, code: relWheel, value: int32(ny)})
	}
	if nx != 0 {
		evs = append(evs, inputEvent{typ: evRel, code: relHWheel, value: int32(nx)})
	}
	if len(evs) > 0 {
		send(i.ptr, evs...)
	}
}

func (i *uinputInjector) Key(hid uint16, down bool) {
	code, ok := hidToEvdev[hid]
	if !ok {
		return
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	send(i.kbd, inputEvent{typ: evKey, code: code, value: value(down)})
}
