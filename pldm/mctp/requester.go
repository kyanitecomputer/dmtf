// SPDX-License-Identifier: Apache-2.0 OR MIT
// Copyright (c) The Kyanite Authors

package mctp

import (
	"src.kyanite.computer/dmtf/mctp"
	"src.kyanite.computer/dmtf/pldm"
)

// Requester sends PLDM requests from an [mctp.Endpoint]. It is a
// [pldm.Requester], with its rules for instance IDs, timeouts and retries,
// that also holds the message tag of each request.
//
// A request keeps its tag until it ends, retries included, so that a late
// response to an earlier try is still accepted. The endpoint needs a tag for
// each peer with an outstanding request; its TagTimeout doesn't apply to them.
//
// A Requester is not safe for concurrent use.
type Requester struct {
	ep    *mctp.Endpoint
	q     pldm.Requester
	flows []flow
}

// flow is the outstanding request to one peer.
type flow struct {
	used bool
	to   mctp.Route
	tag  uint8
}

// Init prepares q to send from ep. It returns the errors of
// [pldm.Requester.Init]. If q was in use, the caller first ends its requests
// with Cancel, since they hold tags of the endpoint.
func (q *Requester) Init(ep *mctp.Endpoint, c pldm.RequesterConfig) error {
	*q = Requester{ep: ep}
	if err := q.q.Init(c); err != nil {
		return err
	}
	q.flows = make([]flow, c.Peers)
	return nil
}

// Request starts a request to the terminus at to and returns a Fragmenter that
// sends it at now. msg is as for [pldm.Requester.Request]: [pldm.HeaderSize]
// bytes, which Request fills in, followed by the payload. It must stay
// unchanged until the request ends: Receive returns its response, Poll
// reports that it timed out, or Cancel drops it.
//
// It returns ErrEID unless the destination is a unicast EID, and the errors of
// [pldm.Requester.Request] and [mctp.Endpoint.Request]. A caller that can't
// send the message calls Cancel, or leaves it to the retries.
func (q *Requester) Request(to mctp.Route, t pldm.Type, cmd uint8, msg []byte, now mctp.Time) (mctp.Fragmenter, error) {
	if !to.Destination.IsUnicast() {
		return mctp.Fragmenter{}, ErrEID
	}
	if q.find(to.Destination) != nil {
		return mctp.Fragmenter{}, pldm.ErrBusy
	}
	fl := q.vacant()
	if fl == nil {
		return mctp.Fragmenter{}, pldm.ErrTooManyPeers
	}
	tag, err := q.ep.ReserveTag(to, now)
	if err != nil {
		return mctp.Fragmenter{}, err
	}
	// The Fragmenter only refers to msg, so the header can follow. This way
	// a request that MCTP rejects does not use up an instance ID.
	f, err := q.ep.RequestTag(to, tag, mctp.TypePLDM, false, msg, now)
	if err == nil {
		err = q.q.Request(peerOf(to.Destination), t, cmd, msg, wall(now))
	}
	if err != nil {
		q.ep.ReleaseTag(to, tag, now)
		return mctp.Fragmenter{}, err
	}
	*fl = flow{used: true, to: to, tag: tag}
	return f, nil
}

func (q *Requester) find(eid mctp.EID) *flow {
	for i := range q.flows {
		if f := &q.flows[i]; f.used && f.to.Destination == eid {
			return f
		}
	}
	return nil
}

func (q *Requester) vacant() *flow {
	for i := range q.flows {
		if !q.flows[i].used {
			return &q.flows[i]
		}
	}
	return nil
}

func (q *Requester) end(f *flow, now mctp.Time) {
	q.ep.ReleaseTag(f.to, f.tag, now)
	f.used = false
}

// Receive processes the message m that the endpoint received. As
// [pldm.Requester.Receive], it returns the response and true if m ends an
// outstanding request; the response aliases the body of m.
//
// Other messages are to be dropped and return an error: ErrNotPLDM,
// [pldm.ErrNotResponse] for one with the tag owner bit, which belongs to a
// [Responder], [pldm.ErrUnexpected] if no request matches, and the errors of
// [pldm.Requester.Receive].
func (q *Requester) Receive(m mctp.Message, now mctp.Time) (pldm.Message, bool, error) {
	if err := check(m); err != nil {
		return pldm.Message{}, false, err
	}
	if m.TagOwner {
		return pldm.Message{}, false, pldm.ErrNotResponse
	}
	// The endpoint checked that it owns the tag, but it may belong to a
	// request of another protocol to the same peer.
	f := q.find(m.Source)
	if f == nil || f.tag != m.Tag {
		return pldm.Message{}, false, pldm.ErrUnexpected
	}
	resp, done, err := q.q.Receive(peerOf(m.Source), m.Body, wall(now))
	if done {
		q.end(f, now)
	}
	return resp, done, err
}

// Action is what [Requester.Poll] asks of the caller.
type Action struct {
	// To is the route given to Request.
	To mctp.Route

	// Message sends the request again, unless TimedOut is set.
	Message mctp.Fragmenter

	// TimedOut is set if the request ended without a response.
	TimedOut bool
}

// Poll returns the next request that has to be sent again or that timed out
// at now, and false if there is none. The caller calls it until it returns
// false.
func (q *Requester) Poll(now mctp.Time) (Action, bool) {
	a, ok := q.q.Poll(wall(now))
	if !ok {
		return Action{}, false
	}
	f := q.find(mctp.EID(a.Peer))
	act := Action{To: f.to, TimedOut: a.TimedOut}
	if !a.TimedOut {
		var err error
		act.Message, err = q.ep.RequestTag(f.to, f.tag, mctp.TypePLDM, false, a.Message, now)
		if err == nil {
			return act, true
		}
		// The endpoint lost the tag, so no response can arrive any more.
		q.q.Cancel(a.Peer)
		act.TimedOut = true
	}
	q.end(f, now)
	return act, true
}

// NextDeadline returns the earliest time at which Poll has something to
// report, and false if no request is outstanding.
func (q *Requester) NextDeadline() (mctp.Time, bool) {
	t, ok := q.q.NextDeadline()
	if !ok {
		return 0, false
	}
	return mctp.Time(t.UnixNano()), true
}

// Cancel drops the outstanding request to a peer and reports whether there was
// one. The peer may still act on it.
func (q *Requester) Cancel(peer mctp.EID, now mctp.Time) bool {
	f := q.find(peer)
	if f == nil {
		return false
	}
	q.q.Cancel(peerOf(peer))
	q.end(f, now)
	return true
}
