// SPDX-License-Identifier: Apache-2.0 OR MIT
// Copyright (c) The Kyanite Authors

package mctp

import (
	"bytes"
	"errors"
	"testing"
)

// Vectors are hand-derived from DSP0236 1.4.0, 8.2 Table 1 (transport header
// layout), 8.3 Table 2 (special EIDs) and DSP0239 1.12.0 Table 1 (message
// types). The comment above each vector lists the field values.
var packetVectors = []struct {
	name    string
	b       []byte
	hdr     Header
	version uint8
	valid   error // result of Validate
	payload int   // payload length
	typ     MessageType
	ic      bool
	typeErr error // result of MessageType
}{
	{
		// ver 1, dest 0x09, src 0x08, SOM EOM seq 0 TO tag 3 = 1100_1011b;
		// payload: type control 0x00 IC 0, Rq 1 D 0 IID 1 = 0x81,
		// command Get Endpoint ID 0x02 (DSP0236 12.5 Table 10, 12.6 Table 12).
		name:    "single packet control request",
		b:       []byte{0x01, 0x09, 0x08, 0xCB, 0x00, 0x81, 0x02},
		hdr:     Header{Destination: 0x09, Source: 0x08, SOM: true, EOM: true, Sequence: 0, TagOwner: true, Tag: 3},
		version: 1,
		payload: 3,
		typ:     TypeControl,
	},
	{
		// ver 1, dest 0x1D, src 0x0A, SOM 0 EOM 0 seq 2 TO 0 tag 5 = 0010_0101b.
		name:    "middle packet",
		b:       []byte{0x01, 0x1D, 0x0A, 0x25, 0xAA, 0xBB, 0xCC},
		hdr:     Header{Destination: 0x1D, Source: 0x0A, Sequence: 2, Tag: 5},
		version: 1,
		payload: 3,
		typeErr: ErrNotStartOfMessage,
	},
	{
		// ver 1, dest 0xFE, src 0xFE, SOM 0 EOM 1 seq 3 TO 1 tag 7 = 0111_1111b.
		name:    "end packet, highest unicast EIDs",
		b:       []byte{0x01, 0xFE, 0xFE, 0x7F, 0x55},
		hdr:     Header{Destination: 0xFE, Source: 0xFE, EOM: true, Sequence: 3, TagOwner: true, Tag: 7},
		version: 1,
		payload: 1,
		typeErr: ErrNotStartOfMessage,
	},
	{
		// ver 1, dest null, src null, SOM EOM seq 0 TO 0 tag 0 = 1100_0000b;
		// payload type PLDM 0x01 IC 0 (physical addressing only).
		name:    "null EIDs",
		b:       []byte{0x01, 0x00, 0x00, 0xC0, 0x01, 0x80},
		hdr:     Header{SOM: true, EOM: true},
		version: 1,
		payload: 2,
		typ:     TypePLDM,
	},
	{
		// ver 1, dest broadcast 0xFF, src 0x08, SOM EOM seq 0 TO tag 0 = 1100_1000b.
		name:    "broadcast destination",
		b:       []byte{0x01, 0xFF, 0x08, 0xC8, 0x00, 0x80, 0x04},
		hdr:     Header{Destination: EIDBroadcast, Source: 0x08, SOM: true, EOM: true, TagOwner: true},
		version: 1,
		payload: 3,
		typ:     TypeControl,
	},
	{
		// SOM 1 EOM 0 seq 1 TO 1 tag 0 = 1001_1000b; type SPDM 0x05 with IC 1 = 0x85.
		name:    "start packet with integrity check bit",
		b:       []byte{0x01, 0x20, 0x10, 0x98, 0x85, 0x12},
		hdr:     Header{Destination: 0x20, Source: 0x10, SOM: true, Sequence: 1, TagOwner: true},
		version: 1,
		payload: 2,
		typ:     TypeSPDM,
		ic:      true,
	},
	{
		// Reserved bits [7:4] of byte 0 set; DSP0236 5.3: ignored when read.
		name:    "reserved bits ignored",
		b:       []byte{0xF1, 0x09, 0x08, 0xC0, 0x7F},
		hdr:     Header{Destination: 0x09, Source: 0x08, SOM: true, EOM: true},
		version: 1,
		payload: 1,
		typ:     TypeVendorIANA,
	},
	{
		// Type byte 0x7A: reserved message type, still parsed.
		name:    "reserved message type",
		b:       []byte{0x01, 0x09, 0x08, 0xC0, 0x7A},
		hdr:     Header{Destination: 0x09, Source: 0x08, SOM: true, EOM: true},
		version: 1,
		payload: 1,
		typ:     0x7A,
	},
	{
		name:    "header version 2",
		b:       []byte{0x02, 0x09, 0x08, 0xC0, 0x00},
		hdr:     Header{Destination: 0x09, Source: 0x08, SOM: true, EOM: true},
		version: 2,
		valid:   ErrHeaderVersion,
		payload: 1,
	},
	{
		// Reserved nibble 1, version nibble 0.
		name:    "header version 0",
		b:       []byte{0x10, 0x09, 0x08, 0xC0, 0x00},
		hdr:     Header{Destination: 0x09, Source: 0x08, SOM: true, EOM: true},
		version: 0,
		valid:   ErrHeaderVersion,
		payload: 1,
	},
	{
		name:    "broadcast source",
		b:       []byte{0x01, 0x09, 0xFF, 0xC0, 0x00},
		hdr:     Header{Destination: 0x09, Source: EIDBroadcast, SOM: true, EOM: true},
		version: 1,
		valid:   ErrInvalidEID,
		payload: 1,
	},
	{
		name:    "reserved source",
		b:       []byte{0x01, 0x09, 0x07, 0xC0, 0x00},
		hdr:     Header{Destination: 0x09, Source: 0x07, SOM: true, EOM: true},
		version: 1,
		valid:   ErrInvalidEID,
		payload: 1,
	},
	{
		name:    "reserved destination",
		b:       []byte{0x01, 0x01, 0x08, 0xC0, 0x00},
		hdr:     Header{Destination: 0x01, Source: 0x08, SOM: true, EOM: true},
		version: 1,
		valid:   ErrInvalidEID,
		payload: 1,
	},
	{
		name:    "header only, start of message",
		b:       []byte{0x01, 0x09, 0x08, 0xC0},
		hdr:     Header{Destination: 0x09, Source: 0x08, SOM: true, EOM: true},
		version: 1,
		valid:   ErrEmptyPayload,
		typeErr: ErrEmptyPayload,
	},
	{
		name:    "header only, end of message",
		b:       []byte{0x01, 0x09, 0x08, 0x50},
		hdr:     Header{Destination: 0x09, Source: 0x08, EOM: true, Sequence: 1},
		version: 1,
		valid:   ErrEmptyPayload,
		typeErr: ErrNotStartOfMessage,
	},
}

func TestPacketVectors(t *testing.T) {
	for _, v := range packetVectors {
		t.Run(v.name, func(t *testing.T) {
			p, err := NewPacket(v.b)
			if err != nil {
				t.Fatalf("NewPacket: %v", err)
			}
			if got := p.Version(); got != v.version {
				t.Errorf("Version = %d, want %d", got, v.version)
			}
			if got := p.Header(); got != v.hdr {
				t.Errorf("Header = %+v, want %+v", got, v.hdr)
			}
			if err := p.Validate(); !errors.Is(err, v.valid) {
				t.Errorf("Validate = %v, want %v", err, v.valid)
			}
			if got := p.Payload(); len(got) != v.payload || !bytes.Equal(got, v.b[HeaderSize:]) {
				t.Errorf("Payload = % x, want % x", got, v.b[HeaderSize:])
			}
			if got := p.Bytes(); &got[0] != &v.b[0] || len(got) != len(v.b) {
				t.Error("Bytes does not return the original slice")
			}
			typ, ic, err := p.MessageType()
			if !errors.Is(err, v.typeErr) {
				t.Fatalf("MessageType error = %v, want %v", err, v.typeErr)
			}
			if err == nil && (typ != v.typ || ic != v.ic) {
				t.Errorf("MessageType = %v, %v; want %v, %v", typ, ic, v.typ, v.ic)
			}
		})
	}
}

func TestHeaderEncodeVectors(t *testing.T) {
	for _, v := range packetVectors {
		if v.valid != nil && !errors.Is(v.valid, ErrEmptyPayload) {
			continue
		}
		t.Run(v.name, func(t *testing.T) {
			var dst [HeaderSize + 1]byte
			n, err := v.hdr.Encode(dst[:])
			if err != nil {
				t.Fatalf("Encode: %v", err)
			}
			if n != HeaderSize {
				t.Errorf("Encode returned %d, want %d", n, HeaderSize)
			}
			want := [HeaderSize]byte(v.b)
			want[0] &= versionMask // reserved bits are written as zero
			if [HeaderSize]byte(dst[:HeaderSize]) != want {
				t.Errorf("Encode = % x, want % x", dst[:HeaderSize], want)
			}
			if dst[HeaderSize] != 0 {
				t.Error("Encode wrote past the header")
			}
		})
	}
}

// TestHeaderRoundTrip decodes every flags byte with a valid EID pair and
// encodes the result again.
func TestHeaderRoundTrip(t *testing.T) {
	eids := [][2]EID{{0x08, 0x09}, {EIDNull, EIDNull}, {EIDBroadcast, 0xFE}}
	for _, e := range eids {
		for flags := range 256 {
			in := []byte{HeaderVersion, byte(e[0]), byte(e[1]), byte(flags), 0x00}
			p, err := NewPacket(in)
			if err != nil {
				t.Fatal(err)
			}
			if err := p.Validate(); err != nil {
				t.Fatalf("% x: Validate: %v", in, err)
			}
			var out [HeaderSize]byte
			if _, err := p.Header().Encode(out[:]); err != nil {
				t.Fatalf("% x: Encode: %v", in, err)
			}
			if !bytes.Equal(out[:], in[:HeaderSize]) {
				t.Fatalf("round trip % x -> % x", in[:HeaderSize], out)
			}
		}
	}
}

func TestNewPacketTruncation(t *testing.T) {
	for _, v := range packetVectors {
		for n := range len(v.b) + 1 {
			p, err := NewPacket(v.b[:n])
			if n < HeaderSize {
				if !errors.Is(err, ErrShortPacket) {
					t.Errorf("%s[:%d]: NewPacket error = %v, want ErrShortPacket", v.name, n, err)
				}
				continue
			}
			if err != nil {
				t.Errorf("%s[:%d]: NewPacket: %v", v.name, n, err)
				continue
			}
			err = p.Validate()
			if n == HeaderSize && v.valid == nil && !errors.Is(err, ErrEmptyPayload) {
				t.Errorf("%s[:%d]: Validate = %v, want ErrEmptyPayload", v.name, n, err)
			}
			_, _, _ = p.MessageType()
			_ = p.Header()
		}
	}
}

func TestHeaderEncodeErrors(t *testing.T) {
	valid := Header{Destination: 0x09, Source: 0x08, SOM: true, EOM: true}
	tests := []struct {
		name string
		hdr  Header
		dst  int
		err  error
	}{
		{"empty buffer", valid, 0, ErrShortBuffer},
		{"short buffer", valid, HeaderSize - 1, ErrShortBuffer},
		{"sequence 4", Header{Destination: 0x09, Source: 0x08, Sequence: 4}, HeaderSize, ErrFieldRange},
		{"tag 8", Header{Destination: 0x09, Source: 0x08, Tag: 8}, HeaderSize, ErrFieldRange},
		{"broadcast source", Header{Destination: 0x09, Source: EIDBroadcast}, HeaderSize, ErrInvalidEID},
		{"reserved source", Header{Destination: 0x09, Source: 0x01}, HeaderSize, ErrInvalidEID},
		{"reserved destination", Header{Destination: 0x07, Source: 0x08}, HeaderSize, ErrInvalidEID},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dst := bytes.Repeat([]byte{0xA5}, tt.dst)
			n, err := tt.hdr.Encode(dst)
			if !errors.Is(err, tt.err) || n != 0 {
				t.Errorf("Encode = %d, %v; want 0, %v", n, err, tt.err)
			}
			for i, b := range dst {
				if b != 0xA5 {
					t.Fatalf("Encode modified dst[%d] on error", i)
				}
			}
		})
	}
}

func TestEIDClasses(t *testing.T) {
	var null, broadcast, reserved, unicast int
	for i := range 256 {
		e := EID(i)
		classes := 0
		if e.IsNull() {
			null++
			classes++
		}
		if e.IsBroadcast() {
			broadcast++
			classes++
		}
		if e.IsReserved() {
			reserved++
			classes++
		}
		if e.IsUnicast() {
			unicast++
			classes++
		}
		if classes != 1 {
			t.Errorf("EID %#02x is in %d classes, want 1", i, classes)
		}
	}
	// DSP0236 Table 2: 0 null, 1-7 reserved, 0xFF broadcast, the rest assignable.
	if null != 1 || broadcast != 1 || reserved != 7 || unicast != 247 {
		t.Errorf("null %d, broadcast %d, reserved %d, unicast %d", null, broadcast, reserved, unicast)
	}
	if !EID(0x08).IsUnicast() || !EID(0xFE).IsUnicast() {
		t.Error("0x08 and 0xFE must be unicast")
	}
}

func TestZeroAllocs(t *testing.T) {
	b := []byte{0x01, 0x09, 0x08, 0xCB, 0x00, 0x81, 0x02}
	var dst [HeaderSize]byte
	var sink int
	allocs := testing.AllocsPerRun(100, func() {
		p, err := NewPacket(b)
		if err != nil {
			panic(err)
		}
		if err := p.Validate(); err != nil {
			panic(err)
		}
		typ, _, err := p.MessageType()
		if err != nil {
			panic(err)
		}
		h := p.Header()
		n, err := h.Encode(dst[:])
		if err != nil {
			panic(err)
		}
		tb, err := TypeByte(typ, false)
		if err != nil {
			panic(err)
		}
		sink += n + len(p.Payload()) + int(tb)
	})
	if allocs != 0 {
		t.Errorf("decode/encode allocated %.1f times per run, want 0", allocs)
	}
	_ = sink
}

func FuzzPacket(f *testing.F) {
	for _, v := range packetVectors {
		f.Add(v.b)
	}
	f.Add([]byte{})
	f.Add([]byte{0x01, 0x09, 0x08})
	f.Fuzz(func(t *testing.T, b []byte) {
		p, err := NewPacket(b)
		if len(b) < HeaderSize {
			if !errors.Is(err, ErrShortPacket) {
				t.Fatalf("NewPacket(% x) error = %v, want ErrShortPacket", b, err)
			}
			return
		}
		if err != nil {
			t.Fatalf("NewPacket(% x): %v", b, err)
		}
		if len(p.Payload()) != len(b)-HeaderSize {
			t.Fatalf("payload length %d, want %d", len(p.Payload()), len(b)-HeaderSize)
		}
		typ, ic, typeErr := p.MessageType()
		if typeErr == nil {
			if !p.SOM() || len(b) == HeaderSize {
				t.Fatal("MessageType succeeded without SOM and a payload byte")
			}
			if tb, err := TypeByte(typ, ic); err != nil || tb != b[HeaderSize] {
				t.Fatalf("TypeByte(%v, %v) = %#02x, %v; want %#02x", typ, ic, tb, err, b[HeaderSize])
			}
		}
		if p.Validate() != nil {
			return
		}
		var out [HeaderSize]byte
		if _, err := p.Header().Encode(out[:]); err != nil {
			t.Fatalf("Encode of a valid packet's header: %v", err)
		}
		want := [HeaderSize]byte(b)
		want[0] &= versionMask
		if out != want {
			t.Fatalf("re-encoded header % x, want % x", out, want)
		}
	})
}

func BenchmarkPacketDecode(b *testing.B) {
	buf := []byte{0x01, 0x09, 0x08, 0xCB, 0x00, 0x81, 0x02}
	var sink int
	for b.Loop() {
		p, err := NewPacket(buf)
		if err != nil {
			b.Fatal(err)
		}
		if err := p.Validate(); err != nil {
			b.Fatal(err)
		}
		h := p.Header()
		sink += int(h.Tag) + len(p.Payload())
	}
	_ = sink
}

func BenchmarkHeaderEncode(b *testing.B) {
	h := Header{Destination: 0x09, Source: 0x08, SOM: true, EOM: true, TagOwner: true, Tag: 3}
	var dst [HeaderSize]byte
	for b.Loop() {
		if _, err := h.Encode(dst[:]); err != nil {
			b.Fatal(err)
		}
	}
}
