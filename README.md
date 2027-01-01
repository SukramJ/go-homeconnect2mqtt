# go-homeconnect2mqtt

[![Open your Home Assistant instance and add this add-on repository.](https://my.home-assistant.io/badges/supervisor_add_addon_repository.svg)](https://my.home-assistant.io/redirect/supervisor_add_addon_repository/?repository_url=https%3A%2F%2Fgithub.com%2FSukramJ%2Fgo-homeconnect2mqtt)

A local, cloud-free bridge from **Home Connect** appliances (Bosch / Siemens /
Gaggenau / Neff) to **MQTT**, with optional **Home Assistant** discovery.

The Home Connect appliances this project is used with run a WebSocket server on
the LAN. This daemon connects to it directly — no Home Connect cloud, no OAuth
in normal operation — mirrors the appliance state to MQTT and applies write
commands.
Encryption keys and the device description come once from the *Home Connect
Profile Downloader* (openHAB target format); after that everything is local.

## Highlights

- **Local only.** AES app-layer crypto on `ws://host:80` (newer appliances) or
  TLS-PSK on `wss://host:443` (older appliances).
- **Resilient by design.** Exponential backoff + jitter reconnect, full crypto
  state reset on HMAC desync, per-device and per-entity isolation, "offline is
  not an error". See [`docs/05-resilience.md`](docs/05-resilience.md).
- **Generic MQTT mapping.** Every device feature is exposed, not a curated
  allowlist; an optional `mapping.yaml` adds names, device classes, units and
  categories for Home Assistant.
- **Optional Home Assistant discovery** and an optional web UI (off by default):
  the shared [go-bridgeui](https://github.com/SukramJ/go-bridgeui) dashboard —
  appliance state, programs, settings, and the features Home Assistant can
  control — plus the device API of [docs/08-web-api.md](docs/08-web-api.md).

## Quick start

```sh
# 1. Download your appliance profile with the Home Connect Profile Downloader
#    (target format: openHAB) — you get a ZIP per registered appliance.

# 2. Parse it into cached device descriptions + a device inventory entry
#    (it prints each appliance's haId, the device segment of its topics).
hc-util parse profile.zip --out ./profiles

# 3. Configure the daemon.
cp config-template.yaml config.yaml
cp devices-template.yaml devices.yaml   # fill in host/keys/description paths
$EDITOR config.yaml devices.yaml

# 4. Run.
homeconnect2mqtt --config ./config.yaml --devices ./devices.yaml
```

For the full step-by-step walkthrough (finding the host/IP, connection test,
verification and troubleshooting) see the onboarding guide:
[`docs/connecting-devices.md`](docs/connecting-devices.md).

## Home Assistant add-on

This repository is also a Home Assistant add-on repository. In Home Assistant go
to **Settings → Apps → Install app → ⋮ → Repositories** (formerly
*Settings → Add-ons → Add-on Store*) and add
`https://github.com/SukramJ/go-homeconnect2mqtt`, then install the
**go-homeconnect2mqtt** add-on. It auto-connects to the Home Assistant MQTT
broker, publishes discovery, and surfaces the diagnostic web UI via Ingress.
See [`addon/README.md`](addon/README.md) and [`addon/DOCS.md`](addon/DOCS.md).

Your appliance profiles and keys are **operator-specific and never baked into
the image**. On
first start the add-on creates a **`/share/homeconnect/`** drop folder — copy
your profile ZIP (or pre-parsed `<haId>.json` files) there and point the
`profile_zip`/`description` options at it. Keys (`psk64`/`iv64`) are supplied via
the add-on options and stay on your Home Assistant host.

## Docker (standalone)

Each release publishes a standalone image for amd64 and arm64:
`ghcr.io/sukramj/go-homeconnect2mqtt:<version>` and `:latest` (the `-addon-amd64` image next to
it is the Home Assistant add-on, which needs the Supervisor). To build it
yourself from the repository root:

```sh
make docker      # tags go-homeconnect2mqtt:<version> and go-homeconnect2mqtt:latest
# or, without make:
docker build -t go-homeconnect2mqtt .
```

It is an Alpine image built with cgo + OpenSSL (`-tags tlspsk`), so it speaks
AES and TLS-PSK, running as `nonroot` (uid 65532) with both binaries
and `mapping.yaml` in `/app`, and `/config` as the volume for your files.
Relative paths in `devices.yaml` (`description: ./profiles/…`) are resolved
from the working directory, so run with `-w /config` and keep the profiles
under it. `mapping.yaml` is then not next to the working directory, so name it
explicitly:

```sh
# Parse the profile ZIP into /config/profiles (hc-util is in the same image).
docker run --rm -v "$PWD:/config" -w /config --user "$(id -u):$(id -g)" \
  --entrypoint /app/hc-util ghcr.io/sukramj/go-homeconnect2mqtt parse profile.zip --out ./profiles

# Run the daemon.
docker run -d --name homeconnect2mqtt --restart unless-stopped \
  -v "$PWD:/config" -w /config --user "$(id -u):$(id -g)" \
  ghcr.io/sukramj/go-homeconnect2mqtt \
  --config /config/config.yaml --devices /config/devices.yaml --mapping /app/mapping.yaml
```

Or with Compose:

```yaml
services:
  homeconnect2mqtt:
    image: ghcr.io/sukramj/go-homeconnect2mqtt:latest
    restart: unless-stopped
    user: "1000:1000"             # owner of ./config on the host
    working_dir: /config
    volumes:
      - ./config:/config
    command: ["--config", "/config/config.yaml", "--devices", "/config/devices.yaml",
              "--mapping", "/app/mapping.yaml"]
    # environment:                # any config key can be overridden as HC2M_<KEY>
    #   HC2M_WEB_ENABLE: "true"
    #   HC2M_WEB_BIND: "0.0.0.0:8080"
    # ports:
    #   - "8080:8080"
```

Notes:

- **Appliance host:** set `host:` in `devices.yaml` to the appliance's IP
  address. The image has no mDNS resolver, so `.local` names
  generally do not resolve inside the container.
- **TLS-PSK appliances** (`connection_type: TLS`) work in this image, as in
  the add-on (up to 0.23.0 `make docker` built without cgo, and such a device
  stayed offline).
- **Web UI:** it binds `127.0.0.1:8080` by default; inside a container set
  `WEB_BIND: "0.0.0.0:8080"` and publish the port. Set `WEB_USER` /
  `WEB_PASSWORD` when the port is reachable from your network. Without them the
  page answers its IP address and `localhost` only; see
  [Who may open the web UI](#who-may-open-the-web-ui).
- **Data:** the image has a volume `/data` (`HC2M_DATA_DIR`) for the diagnostic
  reports. To keep them over an update, give it a name: `-v homeconnect2mqtt:/data`.
  With `--user`, as above, that user needs the right to write there; without it
  the reports stay in memory.
- **Restarts:** with a restart policy (`--restart`, `restart:`) the daemon's
  `maintenance/set/restart` topic works as intended. Without one, set
  `HC2M_SUPERVISED=0` (see [Maintenance](#maintenance)).

## Who may open the web UI

With `WEB_USER` and `WEB_PASSWORD` the page asks for them, whatever name it is
opened by. Without them it answers its IP address and `localhost`, and any other
name gets a 403. These keys, lists in `config.yaml` and comma-separated in the
environment (`HC2M_WEB_ALLOWED_HOSTS=nas.local,bridge`), are empty by default:

| Key | Set it when |
|---|---|
| `WEB_ALLOWED_HOSTS` | you open the page by a name (`http://nas.local:8080`, a container's name, monitoring included) or through a reverse proxy, without credentials: that name, without the port |
| `WEB_TRUSTED_PROXIES` | a proxy signs its users in and passes on any name, such as Home Assistant's Ingress: its address or CIDR prefix. The add-on sets it |
| `WEB_ALLOWED_PEERS` | only some addresses may connect at all: addresses or CIDR prefixes. A health check in the same container then needs `127.0.0.0/8` in it |

## MQTT topics

Since 0.15.0 the topic tree follows the
[mqtt-smarthome 2.0](https://github.com/mqtt-smarthome/mqtt-smarthome/blob/master/SPEC.md)
convention, `<name>/<function>/<item…>`, like every other project of this
family (openccu-loom ADR 0083). `<name>` is `MQTT_TOPIC` (default
`homeconnect`), and the device segment is the appliance's **haId** — a stable
hardware id — instead of its name in `devices.yaml`.

| 0.15.0 and later | Payload | Before (≤ 0.14.0) |
|---|---|---|
| `<name>/connected` | `0` not running (Last Will, graceful stop), `1` on the broker but no appliance reachable, `2` at least one appliance reachable | `<topic>/status` (`online`/`offline`) |
| `<name>/info` | retained JSON: `name` (`go-homeconnect2mqtt`), `version`, `spec`, `go`, `host`, `pid`, `started`, `maintenance`, `commit`, `build_date`, `appliances`, `language` | — |
| `<name>/status/<haId>/<Feature/Path>` | status object, e.g. `{"val":"On","ts":…,"lc":…}` | `<topic>/<device>/<Feature/Path>/state` (plain) |
| `<name>/set/<haId>/<Feature/Path>` | plain value or `{"val":…}` | `<topic>/<device>/<Feature/Path>/set` |
| `<name>/status/<haId>/_uid/<n>` | status object (a feature the profile does not name) | `<topic>/<device>/_uid/<n>/state` |
| `<name>/status/<haId>/online` | status object, `val` `true`/`false` | `<topic>/<device>/availability` (`online`/`offline`) |
| `<name>/status/<haId>/connection_state` | status object, `val` `connecting`/`connected`/`reconnecting`/`offline`/… | `<topic>/<device>/connection_state` |
| `<name>/set/<haId>/_control/start_program`, `…/stop_program` | any non-empty payload | `<topic>/<device>/_control/{start,stop}_program/set` |
| `<name>/maintenance/…` | see [Maintenance](#maintenance) | — |

Feature paths stay Home Connect's own identifiers: the dotted name
(`BSH.Common.Status.OperationState`) becomes the slash-separated item path,
every segment made topic-safe.

**Status payloads.** Every status item is a JSON object `{"val", "ts", "lc"}`
(`ts` when the value was observed, `lc` when it last changed, both in
milliseconds). Booleans are JSON booleans, numbers JSON numbers, Object
features their JSON value. An enum carries its **token** — the member name the
appliance speaks (`On`, `Run`, `Present`) — not the localized label it used to
publish; Home Assistant still shows the labels, through the discovery
payload. An active or selected program that names no known program publishes
the token `None`, which Home Assistant reads as "no value". Status items are
retained, published at QoS 0 on every change and again after every broker
reconnect — never on an unchanged value.

**`set` payloads.** A plain value and `{"val": …}` are the same request.
Booleans accept `true`/`false`, `1`/`0`, `on`/`off` and `yes`/`no` in any
case; numbers are rounded to the feature's step and clamped to its range;
enums are matched by token, case-insensitively, and then by localized label; a
label that fits more than one value is refused. An Object feature takes a JSON object. Empty and retained messages
are ignored, a rejected or failed request is logged at `warn` with its topic
and payload, and `set` is subscribed at QoS 1.

**The haId.** It is taken, in this order, from the `haid` key of a device
entry in `devices.yaml`; from the cached description `hc-util parse` writes
(0.15.0 and later record it there); or from that description's **file name**
without its extension — `hc-util parse` has always written it as
`<haId>.json`, so on the documented setup path that is the haId. The last
source is logged once per device at `warn`
(`bridge.haid_from_description_filename`), naming the device and the segment,
because a renamed file yields whatever it was renamed to: pin the haId with
`haid:` or by re-running `hc-util parse`, knowing that a different haId set
later moves that appliance's topics once. Only a device none of the three
yields a valid haId for is **left out**, with the device named in the log, in
the start report and on the page (when it is the only one, the start ends); two devices that resolve to the same segment
are refused at start. It never falls back to the
device name, because the topics would then move a second time once the haId is
filled in.

**The instance name.** `MQTT_TOPIC` is the only thing that keeps two
instances on one broker apart, and nothing checks it: two instances with the
same name write the same topics and overwrite each other's `connected` and
`info`. Give each instance its own name. The same holds for another program
on the broker that uses the name; the default here is `homeconnect`. The name
is one topic level: since 0.15.0 a `MQTT_TOPIC` containing `/`, `+` or `#` is
refused at start.

### Migrating from 0.14.x

0.15.0 is a clean break: there is no compatibility switch, and anything that
reads the raw topics — Node-RED flows, dashboards, scripts — has to move to the
table above and read `val` out of the JSON. **Home Assistant needs nothing**:
the discovery document re-points every entity to the new topics and keeps its
`unique_id`, entity id, device and history.

- **The old retained topics are cleared automatically.** On every start the
  daemon reads back, for a few seconds, what the broker holds under the old
  tree and clears exactly the topics the old release published for the
  appliances in `devices.yaml` — each feature's `…/state`, `…/availability`,
  `…/connection_state` — plus the old `<topic>/status`. It never matches by
  prefix, so another instance's topics, an appliance it is not configured
  with, and anything else under the same root are left alone. It also clears
  status items an appliance no longer has (`<name>/status/<haId>/…`). A
  second start finds nothing to do.
- **What it leaves:** an appliance that was removed from `devices.yaml` before
  the upgrade (its name is no longer known), and an appliance whose name in
  `devices.yaml` is one of the convention's function names — `status`, `set`,
  `get`, `info`, `meta`, `connected`, `maintenance` — because its old topics
  cannot be told from the new tree by their shape. Clear those by hand, e.g.
  `mosquitto_pub -h <broker> -u <user> -P <password> -t 'homeconnect/status/availability' -r -n`.
- **`MQTT_RETAIN` is removed.** Status items are always retained (spec §3.2);
  a leftover key is ignored with a `config.key_removed` warning at start.
- **`MQTT_QOS` now governs only** the discovery documents, `connected` and
  the Last Will. Status items are QoS 0 and `set` is subscribed at QoS 1, as
  the convention fixes them.
- **An existing installation starts unchanged.** Its `devices.yaml` has no
  `haid` and its cached descriptions do not record one, so the haId is taken
  from the description's file name, which `hc-util parse` made `<haId>.json`;
  the log says so once per appliance at `warn`. Add `haid:` (or re-run
  `hc-util parse`) to silence it. Only an appliance whose description file was
  renamed to something that is not an haId — e.g. `Geschirrspüler.json` — is
  left out, naming the device; when it is the only one, the start ends.
- **Rolling back to 0.14.x** needs no manual step: it republishes its own
  discovery document and its own topics. The 0.15.0 tree stays retained until
  the next 0.15.0 start, whose sweep clears the old one again.

### Appliances that are gone, or renamed

An appliance you take out of `devices.yaml` gets `<name>/status/<haId>/online`
false at the next start. Its values, its entities and their history stay until
you delete the device in Home Assistant; its status topics stay on the broker
until you clear them.

An appliance that gets a new `name` has the same topics, because they carry its
haId. Its entities are new ones, because their ids carry the name, and the bridge
removes the document of the former name.

Two things the bridge leaves, for you to clear on the broker (an empty retained
message): the topics under a former `MQTT_TOPIC`, and the discovery documents
`<hass_base_topic>/device/<appliance slug>/config` after `HASS_ENABLE` was
switched off.

### Backup, and the way back

Keep `config.yaml`, `devices.yaml` and the `<haId>.json` descriptions, or the
profile ZIPs they come from. `devices.yaml`, the ZIPs and the add-on's
`inventory.json` hold the keys of your appliances: store the copy accordingly.
Before you go back to an older release, make such a copy. In the add-on, put the
profile ZIPs into `/share/homeconnect` before you go back to 0.27.0 or older:
those releases delete the stored keys at every start and read them from the ZIPs.

### Maintenance

On by default, as mqtt-smarthome 2.0 §7 recommends; `MQTT_MAINTENANCE: false`
switches it off (and `<name>/info` says so).

| Topic | Effect |
|---|---|
| `<name>/maintenance/set/loglevel` | `error`, `warn`, `info` or `debug`: the daemon's log level, until the next start |
| `<name>/maintenance/set/restart` | any payload: a graceful shutdown — `connected` goes to `0`, the process exits 0 — and only where a supervisor restarts it afterwards; otherwise refused and logged at `warn` |
| `<name>/maintenance/stats` | retained process statistics (`rss`, `heapUsed`, `heapTotal`, `cpu`, `uptime`, `ts`) every `MQTT_STATS_INTERVAL` seconds (default `60`, `0` = off) |
| `<name>/maintenance/set/report` | an appliance's name, as in its topics: cuts its device profile report (see [Diagnostic reports](#diagnostic-reports)) in the background; a request while one runs is dropped |
| `<name>/maintenance/report` | retained head of the newest diagnostic report (`id`, `kind`, `subject`, `model`, `trigger`, `start`, `end`, `outcome`, `code`, `responsibility`, `summary`), published when a report is kept — for a Home Assistant notification |

Whether a supervisor restarts the daemon is answered by `HC2M_SUPERVISED`
(`1`/`true` or `0`/`false`) when it is set, and otherwise detected: Kubernetes
or a container count as supervised. A container started without a restart policy
is detected as supervised too — set `HC2M_SUPERVISED=0` there. systemd is not
detected, because a unit may leave a clean exit alone: give yours
`Restart=always` and `Environment=HC2M_SUPERVISED=1`.
The Home Assistant add-on sets it to `0`, because the Supervisor does not
restart an add-on that exits cleanly.

**Security.** Anyone who may publish on the broker can restart the daemon or
raise its log level through these topics. Use broker authentication and
per-client ACLs — the daemon needs `<name>/#` and the discovery prefix, nothing
else — and switch maintenance off on a broker that cannot be secured.

### Home Assistant discovery

Discovery is published as one retained **device document** per appliance:

```
<hass_base_topic>/device/<appliance slug>/config    # e.g. homeassistant/device/geschirrspuler/config
```

The last segment before `config` is the *slug* of the appliance name in
`devices.yaml`: lower case, with everything outside `a-z0-9` collapsed to a
single `_`, and German umlauts transliterated — `Geschirrspüler` becomes
`geschirrspuler`. The daemon logs the exact topic as
`hass.bundle_published topic=…` on every publish; copy it from there rather
than assembling it by hand.

Earlier releases published one retained config per entity, under
`<hass_base_topic>/<platform>/<appliance slug>/<feature>/config`. Those are
retracted automatically on the first start of this release, before the
document goes out, because Home Assistant refuses either form while the other
is still retained.

**Rolling back to a pre-device-document release** therefore needs one manual
step, once per appliance: the retained document has to be cleared, or the old
release's per-entity configs are refused and you get no entities.

```sh
mosquitto_pub -h <broker> -u <user> -P <password>   -t 'homeassistant/device/geschirrspuler/config' -r -n
```

`-u`/`-P` are required on an authenticated broker, which is what the Home
Assistant add-on always uses.

**A component this daemon stops publishing is removed.** Narrowing what is
published — excluding a feature in `mapping.yaml`, switching `HASS_DISCOVERY`
from `full` to `curated` (510 of 687 components on the made-up test
appliance that has every feature of `mapping.yaml`), or replacing
an appliance's description file — deletes those entities from Home Assistant,
together with their recorder history and anything that references them.

Up to 2026.12 Home Assistant does not delete a component that a device document
leaves out (from 2027.1 on it does), so the document carries a *tombstone* for each one instead: an entry holding a
platform and nothing else, which is Home Assistant's own form for a removal.
To know what it published last time, the daemon reads its previous document
back from the broker once per connection, immediately before the first
publish of that connection. Every way that read can fail produces *fewer*
removals and never different ones, and a document published by a second
instance of this daemon is judged component by component: a component is
carried forward only when its payload names a topic **only this instance
renders** — `<MQTT_TOPIC>/connected` or `<MQTT_TOPIC>/status/<haId>/online`,
or, in a document an earlier release left, `<MQTT_TOPIC>/status` or
`<MQTT_TOPIC>/<appliance>/availability` — so a sibling instance's entities are
never deleted.

That is an exact match rather than a prefix, and the difference is the whole
guarantee. A prefix test claimed every component of an instance rooted
*under* this one (`homeconnect` against `homeconnect/kitchen`) and deleted
its live entities. Two instances that share a `MQTT_TOPIC` root **are** one
instance as far as this rule can tell, and nothing distinguishes them: give
each instance its own root.

The daemon warns once per appliance on start when the curated filter drops
anything (`hass.curated_components_omitted`, with the count). Setting
`HASS_DISCOVERY` back to `full` re-creates the entities; it does not bring
their history back.

## Diagnostic reports

Every start, every appliance connection that fails or drops, and every
refused or failed command leaves a **diagnostic report**: the steps with
their typed errors, the appliance's answers at header level, and the debug
log of exactly that operation — whatever the log level is set to. A fixed
table of codes reads it into a diagnosis with who acts and what to try. The
web UI lists the reports under **Diagnostics**; "Open issue" opens the
issue form prefilled and copies the report for pasting. The public variant
carries no password and no key, and hashes the haId, serial numbers,
addresses and names.

For an appliance that is missing features, **Create device profile** lists
every feature the profile describes with its current value and what the
bridge maps of it (curated, generic, skipped, unknown), and a **learn
recording** captures every value the appliance reports while you operate it,
with your notes. Both go into the *Device support* issue form.

Without the web UI, `<name>/maintenance/set/report` with an appliance's
name cuts its device profile, and `<name>/maintenance/report` carries the
head of the newest report (see [Maintenance](#maintenance)); both need
maintenance switched on.

The newest 20 reports per kind are kept in `$HC2M_DATA_DIR/diagreports`
(the add-on: `/data/diagreports`), else
`$XDG_STATE_HOME/homeconnect2mqtt/diagreports` or
`~/.local/state/homeconnect2mqtt/diagreports`; without a writable directory
they stay in memory. In a container, mount a volume and set
`HC2M_DATA_DIR`.

| Code | Who acts | Meaning |
| --- | --- | --- |
| `device-unreachable` | network | the appliance's address did not answer |
| `tls-psk-unsupported` | you | a TLS appliance on the CGo-free binary: use the add-on, the Docker image or `make build-tlspsk` |
| `crypto-desync` | you | the encrypted stream failed its check: the keys do not match, re-download the profile |
| `init-timeout` | appliance | connected, but no handshake in time (`HANDSHAKE_TIMEOUT`) |
| `services-forbidden` | bridge | the appliance refused the service list (403): open an issue |
| `device-closed`, `response-timeout`, `device-offline` | appliance / network | the connection ended or a request went unanswered; the bridge retries |
| `profile-invalid`, `appliance-not-in-profile` | you | the profile or `devices.yaml` does not fit |
| `write-window-closed`, `remote-control-off` | appliance / you | the appliance refused a change in its state (541) or remote control is off (537–539) |
| `feature-not-writable`, `write-refused` | appliance | the feature is not writable now, or the appliance refused the value |
| `config-invalid`, `mqtt-*`, `command-unroutable`, `internal` | — | shared by all bridges (go-bridgeui) |

## Building

```sh
make build       # bin/homeconnect2mqtt + bin/hc-util
make test        # race-enabled test suite
make check       # the full PR gate (vet + fmt + lint + test)
make docker      # container image (cgo + OpenSSL, AES and TLS-PSK)
```

## Documentation

The `docs/` directory is a self-contained knowledge base: wire protocol,
data model, profile format, device feature catalogue, resilience analysis,
architecture and the optional web API contract. Start with
[`docs/README.md`](docs/README.md).

## Sources and notices

What is known of the local protocol, and from where, is in
[`docs/01-protocol.md`](docs/01-protocol.md);
[`docs/provenance.md`](docs/provenance.md) has the rules for stating a fact and
for what a file says of its origin. [`NOTICE.md`](NOTICE.md) lists the projects
this one has portions of, with their licences.

## Development

Parts of go-homeconnect2mqtt are developed with agentic AI assistance,
primarily [Claude Code](https://www.anthropic.com/claude-code). Submitted
issues are also triaged and analysed with agentic help. Every change is still
reviewed by a human maintainer and has to pass the project's test suite
before it lands — the AI accelerates the work, it does not replace the
review gate.

Contributions are welcome — AI-assisted or not. The rules for using AI tools
when contributing are in [`AI_POLICY.md`](AI_POLICY.md).

## License

MIT — see [LICENSE](LICENSE).
