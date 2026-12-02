// SPDX-License-Identifier: Apache-2.0 OR MIT
// Copyright (c) The Kyanite Authors

// Package smbus implements the MCTP SMBus/I2C transport binding, DMTF DSP0237
// 1.2.0: MCTP packets carried in SMBus block writes with a packet error code.
//
// [Encode] and [Decode] convert between MCTP packets and the bytes of a block
// write that follow the destination address byte, which the I2C controller
// sends itself. [Port] sends and receives packets through two small
// interfaces, [Writer] and [Receiver]. Their methods use only built-in types
// and have the shape of the Writer and TargetReceiver interfaces that
// embedded-go-hal#2 adds to its i2c package, which is still open, so drivers
// of that package can be passed directly once it is merged; this package does
// not import it.
//
// Received packets are passed to an [mctp.Endpoint] with the [mctp.LinkAddr]
// that Port reports: the port ID and the sender's 7-bit address. Replies go
// back to that address.
//
// Not covered: SMBus ARP and UDIDs (6.5, 6.9), fairness arbitration (6.13),
// which is a controller timing feature, and bridging between ports. The
// controller must ACK its address and NACK transfers it cannot buffer, as
// DSP0237 6.12 and 6.14 require.
package smbus

import (
	"errors"

	"src.kyanite.computer/dmtf/mctp"
)

const (
	// CommandCode is the SMBus command code of every MCTP packet.
	CommandCode = 0x0F

	// Overhead is the number of bytes a frame adds to an MCTP packet, not
	// counting the destination address byte: command code, byte count,
	// source address and PEC.
	Overhead = 4

	// MaxTransmissionUnit is the largest MCTP packet payload a frame can
	// carry: the byte count is at most 255 and covers the source address
	// byte and the 4-byte MCTP transport header as well.
	MaxTransmissionUnit = 255 - 1 - mctp.HeaderSize

	// MaxFrame is the largest frame, excluding the destination address byte.
	// A receive buffer of this size holds any MCTP packet.
	MaxFrame = Overhead + mctp.HeaderSize + MaxTransmissionUnit

	// PacketRetries is how many times an endpoint retries a packet that was
	// not acknowledged (DSP0237 Table 8, PN1).
	PacketRetries = 8
)

var (
	// ErrAddress is returned for an address that does not fit 7 bits.
	ErrAddress = errors.New("smbus: invalid 7-bit address")

	// ErrShortFrame is returned for a frame too short to hold its header and
	// PEC.
	ErrShortFrame = errors.New("smbus: frame too short")

	// ErrCommandCode is returned for a transfer whose command code is not
	// MCTP's; it may be another protocol sharing the address.
	ErrCommandCode = errors.New("smbus: not an MCTP command code")

	// ErrByteCount is returned when the byte count does not match the
	// frame's length.
	ErrByteCount = errors.New("smbus: byte count does not match frame length")

	// ErrSourceAddress is returned when bit 0 of the source address byte is
	// clear. MCTP sets it to tell its packets apart from IPMB (DSP0237
	// Table 1).
	ErrSourceAddress = errors.New("smbus: source address byte without the MCTP bit")

	// ErrPEC is returned for a frame whose packet error code is wrong.
	ErrPEC = errors.New("smbus: packet error code mismatch")

	// ErrPacketSize is returned for a packet that is empty or larger than a
	// frame can carry.
	ErrPacketSize = errors.New("smbus: packet size out of range")

	// ErrShortBuffer is returned when an encode destination is too small.
	ErrShortBuffer = errors.New("smbus: destination buffer too small")
)

// pecTable is the CRC-8 lookup table for the SMBus PEC polynomial
// x^8 + x^2 + x + 1 (0x07).
var pecTable = func() (t [256]byte) {
	for i := range t {
		c := byte(i)
		for range 8 {
			if c&0x80 != 0 {
				c = c<<1 ^ 0x07
			} else {
				c <<= 1
			}
		}
		t[i] = c
	}
	return t
}()

// PEC continues the SMBus packet error code crc, a CRC-8 with polynomial
// 0x07, over b. Start with 0.
func PEC(crc byte, b []byte) byte {
	for _, v := range b {
		crc = pecTable[crc^v]
	}
	return crc
}

// writeAddr returns the address byte of a write transfer to addr.
func writeAddr(addr uint8) byte { return addr << 1 }

// Encode writes the block write frame that carries packet from address from
// to address to into b, and returns its length, len(packet)+Overhead. The
// frame excludes the destination address byte, which the controller sends,
// but the PEC covers it. Nothing is written on error.
func Encode(b, packet []byte, to, from uint8) (int, error) {
	if to > 0x7F || from > 0x7F {
		return 0, ErrAddress
	}
	if len(packet) == 0 || len(packet) > mctp.HeaderSize+MaxTransmissionUnit {
		return 0, ErrPacketSize
	}
	n := len(packet) + Overhead
	if len(b) < n {
		return 0, ErrShortBuffer
	}
	b[0] = CommandCode
	b[1] = byte(1 + len(packet))
	b[2] = from<<1 | 1
	copy(b[3:], packet)
	b[n-1] = PEC(pecTable[writeAddr(to)], b[:n-1])
	return n, nil
}

// Decode checks the block write frame b, received at address to, and returns
// the MCTP packet it carries and the sender's address. The frame excludes the
// destination address byte; to is needed to check the PEC. The packet aliases
// b and is not itself validated; pass it to [mctp.Endpoint.Receive].
func Decode(b []byte, to uint8) (packet []byte, from uint8, err error) {
	if to > 0x7F {
		return nil, 0, ErrAddress
	}
	if len(b) < Overhead {
		return nil, 0, ErrShortFrame
	}
	if b[0] != CommandCode {
		return nil, 0, ErrCommandCode
	}
	if int(b[1]) != len(b)-3 {
		return nil, 0, ErrByteCount
	}
	if b[2]&1 == 0 {
		return nil, 0, ErrSourceAddress
	}
	if PEC(pecTable[writeAddr(to)], b[:len(b)-1]) != b[len(b)-1] {
		return nil, 0, ErrPEC
	}
	return b[3 : len(b)-1], b[2] >> 1, nil
}
