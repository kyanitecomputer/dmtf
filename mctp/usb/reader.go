// SPDX-License-Identifier: Apache-2.0 OR MIT
// Copyright (c) The Kyanite Authors

package usb

import "errors"

// ErrCarry is returned by Reader.Init for a carry buffer that cannot hold a
// baseline packet.
var ErrCarry = errors.New("usb: carry buffer smaller than a baseline packet")

// MinCarry is the smallest carry buffer: a framed packet with the baseline
// transmission unit, which every implementation must accept (Table 7).
const MinCarry = MinPacket + 64

// A Reader splits received transfers into MCTP packets.
//
// Without packet spanning a transfer holds whole packets of at most
// TransferSize bytes. With spanning, a transfer that filled the receive
// buffer before its short packet arrived may end inside a packet; the
// Reader copies that part into its carry buffer and completes it from the
// next transfer. Every other packet is returned in place, without copying.
//
// The zero value is not ready; call Init. A Reader is not safe for
// concurrent use.
type Reader struct {
	spanning bool
	carry    []byte
	held     int // bytes of a partial packet in carry
	rest     []byte
	more     bool
}

// Init readies r for one mode. With spanning, carry holds a packet that
// continues into the next transfer and its length is the longest packet
// accepted, at least MinCarry; MaxSpanningPacket bytes accept any. Without
// spanning, carry is not used and may be nil.
func (r *Reader) Init(spanning bool, carry []byte) error {
	if spanning && len(carry) < MinCarry {
		return ErrCarry
	}
	*r = Reader{spanning: spanning, carry: carry}
	return nil
}

// Push hands r the next received transfer, which must stay unchanged while
// its packets are read with Next. more reports that the transfer has not
// ended: the receive buffer filled before a short USB packet arrived. Push
// drops packets of the previous transfer that Next did not return.
func (r *Reader) Push(transfer []byte, more bool) {
	r.rest, r.more = transfer, more
}

// Next returns the next MCTP packet of the pushed transfers, without the
// MCTP over USB header, or nil when they hold no further complete packet.
// The packet aliases the transfer or the carry buffer and is valid until
// the next call to Push or Next.
//
// On ErrDMTFID, ErrLength or ErrTruncated the rest of the transfer and any
// partial packet are dropped, since packet boundaries are lost; the next
// transfer starts afresh.
func (r *Reader) Next() ([]byte, error) {
	if r.held > 0 {
		return r.resume()
	}
	if len(r.rest) == 0 {
		return nil, nil
	}
	if len(r.rest) < HeaderSize {
		return r.hold()
	}
	n, err := packetLength(r.rest, r.limit())
	if err != nil {
		return r.drop(err)
	}
	if n > len(r.rest) {
		return r.hold()
	}
	p := r.rest[HeaderSize:n]
	r.rest = r.rest[n:]
	return p, nil
}

func (r *Reader) limit() int {
	if r.spanning {
		return len(r.carry)
	}
	return TransferSize
}

// hold moves the partial packet at the end of the transfer to the carry
// buffer, if the transfer continues.
func (r *Reader) hold() ([]byte, error) {
	if !r.spanning || !r.more {
		return r.drop(ErrTruncated)
	}
	r.held = copy(r.carry, r.rest)
	r.rest = nil
	return nil, nil
}

// resume completes the packet in the carry buffer from the transfer.
func (r *Reader) resume() ([]byte, error) {
	if r.held < HeaderSize && !r.fill(HeaderSize) {
		return r.wait()
	}
	n, err := packetLength(r.carry, len(r.carry))
	if err != nil {
		return r.drop(err)
	}
	if !r.fill(n) {
		return r.wait()
	}
	r.held = 0
	return r.carry[HeaderSize:n], nil
}

// fill copies transfer bytes into the carry buffer until it holds n, and
// reports whether it does.
func (r *Reader) fill(n int) bool {
	k := copy(r.carry[r.held:n], r.rest)
	r.held += k
	r.rest = r.rest[k:]
	return r.held == n
}

// wait keeps a partial packet for the next transfer if this one continues.
func (r *Reader) wait() ([]byte, error) {
	if !r.more {
		return r.drop(ErrTruncated)
	}
	return nil, nil
}

func (r *Reader) drop(err error) ([]byte, error) {
	r.reset()
	return nil, err
}

// reset drops the transfer and any partial packet.
func (r *Reader) reset() { r.rest, r.held = nil, 0 }
