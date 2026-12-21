// SPDX-License-Identifier: Apache-2.0 OR MIT
// Copyright (c) The Kyanite Authors

package control

import (
	"errors"
	"testing"

	"src.kyanite.computer/dmtf/mctp"
)

func TestInstanceIDs(t *testing.T) {
	var q Requester
	ep := newEndpoint(t, 0x08)
	var buf [MaxMessage]byte
	toA := mctp.Route{Destination: 0x0A, Link: deviceLink, Unit: 64}
	toB := mctp.Route{Destination: 0x0B, Link: deviceLink, Unit: 64}
	for i := range 40 {
		_, p, err := q.Request(ep, toA, GetEndpointIDRequest{}, buf[:], 0)
		if err != nil {
			t.Fatal(err)
		}
		if p.Header.InstanceID != uint8(i%32) {
			t.Fatalf("request %d: instance ID %d", i, p.Header.InstanceID)
		}
		ep.ReleaseTag(toA, p.Tag, 0)
	}
	if _, p, _ := q.Request(ep, toB, GetEndpointIDRequest{}, buf[:], 0); p.Header.InstanceID != 0 {
		t.Errorf("first request to another EID: instance ID %d", p.Header.InstanceID)
	}
}

func TestRetry(t *testing.T) {
	b := newBench(t, ResponderConfig{})
	to := mctp.Route{Destination: mctp.EIDNull, Link: deviceLink, Unit: 64}
	_, p, err := b.q.Request(b.owner, to, GetEndpointIDRequest{}, b.buf[:], 0)
	if err != nil {
		t.Fatal(err)
	}
	first := p
	f, p, err := b.q.Retry(b.owner, p, GetEndpointIDRequest{}, b.buf[:], 0)
	if err != nil || p.Header != first.Header || p.Tag == first.Tag {
		t.Fatalf("retry: %+v, %v; first %+v", p, err, first)
	}
	if b.owner.ReleaseTag(first.Route, first.Tag, 0) {
		t.Error("the first try still held its tag")
	}
	m, _ := deliver(t, &f, b.device, ownerLink)
	rf, _, _ := b.r.Handle(b.device, m)
	rm, err := deliver(t, &rf, b.owner, deviceLink)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Match(rm); err != nil {
		t.Errorf("response to the retry: %v", err)
	}
	if _, err := first.Match(rm); !errors.Is(err, ErrMismatch) {
		t.Errorf("response matched the first try: %v", err)
	}
	if _, _, err := b.q.Retry(b.owner, p, GetEndpointUUIDRequest{}, b.buf[:], 0); !errors.Is(err, ErrMismatch) {
		t.Errorf("retry with another command: %v", err)
	}
}

func TestRequestErrors(t *testing.T) {
	var q Requester
	ep := newEndpoint(t, 0x08)
	var buf [MaxMessage]byte
	to := mctp.Route{Destination: 0x0A, Link: deviceLink, Unit: 64}
	if _, _, err := q.Request(ep, to, GetEndpointIDRequest{}, buf[:MaxMessage-1], 0); !errors.Is(err, ErrShortBuffer) {
		t.Errorf("short buffer: %v", err)
	}
	if _, _, err := q.Request(ep, to, longRequest{}, buf[:], 0); !errors.Is(err, ErrTooLong) {
		t.Errorf("long request: %v", err)
	}
	if _, _, err := q.Request(ep, mctp.Route{Destination: 0x0A, Unit: 63}, GetEndpointIDRequest{}, buf[:], 0); !errors.Is(err, mctp.ErrTransmissionUnit) {
		t.Errorf("small unit: %v", err)
	}
	// Failed requests do not use up an instance ID.
	if _, p, err := q.Request(ep, to, GetEndpointIDRequest{}, buf[:], 0); err != nil || p.Header.InstanceID != 0 {
		t.Errorf("after failures: %+v, %v", p, err)
	}
}

func TestMatch(t *testing.T) {
	p := Pending{
		Route:  mctp.Route{Destination: 0x0A, Link: deviceLink, Unit: 64},
		Tag:    3,
		Header: Header{Request: true, InstanceID: 7, Command: GetEndpointID},
	}
	good := mctp.Message{Source: 0x0A, Destination: 0x08, Link: deviceLink, Tag: 3, Type: mctp.TypeControl, Body: []byte{0x07, 0x02, 0x00, 0x0A, 0x00, 0x00}}
	if r, err := p.Match(good); err != nil || r.InstanceID != 7 {
		t.Fatalf("%+v, %v", r, err)
	}
	mod := func(f func(*mctp.Message)) mctp.Message {
		m := good
		m.Body = append([]byte(nil), good.Body...)
		f(&m)
		return m
	}
	for _, tt := range []struct {
		name string
		m    mctp.Message
		err  error
	}{
		{"type", mod(func(m *mctp.Message) { m.Type = mctp.TypePLDM }), ErrNotControl},
		{"integrity check", mod(func(m *mctp.Message) { m.IC = true }), ErrNotControl},
		{"request", mod(func(m *mctp.Message) { m.TagOwner = true }), ErrNotResponse},
		{"tag", mod(func(m *mctp.Message) { m.Tag = 4 }), ErrMismatch},
		{"sender", mod(func(m *mctp.Message) { m.Source = 0x0B }), ErrMismatch},
		{"command", mod(func(m *mctp.Message) { m.Body[1] = 0x03 }), ErrMismatch},
		{"instance ID", mod(func(m *mctp.Message) { m.Body[0] = 0x06 }), ErrMismatch},
		{"Rq set", mod(func(m *mctp.Message) { m.Body[0] |= 0x80 }), ErrNotResponse},
		{"short", mod(func(m *mctp.Message) { m.Body = m.Body[:2] }), ErrShort},
	} {
		if _, err := p.Match(tt.m); !errors.Is(err, tt.err) {
			t.Errorf("%s: %v, want %v", tt.name, err, tt.err)
		}
	}

	// A request to the null EID matches any sender on its link; a
	// broadcast any sender at all.
	p.Route.Destination = mctp.EIDNull
	if _, err := p.Match(mod(func(m *mctp.Message) { m.Source = 0x0B })); err != nil {
		t.Errorf("null EID, any sender: %v", err)
	}
	if _, err := p.Match(mod(func(m *mctp.Message) { m.Link = otherLink })); !errors.Is(err, ErrMismatch) {
		t.Errorf("null EID, other link: %v", err)
	}
	p.Route.Destination = mctp.EIDBroadcast
	if _, err := p.Match(mod(func(m *mctp.Message) { m.Source = 0x0B; m.Link = otherLink })); err != nil {
		t.Errorf("broadcast: %v", err)
	}
}

func TestZeroAllocs(t *testing.T) {
	b := newBench(t, ResponderConfig{UUID: &testUUID, Types: []TypeSupport{{Type: mctp.TypePLDM, Versions: []Version{0xF1F0FF00}}}})
	to := mctp.Route{Destination: mctp.EIDNull, Link: deviceLink, Unit: 64}
	var pkt [mctp.HeaderSize + mctp.BaselineTransmissionUnit]byte
	allocs := testing.AllocsPerRun(100, func() {
		for _, req := range [...]Request{GetEndpointUUIDRequest{}, GetVersionSupportRequest{MessageType: 1}, GetMessageTypeSupportRequest{}} {
			f, p, err := b.q.Request(b.owner, to, req, b.buf[:], 0)
			if err != nil {
				panic(err)
			}
			n, _ := f.Next(pkt[:])
			m, _, _ := b.device.Receive(pkt[:n], ownerLink, 0)
			rf, ok, err := b.r.Handle(b.device, m)
			if !ok || err != nil {
				panic(err)
			}
			n, _ = rf.Next(pkt[:])
			rm, _, _ := b.owner.Receive(pkt[:n], deviceLink, 0)
			if r, err := p.Match(rm); err != nil || r.Code != CodeSuccess {
				panic(err)
			}
		}
	})
	if allocs != 0 {
		t.Errorf("%.1f allocations per round of three exchanges, want 0", allocs)
	}
}
