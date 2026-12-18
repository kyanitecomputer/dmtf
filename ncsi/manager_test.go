// SPDX-License-Identifier: Apache-2.0 OR MIT
// Copyright (c) The Kyanite Authors

package ncsi

import (
	"errors"
	"slices"
	"testing"
	"time"
)

func types(cmds []seenCommand) []Type {
	out := make([]Type, len(cmds))
	for i, c := range cmds {
		out[i] = c.typ
	}
	return out
}

func TestConfigNormalize(t *testing.T) {
	good := func(mutate func(*Config)) Config {
		c := DefaultConfig()
		c.MAC = testMAC
		mutate(&c)
		return c
	}
	tests := []struct {
		name    string
		cfg     Config
		wantErr error
	}{
		{"defaults", good(func(*Config) {}), nil},
		{"no MAC", DefaultConfig(), ErrNoMAC},
		{"multicast MAC", good(func(c *Config) { c.MAC[0] = 0x01 }), ErrBadMAC},
		{"package 8", good(func(c *Config) { c.Package = 8 }), ErrPackage},
		{"channel 8", good(func(c *Config) { c.Channel = MaxChannels }), ErrChannel},
		{"package 7 channel 7", good(func(c *Config) { c.Package, c.Channel = 7, MaxChannels-1 }), nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.cfg.Normalize()
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("err = %v, want %v", err, tt.wantErr)
			}
		})
	}
	c := good(func(c *Config) { c.RetryMin, c.RetryMax = 5*time.Second, time.Second })
	if err := c.Normalize(); err != nil {
		t.Fatal(err)
	}
	if c.Tries != DefaultTries || c.ResponseTimeout != DefaultResponseTimeout || c.LinkPoll != DefaultLinkPoll || c.RetryMax != c.RetryMin {
		t.Errorf("defaults not applied: %+v", c)
	}
}

func TestManagerStartup(t *testing.T) {
	r := newRig(t, nil)
	r.nc.addPackage(0, linkUp100)
	r.runUntilState(StateActive)

	want := []Type{
		// Probe (6.1.14.2 steps 2 and 3), then deselect the package.
		TypeSelectPackage, TypeClearInitialState, TypeGetVersionID, TypeGetCapabilities, TypeGetLinkStatus, TypeDeselectPackage,
		// Initialize the channel and start it (step 5 and 6).
		TypeSelectPackage, TypeClearInitialState, TypeSetMACAddress, TypeEnableBroadcastFilter, TypeEnableGlobalMulticast,
		TypeEnableChannelNetworkTX, TypeEnableChannel, TypeAENEnable, TypeGetLinkStatus,
	}
	if got := types(r.nc.commands()); !slices.Equal(got, want) {
		t.Errorf("commands:\n got %v\nwant %v", got, want)
	}
	ch := r.nc.packages[0].channels[0]
	if !ch.enabled || !ch.netTX || !ch.macOn || ch.mac != testMAC {
		t.Errorf("channel not set up: %+v", ch)
	}
	if ch.bcast != uint32(BroadcastARP|BroadcastDHCPClient) || ch.mcast != 0 {
		t.Errorf("filters: broadcast %#x, multicast %#x", ch.bcast, ch.mcast)
	}
	if ch.aenCtl != AENLinkStatusChange|AENConfigRequired|AENHostDriverStatus {
		t.Errorf("AEN control %#x", uint32(ch.aenCtl))
	}

	st := r.m.Status()
	if !st.HaveChannel || st.Package != 0 || st.Channel != 0 || !st.HaveLink || !st.Link.Up() || st.Link.Speed() != 100 || st.Err != nil {
		t.Errorf("status: %+v", st)
	}
	if st.Stats.Retries != 0 || st.Stats.Timeouts != 0 || st.Stats.Responses != st.Stats.Commands {
		t.Errorf("stats: %+v", st.Stats)
	}
	var found []ChannelInfo
	for ci := range r.m.Channels() {
		found = append(found, ci)
	}
	if len(found) != 1 || !found[0].Active || !found[0].HaveVersion || found[0].Version.FirmwareVersion != 0x00030217 || !found[0].HaveCaps {
		t.Errorf("channels: %+v", found)
	}
	// The link is read again after the poll interval, not before.
	n := len(r.nc.seen)
	r.advance(DefaultLinkPoll - time.Millisecond)
	if len(r.nc.seen) != n {
		t.Errorf("link polled early: %v", types(r.nc.seen[n:]))
	}
	r.advance(2 * time.Millisecond)
	if got := types(r.nc.seen[n:]); !slices.Equal(got, []Type{TypeGetLinkStatus}) {
		t.Errorf("poll: %v", got)
	}
}

func TestManagerCommandsAreSerial(t *testing.T) {
	r := newRig(t, nil)
	r.nc.addPackage(0, linkUp100)
	if pkt, err := r.m.Poll(r.now, r.buf); err != nil || pkt == nil {
		t.Fatalf("first poll: %v, %v", pkt, err)
	}
	if pkt, _ := r.m.Poll(r.now.Add(time.Millisecond), r.buf); pkt != nil {
		t.Error("a second command went out before the first was answered")
	}
}

func TestManagerInstanceIDs(t *testing.T) {
	r := newRig(t, nil)
	r.nc.addPackage(0, linkUp100)
	r.m.iid = 253
	var iids []uint8
	for range 5 {
		pkt, err := r.m.Poll(r.now, r.buf)
		if err != nil || pkt == nil {
			t.Fatal(pkt, err)
		}
		h, _ := ParseHeader(pkt)
		iids = append(iids, h.IID)
		if err := r.m.Receive(r.now, r.nc.handle(pkt)); err != nil {
			t.Fatal(err)
		}
	}
	if want := []uint8{254, 255, 1, 2, 3}; !slices.Equal(iids, want) {
		t.Errorf("IIDs %v, want %v (0 is the AEN's)", iids, want)
	}
}

func TestManagerRetries(t *testing.T) {
	var iids []uint8
	r := newRig(t, nil)
	r.nc.addPackage(0, linkUp100)
	r.nc.drop = func(h Header) bool {
		if h.Type == TypeGetCapabilities && len(iids) < 2 {
			iids = append(iids, h.IID)
			return true
		}
		return false
	}
	r.runUntilState(StateActive)
	st := r.m.Status()
	if st.Stats.Retries != 2 || st.Stats.Timeouts != 2 {
		t.Errorf("retries %d, timeouts %d, want 2 and 2", st.Stats.Retries, st.Stats.Timeouts)
	}
	if len(iids) != 2 || iids[0] != iids[1] {
		t.Errorf("retried with IIDs %v, want the same twice (6.8.3.3)", iids)
	}
	// Only the third try reaches the NC's handler as a processed command.
	if caps := r.nc.commands(TypeGetCapabilities); len(caps) != 1 {
		t.Errorf("Get Capabilities answered %d times, want 1", len(caps))
	}
}

func TestManagerTimeoutDoesNotAnswerLate(t *testing.T) {
	r := newRig(t, func(c *Config) { c.ResponseTimeout = 50 * time.Millisecond })
	r.nc.addPackage(0, linkUp100)
	pkt, _ := r.m.Poll(r.now, r.buf)
	late := r.nc.handle(pkt)
	if pkt, _ := r.m.Poll(r.now.Add(49*time.Millisecond), r.buf); pkt != nil {
		t.Fatal("retry before the timeout")
	}
	again, _ := r.m.Poll(r.now.Add(50*time.Millisecond), r.buf)
	if again == nil || again[3] != pkt[3] {
		t.Fatalf("no retry with the same IID: % x vs % x", again, pkt)
	}
	// The response to the first try answers the retry: same IID.
	if err := r.m.Receive(r.now.Add(51*time.Millisecond), late); err != nil {
		t.Fatalf("response to a retried command: %v", err)
	}
	if err := r.m.Receive(r.now.Add(52*time.Millisecond), late); !errors.Is(err, ErrUnexpected) {
		t.Fatalf("duplicate response: %v", err)
	}
	if got := r.m.Status().Stats.Unexpected; got != 1 {
		t.Errorf("Unexpected = %d", got)
	}
}

func TestManagerNoController(t *testing.T) {
	r := newRig(t, nil)
	r.runUntil(time.Minute, func() bool { return r.m.Status().State == StateWaiting })
	st := r.m.Status()
	if st.Err == nil || st.HaveChannel {
		t.Fatalf("status: %+v", st)
	}
	if st.Stats.Commands != DefaultTries {
		t.Errorf("sent %d commands to an absent package, want %d", st.Stats.Commands, DefaultTries)
	}

	// The pauses double from RetryMin to RetryMax between probes.
	var starts []time.Time
	prev := st.Stats.Probes
	end := r.now.Add(time.Minute)
	for r.now.Before(end) && len(starts) < 6 {
		r.step()
		if p := r.m.Status().Stats.Probes; p != prev {
			prev = p
			starts = append(starts, r.now)
		}
	}
	var gaps []time.Duration
	for i := 1; i < len(starts); i++ {
		gaps = append(gaps, starts[i].Sub(starts[i-1]))
	}
	probe := time.Duration(DefaultTries) * DefaultResponseTimeout
	want := []time.Duration{2*time.Second + probe, 4*time.Second + probe, 8*time.Second + probe, 10*time.Second + probe, 10*time.Second + probe}
	if !slices.Equal(gaps, want[:len(gaps)]) || len(gaps) < 4 {
		t.Errorf("gaps between probes %v, want %v", gaps, want)
	}

	// A controller that shows up is found at the next probe, and the
	// backoff starts over.
	r.nc.addPackage(0, linkUp100)
	r.runUntilState(StateActive)
	if r.m.Status().Err != nil {
		t.Error("error not cleared")
	}
	r.nc.silent = true
	r.runUntilState(StateWaiting)
	start := r.now
	r.nc.silent = false
	r.runUntilState(StateActive)
	if d := r.now.Sub(start); d > DefaultRetryFirst+DefaultLinkPoll+time.Second {
		t.Errorf("took %v to come back, the backoff did not reset", d)
	}
}

func TestManagerScansPackages(t *testing.T) {
	tests := []struct {
		name         string
		links        map[uint8][]uint32
		pkg, ch      uint8
		wantPkg      uint8
		wantCh       uint8
		wantDeselect int
	}{
		{
			name:  "preferred channel has link",
			links: map[uint8][]uint32{0: {linkUp100}, 1: {linkUp100}},
			pkg:   1, wantPkg: 1, wantDeselect: 2,
		},
		{
			name:  "preferred channel without link loses to one with",
			links: map[uint8][]uint32{0: {0}, 3: {linkUp100}},
			pkg:   0, wantPkg: 3, wantDeselect: 2,
		},
		{
			name:  "nothing has link, the preferred one stays",
			links: map[uint8][]uint32{0: {0}, 2: {0, 0}},
			pkg:   2, ch: 1, wantPkg: 2, wantCh: 1, wantDeselect: 2,
		},
		{
			name:  "second channel of the package",
			links: map[uint8][]uint32{1: {0, linkUp100}},
			pkg:   0, wantPkg: 1, wantCh: 1, wantDeselect: 1,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := newRig(t, func(c *Config) { c.ScanPackages, c.Package, c.Channel = true, tt.pkg, tt.ch })
			for id, links := range tt.links {
				r.nc.addPackage(id, links...)
			}
			r.runUntilState(StateActive)
			st := r.m.Status()
			if st.Package != tt.wantPkg || st.Channel != tt.wantCh {
				t.Errorf("chose package %d channel %d, want %d and %d", st.Package, st.Channel, tt.wantPkg, tt.wantCh)
			}
			if got := len(r.nc.commands(TypeDeselectPackage)); got != tt.wantDeselect {
				t.Errorf("%d Deselect Package commands, want %d (every probed package is deselected)", got, tt.wantDeselect)
			}
			for id := range tt.links {
				if r.nc.packages[id].selected != (id == tt.wantPkg) {
					t.Errorf("package %d selected = %v", id, r.nc.packages[id].selected)
				}
			}
		})
	}
}

func TestManagerProbesOnlyTheConfiguredPackage(t *testing.T) {
	r := newRig(t, func(c *Config) { c.Package = 2 })
	r.nc.addPackage(0, linkUp100)
	r.nc.addPackage(2, linkUp100)
	r.runUntilState(StateActive)
	if st := r.m.Status(); st.Package != 2 {
		t.Errorf("package %d, want 2", st.Package)
	}
	for _, c := range r.nc.seen {
		if c.pkg != 2 {
			t.Fatalf("command %v went to package %d", c.typ, c.pkg)
		}
	}
}

func TestManagerReprobeDeselectsTheActivePackage(t *testing.T) {
	r := newRig(t, func(c *Config) { c.ScanPackages = true; c.RescanDelay = 3 * time.Second })
	r.nc.addPackage(0, 0)
	r.nc.addPackage(1, 0)
	r.runUntilState(StateActive)
	if st := r.m.Status(); st.Package != 0 {
		t.Fatalf("package %d, want the preferred 0", st.Package)
	}
	// Package 1 gets link while the active channel has none: after
	// RescanDelay the controller is probed again and the manager moves.
	r.nc.packages[1].channels[0].link = linkUp100
	r.advance(20 * time.Second)
	st := r.m.Status()
	if st.State != StateActive || st.Package != 1 || !st.Link.Up() {
		t.Fatalf("status after rescan: %+v", st)
	}
	if st.Stats.Probes < 2 {
		t.Errorf("probes = %d", st.Stats.Probes)
	}
	if r.nc.selectedCount() != 1 {
		t.Errorf("%d packages selected", r.nc.selectedCount())
	}
}

func TestManagerCapabilityDependentSteps(t *testing.T) {
	tests := []struct {
		name   string
		caps   func(*Capabilities)
		mutate func(*Config)
		absent []Type
		check  func(t *testing.T, c *fakeChannel)
	}{
		{
			name:   "no global multicast filter",
			caps:   func(c *Capabilities) { c.Flags &^= CapAllMulticast },
			absent: []Type{TypeEnableGlobalMulticast},
		},
		{
			name:   "no AEN support",
			caps:   func(c *Capabilities) { c.AEN = 0 },
			absent: []Type{TypeAENEnable},
		},
		{
			name: "AEN limited to what the channel supports",
			caps: func(c *Capabilities) { c.AEN = AENLinkStatusChange },
			check: func(t *testing.T, c *fakeChannel) {
				if c.aenCtl != AENLinkStatusChange {
					t.Errorf("AEN control %#x", uint32(c.aenCtl))
				}
			},
		},
		{
			name: "no DHCP client filter forwards all broadcasts",
			caps: func(c *Capabilities) { c.Broadcast = BroadcastARP },
			check: func(t *testing.T, c *fakeChannel) {
				if c.bcast != 0xFFFFFFFF {
					t.Errorf("broadcast filter %#x, want it off", c.bcast)
				}
			},
		},
		{
			name:   "multicast types follow the capabilities",
			caps:   func(c *Capabilities) { c.Multicast = MulticastLLDP },
			mutate: func(c *Config) { c.Multicast = MulticastLLDP | MulticastMDNSv4 },
			check: func(t *testing.T, c *fakeChannel) {
				if c.mcast != uint32(MulticastLLDP) {
					t.Errorf("multicast filter %#x", c.mcast)
				}
			},
		},
		{
			name:   "flow control is a package command",
			mutate: func(c *Config) { c.SetFlowControl, c.FlowControl = true, FlowControlBidirectional },
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := newRig(t, tt.mutate)
			p := r.nc.addPackage(0, linkUp100)
			if tt.caps != nil {
				tt.caps(&p.channels[0].caps)
			}
			r.runUntilState(StateActive)
			for _, typ := range tt.absent {
				if got := r.nc.commands(typ); len(got) != 0 {
					t.Errorf("%v was sent", typ)
				}
			}
			if tt.check != nil {
				tt.check(t, p.channels[0])
			}
			if tt.mutate != nil && len(r.nc.commands(TypeSetFlowControl)) == 0 && tt.name == "flow control is a package command" {
				t.Error("flow control not sent")
			}
		})
	}
}

func TestManagerRejectedCommands(t *testing.T) {
	tests := []struct {
		name   string
		reject Type
		code   Code
		active bool
	}{
		{"multicast filter unsupported", TypeEnableGlobalMulticast, CodeUnsupported, true},
		{"AEN enable refused", TypeAENEnable, CodeFailed, true},
		{"flow control unsupported", TypeSetFlowControl, CodeUnsupported, true},
		{"MAC address refused", TypeSetMACAddress, CodeFailed, false},
		{"broadcast filter refused", TypeEnableBroadcastFilter, CodeFailed, false},
		{"channel enable refused", TypeEnableChannel, CodeUnavailable, false},
		{"select package refused", TypeSelectPackage, CodeFailed, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := newRig(t, func(c *Config) { c.SetFlowControl = true })
			r.nc.addPackage(0, linkUp100)
			r.nc.reject = map[Type]Code{tt.reject: tt.code}
			want := StateActive
			if !tt.active {
				want = StateWaiting
			}
			r.runUntilState(want)
			st := r.m.Status()
			if st.Stats.Rejected == 0 {
				t.Error("rejection not counted")
			}
			var re *ResponseError
			// A refused probe means no controller was found at all.
			if !tt.active && tt.reject != TypeSelectPackage && (!errors.As(st.Err, &re) || re.Type != tt.reject) {
				t.Errorf("Err = %v", st.Err)
			}
			if !tt.active && st.Err == nil {
				t.Error("no Err")
			}
			if tt.active && st.Err != nil {
				t.Errorf("Err = %v", st.Err)
			}
		})
	}
}

func TestManagerLinkAENs(t *testing.T) {
	r := newRig(t, nil)
	r.nc.addPackage(0, linkUp100)
	r.runUntilState(StateActive)
	seq := r.m.Status().Seq

	steps := []struct {
		name   string
		pkt    []byte
		up     bool
		wantAN bool
	}{
		{"link down", r.nc.aen(0, 0, AENTypeLinkStatusChange, append(be32(0), 0, 0, 0, 0)), false, true},
		{"link up at 1000", r.nc.aen(0, 0, AENTypeLinkStatusChange, append(be32(LinkStatusUp|0x7<<1), 0, 0, 0, 0)), true, true},
	}
	for _, s := range steps {
		if err := r.m.Receive(r.now, s.pkt); err != nil {
			t.Fatalf("%s: %v", s.name, err)
		}
		st := r.m.Status()
		if st.Link.Up() != s.up || st.Seq == seq {
			t.Errorf("%s: link up %v, seq %d (was %d)", s.name, st.Link.Up(), st.Seq, seq)
		}
		seq = st.Seq
	}
	if got := r.m.Status().Link.Speed(); got != 1000 {
		t.Errorf("speed %d", got)
	}
	st := r.m.Status().Stats
	if st.AENLinkChange != 2 {
		t.Errorf("AEN count %d", st.AENLinkChange)
	}

	// An AEN that says nothing new does not count as a change.
	seq = r.m.Status().Seq
	_ = r.m.Receive(r.now, r.nc.aen(0, 0, AENTypeLinkStatusChange, append(be32(LinkStatusUp|0x7<<1), 0, 0, 0, 0)))
	if r.m.Status().Seq != seq {
		t.Error("an unchanged link bumped Seq")
	}

	// Host driver status shows in the link's other indications.
	_ = r.m.Receive(r.now, r.nc.aen(0, 0, AENTypeHostDriverStatus, be32(1)))
	if !r.m.Status().Link.HostDriver() || r.m.Status().Stats.AENHostDriver != 1 {
		t.Errorf("host driver AEN: %+v", r.m.Status())
	}
	// AENs for another channel or of an unknown type are not acted on.
	_ = r.m.Receive(r.now, r.nc.aen(1, 0, AENTypeLinkStatusChange, append(be32(0), 0, 0, 0, 0)))
	_ = r.m.Receive(r.now, r.nc.aen(0, 0, 0x81, nil))
	st = r.m.Status().Stats
	if !r.m.Status().Link.Up() || st.AENIgnored != 1 || st.AENOther != 1 {
		t.Errorf("stats %+v", st)
	}
}

func TestManagerConfigurationRequiredAEN(t *testing.T) {
	r := newRig(t, nil)
	r.nc.addPackage(0, linkUp100)
	r.runUntilState(StateActive)
	n := len(r.nc.seen)

	// The NC lost its configuration (6.1.8.1) and says so (8.5.2).
	r.nc.reset()
	if err := r.m.Receive(r.now, r.nc.aen(0, 0, AENTypeConfigRequired, nil)); err != nil {
		t.Fatal(err)
	}
	if st := r.m.Status(); st.State != StateConfiguring {
		t.Fatalf("state %v", st.State)
	}
	r.advance(DefaultConfigDelay - time.Millisecond)
	if len(r.nc.seen) != n {
		t.Fatalf("reconfigured before the delay: %v", types(r.nc.seen[n:]))
	}
	r.advance(10 * time.Millisecond)
	r.runUntilState(StateActive)
	if got := types(r.nc.seen[n:]); got[0] != TypeSelectPackage || got[1] != TypeClearInitialState {
		t.Errorf("reconfiguration starts with %v", got)
	}
	c := r.nc.packages[0].channels[0]
	if !c.enabled || !c.netTX || !c.macOn {
		t.Errorf("channel not configured again: %+v", c)
	}
	if r.m.Status().Stats.AENConfigRequired != 1 {
		t.Error("AEN not counted")
	}
}

func TestManagerDetectsReset(t *testing.T) {
	r := newRig(t, nil)
	r.nc.addPackage(0, linkUp100)
	r.runUntilState(StateActive)
	n := len(r.nc.seen)

	// A reset the NC did not announce shows as "initialization required" to
	// the next Get Link Status.
	r.nc.reset()
	r.advance(DefaultLinkPoll + time.Second)
	st := r.m.Status()
	if st.State != StateActive || !r.nc.packages[0].channels[0].enabled {
		t.Fatalf("not recovered: %+v", st)
	}
	got := types(r.nc.seen[n:])
	if got[0] != TypeGetLinkStatus || got[1] != TypeSelectPackage || got[2] != TypeClearInitialState {
		t.Errorf("recovery commands %v", got)
	}
	if st.Stats.Rejected != 1 {
		t.Errorf("rejected %d", st.Stats.Rejected)
	}
}

func TestManagerGivesUpOnAChannelThatKeepsResetting(t *testing.T) {
	r := newRig(t, nil)
	r.nc.addPackage(0, linkUp100)
	r.runUntilState(StateActive)
	r.nc.drop = func(h Header) bool {
		if h.Type == TypeEnableChannel {
			r.nc.reset()
			return true
		}
		return false
	}
	r.nc.reset()
	r.advance(time.Minute)
	if r.m.Status().Stats.Failures == 0 {
		t.Error("never gave up")
	}
}

func TestManagerLostController(t *testing.T) {
	r := newRig(t, nil)
	r.nc.addPackage(0, linkUp100)
	r.runUntilState(StateActive)
	r.nc.silent = true
	r.runUntilState(StateWaiting)
	if r.m.Status().Err == nil || r.m.Status().HaveChannel {
		t.Errorf("status %+v", r.m.Status())
	}
	r.nc.silent = false
	r.nc.reset()
	r.runUntilState(StateActive)
	if !r.nc.packages[0].channels[0].enabled {
		t.Error("channel not enabled again")
	}
}

func TestManagerRejectsBadPackets(t *testing.T) {
	r := newRig(t, nil)
	r.nc.addPackage(0, linkUp100)
	pkt, _ := r.m.Poll(r.now, r.buf)
	good := r.nc.handle(pkt)

	tests := []struct {
		name    string
		mutate  func(b []byte) []byte
		wantErr error
	}{
		{"truncated header", func(b []byte) []byte { return b[:10] }, ErrShort},
		{"wrong header revision", func(b []byte) []byte { b[1] = 2; return b }, ErrRevision},
		{"checksum", func(b []byte) []byte { b[len(b)-1] ^= 1; return b }, ErrChecksum},
		{"other IID", func(b []byte) []byte { b[3]++; return b }, ErrChecksum},
		{"other channel", func(b []byte) []byte { b[5] = 0x40; return nolock(b) }, ErrUnexpected},
		{"command echoed back", func(b []byte) []byte { b[4] = pkt[4]; return nolock(b) }, ErrNotResponse},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b := tt.mutate(slices.Clone(good))
			if err := r.m.Receive(r.now, b); !errors.Is(err, tt.wantErr) {
				t.Fatalf("err = %v, want %v", err, tt.wantErr)
			}
		})
	}
	// None of them took the outstanding command away.
	if err := r.m.Receive(r.now, good); err != nil {
		t.Fatalf("the genuine response: %v", err)
	}
	st := r.m.Status().Stats
	if st.Malformed != 5 || st.Unexpected != 1 {
		t.Errorf("stats %+v", st)
	}
}

// nolock zeroes the checksum field so that a mutated packet passes it.
func nolock(b []byte) []byte {
	h, err := ParseHeader(b)
	if err != nil {
		return b
	}
	off := HeaderSize + padded(int(h.Length))
	clear(b[off : off+ChecksumSize])
	return b
}

func TestManagerResetRestartsProbing(t *testing.T) {
	r := newRig(t, nil)
	r.nc.addPackage(0, linkUp100)
	r.runUntilState(StateActive)
	n := len(r.nc.seen)
	r.m.Reset()
	if st := r.m.Status(); st.State != StateProbing || st.HaveChannel {
		t.Fatalf("status %+v", st)
	}
	r.runUntilState(StateActive)
	got := types(r.nc.seen[n:])
	if got[0] != TypeDeselectPackage || got[1] != TypeSelectPackage {
		t.Errorf("after Reset: %v", got[:3])
	}
}

func TestManagerBufferTooSmall(t *testing.T) {
	r := newRig(t, nil)
	if _, err := r.m.Poll(r.now, make([]byte, 10)); !errors.Is(err, ErrBufferTooSmall) {
		t.Fatalf("err = %v", err)
	}
	if pkt, err := r.m.Poll(r.now, r.buf); err != nil || pkt == nil {
		t.Fatalf("manager stuck after a small buffer: %v, %v", pkt, err)
	}
}

func TestManagerDeadline(t *testing.T) {
	r := newRig(t, nil)
	r.nc.addPackage(0, linkUp100)
	if d := r.m.Deadline(); !d.IsZero() {
		t.Errorf("deadline before the first poll: %v", d)
	}
	pkt, _ := r.m.Poll(r.now, r.buf)
	if d := r.m.Deadline(); !d.Equal(r.now.Add(DefaultResponseTimeout)) {
		t.Errorf("deadline %v while waiting for a response", d.Sub(r.now))
	}
	_ = r.m.Receive(r.now, r.nc.handle(pkt))
	if d := r.m.Deadline(); d.After(r.now) {
		t.Errorf("deadline %v with a command due", d.Sub(r.now))
	}
	r.runUntilState(StateActive)
	if d := r.m.Deadline(); !d.Equal(r.now.Add(DefaultLinkPoll)) {
		t.Errorf("deadline %v when active", d.Sub(r.now))
	}
}

func TestManagerProbeFailures(t *testing.T) {
	tests := []struct {
		name  string
		setup func(r *rig)
		want  State
		check func(t *testing.T, r *rig)
	}{
		{
			name: "version refused, channel still usable",
			setup: func(r *rig) {
				r.nc.addPackage(0, linkUp100)
				r.nc.reject = map[Type]Code{TypeGetVersionID: CodeUnsupported}
			},
			want: StateActive,
			check: func(t *testing.T, r *rig) {
				for ci := range r.m.Channels() {
					if ci.HaveVersion || !ci.HaveCaps {
						t.Errorf("channel %+v", ci)
					}
				}
			},
		},
		{
			name: "capabilities refused, the channel is unusable",
			setup: func(r *rig) {
				r.nc.addPackage(0, linkUp100)
				r.nc.reject = map[Type]Code{TypeGetCapabilities: CodeFailed}
			},
			want: StateWaiting,
		},
		{
			name: "clear initial state refused on channel 0",
			setup: func(r *rig) {
				r.nc.addPackage(0, linkUp100)
				r.nc.reject = map[Type]Code{TypeClearInitialState: CodeFailed}
			},
			want: StateWaiting,
		},
		{
			name: "link status refused while probing is tolerated",
			setup: func(r *rig) {
				r.nc.addPackage(0, linkUp100)
				r.nc.drop = func(h Header) bool { return h.Type == TypeGetLinkStatus && r.m.state == StateProbing }
			},
			want: StateActive,
			check: func(t *testing.T, r *rig) {
				if r.m.Status().Stats.Timeouts == 0 {
					t.Error("no timeouts")
				}
			},
		},
		{
			name: "channel the controller does not have is skipped",
			setup: func(r *rig) {
				p := r.nc.addPackage(0, linkUp100, linkUp100)
				p.channels[0].caps.Channels = 4
				p.channels[1].caps.Channels = 4
			},
			want: StateActive,
			check: func(t *testing.T, r *rig) {
				n := 0
				for range r.m.Channels() {
					n++
				}
				if n != 2 {
					t.Errorf("%d channels listed, want the 2 that answered", n)
				}
			},
		},
		{
			name: "more channels than the manager keeps",
			setup: func(r *rig) {
				p := r.nc.addPackage(0, linkUp100)
				p.channels[0].caps.Channels = 31
			},
			want: StateActive,
			check: func(t *testing.T, r *rig) {
				n := 0
				for range r.m.Channels() {
					n++
				}
				if n != 1 {
					t.Errorf("%d channels listed", n)
				}
			},
		},
		{
			name: "controller that says it has no channels",
			setup: func(r *rig) {
				p := r.nc.addPackage(0, linkUp100)
				p.channels[0].caps.Channels = 0
			},
			want: StateActive,
		},
		{
			name: "deselect never answered",
			setup: func(r *rig) {
				r.nc.addPackage(0, linkUp100)
				r.nc.drop = func(h Header) bool { return h.Type == TypeDeselectPackage }
			},
			want: StateActive,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := newRig(t, nil)
			tt.setup(r)
			r.runUntilState(tt.want)
			if tt.check != nil {
				tt.check(t, r)
			}
		})
	}
}

func TestManagerMonitorFailures(t *testing.T) {
	tests := []struct {
		name   string
		break_ func(r *rig)
	}{
		{"link status refused", func(r *rig) { r.nc.reject = map[Type]Code{TypeGetLinkStatus: CodeFailed} }},
		{"link status unanswered", func(r *rig) { r.nc.drop = func(h Header) bool { return h.Type == TypeGetLinkStatus } }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := newRig(t, nil)
			r.nc.addPackage(0, linkUp100)
			r.runUntilState(StateActive)
			tt.break_(r)
			r.runUntilState(StateWaiting)
			if r.m.Status().Err == nil || r.m.Status().Stats.Failures != 1 {
				t.Errorf("status %+v", r.m.Status())
			}
		})
	}
}

func TestManagerLinkStatusParseFailure(t *testing.T) {
	r := newRig(t, nil)
	r.nc.addPackage(0, linkUp100)
	r.runUntil(time.Minute, func() bool { return r.m.step == stCfgLink })
	pkt, _ := r.m.Poll(r.now, r.buf)
	h, _ := ParseHeader(pkt)
	short, _ := AppendResponse(nil, h.Channel, 0, h.IID, h.Type, CodeCompleted, ReasonNone, []byte{0, 0, 0, 1})
	if err := r.m.Receive(r.now, short); err != nil {
		t.Fatal(err)
	}
	if st := r.m.Status(); st.State != StateWaiting || !errors.Is(st.Err, ErrPayloadTooShort) {
		t.Errorf("status %+v", st)
	}
}

func TestManagerNoRescanWithoutAlternatives(t *testing.T) {
	r := newRig(t, func(c *Config) { c.RescanDelay = time.Second })
	r.nc.addPackage(0, 0)
	r.runUntilState(StateActive)
	r.advance(time.Minute)
	if got := r.m.Status().Stats.Probes; got != 1 {
		t.Errorf("probes = %d, want 1: there is nothing else to find", got)
	}
}

func TestStrings(t *testing.T) {
	for _, tt := range []struct{ got, want string }{
		{StateProbing.String(), "probing"},
		{StateWaiting.String(), "waiting"},
		{StateConfiguring.String(), "configuring"},
		{StateActive.String(), "active"},
		{State(9).String(), "state 9"},
		{NewChannelID(2, 1).String(), "package 2 channel 1"},
		{NewPackageID(3).String(), "package 3"},
		{stCfgMAC.String(), "set MAC address"},
		{CodeCompleted.String(), "command completed"},
		{CodeFailed.String(), "command failed"},
		{CodeUnavailable.String(), "command unavailable"},
		{CodeUnsupported.String(), "command unsupported"},
		{CodeDelayed.String(), "delayed response"},
		{Code(0x8001).String(), "vendor response code 0x8001"},
		{Code(0x42).String(), "response code 0x0042"},
		{ReasonInitRequired.String(), "interface initialization required"},
		{Reason(0x8002).String(), "vendor reason 0x8002"},
		{Reason(0x0123).String(), "reason 0x0123"},
	} {
		if tt.got != tt.want {
			t.Errorf("got %q, want %q", tt.got, tt.want)
		}
	}
	for s := stRestart; s <= stMonitor; s++ {
		if s.String() == "" {
			t.Errorf("step %d has no name", s)
		}
	}
}

func TestLinkSpeeds(t *testing.T) {
	for field, want := range map[uint32]int{
		0x1: 10, 0x2: 10, 0x3: 100, 0x4: 100, 0x5: 100, 0x6: 1000, 0x7: 1000, 0x8: 10000, 0x9: 20000,
		0xA: 25000, 0xB: 40000, 0xC: 50000, 0xD: 100000, 0xE: 2500,
	} {
		if got := (LinkStatus{Status: field << 1}).Speed(); got != want {
			t.Errorf("legacy %#x: %d, want %d", field, got, want)
		}
	}
	for field, want := range map[uint32]int{
		0x01: 10, 0x05: 100, 0x07: 1000, 0x08: 10000, 0x0D: 100000, 0x0E: 2500, 0x0F: 5000, 0x10: 1000,
		0x11: 200000, 0x12: 400000, 0x13: 800000, 0x14: 0, 0xFF: 0,
	} {
		if got := (LinkStatus{Status: field << 24}).Speed(); got != want {
			t.Errorf("extended %#x: %d, want %d", field, got, want)
		}
	}
}

func TestParseCommandErrors(t *testing.T) {
	resp, _ := AppendResponse(nil, 0, 0, 1, TypeEnableChannel, 0, 0, nil)
	if _, _, err := ParseCommand(resp); err == nil {
		t.Error("a response parsed as a command")
	}
	if _, _, err := ParseCommand(resp[:5]); !errors.Is(err, ErrShort) {
		t.Errorf("short packet: %v", err)
	}
	if _, err := AppendResponse(nil, 0, 0, 1, TypeEnableChannel, 0, 0, make([]byte, MaxPayload)); !errors.Is(err, ErrPayloadTooLong) {
		t.Errorf("oversize response: %v", err)
	}
	if _, err := AppendAEN(nil, 0, 0, 0, make([]byte, MaxPayload)); !errors.Is(err, ErrPayloadTooLong) {
		t.Errorf("oversize AEN: %v", err)
	}
	if _, err := ParsePackageStatus(nil); !errors.Is(err, ErrPayloadTooShort) {
		t.Errorf("package status: %v", err)
	}
	if _, err := NewManager(Config{}); !errors.Is(err, ErrNoMAC) {
		t.Errorf("NewManager: %v", err)
	}
}
