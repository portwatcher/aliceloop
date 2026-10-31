# Recipe cook harness (`aliceloop cook`, `pkg/harness`)

`aliceloop cook [RECIPE_DIR]` writes a recipe the way the ZZZ and Genshin
recipes were written by hand: look at the live game, measure, write a few
nodes, run one entry, read the evidence, repair, repeat, until every entry
passes live. A model drives that loop through tools; the harness owns the
caps, the measurements, the recipe file and the verdict. It is decision D3 of
[design.md](design.md#9-direction-2026-10-28).

It launches the game and sends inputs to it. Every model request costs money
and passes the spend guard; `--dry-run` shows the whole loop at $0 against the
simulator. The command was called `aliceloop build` until 2026-10-30; `build`
now only names its replacement.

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

A cook ends with one status, written to `cook.json` next to `recipe.json`:

| Status | When |
| --- | --- |
| `verified` | every done criterion (§5) holds; checked after every round and by `finish` |
| `capped` | a cap (§4) was reached; `cap` names it. `--resume` continues |
| `engine_gap` | the model called `report_engine_gap`; the model's words and the harness's class are recorded |
| `stopped` | interrupted (Ctrl-C, a closed terminal), the model replied without a tool call, or a fatal error; `--resume` continues |

### Starting a cook

~~~text
aliceloop cook [RECIPE_DIR] [--task FILE | --prompt TEXT] [--attach PATH]... [--game PATH]
               [--resume [--session ID]] [--budget-usd 5] [--max-tool-calls 200] [--max-inputs 60]
               [--timeout 2h] [--max-output-tokens 8192] [--image-long-side 1280]
               [--spend-ledger PATH] [--answers FILE] [--adb SERIAL]
aliceloop cook --dry-run [RECIPE_DIR]
~~~

`RECIPE_DIR` defaults to the current directory and names the recipe (its base
name, with characters a recipe name cannot hold replaced by `_`).
`harness.CheckRecipeDir` decides what happens to it: a directory with
`recipe.json` is continued (the cook reads it and the model extends or repairs
it); a missing or empty directory receives a new recipe; a directory with
other files and no `recipe.json` is refused with a message naming the fix,
and so is deriving into a directory that already holds a recipe. A
directory holding only `cook.json` and `attachments/` (a cook that stopped
before its first patch) counts as empty.

The task comes from `--prompt TEXT`, `--task FILE` or the interactive flow.
With neither, no `--resume` and no attached text, and with stdin and stdout
both terminals, `aliceloop cook` runs the interactive flow
(`internal/cooktui`, Bubble Tea v2 with Bubbles and Lip Gloss, all pure Go):

1. a prompt box with the recipe, its directory and whether it is new,
   continued or derived. Enter submits; Shift+Enter (reported by Windows
   consoles and by terminals with the kitty keyboard protocol), Ctrl+J,
   Alt+Enter or a trailing `\` then Enter insert a new line. Files pasted or
   dragged onto it are attached (below) and listed under the box; Backspace
   on an empty box removes the last one;
2. the game's executable, unless `--game` or an attached `.exe` gives it:
   the path `~/.aliceloop/games.json` remembers for the base recipe's (or the
   continued recipe's) `game.id`, a typed path, or "later" (the model asks
   through `ask_exe_dir`);
3. the budget, under the standing warning: model requests are billed, the
   cook launches the game and sends it input, the other caps, Ctrl-C stops
   and `--resume` continues. With a coding agent as the provider
   (`llm_provider: claude_code` or `codex`, [coding-agents.md](coding-agents.md))
   the warning says instead that the ledger meters none of its turns, so the
   budget is required but not reached and the plan's quota is the cost;
4. the running cook: the progress lines scroll above a meter (spend, tool
   calls, inputs, against their caps); `ask_user` and `ask_exe_dir` questions
   are answered inline (options by arrows, digits or a typed answer; Space
   toggles a multi-select; a path is checked to exist); the first Ctrl-C
   stops the cook, which saves its session, and a second leaves at once;
5. the end: the status, the recipe directory, `cook.json` and the session,
   with the `--resume` command when the cook did not verify.

Without a terminal, or with `--task`, `--prompt` or `--answers`, the cook runs
as a plain command: one line per tool call, questions on the terminal
(`clarify.Console`) or from `--answers FILE`. In Git Bash's mintty (a pipe,
not a console) the flow cannot start; run `winpty aliceloop cook`, or use
Windows Terminal. `cook --dry-run` on a terminal goes through the same flow
with the task prefilled and the budget simulated.

### Attachments and derivation

A file given to a cook (`--attach PATH`, repeatable; a paste or a drag in the
prompt box; on the console's Cook page a drop, a paste, a pick or a typed
path, where a browser's files are first uploaded to a staging area) is typed
by `harness.Attacher` (`harness.Attach` without a runs root) from
what it is, and the list travels as `harness.Options.Attachments`
(`{path, kind, name, digest, size, stored}`), which `session.json` and
`cook.json` record:

| Kind | What | What the cook does with it |
| --- | --- | --- |
| `recipe` | a directory with `recipe.json`, a recipe `.zip` (`recipe.Unpack`'s rules) or an installed recipe's name | the base to derive from; one at most |
| `run` | a run's evidence directory (its `run.json` has `recipe` and `entries`; no `recipe.json` beside it), or a bare run id that `harness.FindRun` finds as `<runs root>/*/<id>/run.json` (exactly one match; the CLI, the terminal flow and the console pass `~/.aliceloop/runs`). `name` is the run id, `digest` the SHA-256 of `run.json`, `path` the absolute directory. One entry pass's directory (a `run.json` with `run_id`/`success` and no `recipe`) is refused with a message naming its run two levels up | evidence to revise the recipe from (below); several are allowed. Nothing is copied: `stored` is `run`, and the session records the run under `imported_runs` |
| `text` | `.txt`, `.md`, `.markdown`, `.text` (UTF-8, at most 256 KiB) | appended to the task under `# Attached <name>` |
| `image` | a PNG, JPEG or GIF | stored in the session as `img-NNNN` of source `attach:<name>`, not live; sent with the first request beside the task and listed in every status message, so the model can `show_image`, `ocr` or `test_node` it. It measures and confirms nothing. A copy also goes to `attachments/<name>` (the attachment's `file`), named in the task with its digest, so a supplied world map is registered with `put_attachment` as a `world_map`; it never becomes a template |
| `executable` | a `.exe` | the game's executable: `ask_exe_dir` returns it (and stores it for `game.id`) without asking |
| `file` | anything else (a route, JSON, YAML, a BetterGI export) | copied to `attachments/<name>` in the recipe directory; the task names it with its digest and shows its text when it is UTF-8 and at most 16 KiB; the model registers it with `put_attachment` when the recipe uses it |

In the prompt box a reference is a quoted path, a `file://` URL (what some
terminals write for a dragged file), a `~/` path, an absolute or `./` path, a
path with a separator, or (as a whole paste on its own) a bare name of a file
or an installed recipe; Windows paths in MSYS form (`/c/Users/…`) are tried as
`C:\Users\…`, and outside Windows `\ ` escapes a space. A paste made only of
references attaches them; a paste with prose is text. On Enter, references
typed or dropped in as keystrokes (conhost types a dragged path) are taken
out of the text and attached, and the flow waits for another Enter. A
reference that names nothing (`and/or`) stays text.

**Deriving.** With a recipe attached, `harness.Open` resolves it like `run`'s
RECIPE argument (`recipe.Resolve`), checks it with `recipe.Load`, copies its
own files (`recipe.Files`: `recipe.json`, the pipeline, `image/`, the
attachments) into the recipe directory and renames it to the new name
(`recipe.json` rewritten, `pipeline/<new>.json` generated, the old pipeline
file removed). The session and `cook.json` record `from`: the base's name, the
source as given, the directory copied from, the SHA-256 of its `recipe.json`,
its entries and its screen and node counts. The first message says
"Derive this recipe from <base> and change what follows", the system prompt
gains a derivation section (`deriveGuide`) and the status message names the
base. The done criteria do not change: a derived recipe is verified on its
own, since none of the base's confirmations or passes carry over. The guide
tells the model to change only what the task asks, to re-confirm what the
task leaves unchanged with `test_node` and `run_entry` rather than
re-measuring it, and to measure only what it adds or changes. The measurement
rule already allows that: it checks the frame-space values of new or changed
nodes, so an untouched copied node passes `recipe_patch` and is confirmed by a
live hit like any other. `game.id` and the rest of the manifest may change
when the task says so.

**Revising from a run.** With runs attached, `harness.Open` reads each one's
`run.json` (`harness.RunSummary`, decoded locally rather than from
`pkg/runrecipe`) into an `ImportedRun` in `session.json`'s `imported_runs`:
`{id, dir, recipe, recipe_digest, recipe_match, game, started, ended, passed,
error, start, entries: [{entry, pass, outcome, optional, evidence_id}],
failed: [{entry, pass, optional, node, kind, reason, evidence_id, frames}]}`.
A failed pass's `node`, `kind` and `reason` come from its report
(`failed_node`, `failed_kind`, `failed_text`, else the error); its `frames`
are the last six AliceLoop events of its `events.jsonl` (not `maa.*`) that
judged a frame, as `{kind, node, error, frame}`. A start check that was not
accepted is a failure with an empty `entry` whose evidence is the run's own
directory. `recipe_match` compares the run's `recipe_digest` with the recipe
the cook starts from (the base's digest when deriving, else the digest of
the `recipe.json` it continues, both taken at `Open`): `same`, `other`, or
empty when either is unknown. The first message lists each run: when and on
which game it ran, whether it passed, the start check, every entry pass with
its outcome and evidence id, and for each failure the node, kind and reason,
the `read_evidence` ids and the frame paths; it says "the run was against
this very recipe.json" or that it ran against another version, so node
names must be checked. The system prompt gains `reviseGuide`: the runs are
evidence of what the game did, their judged frames are live frames of the
game's client to measure and test on, the model starts from the failed
entry (its events filtered by the failed node, then its frames), fixes the
data (an roi, a label, a signature, a missing screen, a recovery, a wait)
and only what the failure needs, and asks the user with `ask_user` when the
failure is the game's state rather than the data (a daily already claimed, a
resource at zero). The status message has one line per run: how it ended,
its ids, and that its outcome counts for nothing here. Importing confirms
nothing and creates no entry pass, the principle of deriving: every entry,
those that passed in the run included, must pass again in this cook's
`run_entry`. `cook.json` records `imported_runs` too.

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

**Spend.** With `llm_provider: claude_code` or `codex` (main, 2026-10-30) the model is the local coding agent's CLI (`pkg/agentcli`, [coding-agents.md](coding-agents.md)): no request reaches the guard, the ledger meters nothing and `--budget-usd` is required but never reached; the tool-call, input, output-token and time caps still bound the cook. Otherwise every request goes through `transport.WithSpendGuard`: the guard
reserves a bound before sending and settles on the reported usage. The model
is any OpenAI-compatible one the guard can price: `gpt-6-astra` and
`gpt-6-luna` from its built-in table, any other from the configured
`pricing` (USD per million input and output tokens, +10%), which the guard
applies to that model at `base_url`'s origin only; without a price the cook
is refused before its first request ([openai.md](openai.md#persistent-api-budget)). The guard
accepts function tools (their definitions are request bytes, so the input
bound already prices them), `tool_choice` and `parallel_tool_calls`. An inline
PNG whose header declares at most 2048×2048 pixels is reserved at
`3 × ⌈w/32⌉ × ⌈h/32⌉ + 1105` tokens instead of the two-million-token envelope
(a 1280×720 copy: 3865 tokens); any other image keeps the envelope. The bound
is wider than every published image-token formula but is not verified for
`gpt-6-astra`; usage above a reservation closes the ledger (existing guard
behaviour), so a wrong bound stops the cook instead of overspending.

**Ledger.** By default a cook has its own ledger, `spend-<n>.json` in the
session directory, opened with the remaining session budget
(`--budget-usd` minus what earlier invocations of the same session charged),
so `--budget-usd` is the whole session's allowance across resumes and a
resume with a larger value extends it explicitly. `--spend-ledger PATH` uses
a shared ledger instead, with the old meaning (a cumulative ceiling that can
only decrease).

**Questions.** `ask_user` and `ask_exe_dir` go through `pkg/clarify`: the
interactive flow's question view, the terminal (`clarify.Console`) on a TTY,
`--answers FILE` otherwise, or the console's Cook page. Without any, both
tools return "no user reachable" and the model must proceed or record an
assumption.

**Stopping inside native code.** A stop (Ctrl-C, the console's 停止, the
`--timeout` cap) cancels the cook's context, but every Maa operation ends in
a native wait (`MaaControllerWait`, `MaaTaskerWait`, `MaaResourceWait`) that
ignores it. So `maabackend.Backend` runs each operation on its own goroutine
and stops waiting when the context ends or the operation's bound passes:
`ConnectTimeout` (default 3 min, covering the elevated helper's permission
prompt) for `find_window`'s connect (window search, workbench, first
capture), `CallTimeout` (default 2 min) for a capture, an input, a
recognition, a classification and a reload, and the context alone for
`run_entry`, whose task is stopped through Maa first. A stopped call
records `interrupted` and the cook ends `stopped` at once. A timed-out
call is an error (`harness.ErrBackendTimeout`); `find_window` reports it as
a refused result without retrying. The abandoned operation keeps running,
a documented leak: its goroutine, the workbench and Maa's worker thread
stay until it returns, or until the process exits when it never does;
meanwhile every other operation is refused with `harness.ErrBackendBusy`,
and `Close` returns at once and releases the workbench when the operation
returns. The Win32 window search reads titles with `InternalGetWindowText`,
which sends no message (`GetWindowTextW` sends `WM_GETTEXT` to the
process's own windows, such as the desktop console's, and waits as long
as their thread is busy), and all searches share one `syscall.NewCallback`
(each new one is never freed, and about 2000 end the process). Maa logs to
`%TEMP%/aliceloop-maa-log` from its first load, so a hang before the first
`run_entry` leaves a log.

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
| `find_window` | `title` (null: `game.window_title`), `timeout_s` (0–300) | `{found, title, width, height}`; connects the cook's controller to that window: on Windows AliceLoop's own Win32 driver behind `maaext.DriverController` (foreground input; the elevated helper, one permission prompt, when the game runs as administrator), with `--adb SERIAL` Maa's ADB controller. Every live tool below needs it. A connect that does not finish within the backend's bound (3 min) is refused, not retried (§2, stopping inside native code) |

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
| `read_evidence` | `run`, `part` (`summary`, `events`, `task`, `frame`), `node`, `offset`, `limit` (≤ 50) | the events or task detail of a run, filtered; `frame` registers a judged frame of that run as a live image id. `run` is a `run_entry` run of this session, or an id of an attached run: `<run id>` is the run's own directory (its `run.json` and the start check's events and frames), `<run id>/<NN>-<entry>-<pass>` the pass under its `entries/`; anything else (`..`, an absolute path, another run, another shape) is refused |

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
| `put_attachment` | — | `{id, kind, path, source}` of a file already in the recipe directory (a route, a key-binding file, an attached map as `world_map`); the harness computes its digest. Only `image` attachments may live under `image/`, and a `world_map` must decode as a PNG or JPEG of at most `recipe.MaxWorldMapSide` a side |
| `remove_attachment` | attachment id | — (the file stays on disk) |
| `json_patch` | — | an RFC 6902 array (`add`, `remove`, `replace`, `test`) on the recipe document |

A patch is applied to a copy. It is kept only if `recipe.Validate` and
pipeline generation pass and the **measurement rule** holds; then
`recipe.json` and `pipeline/<name>.json` are written. Otherwise nothing
changes and the result is the validator's error or the list of unmeasured
values.

**Measurement rule.** The harness never writes a frame-space value the model
has not measured on a live frame. Frame-space values are a recognition's
`roi`, an action target's `rect`, ColorMatch and AliceHeading colour bounds,
image templates, `client_size`, the square `[x−r, y−r, 2r, 2r]` around an
`AliceNavigate` minimap's circle (field `<node>/action.navigate.localizer.minimap`)
and, for a minimap `anchor`, its template and its box's corner, the centre
minus the offset (`….minimap.anchor`): measured when a measured box starts
there (the anchor's `crop_template`, or a `template_match` hit of it).
A value is measured when:

- `roi` / `rect` / the minimap's square: it equals the `roi` of an `ocr`,
  `template_match`, `color_match` or `feature_match` call on a live frame
  that hit, or a box such a call returned; the minimap's square also when a
  `minimap_probe` of that block hit on a live frame;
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
| `scroll` | `x`, `y`, `notches` (−10…10) | `{image, screen}`; the point is placed only by a driver that can (the Win32 driver), otherwise the wheel turns where the cursor is |
| `key_hold` | `key`, `ms` (50–5000) | `{image, screen}` |
| `drag` | `x`, `y`, `x2`, `y2`, `ms` (50–5000) | `{image, screen}`: the left button (a touch) pressed at one point, moved to the other and released there: `Backend.Drag`, Maa's swipe, which reaches the Win32 driver's foreground drag (Interception device input, also through the elevated helper) or the ADB controller's swipe |

`run_entry` refuses an entry that is not a node, `observe_only` on an entry
whose reachable nodes (the `next`/`on_error` closure) include any input
action, and a non-observing run while input tools are disabled or while an
input node's gate is unconfirmed: the node's own recognition (or, for a
`DirectHit` node, its target or its `AliceRequire` readings) must have hit on
a live frame first. That is the rule "one screen observed without input before
its step is enabled".

Input tools (`click`, `key`, `scroll`, `key_hold`, `drag`, `map_stitch` and
non-observing `run_entry`) are disabled until a live frame has been classified as
`game.start_screen`. Before each input the harness captures a fresh frame and
OCRs it: a `click` whose point lies on (or within 3 px of) a text box that
contains an avoid label is refused, as is one whose `expect_text` is not under
the point or a point outside the frame; a `drag` (and each pan of
`map_stitch`) is refused when either end does; `key`, `scroll` and `key_hold` are refused while an avoid label is
visible anywhere on the frame. The avoid labels are the recipe's `avoid` list
plus the harness defaults (`充值`, `支付`, `付款`, `购买`, `兑换`, `删除`,
`注销`, `退出登录`, `Top Up`, `Pay`, `Purchase`, `Buy`, `Delete`, `Log Out`).
Recipe nodes are not bound by the defaults: a purchase belongs in an
`AliceRequire` with `AliceSnapshot`/`AliceVerifyDelta`, verified by a run.
Each input counts against `--max-inputs`.

### Maps

A minimap localizer (`AliceNavigate`, [design.md §5](design.md#5-navigation-pkgnav))
needs a `world_map`, a `map_frame` relating the route's coordinates to it,
and a minimap block measured on the client. A map image attached to the task
is registered with `put_attachment`; a game that ships no map image is
stitched from its own full-screen map:

| Tool | Arguments | Result |
| --- | --- | --- |
| `map_stitch` | `id`, `roi` (the map area, no HUD), `from`, `pans[]` (1–64 drag vectors), `ms`, `settle_ms`, `min_score` (0.5–0.99) | `{attachment, path, sha256, width, height, coverage, image, frames: [{image, drag, shift, score, origin}]}`: `attachments/<id>.png` registered as a `world_map` whose `source` names the frames, and the canvas as a stored image (not live) |
| `map_frame_fit` | `id`, `image` (a `world_map` id), `units`, `points[]` (2–64 `{x, y, px, py, note}`), `tolerance` (0.001–0.2) | `{attachment, path, origin_x, origin_y, scale, y_axis, scale_x, scale_y, residuals: [{note, px}], rms_px, max_px}`: `attachments/<id>.json` registered as a `map_frame` |
| `minimap_probe` | `image`, `minimap` (the localizer's block as JSON text), `near` (`[px, py]` or null) | `{hit, map_px, position, units, inliers, box, scale, square, searches, measured}`, or on a miss `candidates: [{box, count, scale}]` of the last (whole-map) search |

The model opens the map at one zoom, north up. The tool captures a frame,
and for each pan drags from `from` by the vector (one input each, guarded
like `drag`; refused up front when the pans outnumber the inputs left),
waits `settle_ms`, captures again and measures the map's translation inside
`roi` against the previous frame: zero-mean normalized cross-correlation,
exhaustive over every shift that leaves a quarter of each side overlapping
on a copy of at most 96 px a side, refined level by level to full
resolution (`stitch.go`, plain Go: deterministic, and no template under
`image/`, which Maa would cache by name). A pan is refused, and nothing
written, when the best shift correlates below `min_score`, when a distinct
second shift also clears it (a repeating texture) or when the overlap is
flat. The canvas follows the measured shifts, never the drags, so a map
that clamps at its edge or slides on is stitched where it went; each pixel
comes from the first frame that covered it, uncovered ones are black, and
a canvas over `recipe.MaxWorldMapSide` a side is refused. Every frame is a
live image of the session, so the evidence stays inspectable. Shifts are
whole pixels chained frame to frame: a pan at one zoom moves by whole
pixels, but a capture Maa rescales to `client_size` can blur them.

`map_frame_fit` relates the route's coordinates to the map's pixels:
`pixel = origin + coordinate × scale`, y negated for `y_axis: up`
(`node.MapFrame`). Each landmark pairs a world coordinate (a route waypoint,
the task) with the map pixel where it lies (a `feature_match` or
`template_match` hit of a crop on the map image, which measures nothing
on the frame but is the map's own pixel; a position the user typed). The x
and y scales are fitted apart first: x must grow eastward, the sign of y's
picks `y_axis`, and their magnitudes must agree within `tolerance`, since a
frame has one scale; then origin and the common scale are fitted by least
squares and each point's residual is reported. Points must differ in x and
in y and lie on the map. Neither tool overwrites a file under
`attachments/` that another attachment (or an attached file) holds.

`minimap_probe` runs the leg's own localizer once (`MinimapSpec.NewMinimap`,
`nav.Minimap.Locate`) on a stored frame, with the block's `map_frame` and
`world_map` from `recipe.Load`, through `Backend.MatchFeatures`: Maa's
`FeatureMatch` with `green_mask`, the template handed over by
`OverrideImage`, as in a run. `scale: 0` accepts a box of any size and
searches the whole map; the box's mean side over the minimap's diameter is
the `scale` to declare, and `inliers` against `min_inliers` says how much
margin a fix has. A miss returns the last search's candidates with their
counts and implied scales. With an `anchor` it first template-matches the
anchor, as the leg does at its start, and probes the circle where the
anchor puts it. A hit on a live frame measures the probed square for the
measurement rule; on a reference image it measures nothing.

### End

| Tool | Arguments | Result |
| --- | --- | --- |
| `finish` | `summary` | ends the cook `verified` if every done criterion holds; otherwise the list of open criteria (the cook continues) |
| `report_engine_gap` | `need`, `tried`, `node_kind` | ends the cook `engine_gap`. The harness classifies the need as `reserved_kind` (a declared but unimplemented kind such as the `map_marker` localizer), `controller_op` (an input the controllers lack) or `missing_node` (no node provides it) |

## 4. Caps

All caps are mandatory and have defaults; a cap reached ends the cook
`capped` with the session saved.

| Flag | Default | Counts |
| --- | --- | --- |
| `--budget-usd` | `budget_usd`, else 5 | dollars charged by the session's ledger (reservations before settlement included) |
| `--max-tool-calls` | 200 | tool calls over the session's life, resumes included |
| `--max-inputs` | 60 | `click`, `key`, `scroll`, `key_hold`, `drag` and each `map_stitch` pan over the session's life |
| `--timeout` | 2h | wall time of this invocation |
| `--max-output-tokens` | 8192 | per request (reasoning included) |

The model sees the remaining caps every round. A cap is checked before each
request and after each call; a round's remaining calls are not executed once
a cap is reached (they are recorded as `not executed`).

## 5. Done criteria

The cook is `verified` when all of these hold (the status message and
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

`cook.json` (next to `recipe.json`) records the status, the cap or the gap,
the session id, the recipe digest, each entry's passing run, each
confirmation's evidence id, the assumptions with their evidence, the spend,
the tool and input counts and the times, and the base (`from`), the
attachments and the attached runs (`imported_runs`) it started from.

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
- `run` calls a model only as its capped fallback (README): `AliceDecide` with two eligible candidates needs it, so keep candidates mutually exclusive;
- work in small verified steps: one entry at a time, run it, read the
  evidence, repair the data, run again.

It also lists the tools, the measurement rule, the done criteria and the
statuses, and tells the model to stop with `report_engine_gap` rather than
emulate a missing node with blind inputs.

## 7. Session state and resume

~~~text
~/.aliceloop/cooks/<recipe name>/<session id>/
  session.json   rounds (model text, calls, results, image ids, spend), measurements,
                 confirmations, entry passes, assumptions, counters, caps, status,
                 the base (from), the attachments and the attached runs (imported_runs)
  tools.jsonl    one evidence.Event per tool call, in order
  images/        img-NNNN.png full frames and img-NNNN.model.png downscaled copies
  runs/          evidence of each run_entry (evidence.Run layout, design §8.7)
  spend-<n>.json the ledger of the n-th invocation (without --spend-ledger)
~~~

Sessions of `aliceloop build` (before 2026-10-30) live under
`~/.aliceloop/builds/` with `session.json` version `aliceloop.build/1`;
`--resume` looks there after `~/.aliceloop/cooks/` (with the default
`--root`) and loads them, and the next save writes them in place with the
new version `aliceloop.cook/1`. A recipe directory's old `build.json` stays
until the next cook writes `cook.json` beside it.

`session.json` is written atomically after every tool call and every model
reply. `cook RECIPE_DIR --resume` (with `--session ID` for another) loads the newest (or named) session
of the recipe, reconnects (`find_window` again when the cook had a
window), re-reads the recipe from disk, records calls of the last round that
never ran as `not executed: the cook stopped before this call`, and
continues. Measurements made on images survive a restart; the live
controller and the model's reasoning do not.

### The console's view of a cook

The console's Cook page (README, "The console") runs the same `harness.Open`
and `Build.Run` in its own process. Three entry points serve it.
`Options.Observe` receives an `Event` per model reply (`round`, its calls not
run yet), per executed call (`call`, with summary, result and image ids), per
stored upload (`image`) and at the end, each carrying the counters and the
caps; it runs on the loop's goroutine. `Build.Upload` queues a screenshot the
user took; the loop stores it before its next request as `img-NNNN` of source
`upload:<name>`, not live, and the status message lists the uploads, so the
model can `show_image`, `ocr` or `test_node` it, which measures and confirms
nothing. `harness.Inspect(sessionDir)` reads `session.json` and the recipe
from disk and evaluates the done criteria per entry, screen and node, which
is safe while the cook runs because the session is replaced atomically (the
save retries the rename on Windows while a reader holds the file).
Questions reach the page through `clarify.Broker`; a path answer is checked to
be an existing file before the cook sees it.

The page's API (`internal/webui/builds.go`, `builds_api.go`,
`cook_request.go`): `POST /api/cooks` takes `{name | dir, task,
attachments: [path | installed name | example:<name>], staged: [ref], game,
dry_run, resume | session, adb, caps: {budget_usd, max_tool_calls,
max_inputs, timeout_minutes}}`; the server types each attachment and staged
file with `harness.Attach`, applies `harness.CheckRecipeDir` (deriving when a
recipe is attached), builds `harness.Options` through `CookSetup` and
answers with the cook's status. `session` (`cooks/<recipe>/<id>` or
`builds/<recipe>/<id>`, from `GET /api/cooks/sessions`, the newest 40 under
both roots) continues that session and takes no attachments.

Files the browser hands over by content are staged (`cook_uploads.go`):
`POST /api/cooks/uploads?stage=&item=&path=` writes one file's body to
`~/.aliceloop/drafts/.staging/<stage>/<item>/<path>` (an empty stage or item
starts one; a folder's files share an item), refusing names `recipe install`
refuses (`..`, absolute, backslash, drive or device names, trailing dots),
paths through a link, a file uploaded twice, a `.exe`, a file over 256 MiB
and a stage over 1 GiB or 10000 files. `POST /api/cooks/uploads/{stage}/{item}`
types the item: a file by `Attach`, a folder holding `recipe.json` as a base
recipe, any other folder as one attachment per file, each with the ref the
start request's `staged` lists; a refused item is removed. `DELETE` removes
one. `POST /api/cooks/attachments {paths}` types pasted paths for the page's
chips, and a recipe of either kind comes back with its name, game, entries,
screens and node count for the preview. `GET /api/cooks/draft?name=&derive=`
says where a name puts the draft and what `CheckRecipeDir` makes of it.
Stages untouched for 14 days are removed when a new one starts. In the
desktop window, `GET /api/desktop/drop?after=N` returns the real paths of
the next drop on the window (MyGo's `OnFileDrop`), which the page attaches
by path instead of uploading, and `POST /api/desktop/pick {folder}` opens
the native dialog.

The page's dry run is `cook --dry-run`'s script with three differences: the
executable question goes to the page unless a game path or an executable was
given; text and file attachments go through `placeFiles` (the script ignores
them); a base recipe and reference images are left out, logged as unused,
because the script names its frames `img-0001` onwards.

`GET /api/cooks` lists the console's cooks (`{cooks: [...]}`), and
`/api/cooks/{id}` serves the status, `/events` (server-sent: `status`,
`round`, `call`, `image`, `question`, `answered`, `upload`, `log`, `meter`),
`/images/{img-NNNN.png}`, `/answer`, `/upload`, `/stop`, `/recipe` (the
`Inspect` preview), `/recipe.json`, `/export` and `/install`. One cook runs
at a time, and none while a run drives the game. The old page address
`/build.html` redirects to `/cook.html`.

## 8. `pkg/agent` and `pkg/planner`

The harness implements `agent.Compiler` (`harness.Compiler`): one cook per
compile request into its `OutDir`, which fails unless the cook ends
`verified`. The task book becomes the cook's task book, its attachment files
are copied into the recipe directory (the model registers them with
`put_attachment`), and a `Repair` is appended as the owner's correction.
`Previous` is not copied; an interrupted cook continues with `--resume`.
`agent.Runner`, `Classifier` and `Repairer` are not used by the harness: it
runs, reads evidence and repairs inside one model conversation in finer
steps than a whole-recipe attempt, and its done criteria replace the loop's
`passed`.

The harness does not call `planner.Compile[T]`. A compile is one structured
reply; a cook is a conversation of tool calls whose results the model must
see before its next step. It reuses the same pieces instead: strict schemas
from Go types (`pkg/jsonschema`) for every tool's arguments, `pkg/clarify` for
questions, `pkg/transport` and the spend guard for every request. Assumptions
live in `recipe_patch` and the done criteria rather than in a reply envelope.

## 9. Dry run

`aliceloop cook --dry-run` (the recipe directory is optional and defaults to
a new temporary directory, which is kept for inspection) cooks the simulator's menu chain with a scripted model: a
loopback HTTP server that answers Responses requests from a fixed script,
picking each step by the round number in the status message. It needs the Maa
runtime (`aliceloop runtime install`) and a CJK system font, so Maa's OCR can
read the simulator. The script asks for the executable (answered with the
`aliceloop` binary), launches (a no-op), finds the window, screenshots, OCRs,
writes the main screen, walks 角色 → 圣遗物 → 圣遗物推荐 → 来源 with single
clicks, writes the chain with the teleport as an `AliceRequire`, walks back,
confirms every signature and gate with `test_node`, runs the entry and ends
`verified`. The ledger is a temporary one and the fixture reports token
counts derived from the request size (a quarter token per byte, 1000 per
image), so the printed spend shows the shape, not a bill: 21 rounds and 28
tool calls, about $5.78 at `gpt-6-astra`'s guard prices, which charge cached
input at the full rate. The dry run raises its simulated budget to $20.

## 10. What is verified where

Offline (`go test ./...`, no Maa, no key), in `pkg/harness`: the dry-run
script against a loopback Responses server and against Chat Completions,
with a fake backend that reads the simulator's text metadata and interprets
the menu-chain subset of a pipeline, ending `verified` with `cook.json`
written and the executable stored in `games.json`; the tool-call cap reached
in the middle of a round (the round's remaining call recorded as not
executed) and `--resume` from `session.json` in a new process finishing the
cook; the spend guard refusing the first request over budget before
anything is sent (`capped`, budget); an invalid patch refused with
`recipe.Validate`'s error; an unmeasured ROI refused, accepted as an
assumption, blocking the done criteria and closed by a live hit; a click on
an avoided label, a click whose `expect_text` is not under the point and a
key while an avoid label is visible all refused with no input reaching the
game; input tools and non-observing `run_entry` refused before the start
screen while `observe_only` runs; `report_engine_gap` ending `engine_gap`; a
reply without a tool call ending `stopped`; RFC 6902 patches;
`put_attachment`; `harness.Compiler` as an `agent.Compiler`. In
`pkg/transport`: function tools, calls and outputs on both APIs, the image
bound and the envelope for larger or unreadable images, refused tool
choices and tools. In `pkg/clarify`: the path question. In
`cmd/aliceloop`: cap validation, a missing key, `--game` answering the path
question, the argument and directory rules (two positionals, `--task` with
`--prompt`, `--attach` with `--resume`, a non-empty directory without
`recipe.json`, deriving into a recipe, a missing attachment), and `build`
naming `cook`.

Stopping inside native code (offline, no Maa runtime): in
`pkg/harness/maabackend`, a controller factory that never returns stands in
for a native call; a cancelled `Connect` returns at once, later operations
are refused as busy and `Close` does not block; a `ConnectTimeout` reports
`ErrBackendTimeout` and the backend is usable again once the call returns;
and a dry-run cook stopped while `find_window` hangs ends `stopped` with the
call `interrupted`. In `internal/webui`, the console's Stop ends a cook
whose `find_window` hangs, its release returns, and the next cook starts.
In `pkg/harness`, `find_window` refuses a timed-out or busy connect after
one attempt. In `pkg/bridge/win32` (Windows), the window
search finds a window of the test process whose thread never pumps
messages, and 2100 searches run without exhausting Go's callbacks.

Attachments and derivation (`pkg/harness`, offline): `Attach` types a recipe
directory, a packed `.zip`, an installed name, a `.md` text, a PNG, an
`.exe`, JSON and YAML files and a `.png` that is not an image, and refuses a
plain directory, a missing file and an unknown name; two base recipes are
refused; `CheckRecipeDir`'s four cases. `TestDeriveWithAttachments` derives
`zzz_liyue` from `examples/zzz_daily` with a task text, a reference image, a
route and an executable attached: the copy loads under the new name with the
base's pipeline file gone, the session records `from` with the base's digest
and entries, the task holds the text, the route is in `attachments/`, the
image is stored as a non-live `attach:` image and travels in the first
request, the system prompt ends with the derivation guide, the status names
the base, `ask_exe_dir` answers from the attached executable without a user,
and `cook.json` records `from` and the five attachments.
Revising from a run (`pkg/harness`, offline): `TestAttachTypesRuns` types a
fabricated run directory as `run` (name the run id, digest of `run.json`),
refuses one entry pass's directory naming the run and a cook session's own
`run_entry` run, finds a bare id with `FindRun` and `Attacher.RunsRoot`
(not without a runs root), and refuses an id under two recipes, glob
characters and a path. `TestReviseFromARun` derives from
`examples/zzz_daily` with a fabricated run of it failing at its second
entry attached by id: `imported_runs` holds the failure with its node,
kind, reason, evidence id and its two judged frames (a `maa.*` event with a
frame left out) and `recipe_match` `same`; the system prompt ends with
`reviseGuide` after `deriveGuide`; the first message names the failed
entry, node, reason, ids and frame path; the status has the run's line;
`read_evidence` reads the run's summary, the pass's events filtered by node
and its task, and imports the pass's frame and the start check's frame as
live images of source `run:<id>/…`; ten malformed or foreign ids and a
frame path leaving the pass are refused; no confirmation, pass or run
exists afterwards; after the cook ends `cook.json` and the reloaded
`session.json` hold the run. `TestImportedRunOfAnotherVersion`: a run of
another `recipe.json`, continued in place, is `other`. In
`pkg/runrecipe`, `RecipeDigest` hashes `recipe.json` and a marshalled
`Record` decodes through `harness.ReadRunSummary`. In `cmd/aliceloop`,
`--attach` takes a run directory and a bare id under an isolated home, and
the banner says where it failed; in `internal/cooktui`, a pasted run
directory is `run evidence`, the header says `revises from run …` (with a
base: `derived from …, revised from run …`) and the prompt asks what to fix,
naming the entry, node and reason.

`TestAttachedMapBecomesAWorldMap` attaches a PNG: it is a non-live image and
a copy in `attachments/` with the same digest, `put_attachment` registers it
as a `world_map` that `recipe.Load` decodes, a JSON file as a `world_map`
and a map under `image/` are refused, and `template_match` refuses it.

Maps (`pkg/harness`, offline): `measureShift` finds four known shifts of a
synthetic texture exactly and refuses another place, a flat sea and
repeating stripes (ambiguous). `TestMapStitchComposesMeasuredFrames` pans a
fake backend's 1400×800 map through a 560×300 map area five times, one pan
clamped at the map's edge and measured at 160 px instead of the 250 dragged:
the canvas equals the source pixel for pixel and `recipe.Load` decodes it
as a `world_map`. `TestMapStitchRefusesAnUnmeasurablePan`: a jump without
overlap is refused after two drags with nothing written, and a pan leaving
`roi` or more pans than inputs left before any input.
`TestDragIsGuardedLikeAClick`: an end on an avoid label and an end off the
frame refused, a plain drag counted as one input. `TestFitMapFrame`: two
exact landmarks give the frame back, four noisy ones of a y-up frame fit
within 0.4% of its scale, and one point, equal y, a mirrored x and scales
apart are refused; `TestMapFrameFitWritesAMapFrame` writes a frame
`recipe.Load` accepts and refuses an id that is no `world_map`, a pixel off
the map, an id of another kind and an attached file's name.
`TestMinimapProbeMeasuresTheMinimap` probes with a fake matcher that checks
the template is masked: a hit at scale 0 reports the fix, 42 inliers and
scale 1.5 and measures the square; too few inliers miss with the
candidates; a frame that is no `map_frame`, a square off the frame, a block
without a scale and an unknown field are refused. A probe on a reference
image hits and measures nothing. `TestMinimapProbeFollowsTheAnchor`: the
anchor's crop and a probe measure everything an anchored leg's node
carries, which `recipe_patch` then accepts without an assumption, and a
moved anchor moves the probed circle. In `pkg/bridge/win32`, the
foreground drag's order (focus, place, press, 20 moves, release), the
release after a failed move or a cancellation, and the elevated helper's
foreground swipe.

The interactive flow (`internal/cooktui`, no terminal needed): the path
parser on quoted paths, `file://` URLs (with and without `localhost`, and a
remote host refused), `~/` paths, several paths in one paste, a bare
installed name, prose with a slash, mixed prose, and an MSYS path on Windows;
the prompt box (Shift+Enter and a trailing `\` adding lines, a paste of a
recipe and a text attached and typed, a dragged path typed as keys attached
on Enter, Backspace removing the last attachment, a task carried by an
attached text alone, Esc going back, a bad budget refused, the executable
pick skipped); the question view (a single pick, a multi-select, a free
answer, a missing path refused, a skipped path); and the whole flow as a
Bubble Tea program on piped keys with a fake cook that prints, reports its
meter and asks a question, ending verified. In `internal/webui`: the Cook
page's directory rules and attachments; uploads typed like the terminal's (a
text, an image, a route, a packed recipe and a recipe folder as bases, a
plain folder as one attachment per file, a zip that is not a recipe refused
and removed); the upload rules (unsafe and device names, `.exe`, a file
uploaded twice, the stage cap, the file cap by `Content-Length`, a directory
junction inside the staging area on Windows); the start request carrying
staged refs, pasted paths, `example:zzz_daily` and an installed name, and
refusing staged refs that escape; typed pastes with the base preview; a cook
derived from an example through the API, writing the copy under the new name;
the 继续 list with a legacy `builds` session and a broken one skipped, and
continuing by key; the draft states; the desktop bridge's picker and drop
long-poll, and `desktop.Run` handing the window's drops and picker to the
console.

With the Maa runtime (skipped without it), in `pkg/harness/maabackend`: the
dry-run script against `pkg/bridge/sim`'s menu world drawn with a system CJK
font, every observation through Maa's OCR and probe tasks, the entry through
Maa's Tasker, ending `verified` (about 40 s). In `pkg/maaext`, `TestMinimapProbeMeasuresScaleThroughTheWorkbench` runs the
probe's localizer through `Workbench.MatchFeatures` on the simulator's
minimap at 1/1.5 of a 900×600 map: scale 0, whole map, the fix within 1 px,
46 inliers, scale 1.500, 0.55 s. In `cmd/aliceloop`,
`TestDryRunThroughTheInteractiveFlow` runs the same dry run through the
interactive flow on piped keys (Enter on the prefilled task, Enter on the
budget) until it ends `verified` with `cook.json` written. The dry run ran
from the command line as `aliceloop build --dry-run` on 2026-10-28 and as
`aliceloop cook --dry-run` on 2026-10-30.
In `internal/webui`, `TestNativeDryRunAsksThePage` runs the console's dry run
with a staged image and text and an example base: the executable question
comes to the page and is answered over HTTP, the text joins the task, the
base and the image stay out, and the cook ends `verified`.

Not verified: any paid model run, so no derived or attached cook has been
judged on a real model's behaviour; a real game window; `drag`,
`map_stitch` and `minimap_probe` on a real game (the foreground drag has
never panned a game's map); the image token bound
against `gpt-6-astra`'s actual usage; Android; the interactive flow on a real
terminal beyond what [verification.md](verification.md) lists.

## 11. Cost

Every request carries the guide (10 KB) and the 27 tool schemas (19 KB),
about 7k tokens, plus the task book, the status message (the recipe summary
grows with the recipe, capped at 120 node lines), up to 16 rounds of results
and the images of the two newest image-bearing rounds (a 1280×720 copy is
roughly 1–1.5k tokens). A request in the middle of a real cook is therefore
about 15–25k input tokens; output (reasoning, call arguments, node JSON)
about 1–3k.

Estimates for `gpt-6-astra` at the list prices in [openai.md](openai.md)
($10 input, $50 output per million; cached input is billed lower) and at
the guard's conservative prices ($22, $82.5, cached input at the full
rate), which are what `--budget-usd` counts:

| Scope | Requests | Billed (list) | Charged by the guard |
| --- | ---: | ---: | ---: |
| The dry-run shape (21 rounds, small frames) | 21 | — | $5.78 simulated |
| One ZZZ entry with 3–5 screens (Lottery, Handbook) | 40–70 | $8–20 | $20–45 |
| The ZZZ daily (5 entries, about 24 screens) | 200–300 | $45–85 | $130–175 |

These are estimates from the request sizes measured in the dry run, not a
measurement of a paid run. The guard reserves up to the image bound and the
full `--max-output-tokens` before each request, so the last requests of a
budget can be refused while a few dollars remain. Lower costs come from
`reasoning_effort: low`, a smaller `--image-long-side` (the model can crop
with `show_image`) and scoping a session to one entry; the first paid run
should be one entry with a small budget, such as
`--budget-usd 5 --max-tool-calls 40`, then resumed with a larger budget once
its log shows the model making progress.
