// SPDX-License-Identifier: Apache-2.0 OR MIT
// Copyright (c) The Kyanite Authors

package usb

import (
	"bytes"
	"errors"
	"testing"

	"src.kyanite.computer/dmtf/mctp"
)

// A Get Endpoint ID request from EID 0x08 to 0x0A (DSP0236 Table 15) and its
// framing after DSP0283 Figure 5 and Table 7.
var (
	vectorPacket = []byte{0x01, 0x0A, 0x08, 0xC8, 0x00, 0x80, 0x02}
	vectorFramed = []byte{0x1A, 0xB4, 0x00, 0x0B, 0x01, 0x0A, 0x08, 0xC8, 0x00, 0x80, 0x02}
)

func TestAppendPacketVector(t *testing.T) {
	for _, spanning := range []bool{false, true} {
		b, err := AppendPacket([]byte{0xEE}, vectorPacket, spanning)
		if err != nil || !bytes.Equal(b, append([]byte{0xEE}, vectorFramed...)) {
			t.Errorf("spanning %v: % x, %v", spanning, b, err)
		}
	}
	long := make([]byte, 0x1234-HeaderSize)
	b, err := AppendPacket(nil, long, true)
	if err != nil || !bytes.Equal(b[:HeaderSize], []byte{0x1A, 0xB4, 0x12, 0x34}) || len(b) != 0x1234 {
		t.Errorf("spanning 0x1234: % x, %v", b[:HeaderSize], err)
	}
}

func TestAppendPacketErrors(t *testing.T) {
	for _, tt := range []struct {
		n        int
		spanning bool
	}{
		{mctp.HeaderSize - 1, false},
		{0, true},
		{MaxPacket - HeaderSize + 1, false},
		{MaxSpanningPacket - HeaderSize + 1, true},
	} {
		if b, err := AppendPacket([]byte{1}, make([]byte, tt.n), tt.spanning); !errors.Is(err, ErrPacketSize) || len(b) != 1 {
			t.Errorf("%d bytes, spanning %v: %d, %v", tt.n, tt.spanning, len(b), err)
		}
	}
	for _, tt := range []struct {
		n        int
		spanning bool
	}{{mctp.HeaderSize, false}, {MaxPacket - HeaderSize, false}, {MaxSpanningPacket - HeaderSize, true}} {
		if _, err := AppendPacket(nil, make([]byte, tt.n), tt.spanning); err != nil {
			t.Errorf("%d bytes, spanning %v: %v", tt.n, tt.spanning, err)
		}
	}
}

func TestConstants(t *testing.T) {
	if MaxTransmissionUnit != 247 || MaxSpanningTransmissionUnit != 8183 || MinCarry != 72 {
		t.Errorf("units %d %d, carry %d", MaxTransmissionUnit, MaxSpanningTransmissionUnit, MinCarry)
	}
}

// frame frames MCTP packets of the given payload sizes, each payload filled
// with its index, into one transfer.
func frame(t testing.TB, spanning bool, sizes ...int) []byte {
	t.Helper()
	var b []byte
	for i, n := range sizes {
		p := append([]byte{0x01, 0x0A, 0x08, 0xC8}, bytes.Repeat([]byte{byte(i)}, n)...)
		var err error
		if b, err = AppendPacket(b, p, spanning); err != nil {
			t.Fatal(err)
		}
	}
	return b
}

// collect pushes transfers into r and returns the payload sizes of the
// packets and the errors it reads, at most 100 of either per transfer.
func collect(r *Reader, transfers [][]byte, more []bool) (sizes []int, errs []error) {
	for i, x := range transfers {
		r.Push(x, more[i])
		for range 100 {
			p, err := r.Next()
			if err != nil {
				errs = append(errs, err)
				continue
			}
			if p == nil {
				break
			}
			sizes = append(sizes, len(p)-mctp.HeaderSize)
		}
	}
	return sizes, errs
}

func TestReaderWholePackets(t *testing.T) {
	var r Reader
	if err := r.Init(false, nil); err != nil {
		t.Fatal(err)
	}
	x := frame(t, false, 0, 247, 241)
	if len(x) != TransferSize {
		t.Fatalf("transfer of %d bytes", len(x))
	}
	r.Push(x, false)
	for i, want := range []int{0, 247, 241} {
		p, err := r.Next()
		if err != nil || len(p) != mctp.HeaderSize+want || want > 0 && p[mctp.HeaderSize] != byte(i) {
			t.Fatalf("packet %d: %d bytes, %v", i, len(p), err)
		}
		if &p[0] != &x[HeaderSize+i*(MinPacket)+[]int{0, 0, 247}[i]] {
			t.Errorf("packet %d copied", i)
		}
	}
	if p, err := r.Next(); p != nil || err != nil {
		t.Errorf("after the last packet: %d bytes, %v", len(p), err)
	}

	// The reserved bits of the length field are ignored, and a 1.1 sender
	// may send up to a whole USB packet without spanning.
	x = frame(t, true, TransferSize-MinPacket)
	x[2] |= 0xE0
	r.Push(x, false)
	if p, err := r.Next(); err != nil || len(p) != TransferSize-HeaderSize {
		t.Errorf("reserved bits set: %d bytes, %v", len(p), err)
	}
}

func TestReaderErrors(t *testing.T) {
	short := frame(t, false, 3)
	short[3] = MinPacket - 1
	long := frame(t, true, TransferSize-MinPacket+1)
	for _, tt := range []struct {
		name string
		x    []byte
		err  error
	}{
		{"DMTF ID", append([]byte{0x1A, 0xB5}, vectorFramed[2:]...), ErrDMTFID},
		{"length below the headers", short, ErrLength},
		{"longer than a transfer", long, ErrLength},
		{"partial header", []byte{0x1A, 0xB4, 0x00}, ErrTruncated},
		{"partial packet", vectorFramed[:10], ErrTruncated},
	} {
		var r Reader
		_ = r.Init(false, nil)
		// The good packet before the bad one is returned; one after it is
		// lost with the boundaries. Truncation shows at the transfer's end.
		x := append(append([]byte{}, vectorFramed...), tt.x...)
		if !errors.Is(tt.err, ErrTruncated) {
			x = append(x, vectorFramed...)
		}
		sizes, errs := collect(&r, [][]byte{x, vectorFramed}, []bool{true, false})
		if len(sizes) != 2 || len(errs) != 1 || !errors.Is(errs[0], tt.err) {
			t.Errorf("%s: packets %v, errors %v; want %v", tt.name, sizes, errs, tt.err)
		}
	}

	var r Reader
	if err := r.Init(true, make([]byte, MinCarry-1)); !errors.Is(err, ErrCarry) {
		t.Errorf("small carry: %v", err)
	}
}

// TestReaderSpanning splits packets across transfers at every offset.
func TestReaderSpanning(t *testing.T) {
	x := frame(t, true, 100, 0, 300)
	for cut := range len(x) + 1 {
		for cut2 := cut; cut2 <= len(x); cut2 += 37 {
			var r Reader
			if err := r.Init(true, make([]byte, 400)); err != nil {
				t.Fatal(err)
			}
			sizes, errs := collect(&r, [][]byte{x[:cut], x[cut:cut2], x[cut2:]}, []bool{true, true, false})
			if len(errs) != 0 || len(sizes) != 3 || sizes[0] != 100 || sizes[1] != 0 || sizes[2] != 300 {
				t.Fatalf("cut at %d and %d: %v, %v", cut, cut2, sizes, errs)
			}
		}
	}

	// A transfer that ended may not leave a partial packet; one that goes on
	// may not hold one longer than the carry buffer.
	var r Reader
	_ = r.Init(true, make([]byte, 400))
	if _, errs := collect(&r, [][]byte{x[:50]}, []bool{false}); len(errs) != 1 || !errors.Is(errs[0], ErrTruncated) {
		t.Errorf("ended transfer: %v", errs)
	}
	if _, errs := collect(&r, [][]byte{x[:20], x[20:30]}, []bool{true, false}); len(errs) != 1 || !errors.Is(errs[0], ErrTruncated) {
		t.Errorf("carried packet in an ended transfer: %v", errs)
	}
	_ = r.Init(true, make([]byte, MinCarry))
	if _, errs := collect(&r, [][]byte{x[:2], x[2:50]}, []bool{true, true}); len(errs) != 1 || !errors.Is(errs[0], ErrLength) {
		t.Errorf("packet longer than the carry: %v", errs)
	}
	if sizes, errs := collect(&r, [][]byte{vectorFramed}, []bool{false}); len(sizes) != 1 || len(errs) != 0 {
		t.Errorf("after errors: %v, %v", sizes, errs)
	}
	bad := append([]byte{}, vectorFramed...)
	bad[0] = 0
	if _, errs := collect(&r, [][]byte{bad[:3], bad[3:]}, []bool{true, false}); len(errs) != 1 || !errors.Is(errs[0], ErrDMTFID) {
		t.Errorf("carried header without the DMTF ID: %v", errs)
	}
}

func FuzzReader(f *testing.F) {
	f.Add(frame(f, true, 0, 64, 300), uint16(50), uint16(400), true)
	f.Add(vectorFramed, uint16(3), uint16(5), false)
	f.Fuzz(func(t *testing.T, b []byte, cut, cut2 uint16, spanning bool) {
		var r Reader
		if err := r.Init(spanning, make([]byte, 512)); err != nil {
			t.Fatal(err)
		}
		c := min(int(cut), len(b))
		c2 := max(c, min(int(cut2), len(b)))
		for i, x := range [][]byte{b[:c], b[c:c2], b[c2:]} {
			r.Push(x, i < 2)
			for range len(b) + 2 {
				p, err := r.Next()
				if err != nil {
					continue
				}
				if p == nil {
					break
				}
				if len(p) < mctp.HeaderSize || len(p) > 512-HeaderSize {
					t.Fatalf("packet of %d bytes", len(p))
				}
			}
		}
	})
}
