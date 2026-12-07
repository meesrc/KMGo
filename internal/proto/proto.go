// Package proto defines the KMGo wire protocol.
//
// Frame: uint32 big-endian length (type byte + payload), type byte, payload.
// The protocol is platform neutral: keys are USB HID usage codes (page 0x07),
// mouse positions are pixels relative to the receiving screen's origin.
package proto

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

const (
	Version  = 2
	MaxFrame = 8 << 20
)

type MsgType uint8

const (
	TAuth        MsgType = iota + 1 // C→S  Data = mac
	TAuthOK                         // S→C  Data = mac
	THello                          // C→S  Version, X/Y = screen size, Text = name
	THelloAck                       // S→C  Text = server name
	TEnter                          // S→C  X/Y = entry position
	TLeave                          // S→C
	TMouseMove                      // S→C  X/Y = absolute position
	TMouseButton                    // S→C  Button, Down
	TMouseWheel                     // S→C  X/Y = wheel delta (120 per notch)
	TKey                            // S→C  Key (HID usage), Down
	TClipboard                      // both Text
	TPing                           // S→C
	TPong                           // C→S
	TOptions                        // S→C  Button = Opt* flags
	TFileStart                      // both X = entry count, Size = total bytes
	TFileEntry                      // both Text = slash separated relative path, Size, Down = directory
	TFileData                       // both Data = next chunk of the current entry
	TFileEnd                        // both Down = transfer complete (false: aborted)
)

// Flags of TOptions.
const (
	OptText  = 1 << iota // sync the text clipboard
	OptFiles             // sync copied files
)

type Msg struct {
	Type    MsgType
	Version uint16
	X, Y    int32
	Button  uint8
	Key     uint16
	Down    bool
	Size    uint64
	Text    string
	Data    []byte
}

func b2u(b bool) byte {
	if b {
		return 1
	}
	return 0
}

// Write encodes m and writes it with a single Write call.
func Write(w io.Writer, m *Msg) error {
	b := make([]byte, 4, 32+len(m.Text)+len(m.Data))
	b = append(b, byte(m.Type))
	be := binary.BigEndian
	switch m.Type {
	case TAuth, TAuthOK:
		b = append(b, m.Data...)
	case THello:
		b = be.AppendUint16(b, m.Version)
		b = be.AppendUint32(b, uint32(m.X))
		b = be.AppendUint32(b, uint32(m.Y))
		b = append(b, m.Text...)
	case THelloAck, TClipboard:
		b = append(b, m.Text...)
	case TEnter, TMouseMove, TMouseWheel:
		b = be.AppendUint32(b, uint32(m.X))
		b = be.AppendUint32(b, uint32(m.Y))
	case TMouseButton:
		b = append(b, m.Button, b2u(m.Down))
	case TKey:
		b = be.AppendUint16(b, m.Key)
		b = append(b, b2u(m.Down))
	case TOptions:
		b = append(b, m.Button)
	case TFileStart:
		b = be.AppendUint32(b, uint32(m.X))
		b = be.AppendUint64(b, m.Size)
	case TFileEntry:
		b = append(b, b2u(m.Down))
		b = be.AppendUint64(b, m.Size)
		b = append(b, m.Text...)
	case TFileData:
		b = append(b, m.Data...)
	case TFileEnd:
		b = append(b, b2u(m.Down))
	case TLeave, TPing, TPong:
	default:
		return fmt.Errorf("proto: unknown message type %d", m.Type)
	}
	if len(b)-4 > MaxFrame {
		return errors.New("proto: frame too large")
	}
	be.PutUint32(b, uint32(len(b)-4))
	_, err := w.Write(b)
	return err
}

var errShort = errors.New("proto: truncated message")

// Read reads and decodes one message.
func Read(r io.Reader) (*Msg, error) { return ReadLimit(r, MaxFrame) }

// ReadLimit is Read with a smaller frame limit, for peers that haven't
// proven anything yet: the frame is allocated before it is read.
func ReadLimit(r io.Reader, max uint32) (*Msg, error) {
	var hdr [4]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return nil, err
	}
	n := binary.BigEndian.Uint32(hdr[:])
	if n < 1 || n > max {
		return nil, fmt.Errorf("proto: bad frame length %d", n)
	}
	buf := make([]byte, n)
	if _, err := io.ReadFull(r, buf); err != nil {
		return nil, err
	}
	m := &Msg{Type: MsgType(buf[0])}
	p := buf[1:]
	be := binary.BigEndian
	switch m.Type {
	case TAuth, TAuthOK:
		m.Data = p
	case THello:
		if len(p) < 10 {
			return nil, errShort
		}
		m.Version = be.Uint16(p)
		m.X = int32(be.Uint32(p[2:]))
		m.Y = int32(be.Uint32(p[6:]))
		m.Text = string(p[10:])
	case THelloAck, TClipboard:
		m.Text = string(p)
	case TEnter, TMouseMove, TMouseWheel:
		if len(p) < 8 {
			return nil, errShort
		}
		m.X = int32(be.Uint32(p))
		m.Y = int32(be.Uint32(p[4:]))
	case TMouseButton:
		if len(p) < 2 {
			return nil, errShort
		}
		m.Button, m.Down = p[0], p[1] != 0
	case TKey:
		if len(p) < 3 {
			return nil, errShort
		}
		m.Key, m.Down = be.Uint16(p), p[2] != 0
	case TOptions:
		if len(p) < 1 {
			return nil, errShort
		}
		m.Button = p[0]
	case TFileStart:
		if len(p) < 12 {
			return nil, errShort
		}
		m.X = int32(be.Uint32(p))
		m.Size = be.Uint64(p[4:])
	case TFileEntry:
		if len(p) < 9 {
			return nil, errShort
		}
		m.Down = p[0] != 0
		m.Size = be.Uint64(p[1:])
		m.Text = string(p[9:])
	case TFileData:
		m.Data = p
	case TFileEnd:
		if len(p) < 1 {
			return nil, errShort
		}
		m.Down = p[0] != 0
	case TLeave, TPing, TPong:
	default:
		return nil, fmt.Errorf("proto: unknown message type %d", m.Type)
	}
	return m, nil
}
