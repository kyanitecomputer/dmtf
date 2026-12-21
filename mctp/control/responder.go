// SPDX-License-Identifier: Apache-2.0 OR MIT
// Copyright (c) The Kyanite Authors

package control

import (
	"errors"

	"src.kyanite.computer/dmtf/mctp"
)

// TypeSupport is a message type an endpoint supports, other than control,
// and the versions of its specification that Get MCTP Version Support
// reports for it, oldest first.
type TypeSupport struct {
	Type     mctp.MessageType
	Versions []Version
}

// ResponderConfig configures a [Responder].
type ResponderConfig struct {
	// Types lists the message types the endpoint supports besides control,
	// each with at least one version. The base specification and control
	// protocol versions are those of DSP0236 1.4.0 and are not listed.
	Types []TypeSupport

	// EndpointType is reported by Get Endpoint ID.
	EndpointType EndpointType

	// StaticEID is the endpoint's static EID, or null if it only takes
	// assigned ones. With a static EID, Set Endpoint ID can reset to it.
	StaticEID mctp.EID

	// Medium returns the medium-specific byte of Get Endpoint ID for the
	// link a request came over; see the transport binding. Nil reports 0.
	Medium func(mctp.LinkAddr) uint8

	// UUID is returned by Get Endpoint UUID. If nil, the command is
	// unsupported; DSP0236 requires it of add-in and hot-plug devices and
	// of endpoints on more than one bus.
	UUID *UUID

	// NetworkID is returned by Get Network ID. If nil, the command is
	// unsupported.
	NetworkID *UUID

	// VendorSets are the vendor defined message capability sets, in
	// selector order. Their Next fields are ignored. If empty, Get Vendor
	// Defined Message Support is unsupported.
	VendorSets []VendorSet

	// Resolve answers Resolve Endpoint ID on a bus owner: the bridge EID
	// and physical address for target, for a request that came over from.
	// ok false answers ERROR_INVALID_DATA. If nil, the command is
	// unsupported, as for simple endpoints.
	Resolve func(target mctp.EID, from mctp.LinkAddr) (r Resolution, ok bool)

	// Discovery enables the Discovered flag and the endpoint discovery
	// commands (DSP0236 13.14, 13.15), for transport bindings that use them
	// such as USB (DSP0283) and PCIe VDM. The flag starts undiscovered.
	Discovery bool

	// DiscoveryNotify is called when a bus owner receives Discovery Notify
	// from an endpoint that came online at link from with EID src (null if
	// it has none). If nil, the command is unsupported.
	DiscoveryNotify func(from mctp.LinkAddr, src mctp.EID)

	// Assemblies and MaxUnit are reported by Query Endpoint Advanced
	// Capabilities: how many messages the endpoint assembles at once and
	// its largest transmission unit. They default to 1 and the baseline.
	// Set Assemblies to what one neighbour can use, the MaxPerLink of the
	// endpoint's [mctp.ReassemblerConfig], not to its number of buffers,
	// since one neighbour cannot assemble more messages at once than that.
	Assemblies int
	MaxUnit    int
}

// ErrNotRequest is returned by Responder.Handle for a response, which the
// requester that is waiting for it should get instead.
var ErrNotRequest = errors.New("control: not a request")

// Responder answers control requests to an [mctp.Endpoint], following
// DSP0236 13: it reports the endpoint's EID, UUID and supported message
// types, and changes its EID on Set Endpoint ID, accepting a new EID only
// from the bus that assigned the present one unless forced. A bus is a port;
// two bus owners on one port are not told apart. Reset EID, like the static
// EID the endpoint starts with, leaves no bus as the assigning one.
//
// A Responder handles one request at a time and is not safe for concurrent
// use; it may share the goroutine of the endpoint it serves.
type Responder struct {
	cfg ResponderConfig

	assigned   bool
	owner      mctp.EID
	ownerLink  mctp.LinkAddr
	discovered bool

	buf [MaxMessage]byte
}

// Init configures r and forgets any assignment. It returns ErrInvalidField
// for a configuration that cannot be reported.
func (r *Responder) Init(c ResponderConfig) error {
	if c.Assemblies == 0 {
		c.Assemblies = 1
	}
	if c.MaxUnit == 0 {
		c.MaxUnit = mctp.BaselineTransmissionUnit
	}
	if err := c.validate(); err != nil {
		return err
	}
	*r = Responder{cfg: c}
	return nil
}

func (c *ResponderConfig) validate() error {
	if len(c.Types) > MaxMessageTypes || c.EndpointType > BusOwner ||
		!(c.StaticEID.IsNull() || c.StaticEID.IsUnicast()) ||
		c.Assemblies < 1 || c.Assemblies > 0xFF ||
		c.MaxUnit < mctp.BaselineTransmissionUnit || c.MaxUnit > 0xFFFF ||
		len(c.VendorSets) > NoMoreSets {
		return ErrInvalidField
	}
	for i, t := range c.Types {
		if t.Type == mctp.TypeControl || t.Type > mctp.MaxMessageType ||
			len(t.Versions) == 0 || len(t.Versions) > MaxVersions {
			return ErrInvalidField
		}
		for _, u := range c.Types[:i] {
			if u.Type == t.Type {
				return ErrInvalidField
			}
		}
	}
	for _, v := range c.VendorSets {
		if _, err := v.AppendData(nil); err != nil {
			return err
		}
	}
	return nil
}

// Discovered reports the Discovered flag. It is false unless the
// configuration enables discovery.
func (r *Responder) Discovered() bool { return r.discovered }

// Undiscover clears the Discovered flag, as DSP0236 13.14 requires when the
// endpoint's physical address changes or it needs a new EID, for example
// after a USB reset; the bus owner then finds it with Endpoint Discovery.
func (r *Responder) Undiscover() { r.discovered = false }

// BusOwner returns the EID and link of the bus owner that assigned the
// endpoint's present EID, and false if none has.
func (r *Responder) BusOwner() (mctp.EID, mctp.LinkAddr, bool) {
	return r.owner, r.ownerLink, r.assigned
}

// Handle answers the control request req, received by ep, and returns the
// response as a Fragmenter to send through req.Link. The response body
// lives in r and is valid until the next call to Handle.
//
// Messages that DSP0236 12.7 says to discard return false: responses
// (ErrNotRequest), datagrams (nil; a Discovery Notify datagram is acted on
// first), and messages with the wrong type or flags (ErrNotControl,
// ErrFlags, ErrShort). So does Endpoint Discovery once the Discovered flag is
// set (nil), as 13.15 requires. Unsupported commands are answered with
// ERROR_UNSUPPORTED_CMD.
//
// A Set Endpoint ID that replaces an EID is answered from the EID the
// request was sent to, as DSP0236 13.4 requires, and a first assignment from
// the new EID, as in DSP0283 Figure 12. The new EID is set on ep before
// Handle returns.
func (r *Responder) Handle(ep *mctp.Endpoint, req mctp.Message) (mctp.Fragmenter, bool, error) {
	if req.Type != mctp.TypeControl || req.IC {
		return mctp.Fragmenter{}, false, ErrNotControl
	}
	h, err := ParseHeader(req.Body)
	switch {
	case err != nil:
		return mctp.Fragmenter{}, false, err
	case !h.Request && !req.TagOwner && !h.Datagram:
		return mctp.Fragmenter{}, false, ErrNotRequest
	case !h.Request || !req.TagOwner:
		return mctp.Fragmenter{}, false, ErrFlags
	case h.Datagram:
		// Discovery Notify may be a datagram (DSP0236 13.16); Endpoint
		// Discovery may too (13.15) but without a response does nothing.
		if h.Command == DiscoveryNotify {
			r.discovery(req, h.Command, req.Body[HeaderSize:])
		}
		return mctp.Fragmenter{}, false, nil
	}
	if h.Command == EndpointDiscovery && r.cfg.Discovery && r.discovered {
		return mctp.Fragmenter{}, false, nil
	}

	data := req.Body[HeaderSize:]
	b, _ := AppendResponse(r.buf[:0], h, CodeSuccess)
	var code CompletionCode
	eid := ep.EID()
	assigned, reset, discover := false, false, false
	switch h.Command {
	case SetEndpointID:
		var a EIDAssignment
		var op SetOperation
		a, op, code = r.setEID(ep, req, data)
		if code == CodeSuccess {
			b = a.AppendData(b)
			eid = a.EID
			assigned = a.Status == AssignmentAccepted && op != OpResetEID && op != OpSetDiscovered
			reset = op == OpResetEID
			discover = op == OpSetDiscovered
		}
	case GetEndpointID:
		code = noData(data)
		if code == CodeSuccess {
			b = r.endpointInfo(ep, req.Link).AppendData(b)
		}
	case GetEndpointUUID:
		b, code = r.uuid(b, data, r.cfg.UUID)
	case GetNetworkID:
		b, code = r.uuid(b, data, r.cfg.NetworkID)
	case GetVersionSupport:
		b, code = r.versions(b, data)
	case GetMessageTypeSupport:
		code = noData(data)
		if code == CodeSuccess {
			b = append(b, byte(len(r.cfg.Types)))
			for _, t := range r.cfg.Types {
				b = append(b, byte(t.Type))
			}
		}
	case GetVendorDefinedMessageSupport:
		b, code = r.vendorSet(b, data)
	case ResolveEndpointID:
		b, code = r.resolve(b, data, req.Link)
	case PrepareForEndpointDiscovery, EndpointDiscovery, DiscoveryNotify:
		code = r.discovery(req, h.Command, data)
	case QueryEndpointAdvancedCapabilities:
		code = noData(data)
		if code == CodeSuccess {
			b = AdvancedCapabilities{Assemblies: uint8(r.cfg.Assemblies), MaxUnit: uint16(r.cfg.MaxUnit)}.AppendData(b)
		}
	default:
		code = CodeUnsupportedCommand
	}
	if code != CodeSuccess {
		b = b[:HeaderSize+1]
	}
	b[HeaderSize] = byte(code)
	from := ep.EID()
	switch {
	case h.Command == PrepareForEndpointDiscovery || h.Command == EndpointDiscovery:
		// Undiscovered endpoints answer by physical address (13.14;
		// DSP0283 Figure 12).
		from = mctp.EIDNull
	case h.Command != SetEndpointID:
	case from.IsNull():
		// A first assignment is answered from the new EID (DSP0283
		// Figure 12); 13.4 only covers replacing an EID.
		from = eid
	case !req.Destination.IsBroadcast():
		from = req.Destination
	}
	f, ok, err := r.reply(ep, req, b, from, eid)
	switch {
	case ok && assigned:
		r.assigned, r.owner, r.ownerLink = true, req.Source, req.Link
	case ok && reset:
		r.assigned, r.owner, r.ownerLink = false, mctp.EIDNull, mctp.LinkAddr{}
	}
	if ok && (assigned || discover) {
		r.discovered = r.cfg.Discovery
	}
	return f, ok, err
}

// discovery applies Prepare for Endpoint Discovery, Endpoint Discovery and
// Discovery Notify, and returns the completion code to answer with.
func (r *Responder) discovery(req mctp.Message, cmd Command, data []byte) CompletionCode {
	switch {
	case cmd == DiscoveryNotify && r.cfg.DiscoveryNotify == nil,
		cmd != DiscoveryNotify && !r.cfg.Discovery:
		return CodeUnsupportedCommand
	case len(data) != 0:
		return CodeInvalidLength
	}
	switch cmd {
	case PrepareForEndpointDiscovery:
		r.discovered = false
	case DiscoveryNotify:
		r.cfg.DiscoveryNotify(req.Link, req.Source)
	}
	return CodeSuccess
}

// reply sends body from EID from and then leaves ep with EID eid, or with
// its present EID if the reply cannot be built.
func (r *Responder) reply(ep *mctp.Endpoint, req mctp.Message, body []byte, from, eid mctp.EID) (mctp.Fragmenter, bool, error) {
	present := ep.EID()
	if err := ep.SetEID(from); err != nil {
		return mctp.Fragmenter{}, false, err
	}
	f, err := ep.Reply(req, false, body, mctp.BaselineTransmissionUnit)
	if err != nil {
		eid = present
	}
	_ = ep.SetEID(eid) // the present EID or a unicast one, both accepted
	return f, err == nil, err
}

func noData(data []byte) CompletionCode {
	if len(data) != 0 {
		return CodeInvalidLength
	}
	return CodeSuccess
}

// setEID decides on a Set Endpoint ID request and returns the assignment to
// report. Handle changes the EID and records the bus owner once the response
// is built.
func (r *Responder) setEID(ep *mctp.Endpoint, req mctp.Message, data []byte) (EIDAssignment, SetOperation, CompletionCode) {
	s, err := ParseSetEndpointIDRequest(data)
	switch {
	case errors.Is(err, ErrLength):
		return EIDAssignment{}, 0, CodeInvalidLength
	case err != nil:
		return EIDAssignment{}, 0, CodeInvalidData
	}
	a := EIDAssignment{EID: ep.EID()}
	switch s.Operation {
	case OpSetEID, OpForceEID:
		if s.Operation == OpSetEID && r.assigned && req.Link.Port != r.ownerLink.Port {
			a.Status = AssignmentRejected
			return a, s.Operation, CodeSuccess
		}
		a.EID = s.EID
	case OpResetEID:
		if r.cfg.StaticEID.IsNull() {
			return a, s.Operation, CodeInvalidData
		}
		a.EID = r.cfg.StaticEID
	default:
		if !r.cfg.Discovery {
			return a, s.Operation, CodeInvalidData
		}
	}
	return a, s.Operation, CodeSuccess
}

func (r *Responder) endpointInfo(ep *mctp.Endpoint, link mctp.LinkAddr) EndpointInfo {
	e := EndpointInfo{EID: ep.EID(), Type: r.cfg.EndpointType}
	switch {
	case r.cfg.StaticEID.IsNull():
		e.IDType = DynamicEID
	case e.EID == r.cfg.StaticEID:
		e.IDType = StaticEIDCurrent
	default:
		e.IDType = StaticEIDChanged
	}
	if r.cfg.Medium != nil {
		e.Medium = r.cfg.Medium(link)
	}
	return e
}

func (r *Responder) uuid(b, data []byte, u *UUID) ([]byte, CompletionCode) {
	if u == nil {
		return b, CodeUnsupportedCommand
	}
	if code := noData(data); code != CodeSuccess {
		return b, code
	}
	return append(b, u[:]...), CodeSuccess
}

func (r *Responder) versions(b, data []byte) ([]byte, CompletionCode) {
	q, err := ParseGetVersionSupportRequest(data)
	if err != nil {
		return b, CodeInvalidLength
	}
	var list []Version
	switch q.MessageType {
	case VersionBase, VersionControl:
		list = baseVersions[:]
	default:
		for _, t := range r.cfg.Types {
			if byte(t.Type) == q.MessageType {
				list = t.Versions
			}
		}
	}
	if list == nil {
		return b, CodeMessageTypeNotSupported
	}
	var v VersionSupport
	v.N = copy(v.Versions[:], list)
	return v.AppendData(b), CodeSuccess
}

func (r *Responder) vendorSet(b, data []byte) ([]byte, CompletionCode) {
	if len(r.cfg.VendorSets) == 0 {
		return b, CodeUnsupportedCommand
	}
	q, err := ParseGetVendorDefinedMessageSupportRequest(data)
	if err != nil {
		return b, CodeInvalidLength
	}
	i := int(q.Selector)
	if i >= len(r.cfg.VendorSets) {
		return b, CodeInvalidData
	}
	v := r.cfg.VendorSets[i]
	v.Next = NoMoreSets
	if i+1 < len(r.cfg.VendorSets) {
		v.Next = uint8(i + 1)
	}
	b, _ = v.AppendData(b) // validated by Init
	return b, CodeSuccess
}

func (r *Responder) resolve(b, data []byte, from mctp.LinkAddr) ([]byte, CompletionCode) {
	if r.cfg.Resolve == nil {
		return b, CodeUnsupportedCommand
	}
	q, err := ParseResolveEndpointIDRequest(data)
	if err != nil {
		return b, CodeInvalidLength
	}
	res, ok := r.cfg.Resolve(q.Target, from)
	if !ok || len(res.Addr) > MaxMessage-HeaderSize-2 {
		return b, CodeInvalidData
	}
	return res.AppendData(b), CodeSuccess
}
