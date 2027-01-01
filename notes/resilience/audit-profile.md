# Resilience profile

What a resilience audit of this bridge starts from. It is the input of the
owner's `resilience-audit` method, which several repositories share and which
is kept outside this one. The page describes structure, promises and
decisions. It never names an open finding.

go-homeconnect2mqtt is one process between the Home Connect appliances in the
local network and one MQTT broker. It runs as a Home Assistant add-on, a
container or a plain binary; the repository has no installer for a service. The
profiles of go-mqtt, go-hamqtt and go-bridgeui
(`notes/resilience/audit-profile.md` in each) cover what the libraries keep and
promise; this page does not repeat it. "Not stated" means that neither the
documentation nor the code answers the question. Read at v0.27.0 plus the step
to go-bridgeui v0.12.0.

## What a user would lose

1. **The keys of the appliances** (`psk64`, `iv64`). They come from a profile
   ZIP of the Home Connect account; without them no appliance can be reached.
2. **The descriptions of the appliances**, which come from the same ZIP.
3. **Entities and their history** in Home Assistant, when an id changes or a
   removal is published.
4. **Live values and control.** The appliances go on without the bridge.
5. **Diagnostic reports.**

## State

| State | Where it is kept | Written when | Can it be recreated | Version mark | Code |
| --- | --- | --- | --- | --- | --- |
| Configuration | add-on: options of the Supervisor, passed as environment, and `/data/config.yaml` with `{}`; else `config.yaml` (container: under `/config`) | add-on: when it is missing; else by the user | by the user | none | `script/run.sh`, `internal/config` |
| Appliances with keys | `devices.yaml`; add-on: `/data/devices.yaml` (0600) | add-on: when a start finds other options or keys; written beside and renamed; else by the user | from the options or the ZIP | none | `script/run.sh`, `internal/profile/devices.go` |
| Inventory of keys | add-on: `/data/profiles/inventory.json` (0600) | on each start with a ZIP (`/share/homeconnect` or `profile_zip`): new keys replace those of the same appliance, the others stay | from the ZIP | none | `script/run.sh`, `WriteInventory` |
| Descriptions | `<haId>.json` (0600); add-on: `/data/profiles` | by `hc-util parse`, in the add-on on each start with a ZIP, when the content differs; temporary file, sync, rename | from the ZIP | none | `SaveDescriptionJSON` |
| Profile ZIP | add-on: `/share/homeconnect` | by the user | from the Home Connect account | none | `script/run.sh` |
| `mapping.yaml` | beside the program, from the image | with a release, or by the user outside the add-on | from the release | none | `internal/mapping` |
| Diagnostic reports | `diagreports` under `HC2M_DATA_DIR` (add-on: `/data`), else under the user's state directory, else memory | when a report is kept | no | `diagreport/v1` | `diag.Dir` |
| Discovery documents, status items, `connected`, `info`, `maintenance/…` | broker, retained | on a change and after every connect | yes, from the appliance | ids of the entities | `internal/hass`, `internal/bridge` |
| Former documents, link state, waiting values | memory | while running | yes, from broker and appliance | none | `internal/bridge` |

## Supported upgrades

The files of the bridge have no version mark, apart from the reports (since
0.23.0). The oldest version an upgrade starts from is not stated.

| From | To | Way back | Where it is promised |
| --- | --- | --- | --- |
| before 0.13.0: one discovery config per entity | one document per appliance; the old configs are removed first, ids stay | clear each document by hand, topic from the log line `hass.bundle_published` | `README.md`, `addon/DOCS.md`, changelog |
| before 0.15.0: topics by appliance name | mqtt-smarthome 2.0, topics by `haId`. Every start clears the old topics of the configured appliances | to 0.14.x: "needs no manual step" | `README.md`, "Migrating from 0.14.x"; `internal/bridge/migrate.go` |
| before 0.15.0: no `haid` in `devices.yaml` | starts; the id comes from the description or its file name, with a warning | not stated | `ResolveHaID` in `internal/profile` |
| before 0.15.0: `MQTT_RETAIN` | ignored with a warning | not stated | changelog |
| before 0.21.0 | birth topic `homeassistant/status` whatever the prefix; `HASS_BIRTH_TOPIC` changes it. A login inside `MQTT_SERVER` is refused | not stated | changelog |
| before 0.25.0 | `host` is required, `manual_host` has no effect; the key `vib` needs a new parse of the ZIP | not stated | changelog |
| before 0.26.0 | environment text is kept as typed; the page by host name needs `WEB_ALLOWED_HOSTS` or a login | not stated | changelog |
| before 0.27.0, language `de` | some select labels end in `(Off)` | not stated | changelog |

`HASS_DISCOVERY` is `curated` by default in the code since 0.6.0, before it was
`full`; the configuration template sets `full`. A change from `full` to
`curated` removes the entities that are no longer published. An
appliance with a new name has new entities; the document of the former name is
retracted. One that is taken out of the list gets `online` false at the next start
and keeps the rest (`README.md`, "Appliances that are gone, or renamed").

## Decided by the owner

Decided on 2027-01-01. Where a table on this page says "not stated" on one of these
points, the documentation does not state it yet and this decision counts.

- **Upgrade:** from every release. Versions may be skipped. A step by hand is allowed
  where the documentation names it, for example a renamed option.
- **Way back:** only with a copy made before the update. An older release must not
  silently damage newer data. Ways back that are already documented stay valid.
- **Power cut, full disk, missing peer:** what was confirmed stays, files stay
  readable, and the service goes on without a person or a restart. If the broker
  or the device is missing at start, the bridge waits for it.

## Dependencies

| Needs | If it is gone at start | If it goes while running | Code |
| --- | --- | --- | --- |
| Valid configuration, appliance list, descriptions, CA file | the process ends with exit 1. One appliance that is not valid is left out, unless it is the only one; entries that clash end the start; a missing `mapping.yaml` gives a warning | read at start only | `cmd/homeconnect2mqtt/main.go`, `internal/profile` |
| MQTT broker | tried again after 1 s at first, at most every 30 s later; the web page and the appliances run meanwhile | go-mqtt reconnects; then `connected`, `info`, status items, link states, changed values and documents go out again | `serve`, `PublishOnline` |
| Appliance | not waited for; tried again after 1 s, growing to 30 s, without end; one attempt takes 260 s at most with the default timeouts | the same; `online` is false, `connected` is 1 when no appliance is reachable | `homeconnect.Manager`, `ConnectLimit` |
| Home Assistant | nothing waits for it | its birth message sends the documents again | `subscribeBirth`, `resendDiscovery` |
| Home Connect cloud | not used by the bridge | not used | `docs/06-architecture.md` |
| Free web port | the bridge runs without the page and tries again, at most every 30 s | does not apply | `internal/web` |
| Supervisor or Docker | the add-on manifest names no watchdog; the image has no health check | the same | `addon/config.yaml`, `Dockerfile` |

A panic in the work for one appliance restarts only that work, after 1 s,
growing to 30 s. On a stop the appliances and the web server end first, then the
commands (5 s), then discovery, `connected` 0 and the broker connection; the whole
takes 9 s at most, or 3 s after the commands. The time the Supervisor allows is not
stated.

What the broker does not accept on a connection that stays is sent again after 2 s,
growing to 30 s (`internal/bridge/outage.go`).

The add-on runs without a `USER` line, with `/data`, `/share` (read and write)
and `/ssl` (read only). The container runs as uid 65532.

## Promises

| Event | What the documentation promises | Where |
| --- | --- | --- |
| Appliance goes or never comes | the other appliances go on; the connection is tried again without end | `docs/05-resilience.md` |
| Broker reconnect | each status item is published again | `README.md` |
| Upgrade | ids stay, so history and automations stay | `README.md`, changelog |
| Bridge stops or dies | `connected` becomes 0 | `README.md` |
| Restart command | accepted only where something starts the bridge again; refused in the add-on | `README.md`, `addon/DOCS.md` |
| Reports over a restart | kept, 20 per kind, where a data directory exists | `README.md` |
| Backup and the way back | what to keep; the ZIPs before a way back to 0.27.0 or older | `README.md`, `addon/DOCS.md` |
| Full disk, power cut | files are replaced whole; the add-on goes on with those of the last start | `docs/05-resilience.md` |
| Months of running | not stated | |

## Growth

| What grows with time or use | Limit | Code |
| --- | --- | --- |
| Waiting values of one appliance | 1024, the oldest goes, with a log line | `internal/bridge` |
| Features and topics | the description of the appliance | `internal/profile` |
| One message of an appliance | 1 MiB | `internal/homeconnect` |
| Descriptions in `/data/profiles` | not stated | `script/run.sh` |
| Retained topics of appliances that are gone | none; cleared by hand | `README.md` |
| Reports | 20 per kind | go-bridgeui |

## Checks that already run

The tests named here use simulated appliances and a broker in memory. None of
them starts from the files of an older release or runs for hours.

| Check | Covers | Does not cover |
| --- | --- | --- |
| `test` job: `TestAnExistingInstallationStartsAfterTheUpgrade` | an appliance entry from before 0.15.0 without `haid` | a whole old configuration; the add-on's start script |
| `test` job: `TestTheMigrationSweepClearsExactlyTheOldLayoutItOwns` | old topics go, those of others stay | a real broker; an appliance that is no longer configured is left on purpose |
| `test` job: `TestTheMigrationRetractsEveryPerEntityConfigBeforeTheDocument` | the order of the change of 0.13.0 | a stop between the two steps |
| `test` job: `TestIdentityGolden` | ids against a stored list | the list against each older release |
| `test` job: `TestTheCuratedFlipRemovesWhatItStopsPublishing` | the removals after `full` to `curated` | the way back to `full` |
| `test` job: `TestABrokerReconnectReassertsTheLinkAsItIsNow`, `TestABrokerReconnectRequeuesValuesThatChangedDuringTheOutage` | changes during a broker outage | a broker that is missing at start: `TestStartWaitsForTheBroker` |
| `test` job: `internal/bridge/outage_test.go` | birth message, refused subscriptions and publishes, former name, appliance taken out, unusable entry, late broker | a real broker and Home Assistant |
| `test` job: `cmd/homeconnect2mqtt/run_test.go` | page without a broker, taken port, the time of a stop | |
| `test` job: `script/run_test.go` | files of the last start, damaged inventory, options as values | the real Supervisor |
| `test` job: `TestDeviceRunRestartsAfterPanic` | restart after a panic, `online` false meanwhile | a worker that hangs |
| `test` job: `TestShutdownStopsDiscoveryBeforeTheOfflineMarker` | the order at the end of a stop | the whole stop and its time |
| `tlspsk` job | the package `internal/homeconnect` with the TLS-PSK build | a real appliance |

## Accepted by decision

| Limit | Where it is recorded |
| --- | --- |
| The sweep leaves topics of appliances that are not configured, except `online` | `internal/bridge/migrate.go`, `outage.go` |
| The documents stay after `HASS_ENABLE` was switched off; so do the topics under a former `MQTT_TOPIC` | `README.md` |
| `/api/health` says ok without a broker and without appliances | `docs/08-web-api.md` |
| A command for an appliance that is away is refused, "stop program" too | owner, 2027-01-01 |
| The restart command is refused in the add-on | `addon/DOCS.md` |
| One old configuration key has no effect instead of stopping the start (`MQTT_RETAIN`) | changelog, 0.15.0 |

## Slices

The topic letters are those of the method's catalogue: A upgrade, B backup and
restore, C interrupted and refused writes, D start and stop, E lost
dependencies, F long runs, G locks and callbacks, H load, I notice and repair,
J delivery, L MQTT bridges. The other go-\*2mqtt bridges use the same numbers.

| # | Slice (event, process) | Files | Catalogue topics | Last audit |
| --- | --- | --- | --- | --- |
| 1 | Upgrade, downgrade or restore, with the files, options and retained topics of the older version | `internal/config/`, `internal/profile/`, `internal/hass/`, `internal/layout/`, `internal/bridge/migrate.go`, `internal/bridge/tombstone.go`, `script/run.sh`, `addon/`, `Dockerfile` | A, B, J, L | 2027-01-01, 9df5cdc |
| 2 | The broker or Home Assistant goes and comes back, at start or while running | `cmd/homeconnect2mqtt/main.go`, `internal/bridge/`, `internal/haplane/` | E, I, L | 2027-01-01, 9df5cdc |
| 3 | An appliance goes and comes back, at start or while running, with commands in between | `internal/homeconnect/`, `internal/bridge/` | E, H, I | 2027-01-01, 9df5cdc |
| 4 | The bridge starts, stops, crashes or cannot write | `cmd/homeconnect2mqtt/main.go`, `cmd/hc-util/`, `internal/profile/`, `internal/diag/`, `script/run.sh`, `addon/` | C, D, I, J | 2027-01-01, 9df5cdc |
| 5 | Months of running, with appliances that come and go and callbacks that wait | `internal/bridge/`, `internal/homeconnect/`, `internal/state/`, `internal/web/` | F, G, H | 2027-01-01, 9df5cdc |
