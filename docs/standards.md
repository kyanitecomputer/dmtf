# Standards

This file pins the specification revisions the packages are written against and records what is implemented. A
specification listed here is not implemented unless a package row says so. "Pinned" means new code follows that
revision; it does not mean the package claims conformance to it.

Revisions were taken from the DMTF publication pages ([PMCI](https://www.dmtf.org/standards/pmci),
[SPDM](https://www.dmtf.org/standards/spdm)) on 2026-12-02. Before implementing against a newer revision, update the
row and note the clauses that changed. Specification PDFs are not stored in this repository; fetch them from DMTF and
see the [DMTF copyright policy](https://www.dmtf.org/about/policies/copyright).

## Pinned revisions

### MCTP

| Document | Title | Revision | Published | Package | Status |
| --- | --- | --- | --- | --- | --- |
| DSP0236 | MCTP Base Specification | 1.4.0 | 2026-09-07 | `mctp` | Partial: packet layer |
| DSP0239 | MCTP IDs and Codes | 1.12.0 | 2026-04-11 | `mctp` | Partial: message type codes |
| DSP0237 | MCTP SMBus/I2C Transport Binding | 1.2.0 | 2020-04-06 | `mctp/smbus` | Not implemented |
| DSP0233 | MCTP I3C Transport Binding | 1.0.1 | 2024-03-25 | `mctp/i3c` | Not implemented |
| DSP0238 | MCTP PCIe VDM Transport Binding | 1.4.0 | 2026-02-28 | `mctp/pcie` | Not implemented |
| DSP0283 | MCTP USB Transport Binding | 1.1.1 | 2026-10-08 | — | Not planned yet |

### NC-SI

| Document | Title | Revision | Published | Package | Status |
| --- | --- | --- | --- | --- | --- |
| DSP0222 | Network Controller Sideband Interface (NC-SI) | 1.2.1 | 2026-08-25 | `ncsi` | Not implemented |
| DSP0261 | NC-SI over MCTP Binding | 1.3.1 | 2024-08-29 | `ncsi/mctp`, `mctp/ethernet` | Not implemented |

### PLDM

| Document | Title | Revision | Published | Package | Status |
| --- | --- | --- | --- | --- | --- |
| DSP0240 | PLDM Base | 1.2.1 | 2026-09-14 | `pldm`, `pldm/base` | Not implemented |
| DSP0241 | PLDM over MCTP Binding | 1.0.0 | 2009-04-23 | `pldm/mctp` | Not implemented |
| DSP0245 | PLDM IDs and Codes | 1.4.0 | 2024-05-22 | `pldm` | Not implemented |
| DSP0248 | PLDM for Platform Monitoring and Control | 1.4.0 | 2026-10-12 | `pldm/platform` | Not implemented |
| DSP0249 | PLDM State Set | 1.4.0 | 2025-10-22 | `pldm/platform` | Not implemented |
| DSP0257 | PLDM for FRU Data | 2.0.0 | 2025-05-19 | `pldm/fru` | Not implemented |
| DSP0267 | PLDM for Firmware Update | 1.3.0 | 2023-12-13 | `pldm/fwupdate` | Not implemented (1.4.0 announced for 2026Q4) |
| DSP0218 | PLDM for Redfish Device Enablement | 1.2.0 | 2024-08-05 | — | Not planned yet |

### SPDM

| Document | Title | Revision | Published | Package | Status |
| --- | --- | --- | --- | --- | --- |
| DSP0274 | Security Protocol and Data Model (SPDM) | 1.4.1 | 2026-07-02 | `spdm` | Not implemented |
| DSP0275 | SPDM over MCTP Binding | 1.0.2 | 2023-10-25 | `spdm/mctp` | Not implemented |
| DSP0277 | Secured Messages using SPDM | 2.0.0 | 2025-12-08 | `spdm/secured` | Not implemented |
| DSP0276 | Secured Messages using SPDM over MCTP Binding | 2.0.0 | 2025-12-08 | `spdm/mctp` | Not implemented |

The SPDM version and algorithm profile to implement first is an open decision (see
[architecture.md](architecture.md#10-open-decisions-and-acceptance-criteria)); pinning DSP0274 1.4.1 does not mean
every 1.4 feature will be supported.

## Package coverage

Each implemented package lists the clauses it covers, the clauses it deliberately leaves to another layer, and how it
was tested. Rows are added as packages land.

### `mctp`

| Clause | Subject | Status | Notes |
| --- | --- | --- | --- |
| DSP0236 5.3 | Reserved fields | Done | Header reserved bits are ignored when read and written as zero |
| DSP0236 8.2, Table 1 | Transport header, IC bit, message type byte | Done | `Packet`, `Header`, `ParseTypeByte`, `TypeByte` |
| DSP0236 8.3, Table 2 | Special endpoint IDs | Done | Source must be null or unicast; destination null, unicast or broadcast; 1-7 rejected |
| DSP0236 8.4 | Transmission unit sizes | Constant only | `BaselineTransmissionUnit`; per-message rules belong to assembly |
| DSP0236 8.6-8.10 | Message assembly, dropped packets and messages | Partial | Header version check only; the rest needs endpoint state (milestone 2) |
| DSP0236 8.12, Table 3; DSP0239 Table 1 | Message type codes | Done | 0x00-0x09, 0x7E, 0x7F; other values are reserved but parsed |
| DSP0236 9-13 | Routing, discovery, control messages | Not implemented | Milestones 2 and 3 |

The header layout is the one used by the SMBus/I2C, I3C and PCIe VDM bindings; DSP0236 allows a binding to move the
sub-fields, in which case the binding translates. Like Linux AF_MCTP, `Packet.Validate` rejects packets with no
payload byte and reserved or broadcast source EIDs; unlike Linux it ignores the reserved header bits instead of
rejecting them, as DSP0236 5.3 requires.

Tested with hand-derived vectors (DSP0236 1.4.0 Tables 1, 2 and 10; DSP0239 1.12.0 Table 1), round trips over every
flags byte, truncation at every offset, `testing.AllocsPerRun` (0 allocations for decode, validate and encode),
`FuzzPacket`, and on amd64, 386, and GOOS=tamago arm64/arm builds. Not yet tested against another implementation.
