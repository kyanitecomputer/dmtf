// SPDX-License-Identifier: Apache-2.0 OR MIT
// Copyright (c) The Kyanite Authors

package mctp

import "time"

// LinkAddr identifies a neighbour on a transport binding. Port numbers the
// binding instance (one bus or link) and Addr is the neighbour's physical
// address on it, in a binding-specific encoding such as a 7-bit SMBus address
// or a PCIe routing ID. Bindings without addressing leave Addr zero.
type LinkAddr struct {
	Port uint8
	Addr uint64
}

// Message is a complete MCTP message.
//
// Body is the message body after the message type byte, including any
// message type-specific header and integrity check. It aliases either the
// packet the message arrived in (single-packet messages) or the receiver's
// reassembly buffer, and is valid until the next call on the receiver or
// until the caller reuses the packet buffer, whichever comes first. A layer
// that answers later, or elsewhere, copies Body first; [Endpoint.Reply] reads
// only the other fields, so a copy of the Message with Body dropped is enough
// to reply.
type Message struct {
	Source      EID
	Destination EID
	Link        LinkAddr // where the message arrived from
	TagOwner    bool
	Tag         uint8
	Type        MessageType
	IC          bool
	Body        []byte
}

// DefaultReassemblyTimeout is the reassembly timeout used when none is
// configured: the longest gap allowed between two packets of a message.
// DSP0236 8.9 leaves the value to the transport binding; DSP0237 lets a
// sender take up to 100 ms between packets (MT3a) plus up to 100 ms of
// transmission delay (MT3), and this default leaves ample margin.
const DefaultReassemblyTimeout = time.Second

// ReassemblerConfig configures a [Reassembler].
type ReassemblerConfig struct {
	// Buffers holds one buffer per message that can be assembled at a time.
	// The length of each buffer is the largest message body, excluding the
	// message type byte, that it accepts. At least one is required.
	//
	// The buffers may differ in size. The total size of a message is not
	// known when it starts, so a new message takes the largest free buffer,
	// and moves to a larger free one, with a copy, if it outgrows its own.
	// A message is therefore dropped as too large only when no free buffer
	// could hold it at the moment it starts or outgrows its buffer.
	//
	// A request takes the largest free buffer, so with buffers of different
	// sizes the one left for responses is usually the smallest. Use buffers
	// of equal size, above all with two, where one is for responses.
	Buffers [][]byte

	// MaxTransmissionUnit is the largest packet payload accepted. Larger
	// packets are dropped (DSP0236 8.7). It must be at least
	// [BaselineTransmissionUnit].
	MaxTransmissionUnit int

	// Timeout is the longest gap allowed between two packets of a message
	// before its assembly is dropped. Zero selects
	// [DefaultReassemblyTimeout].
	Timeout time.Duration

	// MaxPerLink is the most buffers that multi-packet messages with the
	// tag owner bit set, which are requests, may hold at once from one
	// neighbour, a [LinkAddr]. The neighbour, not the source EID, is the
	// limit's unit because a source EID is whatever the neighbour writes;
	// a bridge's EIDs all arrive from one neighbour and share the limit.
	// Zero selects half of the buffers that requests may use, rounded up.
	//
	// With two or more buffers, one is never held by a request, so that a
	// response to a request of ours can start while requests wait for their
	// remaining packets; the Endpoint admits a response only for a tag it
	// owns. What the limits guarantee depends on the number of buffers n:
	//
	//   - n = 1: nothing. Any unfinished message holds the buffer until
	//     it times out, and a sender that keeps sending holds it for good.
	//   - n = 2: responses are safe from requests, but requests share one
	//     buffer, so one neighbour can keep every other neighbour's
	//     multi-packet request out.
	//   - n >= 3: also, one neighbour cannot hold every buffer requests
	//     may use, so another neighbour's request can still start. Several
	//     neighbours acting together can.
	//
	// Responses are limited by the tags the endpoint holds, not by the
	// neighbour, and single-packet messages use no buffer at all. A
	// response to a broadcast request may come from any EID on the port, so
	// until the broadcast tag expires a neighbour can hold buffers with
	// responses of different source EIDs.
	MaxPerLink int
}

// Reassembler assembles multi-packet messages (DSP0236 8.6 to 8.10).
//
// Packets are matched to a message by message terminus: the source EID, the
// tag owner bit and the tag, or the sender's physical address instead of the
// EID when the source EID is null. The port the packet arrived on is always
// part of the key, so messages on different buses never mix. One message per
// terminus is assembled at a time.
//
// Buffers are shared out as [ReassemblerConfig.Buffers] and
// [ReassemblerConfig.MaxPerLink] describe, so that one neighbour cannot take
// every buffer.
//
// A Reassembler is not safe for concurrent use. Its only allocation is in
// Init.
type Reassembler struct {
	slots      []rxSlot
	maxUnit    int
	timeout    time.Duration
	timeouts   uint32
	requests   int // buffers that requests may hold in all
	maxPerLink int
}

type terminus struct {
	port  uint8
	eid   EID
	addr  uint64 // only for a null source EID
	owner bool
	tag   uint8
}

type rxSlot struct {
	buf      []byte
	n        int
	active   bool
	key      terminus
	src, dst EID
	link     LinkAddr
	typ      MessageType
	ic       bool
	unit     int // payload size of the first packet
	nextSeq  uint8
	deadline Time
}

// Init prepares r with the buffers of c, which it keeps. It returns ErrConfig
// if c has no buffers, its transmission unit is below the baseline, or its
// timeout or MaxPerLink is negative.
func (r *Reassembler) Init(c ReassemblerConfig) error {
	if len(c.Buffers) == 0 || c.MaxTransmissionUnit < BaselineTransmissionUnit || c.Timeout < 0 || c.MaxPerLink < 0 {
		return ErrConfig
	}
	*r = Reassembler{
		slots:      make([]rxSlot, len(c.Buffers)),
		maxUnit:    c.MaxTransmissionUnit,
		timeout:    c.Timeout,
		requests:   len(c.Buffers),
		maxPerLink: c.MaxPerLink,
	}
	if len(c.Buffers) > 1 {
		r.requests--
	}
	if r.maxPerLink == 0 {
		r.maxPerLink = (r.requests + 1) / 2
	}
	if r.timeout == 0 {
		r.timeout = DefaultReassemblyTimeout
	}
	for i, b := range c.Buffers {
		r.slots[i].buf = b
	}
	return nil
}

func terminusOf(p Packet, from LinkAddr) terminus {
	k := terminus{port: from.Port, eid: p.Source(), owner: p.TagOwner(), tag: p.Tag()}
	if k.eid.IsNull() {
		k.addr = from.Addr
	}
	return k
}

// Accept processes one packet that arrived over link address from at time
// now. It returns the message and true when the packet completes one. The
// packet must have passed [Packet.Validate]; Accept checks it again and
// returns its error.
//
// A start packet (SOM set) ends any assembly in progress for the same message
// terminus and begins a new one, as DSP0236 8.9 requires, in the free buffer
// that [ReassemblerConfig.Buffers] describes. A start packet that also has
// EOM set is a complete message and is returned without copying.
func (r *Reassembler) Accept(p Packet, from LinkAddr, now Time) (Message, bool, error) {
	if err := p.Validate(); err != nil {
		return Message{}, false, err
	}
	payload := p.Payload()
	if len(payload) > r.maxUnit {
		return Message{}, false, ErrTransmissionUnit
	}
	key := terminusOf(p, from)
	s := r.find(key, now)
	if p.SOM() {
		if s != nil {
			s.active = false
		}
		typ, ic := ParseTypeByte(payload[0])
		if p.EOM() {
			return Message{
				Source:      p.Source(),
				Destination: p.Destination(),
				Link:        from,
				TagOwner:    p.TagOwner(),
				Tag:         p.Tag(),
				Type:        typ,
				IC:          ic,
				Body:        payload[1:],
			}, true, nil
		}
		if len(payload) < BaselineTransmissionUnit {
			return Message{}, false, ErrTransmissionUnit
		}
		s = r.admit(key.owner, from, now)
		if s == nil {
			return Message{}, false, ErrNoSlot
		}
		body := payload[1:]
		if len(body) > len(s.buf) {
			return Message{}, false, ErrMessageTooLarge
		}
		*s = rxSlot{
			buf:      s.buf,
			n:        copy(s.buf, body),
			active:   true,
			key:      key,
			src:      p.Source(),
			dst:      p.Destination(),
			link:     from,
			typ:      typ,
			ic:       ic,
			unit:     len(payload),
			nextSeq:  (p.Sequence() + 1) & MaxSequence,
			deadline: now.Add(r.timeout),
		}
		return Message{}, false, nil
	}

	if s == nil {
		return Message{}, false, ErrUnexpectedPacket
	}
	switch {
	case p.Sequence() != s.nextSeq:
		s.active = false
		return Message{}, false, ErrSequence
	case len(payload) > s.unit || (!p.EOM() && len(payload) != s.unit):
		s.active = false
		return Message{}, false, ErrTransmissionUnit
	}
	if s.n+len(payload) > len(s.buf) {
		if s = r.grow(s, s.n+len(payload), now); s == nil {
			return Message{}, false, ErrMessageTooLarge
		}
	}
	s.n += copy(s.buf[s.n:], payload)
	s.nextSeq = (s.nextSeq + 1) & MaxSequence
	s.deadline = now.Add(r.timeout)
	if !p.EOM() {
		return Message{}, false, nil
	}
	s.active = false
	return Message{
		Source:      s.src,
		Destination: s.dst,
		Link:        s.link,
		TagOwner:    key.owner,
		Tag:         key.tag,
		Type:        s.typ,
		IC:          s.ic,
		Body:        s.buf[:s.n],
	}, true, nil
}

// find returns the active slot for k, dropping it instead if it has expired.
func (r *Reassembler) find(k terminus, now Time) *rxSlot {
	for i := range r.slots {
		s := &r.slots[i]
		if !s.active || s.key != k {
			continue
		}
		if r.expired(s, now) {
			return nil
		}
		return s
	}
	return nil
}

// admit returns the slot for a new multi-packet message from link from, or
// nil if there is none or the limits of [ReassemblerConfig.MaxPerLink] keep a
// request out. It is the free slot with the largest buffer, the lowest one
// of equals.
func (r *Reassembler) admit(request bool, from LinkAddr, now Time) *rxSlot {
	r.Expire(now)
	if request {
		all, link := r.requestsHeld(from)
		if all >= r.requests || link >= r.maxPerLink {
			return nil
		}
	}
	return r.largestFree()
}

// grow moves the assembly in s, which needs n bytes, to the free slot with
// the largest buffer if that holds n, and returns it. Otherwise it drops the
// message and returns nil.
func (r *Reassembler) grow(s *rxSlot, n int, now Time) *rxSlot {
	r.Expire(now)
	m := r.largestFree()
	if m == nil || n > len(m.buf) {
		s.active = false
		return nil
	}
	buf := m.buf
	copy(buf, s.buf[:s.n])
	*m = *s
	m.buf = buf
	s.active = false
	return m
}

func (r *Reassembler) largestFree() *rxSlot {
	var best *rxSlot
	for i := range r.slots {
		if s := &r.slots[i]; !s.active && (best == nil || len(s.buf) > len(best.buf)) {
			best = s
		}
	}
	return best
}

// requestsHeld returns how many slots messages with the tag owner bit set
// occupy, and how many of them came from link.
func (r *Reassembler) requestsHeld(link LinkAddr) (all, fromLink int) {
	for i := range r.slots {
		if s := &r.slots[i]; s.active && s.key.owner {
			all++
			if s.link == link {
				fromLink++
			}
		}
	}
	return all, fromLink
}

// expired drops s and counts a timeout if s is active and its deadline has
// passed at now.
func (r *Reassembler) expired(s *rxSlot, now Time) bool {
	if !s.active || now.Before(s.deadline) {
		return false
	}
	s.active = false
	r.timeouts++
	return true
}

// Expire drops every assembly whose timeout has passed at now and returns
// how many it dropped. Accept also drops expired assemblies it encounters,
// so calling Expire is only needed to free buffers promptly.
func (r *Reassembler) Expire(now Time) int {
	n := 0
	for i := range r.slots {
		if r.expired(&r.slots[i], now) {
			n++
		}
	}
	return n
}

// Timeouts returns how many assemblies have timed out since Init, whether
// Expire or Accept dropped them. The count wraps around.
func (r *Reassembler) Timeouts() uint32 { return r.timeouts }

// NextDeadline returns the earliest time at which an assembly in progress
// times out, and false if none is in progress.
func (r *Reassembler) NextDeadline() (Time, bool) {
	var t Time
	ok := false
	for i := range r.slots {
		s := &r.slots[i]
		if s.active && (!ok || s.deadline < t) {
			t, ok = s.deadline, true
		}
	}
	return t, ok
}

// Active returns the number of messages being assembled.
func (r *Reassembler) Active() int {
	n := 0
	for i := range r.slots {
		if r.slots[i].active {
			n++
		}
	}
	return n
}
