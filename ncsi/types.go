// SPDX-License-Identifier: Apache-2.0 OR MIT
// Copyright (c) The Kyanite Authors

package ncsi

import "fmt"

// Type is the control packet type: a command, its response or an AEN
// (DSP0222 8.3, Table 21).
type Type uint8

// Command types. The response to a command has the same value with bit 7
// set; see [Type.Response].
const (
	TypeClearInitialState        Type = 0x00
	TypeSelectPackage            Type = 0x01
	TypeDeselectPackage          Type = 0x02
	TypeEnableChannel            Type = 0x03
	TypeDisableChannel           Type = 0x04
	TypeResetChannel             Type = 0x05
	TypeEnableChannelNetworkTX   Type = 0x06
	TypeDisableChannelNetworkTX  Type = 0x07
	TypeAENEnable                Type = 0x08
	TypeSetLink                  Type = 0x09
	TypeGetLinkStatus            Type = 0x0A
	TypeSetVLANFilter            Type = 0x0B
	TypeEnableVLAN               Type = 0x0C
	TypeDisableVLAN              Type = 0x0D
	TypeSetMACAddress            Type = 0x0E
	TypeEnableBroadcastFilter    Type = 0x10
	TypeDisableBroadcastFilter   Type = 0x11
	TypeEnableGlobalMulticast    Type = 0x12
	TypeDisableGlobalMulticast   Type = 0x13
	TypeSetFlowControl           Type = 0x14
	TypeGetVersionID             Type = 0x15
	TypeGetCapabilities          Type = 0x16
	TypeGetParameters            Type = 0x17
	TypeGetControllerStatistics  Type = 0x18
	TypeGetNCSIStatistics        Type = 0x19
	TypeGetPassthroughStatistics Type = 0x1A
	TypeGetPackageStatus         Type = 0x1B

	// TypeOEM is the OEM command (8.4.118).
	TypeOEM Type = 0x50

	// TypeAEN is the type of every AEN packet (8.2.6).
	TypeAEN Type = 0xFF
)

// ResponseBit is set in the type of a response.
const ResponseBit = 0x80

var typeNames = map[Type]string{
	TypeClearInitialState:        "Clear Initial State",
	TypeSelectPackage:            "Select Package",
	TypeDeselectPackage:          "Deselect Package",
	TypeEnableChannel:            "Enable Channel",
	TypeDisableChannel:           "Disable Channel",
	TypeResetChannel:             "Reset Channel",
	TypeEnableChannelNetworkTX:   "Enable Channel Network TX",
	TypeDisableChannelNetworkTX:  "Disable Channel Network TX",
	TypeAENEnable:                "AEN Enable",
	TypeSetLink:                  "Set Link",
	TypeGetLinkStatus:            "Get Link Status",
	TypeSetVLANFilter:            "Set VLAN Filter",
	TypeEnableVLAN:               "Enable VLAN",
	TypeDisableVLAN:              "Disable VLAN",
	TypeSetMACAddress:            "Set MAC Address",
	TypeEnableBroadcastFilter:    "Enable Broadcast Filter",
	TypeDisableBroadcastFilter:   "Disable Broadcast Filter",
	TypeEnableGlobalMulticast:    "Enable Global Multicast Filter",
	TypeDisableGlobalMulticast:   "Disable Global Multicast Filter",
	TypeSetFlowControl:           "Set NC-SI Flow Control",
	TypeGetVersionID:             "Get Version ID",
	TypeGetCapabilities:          "Get Capabilities",
	TypeGetParameters:            "Get Parameters",
	TypeGetControllerStatistics:  "Get Controller Packet Statistics",
	TypeGetNCSIStatistics:        "Get NC-SI Statistics",
	TypeGetPassthroughStatistics: "Get NC-SI Pass-through Statistics",
	TypeGetPackageStatus:         "Get Package Status",
	TypeOEM:                      "OEM Command",
}

// IsResponse reports whether t is a response type. AENs are not responses.
func (t Type) IsResponse() bool { return t&ResponseBit != 0 && t != TypeAEN }

// IsCommand reports whether t is a command type.
func (t Type) IsCommand() bool { return t&ResponseBit == 0 }

// Response returns the type of the response to command type t.
func (t Type) Response() Type { return t | ResponseBit }

// Command returns the command type that a response type answers.
func (t Type) Command() Type { return t &^ ResponseBit }

// String returns the command name, with "response" for a response type.
func (t Type) String() string {
	switch {
	case t == TypeAEN:
		return "AEN"
	case t.IsResponse():
		return t.Command().String() + " response"
	}
	if n, ok := typeNames[t]; ok {
		return n
	}
	return fmt.Sprintf("command %#02x", uint8(t))
}

// Code is the response code of a response (8.2.5, Table 15).
type Code uint16

// Standard response codes.
const (
	CodeCompleted   Code = 0x0000
	CodeFailed      Code = 0x0001
	CodeUnavailable Code = 0x0002
	CodeUnsupported Code = 0x0003
	CodeDelayed     Code = 0x0004
)

func (c Code) String() string {
	switch c {
	case CodeCompleted:
		return "command completed"
	case CodeFailed:
		return "command failed"
	case CodeUnavailable:
		return "command unavailable"
	case CodeUnsupported:
		return "command unsupported"
	case CodeDelayed:
		return "delayed response"
	}
	if c >= 0x8000 {
		return fmt.Sprintf("vendor response code %#04x", uint16(c))
	}
	return fmt.Sprintf("response code %#04x", uint16(c))
}

// Reason is the reason code of a response (8.2.5, Table 16). Codes specific to
// a command have its type in the high byte.
type Reason uint16

// Standard reason codes.
const (
	ReasonNone                   Reason = 0x0000
	ReasonInitRequired           Reason = 0x0001
	ReasonInvalidParameter       Reason = 0x0002
	ReasonChannelNotReady        Reason = 0x0003
	ReasonPackageNotReady        Reason = 0x0004
	ReasonInvalidLength          Reason = 0x0005
	ReasonUnavailable            Reason = 0x0006
	ReasonInterventionRequired   Reason = 0x0007
	ReasonLinkHardwareError      Reason = 0x0008
	ReasonCommandTimeout         Reason = 0x0009
	ReasonSecondaryNotPowered    Reason = 0x000A
	ReasonUnknownCommand         Reason = 0x7FFF
	ReasonSetLinkHostConflict    Reason = 0x0901
	ReasonSetLinkSpeedConflict   Reason = 0x0905
	ReasonVLANTagInvalid         Reason = 0x0B07
	ReasonMACAddressZero         Reason = 0x0E08
	ReasonFlowControlIndependent Reason = 0x1409
)

var reasonNames = map[Reason]string{
	ReasonNone:                   "no reason",
	ReasonInitRequired:           "interface initialization required",
	ReasonInvalidParameter:       "invalid, unsupported or out-of-range parameter",
	ReasonChannelNotReady:        "channel not ready",
	ReasonPackageNotReady:        "package not ready",
	ReasonInvalidLength:          "invalid payload length",
	ReasonUnavailable:            "information not available",
	ReasonInterventionRequired:   "intervention required",
	ReasonLinkHardwareError:      "link command failed, hardware access error",
	ReasonCommandTimeout:         "command timeout",
	ReasonSecondaryNotPowered:    "secondary device not powered",
	ReasonUnknownCommand:         "unknown or unsupported command type",
	ReasonSetLinkHostConflict:    "set link host driver conflict",
	ReasonSetLinkSpeedConflict:   "set link speed conflict",
	ReasonVLANTagInvalid:         "VLAN tag is invalid",
	ReasonMACAddressZero:         "MAC address is zero",
	ReasonFlowControlIndependent: "independent flow control not supported",
}

func (r Reason) String() string {
	if n, ok := reasonNames[r]; ok {
		return n
	}
	if r >= 0x8000 {
		return fmt.Sprintf("vendor reason %#04x", uint16(r))
	}
	return fmt.Sprintf("reason %#04x", uint16(r))
}
