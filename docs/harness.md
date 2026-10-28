# Recipe build harness (`aliceloop build`, `pkg/harness`)

`aliceloop build RECIPE_DIR` writes a recipe the way the ZZZ and Genshin
recipes were written by hand: look at the live game, measure, write a few
nodes, run one entry, read the evidence, repair, repeat, until every entry
passes live. A model drives that loop through tools; the harness owns the
caps, the measurements, the recipe file and the verdict. It is decision D3 of
[design.md](design.md#9-direction-2026-10-28).

It launches the game and sends inputs to it. Every model request costs money
and passes the spend guard; `--dry-run` shows the whole loop at $0 against the
simulator.

## 1. Shape

~~~text
task book ─┐                       ┌─ tools (one at a time, each recorded) ─┐
recipe ────┼─▶ model request ─────▶│ screenshot · ocr · test_node · click … │
caps ──────┘   (spend guard)       │ recipe_patch · run_entry · finish …    │
     ▲                             └──────────────────┬─────────────────────┘
     └── status: done criteria, caps left, recipe ◀───┘   session.json saved
~~~

One **round** is one model request and the tool calls it returned. The
harness executes the calls in order, appends their results, saves the
session, prints one line per call, checks the caps and the done criteria, and
sends the next request. The model never acts on the game except through a
tool; a tool never calls a model.

A build ends with one status, written to `build.json` next to `recipe.json`:

| Status | When |
| --- | --- |
| `verified` | every done criterion (§5) holds; checked after every round and by `finish` |
| `capped` | a cap (§4) was reached; `cap` names it. `--resume` continues |
| `engine_gap` | the model called `report_engine_gap`; the model's words and the harness's class are recorded |
| `stopped` | interrupted (Ctrl-C, a closed terminal), the model replied without a tool call, or a fatal error; `--resume` continues |

## 2. The loop

**Request.** The system prompt is the authoring guide (§6). The input is,
in order: the task book; a summary of rounds that left the window (one line
per call); the last rounds in full (their function calls and results); and a
status message. The status message is regenerated every round: the round
number, the caps left, the done criteria with what is still open, the recipe
summary (manifest, entries, screens, node list with types, avoid labels,
open assumptions) and whether input tools are enabled. The window keeps 8–16
rounds: when it reaches 16, the oldest 8 move into the summary at once, so
the request prefix stays stable for 8 rounds and the provider's prompt cache
can reuse it.

**APIs.** `llm_api: responses` sends Responses function tools
(`tools: [{type: function, name, description, parameters, strict: true}]`,
`parallel_tool_calls` true, `store: false`); results go back as
`function_call_output` items. Anything else uses Chat Completions `tools`
with `tool` messages. Images never travel inside a tool result: a result
names its image ids, and the images of the newest round follow as one user
message with an `input_image` (`image_url`) part per id. Only the two newest
image-bearing rounds keep their pixels in the window; older images are named
by id and can be fetched again with `show_image`.

**Images.** A frame is stored full size as `images/<id>.png`; the model gets a
downscaled copy (`--image-long-side`, default 1280, never upscaled) with its
id, size and scale stated beside it. Every coordinate the model sends or
reads is in full-frame pixels (the recipe's client pixels), never in the
downscaled copy's.

**Spend.** Every request goes through `transport.WithSpendGuard`: the guard
reserves a bound before sending and settles on the reported usage. The guard
accepts function tools (their definitions are request bytes, so the input
bound already prices them), `tool_choice` and `parallel_tool_calls`. An inline
PNG whose header declares at most 2048×2048 pixels is reserved at
`3 × ⌈w/32⌉ × ⌈h/32⌉ + 1105` tokens instead of the two-million-token envelope
(a 1280×720 copy: 3865 tokens); any other image keeps the envelope. The bound
is wider than every published image-token formula but is not verified for
`gpt-6-astra`; usage above a reservation closes the ledger (existing guard
behaviour), so a wrong bound stops the build instead of overspending.

**Ledger.** By default a build has its own ledger, `spend-<n>.json` in the
session directory, opened with the remaining session budget
(`--budget-usd` minus what earlier invocations of the same session charged),
so `--budget-usd` is the whole session's allowance across resumes and a
resume with a larger value extends it explicitly. `--spend-ledger PATH` uses
a shared ledger instead, with the old meaning (a cumulative ceiling that can
only decrease).

**Questions.** `ask_user` and `ask_exe_dir` go through `pkg/clarify`: the
terminal (`clarify.Console`) on a TTY, `--answers FILE` otherwise. Without
either, both tools return "no user reachable" and the model must proceed or
record an assumption.

## 3. Tools

Every tool is a Go argument type; its strict JSON schema comes from
`pkg/jsonschema`, arguments are checked against it and decoded strictly
(unknown fields rejected), and the result is a bounded JSON object (at most
16 KiB of text; lists are truncated with a count). Each call appends one line
to `tools.jsonl` (an `evidence.Event` of kind `harness.tool`) and is counted
against `--max-tool-calls`. A refused call is a normal result
(`{"refused": "..."}`), not an error; the model reads why.

`rect` and `roi` are `[x, y, w, h]` in full-frame pixels. `image` is an image
id (`img-0007`). Evidence ids are image ids, call ids (`call-0012`) and run
ids (`20261028T104500Z-3f9a1c2e`).

### Setup

| Tool | Arguments | Result |
| --- | --- | --- |
| `ask_user` | `reason`, `questions[]` (`id`, `header`, `question`, `options[]`, `multi_select`; 1–4) | the answers (`pkg/clarify` normalized) |
| `ask_exe_dir` | `question`, `reask` | `{game_id, exe, exists}`. Asks a question of kind `path` (the terminal re-prompts until the file exists; empty skips) and stores the answer in `~/.aliceloop/games.json` under `game.id`. `--game PATH` answers it in advance; a stored path is returned without asking unless `reask` |
| `launch_game` | `wait_s` (0–300) | `{started, pid, exe}`; refused before `ask_exe_dir` produced an existing file. Starts the executable without arguments in its own directory; an elevated game must already run or be started by the owner (phase 2a's `pkg/launch` replaces this launcher) |
| `find_window` | `title` (null: `game.window_title`), `timeout_s` (0–300) | `{found, title, width, height}`; connects the build's controller to that window. Every live tool below needs it |

### Observation (no input)

| Tool | Arguments | Result |
| --- | --- | --- |
| `screenshot` | — | `{image, width, height, screen}`: a live frame through the session's controller (Maa scales it to the recipe's `client_size` when one is set) and, when the recipe has a screen catalog, its classification (`unknown`, `ambiguous` or a screen name). The image follows the round |
| `show_image` | `image`, `rect` (null: whole) | sends a stored image (or a crop of it, at most 1280 on the long side) to the model again |
| `ocr` | `image`, `roi`, `only_rec`, `expected` | `{boxes: [{text, box, score}]}` through Maa's OCR, the engine the recipe uses; with `expected` (regexes) only matching boxes |
| `template_match` | `image`, `template` (`image/…` in the recipe), `roi`, `threshold` (0.5–1), `method` (5, 3, 10001), `green_mask` | `{hits: [{box, score}]}` |
| `color_match` | `image`, `roi`, `method` (4 RGB, 40 HSV, 6 GRAY), `lower`, `upper`, `count`, `connected` | `{hit, count, box}` |
| `feature_match` | `image`, `template`, `roi`, `count`, `detector` | `{hits: [{box, count}]}` |
| `crop_template` | `image`, `rect`, `name` | `{path: "image/<name>.png", sha256, attachment}`: cuts a live frame, writes the file and adds the image attachment to the recipe (validated like a patch) |
| `test_node` | `image`, `nodes[]` (1–16) | per node `{hit, boxes, text, screen}`: runs the recipe's own recognition nodes (any type, AliceScreen included) on a stored frame through the same Maa pipeline a run uses |
| `read_evidence` | `run`, `part` (`summary`, `events`, `task`, `frame`), `node`, `offset`, `limit` (≤ 50) | the events or task detail of a run, filtered; `frame` registers a judged frame of that run as an image id |

The recognition tools run inside one Maa probe task: a one-node task whose
custom action runs `Context.RunRecognition` (recipe nodes) or
`RunRecognitionDirect` (ad-hoc parameters) on the stored image, after the
recipe directory was reloaded into the session's resource if it changed.

### Recipe

| Tool | Arguments | Result |
| --- | --- | --- |
| `recipe_get` | `part` (`summary`, `manifest`, `screens`, `node`, `full`), `node` | the recipe or one node as JSON |
| `recipe_patch` | `ops[]`, `assumptions[]`, `verify_assumptions[]` | the applied diff (node names added, replaced, removed; fields set) or the refusal |
| `recipe_check` | — | `{ok, error, done}`: `recipe.Validate`, pipeline generation, `recipe.Load` on the written directory, and the done report (§5) |

`ops[]` items are `{op, name, value}`, `value` a JSON text:

| `op` | `name` | `value` |
| --- | --- | --- |
| `put_node` | — | a `recipe.Node`; replaces the node of that name or appends it |
| `remove_node` | node | — |
| `put_screen` | — | a `node.ScreenDef` (`{name, signature}`) |
| `remove_screen` | screen | — |
| `set` | `name`, `entry`, `game`, `client_size`, `avoid`, `entries` | that field's JSON |
| `remove_attachment` | attachment id | — (the file stays until the build ends) |
| `json_patch` | — | an RFC 6902 array (`add`, `remove`, `replace`, `test`) on the recipe document |

A patch is applied to a copy. It is kept only if `recipe.Validate` and
pipeline generation pass and the **measurement rule** holds; then
`recipe.json` and `pipeline/<name>.json` are written. Otherwise nothing
changes and the result is the validator's error or the list of unmeasured
values.

**Measurement rule.** The harness never writes a frame-space value the model
has not measured on a live frame. Frame-space values are a recognition's
`roi`, an action target's `rect`, ColorMatch and AliceHeading colour bounds,
image templates and `client_size`. A value is measured when:

- `roi` / `rect`: it equals the `roi` of an `ocr`, `template_match`,
  `color_match` or `feature_match` call on a live frame that hit, or a box
  such a call returned;
- colour bounds: a `color_match` call with the same method, lower and upper
  hit on a live frame;
- a template: `crop_template` wrote that file from a live frame (its digest
  matches);
- `client_size`: it equals the size of a live frame.

A value that is not measured is refused unless an entry of the same patch's
`assumptions` names its field (`{field: "Read.Gems/recognition.roi",
assumption, reason, verify}`); then it is kept and the assumption is open.
Control magnitudes (relative moves, scroll notches, hold and wait
durations, macro timings) are not frame values; `run_entry` verifies them.
Live frames are screenshots, the after-frames of input tools and judged frames
of runs; nothing the model drew or a file it supplied is one.

`verify_assumptions[]` items are `{id, evidence}`. The evidence must exist and
must be live: a run that passed with the node named by the assumption's field
hit, or a measurement call on a live frame. Field assumptions are also closed
automatically when a passing run hit their node.

### Live

| Tool | Arguments | Result |
| --- | --- | --- |
| `run_entry` | `entry`, `timeout_s` (1–1800), `observe_only`, `stop_on_blocker` | `{run, outcome, from_screen, screens[], failed_node, failed_kind, reason, events[], frames[]}`: runs one entry live through the session (Maa's Tasker, the recipe's pipeline, the resolver chain ending in `Stop` with `stop_on_blocker`), classifies the frame before it (`from_screen`), and returns the classified screen sequence, the last AliceLoop events (≤ 20) and the judged frames registered as image ids |
| `click` | `x`, `y`, `expect_text` | `{image, screen, under}`: one tap, then the after-frame |
| `key` | `key` (`F`, `ESC`, `F2`, `SPACE`, …) | `{image, screen}` |
| `scroll` | `x`, `y`, `notches` (−10…10) | `{image, screen}` |
| `key_hold` | `key`, `ms` (50–5000) | `{image, screen}` |

`run_entry` refuses an entry that is not a node, `observe_only` on an entry
whose reachable nodes (the `next`/`on_error` closure) include any input
action, and a non-observing run while input tools are disabled or while an
input node's gate is unconfirmed: the node's own recognition (or, for a
`DirectHit` node, its target or its `AliceRequire` readings) must have hit on
a live frame first. That is the rule "one screen observed without input before
its step is enabled".

Input tools (`click`, `key`, `scroll`, `key_hold` and non-observing
`run_entry`) are disabled until a live frame has been classified as
`game.start_screen`. Before each input the harness captures a fresh frame and
OCRs it: a `click` whose point lies on (or within 3 px of) a text box that
contains an avoid label is refused, as is one whose `expect_text` is not under
the point; `key`, `scroll` and `key_hold` are refused while an avoid label is
visible anywhere on the frame. The avoid labels are the recipe's `avoid` list
plus the harness defaults (`充值`, `支付`, `付款`, `购买`, `兑换`, `删除`,
`注销`, `退出登录`, `Top Up`, `Pay`, `Purchase`, `Buy`, `Delete`, `Log Out`).
Recipe nodes are not bound by the defaults: a purchase belongs in an
`AliceRequire` with `AliceSnapshot`/`AliceVerifyDelta`, verified by a run.
Each input counts against `--max-inputs`.

### End

| Tool | Arguments | Result |
| --- | --- | --- |
| `finish` | `summary` | ends the build `verified` if every done criterion holds; otherwise the list of open criteria (the build continues) |
| `report_engine_gap` | `need`, `tried`, `node_kind` | ends the build `engine_gap`. The harness classifies the need as `reserved_kind` (a declared but unimplemented kind such as the `minimap` localizer), `controller_op` (an input the controllers lack) or `missing_node` (no node provides it) |

## 4. Caps

All caps are mandatory and have defaults; a cap reached ends the build
`capped` with the session saved.

| Flag | Default | Counts |
| --- | --- | --- |
| `--budget-usd` | 5 | dollars charged by the session's ledger (reservations before settlement included) |
| `--max-tool-calls` | 200 | tool calls over the session's life, resumes included |
| `--max-inputs` | 60 | `click`, `key`, `scroll`, `key_hold` over the session's life |
| `--timeout` | 2h | wall time of this invocation |
| `--max-output-tokens` | 8192 | per request (reasoning included) |

The model sees the remaining caps every round. A cap is checked before each
request and after each call; a round's remaining calls are not executed once
a cap is reached (they are recorded as `not executed`).

## 5. Done criteria

The build is `verified` when all of these hold (the status message and
`recipe_check` list the open ones):

1. `recipe.Load` succeeds on the directory (validation, pipeline, digests),
   and the recipe has at least one entry, a `game.start_screen` and a
   `client_size` equal to a live frame's size.
2. Every manifest entry has a passing `run_entry` that was not `observe_only`
   unless the entry has no input, with `stop_on_blocker`, whose `from_screen`
   was `game.start_screen`, made against the current definition of every node
   it can reach (a later patch to one of them makes the pass stale).
3. Every screen of the catalog was classified on a live frame, and every node
   with frame-space data (§3, measurement rule) or a screen signature hit on a
   live frame (`test_node` or a run's task detail), against its current
   definition.
4. No assumption is open.

`build.json` (next to `recipe.json`) records the status, the cap or the gap,
the session id, the recipe digest, each entry's passing run, each
confirmation's evidence id, the assumptions with their evidence, the spend,
the tool and input counts and the times.

## 6. The authoring guide (system prompt)

`harness.Guide` is the system prompt. It states the node semantics of
[design.md §8.4](design.md#84-the-node-type-set) and the rules the two live
recipes taught ([zzz_daily.md](zzz_daily.md), [genshin_daily.md](genshin_daily.md)):

- every consequential click is an `AliceRequire` on a fresh frame with readings
  for the evidence it needs; fixed points are `DirectHit` readings (Maa returns
  the ROI as the box);
- every screen has a signature; loading and transition frames are `unknown`,
  which an `AliceScreen` may expect; never make a signature so loose that two
  screens hit;
- a number is read by two OCR crops that must agree (`AliceCompare` `eq`)
  before it gates anything;
- spending goes through `AliceSnapshot` → input → `AliceVerifyDelta`;
- the recipe's `avoid` lists every label that must never be pressed;
- one screen is observed without input (screenshot, `ocr`, `test_node`) before
  a step that acts on it is enabled; labels and cards move and text drifts
  between versions, so measure on the current client;
- `run` never calls a model: `AliceDecide` with two eligible candidates fails;
- work in small verified steps: one entry at a time, run it, read the
  evidence, repair the data, run again.

It also lists the tools, the measurement rule, the done criteria and the
statuses, and tells the model to stop with `report_engine_gap` rather than
emulate a missing node with blind inputs.

## 7. Session state and resume

~~~text
~/.aliceloop/builds/<recipe name>/<session id>/
  session.json   rounds (model text, calls, results, image ids, spend), measurements,
                 confirmations, entry passes, assumptions, counters, caps, status
  tools.jsonl    one evidence.Event per tool call, in order
  images/        img-NNNN.png full frames and img-NNNN.model.png downscaled copies
  runs/          evidence of each run_entry (evidence.Run layout, design §8.7)
  spend-<n>.json the ledger of the n-th invocation (without --spend-ledger)
~~~

`session.json` is written atomically after every tool call and every model
reply. `build --resume` (or `--resume ID`) loads the newest (or named) session
of the recipe, reconnects (`find_window` again when the build had a
window), re-reads the recipe from disk, records calls of the last round that
never ran as `not executed: the build stopped before this call`, and
continues. Measurements made on images survive a restart; the live
controller and the model's reasoning do not.

## 8. `pkg/agent`

The harness implements `agent.Compiler` (`harness.Compiler`): a compile
request's task book becomes the build's task book and `OutDir` the recipe
directory; a `Repair` is appended to the task book as the owner's correction.
`agent.Runner`, `Classifier` and `Repairer` are not used: the harness runs,
reads evidence and repairs inside one model conversation, with finer steps
than a whole-recipe attempt, and its own done criteria replace the loop's
`passed`.

## 9. Dry run

`aliceloop build --dry-run` (the recipe directory is optional and defaults to
a temporary one) builds the simulator's menu chain with a scripted model: a
loopback HTTP server that answers Responses requests from a fixed script,
picking each step by the round number in the status message. It needs the Maa
runtime (`aliceloop runtime install`) and a CJK system font, so Maa's OCR can
read the simulator. The script asks for the executable (answered with the
`aliceloop` binary), launches (a no-op), finds the window, screenshots, OCRs,
writes the main screen, walks 角色 → 圣遗物 → 圣遗物推荐 → 来源 with single
clicks, writes the chain with the teleport as an `AliceRequire`, walks back,
confirms every signature and gate with `test_node`, runs the entry and ends
`verified`. The ledger is a temporary one and the fixture reports token
counts derived from the request size, so the printed spend shows the shape,
not a bill.

## 10. What is verified where

Offline (`go test ./...`, no Maa, no key): the loop against a scripted model
over a loopback Responses server with a fake backend (setup, observation,
patches, run_entry outcomes, `verified`); the Chat Completions encoding; caps
reached mid-round and resume from `session.json` after a new process;
an invalid patch refused with the validator's error; unmeasured pixel values
refused and accepted as assumptions; a click on an avoided label refused;
input tools refused before the start screen; the spend guard refusing a
request over budget; function tools, tool choice and image bounds in the
guard; the `games.json` store; RFC 6902 patches; the path question.

With the Maa runtime (skipped without it): `aliceloop build --dry-run`'s
whole script against `pkg/bridge/sim`'s menu world through Maa's OCR and
Tasker, ending `verified` (`pkg/harness/maabackend`).

Not verified: any paid model run; a real game window; the image token bound
against `gpt-6-astra`'s actual usage; Android.
