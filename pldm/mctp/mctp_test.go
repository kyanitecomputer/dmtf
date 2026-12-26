// SPDX-License-Identifier: Apache-2.0 OR MIT
// Copyright (c) The Kyanite Authors

package mctp

import (
	"bytes"
	"errors"
	"math/rand/v2"
	"testing"
	"time"

	"src.kyanite.computer/dmtf/mctp"
	"src.kyanite.computer/dmtf/mctp/control"
	"src.kyanite.computer/dmtf/pldm"
	"src.kyanite.computer/dmtf/pldm/base"
)

const (
	bmcEID  mctp.EID = 0x08
	hostEID mctp.EID = 0x09
	unit             = mctp.BaselineTransmissionUnit
	tags             = 8
)

var (
	bmcLink  = mctp.LinkAddr{Port: 1, Addr: 0x10}
	hostLink = mctp.LinkAddr{Port: 1, Addr: 0x20}
	toHost   = mctp.Route{Destination: hostEID, Link: hostLink, Unit: unit}
)

func at(ms int) mctp.Time { return mctp.Time(ms) * mctp.Time(time.Millisecond) }

func newEndpoint(t testing.TB, eid mctp.EID) *mctp.Endpoint {
	t.Helper()
	e := new(mctp.Endpoint)
	if err := e.Init(mctp.Config{EID: eid, Tags: tags, Reassembly: mctp.ReassemblerConfig{
		Buffers:             [][]byte{make([]byte, 512), make([]byte, 512)},
		MaxTransmissionUnit: unit,
	}}); err != nil {
		t.Fatal(err)
	}
	return e
}

func newRequester(t testing.TB, ep *mctp.Endpoint, peers int) *Requester {
	t.Helper()
	q := new(Requester)
	if err := q.Init(ep, pldm.RequesterConfig{Peers: peers}); err != nil {
		t.Fatal(err)
	}
	return q
}

func newResponder(t testing.TB, ep *mctp.Endpoint, handlers ...pldm.TypeHandler) *Responder {
	t.Helper()
	r := new(Responder)
	if err := r.Init(ep, pldm.ResponderConfig{Handlers: handlers, Requesters: 1, MaxResponse: 512}); err != nil {
		t.Fatal(err)
	}
	return r
}

// packets returns the packets of f.
func packets(t testing.TB, f mctp.Fragmenter) [][]byte {
	t.Helper()
	var out [][]byte
	for {
		b := make([]byte, mctp.HeaderSize+unit)
		n, err := f.Next(b)
		if err != nil {
			t.Fatal(err)
		}
		if n == 0 {
			return out
		}
		out = append(out, b[:n])
	}
}

// deliver passes the packets of f to ep and returns the message.
func deliver(t testing.TB, f mctp.Fragmenter, ep *mctp.Endpoint, from mctp.LinkAddr, now mctp.Time) mctp.Message {
	t.Helper()
	for _, b := range packets(t, f) {
		m, ok, err := ep.Receive(b, from, now)
		if err != nil {
			t.Fatal(err)
		}
		if ok {
			return m
		}
	}
	t.Fatal("no message")
	return mctp.Message{}
}

// checkTags checks how many tags ep can still allocate for the host.
func checkTags(t *testing.T, ep *mctp.Endpoint, want int, now mctp.Time) {
	t.Helper()
	var held []uint8
	for {
		tag, err := ep.ReserveTag(toHost, now)
		if err != nil {
			break
		}
		held = append(held, tag)
	}
	for _, tag := range held {
		ep.ReleaseTag(toHost, tag, now)
	}
	if len(held) != want {
		t.Errorf("%d tags free, want %d", len(held), want)
	}
}

// echo answers with the payload of the request. Every busy-th call answers
// ERROR_NOT_READY, and runs counts the others by the first payload byte.
type echo struct {
	from  pldm.Peer
	calls int
	busy  int
	runs  [256]int
}

func (e *echo) HandlePLDM(from pldm.Peer, req pldm.Message, payload []byte) int {
	e.from = from
	e.calls++
	if e.busy > 0 && e.calls%e.busy == 0 {
		payload[0] = byte(pldm.ErrorNotReady)
		return 1
	}
	if b := req.Payload(); len(b) > 0 {
		e.runs[b[0]]++
	}
	if payload == nil {
		return 0
	}
	payload[0] = byte(pldm.Success)
	return 1 + copy(payload[1:], req.Payload())
}

// A GetTID request and its response, derived by hand from DSP0236 1.4.0
// Table 1, DSP0241 1.0.0 Table 1 and DSP0240 1.2.1 Tables 4 and 9.
func TestPackets(t *testing.T) {
	bmc, host := newEndpoint(t, bmcEID), newEndpoint(t, hostEID)
	q := newRequester(t, bmc, 1)
	var tid base.Responder
	if err := tid.Init(base.ResponderConfig{TID: 7}); err != nil {
		t.Fatal(err)
	}
	r := newResponder(t, host, pldm.TypeHandler{Type: pldm.TypeBase, Handler: &tid})

	f, err := q.Request(toHost, pldm.TypeBase, base.CmdGetTID, make([]byte, pldm.HeaderSize), at(0))
	if err != nil {
		t.Fatal(err)
	}
	// Version 1; to 09h from 08h; SOM, EOM, sequence 0, tag owner, tag 0;
	// IC 0, type 1; Rq, instance ID 0; type 0; command 2.
	want := []byte{0x01, 0x09, 0x08, 0xC8, 0x01, 0x80, 0x00, 0x02}
	if got := packets(t, f); len(got) != 1 || !bytes.Equal(got[0], want) {
		t.Fatalf("request % x, want % x", got, want)
	}
	f, ok, err := r.Handle(deliver(t, f, host, bmcLink, at(0)), unit, at(0))
	if err != nil || !ok {
		t.Fatalf("Handle = %v, %v", ok, err)
	}
	want = []byte{0x01, 0x08, 0x09, 0xC0, 0x01, 0x00, 0x00, 0x02, 0x00, 0x07}
	if got := packets(t, f); len(got) != 1 || !bytes.Equal(got[0], want) {
		t.Fatalf("response % x, want % x", got, want)
	}
	m, done, err := q.Receive(deliver(t, f, bmc, hostLink, at(1)), at(1))
	if err != nil || !done || !bytes.Equal(m.Payload(), []byte{0, 7}) {
		t.Fatalf("Receive = % x, %v, %v", m.Payload(), done, err)
	}
	checkTags(t, bmc, tags, at(1))
}

func TestInitErrors(t *testing.T) {
	ep := newEndpoint(t, bmcEID)
	if err := new(Requester).Init(ep, pldm.RequesterConfig{}); !errors.Is(err, pldm.ErrConfig) {
		t.Errorf("Requester: %v", err)
	}
	if err := new(Responder).Init(ep, pldm.ResponderConfig{}); !errors.Is(err, pldm.ErrConfig) {
		t.Errorf("Responder: %v", err)
	}
}

// A request that is not sent holds neither a tag nor an instance ID.
func TestRequestErrors(t *testing.T) {
	bmc := newEndpoint(t, bmcEID)
	q := newRequester(t, bmc, 2)
	msg := make([]byte, pldm.HeaderSize)
	other := mctp.Route{Destination: 0x0A, Link: hostLink, Unit: unit}
	for range pldm.MaxInstanceID + 2 {
		for _, tt := range []struct {
			name string
			to   mctp.Route
			typ  pldm.Type
			msg  []byte
			want error
		}{
			{"null EID", mctp.Route{Link: hostLink, Unit: unit}, 0, msg, ErrEID},
			{"broadcast", mctp.Route{Destination: mctp.EIDBroadcast, Unit: unit}, 0, msg, ErrEID},
			{"unit", mctp.Route{Destination: hostEID, Link: hostLink, Unit: unit - 1}, 0, msg, mctp.ErrTransmissionUnit},
			{"message", toHost, 0, msg[:2], pldm.ErrShortMessage},
			{"type", toHost, pldm.MaxType + 1, msg, pldm.ErrFieldRange},
		} {
			if _, err := q.Request(tt.to, tt.typ, 1, tt.msg, at(0)); !errors.Is(err, tt.want) {
				t.Fatalf("%s: %v, want %v", tt.name, err, tt.want)
			}
		}
	}
	checkTags(t, bmc, tags, at(0))

	if _, err := q.Request(toHost, 0, 1, msg, at(0)); err != nil {
		t.Fatal(err)
	}
	if msg[0] != 0x80 {
		t.Errorf("first request has header byte %02x, want instance ID 0", msg[0])
	}
	if _, err := q.Request(toHost, 0, 1, msg, at(0)); !errors.Is(err, pldm.ErrBusy) {
		t.Errorf("second request: %v, want ErrBusy", err)
	}
	if _, err := q.Request(other, 0, 1, make([]byte, 3), at(0)); err != nil {
		t.Fatal(err)
	}
	if _, err := q.Request(toHost, 0, 1, msg, at(0)); !errors.Is(err, pldm.ErrBusy) {
		t.Errorf("second request with every peer in use: %v, want ErrBusy", err)
	}
	third := mctp.Route{Destination: 0x0B, Link: hostLink, Unit: unit}
	if _, err := q.Request(third, 0, 1, make([]byte, 3), at(0)); !errors.Is(err, pldm.ErrTooManyPeers) {
		t.Errorf("third peer: %v, want ErrTooManyPeers", err)
	}
	if !q.Cancel(hostEID, at(1)) || q.Cancel(hostEID, at(1)) || !q.Cancel(0x0A, at(1)) {
		t.Error("Cancel does not report whether there was a request")
	}
	checkTags(t, bmc, tags, at(1))

	var held [tags]uint8
	for i := range held {
		tag, err := bmc.ReserveTag(toHost, at(2))
		if err != nil {
			t.Fatal(err)
		}
		held[i] = tag
	}
	if _, err := q.Request(toHost, 0, 1, msg, at(2)); !errors.Is(err, mctp.ErrTagUnavailable) {
		t.Errorf("no tag: %v, want ErrTagUnavailable", err)
	}
	bmc.ReleaseTag(toHost, held[3], at(2))
	if _, err := q.Request(toHost, 0, 1, msg, at(2)); err != nil {
		t.Errorf("free tag: %v", err)
	}
}

// Every try has the same tag, so that the response to any of them counts, and
// a second response is dropped.
func TestRetry(t *testing.T) {
	bmc, host := newEndpoint(t, bmcEID), newEndpoint(t, hostEID)
	q := newRequester(t, bmc, 1)
	e := &echo{}
	r := newResponder(t, host, pldm.TypeHandler{Type: pldm.TypeOEM, Handler: e})
	first, err := q.Request(toHost, pldm.TypeOEM, 1, []byte{0, 0, 0, 5}, at(0))
	if err != nil {
		t.Fatal(err)
	}
	if d, ok := q.NextDeadline(); !ok || d != at(300) {
		t.Fatalf("NextDeadline = %d, %v; want 300 ms", d, ok)
	}
	if _, ok := q.Poll(at(299)); ok {
		t.Fatal("retry before the timeout")
	}
	a, ok := q.Poll(at(300))
	if !ok || a.TimedOut || a.To != toHost || a.Message.Tag() != first.Tag() {
		t.Fatalf("Poll = %+v, %v; want a retry with tag %d", a, ok, first.Tag())
	}
	if _, ok := q.Poll(at(300)); ok {
		t.Fatal("two retries at once")
	}
	var responses []mctp.Fragmenter
	for _, f := range []mctp.Fragmenter{first, a.Message} {
		resp, ok, err := r.Handle(deliver(t, f, host, bmcLink, at(301)), unit, at(301))
		if err != nil || !ok {
			t.Fatalf("Handle = %v, %v", ok, err)
		}
		responses = append(responses, resp)
	}
	if e.runs[5] != 1 || e.from != pldm.Peer(bmcEID) {
		t.Errorf("handler ran %d times, for peer %d", e.runs[5], e.from)
	}
	m, done, err := q.Receive(deliver(t, responses[0], bmc, hostLink, at(302)), at(302))
	if err != nil || !done || !bytes.Equal(m.Payload(), []byte{0, 5}) {
		t.Fatalf("Receive = % x, %v, %v", m.Payload(), done, err)
	}
	if _, _, err := bmc.Receive(packets(t, responses[1])[0], hostLink, at(303)); !errors.Is(err, mctp.ErrUnexpectedResponse) {
		t.Errorf("second response: %v, want ErrUnexpectedResponse", err)
	}
	if _, ok := q.NextDeadline(); ok {
		t.Error("deadline without a request")
	}
	checkTags(t, bmc, tags, at(303))
}

func TestTimeout(t *testing.T) {
	bmc := newEndpoint(t, bmcEID)
	q := newRequester(t, bmc, 1)
	msg := make([]byte, pldm.HeaderSize)
	if _, err := q.Request(toHost, pldm.TypeOEM, 1, msg, at(0)); err != nil {
		t.Fatal(err)
	}
	for _, ms := range []int{300, 600} {
		if a, ok := q.Poll(at(ms)); !ok || a.TimedOut {
			t.Fatalf("%d ms: %+v, %v; want a retry", ms, a, ok)
		}
	}
	checkTags(t, bmc, tags-1, at(600))
	if a, ok := q.Poll(at(900)); !ok || !a.TimedOut || a.To != toHost {
		t.Fatalf("Poll = %+v, %v; want a timeout", a, ok)
	}
	checkTags(t, bmc, tags, at(900))

	// An endpoint that was initialized again has lost the tag.
	if _, err := q.Request(toHost, pldm.TypeOEM, 1, msg, at(1000)); err != nil {
		t.Fatal(err)
	}
	*bmc = *newEndpoint(t, bmcEID)
	if a, ok := q.Poll(at(1300)); !ok || !a.TimedOut {
		t.Errorf("lost tag: %+v, %v; want a timeout", a, ok)
	}
	if _, ok := q.NextDeadline(); ok {
		t.Error("lost tag: the request is still outstanding")
	}
}

func TestReceiveErrors(t *testing.T) {
	bmc := newEndpoint(t, bmcEID)
	q := newRequester(t, bmc, 1)
	// Another protocol has a request to the same peer outstanding.
	foreign, err := bmc.ReserveTag(toHost, at(0))
	if err != nil {
		t.Fatal(err)
	}
	f, err := q.Request(toHost, pldm.TypeOEM, 1, make([]byte, pldm.HeaderSize), at(0))
	if err != nil {
		t.Fatal(err)
	}
	good := mctp.Message{Source: hostEID, Link: hostLink, Tag: f.Tag(), Type: mctp.TypePLDM, Body: []byte{0, 0x3F, 1, 0}}
	for _, tt := range []struct {
		name   string
		change func(m *mctp.Message)
		want   error
	}{
		{"type", func(m *mctp.Message) { m.Type = mctp.TypeControl }, ErrNotPLDM},
		{"IC", func(m *mctp.Message) { m.IC = true }, ErrNotPLDM},
		{"tag owner", func(m *mctp.Message) { m.TagOwner = true }, pldm.ErrNotResponse},
		{"request", func(m *mctp.Message) { m.Body = []byte{0x80, 0x3F, 1, 0} }, pldm.ErrNotResponse},
		{"tag", func(m *mctp.Message) { m.Tag = foreign }, pldm.ErrUnexpected},
		{"EID", func(m *mctp.Message) { m.Source = 0x0A }, pldm.ErrUnexpected},
		{"instance ID", func(m *mctp.Message) { m.Body = []byte{1, 0x3F, 1, 0} }, pldm.ErrUnexpected},
		{"empty", func(m *mctp.Message) { m.Body = nil }, pldm.ErrShortMessage},
	} {
		m := good
		tt.change(&m)
		if _, done, err := q.Receive(m, at(1)); done || !errors.Is(err, tt.want) {
			t.Errorf("%s: %v, %v; want %v", tt.name, done, err, tt.want)
		}
	}
	checkTags(t, bmc, tags-2, at(1))
	if _, done, err := q.Receive(good, at(1)); !done || err != nil {
		t.Errorf("response: %v, %v", done, err)
	}
}

func TestHandleErrors(t *testing.T) {
	e := &echo{}
	r := newResponder(t, newEndpoint(t, hostEID), pldm.TypeHandler{Type: pldm.TypeOEM, Handler: e})
	good := mctp.Message{Source: bmcEID, Link: bmcLink, TagOwner: true, Type: mctp.TypePLDM, Body: []byte{0x80, 0x3F, 1}}
	for _, tt := range []struct {
		name   string
		unit   int
		change func(m *mctp.Message)
		want   error
	}{
		{"type", unit, func(m *mctp.Message) { m.Type = mctp.TypeSPDM }, ErrNotPLDM},
		{"IC", unit, func(m *mctp.Message) { m.IC = true }, ErrNotPLDM},
		{"tag owner", unit, func(m *mctp.Message) { m.TagOwner = false }, pldm.ErrNotRequest},
		{"response", unit, func(m *mctp.Message) { m.Body = []byte{0, 0x3F, 1, 0} }, pldm.ErrNotRequest},
		{"null EID", unit, func(m *mctp.Message) { m.Source = mctp.EIDNull }, ErrEID},
		{"unit", unit - 1, func(*mctp.Message) {}, mctp.ErrTransmissionUnit},
		{"empty", unit, func(m *mctp.Message) { m.Body = nil }, pldm.ErrShortMessage},
	} {
		m := good
		tt.change(&m)
		if _, ok, err := r.Handle(m, tt.unit, at(0)); ok || !errors.Is(err, tt.want) {
			t.Errorf("%s: %v, %v; want %v", tt.name, ok, err, tt.want)
		}
	}
	if e.calls != 0 {
		t.Errorf("handler ran %d times", e.calls)
	}
	datagram := good
	datagram.Body = []byte{0xC0, 0x3F, 1}
	if _, ok, err := r.Handle(datagram, unit, at(0)); ok || err != nil || e.calls != 1 {
		t.Errorf("datagram: %v, %v, %d calls", ok, err, e.calls)
	}
}

// Requests and responses of several packets on a link that loses, delays and
// repeats packets, but keeps their order: no request runs twice, every answer
// belongs to its request, and no tag stays behind.
func TestLossyLink(t *testing.T) {
	type packet struct {
		ms int
		b  []byte
	}
	for seed := range uint64(50) {
		rng := rand.New(rand.NewPCG(seed, 1))
		bmc, host := newEndpoint(t, bmcEID), newEndpoint(t, hostEID)
		q := newRequester(t, bmc, 1)
		e := &echo{busy: 3}
		r := newResponder(t, host, pldm.TypeHandler{Type: pldm.TypeOEM, Handler: e})
		var toHostQ, toBMCQ []packet
		send := func(link *[]packet, ms int, f mctp.Fragmenter) {
			for _, b := range packets(t, f) {
				due := ms + 1 + rng.IntN(40)
				if n := len(*link); n > 0 {
					due = max(due, (*link)[n-1].ms)
				}
				copies := 1
				switch rng.IntN(10) {
				case 0:
					copies = 0
				case 1:
					copies = 2
				}
				for range copies {
					*link = append(*link, packet{due, b})
				}
			}
		}
		receive := func(link *[]packet, ms int, ep *mctp.Endpoint, from mctp.LinkAddr, f func(mctp.Message)) {
			for len(*link) > 0 && (*link)[0].ms <= ms {
				// Damaged messages are dropped with an error.
				if m, ok, _ := ep.Receive((*link)[0].b, from, at(ms)); ok {
					f(m)
				}
				*link = (*link)[1:]
			}
		}
		seq, answered, timeouts, busy := 0, 0, 0, false
		var msg []byte
		ms := 0
		for ; seq < 100 || busy; ms++ {
			if !busy {
				seq++
				msg = make([]byte, pldm.HeaderSize+1+rng.IntN(200))
				for i := range msg[pldm.HeaderSize:] {
					msg[pldm.HeaderSize+i] = byte(seq + i)
				}
				f, err := q.Request(toHost, pldm.TypeOEM, 1, msg, at(ms))
				if err != nil {
					t.Fatalf("seed %d, %d ms: %v", seed, ms, err)
				}
				busy = true
				send(&toHostQ, ms, f)
			}
			receive(&toHostQ, ms, host, bmcLink, func(m mctp.Message) {
				f, ok, err := r.Handle(m, unit, at(ms))
				if err != nil || !ok {
					t.Fatalf("seed %d: Handle = %v, %v", seed, ok, err)
				}
				send(&toBMCQ, ms, f)
			})
			receive(&toBMCQ, ms, bmc, hostLink, func(m mctp.Message) {
				resp, done, err := q.Receive(m, at(ms))
				if err != nil && !errors.Is(err, pldm.ErrUnexpected) {
					t.Fatal(err)
				}
				if !done {
					return
				}
				busy = false
				if b := resp.Payload(); b[0] == byte(pldm.Success) {
					answered++
					if !bytes.Equal(b[1:], msg[pldm.HeaderSize:]) || e.runs[byte(seq)] != 1 {
						t.Fatalf("seed %d: request %d got % x, ran %d times", seed, seq, b, e.runs[byte(seq)])
					}
				}
			})
			for a, ok := q.Poll(at(ms)); ok; a, ok = q.Poll(at(ms)) {
				if a.TimedOut {
					timeouts++
					busy = false
					continue
				}
				send(&toHostQ, ms, a.Message)
			}
		}
		for n, runs := range e.runs {
			if runs > 1 {
				t.Fatalf("seed %d: request %d ran %d times", seed, n, runs)
			}
		}
		if answered < 50 || timeouts == 0 {
			t.Fatalf("seed %d: %d answered, %d timed out; want most answered, some not", seed, answered, timeouts)
		}
		checkTags(t, bmc, tags, at(ms))
	}
}

// A peer finds PLDM and the version of this binding with MCTP control.
func TestVersionSupport(t *testing.T) {
	bmc, host := newEndpoint(t, bmcEID), newEndpoint(t, hostEID)
	var r control.Responder
	if err := r.Init(control.ResponderConfig{
		Types: []control.TypeSupport{{Type: mctp.TypePLDM, Versions: []control.Version{Version}}},
	}); err != nil {
		t.Fatal(err)
	}
	f, err := bmc.Request(toHost, mctp.TypeControl, false, []byte{0x80, byte(control.GetVersionSupport), 0x01}, at(0))
	if err != nil {
		t.Fatal(err)
	}
	f, ok, err := r.Handle(host, deliver(t, f, host, bmcLink, at(0)))
	if err != nil || !ok {
		t.Fatalf("Handle = %v, %v", ok, err)
	}
	// Success, one entry, 1.0.0 (DSP0236 1.4.0, Table 18).
	want := []byte{0x00, byte(control.GetVersionSupport), 0x00, 0x01, 0xF1, 0xF0, 0xF0, 0x00}
	if m := deliver(t, f, bmc, hostLink, at(0)); !bytes.Equal(m.Body, want) {
		t.Errorf("response % x, want % x", m.Body, want)
	}
}

func TestZeroAllocs(t *testing.T) {
	bmc, host := newEndpoint(t, bmcEID), newEndpoint(t, hostEID)
	q := newRequester(t, bmc, 1)
	r := newResponder(t, host, pldm.TypeHandler{Type: pldm.TypeOEM, Handler: &echo{}})
	msg := make([]byte, pldm.HeaderSize+100)
	var buf [mctp.HeaderSize + unit]byte
	now := at(0)
	move := func(f *mctp.Fragmenter, ep *mctp.Endpoint, from mctp.LinkAddr) mctp.Message {
		for {
			n, err := f.Next(buf[:])
			if err != nil || n == 0 {
				panic("no message")
			}
			if m, ok, err := ep.Receive(buf[:n], from, now); err != nil {
				panic(err)
			} else if ok {
				return m
			}
		}
	}
	if n := testing.AllocsPerRun(100, func() {
		// A canceled request keeps its instance ID for some seconds.
		now += at(60_000)
		if _, err := q.Request(toHost, pldm.TypeOEM, 1, msg, now); err != nil {
			panic(err)
		}
		if _, ok := q.NextDeadline(); !ok {
			panic("no deadline")
		}
		now += at(300)
		a, ok := q.Poll(now)
		if !ok || a.TimedOut {
			panic("no retry")
		}
		f, ok, err := r.Handle(move(&a.Message, host, bmcLink), unit, now)
		if err != nil || !ok {
			panic("no response")
		}
		if _, done, err := q.Receive(move(&f, bmc, hostLink), now); !done || err != nil {
			panic("response not accepted")
		}
		if _, err := q.Request(toHost, pldm.TypeOEM, 1, msg, now); err != nil {
			panic(err)
		}
		q.Cancel(hostEID, now)
	}); n != 0 {
		t.Errorf("%v allocations, want 0", n)
	}
}

// FuzzMessage gives both sides arbitrary messages.
func FuzzMessage(f *testing.F) {
	f.Add(uint8(hostEID), uint8(0), uint8(1), false, []byte{0x00, 0x3F, 0x01, 0x00})
	f.Add(uint8(hostEID), uint8(0), uint8(1), true, []byte{0x80, 0x3F, 0x01, 0x00})
	f.Add(uint8(0), uint8(1), uint8(0x81), true, []byte{0xC0, 0x3F, 0x01})
	f.Fuzz(func(t *testing.T, src, tag, typ uint8, owner bool, body []byte) {
		ep := newEndpoint(t, bmcEID)
		q := newRequester(t, ep, 1)
		r := newResponder(t, ep, pldm.TypeHandler{Type: pldm.TypeOEM, Handler: &echo{}})
		sent, err := q.Request(toHost, pldm.TypeOEM, 1, make([]byte, pldm.HeaderSize), at(0))
		if err != nil {
			t.Fatal(err)
		}
		mt, ic := mctp.ParseTypeByte(typ)
		m := mctp.Message{Source: mctp.EID(src), Link: hostLink, TagOwner: owner, Tag: tag & mctp.MaxTag, Type: mt, IC: ic, Body: body}
		_, done, _ := q.Receive(m, at(1))
		if done && (owner || typ != 1 || m.Source != hostEID || m.Tag != sent.Tag()) {
			t.Fatalf("%+v taken for the response", m)
		}
		resp, ok, err := r.Handle(m, unit, at(1))
		if ok && (err != nil || !owner || typ != 1 || !m.Source.IsUnicast()) {
			t.Fatalf("%+v answered, %v", m, err)
		}
		if ok {
			if h := resp.Header(); h.TagOwner || h.Tag != m.Tag || h.Destination != m.Source || h.Source != bmcEID {
				t.Fatalf("response header %+v to %+v", h, m)
			}
		}
	})
}
