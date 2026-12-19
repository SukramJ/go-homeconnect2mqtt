# Diagnostic reports — fact note (wave 3)

Status 2026-12-18. Basis: `main` at `09a4d6a`, go-bridgeui v0.5.0
(`diagreport`), go-mqtt v1.9.1, go-hamqtt v0.44.0. Concept:
go-bridgeui `docs/concept-v1-diagnoseberichte.md` (§D.4 homeconnect,
§F wave 3). Every row names the line the signal comes from; the catalog in
`internal/diag/catalog.go` is built from this table.

## Signals per operation

### Start (`startup`)

| Step | Signal | Source |
| --- | --- | --- |
| config | `*config.ValidationError` (`Issues`), YAML/IO errors | `internal/config/validate.go:24`, `cmd/homeconnect2mqtt/main.go` `loadConfig` |
| config | removed keys (`cfg.Removed`), logged as `config.key_removed` | `main.go` (attribute was `key` — redacted by `profile.RedactAttr`, the false alarm of #59; renamed `option`) |
| devices | profile errors `profile.ErrInvalidProfile`, `ErrParser`, `ErrApplianceNotInProfile`, `ErrNoHaID` | `internal/profile/archive.go:50-52`, `devices.go:139` |
| mapping | `mapping.Load` error, logged and tolerated | `main.go` |
| mqtt | `Lifecycle.Start` returns the first attempt's error: `*mqtt.ReasonError` (CONNACK `NotAuthorized` 0x87, `BadUserNameOrPassword` 0x86), `mqtt.ErrInvalidCAFile`, `tls.*`/`x509.*` handshake errors, `net.OpError`/`net.DNSError` | go-mqtt `lifecycle.go:180-191`, `errors.go:61-64,108` |

### Connection (`connection`), per appliance

The reconnect loop (`internal/homeconnect/reconnect.go` `Manager.Run`) calls
`Connectable.Connect` per attempt and only logs the error
(`homeconnect.offline`, throttled). States: connecting, connected,
reconnecting (a drop of an established connection), offline (an attempt
failed), closing, closed. A new hook `ReconnectConfig.Attempt` wraps each
attempt with a context and receives its error.

| Code | Signal | Source |
| --- | --- | --- |
| `device-unreachable` | dial error from the socket: `*net.OpError`, `*net.DNSError`, `os.ErrDeadlineExceeded` before the handshake | `socket.go`, `socket_tls*.go` (`Socket.Connect`) |
| `tls-psk-unsupported` | `homeconnect.ErrTLSPSKUnsupported`: TLS appliance on the CGo-free build (#59) | `socket_tls.go:16` |
| `crypto-desync` | `*homeconnect.CryptoError` (HMAC mismatch, bad frame/padding): PSK/IV do not match the appliance | `errors.go:22` |
| `init-timeout` | `homeconnect.ErrHandshakeTimeout` (new sentinel; text unchanged): no `/ei/initialValues` within `HANDSHAKE_TIMEOUT` | `session.go` `handshake` step 1 |
| `services-forbidden` | `*CodeResponseError{Code: 403, Resource: "/ci/services"}` (#64) | `session.go` `handshake` step 3, `codes.go:71` |
| `device-closed` | `homeconnect: connection closed awaiting response` during the handshake | `session.go` `sendSync` |

Messages at header level: `Session.send`/`sendSync` see resource, action,
msgID and the response code; payloads are not recorded (`/ro/values`
writes carry user values, `/ci/authentication` a nonce).

### Command (`command`)

All refusals go through `Bridge.reject` (`internal/bridge/command.go`),
logged at warn with topic and payload (mqtt-smarthome 2.0 §3.3).

| Code | Signal | Source |
| --- | --- | --- |
| `command-unroutable` (common) | `bridge.command_unknown_feature` (no entity for the topic), `bridge.command_rejected` (conversion: structured value to a non-object, number out of format, bool parse) | `handleSet`, `writeValue` |
| `write-window-closed` | `*CodeResponseError{Code: 541}` after the bounded retries (FK-5) | `writeWithWindow`, `isWriteWindowError` |
| `feature-not-writable` | entity not writable after the retries (`bridge.write_not_writable`, `ErrNotWritable`) | `writeWithWindow`, `dispatch.go:19` |
| `write-refused` | `*CodeResponseError` with any other code (`CodeName` table, docs/01-protocol.md §9) | `writeWithWindow`, `runProgramCall` |
| `remote-control-off` | `*CodeResponseError` 537 `RemoteControlNotActive`, 538 `RemoteStartNotActive`, 539 `LockedByLocalControl` | `codes.go` |
| `device-offline` | write while the session is down (`ErrNotConnected`-like text from `send`) | `session.go` `send` |

"Accepted and reported back" is not "physically executed" (#93): the
report states the readback value and the following events, nothing more.

### Device profile (`device`) and recording (`recording`)

- Capabilities: `Appliance.Entities()` — each entity's `Desc` (name, uid,
  protocol type, access, enumeration, bounds, unit) from the profile.
- Coverage: `hass.Describe(e)` decides whether an entity is published and
  on which platform; the mapping catalog (`mapping.yaml`) curates
  features by name. Curated = catalog entry; generic = published by the
  fallback; skipped = not published (reason from the discovery filter);
  unknown = a value code without an enumeration entry.
- Recording: `Appliance.OnUpdate` fires per NOTIFY value (event-exact,
  interval 0). The bridge fans the callback out to a recorder.

## Identifiers and secrets

- Secrets (never in a report): `psk64`, `iv64` of every device,
  `MQTT_PASSWORD`, `WEB_PASSWORD`; plus the key list of
  `profile.RedactAttr` (`psk`, `iv`, `deviceid`, `serialnumber`,
  `shipski`, `mac`) as secret keys of the redactor.
- Identifiers (hashed in the public variant): device name, haId (carries
  the serial number, is a topic segment), host, profile file names.
- Subject: the device name — every appliance logger carries
  `device=<name>` (`internal/bridge/device.go:137-153`), one of the
  capture's default subject keys.

## Storage

`HC2M_DATA_DIR` (add-on: `/data`, set by `script/run.sh`), else
`$XDG_STATE_HOME/homeconnect2mqtt`, else `~/.local/state/homeconnect2mqtt`;
the reports go to `<dir>/diagreports`. Install kind: add-on when
`SUPERVISOR_TOKEN` is set, container when `/.dockerenv` exists, else binary.
