// SPDX-License-Identifier: Apache-2.0 OR MIT
// Copyright (c) The Kyanite Authors

package ncsi

import (
	"errors"
	"fmt"
	"iter"
	"time"
)

// ErrUnexpected is returned by [Manager.Receive] for a packet that answers no
// outstanding command: a late or duplicate response, or one for another
// channel.
var ErrUnexpected = errors.New("ncsi: packet matches no outstanding command")

// State is where the manager stands.
type State uint8

// States of a [Manager].
const (
	// StateProbing looks for packages and channels.
	StateProbing State = iota
	// StateWaiting pauses after a failure or when nothing answered.
	StateWaiting
	// StateConfiguring sets up the chosen channel.
	StateConfiguring
	// StateActive watches the enabled channel.
	StateActive
)

func (s State) String() string {
	switch s {
	case StateProbing:
		return "probing"
	case StateWaiting:
		return "waiting"
	case StateConfiguring:
		return "configuring"
	case StateActive:
		return "active"
	}
	return fmt.Sprintf("state %d", uint8(s))
}

// ChannelInfo is what the manager learned about a channel while probing it.
type ChannelInfo struct {
	Package, Channel uint8
	// Active is set for the channel in use.
	Active bool

	Version     VersionID
	HaveVersion bool
	Caps        Capabilities
	HaveCaps    bool
	Link        LinkStatus
	HaveLink    bool
}

// Stats counts what the manager did.
type Stats struct {
	Commands  uint64
	Responses uint64
	// Retries is the commands sent again after a timeout, Timeouts the
	// waits that ran out, including those that led to a retry.
	Retries  uint64
	Timeouts uint64
	// Rejected is the responses that did not say the command completed.
	Rejected uint64
	// Malformed is the packets that failed to parse, Unexpected those that
	// matched no outstanding command.
	Malformed  uint64
	Unexpected uint64

	AENLinkChange     uint64
	AENConfigRequired uint64
	AENHostDriver     uint64
	AENOther          uint64
	// AENIgnored is the AENs received in a state that cannot use them or
	// from a channel other than the active one.
	AENIgnored uint64

	// Probes counts the passes over the packages, Failures the faults that
	// sent the manager back to waiting.
	Probes   uint64
	Failures uint64
}

// Status is a snapshot of a [Manager].
type Status struct {
	State State
	// Seq counts the changes of everything else in the status except the
	// statistics, so that a caller can tell a new status from the old.
	Seq uint64

	// Package and Channel are the channel in use, valid when HaveChannel is
	// set, in the states configuring and active.
	Package, Channel uint8
	HaveChannel      bool

	// Link is the last link status of the channel, valid when HaveLink is
	// set.
	Link     LinkStatus
	HaveLink bool

	// Err is the last fault that sent the manager back to waiting, until the
	// channel is active again.
	Err   error
	Stats Stats
}

type step uint8

const (
	stRestart step = iota
	stDeselectSelected
	stProbeSelect
	stProbeCIS
	stProbeVersion
	stProbeCaps
	stProbeLink
	stProbeDeselect
	stCfgSelect
	stCfgCIS
	stCfgMAC
	stCfgBroadcast
	stCfgMulticast
	stCfgFlow
	stCfgNetworkTX
	stCfgEnable
	stCfgAEN
	stCfgLink
	stMonitor
)

var stepNames = [...]string{
	stRestart: "restart", stDeselectSelected: "deselect package", stProbeSelect: "probe select package",
	stProbeCIS: "probe clear initial state", stProbeVersion: "probe version", stProbeCaps: "probe capabilities",
	stProbeLink: "probe link", stProbeDeselect: "probe deselect package", stCfgSelect: "select package",
	stCfgCIS: "clear initial state", stCfgMAC: "set MAC address", stCfgBroadcast: "broadcast filter",
	stCfgMulticast: "multicast filter", stCfgFlow: "flow control", stCfgNetworkTX: "enable network TX",
	stCfgEnable: "enable channel", stCfgAEN: "enable AENs", stCfgLink: "get link status", stMonitor: "monitor link",
}

func (s step) String() string { return stepNames[s] }

type packageInfo struct {
	present  bool
	channels uint8
	info     [MaxChannels]ChannelInfo
}

// Manager is the management controller side of NC-SI over RBT: it finds the
// network controller's packages and channels, configures the one to use for
// pass-through, and watches its link. It is the startup sequence of DSP0222
// 6.1.14.2 with the command timeout and retry rules of 6.8.3.
//
// A Manager is a state machine without I/O. The caller sends the packets
// that [Manager.Poll] returns and passes what it receives to
// [Manager.Receive], with the current time on both; [Manager.Deadline] says
// when to poll next. The manager starts no goroutines and reads no clock, so
// tests drive it with a fake one. It is not safe for concurrent use.
type Manager struct {
	cfg Config

	state State
	step  step
	seq   uint64
	err   error
	stats Stats
	now   time.Time

	pkgs     [MaxPackages]packageInfo
	probePkg int
	probeCh  uint8
	selected int

	active    bool
	actPkg    uint8
	actCh     uint8
	link      LinkStatus
	haveLink  bool
	downSince time.Time
	cfgLoops  int
	failures  int
	reprobeAt time.Time
	lastCaps  Capabilities

	inflight bool
	cmd      Request
	cmdCh    ChannelID
	cmdStep  step
	iid      uint8
	tries    int
	deadline time.Time

	wait  bool
	until time.Time
}

// NewManager returns a manager for cfg, which it normalizes. It starts
// probing at the first [Manager.Poll].
func NewManager(cfg Config) (*Manager, error) {
	if err := cfg.Normalize(); err != nil {
		return nil, err
	}
	return &Manager{cfg: cfg, selected: -1, step: stRestart}, nil
}

// Reset forgets everything learned and starts probing again at the next
// Poll, for example after the NC-SI interface was reinitialized.
func (m *Manager) Reset() {
	m.inflight, m.wait = false, false
	m.active = false
	m.haveLink = false
	m.step = stRestart
	m.setState(StateProbing)
}

// Status returns a snapshot of the manager.
func (m *Manager) Status() Status {
	return Status{
		State: m.state, Seq: m.seq,
		Package: m.actPkg, Channel: m.actCh, HaveChannel: m.active,
		Link: m.link, HaveLink: m.haveLink,
		Err: m.err, Stats: m.stats,
	}
}

// Channels returns the channels that answered the last probe, in package and
// channel order.
func (m *Manager) Channels() iter.Seq[ChannelInfo] {
	return func(yield func(ChannelInfo) bool) {
		for p := range m.pkgs {
			for c := range int(m.pkgs[p].channels) {
				info := m.pkgs[p].info[c]
				if !info.HaveCaps {
					continue
				}
				info.Active = m.active && m.actPkg == uint8(p) && m.actCh == uint8(c)
				if m.active && info.Active && m.haveLink {
					info.Link, info.HaveLink = m.link, true
				}
				if !yield(info) {
					return
				}
			}
		}
	}
}

// Deadline returns when [Manager.Poll] next has something to do: when the
// outstanding command times out, when a pause ends, or the time of the last
// call if there is work now.
func (m *Manager) Deadline() time.Time {
	switch {
	case m.inflight:
		return m.deadline
	case m.wait:
		return m.until
	}
	return m.now
}

// Poll advances the manager to now and returns the next control packet to
// send, written into buf and ending at its checksum, or nil if there is none.
// At most one command is outstanding: the manager returns the same packet
// again after a timeout, with the same instance ID (6.8.3.3), and gives up on
// a command after the configured number of tries. buf must hold the largest
// command, which is [HeaderSize] + 12 + [ChecksumSize] bytes.
func (m *Manager) Poll(now time.Time, buf []byte) ([]byte, error) {
	m.now = now
	if m.inflight {
		if now.Before(m.deadline) {
			return nil, nil
		}
		m.stats.Timeouts++
		if m.tries < m.cfg.Tries {
			m.stats.Retries++
			return m.transmit(buf)
		}
		m.inflight = false
		m.onTimeout()
	}
	if m.wait {
		if now.Before(m.until) {
			return nil, nil
		}
		m.wait = false
	}
	if m.step == stRestart {
		m.startProbe()
	}
	return m.next(buf)
}

// Receive handles a control packet received from the NC: a response to the
// outstanding command or an AEN. It returns [ErrUnexpected] for a response
// that matches nothing and a parse error for a damaged packet; both are
// counted and the caller can ignore them.
func (m *Manager) Receive(now time.Time, pkt []byte) error {
	m.now = now
	h, err := ParseHeader(pkt)
	if err != nil {
		m.stats.Malformed++
		return err
	}
	if h.Type == TypeAEN {
		aen, err := ParseAEN(pkt)
		if err != nil {
			m.stats.Malformed++
			return err
		}
		m.onAEN(aen)
		return nil
	}
	resp, err := ParseResponse(pkt)
	if err != nil {
		m.stats.Malformed++
		return err
	}
	if !m.inflight || h.IID != m.iid || h.Type != m.cmd.Type().Response() || h.Channel != m.cmdCh {
		m.stats.Unexpected++
		return ErrUnexpected
	}
	m.inflight = false
	m.stats.Responses++
	m.onResponse(resp)
	return nil
}

func (m *Manager) setState(s State) {
	if m.state != s {
		m.state = s
		m.seq++
	}
}

func (m *Manager) setLink(l LinkStatus) {
	if !m.haveLink || m.link != l {
		m.seq++
		if !l.Up() && (!m.haveLink || m.link.Up()) {
			m.downSince = m.now
		}
	}
	m.link, m.haveLink = l, true
	if m.active {
		m.pkgs[m.actPkg].info[m.actCh].Link, m.pkgs[m.actPkg].info[m.actCh].HaveLink = l, true
	}
}

// next builds the command of the current step and sends it, skipping steps
// that the channel's capabilities make unnecessary.
func (m *Manager) next(buf []byte) ([]byte, error) {
	for {
		if m.wait {
			return nil, nil
		}
		ch, req, ok := m.plan()
		if !ok {
			m.advance()
			continue
		}
		m.cmd, m.cmdCh, m.cmdStep = req, ch, m.step
		m.iid++
		if m.iid == 0 {
			m.iid = 1
		}
		m.tries = 0
		return m.transmit(buf)
	}
}

func (m *Manager) transmit(buf []byte) ([]byte, error) {
	n, err := EncodeCommand(buf, m.cmdCh, m.iid, m.cmd)
	if err != nil {
		m.inflight = false
		return nil, err
	}
	m.tries++
	m.stats.Commands++
	m.inflight = true
	m.deadline = m.now.Add(m.cfg.ResponseTimeout)
	return buf[:n], nil
}

// plan returns the command of the current step. ok is false when the step has
// nothing to send.
func (m *Manager) plan() (ChannelID, Request, bool) {
	pkg := uint8(m.probePkg)
	probe := NewChannelID(pkg, m.probeCh)
	active := NewChannelID(m.actPkg, m.actCh)
	switch m.step {
	case stDeselectSelected:
		return NewPackageID(uint8(m.selected)), DeselectPackage{}, true
	case stProbeSelect:
		return NewPackageID(pkg), SelectPackage{DisableHWArbitration: true}, true
	case stProbeCIS:
		return probe, ClearInitialState{}, true
	case stProbeVersion:
		return probe, GetVersionID{}, true
	case stProbeCaps:
		return probe, GetCapabilities{}, true
	case stProbeLink:
		return probe, GetLinkStatus{}, true
	case stProbeDeselect:
		return NewPackageID(pkg), DeselectPackage{}, true
	case stCfgSelect:
		return NewPackageID(m.actPkg), SelectPackage{DisableHWArbitration: true}, true
	case stCfgCIS:
		return active, ClearInitialState{}, true
	case stCfgMAC:
		return active, SetMACAddress{Addr: m.cfg.MAC, Index: 1, Kind: AddrUnicast, Enable: true}, true
	case stCfgBroadcast:
		if m.lastCaps.Broadcast&m.cfg.Broadcast == m.cfg.Broadcast {
			return active, EnableBroadcastFilter{Settings: m.cfg.Broadcast}, true
		}
		return active, DisableBroadcastFilter{}, true
	case stCfgMulticast:
		if m.lastCaps.Flags&CapAllMulticast == 0 {
			return 0, nil, false
		}
		return active, EnableGlobalMulticastFilter{Settings: m.cfg.Multicast & m.lastCaps.Multicast}, true
	case stCfgFlow:
		if !m.cfg.SetFlowControl {
			return 0, nil, false
		}
		return NewPackageID(m.actPkg), SetFlowControl{Mode: m.cfg.FlowControl}, true
	case stCfgNetworkTX:
		return active, EnableChannelNetworkTX{}, true
	case stCfgEnable:
		return active, EnableChannel{}, true
	case stCfgAEN:
		if m.lastCaps.AEN&m.cfg.AEN == 0 {
			return 0, nil, false
		}
		return active, AENEnable{Control: m.cfg.AEN & m.lastCaps.AEN}, true
	case stCfgLink, stMonitor:
		return active, GetLinkStatus{}, true
	}
	return 0, nil, false
}

// startProbe begins a pass over the packages. A package left selected is
// deselected first: without hardware arbitration two selected packages fight
// over the bus (6.1.14.2 step 4).
func (m *Manager) startProbe() {
	m.stats.Probes++
	m.setState(StateProbing)
	m.active = false
	m.pkgs = [MaxPackages]packageInfo{}
	m.probePkg = -1
	m.nextPackage()
	if m.selected >= 0 && m.probePkg < MaxPackages {
		m.step = stDeselectSelected
	}
}

// nextPackage moves to the next package to probe, or ends the probe.
func (m *Manager) nextPackage() {
	m.probePkg++
	if !m.cfg.ScanPackages {
		if m.probePkg > 0 {
			m.probePkg = MaxPackages
		} else {
			m.probePkg = int(m.cfg.Package)
		}
	}
	if m.probePkg >= MaxPackages {
		m.finishProbe()
		return
	}
	m.probeCh = 0
	m.step = stProbeSelect
}

func (m *Manager) nextChannel() {
	m.probeCh++
	if m.probeCh < m.pkgs[m.probePkg].channels {
		m.step = stProbeCIS
		return
	}
	m.step = stProbeDeselect
}

// finishProbe picks the channel to use from what the probe found.
func (m *Manager) finishProbe() {
	var best *ChannelInfo
	for p := range m.pkgs {
		for c := range int(m.pkgs[p].channels) {
			ci := &m.pkgs[p].info[c]
			if ci.HaveCaps && m.better(ci, best) {
				best = ci
			}
		}
	}
	if best == nil {
		m.fail(errors.New("ncsi: no network controller answered"))
		return
	}
	m.actPkg, m.actCh, m.active = best.Package, best.Channel, true
	m.lastCaps = best.Caps
	m.haveLink = false
	m.cfgLoops = 0
	m.setState(StateConfiguring)
	m.step = stCfgSelect
}

// better reports whether candidate beats the channel chosen so far: a channel
// with link beats one without, and the configured one beats the others.
func (m *Manager) better(candidate, current *ChannelInfo) bool {
	if current == nil {
		return true
	}
	cl, bl := candidate.Link.Up(), current.Link.Up()
	if cl != bl {
		return cl
	}
	return candidate.Package == m.cfg.Package && candidate.Channel == m.cfg.Channel
}

// fail sends the manager back to probing after a pause that grows with every
// consecutive failure.
func (m *Manager) fail(err error) {
	m.stats.Failures++
	m.err = err
	m.seq++
	m.failures++
	pause := m.cfg.RetryMin
	for i := 1; i < m.failures && pause < m.cfg.RetryMax; i++ {
		pause *= 2
	}
	m.active, m.haveLink = false, false
	m.setState(StateWaiting)
	m.step = stRestart
	m.wait, m.until = true, m.now.Add(min(pause, m.cfg.RetryMax))
}

// onTimeout handles a command that got no response in any of its tries.
func (m *Manager) onTimeout() {
	switch m.cmdStep {
	case stDeselectSelected:
		m.selected = -1
		m.step = stProbeSelect
		m.probeCh = 0
	case stProbeSelect:
		m.nextPackage()
	case stProbeCIS, stProbeVersion, stProbeCaps, stProbeLink:
		m.probeFailed()
	case stProbeDeselect:
		m.selected = -1
		m.nextPackage()
	default:
		m.selected = -1
		m.fail(fmt.Errorf("ncsi: %s: no response after %d tries", m.cmd.Type(), m.cfg.Tries))
	}
}

// probeFailed gives up on the channel being probed: on the whole package if it
// is channel 0, which tells the channel count.
func (m *Manager) probeFailed() {
	if m.probeCh == 0 {
		m.step = stProbeDeselect
		return
	}
	m.nextChannel()
}

func (m *Manager) onResponse(r Response) {
	if !r.OK() {
		m.stats.Rejected++
	}
	switch m.cmdStep {
	case stDeselectSelected:
		m.selected = -1
		m.step = stProbeSelect
		m.probeCh = 0
	case stProbeSelect:
		if !r.OK() {
			m.nextPackage()
			return
		}
		m.selected = m.probePkg
		m.pkgs[m.probePkg].present = true
		m.step = stProbeCIS
	case stProbeCIS:
		if !r.OK() {
			m.probeFailed()
			return
		}
		m.step = stProbeVersion
	case stProbeVersion:
		m.probeVersion(r)
	case stProbeCaps:
		m.probeCaps(r)
	case stProbeLink:
		if l, err := ParseLinkStatus(r.Data); r.OK() && err == nil {
			ci := m.probeInfo()
			ci.Link, ci.HaveLink = l, true
		}
		m.nextChannel()
	case stProbeDeselect:
		m.selected = -1
		m.nextPackage()
	default:
		m.onConfigResponse(r)
	}
}

func (m *Manager) probeInfo() *ChannelInfo {
	ci := &m.pkgs[m.probePkg].info[m.probeCh]
	ci.Package, ci.Channel = uint8(m.probePkg), m.probeCh
	return ci
}

func (m *Manager) probeVersion(r Response) {
	if v, err := ParseVersionID(r.Data); r.OK() && err == nil {
		ci := m.probeInfo()
		ci.Version, ci.HaveVersion = v, true
	}
	m.step = stProbeCaps
}

func (m *Manager) probeCaps(r Response) {
	caps, err := ParseCapabilities(r.Data)
	if !r.OK() || err != nil {
		m.probeFailed()
		return
	}
	ci := m.probeInfo()
	ci.Caps, ci.HaveCaps = caps, true
	if m.probeCh == 0 {
		n := min(max(caps.Channels, 1), MaxChannels)
		m.pkgs[m.probePkg].channels = n
	}
	m.step = stProbeLink
}

// onConfigResponse handles responses in the configuring and active states.
func (m *Manager) onConfigResponse(r Response) {
	if !r.OK() && r.Reason == ReasonInitRequired && m.cmdStep != stCfgSelect && m.cmdStep != stCfgCIS {
		m.reinit()
		return
	}
	switch m.cmdStep {
	case stCfgMulticast, stCfgFlow, stCfgAEN:
		m.advance()
	case stCfgLink, stMonitor:
		m.linkResponse(r)
	default:
		if !r.OK() {
			m.fail(r.Error())
			return
		}
		m.advance()
	}
}

// reinit restarts the configuration of the channel after the NC lost it, as
// after a reset of the NC (6.1.8.1), unless that keeps happening.
func (m *Manager) reinit() {
	m.cfgLoops++
	if m.cfgLoops > m.cfg.Tries {
		m.fail(errors.New("ncsi: the channel keeps returning to the initial state"))
		return
	}
	m.haveLink = false
	m.setState(StateConfiguring)
	m.step = stCfgSelect
}

func (m *Manager) linkResponse(r Response) {
	l, err2 := ParseLinkStatus(r.Data)
	if !r.OK() || err2 != nil {
		err := r.Error()
		if err == nil {
			err = fmt.Errorf("ncsi: link status response: %w", err2)
		}
		m.fail(err)
		return
	}
	m.setLink(l)
	if m.state != StateActive {
		m.failures, m.err = 0, nil
		m.setState(StateActive)
	}
	m.step = stMonitor
	m.wait, m.until = true, m.now.Add(m.cfg.LinkPoll)
	m.maybeRescan()
}

// maybeRescan probes again for a channel with link when the active one has
// been down for long and there is another to find.
func (m *Manager) maybeRescan() {
	if m.link.Up() || m.now.Sub(m.downSince) < m.cfg.RescanDelay || m.otherChannels() == 0 {
		return
	}
	if !m.reprobeAt.IsZero() && m.now.Sub(m.reprobeAt) < m.cfg.RescanDelay {
		return
	}
	m.reprobeAt = m.now
	m.wait = false
	m.startProbe()
}

func (m *Manager) otherChannels() int {
	n := 0
	for p := range m.pkgs {
		n += int(m.pkgs[p].channels)
	}
	return n - 1
}

// advance moves to the step after the current one, once it completed or was
// found unnecessary.
func (m *Manager) advance() {
	switch m.step {
	case stCfgSelect:
		m.selected = int(m.actPkg)
		m.step = stCfgCIS
	case stCfgCIS:
		m.step = stCfgMAC
	case stCfgMAC:
		m.step = stCfgBroadcast
	case stCfgBroadcast:
		m.step = stCfgMulticast
	case stCfgMulticast:
		m.step = stCfgFlow
	case stCfgFlow:
		m.step = stCfgNetworkTX
	case stCfgNetworkTX:
		m.step = stCfgEnable
	case stCfgEnable:
		m.step = stCfgAEN
	case stCfgAEN:
		m.step = stCfgLink
	}
}

// onAEN handles an AEN from the channel in use.
func (m *Manager) onAEN(a AEN) {
	if !m.active || m.state == StateWaiting || a.Header.Channel != NewChannelID(m.actPkg, m.actCh) {
		m.stats.AENIgnored++
		return
	}
	switch a.Type {
	case AENTypeLinkStatusChange:
		m.stats.AENLinkChange++
		if l, err := a.LinkStatus(); err == nil {
			l.Other = m.link.Other
			m.setLink(l)
		}
	case AENTypeConfigRequired:
		m.stats.AENConfigRequired++
		m.inflight = false
		m.haveLink = false
		m.cfgLoops = 0
		m.setState(StateConfiguring)
		m.step = stCfgSelect
		m.wait, m.until = true, m.now.Add(m.cfg.ConfigDelay)
	case AENTypeHostDriverStatus:
		m.stats.AENHostDriver++
		if up, err := a.HostDriverOperational(); err == nil {
			m.link.Other = m.link.Other&^OtherHostDriverOperational | uint32(b2u(up))
			m.seq++
		}
	default:
		m.stats.AENOther++
	}
}
