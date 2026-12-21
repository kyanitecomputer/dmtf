// SPDX-License-Identifier: Apache-2.0 OR MIT
// Copyright (c) The Kyanite Authors

// Package mctp implements the Management Component Transport Protocol (MCTP)
// base protocol, DMTF DSP0236 1.4.0, with message type codes from DSP0239
// 1.12.0.
//
// The package has two layers:
//
//   - The wire layer: [Packet] reads the four-byte MCTP transport header and
//     payload of one packet, [Header] encodes one, and [ParseTypeByte] and
//     [TypeByte] handle the IC bit and message type that start every message.
//   - The message layer: [Fragmenter] splits a message into packets,
//     [Reassembler] assembles packets into messages, and [Endpoint] combines
//     them with the message tags it owns, so that responses are matched to
//     requests.
//
// Routing between ports and bridging are not implemented yet. MCTP control
// messages (DSP0236 12 and 13) are in package control.
//
// A packet here is the transport header followed by the packet payload. The
// physical medium-specific header and trailer (for example SMBus addressing
// and PEC) belong to the transport binding and are not part of it; the binding
// reports where a packet came from as a [LinkAddr].
//
// Nothing reads a clock: time is passed in as [Time]. Receiving and sending
// do not allocate after initialization, nothing starts goroutines, and
// hostile input returns an error rather than panicking. None of the types are
// safe for concurrent use.
package mctp

import "errors"

const (
	// HeaderSize is the size of the MCTP transport header in bytes.
	HeaderSize = 4

	// HeaderVersion is the transport header version (Hdr version field)
	// defined by DSP0236 1.x, 0001b.
	HeaderVersion = 1

	// BaselineTransmissionUnit is the minimum transmission unit, the packet
	// payload size every endpoint that supports MCTP control messages
	// accepts (DSP0236 8.4.2).
	BaselineTransmissionUnit = 64

	// MaxSequence is the largest packet sequence number; it counts modulo 4.
	MaxSequence = 3

	// MaxTag is the largest message tag.
	MaxTag = 7
)

var (
	// ErrShortPacket is returned for a packet shorter than the transport
	// header.
	ErrShortPacket = errors.New("mctp: packet shorter than transport header")

	// ErrHeaderVersion is returned for a packet whose header version is not
	// [HeaderVersion]. DSP0236 8.7 requires such packets to be dropped.
	ErrHeaderVersion = errors.New("mctp: unsupported header version")

	// ErrEmptyPayload is returned for a packet without payload bytes.
	ErrEmptyPayload = errors.New("mctp: packet has no payload")

	// ErrInvalidEID is returned for an endpoint ID that is not allowed in its
	// position: a reserved EID (1 to 7) anywhere, or the broadcast EID as a
	// source.
	ErrInvalidEID = errors.New("mctp: invalid endpoint ID")

	// ErrNotStartOfMessage is returned when the message type is requested
	// from a packet that does not start a message.
	ErrNotStartOfMessage = errors.New("mctp: packet does not start a message")

	// ErrFieldRange is returned when encoding a header field or message type
	// that does not fit its bit width.
	ErrFieldRange = errors.New("mctp: field value out of range")

	// ErrShortBuffer is returned when an encode destination is too small.
	ErrShortBuffer = errors.New("mctp: destination buffer too small")
)

// Errors returned while receiving packets. Each one means the packet, and
// where stated the message being assembled, was dropped as DSP0236 8.7 to
// 8.10 require. None of them leaves the receiver in an inconsistent state.
var (
	// ErrDestination is returned for a packet addressed to another EID.
	ErrDestination = errors.New("mctp: packet not addressed to this endpoint")

	// ErrTransmissionUnit is returned for a packet whose payload is larger
	// than the receiver accepts, a first packet of a multi-packet message
	// that is shorter than the baseline transmission unit, or a later packet
	// whose size differs from the first. In the last two cases the message
	// is dropped. NewFragmenter returns it for a transmission unit below the
	// baseline.
	ErrTransmissionUnit = errors.New("mctp: transmission unit out of range")

	// ErrUnexpectedPacket is returned for a packet that continues a message
	// whose first packet was not received, or whose assembly was dropped or
	// timed out.
	ErrUnexpectedPacket = errors.New("mctp: packet does not continue a message")

	// ErrSequence is returned for a packet whose sequence number does not
	// follow the previous packet of its message; the message is dropped.
	ErrSequence = errors.New("mctp: out-of-sequence packet")

	// ErrMessageTooLarge is returned when a message is larger than every
	// free reassembly buffer, at its start or when it outgrows its own; the
	// message is dropped.
	ErrMessageTooLarge = errors.New("mctp: message larger than reassembly buffer")

	// ErrNoSlot is returned for the first packet of a multi-packet message
	// when no reassembly buffer is free for it: every buffer is in use, or
	// the buffers left are reserved for responses or for other neighbours
	// (see [ReassemblerConfig.MaxPerLink]).
	ErrNoSlot = errors.New("mctp: no free reassembly buffer")

	// ErrUnexpectedResponse is returned for a message without the tag owner
	// bit whose tag this endpoint does not hold for the sender: a response
	// to no outstanding request, or one that arrived after its tag expired.
	ErrUnexpectedResponse = errors.New("mctp: response without a matching request tag")
)

// Errors returned while sending.
var (
	// ErrTagUnavailable is returned when no message tag can be allocated:
	// all eight tags for the peer are in use, or the tag table is full. It
	// is also returned for a tag that was not reserved.
	ErrTagUnavailable = errors.New("mctp: no message tag available")

	// ErrNotRequest is returned when replying to a message that was not sent
	// by a tag owner, which therefore expects no response.
	ErrNotRequest = errors.New("mctp: message is not a request")

	// ErrConfig is returned by Init for an invalid configuration.
	ErrConfig = errors.New("mctp: invalid configuration")
)

// EID is an MCTP endpoint ID (DSP0236 8.3).
type EID uint8

const (
	// EIDNull is the null EID. As a destination it means the packet is
	// routed by physical address only; as a source it means the sender has
	// no EID assigned.
	EIDNull EID = 0x00

	// EIDBroadcast is the broadcast EID for a single bus. It is valid only as
	// a destination.
	EIDBroadcast EID = 0xFF
)

// IsNull reports whether e is the null EID.
func (e EID) IsNull() bool { return e == EIDNull }

// IsBroadcast reports whether e is the broadcast EID.
func (e EID) IsBroadcast() bool { return e == EIDBroadcast }

// IsReserved reports whether e is in the range 1 to 7, reserved for future
// definition.
func (e EID) IsReserved() bool { return e >= 0x01 && e <= 0x07 }

// IsUnicast reports whether e can be assigned to an endpoint (0x08 to 0xFE).
func (e EID) IsUnicast() bool { return e >= 0x08 && e < EIDBroadcast }

// validSource reports whether e may appear as a packet's source EID.
func (e EID) validSource() bool { return e.IsUnicast() || e.IsNull() }

// validDestination reports whether e may appear as a packet's destination EID.
func (e EID) validDestination() bool { return e.IsUnicast() || e.IsNull() || e.IsBroadcast() }
