# Changelog

All notable changes to `godevccu` are documented here. The format
follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and
the project follows [Semantic Versioning](https://semver.org/).

The public API surface is `pkg/godevccu`. Anything under `internal/`
is excluded from the stability promise.

## [Unreleased]

## [0.19.0] - 2027-01-01

### Changed

- `sukramj.dev/go-hmrpc` v0.3.0 → v0.5.0.
- **A state file that is damaged, empty or not readable ends `Start`**
  with an error that names it; it was taken for "nothing kept" and then
  overwritten at the stop. Remove the file to start afresh. `Stop`
  returns an error when a file cannot be saved.
- With `Persistence` and `InterfacePorts` every interface keeps its
  state in a file of its own (`paramsets_db-HmIP-RF.json`). They shared
  one, and the shared endpoint replaced the interfaces' values and
  clients at every stop. The values of the common file are taken over
  once.
- `Stop` gives the calls in work 5 s in all, not per server, and closes
  what is open after that. The state is saved before that wait too.
- The command removes the `-ports-json` file of an earlier run before it
  starts, and a second SIGINT or SIGTERM ends it at once.
- `litefake.Fake.Calls` keeps the newest 10,000 requests.

### Fixed

- State files are replaced, not written in place: a full disk or a kill
  leaves the former state.
- A `Start` that fails gives back the ports of every server it had
  started.
- `SetReady(true)` reaches the interface listeners; with `StartNotReady`
  they answered 503 for good.
- `Stop` no longer waits for an `OnSetValue` hook that asks for `RPC()`,
  nor for a call an injected fault holds over TLS or a waiting
  `ValueChange.poll` over HTTPS. `Fake.Close` does not wait for a held
  call either.
- An interface whose ports cannot all be bound again stays stopped, and
  resumes once they are free; it came back half.
- With `BatchEvents` no events go to a client that was replaced, and no
  delivery starts after the stop.
- Expired JSON-RPC sessions are dropped at the next login.

## [0.18.0] - 2026-12-30

### Added

- `litefake` models `VALUE_KNOWN` on the Logic add-on's system values,
  as lite-addon-logic `v1.0.0-beta.15` does: a variable keyed
  `alarm-messages`, `service-messages`, `duty-cycle`, `sun-azimuth` or
  `sun-elevation` must be a number, is read-only and carries
  `VALUE_KNOWN` (`BOOL`, read and event) in its paramset description;
  each of its `VALUE` events is followed by `VALUE_KNOWN` in the same
  `system.multicall`, `getValue` answers whether it is known, and a
  known value set again unchanged is no event. Without a `Value` it
  starts not known (reads 0), except the number of alarm messages.
  `Fake.ForgetLogicValue` makes the sun's position not known again
  (`VALUE` 0, `VALUE_KNOWN` false); `Fake.LogicValue` answers nil for a
  value that is not known. The `LogicSystem*` constants name the keys.

### Changed

- `sukramj.dev/go-hmrpc` v0.2.12 → v0.3.0. The XML-RPC server answers a request that
  carries an `Origin` or a `Sec-Fetch-Site` header with HTTP 403, a request
  that does not decode with HTTP 400, and an answer above 10 MiB with a fault.

## [0.17.0] - 2026-12-14

### Added

- The system-variable description script (`get_system_variable_descriptions.fn`)
  answers `last_write_age_seconds` per variable: the whole seconds since its
  last write, as the CCU's `system.Date("%s").ToInteger() - TimestampSeconds()`
  gives it, or -1 for a stamp of 0. A client places the write on its own clock
  without trusting the CCU's.

## [0.16.2] - 2026-12-13

### Changed

- Go 1.27.5 (`go.mod` and the workflows).
- `sukramj.dev/go-hmrpc` v0.2.6 → v0.2.12.

## [0.16.1] - 2026-12-06

### Changed

- `litefake`'s metadata change stream delivers a revision whole or
  not at all, as occulited `201da94` (openccu-lite 2.2.0-rc.1) does:
  a subscriber whose queue cannot take every event of the next
  revision gets one `{"kind":"resync","revision":N}` for it and its
  stream ends, instead of losing the events that did not fit. The
  retained log drops a revision whole when trimming cuts into it.
  `DefaultMetaQueue` is now `DefaultMetaLog + 1` (1001, was 64).
  `DeviateMetaDropEvent` still models an older box's revision gap.

## [0.16.0] - 2026-12-05

### Added

- `litefake` models add-on interfaces and the Logic add-on: an
  interface row carries `addon` (occulited `818ea22`), `Options.Logic`
  starts the box with the Logic interface process, and
  `Fake.AttachLogic` / `Fake.DetachLogic` install and remove it at
  runtime with `interface` `added` → `up` and `removed` on the stream.
  The process serves the add-on's devices (`LOGIC-VARIABLE`,
  `LOGIC-PROGRAM`, values on `:1`, `LOGIC_REGA_ID` /
  `LOGIC_REGA_SERIAL` / `LOGIC_DESCRIPTION` on imported objects),
  reads, checked writes, events, `updateDevice` on an origin change
  and names in the metadata store, as lite-addon-logic `0581dfb`
  does. Knobs set values, `ACTIVE` and `LAST_RUN`; programs are not
  evaluated. See `pkg/litefake/CONTRACT.md`.

### Changed

- The fake's callback endpoint follows the interface list, so an
  interface added while the fake runs gets one.

## [0.15.0] - 2026-12-04

### Added

- JSON-RPC `ValueChange.subscribe`, `poll`, `getValues` and
  `unsubscribe`: long polling of system variable value changes, as
  OpenCCU-Base 29a8db15 (not yet in an OpenCCU release) offers them.
  Shapes, error codes (404/406/409), the 16-client limit, the 499-change
  buffer with `lost`, session binding and the poll timing follow a
  measurement on a CCU 3.89.14.20261204 with ReGaHss R1.00.0388.0279; the expiry rule is a
  stricter simulator choice. Served by default;
  `Config.DisableValueChange` (CLI `-value-change=false`) leaves them
  out, as on a CCU without them. See `DOCUMENTATION.md`.
- Error codes a handler raises as CCU codes pass through both error
  models unchanged.

### Fixed

- `SysVar.setEnum` stores the new value list; it only echoed it back.
- **Default behaviour change:** `Session.renew` keeps the session id
  (and touches the session); it minted a new id and dropped the old one
  while answering `true`, so a client went on with a dead id. On a CCU,
  a ValueChange client stayed usable after `Session.renew`.

## [0.14.0] - 2026-12-04

### Changed

- **Breaking:** the XML-RPC and BIN-RPC wire layer is now the module
  `sukramj.dev/go-hmrpc` (v0.2.6, a new direct dependency, MIT); godevccu's own `internal/xmlrpc` and
  `internal/binrpc` are gone. `godevccu.Fault` is now an alias of
  `hmrpc.Fault`, whose `Code` is an `hmrpc.FaultCode` and whose
  `Error()` reads `fault <code>: <message>`.
- The wire follows the CCU more closely: XML-RPC answers and callbacks
  are ISO-8859-1 (declaration and `Content-Type`); a character outside
  ISO-8859-1 goes out as a numeric character reference (`&#8364;`), so a
  string a client stored in UTF-8 still comes back intact. Integers are `<int>`, a whole double keeps
  its `.0`, `system.listMethods` lists `system.methodSignature`, a void
  result inside `system.multicall` is `true`, and the BIN-RPC listener
  serves several requests per connection.
- A callback receiver is dropped only when it cannot be reached or the
  connection breaks; an HTTP error status or an undecodable answer
  keeps it registered.
- JSON-RPC `system.listMethods` takes each method's level and text from
  go-hmrpc's method catalogue (generated from the CCU's `methods.conf`);
  only godevccu's four extension methods keep their own. The answers are
  unchanged: the old table matched the catalogue entry for entry.
- `pkg/litefake` takes the scope names, the scope implications and the
  error codes the client branches on from go-hmrpc's `occulited` package.

### Added

- `VirtualCCU.SetDeviceFirmware(address, installed, available)` stages a
  device's `FIRMWARE` and `AVAILABLE_FIRMWARE`, so a test can make a newer
  firmware available (#52).
- `internal/virtualccu` runs go-hmrpc's conformance checks against the
  simulated HmIP-RF and BidCos-RF processes. The methods godevccu lists
  beyond what the CCU's processes serve are declared there.

### Fixed

- A simulated firmware update (lifecycle on) now moves the device's
  `FIRMWARE` to its `AVAILABLE_FIRMWARE` when it reaches `UP_TO_DATE`; the
  description and `listDevices` kept the old version before (#52).
- With `Realism.BatchEvents` on the BIN-RPC (CUxD) transport, a batch of
  events went out as a `system.multicall` whose only sub-call was another
  `system.multicall`; it is now wrapped once.
- With `Realism.BatchEvents`, a receiver that accepted a batch of
  events was dropped right after it; it now stays registered.

## [0.13.0] - 2026-11-26

### Changed

- **Breaking:** the module path is now `sukramj.dev/godevccu` (was
  `github.com/SukramJ/godevccu`). Update imports and `go.mod`; the vanity
  path resolves to the same repository.

## [0.12.0] — 2026-11-12

### Added

- **`RPC().UpdateDevice(ctx, address, hint)`** pushes an `updateDevice`
  system event to every registered callback receiver, beside the
  existing `ReplaceDevice` and `ReaddedDevice` pushes.
- **litefake: the stream passes on the hint and names the replaced
  device.** An `updateDevice` message carries `hint` as the interface
  sent it, a `replaceDevice` message `old` and `new` beside
  `addresses`, as the box does since occulited `2fc25cb`.
- **litefake: the `firmware` stream message.** `PublishFirmware(iface,
  address, updateState)` puts one on the stream; it is filtered by
  address like an event (occulited `11bed1d`).
- **litefake: add-on notices.** `GET`, `PUT` and `DELETE
  /api/system/v1/addon-notices` with the add-on's control token as a
  Bearer (`DefaultAddonControlToken`; `SetAddonControlToken` replaces it
  as a restart of the box's service does): a notice is posted (201),
  replaced (200, its first posting time kept) and cleared, an unknown
  field is 400, a broken rule 422 naming the field, the twenty-first
  notice 409 (occulited `5783ccd`). `AddonNotices`, `AddonNoticePuts`
  and `DropAddonNotices` are for a test's assertions.
- **litefake: `/api/meta/v1/version` names the interfaces.** The open
  version document carries `interfaces`, the names lite-rpc offers,
  sorted (occulited `9ee3588`); `DeviateVersionNoInterfaces` leaves the
  member out, as a box from before it does.
- **litefake: the paramset description route.** `POST
  /api/rpc/v1/paramsets/{interface}` answers the descriptions of up to
  2000 addresses at once as `{keys, paramsets, errors}`, each description
  once by its key (occulited `2d9c804`); `DeviateNoParamsetsRoute`
  answers 404, as a box from before the route does.
- **litefake: one system update at a time.** `SetUpdateBusy` puts an
  update in flight: `GET /system-update` reports it as `busy`, and
  download and install answer `409 busy` with its phase and file as the
  detail (occulited `7b69d5e`).

### Changed

- **litefake: a restore needs `confirm: true`.** `POST
  /api/system/v1/restore/apply` without it answers `400 confirm` and
  applies nothing, as the box has done since occulited `6826b85`. A
  client that sent `{file}` alone passed against the fake and was
  refused by a box.
- **litefake: a restore takes an openccu-lite backup alone.** The
  restore check reports what the file is (`backup: {kind, system,
  version}`, `null` for a file that is no archive), and
  `restore/apply` refuses a CCU's backup or a non-archive with `422
  not_openccu_lite`. `CCUBackupBlob()` is such a backup for tests; the
  fake's own backup now carries a `LITE=` line in `firmware_version`.

## [0.11.0] — 2026-11-05

### Added

- **HmIP-BDT-I.** The wall dimmer with an extra input on channel 3
  (`MULTI_MODE_INPUT_TRANSMITTER`) has 8 channels instead of the
  HmIP-BDT's 7, so its dimmer channels sit one higher (transmitter 4,
  virtual receivers 5-7, week profile 8). Data from a device export.

### Security

- Built with Go 1.27.3, which fixes GO-2026-6809 (crypto/x509).
  `go.mod` targets Go 1.27.3, so a consumer module has to be on Go
  1.27.3 or newer.

## [0.10.1] — 2026-10-15

### Fixed

- **An HmIP ENUM written by its label is stored as that label's slot.**
  A parameter whose MIN is a string (the HmIP-BSL's `COLOR`: `BLACK` …
  `WHITE`) is string-based, and clients write the VALUE_LIST entry
  itself — aiohomematic's `_enum_value_is_index` rule, openccu-loom's
  `EnumWireValue`. The simulator converted every label numerically and
  silently stored 0, the first slot, so a `COLOR=GREEN` write became
  `BLACK` and a test reading the CCU side could not tell a landed write
  from a dropped one. The label now becomes its index in the stored
  paramset (the value the CCU reports back) and a label outside the
  VALUE_LIST is refused as an invalid value. Index writes are unchanged.

## [0.10.0] — 2026-10-15

### Added

- **2-channel HB-LC-Bl1-Velux.** The AskSin firmware of this homebrew
  Velux actuator builds as a 1- or a 2-channel device under the same
  TYPE. The 2-channel variant (two `BLIND` channels) is added as
  `HB-LC-Bl1-Velux-2ch.json` next to the existing 1-channel file; the
  device keeps reporting `HB-LC-Bl1-Velux`. The filename is only the
  catalogue key, so pass `HB-LC-Bl1-Velux-2ch` to restrict a run to
  this variant. Data from a device export
  (SukramJ/aiohomematic#3447).

### Security

- Built with Go 1.27.2, which fixes Go standard-library vulnerabilities
  (net/http and HTTP/2, crypto/tls, net/textproto, html/template).
  golangci-lint v2.14.0 (reads Go 1.27.2's export data).

## [0.9.0] — 2026-10-03

### Changed

- **BREAKING (`pkg/litefake`):** heating groups answer members the way
  an openccu-lite box does. `members`, `former_members` and
  `devices_to_configure` are objects (`{id, serial, type}`) instead of
  bare ids; a create and an update answer the group's detail plus the
  members as `devices_to_configure`; the detail carries
  `device_name` as `<name> <device>`, every offered type as
  `{id, label}` and no `type_label`; the type labels are the box's
  (`Heating_Control`, `HmIP-Heizungssteuerung`). The candidates of a
  group type are seeded with the new `Options.GroupCandidates`; a
  member that is no candidate is dropped without an error, as on a
  box, and a channel that belongs to a group is listed as `leftover`.
  A test that created a group with an arbitrary member id now has to
  seed that id as a candidate. Read and written on a box on
  2026-10-03; `CONTRACT.md` records the observations.

- **Requires Go 1.27.1.** `go.mod` targets Go 1.27.1 and CI and release
  builds use it, the same patch release openccu-loom builds with.

## [0.8.0] — 2026-10-02

godevccu is now the reference implementation and maintains its own
device data. pydevccu is archived; no behaviour or data is taken from
it any more.

### Changed

- **BREAKING:** Homegear-mode `getVersion` reports `godevccu-<version>`
  instead of `pydevccu-0.2.0`, and `hmconst.PydevccuVersion` is removed.
  Clients that detect the simulator by the `pydevccu` substring must
  look for `godevccu`.
- Documentation describes godevccu as the reference implementation;
  pydevccu is only named as the origin of existing behaviour.

### Removed

- `make data` and `script/copy_data.sh`: the device and paramset
  descriptions in `internal/embed/data/` are maintained in this
  repository. Add a device in the format of Homematic(IP) Local's
  `export_device_definition` ZIP.

## [0.7.0] — 2026-10-02

### Changed

- **Requires Go 1.27.** `go.mod` targets Go 1.27 and CI builds with it;
  a consumer module has to be on Go 1.27 or newer. golangci-lint is now
  installed from source in CI, because the prebuilt binary is built with
  an older Go and refuses a module that targets a newer one.

### Fixed

- **litefake: a refused login answers like the box.** `POST /api/auth/v1/login`
  with an unknown user or a wrong password now answers
  `401 {"error":"invalid-credentials","message":"invalid credentials"}` — the
  answer observed on a real openccu-lite box (1.0.0-dev.32), identical for both
  cases. litefake answered the generic route error `unauthenticated`, so a client
  could not be tested against telling a refused login apart from a missing
  session. The contract records it (CONTRACT §A.2).

## [0.6.0] — 2026-10-01

### Added

- CLI: `-devices` restricts the loaded device types outside lite mode
  (the library already had `Config.Devices`).

## [0.5.0] — 2026-10-01

Scenario API and interface-process behaviours modelled on
[hm-simulator](https://github.com/hobbyquaker/hm-simulator) by Sebastian
Raff (MIT) — thanks for documenting what rfd and hmipserver actually
answer. Every behaviour below that concerns the CCU comes from that
documentation and was not measured for godevccu; `DOCUMENTATION.md`
lists the source of each.

### Added

- **Fault injection**: `VirtualCCU.InjectFault(iface, FaultRule)` makes
  the next calls of a method answer a fault, answer late, never answer,
  or close the connection — on XML-RPC, its TLS twin and BIN-RPC alike;
  `ClearFaults` drops the rules and releases held calls.
- **Interface restarts**: `DropConnection`, `StopInterface`,
  `StartInterface(iface, forgetClients)` and `RestartInterface` stop an
  interface process (its port refuses connections) and bring it back on
  the same port, forgetting its clients or calling them back
  (`system.listMethods` on BidCos, then `listDevices`).
- **Introspection**: `WriteLog` (every client `setValue`/`putParamset`
  over XML-RPC, BIN-RPC and JSON-RPC, with rejected parameters and the
  fault) and `CallbackLog` (every call to a client with sent/answered
  time), `ConfigPending`, `PoisonedChannels`, `Ports`.
- **Control port**: `VirtualCCU.ControlHandler()` serves the scenario
  API as `POST /scenario/<call>`; the CLI exposes it with
  `-control-port`. `-ports-json <file|->` writes the bound ports once
  every server listens; port `0` now lets the system pick; `-realism`
  and `-interfaces Name=port,…` reach the realism preset and the
  separate interface listeners from the command line.
- Realism fields: `InitSemantics` (init keyed by exact url,
  `deleteDevices` before `newDevices`, VERSION diff, HmIP resend),
  `MasterModel` (rfd's and hmipserver's MASTER write models with sticky
  and queued `CONFIG_PENDING` and poisoned channels), `InterfaceQuirks`
  (no PONG from hmipserver, derived `getServiceMessages` with rfd's
  `""`, `SENDER_BROKEN` on rfd's unfiltered `getLinks`, rfd's metadata
  faults) — all three part of `RealismCCU()` — and
  `ServiceMessagesFault`, which stays out of the preset.

### Fixed

- Re-registering or removing a client now stops its batched-event
  dispatcher; before, a client re-registered under the same interface id
  with a new url kept receiving batched events at the old url.

### Changed

- Persisted init registrations (`PersistInit`) are written as a list of
  `{interface_id, url}`; the earlier map format is still read.
- The `Realism.FaultCodes` doc comment listed codes that did not match
  `internal/ccu/faults.go`; it now names −2/−3/−5 as implemented.

## [0.4.0] — 2026-10-01

### Added

- `pkg/litefake` models the box's auth mode off (CONTRACT.md §A.2,
  expanded from the openccu-lite security documentation):
  `Options.AuthOff` and the knob `Fake.SetAuthOff` make
  `GET /api/auth/v1/state` answer every caller — any credential or
  none — with the fixed anonymous administrator session object
  carrying `auth_off: true`. Its identifier strings come from
  `Options.AuthOffAccount` / `Options.AuthOffSID` (defaults
  `DefaultAuthOffAccount`, `DefaultAuthOffSID`): litefake placeholders,
  since the contract does not fix the real box's values. Only the state
  answer is modelled; route authorization is unchanged, and the
  normal-mode answers carry no `auth_off` member.

### Fixed

- `pkg/litefake` mints session ids in the box's shape — 26 characters
  of uppercase `A-Z2-7` (CONTRACT.md §A.2, per the openccu-lite
  documentation). They were lowercased before, so a downstream
  shape check refused every litefake-minted id; caught by
  OpenCCU-Loom's box-shell SSO conformance test on its first run.

### Changed

- README and DOCUMENTATION list `LITE` as the fourth backend mode: the
  fake openccu-lite box `pkg/litefake` serves, with its topology, its
  API surfaces, the CLI/library entry points and the CONTRACT.md
  provenance spelled out.

## [0.3.0] — 2026-09-29

### Added

- **`pkg/litefake` — a fake openccu-lite box.** occulited's HTTP API
  (token auth with method tiers, the XML-RPC proxy with its verbatim
  init refusal, the SSE event stream with resume/filters/resync and
  stream limits, `/state`, metadata, system, pairing, UPnP), composed
  on top of per-interface simulator listeners the way occulited sits on
  a real box's interface processes. Moved here from OpenCCU-Loom's test
  harness (`tests/harness/litefake`) so any client can use it; written
  from the condensed wire contract in `pkg/litefake/CONTRACT.md`. That
  contract is pre-1.0, so the package may change in minor releases.
- **`-mode lite` on the CLI**: serve the fake box standalone on a fixed
  address (`-lite-listen`, default `:2121`), loading **every embedded
  device type** by default; `-lite-devices` restricts the fleet,
  `-lite-tokens`, `-lite-interfaces` and `-lite-tls` steer auth,
  topology and transport.
- **`litefake.Options.ListenAddr`**: bind the box API to a fixed
  address; empty keeps the loopback-ephemeral in-process test default.

## [0.2.2] — 2026-08-16

### Fixed

- **The object ids went out as JSON numbers.** `Realism.RegaIDs`
  assigns the ids a CCU uses and reports them as `Device.listAllDetail`'s
  `id` and as the `channelIds` of rooms and functions. A CCU sends both
  as *strings* holding a number — `"id": "18470"`, `"channelIds":
  ["38552", …]`, read back from a live 3.87 — and a client whose DTO
  says string cannot decode a number, so it loses the whole document
  rather than one field. The repo's own test asserted only that the id
  was not a textual address, which a number satisfies as readily as the
  correct string.

- **Rooms and functions reported no channels at all.** The ids were
  assigned lazily, by the first call that happened to report one, so a
  room's `channelIds` stayed empty until something had asked for those
  channels by another route first. On a fresh client every room and
  function assignment therefore resolved to nothing — the exact failure
  the ids exist to prevent. They are assigned at start-up now, in
  catalogue order; `RegisterAddresses` existed for this and had no
  caller.

- **Install mode was a constant on JSON-RPC.** The pairing automaton was
  wired into the XML-RPC surface only, while `Interface.getInstallMode`
  and `Interface.setInstallMode` — the transport the method belongs to,
  and the one clients use — returned a hard-coded 0 and true. A client
  that opened a pairing window read a closed one for as long as it was
  open. Both handlers run the automaton now, and `boolParam` accepts the
  string booleans the CCU's web API takes, so an `"on": "true"` no
  longer falls through to the default and closes the window it was asked
  to open.

## [0.2.1] — 2026-08-16

### Fixed

- **The fault catalogue used the wrong numbers.** `Realism.FaultCodes`
  answers a failure with the HomeMatic fault code that matches its
  cause, and clients classify their retry behaviour by that number —
  which is the whole reason the feature exists. The numbers were
  assigned from memory: an unknown device reported -4 and an unknown
  paramset -2, which is the two swapped, and -3 was given a meaning the
  specification does not define. A client reads the number, not the
  message, so a client that correctly treats an unknown device as
  permanent kept retrying it.

  The numbering is now section 6 of eQ-3's "HomeMatic
  XML-RPC-Schnittstelle" specification: -2 unknown device or channel,
  -3 unknown paramset, -4 device address expected, -5 unknown parameter
  or value, -6 operation not supported by the parameter. The three a
  read can elicit were additionally confirmed against a live CCU 3.87
  on both interface processes, which is worth recording because the two
  word their fault strings differently for the same code: rfd answers
  "Unknown instance" where the HMIPServer answers "Invalid device".

- **An address nothing answers to reported an unknown paramset.** Four
  call paths raised the paramset error with an empty paramset name when
  the *address* had no description at all. The empty name was the tell:
  there is no paramset involved, the address is the problem. It reports
  an unknown device now, which is also what a live CCU answers.

- **An unknown paramset name came back as an empty map.** `getParamset`
  treats a key that is not MASTER, VALUES or LINK as the peer address of
  a LINK pair, and a channel with no links legitimately answers `{}`. A
  misspelt or unsupported paramset name took that same branch, so a call
  a CCU faults on succeeded silently with an empty result. A peer
  address carries a channel index and a paramset name does not, so the
  two are now told apart; the LINK pair form is unchanged.

## [0.2.0] — 2026-08-15

### Added — behaviour models (opt-in)

- **A ReGa script interpreter** (`internal/regavm`) served under
  `/tclrega.exe` via `Config.RegaScriptPort` — the endpoint a CCU
  answers scripts on (8181) and the only way ccu-jack attaches to a
  central. Where the pattern engine *recognises* known scripts, this
  *runs* them, so a script it has never seen still produces real data.
  Covers the language the shipped scripts use: the declaration
  keywords, `if`/`elseif`/`else`, `foreach`, `while`, the `#`
  concatenation operator, the string methods and the `dom`, `system`
  and `interfaces` namespaces. Anything outside that reports an error
  rather than a wrong answer, and every loop is bounded so a runaway
  script fails instead of wedging the request it arrived on.

- **Pairing and firmware automata** (`Realism.Lifecycle`).
  `setInstallMode` starts a countdown that `getInstallMode` reports as
  the remaining seconds — it answered a constant 0 before — and a
  firmware update walks `FIRMWARE_UPDATE_STATE` from
  `DELIVER_FIRMWARE_IMAGE` through `READY_FOR_UPDATE` and
  `PERFORMING_UPDATE` to `UP_TO_DATE`, where `installFirmware` used to
  be `return true`.

- **Actuator ramps** (`Realism.Ramps`). A move reports a travelling
  `ACTIVITY_STATE` in the direction it goes, and the idle state after
  the travel time. The value still lands immediately, so a test never
  waits to read it back; only the activity phase is stretched. A second
  write while a move is in flight retargets it rather than emitting
  another rising edge.

- **The HomeMatic fault catalogue** (`Realism.FaultCodes`): −2 unknown
  paramset, −4 unknown device, −5 unknown parameter, −6 invalid value,
  instead of answering every failure with −1. Clients classify their
  retry behaviour by the code, and −1 lands in the retryable bucket —
  so an unknown device was retried forever.

- **Load-time data normalisation** (`Realism.NormalizeData`), which
  closes the gaps in the imported catalogue without touching the
  fixtures: 25850 parameter descriptions carried no `ID`, 18393 carried
  `UNIT: null` (serialised as `<nil/>`), 1626 BOOL parameters carried a
  numeric `DEFAULT`, 1387 device descriptions an empty `FIRMWARE`, and
  270 reported `UPDATABLE` as an integer.

### Fixed — actuator activity state

- **A blind or dimmer no longer reports itself as permanently moving.**
  `blindLevel` answered a LEVEL write with `ACTIVITY_STATE=1` (moving)
  and never followed up, so a cover client sat on "moving" for the rest
  of the session; `levelWithActivity` did the same with 2. The
  simulator applies LEVEL immediately, so the move is over by the time
  the event goes out and the state is idle. The moving phase is
  available through `Realism.Ramps`, which emits it *and* closes it out.

### Added — CCU realism (opt-in)

Every behaviour below sits behind `Config.Realism` or an explicit
configuration field. The zero value reproduces the established
pydevccu-shaped behaviour bit for bit, so an existing run is unaffected;
`godevccu.RealismCCU()` switches the whole set on.

- **Separate interface listeners** (`Config.InterfacePorts`). A CCU is
  not one process serving every device: rfd serves BidCos-RF on 2001,
  the HMIPServer serves HomeMatic IP on 2010, hs485d the wired bus on
  2000 and the group interface answers on 9292. Each configured entry
  gets its own listener, its own callback registry and only the devices
  of that protocol family, classified by type prefix. Reach them with
  `InterfaceAddr(name)` / `InterfaceRPC(name)`;
  `Interface.listInterfaces` then reports each on its real port, in the
  CCU's own field set (`name`/`port`/`info`).

- **TLS** (`Config.TLS`). The HTTPS twins of the API ports —
  2001/42001, 2010/42010, 80/443 — with a self-signed certificate
  generated at startup when none is supplied. `TLS.Redirect` makes the
  plaintext web API answer 302 and `CCU.getHttpsRedirectEnabled` report
  true instead of a hard-coded false.

- **The CCU's error model** (`Realism.ErrorModel`). The 1.1 envelope
  (`version`, not `jsonrpc`), the error object
  `{name: "JSONRPCError", code, message}` with the firmware's codes
  (100/102/103/400/401/402/500), and per-method privilege levels taken
  from the CCU's own `methods.conf`. Without it a client's
  authentication-failure path never triggers, because JSON-RPC 2.0
  codes mean nothing to it.

- **ReGa object ids** (`Realism.RegaIDs`). Devices and channels get the
  numeric ids a CCU assigns, reported as `Device.listAllDetail.id` and
  as the `channelIds` of rooms and functions. Without them a client
  stores a textual address where it expects an ise_id, so every room and
  function assignment it reads points at nothing.

- **CCU-shaped JSON payloads** (`Realism.JSONSchema`). `SysVar.getAll`
  reports LOGIC/NUMBER/LIST/ALARM with stringified values and only the
  type-dependent fields that apply; `Room.listAll` returns plain id
  strings; `Program.getAll` formats `lastExecuteTime` as a timestamp;
  `Device.listAllDetail` carries `paramsets`, the firmware fields and
  the full channel record.

- **Device state machines** (`Realism.Reachability`).
  `SetDeviceUnreachable` sets UNREACH and latches STICKY_UNREACH until a
  client acknowledges it, and a MASTER paramset write raises a
  CONFIG_PENDING pulse with proper edge detection — a second write while
  one is in flight extends it instead of emitting another rising edge.

- **Service messages derived from the maintenance channel**
  (`Realism.ServiceMessages`), plus the suppression store behind
  `getSuppressedServiceMessages` / `suppressServiceMessages` (an empty
  parameter id silences the whole channel). The XML-RPC
  `getServiceMessages` default stays hard-coded even here — CLAUDE.md
  pins that shape.

- **Batched, asynchronous event delivery** (`Realism.BatchEvents`).
  Events queue into a per-remote dispatcher and travel as one
  `system.multicall`, so a callback receiver that is slow to answer no
  longer stalls the `setValue` that produced the event.

- **Callback registrations survive a restart** (`Realism.PersistInit`,
  requires `Persistence`). A rebooting CCU re-establishes them and
  resumes pushing; the simulator forgot every client.

- **HTTP basic authentication** (`Realism.BasicAuth`, requires
  `AuthEnabled`). A CCU protects its remote API ports with basic auth in
  realm `theRealm` and exempts loopback callers, while the web API stays
  session-authenticated — the simulator left XML-RPC open regardless of
  `AuthEnabled`.

- **SSDP/UPnP discovery** (`Realism.Discovery`): M-SEARCH answers and
  periodic `ssdp:alive` on UDP 1900 from the new `internal/ssdp`
  package, plus `/upnp/basic_dev.cgi`. This is how a client finds a
  central without being told its address.

- **Backup lifecycle** (`Realism.BackupAPI`). A started backup now
  reaches "completed" with a `<host>-<version>-<date>.sbk` name and a
  downloadable artefact, instead of staying "running" forever behind a
  permanent 404. Adds `/api/backup/{login,version,run-script,tarfile}.cgi`.

- **`Interface.getSuppressedServiceMessages` and
  `Interface.suppressServiceMessages`** on both transports, and the
  built-in system variables a factory CCU ships
  (`state.SetupBuiltinSysvars`: `${sysVarAlarmZone1}`,
  `${sysVarPresence}` and the ids 40/41 clients special-case).

### Fixed

- **ReGa scripts are dispatched by their `!# name:` header.** The
  engine matched script *content* in registration order, so the generic
  patterns shadowed the specific scripts. Six scripts reached the wrong
  handler: `set_program_state.fn` and `set_system_variable.fn` were
  answered with listings and silently changed nothing while reporting
  success, `accept_device_in_inbox.fn` and `acknowledge_message.fn`
  returned the inbox/service-message *listing* instead of
  `{"success":…}`, `create_backup_status.fn` was answered with backend
  info, and `get_program_descriptions.fn` came back as `Program.getAll`.
  Content patterns remain as a fallback for clients that send scripts
  without the header.

- **`fetch_all_device_data.fn` returns a JSON object**, keyed
  `"<interface>.<channel_address>.<parameter>"` as the script emits it,
  instead of an array of `{address,param,value}` records. Clients
  iterate the result as a mapping, so the bulk fetch was unusable.

- **ReGa response keys match the real scripts**: `is_ha_app` (was
  `is_ha_addon`), `id`/`type` in the inbox listing (were
  `deviceId`/`deviceType`), snake_case firmware keys
  (`current_firmware`, `available_firmware`, `update_available`,
  `check_script_available`), `file` instead of `filepath` in the backup
  status — which now reports only `status` unless the backup completed —
  and `script_available`/`message` on the update trigger.

- **Names and descriptions are percent-encoded**, so a space arrives as
  `%20`. `+` survived into client-side decoded names because clients
  decode with `unquote()`, not `unquote_plus()`.

- **A callback client is no longer deregistered when it answers with a
  fault.** Only a transport error means the client is gone; the previous
  behaviour silently ended event delivery for the rest of the session
  and was stricter than both the CCU and pydevccu.

- **`setMetadata` stores its value.** Writes were discarded, so a
  `setMetadata` → `getMetadata` round trip was impossible. Keys that
  were never written still fall back to the device description.

### Added

- **`ping` fires a `CENTRAL`/`PONG` event** carrying the caller id back
  to the client that pinged. Without it a client's connection
  monitoring reports a permanent ping/pong mismatch.

- **XML-RPC methods that real clients call**: `determineParameter`
  (accepts the two- and three-argument form), `getParamsetId`,
  `activateLinkParamset`, `getLinkInfo`/`setLinkInfo`, `getAllMetadata`
  and `rssiInfo`.

- **JSON-RPC methods**: `SysVar.createBool`, `SysVar.createFloat`,
  `SysVar.createEnum`, `SysVar.setEnum`, `SysVar.get` (CCU type
  nomenclature LOGIC/NUMBER/LIST with the conditional fields),
  `CCU.getSerial`, `CCU.getVersion`, `Interface.rssiInfo`,
  `Interface.listBidcosInterfaces`, `Interface.getLinkInfo`,
  `Interface.setLinkInfo`, `Interface.determineParameter`,
  `Interface.getParamsetId`, `system.methodHelp` and `system.describe`.
  The system-variable lifecycle (create → set → read → delete) is
  testable against the simulator for the first time.

- **`listBidcosInterfaces` reports the built-in radio module** instead
  of an empty list. Clients read `DUTY_CYCLE` and `CONNECTED` off that
  entry; a real CCU always lists at least one gateway.

- **`system.listMethods` (JSON-RPC) reports `name`, `level` and `info`**
  sorted by name, with the privilege levels and descriptions the CCU
  publishes in its own `methods.conf`.

### Changed

- **`Config.StartNotReady` also gates the XML-RPC surface** with
  `503 CCU not ready yet`. A booting CCU refuses every remote API port,
  not only the web API.

- The ReGa engine is covered by the *unmodified* client scripts in
  `internal/rega/testdata/scripts/`. The previous tests used
  hand-written fragments, which is why every one of the routing defects
  above passed unnoticed.

## [0.1.10] — 2026-08-05

### Added

- **BIN-RPC transport (`xmlrpc_bin://`), the protocol CUxD speaks
  exclusively.** Opt in with `Config.BINRPCPort` (`EphemeralPort` is
  supported and the resolved port is written back, as for the other
  listeners); left at 0 nothing changes. The listener serves the same
  method set as the XML-RPC surface, so `listDevices`, `getValue`,
  `setValue`, `ping` and `init` all answer over it.

  This is a deliberate extension beyond pydevccu parity: pydevccu has
  neither BIN-RPC nor CUxD. It exists because the CUxD callback direction
  was otherwise untestable without real hardware, and that gap is not
  theoretical — it hid a defect in a downstream consumer for the
  consumer's entire lifetime.

  The behaviour that matters is the callback direction: **every callback
  to a `xmlrpc_bin://` receiver is wrapped in a `system.multicall`
  envelope**, as real CUxD does, even for a single event. A consumer that
  reads the interface id out of `params[0]` finds a string for a bare call
  and the sub-call array for an envelope — so a simulator that pushed bare
  calls would let a consumer that cannot parse the envelope pass every
  test while dropping every real event.

  `VirtualCCU.BINRPCAddr()` reports the bound address.

## [0.1.9] — 2026-07-27

### Fixed

- **Dedicated ReGa handler for `get_alarm_messages.fn`.** aiohomematic's
  alarm-message script walks `ID_SYSTEM_VARIABLES` and calls `.DPInfo()`,
  so it was misrouted to the sysvar-description handlers, whose entries
  lack the `name` key the alarm parser requires — a `KeyError` that failed
  the consumer's entire entry setup. The script is now matched by its
  `name:` header and answered with the empty active-alarm list (godevccu's
  state does not model `ALARMDP` variables), matching a real CCU without
  pending alarms.

## [0.1.8] — 2026-07-12

### Added

- **System-variable channel assignment.** `SystemVariable` (and
  `AddSystemVariableOpts`) carry a `ChannelAddress` — the channel a
  variable is explicitly assigned to in the CCU WebUI
  ("Kanalzuordnung").
- **Dedicated ReGa handler for the sysvar-description script family.**
  Scripts that walk `ID_SYSTEM_VARIABLES` and call `.DPInfo()` per
  variable are now answered in the real script's wire shape —
  string-framed ids, URL-encoded `description`, plus the new
  `channel_address` field (empty when unassigned). Previously these
  scripts fell through to the generic sysvar handler, whose integer ids
  failed consumers that decode the description shape.


## [0.1.7] — 2026-07-09

### Added

- **`VirtualCCU.SimulateDeviceEvent(address, valueKey, value)`** — emulate the
  CCU RF/HmIP layer delivering an unsolicited device-originated value change to
  subscribers. A thin `PutParamset(..., force=true)` wrapper that runs the
  device's `ComputeEvents` follow-ups and fires them to registered callbacks, so
  a consumer's test can drive the receive direction (CCU → controller) for a
  read-only (`ops=RE`) telemetry parameter without tripping the operator-write
  permission gate.

### Fixed

- **Case-insensitive fleet loading.** The device loader dropped fixtures whose
  restrict-list spelling differed in case from the embedded filename (e.g.
  `HmIP-PS` vs `HMIP-PS.json`), silently returning fewer devices than requested;
  both sides are now upper-cased before matching (`internal/ccu/loader.go`).
- **Case-insensitive device-response mapping.** `deviceresponses.Mapping` /
  `startsWith` now compare case-insensitively, so `stateWithWorking` /
  `windowState` follow-up events apply to the all-caps `HMIP-*` device types.

### Changed

- Explicit `ComputeEvents` telemetry entries for the read-only params a consumer
  send/receive matrix exercises (BWTH temperature/humidity, BSM
  power/energy/voltage/current/frequency, smoke-alarm status, motion/illuminance,
  contact state, CO₂ concentration, low-battery), so receive coverage no longer
  relies only on the generic echo fallback. `blindLevel` now synthesizes
  `ACTIVITY_STATE` alongside `LEVEL`, symmetric with `levelWithActivity`.

## [0.1.6] — 2026-06-23

### Changed

- **Refreshed `HmIP-FWI` device and paramset descriptions** from upstream
  `pydevccu` (`internal/embed/data`). The fixture was re-imported via
  `script/copy_data.sh`, which re-addressed the device (`VCU1851882` →
  `VCU4820995`) and normalized its paramset descriptions to the current
  upstream shape. No behavioural change to the simulator — only the embedded
  catalogue data was updated.

## [0.1.5] — 2026-06-18

### Added

- **Simulated CCU boot window (readiness gate)** (`internal/virtualccu`,
  `internal/jsonrpc`). A new `Config.StartNotReady` boots the virtual CCU in
  its "still warming up" state, and `VirtualCCU.SetReady(bool)` / `Ready()`
  flip it at runtime. While not ready the JSON-RPC web API
  (`/api/homematic.cgi`, e.g. `Device.listAllDetail`) answers http 503
  ("internal backend exception") and the new `/ise/checkrega.cgi` probe
  returns a body other than the literal `OK`; once ready, checkrega returns
  `OK` and the API serves normally. This models an add-on co-started with a
  (re)booting CCU — XML-RPC `listDevices` (devices) can succeed while
  JSON-RPC (names) still 503s — so a readiness-gated client can be exercised
  end-to-end against the boot race. Defaults are unchanged: every existing
  fixture boots immediately ready.

## [0.1.4] — 2026-06-13

### Fixed

- **Rooms and functions serialize `channelIds` as an empty array (`[]`)
  instead of `null`** (`internal/state`). Rooms/functions without any
  assigned channels previously emitted `null` over both JSON-RPC
  (`Room.getAll`, `Subsection.getAll`) and the ReGa engine, because the
  accessor copies used `append([]string(nil), ...)`, which yields `nil`
  for an empty input. The real CCU contract returns `[]`; clients that
  iterate `channelIds` directly crashed during room/function
  enumeration. A new `cloneChannelIDs` helper guarantees a non-nil copy
  at every room/function accessor and creation site. Surfaced by a
  three-way godevccu parity e2e harness in the reference Home Assistant
  integration.

## [0.1.3] — 2026-06-05

### Added

- **`listBidcosInterfaces` XML-RPC method** (`internal/ccu`): returns
  an empty interface inventory. The simulator models no physical
  BidCoS radio gateways, but exposing the method lets clients probe it
  during interface detection without provoking a `methodNotFound`
  fault.
- **`replaceDevice` / `readdedDevice` callback push helpers**
  (`RPCFunctions.ReplaceDevice`, `RPCFunctions.ReaddedDevice`): push
  the corresponding system events to every registered callback
  receiver, mirroring the real CCU's wire shape — `replaceDevice`
  carries `(interfaceID, oldDeviceAddress, newDeviceAddress)`,
  `readdedDevice` carries `(interfaceID, addresses[])`. These let
  consumers exercise device-replacement and re-pair callback paths
  end to end.

## [0.1.2] — 2026-05-21

### Added

- **`OnSetValue` hook** (`pkg/godevccu.Config.OnSetValue`, forwarded
  through `internal/virtualccu` to `internal/ccu`): a callback invoked
  synchronously after every successful `SetValue` / `PutParamset`
  paramset write. The hook receives the channel address, the value
  key and the written value, and runs on the writer's goroutine —
  long-running work must be dispatched separately. Combined-parameter
  writes (e.g. `COMBINED_PARAMETER`, `LEVEL_COMBINED`) surface their
  raw wire-shape *before* expansion so callers observe what
  gohomematic actually emitted; the per-parameter callbacks for the
  decomposed paramset still fire afterwards. Re-entering through
  `FireEvent` / `SetValue` from inside the hook is allowed, which
  lets tests script CCU-side echo events for ACTION DPs (such as the
  `AUTO_MODE` → `CONTROL_MODE` pair on RF thermostats).
- **Nested-array XML-RPC encoding** (`internal/xmlrpc/convert.go`):
  `FromAny` now recognises `[][]any` and emits properly nested
  `<array>` elements instead of falling back to a `fmt.Sprintf`
  string. This fixes the wire shape of responses like
  `getServiceMessages`, which return a list of `[address, key,
  value]` triples.

### Changed

- **ReGa `get_serial.fn` handler** (`internal/rega/engine.go`): the
  pattern matcher now recognises `get_serial` references with or
  without the `.fn` suffix (`\bget_serial(\.fn)?\b`), matching
  aiohomematic / gohomematic script variants that strip the
  extension. The handler also returns the serial wrapped in a
  `{"serial": …}` object rather than the bare string, matching the
  shape pydevccu emits.

### Tests

- Extensive new unit and integration coverage across `internal/ccu`,
  `internal/converter`, `internal/devicelogic`,
  `internal/deviceresponses`, `internal/hmconst`, `internal/jsonrpc`,
  `internal/rega`, `internal/session`, `internal/state`,
  `internal/virtualccu`, `internal/xmlrpc` and `pkg/godevccu`,
  exercising RPC/server, paramset conversion, persistence and
  callback paths.

## [0.1.1] — 2026-05-03

### Added

- **`deleteDevice` XML-RPC server-side handler** (`internal/ccu`): the XML-RPC
  mux now exposes `deleteDevice(address, flags)` as a server-received method.
  When called, the simulator removes the root device and all its channels from
  the catalogue and pushes a `deleteDevices` callback to every registered
  remote. The call is idempotent — an unknown address returns int `0` without
  error, matching pydevccu semantics. The `flags` parameter is accepted for
  wire compatibility (HomeMatic uses it for over-the-air deregistration bits)
  but is currently ignored. This unblocks `gohomematic`'s
  `DeviceCoordinator.UnpairDevice` integration tests.

## [0.1.0] — 2026-04-26

Initial release. A standalone Go port of
[`pydevccu`](https://github.com/sukramj/pydevccu).

### Added

- **XML-RPC server** with the full HomeMatic method set:
  `listDevices`, `getValue`, `setValue`, `putParamset`, `getParamset`,
  `getParamsetDescription`, `getDeviceDescription`, `init`,
  `getVersion`, `getServiceMessages`, `getAllSystemVariables`,
  `getSystemVariable`, `setSystemVariable`, `deleteSystemVariable`,
  `getMetadata`, `setMetadata`, `addLink`, `removeLink`,
  `getLinkPeers`, `getLinks`, `getInstallMode`, `setInstallMode`,
  `reportValueUsage`, `installFirmware`, `updateFirmware`,
  `clientServerInitialized`, `ping`, plus `system.listMethods`,
  `system.methodHelp` and `system.multicall`.
- **JSON-RPC server** (`POST /api/homematic.cgi`) compatible with
  the CCU/OpenCCU web API. Namespaces: `Session`, `CCU`, `Interface`,
  `Device`, `Channel`, `Program`, `SysVar`, `Room`, `Subsection`,
  `ReGa`, `system`. Plus the auxiliary `GET /VERSION`,
  `GET /config/cp_security.cgi` and `POST /config/cp_maintenance.cgi`
  endpoints.
- **VirtualCCU orchestrator** (`pkg/godevccu.VirtualCCU`) bundling
  the XML-RPC and JSON-RPC servers, the ReGa engine and state /
  session managers behind one `Start` / `Stop` lifecycle.
- **State manager** for programs, system variables, rooms, functions,
  service messages, inbox devices, backup status, firmware update
  info, device value cache and custom device names — all
  goroutine-safe.
- **Session manager** with token-based authentication, 30-minute
  inactivity timeout, renew/logout/cleanup APIs.
- **Pattern-based ReGa script engine** covering every script shipped
  by `aiohomematic` / `gohomematic`
  (`get_backend_info.fn`, `get_serial.fn`,
  `fetch_all_device_data.fn`, `get_program_descriptions.fn`,
  `get_system_variable_descriptions.fn`, `get_service_messages.fn`,
  `get_inbox_devices.fn`, `set_program_state.fn`,
  `set_system_variable.fn`, `create_backup_*.fn`,
  `get_system_update_info.fn`, `trigger_firmware_update.fn`,
  `get_rooms.fn`, `get_functions.fn`, generic `Write`).
- **Combined-parameter converter** (`COMBINED_PARAMETER`,
  `LEVEL_COMBINED`).
- **Device-response mappings** for switches, dimmers, blinds,
  thermostats, smoke detectors, window contacts and lock actuators.
- **Optional device behaviour simulators** for `HM-Sec-SC-2` and
  `HM-Sen-MDIR-WM55`.
- **397 device types** embedded via `//go:embed` from
  `pydevccu/pydevccu/{device_descriptions,paramset_descriptions}`.
- **CLI** `cmd/godevccu` with flags for mode, host, ports, auth and
  defaults.
- **Three backend modes**: `HOMEGEAR`, `CCU`, `OPENCCU`.
- **Persistence** of paramset values to `paramsets_db.json`
  (opt-in).
- **Build tooling**: `Makefile` targets (`build`, `test`, `cover`,
  `lint`, `data`, `run`, `clean`), `script/copy_data.sh` for
  refreshing the device catalogue from upstream `pydevccu`.
- **CI** workflow (`.github/workflows/ci.yml`) running gofmt, vet,
  golangci-lint and `go test -race -cover` on Linux, macOS and
  Windows.
- **Documentation**: `README.md`, `CLAUDE.md`, `DOCUMENTATION.md`.

### Notes

- Built and tested with Go 1.26.
- No CGo dependencies; ships as a single static binary.
- Public API lives under `pkg/godevccu`. Everything below
  `internal/` is implementation detail.
- `getVersion` reports `pydevccu-<PydevccuVersion>` in Homegear mode
  and `3.87.1.20250130` in CCU/OpenCCU mode — identical to upstream
  pydevccu so clients that branch on the prefix keep working.

[Unreleased]: https://github.com/SukramJ/godevccu/compare/v0.12.0...HEAD
[0.12.0]: https://github.com/SukramJ/godevccu/compare/v0.11.0...v0.12.0
[0.11.0]: https://github.com/SukramJ/godevccu/compare/v0.10.1...v0.11.0
[0.10.1]: https://github.com/SukramJ/godevccu/compare/v0.10.0...v0.10.1
[0.10.0]: https://github.com/SukramJ/godevccu/compare/v0.9.0...v0.10.0
[0.9.0]: https://github.com/SukramJ/godevccu/compare/v0.8.0...v0.9.0
[0.8.0]: https://github.com/SukramJ/godevccu/compare/v0.7.0...v0.8.0
[0.7.0]: https://github.com/SukramJ/godevccu/compare/v0.6.0...v0.7.0
[0.6.0]: https://github.com/SukramJ/godevccu/compare/v0.5.0...v0.6.0
[0.5.0]: https://github.com/SukramJ/godevccu/compare/v0.4.0...v0.5.0
[0.4.0]: https://github.com/SukramJ/godevccu/compare/v0.3.0...v0.4.0
[0.3.0]: https://github.com/SukramJ/godevccu/compare/v0.2.2...v0.3.0
[0.2.2]: https://github.com/SukramJ/godevccu/compare/v0.2.1...v0.2.2
[0.2.1]: https://github.com/SukramJ/godevccu/compare/v0.2.0...v0.2.1
[0.2.0]: https://github.com/SukramJ/godevccu/compare/v0.1.10...v0.2.0
[0.1.10]: https://github.com/SukramJ/godevccu/compare/v0.1.9...v0.1.10
[0.1.9]: https://github.com/SukramJ/godevccu/compare/v0.1.8...v0.1.9
[0.1.8]: https://github.com/SukramJ/godevccu/compare/v0.1.7...v0.1.8
[0.1.7]: https://github.com/SukramJ/godevccu/compare/v0.1.6...v0.1.7
[0.1.6]: https://github.com/SukramJ/godevccu/compare/v0.1.5...v0.1.6
[0.1.5]: https://github.com/SukramJ/godevccu/compare/v0.1.4...v0.1.5
[0.1.4]: https://github.com/SukramJ/godevccu/compare/v0.1.3...v0.1.4
[0.1.3]: https://github.com/SukramJ/godevccu/compare/v0.1.2...v0.1.3
[0.1.2]: https://github.com/SukramJ/godevccu/compare/v0.1.1...v0.1.2
[0.1.1]: https://github.com/SukramJ/godevccu/compare/v0.1.0...v0.1.1
[0.1.0]: https://github.com/SukramJ/godevccu/releases/tag/v0.1.0
