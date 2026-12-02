# AliceLoop

**General low-latency GUI agent, compiled by an LLM.**

An LLM works the live screen and writes what it learns into a **recipe**: a
[MaaFramework](https://github.com/MaaXYZ/MaaFramework) pipeline plus the custom
nodes AliceLoop registers for screen classification, exact resource accounting,
guarded input, closed-loop navigation and blocker resolution. Maa's Tasker then
runs the recipe with no model in the loop, so a step waits for a frame and not
for a model, and the happy path costs $0. When a run is stuck, a configured
model may choose among the recipe's own recovery nodes and, if those do not
clear the blocker, operate the screen one step per call, all under a per-run
cap. A target needs only a window on Windows or an Android screen, with no SDK
and no access to its engine. Per-target knowledge lives in the recipe's data;
the engine does not change per target, and no input is ever recorded and
replayed.

What that line rests on today:

- **General:** the design is. The targets proved live are games on Windows, the
  Zenless Zone Zero and Genshin Impact dailies. The Aion 2 main-quest loop has
  completed one quest live and stopped in the next, and no non-game
  application has been tried.
- **Low-latency:** a run has no model round trip on its happy path. Pieces are
  measured ([design](docs/design.md#1-objective)), but there is no end-to-end
  comparison with an agent that calls a model every step.
- **Compiled by an LLM:** `aliceloop cook` is built and has ended `verified` only
  in $0 dry runs on the simulator; it has made no paid run. The recipes that
  pass live were written the same way by hand, in live sessions.

[Design](docs/design.md) describes the architecture and the
[direction decided on 2026-10-28](docs/design.md#9-direction-2026-10-28):
`aliceloop run GAME RECIPE` with a GUI launcher, and an agent harness
(`aliceloop cook`) that constructs recipes until they are verified live.
A [state-centred redesign](docs/state-design.md) (2026-11-12) proposes an
estimated game state under the recipes' decisions; the state, the shadow mode, the
regression gate and the Aion 2 rebuild are built, none yet run live ([adding a game](docs/new-game.md),
[the iteration](docs/iteration.md)); a [review](docs/state-review.md) lists what to improve next.

**Planned product direction (2026-11-02):** the
[voice companion, active learning and delegated play requirements](docs/companion-requirements.md)
describe Alice learning from shared play, player input, questions and tutorial
videos, then using verified skills for explicitly authorized tasks. These are
requirements, not shipped features; the workflows below describe the current app.
They also include a [Harness² integration experiment](docs/companion-requirements.md#harness2-integration)
for an optional background learning component, with AliceLoop retaining execution
control and independent validation. [Current to-dos](docs/todo.md) list the open
work, including the planned PP-OCRv6 model upgrade.

**Download:** [the latest release](https://github.com/portwatcher/aliceloop/releases/latest)
holds the Windows desktop binary `aliceloop-<version>-windows-amd64.exe` and
its `SHA256SUMS`. Nothing else is needed: on first start it installs the
MaaFramework runtime and its models itself, and later it finds and installs
newer releases ([Updates](#updates)).

## Quick start

The released binary ([Releases](https://github.com/portwatcher/aliceloop/releases),
Windows for now, see [Releases](#releases)): double-click
`aliceloop.exe` (or run a macOS or Linux binary built from source with no command) and the console window opens and
installs what AliceLoop needs at once, in the background: the official
MaaFramework release for the platform, its OCR models and the classifier
models recipes use, from GitHub, into `~/.aliceloop/runtime`. Until they are in place the console shows only that
installation and a 安装依赖 button ([The console](#the-console)); a later start
with everything present installs nothing. On Windows the same startup flow
also downloads and verifies the Interception input driver installer. Approve
Windows' administrator permission prompt, then restart Windows when the gate
asks; restarting the app before that never reinstalls the driver.

From source, it requires Go 1.27.3 or newer (MyGo, the desktop window's
library, needs it). Building requires no C/C++ compiler and no MaaFramework
installation. The terminal route builds once and installs the runtime itself:

```sh
CGO_ENABLED=0 go build -o aliceloop ./cmd/aliceloop
./aliceloop selftest
./aliceloop runtime install
```

Then a run is the game and the recipe. For Zenless Zone Zero (the CN PC
client; the path is your own):

```sh
./aliceloop run "D:/Games/ZenlessZoneZero Game/ZenlessZoneZero.exe" examples/zzz_daily
```

`run` finds the game's window or starts the game, waits for it, checks that it
shows one of the recipe's start screens, and runs the whole daily from the
recipe's manifest. The path is remembered, so later runs pass `-` for it:
`./aliceloop run - examples/zzz_daily`. The Genshin Impact daily runs the same
way with `examples/genshin_daily` and `YuanShen.exe` (see
[Examples](#examples) for what each has been verified to do).

`selftest` runs the offline checks: a navigation leg in the simulator, the
built-in menu chain's validation and pipeline generation, and every recipe under
`./examples`. `runtime install` downloads the official MaaFramework release and
its OCR models, the same installation the console runs; a recipe needs them to
run. `run` and `cook` do not install anything: without the runtime they stop
and say to run `aliceloop runtime install`.

Without a terminal, start AliceLoop by double-clicking `aliceloop.exe` (or
running the macOS or Linux binary with no command): a window titled AliceLoop
opens with the console, installs the runtime the first time, where 运行 (Run) starts a recipe, 配方库 (Library)
imports and lists recipes and 烹制 (Cook) cooks one
([The console](#the-console)). Closing the window stops AliceLoop.

To make a recipe of your own, run `aliceloop cook` in a new, empty directory
on a terminal: type what the recipe should do, paste or drag in what helps (a
recipe to start from, a task file, screenshots, the game's `.exe`), confirm the
budget and watch it work ([Cook a recipe](#cook-a-recipe)). It spends money on
model requests and drives the game; `aliceloop cook --dry-run` shows the same
flow at $0 on the simulator.

## Commands

| Command | Behavior |
| --- | --- |
| `run GAME RECIPE [flags]` | Find or start the game and run the recipe's entries through Maa's Tasker over one connection, writing the evidence; a configured model may only choose a recovery node when the run is stuck, capped per run; `--provider NAME` picks the provider profile it uses ([Running a recipe](#running-a-recipe), [Configuration](#configuration))  A recipe with `self_calibrate` first turns the camera one whole circle to measure its mouse gain and confirms or updates the machine's calibration profile; `--self-calibrate=false` skips it ([docs/selfcal.md](docs/selfcal.md)) |
| `recipe check DIR` | Validate a recipe: the manifest, references, parameters, attachment digests and the generated pipeline |
| `recipe generate DIR` | Validate a hand-edited `recipe.json` and regenerate `pipeline/<name>.json` from it |
| `recipe pack DIR [-o FILE.zip]` | Check a recipe and zip exactly its recipe files (default `NAME.zip`) |
| `recipe install FILE.zip [--force]` | Check a packed recipe and install it as `~/.aliceloop/recipes/<name>/`; `--force` replaces an installed one of that name |
| `recipe list` / `recipe remove NAME` | List the installed recipes (game, window, entries, install time) or remove one |
| `desktop` | The console in a native window, also what `aliceloop` alone (or a double-click) runs; closing the window exits. Without a webview or a display it serves the console as `serve` does ([The console](#the-console)) |
| `serve [--port 7788] [--no-browser]` | The local console on `http://127.0.0.1:7788` (Run, Library, Cook, Map and Settings pages) in the system browser, for headless hosts; `--no-browser` opens none ([The console](#the-console)) |
| `locate MAP (--window TITLE \| --frames DIR) [--hud FILE] [--hfov DEG] [--width PX] [--max-keypoints N] [--seconds N] [--interval-ms N] [--server URL] [--out FILE]` | Localize a game window's frames (or a directory of frames, in name order) in a 3D route map through the local model service and log each fix to `~/.aliceloop/maps/<MAP>/live/`, which the Map page draws live; it captures and sends no input. Needs `model_python` and a map with `loc/` ([The console](#the-console), [docs/video-route.md](docs/video-route.md)) |
| `sight MODEL (--window TITLE \| --frames DIR) [--conf C] [--provider NAME] [--seconds N] [--interval-ms N] [--save DIR] [--save-every-ms N] [--server URL] [--out FILE]` | Run a detector (an ONNX model, by name under `~/.aliceloop/sight/models/` or by path) on a game window's frames, or on a directory of them, through the local detection service, and log each frame's boxes with the round trip's time and the model's to `~/.aliceloop/sight/live/`; it captures and sends no input. `--save` keeps frames for the detector's next training. Needs `model_python` with numpy and onnxruntime ([docs/sight.md](docs/sight.md)) |
| `calibrate MAP --window TITLE --plan FILE [--hud FILE] [--hfov DEG] [--server URL] [--out FILE] [--save GAME]` | Measure what each control input does in the game: for every test in the plan (relative mouse moves, key holds), localize in the 3D route map before and after it and log the displacement, the turn and the mouse pixels, turning each mouse test back afterwards; it waits for the game window to be in front. The mouse's pixels per degree of yaw and pitch feed `follow`; a test that only turns the view also prints the camera's arm behind the actor ([docs/follow.md](docs/follow.md)) |
| `follow MAP (--window TITLE \| --frames DIR) --from S [--to S] [--swim FROM:TO]... --yaw-px N --pitch-px N [--hold] [--sprint KEY] [--hud FILE] [--hfov DEG] [--seconds N] [--stop-key F8]` | Repeat a stretch of a route map's walkthrough in the game window: turn the camera smoothly to the view the video's author had at each point, a little ahead, with the forward key down (and the sprint key on straight stretches), localizing every frame; `--hold` only aligns the view. F8 stops it; the run's timeline and frames go to `~/.aliceloop/runs/follow/`. `--frames` replays recorded frames without input. The route followed is the actor's path, not the camera's: the camera's arm behind the actor is measured from the route, and the player's arm over the author's from the run's own fixes unless `--arm-ratio` gives it ([docs/follow.md](docs/follow.md)) |
| `combat --window TITLE --spec FILE [--fight --yaw-px N] [--hfov DEG] [--seconds N] [--stop-key F8]` | Read what a fight reads from the game window twice a second, without input: whether an enemy is selected, where its overhead bar is, the health left and each skill slot's brightness, to set an `AliceCombat` spec's boxes and thresholds; `--fight` fights one fight without a recipe ([docs/combat.md](docs/combat.md)) |
| `rehearse RECIPE_DIR (--video FILE [--from S --to S] \| --frames DIR \| --decisions RUN) [--every 2] [--node NAME] [--judge --threshold 6 --notes FILE --budget-usd 2] [--baseline RUN] [--out DIR]` | Rehearse a recipe on a walkthrough video without the game: every sampled frame goes to the recipe's dispatch node in Maa, which records the state a run would take and what it would do; `--judge` has the configured model score those decisions in batches, frames under the threshold being findings, and `--baseline` reuses an earlier rehearsal's scores for unchanged decisions and compares. `--decisions RUN` judges an earlier rehearsal's decisions again without deciding (another judge). Output in `~/.aliceloop/runs/rehearse/` ([docs/rehearse.md](docs/rehearse.md)) |
| `shadow RECIPE_DIR --window TITLE [--every 0.2] [--seconds N] [--save-every 1] [--out DIR] [--stop-key F8]` | Run a recipe beside the player without sending any input: every frame of the game window updates the recipe's state and goes to its dispatch, which records the state it would take; the output is a rehearsal's, with the state's raw readings and a state report to set thresholds from live frames. Output in `~/.aliceloop/runs/shadow/` ([docs/shadow.md](docs/shadow.md)) |
| `regress RECIPE_DIR --set FILE --frames DIR [--min 0.97] [--baseline RUN] [--out DIR]` | The regression gate: the recipe decides a labelled set's frames as a rehearsal does, the decisions and the state's fields are scored against the labels, each frame wrong is traced to the first layer wrong on it (a field the decision depends on, or the decision), and a baseline says what broke; it fails under the gate or on anything broken ([docs/iteration.md](docs/iteration.md)) |
| `version` | Version, platform, and supported drivers; a build from source reports `0.0.0-dev` |
| `update [--check]` | Look for a newer release on GitHub and, without `--check`, download it, check its SHA-256 and put it in place of this executable ([Updates](#updates)); a build from source only reports |
| `doctor` | ADB devices, the MaaFramework runtime loaded through the binding, OCR models, classifier models, and configuration status: the provider profile in use and one line per other profile; never prints keys |
| `runtime install [--dir PATH] [--no-ocr] [--no-models]` | Download the official current MaaFramework release, verify its published checksum when supplied, safely extract it, install the `MaaCommonAssets` OCR models unless `--no-ocr` is set, and the classifier models (checked against pinned SHA-256 digests) unless `--no-models` is set |
| `sandbox [status\|up\|down] [--name NAME] [--port 5555]` | Inspect, start, or stop a containerized Redroid Android target via Docker and connect ADB |
| `cook [RECIPE_DIR]` | On a terminal with no task: the interactive flow, a prompt box that takes pasted or dragged files, the budget, then the running cook ([Cook a recipe](#cook-a-recipe)). `RECIPE_DIR` defaults to the current directory |
| `cook [RECIPE_DIR] --task FILE \| --prompt TEXT [--provider NAME] [--attach PATH]... [--game PATH] [--resume [--session ID]] [--budget-usd 5] [--max-tool-calls 200] [--max-inputs 60] [--timeout 2h]` | Cook a recipe with a model until it is verified live, under mandatory caps, without prompts (`--answers FILE` answers questions); it calls the active provider profile's model (`--provider NAME` another one for this cook), launches the game and sends it input |
| `cook --dry-run [RECIPE_DIR]` | The whole cook loop at $0: a scripted model cooks the simulator's menu chain through Maa's OCR and Tasker; on a terminal through the interactive flow |
| `import bettergi --scripts DIR --out DIR [--map DIR] [--combat DIR]` | Convert a local bettergi-scripts-list checkout into an attachment pack: routes, the Teyvat map frame, combat macros and a report of which routes can run ([details](docs/bettergi_import.md)) |
| `selftest [DIR...]` | The offline checks above, or the recipe directories given; nonzero exit on failure |
| `bench [--suite run\|cook-dry\|cook] [--scenario NAME]... [--seeds N] [--baseline FILE] [--tolerance 0.1]` | Score the engine (or the scripted cook) on the simulator's scenarios under seeded perturbations and write comparable results; needs the Maa runtime and a CJK font (exit 2 without them), exits 1 on a regression ([Benchmark](#benchmark)) |

## Recipes

A recipe is a directory that Maa loads as a resource: `pipeline/<name>.json` for
Maa's Tasker, `image/` for templates, the per-game attachments (routes, map
frames), and `recipe.json`, from which the pipeline is generated and which pins
every attachment by SHA-256. `recipe.json` also carries the manifest, which
determines everything `run` does:

- `game`: `id` (lowercase, digits, underscores), `title`, `window_title` (a
  substring of the visible title), `process_name` (the executable's file name;
  a window of another process, such as a browser tab titled like the game, is
  not the game), `language`, `platform` (`windows` or `android`),
  `start_screen` and `other_start_screens` (the catalog screens the first entry
  may start from) and `elevated` (the game runs as administrator).
- `entries`: the ordered sequence a run executes. Each is `{name, description,
  timeout, optional, skip_when, repeat}`: `name` is a node, `timeout` a duration
  such as `5m`, and an optional entry that fails does not stop the sequence.
  Conditions are recognition nodes of the recipe, judged on a fresh frame
  between entries without input: a `skip_when` hit skips the entry, and
  `repeat: {until, max, from}` runs the entry again — or, with `from`, the block
  from the nearest earlier entry of that name through this one — until the
  `until` node hits or `max` (at most 20) passes ran. A condition node must be
  recognition-only (`DoNothing`, no `next` or `on_error`, not `DirectHit` or
  `AliceDecide`); its own `inverse` applies. Repeat blocks may not overlap.

The Genshin daily uses both: the crafting-bench chain carries `skip_when:
Cr.NoCraft` (five condensed resin on the open map, or too little resin to
craft), and the challenge block repeats until `Rs.Spent` (nothing left to claim
with on the domain's result page).

A recipe is cooked by `aliceloop cook` (below) or written by hand: the two
examples were, through their generators (`examples/*/gen/generate.py` writes
`recipe.json`); after editing one, run `recipe generate DIR`. `recipe check` and every run refuse a pipeline edited by
hand. A recipe declares the client size its pixels belong to as `client_size`; a
window of the same aspect ratio at another size, such as a borderless full
screen, is scaled to it, and another aspect ratio is refused.

**Packaging.** `recipe pack DIR` zips `recipe.json`, the generated pipeline,
`image/` and the attachments, nothing else (no generator, no evidence).
`recipe install FILE.zip` refuses absolute paths, `..` and backslash names,
links, files that are not the recipe's and archives over 1 GiB, checks the
extracted recipe, and installs it under its name; `run` then takes the name
(`./aliceloop run - zzz_daily`) or the zip itself, which it unpacks to a
temporary directory for that run.

Maa provides OCR, template/feature/color matching, image classification,
input actions, `next`, `[JumpBack]` handlers, `on_error`, timeouts, rate limits
and hit limits. A `NeuralNetworkClassify` node names a classifier model and the
classes that hit: `{"type": "NeuralNetworkClassify", "classify": {"model":
"zzz_flash", "expected": ["yellow"]}}` (optional `roi`, whole frame without;
optional `labels`, by default those of the model AliceLoop installs). It hits
when the model's top class is an expected label, with no score threshold (Maa
softmaxes the model output again, so a confident class of three scores about
0.58). The model is not part of the recipe: `runtime install` puts it under the
runtime's resource directory, and `run` refuses a recipe whose model is
missing.
AliceLoop registers these custom nodes once the Maa runtime has loaded:

| Node | Kind | Purpose |
| --- | --- | --- |
| `AliceScreen` | recognition | Classify the frame against the recipe's screen catalog; `unknown` is a real state, ambiguity never matches |
| `AliceCompare` | recognition | Exact decimal comparison of current numbers; unknown never matches. With `previous`, a number against its own readings by the node over a recent window: fell (`lt`) or rose (`gt`) |
| `AliceHeading` | recognition | The facing a HUD marker (a minimap arrow) shows, in degrees clockwise from up, as a number reading |
| `AliceBearing` | recognition | Bearing, distance or signed turn between two boxes on the frame (a map's player marker and an icon), as a number reading |
| `AliceState` | recognition | Update the run's estimated state from the frame (the recipe's `state` block: readings with their own rates and preconditions, typed fields with estimators and expiry) and hit when a condition on it is true; an unknown or stale field never makes it hit ([docs/state-design.md](docs/state-design.md)) |
| `AliceDecide` | recognition | Choose among eligible next candidates; two or more eligible go to the run's capped model fallback, and without one the node misses; a lone candidate is taken unless it is marked `alternative` |
| `AliceRequire` | action | Authorize and locate one click, key, finite key hold (`hold_ms`), relative mouse `move` or timed key `macro` on a fresh frame; a macro may be observed while it runs (`watch` nodes stop it or tap a reflex key, `repeat` runs, a switch verified `until` a node hits, an `aim` at a node's box); refuse avoided labels and ambiguous targets |
| `AliceSnapshot` / `AliceVerifyDelta` | action | Record exact decimals before spending and verify the exact change afterwards |
| `AliceCombat` | action | One fight inside the action: faces the selected enemy with small mouse moves, walks in while a recipe node reads it far, uses the ready skills in the recipe's order (a slot's icon brightness), drinks below a health share, leaves a target the recipe does not want alone unless it hits, and one it forbids alone even then, can wait for a hit (a defence), ends when nothing is left. With a `fight` block in place of `combat`, the fight runs on the newer engine (`pkg/fight`) by the recipe's top-level `combat` block: what the game does itself (selects a target when the character attacks, a rotation macro on one held key, walking in) and the conditions on the recipe's state the fight reads; explicit phases, presses confirmed by their effect, a kill counted only with evidence; tested in a simulated game, not yet in a live one ([docs/combat.md](docs/combat.md)) |
| `AliceNavigate` | action | One closed-loop navigation leg along a coordinate route, localized by HUD coordinates or by a north-up minimap registered on a world map; or along a 3D route map's walkthrough (`map3d`, `map_route`), with steering `follow` repeating the author's views ([docs/follow.md](docs/follow.md)); or at a marker the game draws on the screen (`hud_marker`) |
| `AliceResolve` | action | Hand a blocker to the resolver chain; the default pauses, notifies and resumes when the screen changes |

Conditions in `AliceRequire` and the numeric nodes use one grammar
(`pkg/cond`): string predicates, regular expressions, exact decimal comparisons,
`all`/`any`, and input guards that need positive current evidence on every
satisfying path. [The contract](docs/contract.md) (R) defines `recipe.json`
field by field and every node type the validator accepts;
[design §8](docs/design.md#8-recipes-on-maaframework) gives every node's
parameters, the reasons and the known gaps.

## Cook a recipe

`aliceloop cook` gives a model the task and a set of tools, and lets it write
the recipe the way the examples were written by hand: it asks for the game's
executable (stored per game in `~/.aliceloop/games.json`), launches the game,
finds its window, takes screenshots, reads them with Maa's OCR and matchers,
writes nodes with `recipe_patch`, confirms them with `test_node`, and runs one
entry at a time live with `run_entry`, reading the evidence and repairing the
data until every entry has passed from the start screen. It never writes a
pixel value it has not measured on a live frame; an unmeasured value must be
recorded as an assumption, and a recipe with open assumptions is not
verified. The cook ends `verified`, `capped`, `engine_gap` (something no node
provides) or `stopped`, and writes `cook.json` next to `recipe.json`. Its
tools, gates, measurement rule, caps and done criteria are the C part of
[the contract](docs/contract.md#c1).

There are three ways to start, all the same harness:

- **In the console (the main path).** Open AliceLoop (a double-click, or
  `aliceloop`) and go to 烹制 (Cook): type what the recipe should do in the
  big box, drop the files that help onto it (reference screenshots, a route,
  a task text, a recipe to derive from; paste works too, including a
  screenshot from the clipboard or a path copied from Explorer), pick the
  game's executable, check the caps and the cost line, and start. The chat,
  the model's questions, the spend meter and the recipe preview follow on the
  same page, and the verified recipe installs into the library from there.
  On 配方库 (Library), 派生 (derive) on a recipe opens the same page with that
  recipe as the base. Details under [The console](#the-console).
- **Interactive terminal.** `aliceloop cook` on a terminal (Windows Terminal, conhost;
  in Git Bash's mintty run it as `winpty aliceloop cook`) opens a prompt box:
  type what the recipe should do (Enter starts, Shift+Enter, Ctrl+J or a
  trailing `\` adds a line). Paste or drag files onto it to attach them; each
  is listed under the box, and Backspace on an empty box removes the last.
  Then pick the game's executable (the one remembered for the game is
  offered), confirm the budget under the cost warning, and watch: one line per
  tool call with the spend and caps so far, the model's questions asked
  inline, and at the end the status and where the recipe and session are.
- **Flags.** `aliceloop cook DIR --prompt "..."` or `--task task.txt`, with
  `--attach PATH` (repeatable) for files and `--attach RUN_ID` for a run's
  evidence, runs without prompts; questions go to the terminal or to
  `--answers FILE`.

`RECIPE_DIR` (the terminal's) is optional and defaults to the current
directory; the console asks for a name instead and keeps the recipe in
`~/.aliceloop/drafts/<name>`, or takes a directory under 保存位置. A directory
holding `recipe.json` is continued or extended; an empty directory, or a path
that does not exist yet, receives a new recipe named after the directory; a
directory with other files and no `recipe.json` is refused.

Derive a recipe by attaching an existing one (its directory, a `.zip` that
`recipe install` accepts, or an installed recipe's name) and saying what to
change: "everything the same, change the route to the Liyue domain", or
"change the team and the rotation". The base is copied into the new
directory under the new name, the model is told it derives, and the done
criteria are the same as for a new recipe: nothing of the base's
verification carries over, so the model re-confirms the untouched nodes
with `test_node` and `run_entry` instead of re-measuring them.

Revise a recipe from a run by attaching the run's evidence: its directory
(`--attach ~/.aliceloop/runs/zzz_daily/<run id>`) or its id alone
(`--attach <run id>`, looked up under `~/.aliceloop/runs`), pasted or
dragged into the terminal flow the same way. Cook into the recipe's own
directory to fix it in place, or attach the recipe as well to derive the
revision as a new recipe. The model's first message carries the run's
digest: when and on which game it ran, the start check, every entry pass
with its outcome, and for each failed pass the node, its kind, the reason,
the last frames AliceLoop judged and the ids `read_evidence` takes
(`<run id>` for the run's record and start check, `<run id>/<NN>-<entry>-<pass>`
for one pass). The run's `recipe_digest` tells it whether the run used this
very `recipe.json`. The judged frames were captured from the game by
AliceLoop's controller, so `ocr`, `template_match` and `test_node` measure
and confirm on them as on a screenshot; nothing of the run's outcome counts
as verified, so every entry must pass again live in the cook. The evidence
is read where it is (nothing is copied), and the session and `cook.json`
record it as `imported_runs`. In the console, 修订 (revise) on a Library
recipe with a last run, or 用这次运行修订配方 under a failed run on the Run
page, opens 烹制 with the recipe as the base and the run attached, and the
task prefilled with where the run failed; the revision is cooked as a new
recipe (named `<name>_2` until renamed), and the original stays as it is.

For a game whose HUD prints no coordinates, the cook can stitch the game's
own full-screen map into the recipe's world map, fit the map frame from
landmarks and probe the minimap localizer before writing a navigation leg
([harness.md](docs/harness.md#maps)).

Attachments are typed by what they are (a base recipe, a run, a text, a
reference image, the game's `.exe`, any other file);
[contract C6](docs/contract.md#c6) says what the cook does with each.

**It costs money and drives the game.** Every model request goes to the
configured endpoint (any OpenAI-compatible one, see [Configuration](#configuration))
and is reserved on a spend ledger first, or, with `llm_provider: claude_code`
or `codex`, to the local coding agent's CLI, whose subscription quota is the
cost and which the ledger does not meter (the budget is still required and
never reached; the interactive flow's budget step says so, and the other caps
hold);
the cook launches the game and sends it single clicks, keys, wheel turns,
key holds and drags (a map's pans) while exploring (each after an OCR of the frame that refuses avoid
labels such as purchases, and only once the start screen was seen), and runs
the recipe's entries, which send whatever input the recipe says. Run it while
you can watch: each tool call prints one line with the spend so far, and Ctrl-C
stops at once.

Caps are mandatory and have defaults ([contract C7](docs/contract.md#c7)):
`--budget-usd 5`, or `budget_usd` when configured (the session's own ledger
in its directory, across resumes; `--spend-ledger PATH` uses a shared
cumulative one instead), `--max-tool-calls 200`, `--max-inputs 60` and
`--timeout 2h`. A session lives in `~/.aliceloop/cooks/<recipe>/<id>/`;
`cook RECIPE_DIR --resume` continues the newest one after a cap, a stop or a
crash (sessions of the former `aliceloop build` under `~/.aliceloop/builds`
are found too), and a larger `--budget-usd` extends it. A full game daily costs
far more than the default budget (see the estimates in
[harness.md](docs/harness.md#11-cost)); start with one entry and a small budget.

`aliceloop cook --dry-run`, or the console's 演练 (dry run) checkbox, shows the
whole loop at $0: a scripted model on a loopback server cooks the simulator's
menu chain through Maa's OCR and Tasker (the runtime and a CJK system font are
needed) and ends `verified`; on a terminal it goes through the interactive
flow with the task prefilled. The script follows its own steps: it ignores the
task, derives nothing and takes no reference images (its frames are
`img-0001` onwards); the console's dry run still passes text and file
attachments through the harness and asks the executable question on the page
when no game was picked. The [contract](docs/contract.md) lists the tools,
the measurement rule and the done criteria; the
[harness design](docs/harness.md) the mechanics and what is verified offline.

## Running a recipe

```sh
./aliceloop run GAME RECIPE
```

`GAME` is the game's executable, or `-` for the path remembered for the
recipe's `game.id` in `~/.aliceloop/games.json` (a path given is remembered).
`RECIPE` is a recipe directory, an installed recipe's name or a `.zip`.
What a run checks, does and never does is the N part of
[the contract](docs/contract.md#n1); in order:

0. **Check the prerequisites.** Before it touches the game, `run` loads the
   recipe, checks that the MaaFramework runtime loads and the OCR models and
   the classifier models its classify nodes name are present (the checks
   `doctor` and the console's gate show), and that the
   recipe's controller can be used here: `--adb` and `adb_path` for an
   `android` recipe, and the Interception keyboard/mouse driver for Windows.
   A failure exits with one message naming the fix (`aliceloop runtime
   install`, or 安装依赖 in the console); nothing is started, no permission
   prompt appears and no path is remembered. The console's Run refuses with
   the same message.
1. **Find or start the game.** `run` looks for a visible window whose title
   contains `game.window_title` and whose process is `game.process_name`. With
   none, it starts `GAME` from its own directory — as administrator when
   `game.elevated` is set and AliceLoop is not elevated, which shows Windows'
   permission prompt — and waits up to `--launch-timeout` (3 minutes) for the
   window and for its client area to have the recipe's aspect ratio.
2. **Connect.** The Windows controller is AliceLoop's
   Win32 driver; for an elevated game it starts the elevated helper, which shows
   a second permission prompt unless AliceLoop itself runs as administrator.
   Windows declines a prompt nobody answers within about two minutes, so approve
   both at the PC. An `android` recipe uses Maa's ADB controller with
   `--adb SERIAL`. The platform selects its controller; `--controller` has
   been removed.
3. **Check the start screen.** Before any input, fresh frames are classified
   with the recipe's screen catalog until one shows `start_screen` or one of
   `other_start_screens`. A game still loading may take until the launch budget
   ends (20 seconds when it was already running); after that the screen is a
   blocker for the resolver chain.
4. **Run the entries** in order through the one connection, honouring each
   entry's `timeout`, `optional`, `skip_when` and `repeat`. Nothing about the
   sequence is given on the command line.

On Windows, **Pause** (Pause/Break) pressed anywhere, the game in the
foreground included, stops a run as Ctrl-C does in its terminal: the task
is stopped and every held key and button released, and the run records
"stopped by the Pause hotkey". It fires with Shift, Ctrl or Alt held too (a
recipe holding one does not block it). While a run lasts no other program
receives that key. An elevated game in the foreground keeps keys from every
unelevated process (Windows' UIPI; measured with Aion 2), so for such a
game the elevated helper reads the key itself: input stops there at once,
held keys are released and the run ends. `stop_hotkey` in `config.yaml` (or `ALICELOOP_STOP_HOTKEY`)
picks another, such as `Ctrl+Alt+End` (modifiers Ctrl, Alt, Shift, Win and
a letter, a digit, F1–F24 or a named key), or `off`; Ctrl+Shift+F12 is
Aion 2's immersion mode. When another program holds the key the run says
so at its start and goes on without it.

A blocker no resolver handles stops the run (`--stop-on-blocker`, on by
default); `--stop-on-blocker=false` pauses instead, notifies, and resumes when
the screen changes ([contract N6](docs/contract.md#n6)). The run writes its
evidence to `~/.aliceloop/runs/<recipe>/<run id>/`: `run.json` with the
`recipe_digest` of the `recipe.json` that ran, the start check and every
entry pass, and under `entries/<NN>-<name>-<pass>/` each pass's events, the
frames AliceLoop nodes judged, Maa's log and the task's node details
([contract E1, E2](docs/contract.md#e1)).
Screenshots can contain account information; keep this output private.
A failed run's directory, or its id, attached to `aliceloop cook` revises the
recipe from what the run observed ([Cook a recipe](#cook-a-recipe)).

Development flags: `--entry NAME[:TIMEOUT]` (repeated) runs those nodes instead
of the manifest's entries, from any screen (no start check), each capped by its
own timeout or `--timeout`; `--evidence-root PATH` moves the evidence.

`--queue DIR` keeps the process and, with the native controller, its connection
after the `--entry` sequence (which may be omitted) and runs request files
posted to `DIR` in filename order, once a second, without another approval. A
request `<name>.json` is `{"entries": ["Domain:150s"], "stop_on_blocker": true,
"stop_app": false, "quit": false}`; write it under another name and rename it,
so it is never read half-written. Each request reloads the recipe, runs its
entries as one sequence, writes `<name>.result.json` (the request, the run
reports, `error`, `started`, `ended`) and deletes the request; a request whose
result file exists is skipped. A failed sequence is an ordinary result; a lost
connection ends the queue. `stop_app` (native controller only) terminates the
game through the native driver, the helper for an elevated game, after the
entries and ends the queue; `quit` ends it leaving the game running.

## The console

`aliceloop` alone, a double-click on the binary, or `aliceloop desktop` opens
the console in one native window titled AliceLoop: the console's server starts
on a free loopback port and a [MyGo](https://github.com/egoist/mygo) window
shows it in the operating system's webview (WebView2 on Windows, WKWebView on
macOS, WebKitGTK on Linux), which MyGo loads without cgo. The window remembers
its size and position. Closing it stops the runs and cooks and exits. Where no
window can open (no WebView2 Runtime, WebKitGTK missing, or a Linux host
without `DISPLAY` or `WAYLAND_DISPLAY`), it says so and serves the console in
the browser on port 7788 as `serve` does.

On Windows the window needs the Microsoft Edge WebView2 Runtime (Windows 11 and
current Windows 10 have it). Where it is missing, a message box says so before
any window exists and offers Microsoft's Evergreen Bootstrapper: 是 (Yes)
downloads it from `go.microsoft.com`, checks its Authenticode signature, runs
it and then opens the window; 否 (No), or a bootstrapper that cannot be
fetched (its [download page](https://developer.microsoft.com/microsoft-edge/webview2/)
opens instead), serves the console in the browser. macOS always has WKWebView;
on Linux, install WebKitGTK from the distribution.

`aliceloop serve` serves the console on `http://127.0.0.1:7788` and opens it in
the browser; `--port` and `--no-browser` change that, for headless hosts and
remote use through a tunnel. Either way the console listens on loopback only
and refuses requests whose host is not a loopback name or whose `Origin` is
another site, so a web page cannot drive the game through it; the window is a
page of that same server and gets no other access. Its pages are in Chinese,
with the CLI's terms (recipe, entry, node, screen) where they name the same
things. Runs and cooks start inside the console process through the same code
as the CLI; closing the console (the window, or Ctrl-C in `serve`'s terminal)
stops them.

On Windows the released `aliceloop.exe` is linked with `-ldflags=-H=windowsgui`
(as the cross-compile and release jobs build it), so a double-click opens no console
window. Typed into a terminal, the same binary attaches to that terminal's
console and prints as usual, with one trade-off: cmd.exe and PowerShell do not
wait for a GUI-subsystem program, so the prompt comes back at once and the
output follows it, and `%ERRORLEVEL%` or `$LASTEXITCODE` does not carry its
exit status. Redirected or piped (`aliceloop run … | Tee-Object run.log`,
`start /wait`), the shell waits and gets the exit status. A plain `go build`
gives a console binary that behaves as a terminal program throughout, but
opens a console window beside the console's window when double-clicked.

**Dependencies.** Each start of the console, window or `serve`, checks the
MaaFramework runtime (the manifest's version directory complete at its recorded
file sizes, and the library loading in the console's process) and the OCR
models, which takes milliseconds, and installs in the background whatever
fails the check. While a required one is missing or installing, every page
shows one panel above its content: the dependencies with each check's result
and version, the running installation's progress (stage, file, bytes), the
last error, and 安装依赖 (Install dependencies), which runs the same
installation and is disabled while one runs. The page behind it is inert and
dimmed, and the server refuses runs and cooks with HTTP 503 meanwhile. When
the checks pass, the panel goes and the page is usable, with no reload or
restart. A failed installation (offline, a download error, a full disk) keeps
the panel with its error and the button to retry; a download resumes where it
stopped. Each page load checks again, so a runtime damaged while the console
runs shows at once. The webview is listed too, as optional: the console never
installs it, since it is already showing. The API is `GET /api/deps` (the
checks, whether an installation runs, its progress and last error),
`POST /api/deps/install` (idempotent; a second call joins the running one) and
`GET /api/deps/events` (the same state as server-sent events).

- **运行 (Run)** picks an installed recipe or an example, takes the game's
  executable once per `game.id` (a typed path, checked to exist and remembered
  in `games.json`; the browser cannot open a file dialog for an arbitrary
  path), and starts the run with the blocker policy of `--stop-on-blocker`. The
  page shows the entries with each pass's outcome as it happens, the evidence's
  events as they are written, the latest judged frame with its classified
  screen, and a blocker notice that says when the run waits for the screen to
  change. 停止 (Stop) does what Ctrl-C does to `run`: Maa's tasker is stopped
  and held input released. One run at a time; a second start is refused with
  the running run's id. A run that ended failed shows 用这次运行修订配方
  (revise the recipe from this run), which opens 烹制 with the recipe and the
  run's evidence attached.
- **配方库 (Library)** lists the installed recipes and the examples (the
  `examples/` directory next to where the console was started) with game,
  window title, platform, client size, entries, install time and last run;
  imports a zip (the same checks as `recipe install`, which refuse traversal,
  links and foreign files), exports one and removes an installed one. 派生
  (derive) opens 烹制 with that recipe attached as the base and the prompt
  focused. The last run column names where the run failed (entry, pass,
  node and reason), and 修订 (revise) opens 烹制 with the recipe as the base,
  that run's evidence attached and the task prefilled with the failure
  ([Cook a recipe](#cook-a-recipe)). It also edits the remembered game paths.
- **烹制 (Cook)** makes a recipe in two stages. The first follows the
  terminal flow's order: **1** what the recipe should do, in one large box,
  with the attachments as chips under it, each showing the kind the console
  typed it as (基础配方 base recipe, 运行证据 run evidence, 任务文本 task text,
  参考图 reference image, 配方文件 file for the recipe) and a remove button; **2** the game's
  executable, offered from the remembered games (`games.json`, the base
  recipe's game first), typed as a path, or left for the model to ask in the
  chat; **3** the caps (budget, tool calls, inputs, minutes) with a line that
  names the model a real cook would use and what it costs (per token up to the
  budget, a coding agent's subscription the ledger does not meter, or
  simulated in a dry run), and the 演练 (dry run) checkbox. 保存位置 (where)
  is folded away: the recipe name follows the base recipe (`<base>_2`) or the
  first words of the prompt until edited, the draft is
  `~/.aliceloop/drafts/<name>`, and an absolute directory can replace it; the
  line says whether that is a new recipe, a continued one or refused (the
  terminal's directory rules). Beside it, 继续 (continue) lists the recent
  sessions under `~/.aliceloop/cooks` and the former `builds` with their
  state, task and spend; 继续 there continues one with its own task and
  attachments under the caps of step 3. **A real cook calls the configured
  model, which is billed, launches the game and sends it input**; the page
  asks for confirmation first.

  Attachments come in four ways. **Drop** files or folders anywhere on the
  start panel; a folder that holds `recipe.json` is a base recipe, any other
  folder becomes one attachment per file. **Paste** into the box: a
  screenshot from the clipboard, files copied in Explorer where the browser
  hands them over, or local paths as text (one per line, quoted or
  `file://`). **添加文件… / 添加文件夹…** pick files or a folder. **按路径添加**
  takes paths or an installed recipe's name, one per line. In a browser a
  dropped or picked file arrives without its path, so the page uploads it into
  `~/.aliceloop/drafts/.staging/<stage>/<item>/` (256 MiB a file, 1 GiB and
  10000 files per cook, names under the install rules: no `..`, absolute,
  backslash or device names, and no links) and the console types it there
  with the terminal's rules; a `.zip` is accepted only as a packed recipe.
  A game's `.exe` is never uploaded: type its path or pick a remembered game.
  In the desktop window the window itself reports a drop's real paths, so
  nothing is uploaded, a dropped `.exe` becomes the game, and the file buttons
  open the native file dialog. Staged files stay for 14 days.

  A base recipe (from a drop, a path, or 派生 on the library) is previewed
  before the cook starts: its name, game, node count, entries and screens.
  The second stage is the cook itself, with 新的烹制 (new cook) to go back:
  the chat on the left, with each model turn, each tool call with a one-line
  summary that expands to its arguments and result, the images it produced,
  the spend and cap meter, the questions with answer forms (the executable
  question takes a path the console checks), a screenshot upload (stored as a
  non-live image the model can `ocr` and `test_node`, which measures nothing)
  and Stop, which ends the cook at once even while a tool waits in Maa's
  native code (the abandoned call is left to finish;
  [docs/harness.md](docs/harness.md#2-the-loop)); the recipe preview on the right, as saved: the done criteria still
  open, the screen catalog, a session frame with the screens' signatures and
  the nodes' ROIs drawn over it, each entry's and node's verification, the
  assumptions, and downloads of `recipe.json` and the zip, or installing it
  into the library. A dry run's files last until the console exits.
- **地图 (Map)** draws the route maps built offline from walkthrough videos
  ([docs/video-route.md](docs/video-route.md)) with three.js, which ships in
  the binary (`internal/webui/static/vendor/three`, MIT): the sparse point
  cloud (its own colours brightened, by route segment, or by height), the
  reference camera route by segment with its headings, overlays such as the
  frames of another video registered into the map, and a replay along the
  route that the view can follow. A map is the directory
  `~/.aliceloop/maps/<name>/`, holding `map.json` (route, segments, overlays,
  notes) and `points.bin` (the cloud, 10 bytes a point), written by the
  route map pipeline's `export` stage (`tools/routemap`, below). The map's
  own points are the matched keypoints and so sparse; for platforms and
  passages drawn as fine grains, the optional `dense` stage
  (`tools/routemap/fuse_depth.py`) fuses each frame's VGGT-Ω depth along
  the map's poses, keeping what several views agree on and dropping
  floaters that other views see through, and `export` then draws that
  cloud instead. Cloud points have a fixed pixel size, so they stay fine
  up close. The page lists the maps (`GET /api/maps`) and
  loads one (`GET /api/maps/{name}`, then its cloud from
  `GET /api/maps/{name}/points`). Maps have no metric scale, and they
  stay on the machine: video-derived data is never committed.
  **Live localization** (实时定位 on the page): the pipeline's `locdb`
  stage packs what localizing a live frame needs into the map's `loc/`
  (keyframe poses, the ALIKED keypoints with a 3D point, AnyLoc
  descriptors, all in the map's frame, which `map.json` records), and
  `aliceloop locate MAP --window TITLE` starts the local model service
  (`pkg/map3d`: an embedded `server.py` run by `model_python` on loopback,
  with PyTorch, LightGlue and pycolmap; AnyLoc's DINOv2 comes through
  `torch.hub`, about 4.5 GB on first use, never with AliceLoop) and logs one
  fix per frame: located, uncertain or lost, the camera's position and
  heading, the route time and the distance from the route. `--hud` names a
  JSON file of the game's HUD boxes, whose keypoints are ignored, and
  `--hfov` the live camera's horizontal field of view. The page polls
  `GET /api/maps/{name}/live` and draws the located trail, the uncertain
  fixes apart and the newest pose, which the view can follow from behind.
  On an RTX 5070 Ti one tracked 2560×1440 frame took about 100 ms in the
  service at the default 1280-pixel width (`--width`, `--max-keypoints`).
  `tools/routemap/pipeline.py SPEC.toml` builds such a map from a
  walkthrough video in stages (about four minutes on a Colab L4 for a
  minute and a half of video): frames at five a second, VGGT-Omega poses and depth,
  ALIKED keypoints, tracks of keypoints matched between neighbouring
  frames and triangulated, the export, the localization database. It
  runs no segmentation, COLMAP reconstruction or bundle adjustment
  (since 2026-11-10: the cameras are VGGT-Omega's, chained across its
  windows). It then checks the map by localizing each frame from the
  rest of it, marks the stretches where that fails as blind, and writes
  the recipe's follow legs; one TOML file says where the map comes from
  ([docs/routemap.md](docs/routemap.md)). A rebuilt map carries a build
  id in `map.json` and `loc/`: the service refuses a `loc/` of another
  build, and the follow legs name the build they were made for.
  `aliceloop follow` uses the same service to walk the route in the game
  by the author's views ([docs/follow.md](docs/follow.md)); its fixes show
  on the page too. It steers by where the actor is, the camera's arm
  ahead of each fix, since a turned view swings the camera aside. Between
  fixes it predicts its progress from the
  author's pace, sets aside a fix whose view does not fit the mouse moves
  it sent, keeps going over the blind stretches, and takes a recipe node
  that only hits at known points of the route as a signal of where it is.
  Two modes test it without the game or the model service: `--replay RUN`
  feeds a recorded run's fixes and input to the estimate, as recorded and
  with fixes thinned, withheld or wrong, and scores it against every
  recorded fix; `--simulate` walks the leg in a simulated game on the
  map's route.
  `aliceloop record --window TITLE` records your own play
  for such a map: the game window as a video at a fixed rate and every key,
  mouse button and mouse movement with its time on the same clock (only
  while the game has the foreground: nothing typed in another window is
  logged), until the stop hotkey ([docs/record.md](docs/record.md)); for an
  elevated game it runs from an administrator shell.
- **设置 (Settings)** keeps several ways to reach a model as provider
  profiles in `~/.aliceloop/config.yaml` and marks one active. The list shows
  each profile's name, its kind, the model a cook would call (at which
  `base_url`), and badges: for an API profile whether its key file is there
  and whether the spend guard can price the model; for a coding agent
  whether its login is on disk, with the hint to run `claude login` or
  `codex login` when it is not; and how the profile's last connection test
  went (未测试, untested, until one runs in this console). Each row offers
  设为启用 (activate), 编辑 (edit), 测试 (test), 复制 (duplicate, with its key
  file) and 删除 (delete, with its managed key file; the active profile cannot
  be deleted). The editor is one profile: its name, one of two ways
  (`kind`): the API way, `base_url`, the API (Responses or Chat
  Completions), the model, the reasoning effort, the API key, a key file of
  your own and the model's price; or a local coding agent's subscription
  (`claude_code` or `codex`): the CLI's path when it is not on PATH, the
  model to ask it for, and the CLI found, its version and whether a login is
  on disk, with 检测本机助手 (detect) probing both agents
  ([details](docs/coding-agents.md)). A key typed there goes to
  `~/.aliceloop/keys/<name>` (mode 0600), never into `config.yaml`, and
  never comes back: the page shows only whether a key file is there. The
  first edit turns a file's flat model keys into the profile `default` and
  moves an `api_key` in clear into its key file. Below the profiles, the
  default budget and the run fallback (`decision_provider`, whose `llm`
  option is the active profile, escalation, computer use, the run caps)
  apply whichever profile is active.
  Each field shows its source (environment, file or default); in the profile
  in use, a field an `ALICELOOP_*` variable sets is read-only, because the
  variable wins, and `ALICELOOP_PROVIDER` overrides the page's activation
  (a note says so). Saving keeps every other key of the file (Maa paths,
  comments) and is refused when the result would not load. Every cook
  re-reads the file, so a saved change applies to the next cook without a
  restart. 测试连接 (test connection) runs for the selected profile: one small
  request with one function tool through the spend guard (after a
  confirmation), on its own ledger `~/.aliceloop/connection-test-spend.json`
  with a cumulative $1 ceiling, and shows the reply or the error. The Cook
  page's step 3 picks the profile for one cook (the active one by default)
  without changing the active one, and its cost line names it. Last, 版本与更新
  (version and updates): the running version, the newest release the last
  check found, 自动检查更新 (`update_check`) with its source, 检查更新 and,
  when a newer release can be installed, 更新并重启 ([Updates](#updates)).
- Every page shows a newer release as a bar under the header, with its
  release notes, 更新并重启 and 稍后 (hide it for that version).

## Examples

[examples/zzz_daily](examples/zzz_daily) completed the whole Zenless Zone Zero
daily on 2026-10-27: video store, free snack box, coffee (+80 battery verified),
the four activity rewards, and four combat runs on the 丁尼 template until the
battery read 1 (each spend verified); see [zzz_daily.md](docs/zzz_daily.md).
That run went through a console connection removed on 2026-10-28; `run GAME
RECIPE` has not been run against ZZZ yet.

[examples/genshin_daily](examples/genshin_daily) covers the Genshin Impact menus,
healing, crafting, domain entry, rotation, reward claims, the commission
check and Katheryne's rewards at the Adventurers' Guild (the daily-commission
bonus, the expeditions claimed and re-dispatched). Its manifest describes the
whole daily (the conditional crafting chain, the challenge repeated until the
resin is spent, the guild skipped once its bonus is collected); the daily has
run unbroken through the native driver from an elevated process, and the guild
stages passed live on 2026-11-15 as `--entry` stages after that day's daily
(see [genshin_daily.md](docs/genshin_daily.md) and
[verification.md](docs/verification.md)). The task book it implements,
[examples/genshin_daily.txt](examples/genshin_daily.txt), is the input of the
cook harness.

[examples/aion2_main_quest](examples/aion2_main_quest) advances the Aion 2 main
quest (Steam JP client, English UI, 2560x1440) as one dispatch loop: Alt+1
auto-move, rapid F through dialogues, F at objects, and Tab, aim and LMB/RMB
at combat objectives. On 2026-11-03 three short runs completed "Lost Supplies"
(Lv. 3) and most of "Withered Tree" (Lv. 4); the third ended in a death that
the recipe now recognizes and stops on. See [aion2_main_quest.md](docs/aion2_main_quest.md).

Genshin routes and combat strategies from BetterGI's community repository can be
imported as attachments; the command reads only local files and never copies map
images or other game artwork into the pack:

```sh
./aliceloop import bettergi --scripts path/to/bettergi-scripts-list --out genshin-pack
```

`genshin-pack/import-report.md` lists every route, the actions it uses and why it
can or cannot run; see [docs/bettergi_import.md](docs/bettergi_import.md).

## Connect a target

### Windows

`run` finds the game's window by the manifest's `window_title` and
`process_name`. Windows has one input path: the installed
[Interception driver](https://github.com/oblitum/Interception) for keyboard,
mouse buttons, relative camera movement, cursor clicks, drags and wheel input.
AliceLoop writes device packets directly from Go; no Interception DLL or CGO
is needed. Android continues to use Maa's ADB controller. The `--controller`
switch and the SendInput/PostMessage input paths have been removed. SendInput
remains for one lone ALT tap that lifts Windows' foreground lock before the
target is activated; it reaches the window still in front, not the target.

The console's existing startup installer manages the driver automatically:
check, download the official release, verify the archive and installer against
pinned SHA-256 values, request administrator permission, and install once.
The gate then asks you to restart Windows and reopen AliceLoop. It neither
reinstalls while waiting nor restarts the computer itself. A command-line
setup uses `aliceloop runtime install`. See [Windows input setup](docs/windows-input.md).
`doctor` uses the same dependency check and reports `RESTART` until the reboot;
afterward it checks that both a keyboard and mouse are usable. `run` checks
the same dependency before starting the game. There is no silent fallback when a driver
or device is missing. The first attached keyboard and mouse in driver slot
order are used for the entire connection.

Capture still uses PrintWindow/BitBlt on the client area. Input requires the
target in the foreground; losing focus during a finite hold or drag ends the
action and releases its input. Cancellation and closing the connection also
release pending keys and buttons through the same device handles. A failed
release is reported and retained for retry. Some accelerated or protected
windows expose no useful capture or reject driver input. The driver path has
not yet been verified against a real Windows device or game; the older live
SendInput results do not establish that it works. Native calls cannot run on
macOS or Linux.

When the native driver connects to a target running with higher Windows
privileges, it opens the Windows UAC permission prompt; approve it to continue
the same run, without an Administrator terminal. Declining stops the run and
shows the reason. Only a controller helper for that target window is elevated;
recipes, model requests and credentials stay in the original process. The
helper uses a local named pipe restricted to the current user and
administrators, verifies both process identities, and exits when its owning
connection closes. Stopping while UAC is pending prevents input even if
permission is approved afterward. The helper cancels one request through an
ID-bound release acknowledgement: the canceled operation must finish and
session-held input must be released before another request can use the
connection; missing, invalid or failed acknowledgement closes the session
without an automatic elevation retry. Approval does not guarantee a game accepts
simulated input. Started from an Administrator terminal, `run` starts an
elevated game and drives it without any prompt.

Guarded `AliceRequire` macros can send simultaneous shortcuts: for example,
`{"macro":[{"chord":[18,49],"hold_ms":80}]}` holds ALT and 1 together on
Windows. A chord has 2–4 distinct controller key codes, modifiers first, and
lasts 40–1000 ms (40 ms by default). The driver releases the keys on failure
or cancellation. The exploration `key` tool still accepts one key; test a
shortcut through a guarded recipe entry.

### Android (USB or LAN)

Install Google's [Android platform-tools](https://developer.android.com/tools/releases/platform-tools),
enable USB debugging, and authorize the computer. Use `adb devices -l` to
identify the serial, or `host:port` for a paired LAN target, and pass it as
`run - RECIPE --adb SERIAL` for a recipe whose `game.platform` is `android`;
the run uses Maa's ADB controller with the agent binary from the installed
runtime, and the app must already be open (`run` starts no app on a device).
`aliceloop sandbox up` starts a Redroid container as a local Android target.

### MaaFramework, OCR and classifier models

```sh
./aliceloop runtime install
```

The console runs this installation by itself when it starts
([The console](#the-console)); the command is the terminal's route to the same
code. The installer uses [official MaaFramework release assets](https://github.com/MaaXYZ/MaaFramework/releases),
including `macos-aarch64`, `macos-x86_64`, `win-x86_64`, and `linux-x86_64`.
Versions live under `~/.aliceloop/runtime/`; an atomic manifest
(`current.json`, written last) selects the current installation and records
every file's size. Both installations are idempotent: what passes its check is
kept without a network request, so a second `runtime install` downloads
nothing. A download goes to `.downloads/NAME.part` and resumes with an HTTP
range request after a failure (four tries per file); the archive must match the
release's SHA-256 digest, and one that does not is fetched again whole. A
runtime with a missing or resized file or an unreadable manifest is downloaded
and unpacked again; a failed installation writes no manifest, so the previous
one, or none, stays selected. `ALICELOOP_MAA_LIB_PATH` can point to an existing library
or its directory. AliceLoop loads it at run time through the official Go binding
[`maa-framework-go`](https://github.com/MaaXYZ/maa-framework-go) (pure Go over
purego), so building never needs it; `doctor` reports whether it loads.

By default, `runtime install` also downloads the
[MaaCommonAssets](https://github.com/MaaXYZ/MaaCommonAssets/tree/main/OCR)
PaddleOCR v4 ONNX models into `~/.aliceloop/runtime/resource` (pass `--no-ocr` to
skip), recording their sizes in `runtime/ocr.json`; a missing, empty or resized
model is downloaded again alone:

It also installs the classifier models recipes' `NeuralNetworkClassify` nodes
name (pass `--no-models` to skip), from a table in `pkg/classifier` that pins
each one's release asset, archive SHA-256, model SHA-256 and size, and labels.
Today that is `zzz_flash`, the Zenless Zone Zero parry/dodge flash classifier
of [ZenlessZoneZero-OneDragon](https://github.com/OneDragon-Anything/ZenlessZoneZero-OneDragon),
downloaded from the `zzz_model` release of
[OneDragon-YOLO](https://github.com/OneDragon-Anything/OneDragon-YOLO)
(`yolov8n-640-flash-20250921.zip`, classes none, red, yellow; see
[License](#license)). Only the model is unpacked, after the archive, the model
and its `labels.csv` have matched their digests; a missing or resized model
is downloaded again alone:

```text
resource/
  pipeline/default.json     # at least an empty JSON object: {}
  model/ocr/det.onnx
  model/ocr/rec.onnx
  model/ocr/keys.txt
  model/classify/zzz_flash.onnx
```

Every run loads that directory before the recipe, or the directory
`ALICELOOP_MAA_RESOURCE_PATH` names (a
[Maa resource directory](https://github.com/MaaXYZ/MaaFramework/blob/main/docs/en_us/1.1-QuickStarted.md)).
A library or resource directory given that way is checked but never installed
into: the console's gate and `doctor` report it as missing until it is fixed or
unset. `doctor` prints the same checks as the console's gate, one row each for
the runtime, the OCR models, the classifier models (optional there; required
by `run` for a recipe that names one) and the webview. On Windows, `doctor`
also checks the Interception keyboard and mouse without injecting input.

## Configuration

Optional `~/.aliceloop/config.yaml`, which the console's 设置 page also edits:

```yaml
providers:                # named ways to reach a model; one is active
  - name: openai
    kind: api             # api (the default), claude_code or codex
    base_url: https://api.openai.com/v1
    model: gpt-6-astra
    llm_api: responses
    reasoning_effort: low
    # the key: ~/.aliceloop/keys/openai, or a file of your own:
    # api_key_file: ~/.aliceloop/openai_api_key
  - name: gateway
    base_url: https://gateway.example/v1
    model: local-model
    pricing:              # needed for a model without a built-in price
      input_usd_per_m: 0.5  # USD per million input tokens
      output_usd_per_m: 2   # USD per million output tokens
  - name: codex
    kind: codex           # the Codex CLI's subscription (docs/coding-agents.md)
    agent_model: gpt-6-astra
    agent_path: ""        # the CLI, when it is not on PATH
active: openai            # without it, the first profile
planner_web_search: false
decision_provider: llm    # llm (the active profile, the default), openai_decisions, jev or clef
decision_model: ""        # the provider's model: gpt-6-luna, jev-latest, clef or clef-flash
decision_images: true     # send the frame to an image-capable provider
escalation: llm           # a Jev-like provider hands what it cannot settle to the active profile; none turns it off
computer_use: on          # the active profile's model may drive the screen on a blocker the recoveries did not clear; off turns it off
update_check: on          # the console looks for a newer release as it starts and every 12 hours; off turns it off
model_python: ""          # the local model services' Python: a venv with PyTorch, LightGlue, pycolmap (aliceloop locate), and numpy, onnxruntime (aliceloop sight, a combat block's sight)
stop_hotkey: Pause        # Windows: the key that stops a run from anywhere, e.g. Ctrl+Alt+End; off turns it off
decision_timeout_ms: 10000
budget_usd: 18
spend_ledger: ~/.aliceloop/spend.json
run_budget_usd: 0.5       # a run's model fallback: at most this per run, 0 turns it off
run_model_calls: 20       # and at most this many calls
jev_endpoint: ""          # jev: https://api.typesafe.ai/v1/systemone or https://openrouter.ai/api/alpha/decisions; clef: the account's ai/run URL for @cf/cloudflare/clef
jev_api_key: ""
adb_path: adb
maa_resource_path: ""
timeout_seconds: 120
```

A **provider profile** holds one way to reach a model: an API profile's
`base_url`, `model`, `llm_api`, `reasoning_effort`, `pricing` and its key,
or a coding agent's `agent_path`, `agent_model` and `reasoning_effort`.
`cook`, run's fallback and `doctor` use the profile in use, chosen in this
order: `--provider NAME` on `cook` or `run` (for that invocation only), then
`ALICELOOP_PROVIDER`, then `active`, then the first profile. A name that
names no profile is an error that lists the names; so are two profiles of
one name, an unknown key in a profile, and a model key (`model`,
`base_url`, ...) at the top of a file that has a `providers` list.

**Calibration profiles.** What one machine measured about a game's
controls lives in `~/.aliceloop/calibration/<game>.json`, keyed by a
recipe's `game.id`: the mouse's pixels per degree of yaw and pitch, the
pitch's inversion, the camera's horizontal field of view and its arm
behind the character in each route map. These depend on the mouse, the
in-game sensitivity and the zoom, not on the recipe. `aliceloop calibrate
MAP ... --save GAME` writes what it measured (and `--hfov`) into the
profile; `run` loads the profile of the recipe's game, and its values take
the place of the recipe's in every `AliceNavigate` and `AliceCombat`
(each change is recorded in the run's evidence); `follow` and `combat`
take them with `--game GAME`. A recipe may then leave the gains out.
`doctor` lists the profiles.

The flat keys of earlier versions still work: without a `providers` list,
`llm_provider`, `base_url`, `model`, `llm_api`, `reasoning_effort`,
`pricing`, `api_key`, `api_key_file`, `agent_path` and `agent_model` at the
top of the file form the one profile `default`. The 设置 page writes the list
on its first profile edit, and moves an `api_key` in clear into the key
file.

**Keys never sit in a profile.** An API profile reads its key from
`api_key_file` when set, else from `~/.aliceloop/keys/<name>` when that file
exists; the 设置 page writes typed keys there, mode 0600 in a 0700 directory
(on Windows the file inherits the user profile's permissions). An `api_key`
inside a profile is refused. Only the profile in use is read, so a missing
key file elsewhere does not stop a run.

Every setting resolves in one order: a command flag where one exists
(`cook --budget-usd`, `--provider`), then the `ALICELOOP_*` environment
variable, then the file, then the default. The profile in use counts as the
file: `ALICELOOP_MODEL`, `ALICELOOP_BASE_URL`, `ALICELOOP_API_KEY` and the
rest override its fields, whichever profile it is. `aliceloop doctor` and
the 设置 page show each LLM setting's effective value with its source
(`env`, `file` or `default`), never the key. The variables:

- `ALICELOOP_PROVIDER` (the profile in use)
- `ALICELOOP_LLM_PROVIDER`, `ALICELOOP_AGENT_PATH`, `ALICELOOP_AGENT_MODEL`
- `ALICELOOP_API_KEY`, `ALICELOOP_API_KEY_FILE`, `ALICELOOP_BASE_URL`, `ALICELOOP_MODEL`
- `ALICELOOP_LLM_API`, `ALICELOOP_REASONING_EFFORT`
- `ALICELOOP_PRICE_INPUT_USD_PER_M`, `ALICELOOP_PRICE_OUTPUT_USD_PER_M`
- `ALICELOOP_DECISION_PROVIDER`, `ALICELOOP_DECISION_MODEL`, `ALICELOOP_DECISION_TIMEOUT_MS`, `ALICELOOP_ESCALATION`, `ALICELOOP_COMPUTER_USE`
- `ALICELOOP_STOP_HOTKEY`
- `ALICELOOP_BUDGET_USD`, `ALICELOOP_SPEND_LEDGER`, `ALICELOOP_RUN_BUDGET_USD`, `ALICELOOP_RUN_MODEL_CALLS`
- `ALICELOOP_JEV_ENDPOINT`, `ALICELOOP_JEV_API_KEY`
- `ALICELOOP_ADB_PATH`, `ALICELOOP_MAA_LIB_PATH`, `ALICELOOP_MAA_RESOURCE_PATH`, `ALICELOOP_RUNTIME_DIR`, `ALICELOOP_MODEL_PYTHON`

A key file contains just the key and stays outside the repository. Between
`ALICELOOP_API_KEY` (or a flat `api_key`) and the key file the one from the
higher source wins, and `api_key` on a tie. `cook` calls the model with the
profile's `base_url`, `model`, `llm_api` and `reasoning_effort`;
`budget_usd` is the default of its `--budget-usd` and the ledger's ceiling
over every process.

`run` makes no model calls on its happy path. When a run is stuck — a blocker
no node handles, or an `AliceDecide` with several eligible candidates — it
may ask a model, bounded in every direction ([contract D](docs/contract.md#d1),
design §8.6), in three stages
behind one cap: a run charges at most `run_budget_usd` and makes at most
`run_model_calls` calls, on top of `budget_usd`.

1. `decision_provider` answers first. A Jev-like decision model — `jev`
   (TypeSafe, at `jev_endpoint`, or OpenRouter's Decisions endpoint with
   `decision_model: typesafe/jev-1.14`), `clef` (Cloudflare Clef on Workers AI,
   same wire format) or `openai_decisions` (gpt-6-luna at `base_url`) —
   returns a calibrated probability per candidate in a few hundred
   milliseconds, with the screen when `decision_images` is on, and is
   offered one extra option, "escalate this to a smarter model". `llm` (the
   profile in use, through one strict function call with the screen as an
   image, the default) answers directly. `decision_images: false` takes the
   screen off an `AliceDecide` question for every provider; `llm` still sees
   a blocker's.
2. `escalation: llm` (the default) hands the question to the model above
   when the Jev-like provider chose to escalate, answered below 0.5 or
   failed: it is the only stage that reads the screen's text and reasons.
   On a blocker the chosen answer is one of the recipe's `recoveries` (its
   own nodes, such as "close whatever is open" or "press ESC once") or
   none.
3. `computer_use: on` (the default): when the recoveries did not clear the
   blocker, the configured LLM operates the screen — click, double or right
   click, drag, a key, typed text (at most 200 bytes), or the wheel. It also
   handles explicit `captcha` blockers. It reads the captured screen at its
   full resolution with high image detail, and can request a native-resolution
   `zoom` crop for small or distorted characters. Maa's OCR is not consulted;
   the recipe's `avoid` labels are rules the model is told.
   A slider or puzzle uses a bounded drag through Maa's Swipe; ordered
   characters or pictures use successive clicks; letter/digit images use
   exact, case-sensitive text input, preserving leading zeros, then submission.
   After a failure or refresh, the model reads the new challenge, clears the
   previous answer and retries. Each blocker allows at most 32 model steps,
   including zoom, waits and completion checks, within the shared run caps
   (the default `run_model_calls` is still 20 across all stages).
   A first `done` requests a fresh full-screen observation; a second `done`
   confirms it. A changed challenge alone never resolves computer use, and a
   small cleared overlay can resolve even if the catalog still names the same
   background. `give_up`, unavailable observations and exhausted caps hand the
   blocker to the existing pause or stop resolver.

On Windows, the Interception driver and its elevated helper now implement
text input for Latin letters, digits and spaces using the target keyboard
layout and Caps Lock state. Unsupported characters are rejected before any
text is sent; this is not general Unicode text input. A live game or IME may
still reject or transform keystrokes, so the model must inspect the result.
The native Maa action path is tested with a synthetic controller; **actual
GeeTest challenges and Win32 CAPTCHA text fields have not been verified in a
game** ([verification](docs/verification.md)).

`run_budget_usd: 0` turns the fallback off; without a key, a ledger ceiling
or a price for the model the LLM stages are off as well (a Jev-like
provider alone still answers, bounded by the call cap), and `doctor` says
why. The run's `run.json` records the calls made, refused, escalated and
charged. The model fallback has not been verified against a real game CAPTCHA.

Any OpenAI-compatible endpoint works (Responses, or Chat Completions with
strict function tools), but the spend guard must be able to price the model
before the first request. It knows `gpt-6-astra` and `gpt-6-luna` at
`https://api.openai.com` and loopback addresses; any other model, or those
names behind another gateway, needs both `pricing` values, which the guard
applies to that model at `base_url`'s origin with a 10% margin. Without them
the cook is refused before anything is sent, with a message naming the two
settings. For a free local model, enter a small nonzero price.

Instead of an endpoint and a key, a profile of `kind: claude_code` or `codex`
(`llm_provider` in the flat keys) uses
the Claude Code or Codex CLI installed and logged in on this machine, so a
coding plan's subscription serves cook and run's fallback: each model turn
runs the CLI once, headless, with the conversation as its prompt and
AliceLoop's tools as functions the agent names in a structured reply (the
idea of [yetone/magpie](https://github.com/yetone/magpie), without its
gateway). Nothing is priced by the ledger; the plan's quota is the cost, and
the tool-call, call and time caps still bound every use. See
[coding agents](docs/coding-agents.md).
[OpenAI setup](docs/openai.md) describes the endpoints, the spend guard and the
deciders. The [decision-model research snapshot](docs/decision-model-research.md)
compares Jev-like APIs, vision benchmarks, prices and RTX 5070 Ti deployment
candidates, with the unverified integration and hardware limits stated separately.
[Compile output](docs/compile.md) and [planner questions](docs/clarifier.md)
describe the structured compile infrastructure and the question types. No API credentials or paid calls are required for
tests or selftest.

## Verification

GitHub Actions runs the verification suite and all four cross-compilation targets
on GitHub Actions Linux runners (`ubuntu-latest`). New pushes
cancel older verification runs on the same ref. The runner needs Git, Bash, and
a C compiler for the race check; `actions/setup-go` installs Go 1.27.x and caches
Go dependencies. Preserve the shared host's toolchains and caches.

```sh
CGO_ENABLED=0 go test -v ./...
CGO_ENABLED=0 go vet ./...
CGO_ENABLED=0 go build -o aliceloop ./cmd/aliceloop
./aliceloop selftest
./aliceloop doctor
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -ldflags=-H=windowsgui -o dist/aliceloop.exe ./cmd/aliceloop
CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build -o dist/aliceloop-darwin-arm64 ./cmd/aliceloop
CGO_ENABLED=0 GOOS=darwin GOARCH=amd64 go build -o dist/aliceloop-darwin-amd64 ./cmd/aliceloop
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o dist/aliceloop-linux-amd64 ./cmd/aliceloop
```

`go test -race ./...` additionally checks concurrency on hosts with the Go race
runtime/toolchain. It is separate from the CGO-free release build.

### Benchmark

`aliceloop bench` runs fixed scenarios against the simulator, each a world
under seeded perturbations that model what broke the live nights (reworded
labels, moved labels, loading frames, popups, stale captures, another
resolution, faint text, obstacles, slip, HUD dropouts), through the engine
`aliceloop run` uses, and writes `bench/results/<UTC time>-<sha>.json` with a
Markdown table on stdout. It measures outcomes and never replays input.

```sh
aliceloop bench --baseline bench/baseline.json     # the run suite, 3 seeds per scenario
aliceloop bench --scenario latency-2 --seeds 10    # one scenario, more seeds
aliceloop bench --suite cook-dry                   # the dry run's scripted cook under perturbation
```

A pass rate below the baseline's minus `--tolerance` (0.1), or a negative
control that passes, exits 1; a missing Maa runtime or CJK font exits 2. The
`cook` suite (`--provider NAME --budget-usd X`) cooks with a real model and is
never run by default. CI runs the run suite in CI against
`bench/baseline.json`. The scenarios, metrics and how to refresh the
baseline: [docs/bench.md](docs/bench.md).

### Releases

A tag `v<version>` pushed to GitHub (`git tag v0.2.0 && git push origin v0.2.0`)
runs `.github/workflows/release.yml` on the CI runner: it tests and vets
the tagged commit again, builds the Windows desktop binary with
`-H=windowsgui -X main.version=<version>` (so `aliceloop version` reports the
tag), and publishes a GitHub release with generated notes holding
`aliceloop-<version>-windows-amd64.exe` and `SHA256SUMS`. A tag with a hyphen
(`v0.2.0-rc.1`) becomes a pre-release. Only Windows is released for now; the
other targets are built by Verify but not published. Started by hand from the
Actions tab (workflow_dispatch) the same job builds `0.0.0-dev.<commit>` and
keeps it as a workflow artifact without publishing anything, which is how to
try the job before tagging. The binary installs the MaaFramework runtime and
OCR and classifier models on first start ([Quick start](#quick-start));
nothing else ships with it.

### Updates

A released AliceLoop updates itself from these releases (`pkg/update`). The
console asks the GitHub release API for the newest release as it starts and
every 12 hours while `update_check` is on (the default; `update_check: off` in
`config.yaml`, `ALICELOOP_UPDATE_CHECK=off`, or 自动检查更新 on the Settings
page turns it off; 检查更新 there asks at any time). Drafts are skipped, and
pre-releases too unless the running version is one. A newer release shows as a
bar under every page's header; 更新并重启 downloads
`aliceloop-<version>-<os>-<arch>[.exe]` next to the executable, checks it
against the SHA-256 digest the release API reports (or the release's
`SHA256SUMS` when it reports none; a release with neither is refused), renames
the running executable to `aliceloop.exe.old`, moves the new one into its
place, and restarts the console: the desktop window reopens, a `serve` tab
reloads itself. Nothing is installed or restarted while a run or a cook is in
progress; a run that starts during the download leaves the update installed
and the bar offers 立即重启 later. The restarted console removes
`aliceloop.exe.old` once the old process has exited (any later start does too).
`aliceloop update` does the same from a terminal and `aliceloop update --check`
only reports. A binary in a directory the user cannot write (Program Files)
cannot replace itself; the error says so and the release page is the way.

Only release builds update themselves: a binary built from source, or by hand
from the workflow, reports `0.0.0-dev[.<commit>]`, never checks by itself, and
only reports what `update` or 检查更新 find. While the repository is private the
release API answers 404 without a token: AliceLoop sends `GH_TOKEN` or
`GITHUB_TOKEN` when set, otherwise the token of a signed-in `gh` CLI
(`gh auth token`), to `api.github.com` only.

The tests in `pkg/maaext` run Maa's Tasker against the simulator whenever
`aliceloop runtime install` (or `ALICELOOP_MAA_TEST_LIB`, with
`ALICELOOP_MAA_TEST_RESOURCE` for the OCR models) provides the runtime and a CJK
system font is found (or `ALICELOOP_TEST_CJK_FONT` names one); otherwise they
skip. `ALICELOOP_TEST_EVIDENCE_DIR` keeps their evidence directories:

```sh
CGO_ENABLED=0 go test -v ./pkg/maaext ./pkg/harness/maabackend
```

`pkg/harness/maabackend` runs the dry-run cook through Maa the same way.

Real-device connectivity, a game's acceptance of input, and paid model services
need their devices and endpoints and are not implied by the simulator.
[Verification](docs/verification.md) records what was checked when.

## License

AliceLoop is free software, licensed under the
[GNU General Public License v3.0](LICENSE) (GPL-3.0). Copyright (C) 2026 Jury
Schon.

The ZZZ daily's parry and dodge reflex uses the flash classifier of
[ZenlessZoneZero-OneDragon](https://github.com/OneDragon-Anything/ZenlessZoneZero-OneDragon)
(GPL-3.0), published as the `zzz_model` release of
[OneDragon-Anything/OneDragon-YOLO](https://github.com/OneDragon-Anything/OneDragon-YOLO)
(`yolov8n-640-flash-20250921.zip`; that repository carries no license file of
its own). AliceLoop neither includes nor redistributes the model: `aliceloop
runtime install` downloads it from that release at install time and checks it
against a pinned SHA-256 ([MaaFramework, OCR and classifier models](#maaframework-ocr-and-classifier-models)).
Thanks to the OneDragon authors for training and publishing it.
