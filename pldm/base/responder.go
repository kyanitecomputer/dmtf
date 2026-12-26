// SPDX-License-Identifier: Apache-2.0 OR MIT
// Copyright (c) The Kyanite Authors

package base

import (
	"errors"

	"src.kyanite.computer/dmtf/pldm"
)

// ErrConfig is returned by Responder.Init for an invalid configuration.
var ErrConfig = errors.New("pldm/base: invalid configuration")

// TypeSupport describes a PLDM type that a terminus supports.
type TypeSupport struct {
	Type     pldm.Type
	Version  pldm.Version
	Commands CommandSet
}

// ResponderConfig configures a [Responder].
type ResponderConfig struct {
	// TID is the terminus ID until a SetTID command changes it.
	TID TID

	// FixedTID turns the optional SetTID command off, so that a peer that is
	// not trusted cannot change the TID.
	FixedTID bool

	// Types lists the supported PLDM types other than [pldm.TypeBase], each
	// once. A type has a single version, because a terminus with several has
	// to support SelectPLDMVersion.
	Types []TypeSupport
}

// Responder answers the discovery commands of a terminus. It is the
// [pldm.Handler] for [pldm.TypeBase]. The responses need a
// [pldm.ResponderConfig] with a MaxResponse of at least [pldm.HeaderSize] plus
// [GetPLDMCommandsResponseSize].
type Responder struct {
	tid      TID
	fixedTID bool
	types    []TypeSupport
}

var _ pldm.Handler = (*Responder)(nil)

// Init configures r. It returns ErrConfig if the TID is [TIDReserved] or the
// list of types is not as documented.
func (r *Responder) Init(c ResponderConfig) error {
	if c.TID == TIDReserved {
		return ErrConfig
	}
	for i, t := range c.Types {
		if t.Type == pldm.TypeBase || t.Type > pldm.MaxType {
			return ErrConfig
		}
		for _, other := range c.Types[:i] {
			if other.Type == t.Type {
				return ErrConfig
			}
		}
	}
	*r = Responder{tid: c.TID, fixedTID: c.FixedTID, types: c.Types}
	return nil
}

// TID returns the present terminus ID.
func (r *Responder) TID() TID { return r.tid }

// HandlePLDM answers one request. It implements [pldm.Handler].
func (r *Responder) HandlePLDM(_ pldm.Peer, req pldm.Message, payload []byte) int {
	if req.Datagram() {
		return 0 // no discovery command is a notification
	}
	var n int
	var err error
	b := req.Payload()
	cmd := req.Command()
	if cmd == CmdSetTID && r.fixedTID {
		payload[0] = byte(pldm.ErrorUnsupportedCommand)
		return completionCodeSize
	}
	switch cmd {
	case CmdSetTID:
		payload[0] = byte(r.setTID(b))
		return completionCodeSize
	case CmdGetTID:
		n, err = GetTIDResponse{CompletionCode: noData(b), TID: r.tid}.Encode(payload)
	case CmdGetPLDMVersion:
		n, err = r.version(b, payload)
	case CmdGetPLDMTypes:
		resp := GetPLDMTypesResponse{CompletionCode: noData(b)}
		resp.Types.Add(pldm.TypeBase)
		for _, t := range r.types {
			resp.Types.Add(t.Type)
		}
		n, err = resp.Encode(payload)
	case CmdGetPLDMCommands:
		resp := r.commands(b)
		n, err = resp.Encode(payload)
	default:
		payload[0] = byte(pldm.ErrorUnsupportedCommand)
		return completionCodeSize
	}
	if err != nil {
		payload[0] = byte(pldm.Error)
		return completionCodeSize
	}
	return n
}

func noData(b []byte) pldm.CompletionCode {
	if len(b) != 0 {
		return pldm.ErrorInvalidLength
	}
	return pldm.Success
}

func (r *Responder) setTID(b []byte) pldm.CompletionCode {
	req, err := ParseSetTIDRequest(b)
	if err != nil {
		return pldm.ErrorInvalidLength
	}
	if req.TID == TIDUnassigned || req.TID == TIDReserved {
		return pldm.ErrorInvalidData
	}
	r.tid = req.TID
	return pldm.Success
}

// support returns what the terminus supports of type t.
func (r *Responder) support(t pldm.Type) (TypeSupport, bool) {
	if t == pldm.TypeBase {
		s := TypeSupport{Type: t, Version: Version}
		first := uint8(CmdSetTID)
		if r.fixedTID {
			first = CmdGetTID
		}
		for cmd := first; cmd <= CmdGetPLDMCommands; cmd++ {
			s.Commands.Add(cmd)
		}
		return s, true
	}
	for _, s := range r.types {
		if s.Type == t {
			return s, true
		}
	}
	return TypeSupport{}, false
}

// version answers GetPLDMVersion. A single version always fits one part, so
// there is no next part to ask for.
func (r *Responder) version(b, payload []byte) (int, error) {
	req, err := ParseGetPLDMVersionRequest(b)
	s, ok := r.support(req.Type)
	resp := GetPLDMVersionResponse{Flag: StartAndEnd}
	switch {
	case err != nil:
		resp.CompletionCode = pldm.ErrorInvalidLength
	case req.Operation > GetFirstPart:
		resp.CompletionCode = InvalidTransferOperationFlag
	case !ok:
		resp.CompletionCode = InvalidPLDMType
	case req.Operation == GetNextPart:
		resp.CompletionCode = InvalidDataTransferHandle
	default:
		// The data goes straight to its place in payload: a local array
		// would move to the heap.
		if len(payload) < GetPLDMVersionResponseHeaderSize {
			return 0, pldm.ErrShortBuffer
		}
		data := payload[GetPLDMVersionResponseHeaderSize:]
		n, err := EncodeVersionData(data, s.Version)
		if err != nil {
			return 0, err
		}
		resp.Data = data[:n]
	}
	return resp.Encode(payload)
}

func (r *Responder) commands(b []byte) GetPLDMCommandsResponse {
	req, err := ParseGetPLDMCommandsRequest(b)
	if err != nil {
		return GetPLDMCommandsResponse{CompletionCode: pldm.ErrorInvalidLength}
	}
	s, ok := r.support(req.Type)
	if !ok {
		return GetPLDMCommandsResponse{CompletionCode: InvalidPLDMType}
	}
	if req.Version != s.Version {
		return GetPLDMCommandsResponse{CompletionCode: InvalidPLDMVersion}
	}
	return GetPLDMCommandsResponse{Commands: s.Commands}
}
