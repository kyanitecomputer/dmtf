// SPDX-License-Identifier: Apache-2.0 OR MIT
// Copyright (c) The Kyanite Authors

package base

import (
	"bytes"
	"errors"
	"testing"
	"time"

	"src.kyanite.computer/dmtf/pldm"
)

var biosSupport = TypeSupport{Type: pldm.TypeBIOS, Version: 0xF1F0F000, Commands: commandSet(0x0C, 0x0D)}

func newResponder(t testing.TB) *Responder {
	t.Helper()
	r := new(Responder)
	if err := r.Init(ResponderConfig{TID: 7, Types: []TypeSupport{biosSupport}}); err != nil {
		t.Fatal(err)
	}
	return r
}

func TestResponderConfig(t *testing.T) {
	for _, tt := range []struct {
		name string
		c    ResponderConfig
	}{
		{"TID", ResponderConfig{TID: TIDReserved}},
		{"base", ResponderConfig{Types: []TypeSupport{{Type: pldm.TypeBase}}}},
		{"type", ResponderConfig{Types: []TypeSupport{{Type: 0x40}}}},
		{"twice", ResponderConfig{Types: []TypeSupport{{Type: 1}, {Type: 1}}}},
	} {
		if err := new(Responder).Init(tt.c); !errors.Is(err, ErrConfig) {
			t.Errorf("%s: %v, want ErrConfig", tt.name, err)
		}
	}
}

// Completion codes from DSP0240 1.2.1, Tables 5, 10 and 13.
func TestResponderErrors(t *testing.T) {
	tests := []struct {
		name string
		cmd  byte
		b    []byte
		want byte
	}{
		{"SetTID length", CmdSetTID, nil, 0x03},
		{"SetTID unassigned", CmdSetTID, []byte{0x00}, 0x02},
		{"SetTID reserved", CmdSetTID, []byte{0xFF}, 0x02},
		{"GetTID length", CmdGetTID, []byte{0}, 0x03},
		{"GetPLDMTypes length", CmdGetPLDMTypes, []byte{0}, 0x03},
		{"GetPLDMVersion length", CmdGetPLDMVersion, []byte{0, 0, 0, 0, 1}, 0x03},
		{"GetPLDMVersion operation", CmdGetPLDMVersion, []byte{0, 0, 0, 0, 2, 0}, 0x81},
		{"GetPLDMVersion next part", CmdGetPLDMVersion, []byte{0, 0, 0, 0, 0, 0}, 0x80},
		{"GetPLDMVersion type", CmdGetPLDMVersion, []byte{0, 0, 0, 0, 1, 2}, 0x83},
		{"GetPLDMCommands length", CmdGetPLDMCommands, []byte{0}, 0x03},
		{"GetPLDMCommands type", CmdGetPLDMCommands, []byte{2, 0, 0xF0, 0xF0, 0xF1}, 0x83},
		{"GetPLDMCommands version", CmdGetPLDMCommands, []byte{3, 0, 0xF1, 0xF0, 0xF1}, 0x84},
		{"SelectPLDMVersion", CmdSelectPLDMVersion, []byte{3, 0, 0xF0, 0xF0, 0xF1}, 0x05},
		{"command 0", 0, nil, 0x05},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := newResponder(t)
			req, err := pldm.NewMessage(append([]byte{0x80, 0x00, tt.cmd}, tt.b...))
			if err != nil {
				t.Fatal(err)
			}
			payload := make([]byte, 64)
			if n := r.HandlePLDM(1, req, payload); n != 1 || payload[0] != tt.want {
				t.Errorf("% x, want %02x", payload[:n], tt.want)
			}
			if r.TID() != 7 {
				t.Errorf("TID changed to %d", r.TID())
			}
		})
	}

	r := newResponder(t)
	for _, tt := range []struct {
		msg  []byte
		size int // of the successful response
	}{
		{[]byte{0x80, 0x00, CmdGetPLDMTypes}, GetPLDMTypesResponseSize},
		{[]byte{0x80, 0x00, CmdGetPLDMVersion, 0, 0, 0, 0, 1, 0}, GetPLDMVersionResponseHeaderSize + VersionDataSize(1)},
	} {
		req, err := pldm.NewMessage(tt.msg)
		if err != nil {
			t.Fatal(err)
		}
		for size := 1; size < tt.size; size++ {
			short := make([]byte, size)
			if n := r.HandlePLDM(1, req, short); n != 1 || short[0] != byte(pldm.Error) {
				t.Errorf("command %d, %d bytes: %d, % x; want an error", req.Command(), size, n, short)
			}
		}
		if n := r.HandlePLDM(1, req, make([]byte, tt.size)); n != tt.size {
			t.Errorf("command %d: %d bytes, want %d", req.Command(), n, tt.size)
		}
	}
	datagram, err := pldm.NewMessage([]byte{0xC0, 0x00, CmdSetTID, 9})
	if err != nil {
		t.Fatal(err)
	}
	if n := r.HandlePLDM(1, datagram, nil); n != 0 || r.TID() != 7 {
		t.Errorf("datagram: %d, TID %d", n, r.TID())
	}
}

// The sequence of DSP0240 1.2.1, Figure 6, after a SetTID. The responses for
// type 0 are the libpldm vectors of payloadVectors.
func TestDiscovery(t *testing.T) {
	now := time.Unix(1000, 0)
	handler := newResponder(t)
	var r pldm.Responder
	if err := r.Init(pldm.ResponderConfig{
		Handlers:    []pldm.TypeHandler{{Type: pldm.TypeBase, Handler: handler}},
		Requesters:  1,
		MaxResponse: pldm.HeaderSize + GetPLDMCommandsResponseSize,
	}); err != nil {
		t.Fatal(err)
	}
	var q pldm.Requester
	if err := q.Init(pldm.RequesterConfig{Peers: 1}); err != nil {
		t.Fatal(err)
	}
	exchange := func(cmd uint8, req encoder) []byte {
		t.Helper()
		msg := make([]byte, pldm.HeaderSize, 16)
		if req != nil {
			msg = msg[:16]
			n, err := req.Encode(msg[pldm.HeaderSize:])
			if err != nil {
				t.Fatal(err)
			}
			msg = msg[:pldm.HeaderSize+n]
		}
		if err := q.Request(1, pldm.TypeBase, cmd, msg, now); err != nil {
			t.Fatal(err)
		}
		resp, err := r.Handle(2, msg, now)
		if err != nil {
			t.Fatal(err)
		}
		m, done, err := q.Receive(1, resp, now)
		if err != nil || !done {
			t.Fatalf("Receive = %v, %v", done, err)
		}
		return m.Payload()
	}

	if b := exchange(CmdSetTID, SetTIDRequest{TID: 0x42}); !bytes.Equal(b, []byte{0}) {
		t.Fatalf("SetTID: % x", b)
	}
	if b := exchange(CmdGetTID, nil); !bytes.Equal(b, payloadVectors[1].b) {
		t.Errorf("GetTID: % x", b)
	}
	types, err := ParseGetPLDMTypesResponse(exchange(CmdGetPLDMTypes, nil))
	if want := typeSet(pldm.TypeBase, pldm.TypeBIOS); err != nil || types.Types != want {
		t.Fatalf("GetPLDMTypes: %+v, %v", types, err)
	}
	if b := exchange(CmdGetPLDMVersion, GetPLDMVersionRequest{Operation: GetFirstPart}); !bytes.Equal(b, payloadVectors[3].b) {
		t.Errorf("GetPLDMVersion for type 0: % x", b)
	}
	for _, want := range []TypeSupport{
		{Type: pldm.TypeBase, Version: Version, Commands: commandSet(1, 2, 3, 4, 5)},
		biosSupport,
	} {
		v, err := ParseGetPLDMVersionResponse(exchange(CmdGetPLDMVersion, GetPLDMVersionRequest{Operation: GetFirstPart, Type: want.Type}))
		if err != nil || !v.Flag.Last() {
			t.Fatalf("%v: %+v, %v", want.Type, v, err)
		}
		l, err := ParseVersionData(v.Data)
		if err != nil || l.Len() != 1 || l.At(0) != want.Version {
			t.Fatalf("%v: %d versions, %v", want.Type, l.Len(), err)
		}
		c, err := ParseGetPLDMCommandsResponse(exchange(CmdGetPLDMCommands, GetPLDMCommandsRequest{Type: want.Type, Version: l.At(0)}))
		if err != nil || c.CompletionCode != pldm.Success || c.Commands != want.Commands {
			t.Errorf("%v: %+v, %v", want.Type, c, err)
		}
	}
}

func TestResponderFixedTID(t *testing.T) {
	r := new(Responder)
	if err := r.Init(ResponderConfig{TID: 7, FixedTID: true}); err != nil {
		t.Fatal(err)
	}
	payload := make([]byte, GetPLDMCommandsResponseSize)
	handle := func(msg ...byte) []byte {
		t.Helper()
		req, err := pldm.NewMessage(msg)
		if err != nil {
			t.Fatal(err)
		}
		return payload[:r.HandlePLDM(1, req, payload)]
	}
	// ERROR_UNSUPPORTED_PLDM_CMD, also for a request that is not valid.
	for _, msg := range [][]byte{{0x80, 0x00, 0x01, 9}, {0x80, 0x00, 0x01}, {0x80, 0x00, 0x01, 0xFF}} {
		if b := handle(msg...); !bytes.Equal(b, []byte{0x05}) {
			t.Errorf("SetTID % x: % x, want 05", msg, b)
		}
	}
	if b := handle(0x80, 0x00, 0x02); !bytes.Equal(b, []byte{0x00, 7}) {
		t.Errorf("GetTID: % x, want 00 07", b)
	}
	c, err := ParseGetPLDMCommandsResponse(handle(0x80, 0x00, 0x05, 0, 0x00, 0xF1, 0xF2, 0xF1))
	if want := commandSet(2, 3, 4, 5); err != nil || c.CompletionCode != pldm.Success || c.Commands != want {
		t.Errorf("GetPLDMCommands: %+v, %v; want %v", c, err, want)
	}
}

func TestResponderZeroAllocs(t *testing.T) {
	r := newResponder(t)
	payload := make([]byte, GetPLDMCommandsResponseSize)
	for _, msg := range [][]byte{
		{0x80, 0x00, CmdSetTID, 9},
		{0x80, 0x00, CmdGetTID},
		{0x80, 0x00, CmdGetPLDMVersion, 0, 0, 0, 0, 1, 3},
		{0x80, 0x00, CmdGetPLDMTypes},
		{0x80, 0x00, CmdGetPLDMCommands, 3, 0x00, 0xF0, 0xF0, 0xF1},
		{0x80, 0x00, CmdSelectPLDMVersion},
	} {
		req, err := pldm.NewMessage(msg)
		if err != nil {
			t.Fatal(err)
		}
		if n := testing.AllocsPerRun(100, func() { r.HandlePLDM(1, req, payload) }); n != 0 {
			t.Errorf("command %d: %v allocations, want 0", req.Command(), n)
		}
		if ok := req.Command() != CmdSelectPLDMVersion; (payload[0] == 0) != ok {
			t.Errorf("command %d: completion code %02x", req.Command(), payload[0])
		}
	}
}

func FuzzResponder(f *testing.F) {
	for cmd := range uint8(7) {
		f.Add(cmd, []byte{0, 0, 0, 0, 1, 0})
		f.Add(cmd, []byte{})
	}
	f.Fuzz(func(t *testing.T, cmd uint8, b []byte) {
		req, err := pldm.NewMessage(append([]byte{0x80, 0x00, cmd}, b...))
		if err != nil {
			t.Fatal(err)
		}
		payload := make([]byte, GetPLDMCommandsResponseSize)
		n := newResponder(t).HandlePLDM(1, req, payload)
		if n < 1 || n > len(payload) || payload[0] != 0 && n != 1 {
			t.Fatalf("command %d % x: size %d, code %02x", cmd, b, n, payload[0])
		}
	})
}
