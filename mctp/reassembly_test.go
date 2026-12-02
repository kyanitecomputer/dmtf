// SPDX-License-Identifier: Apache-2.0 OR MIT
// Copyright (c) The Kyanite Authors

package mctp

import (
	"bytes"
	"errors"
	"math/rand/v2"
	"slices"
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
	sizes := make([]int, slots)
	for i := range sizes {
		sizes[i] = size
	}
	return newReassemblerSizes(t, 0, sizes...)
}

// newReassemblerSizes returns a Reassembler with one buffer of each size and
// the given MaxPerLink.
func newReassemblerSizes(t *testing.T, perLink int, sizes ...int) *Reassembler {
	t.Helper()
	bufs := make([][]byte, len(sizes))
	for i, n := range sizes {
		bufs[i] = make([]byte, n)
	}
	var r Reassembler
	if err := r.Init(ReassemblerConfig{Buffers: bufs, MaxTransmissionUnit: 128, MaxPerLink: perLink}); err != nil {
		t.Fatal(err)
	}
	return &r
}

// messageSteps returns the steps that send body from h over from, split at
// the baseline transmission unit, with the first n packets only if n > 0. The
// last step of a whole message expects the body back.
func messageSteps(t *testing.T, h Header, from LinkAddr, body []byte, n int) []step {
	t.Helper()
	f, err := NewFragmenter(h, TypePLDM, false, body, BaselineTransmissionUnit)
	if err != nil {
		t.Fatal(err)
	}
	pkts := fragmentAll(t, &f, BaselineTransmissionUnit)
	steps := make([]step, len(pkts))
	for i, b := range pkts {
		steps[i] = step{b: b, from: from}
	}
	if n > 0 {
		return steps[:n]
	}
	steps[len(steps)-1].body = body
	return steps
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
			runSteps(t, newReassemblerSizes(t, 2, 256, 256, 256), []step{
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
	r := newReassemblerSizes(t, 2, 256, 256, 256)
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

func reqHdr(src EID, tag uint8) Header {
	return Header{Destination: 0x09, Source: src, TagOwner: true, Tag: tag}
}

func rspHdr(src EID, tag uint8) Header {
	return Header{Destination: 0x09, Source: src, Tag: tag}
}

// joined concatenates step lists.
func joined(lists ...[]step) []step {
	var all []step
	for _, l := range lists {
		all = append(all, l...)
	}
	return all
}

// TestReassemblyBufferChoice checks that a message is dropped as too large
// only when no free buffer holds it when it starts or outgrows its own.
func TestReassemblyBufferChoice(t *testing.T) {
	var l LinkAddr
	big, mid := seqBody(600), bytes.Repeat([]byte{0xBB}, 150)
	a := func(n int) []step { return messageSteps(t, rspHdr(0x20, 1), l, big, n) }
	b := func(n int) []step { return messageSteps(t, rspHdr(0x21, 1), l, mid, n) }

	runSteps(t, newReassemblerSizes(t, 0, 100, 1000), a(0))
	runSteps(t, newReassemblerSizes(t, 0, 1000, 100), a(0))

	t.Run("outgrows a small buffer while the large one is busy", func(t *testing.T) {
		bs := b(0)
		bs[1].err, bs[2].err, bs[2].body = ErrMessageTooLarge, ErrUnexpectedPacket, nil
		runSteps(t, newReassemblerSizes(t, 0, 100, 1000), joined(a(1), bs, a(0)[1:]))
	})
	t.Run("moves to a larger buffer that became free", func(t *testing.T) {
		r := newReassemblerSizes(t, 0, 100, 1000)
		runSteps(t, r, joined(a(1), b(1), a(0)[1:], b(0)[1:]))
		if r.Active() != 0 {
			t.Errorf("Active = %d after both messages", r.Active())
		}
	})
	t.Run("moves into a buffer that fits exactly", func(t *testing.T) {
		exact := seqBody(63 + 64)
		y := messageSteps(t, rspHdr(0x21, 1), l, bytes.Repeat([]byte{0xCC}, 63+64), 0)
		x := messageSteps(t, rspHdr(0x20, 1), l, exact, 0)
		runSteps(t, newReassemblerSizes(t, 0, 100, 127), joined(y[:1], x[:1], y[1:], x[1:]))
	})
	t.Run("a restart takes the large buffer", func(t *testing.T) {
		restart := messageSteps(t, rspHdr(0x21, 1), l, big, 0)
		runSteps(t, newReassemblerSizes(t, 0, 100, 1000), joined(a(1), b(1), a(0)[1:], restart))
	})
	t.Run("no move without a larger free buffer", func(t *testing.T) {
		long := a(0)
		long[3].err, long[3].body = ErrMessageTooLarge, nil // 63 + 3*64 bytes do not fit 200
		for i := 4; i < len(long); i++ {
			long[i].err, long[i].body = ErrUnexpectedPacket, nil
		}
		runSteps(t, newReassemblerSizes(t, 0, 200, 200), long)
	})
	t.Run("equal buffers go in order", func(t *testing.T) {
		r := newReassemblerSizes(t, 0, 200, 200, 200)
		runSteps(t, r, a(1))
		if !r.slots[0].active || r.slots[1].active {
			t.Errorf("first message is in the wrong buffer: %v %v", r.slots[0].active, r.slots[1].active)
		}
	})
}

// TestReassemblyRequestLimits checks which messages the limits keep out, for
// small numbers of buffers.
// TestReassemblyGrowExpires checks that a message that outgrows its buffer
// may move to one whose assembly timed out, though nothing has dropped it.
func TestReassemblyGrowExpires(t *testing.T) {
	const timeout = DefaultReassemblyTimeout
	var l LinkAddr
	for _, tt := range []struct {
		name   string
		second time.Duration
		err    error
	}{
		{"the other assembly timed out", timeout, nil},
		{"the other assembly is alive", timeout - 1, ErrMessageTooLarge},
	} {
		t.Run(tt.name, func(t *testing.T) {
			big := seqBody(250)
			y := messageSteps(t, rspHdr(0x21, 1), l, seqBody(500), 1) // takes the 300 byte buffer
			x := messageSteps(t, rspHdr(0x20, 1), l, big, 0)          // starts in the 100 byte one
			x[0].at = timeout / 2
			for i := 1; i < len(x); i++ {
				x[i].at = tt.second
			}
			if tt.err != nil {
				x[1].err = tt.err
				for i := 2; i < len(x); i++ {
					x[i].err, x[i].body = ErrUnexpectedPacket, nil
				}
			}
			runSteps(t, newReassemblerSizes(t, 0, 100, 300), joined(y, x))
		})
	}
}

// TestReassemblyRequestsHeldIgnoresResponses checks that responses do not
// count against the buffers requests may hold, in all or from one link.
func TestReassemblyRequestsHeldIgnoresResponses(t *testing.T) {
	l := LinkAddr{Port: 1, Addr: 4}
	r := newReassemblerSizes(t, 0, 200, 200, 200) // requests may hold two, one per link
	runSteps(t, r, joined(
		messageSteps(t, rspHdr(0x20, 1), l, seqBody(100), 1),
		messageSteps(t, rspHdr(0x21, 1), l, seqBody(100), 1),
	))
	if all, one := r.requestsHeld(l); all != 0 || one != 0 {
		t.Errorf("responses count as requests: %d, %d from the link", all, one)
	}
	runSteps(t, r, messageSteps(t, reqHdr(0x22, 1), l, seqBody(100), 1))
	if all, one := r.requestsHeld(l); all != 1 || one != 1 {
		t.Errorf("one request counts as %d, %d from the link", all, one)
	}
}

// TestReassemblyModel runs random interleaved messages through buffers of
// different sizes next to a model of the documented rule, and compares every
// outcome and every completed body. Only responses are sent, so the limits on
// requests do not apply.
func TestReassemblyModel(t *testing.T) {
	type mslot struct {
		used     bool
		key      terminus
		data     []byte
		deadline Time
		next     uint8
		unit     int
	}
	sizes := []int{100, 300, 200, 300}
	rng := rand.New(rand.NewPCG(1, 2))
	bufs := make([][]byte, len(sizes))
	model := make([]mslot, len(sizes))
	for i, n := range sizes {
		bufs[i] = make([]byte, n)
	}
	const timeout = 50 * time.Millisecond
	var r Reassembler
	if err := r.Init(ReassemblerConfig{Buffers: bufs, MaxTransmissionUnit: 64, Timeout: timeout}); err != nil {
		t.Fatal(err)
	}
	largestFree := func() int {
		best := -1
		for i := range model {
			if !model[i].used && (best < 0 || sizes[i] > sizes[best]) {
				best = i
			}
		}
		return best
	}
	type script struct {
		pkts [][]byte
		body []byte
		next int
	}
	scripts := map[uint8]*script{}
	now := Time(0)
	var completed, tooLarge, noSlot int
	for range 20000 {
		now = now.Add(time.Duration(rng.IntN(15)) * time.Millisecond)
		src := uint8(rng.IntN(5))
		l := LinkAddr{Addr: uint64(src)}
		sc := scripts[src]
		if sc == nil || sc.next == len(sc.pkts) || rng.IntN(25) == 0 {
			body := seqBody(1 + rng.IntN(450))
			for i := range body {
				body[i] ^= byte(rng.IntN(256))
			}
			f, err := NewFragmenter(Header{Destination: 0x09, Source: 0x20 + EID(src), Tag: uint8(rng.IntN(2)), Sequence: uint8(rng.IntN(4))},
				TypePLDM, false, body, BaselineTransmissionUnit)
			if err != nil {
				t.Fatal(err)
			}
			sc = &script{pkts: fragmentAll(t, &f, BaselineTransmissionUnit), body: body}
			scripts[src] = sc
		}
		if sc.next > 0 && rng.IntN(20) == 0 {
			sc.next++ // lose a packet
		}
		if sc.next >= len(sc.pkts) {
			continue
		}
		b := sc.pkts[sc.next]
		sc.next++
		p, err := NewPacket(b)
		if err != nil {
			t.Fatal(err)
		}
		key := terminusOf(p, l)
		payload := p.Payload()

		for i := range model {
			if model[i].used && !now.Before(model[i].deadline) {
				model[i].used = false
			}
		}
		var wantErr error
		var wantBody []byte
		find := -1
		for i := range model {
			if model[i].used && model[i].key == key {
				find = i
			}
		}
		switch {
		case p.SOM():
			if find >= 0 {
				model[find].used = false
			}
			if p.EOM() {
				wantBody = payload[1:]
				break
			}
			i := largestFree()
			switch {
			case i < 0:
				wantErr = ErrNoSlot
			case len(payload)-1 > sizes[i]:
				wantErr = ErrMessageTooLarge
			default:
				model[i] = mslot{used: true, key: key, data: append([]byte(nil), payload[1:]...),
					deadline: now.Add(timeout), next: (p.Sequence() + 1) & 3, unit: len(payload)}
			}
		case find < 0:
			wantErr = ErrUnexpectedPacket
		case p.Sequence() != model[find].next:
			model[find].used = false
			wantErr = ErrSequence
		default:
			m := &model[find]
			if len(m.data)+len(payload) > sizes[find] {
				model[find].used = false // the slot is free for the move
				to := largestFree()
				if to < 0 || len(m.data)+len(payload) > sizes[to] {
					wantErr = ErrMessageTooLarge
					break
				}
				model[to], *m = *m, mslot{}
				m = &model[to]
				m.used = true
			}
			m.data = append(m.data, payload...)
			m.next, m.deadline = (m.next+1)&3, now.Add(timeout)
			if p.EOM() {
				wantBody = m.data
				m.used = false
			}
		}
		msg, ok, err := r.Accept(p, l, now)
		if !errors.Is(err, wantErr) || (wantErr == nil && err != nil) {
			t.Fatalf("packet %d of source %d at %v: error %v, want %v", sc.next-1, src, now, err, wantErr)
		}
		if ok != (wantBody != nil) || ok && !bytes.Equal(msg.Body, wantBody) {
			t.Fatalf("packet %d of source %d at %v: complete %v, body %d bytes, want %d", sc.next-1, src, now, ok, len(msg.Body), len(wantBody))
		}
		if ok && len(wantBody) > len(payload) {
			completed++
		}
		if errors.Is(wantErr, ErrMessageTooLarge) {
			tooLarge++
		}
		if errors.Is(wantErr, ErrNoSlot) {
			noSlot++
		}
	}
	if completed < 500 || tooLarge < 100 || noSlot < 30 {
		t.Errorf("weak run: %d multi-packet messages completed, %d too large, %d without a slot", completed, tooLarge, noSlot)
	}
}

func TestReassemblyRequestLimits(t *testing.T) {
	l1, l2, l3 := LinkAddr{Addr: 1}, LinkAddr{Addr: 2}, LinkAddr{Addr: 3}
	body := seqBody(100)
	first := func(h Header, from LinkAddr, err error) []step {
		st := messageSteps(t, h, from, body, 1)
		st[0].err = err
		return st
	}
	req := func(src EID, tag uint8, from LinkAddr, err error) []step { return first(reqHdr(src, tag), from, err) }
	rsp := func(src EID, tag uint8, from LinkAddr, err error) []step { return first(rspHdr(src, tag), from, err) }

	tests := []struct {
		name    string
		buffers int
		perLink int
		steps   []step
	}{
		{"one buffer: nothing is isolated", 1, 0, joined(
			req(0x20, 1, l1, nil), req(0x21, 1, l2, ErrNoSlot), rsp(0x22, 1, l3, ErrNoSlot))},
		{"two buffers: responses are safe from requests", 2, 0, joined(
			req(0x20, 1, l1, nil), req(0x21, 1, l2, ErrNoSlot), rsp(0x22, 1, l2, nil))},
		{"two buffers: one neighbour keeps the others out", 2, 0, joined(
			req(0x20, 1, l1, nil), req(0x21, 1, l2, ErrNoSlot), req(0x22, 1, l3, ErrNoSlot))},
		{"three buffers: one neighbour holds one of two", 3, 0, joined(
			req(0x20, 1, l1, nil), req(0x20, 2, l1, ErrNoSlot), req(0x21, 1, l2, nil),
			req(0x22, 1, l3, ErrNoSlot), rsp(0x23, 1, l3, nil))},
		{"three buffers: a bridge's EIDs share the limit", 3, 0, joined(
			req(0x20, 1, l1, nil), req(0x21, 1, l1, ErrNoSlot), req(0x22, 1, l2, nil))},
		{"three buffers: the limit can be raised", 3, 2, joined(
			req(0x20, 1, l1, nil), req(0x21, 1, l1, nil), req(0x22, 1, l2, ErrNoSlot))},
		{"four buffers: one neighbour leaves one", 4, 0, joined(
			req(0x20, 1, l1, nil), req(0x20, 2, l1, nil), req(0x20, 3, l1, ErrNoSlot), req(0x21, 1, l2, nil))},
		{"a restart does not count twice", 3, 0, joined(
			req(0x20, 1, l1, nil), req(0x20, 1, l1, nil), req(0x21, 1, l2, nil))},
		{"the same terminus on another port is another neighbour", 3, 0, joined(
			req(0x20, 1, l1, nil), req(0x20, 1, LinkAddr{Port: 1, Addr: 1}, nil))},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			sizes := make([]int, tt.buffers)
			for i := range sizes {
				sizes[i] = 256
			}
			runSteps(t, newReassemblerSizes(t, tt.perLink, sizes...), tt.steps)
		})
	}

	t.Run("limits end with the message", func(t *testing.T) {
		r := newReassemblerSizes(t, 0, 256, 256, 256)
		whole := messageSteps(t, reqHdr(0x20, 1), l1, body, 0)
		runSteps(t, r, joined(whole, whole, req(0x20, 2, l1, nil)))
		runSteps(t, r, req(0x20, 3, l1, ErrNoSlot))
	})
	t.Run("a timeout frees the neighbour's share", func(t *testing.T) {
		r := newReassemblerSizes(t, 0, 256, 256, 256)
		runSteps(t, r, req(0x20, 1, l1, nil))
		late := req(0x20, 2, l1, nil)
		late[0].at = DefaultReassemblyTimeout
		runSteps(t, r, late)
	})
	t.Run("a hostile neighbour that keeps sending holds only its share", func(t *testing.T) {
		r := newReassemblerSizes(t, 0, 256, 256, 256)
		for i := range 20 {
			at := time.Duration(i) * 900 * time.Millisecond
			keep := req(0x20, 0, l1, nil)
			more := req(0x20, 1, l1, ErrNoSlot)
			keep[0].at, more[0].at = at, at
			runSteps(t, r, joined(keep, more))
		}
		victim := req(0x21, 1, l2, nil)
		victim[0].at = 20 * 900 * time.Millisecond
		runSteps(t, r, victim)
	})
}

// TestReassemblyDefaults checks the limits MaxPerLink zero selects.
func TestReassemblyDefaults(t *testing.T) {
	for _, tt := range []struct{ buffers, requests, perLink int }{
		{1, 1, 1}, {2, 1, 1}, {3, 2, 1}, {4, 3, 2}, {5, 4, 2}, {8, 7, 4},
	} {
		r := newReassembler(t, tt.buffers, 64)
		if r.requests != tt.requests || r.maxPerLink != tt.perLink {
			t.Errorf("%d buffers: requests %d, per link %d; want %d, %d",
				tt.buffers, r.requests, r.maxPerLink, tt.requests, tt.perLink)
		}
	}
	var r Reassembler
	err := r.Init(ReassemblerConfig{Buffers: [][]byte{make([]byte, 10)}, MaxTransmissionUnit: 64, MaxPerLink: -1})
	if !errors.Is(err, ErrConfig) {
		t.Errorf("Init with MaxPerLink -1: %v, want ErrConfig", err)
	}
}

// FuzzReassembler feeds arbitrary packet sequences to a Reassembler. It must
// never panic, never return a body larger than its buffers, never keep more
// assemblies than it has buffers, and never let requests exceed their limits.
func FuzzReassembler(f *testing.F) {
	s, m, e := threePackets(hA, 0, bodyA)
	var seed []byte
	for _, b := range [][]byte{s, m, e} {
		seed = append(seed, byte(len(b)))
		seed = append(seed, b...)
	}
	f.Add(seed)
	f.Fuzz(func(t *testing.T, data []byte) {
		r := newReassemblerSizes(t, 0, 100, 200, 300, 200)
		now := Time(0)
		// The bodies the packets accepted so far add up to, by message
		// terminus; every message returned must be one of them.
		want := map[terminus][]byte{}
		for len(data) > 1 {
			n := int(data[0])
			data = data[1:]
			n = min(n, len(data))
			p, err := NewPacket(data[:n])
			data = data[n:]
			now += Time(time.Millisecond)
			if err != nil || p.Validate() != nil || len(p.Payload()) > r.maxUnit {
				continue
			}
			link := LinkAddr{Port: uint8(n & 1), Addr: uint64(n >> 1 & 3)}
			key, payload := terminusOf(p, link), p.Payload()
			msg, ok, err := r.Accept(p, link, now)
			prev, have := want[key]
			switch {
			case p.SOM():
				delete(want, key)
				if ok && !bytes.Equal(msg.Body, payload[1:]) {
					t.Fatalf("single-packet message body % x, want % x", msg.Body, payload[1:])
				}
				if err == nil && !ok {
					want[key] = append([]byte(nil), payload[1:]...)
				}
			case err != nil:
				delete(want, key)
			case !have:
				t.Fatalf("packet accepted with no assembly for %+v", key)
			case ok:
				delete(want, key)
				if body := slices.Concat(prev, payload); !bytes.Equal(msg.Body, body) {
					t.Fatalf("message body % x, want % x", msg.Body, body)
				}
			default:
				want[key] = append(prev, payload...)
			}
			for port := range uint8(2) {
				for addr := range uint64(4) {
					all, one := r.requestsHeld(LinkAddr{Port: port, Addr: addr})
					if all > r.requests || one > r.maxPerLink {
						t.Fatalf("requests hold %d buffers, %d from one link", all, one)
					}
				}
			}
		}
	})
}
