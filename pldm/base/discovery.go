// SPDX-License-Identifier: Apache-2.0 OR MIT
// Copyright (c) The Kyanite Authors

package base

import (
	"encoding/binary"

	"src.kyanite.computer/dmtf/pldm"
)

// Payload sizes. Response sizes are those of a successful response and
// include the completion code.
const (
	SetTIDRequestSize           = 1
	GetTIDResponseSize          = 2
	GetPLDMVersionRequestSize   = 6
	GetPLDMTypesResponseSize    = 9
	GetPLDMCommandsRequestSize  = 5
	GetPLDMCommandsResponseSize = 33

	// GetPLDMVersionResponseHeaderSize is the size of a GetPLDMVersion
	// response without its portion of the version data.
	GetPLDMVersionResponseHeaderSize = 6

	completionCodeSize = 1
)

// checkResponse handles the completion code that starts response payload b.
// It reports whether fields follow it; if so b is at least size bytes long.
func checkResponse(b []byte, size int) (pldm.CompletionCode, bool, error) {
	if len(b) < completionCodeSize {
		return 0, false, ErrLength
	}
	cc := pldm.CompletionCode(b[0])
	if cc != pldm.Success {
		return cc, false, nil
	}
	if len(b) < size {
		return cc, false, ErrLength
	}
	return cc, true, nil
}

// putCompletion writes cc to dst if it is the whole response or if the size
// bytes of a successful one fit. It reports whether fields follow.
func putCompletion(dst []byte, cc pldm.CompletionCode, size int) (bool, error) {
	if cc != pldm.Success {
		size = completionCodeSize
	}
	if len(dst) < size {
		return false, pldm.ErrShortBuffer
	}
	dst[0] = byte(cc)
	return cc == pldm.Success, nil
}

// SetTIDRequest is the payload of a SetTID request (Table 8).
type SetTIDRequest struct {
	TID TID
}

// Encode writes the payload to dst and returns its size. It returns
// [pldm.ErrFieldRange] for [TIDUnassigned] and [TIDReserved], which cannot be
// set, and [pldm.ErrShortBuffer] if dst is too small.
func (r SetTIDRequest) Encode(dst []byte) (int, error) {
	if r.TID == TIDUnassigned || r.TID == TIDReserved {
		return 0, pldm.ErrFieldRange
	}
	if len(dst) < SetTIDRequestSize {
		return 0, pldm.ErrShortBuffer
	}
	dst[0] = byte(r.TID)
	return SetTIDRequestSize, nil
}

// ParseSetTIDRequest reads the payload of a SetTID request. It returns
// ErrLength for a payload of the wrong size. The TID may be one that cannot
// be set.
func ParseSetTIDRequest(b []byte) (SetTIDRequest, error) {
	if len(b) != SetTIDRequestSize {
		return SetTIDRequest{}, ErrLength
	}
	return SetTIDRequest{TID: TID(b[0])}, nil
}

// GetTIDResponse is the payload of a GetTID response (Table 9).
type GetTIDResponse struct {
	CompletionCode pldm.CompletionCode
	TID            TID // may be TIDUnassigned
}

// Encode writes the payload to dst and returns its size. It returns
// [pldm.ErrFieldRange] for [TIDReserved] and [pldm.ErrShortBuffer] if dst is
// too small.
func (r GetTIDResponse) Encode(dst []byte) (int, error) {
	if r.CompletionCode == pldm.Success && r.TID == TIDReserved {
		return 0, pldm.ErrFieldRange
	}
	more, err := putCompletion(dst, r.CompletionCode, GetTIDResponseSize)
	if err != nil {
		return 0, err
	}
	if !more {
		return completionCodeSize, nil
	}
	dst[1] = byte(r.TID)
	return GetTIDResponseSize, nil
}

// ParseGetTIDResponse reads the payload of a GetTID response. It returns
// ErrLength for a payload of the wrong size.
func ParseGetTIDResponse(b []byte) (GetTIDResponse, error) {
	cc, more, err := checkResponse(b, GetTIDResponseSize)
	if err != nil || !more {
		return GetTIDResponse{CompletionCode: cc}, err
	}
	if len(b) != GetTIDResponseSize {
		return GetTIDResponse{}, ErrLength
	}
	return GetTIDResponse{CompletionCode: cc, TID: TID(b[1])}, nil
}

// TypeSet is the set of PLDM types a terminus supports, in wire format: bit
// n%8 of byte n/8 stands for type n.
type TypeSet [8]byte

// Add adds t to the set. Values above [pldm.MaxType] are ignored.
func (s *TypeSet) Add(t pldm.Type) {
	if t <= pldm.MaxType {
		s[t/8] |= 1 << (t % 8)
	}
}

// Has reports whether t is in the set.
func (s *TypeSet) Has(t pldm.Type) bool {
	return t <= pldm.MaxType && s[t/8]&(1<<(t%8)) != 0
}

// GetPLDMTypesResponse is the payload of a GetPLDMTypes response (Table 12).
type GetPLDMTypesResponse struct {
	CompletionCode pldm.CompletionCode
	Types          TypeSet
}

// Encode writes the payload to dst and returns its size. It returns
// [pldm.ErrShortBuffer] if dst is too small.
func (r *GetPLDMTypesResponse) Encode(dst []byte) (int, error) {
	more, err := putCompletion(dst, r.CompletionCode, GetPLDMTypesResponseSize)
	if err != nil {
		return 0, err
	}
	if !more {
		return completionCodeSize, nil
	}
	copy(dst[1:], r.Types[:])
	return GetPLDMTypesResponseSize, nil
}

// ParseGetPLDMTypesResponse reads the payload of a GetPLDMTypes response. It
// returns ErrLength for a payload of the wrong size.
func ParseGetPLDMTypesResponse(b []byte) (GetPLDMTypesResponse, error) {
	cc, more, err := checkResponse(b, GetPLDMTypesResponseSize)
	if err != nil || !more {
		return GetPLDMTypesResponse{CompletionCode: cc}, err
	}
	if len(b) != GetPLDMTypesResponseSize {
		return GetPLDMTypesResponse{}, ErrLength
	}
	return GetPLDMTypesResponse{CompletionCode: cc, Types: TypeSet(b[1:])}, nil
}

// GetPLDMCommandsRequest is the payload of a GetPLDMCommands request
// (Table 13).
type GetPLDMCommandsRequest struct {
	Type    pldm.Type
	Version pldm.Version // one that GetPLDMVersion returned for Type
}

// Encode writes the payload to dst and returns its size. It returns
// [pldm.ErrFieldRange] if the type is above [pldm.MaxType] and
// [pldm.ErrShortBuffer] if dst is too small.
func (r GetPLDMCommandsRequest) Encode(dst []byte) (int, error) {
	if r.Type > pldm.MaxType {
		return 0, pldm.ErrFieldRange
	}
	if len(dst) < GetPLDMCommandsRequestSize {
		return 0, pldm.ErrShortBuffer
	}
	dst[0] = byte(r.Type)
	binary.LittleEndian.PutUint32(dst[1:], uint32(r.Version))
	return GetPLDMCommandsRequestSize, nil
}

// ParseGetPLDMCommandsRequest reads the payload of a GetPLDMCommands request.
// It returns ErrLength for a payload of the wrong size. The type may be above
// [pldm.MaxType].
func ParseGetPLDMCommandsRequest(b []byte) (GetPLDMCommandsRequest, error) {
	if len(b) != GetPLDMCommandsRequestSize {
		return GetPLDMCommandsRequest{}, ErrLength
	}
	return GetPLDMCommandsRequest{
		Type:    pldm.Type(b[0]),
		Version: pldm.Version(binary.LittleEndian.Uint32(b[1:])),
	}, nil
}

// CommandSet is the set of commands a terminus supports for one PLDM type, in
// wire format: bit n%8 of byte n/8 stands for command n.
type CommandSet [32]byte

// Add adds a command code to the set.
func (s *CommandSet) Add(cmd uint8) { s[cmd/8] |= 1 << (cmd % 8) }

// Has reports whether a command code is in the set.
func (s *CommandSet) Has(cmd uint8) bool { return s[cmd/8]&(1<<(cmd%8)) != 0 }

// GetPLDMCommandsResponse is the payload of a GetPLDMCommands response
// (Table 13).
type GetPLDMCommandsResponse struct {
	CompletionCode pldm.CompletionCode
	Commands       CommandSet
}

// Encode writes the payload to dst and returns its size. It returns
// [pldm.ErrShortBuffer] if dst is too small.
func (r *GetPLDMCommandsResponse) Encode(dst []byte) (int, error) {
	more, err := putCompletion(dst, r.CompletionCode, GetPLDMCommandsResponseSize)
	if err != nil {
		return 0, err
	}
	if !more {
		return completionCodeSize, nil
	}
	copy(dst[1:], r.Commands[:])
	return GetPLDMCommandsResponseSize, nil
}

// ParseGetPLDMCommandsResponse reads the payload of a GetPLDMCommands
// response. It returns ErrLength for a payload of the wrong size.
func ParseGetPLDMCommandsResponse(b []byte) (GetPLDMCommandsResponse, error) {
	cc, more, err := checkResponse(b, GetPLDMCommandsResponseSize)
	if err != nil || !more {
		return GetPLDMCommandsResponse{CompletionCode: cc}, err
	}
	if len(b) != GetPLDMCommandsResponseSize {
		return GetPLDMCommandsResponse{}, ErrLength
	}
	return GetPLDMCommandsResponse{CompletionCode: cc, Commands: CommandSet(b[1:])}, nil
}
