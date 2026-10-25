# Genshin Impact daily routine: specification and framework gaps

[examples/genshin_daily.txt](../examples/genshin_daily.txt) is a natural-language
task specification for `aliceloop compile`, written in Chinese because the
target is the Chinese PC client and every observation is a Chinese UI label. It
is a draft: it has not been compiled, no recipe exists, and nothing in it has
been verified against the game. Its purpose is to state the whole routine at the
granularity the engine needs, so that what is missing is visible before anyone
pays for a planner call.

The routine: dismiss login popups, craft Condensed Resin at a crafting bench,
farm the artifact domain the game itself recommends for 桑多涅, spend all
Condensed Resin there, claim the remaining daily-commission rewards with 长效历练点,
then collect the four-commission bonus from Katheryne in Mondstadt.

## Why this granularity

The paid attempt on 2026-10-25 gave the planner a five-line objective
("craft if affordable, farm the right domain, search the web for the rest") and
let a cloud decider steer the character through Mondstadt one short step at a
time. It claimed the login reward and opened the inventory, then spent 4 planner
calls and 41 decision calls failing to walk from a waypoint to the crafting
bench. The engine had no notion of where the bench was, no way to tell that a
step had moved the character, and no stop condition other than the user.

The specification therefore separates three kinds of knowledge, matching the
layers in [design.md](design.md):

| Kind | Example from the spec | Compiles to | Cloud cost |
| --- | --- | --- | --- |
| Procedure | M → region 蒙德 → waypoint → 传送 → C → 桑多涅 → 圣遗物 → 推荐 → 来源 → 传送 | `stages` with `until` conditions; menu chains as `ui` legs over one `screen_text` ROI with the labels as `path` | once, at compile time; a decision only when no path label is visible |
| Locomotion | walk from the landing waypoint to the bench or to Katheryne | a `navigate` leg: `map_marker` localizer, `map_poi` target, `ground` steering | none: steering runs locally |
| Skills | scroll the interaction wheel until 合成 is highlighted; press + until the count reads k | guarded choices with `wait_until`, repeated by the dynamic loop | tactical ranking only when several buttons match |
| Reflexes | 点击领取今日空月祝福奖励 → click; captcha → stop | `reflex: true` choices | none |

Escalation to the slow planner is triggered by local, deterministic conditions
(section 11 of the spec), not by a model asked every frame whether it is stuck.

Markers inside the spec:

- `【待填写】` account-owner data: team, rotation, thresholds. The
  compiler asks for these when a user is present ([clarifier.md](clarifier.md))
  and must return `needs_user` otherwise.
- `【待实机确认】` UI labels, list orders and map assets written from memory;
  calibrate on a screenshot at the window size that will be used. The map and
  icon templates (player marker, crafting bench icon, adventurers' guild icon)
  are captured once from such a screenshot.
- `【缺口 Gn】` a step that needed an engine mechanism, listed below with what
  closes it.

## Resin accounting

Every 30 原粹树脂 spent during the day lets one 长效历练点 conversion claim a
commission reward ([BWIKI 委托](https://wiki.biligame.com/ys/委托) and
[萌娘百科](https://mzh.moegirl.org.cn/冒险家协会) record the 4.8 rule). The
owner confirmed that the 40 原粹树脂 spent crafting a Condensed Resin
([BWIKI 浓缩树脂](https://wiki.biligame.com/ys/浓缩树脂): 40 resin, one 晶核,
100 摩拉, five held at most) counts toward that total. Crafting first therefore
builds the conversion allowance that section 9 spends; the two sections do not
compete for resin. Condensed Resin used in the domain is an item and does not
count. The spec reads the available conversion count from the commission page
rather than computing it.

## Gaps

| ID | Spec step | What the spec supplies | What the engine has | What is missing | Kind |
| --- | --- | --- | --- | --- | --- |
| G1 | 3.6 walk to the bench; 10.2 walk to Katheryne | fixed teleport landing, acceptance text (合成 / 凯瑟琳 prompt), the map key | The navigation loop ([design.md §5.1](design.md)) supplies `map_marker`, `map_poi`, `ground` steering and displacement checks. Full-frame matching now searches coarse-to-fine and checks its context; small searches remain exhaustive | **Recognition latency and cancellation closed at `fdf44d2`:** saved-frame matching took 393 ms total; a 1 ms cancellation returned in 24 ms. After elevation was approved, current native 1600×900 map observations took 1.826 s initially and about 0.923/0.932 s subsequently, including OCR and capture; all three assets matched at 1.000. Repeatable zoom reset, other headings/backgrounds and live walking remain unverified | data and live verification |
| G2 | 3.6 reflexes: sprint, jump when blocked, glide | the rules | **Closed:** displacement between map fixes and the `motion` ROI both feed `is_stuck`; the synthesized `unstuck_jump` (or the recipe's `unstuck_*`) runs when a walk does not move the marker; sampled between the steps of a moving macro as well | a calibrated world motion ROI if the map fixes alone are too slow to notice a blocked walk | data |
| G3 | 3.3 zoom and pan the map until the bench icon matches; 4.1 scroll the interaction wheel to 合成; 7 hold the charged attack until its bar fills | region reset, template match as the stop condition, the highlighted option, the vertical charge bar | **Closed for the map:** the open macro resets the zoom, and `map_poi` works in map pixels relative to the POI, so no pan search or calibrated pixel is needed while the POI is on the reset view. `wheel` steps and conditional holds `mouse_down` → `wait_until` → `mouse_up` cover the interaction wheel and the charged attack ([design.md §5.3](design.md)) | a reset zoom at which both the landing waypoint and the target show; the highlight and charge-bar ROIs | data |
| G4 | 7 domain combat | the shape of the rotation, the cue-or-timeout rule from [playstyles.md](playstyles.md) | `reflex`, color/template/OCR ROIs, exact holds | **Stage 1 stopped on HUD recognition reliability:** existing active-character keycap templates pass the saved-frame scaling checks but all miss on the current night-world frame at threshold 0.93. HP visibly reads 19178/19178; local OCR returns 9178 or 178715 across two numeric crops. Stable HP and active-character recognition, skill readiness and the remaining combat cues are still required | perception reliability and live verification |
| G5 | 11 escalation | triggers, planner contract, per-stage cap, captcha always `needs_user`; the live test requires every failure to stop without a recovery request | Local triggers, `needs_user` anomalies and bounded planner recovery exist ([design.md §5.6](design.md)); `escalation.stop_only: true`, `run --no-recovery`, and the console's "Stop on escalation" option make every trigger stop the run while tactical decisions stay enabled | **Closed:** the staged live test runs with `--no-recovery`, so a timeout, a missing marker, or a UI leg without candidates ends the run with its reason and no planner request; `max_total` still means the planner cap when recovery is allowed | data |
| G6 | 4.4 craft count k; 8.4 continue while resin > 0; 9.5 convert while x < 4 | the arithmetic and the re-read rule | `min`/`max` conditions on current readings; repetition through guards | `k = min(a÷b, c÷d, 5−e)` has no expression form; a reading cannot be carried into the next stage. Mitigation: re-read on every loop, which the spec already requires | partial |

Not gaps: text-menu navigation (sections 5, 9, 10.3) through `screen_text` UI
legs, where every label on the screen is a candidate and the chain
角色 → 圣遗物 → 圣遗物推荐 → 来源 → 传送 is a `path` without any per-page ROI
([design.md §5.5](design.md)); scroll-until through a guarded choice that
repeats a one-notch `wheel` while the target text is absent; ordered `stages`
with observed `until`; popup handling through reflexes; resin counts through
`ocr_number` with `text_pattern`. Spending limits must be established before
paid requests: usage reporting and `--max-ticks` do not enforce a dollar cap.
The current configuration has no dollar-budget field; a platform spending
limit must be verified separately, rather than assumed from a configured key.

## Before any paid run

1. Fill every `【待填写】`.
2. Reuse existing screenshots for the player marker, alchemy and guild icons,
   four active-character templates, numeric ROIs and combat cues. Menus and
   anomaly text use full-screen `screen_text`; do not add per-page ROIs or
   collect a page-by-page calibration set. A resolution change must not require
   repeating this work. If an interface cannot meet that constraint, report it.
3. Verify G5's runtime policy before starting paid tactical decisions. Stop
   the test if recovery cannot be disabled independently; collecting more
   screenshots does not close this engine gap. G1–G4 remain unverified on the
   client, and G6's arithmetic and state limitations remain explicit.
4. Obtain approval for the exact compile command and expected cost, compile,
   then review the plan, observed stage completion, navigation/UI legs and
   escalation policy. Compilation is a model request, not an offline check.
5. Obtain separate approval for each live stage, with a verified spending cap
   and `--max-ticks`. A failed stage stops without an automatic retry. A
   "complete daily" run is the last step, not the first.

## Verification status

The engine mechanisms are covered by offline tests and the selftest: the map
walk scenario localizes a player marker by template on a synthetic map that
re-centers with a different pan on every opening and starts at the wrong zoom,
reads the view cone, finds a crafting-bench icon and a guild label as POIs,
jumps a rock it detects through missing displacement, and completes on the
prompts; a variant without a cone derives the heading from a forward probe.
The menu chain scenario taps 角色 → 圣遗物 → 圣遗物推荐 → 来源 → 传送 from
full-screen text with page headers that repeat the last label and a resin
purchase that is never tapped; further tests rank the same screens through a
stub OpenAI Decisions server and through the offline heuristic without a path,
and escalate a screen without candidates and a label that does nothing. A
fixture game scrolls the interaction wheel to 合成 and holds a charged attack
until a rendered charge bar fills. The recorded-tape approach of 2026-10-25 is
retired: no route is recorded and no page-by-page calibration session is run;
the on-device data is a few screenshots for templates and fixed ROIs. The
offline scenarios do not establish that G1–G6 work on this client.

### Second live-test preflight, 2026-10-26

Starting at `origin/main` commit `7c89966`, a CGO-free build, all four selftest
scenarios and the focused loop, navigation, recipe, Maa bridge, configuration
and CLI tests passed. Window inspection showed the Chinese client at
1920×1080 exclusive fullscreen, on the graphics-settings resolution menu;
this was a visual observation, with no game input sent. MaaFramework 5.14.3
and its OCR bundle were reported ready by `doctor`; native OCR on the current
frame was not exercised before the stop.

Preflight stopped at G5: `cmd/aliceloop/main.go` and
`internal/webui/server.go` both supply `loop.NewPlanner(config)` to a run;
`pkg/loop/factory.go` creates that planner when model credentials or a custom
endpoint are configured. `pkg/recipe/escalation.go` replaces zero limits with
defaults, while `pkg/loop/escalation.go` invokes the planner on ordinary
failures. There is no independent runtime stop-without-recovery policy in
the CLI, console configuration or recipe schema. No engine change was made.

This attempt made zero paid requests, cost $0 and sent zero game inputs.
Assets, compilation and live stages a–e were not started; no recipe or live
navigation/menu result is claimed. The local evidence is in
`.research/genshin-live/second/` (build, doctor, selftest, focused tests,
source audit and preflight report). At that stop, the local
`.research/genshin-compile/task.txt` still contained superseded navigation and
per-page ROI instructions that needed reconciliation before compilation.

### Resumed preflight and assets at `32e57dc`, 2026-10-26

A fresh CGO-free build and all four selftest scenarios passed. The stop-only
test passed with a configured planner for both the recipe policy and the run
override. G5's recovery policy is therefore available; every later live-stage
command must include `--no-recovery`.

The native controller captured the actual 1600×900 client. Maa returned text
and bounding boxes from one full-screen `screen_text` ROI over three world
frames. One M key press opened the map; two wheel macros sent 8 and 32 inward
notches at the map viewport center. Screenshots confirmed the map and the
zoom changes. These are asset-collection inputs, not a verified navigation or
menu stage. No teleport, walking, crafting, combat or reward input was sent.

The player, alchemy and guild templates were cut from one map screenshot.
Three input-free observations matched each at 1.000 at the same position;
Condensed Resin read 3 throughout, and Original Resin read 183/200, 184/200,
184/200. These are historical sample readings, never runtime constants. The
existing four active-character templates uniquely identified their saved HUD
samples at 1280×720, 1600×900 and 1920×1080: 12/12 checks passed through the
current engine's scaling path, without resizing the game window. This does
not establish portability to another aspect ratio, account or HUD layout.

The observations also exposed G1's runtime limit. Each full-map,
36-orientation observation took about 78 seconds. A saved-pixel diagnostic
using the same engine and a smaller four-orientation search requested
cancellation after 250 ms but returned after 8654 ms, with zero input calls.
`pkg/loop/perception.go` calls the synchronous functions in
`pkg/bridge/ocr/template.go` without passing its context; neither the rotation
loop nor its pixel search checks cancellation. Stop-only escalation controls
what happens after a trigger is detected; it does not interrupt this work.
The diagnostic establishes delayed cancellation, not a failed real walk.

Resolved after that report: `MatchTemplateRotated` and `MatchTemplate` now
run coarse-to-fine above a fixed comparison budget (a shrunken pass ranks
positions and orientations, the strongest few are rescored at full
resolution in a small window with their neighboring orientations), and the
perception loop passes its context so both searches stop between rows on
cancellation. A synthetic 1920×1080 frame with a 40-pixel marker at 36
orientations now resolves in well under a second in the offline test; the
measured figure on the live frames is still to be reported.

Asset work stopped at this finding. The helper exited gracefully, leaving
the game on the map. Craft-material, HP, commission and combat-signal
validation, repeatable zoom reset and other marker headings remain pending.
The local task book was reconciled with current navigation and whole-screen
text handling, retaining unverified items and recording the measured limits.
No engine implementation was changed and no paid compilation or live stage
was started. Total model cost remains $0. Evidence, templates, input journal
and saved-pixel diagnostics are in
`.research/genshin-live/resume-32e57dc/`.

### Matcher retest at `fdf44d2`, 2026-10-26

A fresh CGO-free build, all four selftest scenarios, the full-frame matcher,
cancellation and stop-only tests passed. Reusing the previous real map frame
and templates at 1600×900, the 36-orientation player search took 320.741 ms;
alchemy and guild icon searches took 37.932 ms and 34.392 ms, respectively.
All three returned the original positions with score 1.000, for 393.066 ms
total matching time. A separate 1 ms cancellation returned in 23.709 ms with
`context deadline exceeded`. These timings exclude image loading, OCR and
native capture. The existing active-character scaled-frame checks still pass
12/12. The previous four-orientation diagnostic now completes in 65 ms,
before its 250 ms deadline; the separate 1 ms check exercises cancellation.

The new native-map observation attempt did not connect: the tool process
reported ordinary privileges, Windows requested elevation once, and the
controller reported that administrator permission was declined. No game
input or model request was sent, and no new AliceLoop frame was captured.
The local helper exited gracefully without another elevation attempt.
Therefore current-window end-to-end perception time and the remaining stage-1
assets are pending authorization; the saved-frame benchmark is not a new
live capture. Total paid model cost remains $0.

Evidence and the updated local task book's backup/diff are in
`.research/genshin-live/resume-fdf44d2/`. No engine implementation was changed.

### Approved elevation and current native frames, 2026-10-26

The user requested one more elevation attempt. It was approved and the same
controller connection was retained for subsequent observations. The first
attempt stopped at tick 0 with `window has invalid dimensions`; Computer Use
reported that the game was minimized. No game input had been sent. Restoring
the existing window allowed stage-1 observation to proceed without another
UAC prompt. The failure remains in the event journal.

Three input-free native map observations at 1600×900 matched the player,
alchemy and guild assets at 1.000, with resin 192/200 and condensed resin 3
on all three. Event times from the connected/previous-action-complete event
to each tick give 1.826 s initially and 0.923/0.932 s subsequently. These are
complete observation timings, unlike the 393 ms saved-frame matcher total.
Map zoom, player position and heading had not been changed for these samples.

One ESC was sent to close the map; a subsequent native screenshot confirms
the world HUD. Input-free HUD samples then exposed two reliability failures:
all four existing keycap templates miss at 0.93 (the visible active slot 1
scores 0.829), and an HP crop returns `9178` although the screenshot reads
`19178/19178`. A tighter allowed HP crop returns `178715` on all three samples.
Saved-pixel checks of smaller keycap crops and a visible active-slot indicator
also fail to establish reliable recognition; those candidates were not adopted.
No threshold was lowered or replacement sample set collected to claim success.

Stage 1 stops at the perception boundary: the numeric OCR and active-character
template interfaces exist, but their current HUD readings cannot safely drive
combat. This is separate from the now-verified map latency and the resolved
Windows permission issue. Materials, commission and combat-signal assets remain
incomplete. No walking, crafting, combat, reward, paid compile or stage-3 run
was started. This retry sent one game key tap and no model requests; cumulative
paid model cost remains $0. Native screenshots, events, observation recipes and
the task-book update are retained in the same local evidence directory.
