// SPDX-License-Identifier: Apache-2.0 OR MIT
// Copyright (c) The Kyanite Authors

// Package dmtf is the module root for independent Go implementations of the
// DMTF binary platform management protocols: MCTP, NC-SI, PLDM and SPDM.
//
// This package contains no code. Each protocol lives in its own package and is
// imported directly:
//
//	src.kyanite.computer/dmtf/mctp         MCTP base protocol (DSP0236)
//	src.kyanite.computer/dmtf/mctp/control MCTP control messages (DSP0236)
//	src.kyanite.computer/dmtf/mctp/smbus   MCTP over SMBus/I2C (DSP0237)
//	src.kyanite.computer/dmtf/mctp/usb     MCTP over USB (DSP0283)
//	src.kyanite.computer/dmtf/ncsi         NC-SI control packets and manager (DSP0222)
//	src.kyanite.computer/dmtf/ncsi/rbt     NC-SI over RBT Ethernet framing
//	src.kyanite.computer/dmtf/pldm         PLDM message layer (DSP0240)
//	src.kyanite.computer/dmtf/pldm/base    PLDM discovery commands (DSP0240)
//	src.kyanite.computer/dmtf/pldm/bios    PLDM date and time commands (DSP0247)
//	src.kyanite.computer/dmtf/pldm/platform PLDM platform events (DSP0248)
//
// Further packages (more bindings, more PLDM types, spdm) are added as their
// implementations land; see ROADMAP.md and docs/standards.md for the current
// scope and the specification revisions each package targets.
//
// The packages share a small set of design rules:
//
//   - No third-party dependencies and no dependency on any Kyanite runtime,
//     SoC, hardware abstraction layer or network stack.
//   - Wire types are borrowed views over caller-owned byte slices; decoding and
//     encoding do not allocate.
//   - Protocol engines are single-owner, start no goroutines, never sleep and
//     never read the wall clock; the caller supplies buffers, storage, time
//     and transport.
//   - Hostile input returns an error and never panics.
//
// Upper-layer protocols do not depend on MCTP. Where a protocol is carried over
// MCTP, the binding lives in a mctp subpackage of that protocol (for example
// ncsi/mctp), so that an application using another transport does not import
// the MCTP engine.
//
// This is an independent implementation. It is not affiliated with or endorsed
// by DMTF.
package dmtf
