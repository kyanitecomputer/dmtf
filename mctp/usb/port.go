// SPDX-License-Identifier: Apache-2.0 OR MIT
// Copyright (c) The Kyanite Authors

package usb

import (
	"errors"

	"src.kyanite.computer/dmtf/mctp"
)

// PacketWriter writes one USB data packet to the bulk IN endpoint of a device
// or the bulk OUT endpoint of a host; an empty buf is a zero-length packet.
// It matches the WritePacket method of usb.Endpoint in the Kyanite
// embedded-go-hal.
type PacketWriter interface {
	WritePacket(buf []byte) (int, error)
}

// PacketReader reads one USB data packet from the other bulk endpoint, waiting
// for it. It matches the ReadPacket method of usb.Endpoint in the Kyanite
// embedded-go-hal.
type PacketReader interface {
	ReadPacket(buf []byte) (int, error)
}

var (
	// ErrConfig is returned by Init for a maximum packet size outside 1 to
	// 1024, or not TransferSize without spanning, or a receive buffer that
	// cannot hold a USB packet.
	ErrConfig = errors.New("usb: invalid port configuration")

	// ErrPort is returned by Send for a route through another link.
	ErrPort = errors.New("usb: link address of another port")

	// ErrShortBuffer is returned by Send for a buffer that cannot hold the
	// framed packet.
	ErrShortBuffer = errors.New("usb: buffer too small")

	// ErrTransfer is returned by Write for an empty transfer, or one longer
	// than a USB packet without spanning.
	ErrTransfer = errors.New("usb: transfer size out of range")

	// ErrShortWrite is returned when a PacketWriter writes fewer bytes than
	// it was given without an error.
	ErrShortWrite = errors.New("usb: short packet write")

	// ErrReceiveLength is returned when a PacketReader reports more bytes than
	// the maximum packet size, or a negative count.
	ErrReceiveLength = errors.New("usb: reader returned an invalid length")
)

// Port is one MCTP interface on a USB link: a device's interface to the host,
// or a host's to one device. It sends and receives framed packets through the
// interface's two bulk endpoints.
//
// Send and Write hold no state and may run concurrently with Receive if the
// PacketWriter and PacketReader allow it; the mctp.Endpoint they feed is not
// safe for concurrent use.
type Port struct {
	// Link is the link address of the peer, reported for every received
	// packet and the only one Send accepts. A device has one peer, the
	// host, and typically leaves it zero apart from the port ID; a host
	// bus owner may use the device address and interface index of Table 8.
	Link mctp.LinkAddr

	// Spanning selects packet spanning, the mode of interface subclasses
	// 0x02 and 0x03.
	Spanning bool

	// MaxPacketSize is the wMaxPacketSize of both bulk endpoints:
	// TransferSize without spanning, 64 at full speed, and up to 1024.
	MaxPacketSize int

	rx  Reader
	buf []byte
}

// Init readies p after its fields are set. buf receives transfers and must
// hold at least one USB packet; with spanning, a few packets per transfer
// save the carry copy. carry is passed to Reader.Init.
func (p *Port) Init(buf, carry []byte) error {
	if p.MaxPacketSize <= 0 || p.MaxPacketSize > 1024 ||
		!p.Spanning && p.MaxPacketSize != TransferSize ||
		len(buf) < p.MaxPacketSize {
		return ErrConfig
	}
	if err := p.rx.Init(p.Spanning, carry); err != nil {
		return err
	}
	p.buf = buf[:len(buf)-len(buf)%p.MaxPacketSize]
	return nil
}

// Send frames packet into buf and writes it to the peer at to as one
// transfer. buf must hold len(packet)+HeaderSize bytes; a packet already at
// buf[HeaderSize:] is framed in place. It returns ErrPort
// if to is not p.Link, the errors of [AppendPacket], and those of Write.
func (p *Port) Send(w PacketWriter, buf, packet []byte, to mctp.LinkAddr) error {
	if to != p.Link {
		return ErrPort
	}
	if len(buf) < HeaderSize+len(packet) {
		return ErrShortBuffer
	}
	t, err := AppendPacket(buf[:0], packet, p.Spanning)
	if err != nil {
		return err
	}
	return p.Write(w, t)
}

// Write writes transfer, one or more packets framed with [AppendPacket], as
// USB packets of MaxPacketSize bytes and a final shorter one. With spanning
// a transfer that is a multiple of MaxPacketSize ends with a zero-length
// packet (6.4.2); without, the transfer must fit one USB packet.
func (p *Port) Write(w PacketWriter, transfer []byte) error {
	if len(transfer) == 0 || !p.Spanning && len(transfer) > p.MaxPacketSize {
		return ErrTransfer
	}
	for {
		k := min(len(transfer), p.MaxPacketSize)
		n, err := w.WritePacket(transfer[:k])
		switch {
		case err != nil:
			return err
		case n != k:
			return ErrShortWrite
		case k < p.MaxPacketSize, !p.Spanning:
			return nil
		}
		transfer = transfer[k:]
	}
}

// Receive returns the next MCTP packet from the peer, reading transfers from
// r as needed, and the link it came from. The packet aliases the receive or
// carry buffer and is valid until the next call to Receive.
//
// It returns the errors of r and ErrReceiveLength, which lose the transfer,
// and the framing errors of [Reader.Next]. After any of them the next call
// goes on with the next transfer; callers typically skip framing errors and
// call Receive again.
func (p *Port) Receive(r PacketReader) (packet []byte, from mctp.LinkAddr, err error) {
	for {
		packet, err = p.rx.Next()
		if err != nil {
			return nil, mctp.LinkAddr{}, err
		}
		if packet != nil {
			return packet, p.Link, nil
		}
		n, more, err := p.read(r)
		if err != nil {
			// The transfer is lost, and with it the end of a carried
			// packet.
			p.rx.reset()
			return nil, mctp.LinkAddr{}, err
		}
		p.rx.Push(p.buf[:n], more)
	}
}

// read reads one transfer into p.buf: one USB packet without spanning, else
// packets up to a short one or until the buffer is full, which more reports.
func (p *Port) read(r PacketReader) (n int, more bool, err error) {
	for {
		k, err := r.ReadPacket(p.buf[n : n+p.MaxPacketSize])
		if err != nil {
			return 0, false, err
		}
		if k < 0 || k > p.MaxPacketSize {
			return 0, false, ErrReceiveLength
		}
		n += k
		switch {
		case !p.Spanning, k < p.MaxPacketSize:
			return n, false, nil
		case n == len(p.buf):
			return n, true, nil
		}
	}
}
