// SPDX-License-Identifier: Apache-2.0 OR MIT
// Copyright (c) The Kyanite Authors

package usb

import (
	"bytes"
	"errors"
	"testing"

	"src.kyanite.computer/dmtf/mctp"
)

var errEmpty = errors.New("no USB packet queued")

// pipe is one bulk endpoint pair direction: USB packets written are read in
// order.
type pipe struct {
	packets [][]byte
	limit   int // the maximum packet size the reader enforces
}

func (p *pipe) WritePacket(b []byte) (int, error) {
	p.packets = append(p.packets, bytes.Clone(b))
	return len(b), nil
}

func (p *pipe) ReadPacket(b []byte) (int, error) {
	if len(p.packets) == 0 {
		return 0, errEmpty
	}
	pkt := p.packets[0]
	if len(pkt) > len(b) || len(pkt) > p.limit {
		return 0, errors.New("babble")
	}
	p.packets = p.packets[1:]
	return copy(b, pkt), nil
}

func (p *pipe) sizes() []int {
	s := make([]int, len(p.packets))
	for i, b := range p.packets {
		s[i] = len(b)
	}
	return s
}

func newPort(t testing.TB, spanning bool, mps, buf int, link mctp.LinkAddr) *Port {
	t.Helper()
	p := &Port{Link: link, Spanning: spanning, MaxPacketSize: mps}
	if err := p.Init(make([]byte, buf), make([]byte, MaxSpanningPacket)); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestWritePacketization(t *testing.T) {
	for _, tt := range []struct {
		spanning bool
		mps      int
		transfer int
		want     []int
	}{
		{false, 512, 11, []int{11}},
		{false, 512, 512, []int{512}},
		{true, 64, 11, []int{11}},
		{true, 64, 64, []int{64, 0}},
		{true, 64, 150, []int{64, 64, 22}},
		{true, 64, 192, []int{64, 64, 64, 0}},
		{true, 512, 1024, []int{512, 512, 0}},
	} {
		var w pipe
		p := newPort(t, tt.spanning, tt.mps, tt.mps, mctp.LinkAddr{})
		if err := p.Write(&w, make([]byte, tt.transfer)); err != nil || !equalInts(w.sizes(), tt.want) {
			t.Errorf("%+v: %v, %v", tt, w.sizes(), err)
		}
	}
}

func equalInts(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// endpoint is an MCTP endpoint behind a Port, with the pipe it reads.
type endpoint struct {
	ep   mctp.Endpoint
	port *Port
	in   *pipe
}

func newNode(t testing.TB, eid mctp.EID, unit int, port *Port, in *pipe) *endpoint {
	t.Helper()
	n := &endpoint{port: port, in: in}
	err := n.ep.Init(mctp.Config{
		EID:  eid,
		Tags: 8,
		Reassembly: mctp.ReassemblerConfig{
			Buffers:             [][]byte{make([]byte, 8192)},
			MaxTransmissionUnit: unit,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// send fragments body into packets of unit bytes and sends each through
// from's port to out.
func send(t testing.TB, from *endpoint, out *pipe, to mctp.EID, unit int, body []byte) {
	t.Helper()
	f, err := from.ep.Request(mctp.Route{Destination: to, Link: from.port.Link, Unit: unit}, mctp.TypePLDM, false, body, 0)
	if err != nil {
		t.Fatal(err)
	}
	pkt := make([]byte, mctp.HeaderSize+unit)
	buf := make([]byte, MinPacket+unit)
	for !f.Done() {
		n, err := f.Next(pkt)
		if err != nil {
			t.Fatal(err)
		}
		if err := from.port.Send(out, buf, pkt[:n], from.port.Link); err != nil {
			t.Fatalf("Send: %v", err)
		}
	}
}

// receive reads packets at to until a message completes.
func receive(t testing.TB, to *endpoint) mctp.Message {
	t.Helper()
	for {
		pkt, from, err := to.port.Receive(to.in)
		if err != nil {
			t.Fatalf("Receive: %v", err)
		}
		m, ok, err := to.ep.Receive(pkt, from, 0)
		if err != nil {
			t.Fatalf("endpoint Receive: %v", err)
		}
		if ok {
			return m
		}
	}
}

// TestExchange sends multi-packet messages between a host and a device in
// both modes, with packets that need a zero-length USB packet and, at full
// speed with a small receive buffer, packets carried across buffer refills.
func TestExchange(t *testing.T) {
	hostLink := mctp.LinkAddr{Port: 1, Addr: 0x0301} // as the device sees the host
	devLink := mctp.LinkAddr{Port: 2, Addr: 0x0A01}  // as the host sees the device
	for _, tt := range []struct {
		name     string
		spanning bool
		mps, buf int
		unit     int
	}{
		{"high speed", false, 512, 512, MaxTransmissionUnit},
		{"spanning at high speed", true, 512, 4096, MaxSpanningTransmissionUnit},
		{"spanning at full speed", true, 64, 256, 1016},
		{"spanning at full speed, baseline", true, 64, 64, 64},
	} {
		toDev, toHost := &pipe{limit: tt.mps}, &pipe{limit: tt.mps}
		host := newNode(t, 0x08, tt.unit, newPort(t, tt.spanning, tt.mps, tt.buf, devLink), toHost)
		dev := newNode(t, 0x0A, tt.unit, newPort(t, tt.spanning, tt.mps, tt.buf, hostLink), toDev)

		body := make([]byte, 5000)
		for i := range body {
			body[i] = byte(i * 7)
		}
		send(t, host, toDev, 0x0A, tt.unit, body)
		if tt.spanning && (tt.unit+MinPacket)%tt.mps == 0 && !bytes.Contains(packetSizes(toDev), []byte{0}) {
			t.Errorf("%s: no zero-length packet in %v", tt.name, toDev.sizes())
		}
		m := receive(t, dev)
		if !bytes.Equal(m.Body, body) || m.Link != hostLink || m.Source != 0x08 {
			t.Fatalf("%s: device got %d bytes from %v %+v", tt.name, len(m.Body), m.Source, m.Link)
		}
		send(t, dev, toHost, 0x08, tt.unit, body[:300])
		if m := receive(t, host); !bytes.Equal(m.Body, body[:300]) || m.Link != devLink {
			t.Fatalf("%s: host got %d bytes from %+v", tt.name, len(m.Body), m.Link)
		}
		if len(toDev.packets)+len(toHost.packets) != 0 {
			t.Errorf("%s: USB packets left over", tt.name)
		}
	}
}

// packetSizes returns 0 for each zero-length packet in p and 1 otherwise.
func packetSizes(p *pipe) []byte {
	var b []byte
	for _, s := range p.sizes() {
		b = append(b, byte(min(s, 1)))
	}
	return b
}

// TestReceivePacked reads several packets of one transfer, as Linux packs
// them without spanning: exactly one full USB packet, no zero-length packet.
func TestReceivePacked(t *testing.T) {
	var w pipe
	w.limit = TransferSize
	// Without spanning a full USB packet ends the transfer, however large
	// the receive buffer.
	p := newPort(t, false, TransferSize, 4*TransferSize, mctp.LinkAddr{Port: 3})
	if err := p.Write(&w, frame(t, false, MaxTransmissionUnit, 241, 0)); err != nil || !equalInts(w.sizes(), []int{512}) {
		t.Fatalf("Write: %v, %v", w.sizes(), err)
	}
	for _, want := range []int{MaxTransmissionUnit, 241, 0} {
		pkt, from, err := p.Receive(&w)
		if err != nil || len(pkt) != mctp.HeaderSize+want || from != (mctp.LinkAddr{Port: 3}) {
			t.Fatalf("packet of %d: %d bytes, %+v, %v", want, len(pkt), from, err)
		}
	}
	if _, _, err := p.Receive(&w); !errors.Is(err, errEmpty) {
		t.Errorf("after the transfer: %v", err)
	}
}

// reader returns canned results.
type reader struct {
	n   int
	err error
}

func (r reader) ReadPacket([]byte) (int, error) { return r.n, r.err }

// writer accepts n bytes of each packet.
type writer struct {
	n   int
	err error
}

func (w writer) WritePacket([]byte) (int, error) { return w.n, w.err }

func TestPortErrors(t *testing.T) {
	for _, p := range []Port{
		{Spanning: true},
		{Spanning: true, MaxPacketSize: 1025},
		{MaxPacketSize: 64},
		{Spanning: true, MaxPacketSize: 1024},
	} {
		if err := p.Init(make([]byte, 512), make([]byte, MinCarry)); !errors.Is(err, ErrConfig) {
			t.Errorf("%+v: %v", p, err)
		}
	}
	var p Port
	p.Spanning, p.MaxPacketSize = true, 64
	if err := p.Init(make([]byte, 64), nil); !errors.Is(err, ErrCarry) {
		t.Errorf("no carry: %v", err)
	}

	link := mctp.LinkAddr{Port: 1}
	hs := newPort(t, false, 512, 512, link)
	fs := newPort(t, true, 64, 100, link)
	if len(fs.buf) != 64 {
		t.Errorf("receive buffer of %d bytes, want whole USB packets", len(fs.buf))
	}
	errWire := errors.New("wire")
	for _, tt := range []struct {
		name string
		err  error
		got  error
	}{
		{"other port", ErrPort, hs.Send(&pipe{}, make([]byte, 64), vectorPacket, mctp.LinkAddr{Port: 2})},
		{"other address", ErrPort, hs.Send(&pipe{}, make([]byte, 64), vectorPacket, mctp.LinkAddr{Port: 1, Addr: 1})},
		{"short buffer", ErrShortBuffer, hs.Send(&pipe{}, make([]byte, 10), vectorPacket, link)},
		{"long packet", ErrPacketSize, hs.Send(&pipe{}, make([]byte, 512), make([]byte, 252), link)},
		{"empty transfer", ErrTransfer, fs.Write(&pipe{}, nil)},
		{"transfer over a USB packet", ErrTransfer, hs.Write(&pipe{}, make([]byte, 513))},
		{"write error", errWire, fs.Write(writer{err: errWire}, make([]byte, 10))},
		{"short write", ErrShortWrite, fs.Write(writer{n: 63}, make([]byte, 100))},
	} {
		if !errors.Is(tt.got, tt.err) {
			t.Errorf("%s: %v, want %v", tt.name, tt.got, tt.err)
		}
	}

	for _, r := range []reader{{err: errWire}, {n: -1}, {n: 65}} {
		if _, _, err := fs.Receive(r); err == nil {
			t.Errorf("%+v: no error", r)
		}
	}
	bad := append([]byte{}, vectorFramed...)
	bad[1] = 0
	w := &pipe{limit: 512}
	_ = w.Write(bad)
	_ = w.Write(vectorFramed)
	if _, _, err := hs.Receive(w); !errors.Is(err, ErrDMTFID) {
		t.Errorf("bad header: %v", err)
	}
	if pkt, _, err := hs.Receive(w); err != nil || !bytes.Equal(pkt, vectorPacket) {
		t.Errorf("after a bad header: % x, %v", pkt, err)
	}
}

// Write is shorthand for queuing a whole transfer as one USB packet.
func (p *pipe) Write(b []byte) error {
	_, err := p.WritePacket(b)
	return err
}

// TestReceiveErrorDropsCarry checks that a transfer lost to a read error
// does not leave its start to be completed by the next one.
func TestReceiveErrorDropsCarry(t *testing.T) {
	x := frame(t, true, 100)
	w := &pipe{limit: 64}
	w.packets = [][]byte{x[:64]}
	p := newPort(t, true, 64, 64, mctp.LinkAddr{})
	if _, _, err := p.Receive(w); !errors.Is(err, errEmpty) {
		t.Fatalf("partial transfer: %v", err)
	}
	w.packets = [][]byte{x[64:]}
	if pkt, _, err := p.Receive(w); err == nil {
		t.Errorf("the end of a lost transfer completed a packet of %d bytes", len(pkt))
	}
}

// loopback queues USB packets of up to 64 bytes in fixed storage.
type loopback struct {
	b    [8][64]byte
	n    [8]int
	r, w int
}

func (l *loopback) WritePacket(b []byte) (int, error) {
	l.n[l.w%8] = copy(l.b[l.w%8][:], b)
	l.w++
	return len(b), nil
}

func (l *loopback) ReadPacket(b []byte) (int, error) {
	n := copy(b, l.b[l.r%8][:l.n[l.r%8]])
	l.r++
	return n, nil
}

func TestPortZeroAllocs(t *testing.T) {
	link := mctp.LinkAddr{Port: 1}
	p := newPort(t, true, 64, 64, link)
	var l loopback
	buf := make([]byte, 256)
	// 100 bytes framed: a full USB packet and a short one, carried across
	// the 64-byte receive buffer.
	pkt := append(append([]byte{}, vectorPacket...), make([]byte, 100-HeaderSize-len(vectorPacket))...)
	allocs := testing.AllocsPerRun(100, func() {
		if err := p.Send(&l, buf, pkt, link); err != nil {
			t.Fatal(err)
		}
		if got, _, err := p.Receive(&l); err != nil || len(got) != len(pkt) {
			t.Fatalf("%d bytes, %v", len(got), err)
		}
	})
	if allocs != 0 {
		t.Errorf("%v allocations per send and receive", allocs)
	}
}
