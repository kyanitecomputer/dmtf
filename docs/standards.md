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
| DSP0236 | MCTP Base Specification | 1.4.0 | 2026-09-07 | `mctp` | Partial: packets, messages, tags |
| DSP0239 | MCTP IDs and Codes | 1.12.0 | 2026-04-11 | `mctp` | Partial: message type codes |
| DSP0237 | MCTP SMBus/I2C Transport Binding | 1.2.0 | 2020-04-06 | `mctp/smbus` | Partial: framing, PEC, retries |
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
| DSP0236 8.2, Table 1 | Tag owner bit, message tags, packet sequence numbers | Done | `Endpoint` allocates tags per peer and matches responses; `Fragmenter` numbers packets; each message starts one past the previous message's last packet, as recommended |
| DSP0236 8.4 | Transmission unit sizes | Done | `Fragmenter` sends equal-size packets of at least the baseline and a shorter last one; `Reassembler` drops packets above its configured unit and messages that break the size rules |
| DSP0236 8.6-8.10 | Message assembly, dropped packets and messages | Done | `Reassembler`, `Endpoint`; see the notes below. Message integrity checks are left to the message type |
| DSP0236 8.12, Table 3; DSP0239 Table 1 | Message type codes | Done | 0x00-0x09, 0x7E, 0x7F; other values are reserved but parsed |
| DSP0236 8.17 | Peer transactions by physical address | Done | Null EIDs; tags and assembly keyed by `LinkAddr` |
| DSP0236 9 | Bridging and routing | Not implemented | One endpoint, routing chosen by the caller (`Route`) |
| DSP0236 12-13 | Control messages | Not implemented | Milestone 3 |
| DSP0237 Table 9 | MT3, MT3a, MT4 timing | Defaults only | `DefaultReassemblyTimeout` (1 s, above MT3a + MT3); `DefaultTagTimeout` (6 s, MT4 max) |

The header layout is the one used by the SMBus/I2C, I3C and PCIe VDM bindings; DSP0236 allows a binding to move the
sub-fields, in which case the binding translates. Like Linux AF_MCTP, `Packet.Validate` rejects packets with no
payload byte and reserved or broadcast source EIDs; unlike Linux it ignores the reserved header bits instead of
rejecting them, as DSP0236 5.3 requires.

Message assembly follows DSP0236 8.6-8.10 where implementations differ:

- A new start packet ends the assembly in progress for the same terminus and begins a new one (8.9). Linux drops both
  messages.
- A sequence error, a size violation or overflow drops the whole message at once (8.9). Linux drops only the packet
  and lets the message time out; mctp-rs keeps the buffer occupied until it times out.
- A packet above the supported transmission unit is dropped before assembly and does not end the message in
  progress (8.7).
- The first packet of a multi-packet message must reach the baseline transmission unit, later packets must match it,
  and the last may be shorter (8.4.2). Neither Linux nor mctp-rs checks this.
- The reassembly timeout runs from the last accepted packet (8.9, "too much time between packets"). Linux and mctp-rs
  time the whole message from its first packet.
- Assembly is keyed by port, source EID (or physical address for a null source), tag owner bit and tag (8.6).

Tested with hand-derived vectors (DSP0236 1.4.0 Tables 1, 2 and 10; DSP0239 1.12.0 Table 1), round trips over every
flags byte, truncation at every offset, step tables for every assembly rule above, two endpoints exchanging requests
and responses over an in-memory link with a fake clock (including broadcast, physical addressing, reserved tags, tag
exhaustion and expiry), `testing.AllocsPerRun` (0 allocations for decode, validate and encode, and for a steady-state
multi-packet request and response), four fuzz targets, and on amd64, 386, and GOOS=tamago arm64/arm builds. Not yet
tested against another implementation.

### `mctp/smbus`

| Clause | Subject | Status | Notes |
| --- | --- | --- | --- |
| DSP0237 6.3, Figure 1, Table 1 | Packet format: command code 0x0F, byte count, source address with bit 0 set, PEC | Done | `Encode`, `Decode`; frames exclude the destination address byte, which the controller sends, but the PEC covers it |
| DSP0237 6.3 | Transmission unit | Done | At most 250 bytes of payload (byte count ≤ 255); `MaxTransmissionUnit`, `MaxFrame` |
| DSP0237 6.4 | Bridges and packet formatting | Not implemented | No bridging |
| DSP0237 6.5, 6.9 | MCTP discovery, SMBus ARP and UDIDs | Not implemented | Static addresses |
| DSP0237 6.12 | Address ACK | Controller | The driver must always ACK its target addresses |
| DSP0237 6.13 | Fairness arbitration | Controller | Bus timing; outside this package |
| DSP0237 6.14, Table 8 PN1 | NACK window and packet retries | Done / controller | `Port.Send` retries retryable failures up to 8 times; NACKing transfers it cannot buffer is the driver's job (`i2c.Target` docs) |
| DSP0237 Table 9 | Control message timing | Defaults only | See `mctp` above |

Non-MCTP transfers to the same address, such as IPMB (source bit 0 clear) or other command codes, are reported as
`ErrSourceAddress` and `ErrCommandCode` so the caller can hand them elsewhere.

Tested with a frame vector derived from DSP0237 Figure 1 and Table 1, whose PEC was computed with a separate CRC-8
implementation that reproduces the CRC-8/SMBUS catalogue check value (0xF4 for "123456789"); every single-bit error in
the vector is detected; byte count, source bit, command code and address errors; NACK retry limits; multi-packet
requests and responses between two `mctp.Endpoint`s over an in-memory I2C segment at the baseline and the largest
transmission unit; 0 allocations for `Send` and `Receive`; `FuzzDecode`; and a compile-time check that embedded-go-hal's
`i2c.Writer`, `i2c.TargetReceiver` and `i2c.Target` satisfy this package's interfaces. Not yet tested on hardware or
against Linux `mctp-i2c`.
