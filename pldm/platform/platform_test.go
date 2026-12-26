// SPDX-License-Identifier: Apache-2.0 OR MIT
// Copyright (c) The Kyanite Authors

package platform

import (
	"bytes"
	"errors"
	"math"
	"testing"

	"src.kyanite.computer/dmtf/pldm"
)

type encoder interface {
	Encode(dst []byte) (int, error)
}

func parse[T any](f func([]byte) (T, error), reencode func(*T) encoder) func([]byte) (encoder, error) {
	return func(b []byte) (encoder, error) {
		v, err := f(b)
		return reencode(&v), err
	}
}

var (
	parseReceiver  = parse(ParseSetEventReceiverRequest, func(v *SetEventReceiverRequest) encoder { return v })
	parseEvent     = parse(ParseEvent, func(v *Event) encoder { return v })
	parseResponse  = parse(ParseEventResponse, func(v *EventResponse) encoder { return *v })
	parseSensor    = parse(ParseSensorEvent, func(v *SensorEvent) encoder { return v })
	parseHeartbeat = parse(ParseHeartbeatEvent, func(v *HeartbeatEvent) encoder { return *v })
)

// bootEvent is the data of an event that says that the boot progress went from
// memory initialization to starting the operating system.
var bootEvent = []byte{0x34, 0x12, 0x01, 0x01, 0x15, 0x03}

var vectors = []struct {
	name  string
	b     []byte
	value encoder
	parse func([]byte) (encoder, error)
	// min is the size of the shortest valid payload if the last field can
	// have any length.
	min int
}{
	// Encoded by OpenBMC libpldm d83b4477.
	{
		name:  "SetEventReceiver",
		b:     []byte{0x01, 0x00, 0x08},
		value: &SetEventReceiverRequest{Enable: EnableAsync, Address: []byte{8}},
		parse: parseReceiver,
	},
	{
		name:  "SetEventReceiver keep alive",
		b:     []byte{0x03, 0x00, 0x08, 0x34, 0x12},
		value: &SetEventReceiverRequest{Enable: EnableAsyncKeepAlive, Address: []byte{8}, Heartbeat: 0x1234},
		parse: parseReceiver,
	},
	{
		name:  "PlatformEventMessage",
		b:     append([]byte{0x01, 0x42, 0x00}, bootEvent...),
		value: &Event{TID: 0x42, Class: ClassSensor, Data: bootEvent},
		parse: parseEvent,
		min:   3,
	},
	{name: "PlatformEventMessage response", b: []byte{0x00, 0x04}, value: EventResponse{Status: Logged}, parse: parseResponse},
	{
		name: "state sensor",
		b:    bootEvent,
		value: &SensorEvent{
			SensorID: 0x1234, Kind: StateSensorState, Offset: 1,
			State: uint8(BootOSStart), Previous: uint8(BootMemory),
		},
		parse: parseSensor,
	},
	// Written by hand from Table 19; libpldm d83b4477 decodes them to these
	// values.
	{
		name: "numeric sensor sint16",
		b:    []byte{0x34, 0x12, 0x02, 0x09, 0x08, 0x03, 0xFE, 0xFF},
		value: &SensorEvent{
			SensorID: 0x1234, Kind: NumericSensorState,
			State: uint8(NumericUpperCritical), Previous: uint8(NumericUpperWarning),
			Size: SizeSint16, Reading: -2,
		},
		parse: parseSensor,
	},
	{
		name: "numeric sensor uint32",
		b:    []byte{0x34, 0x12, 0x02, 0x09, 0x08, 0x04, 0x78, 0x56, 0x34, 0x92},
		value: &SensorEvent{
			SensorID: 0x1234, Kind: NumericSensorState,
			State: uint8(NumericUpperCritical), Previous: uint8(NumericUpperWarning),
			Size: SizeUint32, Reading: 0x92345678,
		},
		parse: parseSensor,
	},
	{
		name:  "operational state",
		b:     []byte{0x34, 0x12, 0x00, 0x04, 0x00},
		value: &SensorEvent{SensorID: 0x1234, Kind: SensorOpState, State: uint8(OpFailed), Previous: uint8(OpEnabled)},
		parse: parseSensor,
	},
	// Written by hand from Tables 13 and 26.
	{
		name:  "SetEventReceiver vendor transport",
		b:     []byte{0x02, 0xFF, 0x01, 0x02, 0x03, 0x04, 0x05},
		value: &SetEventReceiverRequest{Enable: EnablePolling, Transport: TransportVendor, Address: []byte{1, 2, 3, 4, 5}},
		parse: parseReceiver,
		min:   3,
	},
	{name: "heartbeat", b: []byte{0x01, 0xFE}, value: HeartbeatEvent{Sequence: 0xFE}, parse: parseHeartbeat},
}

func TestVectors(t *testing.T) {
	for _, v := range vectors {
		t.Run(v.name, func(t *testing.T) {
			dst := make([]byte, len(v.b)+1)
			if n, err := v.value.Encode(dst); err != nil || !bytes.Equal(dst[:n], v.b) {
				t.Fatalf("Encode() = % x, %v; want % x", dst[:n], err, v.b)
			}
			got, err := v.parse(v.b)
			if err != nil {
				t.Fatalf("parse: %v", err)
			}
			clear(dst)
			if n, err := got.Encode(dst); err != nil || !bytes.Equal(dst[:n], v.b) {
				t.Errorf("parsed %+v, want %+v", got, v.value)
			}
			for n := range v.b {
				if n, err := v.value.Encode(make([]byte, n)); n != 0 || !errors.Is(err, pldm.ErrShortBuffer) {
					t.Errorf("Encode to a short buffer = %d, %v; want 0, ErrShortBuffer", n, err)
				}
				if v.min != 0 && n >= v.min {
					continue
				}
				if _, err := v.parse(v.b[:n]); !errors.Is(err, ErrLength) {
					t.Errorf("parse of %d bytes: %v, want ErrLength", n, err)
				}
			}
			if _, err := v.parse(append(bytes.Clone(v.b), 0)); v.min == 0 && !errors.Is(err, ErrLength) {
				t.Errorf("parse with a trailing byte: %v, want ErrLength", err)
			}
		})
	}
}

func TestParsedFields(t *testing.T) {
	r, err := ParseSetEventReceiverRequest([]byte{0x03, 0x00, 0x08, 0x34, 0x12})
	if err != nil || r.Enable != EnableAsyncKeepAlive || r.Transport != TransportMCTP ||
		!bytes.Equal(r.Address, []byte{8}) || r.Heartbeat != 0x1234 {
		t.Errorf("SetEventReceiver: %+v, %v", r, err)
	}
	e, err := ParseSensorEvent(bootEvent)
	want := SensorEvent{SensorID: 0x1234, Kind: StateSensorState, Offset: 1, State: 21, Previous: 3}
	if err != nil || e != want {
		t.Errorf("sensor event: %+v, %v; want %+v", e, err, want)
	}
	// A terminus has to see bad values to answer them.
	r, err = ParseSetEventReceiverRequest([]byte{0x04, 0x02, 0x00})
	if err != nil || r.Enable != 4 || r.Transport != 2 {
		t.Errorf("undefined values: %+v, %v", r, err)
	}
	if r, err := ParseEventResponse([]byte{0x81, 0xAA, 0xBB}); err != nil || r != (EventResponse{CompletionCode: 0x81}) {
		t.Errorf("error response: %+v, %v", r, err)
	}
	var dst [1]byte
	if n, err := (EventResponse{CompletionCode: 0x81, Status: 9}).Encode(dst[:]); n != 1 || err != nil || dst[0] != 0x81 {
		t.Errorf("error response: % x, %v", dst[:n], err)
	}
}

// Every size at the ends of its range and just outside of it.
func TestReadings(t *testing.T) {
	for _, tt := range []struct {
		size     DataSize
		min, max int64
		n        int
	}{
		{SizeUint8, 0, math.MaxUint8, 1},
		{SizeSint8, math.MinInt8, math.MaxInt8, 1},
		{SizeUint16, 0, math.MaxUint16, 2},
		{SizeSint16, math.MinInt16, math.MaxInt16, 2},
		{SizeUint32, 0, math.MaxUint32, 4},
		{SizeSint32, math.MinInt32, math.MaxInt32, 4},
		{SizeUint64, 0, -1, 8}, // -1 is the largest uint64
		{SizeSint64, math.MinInt64, math.MaxInt64, 8},
	} {
		e := SensorEvent{SensorID: 1, Kind: NumericSensorState, State: 1, Previous: 1, Size: tt.size}
		var dst [MaxSensorEventSize]byte
		for _, e.Reading = range []int64{tt.min, tt.max} {
			n, err := e.Encode(dst[:])
			if err != nil || n != 6+tt.n {
				t.Errorf("size %d, %d: %d bytes, %v", tt.size, e.Reading, n, err)
			}
			if got, err := ParseSensorEvent(dst[:n]); err != nil || got != e {
				t.Errorf("size %d: %+v, %v; want %+v", tt.size, got, err, e)
			}
		}
		if tt.n == 8 {
			continue
		}
		for _, e.Reading = range []int64{tt.min - 1, tt.max + 1} {
			if _, err := e.Encode(dst[:]); !errors.Is(err, pldm.ErrFieldRange) {
				t.Errorf("size %d, %d: %v, want ErrFieldRange", tt.size, e.Reading, err)
			}
		}
	}
}

func TestEncodeErrors(t *testing.T) {
	for _, tt := range []struct {
		name  string
		value encoder
	}{
		{"enable", &SetEventReceiverRequest{Enable: 4, Address: []byte{8}}},
		{"no address", &SetEventReceiverRequest{Transport: TransportRBT}},
		{"MCTP address", &SetEventReceiverRequest{Address: []byte{8, 9}}},
		{"no heartbeat interval", &SetEventReceiverRequest{Enable: EnableAsyncKeepAlive, Address: []byte{8}}},
		{"status", EventResponse{Status: 6}},
		{"sensor ID 0", &SensorEvent{}},
		{"sensor ID FFFF", &SensorEvent{SensorID: 0xFFFF}},
		{"kind", &SensorEvent{SensorID: 1, Kind: 3}},
		{"offset", &SensorEvent{SensorID: 1, Kind: StateSensorState, Offset: 8}},
		{"size", &SensorEvent{SensorID: 1, Kind: NumericSensorState, Size: 8}},
	} {
		if _, err := tt.value.Encode(make([]byte, 64)); !errors.Is(err, pldm.ErrFieldRange) {
			t.Errorf("%s: %v, want ErrFieldRange", tt.name, err)
		}
	}
}

func TestParseErrors(t *testing.T) {
	for _, tt := range []struct {
		name  string
		b     []byte
		parse func([]byte) (encoder, error)
		want  error
	}{
		{"event format version", []byte{2, 0x42, 0}, parseEvent, ErrFormatVersion},
		{"short event of a new version", []byte{2}, parseEvent, ErrFormatVersion},
		{"heartbeat format version", []byte{2, 0}, parseHeartbeat, ErrFormatVersion},
		{"no address", []byte{1, 1}, parseReceiver, ErrLength},
		{"MCTP address", []byte{1, 0, 8, 9}, parseReceiver, ErrLength},
		{"sensor ID 0", []byte{0, 0, 0, 0, 0}, parseSensor, pldm.ErrFieldRange},
		{"sensor ID FFFF", []byte{0xFF, 0xFF, 0, 0, 0}, parseSensor, pldm.ErrFieldRange},
		{"kind", []byte{1, 0, 3, 0, 0}, parseSensor, pldm.ErrFieldRange},
		{"offset", []byte{1, 0, 1, 8, 0, 0}, parseSensor, pldm.ErrFieldRange},
		{"size", []byte{1, 0, 2, 0, 0, 8, 0}, parseSensor, pldm.ErrFieldRange},
	} {
		if _, err := tt.parse(tt.b); !errors.Is(err, tt.want) {
			t.Errorf("%s: %v, want %v", tt.name, err, tt.want)
		}
	}
}

// Names from DSP0248 1.4.0, Table 11, and DSP0249 1.4.0, Table 7, at both ends
// of each list and at places where a missing entry would show.
func TestNames(t *testing.T) {
	for _, tt := range []struct{ got, want string }{
		{ClassSensor.String(), "Sensor"},
		{ClassHeartbeat.String(), "Heartbeat"},
		{ClassStructuredAttribute.String(), "StructuredAttribute"},
		{EventClass(0xF0).String(), "EventClass(0xf0)"},
		{BootProgress(0).String(), "unknown"},
		{BootMemory.String(), "memory initialization"},
		{BootSMBus.String(), "SMBus initialization"},
		{BootOSStart.String(), "starting operating system boot process"},
		{BootPrimaryProcessor.String(), "primary processor initialization"},
		{BootProgress(27).String(), "BootProgress(27)"},
		{BootNoError.String(), "no boot error"},
		{BootRemoteMediaNotFound.String(), "remote media server not found"},
		{BootError(6).String(), "BootError(6)"},
		{POSTNoError.String(), "no POST error"},
		{POSTNoUsableMemory.String(), "no usable system memory"},
		{POSTFirmwareCorrupted.String(), "firmware ROM corruption"},
		{POSTProcessorSelfTest.String(), "processor self-test failure"},
		{POSTError(16).String(), "POSTError(16)"},
	} {
		if tt.got != tt.want {
			t.Errorf("got %q, want %q", tt.got, tt.want)
		}
	}
}

func FuzzParse(f *testing.F) {
	for i, v := range vectors {
		f.Add(uint8(i), v.b)
	}
	parsers := []func([]byte) (encoder, error){parseReceiver, parseEvent, parseSensor, parseHeartbeat}
	f.Fuzz(func(t *testing.T, which uint8, b []byte) {
		v, err := parsers[int(which)%len(parsers)](b)
		if err != nil {
			return
		}
		dst := make([]byte, len(b))
		n, err := v.Encode(dst)
		if errors.Is(err, pldm.ErrFieldRange) {
			if _, ok := v.(*SetEventReceiverRequest); ok {
				return // values that the terminus answers with an error
			}
		}
		if err != nil || !bytes.Equal(dst[:n], b) {
			t.Fatalf("% x became % x, %v", b, dst[:n], err)
		}
	})
}
