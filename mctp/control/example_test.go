// SPDX-License-Identifier: Apache-2.0 OR MIT
// Copyright (c) The Kyanite Authors

package control_test

import (
	"fmt"

	"src.kyanite.computer/dmtf/mctp"
	"src.kyanite.computer/dmtf/mctp/control"
)

func newEndpoint(eid mctp.EID) *mctp.Endpoint {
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
		panic(err)
	}
	return &e
}

// send moves the single packet of f to rx, as a transport binding would.
func send(f *mctp.Fragmenter, rx *mctp.Endpoint, from mctp.LinkAddr) mctp.Message {
	var pkt [mctp.HeaderSize + mctp.BaselineTransmissionUnit]byte
	n, err := f.Next(pkt[:])
	if err != nil {
		panic(err)
	}
	m, _, err := rx.Receive(pkt[:n], from, 0)
	if err != nil {
		panic(err)
	}
	return m
}

// A bus owner with EID 0x08 assigns EID 0x0A to a device it reaches by
// physical address, as on an SMBus segment, and asks what the device
// supports.
func Example() {
	ownerLink := mctp.LinkAddr{Port: 0, Addr: 0x10}
	deviceLink := mctp.LinkAddr{Port: 0, Addr: 0x1D}
	owner, device := newEndpoint(0x08), newEndpoint(mctp.EIDNull)

	var responder control.Responder
	pldm, _ := control.NewVersion(1, 2, 0, 0)
	err := responder.Init(control.ResponderConfig{
		Types: []control.TypeSupport{{Type: mctp.TypePLDM, Versions: []control.Version{pldm}}},
	})
	if err != nil {
		panic(err)
	}

	var requester control.Requester
	var buf [control.MaxMessage]byte
	call := func(to mctp.EID, req control.Request) control.Response {
		route := mctp.Route{Destination: to, Link: deviceLink, Unit: mctp.BaselineTransmissionUnit}
		f, pending, err := requester.Request(owner, route, req, buf[:], 0)
		if err != nil {
			panic(err)
		}
		rf, ok, err := responder.Handle(device, send(&f, device, ownerLink))
		if !ok {
			panic(err)
		}
		rsp, err := pending.Match(send(&rf, owner, deviceLink))
		if err == nil {
			err = rsp.Err()
		}
		if err != nil {
			panic(err)
		}
		return rsp
	}

	rsp := call(mctp.EIDNull, control.SetEndpointIDRequest{Operation: control.OpSetEID, EID: 0x0A})
	a, _ := control.ParseEIDAssignment(rsp.Data)
	fmt.Printf("assigned 0x%02x, device now 0x%02x\n", a.EID, device.EID())

	rsp = call(0x0A, control.GetMessageTypeSupportRequest{})
	types, _ := control.ParseMessageTypes(rsp.Data)
	fmt.Printf("message types: %v\n", types.List())

	rsp = call(0x0A, control.GetVersionSupportRequest{MessageType: 0x01})
	versions, _ := control.ParseVersionSupport(rsp.Data)
	fmt.Println("PLDM over MCTP versions:", versions.List())

	//commentcheck:ok go test compares this block with the example's output
	// Output:
	// assigned 0x0a, device now 0x0a
	// message types: [PLDM]
	// PLDM over MCTP versions: [1.2.0]
}
