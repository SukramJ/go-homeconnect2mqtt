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

## State (2026-12-16, evening)

- **PR #94** (`fix/hood-venting-program`) is open and ready for the owner to
  merge. CI is green on `7e7177c` (lint, build, tlspsk, CodeQL, tests on
  ubuntu/windows/macos).
- **Commits:**
  - `6019a11`: port of the reporter patch, plus gaps 1–3.
  - `7e7177c`: review fixes. Stage ≤ 0 is checked before the enumeration
    lookup, so a hood without a 0 entry still writes stage 0 via
    /ro/values. Tests for the fallbacks (no Venting program, non-hood type,
    stage 0 not listed) and for a read-only IntensiveLevel; an unlisted
    stage sends nothing.
- **Gaps 1–3 closed:**
  - A refusal (session error or response code) returns an error; shadow
    values are set only on success; bite-proven.
  - SPDX header on the test file.
  - docs/04 "Hood — dynamic" and docs/05 FK-4 item 5, written from the
    fact note below. Fable read them back; four wording fixes were applied.
- **Changelog:** entry under `[Unreleased]` crediting @Benniphx.
- **Review** (Opus): no high/medium findings, so no Fable confirmation was
  needed. Deferred, and listed in the PR body under "Deferred from the
  review":
  - #1 An unlisted stage gives HTTP 500 instead of 400. Fixing it needs an
    invalid-value sentinel in `mapDispatchError` (`internal/web/routes.go`),
    which is a web API change (docs/08). Separate follow-up.
  - #5 The IntensiveLevel reset assumes `IntensiveStageOff` is at key 0
    (patch behaviour; the alternative is untested on hardware).
  - Not in the PR body: `valueShadow` has no production reader
    (pre-existing).
- **Side finding:** the "Dependabot auto-merge" workflow ends in
  `startup_failure` on every PR, including Dependabot's own. Separate issue,
  not filed yet.
- **Environment:** `make check` finds `gofumpt` only with
  `$(go env GOPATH)/bin` on PATH. The macOS CI runner can sit in the queue
  until it is cancelled; rerun with `gh run rerun <id> --failed`.

## Next step

Gaps 4–5 wait for the reporter's answer to comment 7778713980:

- Gap 4: should FanOff go via `DELETE /ro/activeProgram`?
- Gap 5: should the `Writable()` check be bypassed for a stage chosen while
  the hood is off?

Implement them in PR #94 if it is still open, otherwise on a new branch.
Any new reference statement needs a Fable fact note first (CLAUDE.md model
table). Gap 6 (the hard-coded Type "Hood" gate) is named in the PR body.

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

## Update 2026-12-17 — reporter answer, gaps 4–5

- Reporter answer (#93, 2026-12-16T20:53Z, patched build a4338a9, one run each
  via HA, no log): O1 `FanOff` from stage 2 → fan kept running, HA still
  stage 2 after 22 s, 19.4 W. O2 `FanStage02` with hood off → starts on
  stage 2, light on, 0 → 24.9 W.
- **Gap 4 implemented:** the VentingLevel stage the enumeration names
  `FanOff` (any key) → `StopActiveProgram` (DELETE /ro/activeProgram), same
  gate as stage > 0 (type Hood, enumerated VentingLevel, Venting program).
  Success sets the VentingLevel shadow to the FanOff key; refusal returns the
  error, no shadow, no /ro/values fallback. Tests inverted/added, bite-proven
  (branch removed → FanOff tests red, incl. FanOff at key 9 starting the
  program with stage 9).
- **Gap 5:** no code change (O2 passed the `Writable()` gate); docs/04 states O2.
- Fable fact note 2026-12-17: the DELETE is untested on hardware; allowed
  wording in all four texts: "`FanOff` is sent as `DELETE /ro/activeProgram`
  (FK-4 item 4, #386); on a DWK87FN60/03 the `/ro/values` write left the fan
  running (reporter, #93); the DELETE is untested on hardware." Forbidden:
  "DELETE stops the fan", "value write refused/500", other models.
- `SendRaw` turns a response code into `*CodeResponseError`
  (`internal/homeconnect/session.go:493`), so `dispatch.go` discarding the
  message loses no refusal.
- **Next:** Fable recommends asking the reporter to test the branch build
  before the release: FanOff from stage 2 and from boost, then a stage again,
  plus the log line.
- 2026-12-17: asked the reporter to check the branch build (issue comment
  7797002162): FanOff from stage 2 and from boost, then stage 2 again; log
  only on failure. PR #94 body updated (FanOff path, gap 5, open DELETE
  check). Release waits for that answer.
