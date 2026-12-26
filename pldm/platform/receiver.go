// SPDX-License-Identifier: Apache-2.0 OR MIT
// Copyright (c) The Kyanite Authors

package platform

import (
	"encoding/binary"

	"src.kyanite.computer/dmtf/pldm"
)

// EventEnable says whether and how a terminus reports events (Table 13).
type EventEnable uint8

// Ways to report events.
const (
	DisableEvents        EventEnable = 0
	EnableAsync          EventEnable = 1 // the terminus sends PlatformEventMessage
	EnablePolling        EventEnable = 2 // the receiver polls
	EnableAsyncKeepAlive EventEnable = 3 // EnableAsync with heartbeat events
)

// TransportType is the transport over which a terminus reaches the event
// receiver (DSP0245 1.4.0, Table 2).
type TransportType uint8

// Transports.
const (
	TransportMCTP   TransportType = 0x00
	TransportRBT    TransportType = 0x01 // NC-SI over RBT
	TransportVendor TransportType = 0xFF
)

// SetEventReceiverRequest is the payload of a SetEventReceiver request
// (Table 13).
type SetEventReceiverRequest struct {
	Enable    EventEnable
	Transport TransportType

	// Address is where the events go, in the format of the transport: a
	// single byte with the endpoint ID for [TransportMCTP]. After parsing it
	// aliases the payload.
	Address []byte

	// Heartbeat is the interval of the heartbeat events in seconds. It is only
	// sent with [EnableAsyncKeepAlive], which needs at least 1.
	Heartbeat uint16
}

// Encode writes the payload to dst and returns its size. It returns
// [pldm.ErrFieldRange] for an undefined Enable, an address that is empty or
// not a single byte for MCTP, or a missing heartbeat interval, and
// [pldm.ErrShortBuffer] if dst is too small.
func (r *SetEventReceiverRequest) Encode(dst []byte) (int, error) {
	keepAlive := r.Enable == EnableAsyncKeepAlive
	if r.Enable > EnableAsyncKeepAlive || keepAlive && r.Heartbeat == 0 ||
		len(r.Address) == 0 || r.Transport == TransportMCTP && len(r.Address) != 1 {
		return 0, pldm.ErrFieldRange
	}
	size := 2 + len(r.Address)
	if keepAlive {
		size += 2
	}
	if len(dst) < size {
		return 0, pldm.ErrShortBuffer
	}
	dst[0] = byte(r.Enable)
	dst[1] = byte(r.Transport)
	n := 2 + copy(dst[2:], r.Address)
	if keepAlive {
		binary.LittleEndian.PutUint16(dst[n:], r.Heartbeat)
	}
	return size, nil
}

// ParseSetEventReceiverRequest reads the payload of a SetEventReceiver
// request. It returns ErrLength for a payload of the wrong size. The enable
// value and the transport may be undefined and the heartbeat interval 0.
func ParseSetEventReceiverRequest(b []byte) (SetEventReceiverRequest, error) {
	if len(b) < 2 {
		return SetEventReceiverRequest{}, ErrLength
	}
	r := SetEventReceiverRequest{Enable: EventEnable(b[0]), Transport: TransportType(b[1])}
	r.Address = b[2:]
	if r.Enable == EnableAsyncKeepAlive {
		n := len(r.Address) - 2
		if n < 0 {
			return SetEventReceiverRequest{}, ErrLength
		}
		r.Heartbeat = binary.LittleEndian.Uint16(r.Address[n:])
		r.Address = r.Address[:n]
	}
	if len(r.Address) == 0 || r.Transport == TransportMCTP && len(r.Address) != 1 {
		return SetEventReceiverRequest{}, ErrLength
	}
	return r, nil
}
