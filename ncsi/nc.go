// SPDX-License-Identifier: Apache-2.0 OR MIT
// Copyright (c) The Kyanite Authors

package ncsi

import (
	"encoding/binary"
	"fmt"
)

// The functions of this file build what a network controller sends and parse
// what it receives. The management controller does not need them; emulators
// and test doubles of the NC side do.

// AppendAEN appends an AEN packet from channel ch to dst: the form a network
// controller sends. It is used by tests and by emulators of the NC side.
func AppendAEN(dst []byte, ch ChannelID, mcid uint8, t AENType, data []byte) ([]byte, error) {
	n := aenTypeSize + len(data)
	if n > MaxPayload {
		return dst, ErrPayloadTooLong
	}
	start := len(dst)
	dst = append(dst, make([]byte, HeaderSize)...)
	dst = append(dst, 0, 0, 0, byte(t))
	dst = append(dst, data...)
	dst = append(dst, make([]byte, padded(n)-n)...)
	Header{MCID: mcid, Revision: HeaderRevision, Type: TypeAEN, Channel: ch, Length: uint16(n)}.put(dst[start:])
	return binary.BigEndian.AppendUint32(dst, Checksum(dst[start:])), nil
}

// AppendResponse appends a response packet from channel ch to dst: the form a
// network controller sends. data is the command-specific payload after the
// response and reason codes.
func AppendResponse(dst []byte, ch ChannelID, mcid, iid uint8, cmd Type, code Code, reason Reason, data []byte) ([]byte, error) {
	n := responseCodeSize + len(data)
	if n > MaxPayload {
		return dst, ErrPayloadTooLong
	}
	start := len(dst)
	dst = append(dst, make([]byte, HeaderSize)...)
	dst = binary.BigEndian.AppendUint16(dst, uint16(code))
	dst = binary.BigEndian.AppendUint16(dst, uint16(reason))
	dst = append(dst, data...)
	dst = append(dst, make([]byte, padded(n)-n)...)
	Header{MCID: mcid, Revision: HeaderRevision, IID: iid, Type: cmd.Response(), Channel: ch, Length: uint16(n)}.put(dst[start:])
	return binary.BigEndian.AppendUint32(dst, Checksum(dst[start:])), nil
}

// ParseCommand parses a control packet that must be a command, as an NC does
// or an emulator of one. It checks the header, the lengths and the checksum.
// The returned payload aliases b.
func ParseCommand(b []byte) (Header, []byte, error) {
	h, err := ParseHeader(b)
	if err != nil {
		return h, nil, err
	}
	if !h.Type.IsCommand() {
		return h, nil, fmt.Errorf("ncsi: %s is not a command", h.Type)
	}
	if err := verifyChecksum(b, int(h.Length)); err != nil {
		return h, nil, err
	}
	return h, b[HeaderSize : HeaderSize+int(h.Length)], nil
}
