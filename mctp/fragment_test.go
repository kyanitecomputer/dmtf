// SPDX-License-Identifier: Apache-2.0 OR MIT
// Copyright (c) The Kyanite Authors

package mctp

import (
	"bytes"
	"errors"
	"testing"
)

func seqBody(n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(i)
	}
	return b
}

// fragmentAll returns every packet of f, each in its own slice.
func fragmentAll(t testing.TB, f *Fragmenter, unit int) [][]byte {
	t.Helper()
	var pkts [][]byte
	for {
		buf := make([]byte, HeaderSize+unit)
		n, err := f.Next(buf)
		if err != nil {
			t.Fatalf("Next: %v", err)
		}
		if n == 0 {
			return pkts
		}
		pkts = append(pkts, buf[:n])
	}
}

// Hand-derived from DSP0236 1.4.0, 8.2 Table 1 and 8.4: a 70-byte PLDM body at
// the baseline transmission unit, first sequence number 3.
//
//	packet 1: ver 1, dest 0x09, src 0x08, SOM seq 3 TO tag 2 = 1011_1010b,
//	          payload = type 0x01 + body[0:63] (64 bytes)
//	packet 2: EOM seq 0 TO tag 2 = 0100_1010b, payload = body[63:70] (7 bytes)
func TestFragmenterVector(t *testing.T) {
	body := seqBody(70)
	h := Header{Destination: 0x09, Source: 0x08, Sequence: 3, TagOwner: true, Tag: 2}
	f, err := NewFragmenter(h, TypePLDM, false, body, BaselineTransmissionUnit)
	if err != nil {
		t.Fatal(err)
	}
	pkts := fragmentAll(t, &f, BaselineTransmissionUnit)
	want := [][]byte{
		append([]byte{0x01, 0x09, 0x08, 0xBA, 0x01}, body[:63]...),
		append([]byte{0x01, 0x09, 0x08, 0x4A}, body[63:]...),
	}
	if len(pkts) != len(want) {
		t.Fatalf("got %d packets, want %d", len(pkts), len(want))
	}
	for i := range want {
		if !bytes.Equal(pkts[i], want[i]) {
			t.Errorf("packet %d:\n got % x\nwant % x", i, pkts[i], want[i])
		}
	}
	if !f.Done() {
		t.Error("Done = false after the last packet")
	}
	if n, err := f.Next(make([]byte, 100)); n != 0 || err != nil {
		t.Errorf("Next after the last packet = %d, %v; want 0, nil", n, err)
	}
}

// TestFragmenterBoundaries checks packet sizes, flags and sequence numbers
// around multiples of the transmission unit.
func TestFragmenterBoundaries(t *testing.T) {
	for _, unit := range []int{64, 65, 250} {
		for _, n := range []int{0, 1, unit - 2, unit - 1, unit, unit + 1, 2*unit - 1, 2 * unit, 5*unit + 3} {
			body := seqBody(n)
			h := Header{Destination: 0x0A, Source: 0x0B, Sequence: 2, TagOwner: true, Tag: 7}
			f, err := NewFragmenter(h, TypeSPDM, true, body, unit)
			if err != nil {
				t.Fatal(err)
			}
			if f.Tag() != 7 {
				t.Fatalf("Tag = %d, want 7", f.Tag())
			}
			pkts := fragmentAll(t, &f, unit)
			if f.Tag() != 7 {
				t.Fatalf("Tag after the last packet = %d, want 7", f.Tag())
			}
			if len(pkts) != PacketCount(n, unit) {
				t.Fatalf("unit %d body %d: %d packets, PacketCount says %d", unit, n, len(pkts), PacketCount(n, unit))
			}
			var got []byte
			for i, b := range pkts {
				p, err := NewPacket(b)
				if err != nil {
					t.Fatal(err)
				}
				if err := p.Validate(); err != nil {
					t.Fatalf("unit %d body %d packet %d: %v", unit, n, i, err)
				}
				last := i == len(pkts)-1
				if p.SOM() != (i == 0) || p.EOM() != last {
					t.Errorf("unit %d body %d packet %d: SOM %v EOM %v", unit, n, i, p.SOM(), p.EOM())
				}
				if want := uint8((2 + i) & 3); p.Sequence() != want {
					t.Errorf("unit %d body %d packet %d: sequence %d, want %d", unit, n, i, p.Sequence(), want)
				}
				if !p.TagOwner() || p.Tag() != 7 || p.Source() != 0x0B || p.Destination() != 0x0A {
					t.Errorf("unit %d body %d packet %d: header %+v", unit, n, i, p.Header())
				}
				size := len(p.Payload())
				if (!last && size != unit) || size > unit || size == 0 {
					t.Errorf("unit %d body %d packet %d: payload %d bytes", unit, n, i, size)
				}
				payload := p.Payload()
				if i == 0 {
					if typ, ic, _ := p.MessageType(); typ != TypeSPDM || !ic {
						t.Errorf("unit %d body %d: type %v ic %v", unit, n, typ, ic)
					}
					payload = payload[1:]
				}
				got = append(got, payload...)
			}
			if !bytes.Equal(got, body) {
				t.Errorf("unit %d body %d: reassembled body differs", unit, n)
			}
		}
	}
}

func TestFragmenterErrors(t *testing.T) {
	h := Header{Destination: 0x09, Source: 0x08}
	for _, tt := range []struct {
		name string
		h    Header
		typ  MessageType
		unit int
		err  error
	}{
		{"unit below baseline", h, TypePLDM, BaselineTransmissionUnit - 1, ErrTransmissionUnit},
		{"zero unit", h, TypePLDM, 0, ErrTransmissionUnit},
		{"tag out of range", Header{Destination: 0x09, Source: 0x08, Tag: 8}, TypePLDM, 64, ErrFieldRange},
		{"broadcast source", Header{Destination: 0x09, Source: EIDBroadcast}, TypePLDM, 64, ErrInvalidEID},
		{"type out of range", h, 0x80, 64, ErrFieldRange},
	} {
		if _, err := NewFragmenter(tt.h, tt.typ, false, nil, tt.unit); !errors.Is(err, tt.err) {
			t.Errorf("%s: error = %v, want %v", tt.name, err, tt.err)
		}
	}

	f, err := NewFragmenter(h, TypePLDM, false, seqBody(100), 64)
	if err != nil {
		t.Fatal(err)
	}
	short := bytes.Repeat([]byte{0xA5}, HeaderSize+63)
	if n, err := f.Next(short); n != 0 || !errors.Is(err, ErrShortBuffer) {
		t.Fatalf("Next(short) = %d, %v; want 0, ErrShortBuffer", n, err)
	}
	if !bytes.Equal(short, bytes.Repeat([]byte{0xA5}, len(short))) {
		t.Error("Next wrote to a buffer that was too small")
	}
	// The failed call must not have advanced the Fragmenter.
	if pkts := fragmentAll(t, &f, 64); len(pkts) != 2 || !(Packet{b: pkts[0]}).SOM() {
		t.Errorf("after ErrShortBuffer: %d packets", len(pkts))
	}

	var zero Fragmenter
	if n, err := zero.Next(make([]byte, 100)); n != 0 || err != nil {
		t.Errorf("zero Fragmenter Next = %d, %v; want 0, nil", n, err)
	}
}

func TestPacketCount(t *testing.T) {
	for _, tt := range []struct{ body, unit, want int }{
		{0, 64, 1}, {63, 64, 1}, {64, 64, 2}, {127, 64, 2}, {128, 64, 3},
		{-1, 64, 0}, {10, 0, 0},
	} {
		if got := PacketCount(tt.body, tt.unit); got != tt.want {
			t.Errorf("PacketCount(%d, %d) = %d, want %d", tt.body, tt.unit, got, tt.want)
		}
	}
}
