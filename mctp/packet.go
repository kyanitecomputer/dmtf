// SPDX-License-Identifier: Apache-2.0 OR MIT
// Copyright (c) The Kyanite Authors

package mctp

// Transport header layout (DSP0236 8.2, Table 1), as used by the SMBus/I2C,
// I3C and PCIe VDM bindings:
//
//	byte 0: [7:4] reserved, [3:0] header version
//	byte 1: destination EID
//	byte 2: source EID
//	byte 3: [7] SOM, [6] EOM, [5:4] packet sequence, [3] TO, [2:0] tag
const (
	offVersion = 0
	offDest    = 1
	offSource  = 2
	offFlags   = 3

	versionMask = 0x0F
	flagSOM     = 0x80
	flagEOM     = 0x40
	seqShift    = 4
	flagTO      = 0x08
	tagMask     = 0x07
)

// Packet is a read-only view of one MCTP packet: the transport header
// followed by the packet payload, without any medium-specific framing.
//
// A Packet borrows the slice it was created from. The caller keeps the bytes
// alive and unchanged while the Packet and any slice returned by Payload are
// in use. Construct a Packet with [NewPacket]; the zero value is not valid.
//
// NewPacket only checks that the header is present, so the header accessors
// are safe on any Packet it returns. Call [Packet.Validate] before acting on
// the packet.
type Packet struct {
	b []byte
}

// NewPacket returns a view of the packet in b. It returns ErrShortPacket if b
// is shorter than the transport header.
func NewPacket(b []byte) (Packet, error) {
	if len(b) < HeaderSize {
		return Packet{}, ErrShortPacket
	}
	return Packet{b: b}, nil
}

// Validate checks the packet against the rules of DSP0236 that need no
// endpoint state:
//
//   - the header version is [HeaderVersion] (ErrHeaderVersion);
//   - the source EID is the null EID or a unicast EID, and the destination
//     EID is null, unicast or broadcast (ErrInvalidEID);
//   - the payload is not empty (ErrEmptyPayload). A start-of-message packet
//     always carries at least the message type byte.
//
// The reserved bits of the first header byte are ignored, as DSP0236 5.3
// requires. Transmission unit size, sequence numbers, tags and whether the
// destination is this endpoint depend on endpoint state and are checked
// during message assembly.
func (p Packet) Validate() error {
	if p.Version() != HeaderVersion {
		return ErrHeaderVersion
	}
	if !p.Source().validSource() || !p.Destination().validDestination() {
		return ErrInvalidEID
	}
	if len(p.b) == HeaderSize {
		return ErrEmptyPayload
	}
	return nil
}

// Bytes returns the packet bytes the view was created from.
func (p Packet) Bytes() []byte { return p.b }

// Version returns the header version field.
func (p Packet) Version() uint8 { return p.b[offVersion] & versionMask }

// Destination returns the destination EID.
func (p Packet) Destination() EID { return EID(p.b[offDest]) }

// Source returns the source EID.
func (p Packet) Source() EID { return EID(p.b[offSource]) }

// SOM reports whether the packet is the first packet of a message.
func (p Packet) SOM() bool { return p.b[offFlags]&flagSOM != 0 }

// EOM reports whether the packet is the last packet of a message.
func (p Packet) EOM() bool { return p.b[offFlags]&flagEOM != 0 }

// Sequence returns the packet sequence number, 0 to [MaxSequence].
func (p Packet) Sequence() uint8 { return (p.b[offFlags] >> seqShift) & MaxSequence }

// TagOwner reports whether the TO bit is set, meaning the source of the
// message originated the message tag.
func (p Packet) TagOwner() bool { return p.b[offFlags]&flagTO != 0 }

// Tag returns the message tag, 0 to [MaxTag].
func (p Packet) Tag() uint8 { return p.b[offFlags] & tagMask }

// Payload returns the packet payload: everything after the transport header.
// In a start-of-message packet it begins with the message type byte. The
// returned slice aliases the packet bytes.
func (p Packet) Payload() []byte { return p.b[HeaderSize:] }

// MessageType returns the message type and IC bit carried in the first
// payload byte. It returns ErrNotStartOfMessage if the packet does not start
// a message, since only the first packet of a message carries the type, and
// ErrEmptyPayload if there is no payload.
func (p Packet) MessageType() (t MessageType, ic bool, err error) {
	if !p.SOM() {
		return 0, false, ErrNotStartOfMessage
	}
	if len(p.b) == HeaderSize {
		return 0, false, ErrEmptyPayload
	}
	t, ic = ParseTypeByte(p.b[HeaderSize])
	return t, ic, nil
}

// Header returns the transport header fields.
func (p Packet) Header() Header {
	return Header{
		Destination: p.Destination(),
		Source:      p.Source(),
		SOM:         p.SOM(),
		EOM:         p.EOM(),
		Sequence:    p.Sequence(),
		TagOwner:    p.TagOwner(),
		Tag:         p.Tag(),
	}
}

// Header holds the fields of an MCTP transport header. The header version is
// always [HeaderVersion] and is not stored.
type Header struct {
	Destination EID
	Source      EID
	SOM         bool
	EOM         bool
	Sequence    uint8 // 0 to MaxSequence
	TagOwner    bool
	Tag         uint8 // 0 to MaxTag
}

// Validate checks that the sequence number and tag fit their fields
// (ErrFieldRange) and that the EIDs are allowed in their positions
// (ErrInvalidEID), using the same EID rules as [Packet.Validate].
func (h Header) Validate() error {
	if h.Sequence > MaxSequence || h.Tag > MaxTag {
		return ErrFieldRange
	}
	if !h.Source.validSource() || !h.Destination.validDestination() {
		return ErrInvalidEID
	}
	return nil
}

// Encode writes the header to the first [HeaderSize] bytes of dst and returns
// HeaderSize. Reserved bits are written as zero. Nothing is written if dst is
// too small (ErrShortBuffer) or the header is invalid (see [Header.Validate]).
func (h Header) Encode(dst []byte) (int, error) {
	if len(dst) < HeaderSize {
		return 0, ErrShortBuffer
	}
	if err := h.Validate(); err != nil {
		return 0, err
	}
	flags := h.Sequence<<seqShift | h.Tag
	if h.SOM {
		flags |= flagSOM
	}
	if h.EOM {
		flags |= flagEOM
	}
	if h.TagOwner {
		flags |= flagTO
	}
	dst[offVersion] = HeaderVersion
	dst[offDest] = byte(h.Destination)
	dst[offSource] = byte(h.Source)
	dst[offFlags] = flags
	return HeaderSize, nil
}
