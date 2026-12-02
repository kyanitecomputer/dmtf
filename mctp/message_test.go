// SPDX-License-Identifier: Apache-2.0 OR MIT
// Copyright (c) The Kyanite Authors

package mctp

import (
	"errors"
	"testing"
)

// Message type codes from DSP0239 1.12.0, Table 1, and DSP0236 1.4.0, Table 3.
func TestMessageTypeCodes(t *testing.T) {
	codes := []struct {
		typ  MessageType
		code uint8
		name string
	}{
		{TypeControl, 0x00, "Control"},
		{TypePLDM, 0x01, "PLDM"},
		{TypeNCSI, 0x02, "NC-SI"},
		{TypeEthernet, 0x03, "Ethernet"},
		{TypeNVMeMI, 0x04, "NVMe-MI"},
		{TypeSPDM, 0x05, "SPDM"},
		{TypeSecured, 0x06, "SecuredMessages"},
		{TypeCXLFMAPI, 0x07, "CXL-FMAPI"},
		{TypeCXLCCI, 0x08, "CXL-CCI"},
		{TypePCIeMI, 0x09, "PCIe-MI"},
		{TypeVendorPCI, 0x7E, "VendorPCI"},
		{TypeVendorIANA, 0x7F, "VendorIANA"},
	}
	for _, c := range codes {
		if uint8(c.typ) != c.code {
			t.Errorf("%s = %#02x, want %#02x", c.name, uint8(c.typ), c.code)
		}
		if got := c.typ.String(); got != c.name {
			t.Errorf("%#02x.String() = %q, want %q", c.code, got, c.name)
		}
	}
	for _, c := range []struct {
		typ  MessageType
		want string
	}{
		{0x0A, "MessageType(0x0a)"},
		{0x7D, "MessageType(0x7d)"},
		{0xFF, "MessageType(0xff)"},
	} {
		if got := c.typ.String(); got != c.want {
			t.Errorf("String() = %q, want %q", got, c.want)
		}
	}
}

func TestTypeByte(t *testing.T) {
	// DSP0236 8.2 Table 1: IC is bit 7, the message type bits 6:0.
	vectors := []struct {
		b   byte
		typ MessageType
		ic  bool
	}{
		{0x00, TypeControl, false},
		{0x02, TypeNCSI, false},
		{0x03, TypeEthernet, false},
		{0x85, TypeSPDM, true},
		{0x7F, TypeVendorIANA, false},
		{0xFE, TypeVendorPCI, true},
	}
	for _, v := range vectors {
		typ, ic := ParseTypeByte(v.b)
		if typ != v.typ || ic != v.ic {
			t.Errorf("ParseTypeByte(%#02x) = %v, %v; want %v, %v", v.b, typ, ic, v.typ, v.ic)
		}
		b, err := TypeByte(v.typ, v.ic)
		if err != nil || b != v.b {
			t.Errorf("TypeByte(%v, %v) = %#02x, %v; want %#02x", v.typ, v.ic, b, err, v.b)
		}
	}
	for i := range 256 {
		typ, ic := ParseTypeByte(byte(i))
		if typ > MaxMessageType {
			t.Fatalf("ParseTypeByte(%#02x) type %#02x exceeds seven bits", i, uint8(typ))
		}
		if b, err := TypeByte(typ, ic); err != nil || b != byte(i) {
			t.Fatalf("TypeByte(ParseTypeByte(%#02x)) = %#02x, %v", i, b, err)
		}
	}
	for _, typ := range []MessageType{0x80, 0xFF} {
		if _, err := TypeByte(typ, false); !errors.Is(err, ErrFieldRange) {
			t.Errorf("TypeByte(%#02x) error = %v, want ErrFieldRange", uint8(typ), err)
		}
	}
}
