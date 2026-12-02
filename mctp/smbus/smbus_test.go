// SPDX-License-Identifier: Apache-2.0 OR MIT
// Copyright (c) The Kyanite Authors

package smbus

import (
	"bytes"
	"errors"
	"testing"

	"src.kyanite.computer/dmtf/mctp"
)

// The CRC-8 catalogue check value of CRC-8/SMBUS (polynomial 0x07, initial
// value 0, no reflection, no final XOR) over the ASCII string "123456789".
func TestPECCheckValue(t *testing.T) {
	if got := PEC(0, []byte("123456789")); got != 0xF4 {
		t.Errorf("PEC(123456789) = %#02x, want 0xf4", got)
	}
	// Continuing a PEC equals computing it in one pass.
	if got := PEC(PEC(0, []byte("1234")), []byte("56789")); got != 0xF4 {
		t.Errorf("split PEC = %#02x, want 0xf4", got)
	}
}

// A Get Endpoint ID request (DSP0236 Table 12, command 0x02) from EID 0x08 to
// EID 0x09, framed per DSP0237 1.2.0 Figure 1 and Table 1 for a transfer from
// address 0x10 to address 0x1D:
//
//	address byte (sent by the controller): 0x1D<<1 | write = 0x3A
//	command code 0x0F, byte count 8 (source byte + 7-byte packet),
//	source 0x10<<1 | 1 = 0x21, packet, PEC
//
// The PEC 0x25 over 3A 0F 08 21 01 09 08 C8 00 81 02 was computed with a
// separate bitwise CRC-8 implementation that reproduces the check value above.
var (
	vectorPacket = []byte{0x01, 0x09, 0x08, 0xC8, 0x00, 0x81, 0x02}
	vectorFrame  = []byte{0x0F, 0x08, 0x21, 0x01, 0x09, 0x08, 0xC8, 0x00, 0x81, 0x02, 0x25}
)

const vectorTo, vectorFrom = 0x1D, 0x10

func TestEncodeVector(t *testing.T) {
	b := make([]byte, MaxFrame)
	n, err := Encode(b, vectorPacket, vectorTo, vectorFrom)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(b[:n], vectorFrame) {
		t.Errorf("Encode =\n% x\nwant\n% x", b[:n], vectorFrame)
	}
}

func TestDecodeVector(t *testing.T) {
	packet, from, err := Decode(vectorFrame, vectorTo)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(packet, vectorPacket) || from != vectorFrom {
		t.Errorf("Decode = % x from %#02x", packet, from)
	}
	if &packet[0] != &vectorFrame[3] {
		t.Error("packet does not alias the frame")
	}
}

func TestDecodeErrors(t *testing.T) {
	mod := func(i int, v byte) []byte {
		b := bytes.Clone(vectorFrame)
		b[i] = v
		return b
	}
	for _, tt := range []struct {
		name string
		b    []byte
		to   uint8
		err  error
	}{
		{"empty", nil, vectorTo, ErrShortFrame},
		{"three bytes", vectorFrame[:3], vectorTo, ErrShortFrame},
		{"command code", mod(0, 0x0E), vectorTo, ErrCommandCode},
		{"byte count high", mod(1, 0x09), vectorTo, ErrByteCount},
		{"byte count low", mod(1, 0x07), vectorTo, ErrByteCount},
		{"truncated", vectorFrame[:len(vectorFrame)-1], vectorTo, ErrByteCount},
		{"IPMB source byte", mod(2, 0x20), vectorTo, ErrSourceAddress},
		{"PEC", mod(len(vectorFrame)-1, 0x24), vectorTo, ErrPEC},
		{"other destination", vectorFrame, 0x1C, ErrPEC},
		{"destination out of range", vectorFrame, 0x80, ErrAddress},
	} {
		if _, _, err := Decode(tt.b, tt.to); !errors.Is(err, tt.err) {
			t.Errorf("%s: %v, want %v", tt.name, err, tt.err)
		}
	}

	// CRC-8 detects every single-bit error in the frame.
	for i := range vectorFrame {
		for bit := range 8 {
			b := bytes.Clone(vectorFrame)
			b[i] ^= 1 << bit
			if _, _, err := Decode(b, vectorTo); err == nil {
				t.Errorf("bit %d of byte %d flipped: accepted", bit, i)
			}
		}
	}
}

func TestEncodeErrors(t *testing.T) {
	big := make([]byte, mctp.HeaderSize+MaxTransmissionUnit)
	b := make([]byte, MaxFrame)
	if n, err := Encode(b, big, vectorTo, vectorFrom); err != nil || n != MaxFrame || b[1] != 255 {
		t.Errorf("largest packet: %d, %v, byte count %d", n, err, b[1])
	}
	for _, tt := range []struct {
		name     string
		b        []byte
		packet   []byte
		to, from uint8
		err      error
	}{
		{"destination", b, vectorPacket, 0x80, vectorFrom, ErrAddress},
		{"source", b, vectorPacket, vectorTo, 0x80, ErrAddress},
		{"empty packet", b, nil, vectorTo, vectorFrom, ErrPacketSize},
		{"packet too large", make([]byte, MaxFrame+1), append(big, 0), vectorTo, vectorFrom, ErrPacketSize},
		{"short buffer", bytes.Repeat([]byte{0xA5}, len(vectorFrame)-1), vectorPacket, vectorTo, vectorFrom, ErrShortBuffer},
	} {
		if _, err := Encode(tt.b, tt.packet, tt.to, tt.from); !errors.Is(err, tt.err) {
			t.Errorf("%s: %v, want %v", tt.name, err, tt.err)
		}
	}
	short := bytes.Repeat([]byte{0xA5}, len(vectorFrame)-1)
	Encode(short, vectorPacket, vectorTo, vectorFrom)
	if !bytes.Equal(short, bytes.Repeat([]byte{0xA5}, len(short))) {
		t.Error("Encode wrote to a buffer that was too small")
	}
}

func TestConstants(t *testing.T) {
	// DSP0237 Table 1: the byte count (at most 255) covers the source
	// address byte and the MCTP packet, so a payload holds at most
	// 255 - 1 - 4 = 250 bytes, and the frame after the address byte adds
	// the command code, byte count and PEC.
	if MaxTransmissionUnit != 250 || MaxFrame != 258 {
		t.Errorf("MaxTransmissionUnit %d, MaxFrame %d", MaxTransmissionUnit, MaxFrame)
	}
	if MaxTransmissionUnit < mctp.BaselineTransmissionUnit {
		t.Error("SMBus cannot carry the baseline transmission unit")
	}
}

func FuzzDecode(f *testing.F) {
	f.Add(vectorFrame, uint8(vectorTo))
	f.Fuzz(func(t *testing.T, b []byte, to uint8) {
		packet, from, err := Decode(b, to)
		if err != nil {
			return
		}
		out := make([]byte, MaxFrame)
		n, err := Encode(out, packet, to, from)
		if len(packet) == 0 {
			if !errors.Is(err, ErrPacketSize) {
				t.Fatalf("empty packet: %v", err)
			}
			return
		}
		if err != nil || !bytes.Equal(out[:n], b) {
			t.Fatalf("re-encoded % x, want % x (%v)", out[:n], b, err)
		}
	})
}
