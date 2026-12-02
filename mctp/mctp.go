// SPDX-License-Identifier: Apache-2.0 OR MIT
// Copyright (c) The Kyanite Authors

// Package mctp implements the Management Component Transport Protocol (MCTP)
// base protocol, DMTF DSP0236 1.4.0, with message type codes from DSP0239
// 1.12.0.
//
// This package currently provides the wire layer only: [Packet] reads the
// four-byte MCTP transport header and payload of one packet, [Header] encodes
// one, and [ParseTypeByte] and [TypeByte] handle the IC bit and message type
// that start every message body. Fragmentation, reassembly, tags and routing
// are not implemented yet.
//
// A packet here is the transport header followed by the packet payload. The
// physical medium-specific header and trailer (for example SMBus addressing
// and PEC) belong to the transport binding and are not part of it.
//
// Decoding, validation and encoding do not allocate, and hostile input returns
// an error rather than panicking.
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
