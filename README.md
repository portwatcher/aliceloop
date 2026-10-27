# AliceLoop

A Go actor framework for screen-driven tasks on Android and Windows. A fast tactical decider chooses semantic actions from a compact spatial state; an optional vision planner compiles recipes and handles unexpected UI states. The same capture → perception → decision → action loop runs against real targets and a deterministic 3D simulator.

AliceLoop is becoming an agent layer on top of [MaaFramework](https://github.com/MaaXYZ/MaaFramework): Maa's Tasker runs a compiled pipeline, and AliceLoop adds custom nodes for navigation, spending safety, screen classification and blocker resolution, plus an outer compile → run → evidence → repair loop. That pipeline path runs beside the recipe engine described below; see [pipeline bundles](#pipeline-bundles-maaframework-tasker) and [design §8–§9](docs/design.md#8-aliceloop-as-a-maaframework-extension-pipeline-path).

## Quick start

Requires Go 1.25 or newer (the official MaaFramework Go binding needs it). Building requires no C/C++ compiler and no MaaFramework installation.

```sh
CGO_ENABLED=0 go build -o aliceloop ./cmd/aliceloop
./aliceloop selftest
./aliceloop doctor
./aliceloop serve
```

The console opens at **http://127.0.0.1:7788**. Select **Try simulation**, then **Start run**. It shows screenshots, 3D coordinates, heading, waypoints, choice probabilities, and actor logs. Load your own YAML/JSON recipe with the file picker or editor. Stop releases pending input and cancels the run. The server accepts only loopback, same-origin requests.

For ZZZ's full daily routine, use `aliceloop run examples/zzz_daily.alice.yaml --ui`.
It handles coffee, the free daily lottery, video-store recommendations, activity
rewards through 400, then available battery. See [ZZZ daily setup](docs/zzz_daily.md)
for the verified client and starting screen. `zzz_daily_battery.alice.yaml` remains
the battery-only routine.

A Genshin Impact daily routine exists only as a natural-language specification
draft, [examples/genshin_daily.txt](examples/genshin_daily.txt). It has not been
compiled or run. [docs/genshin_daily.md](docs/genshin_daily.md) maps its steps to
the engine mechanisms they need: walking legs localized on the game's own map
(`map_marker` with `map_poi` targets), menus navigated from the whole screen's
text (`screen_text`), motion-based stuck detection, and bounded escalation. The
map and icon templates and the on-device calibration remain to be supplied.

The deterministic self-test runs four offline scenarios: a coordinate patrol that collects three targets, hits terrain on tick 3, detects the blockage and jumps free within 40 ticks; a walk in a world without a coordinate HUD, localized by template-matching the player marker and a crafting-bench icon on the game's map; a free flight that servos a HUD marker to the screen center, recovers from a debris snag and docks; and a menu chain tapped from full-screen text. SimOCR reads the text metadata of the immutable synthetic frames; it is not a substitute for optical recognition on a device, while marker and icon matching runs on the rendered pixels. The optional native integration test exercises actual MaaFramework image capture and OCR.

## Commands

| Command | Behavior |
| --- | --- |
| `version` | Version, platform, and supported drivers |
| `doctor` | ADB devices, runtime availability, and configuration status; never prints keys |
| `runtime install [--dir PATH] [--no-ocr]` | Download the official current MaaFramework release, verify its published checksum when supplied, safely extract it, and install the `MaaCommonAssets` OCR bundle unless `--no-ocr` is set |
| `sandbox [status\|up\|down] [--name NAME] [--port 5555]` | Inspect, start, or stop a containerized Redroid Android target via Docker and connect ADB |
| `compile -i task.txt -o task.alice.yaml [--image screen.png] [--base existing.alice.yaml] [--attach DIR] [--answers answers.json] [--no-interactive] [--max-output-tokens N] [--validation-repair-rounds N]` | Compile natural language, or adapt an existing recipe through a validated action/observation patch; on a terminal the planner can ask questions first, otherwise it proceeds on recorded assumptions (written to `task.alice.assumptions.json`); the result prints its macro task tracker |
| `run task.alice.yaml [--ui] [--max-ticks N] [--driver sim] [--no-recovery]` | Run until completion, cancellation, or a tick limit; `--no-recovery` stops on every escalation trigger instead of asking the planner |
| `run task.alice.yaml --resume` | Resume the adjacent checkpoint; only an identical recipe can reuse it |
| `serve [--port 7788] [--no-browser] [--keep-connected]` | Standalone console with recipe loading and run/stop controls |
| `bundle check DIR` | Validate a compiled pipeline bundle: references, parameters, attachment digests, generated pipeline |
| `bundle generate DIR` | Validate a hand-edited `aliceloop.json` and regenerate `pipeline/<name>.json` from it |
| `bundle run DIR (--window TITLE [--native \| --controller-url URL] \| --adb SERIAL) [--entry NODE] [--stop-on-blocker] [--evidence-root PATH] [--timeout 10m]` | Run a bundle (or one entry node of it) through Maa's Tasker and write its evidence; no model calls |
| `import bettergi --scripts DIR --out DIR [--map DIR] [--combat DIR]` | Convert a local bettergi-scripts-list checkout into an attachment pack: routes, the Teyvat map frame, combat macros and a report of which routes can run ([details](docs/bettergi_import.md)) |
| `selftest` | Offline closed-loop acceptance test, nonzero exit on failure |

`run` supports `--state PATH` for an alternative checkpoint and `--no-browser` with `--ui`. A CLI run's dashboard is read-only; stop that run with Ctrl+C. `--max-ticks 0` means no tick limit. An incomplete run that hits a positive limit exits nonzero and preserves progress.

`run --evidence-dir PATH` creates a new local directory containing PNG frames
and `events.jsonl` observations from the run. Existing directories are refused
so previous evidence is preserved. A write failure cancels the run and reports
the error. `map_fix` and `map_fix_error` events include the exact map frame used
for localization, its player/target readings, and navigation status, including
missing-marker failures; collecting this evidence adds no capture or input.
Screenshots can contain account information; keep this output private.

`compile`, `run`, and `serve` accept `--budget-usd 18` to enforce a persistent
cumulative API spending cap across processes. The default ledger is
`~/.aliceloop/spend.json`; `--spend-ledger PATH` selects another ledger. Requests
reserve conservative costs before sending; failed or unaccounted requests keep
their reservation. Use the same ledger for every command in a bounded job.
Restarting a command does not reset its spend, and a later larger cap does not
raise an existing ledger's cap. [Budget behavior and limits](docs/openai.md#persistent-api-budget)
describe accounting, blocked requests, and supported providers.

`compile --max-output-tokens N` sets the response limit for every compile request,
including clarification and validation-repair rounds (1–131072; default 8192). It is sent as
`max_output_tokens` for Responses or `max_tokens` for Chat Completions. The spend
guard reserves against that actual limit; the ledger and spending cap are
unchanged. A smaller limit may truncate the output, which fails compilation
without saving a recipe. This option does not change runtime decisions or recovery.

`compile --validation-repair-rounds N` opts into at most 0–3 additional requests
(default 0) to repair a completed response rejected by the output schema or by
recipe or patch validation.
Each retry retains the original conversation and appends the exact invalid model
output and validator error; the model must preserve all original task requirements
and guards. Repairs use the same model, output cap, usage reporting and persistent
spend guard. Growing context and every extra request are charged normally; a
budget refusal stops without sending. The repair count is independent of question
rounds and never resets during a compilation. Responses must report `completed`,
and Chat Completions must report `finish_reason: stop`, to permit repair. Transport
errors, timeouts, cancellation, truncation and clarification errors never
trigger repair. Only a validated result is saved; failed repair leaves any
existing output untouched. Schema validation does not replace reviewing the
result against the task. This option affects compilation only.

Every compile request carries a strict JSON schema of the reply, generated from
the Go recipe type, as Responses `text.format` or Chat Completions
`response_format`; the reply is checked against it before recipe validation, and
the provider must support `json_schema` structured outputs.
`compile --attach DIR` passes per-game data (templates, routes, maps, screen
catalogs, ROI sets, key bindings) listed in `DIR/manifest.json`: the model sees
the manifest only, never file contents, and may reference the listed files.
[Compile output](docs/compile.md) describes the reply, the assumptions and the
manifest format.

## Pipeline bundles (MaaFramework Tasker)

A bundle is a Maa resource bundle directory: `pipeline/<name>.json` for Maa's
Tasker, `image/` for templates, the per-game attachments (routes, maps), and
`aliceloop.json`, from which the pipeline is generated and which pins every
attachment by SHA-256. Bundles are the compile target that replaces the YAML
recipe; `compile` does not emit them yet.

Maa provides OCR, template/feature/color matching, input actions, `next`,
`[JumpBack]` handlers, `on_error`, timeouts, rate limits and hit limits.
AliceLoop registers these custom nodes once the Maa runtime has loaded:

| Node | Kind | Purpose |
| --- | --- | --- |
| `AliceScreen` | recognition | Classify the frame against the bundle's screen catalog; `unknown` is a real state, ambiguity never matches |
| `AliceCompare` | recognition | Exact decimal comparison of current numbers; unknown never matches |
| `AliceHeading` | recognition | The facing a HUD marker (a minimap arrow) shows, in degrees clockwise from up, as a number reading |
| `AliceBearing` | recognition | Bearing, distance or signed turn between two boxes on the frame (a map's player marker and an icon), as a number reading |
| `AliceDecide` | recognition | Choose among eligible next candidates; a decider is called only when two or more are eligible |
| `AliceRequire` | action | Authorize and locate one click, key, finite key hold (`hold_ms`), relative mouse `move` or timed key `macro` on a fresh frame; a macro may be observed while it runs (`watch` nodes stop it or tap a reflex key, `repeat` runs, a switch verified `until` a node hits, an `aim` at a node's box); refuse avoided labels and ambiguous targets |
| `AliceSnapshot` / `AliceVerifyDelta` | action | Record exact decimals before spending and verify the exact change afterwards |
| `AliceNavigate` | action | One closed-loop navigation leg (HUD coordinates and a coordinate route in this build) |
| `AliceResolve` | action | Hand a blocker to the resolver chain; the default pauses, notifies and resumes when the screen changes |

```sh
./aliceloop bundle check path/to/bundle
./aliceloop bundle run path/to/bundle --window "ZenlessZoneZero" --stop-on-blocker
```

`bundle run` uses Maa's Win32 controller, or with `--native` AliceLoop's own
Win32 driver including the elevated helper, or `--adb SERIAL` Maa's ADB
controller. It writes `~/.aliceloop/runs/<bundle>/<run id>/` with
`events.jsonl`, the frames AliceLoop nodes judged (including every screen
transition `AliceScreen` observed), Maa's own log, the task's node details and
`run.json`. A blocker no resolver handles pauses for you; `--stop-on-blocker`
ends the run instead. `--entry NODE` posts one node instead of the bundle's
entry, so one bundle can hold an observer and several sub-stages. Bundles are
written by hand until `compile` emits them: edit `aliceloop.json` (the ZZZ
example generates it with `examples/zzz_daily_bundle/gen/generate.py`), then
run `bundle generate DIR`.

A game that runs as administrator needs the elevated helper, which Windows
approves once per process. Keep one approved connection and reuse it from
every bundle run:

```sh
./aliceloop serve --keep-connected --no-browser          # leave running
./aliceloop bundle run examples/zzz_daily_bundle --entry Coffee --window ZenlessZoneZero --controller-url http://127.0.0.1:7788 --stop-on-blocker
```

The first run that captures through the console shows the permission prompt
and waits for it (one prompt per run, bounded by `--timeout`; an unanswered
prompt was declined after about two minutes on 2026-10-27, so approve it at
the PC); later runs reuse the helper, including after a run that `--timeout` or
Ctrl+C stopped mid-capture. The game must be able to take the foreground for
input: `bundle run` activates it before each click or key. Each console call
takes about 330–380 ms, enough for menus but not for combat reflexes.
[examples/zzz_daily_bundle](examples/zzz_daily_bundle) completed the whole
Zenless Zone Zero daily this way on 2026-10-27: video store, free snack box,
coffee (+80 battery verified), the four activity rewards, and four combat runs
on the 丁尼 template until the battery read 1 (each spend verified); see
[zzz_daily.md](docs/zzz_daily.md#pipeline-bundle-2026-10-27).
[examples/genshin_daily_bundle](examples/genshin_daily_bundle) ports the Genshin
menus, domain entry, rotation and commission claim the same way; it is checked
offline against the saved native frames only, see
[genshin_daily.md](docs/genshin_daily.md#pipeline-bundle-2026-10-27).
Other pipeline paths are verified against the simulator through MaaFramework
v5.14.3 on Windows. See
[design §8](docs/design.md#8-aliceloop-as-a-maaframework-extension-pipeline-path)
for the node parameters, the evidence layout and the known gaps, and
[§9](docs/design.md#9-migration-plan) for the migration from recipes.

Genshin routes and combat strategies from BetterGI's community repository
can be imported as attachments; the command reads only local files and never
copies map images or other game artwork into the pack:

```sh
./aliceloop import bettergi --scripts path/to/bettergi-scripts-list --out genshin-pack
```

`genshin-pack/import-report.md` lists every route, the actions it uses and
why it can or cannot run; see [docs/bettergi_import.md](docs/bettergi_import.md).

## Connect a target

### Android (USB or LAN)

Install Google's [Android platform-tools](https://developer.android.com/tools/releases/platform-tools), enable USB debugging, and authorize the computer. Use `adb devices -l` to identify the serial. For an already paired LAN target, set `adb_serial` to its `host:port`; the native driver runs `adb connect` before checking readiness.

```yaml
target:
  driver: adb
  platform: android
  adb_serial: "127.0.0.1:5555"
  screen_width: 1920
  screen_height: 1080
```

Native ADB uses `exec-out screencap -p`, tap, swipe, keyevent, and escaped text input. Exact keyboard holds require an Android `input keyevent --duration` implementation; older devices return an actionable error and can use Maa or touch/swipe recipes. The remote duration command owns key-down/key-up and is allowed to finish on cancellation. Android camera movement uses swipes, not the Windows relative mouse primitive.

[The daily-task example](examples/gacha_daily.alice.yaml) needs no OCR or API key because it executes a finite, ordered `tasks` list. Replace its sample tap positions with your device's controls before using it.

### Windows

```yaml
target:
  driver: win32
  platform: windows
  window_title: "AION2"
  screen_width: 1920
  screen_height: 1080
```

The driver finds an exact or partial visible window title and captures its client area with PrintWindow/BitBlt. Keyboard actions use SendInput scan codes so applications that poll keyboard state can receive held keys; clicks and swipes use window messages. Keyboard and relative camera input bring the target to the foreground, or report an error if Windows refuses focus. Switching windows during a key hold releases the key and stops the action. Stop also releases held keys. Some accelerated/protected windows do not expose useful images through these capture APIs or accept simulated input; use an appropriate Maa capture method when needed. Native Windows calls cannot be executed on macOS/Linux; selecting that driver there returns a descriptive error.

[The Windows keyboard check](examples/windows_keyboard.alice.yaml) waits ten
seconds for you to focus the target, holds W for one second, and captures the
result. Replace `window_title` with your game's visible title and start in an open
area where moving forward is safe. A completed task means Windows accepted the
input; compare the screenshots to confirm that the application responded.

Start AliceLoop normally. When the native `win32` driver (including Maa's native
fallback) connects to a target running with higher Windows privileges, it
automatically opens the Windows UAC permission prompt. Approve it to continue the
same run; there is no need to restart the console or open an Administrator
terminal. Declining stops that run and shows the reason. Simulation and targets
at the same privilege level do not request elevation.

Only a controller helper for that target window is elevated. The web console,
recipes, OCR/model requests, and credentials stay in the original process. The
helper uses a local named pipe restricted to the current user and administrators,
verifies both process identities, and exits when its owning connection closes.
Stopping while UAC is pending prevents input even if permission is approved
afterward; dismiss the Windows prompt to close it. Windows still requires you to
approve elevation, and approval does not guarantee a game accepts simulated input.

An opt-in `aliceloop serve --keep-connected` console retains one Windows target
connection between runs, so repeated tests against that same window can reuse
the approved helper. Held keys are released after each run. Changing the target,
losing the original window, or exiting the console closes the retained connection;
a run that its caller stops keeps it. It never silently attaches to a replacement
window. The console remains unelevated.
Current helpers cancel one request through an ID-bound release acknowledgement:
the canceled operation must finish and session-held input must be released before
another request can use the connection. Cleanup is independently bounded; missing,
invalid or failed acknowledgement closes the session without automatic elevation
retry. Parent disconnect still cancels input and exits the helper. This protocol
requires a newly started matching console/helper binary; it cannot upgrade or
revive an older running helper. A later fresh connection may request UAC again;
unattended callers that prohibit another prompt must stop after session loss.

A newer process can reuse that connected console by adding
`controller_url: http://127.0.0.1:7793` to the recipe's `target` (use the actual
console port). Keep every other target field identical to the original,
including `driver`, input methods, and reference dimensions; a changed target
causes the console to reconnect. Reserve this console exclusively for the new
process until its run finishes. The adapter serializes one bounded ordered
primitive or finite key batch per console run, disables remote recovery, and sends no perception
ROIs or model choices to the retained console. OCR runs locally through Maa in
the new process, without a paid vision fallback.

The console adapter captures each requested screenshot through a fresh,
input-free wait task. Use that next screenshot to verify a preceding input.
Every primitive waits for the server's final cleanup result; an earlier
completion marker cannot hide a key-release error. Screenshots also require
the current task's observed capture and matching finished identity.
It supports finite taps, holds, swipes, wheel, and camera movements, with extra
HTTP and capture latency. A timed relative movement or wheel sequence uses one
remote primitive: the retained controller generates the curve or sends each
notch with its interval. Delegation is limited to one second; longer operations
retain local subdivision. Duration/interval jitter is applied once. These bounded
operations provide no intermediate screenshots or local visual interrupt checks;
cancellation still stops and joins the owned remote run. Separate `key_down`/`key_up` and
`mouse_down`/`mouse_up` are unsupported because the old console releases held
input at every run boundary. A finite hold completes before the next perception
check; cancellation stops the owned console run and waits for release. Closing
the adapter keeps the original console and approved connection available.

The optional `TimedKeyTapBatch` capability combines a chain of single taps of
the same key separated by explicit `timing: exact` waits. Every tap is a finite
40 ms pulse; pulses plus waits must total at most 1000 ms. The runner checks fresh
safety observations before and after each batch, including at macro end. Different
keys, `wait_until`, holds, locators and other steps are barriers; active held keys,
humanized waits, repeats and longer chains keep their existing execution. There
are no visual checks inside the batch. The console also cancels execution one
second after this run's observed start timestamp, and rejects missing start or
cleanup evidence. Setup, final capture and cleanup add latency; cancellation and
release are not a real-time scheduling guarantee. A failed batch is never replayed,
and its cached action frame cannot establish completion or a held-input condition.

With Maa installed, a higher-privilege Windows target uses the same helper for
capture and input while Maa performs local OCR on the returned images. Foreground
Windows recipes (`input_method: 1`) also use native capture and scan-code input
when no explicit Maa capture or keyboard method is selected. If AliceLoop is
already running at the game's privilege level, no helper elevation is needed.

[The 3D patrol example](examples/aion2_gathering.alice.yaml) demonstrates coordinate OCR, prompt interaction, flight gauge handling, and recovery from stuck movement. Its world coordinates and ROIs are samples and must match the target.

[The Zenless Zone Zero daily battery example](examples/zzz_daily_battery.alice.yaml) demonstrates coordinate-free dynamic loop execution (`when` triggers, `complete: true` battery depletion exit, `reflex: true` mid-combo Gold/Red Flash parries, `LMB`/`RMB` mouse actions, and `key_down`/`key_up` movement chords).
See [ZZZ setup and completion behavior](docs/zzz_daily_battery.md) for the verified
Chinese PC workflow, partial-battery card selection, and runtime prerequisites.

### MaaFramework and OCR

```sh
./aliceloop runtime install
```

The installer uses [official MaaFramework release assets](https://github.com/MaaXYZ/MaaFramework/releases), including `macos-aarch64`, `macos-x86_64`, `win-x86_64`, and `linux-x86_64`. Versions live under `~/.aliceloop/runtime/`; an atomic manifest selects the current installation. `ALICELOOP_MAA_LIB_PATH` can point to an existing library or its directory.

`aliceloop doctor` reports both the installed library and whether the
official Go binding (`maa-framework-go`) can load it for pipeline bundles.

Use `auto`, `maa`, `maa_adb`, or `maa_win32` for runtime control. An absent/unloadable library falls back to the native platform driver and logs the reason. A loaded but incompatible ABI or a target connection failure is reported explicitly. Recipes may set `target.adb_config` (JSON object for Maa emulator extras such as MuMu/LDPlayer shared-memory background mode), `target.screencap_method`, `target.input_method`, and `target.keyboard_method`.

By default, `aliceloop runtime install` also downloads the [MaaCommonAssets](https://github.com/MaaXYZ/MaaCommonAssets/tree/main/OCR) PaddleOCR v4 ONNX bundle into `~/.aliceloop/runtime/resource` (pass `--no-ocr` to skip) with:

```text
resource/
  pipeline/default.json     # at least an empty JSON object: {}
  model/ocr/det.onnx
  model/ocr/rec.onnx
  model/ocr/keys.txt
```

The `maa` driver automatically loads `~/.aliceloop/runtime/resource` when present, or you can point `ALICELOOP_MAA_RESOURCE_PATH` to a custom [Maa resource bundle](https://github.com/MaaXYZ/MaaFramework/blob/main/docs/en_us/1.1-QuickStarted.md). Alternatively, configure a vision-capable OpenAI-compatible endpoint. The vision recognizer sends only each cropped ROI to that endpoint. Slow recovery sends the screenshot and compact state. Missing OCR prerequisites are reported before connecting to a target or requesting Windows elevation. Explicit native drivers need a vision OCR endpoint; use `auto` for Maa OCR. `sim` remains fully offline.

## Configuration

Optional `~/.aliceloop/config.yaml`:

```yaml
base_url: https://api.openai.com/v1
model: gpt-6-astra
llm_api: responses
reasoning_effort: low
planner_web_search: false
api_key: ""
api_key_file: ~/.aliceloop/openai_api_key
decision_provider: openai_decisions
decision_model: gpt-6-luna
decision_images: true
decision_timeout_ms: 10000
budget_usd: 18
spend_ledger: ~/.aliceloop/spend.json
jev_endpoint: ""
jev_api_key: ""
adb_path: adb
maa_resource_path: ""
timeout_seconds: 120
```

Environment variables override corresponding values:

- `ALICELOOP_API_KEY`, `ALICELOOP_API_KEY_FILE`, `ALICELOOP_BASE_URL`, `ALICELOOP_MODEL`
- `ALICELOOP_LLM_API`, `ALICELOOP_REASONING_EFFORT`
- `ALICELOOP_DECISION_PROVIDER`, `ALICELOOP_DECISION_MODEL`, `ALICELOOP_DECISION_TIMEOUT_MS`
- `ALICELOOP_BUDGET_USD`, `ALICELOOP_SPEND_LEDGER`
- `ALICELOOP_JEV_ENDPOINT`, `ALICELOOP_JEV_API_KEY`
- `ALICELOOP_ADB_PATH`, `ALICELOOP_MAA_LIB_PATH`, `ALICELOOP_MAA_RESOURCE_PATH`, `ALICELOOP_RUNTIME_DIR`

The private key file contains just the key and stays outside the repository; an explicit `api_key` or `ALICELOOP_API_KEY` takes precedence. The example opts into OpenAI Decisions for tactical ranking and Astra through Responses for compilation, recovery, and fallback vision OCR. [Setup, costs and verification](docs/openai.md) explain these independent model roles. Without these settings, the backward-compatible defaults remain Chat Completions with `gpt-4o-mini` and legacy tactical selection. No API credentials or paid calls are required for ordinary tests or selftest.

A custom base URL can use a local model without an API key. Set the base to the API root, usually `http://127.0.0.1:8000/v1`. Models used for OCR/recovery must accept images; a legacy tactical logprobs model must support Chat Completions and single-letter choice output.

Provider selection: explicit `decision_provider: openai_decisions` → configured Jev endpoint → OpenAI-compatible logprobs → offline heuristic. Decisions uses `/v1/decisions`, not the custom Jev JSON protocol or Chat Completions. It compares matching ordinary guarded actions; reflexes, observed completion, ordered tasks, and single eligible actions execute locally. Failed guards stay excluded. A guarded action is checked again after ranking to reject changed prerequisites. With `decision_images: true`, the current full screenshot accompanies the compact state; the default is false. Cloud calls block tactical ranking until their bounded timeout and do not guarantee combat reaction timing.

Request failures produce an explicit fallback log entry. Competing guarded actions fall back to recipe order; unguarded actions use heuristic rules. The heuristic supports the documented semantic choice IDs; it does not interpret arbitrary natural-language rules. Custom action names need a model, a matching guard, or an ordered `tasks` list.

The Jev adapter sends an object `{state, context, choices}`, with `state` as JSON and each choice as `{id, description}`. It accepts a score array or an envelope containing `choices`/`probabilities`, each with `{choice_id, probability, reason?}`. Scores are validated, normalized, and sorted; unknown/duplicate IDs and invalid probability values are rejected. No unverified vendor URL is assumed: supply your endpoint explicitly.

The logprobs adapter supports up to 26 candidates (A–Z), normalizes returned valid-token log probabilities with stable softmax, and distributes 0.95 confidence to a valid returned letter if logprobs are omitted. An endpoint that rejects the logprobs request falls back to the offline decider.

## Recipes and execution

[docs/discussion.md](docs/discussion.md) records the initial architectural discussion, and [docs/design.md](docs/design.md) describes the resulting specification and patrol recipe. YAML and JSON use the same strict version `1.0` schema; unknown fields, duplicate IDs, unsupported primitives, nonfinite coordinates, and invalid timing limits are rejected.

- ROI types: `ocr_coords`, `ocr_text`, `ocr_number`, `screen_text` (every text block on the frame with its box, for UI or text target navigation), `template` (optional `rotations: N` matches a marker drawn pointing up at N orientations and reads `rot DEG`), `color` (hex `#RRGGBB` or presets `gold_flash`, `red_flash`, `blue_flash`), `color_fraction` (numeric coverage), `color_rank` (relative selection among repeated indicators), `color_component` (one connected color signal), and `yolo` (MaaFramework `NeuralNetworkDetect`). Rectangles are `[x,y,width,height]`; all values ≤1 select normalized coordinates, otherwise pixels. Template paths in file-loaded recipes resolve relative to the recipe. `threshold` defaults to 0.9 for templates and 0.02 for color ROIs. Detected OCR, template, color, and YOLO bounding boxes (`TextBlock`) and up to 16 bounded ROI readings are recorded on the Blackboard.
- OCR text/number ROIs can extract one capture with `text_pattern: '^([0-9]+)/([0-9]+)$'` and `text_group: 1` (left field) or `2` (right field), after exactly one complete pattern match. Zero or omission retains the entire match. Positive groups must exist in the pattern; missing, ambiguous, nonparticipating or whitespace-only captures produce no reading. Captures are trimmed. This preserves the whole field format before strict numeric comparisons or snapshots, without splitting a varying-width pair into separate crops.
- `color_fraction` always reads 0–1, including zero; optional `color_axis: horizontal` or `vertical` counts columns or rows with at least `min_coverage` matching pixels (default `0.1`). This tolerates text drawn over a meter, but reads colored coverage rather than an exact resource percentage. Require an independent current-frame HUD presence signal before acting on low coverage. `color_rank` uses, for example, `rank: {parts: 4, axis: vertical, order: min, min_gap: 0.08, reference_min: 0.12}` to identify one distinct slice by its one-based index; all other slices must meet the reference bound. `order: max` requires `reference_max` instead. Ties, missing references and absent UI return empty. Both types use `color`/`tolerance` and reject `threshold`.
- `color_component` uses `component: {hue: [300, 330], min_saturation: 0.7, min_value: 0.7, min_area: 0.0002, max_area: 0.02}` to locate one eight-connected signal. Hue endpoints are in [0,360) degrees (use 0 for red), with a decreasing pair wrapping through red; areas are matching-pixel fractions of the ROI. Zero candidates return empty; multiple qualifying candidates fail closed. Optional `connect_radius: 0.01` groups nearby fragments by square dilation with radius `ceil(connect_radius × ROI shorter side)`; 0 (default) preserves exact connectivity and values above 0.05 are rejected. Expansion only determines groups: bounds and area still use original matching pixels, and all qualifying groups must be unique. It never selects the largest component. No template, fixed position, `color`, `tolerance` or `threshold` is used. A full-frame component can supply `navigation.hud_marker.marker`; without a distance readout, the leg must have an observed `until`. The default synthesized search never walks forward when a marker is missing, and color-area animation does not count as navigation progress.
- Inputs: `tap`, `tap_text` (`tap_ocr_text`), `swipe`, `key_tap`, `key_hold`, `key_down`, `key_up`, `mouse_click`, `mouse_hold`, `mouse_down`, `mouse_up`, `mouse_move_rel`, `wheel`, `wait`, and optional driver-supported `text`. On Windows, `key_tap`/`key_hold`/`key_down`/`key_up` and the `mouse_*` steps support `LMB`, `RMB`, and `MMB` via `SendInput` (`mouse_*` steps default to `LMB`), and setting `target.input_method: 1` switches `tap(x,y)` from `PostMessageW` to foreground `SendInput` cursor clicks. Any keys or buttons pressed with `key_down`/`mouse_down` are automatically released when the macro finishes, times out, or is interrupted, and when the driver closes.
- A press can last until an observation instead of a fixed time: `mouse_down`, then `wait_until` on the cue, then `mouse_up`. A charged attack held until its charge bar fills reads `[{action: mouse_down, key: LMB}, {action: wait_until, until: {roi: charge_bar_top, not_empty: true}, timeout_ms: 3000}, {action: mouse_up, key: LMB}]`; on timeout the button is released and the follow-up skipped.
- `wheel` turns the mouse wheel `dy` notches, positive scrolling down (toward the user), one notch per `SendInput` `MOUSEEVENTF_WHEEL` event with `interval_ms` between notches. Without `x`/`y` it scrolls wherever the cursor is; with them the cursor moves to that point first (pixel coordinates scale like `tap`). On Android (ADB or Maa ADB) each notch becomes a 120-pixel swipe from `x`,`y`, which validation then requires. To scroll until something is highlighted, repeat a guarded choice such as `when: {roi: interact_highlight, not_contains: 合成}` with `steps: [{action: wheel, dy: 1}]`.
- `wait_until` uses `until: CONDITION` and a required `timeout_ms` (1–300000) to confirm a fresh observation before a follow-up. A timeout skips the remaining macro steps, releases held input, and returns the dynamic loop to observation; it does not mark the choice, ordered task, or completion successful. Offline mode evaluates the current synthetic observation once. Capture/OCR may overrun the timeout, but late observations do not permit the follow-up.
- Step `timing: exact` disables random duration/interval jitter for charge thresholds; the default `humanized` timing retains it. Interrupt checks and operating-system/capture latency still apply. Holds remain holds, rather than repeated taps.
- The target window may be any size. Pixel `tap`, `swipe`, and `wheel` positions scale from `target.screen_width`/`screen_height` to the captured client size, and `template` images calibrated at the reference size are rescaled to the live frame. Normalized ROI rects hold at any size with the same aspect ratio; a different aspect ratio moves edge-anchored HUD elements and needs re-calibrated rects. OCR text clicks already use captured coordinates; relative mouse movement is unchanged. Omit the reference dimensions to use raw pixels.
- Template assets may use binary alpha masks to exclude variable backgrounds. Single and rotated matching ignore transparent pixels, reject empty masks, and retain all visible samples during exact masked search. Resizing a masked asset retains only fully supported pixels instead of blending the unknown background into its colors. Use enough visible detail to distinguish the target; an ambiguous rotation should use displacement-based map heading.
- A non-rotated template can explicitly set `sampling: half_pixel` to search the full ROI at X/Y phases 0 and 0.5. It keeps the original support and threshold, then suppresses overlapping detections across all four phases. Omission retains integer sampling; other ROI types or rotations cannot combine with this option. Readings report phase and support; boxes use the integer floor of the sampled origin. Ordinary single-best readings still do not prove uniqueness: `tap_match` and direct map anchors require a complete distinct-candidate result. The map capture shares that result only on its own frozen pixels and matching ROI/effective-template parameters. Overflow or cancellation returns no partial result. A fractional direct anchor may navigate directly, but a later miss stops before occlusion tracking; integer-phase anchors retain existing tracking. `target_occlusion` requires integer sampling for the player marker. See [template support](docs/design.md) for bounds.
- Navigation is one loop over four interfaces the recipe declares ([design §5.1](docs/design.md)): a **localizer** (`hud_coords` reads coordinates the HUD prints; `map_marker` opens the game's full map with a declared macro and observed completion, template-matches the player marker, and reads the heading from a rotated template, the view cone, or a forward probe; optionally `heading_roi`, a north-up minimap arrow), a **target source** (`waypoints`; `map_poi`, an icon template or map label on the same map frame; `hud_marker`, a tracked marker on the live screen with a distance readout), a **steering model** (`ground`: forward key and mouse yaw, jump when blocked; `free_6dof`: pitch, yaw, roll and thrust that servo the marker to the screen center), and a **progress signal** (displacement between fixes, the shrinking readout, the `motion` ROI). A stage becomes a navigation leg with `navigate: {target: map_poi, poi: bench_icon}` or `navigate: {target: hud_marker}`, and completes on its `until` (usually the interaction prompt) or, without `until`, on arrival. Key bindings and initial gains live in `navigation.controls`; turn, pitch and roll gains recalibrate from what each command achieved. Steering runs locally, without decision requests; reflexes and guarded choices still come first, and recipe choices named `move_forward_probe`, `turn_left`, `turn_right` or `unstuck_*` replace the synthesized macros. Waypoint routes keep the 3D KD-tree (with optional `cluster` stickiness), forward-probe heading estimation, Z-axis rules (`ascend_*`/`fly_up`, `descend_*`/`fly_down`), chirality correction, stuck detection, and OCR spike rejection; only the nearest unvisited waypoint and a compact `navigation` summary enter tactical context, not the full route.
- A visible world label can guide the same loop with `navigation.hud_marker: {marker: screen, marker_text: Guide}` and `screen: {type: screen_text, rect: [0, 0, 1, 1]}`. `marker_text` is 1–64 Unicode characters, matched against one complete current OCR block, case-sensitive after trimming surrounding whitespace. It does not use substring or fuzzy matching. Missing, duplicate or invalid text boxes stop before navigation input, including search; no previous box is reused. Every such stage requires an observed `until`, even with a distance readout: seeing the target label is not proof the interaction is available. Every satisfiable `until` path needs positive world evidence, and a condition satisfied by the target label alone is rejected. For several HUD targets in one recipe, a stage can use `navigate: {target: hud_marker, poi: screen, text: Guide}`; `poi` overrides the marker and `text` selects its exact label. The override keeps global `fov_deg` but drops its distance readout, and needs an observed `until`. Omit `poi` to keep the global target; omit `text` for a non-text override. Switching stages clears the old target and speed estimate. Bearing and pitch changes can show progress; box growth cannot bypass the three-unchanged-observation stop.
- For a player marker whose orientation is ambiguous, set `navigation.map.heading: displacement`. Rotated templates still locate the marker, but the loop learns heading only from displacement after a short forward probe. This mode cannot be combined with `map.cone` or `navigation.heading_roi`. The default `template` mode preserves visual heading: a valid cone overrides the marker rotation; absent visual heading, the loop probes as before. Blocked probes do not create a heading and still count toward stuck detection.
- When the player marker temporarily covers a map POI, optional `navigation.map.target_occlusion: {max_fixes: 3, max_age_ms: 30000}` tracks it against the most recent uniquely detected target frame. Each new frame must independently match the player and prove one translation using distributed surrounding texture. Occlusion inference requires the projected target to overlap the player's actual alpha support throughout registration uncertainty, and enough remaining visible target pixels must still meet the original template threshold. The original matching mask proves overlap, while a separate possible-coverage mask from the original alpha asset excludes every positive bilinear scaling/rotation contribution from visibility; it adds no search or angle margin. Insufficient certainly visible support stops instead of becoming a hidden-target exception. Local quarter-pixel refinement excludes every interpolation footprint touching possible player support and must pass that threshold on both shared support and the complete visible support of each candidate. If actual alpha overlap is insufficient, only a full-support template match on a half-pixel grid inside the same 1–2 pixel registration uncertainty can continue; every original template sample and the original threshold are retained, and evidence identifies `full_support_phase` instead of claiming occlusion. Tracking never updates its own anchor, expires after the configured limits (at most 8 fixes/60000 ms), and logs `tracked` with anchor, age, translation and support. It cannot start without a direct anchor, relax template thresholds, or establish arrival: opted-in map legs require positive world evidence on every `until` path and a single non-rotated target template.
- A `motion` ROI reads the mean luminance change inside its rectangle since that ROI was last observed, as `motion 0.0123`; the first look is empty. Conditions use `min`/`max` on it. `navigation.motion_roi` names one such ROI as a second displacement signal: stillness below `navigation.motion_stuck_threshold` (default `0.01`) for `stuck_ticks` consecutive observations after a choice marked `moves: true` (or a documented movement ID) sets `is_stuck`. The synthetic reading `is_stuck` may be used in conditions without declaring an ROI; it reads `stuck` or empty, so a `reflex` guarded on `{roi: is_stuck, not_empty: true}` can jump or strafe, and executing it clears the detector. Stillness is also sampled between the steps of a `moves: true` macro, at most once per tick interval, so a blocked walk interrupts the hold instead of being noticed after it.
- Menus are UI legs without per-page ROIs ([design §5.5](docs/design.md)): one `screen_text` ROI over the whole frame and a stage `ui: {goal, path, avoid}`. With an explicit `path`, the furthest visible label is tapped locally; if none is visible, the engine waits for the next observation without ranking unrelated text or unguarded choices. Only goals without a path use OpenAI Decisions or the offline heuristic to rank blocks against the goal, plan item and knowledge rules. Labels containing an `avoid` entry are never candidates. Repeated taps or path waits on the same stable menu escalate with the screenshot (default three UI actions), even when chosen labels alternate. Small, low-confidence OCR variations do not reset progress. Explicit ROIs remain for numeric readings, prompts and combat cues. A recipe whose stages are all navigation or UI legs needs no choices of its own.
- An unlabeled square control beside text can use `ui.selector` instead of `path`: `{anchor_pattern: '^4$', below: Recommendations, above: Attributes, order: topmost, adjacent: left, shape: square}`. The same full-frame capture supplies text and automatically detected closed borders. Text boundaries and the selected row must be unambiguous, and the nearest adjacent control must be distinct. This local selection needs no model call, template, per-page ROI or pixel offset; a missing or ambiguous observation stops the stage. `order` defaults to `unique` and also supports `bottommost`; `adjacent` supports `left` and `right`. A later observed `until` still proves the result.
- A row of unlabeled circular controls can use `{shape: circle, below: Rewards, above: Balance, order: leftmost, expected_count: 4, index_roi: claimed}`. Both text boundaries and `expected_count` (2–32) are required. Full-frame radial edges must form exactly one complete row with similar sizes, alignment and spacing; circles inside framed cards or mostly explained by text are excluded. Distant same-height controls may form separate groups, but a similarly spaced extra circle at either end prevents selecting a shorter subset. Duplicate or overlapping detections, an extra or missing row member, a second qualifying row, detection overflow or an invalid index cause no input. `index_roi` optionally names a current-stage `ocr_number` reading containing only a nonnegative ASCII integer: `0` selects the leftmost circle, then `1`, etc.; without it the first circle is selected. Missing, fractional, signed or out-of-range readings fail closed. Geometry proves location only: `ui.require` must establish current eligibility before each input, and `until` must establish completion.
- The right endpoint of a complete circular peer group can use `{shape: circle, below: Rewards, above: Balance, order: rightmost, group: aligned_peers, expected_count: 5}`. Both boundaries and an exact count of 2–32 are required; `index_roi` is forbidden. All similar-size, same-height candidates form complete groups before selection, with overall size/alignment checked against gradual drift. Spacing may be irregular. Exactly one complete group must have the declared count, with no duplicate/overlapping members or horizontally ambiguous endpoint. Smaller isolated decoration circles cannot replace a missing peer. Bare `rightmost` is rejected, and the existing `leftmost` row form does not accept `group`. The stable action ID is `ui_tap:rightmost circle`; use current `ui.require` evidence and observed completion to establish the action’s permission and result.
- A UI leg can declare `ui.require: CONDITION` to authorize each automatic tap, scroll or activation from current evidence. It is checked before ranking and again on the final fresh capture shared by safety, completion, eligibility and target localization. False, missing or malformed readings stop without input or a new model request; prior-stage success is not an input guard. Require positive current evidence on every satisfying path; history, empty/synthetic predicates, inactive/map-only ROIs and negative-only alternatives are rejected. All referenced values must be nonempty, with strict complete decimals for numeric signals. A required free-form goal cannot have unguarded recipe fallback choices; separately guarded choices and reflexes retain their own authorization. Omission preserves existing behavior.
- A menu with an adjacent letter key hint can use `ui.focus: {key_hint: F, target: Craft, scroll_dy: 1, max_steps: 6}` instead of `path` or `selector`. The full-frame text and a dynamically detected bright key cap identify the selected row; local OCR must read the exact key. Every input first captures again, checks safety and completion, and verifies one current key hint and its row. It sends one scroll notch until the target is selected, activates the key once, then waits for the stage's observed result. The target label alone cannot prove completion. `key_hint` is one uppercase letter, `scroll_dy` is ±1, and `max_steps` is 1–32. Missing or ambiguous hints, a changed row group, cycles and exhausted steps stop. A real selected-row change counts as progress; the three-unchanged-observation limit still applies. No menu assets, coordinates or model request are needed; this recognizer supports compact filled bright neutral key caps with dark glyphs, not arbitrary focus styling.
- Map icon selection can use a template ROI with `max_matches: 32` (2–64 distinct occurrences) and `{action: tap_match, roi: anchors, nearest_to: destination_icon}`. Both are detected on a fresh frame before tapping the nearest center; missing or multiple destination icons, ambiguous distances, and candidate overflow stop without input. A `screen_text` destination uses an exact `anchor_text` label. Without `nearest_to`, the target must be unique. This adds no fixed map position or route; menus continue to use `screen_text`. See [detected map icons](docs/design.md#selecting-a-detected-map-icon).
- `escalation` turns the absence of progress into bounded, local triggers: absolute `stage_timeout_ms` per stage, ordered task, or goal run; `no_change_repeats` consecutive actions without changed observations; `unknown_screen_ms` without any guarded choice/anomaly matching or a fresh accepted navigation fix; and `anomalies`, each an `id` with a `when` condition. Menus with `screen_text` compare stable text and relative positions across labels and macros, including waits; other ROI readings still preserve numeric/resource changes, and navigation keeps its movement checks. UI legs default to three unchanged taps or path waits. Live stage deadlines include capture, recognition, navigation, decisions and macros from before the first frame; ordinary ticks do not extend them. Expiry cancels the operation and releases input without recovery, including during a long hold or wait. Cleanup may outlast the deadline, and release errors remain visible alongside cancellation. A new stage or repeat pass starts a new deadline; simulations retain their tick clock. An anomaly with `needs_user: true` also stops at once without a planner request. Other triggers release input and ask the slow planner once with the problem, stage, and the last five actions; the only accepted answers are a bounded macro or `needs_user`. `max_per_stage` (default 2) and `max_total` (default 3) cap planner requests; the next trigger stops the run with its reason while the checkpoint is preserved. `stop_only: true`, or `run --no-recovery` and the console's "Stop on escalation" box, makes every trigger stop the run for the user while tactical decisions stay enabled, so a paid decider can run without any recovery request.
- Optional `escalation.progress_timeout_ms` adds a separate no-progress deadline (0 disables it; maximum 3600000). For example, `progress_timeout_ms: 120000` with `stage_timeout_ms: 600000` permits a long approach while bounding every interval without verified progress. Only a fresh, accepted, non-noisy navigation distance improving that leg/target's historical best by its spatial threshold renews this clock, using the capture time. The first fix only establishes a baseline; oscillation, turns, old frames, changing targets/units/frame size, UI text and counters cannot renew it. Stages without a reliable distance signal, including menus, conservatively retain their initial deadline. The three-unchanged-observation rule and absolute stage cap remain independent. Expiry cancels capture, navigation and held input without recovery; late observations cannot revive an expired deadline. New verified stages/repeat passes start a new clock; restarting a run is not evidence of progress.
- `mark_waypoint_visited` applies after a successful macro only when the observed position is inside the arrival radius. This is recipe-defined completion, not a claim that a real game's inventory changed. The simulator separately verifies actual collection.
- A condition may use `matches` with a valid RE2 regular expression of 1–256 Unicode characters against the complete original ROI reading. Matching is case-sensitive unless the pattern includes `(?i)`; use explicit anchors or separators, for example `matches: '(?:^|\s)合成(?:\s|$)'` to accept a separate interaction label but reject `合成台`. It does not extract numbers or normalize case/spacing. Missing and blank readings always fail, even for `.*` or `^$`; invalid expressions are rejected at validation. The predicate works in all ordinary `when`, `until`, `all` and `any` conditions.
- Coordinate-free tasks may specify `tasks: [choice_a, choice_b]` (each macro executes once in order, checkpointed after success) or run dynamically using `goal` conditions, per-choice `when` predicates (`contains`, `not_contains`, `equals`, `matches`, `empty`, `not_empty`, `min`, `max`, `last_action`, `compare`, `all`, `any`), `complete: true` terminal choices, and `fallback: true` default choices.
- A standalone cleanup recipe may use guarded `stop_after` reflexes as its only endpoints, without inventing a success goal or complete choice. An unmatched page stops without input and publishes its existing current frame as decision-error evidence; terminal cleanup still reports incomplete.
- `no_change_repeats` also bounds each `wait_until` observation sequence. Its first unsatisfied fresh sample counts as one; reaching the configured consecutive unchanged count stops without recovery, even inside terminal cleanup. Security and a satisfied condition take precedence. Changes to a `screen_text` background countdown do not keep a wait alive; numerical progress must use an explicitly referenced numeric ROI. Each new wait resets only its local sample counter, never the stage or cleanup deadline.
- A text step can bind full-page authorization with `require: CONDITION`: the complete guard and the unique text box must agree on the same new frame, after security checks. False, missing or invalid evidence stops the macro instead of skipping the step. Use this even after a successful page wait when a generic button label could also occur on another page.
- Repeated text labels can use `text_relation: {below: Materials}` on a text step with an explicit full-frame `screen_text` ROI. One exact anchor (ignoring case and normalized whitespace) and one matching target strictly below its bottom must be observed on the same fresh frame as `require` and safety checks. Touching/overlapping boxes, missing or ambiguous matches and invalid bounds refuse input. This uses no menu ROI, stored coordinates or nearest/first fallback; it supports only `below` and does not replace complete page authorization.
- `action: choose` selects exactly one of `cases: [{when: CONDITION, steps: [...]}, ...]` from one fresh frame. There are 2–8 nonempty cases, no default/fall-through/loop, at most four nested choices and 128 static steps across the entire macro including unselected cases. Missing/ambiguous observations stop without input. Cases keep the original held-input owner and deadline, including a terminal reflex's total timeout. Guards require positive current evidence on every satisfying path; history, synthetic/empty predicates and negative-only alternatives are rejected. All referenced readings must be current, active, non-map-only and nonempty; numeric readings use complete decimals. Map open/close macros and recovery's eight simple steps do not allow `choose`.
- Each `tap_text`/`tap_ocr_text` tap, including repeats, captures a new frame and checks safety on that same frame before locating text. The selected active text ROI (or all active text ROIs when omitted) must contain exactly one distinct matching box with valid captured bounds. Missing or ambiguous text fails without a click; cached boxes from selection or a successful `wait_until` never authorize input. Matching retains case-insensitive substring semantics, so use a sufficiently specific observed label.
- Dynamic `when` triggers use complete current-frame ROI readings before tactical context is shortened. The first matching reflex wins. OpenAI Decisions then keeps observed completion local and compares all matching ordinary guarded choices; a single eligible choice executes locally. Other providers use the first matching guard in recipe order. If no trigger matches, unguarded choices reach the tactical decider. Keep fallback/wait guards mutually exclusive with productive actions: placing a broad wait last does not exclude it from Decisions. Ordered tasks execute their listed choices directly.
- Choices marked `reflex: true` are checked between macro steps and during waits, repeated-click intervals, and holds on drivers supporting key toggles. The default wait polling interval is 50ms; capture, recognition, and input add latency, and other blocking driver calls can still delay checks. Reflex macros do not interrupt themselves. Put cheap color predicates before OCR guards in `all` conditions so absent flashes skip OCR. A selected parry macro records an input attempt, not a game-confirmed parry.
- An emergency reflex may declare `stop_after: true` with required `stop_timeout_ms: 1–30000`. Once selected, its complete declared cleanup chain runs locally and ends the run as incomplete, including on observation timeout or error; ordinary actions and recovery never resume. Use observed guards, text-based steps and `wait_until` for each transition and final safe state. It cannot be a `complete` choice or an ordered task. Its bounded cleanup uses the original run context so an expired stage cannot cut it short, while run cancellation and security checks remain effective. Failed held-input release blocks cleanup; a fresh safety check precedes the first cleanup input. This does not start cleanup for an unobserved timeout or persist a ban across a new run/resume. Recipes with reflexes also recheck fresh interrupts between a successful `wait_until` and its next input.
- A color ROI can set `min_increase` to require both its absolute threshold and an increase in matching pixel fraction since its previous sample. The first sample establishes a baseline; a static color remains inactive. Choices can set `cooldown_ms` (0–60000) to limit repeated inputs, including mid-macro reflexes. These filters reduce static-background triggers but do not identify attacks or measure parry success.
- OCR ROIs may set `text_pattern` to a regular expression. Exactly one matching substring becomes the reading; missing or multiple matches become empty. The ZZZ battery indicator uses a balance/cost pattern so a battery icon misread as a separate number cannot end the run early. Existing `min`/`max` conditions read the first number of the resulting text.
- Compare two current quantities with `compare: {left_roi: available, right_roi: required, op: gte}` inside a condition, including `all`/`any`. Both references must be declared `ocr_number` ROIs. Operators are `eq`, `ne`, `lt`, `lte`, `gt`, and `gte`. Each complete reading must be an ASCII signed integer or decimal of at most 128 characters after trimming whitespace; ratios, units, commas, exponents and missing readings fail closed, including `ne`. Comparisons are exact and use the same frame; they do not evaluate arithmetic or remember earlier values.
- Multi-screen routines can use ordered `stages: [{id: coffee, until: {roi: coffee_status, contains: "1/1"}}, ...]`. A choice's `stage` restricts it to that stage; choices without a stage are shared. Stages advance only after observing `until`, and their index is checkpointed. Only the final stage may omit `until` and finish with a stage-scoped `complete: true` choice, except a `navigate` leg, which then completes on arrival. Stages cannot be combined with `tasks`.
- A group's final stage may declare `repeat: {from: work, while: {roi: remaining, min: 1}, max_iterations: 5}`. Once that stage's `until` is observed, the same frame either returns to the earlier `work` stage or exits the group. Every referenced reading must be current and nonempty; numeric readings must be complete decimals from `ocr_number` ROIs. Missing or invalid evidence stops, and reaching the mandatory limit (1–100 total passes, including the first) while the condition remains true stops unfinished. Groups cannot overlap or nest. Iteration counts persist in checkpoints; navigation anchors and UI progress reset on return, while global tick/recovery limits remain. This is a do-while loop: establish eligibility before the first pass. The plan keeps repeated steps open until the group exits.
- Optional `repeat.skip_when: {roi: remaining, equals: "0"}` skips the entire group only on positive evidence at its first entry, before stage completion or input. Both an observed skip and an observed admission are checkpointed, so restarting a partially executed first stage cannot reconsider skipping. Unknown evidence stops without input; conditions must use current non-map observations active at `from`, with complete numbers and no absence/history predicates. `group_skipped` and `group_entered` retain the entry frame and readings. A verified skipped group needs no fabricated numeric baseline, while an admitted group must still pass its delta checks on resume. Numeric checks outside a skippable group cannot depend on its snapshots. Omission preserves ordinary do-while behavior.
- For before/after resource evidence, an observed stage may declare `snapshot: [owned, unit_cost, quantity]`; a later stage can require `verify_delta: [{snapshot: before_stage, roi: owned, equals: {amount_roi: unit_cost, factor_roi: quantity, sign: -1}}]`. The exact current-minus-before difference must equal the captured operands' product and sign. The factor is optional; `equals: {value: "-1"}` instead checks a constant exact change. Only complete decimals from active non-map `ocr_number` ROIs are accepted. Each stage needs `until`, and its satisfying frame supplies every reading; at most 16 values/checks are allowed. Unknown readings or mismatch stop without recovery. Baselines persist with stage/repeat progress, bind to the source's iteration, and missing history blocks resume before connecting. A resumed consuming stage still needs observed receipt/state guards to avoid repeating an external action. See [numeric stage evidence](docs/design.md#58-numeric-stage-evidence).
- Stages define a coordinate-free routine's completion and cannot be combined with navigation waypoints or a global `goal`. Start a new run for a new daily cycle; `--resume` intentionally keeps verified stages from the interrupted run.
- An ROI's optional `stages` list limits recognition to those stages, keeping daily-menu OCR out of combat. A stage transition always takes a fresh observation. For moving cards, an `ocr_text` ROI may set `anchor_text` to its title: only OCR blocks aligned with that title's left edge are returned. `anchor_tolerance` is a fraction of captured frame width (default `0.06`); keep it smaller than card spacing and bound the ROI vertically to the card row.
- A nonempty `exception` ROI (checked each tick and between steps of multi-step macros), repeated failed unstuck attempts, a map that does not open, a missing marker or POI, or a UI leg without candidates invokes the optional slow planner through the same escalation path. A `center_prompt` reading containing `captcha` stops for the user; no model is asked to solve it. Without an `escalation` block the legacy limit of three planner requests per run applies. Each response is limited to eight validated short steps, and `needs_user` stops with a reason.
- Checkpoints are atomic. Cancellation during a macro does not record that macro as completed; resuming may repeat it.

[Natural-language playstyles](docs/playstyles.md) explains character-specific
rotations, observed counter windows, and `compile --base`. Color names do not
imply a particular defensive input. With a base, the model returns a small patch;
the merger preserves the target, route, stages, completion conditions and
unmentioned choices. Compilation never stops to wait for a person: missing cues
or bindings are filled from web search (when enabled), conservative defaults or
inference, and every such value is returned as an assumption with how to verify
it on the device, never presented as calibrated.

When a person can answer, the planner can ask first. On a terminal `compile`
shows the planner's questions inline (numbers pick options, text answers
freely, Enter skips); `--answers answers.json` scripts them and
`--no-interactive` proceeds on assumptions instead of waiting. The console's **Compile from text** panel offers the same
exchange in the page. A compiled recipe carries an optional `plan` of macro
tasks tied to its stages or ordered tasks; the CLI prints it, the console's
**Task tracker** follows it during runs, and `plan` events report progress. See
[planner questions and the tracker](docs/clarifier.md). The planner asks only
for account-specific facts; with `planner_web_search: true` (Responses only,
off by default, at most three billed searches per request) it looks up public
game facts such as skill hold durations itself and records them as
`web_search` assumptions with their source ([setup and costs](docs/openai.md#web-search-during-compilation)).

## Verification

GitHub Actions runs the verification suite and all four cross-compilation targets
on GitHub Actions Linux runners (`ubuntu-latest`). New pushes
cancel older verification runs on the same ref. The runner needs Git, Bash, and
a C compiler for the race check; `actions/setup-go` installs Go 1.25.x and caches
Go dependencies. Preserve the shared host's toolchains and caches.

```sh
CGO_ENABLED=0 go test -v ./...
CGO_ENABLED=0 go vet ./...
CGO_ENABLED=0 go build -o aliceloop ./cmd/aliceloop
./aliceloop selftest
./aliceloop doctor
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -o dist/aliceloop.exe ./cmd/aliceloop
CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build -o dist/aliceloop-darwin-arm64 ./cmd/aliceloop
CGO_ENABLED=0 GOOS=darwin GOARCH=amd64 go build -o dist/aliceloop-darwin-amd64 ./cmd/aliceloop
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o dist/aliceloop-linux-amd64 ./cmd/aliceloop
```

`go test -race ./...` additionally checks concurrency on hosts with the Go race runtime/toolchain. It is separate from the CGO-free release build.

To verify the actual Maa C ABI against a local official release:

```sh
ALICELOOP_MAA_TEST_LIB=/absolute/path/to/libMaaFramework.dylib \
ALICELOOP_MAA_TEST_RESOURCE=/absolute/path/to/resource \
CGO_ENABLED=0 go test -v ./pkg/bridge/maa -run TestInstalledRuntimeCapture
```

Without the resource variable, this checks replay capture only.

The pipeline tests in `pkg/maaext` run Maa's Tasker against the simulator
whenever `aliceloop runtime install` (or `ALICELOOP_MAA_TEST_LIB`) provides
the runtime and a CJK system font is found (or `ALICELOOP_TEST_CJK_FONT`
names one); otherwise they skip. `ALICELOOP_TEST_EVIDENCE_DIR` keeps their
evidence directories:

```sh
CGO_ENABLED=0 go test -v ./pkg/maaext
``` The optional test is skipped in ordinary hardware-free test runs. Real-device connectivity, application-specific input acceptance, and paid model services require their respective devices/endpoints and are not implied by the simulator.
