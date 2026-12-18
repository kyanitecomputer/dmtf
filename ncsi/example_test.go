// SPDX-License-Identifier: Apache-2.0 OR MIT
// Copyright (c) The Kyanite Authors

package ncsi_test

import (
	"fmt"
	"time"

	"src.kyanite.computer/dmtf/ncsi"
	"src.kyanite.computer/dmtf/ncsi/rbt"
)

// A Manager sends its commands as control packets, which an RBT transport
// frames as Ethernet.
func ExampleManager() {
	cfg := ncsi.DefaultConfig()
	cfg.MAC = [6]byte{0x02, 0x00, 0x00, 0x00, 0x00, 0x01}
	m, err := ncsi.NewManager(cfg)
	if err != nil {
		panic(err)
	}
	buf := make([]byte, 64)
	pkt, err := m.Poll(time.Unix(0, 0), buf)
	if err != nil {
		panic(err)
	}
	h, _ := ncsi.ParseHeader(pkt)
	frame := rbt.AppendFrame(nil, cfg.MAC, pkt)
	fmt.Println(h.Type, h.Channel, len(frame))
	// Output: Select Package package 0 60
}

// Encoding a command by hand.
func ExampleAppendCommand() {
	pkt, _ := ncsi.AppendCommand(nil, ncsi.NewChannelID(0, 1), 7, ncsi.SetMACAddress{
		Addr:   [6]byte{0x02, 0, 0, 0, 0, 1},
		Index:  1,
		Enable: true,
	})
	fmt.Printf("% x\n", pkt)
	// Output: 00 01 00 07 0e 01 00 08 00 00 00 00 00 00 00 00 02 00 00 00 00 01 01 01 ff ff ee ed
}
