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
| G1 | 3.6 walk to the bench; 10.2 walk to Katheryne | fixed teleport landing, acceptance text (合成 / 凯瑟琳 prompt), the map key | **Closed by the navigation loop** ([design.md §5.1](design.md)): `map_marker` opens the map with a declared macro (M, then a fixed number of wheel notches to reset the zoom) and observed completion, template-matches the player marker and reads its view cone; `map_poi` finds the bench icon or the guild icon on the same frame; `ground` steering turns with mouse yaw, walks, and jumps when the map shows no displacement; the stage ends on the prompt. Exercised offline by the selftest's map walk | the player-marker and icon templates and the map-title cue, captured from one screenshot each, and the cone color | data |
| G2 | 3.6 reflexes: sprint, jump when blocked, glide | the rules | **Closed:** displacement between map fixes and the `motion` ROI both feed `is_stuck`; the synthesized `unstuck_jump` (or the recipe's `unstuck_*`) runs when a walk does not move the marker; sampled between the steps of a moving macro as well | a calibrated world motion ROI if the map fixes alone are too slow to notice a blocked walk | data |
| G3 | 3.3 zoom and pan the map until the bench icon matches; 4.1 scroll the interaction wheel to 合成; 7 hold the charged attack until its bar fills | region reset, template match as the stop condition, the highlighted option, the vertical charge bar | **Closed for the map:** the open macro resets the zoom, and `map_poi` works in map pixels relative to the POI, so no pan search or calibrated pixel is needed while the POI is on the reset view. `wheel` steps and conditional holds `mouse_down` → `wait_until` → `mouse_up` cover the interaction wheel and the charged attack ([design.md §5.3](design.md)) | a reset zoom at which both the landing waypoint and the target show; the highlight and charge-bar ROIs | data |
| G4 | 7 domain combat | the shape of the rotation, the cue-or-timeout rule from [playstyles.md](playstyles.md) | `reflex`, color/template/OCR ROIs, exact holds | calibrated Genshin cues: active character, skill ready, challenge end. ZZZ flash reflexes do not transfer | data, on device |
| G5 | 11 escalation | triggers, planner contract, per-stage cap, captcha always `needs_user`; the live test requires every failure to stop without a recovery request | Local triggers, `needs_user` anomalies and bounded planner recovery exist ([design.md §5.6](design.md)); an engine constructed with no planner stops on a trigger | **Runtime policy missing:** CLI and console cannot independently disable recovery while keeping paid tactical decisions. Both construct a planner from the same model configuration; `max_total: 0` means the default three requests, not zero. Anomaly labels can use `screen_text`, but cannot replace this policy for timeouts, missing markers or UI failures | partial, engine blocker |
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
source audit and preflight report). Existing `.research/genshin-compile/task.txt`
still contains superseded navigation and per-page ROI instructions; it must
be reconciled with the current task constraints before any compilation.
