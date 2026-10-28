# Genshin Impact daily routine: specification and framework gaps

[examples/genshin_daily.txt](../examples/genshin_daily.txt) is a natural-language
task specification for `aliceloop compile`, written in Chinese because the
target is the Chinese PC client and every observation is a Chinese UI label. It
remains a draft of the full routine. Partial stage recipes have now verified
menu navigation, individual crafts and the commission claim from 0/4 to 4/4;
the complete daily routine has not passed. Its purpose is to state the whole
routine at the granularity the engine needs and separate implemented
mechanisms from live evidence. The dated verification records below describe
what each attempt established.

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
| Procedure | M → region 蒙德 → waypoint → 传送 → C → 桑多涅 → 圣遗物 → 推荐 → 来源 → 传送 | `stages` with `until` conditions; menu chains as `ui` legs over one `screen_text` ROI with the labels as `path` | once, at compile time; explicit paths wait locally when absent, while goals without a path may use ranking |
| Locomotion | walk from the landing waypoint to the bench or to Katheryne | a `navigate` leg: `map_marker` localizer, `map_poi` target, `ground` steering | none: steering runs locally |
| Skills | observe the interaction focus before activating 合成; set and re-read a single-item quantity | `ui.focus`, text-anchored controls and guarded choices with `wait_until` | local execution for a unique observed control |
| Reflexes | 点击领取今日空月祝福奖励 → click; captcha → stop | `reflex: true` choices | none |

Local, deterministic escalation conditions (section 11 of the spec) stop this
routine with `stop_only` and `--no-recovery`. They do not call the slow planner;
paid recovery remains a separate, explicitly enabled framework capability.

Markers inside the spec:

- `【待填写】` account-owner data: team, rotation, thresholds. The
  compiler asks for these when a user is present ([clarifier.md](clarifier.md))
  and otherwise assumes them and lists each in the compile assumptions.
- `【待实机确认】` UI labels, list orders and map assets written from memory;
  calibrate on a screenshot at the window size that will be used. The map and
  icon templates (player marker, crafting bench icon, adventurers' guild icon)
  are captured once from such a screenshot.
- `【缺口 Gn】` a step that needed an engine mechanism, listed below with what
  closes it.

## Resin accounting

The owner supplied the rule that every 30 原粹树脂 spent during the day lets
one 长效历练点 conversion claim a commission reward, including original resin
actually spent crafting Condensed Resin. Runtime accounting must use the
selected recipe's current displayed requirements at quantity one, then verify
the actual deductions. A historical item price is neither an affordability
guard nor evidence of today's allowance. The requested inventory target is
five; this is the user's stopping point, not a claim about the current game's
capacity limit.

Crafting first builds the conversion allowance that section 9 spends. Condensed
Resin used in the domain is an item and, under the supplied rule, does not add
original-resin consumption. The commission page must still be read after
crafting to establish its actual daily count, spent-resin total and long-term
point balance; neither a computed allowance nor the weekly 已完成 label proves
that a reward has been claimed.

## Gaps

| ID | Spec step | What the spec supplies | What the engine has | What is missing | Kind |
| --- | --- | --- | --- | --- | --- |
| G1 | 3.3–3.4 walk to the bench; 10.2 walk to Katheryne | acceptance text (合成 / 凯瑟琳 prompt), the map key and icon assets | The navigation loop supplies map localization, current text/HUD targets, ground steering and displacement checks | Combined map and exact current NPC-text navigation reached the actual bench interaction. Focused activation and the observed introduction reached the material panel. Domain-door arrival and the post-claim teleport to Mondstadt have passed; actual Katheryne arrival remains unverified | live verification |
| G2 | 3.3 feedback-driven movement and unsticking | current target feedback | **Closed:** displacement between map fixes and the `motion` ROI both feed `is_stuck`; the synthesized `unstuck_jump` (or the recipe's `unstuck_*`) runs when a walk does not move the marker; sampled between the steps of a moving macro as well | a calibrated world motion ROI if the map fixes alone are too slow to notice a blocked walk | data |
| G3 | 3.2 bounded map zoom and localization; 4.1 scroll the interaction wheel to 合成; 7 hold the charged attack until its bar fills | region reset, template match as the stop condition, the highlighted option, the vertical charge bar | Map reset and fresh key-hint/row focus are implemented; the actual crafting row was selected and activated. `wheel` and native conditional holds exist ([design.md §5.3](design.md)); the retained console adapter, which supported finite holds only and could not observe while a button remained down, was removed on 2026-10-28 | Charge completion remains unverified. The pipeline bundle holds the charged attack for a fixed 4.2 s, and frames inside a macro are not saved, so no screenshot proves a full charge | transport and data |
| G4 | 7 domain combat | the shape of the rotation, the cue-or-timeout rule from [playstyles.md](playstyles.md) | `reflex`, color/template/OCR ROIs, bounded input batches, generic color coverage, relative slot ranking and unique HSV components | Four slots and 3E shield/cooldown have observations. The first real IV challenge stopped early on low health and later failed; on the recipe path the complete rotation, victory and rewards remain unverified (the pipeline bundle won IV and claimed its rewards on 2026-10-28, below). Health coverage is approximate; burst availability and charge completion remain unresolved | perception reliability and live verification |
| G5 | 11 escalation | triggers, planner contract, per-stage cap, captcha always `needs_user`; the live test requires every failure to stop without a recovery request | Local triggers, `needs_user` anomalies and bounded planner recovery exist ([design.md §5.6](design.md)); `escalation.stop_only: true`, `run --no-recovery`, and the console's "Stop on escalation" option make every trigger stop the run while tactical decisions stay enabled | **Closed:** the staged live test runs with `--no-recovery`, so a timeout, a missing marker, or a UI leg without candidates ends the run with its reason and no planner request; `max_total` still means the planner cap when recovery is allowed | data |
| G6 | 4.4–4.7 craft and reconcile each item; 8.4 continue while resin > 0; 9.4 claim while eligible and x < 4 | the current-cost and re-read rules | Strict current numeric comparisons, bounded observed stage-group repetition, persisted stage snapshots and exact before/after deltas with captured cost and quantity operands | Both actual single-item crafts have exact reconciliation against their original baselines. A fresh run positively skipped crafting at inventory five. The first commission attempt selected a row and correctly stopped without a claim. A later single rightmost-gift activation produced a reward receipt and fresh 0/4→4/4 evidence; the observed footer close and city teleport also passed. A fresh world-start rerun positively skipped the already-claimed group at 4/4. Domain rewards, Katheryne rewards, continuous crafting from inventory three and the full rerun remain unverified on the recipe path (the pipeline bundle claimed domain rewards on 2026-10-28, below) | live verification |

Not gaps: text-menu navigation (sections 5, 9, 10.3) through `screen_text` UI
legs, where every label on the screen is a candidate and the chain
角色 → 圣遗物 → 圣遗物推荐 → 来源 → 传送 is a `path` without any per-page ROI
([design.md §5.5](design.md)); scroll-until through a guarded choice that
repeats a one-notch `wheel` while the target text is absent; ordered `stages`
with observed `until`; popup handling through reflexes; resin counts through
`ocr_number` with `text_pattern`. Spending limits must be established before
paid requests: usage reporting and `--max-ticks` do not enforce a dollar cap.
The persistent request guard added at `a376878` is enabled with
`--budget-usd`; it reserves a conservative upper bound before sending each
supported paid request and shares one durable ledger across processes.
Timeouts, cancellations and responses without valid usage retain the reserve.
The overnight run uses one ledger and `--budget-usd 18`, below the user's
absolute $20 limit. Omitting the budget does not enable this guard.

## Before any paid run

1. Fill every `【待填写】`.
2. Reuse existing screenshots for the player marker, alchemy and guild icons,
   character recognition, numeric ROIs and combat cues. Prefer verified
   relative slot and color-bar signals over unreliable character templates or
   numeric HP OCR. Menus and
   anomaly text use full-screen `screen_text`; do not add per-page ROIs or
   collect a page-by-page calibration set. A resolution change must not require
   repeating this work. If an interface cannot meet that constraint, report it.
3. Verify G5's runtime policy before starting paid tactical decisions. Stop
   the test if recovery cannot be disabled independently. The gap table
   distinguishes each implemented mechanism from its partial live evidence;
   neither a passing fixture nor one completed subtask closes the whole routine.
4. Establish the user's authorization, budget and retry policy before compile,
   then review the plan, observed stage completion, navigation/UI legs and
   escalation policy. Compilation is a model request, not an offline check.
5. Run each authorized stage with the verified spending cap, `--no-recovery`
   and `--max-ticks`, keeping evidence of the result. For the 2026-10-26
   overnight continuation, the user explicitly preauthorized stage retries
   without questions, with at most five repair retries before moving to an
   independent stage. Each failed run stops before diagnosis and repair. A
   complete daily run, including correct already-completed skips, is the last
   step, not the first.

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

### Unattended continuation through 03:09 JST, 2026-10-26

The user explicitly authorized unattended development and bounded live
retries, with a $20 absolute paid-API ceiling and all further paid work to
stop at $18. Before the first paid request, `a376878` added a persistent
pre-request spending guard and reached remote `main` with successful CI
`40216785103`. The same ledger is used by compilation and tactical decisions;
live runs use `--no-recovery`, with decision images disabled.

The already elevated controller was retained. A generic console adapter
allows a newly built engine to use that connection and its native captures
without restarting it or requesting another UAC prompt. `f5d6536` integrated
this adapter, local OCR, color coverage and relative slot ranking, plus
evidence output; CI `40217906754` passed. Three input-free native world
observations read active slot 1 and HP coverage 0.9555. The saved-frame
perception audit passed 39 positive and 54 menu/map negative cases. This does
not establish complete combat recognition or performance with a different
party or HUD layout.

The menu prefix passed on the client: C → 桑多涅 → 圣遗物 → 替换
(opening the inventory only) → 圣遗物推荐. Four observed sub-stages finished
in eight ticks; no artifact was equipped or changed. Two earlier launches
stopped at the foreground-window guard before their first C input. The
successful screenshots and events are in
`.research/genshin-live/overnight/stage-a-prefix-live-03/`.

The next source-menu attempt failed. Tapping a set title, percentage and
item count did not activate the adjacent icon; five taps remained on the
recommendation page. The old repeat check compared the selected label and
exact OCR output, so alternating labels and OCR noise bypassed the intended
three-action limit. A separate survey run also spent ten ticks waiting
because its broad ordinary wait guard competed with productive guards in
Decisions. After correcting that recipe's guard exclusivity, the survey
closed the menus and opened the map in six ticks. Native readings were
Original Resin 199/200, Condensed Resin 3, and player/bench icon scores 1.000.
These are captured readings, never constants for future decisions. The
three crafting-material rows were not yet observed.

`6ff15be` clarified compiler/schema contracts and Unicode UI limits;
`74a808a` retained remote input failure diagnostics in evidence. Their CI
`40218582425` passed. `ed7fdc7` adds same-frame multi-match map icon selection;
`7df2f63` adds text-associated square controls and stable menu progress
checks across labels and ordinary wait macros. Saved OCR fixtures reproduce
both stalled menus and successful transitions: three unchanged executions
stop, while true transitions and reliable numeric progress reset the count.
The selector requires observed borders and unambiguous text relations,
rejects controls containing avoided text, and calls no model. Offline tests
do not establish that the new selector has succeeded on the live menu.

The first navigation-to-bench run ended after five ticks. Two accepted map
fixes put the bench about 66/67 map pixels away, but the guardless navigation
leg was incorrectly classified as an unknown screen after ten seconds.
It did not reach the interaction prompt. This run also used a binary built
from the older primary checkout, so remote wheel and camera subdivisions
incurred extra capture latency. `a98a649` moves bounded input sequences of
at most one second into the retained controller; longer sequences preserve
local subdivision. Bounded delegation has no intermediate visual checks,
and cancellation stops and joins the owned run. The navigation known-screen
failure still requires an engine fix and a new live test.

At the 03:09:41 JST cutoff, `ed7fdc7`, `7df2f63` and `a98a649` were on
remote `main`, with CI `40219841893` awaiting its final result. A full
selector-based menu recipe had compiled successfully but its new live
result was not yet recorded. The ledger held 24 settled requests (9 Responses
compile/patch requests and 15 Decisions), $1.751234 charged conservatively,
and no pending/unknown reservations. No resin had been spent. Crafting,
domain combat, daily rewards and the final complete-recipe rerun were still
unverified. The continuously updated source of later results is
`.research/genshin-live/overnight-report.md`; this dated section must not be
read as a claim that later stages succeeded.

### Recommendation/source/teleport stage passed at 03:10 JST

The new selector recipe completed all eight sub-stages in 19 ticks with
`--no-recovery --max-ticks 24 --budget-usd 18`. The generic detector found
118 closed controls, selected the left-hand square on the first complete
four-piece-set row, and opened a panel whose captured text included
影中沉凝的幻灭, 圣遗物套装, 来源 and 祝圣秘境：花筵. The run then
teleported and observed the world HUD outside the domain. It did not enter a
challenge, spend resin or change equipment. Evidence is under
`.research/genshin-live/overnight/stage-a-selector-live-01/`:
`000017-ui_control.png`, `000019-log.png`, `000032-finished.png` and
`events.jsonl`.

The same run exposed a separate engine defect. During a transition after
the source click, one frame contained only the UID label. No declared
`ui.path` label matched, so the old fallback clicked that unrelated label
once. There was no resource change, but successful teleportation does not
justify the extra click. Explicit-path stages need to wait locally for fresh
observations when no path label is present, without tapping arbitrary text
or making a paid ranking request, and retain the three-unchanged-observation
stop bound. That correction and a repeat test were still pending at this
record. The first navigation-to-bench failure above remains unresolved on
the client; crafting, domain combat, rewards and the complete daily rerun
are not established by stage a passing.

### Further live evidence through 04:03 JST, 2026-10-26

The recommendation chain passed again in 18 ticks under the corrected
explicit-path behavior. Its source transition emitted `ui_wait:path` and
did not tap the UID. The map panel identified 山风的荆冕 and
祝圣秘境：花筵 IV; the final frame showed the character outside its door.
This was transport, not a completed challenge. Evidence:
`.research/genshin-live/overnight/stage-d-transit-live-01/`.

The HUD-only run switched slots 4, 3, 2 and 1, observing each current slot
and health-bar coverage. It ended with slot 1 in the world, without skills
or attacks. Evidence: `overnight/hud-slots-live-01/` under the same root.

Transparent player and bench assets passed 33 saved-frame checks across
three sizes, including twelve non-map negative cases. In the live
displacement-heading navigation run, fresh map fixes reduced the target
distance 53 → 48 → 43 → 35 pixels. The next target match failed where the
player glyph covered part of the bench icon. `stop_only` stopped after six
ticks, without interaction or crafting. Both successful map fixes and the
failed map frame were retained in `overnight/stage-b-nav-displacement-live-01/`;
`000013-map_fix_error.png` is the exact failed capture. This reached the
stage's retry limit for the current pass, so work moved to independent
domain and commission prerequisites while the occlusion issue was diagnosed.

A fresh commission inspection completed in ten ticks and returned to the
world. The current page showed daily rewards 0/4, resin spent 0/120 and
long-term encounter points 726.9. It did not show claimable rewards, and
none were clicked. The weekly label 已完成 is not daily completion.
Evidence: `overnight/stage-e-eligibility-live-01/000011-log.png`.
An initial estimate used an assumed historical unit price and predicted that
crafting from three to the task target of five would leave the allowance short.
That estimate was not a measured cost and is superseded by the later material
panel and exact-consumption evidence below. It must not drive further spending:
re-read the commission page after actual crafting before deciding whether any
additional resource use is necessary.

At this cutoff the ledger held 32 settled requests and $3.335311, with no
unknown reservations. CI `40223162285` passed for the changes through
`a4e1c6a`. Crafting, a domain challenge, daily claims, Katheryne's bonus and
the final complete-recipe rerun were still not verified. Later results
belong in the continuously updated overnight report.


### Domain entrance and second bench attempt through 04:40 JST

The domain-door navigation completed in four ticks. Fresh map distances
were 18 and 14 pixels; the final world frame visibly showed F and
山风的荆冕. The entrance panel then showed unlocked 花筵 IV selected,
recommended level 90, original resin 200/200 and three condensed resin.
The original four-character party was retained. After entering, a
地脉异常 explanation appeared; a later compiled text path clicked
点击任意位置关闭 and observed active slot 1 and health-bar coverage .9555.
This established entry into the safe starting area, not challenge success.
Evidence lives in `overnight/stage-d-door-navigation-live-01/`,
`stage-d-level-panel-live-01/`, `stage-d-solo-panel-live-01/` and
`stage-d-enter-confirmed-live-01/` under `.research/genshin-live/`.

No world-space target text or distance was visible inside. A full-frame
combat-signal color component on the inactive beacon passed offline unique
recognition at three sizes and absence in five other saved scenes at each
size. Those checks do not establish live approach, activation or combat.
The Q readiness audit also rejected white brightness as evidence: the
third character's unavailable burst icon appears white over bright ground.
Element-color coverage is a candidate requiring live positive and negative
validation. No skill was used and no encounter was started.

The character left through the observed 退出秘境 confirmation and returned
to Mondstadt through the handbook's association map link. Normal loading
screens triggered the three-unchanged-observation stop several times with
250 ms polling. Each run stopped and retained its exact frames; later world
observations established the transitions. Subsequent menu compilation should
use a measured polling interval without disabling that stop policy.

The second bench navigation pass reached 53 → 48 → 43 → 35 → 30 map pixels.
At 30 pixels, static-map registration and the fresh player alpha mask
verified one occluded fix: 13/15 texture patches supported translation,
and the 554 remaining target samples scored .9396 against the unchanged
.93 threshold. The next capture rejected the visible target score and
stopped, before an interaction prompt. Offline diagnosis found a one-pixel
vertical registration residual; bounded visible-pixel refinement is being
validated without lowering the threshold or adding another template.
Evidence is `overnight/stage-b-nav-occlusion-live-01/`, especially
`000013-map_fix.png`, `000015-map_fix_error.png` and `000016-log.png`.

At this cutoff no resources were consumed. The ledger recorded 41 settled
requests and $4.988193. CI `40225281193` passed for the changes through
`3d8f137`. Material rows, crafting, combat, both daily reward stages and the
complete-recipe rerun remain unverified; see the live overnight report for
later outcomes.

### Login and combat-signal evidence through 05:35 JST

The daily moon-blessing popup appeared during a bounded skill inspection.
The run stopped before the skill input. A separately compiled text-menu chain
claimed the visible reward of 90 primogems and closed its receipt. A subsequent
three-stage run from the world completed without input, positively recognizing
that this login reward was already handled. This is a login-only rerun, not
acceptance of the complete daily recipe. Evidence is in
`overnight/login-daily-reward-live-01/`, `login-daily-reward-live-02/` and
`login-daily-reward-world-skip-01/`.

A bounded slot-3 E hold of 1200 ms produced the shield and an observed 12.9
second cooldown, then returned to slot 1. The cooldown ROI also read 11.8 in a
later frame and passed offline checks at three sizes. Slot-1 E instead changed
the action HUD and raised the character; the shared numeric cooldown did not
become valid, so that observation recipe stopped without repeating the skill.
No charged attack or challenge has yet been verified. Evidence is in
`overnight/combat-e-calibrate-live-01/`, `combat-one-e-live-02/` and
`overnight/combat-one-e-after-native.png`.

The next full recommendation-to-domain entry run passed the menu chain,
teleport, entrance navigation, highest unlocked IV selection and current-party
entry. After closing the explanation, the original beacon color component was
absent in the new animation and lighting state. The run stopped before indoor
walking or challenge activation. A single earlier positive frame was therefore
insufficient; additional saved positives and negatives are being checked with
a generic fragmented-component grouping signal. Evidence is
`overnight/stage-d-to-beacon-live-01/000053-log.png`.

The bench retry again reached 30 map pixels and rejected the partial target.
Fixed common-support quarter-phase refinement subsequently passed offline
positives and unrelated-scene negatives without lowering the original score
threshold; live arrival remains outstanding. Snapshot/delta verification and
bounded stage repetition are available, but material rows, actual crafting,
combat, resource rewards and Katheryne are still unverified. At this cutoff
48 requests are settled for $6.933471, with no outstanding reservations.

### Failed first challenge and free-recovery checks through 06:30 JST

The character reached the indoor pillar by the HUD navigation loop. The actual
interaction label is `启动`, distinct from the party panel's `开始挑战`.
An independent prompt preflight passed with no input. The first IV challenge then
started on a real frame showing two enemies and a 04:59 timer. The first rotation
stopped when slot 4's green health-bar coverage fell to .0040; the actual frame
showed 2571/16902. It did not complete the owner's four-character rotation.

The subsequent manual orchestration was too slow: about 30 seconds passed before
ESC and another 20 seconds before confirmation. The confirmation dialog did not
pause the challenge. Slots 1 and 4 went down, and an actual challenge-failed page
appeared. This did not meet the user's timely-retreat requirement. It counts as
one actual IV failure, not a successful challenge, and no resin reward was taken.
Evidence is `overnight/stage-d-first-fight-live-01/`,
`stage-d-fight-exit-prompt-01/` and `stage-b-from-domain-live-02/`.

The second bench-navigation repair round exhausted five retries. Its final run
reached about 22 map pixels; distributed registration was valid but the remaining
visible target samples still scored below the unchanged .93 threshold. The stage
stopped without an interaction or material rows. Further mask expansion or a lower
threshold is not supported by that evidence. A separate current-frame world-text
navigation leg is being implemented; the NPC label cannot itself prove arrival at
the bench.

Free-recovery preparation selected a native map-icon candidate relative to the
current full-frame `风起地` label. Three resized versions located the same nearest
candidate; the live information panel positively identified `七天神像·风`.
Teleportation succeeded, but standing at its landing point did not heal the team:
slot 2 remained 10378/19545 and slots 1/4 remained down. Three unchanged observations
stopped the attempt. A bounded camera-only survey found no interaction prompt;
no walking, item revival or setting change was substituted. Evidence is
`overnight/healing-statue-inspect-live-01/` and
`healing-statue-verify-live-01/`. The latest map still showed 200/200 original resin
and three condensed resin. Crafting, challenge victory/rewards, daily claims,
Katheryne and the complete daily rerun remain unverified. The continuously updated
overnight report records later checks and the persistent spend ledger.

### Bench arrival and focused interaction through 06:57 JST

The third bench-navigation repair round reached the actual interaction menu.
The 06:38:11–06:39:45 run completed 21 ticks: map distance decreased from 53
through 48, 43, 36, 32 and 22 pixels; an exact current full-frame NPC label
then handed off to the HUD-text navigation leg. A truncated NPC OCR label did
not authorize the handoff. The final frame displayed two interaction rows,
with the key hint attached to the NPC row and a separate crafting row below.
This proves arrival, not entry into crafting or material verification.
Evidence is `overnight/stage-b-text-nav-live-01/000030-log.png`,
`000035-log.png`, `000038-finished.png` and its event stream.

A separately compiled observation recipe sent one wheel notch, without F,
movement or resource input. The 06:46:50 final frame shows the key hint moved
to the crafting row. Full-frame OCR still omitted the key itself. Automatic
bright key-cap proposals, OCR on the detected shapes and association with
full-frame text rows identified the correct selected label in both saved
states at three image sizes. This is feedback sampling; a future activation
must independently reobserve the current hint and cannot replay that notch
count. Evidence is `overnight/interaction-wheel-observe-live-01/`.
Material rows, crafting deltas and daily reward completion remain unverified.

A new free-recovery hypothesis follows from the earlier map history: the map
was deliberately zoomed out to locate the region before selecting the statue.
The arrival observation reopened that view without resetting its zoom. A new
attempt must first restore the already verified maximum zoom and obtain a
fresh unique target before any walking. This may separate overlapping markers;
it is not evidence that the statue has been reached or the party healed.
At this cutoff the ledger has 62 settled requests, $10.485206 charged, and no
pending reservations. CI `40236327693` is successful for main `564c0a9`.

### Crafting panel observed at 07:22 JST

The focused interaction read the current F hint and activated the crafting row
once. This opened an alchemy-table introduction, not the recipe panel. The
bounded run stopped on that unrecognized page. A separately compiled follow-up
recognized its speaker and stable full-screen dialogue text, pressed SPACE once,
and reached the actual condensed-resin panel. Evidence is
`overnight/stage-b-open-crafting-live-02/000004-ui_focus.png`,
`000008-log.png` and `stage-b-bench-intro-live-01/000007-finished.png`.

The panel's full-screen OCR and native image show three condensed resin,
200/200 original resin, 3,535,784 mora, a selected count of 2, mora need 200,
and ingredient pairs 124/1 and 200/60. These pairs are displayed as available /
required, with mora in separate fields. A 07:33 run selected the left circle
between the current count and material headings, then positively observed count
1. Mora need became 100 while the two ingredient pairs remained 124/1 and 200/60;
all owned balances remained unchanged. See
`overnight/stage-b-quantity-one-live-02/000008-finished.png`. The current one-item
requirements are therefore one crystal, 60 original resin and 100 mora. Both
saved states passed production numeric extraction and strict snapshots at three
sizes. No crafting input was sent; exact before/after consumption remains pending.
Earlier estimates using a 40-resin price must not be reused as evidence.

A newly observed interaction frame initially failed key-hint OCR at native size
while its resized copies passed. Preserving every pixel inside the detected cap
and replacing only its external padding with white restored recognition without
lowering the confidence or glyph-containment requirements. Old/new saved frames,
three image sizes and wrong-glyph negatives passed, followed by the real F
activation above. This preprocessing is generic and adds no per-game asset.

### First single-item consumption and reconciliation through 07:51 JST

The 07:48 run observed quantity one and all material fields, persisted the
eight-value `before_one` snapshot, and sent one guarded crafting tap. The actual
receipt showed `获得`, the product icon and quantity, and `确认`; full-screen OCR
did not return the product name. The old receipt expectation therefore failed,
and the confirmation anomaly stopped the run after three ticks. No second
consumption was sent. Evidence is `overnight/stage-c-crafting-live-01/`, including
`000006-numeric_snapshot.png`, `000010-log.png` and the original state JSON.
Receipt text alone does not establish product identity or correct deductions.

A separately compiled, fully guarded receipt-close action returned to the
material panel. That run stopped after three unchanged observations because the
old inventory ROI could not supply the new count. Its rectangle included the
adjacent item icon: saved-frame OCR produced `?4` or `@4`, which the full-integer
pattern correctly rejected. No character substitution, relaxed pattern or
second payment was used. A single revised numeric-field crop excluding the icon
then passed the two saved count-three panels and this count-four panel at three
sizes, with all ten numeric fields and strict snapshots passing 90 checks. The
same crop rejected world/book negatives. It can still read the real background
count through the receipt overlay, so full material-page authorization remains
mandatory. This validates saved counts three and four, not a future count five.
See `overnight-perception/condensed-roi-v2-audit.md` and its production logs.
These fixed-layout checks did not establish that the crop follows header
movement when adjacent numbers change width; the next live run exposed that
limitation below.

Read-only production recognition of
`overnight/stage-c-receipt-close-live-01/000004-log.png` was reconciled against
the untouched original snapshot and original compiled delta contract. Condensed
inventory changed 3 → 4, crystals 124 → 123, original resin 200 → 140, and mora
3,535,784 → 3,535,684. All four exact deltas matched the captured one-item
requirements. The observed cost was one crystal, 60 original resin and 100 mora;
these are this transaction's evidence, never future price constants. The audit
used a saved-image driver, zero input attempts and zero model calls; the original
checkpoint hash was unchanged. The result is recorded in
`overnight-perception/crafting-first-delta-reconciliation.json`.

The interrupted checkpoint remains at the consumption stage with no successful
action history. Resuming it after closing the receipt could authorize another
payment, so it must not be reused as an exactly-once guarantee. A later run may
establish a new baseline only after this reconciliation. The complete automatic
crafting loop to the user's inventory target, the post-crafting commission
allowance, challenge victory/rewards, daily claims, Katheryne and the final
whole-recipe rerun remain unverified at this cutoff.

### Second consumption and moving inventory field at 07:59 JST

The next independently compiled recipe captured a new quantity-one baseline:
condensed inventory four, crystals 123, original resin 141 and mora 3,535,684.
The fresh resin reading includes natural recovery since the earlier 140 frame;
the old balance was not substituted. This run sent one crafting tap, positively
observed the actual receipt, and clicked its uniquely located confirmation under
the same-frame complete receipt guard. It returned to the material panel, where
the image and full-screen text show inventory five, resin 81/200, crystals
122/1 and mora 3,535,584. Evidence is
`overnight/stage-c-crafting-v2-live-01/000013-log.png` with its event stream and
separate original state JSON.

The dedicated inventory reading was empty. Reducing the adjacent resin header
from three digits to two changed its right-aligned layout and moved the inventory
field outside the narrow crop. The prior 90 saved-frame checks did not cover
this layout change and must not be described as dynamic-layout stability. After
three unchanged fresh samples, the wait stopped; `verify_one` and
`finished_panel` did not run. No third payment or retry was sent.

Five is now visually observed as the requested inventory target, but the second
transaction's mandatory strict delta remains pending a revised asset verified
against both header layouts and the original second baseline. No new baseline
may replace it, and the complete recipe loop has still not succeeded. Domain
victory and reward consumption, commission claims, Katheryne and the final
whole-recipe rerun also remain unverified.

### Second reconciliation and full-inventory skip at 08:10 JST

A revised single inventory-number ROI covered both observed header positions.
With the unchanged complete-integer pattern, all ten numeric fields passed on
four saved frames at three sizes: 120 checks. This establishes the observed
three-digit to two-digit resin-header reflow only; unobserved currency widths
or other layouts still need evidence. See
`overnight-perception/condensed-roi-v3-audit.md`.

Using that asset, read-only production recognition of the second result frame
was checked against its original recipe and untouched second baseline. All four
exact deltas passed: condensed 4 → 5, crystals 123 → 122, resin 141 → 81 and
mora 3,535,684 → 3,535,584. The original checkpoint's before/after hashes match;
the audit made no input or model calls. Evidence is
`overnight-perception/crafting-second-delta-reconciliation.json`. Together with
the first reconciliation, this proves two actual single-item crafts reached the
user's inventory target, with each observed cost verified separately.

The updated crafting recipe was then run afresh from the current material panel.
It observed inventory five and quantity one, emitted `group_skipped` from current
positive full-inventory evidence, and separately verified `finished_panel`.
The result was `completed=true ticks=3`, with the plan showing 6/6 complete.
There were no action ticks, and `last_action` stayed empty: skipped stages are
not claims of new consumption or re-executed delta checks. The skip evidence and
final screenshot are
`overnight/stage-c-full-skip-live-01/000005-group_skipped.png` and
`000010-finished.png`.

This passes the already-at-target branch. It does not establish an uninterrupted
full crafting loop from inventory three; the two earlier runs needed receipt or
numeric-asset repairs and separate reconciliation. The post-crafting commission
inspection is a separate run, and no claim or guild reward is established here.

### Commission inspection and rejected first claim, 08:10–08:29 JST

The post-crafting inspection safely left the complete material panel, observed
the world, and opened the handbook with F1. Its existing commission page already
matched the destination, so no commission-tab click was needed. The run completed
all three stages in five ticks without claiming a reward. Fresh strict numeric
readings were daily rewards 0/4, original resin spent 120/120 and long-term points
722.9. This is current evidence after crafting, not the earlier 0/120 and 726.9
baseline. The final frame is
`overnight/stage-e-after-c-inspect-live-01/000013-finished.png`.

At 08:29, the first claim recipe persisted daily count zero, checked its complete
page/numeric `ui.require` on the final fresh frame, and tapped the first member
of the four-circle row once. The resulting frame showed an orange selection
border around the reward row, with the red gift control still at its right end.
No receipt appeared and the daily count stayed zero. The following mandatory
delta check rejected actual 0 against expected +1; the run ended
`completed=false ticks=6` with no repeated tap or paid recovery. The original
snapshot and checkpoint were retained. Evidence is
`overnight/stage-e-claim-live-01/000005-numeric_snapshot.png`,
`000015-numeric_delta.png` and its event stream/state file.

This was an incorrect interaction assumption in the task: locating and selecting
a displayed gift circle did not prove receipt of a commission reward. Successful
input history and intermediate stage transitions did not override the failed
numeric postcondition. No commission claim or Katheryne reward is established
by that run.

### Aligned-group geometry and first Luna compilation

An unqualified rightmost-circle rule was rejected offline because a smaller
book-page ornament lies farther right than the intended red gift. The generic
`group: aligned_peers` selector instead requires one complete group of the
declared size, similar radii and vertical alignment, then chooses its right
endpoint. Missing/extra peers, whole-group drift, overlap, multiple qualifying
groups and horizontally ambiguous endpoints stop. It retains existing text/card
exclusions and needs fresh `ui.require`; geometry alone proves no eligibility
or reward receipt. The change was integrated as `88d2b70`.

Saved-frame production geometry with fresh local OCR found the intended endpoint
at widths 1200, 1600 and 2000 on the unselected eligible page. On the selected
page it passed at 1600/2000 but refused 1200: an additional detected square frame
enclosed the correct gift circle, so the unchanged card filter removed it and
left four peers. Thus the two-page matrix is 5/6, not complete scale robustness.
Old gray/incomplete and world negatives were refused. No threshold or exclusion
was relaxed, and no game input was sent by this audit. See
`overnight-perception/daily-rightmost-audit.md` and its production matrix.

The five right-endpoint compilation attempts, requests 78–82, all failed before
game input: one incomplete output, one response timeout and three undefined
YAML-anchor references. They used process-local `gpt-6-luna` with Responses;
the same ledger, default service tier and USD 18 ceiling remained in force, and
the Decisions model was unchanged. The timeout retains its USD 0.037249300
reservation without usage; earlier spending was not repriced. Full attempt
accounting is in the report and `overnight/stage-e-right-gift-compile*.log`.
The branch was paused after these five failures to try independent healing.
Commit `88d2b70` passed all test/race and four-platform jobs in
[CI 40246116031](https://github.com/portwatcher/aliceloop/actions/runs/40246116031).

### Independent healing attempt and compilation retry through 09:03 JST

At 08:58, a separately compiled guarded handbook exit sent ESC once and completed
in two ticks. The final fresh world frame read active slot three and HP coverage
0.9474: `overnight/handbook-exit-live-01/000007-finished.png`.

The 08:59 statue run passed four of five stages, including selecting the observed
statue near 风起地 and a guarded teleport followed by world evidence. Its first
navigation map fix at maximum zoom failed with `target not found; no directly
observed map anchor`: the player still obscured the target. It stopped at nine
ticks without walking, reusing an old anchor or guessing a direction. Healing
and revival of slots one/four remain unverified. Evidence is
`overnight/healing-statue-nav-zoom-live-01/000014-log.png` and
`000016-map_fix_error.png` with the event stream.

At the 09:03 cutoff, request 84 was compiling a revised natural task from the
observed safe world state, with all YAML aliases forbidden, Luna/low and a 24,576
output cap. Only the compile HTTP timeout was temporarily raised to 600 seconds,
with restoration of the original config bytes in `finally`; the live 120-second
stage deadline and persistent budget were unchanged. No further game input or
successful commission claim is established by this in-progress compilation.

### Final offline cutoff: account quota exhausted, 09:39 JST

Requests 84–86 produced completed but invalid commission recipes: nested stage
choices, an undeclared `last_action` ROI, then history inside a fresh input
requirement. Validation rejected them before game input. The bounded opt-in
compiler repair added in `4700398` feeds completed-response validation failures
back to the same compiler under the same persistent budget; it does not retry
transport, cancellation, incomplete-output or budget failures. This mechanism
was integrated and tested, but did not turn those rejected outputs into a
successful commission run.

The independent Starfell alternative compiled as requests 87/88. Its final
teleport guard required the complete address descriptor and a fresh
`text_relation.below: 蒙德星落湖`, because the background map's 星落湖 label
cannot identify an open statue detail. The 09:18 live run never reached that
input. Coarse eight-notch zoom observations showed the region label twice, but
OCR read 昊落湖 and 落湖; later frames switched to district labels. The original
statue asset also did not identify the nearby statue in those two frames.
After reaching minimum zoom, the final three unchanged executions stopped the
run at 14 ticks and one of four stages. No statue click, teleport or walking
occurred. Evidence is `overnight/healing-starfell-live-01/`; the exact retained
progress baseline and offline matcher results are in
`overnight-perception/starfell-zoom-live01-audit.md`.

A separate offline inspection found one different statue-icon candidate in the
current minimum-zoom frame at all three tested widths, using the unchanged
asset and .93 threshold. A natural task was prepared to open its information
page once and stop, without teleporting. Its actual identity, address, unlocked
status and healing effect are unknown; it was not compiled or run. The retained
fine-zoom alternative was also only prepared. These files and the corrected
guild-navigation task are proposals, not completed game stages.

Commission compilation requests 89 and 90 returned HTTP 429 without usable
usage. After bounded redacted HTTP diagnostics were integrated in `e1fbdc8`,
request 91 returned `HTTP429(type=insufficient_quota)`. This establishes an
account-quota blocker; further paid calls were stopped, with no account switch,
purchase, ledger reset or budget increase. The compiler's validation-repair
option sent no repair request for these HTTP failures. The last three attempts
produced no recipe and no game input. Logs are
`overnight/stage-e-right-gift-repair-compile.log`, `-02.log` and `-03.log`.

The persistent ledger at this cutoff records 91 requests and a conservative
USD 17.087504775 total (displayed USD 17.087505), below the USD 18 stop threshold
and USD 20 absolute limit. Four unknown reservations remain charged: request 79
USD .037249300, 89 USD .024589180, 90 USD .024589180 and 91 USD .024594680.
See `overnight/unsettled-spend-audit.json`. The stop was insufficient account
quota, not a claim that the user's dollar cap had been spent. The compile HTTP
timeout was restored to 120 seconds.

A final input-free observation at 09:32 confirmed that the game remained on the
world map, with original resin 92/200 and no observed security/login prompt;
`overnight/current-map-observe-09-32/000010-finished.png` is the fresh frame.
Its completed flag belongs only to that observation task. There is still no
challenge victory or domain-resin consumption, no commission 4/4 or Katheryne
reward, and no complete daily-recipe rerun. Both single-item crafts and the
inventory-five skip have evidence; they do not establish an uninterrupted
crafting loop from three. Free revival remains unverified, and the first
challenge's delayed retreat and deaths remain a recorded failure of the
user's timely-exit requirement. The overall daily task is incomplete. Final
integration/CI and cleanup results are maintained in the overnight report;
this cutoff does not label pending checks as passed.

### Resumed API access and commission claim, 11:07 JST

The user resumed the task at 10:54. Successful compilation requests after that
resume established that API access had recovered; the earlier quota rejection
and four charged unknown reservations remain part of the accounting history.
The same persistent ledger, USD 18 paid-call stop threshold and USD 20 absolute
limit remain in force. Current request counts and cost belong to the continuously
updated overnight report rather than this fixed game-result record.

The first resumed recipe passed structural validation, but review found that
`claim_once.until` omitted the footer-style receipt branch, called R2 in the
task. That would leave the compiled `close_footer` action unreachable. It was
not run. A second compilation corrected that branch and exact timing; the
recipe was reviewed before execution, without hand-editing its YAML.

At 11:06:51–11:07:33, `stage-e-right-gift-resumed-v2.alice.yaml` ran with
`--no-recovery --max-ticks 30 --budget-usd 18`, a new state file and evidence
directory `overnight/stage-e-right-gift-resumed-v2-live-01/`. It completed all
eight stages in 15 ticks. No decision or recovery API call was added by this
live run. The event stream records one `ui_tap:rightmost circle`: the two
`ui_control` observations are initial localization and the fresh pre-input
check, not two clicks. The selector used the complete five-circle aligned
group and current eligibility; it did not retry the four left circles.

Before input, `000009-numeric_snapshot.png` records `daily_count=0`.
The actual receipt in `000015-log.png` shows 获得, 40 原石, 240 好感经验,
36,300 摩拉, seven 精锻用魔矿 and one 精锻用良矿. This is a received reward,
not a purchase or resin refill. The R2 branch then clicked the observed
`点击空白区域继续` text using a fresh `tap_text.require`; it did not click
an arbitrary blank coordinate. `000018-log.png` shows the returned commission
page with 4/4 and four green check marks. `000023-numeric_snapshot.png` records
`daily_count=4`, `resin_spent=120` and `long_term_points=722.9`. Thus this one
activation claimed all four pending rewards; it was not four one-point claims
and does not establish a universal increment for other starting states.

The run then used the actual 领取奖励 entry to open the guild map
(`000027-log.png`) and 传送至蒙德城 to reach the city world
(`000030-log.png`, final `000033-finished.png`). The final frame shows slot
three, 迪奥娜, with 31394/31394 and the green-bar reading 0.9474; slots one and
four still have grey portraits. The run exited without a release error. City
arrival does not establish arrival at Katheryne, a conversation or her bonus
reward, and the visible active character does not prove the team was revived.

This closes the live commission-claim and receipt-dismissal gap for the
observed state. Katheryne interaction/reward, successful domain farming and
resin exhaustion, free revival and the complete daily-recipe rerun remain
unverified. The earlier first-fight retreat delay and deaths remain a recorded
failure; restored API access and this successful subtask do not erase it.

### Already-claimed group skip from the city world, 11:17 JST

At 11:16:41–11:17:05 the same commission v2 recipe was rerun from the observed
city world with a new state file. It completed in eight ticks. The fresh page
in `overnight/stage-e-already-claimed-skip-live-01/000006-group_skipped.png`
and its `group_skipped` event record `daily_count=4`, `resin_spent=120` and
`long_term_points=722.9`. This positive evidence skipped the complete
`arm_claim` through `verify_claim` group before arming or clicking a reward.
The event stream has no `ui_tap:rightmost circle`, `arm_claim` action or receipt
dismissal action. The plan's checked stages therefore include a proven group
skip, not four repeated claims.

`after_claim` took another fresh snapshot of those three values
(`000008-numeric_snapshot.png`), then the observed guild-map and city-teleport
chain completed. `000018-finished.png` shows 迪奥娜 with 31394/31394 in the
city. Its nearby F interaction row says 雷蒙德, not 凯瑟琳; no NPC interaction
was sent. This run made no API request and reused the retained controller
without a new UAC prompt. It verifies already-claimed handling for this
commission subrecipe from the world; the complete daily-recipe rerun and
Katheryne reward remain unverified.

### Guild navigation and lost elevated session, 12:07 JST

The first guild navigation attempt stopped when the unchanged integer sampler
scored the guild icon below .93 and map registration had insufficient support.
The generic, explicitly enabled `sampling: half_pixel` matcher was then tested
offline across complete regions: 21 map cases had a unique match and six world
cases had none. The original asset, threshold and registration requirements
were retained. A paid `compile --base` patch added only this sampling property;
removing that one line reproduces the original recipe byte for byte.

At 12:04:59–12:07:02, `guild-world-nav-half-pixel.alice.yaml` ran with
`--no-recovery --max-ticks 24 --budget-usd 18`. Eight successive direct map
fixes passed, reducing the observed target distance from 122.017 to 78.142.
Scores ranged from .934 to .977, with integer and fractional phases observed.
The run stopped at its configured 120-second absolute stage deadline. It did
not reach Katheryne, interact with her or claim her reward. The result is
continuous navigation progress followed by an absolute timeout, not evidence
of 120 seconds without progress.

Evidence is `overnight/guild-world-nav-half-pixel-live-01/`: map fixes are
`000005-map_fix.png` through `000019-map_fix.png`; the last successful world
capture, `000020-tick.png`, shows Diona in the city with 31394/31394, while
slots one and four remain grey. This image precedes the final bounded forward
movement and timeout; it is not a fresh post-stop screenshot.

The input-free HUD verification at 12:07:45 failed before its first frame
with `file has already been closed`; see `overnight/guild-timeout-observe-01.log`.
Read-only process inspection confirmed that the original elevated helper had
exited while the retained console server remained alive. The old protocol
closed the entire pipe on request cancellation, causing the helper to exit.
Existing logs cannot identify the exact cancelled request that closed it.
The console's primitive `complete=true` message does not prove connection
health or provide a final screenshot.

The existing protocol has no reattachment entry point, and both available
execution hosts were confirmed non-administrative. A new connection could
request UAC, which the user prohibited after the initial prompt. All further
game runs were therefore stopped; no helper was relaunched and no new UAC was
requested. Offline protocol and progress-timeout fixes cannot restore the
already exited helper and must not be reported as live-validated. The ledger
at this stop contains 100 requests and USD 17.158737090, with the four historical
unknown reservations still charged. The original USD 18 paid-call stop remains
in force; this interruption was not budget exhaustion.

## Pipeline bundle (2026-10-27)

[examples/genshin_daily_bundle](../examples/genshin_daily_bundle) ports the
routine to the pipeline path (design §9 M4), the way the ZZZ daily was ported.
Its ROIs are client pixels of the account's 1600×900 client, calibrated on
the native frames of 2026-10-26 (`.research/genshin-live/overnight/`) and
declared as the bundle's `client_size`, so a 16:9 window of another size (a
1920×1080 borderless full screen) is scaled to them by Maa; another aspect
ratio is refused.
`aliceloop.json` is generated by
[gen/generate.py](../examples/genshin_daily_bundle/gen/generate.py), one module
per stage; after editing the generator run

```sh
python examples/genshin_daily_bundle/gen/generate.py examples/genshin_daily_bundle/aliceloop.json
./aliceloop bundle generate examples/genshin_daily_bundle
```

| Entry | What it does | Ends on |
| --- | --- | --- |
| `Observe` / `Glance` | Classify every frame (or one frame) against the screen catalog; never send input. `Observe` only ends on `--timeout` (on 2026-10-27 that deadline cost the since-removed console path its helper, see below), so prefer `Glance` for one look | — |
| `PartyProbe` | Snapshot the active HP on the world; end on `PartyProbe.Healthy` or `.Hurt`; no input | — |
| `Close` | Close any 获得 receipt (the login's welkin moon) by its 点击空白区域继续 text | the world |
| `Heal` | Skip when the party is at full health (every inactive bar full, slot 4's bar being two rows of green; the active HP reads cur = max twice). Since 2026-10-28 a short bar heals too: HP carries over between challenges and the IV fight was won only when it began at full health (the owner's earlier rule was a statue only for a fallen character; the new rule was confirmed on 2026-10-28). Otherwise M, a statue icon (`image/map_statue.png`, one map tile at a time), 七天神像 → 传送 (clicked once more when the first click goes unanswered), five seconds on the landing point, then S 1 s toward the statue, three at most (at 星落湖 that walks into the lake) | the party at full health, or a stop with the party on the frame |
| `Craft` | M, read the condensed count left of the original resin in the map's top bar (two crops agree) | five or more: map closed, skipped; below five: a stop that hands over to `ToMondstadt` → `BenchWalk` → `CraftOpen` → `CraftMake` → `CraftClose` |
| `ToMondstadt` | M → the map's 探索派遣奖励 entry → the 冒险家协会 detail → 传送至蒙德城 (clicked once more when unanswered); without that entry (no expedition finished) the map's region button → 蒙德 → the gate's pin (800,448) → 传送锚点 in the chooser it shares with the 冒险家协会 icon → 传送 | the city waypoint |
| `BenchWalk` | Dead reckoning along BetterGI's community route `传送至指定合成台/assets/蒙德合成台.json` (an external reference, never vendored): 15.7 m at 123° then 3.8 m at 83°; per leg the camera is turned by relative mouse moves until the minimap arrow (`AliceHeading`) sits within 10° of the bearing, a short W after each move puts the arrow on the camera, then 1.5 s strides for the leg's length (a leg finishes its strides before the next; an unreadable heading turns the camera a little; Mondstadt reads the arrow with the wider bounds `Read.HeadingCity`); once Timaeus's name tag is in view an observed macro aims at it and strides until the prompt | the F 合成 prompt at Timaeus's bench |
| `CraftOpen` | Click the 合成 row (a lower row moves up), F on it, SPACE through the bench's own line (合成台 "地水火风，领我敕命…") | the 合成 panel with 浓缩树脂 selected |
| `CraftMake` | Snapshot condensed, resin and the count; + until the count stops rising (the slider caps at what the resin allows, 60 per craft); 合成 | the 获得 receipt |
| `CraftClose` | 确认 on the receipt, ESC on the panel | the world |
| `Domain` | C → 桑多涅 (her avatar if another character is shown) → 圣遗物 → 替换 → 圣遗物推荐 → the first recommended set → its 来源 → 传送 | landing at the domain |
| `DomainDoor` | 600 ms W steps until the door's F prompt, F; the entrance's condensed count read by two recognition-only crops (0 with less than 40 original resin: stop at the entrance; 0 with 40 or more: enter for a 40-resin claim); the IV row by its 推荐队伍等级 90 text when the entrance remembers another level (the owner forbids any lower level), 单人挑战, 开始挑战, 地脉异常 closed, W steps to the pillar, F on 启动, then the fight | the won state (812秒后自动退出), or the countdown gone |
| `Fight` | Inside a running challenge (countdown "04:58"): one observed macro repeated for the whole fight. Each switch is verified on the HUD (`until Cur{n}`: the other three badges white, BetterGI's `Avatar.IsActive`) and pressed again every 500 ms, since a press during an animation the game does not cancel is dropped. 迪奥娜 3, E held 1 s; 八重神子 4, E E E, Q; 奥黛塔 2, E, E; 桑多涅 1, E, middle button, the camera aimed at the nearest enemy health bar (`Enemy.Bar`, red pixels in the world view), LMB held 4.2 s (the third beam at about 3.5 s). The watch stops the rotation on the 使用道具复苏角色 dialog, on 自动退出 (won) and on red health; then 迪奥娜 Q after a verified switch (twice), red a third time: ESC → 退出秘境 → 确认. The owner's rule: the rotation must end before 迪奥娜's shield (about 11.5 s) | the won state, or the countdown gone |
| `FindReward` | After BetterGI's AutoDomain: middle button; with the 石化古树 in view (one full-width FeatureMatch, 30 matches) an observed macro aims the camera at its box and strides 1.2 s, the 领取奖励 prompt stopping it; with no tree in view the camera sweeps right about 28° a step (the minimap arrow's direction flipped at some facings, so the east lock was dropped) | the prompt |
| `ClaimOpen` / `Claim` / `ClaimResin` | F on the prompt; 使用 on the 浓缩树脂 row, verified −1 on the result page (the last one cannot be verified: the result page hides the condensed entry at 0, so it ends on the page and records the resin); or 使用 on the 40 原粹树脂 row, verified −40 (with no condensed resin the dialog's second row offers 须臾树脂, an avoided label) | the result page |
| `Continue` / `ContinueResin` / `Leave` / `LeaveResin` / `LeaveAny` / `ExitDomain` / `CloseEntrance` | 继续挑战 while condensed (or 40 resin) remains, 退出秘境 otherwise; `LeaveAny` 退出秘境 whatever remains (to heal before the next challenge); ESC → 确认 to leave a won challenge unclaimed; ESC on an entrance left open | the world |
| `Commission` | F1 → 委托: 每日委托奖励 x/4 and 原粹树脂消耗 a/b; below 4/4 with a = b and the red gift: one tap on the gift (长效历练点), close the 获得 receipt by its text | an observed 4/4 |
| `Guild` | 领取奖励 → 冒险家协会 detail → 传送至蒙德城 | the city |

Findings that change the task book:

- The handbook (F1) has no 探索派遣 tab: its tabs are 见闻, 委托, 秘境, 讨伐,
  向导 and 备战. The guild detail lists both 每日委托奖励 and 探索派遣奖励 as
  rewards to collect at the Adventurers' Guild, so expeditions are claimed and
  re-dispatched through Katheryne, after the walk to her.
- In a fight the party column turns translucent: a standing member's HP bar
  read as empty on 2026-10-26 frames, so "leave when a member falls" cannot be
  judged there. The fight leaves on red health after two heals instead.
- 桑多涅 reads 桑多湿 in most crops; the bundle matches 桑多.
- Maa's `inverse` cannot be combined inside `And`/`Or` (the sub-recognition
  runs without it), so screen signatures use positive evidence only (a dialog
  dims the slot number boxes; the set detail covers the first set icon).

Offline checks (Maa's Tasker over the saved frames, inputs printed, never
sent): 93 saved frames classify without an ambiguous screen; `Domain` taps the
eight menu steps to 传送; `DomainDoor` walks two steps, presses F, enters, closes
the notice, walks, presses F on 启动 and runs the rotation on a fight frame;
`Fight` on a red-health frame heals twice, then ESC and 确认; `Heal` opens the
map, taps one statue, teleports, waits and steps out and back, then stops on
the still-hurt party; `Craft` reads 5 and 92 and closes the map; `Commission`
taps the gift on the 0/4 page, closes the receipt and ends on 4/4, and skips
on a 4/4 page; `Guild` reaches the city.

Status after 2026-10-27: every entry above except the walk to Katheryne has
run against the game; the observed rotation of `Fight` (below) has not.
Engine pieces the day added: `AliceHeading` (the minimap arrow),
`AliceBearing` (map geometry), `AliceRequire` `move` and `macro`, observed
macros (`watch`, `repeat`, `until`, `aim`), the console keeping its helper
through a stopped run, the elevated helper restoring a minimized window. Not built: the walk to Katheryne (expeditions,
the commission bonus, which also needs 120 original resin spent); BetterGI's
route `蒙德合成台-凯瑟琳` (its own `合成台_蒙德.json`) continues from the bench
to her and is the next external reference to follow.

Live run, 2026-10-27 16:04–18:20 JST (one approved helper, no model, the
run ids are in `.research/genshin-bundle/report.md`):

- `Close`, `PartyProbe`, `Heal`: the welkin-moon receipt closed; 桑多涅 and
  八重神子 had fallen. A statue's landing point did not heal (苍风高地, 风起地;
  five seconds, W/S out and back); one second of S toward the statue revived
  them. Later landings healed at once.
- `Craft`: skipped on the map's condensed count 5 (resin 200/200).
- `Domain` (C → Q to 桑多涅 → … → 山风的荆冕) and the IV challenge: four
  failures (the team through ~10 s console cycles; the flying enemies left the
  view until the cycle locked on with the middle button). Per the task book's
  two-failure rule `DomainDoorIII` dropped to III, which was won three times.
  Switching to a fallen member opens 使用道具复苏角色: the fight cancels it
  and leaves (never 确认).
- The reward is the 石化古树 at the top of the stairs (F 领取奖励): 40 原粹树脂
  (2 outputs, a 2倍产出 event), 1 浓缩树脂 (3 outputs) or 50 原石. `Claim` used
  浓缩树脂 twice: 5 → 4, then 4 → 3 verified by `AliceVerifyDelta`; 9600 摩拉
  and Sandrone's set pieces per claim. After a fight the character faces
  anywhere: the third win went unclaimed (`FindReward` steers by the trunk but
  did not reach the prompt; nothing was spent; the domain auto-exits).
- Expeditions: the map's 探索派遣奖励 entry opens the 冒险家协会 detail, so
  they are claimed at Katheryne. `Guild` reached the city; the walk to her is
  not built. The commission page read 0/4 with 原粹树脂消耗 0/120:
  condensed-resin claims do not count, so the 长效历练点 claim and her bonus
  need 120 original resin spent first (two crafts at the bench, another walk).

Live run, 2026-10-27 19:36–21:36 JST (the same helper all evening; the run ids
are under `~/.aliceloop/runs/genshin_daily/`):

- The retained helper survived every stopped run after the console fix; the
  game minimized itself once (full screen losing focus) and the elevated
  helper restored it before capturing.
- `Heal`: bars at 70–96 % read as hurt and the statue detour at 星落湖 walked
  into the lake; the stage then acted only for a fallen member (a short bar
  heals again since 2026-10-28, below).
- `Domain` / `DomainDoor`: a first 传送 click went unanswered on three panels
  (statue, domain, guild); each clicks once more. The IV row is picked by its
  推荐队伍等级 90 text; 继续挑战 restarts the same level, so the level is
  decided at the entrance only.
- Fights: with one macro per cycle the level III challenge took 45–100 s
  (the console's gated cycles had taken 2.5 minutes and lost at IV).
- `FindReward`: the wide centre band walked into the stairs' pedestal, the
  left strip matched a brazier at 40 and strafed into the arena's edge, a walk
  begun facing north went up the stairs' side; with the east lock, strict
  thirds and the nudge after strafes the walk reached the tree in 2 of 3 runs
  (one won challenge auto-exited unclaimed). Claims: condensed 3 → 2 → 1 (one
  per round, verified), 40 original resin once (200 → 160) before the owner
  ruled crafting first and the highest level only.
- Bench: a guessed bearing walked into a house and up its wall (`DropWall`);
  the map at its default zoom draws the city 100 px wide; BetterGI's community
  route reached Timaeus's bench on the first try (21:27). 浓缩树脂 ×2 crafted
  (resin 167 → 47, 60 each), condensed 1 → 3.

Rotation speed, 2026-10-27 22:00–22:45 JST (no run reached the fight):

- The level IV losses were speed, as the owner said: the evidence of the
  21:57 fight shows `CB.Gate` macros 19.8 s and 21.6 s apart against 11.4 s
  planned, while 迪奥娜's held shield lasts about 11.5 s (2.3 s per paw at
  talent level 6, five paws), so the party stood unshielded for half of every
  cycle. The cause was in the code: `win32.Foreground` embeds only the
  TargetDriver interface, so the console's `TimedMacro` was never reached and
  the 28 steps went through the console one by one at about 0.3 s each.
  `Foreground.TimedMacro` forwarded after one activation from then on; both
  the wrapper and the console path were removed on 2026-10-28, and
  `--native` sends the steps as down/up events itself.
- A press that lands during an animation the game does not cancel is dropped
  (迪奥娜 pressed E twice at 21:42: the switch to 八重神子 fell into her paws'
  recovery and the next E went to 迪奥娜). The rotation now verifies every
  switch on the HUD (`until Cur{n}`, the other three badges white, as
  BetterGI's `Avatar.Switch` does) and taps again every 500 ms; the dialog,
  the won state and red health are watched on every frame; the rotation
  repeats without a pipeline round; 桑多涅's charge is aimed at the nearest
  enemy health bar (`Enemy.Bar`: 1283 red pixels in the left bar of frame
  0017; the badges read 438/395/403 white against 0 for the active one).
- Through the console a frame cost about 0.5 s (capture 0.35 s, two small
  OCR crops), so a rotation was about 14 s there. The console path was
  removed on 2026-10-28: `bundle run --native` (frames measured overnight at
  about 50 ms a screencap and 86 ms in a fight, below; holds as down/up
  events) is the only path for this bundle and
  the one the ZZZ flash reflexes need, and
  `bundle run --native --entry Domain:150s --entry DomainDoor:480s ...`
  replaces seq.sh with one permission prompt per sequence.
- The live test did not happen: at 22:40 the `Glance` frame was 1920×1080 in
  the Serenitea Pot (the owner playing, the client no longer at 1600×900);
  at 22:43 the game was closed and the console's helper went with it.

Overnight run, 2026-10-28 02:30–05:00 JST (the elevated runner executing
queued `bundle run --native` requests; no prompt, no helper, no model):

- Frame cost, measured in `maa/maafw.log`: screencap 49–53 ms median
  (p90 59 ms); a screen signature 63–67 ms; the fight's observed macro ran
  652 frames in 55.8 s (86 ms a frame) with two OCR watches every 600 ms
  (66–67 ms each). FeatureMatch costs about 1 s per crop of three
  templates, so a step of the old three-strip FindReward took 5.4 s.
- The rotation (`CB.Gate`, about 11.2 s a run, every switch verified) won
  IV in 54–58 s at 02:37, 03:06 and 03:52 (each begun at full health after
  a statue) and at 02:48 (begun after the 02:37 win, with two heals on red
  health). HP carries over between
  challenges (继续挑战 heals nobody): a challenge begun with 桑多涅 red
  (02:56) or at 70 % (03:42, 奥黛塔 red within 20 s) ended on the
  red-health exit. Hence `LeaveAny` and a statue before every challenge.
  Whether the 4.2 s hold fires three beams is not observable: frames
  inside a macro are not saved.
- Switch verification failed eleven times in a row once (03:43, the switch
  to 八重神子 refused for 2 s each, the enemies cryo); a one-off so far.
- Readings fixed with data: the HP crops' slash read as 7; `[Enter`; the
  minimap over the domain's sky inside the arrow's bounds; a lone
  condensed "1" never detected (recognition-only crops); "?0" beside the
  craft panel's icon; slot 4's HP bar two rows high.
- The commission page read 4/4, 原粹树脂消耗 120/120 and 今日奖励已领取
  before the 05:00 JST reset: the game day's commission reward had been
  claimed. Crafting at 03:39 (resin 93 → 33) counted toward that day.
