// SPDX-License-Identifier: Apache-2.0 OR MIT
// Copyright (c) The Kyanite Authors

package mctp

// Fragmenter splits one message into MCTP packets (DSP0236 8.4 and 8.8).
//
// The transmission unit is the packet payload size, excluding the transport
// header and any medium-specific framing. Every packet except the last
// carries exactly one transmission unit; the first starts with the message
// type byte. A message whose type byte and body fit in one unit is sent as a
// single packet with SOM and EOM set.
//
// A Fragmenter borrows the message body: the caller keeps it alive and
// unchanged until the last packet has been produced. Packets are written to
// caller-supplied buffers; the Fragmenter keeps no reference to them, so a
// packet that a driver could not send can be retried from the same buffer.
type Fragmenter struct {
	hdr   Header
	typ   byte
	body  []byte
	off   int  // body bytes already sent
	unit  int  // transmission unit
	start bool // the next packet is the first
	done  bool
}

// NewFragmenter returns a Fragmenter for a message with type t, IC bit ic and
// body (the message after the type byte) at transmission unit unit.
//
// From h it uses the destination and source EIDs, the tag owner bit, the tag,
// and Sequence as the sequence number of the first packet; SOM and EOM are
// set per packet. It returns ErrTransmissionUnit if unit is smaller than
// [BaselineTransmissionUnit], which every packet but the last must reach, and
// the errors of [Header.Validate] and [TypeByte].
func NewFragmenter(h Header, t MessageType, ic bool, body []byte, unit int) (Fragmenter, error) {
	if unit < BaselineTransmissionUnit {
		return Fragmenter{}, ErrTransmissionUnit
	}
	if err := h.Validate(); err != nil {
		return Fragmenter{}, err
	}
	typ, err := TypeByte(t, ic)
	if err != nil {
		return Fragmenter{}, err
	}
	h.SOM, h.EOM = false, false
	return Fragmenter{hdr: h, typ: typ, body: body, unit: unit, start: true}, nil
}

// PacketCount returns the number of packets needed for a message body of
// bodyLen bytes at transmission unit unit, counting the message type byte.
// It returns 0 if unit is not positive or bodyLen is negative.
func PacketCount(bodyLen, unit int) int {
	if unit <= 0 || bodyLen < 0 {
		return 0
	}
	return bodyLen/unit + 1 // the ceiling of (bodyLen+1) / unit
}

// Next writes the next packet to dst and returns its length. It returns 0
// and a nil error once every packet has been produced. If dst cannot hold
// the packet it returns ErrShortBuffer without writing; a buffer of
// HeaderSize plus the transmission unit always suffices.
func (f *Fragmenter) Next(dst []byte) (int, error) {
	if f.done || f.unit == 0 { // finished, or the zero Fragmenter
		return 0, nil
	}
	left := len(f.body) - f.off
	if f.start {
		left++ // the message type byte
	}
	size := min(left, f.unit)
	if len(dst) < HeaderSize+size {
		return 0, ErrShortBuffer
	}
	h := f.hdr
	h.SOM = f.start
	h.EOM = size == left
	if _, err := h.Encode(dst); err != nil {
		return 0, err // unreachable: h was validated by NewFragmenter
	}
	p := dst[HeaderSize : HeaderSize+size]
	if f.start {
		p[0] = f.typ
		p = p[1:]
	}
	f.off += copy(p, f.body[f.off:])
	f.start = false
	f.hdr.Sequence = (f.hdr.Sequence + 1) & MaxSequence
	f.done = h.EOM
	return HeaderSize + size, nil
}

// Done reports whether every packet has been produced.
func (f *Fragmenter) Done() bool { return f.done }

// Header returns the header fields shared by all packets of the message;
// SOM and EOM are false and Sequence is that of the next packet.
func (f *Fragmenter) Header() Header { return f.hdr }

// Tag returns the message tag of every packet of the message. For a request
// from [Endpoint.Request] it is the tag the endpoint allocated, which a
// response carries back and [Endpoint.ReleaseTag] takes.
func (f *Fragmenter) Tag() uint8 { return f.hdr.Tag }
