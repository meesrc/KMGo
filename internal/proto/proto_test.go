package proto

import (
	"bytes"
	"reflect"
	"testing"
)

func TestRoundTrip(t *testing.T) {
	msgs := []Msg{
		{Type: TAuth, Data: []byte{1, 2, 3}},
		{Type: THello, Version: Version, X: 1920, Y: 1080, Text: "机器-A"},
		{Type: THelloAck, Text: "srv"},
		{Type: TEnter, X: 5, Y: -7},
		{Type: TLeave},
		{Type: TMouseMove, X: 100, Y: 200},
		{Type: TMouseButton, Button: 2, Down: true},
		{Type: TMouseWheel, X: 0, Y: -120},
		{Type: TKey, Key: 0xE1, Down: true},
		{Type: TClipboard, Text: "你好 clipboard"},
		{Type: TPing},
		{Type: TPong},
		{Type: TOptions, Button: OptText | OptFiles},
		{Type: TFileStart, X: 3, Size: 5 << 30},
		{Type: TFileEntry, Text: "目录/a.txt", Size: 1 << 33, Down: true},
		{Type: TFileData, Data: []byte{9, 8, 7}},
		{Type: TFileEnd, Down: true},
	}
	var buf bytes.Buffer
	for i := range msgs {
		if err := Write(&buf, &msgs[i]); err != nil {
			t.Fatal(err)
		}
	}
	for i := range msgs {
		got, err := Read(&buf)
		if err != nil {
			t.Fatalf("msg %d: %v", i, err)
		}
		if len(got.Data) == 0 {
			got.Data = nil
		}
		if !reflect.DeepEqual(*got, msgs[i]) {
			t.Fatalf("msg %d: got %+v want %+v", i, *got, msgs[i])
		}
	}
}

func TestBadFrame(t *testing.T) {
	if _, err := Read(bytes.NewReader([]byte{0xff, 0xff, 0xff, 0xff, 1})); err == nil {
		t.Fatal("expected error for oversized frame")
	}
	if _, err := Read(bytes.NewReader([]byte{0, 0, 0, 2, byte(TKey), 1})); err == nil {
		t.Fatal("expected error for truncated key message")
	}
}

func TestReadLimit(t *testing.T) {
	var buf bytes.Buffer
	Write(&buf, &Msg{Type: TClipboard, Text: string(make([]byte, 1000))})
	if _, err := ReadLimit(bytes.NewReader(buf.Bytes()), 256); err == nil {
		t.Fatal("frame over the limit accepted")
	}
	if _, err := ReadLimit(bytes.NewReader(buf.Bytes()), 2000); err != nil {
		t.Fatal(err)
	}
}
