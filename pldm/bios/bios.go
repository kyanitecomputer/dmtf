// SPDX-License-Identifier: Apache-2.0 OR MIT
// Copyright (c) The Kyanite Authors

// Package bios implements the date and time commands of PLDM for BIOS control
// and configuration, PLDM type 3, DMTF DSP0247 1.0.0: GetDateTime and
// SetDateTime. The BIOS tables and attributes are not implemented.
//
// DSP0247 makes GetBIOSTable, SetBIOSTable and
// AcceptBIOSAttributesPendingValues mandatory for the type, so a terminus with
// only these two commands does not comply with it. GetPLDMCommands tells a
// requester which commands there are.
//
// Dates and times are in UTC. DSP0247 does not name a time zone, so this is a
// convention that both sides have to follow: a BIOS that keeps local time has
// to convert it.
//
// The functions work on message payloads, the bytes after the header that
// [pldm.Message.Payload] returns. A GetDateTime request has no payload, and
// the response to SetDateTime is only a completion code.
package bios

import (
	"encoding/binary"
	"errors"
	"time"

	"src.kyanite.computer/dmtf/pldm"
)

// Version is the version a terminus reports for [pldm.TypeBIOS] when it
// follows DSP0247 1.0.0 (8.16).
const Version pldm.Version = 0xF1F0F000

// Command codes (DSP0247 clause 8, Table 31).
const (
	CmdGetDateTime = 0x0C
	CmdSetDateTime = 0x0D
)

// NoDateTimeInfoAvailable answers a GetDateTime request when the terminus does
// not know the time (Table 44).
const NoDateTimeInfoAvailable pldm.CompletionCode = 0x8A

// Payload sizes. The size of the response is that of a successful one and
// includes the completion code.
const (
	SetDateTimeRequestSize  = 7
	GetDateTimeResponseSize = 1 + SetDateTimeRequestSize
)

var (
	// ErrLength is returned for a payload that is not as long as its format
	// says. A responder answers it with [pldm.ErrorInvalidLength].
	ErrLength = errors.New("pldm/bios: wrong payload length")

	// ErrDateTime is returned for a date and time that does not exist or is
	// not in BCD. A responder answers it with [pldm.ErrorInvalidData].
	ErrDateTime = errors.New("pldm/bios: invalid date or time")

	// ErrConfig is returned by Responder.Init for an invalid configuration.
	ErrConfig = errors.New("pldm/bios: invalid configuration")
)

// DateTime is a date and time to the second, in UTC by the convention of this
// package.
type DateTime struct {
	Year   uint16 // 0 to 9999
	Month  uint8  // 1 to 12
	Day    uint8  // 1 to 31
	Hour   uint8  // 0 to 23
	Minute uint8  // 0 to 59
	Second uint8  // 0 to 59
}

// FromTime returns the date and time that t shows in its location, without the
// fraction of a second. Pass t.UTC() for a message. The year is only right if it is within the range of
// [DateTime].
func FromTime(t time.Time) DateTime {
	year, month, day := t.Date()
	hour, minute, second := t.Clock()
	return DateTime{
		Year: uint16(year), Month: uint8(month), Day: uint8(day),
		Hour: uint8(hour), Minute: uint8(minute), Second: uint8(second),
	}
}

// Time returns the time at which clocks in loc show d. For a DateTime from a
// message loc is [time.UTC].
func (d DateTime) Time(loc *time.Location) time.Time {
	return time.Date(int(d.Year), time.Month(d.Month), int(d.Day),
		int(d.Hour), int(d.Minute), int(d.Second), 0, loc)
}

// Validate returns ErrDateTime if a field is out of range or the month does
// not have the day.
func (d DateTime) Validate() error {
	if d.Year > 9999 || FromTime(d.Time(time.UTC)) != d {
		return ErrDateTime
	}
	return nil
}

func (d DateTime) put(b []byte) {
	b[0] = toBCD(d.Second)
	b[1] = toBCD(d.Minute)
	b[2] = toBCD(d.Hour)
	b[3] = toBCD(d.Day)
	b[4] = toBCD(d.Month)
	year := uint16(toBCD(uint8(d.Year/100)))<<8 | uint16(toBCD(uint8(d.Year%100)))
	binary.LittleEndian.PutUint16(b[5:], year)
}

func parseDateTime(b []byte) (DateTime, error) {
	var v [SetDateTimeRequestSize]uint8
	for i := range v {
		if b[i]>>4 > 9 || b[i]&0x0F > 9 {
			return DateTime{}, ErrDateTime
		}
		v[i] = b[i]>>4*10 + b[i]&0x0F
	}
	d := DateTime{
		Year: uint16(v[6])*100 + uint16(v[5]), Month: v[4], Day: v[3],
		Hour: v[2], Minute: v[1], Second: v[0],
	}
	if err := d.Validate(); err != nil {
		return DateTime{}, err
	}
	return d, nil
}

// toBCD returns the BCD form of v, which is below 100.
func toBCD(v uint8) uint8 { return v/10<<4 | v%10 }

// SetDateTimeRequest is the payload of a SetDateTime request (Table 45).
type SetDateTimeRequest struct {
	DateTime DateTime
}

// Encode writes the payload to dst and returns its size. It returns
// ErrDateTime for an invalid date or time and [pldm.ErrShortBuffer] if dst is
// too small.
func (r SetDateTimeRequest) Encode(dst []byte) (int, error) {
	if err := r.DateTime.Validate(); err != nil {
		return 0, err
	}
	if len(dst) < SetDateTimeRequestSize {
		return 0, pldm.ErrShortBuffer
	}
	r.DateTime.put(dst)
	return SetDateTimeRequestSize, nil
}

// ParseSetDateTimeRequest reads the payload of a SetDateTime request. It
// returns ErrLength for a payload of the wrong size and ErrDateTime for an
// invalid date or time.
func ParseSetDateTimeRequest(b []byte) (SetDateTimeRequest, error) {
	if len(b) != SetDateTimeRequestSize {
		return SetDateTimeRequest{}, ErrLength
	}
	d, err := parseDateTime(b)
	return SetDateTimeRequest{DateTime: d}, err
}

// GetDateTimeResponse is the payload of a GetDateTime response (Table 44).
// With a completion code other than [pldm.Success] there is no date and time.
type GetDateTimeResponse struct {
	CompletionCode pldm.CompletionCode
	DateTime       DateTime
}

// Encode writes the payload to dst and returns its size. It returns
// ErrDateTime for an invalid date or time and [pldm.ErrShortBuffer] if dst is
// too small.
func (r GetDateTimeResponse) Encode(dst []byte) (int, error) {
	size := 1
	if r.CompletionCode == pldm.Success {
		if err := r.DateTime.Validate(); err != nil {
			return 0, err
		}
		size = GetDateTimeResponseSize
	}
	if len(dst) < size {
		return 0, pldm.ErrShortBuffer
	}
	dst[0] = byte(r.CompletionCode)
	if r.CompletionCode == pldm.Success {
		r.DateTime.put(dst[1:])
	}
	return size, nil
}

// ParseGetDateTimeResponse reads the payload of a GetDateTime response. It
// returns ErrLength for a payload of the wrong size and ErrDateTime for an
// invalid date or time.
func ParseGetDateTimeResponse(b []byte) (GetDateTimeResponse, error) {
	if len(b) == 0 {
		return GetDateTimeResponse{}, ErrLength
	}
	if cc := pldm.CompletionCode(b[0]); cc != pldm.Success {
		return GetDateTimeResponse{CompletionCode: cc}, nil
	}
	if len(b) != GetDateTimeResponseSize {
		return GetDateTimeResponse{}, ErrLength
	}
	d, err := parseDateTime(b[1:])
	return GetDateTimeResponse{DateTime: d}, err
}

// ResponderConfig configures a [Responder].
type ResponderConfig struct {
	// Get returns the present date and time, or false if the terminus does not
	// know it. It is required.
	Get func() (DateTime, bool)

	// Set takes the date and time that a peer sent, which is valid, and
	// returns the completion code. If nil, SetDateTime is unsupported.
	Set func(pldm.Peer, DateTime) pldm.CompletionCode
}

// Responder answers GetDateTime and SetDateTime. It is a [pldm.Handler] for
// [pldm.TypeBIOS]. The clock belongs to the application, which decides whether
// a peer may set it.
type Responder struct {
	cfg ResponderConfig
}

var _ pldm.Handler = (*Responder)(nil)

// Init configures r. It returns ErrConfig without a Get function: DSP0247
// allows SetDateTime only together with GetDateTime.
func (r *Responder) Init(c ResponderConfig) error {
	if c.Get == nil {
		return ErrConfig
	}
	*r = Responder{cfg: c}
	return nil
}

// HandlePLDM answers one request. It implements [pldm.Handler].
func (r *Responder) HandlePLDM(from pldm.Peer, req pldm.Message, payload []byte) int {
	if req.Datagram() {
		return 0 // neither command is a notification
	}
	switch {
	case req.Command() == CmdGetDateTime:
		n, err := r.get(req.Payload()).Encode(payload)
		if err == nil {
			return n
		}
		payload[0] = byte(pldm.Error)
	case req.Command() == CmdSetDateTime && r.cfg.Set != nil:
		payload[0] = byte(r.set(from, req.Payload()))
	default:
		payload[0] = byte(pldm.ErrorUnsupportedCommand)
	}
	return 1
}

func (r *Responder) get(b []byte) GetDateTimeResponse {
	if len(b) != 0 {
		return GetDateTimeResponse{CompletionCode: pldm.ErrorInvalidLength}
	}
	d, ok := r.cfg.Get()
	if !ok {
		return GetDateTimeResponse{CompletionCode: NoDateTimeInfoAvailable}
	}
	return GetDateTimeResponse{DateTime: d}
}

func (r *Responder) set(from pldm.Peer, b []byte) pldm.CompletionCode {
	req, err := ParseSetDateTimeRequest(b)
	switch {
	case errors.Is(err, ErrLength):
		return pldm.ErrorInvalidLength
	case err != nil:
		return pldm.ErrorInvalidData
	}
	return r.cfg.Set(from, req.DateTime)
}
