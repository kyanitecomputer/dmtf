// SPDX-License-Identifier: Apache-2.0 OR MIT
// Copyright (c) The Kyanite Authors

package control

import (
	"encoding/binary"

	"src.kyanite.computer/dmtf/mctp"
)

// Request is a control request. Its data follows the control header.
type Request interface {
	// Command returns the request's command code.
	Command() Command

	// AppendData appends the request data, the bytes after the command
	// code, to d.
	AppendData(d []byte) []byte
}

// AppendRequest appends the body of request req with instance ID iid, the
// control header and the request data, to dst. It returns ErrInstanceID for
// an instance ID above MaxInstanceID and ErrTooLong if the body would exceed
// MaxMessage; dst is then returned unchanged.
func AppendRequest(dst []byte, iid uint8, req Request) ([]byte, error) {
	start := len(dst)
	dst, err := Header{Request: true, InstanceID: iid, Command: req.Command()}.Append(dst)
	if err != nil {
		return dst, err
	}
	dst = req.AppendData(dst)
	if len(dst)-start > MaxMessage {
		return dst[:start], ErrTooLong
	}
	return dst, nil
}

// SetOperation is the operation of a Set Endpoint ID request.
type SetOperation uint8

// Set Endpoint ID operations (DSP0236 Table 14).
const (
	// OpSetEID assigns the EID unless another bus already assigned one.
	OpSetEID SetOperation = 0

	// OpForceEID assigns the EID whichever bus assigned the present one.
	OpForceEID SetOperation = 1

	// OpResetEID restores the static EID. It is then treated as it was
	// before any assignment, not as assigned by any bus owner, so the next
	// OpSetEID is accepted from any bus. This is our reading of DSP0236
	// 13.4, which says so of the initial static EID. The Discovered flag is
	// left as it is, as Table 14 does not tie it to this operation.
	OpResetEID SetOperation = 2

	// OpSetDiscovered sets only the Discovered flag.
	OpSetDiscovered SetOperation = 3
)

// SetEndpointIDRequest assigns an EID to the endpoint that receives it.
type SetEndpointIDRequest struct {
	Operation SetOperation

	// EID is the EID to assign. The reset and discovered operations ignore
	// it.
	EID mctp.EID
}

// Command returns [SetEndpointID].
func (SetEndpointIDRequest) Command() Command { return SetEndpointID }

// AppendData appends the operation and the EID.
func (r SetEndpointIDRequest) AppendData(d []byte) []byte {
	return append(d, byte(r.Operation)&3, byte(r.EID))
}

// ParseSetEndpointIDRequest decodes Set Endpoint ID request data. It returns
// ErrInvalidField if the operation sets or forces an EID that is not unicast.
func ParseSetEndpointIDRequest(data []byte) (SetEndpointIDRequest, error) {
	if len(data) != 2 {
		return SetEndpointIDRequest{}, ErrLength
	}
	r := SetEndpointIDRequest{Operation: SetOperation(data[0] & 3), EID: mctp.EID(data[1])}
	if r.Operation <= OpForceEID && !r.EID.IsUnicast() {
		return r, ErrInvalidField
	}
	return r, nil
}

// GetEndpointIDRequest asks for an endpoint's EID and type.
type GetEndpointIDRequest struct{}

// Command returns [GetEndpointID].
func (GetEndpointIDRequest) Command() Command { return GetEndpointID }

// AppendData appends nothing: the request has no data.
func (GetEndpointIDRequest) AppendData(d []byte) []byte { return d }

// GetEndpointUUIDRequest asks for an endpoint's UUID.
type GetEndpointUUIDRequest struct{}

// Command returns [GetEndpointUUID].
func (GetEndpointUUIDRequest) Command() Command { return GetEndpointUUID }

// AppendData appends nothing: the request has no data.
func (GetEndpointUUIDRequest) AppendData(d []byte) []byte { return d }

// Message type numbers of Get MCTP Version Support requests that are not
// message types.
const (
	// VersionBase asks for the versions of the MCTP base specification.
	VersionBase = 0xFF

	// VersionControl asks for the versions of the control protocol; it is
	// also the control message type.
	VersionControl = 0x00
)

// GetVersionSupportRequest asks which versions of a specification an
// endpoint supports.
type GetVersionSupportRequest struct {
	// MessageType is a message type, VersionBase or VersionControl.
	MessageType uint8
}

// Command returns [GetVersionSupport].
func (GetVersionSupportRequest) Command() Command { return GetVersionSupport }

// AppendData appends the message type number.
func (r GetVersionSupportRequest) AppendData(d []byte) []byte { return append(d, r.MessageType) }

// ParseGetVersionSupportRequest decodes Get MCTP Version Support request
// data.
func ParseGetVersionSupportRequest(data []byte) (GetVersionSupportRequest, error) {
	if len(data) != 1 {
		return GetVersionSupportRequest{}, ErrLength
	}
	return GetVersionSupportRequest{MessageType: data[0]}, nil
}

// GetMessageTypeSupportRequest asks which message types an endpoint
// supports.
type GetMessageTypeSupportRequest struct{}

// Command returns [GetMessageTypeSupport].
func (GetMessageTypeSupportRequest) Command() Command { return GetMessageTypeSupport }

// AppendData appends nothing: the request has no data.
func (GetMessageTypeSupportRequest) AppendData(d []byte) []byte { return d }

// GetVendorDefinedMessageSupportRequest asks for one of an endpoint's vendor
// defined message capability sets.
type GetVendorDefinedMessageSupportRequest struct {
	// Selector is the index of the set, starting at 0.
	Selector uint8
}

// Command returns [GetVendorDefinedMessageSupport].
func (GetVendorDefinedMessageSupportRequest) Command() Command {
	return GetVendorDefinedMessageSupport
}

// AppendData appends the selector.
func (r GetVendorDefinedMessageSupportRequest) AppendData(d []byte) []byte {
	return append(d, r.Selector)
}

// ParseGetVendorDefinedMessageSupportRequest decodes Get Vendor Defined
// Message Support request data.
func ParseGetVendorDefinedMessageSupportRequest(data []byte) (GetVendorDefinedMessageSupportRequest, error) {
	if len(data) != 1 {
		return GetVendorDefinedMessageSupportRequest{}, ErrLength
	}
	return GetVendorDefinedMessageSupportRequest{Selector: data[0]}, nil
}

// ResolveEndpointIDRequest asks a bus owner for the physical address of an
// EID.
type ResolveEndpointIDRequest struct {
	Target mctp.EID
}

// Command returns [ResolveEndpointID].
func (ResolveEndpointIDRequest) Command() Command { return ResolveEndpointID }

// AppendData appends the target EID.
func (r ResolveEndpointIDRequest) AppendData(d []byte) []byte { return append(d, byte(r.Target)) }

// ParseResolveEndpointIDRequest decodes Resolve Endpoint ID request data.
func ParseResolveEndpointIDRequest(data []byte) (ResolveEndpointIDRequest, error) {
	if len(data) != 1 {
		return ResolveEndpointIDRequest{}, ErrLength
	}
	return ResolveEndpointIDRequest{Target: mctp.EID(data[0])}, nil
}

// PrepareForEndpointDiscoveryRequest has endpoints clear their Discovered
// flag. A bus owner usually broadcasts it.
type PrepareForEndpointDiscoveryRequest struct{}

// Command returns [PrepareForEndpointDiscovery].
func (PrepareForEndpointDiscoveryRequest) Command() Command { return PrepareForEndpointDiscovery }

// AppendData appends nothing: the request has no data.
func (PrepareForEndpointDiscoveryRequest) AppendData(d []byte) []byte { return d }

// EndpointDiscoveryRequest asks endpoints whose Discovered flag is clear to
// answer. A bus owner usually broadcasts it.
type EndpointDiscoveryRequest struct{}

// Command returns [EndpointDiscovery].
func (EndpointDiscoveryRequest) Command() Command { return EndpointDiscovery }

// AppendData appends nothing: the request has no data.
func (EndpointDiscoveryRequest) AppendData(d []byte) []byte { return d }

// DiscoveryNotifyRequest tells the bus owner that the sending endpoint came
// online and may need an EID.
type DiscoveryNotifyRequest struct{}

// Command returns [DiscoveryNotify].
func (DiscoveryNotifyRequest) Command() Command { return DiscoveryNotify }

// AppendData appends nothing: the request has no data.
func (DiscoveryNotifyRequest) AppendData(d []byte) []byte { return d }

// GetNetworkIDRequest asks for the UUID of the MCTP network.
type GetNetworkIDRequest struct{}

// Command returns [GetNetworkID].
func (GetNetworkIDRequest) Command() Command { return GetNetworkID }

// AppendData appends nothing: the request has no data.
func (GetNetworkIDRequest) AppendData(d []byte) []byte { return d }

// QueryEndpointAdvancedCapabilitiesRequest asks how many messages an
// endpoint assembles at once and its largest transmission unit.
type QueryEndpointAdvancedCapabilitiesRequest struct{}

// Command returns [QueryEndpointAdvancedCapabilities].
func (QueryEndpointAdvancedCapabilitiesRequest) Command() Command {
	return QueryEndpointAdvancedCapabilities
}

// AppendData appends nothing: the request has no data.
func (QueryEndpointAdvancedCapabilitiesRequest) AppendData(d []byte) []byte { return d }

// Response is a decoded control response. Its data is valid only when Code is
// [CodeSuccess]: responders return no data with an error code unless the
// command says otherwise (DSP0236 13.3).
type Response struct {
	Header
	Code CompletionCode

	// Data is the response data after the completion code. It aliases the
	// message body.
	Data []byte
}

// ParseResponse decodes a control response body. It returns ErrNotResponse
// for a request or datagram and ErrShort if the body ends before the
// completion code.
func ParseResponse(b []byte) (Response, error) {
	h, err := ParseHeader(b)
	if err != nil {
		return Response{}, err
	}
	if h.Request || h.Datagram {
		return Response{}, ErrNotResponse
	}
	if len(b) < HeaderSize+1 {
		return Response{}, ErrShort
	}
	return Response{Header: h, Code: CompletionCode(b[HeaderSize]), Data: b[HeaderSize+1:]}, nil
}

// Err returns nil for a successful response and a *CompletionError
// otherwise.
func (r Response) Err() error {
	if r.Code == CodeSuccess {
		return nil
	}
	return &CompletionError{Command: r.Command, Code: r.Code}
}

// AppendResponse appends the header of the response to req and code to dst.
// The caller appends the response data, if any.
func AppendResponse(dst []byte, req Header, code CompletionCode) ([]byte, error) {
	dst, err := Header{InstanceID: req.InstanceID, Command: req.Command}.Append(dst)
	if err != nil {
		return dst, err
	}
	return append(dst, byte(code)), nil
}

// AssignmentStatus reports whether a Set Endpoint ID request was accepted.
type AssignmentStatus uint8

// EID assignment statuses (DSP0236 Table 14).
const (
	AssignmentAccepted AssignmentStatus = 0

	// AssignmentRejected means another bus owner assigned the present EID
	// and the request did not force a change.
	AssignmentRejected AssignmentStatus = 1

	// AssignmentStatic means the endpoint uses a static EID it cannot
	// change.
	AssignmentStatic AssignmentStatus = 2
)

// PoolStatus reports an endpoint's use of an EID pool.
type PoolStatus uint8

// EID pool statuses (DSP0236 Table 14).
const (
	PoolNone      PoolStatus = 0
	PoolRequired  PoolStatus = 1
	PoolAllocated PoolStatus = 2
)

// EIDAssignment is the data of a Set Endpoint ID response.
type EIDAssignment struct {
	Status AssignmentStatus
	Pool   PoolStatus

	// EID is the EID that was assigned or, if the request was rejected,
	// the present one.
	EID mctp.EID

	// PoolSize is the size of the endpoint's dynamic EID pool, 0 for none.
	PoolSize uint8
}

// AppendData appends the response data after the completion code.
func (a EIDAssignment) AppendData(d []byte) []byte {
	return append(d, byte(a.Status&3)<<4|byte(a.Pool&3), byte(a.EID), a.PoolSize)
}

// ParseEIDAssignment decodes the data of a successful Set Endpoint ID
// response.
func ParseEIDAssignment(data []byte) (EIDAssignment, error) {
	if len(data) != 3 {
		return EIDAssignment{}, ErrLength
	}
	return EIDAssignment{
		Status:   AssignmentStatus(data[0] >> 4 & 3),
		Pool:     PoolStatus(data[0] & 3),
		EID:      mctp.EID(data[1]),
		PoolSize: data[2],
	}, nil
}

// EndpointType is the kind of endpoint Get Endpoint ID reports.
type EndpointType uint8

// Endpoint types (DSP0236 Table 15).
const (
	SimpleEndpoint EndpointType = 0
	BusOwner       EndpointType = 1
)

// EIDType reports an endpoint's use of a static EID.
type EIDType uint8

// EID types (DSP0236 Table 15).
const (
	// DynamicEID means the endpoint only has EIDs assigned to it.
	DynamicEID EIDType = 0

	// StaticEID means the endpoint was configured with a static EID, which
	// the present one may or may not match.
	StaticEID EIDType = 1

	// StaticEIDCurrent means the present EID is the static one.
	StaticEIDCurrent EIDType = 2

	// StaticEIDChanged means the present EID differs from the static one.
	StaticEIDChanged EIDType = 3
)

// EndpointInfo is the data of a Get Endpoint ID response.
type EndpointInfo struct {
	// EID is the present EID, null if none has been assigned.
	EID    mctp.EID
	Type   EndpointType
	IDType EIDType

	// Medium is defined by the transport binding; DSP0237 uses bit 0 for
	// fairness arbitration support.
	Medium uint8
}

// AppendData appends the response data after the completion code.
func (e EndpointInfo) AppendData(d []byte) []byte {
	return append(d, byte(e.EID), byte(e.Type&3)<<4|byte(e.IDType&3), e.Medium)
}

// ParseEndpointInfo decodes the data of a successful Get Endpoint ID
// response.
func ParseEndpointInfo(data []byte) (EndpointInfo, error) {
	if len(data) != 3 {
		return EndpointInfo{}, ErrLength
	}
	return EndpointInfo{
		EID:    mctp.EID(data[0]),
		Type:   EndpointType(data[1] >> 4 & 3),
		IDType: EIDType(data[1] & 3),
		Medium: data[2],
	}, nil
}

// ParseUUID decodes the data of a successful Get Endpoint UUID or Get
// Network ID response.
func ParseUUID(data []byte) (UUID, error) {
	var u UUID
	if len(data) != len(u) {
		return u, ErrLength
	}
	copy(u[:], data)
	return u, nil
}

// VersionSupport is the data of a Get MCTP Version Support response.
type VersionSupport struct {
	N        int
	Versions [MaxVersions]Version
}

// List returns the versions, oldest first.
func (v *VersionSupport) List() []Version { return v.Versions[:v.N] }

// AppendData appends the response data after the completion code.
func (v *VersionSupport) AppendData(d []byte) []byte {
	d = append(d, byte(v.N))
	for _, x := range v.List() {
		d = binary.BigEndian.AppendUint32(d, uint32(x))
	}
	return d
}

// ParseVersionSupport decodes the data of a successful Get MCTP Version
// Support response. It returns ErrTooLong for more than MaxVersions entries.
func ParseVersionSupport(data []byte) (VersionSupport, error) {
	var v VersionSupport
	if len(data) < 1 {
		return v, ErrShort
	}
	n := int(data[0])
	if len(data) != 1+4*n {
		return v, ErrLength
	}
	if n > MaxVersions {
		return v, ErrTooLong
	}
	v.N = n
	for i := range n {
		v.Versions[i] = Version(binary.BigEndian.Uint32(data[1+4*i:]))
	}
	return v, nil
}

// MessageTypes is the data of a Get Message Type Support response.
type MessageTypes struct {
	N     int
	Types [MaxMessageTypes]mctp.MessageType
}

// List returns the message types, which exclude the control message type.
func (m *MessageTypes) List() []mctp.MessageType { return m.Types[:m.N] }

// AppendData appends the response data after the completion code.
func (m *MessageTypes) AppendData(d []byte) []byte {
	d = append(d, byte(m.N))
	for _, t := range m.List() {
		d = append(d, byte(t))
	}
	return d
}

// ParseMessageTypes decodes the data of a successful Get Message Type
// Support response.
func ParseMessageTypes(data []byte) (MessageTypes, error) {
	var m MessageTypes
	if len(data) < 1 {
		return m, ErrShort
	}
	n := int(data[0])
	if len(data) != 1+n {
		return m, ErrLength
	}
	if n > MaxMessageTypes {
		return m, ErrTooLong
	}
	m.N = n
	for i, t := range data[1:] {
		m.Types[i] = mctp.MessageType(t)
	}
	return m, nil
}

// VendorIDFormat is the format of a vendor ID (DSP0236 Table 21).
type VendorIDFormat uint8

// Vendor ID formats.
const (
	// VendorPCI is a 16-bit PCI vendor ID.
	VendorPCI VendorIDFormat = 0x00

	// VendorIANA is a 32-bit IANA enterprise number.
	VendorIANA VendorIDFormat = 0x01
)

// NoMoreSets is the next selector of the last vendor defined message
// capability set.
const NoMoreSets = 0xFF

// VendorSet is one vendor defined message capability set: the data of a Get
// Vendor Defined Message Support response.
type VendorSet struct {
	// Next is the selector of the next set, or NoMoreSets.
	Next uint8

	Format VendorIDFormat

	// VendorID is the PCI vendor ID or IANA enterprise number.
	VendorID uint32

	// Value identifies the command set or its version under the vendor.
	Value uint16
}

// AppendData appends the response data after the completion code. It returns
// ErrInvalidField for an unknown format or a PCI vendor ID above 0xFFFF.
func (v VendorSet) AppendData(d []byte) ([]byte, error) {
	d = append(d, v.Next, byte(v.Format))
	switch v.Format {
	case VendorPCI:
		if v.VendorID > 0xFFFF {
			return d[:len(d)-2], ErrInvalidField
		}
		d = binary.BigEndian.AppendUint16(d, uint16(v.VendorID))
	case VendorIANA:
		d = binary.BigEndian.AppendUint32(d, v.VendorID)
	default:
		return d[:len(d)-2], ErrInvalidField
	}
	return binary.BigEndian.AppendUint16(d, v.Value), nil
}

// ParseVendorSet decodes the data of a successful Get Vendor Defined Message
// Support response. It returns ErrInvalidField for an unknown vendor ID
// format.
func ParseVendorSet(data []byte) (VendorSet, error) {
	if len(data) < 2 {
		return VendorSet{}, ErrShort
	}
	v := VendorSet{Next: data[0], Format: VendorIDFormat(data[1])}
	var idLen int
	switch v.Format {
	case VendorPCI:
		idLen = 2
	case VendorIANA:
		idLen = 4
	default:
		return v, ErrInvalidField
	}
	if len(data) != 2+idLen+2 {
		return v, ErrLength
	}
	if idLen == 2 {
		v.VendorID = uint32(binary.BigEndian.Uint16(data[2:]))
	} else {
		v.VendorID = binary.BigEndian.Uint32(data[2:])
	}
	v.Value = binary.BigEndian.Uint16(data[2+idLen:])
	return v, nil
}

// Resolution is the data of a Resolve Endpoint ID response.
type Resolution struct {
	// Bridge is the EID of the bridge that reaches the target, or the
	// target itself if it is on the bus the request came over.
	Bridge mctp.EID

	// Addr is the physical address to send to, in the format of the
	// transport binding (one byte, the address shifted left by one, for
	// SMBus). ParseResolution returns it aliasing the response.
	Addr []byte
}

// AppendData appends the response data after the completion code.
func (r Resolution) AppendData(d []byte) []byte {
	return append(append(d, byte(r.Bridge)), r.Addr...)
}

// ParseResolution decodes the data of a successful Resolve Endpoint ID
// response.
func ParseResolution(data []byte) (Resolution, error) {
	if len(data) < 1 {
		return Resolution{}, ErrShort
	}
	return Resolution{Bridge: mctp.EID(data[0]), Addr: data[1:]}, nil
}

// AdvancedCapabilities is the data of a Query Endpoint Advanced Capabilities
// response.
type AdvancedCapabilities struct {
	// Assemblies is how many messages the endpoint assembles at once, at
	// least 1.
	Assemblies uint8

	// MaxUnit is the largest transmission unit the endpoint receives, at
	// least the baseline.
	MaxUnit uint16
}

// AppendData appends the response data after the completion code.
func (a AdvancedCapabilities) AppendData(d []byte) []byte {
	return binary.BigEndian.AppendUint16(append(d, a.Assemblies), a.MaxUnit)
}

// ParseAdvancedCapabilities decodes the data of a successful Query Endpoint
// Advanced Capabilities response.
func ParseAdvancedCapabilities(data []byte) (AdvancedCapabilities, error) {
	if len(data) != 3 {
		return AdvancedCapabilities{}, ErrLength
	}
	return AdvancedCapabilities{Assemblies: data[0], MaxUnit: binary.BigEndian.Uint16(data[1:])}, nil
}
