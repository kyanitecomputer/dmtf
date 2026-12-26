// SPDX-License-Identifier: Apache-2.0 OR MIT
// Copyright (c) The Kyanite Authors

// Package mctp carries PLDM messages over MCTP, DMTF DSP0241 1.0.0. It
// connects the termini of package pldm to an [mctp.Endpoint].
//
// The body of an MCTP message of type [mctp.TypePLDM] is one PLDM message,
// without a message integrity check. A [Requester] sends requests and matches
// the responses, a [Responder] answers the requests of others. The
// application passes them each PLDM message the endpoint receives: one with
// the tag owner bit to the Responder, any other to the Requester.
//
// PLDM tells requesters apart by their transport address, which is the EID,
// so both sides need one: a device without an EID gets it from the bus owner
// first (see package mctp/control). [pldm.Peer] is the EID. It is what the
// sender claims, not proof of who sent the message.
//
// An endpoint that supports PLDM reports it with a control.TypeSupport of type
// [mctp.TypePLDM] and version [Version].
//
// As in the packages it connects, nothing here does I/O, starts goroutines or
// reads a clock, and the only allocations happen in the Init methods.
package mctp

import (
	"errors"
	"time"

	"src.kyanite.computer/dmtf/mctp"
	"src.kyanite.computer/dmtf/pldm"
)

// Version is the version of DSP0241 that Get MCTP Version Support reports for
// PLDM (DSP0236 13.7), in the encoding of control.Version.
const Version = 0xF1F0F000

var (
	// ErrNotPLDM is returned for an MCTP message of another type, or with the
	// IC bit set, which DSP0241 Table 1 requires to be clear.
	ErrNotPLDM = errors.New("pldm/mctp: not a PLDM message")

	// ErrEID is returned for a peer whose EID is not a unicast one.
	ErrEID = errors.New("pldm/mctp: peer has no unicast EID")
)

func check(m mctp.Message) error {
	if m.Type != mctp.TypePLDM || m.IC {
		return ErrNotPLDM
	}
	return nil
}

func peerOf(eid mctp.EID) pldm.Peer { return pldm.Peer(eid) }

// wall converts to the clock of package pldm, which only compares times.
func wall(t mctp.Time) time.Time { return time.Unix(0, int64(t)) }
