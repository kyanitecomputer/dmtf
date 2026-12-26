// SPDX-License-Identifier: Apache-2.0 OR MIT
// Copyright (c) The Kyanite Authors

package pldm

import (
	"errors"
	"time"
)

var (
	// ErrNotRequest is returned when a [Responder] is given a response, which
	// belongs to a [Requester].
	ErrNotRequest = errors.New("pldm: not a request message")

	// ErrUnsupportedType is returned for a datagram of a type without a
	// handler.
	ErrUnsupportedType = errors.New("pldm: no handler for the PLDM type")
)

// Handler answers the requests of one PLDM type.
type Handler interface {
	// HandlePLDM acts on req, which came from a peer, writes the payload of
	// the response, starting with the completion code, to payload and returns
	// its size. It answers [ErrorUnsupportedCommand] to commands it does not
	// know. A size outside of payload, or 0, is answered with [Error].
	//
	// For a datagram payload is nil and the result is ignored. req and
	// payload are only valid during the call.
	HandlePLDM(from Peer, req Message, payload []byte) int
}

// TypeHandler assigns a handler to a PLDM type.
type TypeHandler struct {
	Type    Type
	Handler Handler
}

// ResponderConfig configures a [Responder].
type ResponderConfig struct {
	// Handlers lists the supported PLDM types, each once. DSP0240 requires
	// [TypeBase], which package pldm/base handles.
	Handlers []TypeHandler

	// Requesters is the number of peers whose last request is remembered. At
	// least one is required. Beyond that, the peer whose request is the oldest
	// is forgotten and its retries count as new requests.
	Requesters int

	// MaxResponse is the size of the largest response message, header
	// included.
	MaxResponse int
}

// Responder passes requests to the handler of their PLDM type and builds the
// responses. A retry of a request that succeeded gets the same response
// again without another call to the handler, so that a lost response does not
// make a command run twice (DSP0240 8.4.1). Only the last request of each peer
// is remembered, so this relies on a transport that keeps the order of the
// messages from one peer.
//
// The Responder performs no I/O, and handlers run inside Handle; one that
// needs longer than the 100 ms a response may take answers [ErrorNotReady]
// until it is done. A Responder is not safe for concurrent use; its only
// allocations happen in Init.
type Responder struct {
	handlers []TypeHandler
	last     []lastRequest
}

// lastRequest is the last request of a peer and the response to it.
type lastRequest struct {
	peer   Peer
	used   bool
	header Header
	at     time.Time
	buf    []byte
	size   int // of the response in buf, 0 if a retry has to run again
}

// Init prepares r according to c, forgetting all requests. It returns
// ErrConfig if c is invalid.
func (r *Responder) Init(c ResponderConfig) error {
	if c.Requesters < 1 || c.MaxResponse <= HeaderSize {
		return ErrConfig
	}
	for i, h := range c.Handlers {
		if h.Type > MaxType || h.Handler == nil {
			return ErrConfig
		}
		for _, other := range c.Handlers[:i] {
			if other.Type == h.Type {
				return ErrConfig
			}
		}
	}
	*r = Responder{handlers: c.Handlers, last: make([]lastRequest, c.Requesters)}
	for i := range r.last {
		r.last[i].buf = make([]byte, c.MaxResponse)
	}
	return nil
}

// Handle processes the message in b that arrived from a peer and returns the
// response message to send back, or nil if it was a datagram. The response is
// valid until the next call.
//
// Messages that DSP0240 8.3 says to drop return an error: that of
// [NewMessage] or [Message.Validate], ErrNotRequest for a response, and
// ErrUnsupportedType for a datagram of a type without a handler. A request of
// such a type is answered with [ErrorInvalidType].
func (r *Responder) Handle(from Peer, b []byte, now time.Time) ([]byte, error) {
	m, err := NewMessage(b)
	if err != nil {
		return nil, err
	}
	if err := m.Validate(); err != nil {
		return nil, err
	}
	if !m.Request() {
		return nil, ErrNotRequest
	}
	handler := r.handler(m.Type())
	if m.Datagram() {
		if handler == nil {
			return nil, ErrUnsupportedType
		}
		handler.HandlePLDM(from, m, nil)
		return nil, nil
	}

	h := m.Header()
	l := r.lastOf(from)
	if l.used && l.peer == from && l.header == h && l.size > 0 && now.Sub(l.at) < MinInstanceIDExpiry {
		return l.buf[:l.size], nil
	}
	*l = lastRequest{peer: from, used: true, header: h, at: now, buf: l.buf}
	if _, err := h.Response().Encode(l.buf); err != nil {
		return nil, err
	}
	payload := l.buf[HeaderSize:]
	n := 1
	if handler == nil {
		payload[0] = byte(ErrorInvalidType)
	} else if n = handler.HandlePLDM(from, m, payload); n < 1 || n > len(payload) {
		payload[0] = byte(Error)
		n = 1
	}
	if CompletionCode(payload[0]) == Success {
		l.size = HeaderSize + n
	}
	return l.buf[:HeaderSize+n], nil
}

func (r *Responder) handler(t Type) Handler {
	for _, h := range r.handlers {
		if h.Type == t {
			return h.Handler
		}
	}
	return nil
}

// lastOf returns the entry of a peer, or else the one to replace: an unused
// entry or the oldest.
func (r *Responder) lastOf(peer Peer) *lastRequest {
	oldest := &r.last[0]
	for i := range r.last {
		l := &r.last[i]
		if l.used && l.peer == peer {
			return l
		}
		if oldest.used && (!l.used || l.at.Before(oldest.at)) {
			oldest = l
		}
	}
	return oldest
}
