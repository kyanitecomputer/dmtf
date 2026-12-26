// SPDX-License-Identifier: Apache-2.0 OR MIT
// Copyright (c) The Kyanite Authors

package platform

import (
	"fmt"

	"src.kyanite.computer/dmtf/pldm"
	"src.kyanite.computer/dmtf/pldm/base"
)

// EventClass is the kind of an event, which gives the format of its data
// (Table 11). The values from 0xF0 to 0xFE are for OEM events.
type EventClass uint8

// Event classes.
const (
	ClassSensor              EventClass = 0x00 // read with ParseSensorEvent
	ClassEffecter            EventClass = 0x01
	ClassRedfishTaskExecuted EventClass = 0x02
	ClassRedfishMessage      EventClass = 0x03
	ClassPDRRepositoryChange EventClass = 0x04
	ClassMessagePoll         EventClass = 0x05
	ClassHeartbeat           EventClass = 0x06 // read with ParseHeartbeatEvent
	ClassCPER                EventClass = 0x07
	ClassStructuredAttribute EventClass = 0x08
)

var classNames = [...]string{
	ClassSensor:              "Sensor",
	ClassEffecter:            "Effecter",
	ClassRedfishTaskExecuted: "RedfishTaskExecuted",
	ClassRedfishMessage:      "RedfishMessage",
	ClassPDRRepositoryChange: "PDRRepositoryChange",
	ClassMessagePoll:         "MessagePoll",
	ClassHeartbeat:           "Heartbeat",
	ClassCPER:                "CPER",
	ClassStructuredAttribute: "StructuredAttribute",
}

// String returns the name of a class defined by DSP0248, or its value in
// hexadecimal.
func (c EventClass) String() string {
	if int(c) < len(classNames) {
		return classNames[c]
	}
	return fmt.Sprintf("EventClass(0x%02x)", uint8(c))
}

// eventHeaderSize is the size of a PlatformEventMessage request without the
// event data.
const eventHeaderSize = 3

// Event is the payload of a PlatformEventMessage request (Table 15).
type Event struct {
	TID   base.TID // of the terminus that reports the event
	Class EventClass

	// Data is the event data in the format of the class. After parsing it
	// aliases the payload.
	Data []byte
}

// Encode writes the payload to dst and returns its size. It returns
// [pldm.ErrShortBuffer] if dst is too small. The event data is not checked.
func (e *Event) Encode(dst []byte) (int, error) {
	size := eventHeaderSize + len(e.Data)
	if len(dst) < size {
		return 0, pldm.ErrShortBuffer
	}
	dst[0] = eventFormatVersion
	dst[1] = byte(e.TID)
	dst[2] = byte(e.Class)
	copy(dst[eventHeaderSize:], e.Data)
	return size, nil
}

// ParseEvent reads the payload of a PlatformEventMessage request. It returns
// ErrFormatVersion for an unknown format version and ErrLength for a payload
// that is too short. The event data is not checked.
func ParseEvent(b []byte) (Event, error) {
	if len(b) == 0 {
		return Event{}, ErrLength
	}
	if b[0] != eventFormatVersion {
		return Event{}, ErrFormatVersion
	}
	if len(b) < eventHeaderSize {
		return Event{}, ErrLength
	}
	return Event{TID: base.TID(b[1]), Class: EventClass(b[2]), Data: b[eventHeaderSize:]}, nil
}

// EventStatus is what the event receiver did with an event that it accepted
// (Table 15).
type EventStatus uint8

// Event statuses.
const (
	NoLogging          EventStatus = 0 // the receiver has no PLDM event log
	LoggingDisabled    EventStatus = 1
	LogFull            EventStatus = 2
	AcceptedForLogging EventStatus = 3 // will be logged, unless the log fills up
	Logged             EventStatus = 4
	LoggingRejected    EventStatus = 5 // filtered out
)

// EventResponseSize is the size of the payload of a successful
// PlatformEventMessage response, completion code included.
const EventResponseSize = 2

// EventResponse is the payload of a PlatformEventMessage response (Table 15).
// With a completion code other than [pldm.Success] there is no status.
type EventResponse struct {
	CompletionCode pldm.CompletionCode
	Status         EventStatus
}

// Encode writes the payload to dst and returns its size. It returns
// [pldm.ErrFieldRange] for an undefined status and [pldm.ErrShortBuffer] if
// dst is too small.
func (r EventResponse) Encode(dst []byte) (int, error) {
	size := 1
	if r.CompletionCode == pldm.Success {
		if r.Status > LoggingRejected {
			return 0, pldm.ErrFieldRange
		}
		size = EventResponseSize
	}
	if len(dst) < size {
		return 0, pldm.ErrShortBuffer
	}
	dst[0] = byte(r.CompletionCode)
	if size == EventResponseSize {
		dst[1] = byte(r.Status)
	}
	return size, nil
}

// ParseEventResponse reads the payload of a PlatformEventMessage response. It
// returns ErrLength for a payload of the wrong size. The status may be
// undefined.
func ParseEventResponse(b []byte) (EventResponse, error) {
	if len(b) == 0 {
		return EventResponse{}, ErrLength
	}
	if cc := pldm.CompletionCode(b[0]); cc != pldm.Success {
		return EventResponse{CompletionCode: cc}, nil
	}
	if len(b) != EventResponseSize {
		return EventResponse{}, ErrLength
	}
	return EventResponse{Status: EventStatus(b[1])}, nil
}
