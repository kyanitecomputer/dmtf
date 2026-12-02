// SPDX-License-Identifier: Apache-2.0 OR MIT
// Copyright (c) The Kyanite Authors

package smbus

import (
	"context"
	"errors"

	"src.kyanite.computer/dmtf/mctp"
)

// Writer sends one I2C write transfer to a 7-bit address. It has the shape of
// i2c.Writer in embedded-go-hal#2 (open, not on its main branch yet), where
// i2c.AsWriter adapts any i2c.Bus.
type Writer interface {
	Write(addr uint16, buf []byte) error
}

// Receiver receives write transfers addressed to the local controller in
// target mode. It has the shape of i2c.TargetReceiver in embedded-go-hal#2.
// Receive returns the bytes after the address byte and the address the
// transfer was sent to.
type Receiver interface {
	Receive(ctx context.Context, buf []byte) (n int, addr uint16, err error)
}

var (
	// ErrPort is returned by Send for a route on another port.
	ErrPort = errors.New("smbus: link address on another port")

	// ErrReceiveLength is returned when a Receiver reports more bytes than
	// the buffer holds, or a negative count.
	ErrReceiveLength = errors.New("smbus: receiver returned an invalid length")
)

// Port is one SMBus/I2C segment on which this endpoint sends packets as a
// controller and receives them as a target.
//
// A Port holds no state besides its configuration and may be copied. Send and
// Receive may be called from different goroutines if the Writer and Receiver
// allow it; the mctp.Endpoint they feed is not safe for concurrent use.
type Port struct {
	// ID identifies the segment in mctp.LinkAddr.Port.
	ID uint8

	// Addr is this endpoint's 7-bit target address on the segment, sent as
	// the source address of every packet.
	Addr uint8

	// Retryable reports whether a failed write may be retried, for example
	// because the target did not acknowledge it (i2c.ErrNACK) or arbitration
	// was lost (i2c.ErrArbitrationLost). Send retries such failures up to
	// PacketRetries times, as DSP0237 requires of endpoints. If Retryable is
	// nil, Send does not retry.
	Retryable func(error) bool
}

// Send frames packet into buf and writes it to the neighbour to, retrying as
// configured. buf must hold len(packet)+Overhead bytes; MaxFrame always
// suffices. It returns ErrPort if to is on another port, the errors of
// [Encode], and the last error from w.
func (p *Port) Send(w Writer, buf, packet []byte, to mctp.LinkAddr) error {
	if to.Port != p.ID {
		return ErrPort
	}
	if to.Addr > 0x7F {
		return ErrAddress
	}
	n, err := Encode(buf, packet, uint8(to.Addr), p.Addr)
	if err != nil {
		return err
	}
	for try := 0; ; try++ {
		err = w.Write(uint16(to.Addr), buf[:n])
		if err == nil || p.Retryable == nil || try == PacketRetries || !p.Retryable(err) {
			return err
		}
	}
}

// Receive waits for one write transfer from r, read into buf, and returns the
// MCTP packet it carries and where it came from. Transfers to the controller
// that are not MCTP packets, such as IPMB messages sharing the address, are
// returned as ErrCommandCode or ErrSourceAddress; callers typically skip them
// and call Receive again. buf should hold MaxFrame bytes. The packet aliases
// buf.
func (p *Port) Receive(ctx context.Context, r Receiver, buf []byte) (packet []byte, from mctp.LinkAddr, err error) {
	n, addr, err := r.Receive(ctx, buf)
	if err != nil {
		return nil, mctp.LinkAddr{}, err
	}
	if n < 0 || n > len(buf) {
		return nil, mctp.LinkAddr{}, ErrReceiveLength
	}
	if addr > 0x7F {
		return nil, mctp.LinkAddr{}, ErrAddress
	}
	packet, src, err := Decode(buf[:n], uint8(addr))
	if err != nil {
		return nil, mctp.LinkAddr{}, err
	}
	return packet, mctp.LinkAddr{Port: p.ID, Addr: uint64(src)}, nil
}
