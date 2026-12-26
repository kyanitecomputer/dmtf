// SPDX-License-Identifier: Apache-2.0 OR MIT
// Copyright (c) The Kyanite Authors

package platform

import (
	"encoding/binary"
	"math"

	"src.kyanite.computer/dmtf/pldm"
)

// SensorEventKind says which state of a sensor changed (Table 19,
// SensorEventClass).
type SensorEventKind uint8

// Kinds of sensor events.
const (
	SensorOpState      SensorEventKind = 0 // the sensor itself; an OpState
	StateSensorState   SensorEventKind = 1 // a state of the sensor's state set
	NumericSensorState SensorEventKind = 2 // a NumericState, with the reading
)

// OpState is the operational state of a sensor (Table 32).
type OpState uint8

// Operational states.
const (
	OpEnabled       OpState = 0
	OpDisabled      OpState = 1
	OpUnavailable   OpState = 2
	OpStatusUnknown OpState = 3
	OpFailed        OpState = 4
	OpInitializing  OpState = 5
	OpShuttingDown  OpState = 6
	OpInTest        OpState = 7
)

// NumericState is the state of a numeric sensor relative to its thresholds
// (Table 32).
type NumericState uint8

// Numeric sensor states.
const (
	NumericUnknown       NumericState = 0
	NumericNormal        NumericState = 1
	NumericWarning       NumericState = 2
	NumericCritical      NumericState = 3
	NumericFatal         NumericState = 4
	NumericLowerWarning  NumericState = 5
	NumericLowerCritical NumericState = 6
	NumericLowerFatal    NumericState = 7
	NumericUpperWarning  NumericState = 8
	NumericUpperCritical NumericState = 9
	NumericUpperFatal    NumericState = 10
)

// DataSize is the size and signedness of a sensor reading (Table 19,
// SensorDataSize).
type DataSize uint8

// Data sizes.
const (
	SizeUint8  DataSize = 0
	SizeSint8  DataSize = 1
	SizeUint16 DataSize = 2
	SizeSint16 DataSize = 3
	SizeUint32 DataSize = 4
	SizeSint32 DataSize = 5
	SizeUint64 DataSize = 6
	SizeSint64 DataSize = 7
)

func (s DataSize) bytes() int { return 1 << (s / 2) }

func (s DataSize) signed() bool { return s%2 == 1 }

// holds reports whether v is a value of size s. A uint64 is any int64 here.
func (s DataSize) holds(v int64) bool {
	if s >= SizeUint64 {
		return true
	}
	bits := 8 * s.bytes()
	if s.signed() {
		limit := int64(1) << (bits - 1)
		return -limit <= v && v < limit
	}
	return 0 <= v && v < 1<<bits
}

const (
	maxSensorOffset  = 7
	sensorHeaderSize = 3 // sensor ID and kind

	// MaxSensorEventSize is the size of the largest sensor event data.
	MaxSensorEventSize = sensorHeaderSize + 3 + 8
)

// SensorEvent is the event data of [ClassSensor] (Table 19).
type SensorEvent struct {
	SensorID uint16 // not 0 or 0xFFFF
	Kind     SensorEventKind

	// Offset is the sensor within a composite state sensor, 0 to 7. It is
	// only used with StateSensorState.
	Offset uint8

	// State is the new state and Previous the one before, or the same if that
	// is unknown. Kind says what the values mean.
	State, Previous uint8

	// Size and Reading are the reading that caused the event. They are only
	// used with NumericSensorState. A reading of SizeUint64 is converted, so
	// uint64(Reading) is the value.
	Size    DataSize
	Reading int64
}

func (e *SensorEvent) valid() bool {
	return e.SensorID != 0 && e.SensorID != math.MaxUint16 &&
		e.Kind <= NumericSensorState && e.Offset <= maxSensorOffset && e.Size <= SizeSint64
}

func (e *SensorEvent) size() int {
	switch e.Kind {
	case StateSensorState:
		return sensorHeaderSize + 3
	case NumericSensorState:
		return sensorHeaderSize + 3 + e.Size.bytes()
	}
	return sensorHeaderSize + 2
}

// Encode writes the event data to dst and returns its size. It returns
// [pldm.ErrFieldRange] for a reserved sensor ID, an undefined Kind or Size, an
// Offset above 7 or a Reading that does not fit its Size, and
// [pldm.ErrShortBuffer] if dst is too small.
func (e *SensorEvent) Encode(dst []byte) (int, error) {
	if !e.valid() || e.Kind == NumericSensorState && !e.Size.holds(e.Reading) {
		return 0, pldm.ErrFieldRange
	}
	size := e.size()
	if len(dst) < size {
		return 0, pldm.ErrShortBuffer
	}
	binary.LittleEndian.PutUint16(dst, e.SensorID)
	dst[2] = byte(e.Kind)
	b := dst[sensorHeaderSize:size]
	if e.Kind == StateSensorState {
		b[0] = e.Offset
		b = b[1:]
	}
	b[0], b[1] = e.State, e.Previous
	if e.Kind == NumericSensorState {
		b[2] = byte(e.Size)
		for i := range b[3:] {
			b[3+i] = byte(e.Reading >> (8 * i))
		}
	}
	return size, nil
}

// ParseSensorEvent reads the event data of [ClassSensor]. It returns ErrLength
// for data of the wrong size and [pldm.ErrFieldRange] for a reserved sensor
// ID, an undefined Kind or Size or an Offset above 7. The states may be
// undefined.
func ParseSensorEvent(b []byte) (SensorEvent, error) {
	if len(b) < sensorHeaderSize+2 {
		return SensorEvent{}, ErrLength
	}
	e := SensorEvent{SensorID: binary.LittleEndian.Uint16(b), Kind: SensorEventKind(b[2])}
	f := b[sensorHeaderSize:]
	switch e.Kind {
	case StateSensorState:
		if len(f) != 3 {
			return SensorEvent{}, ErrLength
		}
		e.Offset = f[0]
		f = f[1:]
	case NumericSensorState:
		if len(f) < 3 {
			return SensorEvent{}, ErrLength
		}
		e.Size = DataSize(f[2])
	}
	e.State, e.Previous = f[0], f[1]
	if !e.valid() {
		return SensorEvent{}, pldm.ErrFieldRange
	}
	if len(b) != e.size() {
		return SensorEvent{}, ErrLength
	}
	if e.Kind == NumericSensorState {
		e.Reading = reading(f[3:], e.Size.signed())
	}
	return e, nil
}

// reading returns the little-endian number in b, which has 1 to 8 bytes.
func reading(b []byte, signed bool) int64 {
	var v uint64
	for i, c := range b {
		v |= uint64(c) << (8 * i)
	}
	if unused := 64 - 8*len(b); signed {
		return int64(v<<unused) >> unused
	}
	return int64(v)
}

// HeartbeatEventSize is the size of the event data of [ClassHeartbeat].
const HeartbeatEventSize = 2

// HeartbeatEvent is the event data of [ClassHeartbeat] (Table 26).
type HeartbeatEvent struct {
	// Sequence goes up by one with every heartbeat, so a gap means that some
	// were lost. It wraps around.
	Sequence uint8
}

// Encode writes the event data to dst and returns its size. It returns
// [pldm.ErrShortBuffer] if dst is too small.
func (e HeartbeatEvent) Encode(dst []byte) (int, error) {
	if len(dst) < HeartbeatEventSize {
		return 0, pldm.ErrShortBuffer
	}
	dst[0] = eventFormatVersion
	dst[1] = e.Sequence
	return HeartbeatEventSize, nil
}

// ParseHeartbeatEvent reads the event data of [ClassHeartbeat]. It returns
// ErrLength for data of the wrong size and ErrFormatVersion for an unknown
// format version.
func ParseHeartbeatEvent(b []byte) (HeartbeatEvent, error) {
	if len(b) != HeartbeatEventSize {
		return HeartbeatEvent{}, ErrLength
	}
	if b[0] != eventFormatVersion {
		return HeartbeatEvent{}, ErrFormatVersion
	}
	return HeartbeatEvent{Sequence: b[1]}, nil
}
