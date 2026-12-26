// SPDX-License-Identifier: Apache-2.0 OR MIT
// Copyright (c) The Kyanite Authors

package mctp

import (
	"src.kyanite.computer/dmtf/mctp"
	"src.kyanite.computer/dmtf/pldm"
)

// Responder answers the PLDM requests that an [mctp.Endpoint] receives. It is
// a [pldm.Responder], with its handlers and its treatment of retries. Handlers
// get the EID of the requester as the [pldm.Peer].
//
// A Responder is not safe for concurrent use.
type Responder struct {
	ep *mctp.Endpoint
	r  pldm.Responder
}

// Init prepares r to answer from ep. It returns the errors of
// [pldm.Responder.Init].
func (r *Responder) Init(ep *mctp.Endpoint, c pldm.ResponderConfig) error {
	r.ep = ep
	return r.r.Init(c)
}

// Handle processes the message m that the endpoint received and returns a
// Fragmenter that sends the response through m.Link at transmission unit unit,
// or false if there is none. The response is valid until the next call to
// Handle, so it has to be sent, or its packets copied, before that.
//
// Messages to be dropped return an error: ErrNotPLDM, [pldm.ErrNotRequest] for
// one without the tag owner bit, which belongs to a [Requester], ErrEID if the
// sender has no EID, and the errors of [pldm.Responder.Handle]. For a unit
// below [mctp.BaselineTransmissionUnit], Handle returns
// [mctp.ErrTransmissionUnit] and does not act on the request.
func (r *Responder) Handle(m mctp.Message, unit int, now mctp.Time) (mctp.Fragmenter, bool, error) {
	if err := check(m); err != nil {
		return mctp.Fragmenter{}, false, err
	}
	if !m.TagOwner {
		return mctp.Fragmenter{}, false, pldm.ErrNotRequest
	}
	if !m.Source.IsUnicast() {
		return mctp.Fragmenter{}, false, ErrEID
	}
	if unit < mctp.BaselineTransmissionUnit {
		return mctp.Fragmenter{}, false, mctp.ErrTransmissionUnit
	}
	resp, err := r.r.Handle(peerOf(m.Source), m.Body, wall(now))
	if err != nil || resp == nil {
		return mctp.Fragmenter{}, false, err
	}
	f, err := r.ep.Reply(m, false, resp, unit)
	return f, err == nil, err
}
