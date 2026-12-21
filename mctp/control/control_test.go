// SPDX-License-Identifier: Apache-2.0 OR MIT
// Copyright (c) The Kyanite Authors

package control

import (
	"bytes"
	"errors"
	"testing"

	"src.kyanite.computer/dmtf/mctp"
)

func TestHeader(t *testing.T) {
	for _, tt := range []struct {
		h Header
		b []byte
	}{
		{Header{Request: true, InstanceID: 0, Command: GetEndpointID}, []byte{0x80, 0x02}},
		{Header{Request: true, Datagram: true, InstanceID: 0x1F, Command: SetEndpointID}, []byte{0xDF, 0x01}},
		{Header{InstanceID: 5, Command: GetVersionSupport}, []byte{0x05, 0x04}},
	} {
		b, err := tt.h.Append(nil)
		if err != nil || !bytes.Equal(b, tt.b) {
			t.Errorf("%+v: % x, %v; want % x", tt.h, b, err, tt.b)
		}
		h, err := ParseHeader(tt.b)
		if err != nil || h != tt.h {
			t.Errorf("ParseHeader(% x) = %+v, %v", tt.b, h, err)
		}
	}
	// The reserved bit 5 is ignored.
	if h, _ := ParseHeader([]byte{0xA3, 0x05}); h != (Header{Request: true, InstanceID: 3, Command: GetMessageTypeSupport}) {
		t.Errorf("reserved bit: %+v", h)
	}
	if _, err := ParseHeader([]byte{0x80}); !errors.Is(err, ErrShort) {
		t.Errorf("short header: %v", err)
	}
	if _, err := (Header{InstanceID: 32}).Append(nil); !errors.Is(err, ErrInstanceID) {
		t.Errorf("instance ID 32: %v", err)
	}
}

// The examples of DSP0236 1.4.0 13.7.2.
func TestVersionEncoding(t *testing.T) {
	for _, tt := range []struct {
		major, minor, update int
		alpha                byte
		v                    Version
		s                    string
	}{
		{1, 1, 0, 0, 0xF1F1F000, "1.1.0"},
		{3, 1, NoUpdate, 0, 0xF3F1FF00, "3.1"},
		{1, 0, NoUpdate, 'a', 0xF1F0FF61, "1.0a"},
		{3, 7, 10, 'a', 0xF3F71061, "3.7.10a"},
		{10, 11, 7, 0, 0x1011F700, "10.11.7"},
	} {
		v, err := NewVersion(tt.major, tt.minor, tt.update, tt.alpha)
		if err != nil || v != tt.v {
			t.Errorf("NewVersion(%d, %d, %d, %q) = %#08x, %v; want %#08x", tt.major, tt.minor, tt.update, tt.alpha, uint32(v), err, uint32(tt.v))
		}
		if s := tt.v.String(); s != tt.s {
			t.Errorf("%#08x: %q, want %q", uint32(tt.v), s, tt.s)
		}
	}
	for _, bad := range [][4]int{{100, 0, 0, 0}, {-1, 0, 0, 0}, {1, 100, 0, 0}, {1, 0, 100, 0}, {1, 0, -2, 0}, {1, 0, 0, '1'}} {
		if _, err := NewVersion(bad[0], bad[1], bad[2], byte(bad[3])); !errors.Is(err, ErrInvalidField) {
			t.Errorf("NewVersion%v: %v", bad, err)
		}
	}
	for _, v := range []Version{0xFAF0FF00, 0xF1A0FF00, 0xF1F0AB00} {
		if _, _, _, _, ok := v.Parts(); ok {
			t.Errorf("%#08x decoded as BCD", uint32(v))
		}
		if s := v.String(); s[:2] != "0x" {
			t.Errorf("%#08x: %q", uint32(v), s)
		}
	}
}

// DSP0236 1.4.0 13.7.3 and 13.7.4 list the same five entries for the base
// specification and the control protocol.
func TestBaseVersions(t *testing.T) {
	want := []string{"1.0", "1.1", "1.2", "1.3", "1.4.0"}
	for i, v := range baseVersions {
		if v.String() != want[i] {
			t.Errorf("entry %d: %v, want %s", i+1, v, want[i])
		}
	}
	if baseVersions[0] != 0xF1F0FF00 || baseVersions[4] != 0xF1F4F000 {
		t.Errorf("encoding: %#08x %#08x", uint32(baseVersions[0]), uint32(baseVersions[4]))
	}
}

func TestStrings(t *testing.T) {
	for _, tt := range []struct {
		got, want string
	}{
		{SetEndpointID.String(), "Set Endpoint ID"},
		{QueryDeviceType.String(), "Query MCTP Device Type"},
		{Command(0x16).String(), "command 0x16"},
		{Command(0xF3).String(), "transport specific 0xf3"},
		{CodeUnsupportedCommand.String(), "ERROR_UNSUPPORTED_CMD"},
		{CompletionCode(0x80).String(), "completion code 0x80"},
		{UUID{0x12, 0x34, 0x56, 0x78, 0x9A, 0xBC, 0xDE, 0xF0, 0x01, 0x23, 0x45, 0x67, 0x89, 0xAB, 0xCD, 0xEF}.String(), "12345678-9abc-def0-0123-456789abcdef"},
		{(&CompletionError{Command: GetEndpointUUID, Code: CodeUnsupportedCommand}).Error(), "control: Get Endpoint UUID: ERROR_UNSUPPORTED_CMD"},
	} {
		if tt.got != tt.want {
			t.Errorf("%q, want %q", tt.got, tt.want)
		}
	}
	for _, c := range []CompletionCode{CodeSuccess, CodeError, CodeInvalidData, CodeInvalidLength, CodeNotReady, CodeDelayedResponse} {
		if s := c.String(); s == "" || s[0] == 'c' {
			t.Errorf("%d: %q", c, s)
		}
	}
}

// Request bodies from DSP0236 Table 12 to Table 22, Table 28 to Table 31
// and Table 39.
func TestRequestVectors(t *testing.T) {
	for _, tt := range []struct {
		req Request
		iid uint8
		b   []byte
	}{
		{SetEndpointIDRequest{Operation: OpSetEID, EID: 0x0A}, 1, []byte{0x81, 0x01, 0x00, 0x0A}},
		{SetEndpointIDRequest{Operation: OpForceEID, EID: 0x0B}, 2, []byte{0x82, 0x01, 0x01, 0x0B}},
		{GetEndpointIDRequest{}, 0, []byte{0x80, 0x02}},
		{GetEndpointUUIDRequest{}, 3, []byte{0x83, 0x03}},
		{GetVersionSupportRequest{MessageType: VersionBase}, 4, []byte{0x84, 0x04, 0xFF}},
		{GetMessageTypeSupportRequest{}, 5, []byte{0x85, 0x05}},
		{GetVendorDefinedMessageSupportRequest{Selector: 1}, 6, []byte{0x86, 0x06, 0x01}},
		{ResolveEndpointIDRequest{Target: 0x20}, 7, []byte{0x87, 0x07, 0x20}},
		{PrepareForEndpointDiscoveryRequest{}, 9, []byte{0x89, 0x0B}},
		{EndpointDiscoveryRequest{}, 10, []byte{0x8A, 0x0C}},
		{DiscoveryNotifyRequest{}, 11, []byte{0x8B, 0x0D}},
		{GetNetworkIDRequest{}, 8, []byte{0x88, 0x0E}},
		{QueryEndpointAdvancedCapabilitiesRequest{}, 31, []byte{0x9F, 0x15}},
	} {
		b, err := AppendRequest(nil, tt.iid, tt.req)
		if err != nil || !bytes.Equal(b, tt.b) {
			t.Errorf("%v: % x, %v; want % x", tt.req.Command(), b, err, tt.b)
		}
	}
	if b, err := AppendRequest([]byte{9}, 32, GetEndpointIDRequest{}); !errors.Is(err, ErrInstanceID) || len(b) != 1 {
		t.Errorf("instance ID 32: % x, %v", b, err)
	}
	if b, err := AppendRequest([]byte{9}, 0, longRequest{}); !errors.Is(err, ErrTooLong) || !bytes.Equal(b, []byte{9}) {
		t.Errorf("long request: % x, %v", b, err)
	}
}

type longRequest struct{}

func (longRequest) Command() Command           { return Command(0xF0) }
func (longRequest) AppendData(d []byte) []byte { return append(d, make([]byte, MaxMessage-1)...) }

func TestParseRequests(t *testing.T) {
	if r, err := ParseSetEndpointIDRequest([]byte{0xFD, 0x0A}); err != nil || r != (SetEndpointIDRequest{OpForceEID, 0x0A}) {
		t.Errorf("reserved operation bits: %+v, %v", r, err)
	}
	if r, err := ParseSetEndpointIDRequest([]byte{0x02, 0x00}); err != nil || r.Operation != OpResetEID {
		t.Errorf("reset ignores the EID: %+v, %v", r, err)
	}
	for _, eid := range []byte{0x00, 0x03, 0xFF} {
		if _, err := ParseSetEndpointIDRequest([]byte{0x00, eid}); !errors.Is(err, ErrInvalidField) {
			t.Errorf("set EID %#x: %v", eid, err)
		}
	}
	for _, b := range [][]byte{nil, {0}, {0, 0x0A, 0}} {
		if _, err := ParseSetEndpointIDRequest(b); !errors.Is(err, ErrLength) {
			t.Errorf("Set Endpoint ID % x: %v", b, err)
		}
	}
	for name, parse := range map[string]func([]byte) error{
		"version":  func(b []byte) error { _, err := ParseGetVersionSupportRequest(b); return err },
		"vendor":   func(b []byte) error { _, err := ParseGetVendorDefinedMessageSupportRequest(b); return err },
		"resolve":  func(b []byte) error { _, err := ParseResolveEndpointIDRequest(b); return err },
		"assigned": func(b []byte) error { _, err := ParseEIDAssignment(b); return err },
	} {
		if err := parse([]byte{1, 2, 3, 4}); !errors.Is(err, ErrLength) {
			t.Errorf("%s with 4 bytes: %v", name, err)
		}
	}
}

func TestResponses(t *testing.T) {
	r, err := ParseResponse([]byte{0x03, 0x02, 0x00, 0x09, 0x00, 0x00})
	if err != nil || r.Command != GetEndpointID || r.InstanceID != 3 || r.Code != CodeSuccess || len(r.Data) != 3 || r.Err() != nil {
		t.Fatalf("%+v, %v", r, err)
	}
	r, _ = ParseResponse([]byte{0x00, 0x03, 0x05})
	var ce *CompletionError
	if !errors.As(r.Err(), &ce) || ce.Command != GetEndpointUUID || ce.Code != CodeUnsupportedCommand {
		t.Errorf("error response: %v", r.Err())
	}
	for _, tt := range []struct {
		b   []byte
		err error
	}{
		{[]byte{0x00}, ErrShort},
		{[]byte{0x00, 0x02}, ErrShort},
		{[]byte{0x80, 0x02, 0x00}, ErrNotResponse},
		{[]byte{0x40, 0x02, 0x00}, ErrNotResponse},
	} {
		if _, err := ParseResponse(tt.b); !errors.Is(err, tt.err) {
			t.Errorf("% x: %v, want %v", tt.b, err, tt.err)
		}
	}
	if _, err := AppendResponse(nil, Header{InstanceID: 40}, CodeSuccess); !errors.Is(err, ErrInstanceID) {
		t.Errorf("instance ID 40: %v", err)
	}
}

// Response data from DSP0236 Tables 14 to 22, 31 and 39, encoded and decoded.
func TestResponseData(t *testing.T) {
	type appender interface{ AppendData([]byte) []byte }
	vs := VersionSupport{N: 2, Versions: [MaxVersions]Version{0xF1F0FF00, 0xF1F3F100}}
	mt := MessageTypes{N: 3, Types: [MaxMessageTypes]mctp.MessageType{mctp.TypePLDM, mctp.TypeNCSI, mctp.TypeSPDM}}
	for _, tt := range []struct {
		name  string
		v     appender
		b     []byte
		parse func([]byte) (any, error)
	}{
		{"assignment", EIDAssignment{Status: AssignmentRejected, Pool: PoolAllocated, EID: 0x0A, PoolSize: 4}, []byte{0x12, 0x0A, 0x04},
			func(b []byte) (any, error) { return ParseEIDAssignment(b) }},
		{"endpoint", EndpointInfo{EID: 0x09, Type: BusOwner, IDType: StaticEIDChanged, Medium: 1}, []byte{0x09, 0x13, 0x01},
			func(b []byte) (any, error) { return ParseEndpointInfo(b) }},
		{"versions", &vs, []byte{0x02, 0xF1, 0xF0, 0xFF, 0x00, 0xF1, 0xF3, 0xF1, 0x00},
			func(b []byte) (any, error) { v, err := ParseVersionSupport(b); return &v, err }},
		{"types", &mt, []byte{0x03, 0x01, 0x02, 0x05},
			func(b []byte) (any, error) { m, err := ParseMessageTypes(b); return &m, err }},
		{"resolution", Resolution{Bridge: 0x20, Addr: []byte{0x3A}}, []byte{0x20, 0x3A},
			func(b []byte) (any, error) { return ParseResolution(b) }},
		{"capabilities", AdvancedCapabilities{Assemblies: 2, MaxUnit: 250}, []byte{0x02, 0x00, 0xFA},
			func(b []byte) (any, error) { return ParseAdvancedCapabilities(b) }},
	} {
		b := tt.v.AppendData(nil)
		if !bytes.Equal(b, tt.b) {
			t.Errorf("%s: % x, want % x", tt.name, b, tt.b)
		}
		got, err := tt.parse(tt.b)
		if err != nil {
			t.Errorf("%s: %v", tt.name, err)
			continue
		}
		if b := got.(appender).AppendData(nil); !bytes.Equal(b, tt.b) {
			t.Errorf("%s: decoded and encoded again as % x", tt.name, b)
		}
		if _, err := tt.parse(tt.b[:len(tt.b)-1]); err == nil && tt.name != "resolution" {
			t.Errorf("%s: truncated data accepted", tt.name)
		}
	}
	if l := vs.List(); len(l) != 2 || l[1].String() != "1.3.1" {
		t.Errorf("versions %v", l)
	}
	if l := mt.List(); len(l) != 3 || l[2] != mctp.TypeSPDM {
		t.Errorf("types %v", l)
	}
	u := UUID{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16}
	if got, err := ParseUUID(u[:]); err != nil || got != u {
		t.Errorf("UUID: %v, %v", got, err)
	}
	for _, tt := range []struct {
		name string
		err  error
	}{
		{"uuid", func() error { _, err := ParseUUID(u[:15]); return err }()},
		{"no versions byte", func() error { _, err := ParseVersionSupport(nil); return err }()},
		{"no types byte", func() error { _, err := ParseMessageTypes(nil); return err }()},
		{"no bridge", func() error { _, err := ParseResolution(nil); return err }()},
		{"versions past one packet", func() error {
			_, err := ParseVersionSupport(append([]byte{MaxVersions + 1}, make([]byte, 4*(MaxVersions+1))...))
			return err
		}()},
		{"types past one packet", func() error {
			_, err := ParseMessageTypes(append([]byte{MaxMessageTypes + 1}, make([]byte, MaxMessageTypes+1)...))
			return err
		}()},
	} {
		if tt.err == nil {
			t.Errorf("%s: accepted", tt.name)
		}
	}
}

// The DMTF's IANA enterprise number is 412 (DSP0236 Table 21).
func TestVendorSet(t *testing.T) {
	for _, tt := range []struct {
		v VendorSet
		b []byte
	}{
		{VendorSet{Next: 1, Format: VendorPCI, VendorID: 0x8086, Value: 0x0102}, []byte{0x01, 0x00, 0x80, 0x86, 0x01, 0x02}},
		{VendorSet{Next: NoMoreSets, Format: VendorIANA, VendorID: 412, Value: 7}, []byte{0xFF, 0x01, 0x00, 0x00, 0x01, 0x9C, 0x00, 0x07}},
	} {
		b, err := tt.v.AppendData(nil)
		if err != nil || !bytes.Equal(b, tt.b) {
			t.Errorf("%+v: % x, %v", tt.v, b, err)
		}
		if v, err := ParseVendorSet(tt.b); err != nil || v != tt.v {
			t.Errorf("% x: %+v, %v", tt.b, v, err)
		}
		if _, err := ParseVendorSet(tt.b[:len(tt.b)-1]); !errors.Is(err, ErrLength) {
			t.Errorf("truncated: %v", err)
		}
	}
	for _, v := range []VendorSet{{Format: VendorPCI, VendorID: 0x10000}, {Format: 2}} {
		if b, err := v.AppendData([]byte{9}); !errors.Is(err, ErrInvalidField) || !bytes.Equal(b, []byte{9}) {
			t.Errorf("%+v: % x, %v", v, b, err)
		}
	}
	if _, err := ParseVendorSet([]byte{0xFF, 0x02, 0, 0}); !errors.Is(err, ErrInvalidField) {
		t.Errorf("unknown format: %v", err)
	}
	if _, err := ParseVendorSet([]byte{0xFF}); !errors.Is(err, ErrShort) {
		t.Errorf("one byte: %v", err)
	}
}
