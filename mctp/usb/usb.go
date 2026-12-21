// SPDX-License-Identifier: Apache-2.0 OR MIT
// Copyright (c) The Kyanite Authors

// Package usb implements the MCTP USB transport binding, DMTF DSP0283 1.1.1:
// MCTP packets carried in USB bulk transfers behind a 4-byte header, on an
// interface of class 0x14 with one bulk OUT and one bulk IN endpoint.
//
// [AppendPacket] frames an MCTP packet; several framed packets may share a
// transfer. A [Reader] splits received transfers back into MCTP packets.
// [Port] sends and receives through two small interfaces, [PacketWriter] and
// [PacketReader], whose methods use only built-in types and match the
// Endpoint interface of the Kyanite embedded-go-hal usb package, so its
// drivers can be passed directly; this package does not import it.
//
// DSP0283 has two modes, chosen by the interface subclass:
//
//   - Without packet spanning (subclasses 0x00 and 0x01, the only mode of
//     DSP0283 1.0), each USB data packet holds whole MCTP packets and the bulk
//     endpoints have a 512-byte maximum packet size (USB high speed).
//   - With packet spanning (subclasses 0x02 and 0x03), a transfer is a chain
//     of MCTP packets ended by a short or zero-length USB packet, at any speed
//     and maximum packet size.
//
// The USB host is the MCTP bus owner unless the device takes that role for
// the link (6.6.4). An endpoint finds out it was enumerated through the
// endpoint discovery commands of the control package, with
// control.ResponderConfig.Discovery set, and clears its Discovered flag
// after a USB reset.
//
// Not covered: USB descriptors and enumeration, which belong to the USB
// device stack (the constants here give the interface fields), bridging
// between USB devices (6.8), and the recovery commands of 6.13.
package usb

import (
	"encoding/binary"
	"errors"

	"src.kyanite.computer/dmtf/mctp"
)

// Interface descriptor fields of an MCTP interface (DSP0283 Tables 1 and 4).
const (
	// Class is bInterfaceClass of an MCTP interface.
	Class = 0x14

	// SubclassEndpoint is bInterfaceSubClass of a management controller or
	// managed device endpoint without packet spanning.
	SubclassEndpoint = 0x00

	// SubclassHostInterface is bInterfaceSubClass of a host interface
	// endpoint without packet spanning.
	SubclassHostInterface = 0x01

	// SubclassSpanningEndpoint is bInterfaceSubClass of a management
	// controller or managed device endpoint with packet spanning.
	SubclassSpanningEndpoint = 0x02

	// SubclassSpanningHostInterface is bInterfaceSubClass of a host
	// interface endpoint with packet spanning.
	SubclassSpanningHostInterface = 0x03

	// Protocol is bInterfaceProtocol for MCTP 1.x.
	Protocol = 0x01
)

const (
	// DMTFID starts every MCTP over USB header: DMTF's PCI-SIG vendor ID.
	DMTFID = 0x1AB4

	// HeaderSize is the size of the MCTP over USB header.
	HeaderSize = 4

	// MinPacket is the shortest framed packet: the two headers.
	MinPacket = HeaderSize + mctp.HeaderSize

	// TransferSize is the maximum packet size of the bulk endpoints without
	// packet spanning (6.2.1), and so the largest transfer in that mode.
	TransferSize = 512

	// MaxPacket is the longest framed packet sent without packet spanning.
	// DSP0283 1.0 has an 8-bit length, which 1.0 peers and Linux read in
	// this mode, so longer packets are only accepted.
	MaxPacket = 0xFF

	// MaxSpanningPacket is the longest framed packet the 13-bit length
	// allows, used with packet spanning.
	MaxSpanningPacket = 0x1FFF

	// MaxTransmissionUnit is the largest MCTP packet payload sent without
	// packet spanning.
	MaxTransmissionUnit = MaxPacket - MinPacket

	// MaxSpanningTransmissionUnit is the largest MCTP packet payload with
	// packet spanning.
	MaxSpanningTransmissionUnit = MaxSpanningPacket - MinPacket
)

var (
	// ErrDMTFID is returned for a header that does not start with DMTFID.
	ErrDMTFID = errors.New("usb: header without the DMTF ID")

	// ErrLength is returned for a header whose length is below MinPacket or
	// above the longest packet the receiver accepts.
	ErrLength = errors.New("usb: packet length out of range")

	// ErrTruncated is returned when a transfer ends inside a packet.
	ErrTruncated = errors.New("usb: transfer ends inside a packet")

	// ErrPacketSize is returned for an MCTP packet shorter than its header
	// or too long for the mode.
	ErrPacketSize = errors.New("usb: packet size out of range")
)

// AppendPacket appends packet, an MCTP packet, framed with the MCTP over USB
// header to dst. Framed packets appended one after another form a transfer.
// The packet may be at most MaxPacket bytes long when framed, or
// MaxSpanningPacket with spanning; otherwise ErrPacketSize is returned and
// dst is unchanged.
func AppendPacket(dst, packet []byte, spanning bool) ([]byte, error) {
	n := HeaderSize + len(packet)
	if len(packet) < mctp.HeaderSize || n > maxPacket(spanning) {
		return dst, ErrPacketSize
	}
	dst = binary.BigEndian.AppendUint16(dst, DMTFID)
	dst = binary.BigEndian.AppendUint16(dst, uint16(n))
	return append(dst, packet...), nil
}

func maxPacket(spanning bool) int {
	if spanning {
		return MaxSpanningPacket
	}
	return MaxPacket
}

// packetLength checks the header at the start of h and returns the framed
// packet's length. The top three bits of the length field are reserved and
// ignored (Table 7).
func packetLength(h []byte, limit int) (int, error) {
	if binary.BigEndian.Uint16(h) != DMTFID {
		return 0, ErrDMTFID
	}
	n := int(binary.BigEndian.Uint16(h[2:]) & MaxSpanningPacket)
	if n < MinPacket || n > limit {
		return 0, ErrLength
	}
	return n, nil
}
