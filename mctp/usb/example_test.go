// SPDX-License-Identifier: Apache-2.0 OR MIT
// Copyright (c) The Kyanite Authors

package usb_test

import (
	"src.kyanite.computer/dmtf/mctp"
	"src.kyanite.computer/dmtf/mctp/control"
	"src.kyanite.computer/dmtf/mctp/usb"
)

// bulkEndpoints stands for the USB device controller driver. With the Kyanite
// embedded-go-hal it returns the usb.Endpoint values that
// DeviceController.ConfigureEndpoint gives for the bulk OUT and IN endpoints
// of an interface with class usb.Class, subclass
// usb.SubclassSpanningEndpoint and protocol usb.Protocol.
func bulkEndpoints() (out usb.PacketReader, in usb.PacketWriter) { return nil, nil }

// How a BMC such as Cairn serves MCTP to the host through its USB device
// controller.
func ExamplePort() {
	out, in := bulkEndpoints()
	if out == nil {
		return // no hardware in this example
	}
	var ep mctp.Endpoint // initialized with MaxTransmissionUnit up to usb.MaxSpanningTransmissionUnit

	port := usb.Port{Spanning: true, MaxPacketSize: 512}
	if err := port.Init(make([]byte, 4096), make([]byte, usb.MaxSpanningPacket)); err != nil {
		return
	}
	// The host's bus owner finds the endpoint by endpoint discovery and
	// assigns its EID; after a USB reset the endpoint is undiscovered again.
	var ctl control.Responder
	if err := ctl.Init(control.ResponderConfig{Discovery: true}); err != nil {
		return
	}

	var reply [usb.MinPacket + mctp.BaselineTransmissionUnit]byte
	for {
		packet, from, err := port.Receive(out)
		if err != nil {
			continue // a framing error, or the controller's: reset or stall
		}
		msg, ok, err := ep.Receive(packet, from, 0 /* now */)
		if !ok || err != nil || msg.Type != mctp.TypeControl {
			continue // dispatch other message types here
		}
		f, ok, _ := ctl.Handle(&ep, msg)
		for ok && !f.Done() {
			n, err := f.Next(reply[usb.HeaderSize:])
			if err != nil {
				break
			}
			if err := port.Send(in, reply[:], reply[usb.HeaderSize:usb.HeaderSize+n], from); err != nil {
				break
			}
		}
	}
}
