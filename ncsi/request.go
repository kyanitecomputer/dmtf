// SPDX-License-Identifier: Apache-2.0 OR MIT
// Copyright (c) The Kyanite Authors

package ncsi

import "encoding/binary"

// Request is a command the management controller can send. Its payload is the
// part of the packet after the control packet header.
type Request interface {
	// Type returns the command type.
	Type() Type
	// AppendPayload appends the payload, without padding and checksum.
	AppendPayload(dst []byte) []byte
}

// AppendCommand appends the control packet of req, addressed to ch with
// instance ID iid, to dst: header, payload, padding and a computed checksum.
// The result stops at the checksum; an Ethernet binding pads the frame
// (8.2.2.4).
//
// It returns [ErrPayloadTooLong] if the payload exceeds [MaxPayload], and dst
// unchanged then.
func AppendCommand(dst []byte, ch ChannelID, iid uint8, req Request) ([]byte, error) {
	start := len(dst)
	dst = append(dst, make([]byte, HeaderSize)...)
	dst = req.AppendPayload(dst)
	n := len(dst) - start - HeaderSize
	if n > MaxPayload {
		return dst[:start], ErrPayloadTooLong
	}
	dst = append(dst, make([]byte, padded(n)-n)...)
	h := Header{Revision: HeaderRevision, IID: iid, Type: req.Type(), Channel: ch, Length: uint16(n)}
	h.put(dst[start:])
	return binary.BigEndian.AppendUint32(dst, Checksum(dst[start:])), nil
}

// EncodeCommand writes the control packet of req into buf, see
// [AppendCommand], and returns its length. It returns [ErrBufferTooSmall] if
// buf cannot hold it.
func EncodeCommand(buf []byte, ch ChannelID, iid uint8, req Request) (int, error) {
	pkt, err := AppendCommand(buf[:0:len(buf)], ch, iid, req)
	if err != nil {
		return 0, err
	}
	if len(pkt) > len(buf) {
		return 0, ErrBufferTooSmall
	}
	return len(pkt), nil
}

// ClearInitialState acknowledges that the channel is in the Initial State
// (8.4.3).
type ClearInitialState struct{}

// Type returns [TypeClearInitialState].
func (ClearInitialState) Type() Type { return TypeClearInitialState }

// AppendPayload appends the payload of the command.
func (ClearInitialState) AppendPayload(d []byte) []byte { return d }

// SelectPackage lets a package transmit on the NC-SI interface (8.4.5).
type SelectPackage struct {
	// DisableHWArbitration turns hardware arbitration between packages off,
	// as the startup sequence of 6.1.14.2 does for lack of knowledge.
	DisableHWArbitration bool
	// DelayedResponse allows the NC to answer with a delayed response.
	DelayedResponse bool
}

// Type returns [TypeSelectPackage].
func (SelectPackage) Type() Type { return TypeSelectPackage }

// AppendPayload appends the payload of the command.
func (c SelectPackage) AppendPayload(d []byte) []byte {
	var f byte
	if c.DisableHWArbitration {
		f |= 1 << 0
	}
	if c.DelayedResponse {
		f |= 1 << 1
	}
	return append(d, 0, 0, 0, f)
}

// DeselectPackage stops a package from transmitting (8.4.7).
type DeselectPackage struct{}

// Type returns [TypeDeselectPackage].
func (DeselectPackage) Type() Type { return TypeDeselectPackage }

// AppendPayload appends the payload of the command.
func (DeselectPackage) AppendPayload(d []byte) []byte { return d }

// EnableChannel starts the forwarding of pass-through packets and AENs to the
// management controller (8.4.9).
type EnableChannel struct{}

// Type returns [TypeEnableChannel].
func (EnableChannel) Type() Type { return TypeEnableChannel }

// AppendPayload appends the payload of the command.
func (EnableChannel) AppendPayload(d []byte) []byte { return d }

// DisableChannel stops that forwarding (8.4.11).
type DisableChannel struct {
	// AllowLinkDown lets the NC take the link down if nothing else needs it.
	AllowLinkDown bool
}

// Type returns [TypeDisableChannel].
func (DisableChannel) Type() Type { return TypeDisableChannel }

// AppendPayload appends the payload of the command.
func (c DisableChannel) AppendPayload(d []byte) []byte {
	return append(d, 0, 0, 0, b2u(c.AllowLinkDown))
}

// ResetChannel puts the channel back into the Initial State (8.4.13).
type ResetChannel struct{}

// Type returns [TypeResetChannel].
func (ResetChannel) Type() Type { return TypeResetChannel }

// AppendPayload appends the payload of the command.
func (ResetChannel) AppendPayload(d []byte) []byte { return append(d, 0, 0, 0, 0) }

// EnableChannelNetworkTX lets the channel transmit pass-through packets onto
// the network (8.4.15).
type EnableChannelNetworkTX struct{}

// Type returns [TypeEnableChannelNetworkTX].
func (EnableChannelNetworkTX) Type() Type { return TypeEnableChannelNetworkTX }

// AppendPayload appends the payload of the command.
func (EnableChannelNetworkTX) AppendPayload(d []byte) []byte { return d }

// DisableChannelNetworkTX stops that (8.4.17).
type DisableChannelNetworkTX struct{}

// Type returns [TypeDisableChannelNetworkTX].
func (DisableChannelNetworkTX) Type() Type { return TypeDisableChannelNetworkTX }

// AppendPayload appends the payload of the command.
func (DisableChannelNetworkTX) AppendPayload(d []byte) []byte { return d }

// AENControl is the AEN Control field (Table 42): the AENs to enable, or the
// ones a channel supports.
type AENControl uint32

// AEN control bits.
const (
	AENLinkStatusChange AENControl = 1 << 0
	AENConfigRequired   AENControl = 1 << 1
	AENHostDriverStatus AENControl = 1 << 2
	AENDelayedResponse  AENControl = 1 << 3
)

// AENEnable selects the AENs the NC sends (8.4.19).
type AENEnable struct {
	// MCID is copied into the MC ID of every AEN.
	MCID    uint8
	Control AENControl
}

// Type returns [TypeAENEnable].
func (AENEnable) Type() Type { return TypeAENEnable }

// AppendPayload appends the payload of the command.
func (c AENEnable) AppendPayload(d []byte) []byte {
	d = append(d, 0, 0, 0, c.MCID)
	return binary.BigEndian.AppendUint32(d, uint32(c.Control))
}

// Set Link settings (Table 45), the bits of [SetLink.Settings].
const (
	LinkAutoNegotiation uint32 = 1 << 0
	Link10Mbps          uint32 = 1 << 1
	Link100Mbps         uint32 = 1 << 2
	Link1000Mbps        uint32 = 1 << 3
	LinkHalfDuplex      uint32 = 1 << 8
	LinkFullDuplex      uint32 = 1 << 9
)

// SetLink forces or negotiates the link when no host driver runs (8.4.21).
type SetLink struct {
	Settings uint32
	OEM      uint32
}

// Type returns [TypeSetLink].
func (SetLink) Type() Type { return TypeSetLink }

// AppendPayload appends the payload of the command.
func (c SetLink) AppendPayload(d []byte) []byte {
	d = binary.BigEndian.AppendUint32(d, c.Settings)
	return binary.BigEndian.AppendUint32(d, c.OEM)
}

// GetLinkStatus asks for the link status (8.4.23).
type GetLinkStatus struct{}

// Type returns [TypeGetLinkStatus].
func (GetLinkStatus) Type() Type { return TypeGetLinkStatus }

// AppendPayload appends the payload of the command.
func (GetLinkStatus) AppendPayload(d []byte) []byte { return d }

// SetVLANFilter programs a VLAN filter (8.4.25).
type SetVLANFilter struct {
	// Tag is the user priority, CFI and VLAN ID, as in the 802.1Q tag.
	Tag uint16
	// Index is the 1-based filter number.
	Index  uint8
	Enable bool
}

// Type returns [TypeSetVLANFilter].
func (SetVLANFilter) Type() Type { return TypeSetVLANFilter }

// AppendPayload appends the payload of the command.
func (c SetVLANFilter) AppendPayload(d []byte) []byte {
	d = binary.BigEndian.AppendUint16(d, 0)
	d = binary.BigEndian.AppendUint16(d, c.Tag)
	return append(d, 0, 0, c.Index, b2u(c.Enable))
}

// VLANMode is the mode of Enable VLAN (Table 62).
type VLANMode uint8

// VLAN modes.
const (
	VLANOnly       VLANMode = 1
	VLANAndNone    VLANMode = 2
	VLANAnyAndNone VLANMode = 3
)

// EnableVLAN turns VLAN filtering of received packets on (8.4.27).
type EnableVLAN struct{ Mode VLANMode }

// Type returns [TypeEnableVLAN].
func (EnableVLAN) Type() Type { return TypeEnableVLAN }

// AppendPayload appends the payload of the command.
func (c EnableVLAN) AppendPayload(d []byte) []byte { return append(d, 0, 0, 0, byte(c.Mode)) }

// DisableVLAN turns it off (8.4.29).
type DisableVLAN struct{}

// Type returns [TypeDisableVLAN].
func (DisableVLAN) Type() Type { return TypeDisableVLAN }

// AppendPayload appends the payload of the command.
func (DisableVLAN) AppendPayload(d []byte) []byte { return d }

// AddrType is the address type of Set MAC Address (Table 68).
type AddrType uint8

// Address types.
const (
	AddrUnicast   AddrType = 0
	AddrMulticast AddrType = 1
)

// SetMACAddress programs a MAC address filter (8.4.31).
type SetMACAddress struct {
	Addr [6]byte
	// Index is the 1-based filter number, counted over the unicast,
	// multicast and mixed filters in that order.
	Index  uint8
	Kind   AddrType
	Enable bool
}

// Type returns [TypeSetMACAddress].
func (SetMACAddress) Type() Type { return TypeSetMACAddress }

// AppendPayload appends the payload of the command.
func (c SetMACAddress) AppendPayload(d []byte) []byte {
	d = append(d, c.Addr[:]...)
	return append(d, c.Index, byte(c.Kind)&0x07<<5|b2u(c.Enable))
}

// BroadcastFilter is the Broadcast Packet Filter Settings field (Table 73),
// and the Broadcast Packet Filter Capabilities field of Get Capabilities.
type BroadcastFilter uint32

// Broadcast packet types.
const (
	BroadcastARP        BroadcastFilter = 1 << 0
	BroadcastDHCPClient BroadcastFilter = 1 << 1
	BroadcastDHCPServer BroadcastFilter = 1 << 2
	BroadcastNetBIOS    BroadcastFilter = 1 << 3
)

// EnableBroadcastFilter forwards only the broadcast packet types in Settings
// (8.4.33).
type EnableBroadcastFilter struct{ Settings BroadcastFilter }

// Type returns [TypeEnableBroadcastFilter].
func (EnableBroadcastFilter) Type() Type { return TypeEnableBroadcastFilter }

// AppendPayload appends the payload of the command.
func (c EnableBroadcastFilter) AppendPayload(d []byte) []byte {
	return binary.BigEndian.AppendUint32(d, uint32(c.Settings))
}

// DisableBroadcastFilter forwards all broadcast packets (8.4.35).
type DisableBroadcastFilter struct{}

// Type returns [TypeDisableBroadcastFilter].
func (DisableBroadcastFilter) Type() Type { return TypeDisableBroadcastFilter }

// AppendPayload appends the payload of the command.
func (DisableBroadcastFilter) AppendPayload(d []byte) []byte { return d }

// MulticastFilter is the Multicast Packet Filter Settings field (Table 78),
// and the Multicast Packet Filter Capabilities field of Get Capabilities.
type MulticastFilter uint32

// Multicast packet types.
const (
	MulticastIPv6NeighborAdvertisement MulticastFilter = 1 << 0
	MulticastIPv6RouterAdvertisement   MulticastFilter = 1 << 1
	MulticastDHCPv6Relay               MulticastFilter = 1 << 2
	MulticastDHCPv6Clients             MulticastFilter = 1 << 3
	MulticastIPv6MLD                   MulticastFilter = 1 << 4
	MulticastIPv6NeighborSolicitation  MulticastFilter = 1 << 5
	MulticastLLDP                      MulticastFilter = 1 << 6
	MulticastMDNSv4                    MulticastFilter = 1 << 7
	MulticastMDNSv6                    MulticastFilter = 1 << 8
)

// EnableGlobalMulticastFilter forwards only the multicast packet types in
// Settings and those that match an enabled MAC filter (8.4.37).
type EnableGlobalMulticastFilter struct{ Settings MulticastFilter }

// Type returns [TypeEnableGlobalMulticast].
func (EnableGlobalMulticastFilter) Type() Type { return TypeEnableGlobalMulticast }

// AppendPayload appends the payload of the command.
func (c EnableGlobalMulticastFilter) AppendPayload(d []byte) []byte {
	return binary.BigEndian.AppendUint32(d, uint32(c.Settings))
}

// DisableGlobalMulticastFilter forwards all multicast packets (8.4.39).
type DisableGlobalMulticastFilter struct{}

// Type returns [TypeDisableGlobalMulticast].
func (DisableGlobalMulticastFilter) Type() Type { return TypeDisableGlobalMulticast }

// AppendPayload appends the payload of the command.
func (DisableGlobalMulticastFilter) AppendPayload(d []byte) []byte { return d }

// FlowControl is the mode of Set NC-SI Flow Control (Table 83).
type FlowControl uint8

// Flow control modes.
const (
	FlowControlOff           FlowControl = 0
	FlowControlNCToMC        FlowControl = 1
	FlowControlMCToNC        FlowControl = 2
	FlowControlBidirectional FlowControl = 3
)

// SetFlowControl configures IEEE 802.3 pause frames on the RBT interface
// (8.4.41). It is a package command.
type SetFlowControl struct{ Mode FlowControl }

// Type returns [TypeSetFlowControl].
func (SetFlowControl) Type() Type { return TypeSetFlowControl }

// AppendPayload appends the payload of the command.
func (c SetFlowControl) AppendPayload(d []byte) []byte { return append(d, 0, 0, 0, byte(c.Mode)) }

// GetVersionID asks for the NC-SI, firmware and PCI versions (8.4.43).
type GetVersionID struct{}

// Type returns [TypeGetVersionID].
func (GetVersionID) Type() Type { return TypeGetVersionID }

// AppendPayload appends the payload of the command.
func (GetVersionID) AppendPayload(d []byte) []byte { return d }

// GetCapabilities asks for the optional functions of the channel (8.4.45).
type GetCapabilities struct{}

// Type returns [TypeGetCapabilities].
func (GetCapabilities) Type() Type { return TypeGetCapabilities }

// AppendPayload appends the payload of the command.
func (GetCapabilities) AppendPayload(d []byte) []byte { return d }

// GetParameters asks for the settings in effect (8.4.47).
type GetParameters struct{}

// Type returns [TypeGetParameters].
func (GetParameters) Type() Type { return TypeGetParameters }

// AppendPayload appends the payload of the command.
func (GetParameters) AppendPayload(d []byte) []byte { return d }

// GetControllerStatistics asks for the Ethernet counters of the channel
// (8.4.49). The response data is returned as it is.
type GetControllerStatistics struct{}

// Type returns [TypeGetControllerStatistics].
func (GetControllerStatistics) Type() Type { return TypeGetControllerStatistics }

// AppendPayload appends the payload of the command.
func (GetControllerStatistics) AppendPayload(d []byte) []byte { return d }

// GetNCSIStatistics asks for the NC-SI control counters (8.4.51).
type GetNCSIStatistics struct{}

// Type returns [TypeGetNCSIStatistics].
func (GetNCSIStatistics) Type() Type { return TypeGetNCSIStatistics }

// AppendPayload appends the payload of the command.
func (GetNCSIStatistics) AppendPayload(d []byte) []byte { return d }

// GetPassthroughStatistics asks for the pass-through counters (8.4.53).
type GetPassthroughStatistics struct{}

// Type returns [TypeGetPassthroughStatistics].
func (GetPassthroughStatistics) Type() Type { return TypeGetPassthroughStatistics }

// AppendPayload appends the payload of the command.
func (GetPassthroughStatistics) AppendPayload(d []byte) []byte { return d }

// GetPackageStatus asks for the status of a package (8.4.55).
type GetPackageStatus struct{}

// Type returns [TypeGetPackageStatus].
func (GetPackageStatus) Type() Type { return TypeGetPackageStatus }

// AppendPayload appends the payload of the command.
func (GetPackageStatus) AppendPayload(d []byte) []byte { return d }

// OEM is an OEM command (8.4.118): the IANA enterprise number of the vendor
// and vendor data, which this package does not interpret.
type OEM struct {
	ManufacturerID uint32
	Data           []byte
}

// Type returns [TypeOEM].
func (OEM) Type() Type { return TypeOEM }

// AppendPayload appends the payload of the command.
func (c OEM) AppendPayload(d []byte) []byte {
	d = binary.BigEndian.AppendUint32(d, c.ManufacturerID)
	return append(d, c.Data...)
}

// Raw is a command of any type with a payload this package does not model.
type Raw struct {
	Typ     Type
	Payload []byte
}

// Type returns [c].
func (c Raw) Type() Type { return c.Typ }

// AppendPayload appends the payload of the command.
func (c Raw) AppendPayload(d []byte) []byte { return append(d, c.Payload...) }

func b2u(b bool) byte {
	if b {
		return 1
	}
	return 0
}
