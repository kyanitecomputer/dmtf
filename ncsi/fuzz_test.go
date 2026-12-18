// SPDX-License-Identifier: Apache-2.0 OR MIT
// Copyright (c) The Kyanite Authors

package ncsi

import (
	"bytes"
	"testing"
	"time"
)

func seedPackets(f *testing.F) {
	nc := newFakeNC(f)
	nc.addPackage(0, linkUp100)
	for _, v := range commandVectors {
		b, _ := AppendCommand(nil, v.ch, v.iid, v.req)
		f.Add(b)
		if resp := nc.handle(b); resp != nil {
			f.Add(resp)
		}
	}
	f.Add(nc.aen(0, 0, AENTypeLinkStatusChange, append(be32(linkUp100), 0, 0, 0, 0)))
	f.Add(nc.aen(0, 0, AENTypeConfigRequired, nil))
	f.Add([]byte{})
}

func FuzzParse(f *testing.F) {
	seedPackets(f)
	f.Fuzz(func(t *testing.T, b []byte) {
		if h, err := ParseHeader(b); err == nil {
			if len(b) < HeaderSize+int(h.Length) {
				t.Fatalf("header accepted with a payload that does not fit: %+v in %d bytes", h, len(b))
			}
		}
		if r, err := ParseResponse(b); err == nil {
			if len(r.Data)+responseCodeSize != int(r.Header.Length) {
				t.Fatalf("response data length %d, header says %d", len(r.Data), r.Header.Length)
			}
			decodeAll(r.Data)
		}
		if a, err := ParseAEN(b); err == nil {
			_, _ = a.LinkStatus()
			_, _ = a.HostDriverOperational()
			if len(a.Data)+aenTypeSize != int(a.Header.Length) {
				t.Fatalf("AEN data length %d, header says %d", len(a.Data), a.Header.Length)
			}
		}
		if h, payload, err := ParseCommand(b); err == nil && len(payload) != int(h.Length) {
			t.Fatalf("command payload %d bytes, header says %d", len(payload), h.Length)
		}
	})
}

// decodeAll runs every typed decoder over data: none may panic.
func decodeAll(data []byte) {
	_, _ = ParseCapabilities(data)
	_, _ = ParseParameters(data)
	_, _ = ParseStatistics(data)
	_, _ = ParsePassthroughStatistics(data)
	_, _ = ParsePackageStatus(data)
	if l, err := ParseLinkStatus(data); err == nil {
		_ = l.Speed()
		_ = l.FullDuplex()
	}
	v, _ := ParseVersionID(data)
	_ = v.Name() + v.SpecVersion() + v.FirmwareString()
}

func FuzzDecoders(f *testing.F) {
	f.Add(make([]byte, 64))
	f.Add(bytes.Repeat([]byte{0xFF}, 100))
	f.Fuzz(func(t *testing.T, data []byte) {
		decodeAll(data)
		if p, err := ParseParameters(data); err == nil && (p.MACCount > MaxMACFilters || p.VLANCount > MaxVLANFilters) {
			t.Fatalf("filter counts out of range: %+v", p)
		}
	})
}

// FuzzManagerReceive feeds arbitrary packets to a manager at every stage of
// its startup, interleaved with genuine responses.
func FuzzManagerReceive(f *testing.F) {
	seedPackets(f)
	f.Fuzz(func(t *testing.T, junk []byte) {
		nc := newFakeNC(t)
		nc.addPackage(0, linkUp100)
		cfg := DefaultConfig()
		cfg.MAC = testMAC
		m, err := NewManager(cfg)
		if err != nil {
			t.Fatal(err)
		}
		now := time.Unix(0, 0)
		buf := make([]byte, 64)
		for range 60 {
			pkt, err := m.Poll(now, buf)
			if err != nil {
				t.Fatal(err)
			}
			if pkt != nil {
				if _, _, err := ParseCommand(pkt); err != nil {
					t.Fatalf("manager built an invalid command: %v", err)
				}
				_ = m.Receive(now, junk)
				if resp := nc.handle(pkt); resp != nil {
					_ = m.Receive(now, resp)
				}
				continue
			}
			now = m.Deadline()
		}
		m.Status()
		for range m.Channels() {
		}
	})
}
