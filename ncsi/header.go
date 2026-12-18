// SPDX-License-Identifier: Apache-2.0 OR MIT
// Copyright (c) The Kyanite Authors

package ncsi

import (
	"encoding/binary"
	"errors"
	"fmt"
)

// Sizes of the parts of a control packet (DSP0222 8.2, Table 10, 8.2.2).
const (
	// HeaderSize is the size of the control packet header.
	HeaderSize = 16

	// ChecksumSize is the size of the checksum field that follows the
	// payload and its padding.
	ChecksumSize = 4

	// MaxPayload is the largest payload of a control packet: the Ethernet
	// payload limit of 1500 bytes (8.1.3) less the header and the checksum.
	MaxPayload = 1500 - HeaderSize - ChecksumSize

	// HeaderRevision is the control packet header revision (8.2.1.2).
	HeaderRevision = 0x01
)

// Header field offsets (Table 10).
const (
	offMCID     = 0
	offRevision = 1
	offIID      = 3
	offType     = 4
	offChannel  = 5
	offFlags    = 6
	offLength   = 6

	flagsShift = 4
	lengthMask = 0x0FFF
)

// FlagPoll is the poll indication bit of the header flags (8.2.1.6): the
// command polls a previous one that got a delayed response.
const FlagPoll = 1 << 0

// Errors returned by the parsing functions.
var (
	ErrShort           = errors.New("ncsi: packet is shorter than its header or payload length says")
	ErrRevision        = errors.New("ncsi: unsupported header revision")
	ErrChecksum        = errors.New("ncsi: bad checksum")
	ErrNotResponse     = errors.New("ncsi: not a response packet")
	ErrNotAEN          = errors.New("ncsi: not an AEN packet")
	ErrPayloadTooLong  = errors.New("ncsi: payload does not fit a control packet")
	ErrBufferTooSmall  = errors.New("ncsi: buffer too small")
	ErrPayloadTooShort = errors.New("ncsi: payload shorter than the packet format needs")
)

// ChannelID is the Channel ID field of a control packet: a package ID in
// bits 7:5 and an internal channel ID in bits 4:0 (6.1.9, Table 2).
type ChannelID uint8

// PackageChannel is the internal channel ID that addresses a whole package
// (Table 2).
const PackageChannel = 0x1F

// Limits of the ID subfields.
const (
	// MaxPackages is the number of package IDs, the 3-bit field of Table 2.
	MaxPackages = 8

	// MaxInternalChannels is the number of internal channel IDs a package
	// can address; 0x1F is the whole package.
	MaxInternalChannels = PackageChannel
)

// NewChannelID returns the Channel ID for an internal channel of a package.
// IDs above their field widths are truncated.
func NewChannelID(pkg, channel uint8) ChannelID {
	return ChannelID(pkg&0x07<<5 | channel&0x1F)
}

// NewPackageID returns the Channel ID that addresses all of a package.
func NewPackageID(pkg uint8) ChannelID { return NewChannelID(pkg, PackageChannel) }

// Package returns the package ID.
func (c ChannelID) Package() uint8 { return uint8(c) >> 5 }

// Internal returns the internal channel ID, [PackageChannel] for a package.
func (c ChannelID) Internal() uint8 { return uint8(c) & 0x1F }

// IsPackage reports whether the ID addresses a whole package.
func (c ChannelID) IsPackage() bool { return c.Internal() == PackageChannel }

func (c ChannelID) String() string {
	if c.IsPackage() {
		return fmt.Sprintf("package %d", c.Package())
	}
	return fmt.Sprintf("package %d channel %d", c.Package(), c.Internal())
}

// Header holds the fields of a control packet header (Table 10). The reserved
// fields are written as zero and ignored when read (8.2.1.8).
type Header struct {
	// MCID identifies the management controller (8.2.1.1), 0 in this version.
	MCID uint8
	// Revision is the header revision, [HeaderRevision].
	Revision uint8
	// IID is the instance ID that pairs a response with its command
	// (8.2.1.3); 0 in AENs.
	IID uint8
	// Type is the command, response or AEN type.
	Type Type
	// Channel is the target of a command and the origin of a response or an
	// AEN.
	Channel ChannelID
	// Flags are the four flag bits of the header (8.2.1.6).
	Flags uint8
	// Length is the payload length in bytes, without padding and checksum.
	Length uint16
}

// ParseHeader reads the header at the start of b. It returns [ErrShort] if b
// is shorter than the header or than the header and the payload length it
// announces, and [ErrRevision] for a revision other than [HeaderRevision].
// The checksum is not checked here.
func ParseHeader(b []byte) (Header, error) {
	if len(b) < HeaderSize {
		return Header{}, ErrShort
	}
	h := Header{
		MCID:     b[offMCID],
		Revision: b[offRevision],
		IID:      b[offIID],
		Type:     Type(b[offType]),
		Channel:  ChannelID(b[offChannel]),
		Flags:    b[offFlags] >> flagsShift,
		Length:   binary.BigEndian.Uint16(b[offLength:]) & lengthMask,
	}
	if h.Revision != HeaderRevision {
		return h, ErrRevision
	}
	if len(b) < HeaderSize+int(h.Length) {
		return h, ErrShort
	}
	return h, nil
}

// put writes the header into the first [HeaderSize] bytes of b and clears the
// reserved fields.
func (h Header) put(b []byte) {
	clear(b[:HeaderSize])
	b[offMCID] = h.MCID
	b[offRevision] = h.Revision
	b[offIID] = h.IID
	b[offType] = uint8(h.Type)
	b[offChannel] = uint8(h.Channel)
	binary.BigEndian.PutUint16(b[offLength:], uint16(h.Flags&0x0F)<<(8+flagsShift)|h.Length&lengthMask)
}

// padded returns n rounded up to a multiple of four, the alignment of the
// checksum field (8.2.2.2).
func padded(n int) int { return (n + 3) &^ 3 }

// wireSize returns the size of a control packet with a payload of n bytes,
// up to and including the checksum.
func wireSize(n int) int { return HeaderSize + padded(n) + ChecksumSize }

// checksumField returns the checksum of the packet in b, whose header says
// the payload is n bytes long, or false if b is too short to hold it.
func checksumField(b []byte, n int) (uint32, bool) {
	off := HeaderSize + padded(n)
	if len(b) < off+ChecksumSize {
		return 0, false
	}
	return binary.BigEndian.Uint32(b[off:]), true
}
