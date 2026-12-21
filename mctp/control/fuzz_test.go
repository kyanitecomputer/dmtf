// SPDX-License-Identifier: Apache-2.0 OR MIT
// Copyright (c) The Kyanite Authors

package control

import (
	"bytes"
	"testing"

	"src.kyanite.computer/dmtf/mctp"
)

// FuzzResponder feeds arbitrary request bodies to a Responder. It must never
// panic, must answer within one baseline packet with the request's command
// and instance ID, and must only change the EID to a unicast one.
func FuzzResponder(f *testing.F) {
	for _, b := range [][]byte{
		{0x80, 0x01, 0x00, 0x0A}, {0x80, 0x01, 0x02, 0x00}, {0x80, 0x02}, {0x81, 0x03},
		{0x82, 0x04, 0xFF}, {0x83, 0x05}, {0x84, 0x06, 0x00}, {0x85, 0x07, 0x30}, {0x86, 0x0E}, {0x87, 0x15},
	} {
		f.Add(b, true, uint8(0))
	}
	f.Fuzz(func(t *testing.T, body []byte, to bool, port uint8) {
		var r Responder
		err := r.Init(ResponderConfig{
			Types:      []TypeSupport{{Type: mctp.TypePLDM, Versions: []Version{0xF1F0FF00}}},
			StaticEID:  0x20,
			UUID:       &testUUID,
			VendorSets: []VendorSet{{Format: VendorIANA, VendorID: 412}},
			Resolve: func(target mctp.EID, _ mctp.LinkAddr) (Resolution, bool) {
				return Resolution{Bridge: target, Addr: []byte{0x3A}}, target.IsUnicast()
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		ep := newEndpoint(t, 0x09)
		m := mctp.Message{Source: 0x08, Destination: 0x09, Link: mctp.LinkAddr{Port: port, Addr: 0x10}, TagOwner: to, Type: mctp.TypeControl, Body: body}
		fr, ok, _ := r.Handle(ep, m)
		if e := ep.EID(); !e.IsUnicast() {
			t.Fatalf("EID changed to %v", e)
		}
		if !ok {
			return
		}
		var pkt [mctp.HeaderSize + mctp.BaselineTransmissionUnit]byte
		n, err := fr.Next(pkt[:])
		if err != nil || !fr.Done() {
			t.Fatalf("response not one baseline packet: %d, %v", n, err)
		}
		p, _ := mctp.NewPacket(pkt[:n])
		rsp, err := ParseResponse(p.Payload()[1:])
		if err != nil {
			t.Fatal(err)
		}
		h, _ := ParseHeader(body)
		if rsp.Command != h.Command || rsp.InstanceID != h.InstanceID {
			t.Fatalf("response %+v to %+v", rsp.Header, h)
		}
	})
}

// FuzzParse decodes arbitrary response data with every parser; whatever
// decodes must encode back to the same bytes.
func FuzzParse(f *testing.F) {
	f.Add([]byte{0x02, 0xF1, 0xF0, 0xFF, 0x00, 0xF1, 0xF3, 0xF1, 0x00})
	f.Add([]byte{0x01, 0x01, 0x00, 0x00, 0x01, 0x9C, 0x00, 0x07})
	f.Add([]byte{0x12, 0x0A, 0x04})
	f.Fuzz(func(t *testing.T, b []byte) {
		check := func(name string, enc []byte) {
			if !bytes.Equal(enc, b) {
				t.Fatalf("%s: % x encoded back as % x", name, b, enc)
			}
		}
		if v, err := ParseEIDAssignment(b); err == nil && b[0]&0xCC == 0 {
			check("assignment", v.AppendData(nil))
		}
		if v, err := ParseEndpointInfo(b); err == nil && b[1]&0xCC == 0 {
			check("endpoint", v.AppendData(nil))
		}
		if v, err := ParseVersionSupport(b); err == nil {
			check("versions", v.AppendData(nil))
		}
		if v, err := ParseMessageTypes(b); err == nil {
			check("types", v.AppendData(nil))
		}
		if v, err := ParseVendorSet(b); err == nil {
			enc, err := v.AppendData(nil)
			if err != nil {
				t.Fatal(err)
			}
			check("vendor", enc)
		}
		if v, err := ParseResolution(b); err == nil {
			check("resolution", v.AppendData(nil))
		}
		if v, err := ParseAdvancedCapabilities(b); err == nil {
			check("capabilities", v.AppendData(nil))
		}
		if r, err := ParseResponse(b); err == nil {
			enc, err := AppendResponse(nil, r.Header, r.Code)
			if err != nil {
				t.Fatal(err)
			}
			if b[0]&0x20 == 0 { // the reserved bit is not kept
				check("response", append(enc, r.Data...))
			}
		}
	})
}
