# Issue #93 — hood fan stage through the Venting program (hand-over)

- Date: 2026-12-16
- Issue: https://github.com/SukramJ/go-homeconnect2mqtt/issues/93
- Reporter patch: Benniphx/go-homeconnect2mqtt commit `a4338a9f0209e8946fe84e5d49227867f600c218`
  (on top of `c7abd65`; touches `internal/homeconnect/appliance.go` `WriteValue`
  and adds `internal/homeconnect/hood_venting_test.go`)
- Owner decision: we implement it here on that basis; no PR from the reporter;
  credit him in `changelog.md`.

## Problem

On a Bosch DWK87FN60/03, `POST /ro/values [{VentingLevel uid, n}]` is accepted
and reported back, but the motor keeps its speed. Starting
`Cooking.Common.Program.Hood.Venting` via `POST /ro/activeProgram` with
`options: [{VentingLevel, n}]` changes the motor speed.

## Reporter's evidence (comment of 2026-12-16, Codex-written summary, Shelly plug)

| Action | Result | Power |
|---|---|---|
| Power on (PowerState) | starts at 2 (app default), goes to 1, HA shows 1 | 15.7 W |
| 1 → 3 | no pause or beep, light unchanged | 15 → 46.9 W |
| 2 → boost | HA shows 4 | 135.7 W |
| boost → 2 | HA shows 2 | 24.8 W |
| Power off (PowerState) | fan and light off | 2.1 W |

- Boost = `FanStage04` in the `VentingLevel` enum; `IntensiveLevel` lists only
  `IntensiveStageOff` (0) on this hood.
- No Automatic program in use. There is no unpatched run with a log.

## Gaps in the reporter patch (to fix in the slice)

1. `resp.Code` from `StartProgram` is ignored, so a refusal goes unnoticed.
   Return an error, and keep the shadow-value behaviour consistent.
2. Missing SPDX header in `hood_venting_test.go`.
3. `docs/04-device-mapping.md` (Hood — dynamic) and `docs/05-resilience.md` FK-4
   do not describe the new path. Reference text needs a Fable fact note
   (CLAUDE.md model table); the reporter's observation is the source, not
   third-party code.
4. Stage 0 / `FanOff` still goes through `/ro/values`; FK-4 (#386) says hood
   off = `DELETE /ro/activeProgram`. Untested on hardware: wait for the
   reporter's answer before changing it.
5. `e.Writable()` runs before the program path, so choosing a stage while the
   hood is off may be refused. Untested: wait for the reporter.
6. The gate is a hard-coded `Info().Type == "Hood"` plus the enum names
   `FanOff` / `IntensiveStageOff`. Acceptable, but name it in review.

## Open questions to the reporter (posted 2026-12-16, comment 7778713980)

1. `VentingLevel` set to `FanOff` while the hood is running: what happens?
2. Stage 2 chosen while the hood is off: does it start, do nothing, or error?

## State (2026-12-16)

Branch `fix/hood-venting-program`: reporter patch ported, gaps 1–3 closed
(refusal via response code → error, shadow only on success, bite-proven;
SPDX header; docs/04 + docs/05 FK-4 item 5 from the fact note below, read
back by Fable, four wording fixes applied), changelog entry under
`[Unreleased]` crediting @Benniphx. `make check`, `make build` and
`make version-check` are green. Committed locally, not yet pushed.

## Next step

Push + PR after the owner's go. Opus code review, plus a bounded Fable read on
top (CLAUDE.md review row). Gaps 4–5 once the reporter answers comment
7778713980: FanOff → DELETE /ro/activeProgram? Bypass `Writable()` for a
stage chosen while off? Same PR if it is still open. Gap 6: name it in the
review.

## Fable fact note (2026-12-16, for docs/04, docs/05 FK-4, changelog, doc comment)

- Observed, DWK87FN60/03 only, reporter's patched build a4338a9: 1→3 15→46.9 W,
  no pause/beep, light unchanged; 2→boost 135.7 W, boost = `FanStage04`;
  boost→2 24.8 W. "/ro/values changes only the reported stage" is the
  reporter's statement; there is no unpatched run or log. Rows A/E were
  PowerState on/off, so they say nothing about the new path.
- FK-4 item 4 (#386, fan off = DELETE) stands unchanged. Our code still sends
  0/FanOff via /ro/values, and the docs must not claim otherwise (gap 4).
- Doc comment: do not generalise beyond the one model; drop "manual".
- Untested: FanOff while running; a stage chosen while the hood is off
  (`Writable()` gate before the path, gap 5); timer resets; IntensiveLevel
  writes (still /ro/values); a running Automatic program; other models;
  whether IntensiveLevel=0 was ever sent on hardware.
- Confirmed in code: the intensive reset only happens when it is writable and
  maps 0 to IntensiveStageOff; an unlisted stage is refused before sending; a
  refusal returns an error and sets no shadow. No high or medium defects.
