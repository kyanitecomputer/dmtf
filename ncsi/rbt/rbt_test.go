// SPDX-License-Identifier: Apache-2.0 OR MIT
// Copyright (c) The Kyanite Authors

package rbt

import (
	"bytes"
	"errors"
	"testing"
)

func TestAppendFrame(t *testing.T) {
	src := [6]byte{0xd8, 0x5e, 0xd3, 0x12, 0x3f, 0x14}
	// A Clear Initial State command (DSP0222 Table 24) is 20 bytes and is
	// padded to the 46 byte Ethernet payload minimum (8.2.2.4, Table 22).
	pkt := []byte{0, 1, 0, 1, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0xff, 0xff, 0xff, 0xfe}
	frame := AppendFrame(nil, src, pkt)
	if len(frame) != HeaderSize+MinPayload {
		t.Fatalf("frame is %d bytes, want %d (60 without FCS)", len(frame), HeaderSize+MinPayload)
	}
	want := append([]byte{0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xd8, 0x5e, 0xd3, 0x12, 0x3f, 0x14, 0x88, 0xf8}, pkt...)
	if !bytes.Equal(frame[:len(want)], want) || !bytes.Equal(frame[len(want):], make([]byte, MinPayload-len(pkt))) {
		t.Errorf("frame % x", frame)
	}

	got, from, err := Parse(frame)
	if err != nil || from != src || !bytes.Equal(got[:len(pkt)], pkt) || len(got) != MinPayload {
		t.Errorf("Parse = % x, %x, %v", got, from, err)
	}

	long := make([]byte, 100)
	if f := AppendFrame(nil, src, long); len(f) != HeaderSize+100 {
		t.Errorf("long packet frame is %d bytes", len(f))
	}
}

func TestParse(t *testing.T) {
	tests := []struct {
		name  string
		frame []byte
		want  bool
	}{
		{"control", append(append(bytes.Repeat([]byte{0xff}, 12), 0x88, 0xf8), 1), true},
		{"IPv4", append(append(bytes.Repeat([]byte{0xff}, 12), 0x08, 0x00), 1), false},
		{"header only", append(bytes.Repeat([]byte{0xff}, 12), 0x88, 0xf8), false},
		{"short", []byte{0x88, 0xf8}, false},
		{"empty", nil, false},
	}
	for _, tt := range tests {
		_, _, err := Parse(tt.frame)
		if (err == nil) != tt.want || (err != nil && !errors.Is(err, ErrNotControl)) {
			t.Errorf("%s: err = %v", tt.name, err)
		}
		if IsControl(tt.frame) != tt.want {
			t.Errorf("%s: IsControl = %v", tt.name, !tt.want)
		}
	}
}

func FuzzParse(f *testing.F) {
	f.Add(AppendFrame(nil, [6]byte{1}, []byte{0, 1, 0, 1}))
	f.Add([]byte{})
	f.Fuzz(func(t *testing.T, b []byte) {
		pkt, _, err := Parse(b)
		if err == nil && len(pkt) != len(b)-HeaderSize {
			t.Fatalf("payload %d bytes of a %d byte frame", len(pkt), len(b))
		}
	})
}
