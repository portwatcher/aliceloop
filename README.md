# AliceLoop

**General low-latency GUI agent, compiled by an LLM.**

An LLM works the live screen and compiles what it learns into a **recipe**: a
[MaaFramework](https://github.com/MaaXYZ/MaaFramework) pipeline plus custom
nodes for screen classification, state tracking, exact resource accounting,
guarded input, closed-loop navigation, combat, and blocker resolution. Maa's
Tasker runs the recipe with no model in the loop ($0 on the happy path), and
only falls back to an optional, capped model when stuck. Targets need only a
Windows window or an Android screen — no SDK, no engine hook, and no blind
input replay.

Current status ([verification log](docs/verification.md)):

- **General:** target-agnostic design; live-verified targets so far are Windows
  games (Zenless Zone Zero and Genshin Impact dailies, plus partial Aion 2 main
  quest). No non-game application has been tried yet.
- **Low-latency:** zero model round trips on the happy path; individual pieces
  are measured ([design](docs/design.md#1-objective)), with no end-to-end
  comparison against a model-per-step agent yet.
- **Compiled by an LLM:** `aliceloop cook` ends `verified` in $0 simulator dry
  runs. Live derive cooks on ZZZ and Genshin produced working recipes that
  farmed live after data fixes; the bundled examples were written by hand.

## Quick start

**Windows binary:** download `aliceloop-<version>-windows-amd64.exe` from the
[latest release](https://github.com/portwatcher/aliceloop/releases/latest) and
double-click it. The desktop console opens and automatically installs
MaaFramework, OCR/classifier models, and the Windows Interception input driver
(approve the administrator prompt and restart Windows when asked).

**From source** (Go 1.27.3+; CGO-free, no C compiler or Maa pre-installation):

```sh
CGO_ENABLED=0 go build -o aliceloop ./cmd/aliceloop
./aliceloop selftest
./aliceloop runtime install
```

**Run a recipe:**

```sh
./aliceloop run "D:/Games/ZenlessZoneZero Game/ZenlessZoneZero.exe" examples/zzz_daily
# Subsequent runs reuse the remembered game path:
./aliceloop run - examples/zzz_daily
```

**Cook a recipe:** run `aliceloop cook` in an empty directory (or use the
console's **烹制** page) to build one with a model, or `aliceloop cook --dry-run`
to run the full loop at $0 on the simulator.

## Commands

Running `aliceloop` with no arguments opens the desktop console (`desktop`).

| Command | Purpose |
| --- | --- |
| `desktop` | Open the embedded console in a native webview window (falls back to `serve`) |
| `serve [--port 7788] [--no-browser]` | Serve the local console in the browser (loopback-only) |
| `run GAME RECIPE [flags]` | Find or start the game and run the recipe's manifest entries |
| `cook [RECIPE_DIR] [flags]` | Cook, derive, or revise a recipe with an LLM (`--dry-run` for $0 simulator run) |
| `recipe check\|generate\|pack\|install\|list\|remove` | Validate, regenerate pipeline, package `.zip`, or manage installed recipes |
| `runtime install [--dir PATH] [--no-ocr] [--no-models]` | Install MaaFramework, OCR models, classifier models, and (Windows) Interception driver |
| `doctor` | Check runtime, models, devices/driver, calibration profiles, and effective config |
| `selftest [DIR...]` | Run offline engine, simulator, and recipe checks |
| `bench [flags]` | Run perturbed simulator benchmarks against `bench/baseline.json` ([bench.md](docs/bench.md)) |
| `update [--check]` / `version` | Check or install newer GitHub releases; print version and drivers |
| `sandbox [status\|up\|down]` | Manage a local Redroid Android container via Docker + ADB |
| `import bettergi --scripts DIR --out DIR` | Convert local BetterGI routes and combat macros into recipe attachments ([bettergi_import.md](docs/bettergi_import.md)) |

Route mapping, combat, and evaluation tools:

| Command | Purpose |
| --- | --- |
| `locate` / `calibrate` / `follow` | 3D route-map localization, mouse/control calibration, and walkthrough following ([video-route.md](docs/video-route.md), [routemap.md](docs/routemap.md), [follow.md](docs/follow.md)) |
| `sight` / `combat` | Run an ONNX detector on window frames; inspect or run a live fight ([sight.md](docs/sight.md), [combat.md](docs/combat.md)) |
| `record` | Record a game window and timestamped keyboard/mouse input ([record.md](docs/record.md)) |
| `rehearse` / `shadow` / `regress` | Replay a recipe on video, shadow live play without input, or run the labelled regression gate ([rehearse.md](docs/rehearse.md), [shadow.md](docs/shadow.md), [iteration.md](docs/iteration.md)) |

## Recipes

A recipe directory contains `recipe.json` (the manifest, node definitions,
`client_size` for aspect-ratio scaling, and SHA-256 attachment pins), the
generated `pipeline/<name>.json`, `image/` templates, and game attachments.
Edit `recipe.json` (or a generator) and run `aliceloop recipe generate DIR`;
hand-edited pipelines are rejected. Share recipes as `.zip` archives with
`recipe pack` and `recipe install` (installed under `~/.aliceloop/recipes/`).

Besides MaaFramework's built-in OCR, template/feature/color matching, and
`NeuralNetworkClassify` nodes, AliceLoop registers these custom nodes
([contract](docs/contract.md), [design §8](docs/design.md#8-recipes-on-maaframework)):

- **Recognition:** `AliceScreen` (screen catalog), `AliceCompare` (exact decimal
  comparisons and trend checks), `AliceHeading` / `AliceBearing` (HUD/map
  angles and distances), `AliceState` (typed game-state estimation;
  [state-design.md](docs/state-design.md)), `AliceDecide` (candidate selection
  with capped model fallback).
- **Action:** `AliceRequire` (fresh-frame guarded clicks, keys, chords, drags,
  and observed macros), `AliceSnapshot` / `AliceVerifyDelta` (exact resource
  accounting), `AliceCombat` ([combat.md](docs/combat.md)), `AliceNavigate`
  (coordinate, minimap, 3D route, or HUD-marker navigation), `AliceResolve`
  (blocker resolution).

## Running a recipe

`aliceloop run GAME RECIPE` performs four checks/steps in order
([contract N1–N9](docs/contract.md#n1)):

1. **Prerequisites:** verifies MaaFramework, OCR/classifier models, and the
   platform controller (Interception driver on Windows, `--adb SERIAL` on
   Android) before touching the game.
2. **Attach or launch:** finds the window matching `game.window_title` and
   `game.process_name`, or starts `GAME`. On Windows, elevated games use an
   elevated helper via UAC (keeping recipes and keys unprivileged; see
   [windows-input.md](docs/windows-input.md)). Recipes with `self_calibrate`
   confirm mouse gain first (`--self-calibrate=false` skips it;
   [selfcal.md](docs/selfcal.md)).
3. **Start screen:** confirms the frame matches `start_screen` or
   `other_start_screens` before sending any input.
4. **Execute entries:** runs manifest entries in order, honouring `timeout`,
   `optional`, `skip_when`, and `repeat`.

- **Emergency stop:** press **Pause** anywhere on Windows to halt a run and
  release held keys (`stop_hotkey` in config changes or disables it;
  `Ctrl+Shift+F12` is Aion 2's immersion mode).
- **Evidence:** written to `~/.aliceloop/runs/<recipe>/<run id>/` (`run.json`
  and per-entry frames/logs). Screenshots may contain account information — keep
  evidence private.
- **Common flags:** `--stop-on-blocker=false` (pause and wait instead of
  stopping), `--provider NAME`, `--entry NODE[:TIMEOUT]` (run specific nodes
  directly), `--adb SERIAL`, `--evidence-root PATH`, `--queue DIR`.

## Cook a recipe

`aliceloop cook` gives an LLM tools to launch the game, inspect live frames
through Maa OCR/matchers, patch `recipe.json`, confirm nodes with `test_node`,
and verify entries live with `run_entry` — under mandatory caps (`--budget-usd`,
`--max-tool-calls`, `--max-inputs`, `--timeout`;
[contract C1–C10](docs/contract.md#c1), [harness.md](docs/harness.md)).

- **Entry points:** console **烹制** page, interactive terminal
  (`aliceloop cook`, supporting dragged/pasted files), or flags
  (`--prompt` / `--task`, `--attach PATH|RUN_ID`, `--resume`).
- **Derive & revise:** attach an existing recipe to derive a new one, or attach
  a failed run's ID/directory to revise from its judged frames.
- **Safety & cost:** real cooks spend API budget or coding-agent quota and drive
  the game; watch live and press Ctrl-C (or Stop in the console) at any time.
  Use `--dry-run` to test the loop at $0 on the simulator.

## The console

`aliceloop` (or `aliceloop desktop`) opens a native window via
[MyGo](https://github.com/egoist/mygo) (WebView2 / WKWebView / WebKitGTK,
CGO-free); `aliceloop serve` serves the same Chinese UI at
`http://127.0.0.1:7788` (loopback-only, same-origin enforced). Missing
dependencies install automatically on startup before runs or cooks are enabled.

- **运行 (Run):** pick a recipe, remember game paths, stream live entry progress
  and frames, stop runs, or jump straight to revising a failed run.
- **配方库 (Library):** manage installed and example recipes, import/export
  zips, derive or revise recipes, and edit game paths.
- **烹制 (Cook):** drag/drop or paste attachments, set caps, inspect live tool
  calls and spend, answer model questions, and preview/install the recipe.
- **地图 (Map):** inspect 3D route maps and live `locate` / `follow` trails
  ([routemap.md](docs/routemap.md), [video-route.md](docs/video-route.md)).
- **设置 (Settings):** manage model provider profiles, fallback/budget settings,
  connection tests, and self-updates.

## Configuration

Optional `~/.aliceloop/config.yaml` (also editable in the console's **设置**
page):

```yaml
providers:
  - name: openai
    kind: api               # api (default), claude_code, or codex
    base_url: https://api.openai.com/v1
    model: gpt-6-astra
    llm_api: responses
    reasoning_effort: low
    # Key file: ~/.aliceloop/keys/openai (or api_key_file: ...)
    # Custom models/gateways need pricing: { input_usd_per_m, output_usd_per_m }
  - name: codex
    kind: codex             # uses local Codex CLI subscription
    agent_model: gpt-6-astra
active: openai
budget_usd: 18
run_budget_usd: 0.5         # per-run fallback cap (0 disables LLM fallback)
run_model_calls: 20
decision_provider: llm      # llm, openai_decisions, jev, or clef
escalation: llm             # llm or none
computer_use: on            # on or off
stop_hotkey: Pause          # Windows global stop key, or off
model_python: ""            # Python venv for locate / sight local services
```

- **Precedence:** CLI flags (`--provider`, `--budget-usd`) > `ALICELOOP_*` env
  vars > `~/.aliceloop/config.yaml` > defaults. `aliceloop doctor` shows
  effective values and their sources without printing keys.
- **Keys & spend guard:** API keys live in `~/.aliceloop/keys/<name>` or
  `api_key_file` (never inline in a provider profile). Unknown models/gateways
  require explicit `pricing` before requests are allowed
  ([openai.md](docs/openai.md)). Profiles with `kind: claude_code` or `codex`
  use local logged-in CLIs instead ([coding-agents.md](docs/coding-agents.md)).
- **Bounded runtime fallback:** `run` makes zero model calls on the happy path.
  When stuck on a blocker or an ambiguous `AliceDecide`, it optionally runs
  `decision_provider` → `escalation` → `computer_use` within `run_budget_usd`
  and `run_model_calls` ([contract D1–D6](docs/contract.md#d1)).
- **Calibration profiles:** per-machine mouse gain, FOV, and camera arm values
  live in `~/.aliceloop/calibration/<game>.json` (`aliceloop calibrate --save`
  or `self_calibrate`).

## Examples

| Recipe | Scope & live status | Docs |
| --- | --- | --- |
| [examples/zzz_daily](examples/zzz_daily) | ZZZ CN PC daily (video store, snack box, coffee, activity rewards, combat); passed all 5 entries live on 2027-01-01 | [zzz_daily.md](docs/zzz_daily.md) |
| [examples/genshin_daily](examples/genshin_daily) | Genshin CN PC daily (resin craft, domain farm, commissions, Katheryne); daily & guild stages verified live | [genshin_daily.md](docs/genshin_daily.md) |
| [examples/aion2_main_quest](examples/aion2_main_quest) | Aion 2 main-quest loop (EN UI, 2560×1440); completed one quest live and stopped in the next | [aion2_main_quest.md](docs/aion2_main_quest.md) |

Community Genshin routes and combat macros from a local `bettergi-scripts-list`
checkout can be converted into recipe attachments via
`aliceloop import bettergi` ([bettergi_import.md](docs/bettergi_import.md)).

## Verification

Standard CGO-free validation and cross-compilation targets (matching
[`.github/workflows/ci.yml`](.github/workflows/ci.yml)):

```sh
CGO_ENABLED=0 go test -v ./...
CGO_ENABLED=0 go vet ./...
CGO_ENABLED=0 go build -o aliceloop ./cmd/aliceloop
./aliceloop selftest
./aliceloop doctor
go test -race ./...

CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -ldflags=-H=windowsgui -o dist/aliceloop.exe ./cmd/aliceloop
CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build -o dist/aliceloop-darwin-arm64 ./cmd/aliceloop
CGO_ENABLED=0 GOOS=darwin GOARCH=amd64 go build -o dist/aliceloop-darwin-amd64 ./cmd/aliceloop
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o dist/aliceloop-linux-amd64 ./cmd/aliceloop
```

With the Maa runtime (`aliceloop runtime install`) and a CJK font installed, run
the Maa simulator tests and benchmark:

```sh
CGO_ENABLED=0 go test -v ./pkg/maaext ./pkg/harness/maabackend
./aliceloop bench --baseline bench/baseline.json
```

**Releases & updates:** pushing a `v<version>` tag triggers
[`.github/workflows/release.yml`](.github/workflows/release.yml) to test and
publish the Windows desktop binary and `SHA256SUMS`. Release builds self-update
via `aliceloop update` or the console's update bar (source/dev builds report
`0.0.0-dev` and only check).

## Documentation

- **Architecture & contract:** [design.md](docs/design.md),
  [contract.md](docs/contract.md), [harness.md](docs/harness.md),
  [state-design.md](docs/state-design.md) ([review](docs/state-review.md)),
  [new-game.md](docs/new-game.md), [iteration.md](docs/iteration.md)
- **Setup & models:** [windows-input.md](docs/windows-input.md),
  [openai.md](docs/openai.md), [coding-agents.md](docs/coding-agents.md),
  [decision-model-research.md](docs/decision-model-research.md),
  [compile.md](docs/compile.md), [clarifier.md](docs/clarifier.md)
- **3D routes, combat & evaluation:** [video-route.md](docs/video-route.md),
  [routemap.md](docs/routemap.md), [follow.md](docs/follow.md),
  [selfcal.md](docs/selfcal.md), [sight.md](docs/sight.md),
  [combat.md](docs/combat.md), [record.md](docs/record.md),
  [rehearse.md](docs/rehearse.md), [shadow.md](docs/shadow.md),
  [bench.md](docs/bench.md)
- **Status & roadmap:** [verification.md](docs/verification.md),
  [companion-requirements.md](docs/companion-requirements.md) (planned voice
  companion & active learning direction, not yet shipped),
  [todo.md](docs/todo.md)

## License

AliceLoop is licensed under the [GNU General Public License v3.0](LICENSE)
(GPL-3.0). Copyright (C) 2026 Jury Schon.

The ZZZ daily's parry/dodge reflex uses the `zzz_flash` classifier from
[ZenlessZoneZero-OneDragon](https://github.com/OneDragon-Anything/ZenlessZoneZero-OneDragon)
(GPL-3.0), published under the `zzz_model` release of
[OneDragon-Anything/OneDragon-YOLO](https://github.com/OneDragon-Anything/OneDragon-YOLO)
(`yolov8n-640-flash-20250921.zip`). AliceLoop does not bundle or redistribute
the model; `aliceloop runtime install` downloads and SHA-256 verifies it at
install time.
