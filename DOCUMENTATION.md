# godevccu — Detailed Documentation

`godevccu` is a virtual HomeMatic CCU in Go. It started as a port of
[pydevccu](https://github.com/sukramj/pydevccu), which is archived;
godevccu is now the reference implementation. The public API in
`pkg/godevccu` covers everything from a pure XML-RPC server (Homegear
mode) to a full CCU/OpenCCU simulation with the JSON-RPC web API.

---

## Contents

1. [Realism (opt-in)](#realism-opt-in)
2. [Scenario API and control port](#scenario-api-and-control-port)
3. [Backend modes](#backend-modes)
4. [Fake openccu-lite box (pkg/litefake)](#fake-openccu-lite-box-pkglitefake)
5. [VirtualCCU](#virtualccu)
6. [State manager](#state-manager)
7. [Session management](#session-management)
8. [XML-RPC layer](#xml-rpc-layer)
9. [BIN-RPC layer (CUxD)](#bin-rpc-layer-cuxd)
10. [JSON-RPC layer](#json-rpc-layer)
11. [ReGa script engine](#rega-script-engine)
12. [Device definitions](#device-definitions)
13. [Device behaviour simulators](#device-behaviour-simulators)
14. [Configuration](#configuration)
15. [Persistence](#persistence)
16. [Example workflows](#example-workflows)

---

## Realism (opt-in)

The default behaviour is a contract that clients test against, so
every behaviour where a real CCU differs from it sits behind
`Config.Realism`. The zero value
reproduces the established behaviour bit for bit; `godevccu.RealismCCU()`
switches everything on (except `ServiceMessagesFault`, see below).

| Field | What it changes |
|-------|-----------------|
| `JSONSchema` | CCU field names and types: `SysVar.getAll` reports LOGIC/NUMBER/LIST with stringified values and conditional fields, `Room.listAll` returns plain ids, `Program.getAll` formats `lastExecuteTime` as a date, `Device.listAllDetail` carries the full channel record including `paramsets` and the firmware fields. |
| `RegaIDs` | Numeric ReGa object ids for devices and channels. Without them `Room.getAll.channelIds` is empty, so every room and function assignment a client reads points at nothing. |
| `ErrorModel` | The CCU's 1.1 envelope (`version`, not `jsonrpc`), its error objects (`{name: "JSONRPCError", code: 400/401/402/…}`) and per-method privilege levels. |
| `ServiceMessages` | Service messages derived from the maintenance channel, plus the suppression store behind `getSuppressedServiceMessages`/`suppressServiceMessages`. |
| `Reachability` | `SetDeviceUnreachable` (UNREACH + latching STICKY_UNREACH) and a CONFIG_PENDING pulse after a MASTER write. |
| `BatchEvents` | Asynchronous delivery from a per-remote dispatcher, bundled into one `system.multicall`. |
| `PersistInit` | Callback registrations survive a restart (requires `Persistence`). |
| `Discovery` | SSDP on UDP 1900 plus `/upnp/basic_dev.cgi`. |
| `BasicAuth` | HTTP basic authentication (realm `theRealm`) on the XML-RPC surface for non-loopback callers. The web API is deliberately exempt — it authenticates by session, as on a CCU. Requires `AuthEnabled`. |
| `BackupAPI` | `/api/backup/*` and a backup that actually reaches "completed". |
| `Lifecycle` | Pairing counts down (`getInstallMode` reports the remainder) and a firmware update walks `FIRMWARE_UPDATE_STATE` through its progression and, at `UP_TO_DATE`, moves `FIRMWARE` to `AVAILABLE_FIRMWARE`; stage a newer version with `SetDeviceFirmware(address, installed, available)`. |
| `Ramps` | An actuator move reports a travelling `ACTIVITY_STATE` first and the idle state after the travel time. The value itself still lands immediately. |
| `FaultCodes` | The HomeMatic fault catalogue (−2 unknown device, −3 unknown paramset, −5 unknown parameter or invalid value) instead of answering everything with −1, which clients read as "retryable". |
| `NormalizeData` | Completes the embedded descriptions while loading: missing parameter `ID`s, `UNIT: null` (which serialises as `<nil/>`), mistyped BOOL defaults, empty firmware fields. The fixtures stay untouched. |
| `InitSemantics` | `init()` as the interface processes handle it: a registration is keyed by its url exactly (the default keys by interface id and removes by substring, so `init("http://h:1", "")` also removes `http://h:10`), `deleteDevices` precedes `newDevices`, a device in another `VERSION` is sent again, HmIP devices are sent again on every init. |
| `MasterModel` | MASTER writes answered with rfd's and hmipserver's models, chosen per device by protocol family — see [MASTER write models](#master-write-models). |
| `InterfaceQuirks` | Per-process answers: no PONG from hmipserver, `getServiceMessages` derived from the maintenance channels with rfd's `""` for "nothing pending", `SENDER_BROKEN` on rfd's unfiltered `getLinks`, rfd's `-1 Failure` for unset metadata. Only with `InterfacePorts`. |
| `ServiceMessagesFault` | `getServiceMessages` on HmIP-RF and VirtualDevices answers `-1 Invalid XML-RPC message`. **Not** part of `RealismCCU()`: it was observed on some 3.89.x systems only. |

### Separate interface listeners

`Config.InterfacePorts` models the CCU's interface processes. Each entry
gets its own listener, its own callback registry and only the devices of
that protocol family, classified by type prefix:

```go
v, _ := godevccu.New(godevccu.Config{
    InterfacePorts: godevccu.DefaultInterfacePorts(), // 2001/2010/2000/9292
    Realism:        godevccu.RealismCCU(),
})
```

`VirtualCCU.InterfaceAddr(name)` and `InterfaceRPC(name)` reach an
individual listener. A nil map keeps the single-endpoint behaviour,
where `XMLRPCPort` serves every device.

### ReGa script endpoint

`Config.RegaScriptPort` serves HomeMatic Script under `/tclrega.exe`
(8181 on a CCU) — the endpoint ccu-jack attaches through, and the only
way a client can run a script the pattern matcher has never seen.

Scripts run through the interpreter in `internal/regavm`, which covers
the language the shipped scripts actually use: the seven declaration
keywords, `if`/`elseif`/`else`, `foreach`, `while`, the `#`
concatenation operator, the string methods and the `dom`/`system`/
`interfaces` namespaces. Anything outside that surfaces as an error
rather than a wrong answer.

```go
v, _ := godevccu.New(godevccu.Config{
    RegaScriptPort: godevccu.PortRegaScript,
})
```

### TLS

`Config.TLS` adds the HTTPS twins a CCU serves alongside its plaintext
ports (2001/42001, 80/443). Without a supplied certificate a self-signed
one is generated at startup. `TLS.Redirect` makes the plaintext web API
answer 302 and `CCU.getHttpsRedirectEnabled` report true.

---

## Scenario API and control port

What a test calls to make an interface process misbehave and to look
at what the client under test did. The set of calls, the restart
semantics, the fault-injection rule shape, the two logs and the control
port follow [hm-simulator](https://github.com/hobbyquaker/hm-simulator)
by Sebastian Raff (MIT), the Node.js CCU simulator behind the tests of
node-red-contrib-ccu, hm2mqtt.js and Homematic Manager.

An interface is named as in `Config.InterfacePorts`; `""` is the main
XML-RPC endpoint, `"*"` (where accepted) every server.

```go
// Make the next two getVersion calls on HmIP-RF fault.
v.InjectFault("HmIP-RF", godevccu.FaultRule{
    Method: "getVersion", Times: 2,
    Fault:  &godevccu.Fault{Code: -2, Message: "Invalid device"},
})
v.InjectFault("*", godevccu.FaultRule{Method: "init", Hang: true})       // never answer
v.InjectFault("BidCos-RF", godevccu.FaultRule{CloseConnection: true})    // reset instead
v.InjectFault("HmIP-RF", godevccu.FaultRule{Delay: 1500 * time.Millisecond, Times: -1})
v.ClearFaults("*")                    // drop the rules, let held calls go

v.DropConnection("HmIP-RF")           // restart in an instant, clients forgotten
v.StopInterface("BidCos-RF")          // port refuses connections
v.StartInterface("BidCos-RF", false)  // remembered clients are called back
v.RestartInterface("HmIP-RF", 2*time.Second, true)

v.WriteLog()          // every client setValue/putParamset, with rejected parameters
v.CallbackLog()       // every call to a client: sent, answered, error
v.ConfigPending("HmIP-RF")    // with MasterModel
v.PoisonedChannels("HmIP-RF") // with MasterModel
v.SetDeviceUnreachable("VCU0000322", true)
v.Ports()             // {"xmlrpc":…, "jsonrpc":…, "BidCos-RF":…, …}
```

- **Fault rules** apply to the top-level call on every transport of a
  server (XML-RPC, its TLS twin, BIN-RPC). `Times` 0 means once, a
  negative value until `ClearFaults`.
- **Restarts** keep devices, paramsets and fault rules. A process that
  remembers its clients calls `system.listMethods` (BidCos interfaces),
  then `listDevices` and the device diff — calls the client did not ask
  for, which is how it can tell the process restarted.
- **The logs** hold the newest 10 000 entries each. Writes the simulator
  makes itself (device behaviour, `SimulateDeviceEvent`) are not logged.

### Control port

`VirtualCCU.ControlHandler()` serves the same calls over HTTP; the CLI
exposes it on loopback with `-control-port`:

```bash
./bin/godevccu -xml-rpc-port 0 -json-rpc-port 0 \
    -interfaces BidCos-RF=0,HmIP-RF=0 -realism -control-port 0 -ports-json -
{"BidCos-RF":52753,"HmIP-RF":52754,"control":52757,"jsonrpc":52756,"xmlrpc":52755}

curl -s -X POST localhost:52757/scenario/injectFault \
    -d '["HmIP-RF", {"method": "getVersion", "faultCode": -2, "faultString": "Invalid device"}]'
```

`POST /scenario/<call>` takes a JSON array of the arguments (`GET` for
calls without any) and answers `{"result": …}`; a failed call is 400
with `faultCode`/`faultString`, an unknown call 404. `GET /ports` answers
the ports. Calls: `injectFault` (`[iface, {method, times, faultCode,
faultString, delayMs, hang, closeConnection}]`), `clearFaults`,
`dropConnection`, `stopInterface`, `startInterface` (`[iface,
forgetClients]`), `restartInterface` (`[iface, downMs, forgetClients]`),
`setDeviceUnreachable`, `simulateDeviceEvent`, `fireEvent`, `writeLog`,
`callbackLog`, `clearLogs`, `configPending`, `poisonedChannels`, `ports`.
The handler has no authentication — keep it on loopback.

`-ports-json <file|->` writes the bound ports once every server listens:
one line on stdout for `-` (the log goes to stderr), otherwise atomically
to the file. Port `0` on the command line lets the system pick.

### MASTER write models

With `Realism.MasterModel` a MASTER write is answered the way the
interface process of the device's protocol family answers it.
VirtualDevices keep the default path.

| | hmipserver (HmIP-RF) | rfd / hs485d (BidCos) |
|---|---|---|
| unknown parameter | stored for ever, channel poisoned: every later MASTER write faults, even `{}` | dropped |
| read-only parameter | not stored | dropped |
| wrong type | stored, write faults, sticky `CONFIG_PENDING` | ignored (`FLOAT` sent as `<int>` too) |
| number out of range | accepted unchanged | clamped |
| string for a number | invalid (see wrong type) | coerced (`"12abc"` → 12) |
| `CONFIG_PENDING` | sticky on an invalid change; cleared by a write that leaves nothing invalid | raised by a change, clears after the CONFIG_PENDING span |
| fault | `ErrInvalidValue` (−5 with `FaultCodes`) when anything stored is invalid or the channel is poisoned | never |

`CONFIG_PENDING` is only reported where the maintenance channel
describes it. godevccu re-validates only values a client wrote, not the
description defaults, so a mistyped default in the embedded data cannot
fault every write.

### Where these behaviours come from

None of the behaviours in this section was measured for godevccu. They
are taken from hm-simulator's documentation and code, which in turn
says for each whether it was measured on a CCU or is a model:

| Behaviour | Source | hm-simulator says |
|---|---|---|
| MASTER models of rfd and hmipserver | README "CONFIG_PENDING", `lib/validate.js`, `lib/sim.js` `putMasterHmip`/`putMasterBidcos` | measured, firmware 3.89.8 (Homematic Manager task 6) |
| rfd ignores a FLOAT sent as `<int>` | `lib/validate.js` `bidcosStoredValue` | measured, not modelled there (JavaScript loses the distinction) |
| no PONG from hmipserver | `lib/sim.js` `MEASURED_INTERFACE_DEFAULTS`, citing eq-3/occu#42 | measured |
| rfd `getServiceMessages` → `""` when empty | README "Service messages" | measured |
| `getServiceMessages` fault on HmIP/VirtualDevices | README "Service messages" | seen on 3.89.x, not consistently |
| `SENDER_BROKEN` on rfd's unfiltered `getLinks` | README "Direct links" | measured, firmware 3.89.11 |
| rfd `getMetadata`/`getAllMetadata` → `-1 Failure`, hmipserver `""` | README "The calls of Homematic Manager" | measured, firmware 3.89.11 |
| `init` keyed by exact url | README "Connecting a client" | stated as CCU behaviour |
| HmIP devices resent on every init | `lib/sim.js` `checkDevices`, citing eq-3/occu#45 | stated as CCU behaviour |
| restart callbacks (`system.listMethods`, `listDevices`) | `lib/sim.js` `startInterface` | rfd with its handlers file |
| delay/hang/close fault rules, logs, control port | `lib/sim.js`, README "Scenario API" | test tooling, no claim about the CCU |

**Fault code for an unknown paramset.** hm-simulator records hmipserver
answering an unknown paramset with −2 `Invalid device` (firmware
3.89.8); `internal/ccu/faults.go` uses −3. The OpenCCU-Base sources
support −3 for a known device. This was read from the code, not
measured on the wire:

- `opt/HMServer/HMIPServer.jar` (Build-Version 1.5.1-SNAPSHOT): `DeviceUtil.getParameterSet`, `putParameterSet` and `getParamsetDescription` throw −3 `Unknown Paramset: <name>` for a key that is neither a standard paramset nor a link partner of the channel. −2 `Invalid device` is reserved for `DeviceNotFoundException`, i.e. an unknown address.
- rfd (`src/rfd/RFChannelDescription.cpp`, `GetParamset`) falls back to the channel's LINK paramset for any unknown key. It throws −3 `Unknown paramset` only when there is no LINK paramset either, which is what hm-simulator describes as "rfd takes an unknown name as a peer address".

godevccu keeps −3. Why hm-simulator's probe saw −2 is not known.

---

## Backend modes

| Mode      | XML-RPC | JSON-RPC | Authentication | ReGa | Description |
|-----------|---------|----------|----------------|------|-------------|
| `HOMEGEAR`| yes     | no       | no             | no   | Slim mode, XML-RPC only. The version string becomes `godevccu-<VERSION>`. |
| `CCU`     | yes     | yes      | yes            | yes  | Classic CCU2/CCU3 simulation. |
| `OPENCCU` | yes     | yes      | yes            | yes  | OpenCCU/RaspberryMatic. Identical behaviour to `CCU`, but `Product=OpenCCU`. |
| `LITE`    | via HTTP proxy | no | API token     | no   | Fake openccu-lite box; see [pkg/litefake](#fake-openccu-lite-box-pkglitefake). |

The first three modes are selected through `Config.Mode`
(`godevccu.BackendModeHomegear`, `BackendModeCCU`,
`BackendModeOpenCCU`); `LITE` is selected on the CLI with `-mode lite`
and in a program with `litefake.Start`.

In `CCU`/`OPENCCU` mode `getVersion` returns the real CCU firmware
version `3.87.1.20250130`; in Homegear mode it returns the `godevccu`
version string.

---

## Fake openccu-lite box (pkg/litefake)

`pkg/litefake` simulates a whole **openccu-lite** box the way the other
modes simulate a CCU. On a real box the daemon `occulited` is the only
XML-RPC client of the interface processes and republishes their events
on one authenticated stream; `litefake` reproduces that topology: it
starts one simulated interface process per interface (each with its own
device partition), subscribes to them itself, and serves the LAN-side
surfaces a client of the box sees:

- `/api/rpc/v1/interfaces`, `/api/rpc/v1/xmlrpc/{interface}` — the
  XML-RPC proxy with token auth, the per-method scope tiers and the
  verbatim `init` refusal;
- `/api/rpc/v1/events` — the SSE event stream with resume, filters,
  resync and stream limits — and `/api/rpc/v1/state`;
- `/api/auth/v1` (sessions, client pairing), `/api/meta/v1` (metadata
  store with change stream), `/api/system/v1` (health, backup, reboot),
  UPnP description and the HTML shell catch-all.

Entry points: `litefake.Start(ctx, litefake.Options{...})` in a
program, `-mode lite` on the CLI. `Options.Devices` nil loads a small
three-device default fleet, a non-nil empty slice loads **every
embedded device type** (the CLI default); `Options.ListenAddr` binds a
fixed address instead of the loopback-ephemeral test default. Knobs
steer readiness, interface outages, process restarts, dropped streams,
forced overflow and the token table from a test.

**Add-on interfaces: Logic.** `Options.Logic` starts the box with the
Logic add-on's interface process, which `/api/rpc/v1/interfaces` lists
with `addon: "logic"`; `Fake.AttachLogic` / `Fake.DetachLogic` install
and remove it while the fake runs (stream: `interface` `added`, `up`,
`removed`). Variables (`var-<key>`, `LOGIC-VARIABLE`) and programs
(`prg-<key>`, `LOGIC-PROGRAM`) are devices with their values on `:1`;
an imported one carries `LOGIC_REGA_ID`, `LOGIC_REGA_SERIAL` and
`LOGIC_DESCRIPTION` on its device description; names land in the
metadata store under `Logic.<address>`. Client writes meet the add-on's
checks (read-only, limits, operable) and become events;
`SetLogicValue`, `SetLogicActive` and `SetLogicLastRun` change state as
the add-on itself would, `PutLogicVariable`, `PutLogicProgram` and
`DeleteLogicObject` announce `newDevices`, `deleteDevices` and
`updateDevice`, and `LogicRuns` lists the accepted `RUN` / `RUN_THEN`.
Programs are not evaluated. A variable keyed like one of the add-on's
system values (`LogicSystemSunAzimuth` and the others) carries
`VALUE_KNOWN`: each `VALUE` event is followed by `VALUE_KNOWN` in the
same multicall, a system value without a `Value` starts not known (the
number of alarm messages is always known), and
`ForgetLogicValue` puts the sun's position back into the not-known
state.

The wire contract the package is implemented from is kept verbatim in
[`pkg/litefake/CONTRACT.md`](pkg/litefake/CONTRACT.md); it is our own
condensation of occulited's documented HTTP API — occulited is
GPL-3.0, and no source, fixture or algorithm is copied or translated
from it. That contract is pre-1.0, so the package may change in minor
releases.

---

## VirtualCCU

`VirtualCCU` is the orchestrator. It bundles:

- the XML-RPC server (`internal/ccu`),
- the JSON-RPC server (`internal/jsonrpc`, only in CCU/OpenCCU mode),
- the ReGa engine (`internal/rega`),
- the state manager and session manager.

```go
v, err := godevccu.New(godevccu.Config{
    Mode:        godevccu.BackendModeOpenCCU,
    Host:        "127.0.0.1",
    XMLRPCPort:  2001,
    JSONRPCPort: 8080,
    Username:    "Admin",
    Password:    "secret",
    AuthEnabled: true,
    Devices:     []string{"HmIP-SWSD"},
    SetupDefaults: true,
    Persistence: false,
    Serial:      "GODEVCCU0001",
})
if err != nil { panic(err) }
if err := v.Start(); err != nil { panic(err) }
defer v.Stop()
```

Important methods:

- `Start() / Stop()` — idempotent lifecycle control.
- `IsRunning() bool`
- `XMLRPCAddr() net.Addr` / `JSONRPCAddr() net.Addr` — useful when
  `Port:0` is requested for ephemeral ports (tests).
- `RPC() *ccu.RPCFunctions` — direct access to the XML-RPC methods.
- `State() *state.Manager`, `Session() *session.Manager`.

Lifecycle management is handled with `Start`/`Stop` plus `defer`.

---

## State manager

`state.Manager` (re-exported as `godevccu.State`) owns:

- **Programs** (`Program`)
- **System variables** (`SystemVariable`)
- **Rooms** (`Room`)
- **Functions / Gewerke** (`Function`)
- **Service messages** (`ServiceMessage`)
- **Inbox devices** (`InboxDevice`)
- **Backup status** (`BackupStatus`)
- **Firmware update info** (`UpdateInfo`)
- **Device value cache** (for `fetch_all_device_data.fn`)
- **Custom device names** (for JSON-RPC `Device.setName` /
  `Channel.setName`)

Examples:

```go
st := v.State()

st.AddProgram("Heating Morning", "Start heating at 6:00", true, 0)
st.AddSystemVariable("Presence", "BOOL", true, godevccu.AddSystemVariableOpts{
    Description: "Someone is home",
})
st.AddRoom("Living Room", "Main living area", []string{"VCU2822385:1"}, 0)

st.RegisterSysVarCallback(func(name string, value any) {
    log.Printf("sysvar %s = %v", name, value)
})
```

All write methods on the manager are goroutine-safe.

---

## Session management

`session.Manager` implements token-based authentication. The session
ID is 32 hex characters (16 bytes from `crypto/rand`). The default
inactivity timeout is 30 minutes.

```go
m := v.Session()
id := m.Login("Admin", "secret")          // "" on failed login
ok := m.Validate(id)                      // touch + valid
same := m.Renew(id)                       // extends the session; the id stays
m.Logout(id)
```

When `Config.AuthEnabled = false`, `Validate(...)` always returns
`true`.

Authentication is required for every JSON-RPC method except:

- `Session.login`
- `CCU.getAuthEnabled`
- `CCU.getHttpsRedirectEnabled`
- `system.listMethods`

---

## XML-RPC layer

The wire is [go-hmrpc](https://github.com/SukramJ/go-hmrpc) (MIT), the
Homematic RPC module openccu-loom also runs on, so the simulator does not
carry its own reading of the protocol:

- **Values** are `sukramj.dev/go-hmrpc/value` (`value.Int`, `value.String`,
  `value.Struct`, …); faults are `hmrpc.Fault` (re-exported as
  `godevccu.Fault`).
- **Dispatch** is an `hmrpc.Mux` (with `system.listMethods`,
  `system.methodHelp`, `system.methodSignature`, `system.multicall`),
  served by go-hmrpc's XML-RPC server. Fault injection wraps it as an
  `hmrpc.Handler`; a dropped connection is `hmrpc.ErrDropConnection`.
- **Callbacks** (`event`, `newDevices`, `deleteDevices`, …) to registered
  remotes go out through go-hmrpc's XML-RPC and BIN-RPC clients.
- Answers and callbacks are **ISO-8859-1**, as the CCU writes them; a
  string with a character outside Latin-1 cannot be sent.
- `internal/virtualccu/conformance_test.go` runs go-hmrpc's read-only
  conformance checks (`hmrpctest.Conformance`, as a partial process)
  against the simulated HmIP-RF and BidCos-RF processes.

Implemented XML-RPC methods:

`listDevices`, `getServiceMessages`, `ping`, `getVersion`,
`getAllSystemVariables`, `getSystemVariable`, `setSystemVariable`,
`deleteSystemVariable`, `getValue`, `setValue`, `getDeviceDescription`,
`getParamsetDescription`, `getParamset`, `getParamsetId`, `putParamset`,
`determineParameter`, `init`, `getMetadata`, `setMetadata`,
`getAllMetadata`, `addLink`, `removeLink`, `getLinkPeers`, `getLinks`,
`getLinkInfo`, `setLinkInfo`, `activateLinkParamset`,
`listBidcosInterfaces`, `rssiInfo`, `getInstallMode`, `setInstallMode`,
`reportValueUsage`, `installFirmware`, `updateFirmware`,
`clientServerInitialized`.

Plus the system methods `system.listMethods`, `system.methodHelp`,
`system.multicall`.

`ping` answers `true` and then delivers a `CENTRAL`/`PONG` event
carrying the caller id back to the registered client, the way a real
CCU lets a client match its own ping. Callers that pass no caller id
get the bare `true` and no event.

A callback receiver is only deregistered when it cannot be reached
(`hmrpc.ErrNoConnection`). A fault, an HTTP error or an undecodable answer
is the client answering, so it stays registered and keeps receiving
events — matching the CCU.

While `Config.StartNotReady` is in effect the XML-RPC surface answers
`503 CCU not ready yet`, not just the JSON-RPC web API: a booting CCU
refuses every remote API port.

---

## BIN-RPC layer (CUxD)

The simulator serves the HomeMatic BIN-RPC wire protocol —
`xmlrpc_bin://`, the binary sibling of XML-RPC that CUxD speaks
exclusively — through go-hmrpc's BIN-RPC server and client. A connection
stays open for further requests.

**This is a deliberate, opt-in extension of the default behaviour.** The transport exists because the CUxD callback
direction is otherwise untestable without real hardware.

Enable it with `Config.BINRPCPort` (0 disables it, `EphemeralPort` binds
an OS-assigned port and writes the resolved number back into the config).
`VirtualCCU.BINRPCAddr()` reports the bound address. The listener serves
the same `Mux` as the XML-RPC surface, so the whole method set answers
over BIN-RPC too.

### Callbacks are wrapped in `system.multicall`

The behaviour worth knowing: **every** callback pushed to a
`xmlrpc_bin://` receiver is wrapped in a `system.multicall` envelope,
exactly as real CUxD does — a single value change included.

```
system.multicall([
  {methodName: "event",
   params: ["<interface_id>", "<address>", "<parameter>", <value>]}
])
```

The interface id therefore lives **inside** the sub-call, not in the
envelope's `params[0]`. A consumer that reads `params[0]` as the
interface id sees a string for a bare call and an array for an envelope.
That distinction is the reason this transport is modelled at all: a
simulator pushing bare calls would let such a consumer pass every test
while dropping every real CUxD event.

Wire encoding notes:

- Big-endian throughout; 8-byte header `'B' 'i' 'n' <msgType> <size:u32>`.
- Strings are ISO-8859-1. A rune above U+00FF is refused rather than
  silently substituted — a mangled device name is harder to trace than a
  refused encode.
- Doubles use BIN-RPC's `mantissa * 2^exp / 2^30` representation.
- Decoding bounds message size, nesting depth, and element/member counts
  against the remaining payload, so a crafted frame cannot drive an
  oversized allocation or unbounded recursion.

---

## JSON-RPC layer

Endpoint: **`POST /api/homematic.cgi`**.

Implemented namespaces / methods:

| Namespace   | Methods                                                                 |
|-------------|-------------------------------------------------------------------------|
| `Session`   | `login`, `logout`, `renew`                                              |
| `CCU`       | `getAuthEnabled`, `getHttpsRedirectEnabled`                             |
| `system`    | `listMethods`                                                           |
| `Interface` | `listInterfaces`, `listDevices`, `getDeviceDescription`, `getParamset`, `getParamsetDescription`, `getValue`, `setValue`, `putParamset`, `isPresent`, `getInstallMode`, `setInstallMode`, `setInstallModeHMIP`, `getMasterValue`, `ping`, `init` |
| `Device`    | `listAllDetail`, `get`, `setName`                                       |
| `Channel`   | `setName`, `hasProgramIds`                                              |
| `Program`   | `getAll`, `execute`, `setActive`                                        |
| `SysVar`    | `getAll`, `getValueByName`, `setBool`, `setFloat`, `setString`, `deleteSysVarByName` |
| `ValueChange` | `subscribe`, `poll`, `getValues`, `unsubscribe` (see below; `Config.DisableValueChange` leaves them out) |
| `Room`      | `getAll`, `listAll`                                                     |
| `Subsection`| `getAll`                                                                |
| `ReGa`      | `runScript`                                                             |

Additional HTTP endpoints:

- `GET  /VERSION` — `VERSION=…\nPRODUCT=…\n`
- `GET  /config/cp_security.cgi?sid=…` — backup download
- `POST /config/cp_maintenance.cgi?sid=…` — `checkUpdate` /
  `triggerUpdate`

The response envelope follows the CCU convention (`jsonrpc:"1.1"`,
both `result` *and* `error` always present).

### ValueChange (long polling of system variable values)

`ValueChange.subscribe`, `poll`, `getValues` and `unsubscribe` let a
client wait for system variable value changes instead of polling
`SysVar.getAll`. On a CCU they arrived with OpenCCU-Base 29a8db15
(PR #456; the ReGaHss build R1.00.0388.0279 they need came with
PR #461) and are in no OpenCCU release yet.
godevccu serves them by default; `Config.DisableValueChange` (CLI
`-value-change=false`) leaves them out of the method table and of
`system.listMethods`, so a call answers like any unknown method — a
CCU whose firmware predates them.

Argument checks, error codes and value typing follow the firmware's
`src/webui/www/api/methods/valuechange/common.tcl`; the rest was
measured on a CCU 3.89.14.20261204 with ReGaHss R1.00.0388.0279.

| Method | Answer |
|---|---|
| `subscribe` (`ids`, `maxWait`, `minWait`, all optional) | `{"client": "<digits>"}` |
| `poll` (`client`) | `{"changes": [{"id": "2001", "time": "2026-12-04 15:55:20", "value": 21.5}], "lost": 0}` |
| `getValues` (`client`, optional `ids`) | as `poll`, without `time`, `lost` 0 |
| `unsubscribe` (`client`) | `true` for a live client, `false` for one that had expired |

Measured on the CCU, or read from the firmware source where noted, and
modelled the same way:

- `ids` is a comma/whitespace separated string or an array; each token
  is a number or `sysvars`, the default. Anything else is
  `406 invalid argument (ids: <token>)`; a value without any token is
  `406 invalid argument (ids)` (splitting and the no-token case read
  from `common.tcl`).
- `maxWait` defaults to 30000 ms and is clamped to 60000 (clamp
  measured); `minWait` defaults to 0 and is clamped to `maxWait`.
  Digit strings are accepted (measured); anything else is
  `406 invalid argument (<name>: <value>)` (read from `common.tcl`).
- At most 16 clients exist at once, across all sessions; the 17th
  subscribe is `409 no free client`.
- A client belongs to the session that subscribed it. Another session,
  an unsubscribed and an expired client are `404 unknown client`.
- An empty poll returns after `maxWait`. A change wakes it; `minWait`
  then collects further changes, counted from the first change — or
  from the start of the poll when changes were already waiting — and
  never past the `maxWait` deadline.
- Writing the same value again is a change; rapid changes are all
  delivered in order.
- A client keeps 499 changes between polls; on overflow the oldest are
  dropped and counted in `lost`.
- A second poll on the same client ends the first with an empty
  answer. Unsubscribing ends a waiting poll with 404.
- A poll whose HTTP request was abandoned still runs to its end and
  consumes the changes that arrive before then, unless a new poll is
  already waiting; the next poll is empty with `lost` 0.
- Creating (without setting a value), renaming or deleting a variable
  is not a change. A variable created after subscribe is reported once
  its value is set.
- `getValues` does not keep a client alive, and its order is not by id.
- Values: a logic or alarm variable as a JSON bool, a number or a list
  index as a JSON number, anything else as a string. `time` is local
  time without a zone.
- The methods are level `USER`; `system.listMethods` reports the INFO
  texts of the firmware's `methods.conf` (both read from the source).

Simulator choices, where the CCU was not measured:

- Expiry: the CCU drops a client that does not poll for roughly twice
  its `maxWait` (measured: alive at 2.5×, gone at 5×). godevccu drops
  it after exactly `max(2 × maxWait, 2 s)` — stricter on purpose.
- `ids: []` is accepted like on the CCU and means `sysvars` here; what
  it subscribes on a CCU is not measured.
- Only system variables are objects: device datapoints have no ReGa ids
  in the simulator.
- `getValues` answers in the hub's own order.
- Changing an enum's value list (`SysVar.setEnum`) is not a change.

---

## ReGa script engine

Instead of a full ReGa interpreter, the engine recognises the patterns
that `aiohomematic/gohomematic` produces and returns the expected
JSON payload:

- `get_backend_info.fn`
- `get_serial.fn`
- `fetch_all_device_data.fn`
- `get_program_descriptions.fn`
- `get_system_variable_descriptions.fn`
- `get_service_messages.fn`
- `get_inbox_devices.fn`
- `set_program_state.fn`
- `set_system_variable.fn`
- `create_backup_start.fn` / `create_backup_status.fn`
- `get_system_update_info.fn` / `trigger_firmware_update.fn`
- `get_rooms.fn` / `get_functions.fn`
- generic `Write("…")`

Unknown scripts return empty `Output` strings (with `Success=true`).

---

## Device definitions

The device and paramset descriptions live in
`internal/embed/data/{device_descriptions,paramset_descriptions}/` and
are maintained in this repository. They are embedded into the binary
at build time via `//go:embed all:data/...`.

Add or update a device by placing `device_descriptions/<TYPE>.json`
and `paramset_descriptions/<TYPE>.json` there — the format of the ZIP
that Homematic(IP) Local's `export_device_definition` action writes —
and rebuild.

399 device types are currently available (HM Wired, HM Wireless,
HmIP).

---

## Device behaviour simulators

Optionally enabled via `Config.EnableLogic = true`. For each
supported device type a goroutine is started that produces a steady
stream of value updates:

| Device type         | Address        | Behaviour                                               |
|---------------------|----------------|---------------------------------------------------------|
| `HM-Sec-SC-2`       | `VCU0000240:1` | Toggles `STATE`; flips `LOWBAT` every 5 iterations.     |
| `HM-Sen-MDIR-WM55`  | `VCU0000274:*` | Toggles `MOTION`, randomises `BRIGHTNESS [60..90]`, fires `PRESS_SHORT` on channel 1; `LOWBAT` every 5 iterations. |

Configurable through `Config.LogicConfig{StartupDelay, Interval}`.
Defaults are 5 s startup delay and 60 s interval.

---

## Configuration

Full config schema (every field is optional, sensible defaults via
`godevccu.Defaults()`):

```go
type Config struct {
    Mode          BackendMode      // Default: BackendModeOpenCCU
    Host          string           // Default: "127.0.0.1"
    XMLRPCPort    int              // Default: 2001
    JSONRPCPort   int              // Default: 80
    BINRPCPort    int              // Default: 0 = BIN-RPC/CUxD disabled
    Username      string           // Default: "Admin"
    Password      string
    AuthEnabled   bool
    Devices       []string         // nil = all 399 device types
    Persistence   bool
    Serial        string           // Default: "GODEVCCU0001"
    SetupDefaults bool             // pre-populate programs/sysvars/rooms
    EnableLogic   bool             // enable the device behaviour simulators
    LogicConfig   LogicConfig      // Defaults: 5 s / 60 s
    Logger        *slog.Logger     // Default: slog.Default()
    DisableValueChange bool        // leave out ValueChange.*; default false = served
}
```

---

## Persistence

When `Persistence=true`, all `paramsets` values are written to a
JSON file (`paramsets_db.json` in the working directory) and reloaded
on startup. The file is created automatically on first start. With
`InterfacePorts` every interface has a file of its own beside it, for
example `paramsets_db-HmIP-RF.json`; the first time it takes its
devices' values from `paramsets_db.json`. `PersistInit` keeps the
registered clients in `<file>.init.json`.

- The files are written by `Stop`, not before: a process that is killed
  loses what changed since the start.
- A file is replaced as a whole, so a save that fails leaves the former
  state. `Stop` returns the error, and the command ends with status 1.
- A file that is damaged, empty or not readable ends the start with an
  error that names it, and stays as it is. Repair it, or remove it to
  start afresh.
- Two instances need two working directories; in one, the last to stop
  wins.
- Going back to an earlier release needs a copy of the files: v0.2.0 to
  v0.4.0 replace a client list they cannot read, and no release before
  the files per interface reads those.

`PersistencePath` can currently only be set directly via
`ccu.Options.PersistencePath` — the public-API field can be added
later if required.

---

## Example workflows

### Test against the public API (Go)

```go
v, _ := godevccu.New(godevccu.Config{
    Mode:        godevccu.BackendModeOpenCCU,
    XMLRPCPort:  0,        // ephemeral port
    JSONRPCPort: 0,
    Devices:     []string{"HmIP-SWSD"},
})
_ = v.Start()
defer v.Stop()

xmlAddr := v.XMLRPCAddr().String()  // "127.0.0.1:NNNN"
jsonAddr := v.JSONRPCAddr().String()
```

### XML-RPC call via a standard client

Any XML-RPC library talks to the server; a Go test can use go-hmrpc's
`xmlrpc.NewClient`, the client godevccu itself pushes callbacks with.

### Docker / OCI

Because no CGo is involved, a single-binary image is trivial:

```dockerfile
FROM scratch
COPY bin/godevccu /godevccu
ENTRYPOINT ["/godevccu"]
```

---

## Versioning

`godevccu` follows SemVer for the `pkg/godevccu` API. Everything
under `internal/` is explicitly excluded from the stability promise.
The version string is exposed as `godevccu.Version`.
