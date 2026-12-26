# DMTF

Go packages for the binary protocols that the parts of a server use to manage each other:
MCTP, NC-SI, PLDM and SPDM. They have no dependencies, don't allocate while encoding or
decoding, and are meant for BMC firmware such as
[Cairn](https://github.com/kyanitecomputer/cairn), but work with any Go program.

> **Experimental.** MCTP and NC-SI are written and tested in simulation; neither has talked
> to real hardware yet. PLDM and SPDM are still to come.

This is an independent implementation, not affiliated with or endorsed by DMTF.

## Design

- One module, one package per protocol. Import only what you use; nothing is registered globally.
- No third-party dependencies, and no dependency on Kyanite `core`, `redfish`, the HAL, lneto or any SoC. Applications
  such as Cairn connect the protocols to hardware, network stacks and Redfish.
- Wire types are views over caller-owned byte slices, with explicit validation. Decoding and encoding do not allocate.
- Protocol engines take caller-supplied buffers, storage, time and transport. They start no goroutines, do not sleep,
  do not read the wall clock and do not panic on hostile input.
- Upper-layer protocols do not depend on MCTP. Their MCTP bindings live in a `mctp` subpackage (`ncsi/mctp`,
  `pldm/mctp`, `spdm/mctp`), so SPDM over PCIe DOE, for example, does not import the MCTP engine:

  ```go
  import (
      "src.kyanite.computer/dmtf/mctp"
      "src.kyanite.computer/dmtf/ncsi"
      ncsimctp "src.kyanite.computer/dmtf/ncsi/mctp"
  )
  ```

The full design is in [docs/architecture.md](docs/architecture.md).

## Packages

- `mctp`: the MCTP base protocol (DSP0236, DSP0239): packet header views, a `Fragmenter` that splits messages into
  packets, a bounded `Reassembler`, and an `Endpoint` that matches responses to the message tags it owns. Routing
  and bridging are not implemented yet.
- `mctp/control`: MCTP control messages (DSP0236 12, 13): the codec for the endpoint and bus owner commands, a
  `Responder` that answers them for an `Endpoint` (EID assignment, UUID, versions, message types) and a `Requester`
  that numbers requests and matches their responses.
- `mctp/smbus`: the SMBus/I2C transport binding (DSP0237): block write framing with PEC, and a `Port` that sends and
  receives packets through `Writer` and `Receiver` interfaces shaped like `i2c.Writer` and `i2c.TargetReceiver` of
  [embedded-go-hal#2](https://github.com/kyanitecomputer/embedded-go-hal/pull/2), which is still open and not on that
  repository's main branch, without importing it.
- `mctp/usb`: the USB transport binding (DSP0283), with and without packet spanning: header framing, a `Reader` that
  splits bulk transfers into packets, and a `Port` that sends and receives through `PacketWriter` and `PacketReader`
  interfaces matching the Kyanite embedded-go-hal `usb.Endpoint`, without importing it.
- `ncsi`: NC-SI control packet codec (DSP0222): every command of the management controller's startup, link,
  filter and statistics set, responses with reason codes, AENs, and a `Manager` that probes packages and channels,
  configures one for pass-through and watches its link. No I/O: the caller moves the packets.
- `ncsi/rbt`: the Ethernet framing of NC-SI over RBT (EtherType 0x88F8).
- `pldm`: PLDM message header view, validation and encoding; type codes, generic completion codes and the version
  encoding (DSP0240, DSP0245); a `Requester` with instance IDs, timeouts and retries; a `Responder` that dispatches
  by PLDM type and answers retries without running a command twice. No I/O: the caller moves the messages.
- `pldm/base`: payload codecs of the discovery commands SetTID, GetTID, GetPLDMVersion, GetPLDMTypes and
  GetPLDMCommands, and the responder for them (DSP0240).
- `pldm/bios`: GetDateTime and SetDateTime with their responder (DSP0247). The BIOS tables are not implemented.
- `pldm/platform`: platform events (DSP0248): SetEventReceiver and PlatformEventMessage with sensor and heartbeat
  events, the responder that receives events, and the boot related state sets (DSP0249).

The planned packages and their order are in [ROADMAP.md](ROADMAP.md).

## Standards

The specification revisions each package is written against, and what is implemented, are listed in
[docs/standards.md](docs/standards.md). How test vectors are sourced and which implementations are used for
interoperability testing is described in [docs/interop.md](docs/interop.md).

## Development

```sh
go test ./...
go vet ./...
go test ./mctp -run '^$' -fuzz FuzzPacket -fuzztime 30s
go test ./mctp -run '^$' -bench . -benchmem
```

Inside the Kyanite workspace checkout, set `GOWORK=off`: the module is standalone and the workspace `go.work` does not
list it.

The CI pipeline also runs the tests on a 32-bit target and builds the packages with the TamaGo compiler:

```sh
dagger call check
```

## Contributing

The [contributing guide](https://github.com/kyanitecomputer/.github/blob/main/CONTRIBUTING.md) applies to all Kyanite repositories.
Working with an LLM? [AGENTS.md](AGENTS.md) is written for it, and
[Using LLMs](https://github.com/kyanitecomputer/.github/blob/main/CONTRIBUTING.md#using-llms) has the
rules. Please report vulnerabilities [in private](https://github.com/kyanitecomputer/.github/blob/main/SECURITY.md).

## License

[Apache-2.0](LICENSE-APACHE) or [MIT](LICENSE-MIT), at your option.
