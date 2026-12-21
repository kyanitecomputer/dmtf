// SPDX-License-Identifier: Apache-2.0 OR MIT
// Copyright (c) The Kyanite Authors

package control

import (
	"bytes"
	"errors"
	"testing"

	"src.kyanite.computer/dmtf/mctp"
)

// A bus owner at physical address 0x10 and a device at 0x1D share port 0;
// port 1 is a second bus the device is also on.
var (
	ownerLink  = mctp.LinkAddr{Port: 0, Addr: 0x10}
	deviceLink = mctp.LinkAddr{Port: 0, Addr: 0x1D}
	otherLink  = mctp.LinkAddr{Port: 1, Addr: 0x20}
)

var testUUID = UUID{0x12, 0x34, 0x56, 0x78, 0x9A, 0xBC, 0x4D, 0xEF, 0x81, 0x23, 0x45, 0x67, 0x89, 0xAB, 0xCD, 0xEF}

func newEndpoint(t testing.TB, eid mctp.EID) *mctp.Endpoint {
	t.Helper()
	var e mctp.Endpoint
	err := e.Init(mctp.Config{
		EID:  eid,
		Tags: 8,
		Reassembly: mctp.ReassemblerConfig{
			Buffers:             [][]byte{make([]byte, 256)},
			MaxTransmissionUnit: mctp.BaselineTransmissionUnit,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return &e
}

// deliver sends the single packet of f to rx as arriving from link.
func deliver(t testing.TB, f *mctp.Fragmenter, rx *mctp.Endpoint, link mctp.LinkAddr) (mctp.Message, error) {
	t.Helper()
	var pkt [mctp.HeaderSize + mctp.BaselineTransmissionUnit]byte
	n, err := f.Next(pkt[:])
	if err != nil || n == 0 || !f.Done() {
		t.Fatalf("Next: %d, %v, done %v", n, err, f.Done())
	}
	m, ok, err := rx.Receive(pkt[:n], link, 0)
	if err == nil && !ok {
		t.Fatal("single packet did not complete a message")
	}
	return m, err
}

type bench struct {
	owner, device *mctp.Endpoint
	q             Requester
	r             Responder
	buf           [MaxMessage]byte
}

func newBench(t testing.TB, c ResponderConfig) *bench {
	t.Helper()
	b := &bench{owner: newEndpoint(t, 0x08), device: newEndpoint(t, mctp.EIDNull)}
	if err := b.r.Init(c); err != nil {
		t.Fatal(err)
	}
	return b
}

// exchange sends req from the owner to dst through link and returns the
// device's response and the source EID it came from.
func (b *bench) exchange(t testing.TB, dst mctp.EID, link mctp.LinkAddr, req Request) (Response, mctp.EID) {
	t.Helper()
	f, p, err := b.q.Request(b.owner, mctp.Route{Destination: dst, Link: deviceLink, Unit: 64}, req, b.buf[:], 0)
	if err != nil {
		t.Fatalf("%v: Request: %v", req.Command(), err)
	}
	m, err := deliver(t, &f, b.device, link)
	if err != nil {
		t.Fatalf("%v: device Receive: %v", req.Command(), err)
	}
	rf, ok, err := b.r.Handle(b.device, m)
	if err != nil || !ok {
		t.Fatalf("%v: Handle: %v, %v", req.Command(), ok, err)
	}
	if link != ownerLink {
		// The response travels back on the other bus; the owner does not
		// see it, so only its bytes are checked.
		var pkt [mctp.HeaderSize + mctp.BaselineTransmissionUnit]byte
		n, _ := rf.Next(pkt[:])
		b.owner.ReleaseTag(p.Route, p.Tag, 0)
		pk, _ := mctp.NewPacket(pkt[:n])
		r, err := ParseResponse(pk.Payload()[1:])
		if err != nil {
			t.Fatal(err)
		}
		return r, pk.Source()
	}
	rm, err := deliver(t, &rf, b.owner, deviceLink)
	if err != nil {
		t.Fatalf("%v: owner Receive: %v", req.Command(), err)
	}
	r, err := p.Match(rm)
	if err != nil {
		t.Fatalf("%v: Match: %v", req.Command(), err)
	}
	return r, rm.Source
}

// TestAssignment follows a bus owner assigning an EID to a device by
// physical address (DSP0236 8.18, 13.4, 13.5).
func TestAssignment(t *testing.T) {
	b := newBench(t, ResponderConfig{Medium: func(l mctp.LinkAddr) uint8 { return 1 }})

	r, _ := b.exchange(t, mctp.EIDNull, ownerLink, GetEndpointIDRequest{})
	if info, err := ParseEndpointInfo(r.Data); err != nil || info != (EndpointInfo{EID: mctp.EIDNull, Type: SimpleEndpoint, IDType: DynamicEID, Medium: 1}) {
		t.Fatalf("before assignment: %+v, %v", info, err)
	}

	r, src := b.exchange(t, mctp.EIDNull, ownerLink, SetEndpointIDRequest{Operation: OpSetEID, EID: 0x0A})
	if a, err := ParseEIDAssignment(r.Data); err != nil || a != (EIDAssignment{Status: AssignmentAccepted, EID: 0x0A}) {
		t.Fatalf("Set Endpoint ID: %+v, %v", a, err)
	}
	if src != 0x0A {
		t.Errorf("first Set Endpoint ID answered from %v, want the new EID", src)
	}
	if b.device.EID() != 0x0A {
		t.Errorf("device EID %v", b.device.EID())
	}
	if eid, link, ok := b.r.BusOwner(); !ok || eid != 0x08 || link != ownerLink {
		t.Errorf("BusOwner = %v %+v %v", eid, link, ok)
	}

	// The device now answers from its EID, also to physical addressing.
	for _, dst := range []mctp.EID{0x0A, mctp.EIDNull} {
		r, src = b.exchange(t, dst, ownerLink, GetEndpointIDRequest{})
		if info, _ := ParseEndpointInfo(r.Data); info.EID != 0x0A || src != 0x0A {
			t.Errorf("to %v: EID %v from %v", dst, info.EID, src)
		}
	}

	// A new EID from the same bus is accepted and answered from the old one.
	r, src = b.exchange(t, 0x0A, ownerLink, SetEndpointIDRequest{Operation: OpSetEID, EID: 0x0B})
	if a, _ := ParseEIDAssignment(r.Data); a.Status != AssignmentAccepted || a.EID != 0x0B || src != 0x0A || b.device.EID() != 0x0B {
		t.Errorf("reassignment: %+v from %v, device %v", a, src, b.device.EID())
	}

	// Another bus may only force a change (DSP0236 13.4).
	r, _ = b.exchange(t, 0x0B, otherLink, SetEndpointIDRequest{Operation: OpSetEID, EID: 0x0C})
	if a, _ := ParseEIDAssignment(r.Data); r.Code != CodeSuccess || a.Status != AssignmentRejected || a.EID != 0x0B || b.device.EID() != 0x0B {
		t.Errorf("set from another bus: %v %+v, device %v", r.Code, a, b.device.EID())
	}
	if _, link, _ := b.r.BusOwner(); link != ownerLink {
		t.Errorf("a rejected request changed the bus owner to %+v", link)
	}
	r, _ = b.exchange(t, 0x0B, otherLink, SetEndpointIDRequest{Operation: OpForceEID, EID: 0x0C})
	if a, _ := ParseEIDAssignment(r.Data); a.Status != AssignmentAccepted || b.device.EID() != 0x0C {
		t.Errorf("force from another bus: %+v, device %v", a, b.device.EID())
	}
	if _, link, _ := b.r.BusOwner(); link != otherLink {
		t.Errorf("bus owner link after force: %+v", link)
	}
	r, _ = b.exchange(t, 0x0C, ownerLink, SetEndpointIDRequest{Operation: OpSetEID, EID: 0x0A})
	if a, _ := ParseEIDAssignment(r.Data); a.Status != AssignmentRejected {
		t.Errorf("first bus after force: %+v", a)
	}
}

func TestStaticEID(t *testing.T) {
	b := newBench(t, ResponderConfig{StaticEID: 0x20, EndpointType: BusOwner})
	if err := b.device.SetEID(0x20); err != nil {
		t.Fatal(err)
	}
	r, _ := b.exchange(t, mctp.EIDNull, ownerLink, GetEndpointIDRequest{})
	if info, _ := ParseEndpointInfo(r.Data); info.IDType != StaticEIDCurrent || info.Type != BusOwner {
		t.Errorf("static EID in use: %+v", info)
	}
	b.exchange(t, 0x20, ownerLink, SetEndpointIDRequest{Operation: OpSetEID, EID: 0x30})
	r, _ = b.exchange(t, 0x30, ownerLink, GetEndpointIDRequest{})
	if info, _ := ParseEndpointInfo(r.Data); info.IDType != StaticEIDChanged || info.EID != 0x30 {
		t.Errorf("static EID changed: %+v", info)
	}
	r, _ = b.exchange(t, 0x30, ownerLink, SetEndpointIDRequest{Operation: OpResetEID})
	if a, _ := ParseEIDAssignment(r.Data); a.EID != 0x20 || b.device.EID() != 0x20 {
		t.Errorf("reset: %+v, device %v", a, b.device.EID())
	}
}

// TestResetEIDReleasesOwner checks that Reset EID leaves the static EID with
// no assigning bus, so that it is not held against the other bus (DSP0236
// 13.4) and the bus that reset it does not take it over.
func TestResetEIDReleasesOwner(t *testing.T) {
	b := newBench(t, ResponderConfig{StaticEID: 0x20})
	if err := b.device.SetEID(0x20); err != nil {
		t.Fatal(err)
	}
	set := func(link mctp.LinkAddr, dst, eid mctp.EID) Response {
		r, _ := b.exchange(t, dst, link, SetEndpointIDRequest{Operation: OpSetEID, EID: eid})
		return r
	}
	accepted := func(r Response, want mctp.EID) bool {
		a, err := ParseEIDAssignment(r.Data)
		return err == nil && a.Status == AssignmentAccepted && a.EID == want && b.device.EID() == want
	}

	if !accepted(set(ownerLink, 0x20, 0x30), 0x30) {
		t.Fatal("first assignment was not accepted")
	}
	if r := set(otherLink, 0x30, 0x31); accepted(r, 0x31) {
		t.Fatal("a set from another bus replaced the assigned EID")
	}
	// The other bus resets the EID; the reset does not make it the owner.
	r, _ := b.exchange(t, 0x30, otherLink, SetEndpointIDRequest{Operation: OpResetEID})
	if a, _ := ParseEIDAssignment(r.Data); a.EID != 0x20 || b.device.EID() != 0x20 {
		t.Fatalf("reset: %+v, device %v", a, b.device.EID())
	}
	if eid, link, ok := b.r.BusOwner(); ok || !eid.IsNull() || link != (mctp.LinkAddr{}) {
		t.Errorf("owner after reset: %v %v %v", eid, link, ok)
	}
	// The static EID is not held against the bus that first assigned.
	if !accepted(set(ownerLink, 0x20, 0x32), 0x32) {
		t.Error("the original bus was refused after the reset")
	}
	if eid, link, ok := b.r.BusOwner(); !ok || eid != 0x08 || link != ownerLink {
		t.Errorf("owner after the set: %v %v %v", eid, link, ok)
	}

	b.exchange(t, 0x32, ownerLink, SetEndpointIDRequest{Operation: OpResetEID})
	// A reset from the bus that assigned also leaves no owner, so any bus may set.
	if !accepted(set(otherLink, 0x20, 0x33), 0x33) {
		t.Error("another bus was refused after its predecessor reset")
	}
}

// TestSameBusTwoAddresses checks that a bus is a port: a bus owner that
// writes from a second address on the port that assigned the EID is the same
// bus, and a second port is another one.
func TestSameBusTwoAddresses(t *testing.T) {
	b := newBench(t, ResponderConfig{})
	sameBus := mctp.LinkAddr{Port: ownerLink.Port, Addr: 0x11}
	if r, _ := b.exchange(t, mctp.EIDNull, ownerLink, SetEndpointIDRequest{Operation: OpSetEID, EID: 0x0A}); r.Code != CodeSuccess {
		t.Fatal(r.Code)
	}
	r, _ := b.exchange(t, 0x0A, sameBus, SetEndpointIDRequest{Operation: OpSetEID, EID: 0x0B})
	if a, _ := ParseEIDAssignment(r.Data); a.Status != AssignmentAccepted || b.device.EID() != 0x0B {
		t.Errorf("a second address on the same port: %+v, device %v", a, b.device.EID())
	}
	r, _ = b.exchange(t, 0x0B, otherLink, SetEndpointIDRequest{Operation: OpSetEID, EID: 0x0C})
	if a, _ := ParseEIDAssignment(r.Data); a.Status != AssignmentRejected || b.device.EID() != 0x0B {
		t.Errorf("another port: %+v, device %v", a, b.device.EID())
	}
}

// TestDiscovery follows full endpoint discovery as DSP0283 Figure 12 shows
// it (DSP0236 13.14, 13.15).
func TestDiscovery(t *testing.T) {
	b := newBench(t, ResponderConfig{Discovery: true})
	if b.r.Discovered() {
		t.Fatal("discovered before assignment")
	}
	for _, req := range []Request{PrepareForEndpointDiscoveryRequest{}, EndpointDiscoveryRequest{}} {
		r, src := b.exchange(t, mctp.EIDBroadcast, ownerLink, req)
		if r.Code != CodeSuccess || len(r.Data) != 0 || src != mctp.EIDNull {
			t.Errorf("%v: %v % x from %v", req.Command(), r.Code, r.Data, src)
		}
	}
	b.exchange(t, mctp.EIDNull, ownerLink, SetEndpointIDRequest{Operation: OpSetEID, EID: 0x0A})
	if !b.r.Discovered() {
		t.Fatal("Set Endpoint ID left the endpoint undiscovered")
	}

	// A discovered endpoint ignores Endpoint Discovery until it is prepared
	// again, and then answers by physical address although it has an EID.
	disc := mctp.Message{Source: 0x08, Destination: mctp.EIDBroadcast, Link: ownerLink, TagOwner: true, Type: mctp.TypeControl, Body: []byte{0x80, 0x0C}}
	if _, ok, err := b.r.Handle(b.device, disc); ok || err != nil {
		t.Errorf("discovered endpoint answered Endpoint Discovery: %v %v", ok, err)
	}
	if _, src := b.exchange(t, mctp.EIDBroadcast, ownerLink, PrepareForEndpointDiscoveryRequest{}); src != mctp.EIDNull || b.r.Discovered() {
		t.Errorf("prepare: answered from %v, discovered %v", src, b.r.Discovered())
	}
	if f, ok, err := b.r.Handle(b.device, disc); !ok || err != nil || f.Header().Source != mctp.EIDNull {
		t.Errorf("undiscovered endpoint: %v %v from %v", ok, err, f.Header().Source)
	}

	// Set Discovered sets only the flag (DSP0236 Table 14).
	b = newBench(t, ResponderConfig{Discovery: true})
	r, _ := b.exchange(t, mctp.EIDNull, ownerLink, SetEndpointIDRequest{Operation: OpSetDiscovered, EID: 0x0A})
	if a, _ := ParseEIDAssignment(r.Data); r.Code != CodeSuccess || a != (EIDAssignment{Status: AssignmentAccepted, EID: mctp.EIDNull}) {
		t.Errorf("Set Discovered: %v %+v", r.Code, a)
	}
	if _, _, owned := b.r.BusOwner(); !b.r.Discovered() || owned || b.device.EID() != mctp.EIDNull {
		t.Errorf("Set Discovered: discovered %v, bus owner %v, EID %v", b.r.Discovered(), owned, b.device.EID())
	}
	b.r.Undiscover()
	if b.r.Discovered() {
		t.Error("Undiscover left the flag set")
	}
	for _, req := range []Request{rawRequest{PrepareForEndpointDiscovery, []byte{0}}, rawRequest{EndpointDiscovery, []byte{0}}} {
		if r, _ := b.exchange(t, mctp.EIDBroadcast, ownerLink, req); r.Code != CodeInvalidLength {
			t.Errorf("%v with data: %v", req.Command(), r.Code)
		}
	}
	dgram := disc
	dgram.Body = []byte{0xC0, 0x0C}
	if _, ok, err := b.r.Handle(b.device, dgram); ok || err != nil {
		t.Errorf("Endpoint Discovery datagram: %v %v", ok, err)
	}
}

// TestResetEIDKeepsDiscovered checks that Reset EID changes the EID and the
// bus owner but not the Discovered flag: the specification lists times at
// which an endpoint sets the flag to undiscovered (13.14), and Set Endpoint ID
// sets it, but Reset EID is in neither.
func TestResetEIDKeepsDiscovered(t *testing.T) {
	for _, discovered := range []bool{false, true} {
		b := newBench(t, ResponderConfig{Discovery: true, StaticEID: 0x20})
		if err := b.device.SetEID(0x20); err != nil {
			t.Fatal(err)
		}
		if discovered {
			b.exchange(t, 0x20, ownerLink, SetEndpointIDRequest{Operation: OpSetEID, EID: 0x30})
		}
		if b.r.Discovered() != discovered {
			t.Fatalf("setup: discovered %v, want %v", b.r.Discovered(), discovered)
		}
		b.exchange(t, b.device.EID(), ownerLink, SetEndpointIDRequest{Operation: OpResetEID})
		if got := b.r.Discovered(); got != discovered {
			t.Errorf("discovered %v before Reset EID, %v after", discovered, got)
		}
		if _, _, owned := b.r.BusOwner(); owned {
			t.Error("the bus owner survived Reset EID")
		}
	}
}

// TestDiscoveryNotify has the device side announce itself to a bus owner
// (DSP0236 13.16), as a request and as a datagram.
func TestDiscoveryNotify(t *testing.T) {
	var from []mctp.LinkAddr
	var srcs []mctp.EID
	b := newBench(t, ResponderConfig{EndpointType: BusOwner, DiscoveryNotify: func(l mctp.LinkAddr, src mctp.EID) {
		from, srcs = append(from, l), append(srcs, src)
	}})
	r, _ := b.exchange(t, mctp.EIDNull, ownerLink, DiscoveryNotifyRequest{})
	if r.Code != CodeSuccess || len(from) != 1 || from[0] != ownerLink || srcs[0] != 0x08 {
		t.Errorf("Discovery Notify: %v, calls %v %v", r.Code, from, srcs)
	}
	if r, _ := b.exchange(t, mctp.EIDNull, ownerLink, rawRequest{DiscoveryNotify, []byte{0}}); r.Code != CodeInvalidLength || len(from) != 1 {
		t.Errorf("Discovery Notify with data: %v, %d calls", r.Code, len(from))
	}
	dgram := mctp.Message{Source: mctp.EIDNull, Destination: mctp.EIDNull, Link: deviceLink, TagOwner: true, Type: mctp.TypeControl, Body: []byte{0xC0, 0x0D}}
	if _, ok, err := b.r.Handle(b.device, dgram); ok || err != nil || len(from) != 2 || from[1] != deviceLink || srcs[1] != mctp.EIDNull {
		t.Errorf("Discovery Notify datagram: %v %v, calls %v %v", ok, err, from, srcs)
	}
	// The other discovery commands are for endpoints, not bus owners.
	if r, _ := b.exchange(t, mctp.EIDBroadcast, ownerLink, EndpointDiscoveryRequest{}); r.Code != CodeUnsupportedCommand {
		t.Errorf("bus owner without Discovery: %v", r.Code)
	}
}

func TestResponderCommands(t *testing.T) {
	v12, _ := NewVersion(1, 2, 0, 0)
	b := newBench(t, ResponderConfig{
		Types:      []TypeSupport{{Type: mctp.TypePLDM, Versions: []Version{v12}}, {Type: mctp.TypeSPDM, Versions: []Version{v12}}},
		UUID:       &testUUID,
		NetworkID:  &testUUID,
		VendorSets: []VendorSet{{Format: VendorPCI, VendorID: 0x8086, Value: 1}, {Format: VendorIANA, VendorID: 412, Value: 2}},
		Resolve: func(target mctp.EID, from mctp.LinkAddr) (Resolution, bool) {
			return Resolution{Bridge: target, Addr: []byte{0x3A}}, target == 0x30
		},
		Assemblies: 2,
		MaxUnit:    250,
	})

	r, _ := b.exchange(t, mctp.EIDNull, ownerLink, GetEndpointUUIDRequest{})
	if u, err := ParseUUID(r.Data); err != nil || u != testUUID {
		t.Errorf("UUID %v, %v", u, err)
	}
	r, _ = b.exchange(t, mctp.EIDNull, ownerLink, GetNetworkIDRequest{})
	if u, err := ParseUUID(r.Data); err != nil || u != testUUID {
		t.Errorf("network ID %v, %v", u, err)
	}
	r, _ = b.exchange(t, mctp.EIDNull, ownerLink, GetMessageTypeSupportRequest{})
	if !bytes.Equal(r.Data, []byte{2, 0x01, 0x05}) {
		t.Errorf("message types % x", r.Data)
	}
	for _, tt := range []struct {
		typ  uint8
		code CompletionCode
		n    int
	}{{VersionBase, CodeSuccess, 5}, {VersionControl, CodeSuccess, 5}, {0x01, CodeSuccess, 1}, {0x05, CodeSuccess, 1}, {0x02, CodeMessageTypeNotSupported, 0}} {
		r, _ = b.exchange(t, mctp.EIDNull, ownerLink, GetVersionSupportRequest{MessageType: tt.typ})
		v, _ := ParseVersionSupport(r.Data)
		if r.Code != tt.code || v.N != tt.n || tt.code != CodeSuccess && len(r.Data) != 0 {
			t.Errorf("versions of %#x: %v, % x", tt.typ, r.Code, r.Data)
		}
	}
	r, _ = b.exchange(t, mctp.EIDNull, ownerLink, GetVendorDefinedMessageSupportRequest{Selector: 0})
	if v, _ := ParseVendorSet(r.Data); v.Next != 1 || v.VendorID != 0x8086 {
		t.Errorf("vendor set 0: %+v", v)
	}
	r, _ = b.exchange(t, mctp.EIDNull, ownerLink, GetVendorDefinedMessageSupportRequest{Selector: 1})
	if v, _ := ParseVendorSet(r.Data); v.Next != NoMoreSets || v.VendorID != 412 {
		t.Errorf("vendor set 1: %+v", v)
	}
	r, _ = b.exchange(t, mctp.EIDNull, ownerLink, GetVendorDefinedMessageSupportRequest{Selector: 2})
	if r.Code != CodeInvalidData {
		t.Errorf("vendor set 2: %v", r.Code)
	}
	r, _ = b.exchange(t, mctp.EIDNull, ownerLink, ResolveEndpointIDRequest{Target: 0x30})
	if res, _ := ParseResolution(r.Data); res.Bridge != 0x30 || !bytes.Equal(res.Addr, []byte{0x3A}) {
		t.Errorf("resolve: %+v", res)
	}
	r, _ = b.exchange(t, mctp.EIDNull, ownerLink, ResolveEndpointIDRequest{Target: 0x31})
	if r.Code != CodeInvalidData {
		t.Errorf("resolve unknown EID: %v", r.Code)
	}
	r, _ = b.exchange(t, mctp.EIDNull, ownerLink, QueryEndpointAdvancedCapabilitiesRequest{})
	if c, _ := ParseAdvancedCapabilities(r.Data); c != (AdvancedCapabilities{Assemblies: 2, MaxUnit: 250}) {
		t.Errorf("capabilities %+v", c)
	}
}

// rawRequest sends arbitrary data under a command code.
type rawRequest struct {
	cmd  Command
	data []byte
}

func (r rawRequest) Command() Command           { return r.cmd }
func (r rawRequest) AppendData(d []byte) []byte { return append(d, r.data...) }

func TestResponderErrors(t *testing.T) {
	b := newBench(t, ResponderConfig{})
	for _, tt := range []struct {
		req  Request
		code CompletionCode
	}{
		{rawRequest{SetEndpointID, []byte{0}}, CodeInvalidLength},
		{rawRequest{SetEndpointID, []byte{0, 0xFF}}, CodeInvalidData},
		{SetEndpointIDRequest{Operation: OpResetEID}, CodeInvalidData},
		{SetEndpointIDRequest{Operation: OpSetDiscovered}, CodeInvalidData},
		{PrepareForEndpointDiscoveryRequest{}, CodeUnsupportedCommand},
		{EndpointDiscoveryRequest{}, CodeUnsupportedCommand},
		{DiscoveryNotifyRequest{}, CodeUnsupportedCommand},
		{rawRequest{GetEndpointID, []byte{0}}, CodeInvalidLength},
		{GetEndpointUUIDRequest{}, CodeUnsupportedCommand},
		{GetNetworkIDRequest{}, CodeUnsupportedCommand},
		{GetVendorDefinedMessageSupportRequest{}, CodeUnsupportedCommand},
		{ResolveEndpointIDRequest{Target: 0x30}, CodeUnsupportedCommand},
		{rawRequest{GetVersionSupport, nil}, CodeInvalidLength},
		{rawRequest{GetMessageTypeSupport, []byte{1}}, CodeInvalidLength},
		{rawRequest{QueryEndpointAdvancedCapabilities, []byte{1}}, CodeInvalidLength},
		{rawRequest{AllocateEndpointIDs, []byte{0, 0, 0}}, CodeUnsupportedCommand},
		{rawRequest{Command(0xF0), nil}, CodeUnsupportedCommand},
	} {
		r, _ := b.exchange(t, mctp.EIDNull, ownerLink, tt.req)
		if r.Code != tt.code || len(r.Data) != 0 {
			t.Errorf("%v % x: %v % x, want %v", tt.req.Command(), tt.req.AppendData(nil), r.Code, r.Data, tt.code)
		}
	}
	if b.device.EID() != mctp.EIDNull {
		t.Errorf("a failed request changed the EID to %v", b.device.EID())
	}

	b = newBench(t, ResponderConfig{UUID: &testUUID, VendorSets: []VendorSet{{}}, Resolve: func(mctp.EID, mctp.LinkAddr) (Resolution, bool) {
		return Resolution{Addr: make([]byte, MaxMessage)}, true
	}})
	for _, tt := range []struct {
		req  Request
		code CompletionCode
	}{
		{rawRequest{GetEndpointUUID, []byte{1}}, CodeInvalidLength},
		{rawRequest{GetVendorDefinedMessageSupport, nil}, CodeInvalidLength},
		{rawRequest{ResolveEndpointID, nil}, CodeInvalidLength},
		{ResolveEndpointIDRequest{Target: 0x30}, CodeInvalidData},
	} {
		if r, _ := b.exchange(t, mctp.EIDNull, ownerLink, tt.req); r.Code != tt.code {
			t.Errorf("%v: %v, want %v", tt.req.Command(), r.Code, tt.code)
		}
	}
}

// TestResponderDiscards covers the messages DSP0236 12.4 and 12.7 have the
// receiver discard.
func TestResponderDiscards(t *testing.T) {
	var r Responder
	if err := r.Init(ResponderConfig{}); err != nil {
		t.Fatal(err)
	}
	ep := newEndpoint(t, 0x09)
	msg := func(body []byte, to bool) mctp.Message {
		return mctp.Message{Source: 0x08, Destination: 0x09, Link: ownerLink, TagOwner: to, Type: mctp.TypeControl, Body: body}
	}
	pldm := msg([]byte{0x80, 0x02}, true)
	pldm.Type = mctp.TypePLDM
	ic := msg([]byte{0x80, 0x02}, true)
	ic.IC = true
	for _, tt := range []struct {
		name string
		m    mctp.Message
		err  error
	}{
		{"other type", pldm, ErrNotControl},
		{"integrity check", ic, ErrNotControl},
		{"short", msg([]byte{0x80}, true), ErrShort},
		{"response", msg([]byte{0x00, 0x02, 0x00}, false), ErrNotRequest},
		{"Rq without tag owner", msg([]byte{0x80, 0x02}, false), ErrFlags},
		{"tag owner without Rq", msg([]byte{0x00, 0x02}, true), ErrFlags},
		{"D without Rq", msg([]byte{0x40, 0x02}, false), ErrFlags},
		{"datagram", msg([]byte{0xC0, 0x02}, true), nil},
		{"Discovery Notify datagram unsupported", msg([]byte{0xC0, 0x0D}, true), nil},
	} {
		if _, ok, err := r.Handle(ep, tt.m); ok || !errors.Is(err, tt.err) {
			t.Errorf("%s: %v, %v; want discard with %v", tt.name, ok, err, tt.err)
		}
	}
	if ep.EID() != 0x09 {
		t.Errorf("EID changed to %v", ep.EID())
	}

	// A reply that cannot be built leaves the EID as it was.
	bad := msg([]byte{0x80, 0x01, 0x00, 0x0A}, true)
	bad.Source = 0x03
	if _, ok, err := r.Handle(ep, bad); ok || err == nil || ep.EID() != 0x09 {
		t.Errorf("Set Endpoint ID from a reserved EID: %v %v, EID %v", ok, err, ep.EID())
	}
	bad = msg([]byte{0x80, 0x01, 0x00, 0x0A}, true)
	bad.Destination = 0x05
	if _, ok, err := r.Handle(ep, bad); ok || err == nil || ep.EID() != 0x09 {
		t.Errorf("Set Endpoint ID to a reserved EID: %v %v, EID %v", ok, err, ep.EID())
	}
	if _, _, ok := r.BusOwner(); ok {
		t.Error("unanswerable Set Endpoint ID recorded a bus owner")
	}

	// A broadcast Set Endpoint ID is answered from the endpoint's own EID.
	bcast := msg([]byte{0x80, 0x01, 0x00, 0x0A}, true)
	bcast.Destination = mctp.EIDBroadcast
	f, ok, err := r.Handle(ep, bcast)
	if !ok || err != nil || f.Header().Source != 0x09 || ep.EID() != 0x0A {
		t.Errorf("broadcast Set Endpoint ID: %v %v from %v, EID %v", ok, err, f.Header().Source, ep.EID())
	}
}

func TestResponderConfig(t *testing.T) {
	v := []Version{0xF1F0FF00}
	many := make([]TypeSupport, MaxMessageTypes+1)
	for i := range many {
		many[i] = TypeSupport{Type: mctp.MessageType(i + 1), Versions: v}
	}
	for _, c := range []ResponderConfig{
		{Types: many},
		{Types: []TypeSupport{{Type: mctp.TypeControl, Versions: v}}},
		{Types: []TypeSupport{{Type: 0x80, Versions: v}}},
		{Types: []TypeSupport{{Type: mctp.TypePLDM}}},
		{Types: []TypeSupport{{Type: mctp.TypePLDM, Versions: make([]Version, MaxVersions+1)}}},
		{Types: []TypeSupport{{Type: mctp.TypePLDM, Versions: v}, {Type: mctp.TypePLDM, Versions: v}}},
		{EndpointType: 2},
		{StaticEID: mctp.EIDBroadcast},
		{Assemblies: 256},
		{Assemblies: -1},
		{MaxUnit: 63},
		{MaxUnit: 0x10000},
		{VendorSets: make([]VendorSet, NoMoreSets+1)},
		{VendorSets: []VendorSet{{Format: 3}}},
	} {
		var r Responder
		if err := r.Init(c); !errors.Is(err, ErrInvalidField) {
			t.Errorf("%+v: %v", c, err)
		}
	}
}
