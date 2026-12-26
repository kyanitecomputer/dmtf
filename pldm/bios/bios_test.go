// SPDX-License-Identifier: Apache-2.0 OR MIT
// Copyright (c) The Kyanite Authors

package bios

import (
	"bytes"
	"errors"
	"testing"
	"time"

	"src.kyanite.computer/dmtf/pldm"
	"src.kyanite.computer/dmtf/pldm/base"
)

// Payloads generated with encode_get_date_time_resp and
// encode_set_date_time_req of OpenBMC libpldm d83b4477.
var (
	newYearsEve = DateTime{Year: 2026, Month: 12, Day: 31, Hour: 23, Minute: 58, Second: 59}
	getResponse = []byte{0x00, 0x59, 0x58, 0x23, 0x31, 0x12, 0x26, 0x20}

	leapDay    = DateTime{Year: 2028, Month: 2, Day: 29, Hour: 5, Minute: 6, Second: 7}
	setRequest = []byte{0x07, 0x06, 0x05, 0x29, 0x02, 0x28, 0x20}
)

func TestSetDateTimeRequest(t *testing.T) {
	var dst [8]byte
	n, err := SetDateTimeRequest{DateTime: leapDay}.Encode(dst[:])
	if err != nil || !bytes.Equal(dst[:n], setRequest) {
		t.Errorf("Encode() = % x, %v; want % x", dst[:n], err, setRequest)
	}
	if r, err := ParseSetDateTimeRequest(setRequest); err != nil || r.DateTime != leapDay {
		t.Errorf("parsed %+v, %v; want %+v", r, err, leapDay)
	}
	for n := range len(setRequest) + 2 {
		if n == len(setRequest) {
			continue
		}
		if _, err := ParseSetDateTimeRequest(make([]byte, n)); !errors.Is(err, ErrLength) {
			t.Errorf("%d bytes: %v, want ErrLength", n, err)
		}
	}
	if _, err := (SetDateTimeRequest{DateTime: leapDay}).Encode(dst[:6]); !errors.Is(err, pldm.ErrShortBuffer) {
		t.Errorf("short buffer: %v, want ErrShortBuffer", err)
	}
}

func TestGetDateTimeResponse(t *testing.T) {
	tests := []struct {
		name string
		r    GetDateTimeResponse
		b    []byte
	}{
		{"time", GetDateTimeResponse{DateTime: newYearsEve}, getResponse},
		{"no time", GetDateTimeResponse{CompletionCode: NoDateTimeInfoAvailable}, []byte{0x8A}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var dst [8]byte
			n, err := tt.r.Encode(dst[:])
			if err != nil || !bytes.Equal(dst[:n], tt.b) {
				t.Errorf("Encode() = % x, %v; want % x", dst[:n], err, tt.b)
			}
			if r, err := ParseGetDateTimeResponse(tt.b); err != nil || r != tt.r {
				t.Errorf("parsed %+v, %v; want %+v", r, err, tt.r)
			}
			if _, err := tt.r.Encode(dst[:len(tt.b)-1]); !errors.Is(err, pldm.ErrShortBuffer) {
				t.Errorf("short buffer: %v, want ErrShortBuffer", err)
			}
			for n := range tt.b {
				if _, err := ParseGetDateTimeResponse(tt.b[:n]); !errors.Is(err, ErrLength) {
					t.Errorf("%d bytes: %v, want ErrLength", n, err)
				}
			}
		})
	}
	if _, err := ParseGetDateTimeResponse(append(bytes.Clone(getResponse), 0)); !errors.Is(err, ErrLength) {
		t.Errorf("trailing byte: %v, want ErrLength", err)
	}
	// What follows an error code is ignored (DSP0240 8.2).
	if r, err := ParseGetDateTimeResponse([]byte{0x8A, 0xFF}); err != nil || r.CompletionCode != 0x8A {
		t.Errorf("error with data: %+v, %v", r, err)
	}
}

// Ranges from DSP0247 1.0.0, Tables 44 and 45.
func TestDateTimeRange(t *testing.T) {
	tests := []struct {
		name string
		d    DateTime
		ok   bool
	}{
		{"first", DateTime{0, 1, 1, 0, 0, 0}, true},
		{"last", DateTime{9999, 12, 31, 23, 59, 59}, true},
		{"zero value", DateTime{}, false},
		{"year", DateTime{10000, 1, 1, 0, 0, 0}, false},
		{"month 0", DateTime{2026, 0, 1, 0, 0, 0}, false},
		{"month 13", DateTime{2026, 13, 1, 0, 0, 0}, false},
		{"day 0", DateTime{2026, 1, 0, 0, 0, 0}, false},
		{"day 32", DateTime{2026, 1, 32, 0, 0, 0}, false},
		{"hour", DateTime{2026, 1, 1, 24, 0, 0}, false},
		{"minute", DateTime{2026, 1, 1, 0, 60, 0}, false},
		{"leap second", DateTime{2026, 12, 31, 23, 59, 60}, false},
		{"April 31", DateTime{2026, 4, 31, 0, 0, 0}, false},
		{"no leap day", DateTime{2026, 2, 29, 0, 0, 0}, false},
		{"leap day", DateTime{2000, 2, 29, 0, 0, 0}, true},
	}
	for _, tt := range tests {
		var want error
		if !tt.ok {
			want = ErrDateTime
		}
		var dst [8]byte
		if _, err := (SetDateTimeRequest{DateTime: tt.d}).Encode(dst[:]); !errors.Is(err, want) {
			t.Errorf("%s: request %v, want %v", tt.name, err, want)
		}
		if _, err := (GetDateTimeResponse{DateTime: tt.d}).Encode(dst[:]); !errors.Is(err, want) {
			t.Errorf("%s: response %v, want %v", tt.name, err, want)
		}
	}
}

func TestParseInvalidDateTime(t *testing.T) {
	for _, tt := range []struct {
		name  string
		index int
		value byte
	}{
		{"second", 0, 0x60},
		{"minute", 1, 0x60},
		{"hour", 2, 0x24},
		{"day", 3, 0x30}, // February 30
		{"month", 4, 0x13},
		{"low nibble", 0, 0x0A},
		{"high nibble", 6, 0xA0},
	} {
		b := bytes.Clone(setRequest)
		b[tt.index] = tt.value
		if _, err := ParseSetDateTimeRequest(b); !errors.Is(err, ErrDateTime) {
			t.Errorf("%s: %v, want ErrDateTime", tt.name, err)
		}
		if _, err := ParseGetDateTimeResponse(append([]byte{0}, b...)); !errors.Is(err, ErrDateTime) {
			t.Errorf("%s in a response: %v, want ErrDateTime", tt.name, err)
		}
	}
	// December 31 exists in 2100, which A0h would mean if it were a number.
	b := bytes.Clone(getResponse)
	b[6] = 0xA0
	if _, err := ParseGetDateTimeResponse(b); !errors.Is(err, ErrDateTime) {
		t.Errorf("high nibble of the year: %v, want ErrDateTime", err)
	}
}

func TestTimeConversion(t *testing.T) {
	zone := time.FixedZone("", 8*60*60)
	utc := time.Date(2026, 12, 31, 15, 58, 59, 999, time.UTC)
	if d := FromTime(utc.In(zone)); d != newYearsEve {
		t.Errorf("FromTime = %+v, want %+v", d, newYearsEve)
	}
	if got := newYearsEve.Time(zone); !got.Equal(utc.Truncate(time.Second)) {
		t.Errorf("Time = %v, want %v", got, utc)
	}
}

func TestResponder(t *testing.T) {
	known := true
	now := newYearsEve
	var setBy pldm.Peer
	get := func() (DateTime, bool) { return now, known }
	set := func(from pldm.Peer, d DateTime) pldm.CompletionCode {
		setBy, now = from, d
		return pldm.Success
	}
	var full, readOnly Responder
	if err := full.Init(ResponderConfig{Get: get, Set: set}); err != nil {
		t.Fatal(err)
	}
	if err := readOnly.Init(ResponderConfig{Get: get}); err != nil {
		t.Fatal(err)
	}
	if err := new(Responder).Init(ResponderConfig{Set: set}); !errors.Is(err, ErrConfig) {
		t.Errorf("Set without Get: %v, want ErrConfig", err)
	}

	leapDayResponse := append([]byte{0}, setRequest...)
	steps := []struct {
		name    string
		r       *Responder
		unknown bool
		cmd     byte
		b       []byte
		want    []byte
	}{
		{name: "get", r: &full, cmd: 0x0C, want: getResponse},
		{name: "get length", r: &full, cmd: 0x0C, b: []byte{0}, want: []byte{0x03}},
		{name: "no time", r: &full, unknown: true, cmd: 0x0C, want: []byte{0x8A}},
		{name: "set length", r: &full, cmd: 0x0D, b: setRequest[:6], want: []byte{0x03}},
		{name: "set invalid", r: &full, cmd: 0x0D, b: make([]byte, 7), want: []byte{0x02}},
		{name: "set unsupported", r: &readOnly, cmd: 0x0D, b: setRequest, want: []byte{0x05}},
		{name: "unchanged", r: &full, cmd: 0x0C, want: getResponse},
		{name: "set", r: &full, cmd: 0x0D, b: setRequest, want: []byte{0x00}},
		{name: "changed", r: &readOnly, cmd: 0x0C, want: leapDayResponse},
		{name: "GetBIOSTable", r: &full, cmd: 0x01, want: []byte{0x05}},
	}
	for _, s := range steps {
		known = !s.unknown
		m, err := pldm.NewMessage(append([]byte{0x80, 0x03, s.cmd}, s.b...))
		if err != nil {
			t.Fatal(err)
		}
		var payload [GetDateTimeResponseSize]byte
		if n := s.r.HandlePLDM(5, m, payload[:]); !bytes.Equal(payload[:n], s.want) {
			t.Fatalf("%s: % x, want % x", s.name, payload[:n], s.want)
		}
	}
	if setBy != 5 {
		t.Errorf("set by peer %d, want 5", setBy)
	}

	known, now = true, DateTime{}
	m, err := pldm.NewMessage([]byte{0x80, 0x03, 0x0C})
	if err != nil {
		t.Fatal(err)
	}
	var payload [GetDateTimeResponseSize]byte
	if n := full.HandlePLDM(5, m, payload[:]); n != 1 || payload[0] != byte(pldm.Error) {
		t.Errorf("invalid clock: % x, want an error", payload[:n])
	}
	datagram, err := pldm.NewMessage(append([]byte{0xC0, 0x03, 0x0D}, setRequest...))
	if err != nil {
		t.Fatal(err)
	}
	if n := full.HandlePLDM(5, datagram, nil); n != 0 || now != (DateTime{}) {
		t.Errorf("datagram: %d, time %+v", n, now)
	}
}

// A host finds out that the management controller takes the time and sets it.
func TestHostSetsTime(t *testing.T) {
	start := time.Unix(1000, 0)
	var clock DateTime
	var dateTime Responder
	if err := dateTime.Init(ResponderConfig{
		Get: func() (DateTime, bool) { return clock, clock != DateTime{} },
		Set: func(_ pldm.Peer, d DateTime) pldm.CompletionCode { clock = d; return pldm.Success },
	}); err != nil {
		t.Fatal(err)
	}
	support := base.TypeSupport{Type: pldm.TypeBIOS, Version: Version}
	support.Commands.Add(CmdGetDateTime)
	support.Commands.Add(CmdSetDateTime)
	var discovery base.Responder
	if err := discovery.Init(base.ResponderConfig{Types: []base.TypeSupport{support}}); err != nil {
		t.Fatal(err)
	}
	var bmc pldm.Responder
	if err := bmc.Init(pldm.ResponderConfig{
		Handlers:    []pldm.TypeHandler{{Type: pldm.TypeBase, Handler: &discovery}, {Type: pldm.TypeBIOS, Handler: &dateTime}},
		Requesters:  1,
		MaxResponse: pldm.HeaderSize + base.GetPLDMCommandsResponseSize,
	}); err != nil {
		t.Fatal(err)
	}
	var host pldm.Requester
	if err := host.Init(pldm.RequesterConfig{Peers: 1}); err != nil {
		t.Fatal(err)
	}
	exchange := func(typ pldm.Type, cmd uint8, payload []byte) []byte {
		t.Helper()
		msg := append(make([]byte, pldm.HeaderSize), payload...)
		if err := host.Request(1, typ, cmd, msg, start); err != nil {
			t.Fatal(err)
		}
		resp, err := bmc.Handle(2, msg, start)
		if err != nil {
			t.Fatal(err)
		}
		m, done, err := host.Receive(1, resp, start)
		if err != nil || !done {
			t.Fatalf("Receive = %v, %v", done, err)
		}
		return m.Payload()
	}

	// GetPLDMCommands for type 3, version 1.0.0.
	c, err := base.ParseGetPLDMCommandsResponse(exchange(pldm.TypeBase, base.CmdGetPLDMCommands, []byte{3, 0x00, 0xF0, 0xF0, 0xF1}))
	if err != nil || !c.Commands.Has(CmdSetDateTime) {
		t.Fatalf("GetPLDMCommands: %+v, %v", c, err)
	}
	if b := exchange(pldm.TypeBIOS, CmdGetDateTime, nil); !bytes.Equal(b, []byte{0x8A}) {
		t.Errorf("before: % x, want 8a", b)
	}
	if b := exchange(pldm.TypeBIOS, CmdSetDateTime, setRequest); !bytes.Equal(b, []byte{0}) {
		t.Errorf("SetDateTime: % x", b)
	}
	if r, err := ParseGetDateTimeResponse(exchange(pldm.TypeBIOS, CmdGetDateTime, nil)); err != nil || r.DateTime != leapDay {
		t.Errorf("after: %+v, %v; want %+v", r, err, leapDay)
	}
}

func TestZeroAllocs(t *testing.T) {
	var dst [8]byte
	if n := testing.AllocsPerRun(100, func() {
		r, err := ParseGetDateTimeResponse(getResponse)
		if err != nil {
			panic(err)
		}
		if _, err := r.Encode(dst[:]); err != nil {
			panic(err)
		}
	}); n != 0 {
		t.Errorf("%v allocations, want 0", n)
	}

	var r Responder
	if err := r.Init(ResponderConfig{
		Get: func() (DateTime, bool) { return leapDay, true },
		Set: func(pldm.Peer, DateTime) pldm.CompletionCode { return pldm.Success },
	}); err != nil {
		t.Fatal(err)
	}
	for _, msg := range [][]byte{
		{0x80, 0x03, CmdGetDateTime},
		append([]byte{0x80, 0x03, CmdSetDateTime}, setRequest...),
	} {
		req, err := pldm.NewMessage(msg)
		if err != nil {
			t.Fatal(err)
		}
		if n := testing.AllocsPerRun(100, func() { r.HandlePLDM(1, req, dst[:]) }); n != 0 || dst[0] != 0 {
			t.Errorf("command %#02x: %v allocations, want 0; completion code %02x", req.Command(), n, dst[0])
		}
	}
}

func FuzzDateTime(f *testing.F) {
	f.Add(setRequest)
	f.Add(getResponse)
	f.Add([]byte{0x8A})
	f.Fuzz(func(t *testing.T, b []byte) {
		var dst [8]byte
		if r, err := ParseSetDateTimeRequest(b); err == nil {
			if n, err := r.Encode(dst[:]); err != nil || !bytes.Equal(dst[:n], b) {
				t.Fatalf("request % x became % x, %v", b, dst[:n], err)
			}
		}
		if r, err := ParseGetDateTimeResponse(b); err == nil {
			if n, err := r.Encode(dst[:]); err != nil || !bytes.Equal(dst[:n], b[:n]) {
				t.Fatalf("response % x became % x, %v", b, dst[:n], err)
			}
		}
	})
}
