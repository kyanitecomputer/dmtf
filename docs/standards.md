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
| DSP0222 | Network Controller Sideband Interface (NC-SI) | 1.2.1 | 2026-08-25 | `ncsi`, `ncsi/rbt` | Partial: control packets, MC startup and link monitoring over RBT |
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

### `ncsi` and `ncsi/rbt`

| Clause | Subject | Status | Notes |
| --- | --- | --- | --- |
| DSP0222 8.1, Table 9 | RBT Ethernet framing: broadcast destination, EtherType 0x88F8, 46-byte minimum payload | Done | `ncsi/rbt`; frames carry no FCS |
| DSP0222 8.2, Tables 10-13 | Control packet header, payload padding, checksum, response and reason codes | Done | `Header`, `AppendCommand`, `ParseResponse`; a zero checksum is accepted, any other is verified |
| DSP0222 8.2.6-8.2.8, 8.5.1-8.5.4 | AEN packets | Partial | `ParseAEN`; link status change, configuration required, host driver status; delayed response ready and OEM AENs are parsed but not interpreted |
| DSP0222 8.4.3-8.4.18 | Clear Initial State, Select/Deselect Package, Enable/Disable Channel, Reset Channel, Enable/Disable Channel Network TX | Done | request types; responses carry no data |
| DSP0222 8.4.19-8.4.24 | AEN Enable, Set Link, Get Link Status | Done | `LinkStatus` decodes the link flag, speed and duplex including the extended field |
| DSP0222 8.4.25-8.4.30 | VLAN filter commands | Requests only | the manager does not use them |
| DSP0222 8.4.31-8.4.42 | Set MAC Address, broadcast and global multicast filters, flow control | Done | |
| DSP0222 8.4.43-8.4.48 | Get Version ID, Get Capabilities, Get Parameters | Done | typed decoders |
| DSP0222 8.4.49-8.4.56 | Statistics, Get Package Status | Partial | NC-SI and pass-through statistics and package status decode; controller packet statistics returns its data raw |
| DSP0222 8.4.57-8.4.117 | PCIe, partition, boot, Fibre Channel and InfiniBand commands | Not implemented | `Raw` can carry them |
| DSP0222 8.4.118 | OEM command | Done | enterprise number and raw vendor data |
| DSP0222 6.1.14.2 | MC startup: discover packages, then channels, initialize, enable | Done | `Manager`; hardware arbitration is disabled, so each probed package is deselected before the next is selected |
| DSP0222 6.8.3, Table 280 | Command timeout, three tries, same IID on retry, T5 | Done | `Config.ResponseTimeout` (default 100 ms, above T5 = 50 ms) and `Tries` |
| DSP0222 6.1.8, 8.5.2 | Reset of the NC, Configuration Required AEN | Done | Get Link Status polling sees "initialization required" and configures again; the AEN waits T4 |
| DSP0222 6.1.14.3 | Hardware arbitration | Not implemented | |
| DSP0222 8.2.4.1 | Delayed response | Not implemented | the manager never sets the enable bit of Select Package |
| DSP0261 | NC-SI over MCTP | Not implemented | `ncsi/mctp` |

Tested with command packets derived by hand from the layouts of Tables 10, 24, 26, 41, 66 and 72 whose checksums were
computed with a separate script, every request payload, truncation and checksum damage, every typed decoder, a table
of the link speed encodings, the manager against a model of a network controller (package and channel states, the
Initial State, selected packages, rejected and unanswered commands) with a fake clock: startup order, retries with the
same IID, backoff, package scans and channel choice, resets, AENs, capability dependent steps, bad packets. Four fuzz
targets, `testing.AllocsPerRun` for encoding, and amd64 and 386 runs. Responses recorded from the NC-SI model of femu
(a Rust implementation written from the specification) decode, checksums included. The manager has not talked to a real
network controller yet; the model it is tested against was written from the specification.
