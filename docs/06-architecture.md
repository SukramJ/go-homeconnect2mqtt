# Architecture

A daemon that keeps a connection to each configured appliance, publishes its
features to MQTT, applies commands from there, and describes the features to
Home Assistant. A second program, `hc-util`, prepares the configuration.

---

## 1. Principles

- One appliance does not affect another ([`05-resilience.md`](05-resilience.md)).
- Errors of the configuration end the start. An unreachable appliance does not.
- What an operator may want to change is a file beside the binary
  (`config.yaml`, `devices.yaml`, `mapping.yaml`); only the web UI is embedded.
- What the bridges of this family share is in modules: MQTT in `go-mqtt`,
  discovery, topics and maintenance in `go-hamqtt`, what Home Assistant accepts
  in `go-ha-catalog`, the dashboard in `go-bridgeui`.

---

## 2. Packages

| Package | Task |
|---|---|
| `cmd/homeconnect2mqtt` | the daemon: reads the configuration, connects MQTT, wires the parts |
| `cmd/hc-util` | `parse`, `dump`, `connection-test` |
| `internal/config` | `config.yaml`: file, environment, defaults, validation |
| `internal/profile` | archive, XML, types, `devices.yaml`, redaction ([`02`](02-data-model.md), [`03`](03-profile-format.md)) |
| `internal/homeconnect` | the protocol: sockets, encryption, messages, session, reconnecting, the appliance and its entities ([`01`](01-protocol.md)) |
| `internal/bridge` | one worker per appliance; values to MQTT, commands to the appliance, migration of older topics |
| `internal/layout` | every topic, composed in one place |
| `internal/haplane` | the daemon's use of `go-hamqtt`: discovery documents, availability, QoS |
| `internal/hass` | which feature becomes which entity ([`04`](04-device-mapping.md)) |
| `internal/mapping`, `internal/i18n`, `internal/slug` | `mapping.yaml`; German labels of enumeration members; identifiers |
| `internal/state`, `internal/web` | the cache and the device API behind the web UI ([`08`](08-web-api.md)) |
| `internal/diag` | codes and environment of the diagnostic reports |
| `internal/pincatalog` | a made-up appliance for the tests that record discovery and topics |
| `internal/version` | version, commit, date |

---

## 3. Start and stop

`run` in `cmd/homeconnect2mqtt/main.go` loads `config.yaml` (`--config`, else
searched), `devices.yaml` (`--devices`) and `mapping.yaml` (`--mapping`), then
connects MQTT, then runs the bridge and, when enabled, the web server in one
`errgroup`. The end of one, or a signal, ends both. The last will of the MQTT
connection sets `<name>/connected` to `0`.

---

## 4. Configuration

`config.yaml` is flat. A value is taken from the environment (`HC2M_` and the
key), else from the file, else from the defaults in
`internal/config/defaults.go`. All problems of a configuration are reported at
once. `config-template.yaml` lists every key with its meaning, and
`devices-template.yaml` those of an appliance.

---

## 5. An appliance at work

Each has a worker with a `homeconnect.Manager`, which connects, waits for the
end of the connection and connects again. While it runs,

- an update changes the entity, and the changed value goes to a queue of
  the appliance, so a slow broker does not hold up the connection; a full queue
  drops the oldest value with a log line;
- the state of the connection goes to `connection_state` and `online`;
- a command goes from the topic to the feature, is converted to its type, and is
  written, or starts or stops a program (`05-resilience.md` FK-4, FK-5);
- discovery is published at the start and again when Home Assistant comes
  online.

---

## 6. Quality

`make check` runs vet, the format check, the linter, the comparison of the two
changelogs and the tests with the race detector; CI runs the
tests, the other checks and the build of the `tlspsk` variant on Linux, and the
tests once a week on macOS. `make help` lists the
targets.

Tests replace one neighbour by a small fake each. The encryption is tested
against a counterpart written in the test, the session against a scripted
socket, topics and discovery against recorded files with a digest.

Release builds are without cgo, except those with TLS-PSK
(`01-protocol.md` §4): the Docker image and the add-on.

---

## 7. The web UI

Off unless `WEB_ENABLE` is set, and then on `127.0.0.1:8080`. Without it neither
the cache nor the server exists. The dashboard is `go-bridgeui`;
`internal/web/adapter.go` gives it the state, `routes.go` adds the device API.
[`08-web-api.md`](08-web-api.md) describes both.
