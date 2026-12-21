# DMTF binary management protocols in Go

**Status:** Proposed architecture / implementation brief, 2026-12-02  
**Repository:** `github.com/kyanitecomputer/dmtf` (local repository; not yet published)  
**Module:** `src.kyanite.computer/dmtf` (vanity mapping to configure)  
**License:** Apache-2.0 OR MIT, matching Kyanite conventions  
**Primary target:** standard Go and TamaGo; portable to other embedded runtimes where feasible

Implementation status is tracked in [ROADMAP.md](../ROADMAP.md); pinned specification revisions are in
[standards.md](standards.md). Where this document and the specifications disagree, the specifications win.

## 1. Decision

Create one repository and one Go module for the binary management protocols MCTP, PLDM, SPDM and NC-SI, including NC-SI over MCTP and Ethernet over MCTP. Each protocol is an independently importable package. The project is an independent implementation, not an official DMTF project. Keep `redfish`, `core`, hardware drivers, and Kyanite application services in their existing repositories. Do not introduce a dependency on Kyanite's device microkernel, an RTOS, a specific SoC, or lneto in the protocol core.

The name `dmtf` matches the organization convention of short repository names and leaves room for additional binary management standards. `pmci` is more narrowly descriptive of MCTP/PLDM/NC-SI but less accurate for SPDM; `dmtf-go` is also reasonable, but redundant in the existing vanity namespace. Do not promise implementation of all DMTF standards. Describe the scope in the README.

### Evidence from existing repositories

| Repository | Observed role | Consequence |
| --- | --- | --- |
| [redfish](https://github.com/kyanitecomputer/redfish/tree/a0b6ab8aa8ff9c4139584b9ebe2045b6685e082b) | Standalone Go 1.26 module; no third-party dependencies; reflection-free generated models and opt-in registration, hardware provider interfaces, update backends and validator scripts | Keep separate; use as a precedent for portable protocol libraries and conformance testing |
| [core](https://github.com/kyanitecomputer/core/tree/74317203578f1d6a956f6b79eea9ff200cc7a147) | Shared device microkernel, including supervision, NATS, telemetry, generic FSM and configuration; go.mod declares Go 1.27 and third-party requirements | Application/runtime integration only; not a dependency of dmtf |
| [embedded-go-hal](https://github.com/kyanitecomputer/embedded-go-hal) | Portable hardware interfaces, including controller-side I2C transactions and Ethernet frame device | Match existing interface conventions at integration boundary, extend HAL where justified |
| [aspeed-go](https://github.com/kyanitecomputer/aspeed-go) | TamaGo ASPEED drivers; README anticipates MCTP/PLDM for AP-to-coprocessor communication | Hardware register access, interrupts and bus implementations belong here or in the relevant driver repo |
| [cairn](https://github.com/kyanitecomputer/cairn) | Bare-metal BMC application; target-specific wiring, shared application packages and core-based service supervision | Owns platform discovery policy, scheduling, Redfish mapping and device management |
| [schema](https://github.com/kyanitecomputer/schema) | Kyanite Protobuf API/messages and language bindings | Not a home for normative DMTF wire types or specifications |
| [scree](https://github.com/kyanitecomputer/scree) | Standalone embedded filesystem | Optional application storage backend; not a dependency of protocols |
| [.github](https://github.com/kyanitecomputer/.github) | Vanity paths, dual licensing, DCO, Dagger and contribution conventions | Follow these conventions |

The `embedded-go-hal` module path is `src.kyanite.computer/embedded-go-hal` in its README, the org profile and its `go.mod` (earlier revisions of `go.mod` declared `src.kyanite.computer/hal`). The protocol packages do not import the HAL either way; only application adapters do.

### Alternatives

| Option | Verdict |
| --- | --- |
| Put packages in core | Reject: couples independently reusable protocols to an application runtime and its release cadence |
| Merge redfish into dmtf | Reject: different stack, schema generator, dependencies and API/release lifecycle; existing boundary works |
| Separate mctp, pldm, ncsi, spdm modules | Defer: coordinated changes, tags, adapters and test fixtures would be harder during bring-up |
| One repo, multiple nested Go modules | Defer: useful for future independent version/security requirements, but avoid workspace and release complexity now |
| One repo, one Go module | Adopt; independent packages, shared conformance tooling and one development cycle |

Re-evaluate splitting SPDM if its cryptographic dependencies, audit/release process or transport diversity require independent maintenance. Split on a concrete need, not anticipated package size. Adding packages to a Go module does not automatically link them into a consuming binary; module metadata dependencies and toolchain minimum still matter to all consumers.

## 2. Scope and dependency direction

```mermaid
flowchart TD
  cairn[Cairn / other application] --> core[Kyanite core]
  cairn --> redfish[Redfish]
  cairn --> adapter[Platform and message adapters]
  adapter --> dmtf[DMTF protocol libraries]
  adapter --> hal[Hardware interfaces / drivers]
  adapter --> lneto[lneto / other Ethernet stack]
  dmtf --> stdlib[Minimal Go standard library]
```

The reusable protocols contain no Kyanite resource IDs, NATS subjects, telemetry exporters, board data, MMIO, interrupt registration, firmware signing policy, hardware probing, or Redfish schemas. The application maps protocol data to its own model. Redfish providers implement inventory, sensors and actions; its `update.Backend` / `Installer` / `Activator` contracts may be backed by PLDM firmware update in Cairn. Do not import Redfish in PLDM or vice versa. A separate generic bridge repository is only warranted if multiple consumers need it.

MCTP is a packet/message transport, not a stream and not IP. Do not force lneto's common network stack interface onto PLDM/SPDM. PLDM and SPDM codecs must be usable without MCTP, especially for SPDM over other bindings (DOE, TCP, etc.). NC-SI control codecs remain separate from its Ethernet pass-through adapter.

## 3. Proposed tree

Create only directories when their first implementation lands; this is the target structure, not an instruction to commit empty packages.

```text
dmtf/
  go.mod                         # no require entries initially
  README.md
  ROADMAP.md
  LICENSE
  LICENSE-APACHE
  LICENSE-MIT
  dagger.json                    # CI entry point (dagger call check)
  .dagger/                       # Dagger module; own go.mod, not part of the library
  doc.go                         # scope and architecture, no runtime facade
  docs/
    architecture.md
    standards.md                 # DSP versions, clauses, implementation status
    interop.md
  mctp/
    packet.go                    # borrowed packet view, 4-byte transport header
    message.go                   # message-type/IC and complete message metadata
    fragment.go                  # packetization with caller scratch
    reassembly.go                # bounded reassembly contexts
    endpoint.go                  # send/receive, tag ownership, dispatch, expiry
    route.go                     # add when multiple interfaces are needed
    control/                     # DSP0236 control command codecs and discovery
    smbus/                       # DSP0237 binding, PEC, addressing
    usb/                         # DSP0283 binding, transfer framing
    i3c/                         # DSP0233 binding
    pcie/                        # DSP0238 VDM binding
    ethernet/                    # DSP0261 type 0x03, Ethernet pass-through
  ncsi/
    frame.go                     # DSP0222 command/response/AEN payload view
    checksum.go
    command.go
    response.go
    channel.go                   # MC-side state and capabilities
    requester.go                # bounded transactions, retry and AEN handling
    mctp/                        # DSP0261 type 0x02; adapter to message transport
    # rbt/                       # optional future Ethernet sideband binding
  pldm/
    frame.go                     # DSP0240 common header; request/response
    requester.go
    responder.go
    base/                        # discovery, versions, types, commands
    platform/                    # PDRs, sensors, effecters, events
    fru/
    fwupdate/                    # package parser, UA/FD state machines, transfer
    mctp/                        # DSP0241 adapter
    # rde/                       # later, DSP0218, BEJ etc.
  spdm/
    frame.go
    requester.go
    responder.go
    transcript.go
    algorithms.go
    secured/                     # DSP0277, only after authentication is sound
    mctp/                        # DSP0275 / DSP0276 bindings
  internal/
    testutil/                    # test helpers, no production dependency
    # wire/                      # only if duplication actually warrants it
  examples/
    loopback/                    # host deterministic integration demonstration
    # linux/                     # host examples; separate module if nonstdlib needed
  testdata/                      # cross-protocol fixtures and provenance
```

Keep codecs and stateful engines in the same package initially where their APIs are small. Move to subpackages when the responsibilities or import graph require it. `mctp` must not import `ncsi`, `pldm`, `spdm`, `mctp/control` or bindings that themselves import `mctp`; the application composes them. Likewise, a child command package can import its protocol root; root packages must not import those children. Place dispatch or registration in the application or a composition package, not in the parent codec. Avoid cyclic `spdm`/`spdm/secured` dependencies; one direction only. Use explicit import aliases when needed (`ncsimctp`, `pldmmctp`, `spdmmctp`).

Don't add a public `common`, `transport`, `errors`, `fsm` or `utils` package before evidence of a shared stable abstraction. `internal/wire` may eventually provide small checked arithmetic helpers or cursor operations; no generic reflection-based codec framework.

## 4. Coding conventions and lneto patterns

Adopt lneto's borrowed-buffer frame representation, explicit validation, deterministic driving, and testability. Its Ethernet `Frame` wraps a byte slice and provides field getters/setters. Adapt rather than copy: lneto uses BSD-3-Clause, whereas new Kyanite code is dual-licensed. Preserve original notices for any reused third-party code and check license compatibility; prefer independently implemented code from the specifications.

- No third-party dependencies in the initial module. Use Go's `encoding/binary`, `bytes`, `errors` and appropriate standard-library crypto rather than custom machinery.
- No OS calls, `unsafe`, CGo, reflection, global mutable state, implicit goroutines, channels, internal sleeps or wall-clock calls in wire codecs and protocol engines.
- No heap allocation in validated packet decode/encode, fragmentation, reassembly and steady-state non-crypto transactions after initialization. This is a measured goal, not a promise about standard-library cryptography or all Go compilers.
- Caller supplies buffers, bounded table storage, monotonic ticks and transport. Use `Config` structs + explicit initialization; no functional options, `sync.Pool` or append-to-unbounded-buffer policy.
- Return typed/sentinel errors and protocol completion status separately. No panic on hostile input. Do not conflate an unsupported peer command with local malformed data, transport error or timeout.
- Single-owner engines. No concurrent or reentrant calls unless explicitly supported. Callbacks/outputs have documented lifetimes; application adapters serialize goroutines or interrupts. ISR only queues hardware work, not entire protocol processing.
- Explicit validation rules per revision. Check lengths, offsets, narrowing, reserved bits as specified, enum ranges, consistency, checksums and limits before indexing. Accept forward-compatible unknown values where required by the standard, not blanket rejection.
- Views borrow memory; no retaining pointers after callback return. A writable view mutates its backing slice. State-owning objects never alias ephemeral packet buffers across calls without an explicit ownership transfer/copy.
- Use fixed arrays where sizes are protocol-defined, caller-provided slices for configurable capacities, and explicit initialized/active states. `go test` fuzz malformed data and allocation budgets.
- No codegen initially for binary headers; manually authored masks and endian accessors are easy to audit. Generate large command/ID tables only once an authoritative machine-readable source and deterministic generator exist. Track source version and licensing. Do not repurpose the Redfish CSDL generator for unrelated binary formats.

### Example packet view (API sketch, not production implementation)

```go
package mctp

// Packet wraps the exact MCTP packet bytes (not link framing).
// Construct with NewPacket; the zero value is invalid.
// A Packet borrows b; callers keep b alive and unchanged while reading.
type Packet struct { b []byte }

const HeaderSize = 4

func NewPacket(b []byte) (Packet, error) {
    if len(b) < HeaderSize {
        return Packet{}, ErrShortPacket
    }
    return Packet{b: b}, nil
}

func (p Packet) Destination() EID { return EID(p.b[1]) }
func (p Packet) Source() EID      { return EID(p.b[2]) }
func (p Packet) SOM() bool        { return p.b[3]&0x80 != 0 }
func (p Packet) EOM() bool        { return p.b[3]&0x40 != 0 }
func (p Packet) Sequence() uint8  { return (p.b[3] >> 4) & 3 }
func (p Packet) TagOwner() bool   { return p.b[3]&8 != 0 }
func (p Packet) Tag() uint8       { return p.b[3] & 7 }
func (p Packet) Payload() []byte  { return p.b[HeaderSize:] }
```

DSP0236 notes that a transport binding may reposition the transport header sub-fields. The layout above (version, destination, source, flags/tag) is the one used by the SMBus/I2C, PCIe VDM and I3C bindings and by Linux; a binding with a different layout must translate in its own package rather than special-case `Packet`.

`ErrShortPacket` and `EID` are to be defined; add `Validate` for header version, payload length and other applicable constraints. Type/IC byte belongs to the first message fragment only; it is not an extra per-packet field. Fixed-offset getters are safe after a successful constructor for a fixed-size header. Variable-length accessors must validate bounds before use, not merely assume a fixed-size header validates the complete packet. Encoder writes into caller-provided exact slices, with capacity checks before mutation; prefer `Encode(dst) (n, error)` over allocating `AppendTo`.

## 5. MCTP layering and transport seam

Normative anchors: DSP0236 base, DSP0239 IDs/codes. Bindings DSP0237 SMBus/I2C, DSP0233 I3C, DSP0238 PCIe VDM, DSP0283 USB. Exact published revisions are pinned in [standards.md](standards.md); update that file before implementing against a newer revision. Do not claim latest-version compliance from document IDs alone.

| Layer | Owns | Does not own |
| --- | --- | --- |
| Binding | Medium-specific address/encapsulation, MTU, integrity (e.g. PEC), ingress identity | PLDM/SPDM/NC-SI semantics |
| Packet engine | Four-byte MCTP header, fragmentation/reassembly, sequence, EID and tag handling | Physical register access |
| Message engine | Type/IC metadata, dispatch, request/reply routing and expiry, bounded tags | Protocol command completion semantics |
| Upper protocol | Request IDs, command states, retries and completion, security or channel policy | Packet fragmentation |

Keep `EID` distinct from link address, MCTP network, and higher-layer identifiers. An initial single-interface endpoint can use static peer routing, but preserve ingress and network context at the boundary. An MCTP reassembly context must be keyed by source/destination, tag, ownership and relevant network/ingress identity, with special treatment of null/unassigned EIDs where required by the binding. Do not key by message type: continuation packets lack it. Support multiple in-flight assemblies, sequence rollover, expiry and resource limits. A fragment cannot extend a context for a different source. Apply the base spec's SOM/restart, length, ordering and fragment rules rather than inventing reliable-stream retransmission.

MCTP tags are only three bits. Allocate bounded tags within the relevant peer/network scope; handle exhaustion and timeout explicitly. A reply uses the originating tag and clears tag ownership, with correct return-path metadata. AEN and other unsolicited messages can originate new transactions; not every message expects a reply. Higher-layer retries must not collide with outstanding requests. IC indicates protocol-specific integrity data: preserve it and route validation to the correct handler; do not attach one generic CRC to every protocol.

### Candidate message boundary

```go
// Illustrative; finalize after a Linux and bare-metal round-trip.
type MessageMeta struct {
    Network     uint32
    Source      EID
    Destination EID
    Type        MessageType
    IC          bool
    Tag         uint8
    TagOwner    bool
    // Private or typed route/ingress handle may be needed.
}
```

The payload is the entire reassembled message body excluding the MCTP type/IC byte; preserve any protocol integrity trailer until verified. A Linux `AF_MCTP` adapter normalizes its socket API to this convention, including any type-byte handling and kernel-owned tag allocation. Do not assume Linux exposes raw per-packet metadata or application-controlled tag allocation in the same way as the bare-metal engine.

Design separate operations for originating a message and replying with the received transaction/route metadata. Do not require a fake synchronous `Send` + `Receive` pair for every protocol. Keep transport-facing interfaces small and consumer-owned. An initial deterministic endpoint loop can expose operations shaped like:

```text
Init(config, caller-owned state/storage)
AcceptPacket(ingress, packet, now) -> error
SendMessage(peer, type, IC, body) -> transaction or error
Reply(received metadata, body) -> error
Tick(now) -> expiry / pending work
NextPacket(dst) -> route, length, status
```

These are conceptual operations, not a frozen Go interface. If `NextPacket` produces a packet before a driver accepts it, define commit/ack or retained retry semantics so backpressure cannot lose fragments or advance state. Define who owns transmit buffers until completion. For receive delivery, an explicit synchronous handler or pull-based `NextMessage` with release semantics is fine; select after allocation/ergonomics tests. Avoid exposing borrowed internal buffers across reassembly-slot reuse. Tick units and rollover must be defined and tested. Keep timeout policy at the correct layer (reassembly, tag reservation, upper-protocol response).

### As implemented (milestone 2)

The data plane settled on the following shape; the conceptual operations above map onto it.

| Operation | API |
| --- | --- |
| Init | `Endpoint.Init(Config)`; the caller supplies reassembly buffers; tag and slot metadata are allocated once |
| AcceptPacket | `Endpoint.Receive(packet, from LinkAddr, now) (Message, bool, error)` |
| SendMessage | `Endpoint.Request(Route, type, IC, body, now) (Fragmenter, error)`; `ReserveTag` + `RequestTag` for sequences sharing a tag |
| Reply | `Endpoint.Reply(Message, IC, body, unit) (Fragmenter, error)` |
| Tick | `Endpoint.Expire(now)`, `Endpoint.NextDeadline()` |
| NextPacket | `Fragmenter.Next(dst) (n, error)`, `0, nil` when done |

Decisions, and where they came from:

- **Receive delivers synchronously.** A completed message is returned from the call that completed it. Its body
  aliases the packet (single-packet messages, no copy) or the reassembly buffer, and stays valid until the next call
  on the endpoint. There is no release step and no queue of completed messages; a layer that needs a message later
  copies its body (`Reply` needs only the other fields, so a copy of the `Message` without its `Body` can answer).
  Revisit if PLDM or SPDM need to hold several messages across calls.
- **No transmit queue in the endpoint.** A `Fragmenter` writes one packet per call into a buffer the caller owns and
  keeps nothing, so a packet the driver could not take is resent from the same buffer and backpressure cannot lose
  fragments. Fragmenters for different tags may be interleaved, which DSP0236 8.2 allows. This is the pull model of
  lneto's `Encapsulate`, without its layer recursion.
- **Transmission unit means packet payload**, as DSP0236 8.4.1 defines it. Linux's MTU includes the 4-byte header.
- **Time is passed in** as `Time` (monotonic nanoseconds) and configured as `time.Duration`. Deadlines are compared,
  never computed from a clock; `NextDeadline` lets a caller sleep until there is work. This follows the pure core of
  lneto's retransmission timer, without its stored clock function.
- **Tags** are allocated once per peer EID across all ports, as DSP0236 Table 1 identifies a message by source EID,
  tag owner bit and tag, once per physical address for null EIDs, and once per port for broadcasts. Flows that a
  response could be taken for share no tag number: on a port, a broadcast, the null EIDs and the EIDs exclude each
  other's numbers (a null EID flow and an EID flow whatever the address, since an EID's response is matched by port
  alone), so a response settles exactly one flow. Allocation rotates so a released tag is not reused at once (as
  mctp-rs does; Linux takes the lowest free tag). A response is accepted only on the port the request left through,
  which is stricter than the specification (see standards.md), and releases its tag unless the tag was reserved
  (Linux's preallocated tags) or the request was broadcast. Unreserved tags expire after 6 s (DSP0237 MT4), so a
  response that may take longer needs a reserved tag. Responses for tags not held, or held no longer, are dropped at
  their first packet, so they never occupy a reassembly buffer. The table is shared by all peers, and a request that
  cannot be sent releases its tag. `Route.Link` must be the link the peer answers on, and `ReleaseTag`,
  `RequestTag` and `ReserveTag` need the `Route` of the request.
- **Reassembly buffers are shared out, not handed to the first comer.** The total size of a message is unknown at its
  first packet, so a new message takes the largest free buffer and moves to a larger free one, with a copy, if it
  outgrows its own; it is dropped as too large only if no free buffer could hold it at either moment. Messages
  with the tag owner bit set, which are requests, may hold at most `MaxPerLink` buffers per neighbour (port and
  physical address, not source EID, which a neighbour writes itself) and never the last buffer when there are two
  or more, which is left for responses to our requests. With one buffer nothing is isolated; with two, responses
  are safe from requests; with three or more, one neighbour cannot keep every other neighbour's request out.
  Single-packet messages use no buffer. The guarantees and what they leave open are in the `ReassemblerConfig` doc.
- **One Endpoint per MCTP network.** An endpoint has one EID, one tag table and one set of buffers, and does not
  route. A bus owner on I2C that is also an endpoint on USB with an EID the host assigned needs two, each fed only
  its network's packets; otherwise a Set Endpoint ID from the host would change the EID used on I2C.
- **No state for received requests.** As in Linux, a responder replies from the received message's metadata.
- **Errors are drop reasons.** Every error from `Receive` names why a packet or message was dropped, and `Stats`
  counts them; none leaves the endpoint in a bad state. This is lneto's `ErrPacketDrop` convention made specific.
- **Bounded tables, linear scans.** Reassembly slots and tags live in small arrays searched linearly, like lneto's
  ARP cache and handler table; no maps, no eviction of live state.

The behaviours where Linux, mctp-rs and the ASPEED iRoT firmware differ from DSP0236 are listed in
[standards.md](standards.md#mctp). Not in the endpoint: routing between ports, bridging and transmission unit
discovery. Control messages are in `mctp/control`, on top of the endpoint.

### Memory policy

Use distinct bounded limits for RX assemblies, message bytes, routes, pending transactions and TX work. Defaults should be illustrative until measured on target. For example, four 2 KiB RX slots + two 2 KiB TX message slots require 12 KiB of payload backing alone; metadata, per-link packet scratch, SPDM workspace and application storage are extra. A 2 KiB profile handles nominal NC-SI pass-through, not arbitrary PLDM or SPDM messages. Reject oversize input predictably; do not silently truncate. Prefer separately budgeted control and Ethernet RX/TX queues or reservations to avoid starving management traffic, while respecting DSP0261 ordering rules.

## 6. NC-SI over MCTP: first end-to-end feature

Normative references: DSP0222 (NC-SI), DSP0261 (NC-SI over MCTP). Inspect DSP0261 sections 6-10, especially tables 5-10 (v1.3.0 was checked when this brief was written; v1.3.1 is pinned in standards.md). Support the MCTP binding directly; RBT is optional later.

| MCTP type | Use | Package |
| --- | --- | --- |
| 0x00 | MCTP Control | mctp/control |
| 0x01 | PLDM | pldm/mctp |
| 0x02 | NC-SI control | ncsi/mctp |
| 0x03 | Ethernet over MCTP | mctp/ethernet |
| 0x04 | NVMe-MI (future, NVM Express standard) | out of scope |
| 0x05 | SPDM | spdm/mctp |
| 0x06 | Secured messages | spdm/mctp + spdm/secured |
| 0x07-0x09 | CXL FM API, CXL CCI, PCIe-MI (DSP0239 1.12.0) | out of scope |
| 0x7E, 0x7F | Vendor defined (PCI, IANA) | application |

For NC-SI control, the MCTP body starts at the NC-SI MC ID, has no Ethernet wrapper, and retains the NC-SI payload padding and checksum field per DSP0222/DSP0261. Do not confuse that padding with Ethernet minimum-frame padding. Both DSP0261 types use IC=0. Commands and AENs use tag owner set; responses clear it. Ethernet pass-through uses tag owner set. Control and pass-through are separate message types; support for one does not prove support for the other. The nominal Ethernet payload must support 1518 bytes for a VLAN-tagged Ethernet frame without FCS, including both MAC addresses. Account separately for the MCTP type byte; support larger L2 tags if required. NC performs LAN-side FCS handling. Reference the normative tables for exact limits, padding and checksum semantics.

### Bring-up sequence (MC side)

1. Exchange MCTP control commands with a configured peer, discover EID/UUID and supported types as appropriate for bus owner vs endpoint roles; verify support for 0x02 and independently 0x03 on the selected binding.
2. Implement NC-SI common header, payload lengths, checksum and response/AEN validation. Match peer, IID, command/channel, and MCTP reply tag as applicable; distinguish AEN from solicited responses.
3. Implement capability/version and link status queries, then channel initialization/selection/enabling according to the DSP0261 applicable subset. Do not blindly replay a traditional RBT initialization sequence; package and channel mappings differ. Respect EID-to-channel mapping and supported media; implement MCTP-specific commands (e.g. Get Supported Media) as required.
4. Add MAC/filter and pass-through configuration for devices supporting 0x03. Deliver complete Ethernet frames to a network stack via `mctp/ethernet` rather than feeding Ethernet headers to `ncsi`.
5. Handle asynchronous link/medium-change notifications, timeouts, retry limits, flow control, message interleaving and transport changes according to the binding. No unrestricted retransmission of state-changing commands.
6. Demonstrate a real NC-SI request/response on a suitable NIC, then bidirectional Ethernet where firmware supports it. Failure to respond is a diagnostic outcome, not proof the codec or NIC supports the feature.

### lneto and HAL integration

The natural lneto integration is Ethernet over MCTP as an Ethernet device adapter, not direct injection into its IP stack. The current [netdev.Ethernet](https://github.com/kyanitecomputer/embedded-go-hal/blob/main/netdev/netdev.go) interface already has MAC address, `SendOffsetEthFrame`, `SetEthRecvHandler`, `EthPoll` and max frame size/offset methods. Implement a small adapter in Cairn first; it can queue TX messages and present reassembled RX frames. Establish correct link state, configured MAC, frame offsets, backpressure and callback/ownership semantics. Do not import lneto or HAL into the dmtf wire packages. Once API stability warrants it, an optional integration package/module can be extracted.

The current [i2c.Bus](https://github.com/kyanitecomputer/embedded-go-hal/blob/main/i2c/i2c.go) exposes controller-side addressed transactions. MCTP SMBus/I2C receives independent writes to a local target address, and generally needs both controller and target behavior (and relevant bus arbitration). A normal master `WriteRead` is not a request/reply MCTP exchange. Keep PEC and SMBus MCTP framing in `mctp/smbus`; raw hardware management remains with the driver.

**As implemented:** [embedded-go-hal#2](https://github.com/kyanitecomputer/embedded-go-hal/pull/2), still open and not on that repository's main branch, adds `i2c.TargetReceiver`/`i2c.Target` (receive whole write transfers addressed to the controller, plus `Listen`), `i2c.Writer` with `i2c.AsWriter(Bus)`, and the `ErrNACK`, `ErrArbitrationLost` and `ErrOverflow` sentinels. Whole transfers rather than per-byte events fit ASPEED's buffer/DMA target mode. `mctp/smbus` declares `Writer` and `Receiver` with the same method shapes using only built-in types, so HAL drivers are passed in directly while dmtf imports nothing from Kyanite; a compile-time check in a scratch module that imports both, against the branch of that pull request, confirmed the assignability; it holds for HAL drivers only once the pull request is merged. Retry classification is a `Port.Retryable func(error) bool` that the application fills with the HAL sentinels. The behaviour still needs confirming against a real ASPEED controller once aspeed-go has an I2C driver. I3C target/IBI and PCIe VDM routing/support require similar capability verification. Do not assume a controller or NIC exposes a usable hardware path just because a protocol is specified.

For ConnectX experiments, record NIC model, firmware, physical binding, discovered message types, EID/route information, direction and capture. Start with read-only discovery and status queries; separately prove TX, reply RX, AEN and Ethernet RX/TX. Do not claim support for ConnectX-6/7 on any particular medium without bench evidence.

## 7. PLDM and SPDM design

### PLDM

Start with DSP0240 (base), DSP0241 (MCTP binding), DSP0245 (IDs/codes). Common header and 5-bit instance IDs are separate from MCTP's 3-bit tag. Support requester/responder roles and enforce request/response correlation, datagram semantics where applicable, completion codes and per-type commands. Add base discovery first: GetTID, GetPLDMTypes, GetPLDMVersion, GetPLDMCommands, SetTID where appropriate. Then add DSP0248 platform monitoring/control, DSP0249 state sets, DSP0257 FRU and DSP0267 firmware update. Keep PDRs and multi-part transfers bounded, with explicit record and transfer handles; parse untrusted package data safely. Stream image chunks to/from caller storage interfaces rather than buffering entire firmware. Firmware update needs distinct update-agent and firmware-device roles, state transitions, cancellation/error recovery, verification and activation policy. Actual firmware authorization, flash writes and rollback policy are application concerns, not a generic wire codec decision.

### SPDM

Use DSP0274 base, DSP0275 MCTP binding, DSP0277 secured messages, DSP0276 secured messages over MCTP. No mandatory MCTP dependency in core SPDM. First implement one documented, interoperable version/capability/algorithm profile, with both handshake sequencing and exact transcript bytes validated against independent fixtures. Negotiate versions, capabilities and algorithms; retrieve and validate digests/certificate chains and verify challenge/measurement signatures as applicable. Separate negotiated state, trust anchors, credential lookup, RNG, and measurement provider. Cryptographic operations should rely on reviewed standard-library implementations where available. Hardware-backed `crypto.Signer`, injected entropy and explicit trust policy are natural seams. Keep certificate-chain and transcript storage bounded; measure crypto allocations separately. Do not promise zero allocations for crypto, ASN.1 or x509.

Only after authentication tests pass: implement session establishment, key schedule, negotiated secured messages, sequence/replay checks, key updates and teardown. No invented algorithms, nonce rules or trust shortcuts; do not silently downgrade, accept untrusted certificates, treat partial handshake as authenticated, expose plaintext from unauthenticated messages, or advertise unsupported capabilities. Handle version-specific transcript rules, response-not-ready, retry/error semantics and timeout. Avoid requiring a generic crypto-provider framework before concrete hardware needs; keep keys private, minimize copies and clear owned sensitive buffers best-effort (Go does not guarantee comprehensive memory erasure). Keep session ID/nonce/replay state distinct from MCTP routing/tags. Independent review is required before production security claims.

## 8. Testing and development

Follow [Kyanite contribution rules](https://github.com/kyanitecomputer/.github/blob/main/CONTRIBUTING.md): DCO `git commit -s`, conventional commits, SPDX headers, dual license, focused changes, Dagger pipeline. The `go` directive is 1.26 to align with redfish and HAL; Cairn currently builds with tamago-go 1.27.1, which accepts it. CI checks the packages with that TamaGo toolchain (`GOOS=tamago GOARCH=arm64`). No requirement for JSON v2 or the `core` toolchain version. Configure the vanity import mapping before public releases; do not use a committed local `replace` for standalone consumers.

```sh
go mod init src.kyanite.computer/dmtf
# Set the go directive explicitly after checking the chosen toolchain.
go test ./...
go vet ./...
go test -race ./...             # host toolchain, not TamaGo
# Add allocation and fuzz targets as the relevant packages land.
go test ./mctp -run '^$' -bench . -benchmem
go test ./mctp -run '^$' -fuzz FuzzPacket -fuzztime 30s
```

Add a Dagger `check` matching org conventions (format, vet, lint, test, build), plus native fuzz/coverage and separate TamaGo build/runtime smoke test. Verify dependency graph with `go list -m all` and `go list -deps` of representative tiny programs. Compare binary size when importing one codec versus an engine; ensure importing MCTP does not link SPDM or crypto by accident. Test on host amd64, arm64 and a 32-bit target to catch narrowing and overflow. Actual firmware compile and on-board test are separate gates.

### Minimum test matrix

| Component | Required coverage |
| --- | --- |
| Codec | Exact wire vectors, endian/masks, valid boundary lengths, encode/decode round trip, truncation at each offset, invalid values, no panics, no allocation |
| Fragmentation | Single packet, exact MTU boundaries, sequence rollover, multi-fragment reassembly, missing/duplicate/out-of-order fragments, invalid SOM/EOM, interleaved peers, destination/network isolation, limits, timeout recovery |
| Tags | Exhaustion, allocation scope, reply ownership, unmatched/late replies, reuse after expiry, unsolicited messages |
| Binding | SMBus address/length/PEC vectors, corrupt link frames, receive independent target write, hardware backpressure; binding-specific tests for I3C/PCIe |
| NC-SI | Command/response/AEN, checksum/padding, IID and peer mismatch, two message types, Ethernet with VLAN and no FCS, queue limits, ordering and flow control |
| PLDM | Base discovery, instance mismatch, completion codes, event flow, PDR/FRU transfers, firmware update failure/timeout/cancel and chunk bounds |
| SPDM | Negotiation failures, certificate/signature/trust failures, transcript known answers, capability downgrade, malformed data, session tampering/replay, rekey, expiry and teardown |
| Integration | Deterministic paired endpoints and fake driver, Linux AF_MCTP interop, libpldm/libspdm interoperability, physical NIC bench capture, TamaGo build/run |

Every feature must have an independently derived golden vector or relevant interop test, not just encode/decode self-consistency. Fuzz all parsing entrypoints; add stateful fuzzing with sequences of fragments/events, bounded capacities and deterministic time. Test exhaustion, error recovery, and no leakage of partially validated state. Use `testing.AllocsPerRun` and benchmarks after setup; specify compiler/runtime and test profile. Run security-sensitive code with negative vectors and independent known-answer tests. Keep captures sanitized and document provenance/spec version; never check in production secrets or private keys.

Use reference implementations as interoperability counterparts, not copied source: OpenBMC libmctp/libpldm, DMTF libspdm, Linux AF_MCTP, and CodeConstruct's prototype. Keep GPL-derived code out of the dual-licensed implementation; use independently written code and reviewed fixture provenance. Host test tools with dependencies may live in a separate test/tool module when needed. Native Linux sockets can establish upper-layer interoperability but cannot validate the bare-metal fragmentation implementation if the kernel performs reassembly; test both layers separately.

## 9. Implementation roadmap

This is the original plan. Progress is tracked in [ROADMAP.md](../ROADMAP.md), which takes precedence.

### PR 1 — Repository foundation + packet views

- [ ] Create repo, vanity import mapping, minimal go.mod and package docs, README, ROADMAP, licenses, DCO/CI conventions.
- [ ] Pin DSP0236/DSP0239/DSP0237/DSP0222/DSP0261 revisions in standards.md; list supported/unsupported features rather than claiming broad compliance.
- [ ] Implement MCTP transport header and message-type/IC parsing. Table-driven vectors, malformed-packet fuzz, allocation tests, encode accessors. No hardware dependencies.

### PR 2 — Bounded MCTP data plane

- [ ] Implement segmentation and bounded reassembly, caller storage, sequence checks, deterministic expiry, multiple in-flight peers, backpressure.
- [ ] Implement tag allocation and request/reply/unsolicited message handling with correct metadata.
- [ ] Demonstrate two simulated endpoints exchanging messages with a fake binding and clock. Test exact MTU boundaries and independent peer isolation.

### PR 3 — MCTP control and SMBus/I2C

- [ ] Implement required control commands: Get/Set Endpoint ID according to roles, Get Endpoint UUID, Get MCTP Version Support, Get Message Type Support.
- [ ] Implement DSP0237 framing/PEC and link addressing; separate target reception from controller transmission.
- [ ] Host/Linux and hardware adapters, capture and document bidirectional MCTP control. Do not block host codec development on target driver availability.

### PR 4 — NC-SI over MCTP control (first useful feature)

- [ ] DSP0222 common frame/checksum plus DSP0261 type 0x02 binding; command, response, AEN and correlation.
- [ ] Minimal read-only queries and capabilities; applicable initialization/channel state machine, MCTP-specific media discovery.
- [ ] Real NC-SI request/response with known-good NIC/binding; record firmware and limitations.

### PR 5 — Ethernet over MCTP and network integration

- [ ] Type 0x03, nominal 1518-byte Ethernet frame, separate flow-control/backpressure from control while observing ordering rules.
- [ ] Cairn Ethernet-device adapter for lneto/HAL; verify MAC/filter configuration and bidirectional Ethernet, e.g. ARP/IP traffic on an isolated lab network.
- [ ] Validate that management commands and unsolicited events still progress under Ethernet load.

### PR 6 — PLDM base, monitoring and FRU

- [ ] Header, instance IDs, requester/responder, base discovery and MCTP adapter.
- [ ] PDR repository, sensors/effecters, event handling and FRU transfer.
- [ ] Cairn maps to Redfish via its existing providers; no cross-import from protocol libraries.

### PR 7 — PLDM firmware update

- [ ] Package parser, update agent/device state machine, bounded chunk transfer and cancellation/error recovery.
- [ ] Implement Cairn Redfish update provider with explicit staging/verification/activation policy and test failure handling.

### PR 8+ — SPDM and additional bindings

- [ ] SPDM wire messages, negotiation and authentication/measurement requester with independent interoperability tests; responder as required.
- [ ] Secure sessions and secured MCTP only after cryptographic validation and review.
- [ ] I3C/PCIe VDM support when hardware interfaces and peer firmware are verified; these can be advanced earlier in parallel with NC-SI if needed for the real NIC.
- [ ] Evaluate bridging, USB, RDE and additional protocol families only when there is a consumer and a clear license/spec boundary.

## 10. Open decisions and acceptance criteria

Proposed defaults, not user-confirmed API commitments:

- Repository name `dmtf`; module `src.kyanite.computer/dmtf`; one module, no public root facade. Confirm vanity path and initial Go directive.
- Start with one local endpoint, static routing and bounded multiple RX contexts. Bus owner/discovery expansion and bridging follow real needs.
- Start with NC-SI management-controller requester and MCTP binding; conventional RBT and NC-side emulator are secondary.
- Choose concrete message delivery/transport interface only after two endpoints and an AF_MCTP adapter are exercised. Resolve reply path representation, tag ownership, TX commit semantics, and borrowed lifetimes before freezing APIs.
- Choose NC-SI binding priority (SMBus/I2C or PCIe VDM/I3C) from available bidirectional hardware; actual ASPEED driver support and ConnectX firmware capabilities are not verified here.
- Select SPDM version/algorithm set from peer support and crypto review; no production security claims until independently validated.
- Decide whether any Linux/HAL/lneto adapter warrants a separate module once concrete dependencies appear; Cairn-local integration initially.

First release acceptance: dependency-free packet and message engine with bounded storage and deterministic tests; one implemented physical or Linux message transport with documented limitations; a real NC-SI control round trip over MCTP; no implicit dependencies on core, redfish, SoC, lneto or HAL; spec revision and supported command matrix; no claim of untested hardware or security support. Ethernet pass-through is a distinct follow-up milestone, not implied by NC-SI control success.

## 11. References

- [Kyanite organization conventions](https://github.com/kyanitecomputer/.github/blob/main/profile/README.md), [contribution guide](https://github.com/kyanitecomputer/.github/blob/main/CONTRIBUTING.md), [security policy](https://github.com/kyanitecomputer/.github/blob/main/SECURITY.md).
- [Redfish package design and README (inspected commit)](https://github.com/kyanitecomputer/redfish/blob/a0b6ab8aa8ff9c4139584b9ebe2045b6685e082b/README.md), [update API](https://github.com/kyanitecomputer/redfish/blob/a0b6ab8aa8ff9c4139584b9ebe2045b6685e082b/update/update.go), [core README (inspected commit)](https://github.com/kyanitecomputer/core/blob/74317203578f1d6a956f6b79eea9ff200cc7a147/README.md), [core FSM design](https://github.com/kyanitecomputer/core/blob/74317203578f1d6a956f6b79eea9ff200cc7a147/fsm-embedded-architecture.md).
- [lneto](https://github.com/soypat/lneto), [Ethernet Frame API](https://pkg.go.dev/github.com/soypat/lneto/ethernet).
- [DMTF PMCI standards catalog](https://www.dmtf.org/standards/pmci), [DMTF SPDM standards](https://www.dmtf.org/standards/spdm).
- [DSP0261 v1.3.0, 2023-08-25](https://www.dmtf.org/sites/default/files/standards/documents/DSP0261_1.3.0.pdf), especially sections 6-10 and tables 5-10 (pp. 25-27 checked visually). Confirm current published revisions before implementation.
- [Linux MCTP socket documentation](https://docs.kernel.org/networking/mctp.html), [CodeConstruct/mctp-ncsi prototype](https://github.com/CodeConstruct/mctp-ncsi).
- [OpenBMC libmctp](https://github.com/openbmc/libmctp), [OpenBMC libpldm](https://github.com/openbmc/libpldm), [DMTF libspdm](https://github.com/DMTF/libspdm).
- [DMTF copyright policy](https://www.dmtf.org/about/policies/copyright). Attribute normative material and verify rights before vendoring specifications, tables or fixtures.

This is a design starting point. It records intent, not implemented or validated behaviour; see ROADMAP.md for what has landed and how it was tested.
