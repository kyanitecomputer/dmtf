// SPDX-License-Identifier: Apache-2.0 OR MIT
// Copyright (c) The Kyanite Authors

package ncsi

import (
	"encoding/binary"
	"fmt"
	"strings"
)

// responseCodeSize is the size of the response and reason codes that start
// every response payload (8.2.4).
const responseCodeSize = 4

// Response is a parsed response packet. Its Data aliases the packet bytes.
type Response struct {
	Header Header
	Code   Code
	Reason Reason
	// Data is the command-specific part of the payload, after the response
	// and reason codes. Delayed responses carry the polling time here
	// (8.2.4.1).
	Data []byte
}

// ParseResponse parses a control packet that must be a response: it checks
// the header, that the packet holds the payload, the padding and the checksum
// field, and the checksum if one was computed. Padding bytes are not
// inspected. The checksum of an OEM response is vendor-defined (8.4.118) and
// is not checked.
//
// It returns [ErrNotResponse] for a command or an AEN and
// [ErrPayloadTooShort] for a payload without the response and reason codes.
func ParseResponse(b []byte) (Response, error) {
	h, err := ParseHeader(b)
	if err != nil {
		return Response{}, err
	}
	if !h.Type.IsResponse() {
		return Response{Header: h}, ErrNotResponse
	}
	n := int(h.Length)
	if n < responseCodeSize {
		return Response{Header: h}, ErrPayloadTooShort
	}
	if h.Type == TypeOEM.Response() {
		if len(b) < HeaderSize+n {
			return Response{Header: h}, ErrShort
		}
	} else if err := verifyChecksum(b, n); err != nil {
		return Response{Header: h}, err
	}
	p := b[HeaderSize : HeaderSize+n]
	return Response{
		Header: h,
		Code:   Code(binary.BigEndian.Uint16(p)),
		Reason: Reason(binary.BigEndian.Uint16(p[2:])),
		Data:   p[responseCodeSize:],
	}, nil
}

// OK reports whether the response says the command completed.
func (r Response) OK() bool { return r.Code == CodeCompleted && r.Reason == ReasonNone }

// Error returns nil for a completed command and a [*ResponseError] otherwise.
func (r Response) Error() error {
	if r.OK() {
		return nil
	}
	return &ResponseError{Type: r.Header.Type.Command(), Code: r.Code, Reason: r.Reason}
}

// ResponseError is a response that does not say the command completed.
type ResponseError struct {
	Type   Type
	Code   Code
	Reason Reason
}

func (e *ResponseError) Error() string {
	return fmt.Sprintf("ncsi: %s: %s: %s", e.Type, e.Code, e.Reason)
}

// VersionID is the data of a Get Version ID response (Table 87).
type VersionID struct {
	// NCSIVersion holds Major, Minor, Update, Alpha1 and Alpha2 as sent:
	// BCD digits where a high nibble of 0xF means a single digit (8.4.44.1).
	NCSIVersion [5]byte
	// FirmwareName is the name as sent, null padded (8.4.44.2).
	FirmwareName [12]byte
	// FirmwareVersion is four hexadecimal-encoded numbers (8.4.44.3).
	FirmwareVersion uint32
	PCIDeviceID     uint16
	PCIVendorID     uint16
	PCISubsystemID  uint16
	PCISubVendorID  uint16
	// ManufacturerID is the IANA enterprise number, 0xFFFFFFFF if unused.
	ManufacturerID uint32
}

const versionIDSize = 36

// ParseVersionID parses the Data of a Get Version ID response.
func ParseVersionID(data []byte) (VersionID, error) {
	if len(data) < versionIDSize {
		return VersionID{}, ErrPayloadTooShort
	}
	var v VersionID
	copy(v.NCSIVersion[:4], data[0:4])
	v.NCSIVersion[4] = data[7]
	copy(v.FirmwareName[:], data[8:20])
	v.FirmwareVersion = binary.BigEndian.Uint32(data[20:])
	v.PCIDeviceID = binary.BigEndian.Uint16(data[24:])
	v.PCIVendorID = binary.BigEndian.Uint16(data[26:])
	v.PCISubsystemID = binary.BigEndian.Uint16(data[28:])
	v.PCISubVendorID = binary.BigEndian.Uint16(data[30:])
	v.ManufacturerID = binary.BigEndian.Uint32(data[32:])
	return v, nil
}

// Name returns the firmware name up to its terminating zero byte.
func (v VersionID) Name() string {
	n := 0
	for n < len(v.FirmwareName) && v.FirmwareName[n] != 0 {
		n++
	}
	return string(v.FirmwareName[:n])
}

// SpecVersion renders the NC-SI version as "1.2.0": BCD digits, a leading
// 0xF nibble dropped, the update number omitted when 0xFF, and the alpha
// characters appended (8.4.44.1).
func (v VersionID) SpecVersion() string {
	digits := func(b byte) string {
		if b>>4 == 0xF {
			return fmt.Sprintf("%x", b&0xF)
		}
		return fmt.Sprintf("%02x", b)
	}
	var s strings.Builder
	s.WriteString(digits(v.NCSIVersion[0]) + "." + digits(v.NCSIVersion[1]))
	if v.NCSIVersion[2] != 0xFF {
		s.WriteString("." + digits(v.NCSIVersion[2]))
	}
	for _, a := range v.NCSIVersion[3:] {
		if a != 0 {
			s.WriteString(string(rune(a)))
		}
	}
	return s.String()
}

// FirmwareString renders the firmware version as dotted hexadecimal bytes,
// keeping leading zeros as 8.4.44.3 asks.
func (v VersionID) FirmwareString() string {
	f := v.FirmwareVersion
	return fmt.Sprintf("%02X.%02X.%02X.%02X", f>>24, f>>16&0xFF, f>>8&0xFF, f&0xFF)
}

// Capabilities flags (Table 90).
const (
	CapHardwareArbitration uint32 = 1 << 0
	CapHostDriverStatus    uint32 = 1 << 1
	CapNCToMCFlowControl   uint32 = 1 << 2
	CapMCToNCFlowControl   uint32 = 1 << 3
	CapAllMulticast        uint32 = 1 << 4
	CapThermalShutdown     uint32 = 1 << 7
	CapDelayedResponse     uint32 = 1 << 8
)

// Capabilities is the data of a Get Capabilities response (Table 89).
type Capabilities struct {
	Flags     uint32
	Broadcast BroadcastFilter
	Multicast MulticastFilter
	// Buffering is the bytes of buffering for packets to the management
	// controller, 0 if unspecified.
	Buffering  uint32
	AEN        AENControl
	VLANFilter uint8
	Mixed      uint8
	MulticastN uint8
	Unicast    uint8
	// VLANModes is the VLAN Mode Support field (Table 91).
	VLANModes uint8
	// Channels is the number of channels of the controller.
	Channels uint8
}

const capabilitiesSize = 28

// ParseCapabilities parses the Data of a Get Capabilities response.
func ParseCapabilities(data []byte) (Capabilities, error) {
	if len(data) < capabilitiesSize {
		return Capabilities{}, ErrPayloadTooShort
	}
	return Capabilities{
		Flags:      binary.BigEndian.Uint32(data[0:]),
		Broadcast:  BroadcastFilter(binary.BigEndian.Uint32(data[4:])),
		Multicast:  MulticastFilter(binary.BigEndian.Uint32(data[8:])),
		Buffering:  binary.BigEndian.Uint32(data[12:]),
		AEN:        AENControl(binary.BigEndian.Uint32(data[16:])),
		VLANFilter: data[20],
		Mixed:      data[21],
		MulticastN: data[22],
		Unicast:    data[23],
		VLANModes:  data[26],
		Channels:   data[27],
	}, nil
}

// MACFilters returns the number of MAC address filters of every kind.
func (c Capabilities) MACFilters() int {
	return int(c.Unicast) + int(c.MulticastN) + int(c.Mixed)
}

// Maximum filter counts of Get Parameters (8.4.46.7, Table 94).
const (
	MaxMACFilters  = 8
	MaxVLANFilters = 15
)

// Configuration flags (Table 97).
const (
	ConfigBroadcastFilter uint32 = 1 << 0
	ConfigChannelEnabled  uint32 = 1 << 1
	ConfigNetworkTX       uint32 = 1 << 2
	ConfigMulticastFilter uint32 = 1 << 3
)

// Parameters is the data of a Get Parameters response (Table 93).
type Parameters struct {
	// MACCount is the number of MAC filters, MACEnabled has bit i set for
	// the enabled filter i+1, and MACs holds the first MACCount addresses.
	MACCount   uint8
	MACEnabled uint8
	MACs       [MaxMACFilters][6]byte

	VLANCount   uint8
	VLANEnabled uint16
	VLANs       [MaxVLANFilters]uint16

	LinkSettings uint32
	Broadcast    BroadcastFilter
	Config       uint32
	VLANMode     VLANMode
	FlowControl  FlowControl
	AEN          AENControl
}

const parametersFixed = 28

// ParseParameters parses the Data of a Get Parameters response. The MAC
// addresses and VLAN tags that the counts announce must be present.
func ParseParameters(data []byte) (Parameters, error) {
	if len(data) < parametersFixed {
		return Parameters{}, ErrPayloadTooShort
	}
	p := Parameters{
		MACCount:     data[0],
		MACEnabled:   data[3],
		VLANCount:    data[4],
		VLANEnabled:  binary.BigEndian.Uint16(data[6:]),
		LinkSettings: binary.BigEndian.Uint32(data[8:]),
		Broadcast:    BroadcastFilter(binary.BigEndian.Uint32(data[12:])),
		Config:       binary.BigEndian.Uint32(data[16:]),
		VLANMode:     VLANMode(data[20]),
		FlowControl:  FlowControl(data[21]),
		AEN:          AENControl(binary.BigEndian.Uint32(data[24:])),
	}
	if p.MACCount > MaxMACFilters || p.VLANCount > MaxVLANFilters {
		return Parameters{}, fmt.Errorf("%w: %d MAC and %d VLAN filters", ErrPayloadTooShort, p.MACCount, p.VLANCount)
	}
	rest := data[parametersFixed:]
	if len(rest) < int(p.MACCount)*6+int(p.VLANCount)*2 {
		return Parameters{}, ErrPayloadTooShort
	}
	for i := range int(p.MACCount) {
		copy(p.MACs[i][:], rest[i*6:])
	}
	rest = rest[int(p.MACCount)*6:]
	for i := range int(p.VLANCount) {
		p.VLANs[i] = binary.BigEndian.Uint16(rest[i*2:])
	}
	return p, nil
}

// LinkStatus is the data of a Get Link Status response (Table 50), and of a
// Link Status Change AEN.
type LinkStatus struct {
	// Status is the Link Status field (Table 51).
	Status uint32
	// Other is the Other Indications field (Table 52).
	Other uint32
	// OEM is the OEM Link Status field (Table 53).
	OEM uint32
}

const linkStatusSize = 12

// Link status bits (Table 51).
const (
	LinkStatusUp            uint32 = 1 << 0
	LinkStatusAutoNegotiate uint32 = 1 << 5
	LinkStatusAutoNegDone   uint32 = 1 << 6
	LinkStatusTXFlowControl uint32 = 1 << 16
	LinkStatusRXFlowControl uint32 = 1 << 17
)

// OtherHostDriverOperational is the host driver status bit of the Other
// Indications field (Table 52).
const OtherHostDriverOperational uint32 = 1 << 0

// ParseLinkStatus parses the Data of a Get Link Status response.
func ParseLinkStatus(data []byte) (LinkStatus, error) {
	if len(data) < linkStatusSize {
		return LinkStatus{}, ErrPayloadTooShort
	}
	return LinkStatus{
		Status: binary.BigEndian.Uint32(data[0:]),
		Other:  binary.BigEndian.Uint32(data[4:]),
		OEM:    binary.BigEndian.Uint32(data[8:]),
	}, nil
}

// Up reports the link flag.
func (l LinkStatus) Up() bool { return l.Status&LinkStatusUp != 0 }

// HostDriver reports whether the NC says that the host driver is running.
func (l LinkStatus) HostDriver() bool { return l.Other&OtherHostDriverOperational != 0 }

// speedDuplex is the Speed and duplex field of Table 51, and the extended
// field of bits 31:24 when it is nonzero.
func (l LinkStatus) speedDuplex() uint8 {
	if ext := uint8(l.Status >> 24); ext != 0 {
		return ext
	}
	if legacy := uint8(l.Status >> 1 & 0xF); legacy != 0xF {
		return legacy
	}
	return 0
}

// Speed returns the link speed in Mbit/s, or 0 when the field says that no
// speed was resolved or it has no value this package knows.
func (l LinkStatus) Speed() int {
	switch l.speedDuplex() {
	case 0x1, 0x2:
		return 10
	case 0x3, 0x4, 0x5:
		return 100
	case 0x6, 0x7, 0x10:
		return 1000
	case 0x8:
		return 10000
	case 0x9:
		return 20000
	case 0xA:
		return 25000
	case 0xB:
		return 40000
	case 0xC:
		return 50000
	case 0xD:
		return 100000
	case 0xE:
		return 2500
	case 0xF:
		return 5000
	case 0x11:
		return 200000
	case 0x12:
		return 400000
	case 0x13:
		return 800000
	}
	return 0
}

// FullDuplex reports whether the link is full duplex. Speeds that have no
// half-duplex form count as full duplex.
func (l LinkStatus) FullDuplex() bool {
	switch l.speedDuplex() {
	case 0x1, 0x3, 0x4, 0x6:
		return false
	}
	return l.speedDuplex() != 0
}

// PackageStatus is the Package Status field of a Get Package Status response
// (Table 110).
type PackageStatus uint32

// Package status bits.
const (
	PackageHWArbitrationActive PackageStatus = 1 << 0
	PackageDelayedResponse     PackageStatus = 1 << 1
)

// ParsePackageStatus parses the Data of a Get Package Status response.
func ParsePackageStatus(data []byte) (PackageStatus, error) {
	if len(data) < 4 {
		return 0, ErrPayloadTooShort
	}
	return PackageStatus(binary.BigEndian.Uint32(data)), nil
}

// Statistics is the data of a Get NC-SI Statistics response (Table 103).
// A counter the NC does not implement reads 0xFFFFFFFF.
type Statistics struct {
	CommandsReceived  uint32
	ControlDropped    uint32
	CommandTypeErrors uint32
	ChecksumErrors    uint32
	ReceivePackets    uint32
	TransmitPackets   uint32
	AENsSent          uint32
}

const ncsiStatisticsSize = 28

// ParseStatistics parses the Data of a Get NC-SI Statistics response.
func ParseStatistics(data []byte) (Statistics, error) {
	if len(data) < ncsiStatisticsSize {
		return Statistics{}, ErrPayloadTooShort
	}
	u := func(i int) uint32 { return binary.BigEndian.Uint32(data[i*4:]) }
	return Statistics{u(0), u(1), u(2), u(3), u(4), u(5), u(6)}, nil
}

// PassthroughStatistics is the data of a Get NC-SI Pass-through Statistics
// response (Table 106). A counter the NC does not implement reads all ones.
type PassthroughStatistics struct {
	TXReceived    uint64
	TXDropped     uint32
	TXStateErrors uint32
	TXUndersized  uint32
	TXOversized   uint32
	RXReceived    uint32
	RXDropped     uint32
	RXStateErrors uint32
	RXUndersized  uint32
	RXOversized   uint32
}

const passthroughStatisticsSize = 8 + 9*4

// ParsePassthroughStatistics parses the Data of a Get NC-SI Pass-through
// Statistics response.
func ParsePassthroughStatistics(data []byte) (PassthroughStatistics, error) {
	if len(data) < passthroughStatisticsSize {
		return PassthroughStatistics{}, ErrPayloadTooShort
	}
	u := func(i int) uint32 { return binary.BigEndian.Uint32(data[8+i*4:]) }
	return PassthroughStatistics{
		TXReceived: binary.BigEndian.Uint64(data),
		TXDropped:  u(0), TXStateErrors: u(1), TXUndersized: u(2), TXOversized: u(3),
		RXReceived: u(4), RXDropped: u(5), RXStateErrors: u(6), RXUndersized: u(7), RXOversized: u(8),
	}, nil
}
