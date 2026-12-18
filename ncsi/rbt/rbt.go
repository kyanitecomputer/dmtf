// SPDX-License-Identifier: Apache-2.0 OR MIT
// Copyright (c) The Kyanite Authors

// Package rbt frames NC-SI control packets as Ethernet frames for the RMII
// Based Transport (DSP0222 8.1): destination address broadcast, EtherType
// 0x88F8, payload padded to the Ethernet minimum.
//
// Frames here carry no FCS; the MAC adds and checks it.
package rbt

import (
	"bytes"
	"errors"
)

// Frame layout (DSP0222 8.1.1, Table 9).
const (
	// EtherType identifies NC-SI control packets (8.1.1.3).
	EtherType = 0x88F8

	// HeaderSize is the Ethernet header: destination, source, EtherType.
	HeaderSize = 14

	// MinPayload is the smallest Ethernet payload, to which control packets
	// are padded (8.1.3, 8.2.2.4).
	MinPayload = 46
)

// ErrNotControl is returned by [Parse] for a frame that is no NC-SI control
// frame.
var ErrNotControl = errors.New("rbt: not an NC-SI control frame")

// Broadcast is the destination address of control packets (8.1.1.1), and the
// source address a network controller uses (8.1.1.2).
var Broadcast = [6]byte{0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF}

// AppendFrame appends the Ethernet frame that carries the control packet pkt,
// sent from src, to dst.
func AppendFrame(dst []byte, src [6]byte, pkt []byte) []byte {
	dst = append(dst, Broadcast[:]...)
	dst = append(dst, src[:]...)
	dst = append(dst, EtherType>>8, EtherType&0xFF)
	dst = append(dst, pkt...)
	if n := MinPayload - len(pkt); n > 0 {
		dst = append(dst, make([]byte, n)...)
	}
	return dst
}

// Parse returns the control packet in an NC-SI frame and the source address.
// The packet includes any Ethernet padding, which the control packet's own
// length field excludes. It returns [ErrNotControl] for a frame of another
// EtherType or without a payload.
func Parse(frame []byte) (pkt []byte, src [6]byte, err error) {
	if !IsControl(frame) {
		return nil, src, ErrNotControl
	}
	copy(src[:], frame[6:12])
	return frame[HeaderSize:], src, nil
}

// IsControl reports whether frame is an NC-SI control frame by its EtherType.
func IsControl(frame []byte) bool {
	return len(frame) > HeaderSize && bytes.Equal(frame[12:14], []byte{EtherType >> 8, EtherType & 0xFF})
}
