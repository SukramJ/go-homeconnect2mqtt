# Resilience: what goes wrong, and what the code does

Appliances sleep, close connections, differ from their own description and
refuse requests at the wrong moment. This page sorts what is known of that into
eight classes. The code cites them as **FK-1** to **FK-8**.

The reports are from the issues of
[`homeconnect_local_hass`](https://github.com/chris-mc1/homeconnect_local_hass/issues)
(below: HA no. …) and
[`homeconnect_websocket`](https://github.com/chris-mc1/homeconnect_websocket/issues)
(WS no. …), read in June 2026. What was reported there was not repeated here
unless the text says so. A number with `#` is an issue of this repository.

---

## 1. The classes

### FK-1 — Connections that end

**Seen:** an appliance is reachable for weeks and then no more; one that is
switched off answers nothing, or the upgrade request with 404; one that sleeps
drops the connection (HA no. 42, 44, 287, 293, 339, 403; WS no. 41).

**Done:**

- An appliance that cannot be reached is a state, not a failure: its item
  `online` becomes `false`, the daemon runs on, and `<name>/connected` becomes
  `1` when none is reachable.
- Attempts go on for as long as the daemon runs, with a growing and partly
  random wait (`01-protocol.md` §10), each with a new socket and session.
- Starting does not wait for an appliance.
- Each appliance has a goroutine of its own; a panic in it is caught and
  restarts that appliance only.
- A connection that ends within a minute counts as a failed attempt, so an
  appliance that accepts and drops is not asked every second.
- An appliance that answers pings and no requests is given up after two requests
  without an answer, and connected anew.
- The log names a failed attempt once an hour; the others are at `debug`.

### FK-2 — An encrypted connection out of step

**Seen:** after one failed check every later message fails too (WS no. 62); a
message that is not binary (HA no. 16, 158); code 500 in answer to
`/ro/allMandatoryValues` (HA no. 128, 177, 255); a refused TLS handshake
(HA no. 297).

**Done:** the first error of decryption ends the connection
(`01-protocol.md` §3.4). The requests that only fetch information, and those
for the first values, may be refused without ending the session
(§6.2 and §6.3 there).

### FK-3 — A feature that cannot be read

**Seen:** the setup of a whole appliance fails on one element: an `initValue`
that is not what was expected, a name without the number a pattern counted on,
an enumeration that is not there (HA no. 38, 95, 194, 210, 292, 368, 395, 407).

**Done:** the parser skips the element with a log line and keeps the rest
(`02-data-model.md` §2). It does not interpret `initValue`, and it does not take
names apart to find zones or cavities.

### FK-4 — Starting and stopping a program

**Seen:** which request starts a program differs by appliance; the wrong one is
answered with 400 (HA no. 322, 371, 384), 501 or 541 (no. 384). For some
appliances the start button is missing or unavailable (HA no. 201, 400).

**Done:** `startStrategy` chooses:

1. `Hob` and `Cooktop`: `POST /ro/selectedProgram`. A hob was reported to start
   its program with this request alone (HA no. 385).
2. An appliance with the feature `BSH.Common.Command.StartProgram`: that
   command. It starts the program that is chosen at the appliance and cannot
   name one. A start that names a program therefore first chooses it with
   `POST /ro/selectedProgram` and waits, for as long as a command may take,
   until the appliance reports it as `BSH.Common.Root.SelectedProgram`. If the
   appliance refuses, does not report it or has no such feature, nothing is
   started and the request fails. The start button names no program and sends
   the command alone. None of this was tried on an appliance. Three limits:
   - After a start that failed, the program chosen for it can stay chosen at the
     appliance.
   - Choosing, waiting and starting share the time of one command, so a request
     can fail although the command was sent.
   - A program whose `execution` is `startonly` (`02-data-model.md` §2) may
     refuse to be chosen, and can then not be started by name.
3. Any other: `POST /ro/activeProgram` with the program.
4. Stopping is `DELETE /ro/activeProgram`, and so is `FanOff` of a hood. An
   issue reports 500 for switching the fan off another way (HA no. 386). On a
   Bosch DWK87FN60/03 a `/ro/values` write of `FanOff` left the fan running
   (reporter, #93); the `DELETE` is untested on hardware.
5. A fan stage of a hood is a start of the program
   `Cooking.Common.Program.Hood.Venting` with the stage as an option. On the
   DWK87FN60/03 this changed the speed of the motor, while a value write changed
   the reported stage only (reporter's measurements, one model).
   [`04-device-mapping.md`](04-device-mapping.md) §4 has the details.

### FK-5 — Features that are writable for a time

**Seen:** a dryer switches `BSH.Common.Root.ActiveProgram` between `readwrite`
and `read` about every 30 seconds, and refuses writes with 541 in between
(HA no. 384).

**Done:** `access` and `available` follow the updates of
`/ro/descriptionChange`. A write to a feature that is not writable, or one
answered with 541, is tried again up to three times, one second apart; then it is
logged (MQTT) or answered with the error (web API). A window that stays closed
for longer is not waited for.

### FK-6 — Values and types

**Seen:** a setting of type `Float` that refuses `4.0` and takes `4` (WS no. 68);
words in capitals (WS no. 70); a number that is no member of the enumeration
(WS no. 56); a running program the profile does not have (WS no. 66).

**Done:** [`02-data-model.md`](02-data-model.md) §6.4 and §7.

### FK-7 — Setting up

**Seen:** a host name that does not resolve, with no way to give an address
(HA no. 297); an IPv6 address in double brackets, or with a zone (HA no. 409).

**Done:** the address is always configured. `applianceURL` accepts an IPv6
address with and without brackets and with a zone. `hc-util connection-test`
tries each appliance and says what failed.

### FK-8 — Features nobody listed

**Seen:** an option of an appliance is missing, because a program that works
with a list of features does not have it.

**Done:** every feature of the profile is published, and writable ones have a
`set` topic. The lists of this project add names, units and classes, and decide
what Home Assistant discovery shows (`04-device-mapping.md` §1b).

### Beside the appliances

- **Broker:** the appliances and the web page do not wait for it. A subscription
  or a publish it refuses is made again with a growing pause of at most 30 seconds.
- **Home Assistant:** when it announces its start, every document is sent again.
- **One unusable entry** in `devices.yaml`, or a description that cannot be read,
  costs this appliance only. The log, the start report and the page name it. The
  start ends when it is the only one. Two entries that clash end the start as well, because nothing says which one is meant.
- **Full disk:** descriptions and keys are written beside the former file and
  then replace it. The add-on writes only what changes and goes on with the files
  of the last start.

---

## 2. By appliance

### Dishwasher

- A delayed start uses `BSH.Common.Option.StartInRelative`. One model has it as
  a value to read only (HA no. 373, Bosch SMV4ECX30E).
- Starting was answered with 400 now and then (HA no. 322).

### Hob

- FK-4, path 1. The appliance may ask for a confirmation at its panel before it
  starts (HA no. 111, 261).
- Spelling is the appliance's own, for example `residuelheat` as a state
  (HA no. 385, Bosch PXX645HC1M). It is passed on.
- Each zone has features of its own, numbered in the name:
  `Cooking.Hob.Status.Zone.<n>.…`.

### Washer, dryer, washer-dryer

- A delayed start uses `BSH.Common.Option.FinishInRelative`, not
  `StartInRelative` (HA no. 196). It may be read-only until a program is chosen.
- FK-5 was reported for a dryer.
- HA no. 384 has a message that the manufacturer's app sends to that dryer:
  `POST /ro/values` with `FinishInRelative` and `BSH.Common.Root.ActiveProgram`
  together. The reporter who sent the same got a 541 while `ActiveProgram` was
  read-only, and an immediate start instead of a delayed one when it was
  writable (the dryer was already waiting for a delayed start then). This project does not send it; delay and start are two writes.

---

## 3. In short

1. One appliance does not affect another, and one feature not the rest.
2. Unreachable is a state.
3. A connection in doubt is replaced.
4. Reading is lenient; writing checks access, type and range first.
5. What is refused is in the log, with topic, value and reason.
6. Keys and identifiers are in neither log nor topic
   ([`03-profile-format.md`](03-profile-format.md) §6).
