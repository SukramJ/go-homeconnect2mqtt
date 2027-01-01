# go-homeconnect2mqtt add-on

## Quickstart

For a standard Home Assistant install with the Mosquitto broker:

1. Download your appliance profile(s) with the **Home Connect Profile Downloader**
   (target format *openHAB*) — one ZIP per appliance — and copy them into
   **`/share/homeconnect/`** (the add-on creates that folder on first start).
2. Add one entry per appliance under **`devices`**. With the ZIPs in place you
   only need three fields:
   - `name` — the appliance's name in Home Assistant.
   - `host` — the appliance's **LAN IP** (mDNS usually does not work from inside
     the container, so set an explicit IP).
   - `haid` — the appliance haId (in the parse log, and as `haId` in
     the ZIP's `.json`). It is the device segment of every MQTT topic, and it auto-fills
     `connection_type`, `psk64`/`iv64` and the description from the matching
     ZIP. You can still set any of those explicitly to override.
3. Leave **`mqtt_server` empty** — the add-on auto-connects to the Home
   Assistant MQTT broker, and `hass_enable` is on by default, so entities appear
   automatically via MQTT discovery.
4. **Start** the add-on, then open its **Web UI** (side-panel icon) for the live
   dashboard: appliance state, programs and options, settings, and the
   controls Home Assistant also has.

## Options reference

| Option | Type | Default | Description |
| --- | --- | --- | --- |
| `profile_zip` | str | `""` | Optional explicit path to ONE profile ZIP. If empty, **every `*.zip` in `/share/homeconnect`** is parsed on start. Either way you get `/data/profiles/<haId>.json` descriptions plus a keys inventory used to auto-fill `devices`. The inventory stays in the add-on's `/data`: an appliance keeps its key when its ZIP is removed, and a new ZIP replaces it. |
| `devices` | list | `[]` | One entry per appliance (see below). |
| `mqtt_server` | str | `""` | MQTT broker host or full URL. **Leave empty** to auto-use the Home Assistant MQTT broker. Credentials go in `mqtt_login` / `mqtt_password`: a URL carrying them (`tcp://user:pass@host:1883`) is refused at connect. |
| `mqtt_port` | int | `1883` | MQTT broker port (only used when `mqtt_server` is a bare host). |
| `mqtt_login` | str | `""` | MQTT username (only when `mqtt_server` is set). |
| `mqtt_password` | password | `""` | MQTT password (only when `mqtt_server` is set). |
| `mqtt_tls_ca` | str? | `""` | Path of a PEM CA bundle the broker certificate is verified against, for a broker whose certificate a private CA issued (replaces the system roots). `/ssl` (read-only) and `/share` are mapped, so e.g. `/ssl/ca.crt` or `/share/homeconnect/ca.pem`. Only used over TLS — see *MQTT over TLS* below. An unreadable or unusable file stops the add-on with an error naming it. |
| `mqtt_tls_insecure` | bool | `false` | **Dangerous.** Skip the verification of the broker certificate — anyone on the network path can then impersonate the broker and read the MQTT credentials. Logged as a warning on every start. Cannot be combined with `mqtt_tls_ca`. |
| `mqtt_topic` | str | `homeconnect` | The instance name: every topic is `<mqtt_topic>/<function>/…` (mqtt-smarthome 2.0). It is the **only** thing that keeps two instances on one broker apart — give each its own. Use a name that no other program on the broker uses. One topic level: no `/`, `+` or `#`. |
| `maintenance` | bool | `true` | The maintenance topics `<mqtt_topic>/maintenance/…` (runtime log level, process stats). See *Maintenance* below — and its security note. |
| `stats_interval` | int | `60` | Seconds between `<mqtt_topic>/maintenance/stats`; `0` switches them off. |
| `hass_enable` | bool | `true` | Publish Home Assistant MQTT discovery so entities appear automatically. |
| `hass_discovery` | list(full\|curated) | `curated` | `curated` (default) publishes only the primary set, the entries of `mapping.yaml` with `enabled_by_default: true`; `full` exposes every feature (the long tail disabled-by-default + categorized as diagnostic/config). **Switching `full` → `curated` on a running installation DELETES entities:** the components that `curated` drops are tombstoned in the device document, so Home Assistant removes them along with their recorder history and anything referencing them. The add-on logs `hass.curated_components_omitted` with the count on start; see *Removing an entity* below. |
| `hass_discovery_refresh` | bool | `false` | One-shot migration. On start the add-on clears all its retained discovery configs and re-creates the entities, so Home Assistant picks up changes it caches at first registration (entity **category**, name). Set it `true`, restart, then set it back to `false`. Resets per-entity room/custom-name; entity ids and automations are preserved. |
| `hass_birth_topic` | str? | `""` | Where Home Assistant announces its restart, so the add-on re-publishes discovery. Set it **only** if you changed the birth message topic in Home Assistant's MQTT integration options; empty means `homeassistant/status`. No `+` or `#`. |
| `language` | list(en\|de) | `en` | Friendly-name language. Entity **names** are localized; entity **ids** stay English and language-independent. |
| `web_enable` | bool | `true` | Enable the web UI: live state and the appliance controls. It answers Home Assistant's Ingress only, no other add-on or container. |
| `debug` | bool | `false` | Verbose logging. |

### MQTT over TLS

TLS is chosen by the broker URL, not by an option of its own:

- **Your own broker:** set `mqtt_server` to a full URL with the `ssl://` scheme
  (`tls://` and `mqtts://` work too), e.g. `ssl://broker.lan:8883`. A bare host
  always connects in plaintext on `mqtt_port`.
- **Home Assistant MQTT service** (`mqtt_server` empty): the add-on uses `ssl://`
  by itself when the service reports TLS.

The broker certificate is verified against the system roots and for the
broker's host name. For a certificate from a private CA, put the CA bundle in
`/ssl` or `/share` and name it in `mqtt_tls_ca`. `mqtt_tls_ca` and
`mqtt_tls_insecure` apply to both sources above and have no effect on a
plaintext connection (the add-on logs `config.mqtt_tls_ignored`).

### `devices` entry

| Field | Type | Description |
| --- | --- | --- |
| `name` | str | The appliance's name in Home Assistant, and the slug of its discovery document. **Required.** |
| `host` | str | Appliance LAN IP (or hostname). **Required** (not in the profile). |
| `haid` | str? | Appliance haId — the device segment of every MQTT topic. With the ZIP in `/share/homeconnect` this alone auto-fills `connection_type`, `psk64`/`iv64` and `description`. Without it the haId is read from the description the add-on parsed, else from the description's file name (`<haId>.json`, logged at warn); when none of these yields an haId, the add-on runs without this appliance, which the log and the page name; if it is the only one, the add-on ends. |
| `connection_type` | list(AES\|TLS)? | Optional; auto-filled from the ZIP via `haid`. `AES` (newer) or `TLS` (older). |
| `psk64` | password? | Optional; auto-filled from the ZIP via `haid`. The pre-shared key. |
| `iv64` | password? | Optional; AES only; auto-filled from the ZIP. |
| `description` | str? | Optional; defaults to `/data/profiles/<haid>.json`. |

## Topics

Since 0.15.0 the topics follow mqtt-smarthome 2.0, `<mqtt_topic>/<function>/<item…>`,
with the appliance's **haId** as the device segment:

| Topic | Before 0.15.0 |
| --- | --- |
| `<mqtt_topic>/connected` — `0` add-on stopped, `1` no appliance reachable, `2` operational | `<mqtt_topic>/status` (`online`/`offline`) |
| `<mqtt_topic>/info` — what is running (`go-homeconnect2mqtt`, version, …) | — |
| `<mqtt_topic>/status/<haid>/<Feature/Path>` — `{"val":…,"ts":…,"lc":…}` | `<mqtt_topic>/<name>/<Feature/Path>/state` |
| `<mqtt_topic>/set/<haid>/<Feature/Path>` — plain value or `{"val":…}` | `…/<Feature/Path>/set` |
| `<mqtt_topic>/status/<haid>/online` — `val` `true`/`false` | `<mqtt_topic>/<name>/availability` |
| `<mqtt_topic>/status/<haid>/connection_state` | `<mqtt_topic>/<name>/connection_state` |

Values are JSON (`true`/`false`, numbers) and an enum carries its token
(`On`, `Run`), not the translated label — Home Assistant still shows the
labels. Home Assistant entities are **not** affected: discovery re-points them
and keeps their ids, history and automations. Anything else that read the old
topics (Node-RED, scripts) has to move. The add-on clears its old retained
topics itself on every start — exactly the ones it published for the
appliances in `devices`, never a prefix; an appliance whose `name` was
`status`, `set`, `get`, `info`, `meta`, `connected` or `maintenance` keeps its
old topics, which have to be cleared by hand. See the main README for the
full table and the migration notes.

Home Assistant discovery is one retained **device document** per appliance, at
`<hass_base_topic>/device/<appliance slug>/config` — for a `devices` entry named
`Geschirrspüler` that is `homeassistant/device/geschirrspuler/config`. The slug
is lower case with everything outside `a-z0-9` collapsed to `_` and umlauts
transliterated; the add-on log prints the exact topic as
`hass.bundle_published topic=…`.

Earlier versions published one retained config per entity under
`<hass_base_topic>/<platform>/<appliance slug>/<feature>/config`. They are
retracted automatically when this version first starts, before the document is
published, because Home Assistant refuses either form while the other is still
retained. Nothing is renamed or re-keyed, so entity ids, history, areas,
dashboard cards and automations are unaffected.

**Downgrading to a version before the device document** needs one manual step
per appliance, because the retained document would otherwise make the old
version's configs be refused and you would see no entities. From a terminal
with `mosquitto-clients` available (the *Mosquitto broker* add-on's own
username and password are the ones the MQTT service hands this add-on):

```sh
mosquitto_pub -h core-mosquitto -u <user> -P <password>   -t 'homeassistant/device/geschirrspuler/config' -r -n
```

**Removing an entity.** Up to 2026.12 Home Assistant does not delete a component
that a device document leaves out (from 2027.1 on it does), so a feature you exclude in `mapping.yaml`, or lose by
switching `hass_discovery` from `full` to `curated`, is *tombstoned* instead:
the document carries an entry for it holding a platform and nothing else,
which is Home Assistant's own form for a removal, and the entity is deleted.
Its recorder history goes with it, as does anything that referenced it —
automations, scripts, dashboard cards, its area and its rename.

To know what it published last time, the add-on reads its previous document
back from the broker once per connection, immediately before the first
publish of that connection. Every way that read can fail leaves *more*
entities in place and never removes a different one, and a document published
by a second instance of this add-on — which addresses the same topic, because
`mqtt_topic` appears in neither the discovery prefix nor the appliance slug —
is judged component by component: a component is carried forward only when
its payload names a topic **only this instance renders**, which is
`<mqtt_topic>/connected` or `<mqtt_topic>/status/<haid>/online` (and, in a
document an earlier version left, `<mqtt_topic>/status` or
`<mqtt_topic>/<appliance>/availability`). A sibling instance's entities are
therefore never deleted.

The match is exact, not "starts with our root", and that distinction is the
guarantee itself: a prefix test claimed every component of an instance rooted
*under* this one — `mqtt_topic: homeconnect` against `mqtt_topic:
homeconnect/kitchen` — and deleted its live entities. What the rule cannot do
is tell two instances apart that share a `mqtt_topic` root: nothing in the
topic tree or the payload distinguishes them, so give each instance its own
root.

That matters most for the cheapest trigger there is, one option: flipping
`hass_discovery` from `full` to `curated` removes most entities of an
appliance. The add-on says how many on start; on the made-up test appliance,
which has every feature of `mapping.yaml`, it is 510 of 687 —

```
WARN hass.curated_components_omitted device=Geschirrspüler omitted=510 published=177
```

— and setting the option back to `full` re-creates the entities, but not
their history.

## Maintenance

With `maintenance` on (the default) the add-on listens on
`<mqtt_topic>/maintenance/set/loglevel` (`error`, `warn`, `info` or `debug`,
until the next start) and publishes process statistics on
`<mqtt_topic>/maintenance/stats` every `stats_interval` seconds.
`<mqtt_topic>/maintenance/set/restart` is refused and logged: a restart is a
clean exit, and the Supervisor does not start an add-on again after one —
restart the add-on from Home Assistant instead.

**Security.** Anyone who may publish on the broker can change the log level
through these topics. Give the add-on's MQTT user ACLs for `<mqtt_topic>/#`
and the discovery prefix only, and switch `maintenance` off on a broker that
cannot be secured.

## Diagnostic reports

The web UI's **Diagnostics** section lists a report for every start, every
appliance connection that fails or drops, and every refused command — with
the debug log of exactly that operation, whether or not `debug` is on, and a
diagnosis with what to try. "Open issue" opens the bug form prefilled and
copies the report; with it, the debug log and the topic dump are not needed.
For an appliance with missing features, "Create device profile" and a learn
recording go into the *Device support* form. Passwords and keys are never in
a report; the public variant hashes the haId, serial numbers, addresses, the
appliances' names, the broker and the logins. The newest 20 reports per kind are kept in `/data/diagreports`.

Over MQTT (maintenance on): publish an appliance's name to
`<name>/maintenance/set/report` to cut its device profile, and watch the
retained `<name>/maintenance/report` — the head of the newest report with
its `code`, `responsibility` and `summary` — for a notification.

## Notes

- On first start the add-on creates **`/share/homeconnect/`** — copy your profile
  ZIP(s) here. On start every `*.zip` is parsed into descriptions plus a keys
  inventory (`/data/profiles/inventory.json`, 0600, never logged), which auto-fills
  each `devices` entry from its `haid`. Profiles and keys are operator-specific,
  stay on your Home Assistant host, and are never part of the generic image.
- The add-on image (**amd64-only**) is built with cgo + OpenSSL, so it supports
  both **AES** (`ws://host:80`) and **TLS-PSK** (`wss://host:443`, older
  appliances) out of the box.
- `host` should be an explicit LAN IP: multicast mDNS typically does not reach
  the add-on container, so the profile's mDNS default host won't resolve.
- An appliance that is off/asleep shows as `offline` and reconnects
  automatically — it never blocks the other appliances.
- Switch on **Watchdog** on the add-on's page, so that Home Assistant starts the
  add-on again after a crash.
- An appliance whose entry or description cannot be used is left out; the others
  run, and the page names it.
- The keys from your ZIPs are kept in `/data` and are part of the add-on's backup.
  `/share` is a folder of its own in the backup. Before you go back to 0.27.0 or
  older, put the ZIPs into `/share/homeconnect`: those releases delete the stored
  keys at every start and read them from the ZIPs.
- An appliance you take out of `devices` becomes unavailable and keeps its entities
  and their history until you delete it. One that gets a new `name` gets new
  entities, and those of the former name are removed. With `hass_enable` off the
  entities stay; clear the discovery documents by hand if you want them gone.
