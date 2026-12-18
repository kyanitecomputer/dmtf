// SPDX-License-Identifier: Apache-2.0 OR MIT
// Copyright (c) The Kyanite Authors

package ncsi

import (
	"errors"
	"fmt"
	"time"
)

// Defaults of [Config].
const (
	// DefaultResponseTimeout is twice the normal execution interval T5 of
	// 50 ms (Table 280): the timeout must not be below T5 (6.8.3.2), and a
	// BMC with a busy NIC firmware is better served by a margin.
	DefaultResponseTimeout = 100 * time.Millisecond

	// DefaultTries is the number of times a command is sent before the NC is
	// taken for absent: three is typical (6.1.14.2).
	DefaultTries = 3

	DefaultLinkPoll    = time.Second
	DefaultRetryFirst  = time.Second
	DefaultRetryLast   = 10 * time.Second
	DefaultRescanDelay = 10 * time.Second

	// DefaultConfigDelay is T4, the NC's power-up ready interval (Table 280),
	// which 8.5.2 advises to wait after a Configuration Required AEN.
	DefaultConfigDelay = 2 * time.Second

	// MaxChannels is the number of channels per package the manager keeps
	// track of. A package announcing more is used up to this number.
	MaxChannels = 8
)

// Errors returned by [Config.Normalize].
var (
	ErrNoMAC   = errors.New("ncsi: no MAC address")
	ErrBadMAC  = errors.New("ncsi: MAC address is a group address")
	ErrPackage = errors.New("ncsi: package ID out of range")
	ErrChannel = errors.New("ncsi: channel ID out of range")
)

// Config configures a [Manager].
type Config struct {
	// MAC is the unicast address that the NC forwards frames for, and
	// accepts as the source of frames to the network. It is required.
	MAC [6]byte

	// Package and Channel name the channel to use. With ScanPackages unset
	// only Package is probed. With it set all package IDs are probed, and
	// Package and Channel are the channel to prefer when it has link; any
	// channel with link is better than one without.
	Package, Channel uint8
	ScanPackages     bool

	// ResponseTimeout is how long to wait for a response before sending the
	// command again, and Tries how often it is sent in all. Defaults
	// [DefaultResponseTimeout] and [DefaultTries].
	ResponseTimeout time.Duration
	Tries           int

	// LinkPoll is the interval of the Get Link Status commands that watch an
	// active channel for link changes, a reset of the NC and AENs that did
	// not arrive. Default one second.
	LinkPoll time.Duration

	// RetryMin and RetryMax bound the pause before the channel is probed
	// again after a failure, which doubles from the first to the second.
	// Defaults one and ten seconds.
	RetryMin, RetryMax time.Duration

	// RescanDelay is how long the link of the active channel may stay down
	// before the controller is probed again for a channel with link, if it
	// has more than one. Default ten seconds.
	RescanDelay time.Duration

	// ConfigDelay is the pause between a Configuration Required AEN and the
	// reconfiguration. Default [DefaultConfigDelay].
	ConfigDelay time.Duration

	// Broadcast is the broadcast packet types to forward to the management
	// controller. If the channel supports fewer of them than asked, all
	// broadcast packets are forwarded instead: a lost ARP or DHCP reply is
	// worse than the load. [DefaultConfig] asks for ARP and DHCP client
	// packets.
	Broadcast BroadcastFilter

	// Multicast is the multicast packet types to forward beyond those that
	// match a MAC filter, limited to what the channel supports. The command
	// is not sent to a channel that cannot filter globally.
	Multicast MulticastFilter

	// AEN is the AENs to enable, limited to what the channel supports.
	// [DefaultConfig] enables all three that the specification defines for
	// an Ethernet channel.
	AEN AENControl

	// SetFlowControl sends Set NC-SI Flow Control with FlowControl to the
	// package. A package that does not support it is not an error.
	SetFlowControl bool
	FlowControl    FlowControl
}

// DefaultConfig returns a configuration for package 0 and channel 0 with the
// default timing and filters. The caller sets MAC.
func DefaultConfig() Config {
	return Config{
		Broadcast: BroadcastARP | BroadcastDHCPClient,
		AEN:       AENLinkStatusChange | AENConfigRequired | AENHostDriverStatus,
	}
}

// Normalize fills unset timing fields with their defaults and reports whether
// the configuration is usable.
func (c *Config) Normalize() error {
	if c.MAC == [6]byte{} {
		return ErrNoMAC
	}
	if c.MAC[0]&1 != 0 {
		return fmt.Errorf("%w: %x", ErrBadMAC, c.MAC)
	}
	if c.Package >= MaxPackages {
		return fmt.Errorf("%w: %d", ErrPackage, c.Package)
	}
	if c.Channel >= MaxChannels {
		return fmt.Errorf("%w: %d", ErrChannel, c.Channel)
	}
	if c.Tries <= 0 {
		c.Tries = DefaultTries
	}
	for _, d := range []struct {
		field *time.Duration
		def   time.Duration
	}{
		{&c.ResponseTimeout, DefaultResponseTimeout},
		{&c.LinkPoll, DefaultLinkPoll},
		{&c.RetryMin, DefaultRetryFirst},
		{&c.RetryMax, DefaultRetryLast},
		{&c.RescanDelay, DefaultRescanDelay},
		{&c.ConfigDelay, DefaultConfigDelay},
	} {
		if *d.field <= 0 {
			*d.field = d.def
		}
	}
	c.RetryMax = max(c.RetryMax, c.RetryMin)
	return nil
}
