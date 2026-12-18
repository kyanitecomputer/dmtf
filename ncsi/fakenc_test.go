// SPDX-License-Identifier: Apache-2.0 OR MIT
// Copyright (c) The Kyanite Authors

package ncsi

import (
	"encoding/binary"
	"testing"
	"time"
)

// fakeChannel is the state of one channel of the fake network controller.
type fakeChannel struct {
	initial bool
	enabled bool
	netTX   bool
	mac     [6]byte
	macOn   bool
	// bcast is the broadcast filter, or all ones when the filter is off.
	bcast  uint32
	mcast  uint32
	aenCtl AENControl
	link   uint32
	caps   Capabilities
	ver    VersionID
}

type fakePackage struct {
	selected bool
	channels []*fakeChannel
}

type seenCommand struct {
	pkg, ch uint8
	typ     Type
}

// fakeNC answers control packets like a network controller of the Linux
// ncsi test suite would: it models the package and channel states of
// DSP0222 6.1 and the commands the manager uses.
type fakeNC struct {
	t        testing.TB
	packages map[uint8]*fakePackage
	// silent drops every command while set.
	silent bool
	// reject answers these commands with the code and the reason "invalid
	// parameter".
	reject map[Type]Code
	// drop is called for each command before it is processed and drops it
	// when it returns true.
	drop func(h Header) bool
	seen []seenCommand
}

func defaultCaps(channels int) Capabilities {
	return Capabilities{
		Flags:     CapHostDriverStatus | CapAllMulticast,
		Broadcast: BroadcastARP | BroadcastDHCPClient | BroadcastDHCPServer | BroadcastNetBIOS,
		Multicast: 0x1FF,
		Buffering: 4096,
		AEN:       AENLinkStatusChange | AENConfigRequired | AENHostDriverStatus,
		Mixed:     2, Unicast: 1, VLANFilter: 1,
		VLANModes: 1, Channels: uint8(channels),
	}
}

func newFakeChannel(channels int, link uint32) *fakeChannel {
	return &fakeChannel{
		initial: true,
		link:    link,
		caps:    defaultCaps(channels),
		ver: VersionID{
			NCSIVersion:     [5]byte{0xF1, 0xF2, 0xF0},
			FirmwareVersion: 0x00030217,
			PCIVendorID:     0x8086,
			ManufacturerID:  343,
		},
	}
}

// linkUp100 is link up, 100 Mbit/s full duplex, autonegotiated.
const linkUp100 = LinkStatusUp | 0x5<<1 | LinkStatusAutoNegotiate | LinkStatusAutoNegDone

// newFakeNC returns a controller whose package pkg has one channel per entry
// of links, each with that link status.
func newFakeNC(t testing.TB) *fakeNC {
	return &fakeNC{t: t, packages: map[uint8]*fakePackage{}}
}

func (nc *fakeNC) addPackage(id uint8, links ...uint32) *fakePackage {
	p := &fakePackage{}
	for _, l := range links {
		p.channels = append(p.channels, newFakeChannel(len(links), l))
	}
	nc.packages[id] = p
	return p
}

// reset puts every channel of every package back into the Initial State, as
// a reset of the controller does (6.1.8.1).
func (nc *fakeNC) reset() {
	for _, p := range nc.packages {
		p.selected = false
		for _, c := range p.channels {
			*c = fakeChannel{initial: true, link: c.link, caps: c.caps, ver: c.ver}
		}
	}
}

func (nc *fakeNC) selectedCount() int {
	n := 0
	for _, p := range nc.packages {
		if p.selected {
			n++
		}
	}
	return n
}

func (nc *fakeNC) commands(types ...Type) []seenCommand {
	var out []seenCommand
	for _, s := range nc.seen {
		if len(types) == 0 {
			out = append(out, s)
			continue
		}
		for _, t := range types {
			if s.typ == t {
				out = append(out, s)
			}
		}
	}
	return out
}

func (nc *fakeNC) respond(h Header, code Code, reason Reason, data []byte) []byte {
	b, err := AppendResponse(nil, h.Channel, h.MCID, h.IID, h.Type, code, reason, data)
	if err != nil {
		nc.t.Fatal(err)
	}
	return b
}

func (nc *fakeNC) aen(pkg, ch uint8, t AENType, data []byte) []byte {
	b, err := AppendAEN(nil, NewChannelID(pkg, ch), 0, t, data)
	if err != nil {
		nc.t.Fatal(err)
	}
	return b
}

func be32(v uint32) []byte { return binary.BigEndian.AppendUint32(nil, v) }

// handle processes a control packet from the manager and returns the
// response, nil if the controller stays silent.
func (nc *fakeNC) handle(pkt []byte) []byte {
	h, payload, err := ParseCommand(pkt)
	if err != nil {
		nc.t.Errorf("manager sent an invalid command: %v", err)
		return nil
	}
	if nc.silent || (nc.drop != nil && nc.drop(h)) {
		return nil
	}
	pkg, ok := nc.packages[h.Channel.Package()]
	if !ok {
		return nil
	}
	nc.seen = append(nc.seen, seenCommand{h.Channel.Package(), h.Channel.Internal(), h.Type})
	if code, ok := nc.reject[h.Type]; ok {
		return nc.respond(h, code, ReasonInvalidParameter, nil)
	}
	if h.Type == TypeDeselectPackage {
		pkg.selected = false
		return nc.respond(h, CodeCompleted, ReasonNone, nil)
	}
	pkg.selected = true
	if nc.selectedCount() > 1 {
		nc.t.Errorf("two packages selected at once after %s to %s", h.Type, h.Channel)
	}
	if h.Type == TypeSelectPackage {
		return nc.respond(h, CodeCompleted, ReasonNone, nil)
	}
	if h.Channel.IsPackage() {
		return nc.packageCommand(h, pkg)
	}
	if int(h.Channel.Internal()) >= len(pkg.channels) {
		return nil
	}
	return nc.channelCommand(h, payload, pkg.channels[h.Channel.Internal()])
}

func (nc *fakeNC) packageCommand(h Header, _ *fakePackage) []byte {
	if h.Type == TypeSetFlowControl {
		return nc.respond(h, CodeCompleted, ReasonNone, nil)
	}
	return nc.respond(h, CodeUnsupported, ReasonUnknownCommand, nil)
}

func (nc *fakeNC) channelCommand(h Header, payload []byte, c *fakeChannel) []byte {
	if c.initial && h.Type != TypeClearInitialState {
		return nc.respond(h, CodeFailed, ReasonInitRequired, nil)
	}
	ok := func(data []byte) []byte { return nc.respond(h, CodeCompleted, ReasonNone, data) }
	switch h.Type {
	case TypeClearInitialState:
		c.initial = false
		return ok(nil)
	case TypeGetVersionID:
		v := c.ver
		d := make([]byte, 0, 36)
		d = append(d, v.NCSIVersion[0], v.NCSIVersion[1], v.NCSIVersion[2], v.NCSIVersion[3], 0, 0, 0, v.NCSIVersion[4])
		d = append(d, v.FirmwareName[:]...)
		d = append(d, be32(v.FirmwareVersion)...)
		d = binary.BigEndian.AppendUint16(d, v.PCIDeviceID)
		d = binary.BigEndian.AppendUint16(d, v.PCIVendorID)
		d = binary.BigEndian.AppendUint16(d, v.PCISubsystemID)
		d = binary.BigEndian.AppendUint16(d, v.PCISubVendorID)
		return ok(binary.BigEndian.AppendUint32(d, v.ManufacturerID))
	case TypeGetCapabilities:
		k := c.caps
		d := be32(k.Flags)
		d = append(d, be32(uint32(k.Broadcast))...)
		d = append(d, be32(uint32(k.Multicast))...)
		d = append(d, be32(k.Buffering)...)
		d = append(d, be32(uint32(k.AEN))...)
		return ok(append(d, k.VLANFilter, k.Mixed, k.MulticastN, k.Unicast, 0, 0, k.VLANModes, k.Channels))
	case TypeGetLinkStatus:
		return ok(append(be32(c.link), make([]byte, 8)...))
	case TypeSetMACAddress:
		copy(c.mac[:], payload[:6])
		c.macOn = payload[7]&1 != 0
		return ok(nil)
	case TypeEnableBroadcastFilter:
		c.bcast = binary.BigEndian.Uint32(payload)
		return ok(nil)
	case TypeDisableBroadcastFilter:
		c.bcast = 0xFFFFFFFF
		return ok(nil)
	case TypeEnableGlobalMulticast:
		c.mcast = binary.BigEndian.Uint32(payload)
		return ok(nil)
	case TypeEnableChannelNetworkTX:
		c.netTX = true
		return ok(nil)
	case TypeEnableChannel:
		c.enabled = true
		return ok(nil)
	case TypeAENEnable:
		c.aenCtl = AENControl(binary.BigEndian.Uint32(payload[4:]))
		return ok(nil)
	}
	return nc.respond(h, CodeUnsupported, ReasonUnknownCommand, nil)
}

// rig drives a manager against a fake controller with a fake clock and
// instant delivery.
type rig struct {
	t   *testing.T
	m   *Manager
	nc  *fakeNC
	now time.Time
	buf []byte
	// latency is added to the clock between a command and its response.
	latency time.Duration
}

var testMAC = [6]byte{0xd8, 0x5e, 0xd3, 0x12, 0x3f, 0x14}

func newRig(t *testing.T, mutate func(*Config)) *rig {
	t.Helper()
	cfg := DefaultConfig()
	cfg.MAC = testMAC
	if mutate != nil {
		mutate(&cfg)
	}
	m, err := NewManager(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return &rig{t: t, m: m, nc: newFakeNC(t), now: time.Unix(1000, 0), buf: make([]byte, 64)}
}

// step does one unit of work: it sends a command and delivers its response,
// or moves the clock to the next deadline. It returns false if nothing
// is left to do.
func (r *rig) step() bool {
	r.t.Helper()
	pkt, err := r.m.Poll(r.now, r.buf)
	if err != nil {
		r.t.Fatalf("Poll: %v", err)
	}
	if pkt != nil {
		if resp := r.nc.handle(pkt); resp != nil {
			r.now = r.now.Add(r.latency)
			if err := r.m.Receive(r.now, resp); err != nil {
				r.t.Fatalf("Receive: %v", err)
			}
		}
		return true
	}
	d := r.m.Deadline()
	if !d.After(r.now) {
		return false
	}
	r.now = d
	return true
}

// runUntil steps until done reports true, failing if the clock passes limit.
func (r *rig) runUntil(limit time.Duration, done func() bool) {
	r.t.Helper()
	end := r.now.Add(limit)
	for i := 0; !done(); i++ {
		if i > 100000 || r.now.After(end) || !r.step() {
			r.t.Fatalf("not done after %v (state %v, err %v, step %v)", r.now.Sub(end.Add(-limit)), r.m.Status().State, r.m.Status().Err, r.m.step)
		}
	}
}

func (r *rig) runUntilState(s State) {
	r.t.Helper()
	r.runUntil(5*time.Minute, func() bool { return r.m.Status().State == s })
}

// advance runs for d of fake time.
func (r *rig) advance(d time.Duration) {
	end := r.now.Add(d)
	for r.now.Before(end) {
		pkt, err := r.m.Poll(r.now, r.buf)
		if err != nil {
			r.t.Fatal(err)
		}
		if pkt != nil {
			if resp := r.nc.handle(pkt); resp != nil {
				if err := r.m.Receive(r.now, resp); err != nil {
					r.t.Fatal(err)
				}
			}
			continue
		}
		next := r.m.Deadline()
		if next.After(end) || !next.After(r.now) {
			next = end
		}
		r.now = next
	}
}
