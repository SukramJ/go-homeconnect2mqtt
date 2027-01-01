# Changelog

All notable changes to this project are documented here. The format loosely
follows Keep a Changelog; versions track `internal/version/version.go`.

## [0.28.0] - 2027-01-01

### Changed

- **The appliances and the web page start first**, before the broker, and the page
  says when the broker is missing. A taken web port no longer ends the bridge: it
  logs the error and tries again.
- **One unusable appliance no longer stops the others.** An entry of
  `devices.yaml` without a key or an haId, or a description that is missing or
  cannot be read, costs this appliance only; the log, the start report and the page
  name it. Entries that clash still end the start, and so does the only
  appliance when it is unusable.
- **`/api/health` stays at 200** without the broker and with appliances switched
  off. It used to answer 503, and a health check then restarted a bridge that was
  working.
- An appliance that is taken out of the configuration while the bridge is stopped
  gets `online` false at the next start. Its values and entities stay.
- **The document of a former name is removed** when an appliance gets a new one.
  Home Assistant used to show the appliance twice.
- The container image has a volume `/data` (`HC2M_DATA_DIR`) for the diagnostic
  reports.
- The README says what belongs into a backup and what the way back needs. In the
  add-on, switch on **Watchdog**, so that Home Assistant starts it after a crash.
- Library updates: go-bridgeui v0.13.0, go-hamqtt v0.47.0,
  go-mqtt v1.10.1, go-ha-catalog v0.6.3.

### Fixed

- **A power cut or a full disk at the start of the add-on no longer damages the
  descriptions of all appliances.** They were written in place at every start;
  now a file is replaced only when it changes and its new content is complete. The
  add-on also starts when nothing can be written, or with a damaged
  `inventory.json`.
- **A newer profile ZIP beside the old one** of the same appliance no longer
  prevents the start; the one modified last counts.
- A restart of Home Assistant brings the documents again. The bridge used to
  recognise them as unchanged and sent nothing.
- What the broker did not accept is sent again while the connection stands:
  `connected`, `online`, values and documents. A refused subscription is made
  again; it used to end the bridge.
- An appliance that no longer answers requests is connected anew, although its
  connection still stands. First values it refused are asked for again.
- An appliance that accepts a connection and drops it at once is tried with a
  growing pause, and one that is off for days is in the log once an hour.
- A command during the setup of a connection is refused instead of sent with a
  wrong number.
- Quotes and backslashes in the add-on's options no longer break `devices.yaml`.
- The add-on stops with an error when the Supervisor does not answer at its
  start, instead of going on with empty settings.
- With a broker that answers, a stop takes at most about nine seconds.

- **The add-on waits for Home Assistant's MQTT service** when `mqtt_server` is
  empty and the service is not there yet, as after a power cut. It used to go on
  with `core-mosquitto` and no login until somebody restarted it.
- The add-on keeps the keys of the appliances over a start without their
  profile ZIP. It used to delete them at every start and read them from the ZIP
  again; with the ZIP gone from `/share/homeconnect` or not readable, the bridge
  refused the start for all appliances. Keys that were deleted by an earlier
  version come back with the ZIP.
- The bridge waits for the broker at start: a broker that is not ready yet,
  as after a power cut, is tried again after 1 s at first and at most every
  30 s later. The bridge used to end after one attempt, and the add-on could
  stay stopped. An `MQTT_SERVER` that cannot be used still ends the start, and
  a stop while it waits is a normal stop.

## [0.27.0] - 2026-12-30

### Fixed

- An attempt to connect always ends: `HANDSHAKE_TIMEOUT` also covers the dial
  and the opening of the WebSocket, on both transports, and the attempt as a
  whole is limited to two times `HANDSHAKE_TIMEOUT` plus seven times
  `SEND_TIMEOUT`. An address that accepts the connection and stays silent is
  `offline` after `HANDSHAKE_TIMEOUT` and is tried again, and the daemon stops
  at once while it waits for one. The report of an attempt that ran out of time after
  the appliance had accepted the connection has the code `init-timeout`.
- Closing a connection to an appliance no longer waits for the appliance: after
  a failed check or read it ends at once, otherwise it tries to send a close
  frame and is over within five seconds. An appliance that announced data and did not send it kept
  its worker from reconnecting.
- On an appliance with the command `BSH.Common.Command.StartProgram`, a request
  that names a program starts that program or fails. The command starts what is
  selected at the appliance, so the bridge now selects the program first and
  sends the command once the appliance reports it as selected. The start button
  still starts the program that is selected. After a start that failed, the
  selection can stay changed (`docs/05-resilience.md` FK-4).
- A value or a program that is given by its own name is always that one. With
  `LANGUAGE: de`, `Normal` could be taken for `NormalPlus`, whose label is
  `Normal +`, differently from one start of the bridge to the next. A label is
  now only compared with the values the feature has, or the programs the
  appliance has, and is refused when it fits more than one; so is a name
  that two values of one feature share, or a short program name that two
  programs share. A program whose short name is a number,
  like `001`, wins over a uid.

### Changed

- With `LANGUAGE: de`, options of a Home Assistant `select` that have the same
  label carry the value's name behind it, for example `Aus (Off)` and
  `Aus (UlOff)`: only the first of them could be chosen before. The state
  of such an entity in Home Assistant has the new text too, so automations that
  select the option, and triggers, conditions and templates that compare the
  state, need it. The published MQTT state is unchanged.
- Documentation: `docs/01-protocol.md` §3.5 says what the check value of the AES
  protocol covers and what it does not.

## [0.26.0] - 2026-12-30

### Added

- `WEB_ALLOWED_HOSTS`, `WEB_TRUSTED_PROXIES` and `WEB_ALLOWED_PEERS` say who may
  open the web UI (README, *Who may open the web UI*). All three are empty by
  default.

### Changed

- **You may have to act on this.** Without `WEB_USER` and `WEB_PASSWORD` the web
  UI answers its IP address and `localhost` only. If you open it by a name or
  through a reverse proxy, put the name into `WEB_ALLOWED_HOSTS` or set both
  credentials; until then it answers 403. The add-on needs nothing.
- **You may have to act on this.** If the bridge runs as a systemd unit of your
  own, `maintenance/set/restart` is accepted only with
  `Environment=HC2M_SUPERVISED=1`; the unit also needs `Restart=always`.
- The add-on's web UI answers Home Assistant's Ingress only, no other add-on or
  container.
- Every diagnostic report names the broker, the logins, the computer, the home
  directory and your own names as identifiers, so its public form hides them
  wherever they appear, also when the start failed.
- Library updates: go-bridgeui v0.11.0, go-hamqtt v0.46.0, go-mqtt v1.10.0.

### Fixed

- Text given as an environment variable or as an add-on option stays as typed: a
  password, a login or a topic that looks like a number or a switch was
  rewritten, `007` to `7`, `1.50` to `1.5`, `TRUE` to `true`. If your
  `HC2M_MQTT_TOPIC` or `HC2M_HASS_BASE_TOPIC` does, the bridge now uses it as you
  typed it: set the shorter form to keep the topics you have.

## [0.25.0] - 2026-12-24

### Changed

- The heads of the files name "The go-homeconnect2mqtt Authors" (`AUTHORS`), and
  the work a file has portions of; `NOTICE.md` lists the works and is in the
  release archives and images, with the licence texts. `docs/provenance.md` has
  the rules and `script/headercheck` checks them.
- Documentation: the pages on the protocol, the data model, the profile,
  resilience, the architecture and the web API are written anew and say what the
  bridge does. An entry in `devices.yaml` needs a `host`; `manual_host` has no
  effect.
- Library updates: go-bridgeui v0.7.1: a diagnostic report that could not be
  written to disk opens all the same, and the page gives the right advice for a
  command the bridge cannot route and for a finished recording;
  go-hamqtt v0.45.1, go-ha-catalog v0.6.2, go-mqtt v1.9.2.

### Fixed

- **A learn recording could crash the bridge.** When an appliance connected again
  while a recording ran, its first values and its changes were handled at the same
  time. They are now handled one after the other.
- **A change during the connect could get lost.** When an appliance changed a value
  right after it had sent its first values, the older value could replace the newer
  one until the next change. The order of arrival now counts.
- **`/api/health` no longer reports a quiet appliance as stale.** An appliance that
  had nothing to report for two minutes turned the status to `degraded` (HTTP 503).
  Now only an appliance without a connection does.
- **The web UI and `POST /api/devices/{device}/set` write like MQTT.** A number is
  rounded to the step and clamped to the range, a translated option (`geschlossen`)
  and `on`/`off`, `yes`/`no`, `1`/`0` are understood, and a write that meets a
  closed write window is tried again up to three times. `on` and `1` used to switch
  a feature **off**. A value the feature does not take is answered with 400
  `bad_request` instead of 500, and a request without a value no longer stops a
  program.
- **A set over MQTT that runs out of time while it waits for the write window is
  logged** instead of being dropped without a word.
- **A boolean an appliance sends as the text `1` is true**, no longer false.
- `/api/devices` fills `device_class` and `vib` (the model code, also shown on the
  page). `vib` needs a description from this release's `hc-util parse`; the add-on
  writes one at its start when it has the profile ZIP.
- The options of a selection on the page keep their order.

## [0.24.0] - 2026-12-20

### Added

- **Standalone Docker image** for amd64 and arm64, published with each
  release as `ghcr.io/sukramj/go-homeconnect2mqtt:<version>` and `:latest` (#88). It is
  built with cgo + OpenSSL (`-tags tlspsk`) like the add-on, so TLS-PSK
  appliances work in it too.

### Changed

- The root `Dockerfile` builds with cgo + OpenSSL and `-tags tlspsk` on an
  Alpine runtime (uid 65532 as before) instead of a cgo-free binary on
  distroless; `make docker` therefore also supports TLS-PSK.

## [0.23.0] - 2026-12-20

### Added

- **"Open issue" prefills more** (go-bridgeui v0.7.0): besides the title
  and the report, the issue form gets the bridge's version, the
  installation (bug report) and the model (device support).
- **Diagnostic reports** (go-bridgeui `diagreport`, concept
  `docs/concept-v1-diagnoseberichte.md` there). Every start, every appliance
  connection that fails or drops and every refused or failed `set` leaves a
  report: steps with typed errors (response code, crypto reason, broker
  reason code), the appliance's exchanges at header level (resource,
  action, code — never data), and the debug log of exactly that operation,
  whatever the log level. A diagnosis reads it into a stable code with who
  acts and what to try (14 Home Connect codes, e.g. `tls-psk-unsupported`,
  `crypto-desync`, `write-window-closed`; README *Diagnostic reports*). The
  web UI's new **Diagnostics** section lists them, downloads both variants
  and opens the issue form prefilled. Secrets (passwords, `psk64`, `iv64`)
  are in no variant; the public one hashes haId, serials, addresses and
  names. Kept: the newest 20 per kind in `$HC2M_DATA_DIR/diagreports`
  (add-on `/data/diagreports`), else the XDG state directory.
- **Reports over MQTT** (go-hamqtt v0.45.0, go-bridgeui v0.6.0):
  `<name>/maintenance/set/report` with an appliance's name cuts its device
  profile without the web UI, and `<name>/maintenance/report` carries the
  retained head of the newest report (code, who acts, summary) for a Home
  Assistant notification. Both follow `MQTT_MAINTENANCE`.
- **Device profile and learn recording** for appliances with missing
  features: every feature of the profile with its value and what the bridge
  maps of it (curated by `mapping.yaml`, generic, skipped with the reason,
  unknown), and a recording of every value the appliance reports while you
  operate it, with your notes. New issue form *Device support*
  (`device_support.yml`, also in German).
- Bug report form: a *Diagnostic report* field; with the pasted report the
  debug log and the topic dump are not needed (AI_POLICY.md updated).

### Changed

- `github.com/SukramJ/go-bridgeui` 0.4.1 -> 0.7.0.
- `sukramj.dev/go-hamqtt` 0.44.0 -> 0.45.0.
- The `config.key_removed` warning names the key as `option` instead of
  `key`, which the log redaction masked (#59).
- Issue guard pinned to `SukramJ/.github` v1.1.0, which accepts the
  diagnostic report instead of the two files.

### Fixed

- **Hood fan stage is set by starting the Venting program** (#93). Setting
  the *Venting level* of a hood to a stage above off (re)starts the
  `Venting` program with that stage as its option (and resets the intensive
  stage to off where the profile offers that) instead of writing the value.
  On a Bosch DWK87FN60/03, according to the reporter, the value write changed
  only the reported stage; the program start changed the motor speed
  (measured on that one model). The valid stages come from the hood's
  profile; a stage the profile does not list is refused, and a refused
  program start is now reported as an error. `FanOff` is sent as
  `DELETE /ro/activeProgram` (docs/05-resilience.md FK-4 item 4); on that model the value write left the
  fan running (reporter, #93); the DELETE is untested on hardware. Thanks to @Benniphx for the patch and the
  measurements on real hardware.

## [0.22.0] - 2026-12-13

### Changed

- `sukramj.dev/go-hamqtt` 0.42.0 -> 0.44.0.
- `sukramj.dev/go-ha-catalog` 0.5.0 -> 0.6.1 (Home Assistant 2026.12.2).
- `sukramj.dev/go-mqtt` 1.9.0 -> 1.9.1.
- `github.com/SukramJ/go-bridgeui` 0.4.0 -> 0.4.1.
- `github.com/coder/websocket` 1.8.15 -> 1.8.16.
- Built with Go 1.27.5.

### Documentation

- The README describes building and running the standalone Docker image
  (`make docker`).

## [0.21.0] - 2026-12-02

### Added

- **`HASS_BIRTH_TOPIC`** (add-on option `hass_birth_topic`): where Home
  Assistant announces its restart, for an installation whose MQTT
  integration uses a non-default birth topic. Empty (the default) keeps
  `homeassistant/status`. A topic with `+` or `#` is refused at start.
- **The MQTT circuit breaker is reset on every (re)connect** (go-mqtt
  1.9.0's recommendation): publishes in flight when the link dropped no
  longer leave the circuit open after the reconnect.

### Changed

- `sukramj.dev/go-hamqtt` 0.41.0 -> 0.42.0.
- `sukramj.dev/go-mqtt` 1.8.0 -> 1.9.0.
- `sukramj.dev/go-ha-catalog` 0.4.0 -> 0.5.0 (Home Assistant 2026.11.3).
- **Home Assistant's birth message is watched on `homeassistant/status`
  whatever `HASS_BASE_TOPIC` is.** Home Assistant derives its default birth
  topic from its default prefix, not from the discovery prefix; under a
  non-default `HASS_BASE_TOPIC` this daemon used to listen on
  `<HASS_BASE_TOPIC>/status`, where Home Assistant does not announce
  itself, and so missed its restarts. The topic is now the one go-hamqtt's
  runtime watches (`Runtime.BirthTopic`).
- **`MQTT_SERVER` with credentials or without a host is refused** at
  connect (go-mqtt 1.9.0). A `tcp://user:pass@host:1883` URL used to have
  its credentials dropped silently; put them in `MQTT_LOGIN` and
  `MQTT_PASSWORD`. The add-on builds the URL without credentials and is
  not affected.
- **The MQTT circuit breaker now sees a broker that stops acknowledging.**
  A state publish runs under a 5 s deadline, below the client's 20 s
  acknowledgement timeout, so it ended on its own deadline, which the
  breaker never counted; a publish that waited at least 4 s and then ran
  out of time now counts (`BreakerConfig.SlowPublish`). A publish refused
  while the broker link is down no longer counts (go-mqtt 1.9.0), so an
  outage alone no longer opens the circuit.
- **`<name>/maintenance/set/restart` is refused for 30 s after the daemon
  started** (go-hamqtt's restart latch), so a stream of restart commands
  restarts a supervised daemon (`HC2M_SUPERVISED`) at most once per 30 s; a
  later restart works as before. The add-on runs unsupervised
  (`HC2M_SUPERVISED=0`) and is not affected.
- The discovery sweep's snapshot window subscribes
  `<HASS_BASE_TOPIC>/+/+/config` and `<HASS_BASE_TOPIC>/+/+/+/config`
  instead of `<HASS_BASE_TOPIC>/#`; a broker ACL that granted only
  `<HASS_BASE_TOPIC>/#` still covers both.
- A `set` of `{"val":""}` (or a blank string) is now dropped like an empty
  payload, and the string inside `{"val":"…"}` is trimmed like a plain
  payload (go-hamqtt 0.42.0).
- The command router's shutdown drain is stated: accepted commands still
  run for up to 5 s at shutdown, and what has not started by then is
  discarded and logged (`publisher.command.stop_discarded`), as go-hamqtt
  0.42.0 now bounds it.
- The device-document size check measures the PUBLISH with go-mqtt's own
  encoder on the connection's protocol version (`PublishSize`) instead of
  adding an estimated 64 bytes to the topic and payload.
- Dependencies moved to their vanity import paths: `sukramj.dev/go-ha-catalog` v0.4.0, `sukramj.dev/go-hamqtt` v0.41.0, `sukramj.dev/go-mqtt` v1.8.0.
- go-ha-catalog 0.3.0 -> 0.3.1 (Home Assistant 2026.10.0), go-hamqtt
  0.38.0 -> 0.39.0, golang.org/x/sync 0.23.0 -> 0.25.0 (#79). The
  catalogue adds the `binary_sensor` device class `glass_break`; no entity
  of this bridge carries it, and no published payload changes.

### Fixed

- **`hc-util` usage line for `connection-test`** now names its real
  argument, `<devices.yaml>`, instead of `<device.json>` (#64).

## [0.20.1] - 2026-10-28

### Fixed

- **Appliances refusing the handshake with `403` on `/ci/services`**
  (#64). The `/ei/initialValues` response now sends its fields in the
  order `deviceType`, `deviceName`, `deviceID`. They used to go out
  alphabetically, and some firmwares (e.g. a Bosch WAV28G40 washer) read
  them by position and kept the device offline.
- **Outbound AES messages are capped at 1 MiB**, the limit inbound frames
  already had, so the padding allocation cannot overflow (CodeQL
  `go/allocation-size-overflow`).

## [0.20.0] - 2026-10-27

### Changed

- **The web UI follows Home Assistant's look** (go-bridgeui 0.4.0). In the
  add-on panel it takes Home Assistant's live theme — colours, light/dark
  mode and card style, custom themes included — and hides its own toggle.
  Opened directly it uses Home Assistant's default light and dark palettes,
  following the system preference, instead of the former navy theme.

## [0.19.0] - 2026-10-26

### Added

- **MQTT over TLS with a private CA.** `MQTT_TLS_CA` (add-on: `mqtt_tls_ca`)
  names a PEM CA bundle the broker certificate is verified against, and
  `MQTT_TLS_INSECURE` (add-on: `mqtt_tls_insecure`) explicitly skips the
  verification (logged as a warning at every start; refused together with
  `MQTT_TLS_CA`). TLS itself is still selected by the `ssl://` scheme of
  `MQTT_SERVER`; on a `tcp://` server both keys are ignored with a warning. An
  unreadable or unusable CA file stops the daemon at start with an error
  naming it. The add-on maps `/ssl` read-only for the CA, and both options
  also apply to the auto-discovered Home Assistant MQTT service.
- go-mqtt 1.7.0.

### Changed

- go-bridgeui v0.3.0: the dashboard translates value names and problem
  events through the bridge's labels, and a wide card no longer pushes the
  page past the window.

## [0.18.0] - 2026-10-26

### Changed

- **The web UI is go-bridgeui.** The dashboard is now the shared
  [go-bridgeui](https://github.com/SukramJ/go-bridgeui) module (v0.2.0), the
  same one go-mtec2mqtt, go-keba2mqtt and go-zendure2mqtt embed: status and
  health, every appliance with its state, programs and options, settings, a
  list of recent failed writes, and the controls Home Assistant has (selects,
  switches, numbers, command buttons) — written through the same path as an
  MQTT `set`. German or English after `LANGUAGE`, light/dark theme.
- **API.** The device API (`/api/devices…`, `POST /api/devices/{device}/set`,
  `/api/version`) is unchanged, except that `set` now takes JSON from the same
  origin only (403 cross-site, 415 for another content type).
  `/api/status`, `/api/health` and `/api/events` now have go-bridgeui's shape;
  `/api/health` still answers 503 while degraded. The typed SSE events and
  the `?device=` filter are gone.
- MQTT and Home Assistant are unchanged.

## [0.17.0] - 2026-10-12

### Changed

- go-hamqtt 0.37.0 -> 0.38.0, with `publisher.Config.SupersedeObserved` on.
  A per-entity discovery config that the device document replaced is now
  retracted only where the broker still retains one: the first document on
  each connection takes one short snapshot of the discovery prefix (about
  two seconds) and clears what it finds. Before, every connection sent one
  empty retained message per entity whether or not anything was there, and
  Home Assistant logged each as `Received a conflicting MQTT discovery
  message` — 79 WARNING lines per restart for three appliances, measured
  2026-10-12, long after the migration had finished. No entity, name or
  history changes; an installation still holding per-entity configs is
  migrated exactly as before.

## [0.16.0] - 2026-10-12

### Changed

- go-hamqtt 0.36.0 -> 0.37.0. The release adds scoped validation findings
  (`discovery.Inspect`), component containment (`discovery.Contain`,
  `publisher.Config.Contain`) and `InstanceConfig.ExtraFunc`. This bridge
  already withholds only the failing components of a device document
  (omitted, never tombstoned) with its own gate, so no behaviour changes and
  no re-publish is expected.

### Security

- Built with Go 1.27.2, which fixes Go standard-library vulnerabilities
  (net/http and HTTP/2, crypto/tls, net/textproto, html/template).
  golangci-lint v2.14.0 (reads Go 1.27.2's export data).

## [0.15.2] - 2026-10-06

**Entities that Home Assistant silently refused now appear, and appliance
availability is correct again after a broker outage.** Update and restart;
nothing else to do — but read the first point if you run
`HASS_DISCOVERY: full`.

### Fixed
- **Some settings and options never appeared in Home Assistant.** A setting
  or option that this bridge shows as a read-only sensor or binary sensor —
  typically a writable text setting such as a time zone, a favourite's name
  or the remote control level, or a setting the appliance reports read-only
  — was filed under the *Configuration* category. Home Assistant refuses to
  create a sensor or binary sensor in that category, so the entity never
  existed (nothing was logged by this bridge). These entities are now filed
  under *Diagnostic*, and appear. This had been the case since at least
  0.14.0.

  **What you will see after the update:** new entities on the device page,
  under *Diagnostic*. On the three appliances we test with that is 2 on a
  dishwasher, 9 on a hob and none on a washer, all of them **disabled by
  default**, so nothing new shows up on a dashboard until you enable it.
  With `HASS_DISCOVERY: curated` nothing changes on those appliances. An
  appliance that models more of its settings as text can gain more.
- **An appliance could be shown available (or unavailable) wrongly after the
  MQTT broker was away.** If an appliance dropped off or came back while the
  broker was unreachable, the bridge could not publish that, and on
  reconnect it restored the state from before the outage — until the
  appliance next changed its connection. On every broker reconnect the bridge
  now publishes each appliance's current `online` and `connection_state`,
  and every feature value it currently knows, so a value that changed during
  the outage is not left at the old one either.
- **A sensor whose value is text but whose catalogue entry describes a
  number showed no value.** If an appliance reports a feature as text or as
  a list of choices while `mapping.yaml` gives it a unit, a state class or a
  numeric device class (for example a battery level reported as an
  enumeration), Home Assistant expects a number and rejects every value.
  Such a sensor now keeps only what fits a text value; a list of choices
  gets its choices back.
- **A number with an invalid range or step in the appliance's description is
  no longer refused by Home Assistant**: a step of 0 (or below Home
  Assistant's minimum of 0.001) is left out, as is a minimum above the
  maximum, so Home Assistant uses its defaults instead of dropping the
  entity.

### Changed
- `mapping.yaml` no longer sets `entity_category: config` on eight dishwasher
  and common settings; the bridge already files a writable setting under
  *Configuration* and a read-only one under *Diagnostic*. If your own
  `mapping.yaml` asks for `config` on a feature that ends up as a sensor or
  binary sensor, the request is now ignored with a
  `hass.entity_category_refused` warning instead of costing the entity.
- If a single entity of an appliance is still invalid, it is now left out of
  the device document in **every** case the check can name an entity for —
  including a missing or unknown platform and a missing `unique_id` — and the
  rest is published. Only a problem with the device document itself (its
  device or origin block) still holds the whole document back.

### Correction to 0.15.1
- The 0.15.1 notes said Home Assistant "refuses a device document as a
  whole" when one entity is invalid. That is not so: Home Assistant checks a
  device document as a whole only for its device, origin and availability
  and for each entity's platform and `unique_id`; anything else costs only
  that one entity. The appliances that lost every entity in 0.15.0 lost them
  because **this bridge** held the whole document back. 0.15.1 already
  stopped doing that; the log message `hass.bundle_invalid` and the code
  comments now say it correctly.

## [0.15.1] - 2026-10-06

**Fixes 0.15.0 leaving appliances without any working entity in Home
Assistant.** Update and restart; nothing else to do.

### Fixed
- **No discovery document was published for an appliance that reports
  `BSH.Common.Option.RemainingProgramTime`** (dishwashers, washers, hobs, …).
  The log said `hass.bundle_invalid … state_class "measurement" is not allowed
  for device_class "timestamp"` on every publish. `mapping.yaml` called this
  value a `timestamp`, but the appliance reports the remaining *seconds*, so
  the entity also got the unit `s` and the state class `measurement` — a
  combination Home Assistant refuses, and it refuses a device document as a
  whole. This was already the case since 0.13.0, the first release with
  device documents: those appliances kept running on the per-entity
  discovery configs of 0.12, which pointed at the old topics (a fresh installation of 0.13.0 or later had
  no entities for them at all). 0.15.0 moved the
  topics and cleared the old ones, so their entities stopped updating.
  0.15.1 publishes the document again: Home Assistant re-points the existing
  entities (same `unique_id`, same entity ids, history kept), and the old
  per-entity configs are retracted as 0.13.0 intended.
- The entity is now what the appliance actually sends: **"Remaining program
  time" / "Restprogrammzeit"**, a duration in seconds, instead of "Program
  finish time" / "Programm-Endzeit", which never showed a value (Home
  Assistant cannot read a number of seconds as a point in time).
- Device class, unit and state class are now checked **as a combination**
  against Home Assistant's own tables before anything is published: a state
  class or unit Home Assistant does not allow for the final device class is
  left out (for example `measurement` on a read-only energy, volume or
  `timestamp` sensor), instead of costing the whole appliance its document.
- **One invalid entity no longer costs an appliance every entity.** If Home
  Assistant would still refuse a single component, that component is left out
  of the document with a `hass.component_withheld` error naming it, and the
  rest is published. It is not deleted: Home Assistant keeps the entity it
  already has, and its history, until a release renders it correctly. Only a
  problem with the document itself still withholds the whole document.

## [0.15.0] - 2026-10-06

**Breaking.** The MQTT topic tree moves onto the
[mqtt-smarthome 2.0](https://github.com/mqtt-smarthome/mqtt-smarthome/blob/master/SPEC.md)
convention, with every other project of this family (openccu-loom ADR 0083).
A clean break: there is no compatibility switch. **Home Assistant needs
nothing** — discovery re-points every entity and no `unique_id`, entity id,
device identifier or discovery topic changes, so history, areas, names,
dashboards and automations survive. Anything that reads the raw topics —
Node-RED, dashboards, scripts — has to move. The README has the old and the
new topics side by side.

### Changed
- **Topics are `<name>/<function>/<item…>`, and the device segment is the
  appliance's haId** instead of its name in `devices.yaml`:
  `<topic>/<device>/<Feature/Path>/state` → `<name>/status/<haId>/<Feature/Path>`,
  `…/set` → `<name>/set/<haId>/<Feature/Path>`,
  `<topic>/<device>/availability` → `<name>/status/<haId>/online`,
  `<topic>/<device>/connection_state` → `<name>/status/<haId>/connection_state`,
  `…/_control/{start,stop}_program/set` → `<name>/set/<haId>/_control/{start,stop}_program`.
  `<name>` is `MQTT_TOPIC`, default `homeconnect` as before.
- **`<topic>/status` (`online`/`offline`) becomes `<name>/connected`**: `0`
  when the daemon is not running (the Last Will, and on a graceful stop), `1`
  while it is on the broker but no appliance is reachable, `2` while at least
  one is. Every entity is available at `connected` 2 and its appliance's
  `online` item.
- **Every status item is a JSON object `{"val","ts","lc"}`**, retained, at
  QoS 0, published on change and again after every broker reconnect. Booleans
  are JSON booleans and numbers JSON numbers. **Enums carry their token** — the
  member name the appliance speaks (`On`, `Run`, `Present`) — instead of the
  localized label; Home Assistant still shows the labels, mapped in discovery.
  A German installation's event binary sensors (`ProgramFinished`, …) used to
  publish `Vorhanden` against a `payload_on` of `Present` and never turned on;
  they now do. A program item with no known program still publishes `None`.
- **`set`** accepts a plain value or `{"val": …}`; booleans as
  `true`/`false`, `1`/`0`, `on`/`off`, `yes`/`no` (before, anything but
  `true` wrote `false`); numbers are rounded to the feature's step and clamped
  to its range; enums by token in any case, localized labels still accepted.
  Empty and retained messages are ignored, a rejected or failed request is
  logged at `warn` with its topic and payload, and `set` is subscribed at QoS 1.
- `MQTT_QOS` now governs only the discovery documents, `connected` and the
  Last Will; status items are QoS 0 and `set` QoS 1 whatever it says.
- `MQTT_TOPIC` must be a single topic level: a value with `/`, `+` or `#` is
  refused at start.

### Added
- **`<name>/info`**: retained JSON naming the running instance — `name`
  (`go-homeconnect2mqtt`), `version`, `spec`, `go`, `host`, `pid`, `started`,
  `maintenance`, `commit`, `build_date`, `appliances`, `language`.
- **Maintenance topics**, on by default: `<name>/maintenance/set/loglevel`
  (`error`/`warn`/`info`/`debug`, until the next start),
  `<name>/maintenance/set/restart` (a graceful stop — `connected` 0, exit 0 —
  only where a supervisor restarts the process: `HC2M_SUPERVISED=1`/`0`, else
  systemd, Kubernetes or a container is detected; refused at `warn`
  otherwise) and retained `<name>/maintenance/stats`. New options
  `MQTT_MAINTENANCE` (default `true`) and `MQTT_STATS_INTERVAL` (seconds,
  default `60`, `0` = off). **Anyone who may publish on the broker can use
  them**: secure the broker with per-client ACLs (the daemon needs `<name>/#`
  and the discovery prefix) or switch maintenance off.
- **`haid` in `devices.yaml`**: the appliance's haId, the new device segment.
  `hc-util parse` prints it in its snippet and records it in the cached
  description. The daemon takes the key, else the description's record, else
  the description's file name without extension (`hc-util parse` has always
  named it `<haId>.json`). **An upgrading installation starts unchanged**: it
  has neither of the first two, so its topics land under the file name — the
  real haId on the documented setup path — and the log says
  `bridge.haid_from_description_filename` once per appliance at `warn`, with
  the remedy (add `haid:` or re-run `hc-util parse`; a different haid set
  later moves that appliance's topics once). Only a device none of the three
  yields a valid haId for, or two devices resolving to the same one, are
  refused at start, naming the devices.
- **The migration sweep**: on every start the daemon reads back, for a few
  seconds, what the broker retains under the old tree and clears exactly the
  topics the old release published for the configured appliances, plus the
  old `<topic>/status`, and status items an appliance no longer has. It never
  matches by prefix — another instance's topics, an unconfigured appliance and
  anything else under the root survive — and a second start finds nothing.
  An appliance whose `devices.yaml` name is a function name (`status`, `set`,
  `get`, `info`, `meta`, `connected`, `maintenance`) keeps its old topics,
  which have to be cleared by hand.

### Removed
- `MQTT_RETAIN`: status items are always retained (mqtt-smarthome 2.0 §3.2).
  A leftover key is ignored with a `config.key_removed` warning.

### Add-on
- New options `maintenance` (default on) and `stats_interval` (default 60).
  The add-on sets `HC2M_SUPERVISED=0`: the Supervisor does not restart an
  add-on that exits cleanly, so a restart over MQTT is refused rather than
  stopping the add-on; restart it from Home Assistant.
- A device's `haid` is written to `devices.yaml` and is now the device segment
  of its topics. An add-on installation needs no change: the add-on re-parses
  the profile ZIPs on every start, so the description records the haId, and
  a device without `haid` falls back to its description's file name as
  above.

## [0.14.0] - 2026-10-02

### Changed
- Built with Go 1.27.1 (the add-on image and CI move from Go 1.26). Nothing
  changes in behaviour or configuration; building from source now needs Go 1.27.1 or newer.
- Updated the shared libraries to their Go 1.27 releases: go-mqtt 1.6.0,
  go-ha-catalog 0.3.0 and go-hamqtt 0.35.0.
- Internal cleanups only: the Go 1.27 code modernizers were applied, dotted
  names are split with `strings.CutLast`, and the injected clocks and sleeps in
  the bridge, reconnect loop and state store were removed in favour of the real
  clock, with their tests reworked to run on `testing/synctest`. No entities,
  topics, payloads or options change.

## [0.13.0] - 2026-09-14

### Changed
- **Home Assistant discovery is now one retained *device document* per
  appliance instead of one retained config per entity.** Where this daemon
  published 687 topics under
  `homeassistant/<platform>/<appliance>/<feature>/config`, it now publishes a
  single `homeassistant/device/<appliance>/config` (~460 KB) that carries
  every component. Home Assistant reads both forms; a document is what it
  asks new integrations to publish, and it is one message per appliance
  instead of several hundred on every reconnect.
  **What you will see:** nothing, if it goes well. No entity id, unique id,
  device identifier or history changes — Home Assistant keys the registry on
  `unique_id`, which does not move — so entity names you renamed, areas you
  assigned, dashboard cards and automations all survive. The old per-entity
  configs are retracted first, in the same step, because Home Assistant
  refuses a document while a per-entity config for the same `unique_id` is
  still retained (and refuses the reverse just as firmly), reporting only
  `WARNING [mqtt.entity] Received a conflicting MQTT discovery message`.
  **If the daemon is killed part-way through the migration** — after the
  retractions, before the document — the appliance's entities are *gone*, not
  unavailable, until the daemon is started again. The next start redoes both
  halves: nothing is remembered across a restart, by design.
  **If your broker limits the packet size** below the size of the document,
  the migration is refused *before* anything is retracted, your existing
  entities are left exactly as they are, and the daemon logs
  `hass.bundle_publish` naming the size and the broker's limit. Raise the
  broker's `max_packet_size` (Mosquitto's default is unlimited; EMQX's is
  1 MB) and restart. A broker that advertises no limit, and an MQTT 3.1.1
  broker, are treated as "no limit", never as a small one.
  **If you roll back to an earlier release**, the retained device document is
  still on the broker and the old release's per-entity configs will be
  refused the same way, leaving you with no entities. Clear the document
  once, by hand, before or after starting the old version:
  ```sh
  mosquitto_pub -h <broker> -u <user> -P <password>     -t 'homeassistant/device/geschirrspuler/config' -r -n
  ```
  The last path segment before `config` is the *slug* of the appliance name
  as it appears in `devices.yaml` — `Geschirrspüler` becomes
  `geschirrspuler`, not `Geschirrspüler` and not `geschirrspüler`. Copy the
  topic verbatim from the daemon's own `hass.bundle_published` log line
  rather than assembling it; that is the one spelling that cannot be wrong.
  Repeat it once per appliance. Home Assistant will then re-adopt the same
  entities from the per-entity configs, with their history.
  **A component this daemon stops publishing is now removed, not stranded.**
  Under the per-entity form, a feature that left this daemon's set — excluded
  in `mapping.yaml`, dropped by switching `HASS_DISCOVERY` from `full` to
  `curated`, or missing after an appliance is replaced or its description
  file changes — had its retained config cleared and its entity disappeared.
  A device document does not remove a component by omitting it, so for one
  release such an entity stayed in Home Assistant, reading *available* and
  showing its last value. It is now removed: the document carries a
  *tombstone* for it — an entry holding a platform and nothing else, which is
  how Home Assistant is told to delete a component — and the stale per-entity
  config is retracted alongside it.
  To know what the previous document declared, the daemon reads it back from
  the broker once per connection, immediately before the first publish of
  that connection (a short subscription to
  `<discovery prefix>/device/+/config`). Every way that read can go wrong
  produces *fewer* removals and never different ones: a window that sees
  nothing, a document that does not parse, a component that names no topic of
  this instance's, and a component this daemon still publishes are all simply
  not removed, and the publish proceeds exactly as it would have without the
  read. In particular a document written by a *second instance* of this
  daemon — which addresses the same topic, because `MQTT_TOPIC` appears in
  neither the discovery prefix nor the node id — is judged component by
  component against this instance's own root, so a sibling's entities are
  never deleted.
  **What that costs, measured:** the cheapest trigger is a single option, and
  it is not a rarity — switching `HASS_DISCOVERY` from `full` to `curated`
  drops **510 of 687 components** per appliance, and all 510 are now
  *deleted* from Home Assistant, together with their recorder history and
  anything that references them. Setting the option back to `full` re-creates
  the entities; it does not bring their history back. The daemon says so on
  start, once per appliance:
  `WARN hass.curated_components_omitted device=… omitted=510 published=177`.
  The curated document grows from ~123 KB to ~158 KB on the one connection
  that carries the removals and shrinks back on the next; the full document
  is unchanged at ~473 KB, because a `full` render omits nothing.
- The daemon now re-publishes discovery on every broker (re)connect, not only
  when an appliance reconnects or Home Assistant restarts. A broker that came
  back without its retained store previously left every entity missing until
  the daemon itself was restarted.
- Every MQTT topic this daemon builds is now composed in one place
  (`internal/layout`) instead of six across three packages. The state topic
  was built twice and the two synthetic program buttons' command topic was
  spelled twice — once by the discovery layer that advertises it, once by the
  handler that acts on it, with nothing comparing them. Nothing on the wire
  changes.
- Both discovery payload builders (the feature-derived entities and the two
  synthetic program buttons) now share one function for the keys every entity
  carries, so a key added to one cannot be missing from the other. Nothing on
  the wire changes.
- `mqttSession` is replaced by `mqtt.SplitClient` from go-mqtt v1.4.0.
- The daemon's publish and subscribe loops now run on the shared
  [`go-hamqtt`](https://github.com/SukramJ/go-hamqtt) `publisher` package
  instead of four hand-rolled copies of the same thing: entity state and
  availability, the inbound command routing, the birth/Last-Will pair on
  `<MQTT_TOPIC>/status`, and the sweep that clears retained discovery
  configs this daemon no longer publishes. **Every published topic, every
  QoS and every retain flag is unchanged** — that was measured against a
  byte-level pin of the whole topic tree, not assumed. Four operator-visible
  effects:
  - **Far fewer broker messages.** An appliance re-reports every feature on
    every notification whether or not anything moved, and each of those used
    to cost one retained publish and one Home Assistant state evaluation.
    An unchanged value is now compared and dropped. A changed one still goes
    out, and a reconnect re-sends everything, so nothing can be left stale by
    a broker that came back without its retained store.
  - **Commands no longer run on the MQTT read loop.** Each one used to start
    its own goroutine, unbounded and unordered, because a Home Connect write
    blocks for seconds and would otherwise stall acknowledgement handling
    into a spurious reconnect. There is now a worker pool that preserves the
    order of two commands on the same topic.
  - **The orphan sweep opens one snapshot subscription
    (`<HASS_BASE_TOPIC>/#`) instead of two narrower ones.** What it is
    willing to delete got *narrower*, not wider: a retained config must be
    in the five-segment form this daemon publishes, on one of the six
    platforms it emits, under the node id of a device in this instance's
    configuration, and its payload must carry a `unique_id` in the
    `homeconnect_` namespace *and* a state topic under this instance's own
    `MQTT_TOPIC`. A second instance of this daemon on the same broker, with
    a different `MQTT_TOPIC` and an appliance of the same name, is
    untouchable by it.
  - **A reconnect re-announces "online" and rebuilds what the daemon
    believes the broker holds.** Previously only the first connect did, so a
    reconnected daemon could sit "offline" in Home Assistant while happily
    publishing state nobody displayed.
- Bump [`github.com/SukramJ/go-mqtt`](https://github.com/SukramJ/go-mqtt)
  v1.3.0 -> v1.5.1. Two minors, both relevant. v1.4.0 adds
  `mqtt.SplitClient`, which makes this daemon's hand-rolled `mqttSession`
  redundant (not yet removed). v1.5.1 fixes a double-dispatch defect: through
  v1.5.0 a delivery carrying no subscription identifier was matched by topic
  against stamped subscriptions too, so a consumer with a broad subscription
  overlapping its own command tree could run a handler twice per published
  message. This bridge subscribes to the whole device sub-tree
  (`<root>/<device>/#`), which makes it the most exposed of the sister
  projects; its remaining filters do not overlap it, so no doubled write has
  been observed. No source changes were needed.

### Fixed
- **A second instance of this daemon whose `MQTT_TOPIC` sits *under* the
  first's had 510 of its live entities deleted from Home Assistant, over and
  over.** Which retained discovery payloads belong to this instance was
  decided by a topic *prefix*: a component was claimed when every topic it
  named began with `<MQTT_TOPIC>/`. `MQTT_TOPIC` only has to be non-empty, so
  `homeconnect` and `homeconnect/kitchen` are two legal roots — and every
  topic the second instance names begins with the first one's root. Driven
  over the shipped catalogue, the outer instance claimed **687 of 687** of
  the inner one's components and wrote a removal entry for the 510 that were
  live: Home Assistant deleted those entities, with their recorder history,
  areas, renames and every automation, script and dashboard card naming
  them. The inner instance republished them and the outer one deleted them
  again on its next connection — permanently. Attribution is now an **exact**
  match against a topic only one instance renders (`<MQTT_TOPIC>/status`, or
  `<MQTT_TOPIC>/<appliance>/availability`), never a prefix. Nothing on the
  wire changes for a single instance, and two instances with disjoint roots
  were never affected. Two instances sharing one `MQTT_TOPIC` root are still
  indistinguishable — give each its own root.
- **Two configured appliances whose names differ only in case, spaces or
  punctuation deleted each other's entities on every pass.** The devices file
  rejected two identical names, but the string that matters is the Home
  Assistant node id, and it folds: `My Oven` and `my-oven` are both
  `my_oven`. Both appliances then shared one retained discovery document, one
  `unique_id` namespace and one removal memory, so each pass removed
  everything the other had just declared. The daemon now refuses to start on
  the collision and names both appliances and the id they share.
- **`MQTT_QOS: 0` did nothing: every installation that asked for
  at-most-once got at-least-once.** The value was read into a plain
  integer and the defaulting step could not tell an explicit `0` from an
  absent key, so it overwrote it with `1` before anything else saw it —
  while `config-template.yaml` offered the key, validation accepted `0..1`,
  and the conversion to the publisher's vocabulary handled `0` correctly.
  The setting is now carried the same way `MQTT_RETAIN` is, so an explicit
  `0` survives, from the file and from `HC2M_MQTT_QOS` alike. An
  installation that never set the key is unaffected: absent still means
  `1`.
- **Home Assistant's retained birth message made every boot do the discovery
  migration twice, with a window in which the appliance had no config at
  all.** Home Assistant publishes `homeassistant/status` retained, so the
  broker replays `online` the instant this daemon subscribes it — which it
  does *before* the one-shot `HASS_DISCOVERY_REFRESH` migration runs. The
  birth handler then published every appliance's document into exactly the
  window the refresh was about to clear: 687 retractions and a ~460 KB
  document written, the refresh retracting that document, Home Assistant
  removing the device and every entity on it, and a second pass three
  seconds later putting them back. The end state was correct, so nothing
  failed visibly; the cost was a whole extra migration per appliance per
  boot, two fleet-wide sweeps running at once, and a stretch of time with no
  discovery config that a shutdown or a dropped link inside it made
  permanent. The birth handler and the (re)connect hook are now the same
  single pass, which waits for the migration, runs one appliance sweep at a
  time and stops when the daemon does.
- **A second instance of this daemon on the same broker could have its button
  entities deleted by the first.** Two instances with different `MQTT_TOPIC`
  roots, the same `HASS_BASE_TOPIC` and an appliance name in common publish
  byte-identical config topics and unique ids, so the orphan cleanup tells
  them apart by the topics inside the payload. A `button` config carries no
  `state_topic` — twenty per appliance — and for those the check fell back to
  the shared `homeconnect_` name prefix and claimed the other instance's as
  its own. Reachable with one instance in `curated` mode and one in `full`,
  and whenever `HASS_DISCOVERY_REFRESH` was used. The check now reads every
  topic a payload names (`state_topic`, `command_topic`, the availability
  sources) and requires all of them to be under this instance's own root.
- The daemon's own birth and death markers could rejoin the MQTT circuit
  breaker after a refactor, because the topic that keeps them off it was
  spelled twice at the composition root. A connection drop opens the breaker,
  so the first act of a reconnected daemon — announcing itself online — would
  have been refused, leaving every entity unavailable until a recovery probe
  happened to succeed.
- Discovery could still be published after the daemon announced itself
  offline on shutdown, leaving a retained "online"-era config behind.
- **Eleven entities per appliance were being discarded by Home Assistant
  without a word.** `mapping.yaml` mirrors the official `home_connect`
  integration, where thirteen features are *binary* sensors, so it gives them
  a `device_class` from the binary-sensor vocabulary — `door`, `plug`,
  `connectivity`, `light`, `battery_charging`. Whenever an appliance reports
  one of them as anything but a plain on/off value (nine refrigeration doors
  and the charging connection arrive as text), this daemon publishes it as a
  `sensor`, and the `sensor` platform declares none of those classes. Home
  Assistant dropped each config during schema validation: no error, no log
  line, no entity, while the other 676 appeared normally. The daemon now
  checks every `device_class` against Home Assistant's own per-platform
  vocabulary before publishing it, and logs
  (`hass.device_class_refused`) any catalogue override it has to drop.
  **What you will see:** eleven entities appear where nothing was, as
  disabled-by-default diagnostics; ten of them without an icon or device
  class, and *Battery charging state* as a proper enumeration sensor with a
  translated options list. No entity id, unique id or platform changes, so no
  history is lost and there is nothing to do by hand. On an appliance with no
  refrigeration compartments — a dishwasher, an oven — nine of the eleven are
  features the appliance does not have and never appear at all.
- **Entities now go unavailable when the daemon dies.** The Last Will wrote
  `<MQTT_TOPIC>/status` and no discovery payload referenced it, so on a
  crash, SIGKILL or an unclean broker loss every entity stayed *available*,
  showing its last retained value indefinitely. Every payload now declares
  both availability levels — the bridge status topic and the device
  availability topic — with `availability_mode: all`. The topic itself did
  not move (it was already in the daemon's own publish root, not in Home
  Assistant's discovery tree), so there is no retained copy to clear and an
  automation watching it keeps working. The Last Will also goes out at
  `MQTT_QOS` now instead of QoS 0, matching the birth publish.
- A writable *selected program* element on an appliance that exposes no
  programs was published as a `select` with an empty `options` list — a
  visible, writable dropdown that could never be set. It is now a read-only
  sensor, as the non-writable case has always been. The superseded `select`
  config is retracted by the daemon itself on the next discovery run; no
  operator step. That one entity re-registers under the `sensor` domain.
- German dropdown options were sorted by their English originals: the
  operating state read `Auto, Aus, Ein` (Auto/Off/On). Localised options are
  now sorted in the display language, with umlauts collated as DIN 5007-1
  does. The option *set* is unchanged, so retained state stays valid.
- The device's command subscription (`<root>/<device>/#`) matched all 689 of
  this daemon's own publishes for that device and the broker echoed every one
  of them back. It now subscribes with MQTT 5.0 No Local, and checks that an
  arriving topic is a command topic before dispatching anything — the latter
  matters because No Local does not cover the retained replay a broker sends
  on subscribe, and because with `MQTT_RETAIN: false` every state publish used
  to spawn a goroutine whose only job was to return.
- A device name in `devices.yaml` is validated. `+` and `#` are rejected
  because the subscription filter does not escape them (a device named `#`
  subscribed the daemon to every topic on the broker); so are control
  characters, invalid UTF-8, and a name with no ASCII letter or digit, which
  produced an empty Home Assistant node id. Non-ASCII names such as
  `Geschirrspüler` remain fully supported, and so does a name containing `/`.

### Added
- Golden-file pins for everything published to Home Assistant: all 687
  discovery payloads per appliance (in both languages, both `HASS_DISCOVERY`
  modes, with and without `mapping.yaml`) together with their topic, QoS and
  retain flag, the identity plane on its own, and the complete state /
  command / availability / subscription tree. Test-only; nothing on the wire
  changes. See `notes/adr0070-phase7-measurement.md`.

### Removed
- Stop publishing `object_id` in HA discovery payloads (entity configs in
  `internal/hass/payload.go` and the program-control buttons in
  `internal/hass/discovery.go`). Home Assistant's MQTT discovery schemas are
  `extra=REMOVE_EXTRA`: a key no platform declares is dropped on arrival,
  silently — no error on the wire, no log line. Measured against the schemas
  of Home Assistant 2026.9, `object_id` is accepted by **0 of the 32 MQTT
  platforms**, `default_entity_id` by 28. The key added in 0.10.1 has
  therefore been doing nothing since HA removed it; it was only dead weight in
  every retained config and misleading to anyone reading those payloads. No
  user-visible effect: every payload already carried `default_entity_id` with
  the identical English, language-independent seed, so entity ids are
  unchanged.

## [0.12.0] - 2026-08-16

### Changed
- Bump [`github.com/SukramJ/go-mqtt`](https://github.com/SukramJ/go-mqtt)
  v1.2.0 -> v1.3.0, an audit release with 42 findings fixed. No source
  changes were needed on our side — the new API surface
  (`LifecycleConfig.FlapWindow`, `ConnectResult.ServerKeepAliveSet`) is
  additive and this bridge doesn't touch either.
- Behavior change: a connection that drops within 10s of connecting now
  reconnects with exponential backoff instead of immediately (flap
  damping, `LifecycleConfig.FlapWindow`, new default). Our `LifecycleConfig`
  in `cmd/homeconnect2mqtt/main.go` sets `InitialBackoff`/`MaxBackoff`/
  `Jitter`/`Logger` only, so it inherits the new default — a broker that
  bounces the link repeatedly right after connect no longer produces a
  tight reconnect loop.
- The publish-path circuit breaker (`mqtt.NewBreaker`, wired in
  `cmd/homeconnect2mqtt/main.go`) no longer opens on client-side
  validation errors (e.g. `protocol.ErrProtocolViolation`); only genuine
  broker-side/transport failures count toward its 5-failure threshold, so
  `homeconnect2mqtt.mqtt_breaker_state` now reflects broker health more
  accurately.
- Also inherited without code changes: no spurious reconnect after an
  intentional `Lifecycle.Stop` (our clean-shutdown path), and stricter
  inbound wire validation (a malformed broker frame now tears the
  connection down per MQTT §4.13 instead of being tolerated).

## [0.11.1] - 2026-08-07

Discovery fixes: Home Assistant rejected three classes of config payload, so
the affected entities never appeared.

### Fixed
- Event binary sensors no longer carry `device_class: enum`. `enum` is a
  sensor-only class, and HA discards the whole entity when it sees it on a
  binary sensor. Discovery now validates `device_class` against the platform
  it publishes to (and drops `unit_of_measurement`/`state_class` where the
  platform has none), so neither the heuristic nor an operator override can
  produce a config HA refuses. `device_class: enum` is also removed from the
  38 event features in the shipped `mapping.yaml`.
- Command buttons publish the required `command_topic` (plus
  `payload_press: "true"`, the value written to the boolean command feature)
  and no longer a meaningless `state_topic` — previously HA logged
  `required key not provided @ data['command_topic']` and skipped them, so
  `PauseProgram`/`ResumeProgram` and friends were missing.
- An active/selected program that does not resolve to a named program —
  idle (raw uid `0`), or a uid the profile does not name — publishes `None`
  instead of the raw uid, which HA logged as `Invalid option` while keeping
  the stale value. `None` clears the select and sets the sensor unknown.

## [0.11.0] - 2026-07-07

Hardening release: an adversarially verified audit across untrusted input,
secrets handling, concurrency and resource safety — every confirmed finding
fixed, each fix covered by tests.

### Security
- Reject unsafe `haId` values from profile archives (`^[A-Za-z0-9._-]+$`,
  no `.`/`..`): a crafted ZIP index could previously escape the `--out`
  directory via `haId: "../../…"` and write files anywhere. Unsafe profiles
  are skipped + logged per lenient loading; `hc-util parse` keeps a
  belt-and-braces file-name check.
- Cap ZIP inflation while parsing profile archives (16 MiB per entry,
  64 MiB per archive, declared-size fast reject): a decompression bomb now
  yields `ErrInvalidProfile` instead of OOMing the process; other archives
  in the directory still load.
- Cap the `POST /api/devices/{device}/set` body at 1 MiB (413
  `payload_too_large`) and reap idle keep-alive connections
  (`IdleTimeout` 120 s) on the diagnostics web server.
- `WriteInventory` recreates the inventory file, so the documented 0600
  mode holds even when a lax-permission file already exists at the path.
- Structural redaction enforcement: `DeviceConfig`/`DeviceProfile`/
  `InventoryEntry` implement `slog.LogValuer` (PSK/IV always masked) and
  both binaries install a `ReplaceAttr` guard that masks any secret-keyed
  log attribute (psk/iv/serialNumber/mac/shipSki/deviceID, all common
  casings).

### Fixed
- A failed connect attempt now tears down its half-open connection: the
  reconnect manager closes the connection on connect failure and a failed
  session handshake self-cleans. Previously every retry against a
  handshake-failing appliance leaked one socket + receive-loop goroutine,
  and the stale loop raced the next attempt's session state.
- The session receive loop runs on a connection-scoped context: setting
  `ReconnectConfig.ConnectTimeout` no longer kills every successfully
  established connection the moment the connect phase ends.
- AES transport sends hold one lock across encrypt + wire write, so
  concurrent commands can no longer put frames on the wire in a different
  order than the CBC/HMAC chain advanced (an unrecoverable desync).
- TLS-PSK (cgo) transport: the `Read`/`Write` pumps re-check `closed`
  under the lock, fixing a potential SIGSEGV when `Close` frees the
  OpenSSL objects while a blocking read is being unblocked.
- A recovered device-worker panic no longer silently kills that device
  until restart: the worker publishes offline, backs off (1 s doubling to
  30 s) and re-enters its reconnect loop, so retained availability can no
  longer stick at `online` with stale values.
- Web server shutdown no longer stalls the full 5 s budget while an SSE
  client is connected: open SSE streams are told to end when shutdown
  starts (regular in-flight requests keep the full grace window), and a
  shutdown error is logged + force-closed instead of discarded.

### Changed
- Adopt [`github.com/SukramJ/go-mqtt`](https://github.com/SukramJ/go-mqtt)
  v1.2.0 (up from v1.1.0): the client's own hardening release (28 verified
  findings — serialized connect/disconnect, cross-epoch quota/packet-id
  protection, typed ack waiters against forged acknowledgements, decoder
  robustness). No exported signatures changed.

### Added
- Active WebSocket heartbeat: the `HEARTBEAT` config option (default 20 s)
  is now actually wired — a failed ping drops the connection so a silently
  dead appliance is detected within seconds instead of minutes of stale
  `online` state.
- Entity state publishes are decoupled from the appliance receive loop via
  a per-device bounded FIFO publisher: an MQTT broker brownout can no
  longer stall websocket frame processing. Every transition is preserved in
  order (event pulses like `Present → Off` are never coalesced away); only
  a full backlog (1024 entries) drops the oldest update, with a warning.
- Panic isolation now also covers the appliance data path and the publish
  drain goroutine: a malformed frame drops that frame (not the daemon),
  and a panicking MQTT publish drops that publish (not the process).

## [0.10.1] - 2026-07-06

### Fixed
- Publish `object_id` alongside `default_entity_id` in every HA discovery
  payload (entities and the program-control buttons). Current Home Assistant
  releases do not yet honour `default_entity_id` reliably
  ([home-assistant/core#157241](https://github.com/home-assistant/core/issues/157241)):
  the seed is ignored and HA derives a generic `entity_id` from the localized
  name instead. The deprecated-but-still-working `object_id` fixes that on
  current HA, while `default_entity_id` keeps future HA correct. Both carry the
  same English, language-independent seed; only the display `name` is localized
  and `unique_id` stays independent.

## [0.10.0] - 2026-07-04

### Added
- Adopt the circuit breaker shipped with
  [`github.com/SukramJ/go-mqtt`](https://github.com/SukramJ/go-mqtt) v1.1.0
  (up from v1.0.0, additive release): the bridge's publish path (device
  state, discovery configs, orphan-reconcile cleanups) now fails fast with
  `ErrCircuitOpen` during a degraded-broker phase (TCP link up, acks
  missing) instead of each publish stalling on the ack timeout. 5
  consecutive broker-side failures open the circuit, a single half-open
  probe tests recovery after 30s, one success closes it again. State
  transitions surface as a `homeconnect2mqtt.mqtt_breaker_state` warning
  log. Subscriptions and the lifecycle-owned status-topic publishes are
  not gated — the reconnect loop stays in charge of the link itself.

## [0.9.0] - 2026-07-04

### Changed
- Adopt [`github.com/SukramJ/go-mqtt`](https://github.com/SukramJ/go-mqtt)
  v1.0.0 (up from v0.2.0). **MQTT 5.0 is now the default wire protocol**
  (3.1.1 remains selectable via `ProtocolVersion`); no bridge doc promises
  MQTT 3.1.1-only broker support, and Home Assistant's bundled Mosquitto
  already speaks v5. Reconnect handling is now event-driven rather than
  polling, and the underlying client gains full QoS 0/1/2 support (this
  bridge still only publishes/subscribes at QoS 0/1).
- Subscriptions are now confirmed by the broker: `Subscribe` blocks until
  the SUBACK arrives and returns a hard error on a broker-rejected filter,
  instead of the previous fire-and-forget call that only logged a
  rejection after the fact.
- Publishing now fails fast against a dead connection
  (`ErrNotConnected`/`ErrConnectionLost`) instead of blocking until a
  timeout; command, birth-topic, and discovery-reconcile handlers were
  migrated to the new `func(*mqtt.Message)` handler signature
  (`msg.Topic`/`msg.Payload`/`msg.Retain`).
- `TCPConfig.WillTopic`/`WillPayload`/`WillRetain` were replaced by a
  single `Will: &mqtt.Will{...}` struct, and `CleanSession` was renamed
  `CleanStart` (same wire bit). Both are internal wiring only — no add-on
  option or environment variable changed.

## [0.8.2] - 2026-07-03

### Fixed
- Adopt go-mqtt v0.2.0 (retained MessageHandler flag, per-filter QoS replay,
  hardened ping watchdog). Command and birth MQTT handlers now dispatch
  asynchronously so blocking work no longer stalls the read loop and trips
  spurious ping_timeout reconnects.

## [0.8.1] - 2026-07-02

### Docs
- Retargeted stale `internal/mqtt` documentation references (`NOTICE.md`,
  `docs/06-architecture.md`, `docs/09-implementation-plan.md`) to the
  extracted `github.com/SukramJ/go-mqtt` module. No functional change.

## [0.8.0] - 2026-07-02

### Changed
- The MQTT client is now sourced from the shared
  [`github.com/SukramJ/go-mqtt`](https://github.com/SukramJ/go-mqtt) module
  (v0.1.0) instead of the locally vendored `internal/mqtt`. The client used to
  be duplicated four times over across the `go-*2mqtt` bridges
  (`go-mtec2mqtt`, `go-daikin2mqtt`, `go-homeconnect2mqtt`, `go-zendure2mqtt`);
  it now lives once, so a fix lands in one place and every bridge picks it up
  via `go get -u`. Behaviour is unchanged — the module is a superset of this
  repo's own `internal/mqtt` and keeps the `loopDone` teardown fix (`Stop()`
  now waits for the reconnect loop to exit before returning).

### Security / Fixed (inherited from the shared module)
- MQTT frames now carry a 1 MiB frame-size cap that rejects an oversized
  `remaining length` before allocating a body buffer, closing an OOM/DoS
  vector against a malicious or malfunctioning broker.
- Broker-rejected subscriptions (SUBACK failure return codes) are now
  surfaced and logged instead of being silently ignored.

## [0.7.1] - 2026-07-02

### Fixed
- MQTT half-open connections are now detected and recovered. The keep-alive loop
  sent PINGREQ but never checked that the matching PINGRESP came back, and the
  read loop runs without a read deadline — so a broker/network drop without a TCP
  FIN/RST (e.g. a Mosquitto or Home Assistant restart) left the read loop blocked
  in `ReadFrame` forever: the socket was never torn down, no reconnect happened,
  and QoS-1 publishes (Home Assistant discovery configs) timed out with
  `context deadline exceeded` on the dead socket until a manual add-on restart. A
  PINGRESP watchdog now declares the connection lost when a keep-alive ping goes
  unanswered, so the existing reconnect logic re-dials automatically (within one
  keep-alive interval).

## [0.7.0] - 2026-06-28

### Added
- `HASS_DISCOVERY_REFRESH` (add-on `hass_discovery_refresh`): a one-shot migration
  flag. On start the daemon clears every retained discovery config it owns, waits
  for Home Assistant to drop the entities, then the device workers re-create them
  — so HA picks up changes it caches at first registration (entity **category**,
  name), which a plain re-publish does not update. Turn it back off after one run.
  Resets per-entity room/custom-name; entity ids and automations are preserved.

## [0.6.3] - 2026-06-28

### Fixed
- Numeric enum values are no longer mistranslated. A bare number ("60", "90") in
  a dropdown — e.g. a hob power level — collided in the flat enum catalogue with a
  program leaf that normalized to the same number, so the hob power level "60"
  showed "Waschen und trocknen (60 min)". Numbers now always pass through
  untranslated (a number stays a number), and the offending numeric catalogue
  keys were removed. Named levels (Boost, Warmhalten, Aus) stay translated.

## [0.6.2] - 2026-06-28

### Fixed
- Entity category: writable controls are now `config` (the Configuration section)
  instead of `diagnostic`. Writable **options** (and command buttons) were
  miscategorized as diagnostic, so hob controls like zone selector, power level,
  frying-sensor level, duration and join-zone landed under Diagnostic instead of
  Configuration. Read-only settings/options/status/events stay diagnostic; the
  main set stays primary.

## [0.6.1] - 2026-06-27

### Added
- Hob (cooktop) controls in curated mode: the writable hob features — zone
  selector, power level, frying-sensor level, join/automatic zone selection, key
  lock, power management, timers, buzzer volume, energy indication, and the
  extractor-hood automation — are now enabled-by-default, so a hob is
  controllable from Home Assistant via its program-assistant model (choose zone +
  level + program, then start). Per-zone power stays read-only — Home Connect
  exposes no direct remote zone power control.

## [0.6.0] - 2026-06-27

### Changed
- **`HASS_DISCOVERY: curated` is now the default** (add-on `hass_discovery`), and
  the curated set is aligned with the official Home Assistant `home_connect`
  integration: only the official-catalogue features are enabled-by-default, so a
  typical three-appliance setup drops from ~590 created entities to ~60 (the
  native integration creates ~74). `full` still exposes every feature. Stale
  entities from earlier runs are removed automatically by the discovery
  orphan-cleanup once the daemon publishes the curated set.

### Added
- **Program controls** ("choose, then start"): a synthetic *Start program* /
  *Stop program* button per appliance that runs programs. Start posts the program
  chosen in the *Selected program* select to `/ro/activeProgram` (the appliances
  expose no start command of their own); Stop aborts the active program.
- The remaining untranslated program/recipe names — the hob frying-sensor recipes
  (Speck, Béchamelsauce, Käsesauce, …) and a few washer programs — are now German
  too (~65 added; the enum catalogue is ~765 members).

### Fixed
- The active/selected program publishes empty while idle instead of the raw uid
  `0`, so a program select shows "no selection" rather than a number.

## [0.5.3] - 2026-06-27

### Added
- Selected program is now a writable **select**: when the feature is writable it
  is exposed as a Home Assistant select listing the (localized) program names,
  and choosing one resolves the label back to its program and posts it to
  `/ro/selectedProgram` (the program-selection path). The active program stays a
  read-only sensor. Verified end-to-end on the dishwasher — selecting "Eco 50 °C"
  makes the appliance select it, and it round-trips back to "Auto 2".

## [0.5.2] - 2026-06-27

### Added
- Active/selected program now resolves to the (localized) program **name**
  instead of the raw program id: the active/selected-program entities get an
  enumeration mapping each program uid to its short name, so they publish e.g.
  "Auto 2" / "Eco 50 °C" rather than `8195`. While idle (no active program) the
  active-program entity still reads `0`.

### Fixed
- The Home Assistant add-on showed no changelog — there was no
  `addon/CHANGELOG.md` (the Supervisor renders that file in the add-on's
  *Changelog* tab). It now mirrors `changelog.md`, with a CI check keeping the
  two in sync (`make addon-changelog` regenerates it).

## [0.5.1] - 2026-06-27

### Added
- Localize the remaining device-specific enum/dropdown values: ~300 member
  labels harvested from the appliance profiles — settings/statuses the official
  integration does not expose as selects (hob key-lock/buzzer/timer, washer
  textile type, language codes, …) — are now German too. The enum catalogue grew
  to ~700 members. Verified end-to-end across the real dishwasher, washer and
  hob: **100 %** of entity names *and* enum/dropdown values localized.

## [0.5.0] - 2026-06-27

### Added
- Comprehensive German localization that mirrors the official Home Assistant
  `home_connect` integration: **all** entity names and enum/dropdown values are
  localized (de/en) across every appliance domain (dishwasher, washer, dryer,
  oven, hob, hood, fridge, coffee maker, cleaning robot, …). Entity ids and MQTT
  topics stay English.
- `mapping.yaml` is now a ~680-feature catalogue derived from the official entity
  descriptions (`name`/`name_de`/`device_class`/`entity_category`, and
  enabled-by-default for the official set), joined via `aiohomeconnect` feature
  keys and the appliance profiles. Curated extras the official set omits are
  preserved. German labels are project-authored (the integration's `de.json` is
  not distributed with its source).
- `internal/i18n` enum catalogue (`catalog_gen.go`) grew to ~400 German member
  labels (states, settings, programs, options) with normalized,
  separator-insensitive lookup.

### Known limitations
- Active/selected program is still published as the raw program id rather than
  the program name (program-id resolution is a separate change); the German
  program labels already live in the catalogue for when it lands.

## [0.4.0] - 2026-06-27

### Added
- Localized dropdown/enum values: `select` options, enum-sensor options and the
  published state now follow `LANGUAGE` (de/en), and the write path accepts
  localized labels — the sister-project approach (HA's native enum translations
  aren't available to MQTT discovery). Entity ids and topics stay English. Common
  cross-appliance member names (operation/door/power state, remote-control level,
  common settings) ship translated; uncatalogued values pass through unchanged so
  options and state stay consistent.
- Enum sensors now publish their `options` (required by HA's `enum` device class;
  previously only `select` did).
- More German entity names (`RemoteControlLevel` + the common dishwasher settings).

## [0.3.1] - 2026-06-27

### Added
- Discovery orphan cleanup: after (re)publishing a device's Home Assistant
  discovery, the bridge clears its own retained config topics it no longer
  publishes — features now excluded/renamed/re-platformed, or dropped by curated
  mode — so they don't linger as unavailable entities. Scoped per device, guarded
  by `unique_id`/state-topic ownership (never touches other integrations), async.

## [0.3.0] - 2026-06-27

### Added
- Localized entity names: Home Assistant friendly names follow `LANGUAGE`
  (de/en) while entity ids stay English and language-independent (seeded via
  `default_entity_id`, the replacement for the removed `object_id`).
- Entity decluttering — the bridge still exposes every feature, but the long
  tail is now published `enabled_by_default: false` (one click to enable) and
  categorized (`entity_category: diagnostic`/`config`), so a device drops from
  ~195 to ~28 entities shown by default. A small primary set stays enabled.
- `HASS_DISCOVERY: full|curated` (add-on `hass_discovery`): `curated` publishes
  only the primary set; `full` (default) publishes everything.
- `mapping.yaml` is now a curation catalogue: per feature `name`/`name_de`,
  `state_class`, `entity_category`, `enabled_by_default`, `exclude` (in addition
  to `device_class`/`unit`). A curated default catalogue ships with the project.
- Numeric sensors get a `state_class` (measurement / total_increasing) for
  long-term statistics.

## [0.2.1] - 2026-06-27

### Fixed
- Add-on MQTT auto-discovery used the wrong scheme: `run.sh` tested the exit
  code of `bashio::services 'mqtt' 'ssl'` (always 0) instead of its value, so it
  always built `ssl://` and failed against the plaintext Home Assistant Mosquitto
  broker. Test the value now.
- MQTT TLS dial failed with "either ServerName or InsecureSkipVerify must be
  specified": default the TLS `ServerName` to the broker host for `ssl://` URLs.

## [0.2.0] - 2026-06-27

### Added
- TLS-PSK transport for older appliances (`connectionType: TLS`,
  `wss://host:443`): OpenSSL-backed via cgo behind `-tags tlspsk`, TLS 1.2
  ECDHE-PSK, driven through memory BIOs with the WebSocket layer over the tunnel
  (docs/01-protocol.md §4). Verified end-to-end against a real Neff appliance.
- `hc-util connection-test` now dispatches on the connection type, so it
  connects both AES and TLS devices (was AES-only).
- Add-on auto-config: drop the profile ZIP(s) into `/share/homeconnect` and the
  entrypoint parses **all** of them, writing a keys inventory (`/data/profiles/
  inventory.json`, 0600). A `devices` entry then only needs `name` + `host` +
  `haid` — `connection_type`/`psk64`/`iv64`/`description` are auto-filled from the
  matching ZIP. `hc-util parse` accepts a directory and a `--inventory` flag, and
  no longer prints secrets when writing an inventory (fixes a key leak into the
  add-on log). Flags are now honoured after the path argument too.

### Changed
- The Home Assistant add-on image is now **amd64-only** and built with cgo +
  OpenSSL (`-tags tlspsk`), so it supports both AES and TLS-PSK appliances out of
  the box. The CGo-free default `go build` still cross-compiles for AES-only
  standalone use; TLS devices there report `ErrTLSPSKUnsupported`.

## [0.1.1] - 2026-06-27

### Added
- Home Assistant add-on manifest (`addon/config.yaml`) so the Supervisor can
  discover, install and configure the add-on (options/schema, per-arch GHCR
  image, `map: share:rw`, `services: mqtt:want`, Ingress web UI).
- `/share/homeconnect/` drop folder, created on add-on start, as the place to
  copy the profile ZIP or pre-parsed `<haId>.json` files.

### Fixed
- `.gitignore` no longer swallows `addon/config.yaml`: the `config.yaml` /
  `devices.yaml` rules are anchored to the repo root.
- Dockerfile `InvalidDefaultArgInFrom` warning — `BUILD_FROM` now has a default
  (overridden by the Supervisor / CI per arch).

## [0.1.0] - 2026-06-27

### Added
- Initial implementation of the local Home Connect to MQTT bridge:
  AES app-layer crypto transport, WebSocket protocol session/handshake,
  tolerant profile (DeviceDescription/FeatureMapping) parser, reconnect
  state machine, entity model, MQTT publish/command bridge, Home Assistant
  discovery, optional TLS-PSK transport (cgo `tlspsk` build), `hc-util` CLI
  and an optional status/health web UI.

### Quality
- All packages tested under `go test -race` (≈78% total statement coverage);
  `go vet`, `gofumpt` and the strict `golangci-lint` config pass with zero
  findings. Cross-compiles for linux/amd64+arm64 and darwin/arm64.
