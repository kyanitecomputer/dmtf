// SPDX-License-Identifier: Apache-2.0 OR MIT
// Copyright (c) The Kyanite Authors

package pldm

// Message header layout (DSP0240 8.1, Figure 1):
//
//	byte 0: [7] Rq, [6] D, [5] reserved, [4:0] instance ID
//	byte 1: [7:6] header version, [5:0] PLDM type
//	byte 2: command code
const (
	offInstance = 0
	offType     = 1
	offCommand  = 2

	flagRequest  = 0x80
	flagDatagram = 0x40
	instanceMask = 0x1F
	versionShift = 6
	typeMask     = 0x3F
)

// Message is a read-only view of one PLDM message: the header followed by the
// payload.
//
// A Message borrows the slice it was created from. The caller keeps the bytes
// alive and unchanged while the Message and any slice taken from it are in
// use. Construct a Message with [NewMessage]; the zero value is not valid.
//
// NewMessage only checks that the header is present, so the header accessors
// are safe on any Message it returns. Call [Message.Validate] before acting on
// the message.
type Message struct {
	b []byte
}

// NewMessage returns a view of the message in b. It returns ErrShortMessage if
// b is shorter than the header.
func NewMessage(b []byte) (Message, error) {
	if len(b) < HeaderSize {
		return Message{}, ErrShortMessage
	}
	return Message{b: b}, nil
}

// Validate checks the message against the drop rules of DSP0240 8.3 that need
// no terminus state:
//
//   - the header version is [HeaderVersion] (ErrHeaderVersion);
//   - the D bit is not set without the Rq bit (ErrReservedKind);
//   - a response has a completion code (ErrShortMessage).
//
// A message that fails is dropped without a response. The reserved header bit
// is ignored. Whether the type and command are supported, and whether a
// response matches a request, depends on the terminus; see [Message.Answers].
func (m Message) Validate() error {
	if m.Version() != HeaderVersion {
		return ErrHeaderVersion
	}
	if m.Datagram() && !m.Request() {
		return ErrReservedKind
	}
	if !m.Request() && len(m.b) == HeaderSize {
		return ErrShortMessage
	}
	return nil
}

// Bytes returns the message bytes the view was created from.
func (m Message) Bytes() []byte { return m.b }

// Request reports whether the Rq bit is set, as in requests and datagrams.
func (m Message) Request() bool { return m.b[offInstance]&flagRequest != 0 }

// Datagram reports whether the D bit is set: a request or notification that
// gets no response.
func (m Message) Datagram() bool { return m.b[offInstance]&flagDatagram != 0 }

// InstanceID returns the instance ID, 0 to [MaxInstanceID].
func (m Message) InstanceID() uint8 { return m.b[offInstance] & instanceMask }

// Version returns the header version field.
func (m Message) Version() uint8 { return m.b[offType] >> versionShift }

// Type returns the PLDM type.
func (m Message) Type() Type { return Type(m.b[offType] & typeMask) }

// Command returns the command code. Its meaning depends on the PLDM type.
func (m Message) Command() uint8 { return m.b[offCommand] }

// Payload returns everything after the header. In a response it begins with
// the completion code. The returned slice aliases the message bytes.
func (m Message) Payload() []byte { return m.b[HeaderSize:] }

// CompletionCode returns the completion code of a response. It returns
// ErrNotResponse for a request and ErrShortMessage if the payload is empty.
func (m Message) CompletionCode() (CompletionCode, error) {
	if m.Request() {
		return 0, ErrNotResponse
	}
	if len(m.b) == HeaderSize {
		return 0, ErrShortMessage
	}
	return CompletionCode(m.b[HeaderSize]), nil
}

// Answers reports whether the message is the response to the request with
// header req: same instance ID, type and command (DSP0240 8.4.2). The caller
// checks that it came from the terminus the request was sent to.
func (m Message) Answers(req Header) bool {
	return req.Request && !req.Datagram && m.Header() == req.Response()
}

// Header returns the header fields.
func (m Message) Header() Header {
	return Header{
		Request:    m.Request(),
		Datagram:   m.Datagram(),
		InstanceID: m.InstanceID(),
		Type:       m.Type(),
		Command:    m.Command(),
	}
}

// Header holds the fields of a PLDM message header. The header version is
// always [HeaderVersion] and is not stored.
type Header struct {
	Request    bool  // Rq bit: request or datagram, not a response
	Datagram   bool  // D bit: no response expected; only with Request
	InstanceID uint8 // 0 to MaxInstanceID
	Type       Type  // 0 to MaxType
	Command    uint8
}

// Validate checks that the instance ID and type fit their fields
// (ErrFieldRange) and that Datagram is only set with Request
// (ErrReservedKind).
func (h Header) Validate() error {
	if h.InstanceID > MaxInstanceID || h.Type > MaxType {
		return ErrFieldRange
	}
	if h.Datagram && !h.Request {
		return ErrReservedKind
	}
	return nil
}

// Response returns the header of the response to a request with header h. A
// datagram gets no response, so h is not one.
func (h Header) Response() Header {
	h.Request = false
	h.Datagram = false
	return h
}

// Encode writes the header to the first [HeaderSize] bytes of dst and returns
// HeaderSize. The reserved bit is written as zero. Nothing is written if dst
// is too small (ErrShortBuffer) or the header is invalid (see
// [Header.Validate]).
func (h Header) Encode(dst []byte) (int, error) {
	if len(dst) < HeaderSize {
		return 0, ErrShortBuffer
	}
	if err := h.Validate(); err != nil {
		return 0, err
	}
	first := h.InstanceID
	if h.Request {
		first |= flagRequest
	}
	if h.Datagram {
		first |= flagDatagram
	}
	dst[offInstance] = first
	dst[offType] = HeaderVersion<<versionShift | uint8(h.Type)
	dst[offCommand] = h.Command
	return HeaderSize, nil
}
