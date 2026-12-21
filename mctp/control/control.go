// SPDX-License-Identifier: Apache-2.0 OR MIT
// Copyright (c) The Kyanite Authors

// Package control implements MCTP control messages, message type 0x00 of
// DMTF DSP0236 1.4.0 clauses 12 and 13: the codec for the commands an
// endpoint or a bus owner exchanges, a [Responder] that answers them for an
// [mctp.Endpoint], and a [Requester] that numbers requests and matches their
// responses.
//
// The codec covers the header (12.4, 12.5), completion codes (13.3) and the
// commands Set Endpoint ID, Get Endpoint ID, Get Endpoint UUID, Get MCTP
// Version Support, Get Message Type Support, Get Vendor Defined Message
// Support, Resolve Endpoint ID, the endpoint discovery commands (13.14 to
// 13.16), Get Network ID and Query Endpoint Advanced Capabilities. Bridging,
// EID pools, routing tables, rate limiting and recovery commands are not
// implemented; the Responder answers them with [CodeUnsupportedCommand].
//
// A control message travels in a single packet of at most the baseline
// transmission unit (12.6), so every message body here is at most
// [MaxMessage] bytes and the package never allocates.
package control

import (
	"errors"
	"fmt"
	"strconv"

	"src.kyanite.computer/dmtf/mctp"
)

const (
	// HeaderSize is the size of the control header that starts every
	// control message body: the Rq, D and instance ID byte and the command
	// code.
	HeaderSize = 2

	// MaxMessage is the largest control message body, after the message
	// type byte: control messages fit one baseline packet (DSP0236 12.6).
	MaxMessage = mctp.BaselineTransmissionUnit - 1

	// MaxInstanceID is the largest instance ID.
	MaxInstanceID = 0x1F

	// MaxVersions is the most version entries one Get MCTP Version Support
	// response can carry.
	MaxVersions = (MaxMessage - HeaderSize - 2) / 4

	// MaxMessageTypes is the most message types one Get Message Type
	// Support response can carry.
	MaxMessageTypes = MaxMessage - HeaderSize - 2
)

const (
	flagRequest  = 0x80
	flagDatagram = 0x40
)

// Command is an MCTP control command code (DSP0236 Table 12).
type Command uint8

// Command codes.
const (
	SetEndpointID                     Command = 0x01
	GetEndpointID                     Command = 0x02
	GetEndpointUUID                   Command = 0x03
	GetVersionSupport                 Command = 0x04
	GetMessageTypeSupport             Command = 0x05
	GetVendorDefinedMessageSupport    Command = 0x06
	ResolveEndpointID                 Command = 0x07
	AllocateEndpointIDs               Command = 0x08
	RoutingInformationUpdate          Command = 0x09
	GetRoutingTableEntries            Command = 0x0A
	PrepareForEndpointDiscovery       Command = 0x0B
	EndpointDiscovery                 Command = 0x0C
	DiscoveryNotify                   Command = 0x0D
	GetNetworkID                      Command = 0x0E
	QueryHop                          Command = 0x0F
	ResolveUUID                       Command = 0x10
	QueryRateLimit                    Command = 0x11
	RequestTXRateLimit                Command = 0x12
	UpdateRateLimit                   Command = 0x13
	QuerySupportedInterfaces          Command = 0x14
	QueryEndpointAdvancedCapabilities Command = 0x15
	RequestEIDPool                    Command = 0x1A
	ReleaseEIDPool                    Command = 0x1B
	QuerySupportedRecoveryActions     Command = 0x1C
	RecoveryRequest                   Command = 0x1D
	QueryDeviceType                   Command = 0x1E

	// TransportSpecificFirst is the first of the command codes, up to 0xFF,
	// that transport bindings define for themselves.
	TransportSpecificFirst Command = 0xF0
)

var commandNames = [...]string{
	SetEndpointID:                     "Set Endpoint ID",
	GetEndpointID:                     "Get Endpoint ID",
	GetEndpointUUID:                   "Get Endpoint UUID",
	GetVersionSupport:                 "Get MCTP Version Support",
	GetMessageTypeSupport:             "Get Message Type Support",
	GetVendorDefinedMessageSupport:    "Get Vendor Defined Message Support",
	ResolveEndpointID:                 "Resolve Endpoint ID",
	AllocateEndpointIDs:               "Allocate Endpoint IDs",
	RoutingInformationUpdate:          "Routing Information Update",
	GetRoutingTableEntries:            "Get Routing Table Entries",
	PrepareForEndpointDiscovery:       "Prepare for Endpoint Discovery",
	EndpointDiscovery:                 "Endpoint Discovery",
	DiscoveryNotify:                   "Discovery Notify",
	GetNetworkID:                      "Get Network ID",
	QueryHop:                          "Query Hop",
	ResolveUUID:                       "Resolve UUID",
	QueryRateLimit:                    "Query Rate Limit",
	RequestTXRateLimit:                "Request TX Rate Limit",
	UpdateRateLimit:                   "Update Rate Limit",
	QuerySupportedInterfaces:          "Query Supported Interfaces",
	QueryEndpointAdvancedCapabilities: "Query Endpoint Advanced Capabilities",
	RequestEIDPool:                    "Request EID Pool",
	ReleaseEIDPool:                    "Release EID Pool",
	QuerySupportedRecoveryActions:     "Query Supported Recovery Actions",
	RecoveryRequest:                   "Recovery Request",
	QueryDeviceType:                   "Query MCTP Device Type",
}

// String returns the command's name in DSP0236 Table 12, or its code.
func (c Command) String() string {
	if int(c) < len(commandNames) && commandNames[c] != "" {
		return commandNames[c]
	}
	if c >= TransportSpecificFirst {
		return fmt.Sprintf("transport specific 0x%02x", uint8(c))
	}
	return fmt.Sprintf("command 0x%02x", uint8(c))
}

// CompletionCode is the result a response reports (DSP0236 Table 13).
type CompletionCode uint8

// Completion codes. Codes from 0x80 are defined per command.
const (
	CodeSuccess            CompletionCode = 0x00
	CodeError              CompletionCode = 0x01
	CodeInvalidData        CompletionCode = 0x02
	CodeInvalidLength      CompletionCode = 0x03
	CodeNotReady           CompletionCode = 0x04
	CodeUnsupportedCommand CompletionCode = 0x05
	CodeDelayedResponse    CompletionCode = 0x06

	// CodeMessageTypeNotSupported is returned by Get MCTP Version Support
	// for a message type the endpoint does not support.
	CodeMessageTypeNotSupported CompletionCode = 0x80
)

// String returns the completion code's name in DSP0236 Table 13.
func (c CompletionCode) String() string {
	switch c {
	case CodeSuccess:
		return "SUCCESS"
	case CodeError:
		return "ERROR"
	case CodeInvalidData:
		return "ERROR_INVALID_DATA"
	case CodeInvalidLength:
		return "ERROR_INVALID_LENGTH"
	case CodeNotReady:
		return "ERROR_NOT_READY"
	case CodeUnsupportedCommand:
		return "ERROR_UNSUPPORTED_CMD"
	case CodeDelayedResponse:
		return "DELAYED_RESPONSE"
	}
	return fmt.Sprintf("completion code 0x%02x", uint8(c))
}

var (
	// ErrShort is returned for a message too short for its header or for
	// the fields of its command.
	ErrShort = errors.New("control: message too short")

	// ErrLength is returned for data whose length does not match its
	// command.
	ErrLength = errors.New("control: data length does not match the command")

	// ErrTooLong is returned when a message would exceed MaxMessage.
	ErrTooLong = errors.New("control: message longer than one baseline packet")

	// ErrInstanceID is returned for an instance ID above MaxInstanceID.
	ErrInstanceID = errors.New("control: instance ID out of range")

	// ErrNotControl is returned for a message that is not an MCTP control
	// message, or that has the integrity check bit set, which control
	// messages never do (DSP0236 12.4.2).
	ErrNotControl = errors.New("control: not a control message")

	// ErrFlags is returned for a combination of the tag owner, Rq and D
	// bits that DSP0236 Table 11 does not allow; such messages are
	// discarded.
	ErrFlags = errors.New("control: tag owner, Rq and D bits not allowed together")

	// ErrNotResponse is returned when a response was expected.
	ErrNotResponse = errors.New("control: not a response")

	// ErrMismatch is returned for a response that does not belong to the
	// pending request: another command, instance ID, tag or sender.
	ErrMismatch = errors.New("control: response does not match the request")

	// ErrInvalidField is returned for a field value the command does not
	// allow, such as a null EID to assign.
	ErrInvalidField = errors.New("control: invalid field value")
)

// CompletionError is returned for a response whose completion code is not
// [CodeSuccess].
type CompletionError struct {
	Command Command
	Code    CompletionCode
}

func (e *CompletionError) Error() string {
	return fmt.Sprintf("control: %v: %v", e.Command, e.Code)
}

// Header is the control header at the start of every control message body
// (DSP0236 Figure 23).
type Header struct {
	// Request is the Rq bit: set for requests and datagrams, clear for
	// responses.
	Request bool

	// Datagram is the D bit: set for requests that expect no response.
	Datagram bool

	// InstanceID tells new requests from retries and matches a response to
	// its request.
	InstanceID uint8

	Command Command
}

// ParseHeader decodes the header at the start of b. Reserved bits are
// ignored.
func ParseHeader(b []byte) (Header, error) {
	if len(b) < HeaderSize {
		return Header{}, ErrShort
	}
	return Header{
		Request:    b[0]&flagRequest != 0,
		Datagram:   b[0]&flagDatagram != 0,
		InstanceID: b[0] & MaxInstanceID,
		Command:    Command(b[1]),
	}, nil
}

// Append appends the encoded header to dst.
func (h Header) Append(dst []byte) ([]byte, error) {
	if h.InstanceID > MaxInstanceID {
		return dst, ErrInstanceID
	}
	b := h.InstanceID
	if h.Request {
		b |= flagRequest
	}
	if h.Datagram {
		b |= flagDatagram
	}
	return append(dst, b, byte(h.Command)), nil
}

// Version is a specification version in the encoding of DSP0236 13.7.2:
// BCD major, minor and update bytes and an alpha character, from the most
// significant byte down.
type Version uint32

// NoUpdate passed as the update number makes a version without one, such as
// 1.4, which matches every update of that minor version.
const NoUpdate = -1

// NewVersion encodes a version. Major and minor must be 0 to 99, update 0 to
// 99 or NoUpdate, and alpha 0 for none or a letter.
func NewVersion(major, minor, update int, alpha byte) (Version, error) {
	ma, ok1 := bcd(major)
	mi, ok2 := bcd(minor)
	up, ok3 := byte(0xFF), true
	if update != NoUpdate {
		up, ok3 = bcd(update)
	}
	isLetter := alpha >= 'a' && alpha <= 'z' || alpha >= 'A' && alpha <= 'Z'
	if !ok1 || !ok2 || !ok3 || alpha != 0 && !isLetter {
		return 0, ErrInvalidField
	}
	return Version(uint32(ma)<<24 | uint32(mi)<<16 | uint32(up)<<8 | uint32(alpha)), nil
}

// bcd encodes 0 to 99 as two BCD digits, with 0xF as the upper digit of a
// single-digit number.
func bcd(n int) (byte, bool) {
	switch {
	case n >= 0 && n < 10:
		return 0xF0 | byte(n), true
	case n >= 10 && n < 100:
		return byte(n/10)<<4 | byte(n%10), true
	}
	return 0, false
}

// unbcd decodes a byte encoded by bcd.
func unbcd(b byte) (int, bool) {
	hi, lo := b>>4, b&0x0F
	if lo > 9 || hi > 9 && hi != 0xF {
		return 0, false
	}
	if hi == 0xF {
		return int(lo), true
	}
	return int(hi)*10 + int(lo), true
}

// Parts decodes v. ok is false if a field is not valid BCD.
func (v Version) Parts() (major, minor, update int, alpha byte, ok bool) {
	major, ok1 := unbcd(byte(v >> 24))
	minor, ok2 := unbcd(byte(v >> 16))
	update, ok3 := NoUpdate, true
	if u := byte(v >> 8); u != 0xFF {
		update, ok3 = unbcd(u)
	}
	return major, minor, update, byte(v), ok1 && ok2 && ok3
}

// String formats v as in DSP0236 13.7.2, such as "1.4.0" or "1.0a", or as
// hexadecimal if it is not valid BCD.
func (v Version) String() string {
	major, minor, update, alpha, ok := v.Parts()
	if !ok {
		return fmt.Sprintf("0x%08x", uint32(v))
	}
	b := strconv.AppendInt(nil, int64(major), 10)
	b = append(b, '.')
	b = strconv.AppendInt(b, int64(minor), 10)
	if update != NoUpdate {
		b = append(b, '.')
		b = strconv.AppendInt(b, int64(update), 10)
	}
	if alpha != 0 {
		b = append(b, alpha)
	}
	return string(b)
}

// baseVersions are the base specification and control protocol versions an
// implementation of DSP0236 1.4.0 reports (13.7.3, 13.7.4): compatibility
// with 1.0 to 1.3 and 1.4.0 itself.
var baseVersions = [...]Version{0xF1F0FF00, 0xF1F1FF00, 0xF1F2FF00, 0xF1F3FF00, 0xF1F4F000}

// UUID is a 16-byte universally unique identifier in RFC 4122 byte order, as
// returned by Get Endpoint UUID and Get Network ID.
type UUID [16]byte

// String formats u in the canonical 8-4-4-4-12 hexadecimal form.
func (u UUID) String() string {
	const hex = "0123456789abcdef"
	var b [36]byte
	j := 0
	for i, v := range u {
		if i == 4 || i == 6 || i == 8 || i == 10 {
			b[j] = '-'
			j++
		}
		b[j], b[j+1] = hex[v>>4], hex[v&0x0F]
		j += 2
	}
	return string(b[:])
}
