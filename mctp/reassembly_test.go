// SPDX-License-Identifier: Apache-2.0 OR MIT
// Copyright (c) The Kyanite Authors

package mctp

import (
	"bytes"
	"errors"
	"testing"
	"time"
)

// pkt builds a packet from h and payload. Payloads of start packets include
// the message type byte.
func pkt(h Header, payload []byte) []byte {
	b := make([]byte, HeaderSize+len(payload))
	if _, err := h.Encode(b); err != nil {
		panic(err)
	}
	copy(b[HeaderSize:], payload)
	return b
}

// typed returns the message type byte for PLDM followed by body.
func typed(body []byte) []byte { return append([]byte{byte(TypePLDM)}, body...) }

func newReassembler(t *testing.T, slots, size int) *Reassembler {
	t.Helper()
	bufs := make([][]byte, slots)
	for i := range bufs {
		bufs[i] = make([]byte, size)
	}
	var r Reassembler
	if err := r.Init(ReassemblerConfig{Buffers: bufs, MaxTransmissionUnit: 128}); err != nil {
		t.Fatal(err)
	}
	return &r
}

// step is one packet fed to a Reassembler and the expected outcome.
type step struct {
	b    []byte
	from LinkAddr
	at   time.Duration
	err  error
	body []byte // expected complete message body, nil if none
}

func runSteps(t *testing.T, r *Reassembler, steps []step) {
	t.Helper()
	for i, s := range steps {
		p, err := NewPacket(s.b)
		if err != nil {
			t.Fatalf("step %d: %v", i, err)
		}
		m, ok, err := r.Accept(p, s.from, Time(s.at))
		if !errors.Is(err, s.err) {
			t.Fatalf("step %d: error = %v, want %v", i, err, s.err)
		}
		if ok != (s.body != nil) {
			t.Fatalf("step %d: complete = %v, want %v", i, ok, s.body != nil)
		}
		if ok && !bytes.Equal(m.Body, s.body) {
			t.Fatalf("step %d: body % x, want % x", i, m.Body, s.body)
		}
	}
}

var (
	bodyA = seqBody(63 + 64 + 9) // start (type byte + 63), middle (64), end (9) at unit 64
	hA    = Header{Destination: 0x09, Source: 0x20, TagOwner: true, Tag: 1}
)

// threePackets returns start, middle and end packets of bodyA from h, with
// the first sequence number seq.
func threePackets(h Header, seq uint8, body []byte) (s, m, e []byte) {
	h.Sequence, h.SOM, h.EOM = seq, true, false
	s = pkt(h, typed(body[:63]))
	h.Sequence, h.SOM = (seq+1)&3, false
	m = pkt(h, body[63:127])
	h.Sequence, h.EOM = (seq+2)&3, true
	e = pkt(h, body[127:])
	return s, m, e
}

func TestReassembly(t *testing.T) {
	s, m, e := threePackets(hA, 0, bodyA)
	s3, m3, e3 := threePackets(hA, 3, bodyA) // sequence wraps 3, 0, 1
	single := pkt(Header{Destination: 0x09, Source: 0x20, SOM: true, EOM: true, TagOwner: true, Tag: 1, Sequence: 2}, typed([]byte{1, 2, 3}))
	bodyB := bytes.Repeat([]byte{0xBB}, len(bodyA))
	sB, mB, eB := threePackets(hA, 1, bodyB)

	tests := []struct {
		name  string
		steps []step
	}{
		{"single packet", []step{{b: single, body: []byte{1, 2, 3}}}},
		{"start middle end", []step{{b: s}, {b: m}, {b: e, body: bodyA}}},
		{"sequence wraps", []step{{b: s3}, {b: m3}, {b: e3, body: bodyA}}},
		{"middle without start", []step{{b: m, err: ErrUnexpectedPacket}, {b: e, err: ErrUnexpectedPacket}}},
		{"missing middle", []step{{b: s}, {b: e, err: ErrSequence}, {b: m, err: ErrUnexpectedPacket}}},
		{"duplicate middle", []step{{b: s}, {b: m}, {b: m, err: ErrSequence}, {b: e, err: ErrUnexpectedPacket}}},
		{"new start restarts", []step{{b: s}, {b: m}, {b: sB}, {b: mB}, {b: eB, body: bodyB}}},
		{"single packet ends assembly", []step{{b: s}, {b: single, body: []byte{1, 2, 3}}, {b: m, err: ErrUnexpectedPacket}}},
		{"reuse after completion", []step{{b: s}, {b: m}, {b: e, body: bodyA}, {b: sB}, {b: mB}, {b: eB, body: bodyB}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			runSteps(t, newReassembler(t, 2, 256), tt.steps)
		})
	}
}

func TestReassemblyZeroCopy(t *testing.T) {
	r := newReassembler(t, 1, 256)
	b := pkt(Header{Destination: 0x09, Source: 0x20, SOM: true, EOM: true}, typed([]byte{1, 2, 3}))
	p, _ := NewPacket(b)
	m, ok, err := r.Accept(p, LinkAddr{}, 0)
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	if &m.Body[0] != &b[HeaderSize+1] {
		t.Error("single-packet message body is not the packet payload")
	}
	if r.Active() != 0 {
		t.Error("single-packet message used a reassembly buffer")
	}

	// Accept validates the packet itself.
	bad, _ := NewPacket([]byte{0x02, 0x09, 0x20, 0xC0, 0x00})
	if _, ok, err := r.Accept(bad, LinkAddr{}, 0); ok || !errors.Is(err, ErrHeaderVersion) {
		t.Errorf("Accept of an invalid packet: %v, %v", ok, err)
	}
}

func TestReassemblyTransmissionUnit(t *testing.T) {
	s, m, e := threePackets(hA, 0, bodyA)
	with := func(som, eom bool, seq uint8) Header {
		h := hA
		h.SOM, h.EOM, h.Sequence = som, eom, seq
		return h
	}
	shortStart := pkt(with(true, false, 0), typed(bodyA[:62])) // 63-byte payload, not the last packet
	shortMiddle := pkt(with(false, false, 1), bodyA[63:126])   // 63 bytes after a 64-byte start
	longEnd := pkt(with(false, true, 1), bodyA[63:128])        // 65 bytes after a 64-byte start
	oversize := pkt(with(false, false, 1), make([]byte, 129))  // above MaxTransmissionUnit

	tests := []struct {
		name  string
		steps []step
	}{
		{"start below baseline", []step{{b: shortStart, err: ErrTransmissionUnit}, {b: m, err: ErrUnexpectedPacket}}},
		{"middle differs from start", []step{{b: s}, {b: shortMiddle, err: ErrTransmissionUnit}, {b: e, err: ErrUnexpectedPacket}}},
		{"end longer than start", []step{{b: s}, {b: longEnd, err: ErrTransmissionUnit}}},
		// DSP0236 8.7: an unsupported transmission unit drops the packet
		// before assembly, so the message in progress survives.
		{"oversize packet ignored", []step{{b: s}, {b: oversize, err: ErrTransmissionUnit}, {b: m}, {b: e, body: bodyA}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			runSteps(t, newReassembler(t, 1, 256), tt.steps)
		})
	}
}

func TestReassemblyTooLarge(t *testing.T) {
	s, m, e := threePackets(hA, 0, bodyA)
	// A buffer that holds the start but not the middle packet.
	runSteps(t, newReassembler(t, 1, 100), []step{{b: s}, {b: m, err: ErrMessageTooLarge}, {b: e, err: ErrUnexpectedPacket}})
	// A buffer that does not hold the start packet.
	runSteps(t, newReassembler(t, 1, 62), []step{{b: s, err: ErrMessageTooLarge}, {b: m, err: ErrUnexpectedPacket}})
	// Exactly large enough.
	runSteps(t, newReassembler(t, 1, len(bodyA)), []step{{b: s}, {b: m}, {b: e, body: bodyA}})
	runSteps(t, newReassembler(t, 1, len(bodyA)-1), []step{{b: s}, {b: m}, {b: e, err: ErrMessageTooLarge}})
}

// TestReassemblyKeys checks that messages from different message termini
// assemble independently when their packets interleave.
func TestReassemblyKeys(t *testing.T) {
	bodyB := bytes.Repeat([]byte{0xBB}, len(bodyA))
	tests := []struct {
		name         string
		ha, hb       Header
		fromA, fromB LinkAddr
	}{
		{"source EID", hA, Header{Destination: 0x09, Source: 0x21, TagOwner: true, Tag: 1}, LinkAddr{}, LinkAddr{}},
		{"tag", hA, Header{Destination: 0x09, Source: 0x20, TagOwner: true, Tag: 2}, LinkAddr{}, LinkAddr{}},
		{"tag owner", hA, Header{Destination: 0x09, Source: 0x20, Tag: 1}, LinkAddr{}, LinkAddr{}},
		{"port", hA, hA, LinkAddr{Port: 0}, LinkAddr{Port: 1}},
		{"physical address of null source",
			Header{Destination: 0x09, Source: EIDNull, TagOwner: true},
			Header{Destination: 0x09, Source: EIDNull, TagOwner: true},
			LinkAddr{Addr: 0x10}, LinkAddr{Addr: 0x11}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			sa, ma, ea := threePackets(tt.ha, 0, bodyA)
			sb, mb, eb := threePackets(tt.hb, 2, bodyB)
			runSteps(t, newReassembler(t, 2, 256), []step{
				{b: sa, from: tt.fromA}, {b: sb, from: tt.fromB},
				{b: ma, from: tt.fromA}, {b: mb, from: tt.fromB},
				{b: eb, from: tt.fromB, body: bodyB}, {b: ea, from: tt.fromA, body: bodyA},
			})
		})
	}

	// The physical address does not matter when the source has an EID.
	s, m, e := threePackets(hA, 0, bodyA)
	runSteps(t, newReassembler(t, 1, 256), []step{
		{b: s, from: LinkAddr{Addr: 1}}, {b: m, from: LinkAddr{Addr: 2}}, {b: e, from: LinkAddr{Addr: 3}, body: bodyA},
	})
}

func TestReassemblyNoSlot(t *testing.T) {
	r := newReassembler(t, 2, 256)
	var ends [][]byte
	for i := range 3 {
		h := hA
		h.Source = EID(0x20 + i)
		s, m, e := threePackets(h, 0, bodyA)
		err := error(nil)
		if i == 2 {
			err = ErrNoSlot
		}
		runSteps(t, r, []step{{b: s, err: err}})
		if err == nil {
			runSteps(t, r, []step{{b: m}})
			ends = append(ends, e)
		}
	}
	if r.Active() != 2 {
		t.Fatalf("Active = %d, want 2", r.Active())
	}
	runSteps(t, r, []step{{b: ends[0], body: bodyA}})
	h := hA
	h.Source = 0x22
	s, _, _ := threePackets(h, 0, bodyA)
	runSteps(t, r, []step{{b: s}}) // a buffer is free again
}

func TestReassemblyTimeout(t *testing.T) {
	const timeout = DefaultReassemblyTimeout
	s, m, e := threePackets(hA, 0, bodyA)

	// The timeout runs from the last accepted packet.
	runSteps(t, newReassembler(t, 1, 256), []step{
		{b: s, at: 0}, {b: m, at: timeout - 1}, {b: e, at: 2*timeout - 2, body: bodyA},
	})
	runSteps(t, newReassembler(t, 1, 256), []step{
		{b: s, at: 0}, {b: m, at: timeout, err: ErrUnexpectedPacket},
	})

	r := newReassembler(t, 1, 256)
	if _, ok := r.NextDeadline(); ok {
		t.Error("NextDeadline reports a deadline with nothing in progress")
	}
	runSteps(t, r, []step{{b: s, at: 5}})
	if d, ok := r.NextDeadline(); !ok || d != Time(5).Add(timeout) {
		t.Errorf("NextDeadline = %v, %v; want %v", d, ok, Time(5).Add(timeout))
	}
	if n := r.Expire(Time(5).Add(timeout - 1)); n != 0 {
		t.Errorf("Expire before the deadline dropped %d", n)
	}
	if n := r.Expire(Time(5).Add(timeout)); n != 1 || r.Active() != 0 {
		t.Errorf("Expire at the deadline dropped %d, %d active", n, r.Active())
	}

	// An expired assembly frees its buffer for a new message without Expire.
	h := hA
	h.Source = 0x30
	s2, m2, e2 := threePackets(h, 0, bodyA)
	runSteps(t, newReassembler(t, 1, 256), []step{
		{b: s, at: 0}, {b: s2, at: timeout}, {b: m2, at: timeout}, {b: e2, at: timeout, body: bodyA},
	})
}

func TestReassemblerInit(t *testing.T) {
	buf := [][]byte{make([]byte, 10)}
	for _, c := range []ReassemblerConfig{
		{MaxTransmissionUnit: 64},
		{Buffers: buf, MaxTransmissionUnit: 63},
		{Buffers: buf, MaxTransmissionUnit: 64, Timeout: -1},
	} {
		var r Reassembler
		if err := r.Init(c); !errors.Is(err, ErrConfig) {
			t.Errorf("Init(%+v) = %v, want ErrConfig", c, err)
		}
	}
}

// FuzzReassembler feeds arbitrary packet sequences to a Reassembler. It must
// never panic, never return a body larger than its buffers, and never keep
// more assemblies than it has buffers.
func FuzzReassembler(f *testing.F) {
	s, m, e := threePackets(hA, 0, bodyA)
	var seed []byte
	for _, b := range [][]byte{s, m, e} {
		seed = append(seed, byte(len(b)))
		seed = append(seed, b...)
	}
	f.Add(seed)
	f.Fuzz(func(t *testing.T, data []byte) {
		r := newReassembler(t, 2, 200)
		now := Time(0)
		for len(data) > 1 {
			n := int(data[0])
			data = data[1:]
			n = min(n, len(data))
			p, err := NewPacket(data[:n])
			data = data[n:]
			now += Time(time.Millisecond)
			if err != nil {
				continue
			}
			msg, ok, err := r.Accept(p, LinkAddr{Port: uint8(n & 1)}, now)
			if ok && (err != nil || len(msg.Body) > 200) {
				t.Fatalf("complete message with error %v, %d bytes", err, len(msg.Body))
			}
			if r.Active() > 2 {
				t.Fatalf("%d active assemblies", r.Active())
			}
		}
	})
}
