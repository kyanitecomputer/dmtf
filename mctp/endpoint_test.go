// SPDX-License-Identifier: Apache-2.0 OR MIT
// Copyright (c) The Kyanite Authors

package mctp

import (
	"bytes"
	"errors"
	"math"
	"slices"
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
			Buffers:             [][]byte{make([]byte, 1024), make([]byte, 1024), make([]byte, 1024)},
			MaxTransmissionUnit: 250,
			MaxPerLink:          2,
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
	a := newEndpoint(t, 0x08, 8) // three reassembly buffers, two for requests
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

// newSlotEndpoint returns an endpoint with n reassembly buffers of 512 bytes
// and the default limits.
func newSlotEndpoint(t testing.TB, n, tags int) *Endpoint {
	t.Helper()
	bufs := make([][]byte, n)
	for i := range bufs {
		bufs[i] = make([]byte, 512)
	}
	var e Endpoint
	err := e.Init(Config{EID: 0x08, Tags: tags, Reassembly: ReassemblerConfig{Buffers: bufs, MaxTransmissionUnit: 64}})
	if err != nil {
		t.Fatal(err)
	}
	return &e
}

// startOf returns the first packet of a 100-byte message from src to 0x08.
func startOf(t testing.TB, src EID, owner bool, tag uint8) []byte {
	t.Helper()
	h := Header{Destination: 0x08, Source: src, TagOwner: owner, Tag: tag}
	f, err := NewFragmenter(h, TypePLDM, false, seqBody(100), 64)
	if err != nil {
		t.Fatal(err)
	}
	return fragmentAll(t, &f, 64)[0]
}

// TestEndpointStarvation checks that one neighbour cannot keep the others, or
// the responses to our requests, from starting multi-packet messages.
func TestEndpointStarvation(t *testing.T) {
	hostile, other := LinkAddr{Port: 1, Addr: 0x30}, linkB
	peer := route(0x0A, linkC)

	t.Run("three buffers", func(t *testing.T) {
		e := newSlotEndpoint(t, 3, 8)
		now := Time(0)
		// Whatever source EIDs the neighbour writes, it holds one buffer
		// for requests, however long it keeps its messages alive.
		for i := range 20 {
			now = Time(i) * Time(900*time.Millisecond)
			if _, _, err := e.Receive(startOf(t, 0x20, true, 1), hostile, now); err != nil {
				t.Fatalf("restart %d: %v", i, err)
			}
			if _, _, err := e.Receive(startOf(t, EID(0x21+i%4), true, 2), hostile, now); !errors.Is(err, ErrNoSlot) {
				t.Fatalf("second message %d: %v, want ErrNoSlot", i, err)
			}
		}
		if _, _, err := e.Receive(startOf(t, 0x22, true, 1), other, now); err != nil {
			t.Errorf("another neighbour's request: %v", err)
		}
		// The buffer left is for a response to our request.
		f := request(t, e, peer, nil, now)
		rsp := startOf(t, 0x0A, false, f.Tag())
		if _, _, err := e.Receive(rsp, linkC, now); err != nil {
			t.Errorf("response: %v", err)
		}
		if s := e.Stats(); s.NoSlot != 20 {
			t.Errorf("NoSlot = %d, want 20", s.NoSlot)
		}
	})
	t.Run("two buffers", func(t *testing.T) {
		e := newSlotEndpoint(t, 2, 8)
		f := request(t, e, peer, nil, 0)
		if _, _, err := e.Receive(startOf(t, 0x20, true, 1), hostile, 0); err != nil {
			t.Fatal(err)
		}
		if _, _, err := e.Receive(startOf(t, 0x22, true, 1), other, 0); !errors.Is(err, ErrNoSlot) {
			t.Errorf("a second neighbour's request: %v, want ErrNoSlot", err)
		}
		if _, _, err := e.Receive(startOf(t, 0x0A, false, f.Tag()), linkC, 0); err != nil {
			t.Errorf("response: %v", err)
		}
	})
	t.Run("one buffer is not isolated", func(t *testing.T) {
		e := newSlotEndpoint(t, 1, 8)
		f := request(t, e, peer, nil, 0)
		if _, _, err := e.Receive(startOf(t, 0x20, true, 1), hostile, 0); err != nil {
			t.Fatal(err)
		}
		if _, _, err := e.Receive(startOf(t, 0x0A, false, f.Tag()), linkC, 0); !errors.Is(err, ErrNoSlot) {
			t.Errorf("response: %v, want ErrNoSlot", err)
		}
	})
	t.Run("a response on another port is not ours", func(t *testing.T) {
		e := newSlotEndpoint(t, 2, 8)
		f := request(t, e, peer, nil, 0)
		spoof := startOf(t, 0x0A, false, f.Tag())
		if _, _, err := e.Receive(spoof, hostile, 0); !errors.Is(err, ErrUnexpectedResponse) {
			t.Errorf("response from another port: %v, want ErrUnexpectedResponse", err)
		}
		if e.rx.Active() != 0 {
			t.Error("a response from another port holds a buffer")
		}
		if _, _, err := e.Receive(spoof, linkC, 0); err != nil {
			t.Errorf("response on the right port: %v", err)
		}
	})
}

// tagOf sends a request along route and returns its tag.
func tagOf(t testing.TB, e *Endpoint, to Route) uint8 {
	t.Helper()
	f := request(t, e, to, nil, 0)
	return f.Tag()
}

// single returns a complete one-packet message from src to 0x08.
func single(src EID, owner bool, tag uint8) []byte {
	return pkt(Header{Destination: 0x08, Source: src, SOM: true, EOM: true, TagOwner: owner, Tag: tag}, typed(nil))
}

// TestEndpointResponseMatch checks which responses settle which flows: the
// sender by EID on the port the request left through, whatever the address;
// the null EID by the physical address, from any EID; a broadcast by the
// port, from any EID, without releasing the tag.
func TestEndpointResponseMatch(t *testing.T) {
	a := newSlotEndpoint(t, 3, 16)
	p1 := LinkAddr{Port: 1, Addr: 5}
	nul := tagOf(t, a, route(EIDNull, p1))
	uni := tagOf(t, a, route(0x09, LinkAddr{Port: 1, Addr: 6}))
	bc := tagOf(t, a, route(EIDBroadcast, LinkAddr{Port: 2}))
	for _, tt := range []struct {
		name string
		src  EID
		tag  uint8
		from LinkAddr
		ok   bool
	}{
		{"null flow, another address", 0x0A, nul, LinkAddr{Port: 1, Addr: 6}, false},
		{"null flow, another port", 0x0A, nul, LinkAddr{Port: 0, Addr: 5}, false},
		{"EID flow, another EID", 0x0A, uni, LinkAddr{Port: 1, Addr: 6}, false},
		{"EID flow, another port", 0x09, uni, LinkAddr{Port: 0, Addr: 6}, false},
		{"broadcast flow, another port", 0x0A, bc, LinkAddr{Port: 1, Addr: 6}, false},
		{"broadcast flow, any EID", 0x0A, bc, LinkAddr{Port: 2, Addr: 7}, true},
		{"broadcast flow, another EID", 0x0B, bc, LinkAddr{Port: 2, Addr: 8}, true},
		{"null flow, any EID", 0x0A, nul, p1, true},
		{"EID flow, another address", 0x09, uni, LinkAddr{Port: 1, Addr: 7}, true},
	} {
		_, ok, err := a.Receive(single(tt.src, false, tt.tag), tt.from, 1)
		if ok != tt.ok || (err == nil) != tt.ok || (err != nil && !errors.Is(err, ErrUnexpectedResponse)) {
			t.Errorf("%s: %v %v", tt.name, ok, err)
		}
	}
	// A response settles its flow once, except for a broadcast.
	if a.ReleaseTag(route(EIDNull, p1), nul, 1) || a.ReleaseTag(route(0x09, LinkAddr{Port: 1, Addr: 6}), uni, 1) {
		t.Error("a flow survived its response")
	}
	if !a.ReleaseTag(route(EIDBroadcast, LinkAddr{Port: 2}), bc, 1) {
		t.Error("a broadcast flow was released by a response")
	}
}

// TestEndpointTagOverlap checks which flows may hold the same tag number:
// those that no response could be taken for. Whichever flow is allocated
// first, the other kind gets every number but the one in use, or all eight.
func TestEndpointTagOverlap(t *testing.T) {
	p1, p2 := LinkAddr{Port: 1, Addr: 5}, LinkAddr{Port: 2, Addr: 5}
	for _, tt := range []struct {
		name   string
		a, b   Route
		shared bool
	}{
		{"broadcast and EID on a port", route(EIDBroadcast, p1), route(0x20, p1), true},
		{"broadcast and EID on a port, other address", route(EIDBroadcast, p1), route(0x20, LinkAddr{Port: 1, Addr: 9}), true},
		{"broadcast and null EID on a port", route(EIDBroadcast, p1), route(EIDNull, p1), true},
		{"null EID and EID on a port", route(EIDNull, p1), route(0x20, p1), true},
		{"null EID and EID on a port, other address", route(EIDNull, p1), route(0x20, LinkAddr{Port: 1, Addr: 9}), true},
		{"EID on two ports", route(0x20, p1), route(0x20, p2), true},
		{"EID on two addresses", route(0x20, p1), route(0x20, LinkAddr{Port: 1, Addr: 9}), true},
		{"two broadcasts on a port", route(EIDBroadcast, p1), route(EIDBroadcast, LinkAddr{Port: 1, Addr: 9}), true},
		{"two null EIDs at an address", route(EIDNull, p1), route(EIDNull, p1), true},
		{"two EIDs on a port", route(0x20, p1), route(0x21, p1), false},
		{"two null EIDs at two addresses", route(EIDNull, p1), route(EIDNull, LinkAddr{Port: 1, Addr: 9}), false},
		{"broadcast and EID on two ports", route(EIDBroadcast, p1), route(0x20, p2), false},
		{"broadcast and null EID on two ports", route(EIDBroadcast, p1), route(EIDNull, p2), false},
		{"null EID and EID on two ports", route(EIDNull, p1), route(0x20, p2), false},
		{"two broadcasts on two ports", route(EIDBroadcast, p1), route(EIDBroadcast, p2), false},
	} {
		for _, swap := range []bool{false, true} {
			first, second := tt.a, tt.b
			if swap {
				first, second = second, first
			}
			e := newSlotEndpoint(t, 3, 32)
			held := tagOf(t, e, first)
			seen := map[uint8]bool{}
			for range MaxTag + 1 {
				f, err := e.Request(second, TypePLDM, false, nil, 0)
				if err != nil {
					if !errors.Is(err, ErrTagUnavailable) {
						t.Fatalf("%s: %v", tt.name, err)
					}
					break
				}
				seen[f.Tag()] = true
			}
			switch {
			case tt.shared && (len(seen) != MaxTag || seen[held]):
				t.Errorf("%s (swapped %v): %d tags, held number reused %v", tt.name, swap, len(seen), seen[held])
			case !tt.shared && len(seen) != MaxTag+1:
				t.Errorf("%s (swapped %v): %d tags, want all of them", tt.name, swap, len(seen))
			}
		}
	}

	// A mix that uses all eight numbers on a port leaves none, and the search
	// for one ends.
	e := newSlotEndpoint(t, 3, 32)
	request(t, e, route(EIDBroadcast, p1), nil, 0)
	request(t, e, route(EIDNull, p1), nil, 0)
	for _, eid := range []EID{0x20, 0x21} {
		for range MaxTag - 1 {
			request(t, e, route(eid, p1), nil, 0)
		}
	}
	for _, to := range []Route{route(EIDBroadcast, p1), route(EIDNull, p1), route(0x20, p1), route(0x21, p1), route(0x20, p2)} {
		if _, err := e.Request(to, TypePLDM, false, nil, 0); to.Destination == 0x20 && to.Link == p2 {
			// Another port for an EID with six numbers in use: two are left.
			if err != nil {
				t.Errorf("EID 0x20 over another port: %v", err)
			}
		} else if !errors.Is(err, ErrTagUnavailable) {
			t.Errorf("destination %#x with the numbers on its port used up: %v", to.Destination, err)
		}
	}
	if _, err := e.Request(route(0x22, p1), TypePLDM, false, nil, 0); err != nil {
		t.Errorf("an EID that holds none of the numbers: %v", err)
	}
}

// TestEndpointBroadcastAndUnicast is the sequence in which an EID that
// answers a broadcast could have its unicast response taken for the
// broadcast's, or the other way round, when both held the same tag number.
func TestEndpointBroadcastAndUnicast(t *testing.T) {
	a := newSlotEndpoint(t, 3, 32)
	link := LinkAddr{Port: 1, Addr: 5}
	bc := tagOf(t, a, route(EIDBroadcast, link))
	for range 7 {
		request(t, a, route(0x30, LinkAddr{Port: 2}), nil, 0)
	}
	uni := tagOf(t, a, route(0x20, link))
	if uni == bc {
		t.Fatal("broadcast and unicast flows on a port share a tag")
	}
	for i, tag := range []uint8{bc, uni, bc} {
		if _, ok, err := a.Receive(single(0x20, false, tag), link, 1); err != nil || !ok {
			t.Fatalf("response %d: %v %v", i, ok, err)
		}
	}
	if _, _, err := a.Receive(single(0x20, false, uni), link, 1); !errors.Is(err, ErrUnexpectedResponse) {
		t.Errorf("second response to the unicast request: %v, want ErrUnexpectedResponse", err)
	}
}

// TestEndpointTagScope checks that a tag number is held once per EID across
// ports, but separately for a broadcast on each port and for the null EID at
// each address.
func TestEndpointTagScope(t *testing.T) {
	ports := []LinkAddr{{Port: 0, Addr: 1}, {Port: 1, Addr: 1}}
	for _, dst := range []EID{EIDBroadcast, EIDNull} {
		a := newSlotEndpoint(t, 3, 48)
		for _, link := range ports {
			seen := map[uint8]bool{}
			for range MaxTag + 1 {
				f, err := a.Request(route(dst, link), TypePLDM, false, nil, 0)
				if err != nil {
					t.Fatalf("destination %#x port %d: %v", dst, link.Port, err)
				}
				seen[f.Tag()] = true
			}
			if len(seen) != MaxTag+1 {
				t.Errorf("destination %#x port %d: %d distinct tags", dst, link.Port, len(seen))
			}
		}
	}
	b := newSlotEndpoint(t, 3, 48)
	seen := map[uint8]bool{}
	for i := range MaxTag + 1 {
		f, err := b.Request(route(0x09, ports[i&1]), TypePLDM, false, nil, 0)
		if err != nil {
			t.Fatalf("request %d: %v", i, err)
		}
		seen[f.Tag()] = true
	}
	if len(seen) != MaxTag+1 {
		t.Errorf("EID 9 over two ports: %d distinct tags", len(seen))
	}
	for _, link := range ports {
		if _, err := b.Request(route(0x09, link), TypePLDM, false, nil, 0); !errors.Is(err, ErrTagUnavailable) {
			t.Errorf("ninth tag for EID 9 over port %d: %v", link.Port, err)
		}
	}

	// ReleaseTag, RequestTag and ReserveTag find a tag by the Route of its
	// request, and a response is taken only on that port.
	to := route(0x0A, ports[1])
	c := newSlotEndpoint(t, 3, 8)
	tag, err := c.ReserveTag(to, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.RequestTag(route(0x0A, ports[0]), tag, TypePLDM, false, nil, 0); !errors.Is(err, ErrTagUnavailable) {
		t.Errorf("RequestTag with another port: %v", err)
	}
	if c.ReleaseTag(route(0x0A, ports[0]), tag, 0) {
		t.Error("ReleaseTag with another port released the tag")
	}
	if _, err := c.RequestTag(to, tag, TypePLDM, false, nil, 0); err != nil {
		t.Errorf("RequestTag with the same Route: %v", err)
	}
	if _, _, err := c.Receive(single(0x0A, false, tag), ports[0], 1); !errors.Is(err, ErrUnexpectedResponse) {
		t.Errorf("response over another port: %v", err)
	}
	if _, ok, err := c.Receive(single(0x0A, false, tag), ports[1], 1); !ok || err != nil {
		t.Errorf("response over the port of the request: %v %v", ok, err)
	}
	if !c.ReleaseTag(to, tag, 1) {
		t.Error("ReleaseTag with the same Route failed")
	}
}

func TestEndpointFragmenterTag(t *testing.T) {
	a := newEndpoint(t, 0x08, 8)
	to := route(0x09, linkB)
	f := request(t, a, to, seqBody(200), 0)
	pkts := fragmentAll(t, &f, 64)
	for _, b := range pkts {
		if p, _ := NewPacket(b); p.Tag() != f.Tag() {
			t.Fatalf("packet tag %d, Fragmenter.Tag %d", p.Tag(), f.Tag())
		}
	}
	if !a.ReleaseTag(to, f.Tag(), 0) {
		t.Error("Fragmenter.Tag is not the allocated tag")
	}
}

// TestEndpointReplyWithoutBody checks that a Message kept without its Body
// still answers.
func TestEndpointReplyWithoutBody(t *testing.T) {
	a, b := newEndpoint(t, 0x08, 8), newEndpoint(t, 0x09, 8)
	f := request(t, a, route(0x09, linkB), []byte{1, 2, 3}, 0)
	req, err := deliver(t, &f, b, linkA, 0)
	if err != nil {
		t.Fatal(err)
	}
	req.Body = nil
	r, err := b.Reply(req, false, []byte{9}, 64)
	if err != nil {
		t.Fatal(err)
	}
	if m, err := deliver(t, &r, a, linkB, 1); err != nil || !bytes.Equal(m.Body, []byte{9}) {
		t.Errorf("response %+v, %v", m, err)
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

	// A device that has an EID answers a physically addressed request from
	// it, as Get Endpoint ID discovery relies on.
	f = request(t, owner, route(EIDNull, linkA), []byte{3}, 0)
	req, err = deliver(t, &f, dev, linkB, 0)
	if err != nil {
		t.Fatal(err)
	}
	r, _ = dev.Reply(req, false, []byte{4}, 64)
	pkts = fragmentAll(t, &r, 64)
	if _, _, err := owner.Receive(pkts[0], linkC, 0); !errors.Is(err, ErrUnexpectedResponse) {
		t.Errorf("response from its EID at another physical address: %v", err)
	}
	if m, ok, err := owner.Receive(pkts[0], linkA, 0); err != nil || !ok || m.Source != 0x0C {
		t.Errorf("response from its EID: %v %v %v", m.Source, ok, err)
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

// FuzzEndpointSequence drives an endpoint with a long mixed sequence of
// requests, releases, expiry and arbitrary packets from several neighbours,
// and checks the invariants that bound its state and the content of every
// message it completes.
func FuzzEndpointSequence(f *testing.F) {
	f.Add([]byte{0, 1, 0, 0, 2, 0x80, 0, 64, 2, 0x40, 0x10, 64, 1, 3, 0x41, 9})
	f.Add([]byte{2, 0, 0x89, 0x80, 2, 0, 0x19, 0x80, 2, 0, 0x69, 5})
	f.Fuzz(func(t *testing.T, data []byte) {
		const tags = 4
		var e Endpoint
		err := e.Init(Config{EID: 0x08, Tags: tags, Reassembly: ReassemblerConfig{
			Buffers:             [][]byte{make([]byte, 100), make([]byte, 300), make([]byte, 200), make([]byte, 300)},
			MaxTransmissionUnit: 128,
		}})
		if err != nil {
			t.Fatal(err)
		}
		srcs := [...]EID{0x20, 0x21, 0x22, EIDNull}
		dsts := [...]EID{0x08, 0x08, EIDNull, EIDBroadcast}
		links := [...]LinkAddr{{Port: 0, Addr: 1}, {Port: 0, Addr: 2}, {Port: 1, Addr: 1}, {Port: 1, Addr: 2}}
		var packets, counter uint32
		now := Time(0)
		// The bodies that the multi-packet messages accepted so far add up to,
		// by message terminus.
		want := map[terminus][]byte{}
		for len(data) >= 4 {
			op, a, b, c := data[0], data[1], data[2], data[3]
			data = data[4:]
			now += Time(a) * Time(10*time.Millisecond)
			link := links[a>>6]
			switch op & 3 {
			case 0:
				to := Route{Destination: srcs[b&3], Link: link, Unit: 64}
				if f, err := e.Request(to, TypePLDM, false, nil, now); err == nil && c&1 != 0 {
					e.ReleaseTag(to, f.Tag(), now)
				}
			case 1:
				e.Expire(now)
			default:
				payload := make([]byte, 1+int(c&0x7F))
				if c&0x80 != 0 {
					payload = make([]byte, BaselineTransmissionUnit)
				}
				for i := range payload {
					counter++
					payload[i] = byte(counter)
				}
				h := Header{Destination: dsts[a>>4&3], Source: srcs[a&3], SOM: b&0x80 != 0, EOM: b&0x40 != 0,
					Sequence: b >> 4 & 3, TagOwner: b&8 != 0, Tag: b & 7}
				buf := make([]byte, HeaderSize+len(payload))
				if _, err := h.Encode(buf); err != nil {
					continue
				}
				copy(buf[HeaderSize:], payload)
				packets++
				m, ok, err := e.Receive(buf, link, now)
				p, _ := NewPacket(buf)
				key := terminusOf(p, link)
				prev, have := want[key]
				switch {
				case err != nil && (errors.Is(err, ErrDestination) || p.SOM() && errors.Is(err, ErrUnexpectedResponse)):
					// dropped before assembly, which it leaves as it was
				case p.SOM():
					delete(want, key)
					if ok && !bytes.Equal(m.Body, payload[1:]) {
						t.Fatalf("single-packet message body % x, want % x", m.Body, payload[1:])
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
					if body := slices.Concat(prev, payload); !bytes.Equal(m.Body, body) {
						t.Fatalf("message body % x, want % x", m.Body, body)
					}
				default:
					want[key] = append(prev, payload...)
				}
			}
			var live []tagFlow
			for _, f := range e.tags.flows {
				if f.live(now) {
					live = append(live, f)
				}
			}
			if len(live) > tags {
				t.Fatalf("%d tags in use", len(live))
			}
			for i, x := range live {
				for _, y := range live[i+1:] {
					if x.tag == y.tag && x.peer.shares(y.peer) {
						t.Fatalf("flows %+v and %+v share a tag number a response could match either way", x, y)
					}
				}
			}
			for _, l := range links {
				all, one := e.rx.requestsHeld(l)
				if all > e.rx.requests || one > e.rx.maxPerLink {
					t.Fatalf("requests hold %d buffers, %d from %v", all, one, l)
				}
			}
		}
		if s := e.Stats(); s.Packets != packets {
			t.Fatalf("Packets = %d, want %d", s.Packets, packets)
		}
	})
}
