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
| DSP0236 | MCTP Base Specification | 1.4.0 | 2026-09-07 | `mctp`, `mctp/control` | Partial: packets, messages, tags, endpoint control commands |
| DSP0239 | MCTP IDs and Codes | 1.12.0 | 2026-04-11 | `mctp` | Partial: message type codes |
| DSP0237 | MCTP SMBus/I2C Transport Binding | 1.2.0 | 2020-04-06 | `mctp/smbus` | Partial: framing, PEC, retries |
| DSP0233 | MCTP I3C Transport Binding | 1.0.1 | 2024-03-25 | `mctp/i3c` | Not implemented |
| DSP0238 | MCTP PCIe VDM Transport Binding | 1.4.0 | 2026-02-28 | `mctp/pcie` | Not implemented |
| DSP0283 | MCTP USB Transport Binding | 1.1.1 | 2026-10-08 | `mctp/usb` | Partial: framing, both transfer modes |

### NC-SI

| Document | Title | Revision | Published | Package | Status |
| --- | --- | --- | --- | --- | --- |
| DSP0222 | Network Controller Sideband Interface (NC-SI) | 1.2.1 | 2026-08-25 | `ncsi`, `ncsi/rbt` | Partial: control packets, MC startup and link monitoring over RBT |
| DSP0261 | NC-SI over MCTP Binding | 1.3.1 | 2024-08-29 | `ncsi/mctp`, `mctp/ethernet` | Not implemented |

### PLDM

| Document | Title | Revision | Published | Package | Status |
| --- | --- | --- | --- | --- | --- |
| DSP0240 | PLDM Base | 1.2.1 | 2026-09-14 | `pldm`, `pldm/base` | Partial: messages, requester, responder, discovery commands |
| DSP0241 | PLDM over MCTP Binding | 1.0.0 | 2009-04-23 | `pldm/mctp` | Not implemented |
| DSP0245 | PLDM IDs and Codes | 1.4.0 | 2024-05-22 | `pldm` | PLDM type codes |
| DSP0247 | PLDM for BIOS Control and Configuration | 1.0.0 | 2009-04-23 | `pldm/bios` | Partial: date and time commands |
| DSP0248 | PLDM for Platform Monitoring and Control | 1.4.0 | 2026-10-12 | `pldm/platform` | Partial: receiving events |
| DSP0249 | PLDM State Set | 1.4.0 | 2025-10-22 | `pldm/platform` | Partial: boot related state sets |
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
| DSP0236 8.17 | Peer transactions by physical address | Done | Null EIDs; tags and assembly keyed by `LinkAddr`; a response to a request sent to the null EID is accepted from any source EID at that physical address, as in Linux, since a device with an EID answers from it |
| DSP0236 9 | Bridging and routing | Not implemented | One endpoint, routing chosen by the caller (`Route`) |
| DSP0236 12-13 | Control messages | See `mctp/control` | The commands and their clauses are in that package's table below |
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
- DSP0236 leaves buffer management open. A new multi-packet message takes the largest free buffer, and moves to a
  larger free one if it outgrows its own, so it is dropped as too large only if no free buffer could hold it. Requests
  (tag owner bit set) may hold at most `MaxPerLink` buffers per neighbour, a port and physical address, and never
  the last of two or more, which is kept for responses to our own requests; a response starts only for a tag the
  endpoint owns on that port. This bounds what one neighbour can hold, not what several can, and a single buffer is
  not isolated at all (`ReassemblerConfig`). With buffers of different sizes a request takes the largest, so the one
  left for responses is usually the smallest: use equal sizes, above all with two buffers.
- Tags: a tag number is held once per source EID whichever port it is reached through (Table 1), and a broadcast, a
  null EID at a physical address and the EIDs on one port do not share numbers, since a response matches a flow to the
  null EID by its address, one to a broadcast by its port, and one to an EID by the EID and its port. A response is
  accepted only on the port its request left through. DSP0236 does not require this; it is stricter on purpose, so
  that a neighbour on another port cannot answer, and so settle or hold a buffer for, a request that did not go through
  it. The cost is that a response which comes back another way, for example from a device with several paths to us,
  is dropped as unexpected. Responses to a
  broadcast are accepted from any EID on the port.

Tested with hand-derived vectors (DSP0236 1.4.0 Tables 1, 2 and 10; DSP0239 1.12.0 Table 1), round trips over every
flags byte, truncation at every offset, step tables for every assembly rule above, two endpoints exchanging requests
and responses over an in-memory link with a fake clock (including broadcast, physical addressing, reserved tags, tag
exhaustion and expiry), `testing.AllocsPerRun` (0 allocations for decode, validate and encode, and for a steady-state
multi-packet request and response), buffer choice with mixed sizes, the limits for one to four buffers, a response
that must not settle another flow, tag numbers that no response could match twice, a model of the buffer rule that
checks every outcome and body of random interleaved messages, five fuzz targets (one a long mixed sequence of requests and packets), and on
amd64, 386, and GOOS=tamago arm64/arm builds. Not yet tested against another implementation.

### `mctp/control`

| Clause | Subject | Status | Notes |
| --- | --- | --- | --- |
| DSP0236 12.3-12.5, Figure 23 | Control message classes, header, IC bit | Done | `Header`; reserved bit ignored; IC set is discarded |
| DSP0236 12.6 | One baseline packet per message | Done | `MaxMessage`; requests and responses never exceed it |
| DSP0236 12.7, Table 11 | TO, Rq and D bit usage | Done | Other combinations are discarded; datagrams too, except that a Discovery Notify datagram is acted on |
| DSP0236 12.8 | Concurrent command processing | Caller | One request at a time per responder; requesters wait for the response or timeout |
| DSP0236 13.3, Table 13 | Completion codes | Done | Error responses carry no data |
| DSP0236 13.4, Table 14 | Set Endpoint ID | Done | Set and force; a set from another bus than the assigning one is rejected; reset to the static EID, after which no bus counts as the assigning one and any bus may set the next EID (our reading: 13.4 says the endpoint does not treat its initial static EID as assigned by a different bus owner, and Reset EID restores that EID); a response that replaces an EID comes from the EID the request was sent to, before the new EID applies, and a first assignment from the new EID (DSP0283 Figure 12); Set Discovered Flag when the binding has the flag, `ERROR_INVALID_DATA` otherwise; Reset EID leaves the Discovered flag unchanged (the specification lists some times at which an endpoint sets it to undiscovered, and Set Endpoint ID sets it; Reset EID is in neither); no EID pools |
| DSP0236 13.5, Table 15 | Get Endpoint ID | Done | Endpoint and EID type including the static EID pair; medium byte from the binding |
| DSP0236 13.6, Table 16 | Get Endpoint UUID | Done | Unsupported unless configured |
| DSP0236 13.7, Table 18 | Get MCTP Version Support | Done | Base and control versions per 13.7.3 and 13.7.4; configured versions per message type; 0x80 for others |
| DSP0236 13.8, Table 19 | Get Message Type Support | Done | |
| DSP0236 13.9, Tables 20, 21 | Get Vendor Defined Message Support | Done | PCI and IANA vendor IDs |
| DSP0236 13.10, Table 22 | Resolve Endpoint ID | Done | Answered through a bus owner's callback |
| DSP0236 13.14, Table 28 | Prepare for Endpoint Discovery | Done | For bindings with a Discovered flag (`Discovery`); clears the flag; answered from the null EID |
| DSP0236 13.15, Table 29 | Endpoint Discovery | Done | Answered from the null EID while undiscovered, ignored once discovered; a datagram does nothing |
| DSP0236 13.16, Table 30 | Discovery Notify | Done | Bus owner side through a callback, as a request or datagram; endpoints send it with `DiscoveryNotifyRequest` |
| DSP0236 13.17, Table 31 | Get Network ID | Done | Unsupported unless configured |
| DSP0236 13.24, Table 39 | Query Endpoint Advanced Capabilities | Done | |
| DSP0236 13.11-13.13, 13.18-13.23, 13.25-13.30 | EID pools, routing, Query Hop, Resolve UUID, rate limits, interfaces, recovery, device type, transport specific | Not implemented | `ERROR_UNSUPPORTED_CMD` |

Requests carry instance IDs per destination EID; a retry keeps the instance ID and takes a new tag. A response to a
request sent to the null EID is matched from any EID on that link, as the endpoint does (see `mctp` above).

Tested with request and response vectors built from Tables 12 to 22, 31 and 39, the version encoding examples of 13.7.2
and the version lists of 13.7.3 and 13.7.4; a bus owner and a device endpoint exchanging every command over a fake
link, including assignment by physical address, reassignment, rejection from another bus, forcing and static EIDs;
every discard rule; 100% statement coverage, 16 deliberate code mutations caught; 0 allocations for a request,
response and match; `FuzzResponder` and `FuzzParse`. Not yet tested against another implementation.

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
transmission unit; 0 allocations for `Send` and `Receive`; `FuzzDecode`; and a compile-time check that the `i2c.Writer`,
`i2c.TargetReceiver` and `i2c.Target` of embedded-go-hal#2 satisfy this package's interfaces. That pull request is
still open, so they are not yet on the HAL's main branch. Not yet tested on hardware or against Linux `mctp-i2c`.

### `mctp/usb`

| Clause | Subject | Status | Notes |
| --- | --- | --- | --- |
| DSP0283 6.1 | Topology, USB host as bus owner and bridge | Partial | Either side of one link; no bridging between USB devices (6.8) |
| DSP0283 6.2, Tables 1-6 | Interface and bulk endpoint descriptors | Constants | `Class`, the four subclasses, `Protocol`; descriptors belong to the USB device stack |
| DSP0283 6.3, Figure 5, Table 7 | MCTP over USB header: DMTF ID 0x1AB4, 13-bit length | Done | `AppendPacket`; the three reserved bits are ignored on receive |
| DSP0283 6.4.1 | Transfers without packet spanning | Done | Whole packets in one USB packet of at most 512 bytes; several per transfer accepted; packets sent are at most 255 bytes, since DSP0283 1.0 and Linux read an 8-bit length in this mode, and up to 512 accepted |
| DSP0283 6.4.2 | Transfers with packet spanning | Done | Packets up to 8191 bytes; a transfer that is a multiple of the maximum packet size ends with a zero-length packet; a packet may continue into the next read when the receive buffer filled before the short packet, as Linux allows, and is copied to a bounded carry buffer; a transfer that ends inside a packet is dropped |
| DSP0283 6.5 | Error handling | Caller | Stalls, resets and USB retries are the controller's; framing errors drop the rest of the transfer |
| DSP0283 6.6 | Endpoint discovery | Done | Through `mctp/control` with `ResponderConfig.Discovery`; the caller clears the flag after a USB reset (`Undiscover`) |
| DSP0283 6.9, Table 8 | Physical address | Caller | `Port.Link` names the one peer of the interface; a host may encode device address and interface index in it |
| DSP0283 6.11, Table 9 | Get Endpoint ID medium-specific byte | Done | Reserved; `ResponderConfig.Medium` left nil returns 0 |
| DSP0283 6.13 | Recovery commands and reset levels | Not implemented | `ERROR_UNSUPPORTED_CMD` |
| DSP0283 6.14, Table 10 | Control message timing | Defaults only | Same values as DSP0237; see `mctp` above |

Tested with a framing vector derived from DSP0283 Figure 5 and Table 7; DMTF ID, length and truncation errors, and
recovery at the next transfer; packets split across reads at every offset; USB packetization and zero-length packets
at 64 and 512 bytes; several packets in one full 512-byte USB packet as Linux sends them without spanning; multi-packet
messages in both directions between two `mctp.Endpoint`s without spanning, and with spanning at full and high speed up
to the 8183-byte transmission unit; 0 allocations for `Send` and `Receive`; `FuzzReader`; mutation testing (19
mutants, all caught); and a compile-time check that embedded-go-hal's `usb.Endpoint` satisfies `PacketReader` and
`PacketWriter`. Not yet tested on hardware or against Linux `mctp-usb`.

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

### `pldm`

| Clause | Subject | Status | Notes |
| --- | --- | --- | --- |
| DSP0240 2.3 | Reserved fields | Done | The reserved header bit is ignored when read and written as zero |
| DSP0240 2.7 | Ver32 encoding | Done | `Version` and its display form; ordering of versions is not implemented |
| DSP0240 8.1, Table 4 | Message header | Done | `Message`, `Header`; Rq, D, instance ID, header version, type and command |
| DSP0240 8.2, Table 5 | Generic completion codes | Done | `CompletionCode`; other values are parsed |
| DSP0240 8.3 | Dropped messages | Partial | `Message.Validate`, `Requester` and `Responder`; dropping an unsupported command or completion code is left to the handler and the caller |
| DSP0240 8.4.1 | Responder | Done | `Responder` remembers the last request of each peer and repeats its response, so it relies on a transport that keeps messages in order |
| DSP0240 8.4.2 | Requester | Done | `Requester`; one outstanding request per peer |
| DSP0240 Table 6 | PN1, PT2, PT3, PT5 | Done | No retry later than 4.9 s after the first try, before the responder may forget the request |
| DSP0240 Table 6 | PT1 | Left to the handler | A slow one answers `ErrorNotReady` |
| DSP0245 Table 1 | PLDM type codes | Done | Reserved values are parsed |

Tested with headers encoded by OpenBMC libpldm d83b4477 and vectors derived by hand from the clauses above, every type
and generic completion code, step tables with a fake clock for retries, timeouts and instance IDs, a simulated link that
loses, delays and repeats messages without reordering them, `testing.AllocsPerRun` (0 allocations outside `Init`),
`FuzzMessage`, `FuzzTerminus`, amd64 and 386 runs, and GOOS=tamago arm64/arm builds. Not yet run against another
implementation.

### `pldm/base`

| Clause | Subject | Status | Notes |
| --- | --- | --- | --- |
| DSP0240 9.1.1, Table 8 | SetTID | Done | |
| DSP0240 9.1.2, Table 9 | GetTID | Done | |
| DSP0240 9.2, Tables 10 and 11 | GetPLDMVersion | Done | `Responder` has one version per type and answers in one part; a requester joins the parts itself and checks the CRC-32 over the whole version data |
| DSP0240 9.3, Table 12 | GetPLDMTypes | Done | |
| DSP0240 9.4, Table 13 | GetPLDMCommands | Done | |
| DSP0240 9.5, Table 14 | SelectPLDMVersion | Not implemented | Command code only |
| DSP0240 9.6, 9.7, Tables 15-18 | Multipart transfer commands | Not implemented | Command codes only |

Tested with a payload of each request and response encoded by OpenBMC libpldm d83b4477, truncation at every offset,
trailing bytes, error responses, values that DSP0240 reserves, damaged version data, the discovery sequence of Figure 6
between a `Requester` and a `Responder`, every completion code the responder returns, `testing.AllocsPerRun`
(0 allocations for decode, encode and each command of the responder), `FuzzPayloads`, `FuzzVersionData`,
`FuzzResponder`, amd64 and 386 runs, and GOOS=tamago arm64/arm builds. Not yet run against another implementation.

### `pldm/bios`

| Clause | Subject | Status | Notes |
| --- | --- | --- | --- |
| DSP0247 8.12, Table 44 | GetDateTime | Done | The specification names no time zone; the package uses UTC |
| DSP0247 8.13, Table 45 | SetDateTime | Done | The application decides whether a peer may set its clock |
| DSP0247 other commands of Table 31 | BIOS tables and attributes | Not implemented | GetBIOSTable, SetBIOSTable and AcceptBIOSAttributesPendingValues are mandatory, so a terminus with only the date and time commands does not comply |

Tested with payloads encoded by OpenBMC libpldm d83b4477, fields out of range, digits that are not BCD, payloads of the
wrong length, a host that sets and reads the time through a `Requester` and a `Responder`, `testing.AllocsPerRun`
(0 allocations), `FuzzDateTime`, amd64 and 386 runs, and GOOS=tamago arm64/arm builds. Not yet run against another
implementation.

### `pldm/platform`

| Clause | Subject | Status | Notes |
| --- | --- | --- | --- |
| DSP0248 15.1.1, 18.6, Table 15 | PlatformEventMessage | Done | `Responder` receives events; the host side has the codec and `pldm.Requester`, not an event queue |
| DSP0248 15.1.2, 18.7, Table 16 | PollForPlatformEventMessage | Not implemented | Needed for events that do not fit one message |
| DSP0248 18.4, Table 13 | SetEventReceiver | Codec only | The address is checked for MCTP only; other transports define their own format |
| DSP0248 18.5, 18.8, 18.9 | GetEventReceiver, EventMessageSupported, EventMessageBufferSize | Not implemented | Command codes only; without a negotiated size, the limit is 256 bytes |
| DSP0248 18.10, Table 19 | SensorEvent | Done | All three kinds and all reading sizes |
| DSP0248 18.16, Table 26 | HeartbeatTimerElapsedEvent | Done | The application watches the interval and the sequence number |
| DSP0248 18.11-18.15, 18.17, 18.18 | Other event classes | Passed on | The application gets the data unchecked |
| DSP0248 19-24, 29, 30 | Sensors, effecters, PDRs | Not implemented | Without PDRs both sides have to agree on the sensor IDs |
| DSP0249 Table 7 | Boot Error Status, Boot Progress, POST Errors | Done | State sets 195, 196 and 198 |
| DSP0249 other state sets | | Not implemented | |

Tested with payloads encoded or decoded by OpenBMC libpldm d83b4477, vectors derived by hand from Tables 13, 19 and 26,
truncation at every offset, the ends of the range of every reading size, every completion code the responder returns, a
host that reports its boot progress while responses get lost, `testing.AllocsPerRun` (0 allocations for decode, encode
and the responder), `FuzzParse`, `FuzzResponder`, amd64 and 386 runs, and GOOS=tamago arm64/arm builds. Not yet run
against another implementation.
