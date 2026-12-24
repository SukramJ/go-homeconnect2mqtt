# Notices

go-homeconnect2mqtt is licensed under the MIT License (see [LICENSE](LICENSE)).
Files with portions of another project name it in their copyright line;
[docs/provenance.md](docs/provenance.md) states the rules.

## Works with portions in this tree

### Home Assistant Core — Apache-2.0

Home Assistant Core, Copyright The Home Assistant Authors, Apache-2.0
([text](licenses/Apache-2.0.txt)).

- Source: <https://github.com/home-assistant/core>, the strings of the
  integration `home_connect`, read in June 2026. Its licence file names no
  holder; its `pyproject.toml` names the authors.
- Portions: English names of features, their device classes and categories in
  `mapping.yaml`; the names of the enumeration members that
  `internal/i18n/catalog_gen.go` has labels for; both again in the recorded
  discovery payloads under `internal/hass/testdata/`. The German names and
  labels are written for this project.

### homeconnect_local_hass — MIT

homeconnect_local_hass, Copyright 2025 chris_mc1, MIT
([text](licenses/homeconnect_local_hass-MIT.txt)).

- Source: <https://github.com/chris-mc1/homeconnect_local_hass>, the
  descriptions of its entities (`entity_descriptions/`).
- Portions, all in `docs/04-device-mapping.md`: the lists of features per
  appliance with their key names, platforms, device classes, categories and
  units, the values that count as on and off, the pairs of power states that
  make a switch, and the rules for the entities made from several features.

## Other projects

Facts about the local protocol come in part from reading
[homeconnect_websocket](https://github.com/chris-mc1/homeconnect_websocket);
[docs/01-protocol.md](docs/01-protocol.md) says which. The
[Home Connect Profile Downloader](https://github.com/bruestel/homeconnect-profile-downloader)
is a program of its own whose output this project reads.

The layout of the project follows its sister project
[go-mtec2mqtt](https://github.com/SukramJ/go-mtec2mqtt).

## Modules in the binaries

| Module | Licence |
|---|---|
| `github.com/SukramJ/go-bridgeui` | MIT |
| `github.com/coder/websocket` | ISC |
| `golang.org/x/sync` | BSD-3-Clause |
| `gopkg.in/yaml.v3` | MIT and Apache-2.0 |
| `sukramj.dev/go-ha-catalog` | MIT, with data under Apache-2.0 |
| `sukramj.dev/go-hamqtt` | MIT |
| `sukramj.dev/go-mqtt` | MIT |

`make licenses` checks that no module has a copyleft licence.
