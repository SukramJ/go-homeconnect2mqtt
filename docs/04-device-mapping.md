# Home Connect — Feature Catalogues & MQTT/HA Mapping

How features become MQTT items and Home Assistant entities, and lists of the
features that dishwashers, hobs and washers are known to have.

Every feature of a profile is published (§6). The lists in §2 to §5 are for
reading: the code does not use them. They are derived from the descriptions of
the entities in
[`homeconnect_local_hass`](https://github.com/chris-mc1/homeconnect_local_hass)
(Copyright 2025 chris_mc1, MIT; [NOTICE.md](../NOTICE.md)), and their platform
is the one of that integration, which may differ from ours.

---

## 1. Platforms

`classify` in `internal/hass/payload.go` chooses the platform of a feature:

| Feature | Platform |
|---|---|
| command | `button` |
| event | `binary_sensor`; on for `Present`, off for `Off` |
| chosen program | `select` when writable and the profile has programs, else `sensor` |
| running program | `sensor` |
| program, protection port | none |
| enumeration | `select` when writable, else `sensor` |
| `Boolean` | `switch` when writable, else `binary_sensor` |
| `Integer`, `Float` | `number` when writable, else `sensor` |
| anything else | `sensor` |

Two buttons, to start the chosen program and to stop the running one, are added
to an appliance with programs.

---

## 1b. Enrichment & curation catalogue (`mapping.yaml`)

Every feature is still exposed; the catalogue only refines the Home Assistant
discovery payload. It is keyed by feature name; each entry is optional and an
unset field falls back to the heuristic:

| field | effect |
|---|---|
| `name` / `name_de` | localized friendly **name** (en / de). Entity **ids** stay English (seeded via `default_entity_id`, the replacement for the removed `object_id`). |
| `device_class`, `unit` | HA `device_class` / `unit_of_measurement`. |
| `state_class` | `measurement` / `total` / `total_increasing` for sensor statistics. |
| `entity_category` | `diagnostic` / `config`; empty = primary (shown on top). |
| `enabled_by_default` | tri-state; overrides the primary heuristic. |
| `exclude` | never expose this feature. |

**Labels of values.** With `LANGUAGE: de` the options of a `select` and of an
enumeration sensor are German; the published state stays the member's name, and
templates in the discovery document translate between the two. A `set` accepts
name and label: a member's own name wins over a label, only the members of that
enumeration count, and a name or a label that fits several of them is refused. In a
`select`, members that share a label have their name behind it, for example
`Aus (UlOff)`. The labels are in `internal/i18n/catalog_gen.go`, written for
this project; a member without one keeps its name.

**Decluttering policy.** A small primary set (power/operation/door state,
active/selected program, remaining time/progress, key events) is enabled and
uncategorized. The long tail is published **disabled-by-default** (one click to
enable in HA) and categorized diagnostic/config — so a device shows
a few dozen entities at first.
`HASS_DISCOVERY: curated` (the **default**) instead publishes only this primary
set; `full` publishes every feature (long tail disabled-by-default). The
curated/primary set is the `enabled_by_default: true` features in
`mapping.yaml`; everything else is omitted.

**Orphan cleanup.** When a device's feature set changes (exclusions, renames, or
switching to curated), the bridge clears its own now-orphaned retained discovery
configs — matched by `unique_id`/state-topic ownership so other integrations are
never touched — so Home Assistant doesn't keep them as unavailable entities.

---

## 2. BSH.Common — Cross-Appliance Features

Applies (partly) to **all** appliances. (`common.py`)

### Sensors (Status/Option, read)
| key | Feature | device_class / unit |
|---|---|---|
| operation_state | `BSH.Common.Status.OperationState` | ENUM |
| power_state (sensor) | `BSH.Common.Setting.PowerState` | ENUM |
| door_state | `BSH.Common.Status.DoorState` | ENUM (sensor, if >2 enum values) |
| remaining_program_time | `BSH.Common.Option.RemainingProgramTime` | DURATION/s (+ attr `RemainingProgramTimeIsEstimated`) |
| estimated_total_program_time | `BSH.Common.Option.EstimatedTotalProgramTime` | DURATION/s |
| elapsed_program_time | `BSH.Common.Option.ElapsedProgramTime` | DURATION/s |
| program_progress | `BSH.Common.Option.ProgramProgress` | % |
| start_in | `BSH.Common.Option.StartInRelative` | DURATION/s |
| finish_in | `BSH.Common.Option.FinishInRelative` | DURATION/s |
| water_forecast | `BSH.Common.Option.WaterForecast` | % |
| energy_forecast | `BSH.Common.Option.EnergyForecast` | % |
| flex_start | `BSH.Common.Status.FlexStart` | ENUM |
| end_trigger | `BSH.Common.Status.ProgramRunDetail.EndTrigger` | ENUM |
| count_started | `BSH.Common.Status.Program.All.Count.Started` | TOTAL_INCREASING (+ ProgramSessionSummary.Latest start/end) |
| count_completed | `BSH.Common.Status.Program.All.Count.Completed` | TOTAL_INCREASING |
| wifi_signal_strength | `BSH.Common.Status.WiFiSignalStrength` | SIGNAL_STRENGTH/dBm (diagnostic) |
| energy_consumed | `BSH.Common.Status.Program.All.Energy.Consumed` | ENERGY/Wh, TOTAL_INCREASING |
| water_consumed | `BSH.Common.Status.Program.All.Water.Consumed` | WATER/mL, TOTAL_INCREASING |
| stopwatch_time | `BSH.Common.Status.StopWatchTime` | DURATION/s |
| stopwatch_state | `BSH.Common.Status.StopWatchState` | ENUM |

### Binary Sensors (Status/Event)
| key | Feature | device_class |
|---|---|---|
| door_state | `BSH.Common.Status.DoorState` | DOOR (on=`{Open,Ajar}`, off=`{Closed,Locked}`) |
| aqua_stop | `BSH.Common.Event.AquaStopOccured` | PROBLEM (on=`{Present}`, off=`{Off,Confirmed}`) |
| low_water_pressure | `BSH.Common.Event.LowWaterPressure` | PROBLEM (on=`{Present}`, off=`{Off,Confirmed}`) |
| remote_start_allowed | `BSH.Common.Status.RemoteControlStartAllowed` | (diagnostic) |
| program_aborted | `BSH.Common.Event.ProgramAborted` | PROBLEM (on=`{Present,Confirmed}`, off=`{Off}`) |
| program_finished | `BSH.Common.Event.ProgramFinished` | (on=`{Present,Confirmed}`, off=`{Off}`) |
| interior_illumination | `BSH.Common.Status.InteriorIlluminationActive` | (diagnostic) |
| alarm_clock_elapsed | `BSH.Common.Event.AlarmClockElapsed` | (on=`{Present,Confirmed}`, off=`{Off}`) |

### Switches / Selects / Numbers
| key | Feature | Platform |
|---|---|---|
| child_lock | `BSH.Common.Setting.ChildLock` | switch |
| remote_control_level | `BSH.Common.Setting.RemoteControlLevel` | select (config) |
| temperature_unit | `BSH.Common.Setting.TemperatureUnit` | select (if >2 values) |
| duration | `BSH.Common.Option.Duration` | number DURATION/s |
| start_in | `BSH.Common.Option.StartInRelative` | number DURATION/s |
| finish_in | `BSH.Common.Option.FinishInRelative` | number DURATION/s |
| alarm_clock | `BSH.Common.Setting.AlarmClock` | number DURATION/s |

### Buttons (Commands)
`BSH.Common.Command.AbortProgram` · `PauseProgram` · `ResumeProgram` · `MainsPowerOff` ·
`StopWatchStartPauseResume` · `StopWatchReset`

### Dynamic Generators (important for understanding)
- **Power switch/select** (`generate_power_switch`): from the `BSH.Common.Setting.PowerState` enum,
  form the switchable states (filtered via min/max). They always make a **select**
  (lowercased), which is disabled by default unless there are more than two. Exactly
  2 states matching one of the pairings also make a **switch** with `value_mapping`:
  `On`/`MainsOff`, `Standby`/`MainsOff`, `On`/`Off`, `On`/`Standby`, `Standby`/`Off`.
- **Program** (`generate_program`): select `BSH.Common.Root.SelectedProgram` + sensor
  `BSH.Common.Root.ActiveProgram`; program names sorted; favourites
  (`BSH.Common.Program.Favorite.<x>`) resolved via `BSH.Common.Setting.Favorite.<x>.Name`.
- **Start button** (`generate_start_button`): only if a program has `Execution.SELECT_AND_START`
  or `Execution.NONE` → button on `BSH.Common.Root.ActiveProgram`.
- **WiFi sensor**: also made when the profile has no such feature.
- **Temperature-unit select**: only with more than two values.

---

## 3. Dishwasher — `Dishcare.Dishwasher.*` (`dishcare.py`)

### Binary Sensors (events, all PROBLEM/diagnostic, on=`{Present,Confirmed}` off=`{Off}`)
`Event.MachineCareReminder` · `Event.LowVoltage` ·
`Event.MachineCareAndFilterCleaningReminder` · `Event.WaterheaterCalcified` ·
`Event.SmartFilterCleaningReminder` · `Event.CheckFilterSystem` · `Event.DrainingNotPossible` ·
`Event.DrainPumpBlocked` · `Event.FlexSpray.Error.{Blocked,General,SprayArmNotMounted}`
*(FlexSpray = Bosch "PowerControl")*

### Binary Sensors (without class, category or on/off values)
`Status.EcoDryActive` · `Option.{IntensivZone,HalfLoad,HygienePlus,Pretreatment}`

### Event Sensors (combined → `empty`/`nearly_empty`/`full`)
- Rinse aid: `Event.RinseAidLack` + `Event.RinseAidNearlyEmpty`
- Salt: `Event.SaltLack` + `Event.SaltNearlyEmpty`

### Select (Settings/Options, config)
`Setting.DryingAssistantAllPrograms` · `Setting.HotWater` · `Setting.RinseAid` ·
`Setting.SoundLevelSignal` · `Setting.SoundLevelKey` · `Setting.WaterHardness` ·
`Setting.SensitivityTurbidity` · `Setting.EcoAsDefault` ·
`Option.FlexSpray.{Type,FrontLeft,BackLeft,BackRight,FrontRight}` ·
`Setting.FlexSpray.Custom.{FrontLeft,BackLeft,BackRight,FrontRight}` ·
`Setting.InteriorLightMode`

### Sensor
`Status.ProgramPhase` (ENUM) · `Status.MachineCareReminder.RemainingProgramRuns`

### Switch (Options = per program; Settings = config)
`Option.ExtraDry` · `Option.HygienePlus` · `Option.IntensivZone` · `Option.VarioSpeedPlus` ·
`Option.SilenceOnDemand` · `Option.BrillianceDry` · `Option.ZeoliteDry` (CrystalDry) ·
`Option.HalfLoad` · `Option.ExtraRinse` · `Option.Pretreatment` · `Option.EcoDry` ·
`Setting.ExtraDry` · `Setting.SpeedOnDemand` ·
`Setting.InfoLight`

### Light
`Setting.InteriorLight`

**Start/Delayed start:** standard path (`/ro/activeProgram`), delayed via
`BSH.Common.Option.StartInRelative`.

---

## 4. Induction Hob — `Cooking.Hob.*` / `Cooking.Common.*` (`cooking.py`)

### Dynamic Zone Sensors — `generate_hob_zones`
Regex: `^Cooking\.Hob\.Status\.Zone\.(\d+)\..*$` → one sensor per zone `<n>` (1-based),
provided the feature exists:

| Suffix | device_class / unit | extra |
|---|---|---|
| `.State` | ENUM | + attr `Cooking.Hob.Status.Zone.<n>.Type` |
| `.OperationState` | ENUM | |
| `.PowerLevel` | ENUM | |
| `.FryingSensorLevel` | ENUM | |
| `.CurrentTemperature` | TEMPERATURE/°C | |
| `.HeatupProgress` | % | |
| `.Duration` | DURATION/s | |
| `.ElapsedProgramTime` | DURATION/s | + attr `.AutoCounting` |
| `.RemainingProgramTime` | DURATION/s | + attr `.AutoCounting` |
| `.ProgramProgress` | % | |

Here the zones need no such pattern: each of these features is published by its
own name.

### Static Cooking Sensors/Settings
- Hood: `Setting.IntervalTimeOff/On`, `Setting.DelayedShutOffTime`,
  `Status.GreaseFilterSaturation` (%), `Status.CarbonFilterSaturation` (%)
- Oven (if present): `Option.HeatupProgress` (%),
  `Status.CurrentCavityTemperature`/`CurrentMeatprobeTemperature` (°C),
  WaterTank (`Status.WaterTankUnplugged`+`WaterTankEmpty` → `unplugged/empty/ok`)

### Select / Switch (Hob/Hood relevant)
- `Cooking.Hob.Setting.Ventilation` (select, config)
- `Cooking.Hood.Setting.{WorkingLightStartupSetting,WorkingLightShutdownSetting}` (select, config)
- `Cooking.Hob.Setting.EnergyConsumptionIndication` (switch, config)
- `Cooking.Hood.Setting.IntervalStage` · `DelayedShutOffStage` · `CarbonFilterType` (select)
- `Cooking.Common.Option.Hood.Boost` (switch) · `Cooking.Hood.Setting.NoiseReduction` (switch)
- Oven settings: `Option.SetpointTemperature` (number °C), `Setting.DisplayBrightness`,
  selects `Option.Level/UsedHeatingMode/PyrolysisLevel`, switches `Option.FastPreHeat`,
  `Setting.{ButtonTones,OvenLightDuringOperation,SabbathMode}`

### Hood — dynamic
- **Fan** (`generate_hood_fan`): from `Cooking.Common.Option.Hood.VentingLevel` /
  `IntensiveLevel`. What this project does with a write to `VentingLevel`:
  - **Stage > 0** (#93): a `VentingLevel` stage other than `FanOff` is applied by
    `POST /ro/activeProgram` with `Cooking.Common.Program.Hood.Venting` and the stage as
    option, plus `IntensiveLevel = 0` when that option is writable and its enumeration maps
    0 to `IntensiveStageOff`. Only for type `Hood` with an enumerated `VentingLevel` and a
    Venting program in the profile; a stage the enumeration does not list is refused before
    sending. Observed on one model only (Bosch DWK87FN60/03, reporter's patched build): a
    `/ro/values` write changed only the reported stage (reporter's statement, no unpatched
    log); the program start moved the motor (1→3: 15→46.9 W, no pause or beep, light
    unchanged; boost = `FanStage04`, 135.7 W; boost→2: 24.8 W).
  - **`FanOff`** (#93): the stage the enumeration names `FanOff` is sent as `DELETE
    /ro/activeProgram`, under the same conditions (type `Hood`,
    enumerated `VentingLevel`, Venting program in the profile). On the DWK87FN60/03, with the
    reporter's patched build, the `/ro/values` write of `FanOff` from stage 2 left the fan
    running (one run, no bridge log; 22 s later HA still showed stage 2, 19.4 W; the response
    to the write was not observed). The DELETE is untested on hardware.
  - Stage chosen while the hood is off (same model and build, one run): after `FanStage02` the
    hood was on stage 2 and the light came on (0 → 24.9 W).
  - Still `/ro/values` in our code: `IntensiveLevel` writes. Untested: timer resets, a
    running Automatic program, whether `IntensiveLevel = 0` was ever sent on hardware (that
    model lists only `IntensiveStageOff`), other models.
- **Light** (`generate_hood_light`): `Cooking.Common.Setting.Lighting` (+ `LightingBrightness`,
  `Cooking.Hood.Setting.ColorTemperaturePercent`).
- **Ambient light** (`generate_hood_ambient_light`): `BSH.Common.Setting.AmbientLight*`.

### Filter Reset Buttons
`Cooking.Common.Command.Hood.{CarbonFilterReset,GreaseFilterReset,RegenerativeCarbonFilterReset,RegenerativeCarbonFilterLifeTimeReset}`

**Start (hob):** `POST /ro/selectedProgram` ([`05-resilience.md`](05-resilience.md) FK-4 and §2).

---

## 5. Washer — `LaundryCare.{Common,Washer,Dryer}.*` (`laundry_care.py`)

### Sensors
`Common.Status.Laundry.Reload` (ENUM) · `Common.Option.ProcessPhase` (ENUM) ·
`Dryer.Option.ProcessPhase` (ENUM) · `Washer.Option.SpinSpeed` (ENUM) ·
`Common.Option.LoadRecommendation` (WEIGHT/g→kg) ·
`Washer.Status.IDos1FillLevel`/`IDos2FillLevel` (ENUM, disabled by default) ·
`Washer.Status.{Detergent,Softener}.All.Consumed` (VOLUME/mL) ·
`Washer.Status.ProcessingData.LaundryLoad` (WEIGHT/g→kg) ·
`Washer.Status.ProcessingData.PeakFinalSpinSpeed` (rpm)

### Binary Sensors (PROBLEM/diagnostic; on=`{Present,Confirmed}` off=`{Off}`)
`Dryer.Status.RefresherFillLevel` (on=`Poor`/off=`Filled`) · `Dryer.Event.CondensateContainerFull` ·
`Dryer.Event.LintFilterFull` · `Dryer.Event.Maintenance.Remind` · `Common.Event.FoamDetection` ·
`Common.Event.SupplyPower.SupplyVoltageTooLow` · `Common.Event.DoorLock.WaterLevelTooHigh` ·
`Common.Event.DoorNotLockable`/`DoorNotUnlockable` · `Common.Event.FatalErrorOccured` ·
`Washer.Event.DrumCleanReminder` · `Washer.Event.IDos1FillLevelPoor`/`IDos2FillLevelPoor` ·
`Washer.Event.IDosUnitDefect` · `Washer.Event.PumpError` · `Washer.Event.Spin.SpinAbort` ·
`Washer.Event.ReleaseRinseHoldPending` · `Washer.Event.IDos.IDosOpenTray`

### Select (Settings/Options)
- Common (config): `Setting.AutoPowerOff` · `Setting.BrightnessLevel` ·
  `Setting.DoorLightRing.{ActiveMode,BrightnessLevel}` · `Setting.EndSignalVolume` ·
  `Setting.KeySignalVolume` · `Setting.Sound.Volume` · `Setting.SupplyPower.PowerRating`
- Washer: `Option.SpinSpeed` ⭐ · `Option.Temperature` ⭐ · `Option.Stains` · `Option.MultipleSoak` ·
  `Option.RinsePlus` · `Option.WaterAndRinsePlus` · `Setting.IDos2Content` ·
  `Option.IDos1DosingLevel`/`IDos2DosingLevel`
- Common Options: `Option.VarioPerfect` · `Option.HygienicSteamIntensity`
- Dryer: `Option.{WrinkleGuard,DryingTarget,Refresher}` · `Setting.{CupboardDryFineAdjust,CupboardDryPlusFineAdjust,IronDryFineAdjust,SpinSpeedBeforeDrying}`

### Number
`Common.Setting.Brightness` (%) · `Common.Setting.DoorLightRing.Brightness` (%) ·
`Dryer.Option.SpinClass` (rpm) · `Washer.Setting.IDos1BaseLevel`/`IDos2BaseLevel` (ml)

### Switch
- Common: `Setting.DoorLightRing.Active` · `Setting.DrumLight.Active` · `Setting.EndSignal` ·
  `Setting.Sound.Mute` · `Setting.TimeLight.Active` · `Setting.WrinkleGuard` ·
  `Option.{SilentMode,SpeedPerfect,LowTemperatureHygiene}`
- Washer: `Option.IDos1Active`/`IDos2Active` (also the `.IDos1.Active`/`.IDos2.Active` variant) ·
  `Option.{IntensivePlus,LessIroning,SilentWash,SpeedPerfect,Soak,Prewash,RinseHold,RinsePlus1,RinsePlus3,WaterAndRinsePlus1,WaterPlus,Disinfectant,HygienicSteam}`
- Dryer: `Option.{Gentle,HalfLoad,Hygiene}`

### Light
`Common.Setting.DoorLightRing.Active` · `Common.Setting.DrumLight.Active`

**Delayed start:** by `BSH.Common.Option.FinishInRelative`, not `StartInRelative`
(`05-resilience.md` §2).

---

## 6. MQTT and discovery here

### 6.1 Topic Schema (dot notation → slash)

Since 0.15.0 the schema is mqtt-smarthome 2.0 (`<name>/<function>/<item…>`,
openccu-loom ADR 0083); the device segment is the appliance's haId:

```
Bridge:   <mqtt_topic>/connected                        # 0 LWT / 1 no appliance / 2 operational
State:    <mqtt_topic>/status/<haId>/<feature-path>     # {"val","ts","lc"}, e.g. …/BSH/Common/Setting/PowerState
Command:  <mqtt_topic>/set/<haId>/<feature-path>        # only for writable features; plain or {"val":…}
Avail.:   <mqtt_topic>/status/<haId>/online             # val true/false
Conn:     <mqtt_topic>/status/<haId>/connection_state   # val connecting/connected/reconnecting/offline/...
```

Before 0.15.0 it was `<mqtt_topic>/<device name>/<feature-path>/state` and
`…/set`, `…/availability` (online/offline) and `<mqtt_topic>/status` for the LWT.

`<feature-path>` = feature name with `.` → `/` (e.g. `BSH.Common.Status.OperationState`
→ `BSH/Common/Status/OperationState`), every segment topic-safe. Enum values are
published as their resolved member names (tokens); the localized labels live in the
discovery payload only.

### 6.2 What is published

Every feature of the profile that has reported a value has a state topic, and
every feature with `access` `readwrite` or `writeonly` takes a `set`.
`mapping.yaml` adds to discovery only (§1b); the ways to start a program are in
the code (FK-4).

### 6.3 Home Assistant discovery

One document per appliance under
`<HASS_BASE_TOPIC>/device/<node id>/config` describes all its entities. The
node id, `unique_id` and the device identifiers are made from the configured
name of the appliance; the topics have its `haId`. Each entity is available when
both `<name>/connected` and the appliance's `online` say so. The document is
published again when Home Assistant reports `online` on its status topic.

`internal/hass/testdata/` has the entities of a made-up appliance as recorded
for the tests.

Home Assistant validates a discovery config strictly and discards the **whole**
entity on a violation, so the payload is filtered against its platform before
publishing:

- `device_class` is platform-scoped: `enum` exists on `sensor` only (and needs
  `options`, which in turn need `enum`); `binary_sensor`/`switch`/`button` take
  their own fixed class lists; `select` takes none. A class that does not fit
  the platform is dropped rather than published.
- `unit_of_measurement` is `sensor`/`number` only, `state_class` is `sensor`
  only, and an enum sensor carries neither.
- A `button` requires `command_topic` and has no state: the command feature is
  executed by writing to it, so `payload_press` is the value to write (`true`),
  not HA's default `PRESS`.
- An enum state that does not resolve to a member of `options` (e.g. an
  active/selected program reported as a raw uid while idle) publishes `None` —
  HA's "no value" payload, which clears a select and unknowns a sensor. An
  empty payload would only be ignored, leaving the stale value in place.

### 6.4 Commands

1. The topic gives the feature, or one of the two program controls.
2. The value is converted: a label or member name to the number of the member, a
   number to the range and step the appliance reported, a text to a flag.
3. A program is started or stopped (FK-4); any other feature is written with
   `POST /ro/values` once it is writable (FK-5).
4. What cannot be done is logged with topic, payload and reason. The state
   changes only when the appliance reports it.
