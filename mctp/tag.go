// SPDX-License-Identifier: Apache-2.0 OR MIT
// Copyright (c) The Kyanite Authors

package mctp

import "time"

// DefaultTagTimeout is how long an allocated message tag waits for a
// response when no timeout is configured. It is the upper bound of the
// instance ID expiration interval MT4 of DSP0237, after which a requester
// may reuse an identifier that got no response.
const DefaultTagTimeout = 6 * time.Second

// tagPeer identifies the far end of the messages a tag is used for: a peer
// EID, a peer without an EID identified by its physical address, or every
// EID on a port (broadcast). The port is the one the request leaves through,
// and the only one a response is accepted on.
type tagPeer struct {
	eid  EID
	port uint8
	addr uint64 // null EID only
}

func tagPeerOf(eid EID, link LinkAddr) tagPeer {
	if eid.IsNull() {
		return tagPeer{eid: eid, port: link.Port, addr: link.Addr}
	}
	return tagPeer{eid: eid, port: link.Port}
}

// unicast reports whether p is a peer with an EID of its own.
func (p tagPeer) unicast() bool { return !p.eid.IsNull() && !p.eid.IsBroadcast() }

// shares reports whether a tag number cannot be held for p and q at once,
// because a response could be taken for either, or because they are the same
// peer. DSP0236 Table 1 identifies a message by source EID, tag owner bit and
// tag, so a tag number is unique per EID whichever port the EID is reached
// through. A null EID or a broadcast has no EID to tell responses apart by:
// a response matches a flow to the null EID by the physical address it came
// from and one to a broadcast by its port, and a flow to an EID matches by
// the EID and its port, whatever the address, so on a port these overlap.
func (p tagPeer) shares(q tagPeer) bool {
	switch {
	case p.unicast() && q.unicast():
		return p.eid == q.eid
	case p.port != q.port:
		return false
	case p.eid.IsNull() && q.eid.IsNull():
		return p.addr == q.addr
	}
	return true
}

// tagFlow is a message tag this endpoint owns for one peer.
type tagFlow struct {
	peer     tagPeer
	tag      uint8
	used     bool
	reserved bool // released only explicitly; never expires
	deadline Time
}

func (f *tagFlow) live(now Time) bool {
	return f.used && (f.reserved || now.Before(f.deadline))
}

// tagTable holds the message tags this endpoint owns (DSP0236 8.2: the tag
// owner originates a tag; the response returns it with TO clear).
type tagTable struct {
	flows    []tagFlow
	timeout  time.Duration
	next     uint8  // where the next allocation starts, so tags rotate
	timeouts uint32 // flows that expired without a response
}

func (t *tagTable) init(n int, timeout time.Duration) {
	*t = tagTable{flows: make([]tagFlow, n), timeout: timeout}
}

// allocate returns a tag that no live flow sharing a number with peer holds
// and records it. It fails when all eight numbers are taken.
func (t *tagTable) allocate(peer tagPeer, reserved bool, now Time) (uint8, error) {
	var inUse uint8
	var slot *tagFlow
	for i := range t.flows {
		f := &t.flows[i]
		if !f.used || t.expired(f, now) {
			if slot == nil {
				slot = f
			}
			continue
		}
		if f.peer.shares(peer) {
			inUse |= 1 << f.tag
		}
	}
	if slot == nil || inUse == 0xFF {
		return 0, ErrTagUnavailable
	}
	tag := t.next
	for inUse&(1<<tag) != 0 {
		tag = (tag + 1) & MaxTag
	}
	t.next = (tag + 1) & MaxTag
	*slot = tagFlow{peer: peer, tag: tag, used: true, reserved: reserved, deadline: now.Add(t.timeout)}
	return tag, nil
}

// lookup returns the live flow for tag that a response from src via link
// matches: one for the sender itself, a request sent to the null EID at its
// physical address, or a broadcast sent on its port. A device that has an EID
// answers a request to the null EID from it, which Linux accepts as well.
// Allocation keeps such flows from sharing a tag number, so at most one
// matches.
func (t *tagTable) lookup(src EID, link LinkAddr, tag uint8, now Time) *tagFlow {
	exact, phys, bcast := tagPeerOf(src, link), tagPeerOf(EIDNull, link), tagPeerOf(EIDBroadcast, link)
	for i := range t.flows {
		f := &t.flows[i]
		if f.tag == tag && f.live(now) && (f.peer == exact || f.peer == phys || f.peer == bcast) {
			return f
		}
	}
	return nil
}

// find returns the live flow for peer and tag, or nil.
func (t *tagTable) find(peer tagPeer, tag uint8, now Time) *tagFlow {
	for i := range t.flows {
		f := &t.flows[i]
		if f.peer == peer && f.tag == tag && f.live(now) {
			return f
		}
	}
	return nil
}

// expired frees f and counts a timeout if f is in use but no longer live.
func (t *tagTable) expired(f *tagFlow, now Time) bool {
	if !f.used || f.live(now) {
		return false
	}
	f.used = false
	t.timeouts++
	return true
}

// expire frees flows whose timeout has passed and returns how many.
func (t *tagTable) expire(now Time) int {
	n := 0
	for i := range t.flows {
		if t.expired(&t.flows[i], now) {
			n++
		}
	}
	return n
}

// nextDeadline returns the earliest expiry of an unreserved flow.
func (t *tagTable) nextDeadline() (Time, bool) {
	var d Time
	ok := false
	for i := range t.flows {
		f := &t.flows[i]
		if f.used && !f.reserved && (!ok || f.deadline < d) {
			d, ok = f.deadline, true
		}
	}
	return d, ok
}
