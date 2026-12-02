// SPDX-License-Identifier: Apache-2.0 OR MIT
// Copyright (c) The Kyanite Authors

package mctp

// MessageType identifies the protocol carried in an MCTP message. It is the
// low seven bits of the first byte of the message body (DSP0236 8.2).
//
// Values not listed here are reserved by DSP0239 but are not invalid: an
// endpoint that does not support a type drops the message (DSP0236 8.10).
type MessageType uint8

// Message type codes from DSP0239 1.12.0, Table 1.
const (
	TypeControl    MessageType = 0x00 // MCTP control, DSP0236
	TypePLDM       MessageType = 0x01 // PLDM over MCTP, DSP0241
	TypeNCSI       MessageType = 0x02 // NC-SI control over MCTP, DSP0261
	TypeEthernet   MessageType = 0x03 // Ethernet over MCTP, DSP0261
	TypeNVMeMI     MessageType = 0x04 // NVMe management messages over MCTP, DSP0235
	TypeSPDM       MessageType = 0x05 // SPDM over MCTP, DSP0275
	TypeSecured    MessageType = 0x06 // Secured messages using SPDM over MCTP, DSP0276
	TypeCXLFMAPI   MessageType = 0x07 // CXL Fabric Manager API over MCTP, DSP0234
	TypeCXLCCI     MessageType = 0x08 // CXL Type 3 component command interface over MCTP, DSP0281
	TypePCIeMI     MessageType = 0x09 // PCIe management interface over MCTP, DSP0291
	TypeVendorPCI  MessageType = 0x7E // Vendor defined, PCI vendor ID, DSP0236
	TypeVendorIANA MessageType = 0x7F // Vendor defined, IANA enterprise number, DSP0236
)

// MaxMessageType is the largest value that fits the seven-bit message type
// field.
const MaxMessageType MessageType = 0x7F

// icBit is the integrity check bit in the message type byte.
const icBit = 0x80

// ParseTypeByte splits the first byte of a message body into the message type
// and the IC bit, which is set when the message ends with a message
// type-specific integrity check.
func ParseTypeByte(b byte) (t MessageType, ic bool) {
	return MessageType(b &^ icBit), b&icBit != 0
}

// TypeByte returns the first byte of a message body for message type t and IC
// bit ic. It returns ErrFieldRange if t does not fit seven bits.
func TypeByte(t MessageType, ic bool) (byte, error) {
	if t > MaxMessageType {
		return 0, ErrFieldRange
	}
	b := byte(t)
	if ic {
		b |= icBit
	}
	return b, nil
}

// String returns the name of a message type defined by DSP0239, or its value
// in hexadecimal.
func (t MessageType) String() string {
	switch t {
	case TypeControl:
		return "Control"
	case TypePLDM:
		return "PLDM"
	case TypeNCSI:
		return "NC-SI"
	case TypeEthernet:
		return "Ethernet"
	case TypeNVMeMI:
		return "NVMe-MI"
	case TypeSPDM:
		return "SPDM"
	case TypeSecured:
		return "SecuredMessages"
	case TypeCXLFMAPI:
		return "CXL-FMAPI"
	case TypeCXLCCI:
		return "CXL-CCI"
	case TypePCIeMI:
		return "PCIe-MI"
	case TypeVendorPCI:
		return "VendorPCI"
	case TypeVendorIANA:
		return "VendorIANA"
	}
	const hex = "0123456789abcdef"
	return "MessageType(0x" + string([]byte{hex[t>>4], hex[t&0xF]}) + ")"
}
