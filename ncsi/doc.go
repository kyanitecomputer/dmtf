// SPDX-License-Identifier: Apache-2.0 OR MIT
// Copyright (c) The Kyanite Authors

// Package ncsi implements the management controller side of the Network
// Controller Sideband Interface (DSP0222): the control packet codec and a
// [Manager] that finds a network controller, configures a channel for
// pass-through traffic and watches its link.
//
// # Codec
//
// A control packet is a 16-byte header, a payload padded to four bytes and a
// checksum (8.2). [AppendCommand] encodes a [Request], [ParseResponse] and
// [ParseAEN] decode what the controller sends, and the Parse functions for
// each response turn its data into a struct. Every command the manager uses
// is a type here, with the rest of the commands of Table 21 that need no
// state; [OEM] and [Raw] carry anything else.
//
// The packets are the same on every binding. The Ethernet framing of NC-SI
// over RBT is in package rbt.
//
// # Manager
//
// The Manager performs the startup sequence of 6.1.14.2 and keeps the
// channel enabled. It is a state machine that does no I/O: the caller sends
// the packets [Manager.Poll] returns, passes the received ones to
// [Manager.Receive] and calls Poll again at [Manager.Deadline]. It starts no
// goroutines and never reads a clock.
//
//	m, _ := ncsi.NewManager(cfg)
//	for {
//		pkt, _ := m.Poll(now, buf)
//		if pkt != nil {
//			send(rbt.AppendFrame(nil, mac, pkt))
//		}
//		// wait for a frame or for m.Deadline(), then
//		_ = m.Receive(now, controlPacket)
//	}
//
// The NC side is not implemented, except for the helpers [AppendResponse],
// [AppendAEN] and [ParseCommand] that emulators and tests of it need.
//
// Not covered: hardware arbitration, the delayed response mechanism, the
// Fibre Channel, InfiniBand and partition commands of Table 21, PLDM and
// SPDM over NC-SI, and the MCTP binding (DSP0261).
package ncsi
