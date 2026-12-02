// SPDX-License-Identifier: Apache-2.0 OR MIT
// Copyright (c) The Kyanite Authors

package mctp_test

import (
	"fmt"
	"time"

	"src.kyanite.computer/dmtf/mctp"
)

// Two endpoints on one bus exchange a request and its response. The "bus" is
// a direct function call; a real application hands each packet to a
// transport binding and feeds received packets to Receive.
func ExampleEndpoint() {
	newEndpoint := func(eid mctp.EID) *mctp.Endpoint {
		var e mctp.Endpoint
		err := e.Init(mctp.Config{
			EID:  eid,
			Tags: 8,
			Reassembly: mctp.ReassemblerConfig{
				Buffers:             [][]byte{make([]byte, 1024)},
				MaxTransmissionUnit: mctp.BaselineTransmissionUnit,
			},
		})
		if err != nil {
			panic(err)
		}
		return &e
	}
	requester, responder := newEndpoint(0x08), newEndpoint(0x09)
	requesterLink := mctp.LinkAddr{Port: 0, Addr: 0x10}
	responderLink := mctp.LinkAddr{Port: 0, Addr: 0x11}

	// send passes every packet of f to rx and returns the completed message.
	send := func(f *mctp.Fragmenter, rx *mctp.Endpoint, from mctp.LinkAddr, now mctp.Time) mctp.Message {
		var buf [mctp.HeaderSize + mctp.BaselineTransmissionUnit]byte
		for {
			n, err := f.Next(buf[:])
			if err != nil || n == 0 {
				panic("no message")
			}
			fmt.Printf("packet: % x ...\n", buf[:mctp.HeaderSize+1])
			m, ok, err := rx.Receive(buf[:n], from, now)
			if err != nil {
				panic(err)
			}
			if ok {
				return m
			}
		}
	}

	now := mctp.Time(0)
	to := mctp.Route{Destination: 0x09, Link: responderLink, Unit: mctp.BaselineTransmissionUnit}
	f, err := requester.Request(to, mctp.TypePLDM, false, make([]byte, 100), now)
	if err != nil {
		panic(err)
	}
	req := send(&f, responder, requesterLink, now)
	fmt.Printf("request: %v from %#02x, tag %d, %d bytes\n", req.Type, req.Source, req.Tag, len(req.Body))

	now = now.Add(10 * time.Millisecond)
	r, err := responder.Reply(req, false, []byte("ok"), mctp.BaselineTransmissionUnit)
	if err != nil {
		panic(err)
	}
	rsp := send(&r, requester, responderLink, now)
	fmt.Printf("response: %q, tag owner %v\n", rsp.Body, rsp.TagOwner)

	//commentcheck:ok go test compares this block with the example's output
	// Output:
	// packet: 01 09 08 88 01 ...
	// packet: 01 09 08 58 00 ...
	// request: PLDM from 0x08, tag 0, 100 bytes
	// packet: 01 08 09 c0 01 ...
	// response: "ok", tag owner false
}
