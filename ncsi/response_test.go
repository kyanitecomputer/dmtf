// SPDX-License-Identifier: Apache-2.0 OR MIT
// Copyright (c) The Kyanite Authors

package ncsi

import (
	"bytes"
	"encoding/hex"
	"errors"
	"testing"
)

func TestParseResponse(t *testing.T) {
	// A Get Link Status response (Table 50), checksum computed separately.
	gls := "00_01_00_06_8a_00_00_10_00_00_00_00_00_00_00_00_00_00_00_00_00_00_00_a1_00_00_00_00_00_00_00_00_ff_ff_75_48"
	tests := []struct {
		name    string
		in      string
		pad     int
		code    Code
		reason  Reason
		data    string
		wantErr error
	}{
		{name: "link status", in: gls, code: CodeCompleted, data: "00_00_00_a1_00_00_00_00_00_00_00_00"},
		{name: "ethernet padding after the checksum", in: gls, pad: 22, code: CodeCompleted, data: "00_00_00_a1_00_00_00_00_00_00_00_00"},
		{
			name: "failure without data",
			in:   "00_01_00_07_81_20_00_04_00_00_00_00_00_00_00_00_00_01_00_01_ff_ff_7e_d2",
			code: CodeFailed, reason: ReasonInitRequired,
		},
		{
			name: "unsupported command",
			in:   "00_01_00_07_95_00_00_04_00_00_00_00_00_00_00_00_00_03_7f_ff_ff_fe_ea_f2",
			code: CodeUnsupported, reason: ReasonUnknownCommand,
		},
		{name: "command, not a response", in: "00_01_00_01_00_00_00_00_00_00_00_00_00_00_00_00_ff_ff_ff_fe", wantErr: ErrNotResponse},
		{name: "AEN, not a response", in: "00_01_00_00_ff_00_00_04_00_00_00_00_00_00_00_00_00_00_00_00_00_00_00_00", wantErr: ErrNotResponse},
		{name: "payload without response code", in: "00_01_00_01_80_00_00_02_00_00_00_00_00_00_00_00_00_00_00_00_00_00_00_00", wantErr: ErrPayloadTooShort},
		{name: "checksum missing", in: "00_01_00_01_80_00_00_04_00_00_00_00_00_00_00_00_00_00_00_00", wantErr: ErrShort},
		{name: "wrong checksum", in: "00_01_00_01_80_00_00_04_00_00_00_00_00_00_00_00_00_00_00_00_12_34_56_78", wantErr: ErrChecksum},
		{
			name: "vendor OEM response keeps its own checksum",
			in:   "00_01_00_01_d0_00_00_08_00_00_00_00_00_00_00_00_80_00_00_01_00_00_01_57",
			code: 0x8000, reason: 1, data: "00_00_01_57",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b := append(hexBytes(t, tt.in), make([]byte, tt.pad)...)
			r, err := ParseResponse(b)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("err = %v, want %v", err, tt.wantErr)
			}
			if err != nil {
				return
			}
			if r.Code != tt.code || r.Reason != tt.reason || !bytes.Equal(r.Data, hexBytes(t, tt.data)) {
				t.Fatalf("got %v %v % x", r.Code, r.Reason, r.Data)
			}
			if r.OK() != (tt.code == 0 && tt.reason == 0) || (r.Error() == nil) != r.OK() {
				t.Errorf("OK = %v, Error = %v", r.OK(), r.Error())
			}
		})
	}
}

func TestResponseError(t *testing.T) {
	r := Response{Header: Header{Type: TypeSelectPackage.Response()}, Code: CodeFailed, Reason: ReasonInitRequired}
	var re *ResponseError
	if err := r.Error(); !errors.As(err, &re) || re.Code != CodeFailed || re.Type != TypeSelectPackage {
		t.Fatalf("Error = %v", err)
	}
	const want = "ncsi: Select Package: command failed: interface initialization required"
	if got := r.Error().Error(); got != want {
		t.Errorf("Error() = %q, want %q", got, want)
	}
}

func TestTypeNames(t *testing.T) {
	tests := []struct {
		t    Type
		want string
	}{
		{TypeSelectPackage, "Select Package"},
		{TypeSelectPackage.Response(), "Select Package response"},
		{TypeAEN, "AEN"},
		{0x4F, "command 0x4f"},
		{TypeOEM.Response(), "OEM Command response"},
	}
	for _, tt := range tests {
		if got := tt.t.String(); got != tt.want {
			t.Errorf("%#02x: %q, want %q", uint8(tt.t), got, tt.want)
		}
	}
	if TypeAEN.IsResponse() || TypeAEN.IsCommand() {
		t.Error("AEN classified as response or command")
	}
	for c := range Type(0x7F) {
		if c.Response().Command() != c || !c.Response().IsResponse() || c.IsResponse() {
			t.Fatalf("command %#02x does not pair with its response", uint8(c))
		}
	}
}

func TestParseVersionID(t *testing.T) {
	data := hexBytes(t, `f1 f2 f0 00  00 00 00 00
		49 32 31 30 20 4e 43 2d 53 49 00 00
		00 03 02 17
		15 33 80 86
		00 00 80 86
		00 00 01 57`)
	v, err := ParseVersionID(data)
	if err != nil {
		t.Fatal(err)
	}
	if v.Name() != "I210 NC-SI" || v.SpecVersion() != "1.2.0" || v.FirmwareString() != "00.03.02.17" {
		t.Errorf("name %q, spec %q, firmware %q", v.Name(), v.SpecVersion(), v.FirmwareString())
	}
	if v.PCIDeviceID != 0x1533 || v.PCIVendorID != 0x8086 || v.PCISubVendorID != 0x8086 || v.ManufacturerID != 343 {
		t.Errorf("ids: %+v", v)
	}
	if _, err := ParseVersionID(data[:35]); !errors.Is(err, ErrPayloadTooShort) {
		t.Errorf("short data: %v", err)
	}
	// The examples of 8.4.44.1.
	for _, e := range []struct {
		v    [5]byte
		want string
	}{
		{[5]byte{0xF3, 0xF7, 0x10, 0x61, 0}, "3.7.10a"},
		{[5]byte{0x10, 0x01, 0xF7, 0, 0}, "10.01.7"},
		{[5]byte{0xF3, 0xF1, 0xFF, 0, 0}, "3.1"},
		{[5]byte{0xF1, 0xF0, 0xFF, 0x41, 0x42}, "1.0AB"},
	} {
		if got := (VersionID{NCSIVersion: e.v}).SpecVersion(); got != e.want {
			t.Errorf("% x renders %q, want %q", e.v, got, e.want)
		}
	}
}

func TestParseCapabilities(t *testing.T) {
	data := hexBytes(t, `00 00 00 13  00 00 00 0f  00 00 01 ff  00 00 10 00  00 00 00 07
		03 01 02 04  00 00 07 02`)
	c, err := ParseCapabilities(data)
	if err != nil {
		t.Fatal(err)
	}
	want := Capabilities{
		Flags: 0x13, Broadcast: 0xF, Multicast: 0x1FF, Buffering: 4096, AEN: 7,
		VLANFilter: 3, Mixed: 1, MulticastN: 2, Unicast: 4, VLANModes: 7, Channels: 2,
	}
	if c != want {
		t.Fatalf("got %+v, want %+v", c, want)
	}
	if c.MACFilters() != 7 {
		t.Errorf("MACFilters = %d", c.MACFilters())
	}
	if _, err := ParseCapabilities(data[:27]); !errors.Is(err, ErrPayloadTooShort) {
		t.Errorf("short data: %v", err)
	}
}

func TestParseParameters(t *testing.T) {
	fixed := `02 00 00 03  02 00 00 05  00 00 02 07  00 00 00 03
		00 00 00 0a  02 03 00 00  00 00 00 07`
	macs := "d8_5e_d3_12_3f_14_01_00_5e_00_00_fb"
	vlans := "00_64_20_c8"
	tests := []struct {
		name    string
		in      string
		wantErr error
		check   func(t *testing.T, p Parameters)
	}{
		{
			name: "two MACs and two VLANs",
			in:   fixed + " " + macs + " " + vlans,
			check: func(t *testing.T, p Parameters) {
				if p.MACCount != 2 || p.MACEnabled != 3 || p.VLANCount != 2 || p.VLANEnabled != 5 {
					t.Errorf("counts: %+v", p)
				}
				if p.MACs[0] != [6]byte{0xd8, 0x5e, 0xd3, 0x12, 0x3f, 0x14} || p.MACs[1] != [6]byte{1, 0, 0x5e, 0, 0, 0xfb} {
					t.Errorf("MACs: %x", p.MACs[:2])
				}
				if p.VLANs[0] != 100 || p.VLANs[1] != 0x20c8 {
					t.Errorf("VLANs: %x", p.VLANs[:2])
				}
				if p.LinkSettings != 0x207 || p.Broadcast != 3 || p.Config != 0xa || p.VLANMode != 2 || p.FlowControl != 3 || p.AEN != 7 {
					t.Errorf("settings: %+v", p)
				}
			},
		},
		{name: "MACs cut", in: fixed + " " + macs[:20], wantErr: ErrPayloadTooShort},
		{name: "VLANs cut", in: fixed + " " + macs + " " + vlans[:4], wantErr: ErrPayloadTooShort},
		{name: "fixed part cut", in: fixed[:60], wantErr: ErrPayloadTooShort},
		{name: "nine MAC filters", in: "09 00 00 00 " + fixed[12:] + string(bytes.Repeat([]byte(" 00"), 80)), wantErr: ErrPayloadTooShort},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p, err := ParseParameters(hexBytes(t, tt.in))
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("err = %v, want %v", err, tt.wantErr)
			}
			if tt.check != nil {
				tt.check(t, p)
			}
		})
	}
}

func TestLinkStatus(t *testing.T) {
	tests := []struct {
		name   string
		status uint32
		up     bool
		speed  int
		full   bool
	}{
		{"down", 0, false, 0, false},
		{"up, 10 half", 1 | 0x1<<1, true, 10, false},
		{"up, 10 full", 1 | 0x2<<1, true, 10, true},
		{"up, 100 half", 1 | 0x3<<1, true, 100, false},
		{"up, 100 full autonegotiated", 1 | 0x5<<1 | LinkStatusAutoNegotiate | LinkStatusAutoNegDone, true, 100, true},
		{"up, 1000 full", 1 | 0x7<<1, true, 1000, true},
		{"up, 10G", 1 | 0x8<<1, true, 10000, true},
		{"up, autonegotiation not complete", 1, true, 0, false},
		{"up, extended 2.5G", 1 | 0xF<<1 | 0x0E<<24, true, 2500, true},
		{"up, extended field wins", 1 | 0x7<<1 | 0x0F<<24, true, 5000, true},
		{"extended without legacy hint", 1 | 0x0F<<1, true, 0, false},
	}
	for _, tt := range tests {
		l := LinkStatus{Status: tt.status}
		if l.Up() != tt.up || l.Speed() != tt.speed || l.FullDuplex() != tt.full {
			t.Errorf("%s: up %v speed %d full %v; want %v %d %v", tt.name, l.Up(), l.Speed(), l.FullDuplex(), tt.up, tt.speed, tt.full)
		}
	}
	if _, err := ParseLinkStatus(make([]byte, 11)); !errors.Is(err, ErrPayloadTooShort) {
		t.Errorf("short data: %v", err)
	}
	l, err := ParseLinkStatus(hexBytes(t, "00_00_00_a1_00_00_00_01_00_00_00_02"))
	if err != nil || l.Status != 0xa1 || !l.HostDriver() || l.OEM != 2 {
		t.Errorf("got %+v, %v", l, err)
	}
}

func TestParseStatistics(t *testing.T) {
	ns, err := ParseStatistics(hexBytes(t, "00_00_00_01_00_00_00_02_00_00_00_03_00_00_00_04_00_00_00_05_00_00_00_06_ff_ff_ff_ff"))
	if err != nil || ns != (Statistics{1, 2, 3, 4, 5, 6, 0xFFFFFFFF}) {
		t.Errorf("NC-SI: %+v, %v", ns, err)
	}
	if _, err := ParseStatistics(make([]byte, 27)); !errors.Is(err, ErrPayloadTooShort) {
		t.Errorf("NC-SI short: %v", err)
	}
	b := make([]byte, 8+36)
	b[7] = 9
	for i := range 9 {
		b[8+i*4+3] = byte(10 + i)
	}
	ps, err := ParsePassthroughStatistics(b)
	want := PassthroughStatistics{9, 10, 11, 12, 13, 14, 15, 16, 17, 18}
	if err != nil || ps != want {
		t.Errorf("pass-through: %+v, %v", ps, err)
	}
	if _, err := ParsePassthroughStatistics(b[:43]); !errors.Is(err, ErrPayloadTooShort) {
		t.Errorf("pass-through short: %v", err)
	}
	st, err := ParsePackageStatus(hexBytes(t, "00_00_00_02"))
	if err != nil || st != PackageDelayedResponse {
		t.Errorf("package status: %v, %v", st, err)
	}
}

func TestParseAEN(t *testing.T) {
	tests := []struct {
		name    string
		build   func() ([]byte, error)
		typ     AENType
		check   func(t *testing.T, a AEN)
		wantErr error
	}{
		{
			name: "link up",
			build: func() ([]byte, error) {
				return AppendAEN(nil, 0x00, 0, AENTypeLinkStatusChange, hexBytes(t, "00_00_00_6b_00_00_00_00"))
			},
			typ: AENTypeLinkStatusChange,
			check: func(t *testing.T, a AEN) {
				l, err := a.LinkStatus()
				if err != nil || !l.Up() || l.Speed() != 100 {
					t.Errorf("link: %+v, %v", l, err)
				}
				if _, err := a.HostDriverOperational(); err == nil {
					t.Error("host driver status read from a link AEN")
				}
			},
		},
		{
			name:  "configuration required",
			build: func() ([]byte, error) { return AppendAEN(nil, 0x21, 5, AENTypeConfigRequired, nil) },
			typ:   AENTypeConfigRequired,
			check: func(t *testing.T, a AEN) {
				if a.Header.Channel != 0x21 || a.Header.MCID != 5 || a.Header.IID != 0 {
					t.Errorf("header %+v", a.Header)
				}
			},
		},
		{
			name:  "host driver running",
			build: func() ([]byte, error) { return AppendAEN(nil, 0, 0, AENTypeHostDriverStatus, []byte{0, 0, 0, 1}) },
			typ:   AENTypeHostDriverStatus,
			check: func(t *testing.T, a AEN) {
				if up, err := a.HostDriverOperational(); err != nil || !up {
					t.Errorf("host driver: %v, %v", up, err)
				}
			},
		},
		{name: "OEM AEN", build: func() ([]byte, error) { return AppendAEN(nil, 0, 0, 0x81, []byte{1, 2, 3, 4}) }, typ: 0x81},
		{
			name:    "short link AEN data",
			build:   func() ([]byte, error) { return AppendAEN(nil, 0, 0, AENTypeLinkStatusChange, []byte{0, 0, 0, 1}) },
			typ:     AENTypeLinkStatusChange,
			wantErr: ErrPayloadTooShort,
		},
		{
			name:    "response, not an AEN",
			build:   func() ([]byte, error) { return AppendResponse(nil, 0, 0, 1, TypeEnableChannel, 0, 0, nil) },
			wantErr: ErrNotAEN,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b, err := tt.build()
			if err != nil {
				t.Fatal(err)
			}
			a, err := ParseAEN(b)
			if errors.Is(tt.wantErr, ErrNotAEN) {
				if !errors.Is(err, ErrNotAEN) {
					t.Fatalf("err = %v", err)
				}
				return
			}
			if err != nil || a.Type != tt.typ {
				t.Fatalf("ParseAEN = %v, %v", a.Type, err)
			}
			if tt.wantErr != nil {
				if _, err := a.LinkStatus(); !errors.Is(err, tt.wantErr) {
					t.Fatalf("LinkStatus err = %v, want %v", err, tt.wantErr)
				}
				return
			}
			if tt.check != nil {
				tt.check(t, a)
			}
		})
	}
	// AEN of Table 17: type 0xFF in the packet, AEN type in byte 19.
	b := hexBytes(t, "00_01_00_00_ff_00_00_04_00_00_00_00_00_00_00_00_00_00_00_01_ff_ff_00_fa")
	a, err := ParseAEN(b)
	if err != nil || a.Type != AENTypeConfigRequired {
		t.Errorf("vector: %v, %v", a.Type, err)
	}
	b[19] ^= 0x40
	if _, err := ParseAEN(b); !errors.Is(err, ErrChecksum) {
		t.Errorf("damaged AEN: %v", err)
	}
}

func TestAENTypeNames(t *testing.T) {
	for _, tt := range []struct {
		t    AENType
		want string
	}{
		{AENTypeLinkStatusChange, "link status change"},
		{AENTypeDelayedReady, "delayed response ready"},
		{0x71, "transport AEN 0x71"},
		{0x90, "OEM AEN 0x90"},
		{0x20, "AEN 0x20"},
	} {
		if got := tt.t.String(); got != tt.want {
			t.Errorf("%#02x: %q, want %q", uint8(tt.t), got, tt.want)
		}
	}
}

// Responses of the NC-SI model of femu (crates/net/src/ncsi.rs, written in Rust from the
// specification), recorded for a default configuration: a second implementation of the
// layouts, checksum included.
func TestParseFemuResponses(t *testing.T) {
	tests := []struct {
		name  string
		hex   string
		check func(t *testing.T, r Response)
	}{
		{"select package", "00010001811f0004000000000000000000000000ffff7edb", func(t *testing.T, r Response) {
			if !r.OK() || r.Header.IID != 1 || r.Header.Channel != NewPackageID(0) {
				t.Errorf("%+v", r)
			}
		}},
		{"version ID", "0001000395000028000000000000000000000000f1f2f0000000000066656d75204e432d5349000000010203153380860000808600000157fffae4aa", func(t *testing.T, r Response) {
			v, err := ParseVersionID(r.Data)
			if err != nil || v.Name() != "femu NC-SI" || v.SpecVersion() != "1.2.0" || v.FirmwareString() != "00.01.02.03" {
				t.Fatalf("%+v, %v", v, err)
			}
			if v.PCIDeviceID != 0x1533 || v.PCIVendorID != 0x8086 || v.ManufacturerID != 343 {
				t.Errorf("%+v", v)
			}
		}},
		{"capabilities", "0001000496000020000000000000000000000000000000120000000f000001ff00004000000000070202010100000701ffff1db0", func(t *testing.T, r Response) {
			c, err := ParseCapabilities(r.Data)
			want := Capabilities{
				Flags: CapHostDriverStatus | CapAllMulticast, Broadcast: 0xf, Multicast: 0x1ff, Buffering: 0x4000,
				AEN: 7, VLANFilter: 2, Mixed: 2, MulticastN: 1, Unicast: 1, VLANModes: 7, Channels: 1,
			}
			if err != nil || c != want {
				t.Fatalf("%+v, %v", c, err)
			}
		}},
		{"link status", "000100058a0000100000000000000000000000000000026f0000000000000000ffff737b", func(t *testing.T, r Response) {
			l, err := ParseLinkStatus(r.Data)
			if err != nil || !l.Up() || l.Speed() != 1000 || !l.FullDuplex() {
				t.Fatalf("%+v, %v", l, err)
			}
		}},
		{"parameters", "000100079700003c00000000000000000000000004000001020000000000000000000000000000000000000000000000d85ed3123f1400000000000000000000000000000000000000000000fffd7837", func(t *testing.T, r Response) {
			p, err := ParseParameters(r.Data)
			if err != nil || p.MACCount != 4 || p.MACEnabled != 1 || p.VLANCount != 2 || p.MACs[0] != [6]byte{0xd8, 0x5e, 0xd3, 0x12, 0x3f, 0x14} {
				t.Fatalf("%+v, %v", p, err)
			}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b, err := hex.DecodeString(tt.hex)
			if err != nil {
				t.Fatal(err)
			}
			r, err := ParseResponse(b)
			if err != nil {
				t.Fatal(err)
			}
			tt.check(t, r)
		})
	}
}
