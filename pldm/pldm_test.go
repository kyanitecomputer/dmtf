// SPDX-License-Identifier: Apache-2.0 OR MIT
// Copyright (c) The Kyanite Authors

package pldm

import (
	"bytes"
	"errors"
	"testing"
	"unicode"
)

// The vectors marked libpldm were generated with pack_pldm_header of OpenBMC
// libpldm d83b4477; the others are built from DSP0240 1.2.1, Figure 1.
var messageVectors = []struct {
	name    string
	b       []byte
	header  Header
	wantErr error // from Validate
}{
	{ // libpldm: request, instance 5, type 0, command 4
		name:   "request",
		b:      []byte{0x85, 0x00, 0x04},
		header: Header{Request: true, InstanceID: 5, Command: 0x04},
	},
	{ // libpldm: datagram, instance 31, type 3Fh, command FEh
		name:   "datagram",
		b:      []byte{0xDF, 0x3F, 0xFE},
		header: Header{Request: true, Datagram: true, InstanceID: 31, Type: TypeOEM, Command: 0xFE},
	},
	{ // libpldm: response, instance 10, type 5, command 1; completion code added
		name:   "response",
		b:      []byte{0x0A, 0x05, 0x01, 0x00},
		header: Header{InstanceID: 10, Type: TypeFirmwareUpdate, Command: 0x01},
	},
	{ // reserved bit 5 of byte 0 set: ignored when read (DSP0240 2.3)
		name:   "reserved bit",
		b:      []byte{0xA5, 0x00, 0x04},
		header: Header{Request: true, InstanceID: 5, Command: 0x04},
	},
	{
		name:    "header version 1",
		b:       []byte{0x85, 0x40, 0x04},
		header:  Header{Request: true, InstanceID: 5, Command: 0x04},
		wantErr: ErrHeaderVersion,
	},
	{
		name:    "D without Rq",
		b:       []byte{0x45, 0x00, 0x04, 0x00},
		header:  Header{Datagram: true, InstanceID: 5, Command: 0x04},
		wantErr: ErrReservedKind,
	},
	{
		name:    "response without completion code",
		b:       []byte{0x05, 0x00, 0x04},
		header:  Header{InstanceID: 5, Command: 0x04},
		wantErr: ErrShortMessage,
	},
}

func TestMessage(t *testing.T) {
	for _, v := range messageVectors {
		t.Run(v.name, func(t *testing.T) {
			m, err := NewMessage(v.b)
			if err != nil {
				t.Fatal(err)
			}
			if err := m.Validate(); !errors.Is(err, v.wantErr) {
				t.Errorf("Validate() = %v, want %v", err, v.wantErr)
			}
			if got := m.Header(); got != v.header {
				t.Errorf("Header() = %+v, want %+v", got, v.header)
			}
			if !bytes.Equal(m.Bytes(), v.b) || !bytes.Equal(m.Payload(), v.b[HeaderSize:]) {
				t.Errorf("Bytes() = % x, Payload() = % x", m.Bytes(), m.Payload())
			}
			if v.wantErr != nil {
				return
			}
			var out [HeaderSize]byte
			if n, err := v.header.Encode(out[:]); n != HeaderSize || err != nil {
				t.Fatalf("Encode() = %d, %v", n, err)
			}
			want := [HeaderSize]byte(v.b)
			want[0] &^= 0x20
			if out != want {
				t.Errorf("encoded % x, want % x", out, want)
			}
		})
	}
	for n := range HeaderSize {
		if _, err := NewMessage(make([]byte, n)); !errors.Is(err, ErrShortMessage) {
			t.Errorf("NewMessage of %d bytes: %v, want ErrShortMessage", n, err)
		}
	}
}

func TestHeaderEncodeErrors(t *testing.T) {
	tests := []struct {
		name    string
		h       Header
		size    int
		wantErr error
	}{
		{"instance ID", Header{Request: true, InstanceID: 32}, HeaderSize, ErrFieldRange},
		{"type", Header{Request: true, Type: 0x40}, HeaderSize, ErrFieldRange},
		{"D without Rq", Header{Datagram: true}, HeaderSize, ErrReservedKind},
		{"buffer", Header{Request: true}, HeaderSize - 1, ErrShortBuffer},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dst := bytes.Repeat([]byte{0xEE}, tt.size)
			n, err := tt.h.Encode(dst)
			if n != 0 || !errors.Is(err, tt.wantErr) {
				t.Errorf("Encode() = %d, %v; want 0, %v", n, err, tt.wantErr)
			}
			if !bytes.Equal(dst, bytes.Repeat([]byte{0xEE}, tt.size)) {
				t.Errorf("Encode wrote % x", dst)
			}
		})
	}
}

func TestCompletionCodeOf(t *testing.T) {
	tests := []struct {
		name    string
		b       []byte
		want    CompletionCode
		wantErr error
	}{
		{"response", []byte{0x05, 0x00, 0x04, 0x20}, ErrorInvalidType, nil},
		{"request", []byte{0x85, 0x00, 0x04, 0x20}, 0, ErrNotResponse},
		{"empty response", []byte{0x05, 0x00, 0x04}, 0, ErrShortMessage},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m, err := NewMessage(tt.b)
			if err != nil {
				t.Fatal(err)
			}
			if got, err := m.CompletionCode(); got != tt.want || !errors.Is(err, tt.wantErr) {
				t.Errorf("CompletionCode() = %v, %v; want %v, %v", got, err, tt.want, tt.wantErr)
			}
		})
	}
}

func TestAnswers(t *testing.T) {
	req := Header{Request: true, InstanceID: 5, Type: TypeBIOS, Command: 0x0C}
	datagram := req
	datagram.Datagram = true
	tests := []struct {
		name string
		b    []byte
		req  Header
		want bool
	}{
		{"match", []byte{0x05, 0x03, 0x0C, 0x00}, req, true},
		{"instance ID", []byte{0x06, 0x03, 0x0C, 0x00}, req, false},
		{"type", []byte{0x05, 0x02, 0x0C, 0x00}, req, false},
		{"command", []byte{0x05, 0x03, 0x0D, 0x00}, req, false},
		{"a request", []byte{0x85, 0x03, 0x0C}, req, false},
		{"to a datagram", []byte{0x05, 0x03, 0x0C, 0x00}, datagram, false},
		{"to a response", []byte{0x05, 0x03, 0x0C, 0x00}, req.Response(), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m, err := NewMessage(tt.b)
			if err != nil {
				t.Fatal(err)
			}
			if got := m.Answers(tt.req); got != tt.want {
				t.Errorf("Answers() = %v, want %v", got, tt.want)
			}
		})
	}
}

// Type codes from DSP0245 1.4.0, Table 1.
func TestTypeCodes(t *testing.T) {
	for _, c := range []struct {
		typ  Type
		code uint8
		name string
	}{
		{TypeBase, 0x00, "Base"},
		{TypeSMBIOS, 0x01, "SMBIOS"},
		{TypePlatform, 0x02, "Platform"},
		{TypeBIOS, 0x03, "BIOS"},
		{TypeFRU, 0x04, "FRU"},
		{TypeFirmwareUpdate, 0x05, "FirmwareUpdate"},
		{TypeRDE, 0x06, "RDE"},
		{TypeFileTransfer, 0x07, "FileTransfer"},
		{TypeOEM, 0x3F, "OEM"},
		{Type(0x08), 0x08, "Type(0x08)"},
	} {
		if uint8(c.typ) != c.code || c.typ.String() != c.name {
			t.Errorf("got %#02x %q, want %#02x %q", uint8(c.typ), c.typ, c.code, c.name)
		}
	}
}

// Completion codes from DSP0240 1.2.1, Table 5.
func TestCompletionCodes(t *testing.T) {
	for _, c := range []struct {
		cc   CompletionCode
		code uint8
		name string
	}{
		{Success, 0, "success"},
		{Error, 1, "error"},
		{ErrorInvalidData, 2, "invalid data"},
		{ErrorInvalidLength, 3, "invalid length"},
		{ErrorNotReady, 4, "not ready"},
		{ErrorUnsupportedCommand, 5, "unsupported command"},
		{ErrorInvalidType, 32, "invalid PLDM type"},
		{ErrorInvalidTransferContext, 33, "invalid transfer context"},
		{ErrorInvalidTransferHandle, 34, "invalid data transfer handle"},
		{ErrorUnexpectedTransferFlag, 35, "unexpected transfer flag or operation"},
		{ErrorInvalidRequestedSection, 36, "invalid requested section offset"},
		{CommandSpecific, 128, "CompletionCode(0x80)"},
	} {
		if uint8(c.cc) != c.code || c.cc.String() != c.name {
			t.Errorf("got %d %q, want %d %q", uint8(c.cc), c.cc, c.code, c.name)
		}
	}
}

func TestVersionString(t *testing.T) {
	for _, tt := range []struct {
		v    Version
		want string
	}{
		// The examples of DSP0240 1.2.1, 2.7.
		{0xF3F71061, "3.7.10a"},
		{0x1001F700, "10.01.7"},
		{0xF3F1FF00, "3.1"},
		{0xF1F0FF61, "1.0a"},
		{NoVersion, "none"},
		// Not BCD, or an absent field where only update may be absent.
		{0xFAF1FF00, "Version(0xfaf1ff00)"},
		{0xF1A0FF00, "Version(0xf1a0ff00)"},
		{0xF1FFF000, "Version(0xf1fff000)"},
		{0xF1F0FA00, "Version(0xf1f0fa00)"},
		// The alpha byte is an alphanumeric character of ISO/IEC 8859-1.
		{0xF1F0FF32, "1.02"},
		{0xF1F0FFE9, "1.0é"},
		{0xF1F0FF0A, "Version(0xf1f0ff0a)"},
		{0xF1F0FF1B, "Version(0xf1f0ff1b)"},
		{0xF1F0FF20, "Version(0xf1f0ff20)"},
		{0xF1F0FF9B, "Version(0xf1f0ff9b)"},
	} {
		if got := tt.v.String(); got != tt.want {
			t.Errorf("%#08x: got %q, want %q", uint32(tt.v), got, tt.want)
		}
	}
	for alpha := range Version(0x100) {
		v := 0xF1F0FF00 | alpha
		for _, c := range v.String() {
			if !unicode.IsPrint(c) {
				t.Errorf("%#08x: %q has a control character", uint32(v), v.String())
			}
		}
	}
}

func TestZeroAllocs(t *testing.T) {
	b := []byte{0x05, 0x00, 0x04, 0x00}
	req := Header{Request: true, InstanceID: 5, Command: 0x04}
	var dst [HeaderSize]byte
	if n := testing.AllocsPerRun(100, func() {
		m, err := NewMessage(b)
		if err != nil || m.Validate() != nil || !m.Answers(req) {
			panic("valid response rejected")
		}
		if _, err := req.Encode(dst[:]); err != nil {
			panic(err)
		}
	}); n != 0 {
		t.Errorf("%v allocations, want 0", n)
	}
}

func FuzzMessage(f *testing.F) {
	for _, v := range messageVectors {
		f.Add(v.b)
	}
	f.Add([]byte{})
	f.Fuzz(func(t *testing.T, b []byte) {
		m, err := NewMessage(b)
		if err != nil {
			if len(b) >= HeaderSize {
				t.Fatalf("NewMessage(% x): %v", b, err)
			}
			return
		}
		if m.Validate() != nil {
			return
		}
		if _, err := m.CompletionCode(); (err == nil) == m.Request() {
			t.Fatalf("CompletionCode of % x: %v", b, err)
		}
		var out [HeaderSize]byte
		if _, err := m.Header().Encode(out[:]); err != nil {
			t.Fatalf("Encode of a valid header: %v", err)
		}
		want := [HeaderSize]byte(b)
		want[0] &^= 0x20
		if out != want {
			t.Fatalf("re-encoded % x, want % x", out, want)
		}
	})
}
