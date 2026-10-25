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

- `【待填写】` account-owner data: team, rotation, recorded routes. The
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
| G1 | 3.6 walk to the bench; 10.2 walk to Katheryne | fixed teleport landing, fixed camera, acceptance text (合成 / 凯瑟琳 prompt) | `key_hold`, `mouse_move_rel`, `wait_until`; differential-coordinate navigation ([design.md §5.1](design.md)) | Genshin has no on-screen coordinates, so the spatial blackboard never gets a position. Needed: a record command that captures inputs with timings from a reset point, and a replay primitive that aborts on reflexes and accepts only on the terminal prompt | framework |
| G2 | 3.6 reflexes: sprint, jump when blocked, glide | the rules | stuck detection in `pkg/blackboard` from OCR displacement | a displacement signal without coordinates (frame difference inside a motion ROI, or minimap motion) to drive `unstuck_*` reflexes | framework |
| G3 | 3.3 pan the map until the bench icon matches | region reset, template match as the stop condition | `template` ROI, `swipe`, guarded repeat | a direction for the 2D search. Mitigation in the spec: reset to the region view at a fixed zoom so the icon position becomes a calibrated pixel, which turns this into data | partial |
| G4 | 7 domain combat | the shape of the rotation, the cue-or-timeout rule from [playstyles.md](playstyles.md) | `reflex`, color/template/OCR ROIs, exact holds | calibrated Genshin cues: active character, skill ready, challenge end. ZZZ flash reflexes do not transfer | data, on device |
| G5 | 11 escalation | triggers, planner contract, per-stage cap, captcha always `needs_user` | `Planner.Recover` wired at [engine.go:360](../pkg/loop/engine.go#L360), fired only by repeated obstacle recovery, with a global recovery limit | stage timeout, no-change-after-N-executions, unknown-screen timer, anomaly ROI → `Recover`; a per-stage escalation cap; patch-or-`needs_user` as the only accepted answers | framework |
| G6 | 4.4 craft count k; 8.4 continue while resin > 0; 9.5 convert while x < 4 | the arithmetic and the re-read rule | `min`/`max` conditions on current readings; repetition through guards | `k = min(a÷b, c÷d, 5−e)` has no expression form; a reading cannot be carried into the next stage. Mitigation: re-read on every loop, which the spec already requires | partial |

Not gaps: text-menu navigation through `tap_text`, scroll-until through a
guarded choice that repeats while the target text is absent, ordered `stages`
with observed `until`, popup handling through reflexes, resin counts through
`ocr_number` with `text_pattern`, and the cost gate, which belongs at the
platform level (a dedicated prepaid API key) with the in-process budget as the
second line.

## Before any paid run

1. Fill every `【待填写】`; record the two walking routes once G1 exists.
2. Calibrate every `【待实机确认】` label and ROI on screenshots at the fixed
   window size; the compiler must not invent them.
3. Close G1, G2 and G5 in the engine. G3, G4 and G6 can be absorbed by data and
   re-reads.
4. Compile offline, read the recipe, run it with `--max-ticks` and no planner
   configured against the text-menu sections (5, 9) first.
5. Then one stage with a hard budget, then the next. A "complete daily" run is
   the last step, not the first.

## Verification status

None. This is an instruction-only change: paths and references were checked;
no recipe was compiled, no game action was taken, no model was called.
