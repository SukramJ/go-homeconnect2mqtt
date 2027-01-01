# Web UI — HTTP API & SSE Contract (optional)

> Concrete interface contract for the **optional** status/health UI from
> `06-architecture.md` §7 (`internal/web/` + `internal/state/`). Active only when
> `WEB_ENABLE=true`.
>
> This contract is the implementation and test basis for `web/routes.go`
> (the device API) and `web/adapter.go`.
>
> **Since 0.18.0 the dashboard is [go-bridgeui](https://github.com/SukramJ/go-bridgeui)**,
> the module every go-*2mqtt bridge embeds: it serves the SPA, `GET /api/status`,
> `GET /api/health`, `GET /api/events` (SSE) and its own `/api/snapshot`, `/api/items`,
> `/api/config`, `/api/ui`, `POST /api/write` and `/i18n/*` in go-bridgeui's shape
> (see its README). The device API below — `/api/devices…`, `POST …/set`,
> `/api/version` — is this bridge's own and unchanged, served by the same server
> behind the same auth and headers.

---

## 1. Conventions

- **Base path:** `/api`. The SPA is served under `/` (embedded via `go:embed`).
- **Bind:** `WEB_BIND` (default `127.0.0.1:8080`, localhost-only).
- **Auth:** HTTP Basic when `WEB_USER` or `WEB_PASSWORD` is set; otherwise open
  (e.g. behind a reverse proxy / in a trusted LAN). Applies to **all** `/api/*` routes including SSE.
- **Host:** without credentials a request must name the IP address, `localhost` or a name in
  `WEB_ALLOWED_HOSTS`, or come from a proxy in `WEB_TRUSTED_PROXIES`; otherwise `403`. With
  `WEB_ALLOWED_PEERS` set, a request from any other address gets a `403` too. These two answers are
  go-bridgeui's and not the error object of §2.3.
- **Content-Type:** Requests/responses `application/json; charset=utf-8`; SSE
  `text/event-stream`.
- **Encoding:** UTF-8. Timestamps **RFC 3339 / ISO 8601 UTC** (`2026-06-23T20:15:04Z`).
- **Read-only by default:** There is **one** writing endpoint (`POST …/set`). All others
  are `GET`.
- **CORS:** no CORS headers by default (same-origin SPA).
- **Language:** Display/label language follows `LANGUAGE` (de/en); technical field names/values
  remain language-independent.
- **Secrets:** Never expose `psk`/`iv`/`serialNumber`/`mac`/`shipSki` (redaction, cf.
  `03-profile-format.md` §6). `haId` is permitted.

---

## 2. Common Objects

### 2.1 `Feature`

A device feature. Only features that have reported a value are listed.

```json
{
  "feature": "BSH.Common.Status.OperationState",
  "topic": "homeconnect/status/012345678901234567/BSH/Common/Status/OperationState",
  "uid": 4133,
  "value": "Run",
  "value_raw": 19,
  "protocol_type": "Integer",
  "content_type": "enumeration",
  "access": "read",
  "available": true,
  "writable": false,
  "unit": null,
  "device_class": null,
  "platform": "sensor",
  "name": "Operation State",
  "options": ["Inactive", "Ready", "DelayedStart", "Run", "Pause", "Finished", "Error"],
  "min": null,
  "max": null,
  "step": null,
  "updated_at": "2026-06-23T20:15:04Z"
}
```

| Field | Type | Source / Meaning |
|---|---|---|
| `feature` | string | feature name (dot notation, `02-data-model` §8) |
| `topic` | string | associated MQTT state topic (`04-device-mapping` §6.1) |
| `uid` | int | numeric UID |
| `value` | any\|null | resolved value (enum→name, otherwise raw value) |
| `value_raw` | any\|null | raw value before enum resolution |
| `protocol_type` | string | `Boolean`/`Integer`/`Float`/`String`/`Object` (`02` §4.1) |
| `content_type` | string | finer type (`enumeration`/`temperatureCelsius`/… `02` §4.2) |
| `access` | string | `read`/`readwrite`/`writeonly`/`none`/`readstatic` |
| `available` | bool | device currently reports the feature as available |
| `writable` | bool | derived: `access ∈ {readwrite,writeonly}` **and** `available` |
| `platform`, `name` | string | the Home Assistant platform and the English name; missing when the feature has no entity |
| `unit` | string\|null | unit, from the type of the feature (`02` §4.2) |
| `device_class` | string\|null | the device class of the entity in Home Assistant, `mapping.yaml` included; null when it has none. With discovery off, the one that follows from the type (`02` §4.2) |
| `options` | string[]\|null | enum values (only for enums), ordered by their raw value |
| `min`/`max`/`step` | number\|null | what the profile or the appliance states |
| `updated_at` | string | timestamp of the last value |

### 2.2 `DeviceSummary`

```json
{
  "name": "geschirrspueler",
  "haId": "012345678901234567",
  "brand": "BOSCH",
  "type": "Dishwasher",
  "vib": "SMV6ZCX01G",
  "connection_state": "connected",
  "available": true,
  "updated_at": "2026-06-23T20:15:04Z",
  "age_seconds": 3,
  "feature_count": 142
}
```

`vib` is the model code from the profile archive. It is empty for a description that was
written without it; `hc-util parse` writes it. `connection_state` ∈ `connecting | connected | reconnecting | closing | closed |
offline` (= `01-protocol.md` §10 state machine; `offline` = device unreachable).

### 2.3 `Error`

```json
{ "error": "not_writable", "message": "feature access is 'read'", "code": 403, "device_code": null }
```

| Field | Meaning |
|---|---|
| `error` | machine-readable key (table §5) |
| `message` | human-readable text |
| `code` | HTTP status (mirrored) |
| `device_code` | optional: `code` reported by the device (e.g. 541), see `01-protocol` §9 |

---

## 3. REST Endpoints

### `GET /api/status`
go-bridgeui's `{health, snapshot}`: the health below, and every appliance as a
device (`id` = `name`, `title` = brand + type, `online`, `updated_at`) whose
entries are its features (`key` = the feature name, `group` = its kind:
`status`, `setting`, `option`, `program`, `event`, `command`, or `other`). The
kind is read from the name; the two program roots (`….Root.…`) count as
`program`. A feature that is a button in Home Assistant is left out, since it
has no state to show.

### `GET /api/health`
go-bridgeui's health: `status`, `version`, `started_at`, `uptime_seconds`, `tiles`
(MQTT, topic, Home Assistant, appliances, stale appliances, and one for each
appliance whose entry cannot be used) and `problems` (failed writes from the web
UI). It answers **HTTP 200** with `status` = `ok` for as long as the bridge runs,
also without the broker and with appliances switched off: a health check restarts
the bridge, and that brings back neither. What is missing is in the tiles (`tone`
`err` or `warn`). `stale` = the appliance is not connected. The age of its last value does not
count: an appliance reports changes, and one that is idle has none (`age_seconds` tells it).

### `GET /api/devices`
List of all devices: `{ "devices": [ /* DeviceSummary[] */ ] }`.

### `GET /api/devices/{device}`
A single device including all features. `{device}` = `name` (preferred) or `haId`.
```json
{
  "device": { /* DeviceSummary */ },
  "info": { "brand": "BOSCH", "type": "Dishwasher", "model": "SMV6ZCX01G", "version": 2 },
  "features": [ /* Feature[], sorted by feature */ ]
}
```
**404** `device_not_found` if unknown.

### `GET /api/devices/{device}/features/{feature}`
A single feature (`{feature}` = full dot-notation name, URL-encoded). Response: a
`Feature` object. **404** `device_not_found` / `feature_not_found`.

### `POST /api/devices/{device}/set`
Write dispatch into the bridge (FK-4 for programs), on the same path as a `set` over MQTT: a
number is rounded to the step and clamped to the range of the feature, and a write that
meets a closed write window is tried again (FK-5), so an answer can take some seconds. It
answers what the appliance said to the last attempt. `{device}` is the `name` here.

Request (`Content-Type: application/json`, same-origin only — a cross-site request
is refused with 403, a different content type with 415):
```json
{ "feature": "BSH.Common.Setting.PowerState", "value": "On" }
```
- `value` may be a string/number/bool; enums as a **name** (`"On"`), as its translation
  (`LANGUAGE`) or as a raw value; a boolean also as `on`/`off`, `yes`/`no` and `1`/`0`. An
  object feature takes a JSON object or array.
- A program feature starts with any value but `off`, `stop`, `0`, `false` and the empty
  text, which stop it. `BSH.Common.Root.ActiveProgram` and `…SelectedProgram` take the
  name of a program. A command takes `true`. On an appliance that is started with the
  command `StartProgram`, a program is started only after the appliance has reported it as
  the selected one; otherwise the request fails and the command is not sent. The limits
  are in FK-4.

Response **202 Accepted** (the appliance took the command; the new state follows via SSE):
```json
{ "accepted": true, "device": "geschirrspueler", "feature": "BSH.Common.Setting.PowerState", "value": "On" }
```
Errors: see §5 (e.g. **403** `not_writable`, **409** `write_window_closed`, **502** `device_error` with `device_code`).

### `GET /api/version`
`{ "version": "...", "commit": "...", "build_date": "..." }` (for the SPA display).

---

## 4. Server-Sent Events — `GET /api/events`

go-bridgeui's stream: an `update` event carrying `{health, snapshot}` on connect,
on every change of the state store (feature values, connection states) and every
5 s. The typed `snapshot`/`value`/`connection`/`health` events and the `?device=`
filter of releases before 0.18.0 are gone; read `/api/devices/{device}` for one
appliance's raw features.

---

## 5. Errors (key → HTTP)

| `error` | HTTP | Trigger |
|---|---|---|
| `bad_request` | 400 | the body is no JSON, or has no `feature`, or no value the feature takes |
| `payload_too_large` | 413 | the body is larger than 1 MiB |
| `device_not_found` | 404 | unknown appliance |
| `feature_not_found` | 404 | unknown feature or program |
| `not_writable` | 403 | the feature is not writable or not available now |
| `write_window_closed` | 409 | the appliance answered 541 (FK-5) |
| `device_error` | 502 | the appliance answered another code; `device_code` has it (`01` §9) |
| `internal` | 500 | anything else, an unreachable appliance included |

`go-bridgeui` answers a wrong or missing login (401), a request from another
origin (403) and another content type (415) in its own form.
