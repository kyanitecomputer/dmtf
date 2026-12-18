// SPDX-License-Identifier: Apache-2.0 OR MIT
// Copyright (c) The Kyanite Authors

package ncsi

import (
	"encoding/binary"
	"fmt"
)

// AENType is the AEN type of an AEN packet (8.2.6, Table 18).
type AENType uint8

// AEN types defined by DSP0222 (8.5).
const (
	AENTypeLinkStatusChange AENType = 0x00
	AENTypeConfigRequired   AENType = 0x01
	AENTypeHostDriverStatus AENType = 0x02
	AENTypeDelayedReady     AENType = 0x03
)

func (t AENType) String() string {
	switch t {
	case AENTypeLinkStatusChange:
		return "link status change"
	case AENTypeConfigRequired:
		return "configuration required"
	case AENTypeHostDriverStatus:
		return "host network controller driver status change"
	case AENTypeDelayedReady:
		return "delayed response ready"
	}
	switch {
	case t >= 0x80:
		return fmt.Sprintf("OEM AEN %#02x", uint8(t))
	case t >= 0x70:
		return fmt.Sprintf("transport AEN %#02x", uint8(t))
	}
	return fmt.Sprintf("AEN %#02x", uint8(t))
}

// AEN is a parsed AEN packet. Its Data aliases the packet bytes.
type AEN struct {
	Header Header
	Type   AENType
	// Data is the AEN-specific part of the payload, after the AEN type.
	Data []byte
}

// aenTypeSize is the reserved bytes and the AEN type that start the payload
// of every AEN (Table 17).
const aenTypeSize = 4

// ParseAEN parses a control packet that must be an AEN. The checks are those
// of [ParseResponse]; it returns [ErrNotAEN] for another type. The IID is
// not required to be zero: a controller that sets it breaks 8.2.6 but is not
// worth dropping its notifications for.
func ParseAEN(b []byte) (AEN, error) {
	h, err := ParseHeader(b)
	if err != nil {
		return AEN{}, err
	}
	if h.Type != TypeAEN {
		return AEN{Header: h}, ErrNotAEN
	}
	n := int(h.Length)
	if n < aenTypeSize {
		return AEN{Header: h}, ErrPayloadTooShort
	}
	if err := verifyChecksum(b, n); err != nil {
		return AEN{Header: h}, err
	}
	p := b[HeaderSize : HeaderSize+n]
	return AEN{Header: h, Type: AENType(p[3]), Data: p[aenTypeSize:]}, nil
}

// LinkStatus returns the link status of a Link Status Change AEN (Table
// 263).
func (a AEN) LinkStatus() (LinkStatus, error) {
	if a.Type != AENTypeLinkStatusChange {
		return LinkStatus{}, fmt.Errorf("ncsi: %s is not a link status change", a.Type)
	}
	if len(a.Data) < 8 {
		return LinkStatus{}, ErrPayloadTooShort
	}
	return LinkStatus{
		Status: binary.BigEndian.Uint32(a.Data),
		OEM:    binary.BigEndian.Uint32(a.Data[4:]),
	}, nil
}

// HostDriverOperational returns the host driver status of a Host Network
// Controller Driver Status Change AEN (Tables 265 and 266).
func (a AEN) HostDriverOperational() (bool, error) {
	if a.Type != AENTypeHostDriverStatus {
		return false, fmt.Errorf("ncsi: %s is not a host driver status change", a.Type)
	}
	if len(a.Data) < 4 {
		return false, ErrPayloadTooShort
	}
	return binary.BigEndian.Uint32(a.Data)&1 != 0, nil
}
