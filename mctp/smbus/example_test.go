// SPDX-License-Identifier: Apache-2.0 OR MIT
// Copyright (c) The Kyanite Authors

package smbus_test

import (
	"context"
	"errors"

	"src.kyanite.computer/dmtf/mctp"
	"src.kyanite.computer/dmtf/mctp/smbus"
)

// How an application such as Cairn wires an I2C controller to an MCTP
// endpoint. With the interfaces of embedded-go-hal#2, which is not merged yet,
// ctrl would be a driver that implements i2c.Bus and i2c.Target:
// i2c.AsWriter(ctrl) is the Writer, ctrl itself the Receiver, and Retryable
// would test for i2c.ErrNACK and i2c.ErrArbitrationLost.
func ExamplePort() {
	var (
		ctrl interface {
			smbus.Writer
			smbus.Receiver
		} // the I2C controller driver
		ep mctp.Endpoint // initialized with MaxTransmissionUnit: smbus.MaxTransmissionUnit
		mu = make(chan struct{}, 1)
	)
	errNACK := errors.New("nack") // i2c.ErrNACK
	if ctrl == nil {
		return // no hardware in this example
	}

	port := smbus.Port{
		ID:        0,
		Addr:      0x10,
		Retryable: func(err error) bool { return errors.Is(err, errNACK) },
	}

	// Receive loop, for example in its own goroutine. The endpoint is not
	// safe for concurrent use, so the application serializes access to it.
	go func() {
		var buf [smbus.MaxFrame]byte
		for {
			packet, from, err := port.Receive(context.Background(), ctrl, buf[:])
			if err != nil {
				continue // not MCTP, corrupted, or a bus error
			}
			mu <- struct{}{}
			msg, ok, err := ep.Receive(packet, from, 0 /* now */)
			if ok && err == nil {
				_ = msg // dispatch by msg.Type
			}
			<-mu
		}
	}()

	// Sending a message: fragment it and send each packet.
	to := mctp.Route{Destination: 0x09, Link: mctp.LinkAddr{Port: 0, Addr: 0x1D}, Unit: smbus.MaxTransmissionUnit}
	mu <- struct{}{}
	f, err := ep.Request(to, mctp.TypePLDM, false, []byte{ /* PLDM request */ }, 0)
	<-mu
	if err != nil {
		return
	}
	var pkt [mctp.HeaderSize + smbus.MaxTransmissionUnit]byte
	var frame [smbus.MaxFrame]byte
	for {
		n, _ := f.Next(pkt[:])
		if n == 0 {
			break
		}
		if err := port.Send(ctrl, frame[:], pkt[:n], to.Link); err != nil {
			break // retries exhausted: the request will time out
		}
	}
}
