package input

// Receiver side of the libei wire protocol ("EI"), enough to read the input
// stream handed out by the InputCapture portal.
//
// Wire format (host byte order): every message is
//   object id uint64 | total length uint32 | opcode uint32 | arguments
// Arguments are 4 byte aligned; strings are a uint32 length (including the
// terminating NUL) followed by the bytes, padded to 4. Requests and events
// are numbered separately, in protocol.xml order.

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"sync"
)

const (
	eiHeaderSize = 16
	eiMaxMessage = 1 << 16

	eiContextReceiver = 1

	// ei_handshake requests / events
	eiReqHandshakeVersion   = 0
	eiReqHandshakeFinish    = 1
	eiReqHandshakeContext   = 2
	eiReqHandshakeName      = 3
	eiReqHandshakeInterface = 4
	eiEvHandshakeVersion    = 0
	eiEvHandshakeConnection = 2

	// ei_connection events
	eiEvConnDisconnected = 0
	eiEvConnSeat         = 1
	eiEvConnPing         = 3

	// ei_pingpong request
	eiReqPingDone = 0

	// ei_seat request / events
	eiReqSeatBind      = 1
	eiEvSeatDestroyed  = 0
	eiEvSeatCapability = 2
	eiEvSeatDone       = 3
	eiEvSeatDevice     = 4

	// ei_device events
	eiEvDeviceDestroyed = 0
	eiEvDeviceInterface = 5

	// input interface events (opcode 0 is always "destroyed")
	eiEvPointerMotion  = 1
	eiEvButton         = 1
	eiEvKey            = 2
	eiEvScroll         = 1
	eiEvScrollDiscrete = 2
)

// Interfaces announced in the handshake, with the version we implement.
var eiInterfaces = []struct {
	name    string
	version uint32
}{
	{"ei_connection", 1}, {"ei_callback", 1}, {"ei_pingpong", 1}, {"ei_seat", 1},
	{"ei_device", 2}, {"ei_pointer", 1}, {"ei_pointer_absolute", 1}, {"ei_scroll", 1},
	{"ei_button", 1}, {"ei_keyboard", 1}, {"ei_touchscreen", 1},
}

// Capabilities we bind on a seat.
var eiWanted = map[string]bool{
	"ei_pointer": true, "ei_pointer_absolute": true, "ei_scroll": true,
	"ei_button": true, "ei_keyboard": true,
}

type eiHandler interface {
	eiMotion(dx, dy float64)
	eiButton(code uint32, down bool)
	eiKey(code uint32, down bool)
	eiScroll(dx, dy float64)       // pixels
	eiScrollDiscrete(dx, dy int32) // 120 per wheel click
}

type eiConn struct {
	c net.Conn
	h eiHandler

	wmu sync.Mutex

	// Reader goroutine only.
	objs      map[uint64]string // object id -> interface name
	seatCaps  map[uint64]uint64
	handshook bool
}

func newEIConn(c net.Conn, h eiHandler) *eiConn {
	return &eiConn{
		c: c, h: h,
		objs:     map[uint64]string{0: "ei_handshake"},
		seatCaps: map[uint64]uint64{},
	}
}

func (e *eiConn) close() { e.c.Close() }

// ---- encoding

type eiBuf struct{ b []byte }

func (w *eiBuf) u32(v uint32) { w.b = binary.NativeEndian.AppendUint32(w.b, v) }
func (w *eiBuf) u64(v uint64) { w.b = binary.NativeEndian.AppendUint64(w.b, v) }
func (w *eiBuf) str(s string) {
	w.u32(uint32(len(s) + 1))
	w.b = append(w.b, s...)
	w.b = append(w.b, 0)
	for len(w.b)%4 != 0 {
		w.b = append(w.b, 0)
	}
}

func (e *eiConn) send(obj uint64, opcode uint32, args func(*eiBuf)) error {
	w := &eiBuf{b: make([]byte, eiHeaderSize, 64)}
	if args != nil {
		args(w)
	}
	binary.NativeEndian.PutUint64(w.b[0:], obj)
	binary.NativeEndian.PutUint32(w.b[8:], uint32(len(w.b)))
	binary.NativeEndian.PutUint32(w.b[12:], opcode)
	e.wmu.Lock()
	defer e.wmu.Unlock()
	_, err := e.c.Write(w.b)
	return err
}

// ---- decoding

var errEIShort = errors.New("ei: truncated message")

type eiArgs struct {
	b   []byte
	err error
}

func (r *eiArgs) u32() uint32 {
	if len(r.b) < 4 {
		r.err = errEIShort
		return 0
	}
	v := binary.NativeEndian.Uint32(r.b)
	r.b = r.b[4:]
	return v
}

func (r *eiArgs) u64() uint64 {
	if len(r.b) < 8 {
		r.err = errEIShort
		return 0
	}
	v := binary.NativeEndian.Uint64(r.b)
	r.b = r.b[8:]
	return v
}

func (r *eiArgs) f32() float64 { return float64(math.Float32frombits(r.u32())) }

func (r *eiArgs) str() string {
	n := int(r.u32())
	padded := (n + 3) &^ 3
	if r.err != nil || padded > len(r.b) {
		r.err = errEIShort
		return ""
	}
	s := r.b[:n]
	r.b = r.b[padded:]
	if n > 0 && s[n-1] == 0 {
		s = s[:n-1]
	}
	return string(s)
}

// run performs the handshake and dispatches events until the connection
// closes. File descriptors sent along (the keymap) are dropped by the kernel
// because we read without ancillary data, which is fine: we forward raw
// evdev key codes.
func (e *eiConn) run() error {
	rd := bufio.NewReaderSize(e.c, 4096)
	hdr := make([]byte, eiHeaderSize)
	for {
		if _, err := io.ReadFull(rd, hdr); err != nil {
			return err
		}
		obj := binary.NativeEndian.Uint64(hdr[0:])
		length := binary.NativeEndian.Uint32(hdr[8:])
		opcode := binary.NativeEndian.Uint32(hdr[12:])
		if length < eiHeaderSize || length > eiMaxMessage {
			return fmt.Errorf("ei: bad message length %d", length)
		}
		body := make([]byte, length-eiHeaderSize)
		if _, err := io.ReadFull(rd, body); err != nil {
			return err
		}
		if err := e.dispatch(obj, opcode, &eiArgs{b: body}); err != nil {
			return err
		}
	}
}

func (e *eiConn) handshake() error {
	const hs = 0
	steps := []func() error{
		func() error { return e.send(hs, eiReqHandshakeVersion, func(w *eiBuf) { w.u32(1) }) },
		func() error { return e.send(hs, eiReqHandshakeContext, func(w *eiBuf) { w.u32(eiContextReceiver) }) },
		func() error { return e.send(hs, eiReqHandshakeName, func(w *eiBuf) { w.str("KMGo") }) },
	}
	for _, f := range steps {
		if err := f(); err != nil {
			return err
		}
	}
	for _, i := range eiInterfaces {
		i := i
		if err := e.send(hs, eiReqHandshakeInterface, func(w *eiBuf) { w.str(i.name); w.u32(i.version) }); err != nil {
			return err
		}
	}
	return e.send(hs, eiReqHandshakeFinish, nil)
}

func (e *eiConn) dispatch(obj uint64, opcode uint32, a *eiArgs) error {
	switch e.objs[obj] {
	case "ei_handshake":
		switch opcode {
		case eiEvHandshakeVersion:
			// The server speaks first; answer with our side of the handshake.
			if !e.handshook {
				e.handshook = true
				return e.handshake()
			}
		case eiEvHandshakeConnection:
			a.u32() // serial
			id := a.u64()
			if a.err != nil {
				return a.err
			}
			delete(e.objs, 0)
			e.objs[id] = "ei_connection"
		}

	case "ei_connection":
		switch opcode {
		case eiEvConnDisconnected:
			a.u32() // last serial
			reason := a.u32()
			return fmt.Errorf("ei: disconnected by the compositor (reason %d): %s", reason, a.str())
		case eiEvConnSeat:
			id := a.u64()
			if a.err != nil {
				return a.err
			}
			e.objs[id] = "ei_seat"
			e.seatCaps[id] = 0
		case eiEvConnPing:
			id := a.u64()
			if a.err != nil {
				return a.err
			}
			return e.send(id, eiReqPingDone, func(w *eiBuf) { w.u64(0) })
		}

	case "ei_seat":
		switch opcode {
		case eiEvSeatDestroyed:
			delete(e.objs, obj)
			delete(e.seatCaps, obj)
		case eiEvSeatCapability:
			mask := a.u64()
			if name := a.str(); a.err == nil && eiWanted[name] {
				e.seatCaps[obj] |= mask
			}
		case eiEvSeatDone:
			caps := e.seatCaps[obj]
			return e.send(obj, eiReqSeatBind, func(w *eiBuf) { w.u64(caps) })
		case eiEvSeatDevice:
			id := a.u64()
			if a.err != nil {
				return a.err
			}
			e.objs[id] = "ei_device"
		}

	case "ei_device":
		switch opcode {
		case eiEvDeviceDestroyed:
			delete(e.objs, obj)
		case eiEvDeviceInterface:
			id := a.u64()
			name := a.str()
			if a.err != nil {
				return a.err
			}
			e.objs[id] = name
		}

	case "ei_pointer":
		switch opcode {
		case 0:
			delete(e.objs, obj)
		case eiEvPointerMotion:
			dx, dy := a.f32(), a.f32()
			if a.err == nil {
				e.h.eiMotion(dx, dy)
			}
		}

	case "ei_button":
		switch opcode {
		case 0:
			delete(e.objs, obj)
		case eiEvButton:
			code, state := a.u32(), a.u32()
			if a.err == nil {
				e.h.eiButton(code, state != 0)
			}
		}

	case "ei_keyboard":
		switch opcode {
		case 0:
			delete(e.objs, obj)
		case eiEvKey:
			code, state := a.u32(), a.u32()
			if a.err == nil {
				e.h.eiKey(code, state != 0)
			}
		}

	case "ei_scroll":
		switch opcode {
		case 0:
			delete(e.objs, obj)
		case eiEvScroll:
			dx, dy := a.f32(), a.f32()
			if a.err == nil {
				e.h.eiScroll(dx, dy)
			}
		case eiEvScrollDiscrete:
			dx, dy := int32(a.u32()), int32(a.u32())
			if a.err == nil {
				e.h.eiScrollDiscrete(dx, dy)
			}
		}

	default:
		// Unknown or uninteresting objects (absolute pointer, touch, ...);
		// only their destruction matters.
		if opcode == 0 {
			delete(e.objs, obj)
		}
	}
	return nil
}
