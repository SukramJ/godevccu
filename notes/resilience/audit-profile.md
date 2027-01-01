# Resilience audit profile

What a resilience audit of this repository starts from. It is the input of the
owner's `resilience-audit` method, which several repositories share and which is
kept outside this one. The page describes structure, promises and decisions.
It never names an open finding.

godevccu is a simulated CCU for development and automated tests
([README](../../README.md)). Developers and CI jobs run it, as a library inside
a test or as a command; it controls no real device and no household depends on
it. openccu-loom imports it in its test harnesses and in its test command
`cmd/godevccu-e2e`, not in the daemon. So a lost state costs little: a test is
started again. What counts is that a test run is not wrong or stuck because of
the simulator. "Not stated" means that neither the documentation nor the code
answers the question.

## What a user would lose

1. **Trust in a test result.** A simulator that hangs, keeps a port, or serves
   the state of an earlier run makes a good client fail or a bad one pass.
2. **Time.** A stuck CI job, a start that has to be repeated.
3. **A test setup kept with `Persistence`:** parameter values and, on request,
   the registered clients. It can be built again.

## State

By default everything is in memory and ends with the process. The device
definitions are part of the program.

| State | Where it is kept | Written when | Can it be recreated | Version mark | Code |
| --- | --- | --- | --- | --- | --- |
| Parameter values, with `Persistence` (command: `-persistence`) | `paramsets_db.json` in the working directory | an empty object at the first start, the values at a clean stop | yes, by the test's own writes | none | `SaveParamsets`, `loadParamsetsFromDisk` in `internal/ccu/rpcfunctions.go` |
| Registered clients, with `Realism.PersistInit` as well | `paramsets_db.json.init.json` beside it | at a clean stop | yes, the clients call `init` again | none; two shapes are told apart when reading | `internal/ccu/initpersistence.go` |
| Bound ports, with `-ports-json` | the file the caller names | once all servers listen; temporary file, then rename | yes, at the next start | none | `writePorts` in `cmd/godevccu/main.go` |
| Programs, variables, rooms, sessions, injected faults, logs | memory | while running | yes, by the test or `-defaults` | none | `internal/state/`, `internal/session/`, `internal/ccu/` |
| Box state of the fake openccu-lite (events, metadata, tokens) | memory | while running | yes; `RestartBoot` gives a new boot id | boot id | `pkg/litefake/` |

## Supported upgrades

| From | To | Way back | Where it is promised |
| --- | --- | --- | --- |
| `paramsets_db.json` of an earlier release | not stated; the shape of the values is the same in v0.1.0 and v0.18.0 | not stated | |
| A list of clients written by v0.2.0 to v0.4.0 (id to URL) | v0.5.0 and later read both shapes | an earlier release does not read the new shape | `restoreRegistrations`; CHANGELOG, 0.5.0 |
| The Go API | SemVer for `pkg/godevccu`; `pkg/litefake` may change in minor releases | the former version, pinned by the consumer | `DOCUMENTATION.md`, "Versioning"; README, "Backend modes" |

## Decided by the owner

Decided on 2027-01-01. Where a table on this page says "not stated" on one of these
points, the documentation does not state it yet and this decision counts.

- **Upgrade:** from every release. Versions may be skipped. A step by hand is allowed
  where the documentation names it, for example a renamed option.
- **Way back:** only with a copy made before the update. An older release must not
  silently damage newer data. Ways back that are already documented stay valid.
- **Power cut, full disk, missing peer:** a clear error, and nothing damaged or half
  written; the tool is then started again by hand.

## Dependencies

| Needs | If it is gone at start | If it goes while running | Code |
| --- | --- | --- | --- |
| The configured ports | `Start` returns an error; port 0 on the command line lets the system choose | an interface that was suspended tries its port again 20 times, 50 ms apart | `internal/virtualccu/virtualccu.go`, `internal/ccu/restart.go` |
| The persisted files, when switched on | created when missing; a file that cannot be read ends the start with an error that names it | replaced at the stop; a failed save is an error of `Stop` | `internal/ccu/statefile.go` |
| A registered client | not applicable | a transport failure ends its registration, a fault answer does not; a call is limited to 10 s over XML-RPC and 15 s over BIN-RPC | `internal/ccu/remote.go` |
| UDP port 1900, with `Realism.Discovery` | logged as a warning, the start goes on | not stated | `startDiscovery` in `internal/virtualccu/` |

## Promises

| Event | What the documentation promises | Where |
| --- | --- | --- |
| Restart with `Persistence` | the values are loaded again | `DOCUMENTATION.md`, "Persistence" |
| Restart with `PersistInit` | the clients get events again without a new `init` | `internal/ccu/initpersistence.go`; CHANGELOG, 0.2.0 |
| Restart without them | everything is forgotten | `internal/ccu/initpersistence.go` |
| Stop on SIGINT or SIGTERM | servers are closed at once, within 5 s in all; a second `Stop` does nothing | `Stop` in `internal/virtualccu/`, `internal/ccu/server.go`, `internal/jsonrpc/server.go` |
| A simulated restart of one interface | the ports refuse connections, then the same ports serve again; device state stays, clients are forgotten or called again as asked | `internal/ccu/restart.go` |
| A slow client | by default it holds up the `setValue` that caused the event; with `BatchEvents` it does not | `Realism.BatchEvents` in `internal/virtualccu/realism.go` |
| Crash or kill | what changed since the start is lost, the former state stays | `DOCUMENTATION.md`, "Persistence" |
| Full disk or a file that is damaged | a clear error, the file stays | `DOCUMENTATION.md`, "Persistence" |
| Two instances in one working directory | not supported, the last to stop wins | `DOCUMENTATION.md`, "Persistence" |
| Long running use | not stated | |

## Growth

| What grows with time or use | Limit | Code |
| --- | --- | --- |
| Write log and callback log | 10,000 entries each, the oldest go first | `logCapacity` in `internal/ccu/logs.go` |
| Events waiting for a client, with `BatchEvents` | 256, then new ones are dropped | `dispatchBufferSize` in `internal/ccu/dispatcher.go` |
| ValueChange clients and their changes | 16 clients, 499 changes each, removed when they stop polling | `internal/valuechange/hub.go` |
| Sessions | expire after 30 min without use; dropped at the next login | `internal/session/session.go` |
| Event history of the fake box | 5,000 events or 5 min; 1,024 messages per reader, 16 streams | `pkg/litefake/fake.go`, `pkg/litefake/ring.go` |
| Requests to the fake box | 10,000, the oldest go first | `maxCalls` in `pkg/litefake/fake.go` |
| Registered clients | not stated | `internal/ccu/rpcfunctions.go` |

## Checks that already run

CI runs the tests with the race detector on Linux and Windows (job `test`), on
macOS once a week, and starts the built command only with `-version`.

| Check | Covers | Does not cover |
| --- | --- | --- |
| `TestSaveParamsetsPersistence` in `internal/ccu` | a saved file is loaded without an error | the values that were loaded; a stop through the server; several interfaces |
| `TestInitRegistrationsSurviveRestart`, `TestInitRegistrationsForgottenByDefault` in `internal/ccu` | clients with and without the option, over a second instance | a file written by a release before v0.5.0; the end of a real process |
| `TestResumeRememberingClientsReannounces`, `TestSuspendRefusesAndResumeRebindsSamePort` in `internal/ccu` | a simulated restart of one interface | a port that another program took meanwhile |
| `TestStopIdempotent` in `internal/virtualccu` and `pkg/godevccu`, `TestValueChangeStopWithWaitingPoll` in `internal/jsonrpc` | a second stop; a stop in less than 1 s with a waiting poll | a start that fails halfway; goroutines left after a stop |
| `TestFakeSendsResyncBootGapAndOverflow` in `pkg/litefake` | the fake box's answers after a restart, a gap and an overflow | a real slow reader: the overflow is forced |

## Accepted by decision

| Limit | Where it is recorded |
| --- | --- |
| The state is written at the stop only | `DOCUMENTATION.md`, "Persistence" |
| Values and clients are kept only on request | README, `DOCUMENTATION.md`, "Persistence"; `Realism.PersistInit` |
| `PersistencePath` cannot be set through the public API | `DOCUMENTATION.md`, "Persistence" |
| By default events are sent one by one in the call that caused them | `internal/ccu/dispatcher.go` |
| With `BatchEvents` a full queue drops events, as the simulated system does | `enqueue` in `internal/ccu/dispatcher.go` |
| Faults, hangs and closed connections are features of the simulator | README, "Features" |

## Slices

One slice is enough for a test tool. The topic letters are those of the method's
catalogue: A upgrade, C interrupted and refused writes, D start and stop, F long
runs, I notice and repair.

| # | Slice (event, process) | Files | Catalogue topics | Last audit |
| --- | --- | --- | --- | --- |
| 1 | Start, stop and restart of the simulator, also half of one, with the kept files | `internal/virtualccu/`, `internal/ccu/server.go`, `internal/ccu/restart.go`, `internal/ccu/initpersistence.go`, `SaveParamsets` and `loadParamsetsFromDisk` in `internal/ccu/rpcfunctions.go`, `pkg/litefake/fake.go`, `cmd/godevccu/` | A, C, D, F, I | 2027-01-01, on 822a6f6 |
