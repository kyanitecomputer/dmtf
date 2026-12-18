// SPDX-License-Identifier: Apache-2.0 OR MIT
// Copyright (c) The Kyanite Authors

package ncsi

import (
	"bytes"
	"errors"
	"testing"
)

// hexBytes parses space separated hex pairs.
func hexBytes(t testing.TB, s string) []byte {
	t.Helper()
	var out []byte
	for f := range bytes.FieldsFuncSeq([]byte(s), func(r rune) bool { return r == ' ' || r == '_' || r == '\n' || r == '\t' }) {
		var v byte
		for _, c := range f {
			v <<= 4
			switch {
			case c >= '0' && c <= '9':
				v |= c - '0'
			case c >= 'a' && c <= 'f':
				v |= c - 'a' + 10
			default:
				t.Fatalf("bad hex %q", f)
			}
		}
		out = append(out, v)
	}
	return out
}

func TestChannelID(t *testing.T) {
	// DSP0222 6.1.9, Table 2: package in bits 7:5, channel in bits 4:0.
	tests := []struct {
		pkg, ch uint8
		want    ChannelID
		isPkg   bool
	}{
		{0, 0, 0x00, false},
		{0, 1, 0x01, false},
		{1, 0, 0x20, false},
		{3, 2, 0x62, false},
		{7, 30, 0xFE, false},
		{0, PackageChannel, 0x1F, true},
		{2, PackageChannel, 0x5F, true},
		{9, 33, 0x21, false}, // truncated to 3 and 5 bits
	}
	for _, tt := range tests {
		got := NewChannelID(tt.pkg, tt.ch)
		if got != tt.want || got.IsPackage() != tt.isPkg {
			t.Errorf("NewChannelID(%d, %d) = %#02x, package %v; want %#02x, %v", tt.pkg, tt.ch, uint8(got), got.IsPackage(), uint8(tt.want), tt.isPkg)
		}
		if got.Package() != tt.pkg&7 || got.Internal() != tt.ch&0x1F {
			t.Errorf("%#02x splits into %d, %d", uint8(got), got.Package(), got.Internal())
		}
	}
	if got := NewPackageID(3); got != 0x7F {
		t.Errorf("NewPackageID(3) = %#02x, want 0x7f", uint8(got))
	}
}

func TestParseHeader(t *testing.T) {
	tests := []struct {
		name    string
		in      string
		want    Header
		wantErr error
	}{
		{
			name: "command",
			in:   "00_01_00_02_01_1f_00_04_00_00_00_00_00_00_00_00_00_00_00_01",
			want: Header{Revision: 1, IID: 2, Type: TypeSelectPackage, Channel: 0x1F, Length: 4},
		},
		{
			name: "poll flag and 12-bit length",
			in:   "07_01_00_09_8a_41_11_23_00_00_00_00_00_00_00_00" + string(bytes.Repeat([]byte(" 00"), 0x123)),
			want: Header{MCID: 7, Revision: 1, IID: 9, Type: TypeGetLinkStatus.Response(), Channel: 0x41, Flags: FlagPoll, Length: 0x123},
		},
		{name: "empty", in: "", wantErr: ErrShort},
		{name: "one byte short", in: "00_01_00_01_00_00_00_00_00_00_00_00_00_00_00", wantErr: ErrShort},
		{name: "payload longer than packet", in: "00_01_00_01_00_00_00_08_00_00_00_00_00_00_00_00_00_00_00_00", wantErr: ErrShort},
		{
			name:    "header revision 2",
			in:      "00_02_00_01_00_00_00_00_00_00_00_00_00_00_00_00",
			want:    Header{Revision: 2, IID: 1},
			wantErr: ErrRevision,
		},
		{
			name: "reserved bits ignored",
			in:   "00_01_ff_01_00_00_00_00_ff_ff_ff_ff_ff_ff_ff_ff",
			want: Header{Revision: 1, IID: 1},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParseHeader(hexBytes(t, tt.in))
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("err = %v, want %v", err, tt.wantErr)
			}
			if err == nil && got != tt.want || errors.Is(err, ErrRevision) && got != tt.want {
				t.Fatalf("got %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestHeaderRoundTrip(t *testing.T) {
	h := Header{MCID: 3, Revision: HeaderRevision, IID: 200, Type: TypeEnableChannel, Channel: 0x42, Flags: 0xF, Length: 0xFFF}
	b := make([]byte, HeaderSize+int(h.Length))
	for i := range b {
		b[i] = 0xAA
	}
	h.put(b)
	got, err := ParseHeader(b)
	if err != nil || got != h {
		t.Fatalf("got %+v, %v; want %+v", got, err, h)
	}
	if !bytes.Equal(b[2:3], []byte{0}) || !bytes.Equal(b[8:16], make([]byte, 8)) {
		t.Errorf("reserved bytes not cleared: % x", b[:16])
	}
}

func TestChecksum(t *testing.T) {
	tests := []struct {
		name string
		in   []byte
		want uint32
	}{
		{"empty", nil, 0},
		{"one word", []byte{0x00, 0x01}, 0xFFFFFFFF},
		{"carries beyond 16 bits", []byte{0xFF, 0xFF, 0xFF, 0xFF, 0x00, 0x03}, 0xFFFDFFFF},
		{"odd length counts as high byte", []byte{0x00, 0x00, 0x01}, 0xFFFFFF00},
	}
	for _, tt := range tests {
		if got := Checksum(tt.in); got != tt.want {
			t.Errorf("%s: Checksum = %#08x, want %#08x", tt.name, got, tt.want)
		}
	}
}

// The command packets below were derived by hand from the layouts of DSP0222
// Tables 10, 24, 26, 41, 66 and 72 and their checksums computed with a
// separate script, not with this package.
var commandVectors = []struct {
	name string
	ch   ChannelID
	iid  uint8
	req  Request
	want string
}{
	{
		"clear initial state", NewChannelID(0, 0), 1, ClearInitialState{},
		"00_01_00_01_00_00_00_00_00_00_00_00_00_00_00_00_ff_ff_ff_fe",
	},
	{
		"select package, no arbitration", NewPackageID(0), 2, SelectPackage{DisableHWArbitration: true},
		"00_01_00_02_01_1f_00_04_00_00_00_00_00_00_00_00_00_00_00_01_ff_ff_fe_d9",
	},
	{
		"set MAC address", NewChannelID(0, 0), 3, SetMACAddress{Addr: [6]byte{0xd8, 0x5e, 0xd3, 0x12, 0x3f, 0x14}, Index: 1, Kind: AddrUnicast, Enable: true},
		"00_01_00_03_0e_00_00_08_00_00_00_00_00_00_00_00_d8_5e_d3_12_3f_14_01_01_ff_fe_06_6f",
	},
	{
		"enable broadcast filter", NewChannelID(0, 0), 4, EnableBroadcastFilter{Settings: BroadcastARP | BroadcastDHCPClient},
		"00_01_00_04_10_00_00_04_00_00_00_00_00_00_00_00_00_00_00_03_ff_ff_ef_f4",
	},
	{
		"AEN enable", NewChannelID(0, 0), 5, AENEnable{Control: AENLinkStatusChange | AENConfigRequired | AENHostDriverStatus},
		"00_01_00_05_08_00_00_08_00_00_00_00_00_00_00_00_00_00_00_00_00_00_00_07_ff_ff_f7_eb",
	},
}

func TestEncodeCommandVectors(t *testing.T) {
	for _, v := range commandVectors {
		t.Run(v.name, func(t *testing.T) {
			want := hexBytes(t, v.want)
			buf := make([]byte, 64)
			n, err := EncodeCommand(buf, v.ch, v.iid, v.req)
			if err != nil || !bytes.Equal(buf[:n], want) {
				t.Fatalf("EncodeCommand = % x, %v\nwant % x", buf[:n], err, want)
			}
			h, payload, err := ParseCommand(want)
			if err != nil || h.Type != v.req.Type() || h.Channel != v.ch || h.IID != v.iid {
				t.Fatalf("ParseCommand = %+v, % x, %v", h, payload, err)
			}
		})
	}
}

// payloads of the commands without a vector above, derived from the tables
// named in the request.
func TestRequestPayloads(t *testing.T) {
	tests := []struct {
		name string
		req  Request
		typ  Type
		want string
	}{
		{"clear initial state", ClearInitialState{}, 0x00, ""},
		{"select package with delayed response", SelectPackage{DelayedResponse: true}, 0x01, "00_00_00_02"},
		{"deselect package", DeselectPackage{}, 0x02, ""},
		{"enable channel", EnableChannel{}, 0x03, ""},
		{"disable channel, allow link down", DisableChannel{AllowLinkDown: true}, 0x04, "00_00_00_01"},
		{"reset channel", ResetChannel{}, 0x05, "00_00_00_00"},
		{"enable network tx", EnableChannelNetworkTX{}, 0x06, ""},
		{"disable network tx", DisableChannelNetworkTX{}, 0x07, ""},
		{"AEN enable with MC ID", AENEnable{MCID: 9, Control: 0x80000001}, 0x08, "00_00_00_09_80_00_00_01"},
		{"set link, autoneg 10/100 full", SetLink{Settings: LinkAutoNegotiation | Link10Mbps | Link100Mbps | LinkFullDuplex, OEM: 5}, 0x09, "00_00_02_07_00_00_00_05"},
		{"get link status", GetLinkStatus{}, 0x0A, ""},
		{"set VLAN filter", SetVLANFilter{Tag: 0x6064, Index: 2, Enable: true}, 0x0B, "00_00_60_64_00_00_02_01"},
		{"enable VLAN", EnableVLAN{Mode: VLANAndNone}, 0x0C, "00_00_00_02"},
		{"disable VLAN", DisableVLAN{}, 0x0D, ""},
		{"set multicast MAC address, disable", SetMACAddress{Addr: [6]byte{1, 0, 0x5e, 0, 0, 0xfb}, Index: 3, Kind: AddrMulticast}, 0x0E, "01_00_5e_00_00_fb_03_20"},
		{"enable broadcast filter", EnableBroadcastFilter{Settings: 0x0F}, 0x10, "00_00_00_0f"},
		{"disable broadcast filter", DisableBroadcastFilter{}, 0x11, ""},
		{"enable global multicast filter", EnableGlobalMulticastFilter{Settings: MulticastIPv6NeighborSolicitation | MulticastMDNSv6}, 0x12, "00_00_01_20"},
		{"disable global multicast filter", DisableGlobalMulticastFilter{}, 0x13, ""},
		{"set flow control, both ways", SetFlowControl{Mode: FlowControlBidirectional}, 0x14, "00_00_00_03"},
		{"get version ID", GetVersionID{}, 0x15, ""},
		{"get capabilities", GetCapabilities{}, 0x16, ""},
		{"get parameters", GetParameters{}, 0x17, ""},
		{"get controller statistics", GetControllerStatistics{}, 0x18, ""},
		{"get NC-SI statistics", GetNCSIStatistics{}, 0x19, ""},
		{"get pass-through statistics", GetPassthroughStatistics{}, 0x1A, ""},
		{"get package status", GetPackageStatus{}, 0x1B, ""},
		{"OEM", OEM{ManufacturerID: 343, Data: []byte{1, 2, 3}}, 0x50, "00_00_01_57_01_02_03"},
		{"raw", Raw{Typ: 0x51, Payload: []byte{9}}, 0x51, "09"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.req.Type() != tt.typ {
				t.Errorf("Type = %#02x, want %#02x", uint8(tt.req.Type()), uint8(tt.typ))
			}
			got := tt.req.AppendPayload(nil)
			want := hexBytes(t, tt.want)
			if !bytes.Equal(got, want) {
				t.Fatalf("payload = % x, want % x", got, want)
			}
			pkt, err := AppendCommand(nil, 0x21, 7, tt.req)
			if err != nil {
				t.Fatal(err)
			}
			if len(pkt) != wireSize(len(want)) || len(pkt)%4 != 0 {
				t.Errorf("packet is %d bytes for a payload of %d", len(pkt), len(want))
			}
			h, payload, err := ParseCommand(pkt)
			if err != nil || h.Type != tt.typ || h.Channel != 0x21 || h.IID != 7 || !bytes.Equal(payload, want) {
				t.Fatalf("ParseCommand = %+v, % x, %v", h, payload, err)
			}
		})
	}
}

func TestEncodeCommandLimits(t *testing.T) {
	big := Raw{Typ: 0x51, Payload: make([]byte, MaxPayload+1)}
	if _, err := AppendCommand([]byte{1}, 0, 1, big); !errors.Is(err, ErrPayloadTooLong) {
		t.Errorf("oversize payload: err = %v", err)
	}
	if n, err := EncodeCommand(make([]byte, 19), 0, 1, ClearInitialState{}); !errors.Is(err, ErrBufferTooSmall) || n != 0 {
		t.Errorf("19 byte buffer: %d, %v", n, err)
	}
	if n, err := EncodeCommand(make([]byte, 20), 0, 1, ClearInitialState{}); err != nil || n != 20 {
		t.Errorf("20 byte buffer: %d, %v", n, err)
	}
	largest := Raw{Typ: 0x51, Payload: make([]byte, MaxPayload)}
	pkt, err := AppendCommand(nil, 0, 1, largest)
	if err != nil || len(pkt) != 1500 {
		t.Errorf("largest packet: %d bytes, %v", len(pkt), err)
	}
}

func TestEncodeDoesNotAllocate(t *testing.T) {
	buf := make([]byte, 64)
	req := SetMACAddress{Addr: [6]byte{2, 0, 0, 0, 0, 1}, Index: 1, Enable: true}
	var iface Request = req
	allocs := testing.AllocsPerRun(100, func() {
		if _, err := EncodeCommand(buf, 0, 1, iface); err != nil {
			t.Fatal(err)
		}
	})
	if allocs != 0 {
		t.Errorf("EncodeCommand allocates %v times", allocs)
	}
}

func TestChecksumVerification(t *testing.T) {
	good := hexBytes(t, "00_01_00_02_01_1f_00_04_00_00_00_00_00_00_00_00_00_00_00_01_ff_ff_fe_d9")
	tests := []struct {
		name   string
		mutate func(b []byte) []byte
		want   error
	}{
		{"unchanged", func(b []byte) []byte { return b }, nil},
		{"zero checksum means none", func(b []byte) []byte { copy(b[20:], []byte{0, 0, 0, 0}); return b }, nil},
		{"flipped payload bit", func(b []byte) []byte { b[19] ^= 0x10; return b }, ErrChecksum},
		{"flipped checksum bit", func(b []byte) []byte { b[23] ^= 1; return b }, ErrChecksum},
		{"checksum missing", func(b []byte) []byte { return b[:20] }, ErrShort},
		{"checksum cut", func(b []byte) []byte { return b[:23] }, ErrShort},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b := tt.mutate(bytes.Clone(good))
			_, _, err := ParseCommand(b)
			if !errors.Is(err, tt.want) {
				t.Fatalf("err = %v, want %v", err, tt.want)
			}
		})
	}
}
