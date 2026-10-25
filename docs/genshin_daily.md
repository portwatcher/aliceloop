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
| Procedure | M → region 蒙德 → waypoint → 传送 → C → 桑多涅 → 圣遗物 → 推荐 → 来源 → 传送 | `stages` with `until` conditions, ordered `tasks` | once, at compile time |
| Skills | scroll the interaction wheel until 合成 is highlighted; press + until the count reads k | guarded choices with `wait_until`, repeated by the dynamic loop | tactical ranking only when several buttons match |
| Reflexes | 点击领取今日空月祝福奖励 → click; captcha → stop | `reflex: true` choices | none |

Escalation to the slow planner is triggered by local, deterministic conditions
(section 11 of the spec), not by a model asked every frame whether it is stuck.

Markers inside the spec:

- `【待填写】` account-owner data: team, rotation, recorded tapes. The
  compiler asks for these when a user is present ([clarifier.md](clarifier.md))
  and must return `needs_user` otherwise.
- `【待实机确认】` UI labels and list orders written from memory; calibrate on a
  screenshot at the window size that will be used.
- `【缺口 Gn】` a step the engine cannot execute today, listed below.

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
| G1 | 3.6 walk to the bench; 10.2 walk to Katheryne | fixed teleport landing, fixed camera, acceptance text (合成 / 凯瑟琳 prompt) | **Implemented:** tapes (`aliceloop record` with frames and readings, or `run --trace`) compiled by `compile --tape` into stages with observed checkpoints and `reference` frames ([design.md §5.5](design.md)); a tape is reference material, never replayed blind | the two tapes themselves, recorded once at each waypoint, and the prompt and minimap ROIs their checkpoints read | data |
| G2 | 3.6 reflexes: sprint, jump when blocked, glide | the rules | **Implemented:** `motion` ROI, `navigation.motion_roi`, the `is_stuck` reading for reflex guards, sampled between the steps of a moving macro as well as per tick | a calibrated world ROI and threshold for this client, and the jump/strafe reflex choices | data |
| G3 | 3.3 zoom and pan the map until the bench icon matches; 4.1 scroll the interaction wheel to 合成; 7 hold the charged attack until its bar fills | region reset, template match as the stop condition, the highlighted option, the vertical charge bar | `template` ROI, `swipe`, guarded repeat. **Implemented:** `wheel` steps for map zoom, the interaction wheel and lists, kept in recorded tapes; conditional holds `mouse_down` → `wait_until` → `mouse_up` that release on timeout or interrupt ([design.md §5.3](design.md)) | a direction for the 2D pan search. Mitigation in the spec: reset to the region view at a fixed zoom (a fixed number of wheel notches) so the icon position becomes a calibrated pixel, which turns this into data; the highlight and charge-bar ROIs | partial |
| G4 | 7 domain combat | the shape of the rotation, the cue-or-timeout rule from [playstyles.md](playstyles.md) | `reflex`, color/template/OCR ROIs, exact holds | calibrated Genshin cues: active character, skill ready, challenge end. ZZZ flash reflexes do not transfer | data, on device |
| G5 | 11 escalation | triggers, planner contract, per-stage cap, captcha always `needs_user` | **Implemented:** `escalation` block with stage timeout, no-change repeats, unknown-screen timer, anomalies, per-stage and per-run caps; captcha prompts stop for the user; the planner sees the stage's tape reference frame ([design.md §5.6](design.md)) | the anomaly conditions for this client's captcha, network-error and login screens | data |
| G6 | 4.4 craft count k; 8.4 continue while resin > 0; 9.5 convert while x < 4 | the arithmetic and the re-read rule | `min`/`max` conditions on current readings; repetition through guards | `k = min(a÷b, c÷d, 5−e)` has no expression form; a reading cannot be carried into the next stage. Mitigation: re-read on every loop, which the spec already requires | partial |

Not gaps: text-menu navigation through `tap_text`, scroll-until through a
guarded choice that repeats a one-notch `wheel` while the target text is absent, ordered `stages`
with observed `until`, popup handling through reflexes, resin counts through
`ocr_number` with `text_pattern`, and the cost gate, which belongs at the
platform level (a dedicated prepaid API key) with the in-process budget as the
second line.

## Before any paid run

1. Fill every `【待填写】`; record the two walking tapes at their waypoints and
   compile them with `compile --tape`.
2. Calibrate every `【待实机确认】` label and ROI on screenshots at the fixed
   window size; the compiler must not invent them.
3. G1, G2 and G5 now exist in the engine; what they need from this game is
   data: two tapes, a world motion ROI, and the anomaly conditions. G3, G4 and
   G6 are absorbed by data and re-reads.
4. Compile offline, read the recipe, run it with `--max-ticks` and no planner
   configured against the text-menu sections (5, 9) first.
5. Then one stage with a hard budget, then the next. A "complete daily" run is
   the last step, not the first.

## Verification status

The engine mechanisms are covered by offline tests: tape validation and round
trips, key-frame selection, tape-to-recipe expansion through a stub planner,
reference frames reaching the recovery request, motion scoring, stuck detection
driving an `is_stuck` reflex during a hold, and each escalation trigger with a
stub planner, and a fixture game in which a guarded `wheel` choice scrolls the
interaction wheel to 合成 and a `mouse_down` → `wait_until` → `mouse_up` macro
holds LMB until a rendered charge bar fills, releasing it when the bar never
does. The Raw Input recorder was smoke-tested on Windows with injected
keystrokes; its wheel path is covered by unit tests only. A Genshin preflight
on 2026-10-25 captured 68 client frames at 1600×900, including human navigation,
the crafting screen and Katheryne's dialogue, but received no events while the
elevated game had focus. Only input after switching back to chat was recorded;
that tape is invalid for compilation. Recording now shares the approved elevated
controller, filters input outside the target, and drains final releases on stop.
Offline pipe fixtures cover concurrent capture, keys/buttons/motion/wheel,
stop-key completion, cancellation, disconnect and overflow. The corrected
recorder still needs a foreground game check before G1's route tapes can be
supplied. G1–G6 remain unverified on this client. No Genshin recipe has been
compiled and no automated Genshin input or paid model call has been made in
this test session.
