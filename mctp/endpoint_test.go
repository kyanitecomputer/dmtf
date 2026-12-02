// SPDX-License-Identifier: Apache-2.0 OR MIT
// Copyright (c) The Kyanite Authors

package mctp

import (
	"bytes"
	"errors"
	"math"
	"testing"
	"time"
)

// Two endpoints on one bus (port 0): A at physical address 0x10, B at 0x11.
var (
	linkA = LinkAddr{Port: 0, Addr: 0x10}
	linkB = LinkAddr{Port: 0, Addr: 0x11}
	linkC = LinkAddr{Port: 0, Addr: 0x12}
)

func newEndpoint(t testing.TB, eid EID, tags int) *Endpoint {
	t.Helper()
	var e Endpoint
	err := e.Init(Config{
		EID:  eid,
		Tags: tags,
		Reassembly: ReassemblerConfig{
			Buffers:             [][]byte{make([]byte, 1024), make([]byte, 1024)},
			MaxTransmissionUnit: 250,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return &e
}

// deliver sends every packet of f to rx as arriving from from, and returns
// the message the last packet completed.
func deliver(t testing.TB, f *Fragmenter, rx *Endpoint, from LinkAddr, now Time) (Message, error) {
	t.Helper()
	var buf [HeaderSize + 250]byte
	for {
		n, err := f.Next(buf[:])
		if err != nil {
			t.Fatalf("Next: %v", err)
		}
		if n == 0 {
			t.Fatal("fragmenter finished without completing a message")
		}
		m, ok, err := rx.Receive(buf[:n], from, now)
		if err != nil || ok {
			if !f.Done() && err == nil {
				t.Fatal("message completed before the last packet")
			}
			return m, err
		}
	}
}

func route(eid EID, link LinkAddr) Route { return Route{Destination: eid, Link: link, Unit: 64} }

func request(t testing.TB, from *Endpoint, to Route, body []byte, now Time) Fragmenter {
	t.Helper()
	f, err := from.Request(to, TypePLDM, false, body, now)
	if err != nil {
		t.Fatalf("Request: %v", err)
	}
	return f
}

func TestEndpointRequestReply(t *testing.T) {
	a, b := newEndpoint(t, 0x08, 8), newEndpoint(t, 0x09, 8)
	reqBody, rspBody := seqBody(200), bytes.Repeat([]byte{0x5A}, 150)

	f := request(t, a, route(0x09, linkB), reqBody, 0)
	req, err := deliver(t, &f, b, linkA, 1)
	if err != nil {
		t.Fatal(err)
	}
	if req.Source != 0x08 || req.Destination != 0x09 || !req.TagOwner || req.Type != TypePLDM || req.Link != linkA {
		t.Errorf("request %+v", req)
	}
	if !bytes.Equal(req.Body, reqBody) {
		t.Error("request body differs")
	}

	r, err := b.Reply(req, true, rspBody, 64)
	if err != nil {
		t.Fatal(err)
	}
	if h := r.Header(); h.Destination != 0x08 || h.Source != 0x09 || h.TagOwner || h.Tag != req.Tag {
		t.Errorf("reply header %+v", h)
	}
	rsp, err := deliver(t, &r, a, linkB, 2)
	if err != nil {
		t.Fatal(err)
	}
	if rsp.TagOwner || rsp.Tag != req.Tag || rsp.Type != TypePLDM || !rsp.IC || !bytes.Equal(rsp.Body, rspBody) {
		t.Errorf("response %+v", rsp)
	}

	// The response released the tag: a duplicate is unexpected.
	r2, _ := b.Reply(req, false, rspBody, 64)
	if _, err := deliver(t, &r2, a, linkB, 3); !errors.Is(err, ErrUnexpectedResponse) {
		t.Errorf("duplicate response: %v, want ErrUnexpectedResponse", err)
	}
	if s := a.Stats(); s.Messages != 1 || s.Unexpected != 1 {
		t.Errorf("A stats %+v", s)
	}
	if s := b.Stats(); s.Messages != 1 || s.Packets != uint32(PacketCount(len(reqBody), 64)) {
		t.Errorf("B stats %+v", s)
	}
}

func TestEndpointUnsolicitedResponse(t *testing.T) {
	a, b := newEndpoint(t, 0x08, 8), newEndpoint(t, 0x09, 8)
	fake := Message{Source: 0x08, Link: linkA, TagOwner: true, Tag: 3, Type: TypePLDM}
	r, _ := b.Reply(fake, false, []byte{1}, 64)
	if _, err := deliver(t, &r, a, linkB, 0); !errors.Is(err, ErrUnexpectedResponse) {
		t.Errorf("unsolicited response: %v", err)
	}
	// A multi-packet one is rejected at its first packet and uses no buffer.
	r, _ = b.Reply(fake, false, seqBody(300), 64)
	first := fragmentAll(t, &r, 64)[0]
	if _, _, err := a.Receive(first, linkB, 0); !errors.Is(err, ErrUnexpectedResponse) {
		t.Errorf("first packet of an unsolicited response: %v", err)
	}
	if a.rx.Active() != 0 {
		t.Error("unsolicited response occupies a reassembly buffer")
	}
}

func TestEndpointNoSlot(t *testing.T) {
	a := newEndpoint(t, 0x08, 8) // two reassembly buffers
	for i := range 3 {
		h := Header{Destination: 0x08, Source: EID(0x20 + i), TagOwner: true}
		s, _, _ := threePackets(h, 0, bodyA)
		var want error
		if i == 2 {
			want = ErrNoSlot
		}
		if _, _, err := a.Receive(s, linkB, 0); !errors.Is(err, want) {
			t.Errorf("start %d: %v, want %v", i, err, want)
		}
	}
	if s := a.Stats(); s.NoSlot != 1 {
		t.Errorf("NoSlot = %d", s.NoSlot)
	}
	if d, ok := a.NextDeadline(); !ok || d != Time(0).Add(DefaultReassemblyTimeout) {
		t.Errorf("NextDeadline with assemblies only = %v, %v", d, ok)
	}
	// Both kinds of deadline are pending; the assemblies expire first.
	request(t, a, route(0x09, linkB), nil, 0)
	if d, ok := a.NextDeadline(); !ok || d != Time(0).Add(DefaultReassemblyTimeout) {
		t.Errorf("NextDeadline = %v, %v", d, ok)
	}
	a.Expire(Time(DefaultReassemblyTimeout))
	if d, ok := a.NextDeadline(); !ok || d != Time(0).Add(DefaultTagTimeout) {
		t.Errorf("NextDeadline after assemblies expired = %v, %v", d, ok)
	}
	if s := a.Stats(); s.AssemblyTimeouts != 2 {
		t.Errorf("AssemblyTimeouts = %d", s.AssemblyTimeouts)
	}
}

func TestTimeAdd(t *testing.T) {
	for _, tt := range []struct {
		t    Time
		d    time.Duration
		want Time
	}{
		{5, 3, 8},
		{5, -3, 2},
		{math.MaxInt64 - 1, 2, math.MaxInt64},
		{math.MinInt64 + 1, -2, math.MinInt64},
	} {
		if got := tt.t.Add(tt.d); got != tt.want {
			t.Errorf("%d.Add(%d) = %d, want %d", tt.t, tt.d, got, tt.want)
		}
	}
	if !Time(1).Before(2) || Time(2).Before(2) {
		t.Error("Before")
	}
}

func TestEndpointTagTimeout(t *testing.T) {
	const timeout = DefaultTagTimeout
	a, b := newEndpoint(t, 0x08, 8), newEndpoint(t, 0x09, 8)

	respond := func(at time.Duration, body []byte, splitAt time.Duration) error {
		f := request(t, a, route(0x09, linkB), []byte{1}, Time(at))
		req, err := deliver(t, &f, b, linkA, Time(at))
		if err != nil {
			t.Fatal(err)
		}
		r, _ := b.Reply(req, false, body, 64)
		var buf [HeaderSize + 64]byte
		n, _ := r.Next(buf[:])
		_, ok, err := a.Receive(buf[:n], linkB, Time(at+splitAt))
		if err != nil || ok {
			return err
		}
		_, err = deliver(t, &r, a, linkB, Time(at+timeout))
		return err
	}
	if err := respond(0, []byte{2}, timeout-1); err != nil {
		t.Errorf("response just before the timeout: %v", err)
	}
	if err := respond(10*timeout, []byte{2}, timeout); !errors.Is(err, ErrUnexpectedResponse) {
		t.Errorf("response at the timeout: %v", err)
	}
	// The first packet arrives in time, the last after the tag expired.
	if err := respond(20*timeout, seqBody(100), timeout-1); !errors.Is(err, ErrUnexpectedResponse) {
		t.Errorf("response completed after the timeout: %v", err)
	}

	request(t, a, route(0x09, linkB), nil, Time(30*timeout))
	if d, ok := a.NextDeadline(); !ok || d != Time(30*timeout).Add(timeout) {
		t.Errorf("NextDeadline = %v, %v", d, ok)
	}
	a.Expire(Time(31 * timeout))
	if s := a.Stats(); s.TagTimeouts == 0 {
		t.Errorf("no tag timeouts counted: %+v", s)
	}
	if _, ok := a.NextDeadline(); ok {
		t.Error("NextDeadline after everything expired")
	}
}

func TestEndpointTagAllocation(t *testing.T) {
	a := newEndpoint(t, 0x08, 16)
	seen := map[uint8]bool{}
	for range 8 {
		f := request(t, a, route(0x09, linkB), nil, 0)
		tag := f.Header().Tag
		if seen[tag] {
			t.Fatalf("tag %d allocated twice", tag)
		}
		seen[tag] = true
	}
	if _, err := a.Request(route(0x09, linkB), TypePLDM, false, nil, 0); !errors.Is(err, ErrTagUnavailable) {
		t.Fatalf("ninth request to one peer: %v", err)
	}
	request(t, a, route(0x0A, linkC), nil, 0) // tags are per peer

	// Released tags are reused, but not immediately: allocation rotates.
	if !a.ReleaseTag(route(0x09, linkB), 0, 0) || !a.ReleaseTag(route(0x09, linkB), 5, 0) {
		t.Fatal("ReleaseTag of an allocated tag failed")
	}
	if a.ReleaseTag(route(0x09, linkB), 0, 0) {
		t.Error("ReleaseTag of a free tag succeeded")
	}
	f := request(t, a, route(0x09, linkB), nil, 0)
	if tag := f.Header().Tag; tag != 5 {
		t.Errorf("after releasing 0 and 5, got tag %d; want 5, the next in rotation", tag)
	}

	// The table bounds tags across all peers.
	small := newEndpoint(t, 0x08, 2)
	request(t, small, route(0x09, linkB), nil, 0)
	request(t, small, route(0x0A, linkC), nil, 0)
	if _, err := small.Request(route(0x0B, linkC), TypePLDM, false, nil, 0); !errors.Is(err, ErrTagUnavailable) {
		t.Errorf("full tag table: %v", err)
	}
	// An expired tag frees its entry.
	request(t, small, route(0x0B, linkC), nil, Time(DefaultTagTimeout))
}

func TestEndpointReservedTag(t *testing.T) {
	a, b := newEndpoint(t, 0x08, 8), newEndpoint(t, 0x09, 8)
	to := route(0x09, linkB)
	tag, err := a.ReserveTag(to, 0)
	if err != nil {
		t.Fatal(err)
	}
	// Several requests share the tag; responses do not release it, and it
	// does not expire.
	for i := range 3 {
		now := Time(i) * Time(DefaultTagTimeout)
		f, err := a.RequestTag(to, tag, TypePLDM, false, []byte{byte(i)}, now)
		if err != nil {
			t.Fatal(err)
		}
		req, err := deliver(t, &f, b, linkA, now)
		if err != nil || req.Tag != tag {
			t.Fatal(req.Tag, err)
		}
		r, _ := b.Reply(req, false, []byte{byte(i)}, 64)
		if _, err := deliver(t, &r, a, linkB, now); err != nil {
			t.Fatalf("response %d: %v", i, err)
		}
	}
	if _, err := a.RequestTag(Route{Destination: 0x09, Link: linkB}, tag, TypePLDM, false, nil, 0); !errors.Is(err, ErrTransmissionUnit) {
		t.Errorf("RequestTag without a unit: %v", err)
	}
	if _, err := a.RequestTag(to, (tag+1)&MaxTag, TypePLDM, false, nil, 0); !errors.Is(err, ErrTagUnavailable) {
		t.Errorf("RequestTag with an unallocated tag: %v", err)
	}
	f := request(t, a, to, nil, 0)
	if _, err := a.RequestTag(to, f.Header().Tag, TypePLDM, false, nil, 0); !errors.Is(err, ErrTagUnavailable) {
		t.Errorf("RequestTag with an unreserved tag: %v", err)
	}
	if !a.ReleaseTag(to, tag, 0) {
		t.Fatal("ReleaseTag failed")
	}
	if _, err := a.RequestTag(to, tag, TypePLDM, false, nil, 0); !errors.Is(err, ErrTagUnavailable) {
		t.Errorf("RequestTag after release: %v", err)
	}
}

func TestEndpointBroadcast(t *testing.T) {
	a := newEndpoint(t, 0x08, 8)
	b, c := newEndpoint(t, 0x09, 8), newEndpoint(t, 0x0A, 8)
	f := request(t, a, route(EIDBroadcast, LinkAddr{Port: 0}), []byte{1}, 0)
	var pkt [HeaderSize + 64]byte
	n, _ := f.Next(pkt[:])
	for _, rx := range []struct {
		ep   *Endpoint
		link LinkAddr
	}{{b, linkB}, {c, linkC}} {
		req, ok, err := rx.ep.Receive(pkt[:n], linkA, 0)
		if err != nil || !ok || req.Destination != EIDBroadcast {
			t.Fatalf("broadcast request: %v %v %+v", ok, err, req)
		}
		r, _ := rx.ep.Reply(req, false, []byte{2}, 64)
		if _, err := deliver(t, &r, a, rx.link, 1); err != nil {
			t.Errorf("response from %v: %v", rx.ep.EID(), err)
		}
	}
	// A broadcast on another port does not match.
	other := newEndpoint(t, 0x0B, 8)
	r, _ := other.Reply(Message{Source: 0x08, Link: linkA, TagOwner: true, Tag: f.Header().Tag, Type: TypePLDM}, false, nil, 64)
	if _, err := deliver(t, &r, a, LinkAddr{Port: 1, Addr: 0x20}, 1); !errors.Is(err, ErrUnexpectedResponse) {
		t.Errorf("response on another port: %v", err)
	}
}

// TestEndpointPhysicalAddressing covers an endpoint without an EID, which a
// bus owner reaches by physical address (DSP0236 8.17).
func TestEndpointPhysicalAddressing(t *testing.T) {
	owner, dev := newEndpoint(t, 0x09, 8), newEndpoint(t, EIDNull, 8)
	f := request(t, owner, route(EIDNull, linkA), []byte{1}, 0)
	req, err := deliver(t, &f, dev, linkB, 0)
	if err != nil {
		t.Fatal(err)
	}
	r, _ := dev.Reply(req, false, []byte{2}, 64)
	if h := r.Header(); h.Source != EIDNull {
		t.Errorf("reply source %v, want null", h.Source)
	}
	pkts := fragmentAll(t, &r, 64)
	if _, _, err := owner.Receive(pkts[0], linkC, 0); !errors.Is(err, ErrUnexpectedResponse) {
		t.Errorf("response from another physical address: %v", err)
	}
	if _, ok, err := owner.Receive(pkts[0], linkA, 0); err != nil || !ok {
		t.Errorf("response by physical address: %v %v", ok, err)
	}

	// Once assigned an EID, the device only accepts its own, null and broadcast.
	if err := dev.SetEID(0x0C); err != nil || dev.EID() != 0x0C {
		t.Fatal(dev.EID(), err)
	}
	for _, tt := range []struct {
		dst EID
		err error
	}{{0x0C, nil}, {EIDNull, nil}, {EIDBroadcast, nil}, {0x0D, ErrDestination}} {
		b := pkt(Header{Destination: tt.dst, Source: 0x09, SOM: true, EOM: true, TagOwner: true}, typed(nil))
		if _, _, err := dev.Receive(b, linkB, 0); !errors.Is(err, tt.err) {
			t.Errorf("destination %v: %v, want %v", tt.dst, err, tt.err)
		}
	}
	if s := dev.Stats(); s.Destination != 1 {
		t.Errorf("Destination drops = %d", s.Destination)
	}
}

func TestEndpointSequence(t *testing.T) {
	a := newEndpoint(t, 0x08, 8)
	want := uint8(0)
	for _, n := range []int{0, 63, 64, 200, 1} {
		f := request(t, a, route(0x09, linkB), seqBody(n), 0)
		if got := f.Header().Sequence; got != want {
			t.Errorf("body %d starts at sequence %d, want %d", n, got, want)
		}
		pkts := fragmentAll(t, &f, 64)
		last, _ := NewPacket(pkts[len(pkts)-1])
		want = (last.Sequence() + 1) & MaxSequence
		a.ReleaseTag(route(0x09, linkB), f.Header().Tag, 0)
	}
}

func TestEndpointErrors(t *testing.T) {
	a := newEndpoint(t, 0x08, 1)
	for _, tt := range []struct {
		name string
		to   Route
		typ  MessageType
		err  error
	}{
		{"unit", Route{Destination: 0x09, Unit: 63}, TypePLDM, ErrTransmissionUnit},
		{"type", route(0x09, linkB), 0x80, ErrFieldRange},
		{"reserved destination", route(0x03, linkB), TypePLDM, ErrInvalidEID},
	} {
		if _, err := a.Request(tt.to, tt.typ, false, nil, 0); !errors.Is(err, tt.err) {
			t.Errorf("%s: %v, want %v", tt.name, err, tt.err)
		}
	}
	request(t, a, route(0x09, linkB), nil, 0) // the failures leaked no tag

	if _, err := a.Reply(Message{Source: 0x09}, false, nil, 64); !errors.Is(err, ErrNotRequest) {
		t.Errorf("reply to a response: %v", err)
	}
	if _, err := a.Reply(Message{Source: 0x09, TagOwner: true}, false, nil, 10); !errors.Is(err, ErrTransmissionUnit) {
		t.Errorf("reply with a small unit: %v", err)
	}

	for _, b := range [][]byte{
		{0x01, 0x08},             // short
		{0x02, 0x08, 0x09, 0xC8}, // version and no payload
		pkt(Header{Destination: 0x08, Source: 0x09, Sequence: 1, TagOwner: true}, []byte{1}), // continues nothing
	} {
		if _, ok, err := a.Receive(b, linkB, 0); err == nil || ok {
			t.Errorf("Receive(% x) accepted", b)
		}
	}
	if s := a.Stats(); s.Malformed != 2 || s.Assembly != 1 {
		t.Errorf("stats %+v", s)
	}

	for _, c := range []Config{
		{EID: 0x08, Tags: 0, Reassembly: ReassemblerConfig{Buffers: [][]byte{nil}, MaxTransmissionUnit: 64}},
		{EID: 0x03, Tags: 1, Reassembly: ReassemblerConfig{Buffers: [][]byte{nil}, MaxTransmissionUnit: 64}},
		{EID: EIDBroadcast, Tags: 1, Reassembly: ReassemblerConfig{Buffers: [][]byte{nil}, MaxTransmissionUnit: 64}},
		{EID: 0x08, Tags: 1, TagTimeout: -1, Reassembly: ReassemblerConfig{Buffers: [][]byte{nil}, MaxTransmissionUnit: 64}},
		{EID: 0x08, Tags: 1},
	} {
		var e Endpoint
		if err := e.Init(c); !errors.Is(err, ErrConfig) {
			t.Errorf("Init(%+v) = %v, want ErrConfig", c, err)
		}
	}
	for _, eid := range []EID{0x01, EIDBroadcast} {
		if err := a.SetEID(eid); !errors.Is(err, ErrInvalidEID) {
			t.Errorf("SetEID(%v) = %v", eid, err)
		}
	}
}

// TestEndpointZeroAllocs checks that a steady-state multi-packet request and
// response allocate nothing.
func TestEndpointZeroAllocs(t *testing.T) {
	a, b := newEndpoint(t, 0x08, 8), newEndpoint(t, 0x09, 8)
	reqBody, rspBody := seqBody(300), seqBody(200)
	var buf [HeaderSize + 64]byte
	now := Time(0)
	pump := func(f *Fragmenter, rx *Endpoint, from LinkAddr) Message {
		for {
			n, err := f.Next(buf[:])
			if err != nil || n == 0 {
				panic("fragmenter")
			}
			m, ok, err := rx.Receive(buf[:n], from, now)
			if err != nil {
				panic(err)
			}
			if ok {
				return m
			}
		}
	}
	allocs := testing.AllocsPerRun(100, func() {
		now += Time(time.Millisecond)
		f, err := a.Request(route(0x09, linkB), TypePLDM, false, reqBody, now)
		if err != nil {
			panic(err)
		}
		req := pump(&f, b, linkA)
		r, err := b.Reply(req, false, rspBody, 64)
		if err != nil {
			panic(err)
		}
		pump(&r, a, linkB)
		a.Expire(now)
		a.NextDeadline()
	})
	if allocs != 0 {
		t.Errorf("request/response allocated %.1f times per run, want 0", allocs)
	}
}

// BenchmarkEndpointRoundTrip measures a request and a response of 1 KiB
// each at the baseline transmission unit, 17 packets per direction.
func BenchmarkEndpointRoundTrip(b *testing.B) {
	a, z := newEndpoint(b, 0x08, 8), newEndpoint(b, 0x09, 8)
	body := seqBody(1024)
	var buf [HeaderSize + 64]byte
	pump := func(f *Fragmenter, rx *Endpoint, from LinkAddr) Message {
		for {
			n, _ := f.Next(buf[:])
			m, ok, err := rx.Receive(buf[:n], from, 0)
			if err != nil {
				b.Fatal(err)
			}
			if ok {
				return m
			}
		}
	}
	b.SetBytes(2 * int64(len(body)))
	for b.Loop() {
		f, err := a.Request(route(0x09, linkB), TypePLDM, false, body, 0)
		if err != nil {
			b.Fatal(err)
		}
		req := pump(&f, z, linkA)
		r, _ := z.Reply(req, false, body, 64)
		pump(&r, a, linkB)
	}
}

// FuzzEndpointRoundTrip sends random messages at random transmission units
// and checks they arrive intact.
func FuzzEndpointRoundTrip(f *testing.F) {
	f.Add(uint16(0), uint8(0), uint8(0), true)
	f.Add(uint16(1000), uint8(186), uint8(3), false)
	f.Fuzz(func(t *testing.T, size uint16, unit uint8, typ uint8, ic bool) {
		a, b := newEndpoint(t, 0x08, 8), newEndpoint(t, 0x09, 8)
		body := seqBody(int(size) % 1025)
		to := Route{Destination: 0x09, Link: linkB, Unit: 64 + int(unit)%187}
		fr, err := a.Request(to, MessageType(typ&0x7F), ic, body, 0)
		if err != nil {
			t.Fatal(err)
		}
		m, err := deliver(t, &fr, b, linkA, 0)
		if err != nil {
			t.Fatal(err)
		}
		if m.Type != MessageType(typ&0x7F) || m.IC != ic || !bytes.Equal(m.Body, body) {
			t.Fatalf("message differs: type %v ic %v %d bytes", m.Type, m.IC, len(m.Body))
		}
	})
}

// FuzzEndpointReceive feeds arbitrary packets to an endpoint with one
// outstanding request.
func FuzzEndpointReceive(f *testing.F) {
	s, m, e := threePackets(Header{Destination: 0x08, Source: 0x09}, 0, bodyA)
	f.Add(s, m, e)
	f.Fuzz(func(t *testing.T, p1, p2, p3 []byte) {
		a := newEndpoint(t, 0x08, 2)
		request(t, a, route(0x09, linkB), nil, 0)
		for i, b := range [][]byte{p1, p2, p3} {
			msg, ok, err := a.Receive(b, linkB, Time(i))
			if ok && (err != nil || len(msg.Body) > 1024) {
				t.Fatalf("message with error %v, %d bytes", err, len(msg.Body))
			}
		}
		if s := a.Stats(); s.Packets != 3 {
			t.Fatalf("Packets = %d", s.Packets)
		}
	})
}
