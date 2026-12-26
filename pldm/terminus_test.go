// SPDX-License-Identifier: Apache-2.0 OR MIT
// Copyright (c) The Kyanite Authors

package pldm

import (
	"bytes"
	"errors"
	"math/rand/v2"
	"testing"
	"time"
)

var epoch = time.Unix(1000, 0)

// at returns the time ms milliseconds into a test.
func at(ms int) time.Time { return epoch.Add(time.Duration(ms) * time.Millisecond) }

func newRequester(t testing.TB, c RequesterConfig) *Requester {
	t.Helper()
	q := new(Requester)
	if err := q.Init(c); err != nil {
		t.Fatal(err)
	}
	return q
}

// response returns the response to request msg with completion code cc.
func response(t testing.TB, msg []byte, cc CompletionCode) []byte {
	t.Helper()
	m, err := NewMessage(msg)
	if err != nil {
		t.Fatal(err)
	}
	b := make([]byte, HeaderSize+1)
	if _, err := m.Header().Response().Encode(b); err != nil {
		t.Fatal(err)
	}
	b[HeaderSize] = byte(cc)
	return b
}

func TestRequesterConfig(t *testing.T) {
	for _, tt := range []struct {
		name    string
		c       RequesterConfig
		wantErr error
	}{
		{"defaults", RequesterConfig{Peers: 1}, nil},
		{"longest timeout", RequesterConfig{Peers: 1, ResponseTimeout: 4800 * time.Millisecond}, nil},
		{"no peers", RequesterConfig{}, ErrConfig},
		{"retries", RequesterConfig{Peers: 1, Retries: -1}, ErrConfig},
		{"negative timeout", RequesterConfig{Peers: 1, ResponseTimeout: -1}, ErrConfig},
		{"long timeout", RequesterConfig{Peers: 1, ResponseTimeout: 4801 * time.Millisecond}, ErrConfig},
	} {
		if err := new(Requester).Init(tt.c); !errors.Is(err, tt.wantErr) {
			t.Errorf("%s: %v, want %v", tt.name, err, tt.wantErr)
		}
	}
}

// What Poll reports when nobody answers, or only with ERROR_NOT_READY.
func TestRequesterRetries(t *testing.T) {
	const none, resend, timedOut = 0, 1, 2
	type step struct {
		ms       int
		notReady bool // a response arrives before the poll
		want     int
	}
	tests := []struct {
		name  string
		c     RequesterConfig
		steps []step
	}{
		{
			// Table 6: PT2 is 300 ms and PN1 is 2.
			name: "no response",
			steps: []step{
				{0, false, none},
				{299, false, none},
				{300, false, resend},
				{300, false, none},
				{599, false, none},
				{600, false, resend},
				{900, false, timedOut},
				{901, false, none},
			},
		},
		{
			// Table 6: PT5 is 250 ms.
			name: "not ready",
			steps: []step{
				{100, true, none},
				{349, false, none},
				{350, false, resend},
				{650, false, resend},
				{950, false, timedOut},
			},
		},
		{
			name: "no retry late in the instance ID's life",
			c:    RequesterConfig{ResponseTimeout: 2 * time.Second, Retries: 9},
			steps: []step{
				{2000, false, resend},
				{4000, false, resend},
				{6000, false, timedOut},
			},
		},
		{
			name: "last moment for a retry",
			c:    RequesterConfig{Retries: 1},
			steps: []step{
				{4900, false, resend},
			},
		},
		{
			name: "too late for a retry",
			c:    RequesterConfig{Retries: 1},
			steps: []step{
				{4901, false, timedOut},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.c.Peers = 1
			q := newRequester(t, tt.c)
			msg := []byte{0, 0, 0, 0x42}
			if err := q.Request(9, TypeBase, 1, msg, at(0)); err != nil {
				t.Fatal(err)
			}
			sent := bytes.Clone(msg)
			for _, s := range tt.steps {
				if s.notReady {
					if _, done, err := q.Receive(9, response(t, msg, ErrorNotReady), at(s.ms)); done || err != nil {
						t.Fatalf("%d ms: Receive = %v, %v", s.ms, done, err)
					}
				}
				a, ok := q.Poll(at(s.ms))
				if ok != (s.want != none) || a.TimedOut != (s.want == timedOut) {
					t.Fatalf("%d ms: Poll = %+v, %v", s.ms, a, ok)
				}
				if ok && (a.Peer != 9 || !bytes.Equal(a.Message, sent)) {
					t.Fatalf("%d ms: Poll = %+v, want message % x", s.ms, a, sent)
				}
			}
		})
	}
}

func TestRequesterReceive(t *testing.T) {
	q := newRequester(t, RequesterConfig{Peers: 2})
	msg := []byte{0, 0, 0}
	if err := q.Request(9, TypeBIOS, 0x0C, msg, at(0)); err != nil {
		t.Fatal(err)
	}
	if want := []byte{0x80, 0x03, 0x0C}; !bytes.Equal(msg, want) {
		t.Fatalf("message % x, want % x", msg, want)
	}
	steps := []struct {
		name    string
		from    Peer
		b       []byte
		done    bool
		wantErr error
	}{
		{"short", 9, []byte{0x00, 0x03}, false, ErrShortMessage},
		{"header version", 9, []byte{0x00, 0x43, 0x0C, 0x00}, false, ErrHeaderVersion},
		{"no completion code", 9, []byte{0x00, 0x03, 0x0C}, false, ErrShortMessage},
		{"request", 9, []byte{0x80, 0x03, 0x0C}, false, ErrNotResponse},
		{"other peer", 8, []byte{0x00, 0x03, 0x0C, 0x00}, false, ErrUnexpected},
		{"other instance ID", 9, []byte{0x01, 0x03, 0x0C, 0x00}, false, ErrUnexpected},
		{"other command", 9, []byte{0x00, 0x03, 0x0D, 0x00}, false, ErrUnexpected},
		{"response", 9, []byte{0x00, 0x03, 0x0C, 0x05}, true, nil},
		{"duplicate", 9, []byte{0x00, 0x03, 0x0C, 0x05}, false, ErrUnexpected},
	}
	for _, s := range steps {
		m, done, err := q.Receive(s.from, s.b, at(1))
		if done != s.done || !errors.Is(err, s.wantErr) {
			t.Fatalf("%s: %v, %v; want %v, %v", s.name, done, err, s.done, s.wantErr)
		}
		if done && !bytes.Equal(m.Bytes(), s.b) {
			t.Fatalf("%s: got % x", s.name, m.Bytes())
		}
	}
	if d, ok := q.NextDeadline(); ok {
		t.Errorf("deadline %v without a request", d)
	}
}

// ERROR_NOT_READY is the result once no retry is left.
func TestRequesterNotReadyLast(t *testing.T) {
	q := newRequester(t, RequesterConfig{Peers: 1, Retries: 1})
	msg := make([]byte, HeaderSize)
	if err := q.Request(9, TypeBase, 1, msg, at(0)); err != nil {
		t.Fatal(err)
	}
	b := response(t, msg, ErrorNotReady)
	if _, done, err := q.Receive(9, b, at(10)); done || err != nil {
		t.Fatalf("first: %v, %v", done, err)
	}
	if a, ok := q.Poll(at(260)); !ok || a.TimedOut {
		t.Fatalf("Poll = %+v, %v; want a retry", a, ok)
	}
	m, done, err := q.Receive(9, b, at(270))
	if !done || err != nil {
		t.Fatalf("last: %v, %v", done, err)
	}
	if cc, err := m.CompletionCode(); cc != ErrorNotReady || err != nil {
		t.Errorf("completion code %v, %v", cc, err)
	}
}

func TestRequesterErrors(t *testing.T) {
	q := newRequester(t, RequesterConfig{Peers: 1})
	msg := make([]byte, HeaderSize)
	steps := []struct {
		name    string
		peer    Peer
		typ     Type
		msg     []byte
		ms      int
		wantErr error
	}{
		{"short", 1, TypeBase, msg[:2], 0, ErrShortMessage},
		{"type", 1, 0x40, msg, 0, ErrFieldRange},
		// The two above did not take the only slot.
		{"first", 2, TypeBase, msg, 0, nil},
		{"same peer", 2, TypeBase, msg, 0, ErrBusy},
		{"other peer", 3, TypeBase, msg, 0, ErrTooManyPeers},
	}
	for _, s := range steps {
		if err := q.Request(s.peer, s.typ, 1, s.msg, at(s.ms)); !errors.Is(err, s.wantErr) {
			t.Fatalf("%s: %v, want %v", s.name, err, s.wantErr)
		}
	}
	if q.Cancel(3) || !q.Cancel(2) || q.Cancel(2) {
		t.Error("Cancel does not report whether there was a request")
	}
	// The instance ID given to peer 2 lives for 6 s.
	if err := q.Request(3, TypeBase, 1, msg, at(5999)); !errors.Is(err, ErrTooManyPeers) {
		t.Errorf("before expiry: %v, want ErrTooManyPeers", err)
	}
	if err := q.Request(3, TypeBase, 1, msg, at(6000)); err != nil {
		t.Errorf("after expiry: %v", err)
	}
}

func TestInstanceIDs(t *testing.T) {
	q := newRequester(t, RequesterConfig{Peers: 2})
	msg := make([]byte, HeaderSize)
	request := func(peer Peer, ms int) (uint8, error) {
		err := q.Request(peer, TypeBase, 1, msg, at(ms))
		return msg[0] & 0x1F, err
	}
	// Answered IDs are free at once, and each peer has its own.
	for i := range 40 {
		id, err := request(1, 0)
		if err != nil || int(id) != i%32 {
			t.Fatalf("request %d: ID %d, %v", i, id, err)
		}
		if _, done, err := q.Receive(1, response(t, msg, Success), at(0)); !done || err != nil {
			t.Fatal(done, err)
		}
	}
	if id, err := request(2, 0); id != 0 || err != nil {
		t.Fatalf("peer 2: ID %d, %v", id, err)
	}
	q.Cancel(2)

	// Abandoned IDs are held back for 6 s, one by one.
	for i := range 32 {
		if id, err := request(1, i); err != nil || int(id) != (8+i)%32 {
			t.Fatalf("abandoned %d: ID %d, %v", i, id, err)
		}
		q.Cancel(1)
	}
	if _, err := request(1, 5999); !errors.Is(err, ErrNoInstanceID) {
		t.Errorf("all abandoned: %v, want ErrNoInstanceID", err)
	}
	if id, err := request(1, 6000); err != nil || id != 8 {
		t.Errorf("after 6 s: ID %d, %v; want 8", id, err)
	}
}

// The expiry counts from the last retry, not from the first try.
func TestInstanceIDExpiryAfterRetry(t *testing.T) {
	q := newRequester(t, RequesterConfig{Peers: 1})
	msg := make([]byte, HeaderSize)
	if err := q.Request(1, TypeBase, 1, msg, at(0)); err != nil {
		t.Fatal(err)
	}
	for _, ms := range []int{300, 600, 900} {
		if _, ok := q.Poll(at(ms)); !ok {
			t.Fatalf("%d ms: nothing to do", ms)
		}
	}
	// Hold back the other 31 IDs for longer than ID 0.
	for range 31 {
		if err := q.Request(1, TypeBase, 1, msg, at(900)); err != nil {
			t.Fatal(err)
		}
		q.Cancel(1)
	}
	if err := q.Request(1, TypeBase, 1, msg, at(6599)); !errors.Is(err, ErrNoInstanceID) {
		t.Errorf("6599 ms: %v, want ErrNoInstanceID", err)
	}
	if err := q.Request(1, TypeBase, 1, msg, at(6600)); err != nil || msg[0]&0x1F != 0 {
		t.Errorf("6600 ms: message % x, %v; want ID 0", msg, err)
	}
}

// A peer is tracked until its last instance ID has expired, retries included.
func TestPeerExpiryAfterRetry(t *testing.T) {
	q := newRequester(t, RequesterConfig{Peers: 1})
	msg := make([]byte, HeaderSize)
	if err := q.Request(1, TypeBase, 1, msg, at(0)); err != nil {
		t.Fatal(err)
	}
	for _, ms := range []int{300, 600, 900} {
		if _, ok := q.Poll(at(ms)); !ok {
			t.Fatalf("%d ms: nothing to do", ms)
		}
	}
	if err := q.Request(2, TypeBase, 1, msg, at(6599)); !errors.Is(err, ErrTooManyPeers) {
		t.Errorf("6599 ms: %v, want ErrTooManyPeers", err)
	}
	if err := q.Request(2, TypeBase, 1, msg, at(6600)); err != nil {
		t.Errorf("6600 ms: %v", err)
	}
}

func TestNextDeadline(t *testing.T) {
	q := newRequester(t, RequesterConfig{Peers: 3})
	for i, ms := range []int{20, 10, 30} {
		if err := q.Request(Peer(i), TypeBase, 1, make([]byte, HeaderSize), at(ms)); err != nil {
			t.Fatal(err)
		}
	}
	if d, ok := q.NextDeadline(); !ok || !d.Equal(at(310)) {
		t.Errorf("deadline %v, %v; want %v", d, ok, at(310))
	}
	q.Cancel(1)
	if d, ok := q.NextDeadline(); !ok || !d.Equal(at(320)) {
		t.Errorf("deadline %v, %v; want %v", d, ok, at(320))
	}
}

// counter is a handler whose command is not idempotent: it counts, and
// answers the count.
type counter struct {
	n         int
	busy      int // answers ErrorNotReady this many times
	datagrams int
}

func (c *counter) HandlePLDM(_ Peer, req Message, payload []byte) int {
	if req.Datagram() {
		c.datagrams++
		return 0
	}
	if c.busy > 0 {
		c.busy--
		payload[0] = byte(ErrorNotReady)
		return 1
	}
	c.n++
	payload[0] = byte(Success)
	payload[1] = byte(c.n)
	return 2
}

// size is a handler that returns a fixed size.
type size int

func (s size) HandlePLDM(Peer, Message, []byte) int { return int(s) }

func newResponder(t testing.TB, requesters int, handlers ...TypeHandler) *Responder {
	t.Helper()
	r := new(Responder)
	if err := r.Init(ResponderConfig{Handlers: handlers, Requesters: requesters, MaxResponse: 8}); err != nil {
		t.Fatal(err)
	}
	return r
}

func TestResponderConfig(t *testing.T) {
	h := new(counter)
	for _, tt := range []struct {
		name string
		c    ResponderConfig
	}{
		{"no requesters", ResponderConfig{MaxResponse: 8}},
		{"no room for a completion code", ResponderConfig{Requesters: 1, MaxResponse: HeaderSize}},
		{"no handler", ResponderConfig{Requesters: 1, MaxResponse: 8, Handlers: []TypeHandler{{Type: 1}}}},
		{"type", ResponderConfig{Requesters: 1, MaxResponse: 8, Handlers: []TypeHandler{{0x40, h}}}},
		{"twice", ResponderConfig{Requesters: 1, MaxResponse: 8, Handlers: []TypeHandler{{1, h}, {1, h}}}},
	} {
		if err := new(Responder).Init(tt.c); !errors.Is(err, ErrConfig) {
			t.Errorf("%s: %v, want ErrConfig", tt.name, err)
		}
	}
}

func TestResponder(t *testing.T) {
	c := &counter{}
	r := newResponder(t, 2, TypeHandler{TypeBIOS, c}, TypeHandler{TypeFRU, size(6)}, TypeHandler{TypeRDE, size(0)})
	steps := []struct {
		name    string
		from    Peer
		ms      int
		busy    int
		b       []byte
		want    []byte
		wantErr error
	}{
		{name: "short", b: []byte{0x80, 0x03}, wantErr: ErrShortMessage},
		{name: "header version", b: []byte{0x80, 0x43, 0x01}, wantErr: ErrHeaderVersion},
		{name: "response", b: []byte{0x00, 0x03, 0x01, 0x00}, wantErr: ErrNotRequest},
		{name: "unknown type", b: []byte{0x81, 0x02, 0x01}, want: []byte{0x01, 0x02, 0x01, 0x20}},
		{name: "unknown type, datagram", b: []byte{0xC1, 0x02, 0x01}, wantErr: ErrUnsupportedType},
		{name: "datagram", b: []byte{0xC1, 0x03, 0x01}},
		{name: "size too large", b: []byte{0x81, 0x04, 0x01}, want: []byte{0x01, 0x04, 0x01, 0x01}},
		{name: "size zero", b: []byte{0x81, 0x06, 0x01}, want: []byte{0x01, 0x06, 0x01, 0x01}},

		{name: "new", from: 1, b: []byte{0x85, 0x03, 0x01}, want: []byte{0x05, 0x03, 0x01, 0x00, 1}},
		{name: "retry", from: 1, ms: 4999, b: []byte{0x85, 0x03, 0x01}, want: []byte{0x05, 0x03, 0x01, 0x00, 1}},
		{name: "expired", from: 1, ms: 5000, b: []byte{0x85, 0x03, 0x01}, want: []byte{0x05, 0x03, 0x01, 0x00, 2}},
		{name: "other peer", from: 2, ms: 5001, b: []byte{0x85, 0x03, 0x01}, want: []byte{0x05, 0x03, 0x01, 0x00, 3}},
		{name: "first peer again", from: 1, ms: 5002, b: []byte{0x85, 0x03, 0x01}, want: []byte{0x05, 0x03, 0x01, 0x00, 2}},
		{name: "other instance ID", from: 1, ms: 5003, b: []byte{0x86, 0x03, 0x01}, want: []byte{0x06, 0x03, 0x01, 0x00, 4}},
		{name: "other command", from: 1, ms: 5004, b: []byte{0x86, 0x03, 0x02}, want: []byte{0x06, 0x03, 0x02, 0x00, 5}},

		// Peer 2 has the oldest request and makes room for peer 3.
		{name: "third peer", from: 3, ms: 5005, b: []byte{0x85, 0x03, 0x01}, want: []byte{0x05, 0x03, 0x01, 0x00, 6}},
		{name: "kept", from: 1, ms: 5006, b: []byte{0x86, 0x03, 0x02}, want: []byte{0x06, 0x03, 0x02, 0x00, 5}},
		{name: "forgotten", from: 2, ms: 5007, b: []byte{0x85, 0x03, 0x01}, want: []byte{0x05, 0x03, 0x01, 0x00, 7}},

		// A failed request runs again.
		{name: "not ready", from: 2, ms: 5008, busy: 1, b: []byte{0x87, 0x03, 0x01}, want: []byte{0x07, 0x03, 0x01, 0x04}},
		{name: "ready", from: 2, ms: 5009, b: []byte{0x87, 0x03, 0x01}, want: []byte{0x07, 0x03, 0x01, 0x00, 8}},
	}
	for _, s := range steps {
		c.busy = s.busy
		got, err := r.Handle(s.from, s.b, at(s.ms))
		if !errors.Is(err, s.wantErr) || !bytes.Equal(got, s.want) {
			t.Fatalf("%s: % x, %v; want % x, %v", s.name, got, err, s.want, s.wantErr)
		}
	}
	if c.datagrams != 1 {
		t.Errorf("%d datagrams handled, want 1", c.datagrams)
	}
}

// sequencer counts how often it ran each request, which carries its number as
// payload. It is not ready for every third request it has not run yet.
type sequencer struct {
	calls int
	runs  map[byte]int
}

func (s *sequencer) HandlePLDM(_ Peer, req Message, payload []byte) int {
	s.calls++
	if s.calls%3 == 0 {
		payload[0] = byte(ErrorNotReady)
		return 1
	}
	seq := req.Payload()[0]
	s.runs[seq]++
	payload[0] = byte(Success)
	payload[1] = seq
	return 2
}

// A requester and a responder on a link that loses, delays and repeats
// messages, but keeps their order: no request runs twice, and one that was
// answered with success ran.
func TestLossyLink(t *testing.T) {
	type packet struct {
		ms int
		b  []byte
	}
	for seed := range uint64(200) {
		rng := rand.New(rand.NewPCG(seed, 1))
		s := &sequencer{runs: map[byte]int{}}
		r := newResponder(t, 1, TypeHandler{TypeOEM, s})
		q := newRequester(t, RequesterConfig{Peers: 1})
		var requests, responses []packet
		send := func(link *[]packet, ms int, b []byte) {
			due := ms + 1 + rng.IntN(100)
			if n := len(*link); n > 0 {
				due = max(due, (*link)[n-1].ms)
			}
			for range rng.IntN(3) { // lost, sent, or sent twice
				*link = append(*link, packet{due, bytes.Clone(b)})
			}
		}
		receive := func(link *[]packet, ms int) ([]byte, bool) {
			if len(*link) == 0 || (*link)[0].ms > ms {
				return nil, false
			}
			b := (*link)[0].b
			*link = (*link)[1:]
			return b, true
		}
		msg := make([]byte, HeaderSize+1)
		seq, answered, timeouts := byte(0), 0, 0
		busy := false
		for ms := 0; seq < 100; ms++ {
			if !busy {
				seq++
				msg[HeaderSize] = seq
				if err := q.Request(1, TypeOEM, 1, msg, at(ms)); err != nil {
					t.Fatalf("seed %d, %d ms: %v", seed, ms, err)
				}
				busy = true
				send(&requests, ms, msg)
			}
			for b, ok := receive(&requests, ms); ok; b, ok = receive(&requests, ms) {
				resp, err := r.Handle(1, b, at(ms))
				if err != nil {
					t.Fatal(err)
				}
				send(&responses, ms, resp)
			}
			for b, ok := receive(&responses, ms); ok; b, ok = receive(&responses, ms) {
				m, done, err := q.Receive(1, b, at(ms))
				if err != nil && !errors.Is(err, ErrUnexpected) {
					t.Fatal(err)
				}
				if !done {
					continue
				}
				busy = false
				if m.Payload()[0] == byte(Success) {
					answered++
					if got := m.Payload()[1]; got != seq || s.runs[seq] != 1 {
						t.Fatalf("seed %d: request %d got answer %d, ran %d times", seed, seq, got, s.runs[seq])
					}
				}
			}
			for a, ok := q.Poll(at(ms)); ok; a, ok = q.Poll(at(ms)) {
				if a.TimedOut {
					timeouts++
					busy = false
					continue
				}
				send(&requests, ms, a.Message)
			}
		}
		for n, runs := range s.runs {
			if runs > 1 {
				t.Fatalf("seed %d: request %d ran %d times", seed, n, runs)
			}
		}
		if answered == 0 || timeouts == 0 {
			t.Fatalf("seed %d: %d answered, %d timed out; want some of each", seed, answered, timeouts)
		}
	}
}

func TestExchangeZeroAllocs(t *testing.T) {
	r := newResponder(t, 1, TypeHandler{TypeOEM, &counter{}})
	q := newRequester(t, RequesterConfig{Peers: 1})
	msg := make([]byte, HeaderSize)
	if n := testing.AllocsPerRun(100, func() {
		if err := q.Request(1, TypeOEM, 1, msg, at(0)); err != nil {
			panic(err)
		}
		if a, ok := q.Poll(at(300)); !ok || a.TimedOut {
			panic("no retry")
		}
		resp, err := r.Handle(1, msg, at(300))
		if err != nil {
			panic(err)
		}
		if _, done, err := q.Receive(1, resp, at(300)); !done || err != nil {
			panic("no response")
		}
	}); n != 0 {
		t.Errorf("%v allocations, want 0", n)
	}
}

// FuzzTerminus feeds a requester and a responder arbitrary messages.
func FuzzTerminus(f *testing.F) {
	f.Add([]byte{0x80, 0x3F, 0x01}, uint8(0))
	f.Add([]byte{0x00, 0x3F, 0x01, 0x00}, uint8(1))
	f.Add([]byte{0x00, 0x3F, 0x01, 0x04}, uint8(1))
	f.Add([]byte{0xC0, 0x3F, 0x01}, uint8(2))
	f.Fuzz(func(t *testing.T, b []byte, peer uint8) {
		r := newResponder(t, 1, TypeHandler{TypeOEM, &counter{}})
		q := newRequester(t, RequesterConfig{Peers: 1})
		msg := make([]byte, HeaderSize)
		if err := q.Request(1, TypeOEM, 1, msg, at(0)); err != nil {
			t.Fatal(err)
		}
		m, done, _ := q.Receive(Peer(peer), b, at(1))
		if done && (peer != 1 || m.Header() != Header{Type: TypeOEM, Command: 1}) {
			t.Fatalf("% x from %d taken for the response", b, peer)
		}
		resp, err := r.Handle(Peer(peer), b, at(1))
		if err != nil || resp == nil {
			return
		}
		req, err := NewMessage(b)
		if err != nil {
			t.Fatal(err)
		}
		got, err := NewMessage(resp)
		if err != nil || got.Validate() != nil || !got.Answers(req.Header()) {
			t.Fatalf("% x answered with % x", b, resp)
		}
	})
}
