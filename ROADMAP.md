# Roadmap

Implementation status, by milestone. Each milestone is one or more focused pull requests. The design behind it is in
[docs/architecture.md](docs/architecture.md); specification revisions are pinned in
[docs/standards.md](docs/standards.md).

A box is ticked only when the item is implemented and tested as described in the
[minimum test matrix](docs/architecture.md#minimum-test-matrix). Hardware items need a recorded bench result in
[docs/interop.md](docs/interop.md).

## 1. Repository foundation and MCTP packet views

- [x] Module `src.kyanite.computer/dmtf`, no dependencies, licenses, README, ROADMAP, package docs.
- [x] Pinned specification revisions in `docs/standards.md`; test vector provenance rules in `docs/interop.md`.
- [ ] Dagger `check` (format, vet, race test, 386 test, TamaGo build). Written and type-checked; not yet run.
- [ ] Vanity import mapping for `src.kyanite.computer/dmtf` and a public repository.
- [x] MCTP transport header view: decode, validate, encode; special EIDs; message types (DSP0236, DSP0239).
- [x] Message type / IC byte of the first packet of a message.
- [x] Hand-derived vectors, truncation at every offset, fuzzing, zero-allocation tests.

## 2. Bounded MCTP data plane

- [x] Packetization of a message into caller scratch at a given transmission unit (baseline 64 bytes): `Fragmenter`.
- [x] Bounded reassembly keyed by message terminus (source EID or physical address, TO, tag) and ingress; sequence,
      SOM restart, transmission unit and timeout rules of DSP0236 8.6-8.10: `Reassembler`. Buffers of any size, and
      limits on what one neighbour's requests can hold, with one buffer kept for responses.
- [x] Tag allocation and expiry per peer; replies with TO cleared; reserved tags for request sequences; broadcast
      requests; requests by physical address.
- [x] Deterministic endpoint with caller-supplied time (`Endpoint`, `Expire`, `NextDeadline`). Transmit backpressure
      is left to the caller: a `Fragmenter` writes each packet to a caller buffer, which can be resent unchanged.
- [x] Two simulated endpoints exchanging messages over an in-memory link and a fake clock; exact transmission unit
      boundaries, interleaved peers, exhaustion and recovery.
- [ ] Routing between several ports and bridging (DSP0236 9), when a board needs it.

## 3. MCTP control, SMBus/I2C and USB bindings

- [x] Control message codecs: Set/Get Endpoint ID, Get Endpoint UUID, Get MCTP Version Support, Get Message Type
      Support, plus vendor defined message support, Resolve Endpoint ID, Get Network ID and Query Endpoint Advanced
      Capabilities; responder and requester (`mctp/control`).
- [x] Endpoint discovery: the Discovered flag, Prepare for Endpoint Discovery, Endpoint Discovery and Discovery
      Notify, for bindings that use them (USB, PCIe VDM).
- [ ] Bus owner EID assignment for downstream devices (static table first; SMBus ARP and UDIDs later).
- [x] DSP0237 framing and PEC; target-mode reception separate from controller transmission (`mctp/smbus`, shaped like
      the `i2c.Writer` and `i2c.TargetReceiver` interfaces of embedded-go-hal#2, which is still open); NACK retries
      (PN1).
- [ ] ASPEED I2C controller and target driver in aspeed-go implementing those interfaces; first exchange on hardware.
- [ ] Linux AF_MCTP adapter (host, separate from the bare-metal engine) and a hardware adapter; captured
      bidirectional control exchange.
- [x] DSP0283 framing with and without packet spanning; transfer splitting and USB packetization (`mctp/usb`, matching
      the embedded-go-hal `usb.Endpoint` packet methods).
- [ ] ASPEED vHub device driver in aspeed-go exposing an MCTP interface; first exchange with Linux `mctp-usb` and
      `mctpd` on the host.

## 4. NC-SI over MCTP control

- [ ] DSP0222 control packet view and checksum; DSP0261 message type 0x02 binding.
- [ ] Commands, responses, AENs, instance ID correlation.
- [ ] Read-only queries, capabilities, channel initialization subset, Get Supported Media.
- [ ] Real request/response with a recorded NIC, firmware and binding.

## 4a. NC-SI over RBT (management controller)

- [x] DSP0222 control packet codec: every command of the startup, link, filter and statistics set, responses with
      reason codes, AENs, OEM and raw commands.
- [x] `rbt` Ethernet framing.
- [x] `Manager`: probes packages and channels, configures one, polls the link, follows AENs, retries and backs off;
      deterministic with a caller-supplied clock.
- [ ] Real command/response with a network controller, recorded in [docs/interop.md](docs/interop.md).
- [ ] Hardware arbitration, delayed responses, VLAN filters in the manager.

## 5. Ethernet over MCTP

- [ ] Message type 0x03, 1518-byte nominal frames, flow control separate from NC-SI control.
- [ ] Ethernet device adapter in Cairn for lneto / `netdev.Ethernet`.
- [ ] Bidirectional Ethernet on an isolated network; control traffic still progresses under load.

## 6. PLDM base, monitoring and FRU

- [x] Common header, completion codes, type codes and version encoding.
- [x] Base discovery codecs: SetTID, GetTID, GetPLDMVersion, GetPLDMTypes, GetPLDMCommands.
- [x] Instance ID allocation, requester/responder, base discovery responder.
- [ ] DSP0241 binding.
- [x] BIOS date and time: GetDateTime, SetDateTime (DSP0247).
- [x] Platform events sent to a management controller: SetEventReceiver, PlatformEventMessage, sensor and heartbeat
      events, boot related state sets (DSP0248, DSP0249).
- [ ] Event polling and multipart events, CPER events.
- [ ] PDR repository, sensors, effecters, FRU transfer.
- [ ] Cairn mapping to Redfish providers (no import between the libraries).

## 7. PLDM firmware update

- [ ] Package parser, update agent and firmware device state machines, bounded chunk transfer, cancellation and
      error recovery.
- [ ] Cairn Redfish `UpdateService` backend with explicit staging, verification and activation policy.

## 8. SPDM and further bindings

- [ ] SPDM messages, negotiation, authentication and measurement requester; interoperability with libspdm.
- [ ] Secured sessions and secured messages over MCTP, after cryptographic validation and review.
- [ ] I3C and PCIe VDM bindings once hardware and peer firmware are verified.
- [ ] Bridging, RDE and other protocols only with a consumer.

## First release

- Dependency-free packet and message engine with bounded storage and deterministic tests.
- One physical or Linux message transport with documented limitations.
- A real NC-SI control round trip over MCTP.
- No dependency on core, redfish, any SoC, lneto or the HAL.
- Specification revisions and a supported command matrix in `docs/standards.md`.
- No claim of untested hardware or security support.

Ethernet pass-through is a separate milestone and is not implied by NC-SI control.
