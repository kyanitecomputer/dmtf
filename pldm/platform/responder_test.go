// SPDX-License-Identifier: Apache-2.0 OR MIT
// Copyright (c) The Kyanite Authors

package platform

import (
	"bytes"
	"errors"
	"slices"
	"testing"
	"time"

	"src.kyanite.computer/dmtf/pldm"
)

func newResponder(t testing.TB, event func(pldm.Peer, Event) EventStatus) *Responder {
	t.Helper()
	r := new(Responder)
	if err := r.Init(ResponderConfig{Event: event}); err != nil {
		t.Fatal(err)
	}
	return r
}

func TestResponder(t *testing.T) {
	if err := new(Responder).Init(ResponderConfig{}); !errors.Is(err, ErrConfig) {
		t.Errorf("no Event function: %v, want ErrConfig", err)
	}

	status := Logged
	var from pldm.Peer
	var got []Event
	r := newResponder(t, func(peer pldm.Peer, e Event) EventStatus {
		from = peer
		e.Data = bytes.Clone(e.Data)
		got = append(got, e)
		return status
	})
	const cmd = 0x0A // DSP0248 1.4.0, Table 95
	// Completion codes from DSP0240 1.2.1, Table 5, and DSP0248 1.4.0,
	// Table 15.
	for _, tt := range []struct {
		name   string
		first  byte // byte 0 of the header; 0 for a request
		cmd    byte
		b      []byte
		size   int // of the response buffer; 0 for one that is large enough
		status EventStatus
		want   []byte
		class  int // of the event the application gets, or -1
	}{
		{name: "sensor event", cmd: cmd, b: append([]byte{1, 0x42, 0}, bootEvent...), status: Logged, want: []byte{0, 4}},
		{name: "heartbeat", cmd: cmd, b: []byte{1, 0x42, 6, 1, 9}, want: []byte{0, 0}, class: 6},
		{name: "OEM event", cmd: cmd, b: []byte{1, 0x42, 0xF0}, status: LoggingRejected, want: []byte{0, 5}, class: 0xF0},
		{name: "no payload", cmd: cmd, want: []byte{0x03}, class: -1},
		{name: "short", cmd: cmd, b: []byte{1, 0x42}, want: []byte{0x03}, class: -1},
		{name: "format version", cmd: cmd, b: []byte{2, 0x42, 0}, want: []byte{0x81}, class: -1},
		{name: "sensor event length", cmd: cmd, b: []byte{1, 0x42, 0, 1, 0, 0, 0}, want: []byte{0x03}, class: -1},
		{name: "sensor event ID", cmd: cmd, b: []byte{1, 0x42, 0, 0, 0, 0, 0, 0}, want: []byte{0x02}, class: -1},
		{name: "heartbeat length", cmd: cmd, b: []byte{1, 0x42, 6, 1}, want: []byte{0x03}, class: -1},
		{name: "heartbeat version", cmd: cmd, b: []byte{1, 0x42, 6, 2, 0}, want: []byte{0x02}, class: -1},
		{name: "undefined status", cmd: cmd, b: []byte{1, 0x42, 0xF0}, status: 6, want: []byte{0x01}, class: 0xF0},
		{name: "small response", cmd: cmd, b: []byte{1, 0x42, 0xF0}, size: 1, want: []byte{0x01}, class: -1},
		{name: "SetEventReceiver", cmd: 0x04, b: []byte{1, 0, 8}, want: []byte{0x05}, class: -1},
		{name: "datagram", first: 0xC0, cmd: cmd, b: []byte{1, 0x42, 0xF0}, want: []byte{}, class: -1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			status, from, got = tt.status, 0, nil
			req, err := pldm.NewMessage(append([]byte{max(tt.first, 0x80), 0x02, tt.cmd}, tt.b...))
			if err != nil {
				t.Fatal(err)
			}
			payload := make([]byte, 16)
			if tt.size != 0 {
				payload = payload[:tt.size]
			}
			if n := r.HandlePLDM(5, req, payload); !bytes.Equal(payload[:n], tt.want) {
				t.Errorf("% x, want % x", payload[:n], tt.want)
			}
			if tt.class < 0 {
				if len(got) != 0 {
					t.Errorf("the application got %+v", got)
				}
				return
			}
			if len(got) != 1 || from != 5 || got[0].TID != 0x42 || got[0].Class != EventClass(tt.class) || !bytes.Equal(got[0].Data, tt.b[3:]) {
				t.Errorf("the application got %+v from %d", got, from)
			}
		})
	}
}

// A host reports its boot progress. Responses get lost, so that the host sends
// events again, but the management controller logs each of them once.
func TestBootLog(t *testing.T) {
	const progressSensor = 1 // agreed on by both sides
	now := time.Unix(1000, 0)
	var log []string
	events := newResponder(t, func(_ pldm.Peer, e Event) EventStatus {
		s, err := ParseSensorEvent(e.Data)
		if err != nil || s.SensorID != progressSensor {
			return LoggingRejected
		}
		log = append(log, BootProgress(s.State).String())
		return Logged
	})
	var bmc pldm.Responder
	if err := bmc.Init(pldm.ResponderConfig{
		Handlers:    []pldm.TypeHandler{{Type: pldm.TypePlatform, Handler: events}},
		Requesters:  1,
		MaxResponse: pldm.HeaderSize + EventResponseSize,
	}); err != nil {
		t.Fatal(err)
	}
	var host pldm.Requester
	if err := host.Init(pldm.RequesterConfig{Peers: 1}); err != nil {
		t.Fatal(err)
	}

	previous := BootNotActive
	for _, state := range []BootProgress{BootMemory, BootPCI, BootOSStart} {
		sensor := SensorEvent{SensorID: progressSensor, Kind: StateSensorState, State: uint8(state), Previous: uint8(previous)}
		previous = state
		var data [MaxSensorEventSize]byte
		n, err := sensor.Encode(data[:])
		if err != nil {
			t.Fatal(err)
		}
		event := Event{TID: 1, Class: ClassSensor, Data: data[:n]}
		var msg [32]byte
		n, err = event.Encode(msg[pldm.HeaderSize:])
		if err != nil {
			t.Fatal(err)
		}
		if err := host.Request(1, pldm.TypePlatform, CmdPlatformEventMessage, msg[:pldm.HeaderSize+n], now); err != nil {
			t.Fatal(err)
		}
		if _, err := bmc.Handle(2, msg[:pldm.HeaderSize+n], now); err != nil { // this response is lost
			t.Fatal(err)
		}
		now = now.Add(pldm.DefaultResponseTimeout)
		retry, ok := host.Poll(now)
		if !ok || retry.TimedOut {
			t.Fatalf("Poll = %+v, %v; want a retry", retry, ok)
		}
		b, err := bmc.Handle(2, msg[:pldm.HeaderSize+n], now)
		if err != nil {
			t.Fatal(err)
		}
		m, done, err := host.Receive(1, b, now)
		if err != nil || !done {
			t.Fatalf("Receive = %v, %v", done, err)
		}
		if resp, err := ParseEventResponse(m.Payload()); err != nil || resp != (EventResponse{Status: Logged}) {
			t.Errorf("%v: %+v, %v", state, resp, err)
		}
	}
	want := []string{"memory initialization", "PCI resource configuration", "starting operating system boot process"}
	if !slices.Equal(log, want) {
		t.Errorf("log %q, want %q", log, want)
	}
}

func TestZeroAllocs(t *testing.T) {
	var dst [64]byte
	for _, v := range vectors {
		if n := testing.AllocsPerRun(100, func() {
			if _, err := v.value.Encode(dst[:]); err != nil {
				panic(err)
			}
		}); n != 0 {
			t.Errorf("Encode %s: %v allocations, want 0", v.name, n)
		}
	}
	if n := testing.AllocsPerRun(100, func() {
		if _, err := ParseSetEventReceiverRequest(vectors[1].b); err != nil {
			panic(err)
		}
		if _, err := ParseEventResponse(vectors[3].b); err != nil {
			panic(err)
		}
	}); n != 0 {
		t.Errorf("parse: %v allocations, want 0", n)
	}

	r := newResponder(t, func(pldm.Peer, Event) EventStatus { return Logged })
	for _, b := range [][]byte{
		append([]byte{0x80, 0x02, 0x0A, 1, 0x42, 0}, bootEvent...),
		{0x80, 0x02, 0x0A, 1, 0x42, 6, 1, 9},
		{0x80, 0x02, 0x0A, 2, 0x42, 0},
	} {
		req, err := pldm.NewMessage(b)
		if err != nil {
			t.Fatal(err)
		}
		if n := testing.AllocsPerRun(100, func() { r.HandlePLDM(1, req, dst[:]) }); n != 0 {
			t.Errorf("% x: %v allocations, want 0", b, n)
		}
	}
}

func FuzzResponder(f *testing.F) {
	for _, v := range vectors {
		f.Add(uint8(CmdPlatformEventMessage), v.b)
	}
	f.Fuzz(func(t *testing.T, cmd uint8, b []byte) {
		req, err := pldm.NewMessage(append([]byte{0x80, 0x02, cmd}, b...))
		if err != nil {
			t.Fatal(err)
		}
		called := false
		r := newResponder(t, func(_ pldm.Peer, e Event) EventStatus {
			called = true
			if e.Class == ClassSensor {
				if _, err := ParseSensorEvent(e.Data); err != nil {
					t.Errorf("invalid sensor event % x: %v", e.Data, err)
				}
			}
			return Logged
		})
		var payload [EventResponseSize]byte
		n := r.HandlePLDM(1, req, payload[:])
		if ok := n == 2 && payload == [2]byte{0, 4}; ok != called || !ok && (n != 1 || payload[0] == 0) {
			t.Fatalf("command %#x, % x: response % x, event passed on: %v", cmd, b, payload[:n], called)
		}
	})
}
