// SPDX-License-Identifier: Apache-2.0 OR MIT
// Copyright (c) The Kyanite Authors

package base

import (
	"encoding/binary"
	"hash/crc32"

	"src.kyanite.computer/dmtf/pldm"
)

// TransferOperation says which part of the version data a GetPLDMVersion
// request asks for (Table 10).
type TransferOperation uint8

const (
	// GetNextPart asks for the part that the handle names.
	GetNextPart TransferOperation = 0

	// GetFirstPart starts a transfer; the responder ignores the handle.
	GetFirstPart TransferOperation = 1
)

// TransferFlag says which part of the version data a GetPLDMVersion response
// carries (Table 10).
type TransferFlag uint8

// Transfer flags.
const (
	Start       TransferFlag = 1
	Middle      TransferFlag = 2
	End         TransferFlag = 4
	StartAndEnd TransferFlag = 5
)

func (f TransferFlag) valid() bool {
	return f == Start || f == Middle || f == End || f == StartAndEnd
}

// Last reports whether no part follows.
func (f TransferFlag) Last() bool { return f == End || f == StartAndEnd }

// GetPLDMVersionRequest is the payload of a GetPLDMVersion request (Table 10).
type GetPLDMVersionRequest struct {
	// Handle is the NextHandle of the previous response, or anything with
	// GetFirstPart.
	Handle    uint32
	Operation TransferOperation
	Type      pldm.Type
}

// Encode writes the payload to dst and returns its size. It returns
// [pldm.ErrFieldRange] if the operation is undefined or the type is above
// [pldm.MaxType], and [pldm.ErrShortBuffer] if dst is too small.
func (r GetPLDMVersionRequest) Encode(dst []byte) (int, error) {
	if r.Operation > GetFirstPart || r.Type > pldm.MaxType {
		return 0, pldm.ErrFieldRange
	}
	if len(dst) < GetPLDMVersionRequestSize {
		return 0, pldm.ErrShortBuffer
	}
	binary.LittleEndian.PutUint32(dst, r.Handle)
	dst[4] = byte(r.Operation)
	dst[5] = byte(r.Type)
	return GetPLDMVersionRequestSize, nil
}

// ParseGetPLDMVersionRequest reads the payload of a GetPLDMVersion request. It
// returns ErrLength for a payload of the wrong size. The operation may be
// undefined and the type above [pldm.MaxType].
func ParseGetPLDMVersionRequest(b []byte) (GetPLDMVersionRequest, error) {
	if len(b) != GetPLDMVersionRequestSize {
		return GetPLDMVersionRequest{}, ErrLength
	}
	return GetPLDMVersionRequest{
		Handle:    binary.LittleEndian.Uint32(b),
		Operation: TransferOperation(b[4]),
		Type:      pldm.Type(b[5]),
	}, nil
}

// GetPLDMVersionResponse is the payload of a GetPLDMVersion response
// (Table 10).
type GetPLDMVersionResponse struct {
	CompletionCode pldm.CompletionCode
	NextHandle     uint32
	Flag           TransferFlag

	// Data is a portion of the version data. The portions of a transfer, one
	// after the other, are what [ParseVersionData] reads. After parsing it
	// aliases the payload.
	Data []byte
}

// Encode writes the payload to dst and returns its size. It returns
// ErrTransferFlag for an undefined flag and [pldm.ErrShortBuffer] if dst is
// too small.
func (r *GetPLDMVersionResponse) Encode(dst []byte) (int, error) {
	if r.CompletionCode == pldm.Success && !r.Flag.valid() {
		return 0, ErrTransferFlag
	}
	size := GetPLDMVersionResponseHeaderSize + len(r.Data)
	more, err := putCompletion(dst, r.CompletionCode, size)
	if err != nil {
		return 0, err
	}
	if !more {
		return completionCodeSize, nil
	}
	binary.LittleEndian.PutUint32(dst[1:], r.NextHandle)
	dst[5] = byte(r.Flag)
	copy(dst[GetPLDMVersionResponseHeaderSize:], r.Data)
	return size, nil
}

// ParseGetPLDMVersionResponse reads the payload of a GetPLDMVersion response.
// It returns ErrLength for a payload that is too short and ErrTransferFlag for
// an undefined flag.
func ParseGetPLDMVersionResponse(b []byte) (GetPLDMVersionResponse, error) {
	cc, more, err := checkResponse(b, GetPLDMVersionResponseHeaderSize)
	if err != nil || !more {
		return GetPLDMVersionResponse{CompletionCode: cc}, err
	}
	r := GetPLDMVersionResponse{
		CompletionCode: cc,
		NextHandle:     binary.LittleEndian.Uint32(b[1:]),
		Flag:           TransferFlag(b[5]),
		Data:           b[GetPLDMVersionResponseHeaderSize:],
	}
	if !r.Flag.valid() {
		return GetPLDMVersionResponse{}, ErrTransferFlag
	}
	return r, nil
}

const (
	versionSize  = 4
	checksumSize = 4
)

// VersionDataSize returns the size of the version data for n versions.
func VersionDataSize(n int) int { return n*versionSize + checksumSize }

// EncodeVersionData writes the version data for versions, which ends with a
// CRC-32 (Table 11), to dst and returns its size. It returns
// [pldm.ErrFieldRange] if there are no versions and [pldm.ErrShortBuffer] if
// dst is too small.
func EncodeVersionData(dst []byte, versions ...pldm.Version) (int, error) {
	if len(versions) == 0 {
		return 0, pldm.ErrFieldRange
	}
	size := VersionDataSize(len(versions))
	if len(dst) < size {
		return 0, pldm.ErrShortBuffer
	}
	for i, v := range versions {
		binary.LittleEndian.PutUint32(dst[i*versionSize:], uint32(v))
	}
	sum := size - checksumSize
	binary.LittleEndian.PutUint32(dst[sum:], crc32.ChecksumIEEE(dst[:sum]))
	return size, nil
}

// VersionList is a read-only view of the versions in checked version data. It
// borrows the slice given to [ParseVersionData]. The zero value is empty.
type VersionList struct {
	b []byte
}

// ParseVersionData returns the versions in b, the version data of a complete
// transfer. It returns ErrLength if b cannot hold one or more versions and the
// checksum, and ErrChecksum if the checksum is wrong.
func ParseVersionData(b []byte) (VersionList, error) {
	if len(b) < VersionDataSize(1) || len(b)%versionSize != 0 {
		return VersionList{}, ErrLength
	}
	sum := len(b) - checksumSize
	if crc32.ChecksumIEEE(b[:sum]) != binary.LittleEndian.Uint32(b[sum:]) {
		return VersionList{}, ErrChecksum
	}
	return VersionList{b: b[:sum]}, nil
}

// Len returns the number of versions.
func (l VersionList) Len() int { return len(l.b) / versionSize }

// At returns version i. It panics if i is not in [0, Len).
func (l VersionList) At(i int) pldm.Version {
	return pldm.Version(binary.LittleEndian.Uint32(l.b[i*versionSize:]))
}
