// SPDX-License-Identifier: Apache-2.0 OR MIT
// Copyright (c) The Kyanite Authors

package platform

import (
	"errors"

	"src.kyanite.computer/dmtf/pldm"
)

// ResponderConfig configures a [Responder].
type ResponderConfig struct {
	// Event takes an event from a peer and returns what became of it. It is
	// required. The data of a sensor or heartbeat event is valid; that of
	// other classes is not checked. e.Data is only valid during the call.
	Event func(from pldm.Peer, e Event) EventStatus
}

// Responder is the event receiver of a management controller: it answers
// PlatformEventMessage. It is a [pldm.Handler] for [pldm.TypePlatform].
//
// A terminus sends an event again if it gets no response. [pldm.Responder]
// recognizes that, so that Event is not called twice.
type Responder struct {
	cfg ResponderConfig
}

var _ pldm.Handler = (*Responder)(nil)

// Init configures r. It returns ErrConfig without an Event function.
func (r *Responder) Init(c ResponderConfig) error {
	if c.Event == nil {
		return ErrConfig
	}
	*r = Responder{cfg: c}
	return nil
}

// HandlePLDM answers one request. It implements [pldm.Handler].
func (r *Responder) HandlePLDM(from pldm.Peer, req pldm.Message, payload []byte) int {
	if req.Datagram() {
		return 0 // an event needs an acknowledgment
	}
	if req.Command() != CmdPlatformEventMessage {
		payload[0] = byte(pldm.ErrorUnsupportedCommand)
		return 1
	}
	// Without room for the status, the terminus would send the event again.
	if len(payload) < EventResponseSize {
		payload[0] = byte(pldm.Error)
		return 1
	}
	n, err := r.event(from, req.Payload()).Encode(payload)
	if err != nil {
		payload[0] = byte(pldm.Error)
		return 1
	}
	return n
}

func (r *Responder) event(from pldm.Peer, b []byte) EventResponse {
	e, err := ParseEvent(b)
	switch {
	case errors.Is(err, ErrFormatVersion):
		return EventResponse{CompletionCode: UnsupportedEventFormatVersion}
	case err != nil:
		return EventResponse{CompletionCode: pldm.ErrorInvalidLength}
	}
	switch e.Class {
	case ClassSensor:
		_, err = ParseSensorEvent(e.Data)
	case ClassHeartbeat:
		_, err = ParseHeartbeatEvent(e.Data)
	}
	switch {
	case errors.Is(err, ErrLength):
		return EventResponse{CompletionCode: pldm.ErrorInvalidLength}
	case err != nil:
		return EventResponse{CompletionCode: pldm.ErrorInvalidData}
	}
	return EventResponse{Status: r.cfg.Event(from, e)}
}
