// SPDX-License-Identifier: Apache-2.0 OR MIT
// Copyright (c) The Kyanite Authors

package pldm

import (
	"errors"
	"time"
)

// Timing of request messages (DSP0240 8.4.2, Table 6).
const (
	// DefaultRetries is PN1, how often a request without a response is sent
	// again.
	DefaultRetries = 2

	// DefaultResponseTimeout is the minimum of PT2, how long a requester
	// waits for a response before it retries: PT1 of 100 ms for the responder
	// and twice PT4.
	DefaultResponseTimeout = 300 * time.Millisecond

	// MaxResponseTimeout is the maximum of PT2.
	MaxResponseTimeout = MinInstanceIDExpiry - 2*MaxTransmissionDelay

	// NotReadyDelay is PT5, how long a requester waits before it retries a
	// request that got [ErrorNotReady].
	NotReadyDelay = 250 * time.Millisecond

	// MaxTransmissionDelay is the maximum of PT4, the time a message takes
	// from one terminus to the other.
	MaxTransmissionDelay = 100 * time.Millisecond

	// MinInstanceIDExpiry and MaxInstanceIDExpiry bound PT3, the interval
	// after which the instance ID of an unanswered request expires.
	MinInstanceIDExpiry = 5 * time.Second
	MaxInstanceIDExpiry = 6 * time.Second
)

// retryWindow is how long after the first try a request may be repeated. A
// responder may forget the request after MinInstanceIDExpiry and would act on
// a retry that arrives later as if it were a new request.
const retryWindow = MinInstanceIDExpiry - MaxTransmissionDelay

var (
	// ErrConfig is returned by the Init methods for an invalid configuration.
	ErrConfig = errors.New("pldm: invalid configuration")

	// ErrBusy is returned for a request to a peer that has not answered the
	// previous one yet.
	ErrBusy = errors.New("pldm: request outstanding")

	// ErrTooManyPeers is returned for a request to a new peer when the state
	// of all others is still needed.
	ErrTooManyPeers = errors.New("pldm: too many peers")

	// ErrNoInstanceID is returned when all instance IDs for a peer belong to
	// recent requests that got no response.
	ErrNoInstanceID = errors.New("pldm: no instance ID available")

	// ErrUnexpected is returned for a response that matches no outstanding
	// request.
	ErrUnexpected = errors.New("pldm: response without a request")
)

// Peer identifies the transport address of another terminus. The application
// chooses the values, for example the EID for PLDM over MCTP; they need only
// differ between termini.
type Peer uint32

// RequesterConfig configures a [Requester].
type RequesterConfig struct {
	// Peers is the number of termini the requester tracks. At least one is
	// required. A peer that got no request for [MaxInstanceIDExpiry] makes
	// room for another.
	Peers int

	// ResponseTimeout is how long to wait for a response before a retry, at
	// most [MaxResponseTimeout]. Zero selects [DefaultResponseTimeout].
	ResponseTimeout time.Duration

	// Retries is how often to repeat a request. Zero selects
	// [DefaultRetries]. No retry is sent when about [MinInstanceIDExpiry] has
	// passed since the first try, however many are left.
	Retries int
}

// Requester numbers requests with instance IDs, matches responses to them and
// decides when to send a request again. It allows one outstanding request per
// peer, as DSP0240 8.4.2 requires, and any number of peers at once.
//
// The Requester performs no I/O and starts no goroutines. The caller sends
// the messages, passes received responses to Receive, calls Poll when
// NextDeadline is reached, and supplies the current time, which must not go
// back. It is not safe for concurrent use; its only allocation happens in
// Init.
type Requester struct {
	peers   []peerState
	timeout time.Duration
	retries int
}

type peerState struct {
	peer Peer
	used bool
	sent time.Time // when the last message was sent

	next uint8                        // where the search for an instance ID starts
	free [MaxInstanceID + 1]time.Time // when an abandoned instance ID can be used again

	// The outstanding request, if msg is not nil.
	msg      []byte
	header   Header
	first    time.Time // when it was first sent
	deadline time.Time // when to send it again or give up
	left     int       // retries left
}

// Init prepares q according to c, dropping all requests. It returns ErrConfig
// if c is invalid.
func (q *Requester) Init(c RequesterConfig) error {
	if c.ResponseTimeout == 0 {
		c.ResponseTimeout = DefaultResponseTimeout
	}
	if c.Retries == 0 {
		c.Retries = DefaultRetries
	}
	if c.Peers < 1 || c.Retries < 0 || c.ResponseTimeout < 0 || c.ResponseTimeout > MaxResponseTimeout {
		return ErrConfig
	}
	*q = Requester{peers: make([]peerState, c.Peers), timeout: c.ResponseTimeout, retries: c.Retries}
	return nil
}

// Request starts a request to peer to. msg is the message: [HeaderSize] bytes,
// which Request fills in, followed by the payload. The caller sends it at now.
// The Requester keeps msg for retries, so it must stay unchanged until the
// request ends: Receive returns its response, Poll reports that it timed out,
// or Cancel drops it.
//
// It returns ErrShortMessage if msg has no room for the header, ErrFieldRange
// for a type above [MaxType], and ErrBusy, ErrTooManyPeers or ErrNoInstanceID
// if the request has to wait.
func (q *Requester) Request(to Peer, t Type, cmd uint8, msg []byte, now time.Time) error {
	if len(msg) < HeaderSize {
		return ErrShortMessage
	}
	if t > MaxType {
		return ErrFieldRange
	}
	p := q.find(to)
	if p == nil {
		if p = q.vacant(now); p == nil {
			return ErrTooManyPeers
		}
		*p = peerState{peer: to, used: true}
	}
	if p.msg != nil {
		return ErrBusy
	}
	id, ok := p.instanceID(now)
	if !ok {
		return ErrNoInstanceID
	}
	h := Header{Request: true, InstanceID: id, Type: t, Command: cmd}
	if _, err := h.Encode(msg); err != nil {
		return err
	}
	p.next = (id + 1) & MaxInstanceID
	p.msg, p.header = msg, h
	p.first, p.sent = now, now
	p.deadline = now.Add(q.timeout)
	p.left = q.retries
	return nil
}

// find returns the state of a peer, or nil if it is not tracked.
func (q *Requester) find(peer Peer) *peerState {
	for i := range q.peers {
		if p := &q.peers[i]; p.used && p.peer == peer {
			return p
		}
	}
	return nil
}

// vacant returns a state that is unused or whose peer has forgotten the last
// instance ID, or nil.
func (q *Requester) vacant(now time.Time) *peerState {
	for i := range q.peers {
		p := &q.peers[i]
		if !p.used || p.msg == nil && !now.Before(p.sent.Add(MaxInstanceIDExpiry)) {
			return p
		}
	}
	return nil
}

// instanceID returns the next instance ID that is not held back.
func (p *peerState) instanceID(now time.Time) (uint8, bool) {
	for i := range uint8(MaxInstanceID + 1) {
		id := (p.next + i) & MaxInstanceID
		if !now.Before(p.free[id]) {
			return id, true
		}
	}
	return 0, false
}

// canRetry reports whether the request may be sent again at t.
func (p *peerState) canRetry(t time.Time) bool {
	return p.left > 0 && t.Sub(p.first) <= retryWindow
}

// abandon ends the request without a response. The peer may still remember
// the instance ID, so that a new request with it would pass for a retry.
func (p *peerState) abandon() {
	p.free[p.header.InstanceID] = p.sent.Add(MaxInstanceIDExpiry)
	p.msg = nil
}

// Receive processes the message in b that arrived from a peer. It returns the
// response and true if the message ends the outstanding request to that peer;
// the response aliases b. A response with an error completion code ends the
// request as well. [ErrorNotReady] does so only when no retry is left; before
// that, Receive returns false and Poll sends the request again.
//
// Other messages are to be dropped and return an error: that of [NewMessage]
// or [Message.Validate], ErrNotResponse for a request, which belongs to a
// [Responder], and ErrUnexpected if no outstanding request matches.
func (q *Requester) Receive(from Peer, b []byte, now time.Time) (Message, bool, error) {
	m, err := NewMessage(b)
	if err != nil {
		return Message{}, false, err
	}
	if err := m.Validate(); err != nil {
		return Message{}, false, err
	}
	if m.Request() {
		return Message{}, false, ErrNotResponse
	}
	p := q.find(from)
	if p == nil || p.msg == nil || !m.Answers(p.header) {
		return Message{}, false, ErrUnexpected
	}
	cc, err := m.CompletionCode()
	if err != nil {
		return Message{}, false, err
	}
	if retry := now.Add(NotReadyDelay); cc == ErrorNotReady && p.canRetry(retry) {
		p.deadline = retry
		return Message{}, false, nil
	}
	p.msg = nil
	return m, true, nil
}

// Action is what [Requester.Poll] asks of the caller.
type Action struct {
	Peer Peer

	// Message is the request message given to Request.
	Message []byte

	// TimedOut is set if the request ended without a response. Otherwise the
	// caller sends Message to Peer again.
	TimedOut bool
}

// Poll returns the next request that has to be sent again or that timed out
// at now, and false if there is none. The caller calls it until it returns
// false.
func (q *Requester) Poll(now time.Time) (Action, bool) {
	for i := range q.peers {
		p := &q.peers[i]
		if p.msg == nil || now.Before(p.deadline) {
			continue
		}
		a := Action{Peer: p.peer, Message: p.msg}
		if p.canRetry(now) {
			p.left--
			p.sent = now
			p.deadline = now.Add(q.timeout)
			return a, true
		}
		a.TimedOut = true
		p.abandon()
		return a, true
	}
	return Action{}, false
}

// NextDeadline returns the earliest time at which Poll has something to
// report, and false if no request is outstanding.
func (q *Requester) NextDeadline() (time.Time, bool) {
	var next time.Time
	found := false
	for i := range q.peers {
		p := &q.peers[i]
		if p.msg != nil && (!found || p.deadline.Before(next)) {
			next, found = p.deadline, true
		}
	}
	return next, found
}

// Cancel drops the outstanding request to a peer and reports whether there was
// one. The peer may still act on it.
func (q *Requester) Cancel(peer Peer) bool {
	p := q.find(peer)
	if p == nil || p.msg == nil {
		return false
	}
	p.abandon()
	return true
}
