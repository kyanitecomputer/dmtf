// SPDX-License-Identifier: Apache-2.0 OR MIT
// Copyright (c) The Kyanite Authors

package smbus

import (
	"bytes"
	"context"
	"errors"
	"testing"

	"src.kyanite.computer/dmtf/mctp"
)

// wire is an in-memory I2C segment. Write queues a transfer for the target
// at its address; Receive pops it. It mimics a HAL controller that buffers
// transfers in target mode.
type wire struct {
	queue map[uint16][][]byte
	nacks int   // NACK this many writes before accepting
	err   error // returned by Write while nacks > 0
}

func newWire() *wire { return &wire{queue: map[uint16][][]byte{}} }

func (w *wire) Write(addr uint16, buf []byte) error {
	if w.nacks > 0 {
		w.nacks--
		return w.err
	}
	w.queue[addr] = append(w.queue[addr], bytes.Clone(buf))
	return nil
}

// target is the receive side of one controller on the wire.
type target struct {
	w    *wire
	addr uint16
}

func (t target) Receive(ctx context.Context, buf []byte) (int, uint16, error) {
	q := t.w.queue[t.addr]
	if len(q) == 0 {
		return 0, 0, context.DeadlineExceeded
	}
	t.w.queue[t.addr] = q[1:]
	n := copy(buf, q[0])
	return n, t.addr, nil
}

var errNACK = errors.New("nack")

// node is an MCTP endpoint on an SMBus port.
type node struct {
	ep   mctp.Endpoint
	port Port
	rx   target
}

func newNode(t *testing.T, w *wire, eid mctp.EID, addr uint8) *node {
	t.Helper()
	n := &node{port: Port{ID: 0, Addr: addr}, rx: target{w: w, addr: uint16(addr)}}
	err := n.ep.Init(mctp.Config{
		EID:  eid,
		Tags: 8,
		Reassembly: mctp.ReassemblerConfig{
			Buffers:             [][]byte{make([]byte, 2048)},
			MaxTransmissionUnit: MaxTransmissionUnit,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// transfer sends all packets of f from src over the wire and lets dst
// receive them, returning the completed message.
func transfer(t *testing.T, w *wire, f *mctp.Fragmenter, src, dst *node, to mctp.LinkAddr) mctp.Message {
	t.Helper()
	var pkt [mctp.HeaderSize + MaxTransmissionUnit]byte
	var frame, rxbuf [MaxFrame]byte
	for {
		n, err := f.Next(pkt[:])
		if err != nil || n == 0 {
			t.Fatalf("Next: %d, %v", n, err)
		}
		if err := src.port.Send(w, frame[:], pkt[:n], to); err != nil {
			t.Fatalf("Send: %v", err)
		}
		packet, from, err := dst.port.Receive(context.Background(), dst.rx, rxbuf[:])
		if err != nil {
			t.Fatalf("Receive: %v", err)
		}
		m, ok, err := dst.ep.Receive(packet, from, 0)
		if err != nil {
			t.Fatalf("endpoint Receive: %v", err)
		}
		if ok {
			return m
		}
	}
}

// TestPortExchange runs a multi-packet request and response between a bus
// owner at address 0x10 and a device at 0x1D, at the baseline and the
// largest transmission unit.
func TestPortExchange(t *testing.T) {
	for _, unit := range []int{mctp.BaselineTransmissionUnit, MaxTransmissionUnit} {
		w := newWire()
		owner, dev := newNode(t, w, 0x08, 0x10), newNode(t, w, 0x09, 0x1D)
		toDev := mctp.LinkAddr{Port: 0, Addr: 0x1D}

		reqBody := bytes.Repeat([]byte{0x11}, 600)
		f, err := owner.ep.Request(mctp.Route{Destination: 0x09, Link: toDev, Unit: unit}, mctp.TypePLDM, false, reqBody, 0)
		if err != nil {
			t.Fatal(err)
		}
		req := transfer(t, w, &f, owner, dev, toDev)
		if !bytes.Equal(req.Body, reqBody) || req.Link != (mctp.LinkAddr{Port: 0, Addr: 0x10}) {
			t.Fatalf("unit %d: request from %+v, %d bytes", unit, req.Link, len(req.Body))
		}

		rspBody := bytes.Repeat([]byte{0x22}, 300)
		r, err := dev.ep.Reply(req, false, rspBody, unit)
		if err != nil {
			t.Fatal(err)
		}
		rsp := transfer(t, w, &r, dev, owner, req.Link)
		if !bytes.Equal(rsp.Body, rspBody) || rsp.TagOwner {
			t.Fatalf("unit %d: response %d bytes, tag owner %v", unit, len(rsp.Body), rsp.TagOwner)
		}
	}
}

func TestPortRetries(t *testing.T) {
	retryNACK := func(err error) bool { return errors.Is(err, errNACK) }
	to := mctp.LinkAddr{Port: 0, Addr: 0x1D}
	var frame [MaxFrame]byte
	for _, tt := range []struct {
		name      string
		retryable func(error) bool
		nacks     int
		err       error
		writes    int
	}{
		{"no retries configured", nil, 1, errNACK, 1},
		{"retried until accepted", retryNACK, PacketRetries, nil, PacketRetries + 1},
		{"retries exhausted", retryNACK, PacketRetries + 1, errNACK, PacketRetries + 1},
		{"not retryable", func(error) bool { return false }, 3, errNACK, 1},
	} {
		w := newWire()
		w.nacks, w.err = tt.nacks, errNACK
		p := Port{ID: 0, Addr: 0x10, Retryable: tt.retryable}
		err := p.Send(w, frame[:], vectorPacket, to)
		if !errors.Is(err, tt.err) {
			t.Errorf("%s: %v, want %v", tt.name, err, tt.err)
		}
		if writes := tt.nacks - w.nacks + len(w.queue[0x1D]); writes != tt.writes {
			t.Errorf("%s: %d writes, want %d", tt.name, writes, tt.writes)
		}
	}
}

type badReceiver struct {
	n    int
	addr uint16
	err  error
}

func (r badReceiver) Receive(context.Context, []byte) (int, uint16, error) { return r.n, r.addr, r.err }

func TestPortErrors(t *testing.T) {
	p := Port{ID: 1, Addr: 0x10}
	var frame [MaxFrame]byte
	if err := p.Send(newWire(), frame[:], vectorPacket, mctp.LinkAddr{Port: 0, Addr: 0x1D}); !errors.Is(err, ErrPort) {
		t.Errorf("other port: %v", err)
	}
	if err := p.Send(newWire(), frame[:], vectorPacket, mctp.LinkAddr{Port: 1, Addr: 0x80}); !errors.Is(err, ErrAddress) {
		t.Errorf("address out of range: %v", err)
	}
	if err := p.Send(newWire(), frame[:5], vectorPacket, mctp.LinkAddr{Port: 1, Addr: 0x1D}); !errors.Is(err, ErrShortBuffer) {
		t.Errorf("short frame buffer: %v", err)
	}

	errBus := errors.New("bus error")
	for _, tt := range []struct {
		name string
		r    Receiver
		err  error
	}{
		{"receiver error", badReceiver{err: errBus}, errBus},
		{"negative length", badReceiver{n: -1, addr: 0x10}, ErrReceiveLength},
		{"length beyond buffer", badReceiver{n: MaxFrame + 1, addr: 0x10}, ErrReceiveLength},
		{"10-bit address", badReceiver{n: 0, addr: 0x200}, ErrAddress},
		{"empty transfer", badReceiver{n: 0, addr: 0x10}, ErrShortFrame},
	} {
		if _, _, err := p.Receive(context.Background(), tt.r, frame[:]); !errors.Is(err, tt.err) {
			t.Errorf("%s: %v, want %v", tt.name, err, tt.err)
		}
	}
}

// loopback hands every written frame straight back to Receive, without
// copying it anywhere else.
type loopback struct {
	frame [MaxFrame]byte
	n     int
	addr  uint16
}

func (l *loopback) Write(addr uint16, buf []byte) error {
	l.n, l.addr = copy(l.frame[:], buf), addr
	return nil
}

func (l *loopback) Receive(_ context.Context, buf []byte) (int, uint16, error) {
	return copy(buf, l.frame[:l.n]), l.addr, nil
}

func TestPortZeroAllocs(t *testing.T) {
	l := &loopback{}
	p := Port{ID: 0, Addr: 0x10}
	to := mctp.LinkAddr{Port: 0, Addr: 0x1D}
	ctx := context.Background()
	var frame, rxbuf [MaxFrame]byte
	allocs := testing.AllocsPerRun(100, func() {
		if err := p.Send(l, frame[:], vectorPacket, to); err != nil {
			panic(err)
		}
		packet, from, err := p.Receive(ctx, l, rxbuf[:])
		if err != nil || from.Addr != 0x10 || len(packet) != len(vectorPacket) {
			panic(err)
		}
	})
	if allocs != 0 {
		t.Errorf("Send and Receive allocated %.1f times per run, want 0", allocs)
	}
}
