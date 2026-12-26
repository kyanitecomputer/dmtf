// SPDX-License-Identifier: Apache-2.0 OR MIT
// Copyright (c) The Kyanite Authors

package mctp_test

import (
	"fmt"

	"src.kyanite.computer/dmtf/mctp"
	"src.kyanite.computer/dmtf/pldm"
	"src.kyanite.computer/dmtf/pldm/base"
	pldmmctp "src.kyanite.computer/dmtf/pldm/mctp"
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

// send moves the packets of f to rx, as a transport binding would.
func send(f mctp.Fragmenter, rx *mctp.Endpoint, from mctp.LinkAddr) mctp.Message {
	var pkt [mctp.HeaderSize + mctp.BaselineTransmissionUnit]byte
	for {
		n, err := f.Next(pkt[:])
		if err != nil {
			panic(err)
		}
		m, ok, err := rx.Receive(pkt[:n], from, 0)
		if err != nil {
			panic(err)
		}
		if ok {
			return m
		}
	}
}

// A BMC with EID 0x08 asks the host with EID 0x09 for its terminus ID.
func Example() {
	bmcLink := mctp.LinkAddr{Port: 0, Addr: 0x10}
	hostLink := mctp.LinkAddr{Port: 0, Addr: 0x20}
	bmc, host := newEndpoint(0x08), newEndpoint(0x09)

	var tid base.Responder
	if err := tid.Init(base.ResponderConfig{TID: 1}); err != nil {
		panic(err)
	}
	var responder pldmmctp.Responder
	err := responder.Init(host, pldm.ResponderConfig{
		Handlers:    []pldm.TypeHandler{{Type: pldm.TypeBase, Handler: &tid}},
		Requesters:  1,
		MaxResponse: 64,
	})
	if err != nil {
		panic(err)
	}
	var requester pldmmctp.Requester
	if err := requester.Init(bmc, pldm.RequesterConfig{Peers: 1}); err != nil {
		panic(err)
	}

	to := mctp.Route{Destination: 0x09, Link: hostLink, Unit: mctp.BaselineTransmissionUnit}
	request := make([]byte, pldm.HeaderSize)
	f, err := requester.Request(to, pldm.TypeBase, base.CmdGetTID, request, 0)
	if err != nil {
		panic(err)
	}
	f, ok, err := responder.Handle(send(f, host, bmcLink), mctp.BaselineTransmissionUnit, 0)
	if !ok {
		panic(err)
	}
	response, ok, err := requester.Receive(send(f, bmc, hostLink), 0)
	if !ok {
		panic(err)
	}
	fmt.Printf("% x\n", response.Payload())

	//commentcheck:ok go test compares this block with the example's output
	// Output: 00 01
}
