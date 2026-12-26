// SPDX-License-Identifier: Apache-2.0 OR MIT
// Copyright (c) The Kyanite Authors

// Package base implements the discovery commands of PLDM messaging control
// and discovery, PLDM type 0, DMTF DSP0240 1.2.1: SetTID, GetTID,
// GetPLDMVersion, GetPLDMTypes and GetPLDMCommands. SelectPLDMVersion and the
// multipart transfer commands are not implemented yet. A [Responder] answers
// the commands for a terminus.
//
// The functions work on message payloads, the bytes after the header that
// [pldm.Message.Payload] returns. GetTID and GetPLDMTypes requests have no
// payload, and the response to SetTID is only a completion code, so these
// have no type here.
//
// Encode methods write to a caller's buffer and refuse values that DSP0240
// does not allow. Parse functions for requests check only the length, so that
// a responder can answer a bad value with the completion code the command
// defines for it.
//
// A response with a completion code other than [pldm.Success] has no other
// fields: Encode writes only the code, and the Parse functions ignore what
// follows it, as DSP0240 8.2 requires.
package base

import (
	"errors"

	"src.kyanite.computer/dmtf/pldm"
)

// Command codes (DSP0240 clause 9, Table 7).
const (
	CmdSetTID                      = 0x01
	CmdGetTID                      = 0x02
	CmdGetPLDMVersion              = 0x03
	CmdGetPLDMTypes                = 0x04
	CmdGetPLDMCommands             = 0x05
	CmdSelectPLDMVersion           = 0x06
	CmdNegotiateTransferParameters = 0x07
	CmdMultipartSend               = 0x08
	CmdMultipartReceive            = 0x09
	CmdGetMultipartTransferSupport = 0x0A
)

// Version is the version a terminus reports for [pldm.TypeBase] when it
// follows DSP0240 1.2.1 (clause 7).
const Version pldm.Version = 0xF1F2F100

// Command-specific completion codes (Tables 10 and 13).
const (
	// InvalidDataTransferHandle answers a GetPLDMVersion request with a
	// handle the responder did not give out.
	InvalidDataTransferHandle pldm.CompletionCode = 0x80

	// InvalidTransferOperationFlag answers a GetPLDMVersion request with an
	// undefined [TransferOperation].
	InvalidTransferOperationFlag pldm.CompletionCode = 0x81

	// InvalidPLDMType answers a request for a PLDM type that the terminus
	// does not support.
	InvalidPLDMType pldm.CompletionCode = 0x83

	// InvalidPLDMVersion answers a GetPLDMCommands request for a version
	// that the terminus does not support.
	InvalidPLDMVersion pldm.CompletionCode = 0x84
)

var (
	// ErrLength is returned for a payload that is not as long as its format
	// says. A responder answers it with [pldm.ErrorInvalidLength].
	ErrLength = errors.New("pldm/base: wrong payload length")

	// ErrTransferFlag is returned for an undefined [TransferFlag].
	ErrTransferFlag = errors.New("pldm/base: undefined transfer flag")

	// ErrChecksum is returned for version data with a wrong checksum.
	ErrChecksum = errors.New("pldm/base: wrong version data checksum")
)

// TID is a terminus ID, which names a PLDM terminus.
type TID uint8

const (
	// TIDUnassigned is the TID a terminus reports before one is set.
	TIDUnassigned TID = 0x00

	// TIDReserved is not a valid TID.
	TIDReserved TID = 0xFF
)
