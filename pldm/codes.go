// SPDX-License-Identifier: Apache-2.0 OR MIT
// Copyright (c) The Kyanite Authors

package pldm

import "fmt"

// Type is a PLDM type: the group of commands a message belongs to.
type Type uint8

// PLDM type codes from DSP0245 1.4.0, Table 1. The values between
// TypeFileTransfer and TypeOEM are reserved.
const (
	TypeBase           Type = 0x00 // Messaging control and discovery, DSP0240
	TypeSMBIOS         Type = 0x01 // SMBIOS data transfer, DSP0246
	TypePlatform       Type = 0x02 // Platform monitoring and control, DSP0248
	TypeBIOS           Type = 0x03 // BIOS control and configuration, DSP0247
	TypeFRU            Type = 0x04 // FRU data, DSP0257
	TypeFirmwareUpdate Type = 0x05 // Firmware update, DSP0267
	TypeRDE            Type = 0x06 // Redfish device enablement, DSP0218
	TypeFileTransfer   Type = 0x07 // File transfer, DSP0242
	TypeOEM            Type = 0x3F // OEM specific
)

// MaxType is the largest value that fits the six-bit PLDM type field.
const MaxType Type = 0x3F

// String returns the name of a type defined by DSP0245, or its value in
// hexadecimal.
func (t Type) String() string {
	switch t {
	case TypeBase:
		return "Base"
	case TypeSMBIOS:
		return "SMBIOS"
	case TypePlatform:
		return "Platform"
	case TypeBIOS:
		return "BIOS"
	case TypeFRU:
		return "FRU"
	case TypeFirmwareUpdate:
		return "FirmwareUpdate"
	case TypeRDE:
		return "RDE"
	case TypeFileTransfer:
		return "FileTransfer"
	case TypeOEM:
		return "OEM"
	}
	return fmt.Sprintf("Type(0x%02x)", uint8(t))
}

// CompletionCode is the first payload byte of every response. The values from
// [CommandSpecific] up are defined by the command they answer.
type CompletionCode uint8

// Generic completion codes (DSP0240 8.2, Table 5).
const (
	Success                      CompletionCode = 0x00
	Error                        CompletionCode = 0x01
	ErrorInvalidData             CompletionCode = 0x02
	ErrorInvalidLength           CompletionCode = 0x03
	ErrorNotReady                CompletionCode = 0x04
	ErrorUnsupportedCommand      CompletionCode = 0x05
	ErrorInvalidType             CompletionCode = 0x20
	ErrorInvalidTransferContext  CompletionCode = 0x21
	ErrorInvalidTransferHandle   CompletionCode = 0x22
	ErrorUnexpectedTransferFlag  CompletionCode = 0x23
	ErrorInvalidRequestedSection CompletionCode = 0x24
	CommandSpecific              CompletionCode = 0x80 // first command-specific value
)

// String returns a description of a generic completion code, or the value in
// hexadecimal.
func (c CompletionCode) String() string {
	switch c {
	case Success:
		return "success"
	case Error:
		return "error"
	case ErrorInvalidData:
		return "invalid data"
	case ErrorInvalidLength:
		return "invalid length"
	case ErrorNotReady:
		return "not ready"
	case ErrorUnsupportedCommand:
		return "unsupported command"
	case ErrorInvalidType:
		return "invalid PLDM type"
	case ErrorInvalidTransferContext:
		return "invalid transfer context"
	case ErrorInvalidTransferHandle:
		return "invalid data transfer handle"
	case ErrorUnexpectedTransferFlag:
		return "unexpected transfer flag or operation"
	case ErrorInvalidRequestedSection:
		return "invalid requested section offset"
	}
	return fmt.Sprintf("CompletionCode(0x%02x)", uint8(c))
}
