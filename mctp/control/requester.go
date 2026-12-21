// SPDX-License-Identifier: Apache-2.0 OR MIT
// Copyright (c) The Kyanite Authors

package control

import (
	"errors"

	"src.kyanite.computer/dmtf/mctp"
)

// ErrShortBuffer is returned when a buffer for a request body holds fewer
// than MaxMessage bytes.
var ErrShortBuffer = errors.New("control: buffer smaller than MaxMessage")

// Requester sends control requests from an [mctp.Endpoint]: it numbers them
// with instance IDs per destination and matches responses to them.
//
// DSP0236 12.8.3 has a requester wait for the response to a request, or its
// timeout, before sending another request to the same endpoint; the caller
// keeps to that. Timeouts and retries are the caller's as well, since their
// values come from the transport binding (DSP0237 Table 9: MT2, MN1). The
// zero value is ready to use. A Requester is not safe for concurrent use.
type Requester struct {
	next [256]uint8
}

// Pending is a request that awaits its response.
type Pending struct {
	Route  mctp.Route
	Tag    uint8
	Header Header
}

// Request encodes req into buf with the next instance ID for its
// destination and returns a Fragmenter that sends it from ep, which
// allocates the tag. buf must hold MaxMessage bytes and stay unchanged until
// the request is sent.
//
// The tag stays allocated until the response arrives or the tag times out.
// A request that could not be sent, or is given up on before then, releases
// it with ep.ReleaseTag(p.Route, p.Tag, now); Retry does so for its own.
func (q *Requester) Request(ep *mctp.Endpoint, to mctp.Route, req Request, buf []byte, now mctp.Time) (mctp.Fragmenter, Pending, error) {
	iid := q.next[to.Destination]
	f, p, err := send(ep, to, iid, req, buf, now)
	if err == nil {
		q.next[to.Destination] = (iid + 1) & MaxInstanceID
	}
	return f, p, err
}

// Retry sends req again for p, which timed out, with the same instance ID so
// that the responder can tell it from a new request (DSP0236 12.5). The tag
// p held is released and a new one allocated, so a late response to the
// first try no longer matches.
func (q *Requester) Retry(ep *mctp.Endpoint, p Pending, req Request, buf []byte, now mctp.Time) (mctp.Fragmenter, Pending, error) {
	if req.Command() != p.Header.Command {
		return mctp.Fragmenter{}, Pending{}, ErrMismatch
	}
	ep.ReleaseTag(p.Route, p.Tag, now)
	return send(ep, p.Route, p.Header.InstanceID, req, buf, now)
}

func send(ep *mctp.Endpoint, to mctp.Route, iid uint8, req Request, buf []byte, now mctp.Time) (mctp.Fragmenter, Pending, error) {
	if len(buf) < MaxMessage {
		return mctp.Fragmenter{}, Pending{}, ErrShortBuffer
	}
	body, err := AppendRequest(buf[:0], iid, req)
	if err != nil {
		return mctp.Fragmenter{}, Pending{}, err
	}
	f, err := ep.Request(to, mctp.TypeControl, false, body, now)
	if err != nil {
		return mctp.Fragmenter{}, Pending{}, err
	}
	h := Header{Request: true, InstanceID: iid, Command: req.Command()}
	return f, Pending{Route: to, Tag: f.Tag(), Header: h}, nil
}

// Match checks that m is the response to p and decodes it. It returns
// ErrNotControl, ErrNotResponse or ErrMismatch for a message that belongs
// elsewhere: another type, a request, or another command, instance ID, tag
// or sender. A request to the null or broadcast EID matches a response from
// any EID; one to the null EID only on the link it was sent through.
//
// A matching response with an error completion code is returned with a nil
// error; see [Response.Err].
func (p Pending) Match(m mctp.Message) (Response, error) {
	if m.Type != mctp.TypeControl || m.IC {
		return Response{}, ErrNotControl
	}
	if m.TagOwner {
		return Response{}, ErrNotResponse
	}
	switch d := p.Route.Destination; {
	case m.Tag != p.Tag,
		d.IsUnicast() && m.Source != d,
		d.IsNull() && m.Link != p.Route.Link:
		return Response{}, ErrMismatch
	}
	r, err := ParseResponse(m.Body)
	if err != nil {
		return Response{}, err
	}
	if r.Command != p.Header.Command || r.InstanceID != p.Header.InstanceID {
		return Response{}, ErrMismatch
	}
	return r, nil
}
