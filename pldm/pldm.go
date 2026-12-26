// SPDX-License-Identifier: Apache-2.0 OR MIT
// Copyright (c) The Kyanite Authors

// Package pldm implements the message layer of the Platform Level Data Model
// (PLDM), DMTF DSP0240 1.2.1, with the PLDM type codes of DSP0245 1.4.0.
//
// [Message] reads the three-byte PLDM header and the payload of one message,
// [Header] encodes one, and [CompletionCode] and [Version] are the types that
// every PLDM type shares. A [Requester] numbers requests, matches responses
// and times retries; a [Responder] passes requests to the [Handler] of their
// PLDM type. The messages of a PLDM type live in a package of their own, such
// as pldm/base.
//
// A message here starts with the byte that holds the Rq bit. What a transport
// puts in front of it, such as the MCTP message type byte, belongs to the
// binding.
//
// Decoding, validation and encoding do not allocate, and hostile input returns
// an error rather than panicking.
package pldm

import "errors"

const (
	// HeaderSize is the size of the PLDM message header in bytes.
	HeaderSize = 3

	// HeaderVersion is the header version (Hdr Ver field) of DSP0240 1.x,
	// 00b.
	HeaderVersion = 0

	// MaxInstanceID is the largest instance ID.
	MaxInstanceID = 31
)

var (
	// ErrShortMessage is returned for a message shorter than the header, and
	// for a response without a completion code.
	ErrShortMessage = errors.New("pldm: message too short")

	// ErrHeaderVersion is returned for a message whose header version is not
	// [HeaderVersion].
	ErrHeaderVersion = errors.New("pldm: unsupported header version")

	// ErrReservedKind is returned for a message with the D bit set and the
	// Rq bit clear, a combination that DSP0240 reserves.
	ErrReservedKind = errors.New("pldm: datagram bit set without request bit")

	// ErrNotResponse is returned when a completion code is read from a
	// request.
	ErrNotResponse = errors.New("pldm: not a response message")

	// ErrFieldRange is returned when a value does not fit its field or is
	// reserved there.
	ErrFieldRange = errors.New("pldm: field value out of range")

	// ErrShortBuffer is returned when the destination buffer is too small.
	ErrShortBuffer = errors.New("pldm: destination buffer too small")
)
