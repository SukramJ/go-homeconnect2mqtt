# Security audit profile

What a security audit of this bridge starts from. It is the input of the
owner's `security-audit` method, which several repositories share and which is
kept outside this one. The page describes structure, assumptions and decisions.
It never names an open finding. Report a vulnerability privately to the owner,
not in an issue.

go-homeconnect2mqtt talks to Home Connect appliances on the LAN over an
encrypted WebSocket, publishes their state over MQTT and carries out commands.

## What is worth protecting

1. **Control of the appliances**: ovens, hobs, washing machines; starting a
   program from a distance is a safety matter.
2. **The appliances' keys** (`psk64`, `iv64`). They come from the owner's cloud
   account and cannot be changed easily.
3. **Credentials** of the MQTT broker and the web page.
4. **Availability.**

## Attackers

| Attacker | Has | In scope |
| --- | --- | --- |
| Device on the LAN | reaches the web page where it is bound to the network; may answer as an appliance or stand in between | yes, the reference attacker |
| Appliance that misbehaves | an authenticated session | yes: crash, resource use, text |
| Client on the MQTT broker | may publish below the topic root | yes, for what goes beyond the documented commands |
| Author of a profile archive | the file the operator imports | yes |
| Web page in the operator's browser | cross-site requests, DNS rebinding, framing | yes |
| Reader of a published report | the public form | yes |
| Other add-on or container on the host | the hassio network, `/share` | yes |
| Operator | configuration | no |

## Entry points

| Entry point | Default | Protection | Code |
| --- | --- | --- | --- |
| Appliance messages over AES and HMAC, plain WebSocket | per appliance | pre-shared key, chained HMAC, read limit | `internal/homeconnect/socket.go`, `NewAESCrypto` |
| Appliance messages over TLS with a pre-shared key | per appliance | the key, read limit | `internal/homeconnect/socket_tls_psk.go` (cgo, OpenSSL) |
| Profile archives (ZIP, XML, JSON) | on demand; add-on: `/share/homeconnect` | size and name checks | `internal/profile/archive.go`, `parser.go`, `cmd/hc-util/` |
| Command topics | on | the broker's access control; feature lookup, access and range checks | `internal/bridge/command.go` |
| Maintenance topics | on (`MQTT_MAINTENANCE`) | the broker's access control | go-hamqtt `publisher` |
| Web page and its API, reports included | standalone off and bound to loopback; add-on on, Ingress only until a password is set | go-bridgeui: Basic auth, Host, peer and same-origin checks | `internal/web/` |
| Device file, configuration, environment, add-on options | on | validation | `internal/profile/devices.go`, `internal/config/`, `script/run.sh` |

## Outbound connections

| To | Trust | Code |
| --- | --- | --- |
| Appliance, port 80 or 443 | pre-shared key | `internal/homeconnect/` |
| MQTT broker | plain or TLS by the scheme; verified unless `MQTT_TLS_INSECURE` | `internal/config/` |

## Expected from libraries

| Module | Expectation |
| --- | --- |
| coder/websocket | messages beyond the read limit end the connection |
| go-bridgeui | no route answers without the password when one is set; a foreign page cannot trigger a write; no registered secret in a report |
| go-hamqtt, go-mqtt | retained commands are not executed; packet sizes are limited |

## Checks that already run

| Check | Covers | Does not cover |
| --- | --- | --- |
| gosec through golangci-lint, CodeQL (Go), Dependabot | data flow in Go, advisories | shell scripts, the C part of the TLS socket |
| Tests in `internal/homeconnect` and `internal/profile` | protocol and archive handling | hostile input beyond the named cases |
| Fuzz tests | none in this repository | messages, archives, command payloads |

## Accepted by decision

| Decision | Where it is recorded |
| --- | --- |
| Whoever may publish on the broker can use the commands and the maintenance topics | `config-template.yaml` |
| Without credentials the page is open to every permitted peer, writes included | go-bridgeui's audit profile |
| On the AES transport a frame's check value covers neither the connection it belongs to nor liveness; this is the protocol's design | `docs/01-protocol.md` §3.5 |
| Failed logins are not throttled, plain HTTP | go-bridgeui's audit profile |

## Slices

Topic letters are those of the method's catalogue: A authentication, C
browsers, D network position, E parsers, F injection, G files, H outbound
requests, I secrets, J concurrency, K supply chain, L MQTT bridges.

| # | Slice | Files | Topics | Last audit |
| --- | --- | --- | --- | --- |
| 1 | Appliance connection and profiles | `internal/homeconnect/`, `internal/profile/`, `cmd/hc-util/` | D, E, G, I, J | 2026-12-30, `72f4cae` |
| 2 | Commands, web page, reports, configuration | `internal/bridge/`, `internal/hass/`, `internal/haplane/`, `internal/layout/`, `internal/state/`, `internal/web/`, `internal/diag/`, `internal/config/`, `cmd/homeconnect2mqtt/` | A, C, F, G, I, J, L | 2026-12-30, `72f4cae` |
| 3 | Delivery | `.github/`, `script/`, `addon/`, `Dockerfile`, `Makefile` | K | 2026-12-30, `72f4cae` |
