// SPDX-License-Identifier: Apache-2.0 OR MIT
// Copyright (c) The Kyanite Authors

// Package platform implements event messages of PLDM for platform monitoring
// and control, PLDM type 2, DMTF DSP0248 1.4.0, with the boot related state
// sets of DSP0249 1.4.0. A management controller uses it to log what a host
// reports while it boots.
//
// The management controller sends SetEventReceiver to tell a terminus where
// its events go. The terminus then sends each event as a PlatformEventMessage
// request, which a [Responder] checks and passes to the application.
// [ParseSensorEvent] and [ParseHeartbeatEvent] read the data of an event.
//
// Polling for events, events that take several messages, PDRs and the sensor
// and effecter commands are not implemented yet. A sensor event names the
// sensor but not its state set, which is in the PDR of the sensor. Without
// PDRs both sides have to agree on the sensor IDs.
//
// The functions work on message payloads, the bytes after the header that
// [pldm.Message.Payload] returns. The response to SetEventReceiver is only a
// completion code.
package platform

import (
	"errors"

	"src.kyanite.computer/dmtf/pldm"
)

// Version is the version a terminus reports for [pldm.TypePlatform] when it
// follows DSP0248 1.4.0 (clause 8).
const Version pldm.Version = 0xF1F4F000

// Codes of the event commands (DSP0248 clause 33, Table 95).
const (
	CmdSetEventReceiver            = 0x04
	CmdGetEventReceiver            = 0x05
	CmdPlatformEventMessage        = 0x0A
	CmdPollForPlatformEventMessage = 0x0B
	CmdEventMessageSupported       = 0x0C
	CmdEventMessageBufferSize      = 0x0D
)

// Completion codes of SetEventReceiver (Table 13).
const (
	// InvalidProtocolType answers a transport that the terminus does not use.
	InvalidProtocolType pldm.CompletionCode = 0x80

	// EnableMethodNotSupported answers an [EventEnable] that the terminus
	// does not support.
	EnableMethodNotSupported pldm.CompletionCode = 0x81

	// HeartbeatFrequencyTooHigh answers a heartbeat interval that is too
	// short for the terminus.
	HeartbeatFrequencyTooHigh pldm.CompletionCode = 0x82
)

// UnsupportedEventFormatVersion answers a PlatformEventMessage whose format
// version is not 1 (Table 15).
const UnsupportedEventFormatVersion pldm.CompletionCode = 0x81

// eventFormatVersion is the format version of event messages and of the event
// data that has one.
const eventFormatVersion = 0x01

var (
	// ErrLength is returned for a payload or event data that is not as long
	// as its format says. A responder answers it with
	// [pldm.ErrorInvalidLength].
	ErrLength = errors.New("pldm/platform: wrong length")

	// ErrFormatVersion is returned for a format version other than 1. A
	// responder answers it with [UnsupportedEventFormatVersion] if it is that
	// of the event message.
	ErrFormatVersion = errors.New("pldm/platform: unsupported event format version")

	// ErrConfig is returned by Responder.Init for an invalid configuration.
	ErrConfig = errors.New("pldm/platform: invalid configuration")
)
