// SPDX-License-Identifier: Apache-2.0 OR MIT
// Copyright (c) The Kyanite Authors

package mctp

import (
	"errors"
	"time"
)

// Route is where a message is sent: the destination EID, the neighbour the
// packets are handed to, and the transmission unit of the path.
//
// Link must be the link the peer answers on, for every destination: the
// caller delivers the packets to it, and the Endpoint accepts a response only
// on its port, and for a null destination only from its address. Tags are
// found by destination and link, so [Endpoint.ReleaseTag],
// [Endpoint.RequestTag] and [Endpoint.ReserveTag] need the same Route as the
// request.
type Route struct {
	Destination EID
	Link        LinkAddr
	Unit        int
}

// Config configures an [Endpoint].
type Config struct {
	// EID is the endpoint's own EID. It may be null until one is assigned;
	// see [Endpoint.SetEID].
	EID EID

	// Reassembly configures the receive side. Its buffers bound how many
	// multi-packet messages can be assembled at a time and how large they
	// may be; single-packet messages need no buffer.
	Reassembly ReassemblerConfig

	// Tags is the number of message tags the endpoint can own at once,
	// across all peers. Each outstanding request holds one until its
	// response arrives, the tag times out or it is released, so a peer that
	// stops answering keeps its tags for TagTimeout. At least one is
	// required.
	//
	// All peers share the table. A tag number is held once per EID
	// whichever port it is reached through, so a peer can hold at most
	// eight, and a request to the null EID or a broadcast also takes its
	// number from the EIDs on its port, as a response to them could not be
	// told apart. Size the table for the requests in flight to every peer at
	// once plus those of peers that may be down; when it is too small, or the
	// numbers are used up, Request fails with [ErrTagUnavailable] for peers
	// that are fine.
	Tags int

	// TagTimeout is how long a tag waits for a response; a response that
	// comes later is dropped as unexpected. Zero selects
	// [DefaultTagTimeout]. A request whose response may take longer is sent
	// with a tag from [Endpoint.ReserveTag], which never expires.
	TagTimeout time.Duration
}

// Stats counts the packets an [Endpoint] received and why it dropped them.
// Counters wrap around.
type Stats struct {
	Packets  uint32 // packets passed to Receive
	Messages uint32 // complete messages returned by Receive

	Malformed   uint32 // header errors: ErrShortPacket, ErrHeaderVersion, ErrInvalidEID, ErrEmptyPayload
	Destination uint32 // ErrDestination
	Unexpected  uint32 // ErrUnexpectedResponse
	Assembly    uint32 // ErrTransmissionUnit, ErrUnexpectedPacket, ErrSequence, ErrMessageTooLarge
	NoSlot      uint32 // ErrNoSlot: no buffer, or none left for this neighbour or for requests

	AssemblyTimeouts uint32 // assemblies dropped because a packet came too late
	TagTimeouts      uint32 // tags that expired without a response
}

// Endpoint is an MCTP message terminus: it validates and assembles received
// packets into messages, matches responses to the tags it owns, and prepares
// outgoing messages for fragmentation.
//
// The Endpoint performs no I/O and starts no goroutines. The caller passes
// received packets to Receive, sends the packets produced by the Fragmenters
// that Request and Reply return, and supplies the current time. It is not
// safe for concurrent use; its only allocations happen in Init.
//
// An Endpoint is one terminus on one MCTP network: it has one EID, one tag
// table and one set of reassembly buffers, and neither routes nor bridges to
// anything else. A device on two networks, such as a bus owner on I2C that is
// also an endpoint on USB with an EID the host assigned, needs one Endpoint,
// and one control Responder, for each, with the packets of a network passed
// only to its own. With a single Endpoint, a Set Endpoint ID from either
// network would change the EID used on both.
type Endpoint struct {
	eid   EID
	rx    Reassembler
	tags  tagTable
	seq   uint8 // sequence number of the next message's first packet
	stats Stats
}

// Init prepares e according to c. It returns ErrConfig if c is invalid,
// including an EID that is reserved or broadcast.
func (e *Endpoint) Init(c Config) error {
	if c.Tags < 1 || c.TagTimeout < 0 || !(c.EID.IsNull() || c.EID.IsUnicast()) {
		return ErrConfig
	}
	*e = Endpoint{eid: c.EID}
	if err := e.rx.Init(c.Reassembly); err != nil {
		return err
	}
	timeout := c.TagTimeout
	if timeout == 0 {
		timeout = DefaultTagTimeout
	}
	e.tags.init(c.Tags, timeout)
	return nil
}

// EID returns the endpoint's EID.
func (e *Endpoint) EID() EID { return e.eid }

// SetEID changes the endpoint's EID, for example after a Set Endpoint ID
// command. It returns ErrInvalidEID unless eid is null or unicast.
func (e *Endpoint) SetEID(eid EID) error {
	if !(eid.IsNull() || eid.IsUnicast()) {
		return ErrInvalidEID
	}
	e.eid = eid
	return nil
}

// Stats returns the receive counters.
func (e *Endpoint) Stats() Stats {
	s := e.stats
	s.AssemblyTimeouts = e.rx.Timeouts()
	s.TagTimeouts = e.tags.timeouts
	return s
}

// Receive processes one packet b that arrived over link address from at time
// now, after the transport binding removed its framing and checked its
// integrity. It returns the message and true when the packet completes one;
// see [Message] for how long the message body stays valid.
//
// Packets are dropped, and an error returned, when DSP0236 8.7 to 8.10 say
// so: malformed headers, packets for another EID, and the assembly errors
// documented with each error value. A response (tag owner bit clear) is
// accepted only for a tag this endpoint owns for the sender on the port the
// request left through, and completing it releases the tag unless it was
// reserved or the request was broadcast. DSP0236 does not bind a response to
// a port; this is deliberately stricter, so that a neighbour on another port
// cannot answer, and a response that comes back another way is dropped.
// Requests, and the buffers they may hold, are limited as
// [ReassemblerConfig.MaxPerLink] describes.
//
// A packet with a null destination EID is accepted on the assumption that
// the binding delivered it by physical address to this endpoint.
func (e *Endpoint) Receive(b []byte, from LinkAddr, now Time) (Message, bool, error) {
	e.stats.Packets++
	m, ok, err := e.receive(b, from, now)
	switch {
	case err == nil:
		if ok {
			e.stats.Messages++
		}
	case errors.Is(err, ErrDestination):
		e.stats.Destination++
	case errors.Is(err, ErrUnexpectedResponse):
		e.stats.Unexpected++
	case errors.Is(err, ErrNoSlot):
		e.stats.NoSlot++
	case errors.Is(err, ErrTransmissionUnit), errors.Is(err, ErrUnexpectedPacket),
		errors.Is(err, ErrSequence), errors.Is(err, ErrMessageTooLarge):
		e.stats.Assembly++
	default:
		e.stats.Malformed++
	}
	return m, ok, err
}

func (e *Endpoint) receive(b []byte, from LinkAddr, now Time) (Message, bool, error) {
	p, err := NewPacket(b)
	if err != nil {
		return Message{}, false, err
	}
	if err := p.Validate(); err != nil {
		return Message{}, false, err
	}
	if dst := p.Destination(); dst != e.eid && !dst.IsNull() && !dst.IsBroadcast() {
		return Message{}, false, ErrDestination
	}
	if !p.TagOwner() && p.SOM() && e.tags.lookup(p.Source(), from, p.Tag(), now) == nil {
		return Message{}, false, ErrUnexpectedResponse
	}
	m, ok, err := e.rx.Accept(p, from, now)
	if !ok || err != nil || m.TagOwner {
		return m, ok, err
	}
	f := e.tags.lookup(m.Source, m.Link, m.Tag, now)
	if f == nil {
		return Message{}, false, ErrUnexpectedResponse // the tag expired during assembly
	}
	if !f.reserved && !f.peer.eid.IsBroadcast() {
		f.used = false
	}
	return m, true, nil
}

// Request allocates a message tag for to and returns a Fragmenter for a
// message of type t, IC bit ic and body body, sent with the tag owner bit
// set. The tag stays allocated until a response completes, the tag times
// out, or ReleaseTag is called. The caller releases it when the request
// could not be sent, and once sent when no response is expected, since
// otherwise it stays held for [Config.TagTimeout]. [Fragmenter.Tag] returns
// the tag. A broadcast request keeps its tag until it times out, so that
// every responder's reply is accepted.
//
// It returns ErrTagUnavailable if no tag is free, and the errors of
// [NewFragmenter].
func (e *Endpoint) Request(to Route, t MessageType, ic bool, body []byte, now Time) (Fragmenter, error) {
	if err := e.checkRoute(to, t); err != nil {
		return Fragmenter{}, err
	}
	tag, err := e.tags.allocate(tagPeerOf(to.Destination, to.Link), false, now)
	if err != nil {
		return Fragmenter{}, err
	}
	return e.fragmenter(to, true, tag, t, ic, body)
}

// ReserveTag allocates a message tag for to that never expires, for a
// sequence of requests that share it. Responses do not release it; call
// ReleaseTag when done. Send requests with it using RequestTag, and pass the
// same Route to all three.
func (e *Endpoint) ReserveTag(to Route, now Time) (uint8, error) {
	return e.tags.allocate(tagPeerOf(to.Destination, to.Link), true, now)
}

// RequestTag is like Request but uses tag, which must have been reserved
// with ReserveTag for the same Route as to; otherwise it returns
// ErrTagUnavailable.
func (e *Endpoint) RequestTag(to Route, tag uint8, t MessageType, ic bool, body []byte, now Time) (Fragmenter, error) {
	if err := e.checkRoute(to, t); err != nil {
		return Fragmenter{}, err
	}
	f := e.tags.find(tagPeerOf(to.Destination, to.Link), tag, now)
	if f == nil || !f.reserved {
		return Fragmenter{}, ErrTagUnavailable
	}
	return e.fragmenter(to, true, tag, t, ic, body)
}

// ReleaseTag frees tag, which must have been allocated for the same Route as
// to, and reports whether it was allocated.
func (e *Endpoint) ReleaseTag(to Route, tag uint8, now Time) bool {
	f := e.tags.find(tagPeerOf(to.Destination, to.Link), tag, now)
	if f == nil {
		return false
	}
	f.used = false
	return true
}

// Reply returns a Fragmenter for the response to req: the same message type
// and tag with the tag owner bit clear, sent to req's source. The response
// leaves through the link req arrived on at transmission unit unit. It
// returns ErrNotRequest if req was not sent by a tag owner, and the errors
// of [NewFragmenter].
func (e *Endpoint) Reply(req Message, ic bool, body []byte, unit int) (Fragmenter, error) {
	if !req.TagOwner {
		return Fragmenter{}, ErrNotRequest
	}
	to := Route{Destination: req.Source, Link: req.Link, Unit: unit}
	return e.fragmenter(to, false, req.Tag, req.Type, ic, body)
}

// checkRoute rejects every request NewFragmenter would reject, so that a tag
// is never allocated for a message that cannot be sent. The endpoint's own
// EID, the source, is valid by construction.
func (e *Endpoint) checkRoute(to Route, t MessageType) error {
	if to.Unit < BaselineTransmissionUnit {
		return ErrTransmissionUnit
	}
	if t > MaxMessageType {
		return ErrFieldRange
	}
	if !to.Destination.validDestination() {
		return ErrInvalidEID
	}
	return nil
}

func (e *Endpoint) fragmenter(to Route, owner bool, tag uint8, t MessageType, ic bool, body []byte) (Fragmenter, error) {
	h := Header{Destination: to.Destination, Source: e.eid, Sequence: e.seq, TagOwner: owner, Tag: tag}
	f, err := NewFragmenter(h, t, ic, body, to.Unit)
	if err != nil {
		return Fragmenter{}, err
	}
	// DSP0236 8.2 recommends starting each message one past the sequence
	// number of the previous message's last packet.
	e.seq = uint8((int(e.seq) + PacketCount(len(body), to.Unit)) & MaxSequence)
	return f, nil
}

// Expire drops assemblies and tags whose timeouts have passed at now. Receive
// and Request also reclaim expired state as they meet it; Expire frees it
// promptly. Both are counted in Stats.
func (e *Endpoint) Expire(now Time) {
	e.rx.Expire(now)
	e.tags.expire(now)
}

// NextDeadline returns the earliest time at which Expire has work to do, and
// false if nothing is pending. A caller that sleeps between packets can wake
// at that time.
func (e *Endpoint) NextDeadline() (Time, bool) {
	a, aok := e.rx.NextDeadline()
	b, bok := e.tags.nextDeadline()
	switch {
	case aok && bok:
		return min(a, b), true
	case aok:
		return a, true
	}
	return b, bok
}
