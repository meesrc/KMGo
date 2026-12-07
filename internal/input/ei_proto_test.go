package input

import (
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"net"
	"reflect"
	"testing"
	"time"
)

type eiRecorder struct{ got chan string }

func (r *eiRecorder) eiMotion(dx, dy float64)       { r.got <- fmt.Sprintf("motion %.2f %.2f", dx, dy) }
func (r *eiRecorder) eiButton(code uint32, d bool)  { r.got <- fmt.Sprintf("button %#x %v", code, d) }
func (r *eiRecorder) eiKey(code uint32, d bool)     { r.got <- fmt.Sprintf("key %d %v", code, d) }
func (r *eiRecorder) eiScroll(dx, dy float64)       { r.got <- fmt.Sprintf("scroll %.2f %.2f", dx, dy) }
func (r *eiRecorder) eiScrollDiscrete(dx, dy int32) { r.got <- fmt.Sprintf("discrete %d %d", dx, dy) }

type eiMsg struct {
	obj    uint64
	opcode uint32
	body   []byte
}

func readEIMsg(t *testing.T, c net.Conn) eiMsg {
	t.Helper()
	c.SetReadDeadline(time.Now().Add(5 * time.Second))
	hdr := make([]byte, eiHeaderSize)
	if _, err := io.ReadFull(c, hdr); err != nil {
		t.Fatalf("read header: %v", err)
	}
	n := binary.NativeEndian.Uint32(hdr[8:])
	if n < eiHeaderSize || n%4 != 0 {
		t.Fatalf("bad length %d", n)
	}
	body := make([]byte, n-eiHeaderSize)
	if _, err := io.ReadFull(c, body); err != nil {
		t.Fatalf("read body: %v", err)
	}
	return eiMsg{binary.NativeEndian.Uint64(hdr), binary.NativeEndian.Uint32(hdr[12:]), body}
}

// The fake compositor reuses the encoder of the code under test; the layout
// that encoder produces is checked byte for byte in TestEIEncoding.
func writeEIMsg(t *testing.T, c net.Conn, obj uint64, opcode uint32, args func(*eiBuf)) {
	t.Helper()
	e := &eiConn{c: c}
	if err := e.send(obj, opcode, args); err != nil {
		t.Fatalf("write: %v", err)
	}
}

func TestEIEncoding(t *testing.T) {
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	go (&eiConn{c: a}).send(0x1122334455667788, 4, func(w *eiBuf) { w.str("ei_seat"); w.u32(7) })
	raw := make([]byte, 32)
	b.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, err := io.ReadFull(b, raw); err != nil {
		t.Fatal(err)
	}
	ne := binary.NativeEndian
	want := []byte{}
	want = ne.AppendUint64(want, 0x1122334455667788) // object id
	want = ne.AppendUint32(want, 32)                 // total length
	want = ne.AppendUint32(want, 4)                  // opcode
	want = ne.AppendUint32(want, 8)                  // string length incl. NUL
	want = append(want, "ei_seat\x00"...)            // already 4 byte aligned
	want = ne.AppendUint32(want, 7)
	if !reflect.DeepEqual(raw, want) {
		t.Fatalf("encoding mismatch:\n got %x\nwant %x", raw, want)
	}

	// String padding: "ab" is length 3 (with NUL) plus one pad byte.
	w := &eiBuf{}
	w.str("ab")
	if len(w.b) != 8 || ne.Uint32(w.b) != 3 || string(w.b[4:]) != "ab\x00\x00" {
		t.Fatalf("string padding: %x", w.b)
	}
	r := &eiArgs{b: w.b}
	if s := r.str(); s != "ab" || r.err != nil || len(r.b) != 0 {
		t.Fatalf("string decode: %q err=%v rest=%d", s, r.err, len(r.b))
	}
	if (&eiArgs{b: []byte{1, 2}}).u32(); false {
		t.Fatal("unreachable")
	}
	short := &eiArgs{b: []byte{9, 0, 0, 0, 'a'}}
	if short.str(); short.err == nil {
		t.Fatal("truncated string must be an error")
	}
}

func TestEISession(t *testing.T) {
	client, server := net.Pipe()
	defer server.Close()
	rec := &eiRecorder{got: make(chan string, 16)}
	ei := newEIConn(client, rec)
	done := make(chan error, 1)
	go func() { done <- ei.run() }()

	// The compositor speaks first.
	writeEIMsg(t, server, 0, eiEvHandshakeVersion, func(w *eiBuf) { w.u32(1) })

	// Client handshake: version, context type, name, interfaces..., finish.
	if m := readEIMsg(t, server); m.obj != 0 || m.opcode != eiReqHandshakeVersion {
		t.Fatalf("expected handshake_version, got %+v", m)
	}
	if m := readEIMsg(t, server); m.opcode != eiReqHandshakeContext || binary.NativeEndian.Uint32(m.body) != eiContextReceiver {
		t.Fatalf("expected receiver context, got %+v", m)
	}
	if m := readEIMsg(t, server); m.opcode != eiReqHandshakeName {
		t.Fatalf("expected name, got %+v", m)
	}
	seen := map[string]bool{}
	for {
		m := readEIMsg(t, server)
		if m.opcode == eiReqHandshakeFinish {
			break
		}
		if m.opcode != eiReqHandshakeInterface {
			t.Fatalf("unexpected handshake request %+v", m)
		}
		seen[(&eiArgs{b: m.body}).str()] = true
	}
	for _, name := range []string{"ei_connection", "ei_seat", "ei_device", "ei_pointer", "ei_button", "ei_keyboard", "ei_scroll"} {
		if !seen[name] {
			t.Errorf("interface %s not announced", name)
		}
	}

	const (
		conn uint64 = 0xff00000000000001 + iota
		seat
		dev
		ptr
		btn
		kbd
		scr
		ping
	)
	writeEIMsg(t, server, 0, eiEvHandshakeConnection, func(w *eiBuf) { w.u32(1); w.u64(conn); w.u32(1) })

	// A ping must be answered on the new object.
	writeEIMsg(t, server, conn, eiEvConnPing, func(w *eiBuf) { w.u64(ping); w.u32(1) })
	if m := readEIMsg(t, server); m.obj != ping || m.opcode != eiReqPingDone {
		t.Fatalf("expected pong, got %+v", m)
	}

	// Seat with capabilities: the client binds exactly the ones it wants.
	writeEIMsg(t, server, conn, eiEvConnSeat, func(w *eiBuf) { w.u64(seat); w.u32(1) })
	caps := []struct {
		mask uint64
		name string
	}{{1, "ei_pointer"}, {2, "ei_keyboard"}, {4, "ei_button"}, {8, "ei_scroll"}, {16, "ei_touchscreen"}}
	for _, c := range caps {
		writeEIMsg(t, server, seat, eiEvSeatCapability, func(w *eiBuf) { w.u64(c.mask); w.str(c.name) })
	}
	writeEIMsg(t, server, seat, eiEvSeatDone, nil)
	if m := readEIMsg(t, server); m.obj != seat || m.opcode != eiReqSeatBind || binary.NativeEndian.Uint64(m.body) != 15 {
		t.Fatalf("expected bind(15), got %+v", m)
	}

	// Device with sub-interfaces, then input.
	writeEIMsg(t, server, seat, eiEvSeatDevice, func(w *eiBuf) { w.u64(dev); w.u32(2) })
	for _, sub := range []struct {
		id   uint64
		name string
	}{{ptr, "ei_pointer"}, {btn, "ei_button"}, {kbd, "ei_keyboard"}, {scr, "ei_scroll"}} {
		writeEIMsg(t, server, dev, eiEvDeviceInterface, func(w *eiBuf) { w.u64(sub.id); w.str(sub.name); w.u32(1) })
	}
	f32 := math.Float32bits
	writeEIMsg(t, server, ptr, eiEvPointerMotion, func(w *eiBuf) { w.u32(f32(1.5)); w.u32(f32(-2.25)) })
	writeEIMsg(t, server, btn, eiEvButton, func(w *eiBuf) { w.u32(0x110); w.u32(1) })
	writeEIMsg(t, server, kbd, eiEvKey, func(w *eiBuf) { w.u32(30); w.u32(1) })
	writeEIMsg(t, server, kbd, eiEvKey, func(w *eiBuf) { w.u32(30); w.u32(0) })
	writeEIMsg(t, server, scr, eiEvScrollDiscrete, func(w *eiBuf) { w.u32(0); w.u32(0xFFFFFF88) }) // y = -120
	writeEIMsg(t, server, scr, eiEvScroll, func(w *eiBuf) { w.u32(f32(0)); w.u32(f32(15)) })

	want := []string{
		"motion 1.50 -2.25",
		"button 0x110 true",
		"key 30 true",
		"key 30 false",
		"discrete 0 -120",
		"scroll 0.00 15.00",
	}
	for _, w := range want {
		select {
		case got := <-rec.got:
			if got != w {
				t.Fatalf("got %q want %q", got, w)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("timeout waiting for %q", w)
		}
	}

	// A disconnect ends run() with an error.
	writeEIMsg(t, server, conn, eiEvConnDisconnected, func(w *eiBuf) { w.u32(0); w.u32(1); w.str("bye") })
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("run returned nil after disconnect")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("run did not return after disconnect")
	}
}
