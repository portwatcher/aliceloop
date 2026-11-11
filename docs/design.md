# AliceLoop (`portwatcher/aliceloop`) — Architecture & Implementation Design

> **Slogan:** General low-latency GUI agent, compiled by an LLM  
> **Domain:** `aliceloop.com`  
> **Repository:** `github.com/portwatcher/aliceloop`

> **Product requirements (2026-11-02, not implemented):**
> [Voice companion, active learning and delegated play](companion-requirements.md)
> defines the next direction. It adds observational input evidence (not replay),
> proactive teaching questions and authorized handoff. Its architecture section
> identifies changes needed to the current input-recording, run and dependency
> boundaries below; it does not claim the runtime contracts have already changed.

---

## 1. Objective

AliceLoop is a GUI agent built as a layer on top of [MaaFramework](https://github.com/MaaXYZ/MaaFramework) (owner decision, 2026-10-26). Maa's Tasker runs each game's pipeline — recognize, act, follow `next`, run `[JumpBack]` handlers and `on_error` — and AliceLoop supplies what Maa lacks:

- **Custom nodes** for the three things that distinguish AliceLoop from a hand-written Maa project: closed-loop open-world navigation, irreversible-spending safety, and bounded model integration; plus screen classification and blocker resolution (§8.4, §8.6).
- **Custom controllers** for targets Maa does not drive itself: the deterministic simulator, AliceLoop's own Win32 driver with the permission-scoped elevated Windows helper (§8.2).
- **The outer loop** that turns a natural-language task book and its per-game attachments into a recipe, runs it, reads the run's evidence, classifies a failure, repairs data and reruns within hard caps on dollars, wall time and attempts (§8.7); phase 2 replaces its compiler with an agent harness (§9).

A task is a **recipe** (§8.3): a Maa pipeline, AliceLoop node parameters, an attachment manifest and a manifest of the game and the entry sequence. The YAML recipe tick engine that preceded it was deleted on 2026-10-28 (§9, D1); its last version is commit `fca43f2`. What was called a *bundle* until 2026-10-28 is the recipe: the package, the file (`aliceloop.json`, now `recipe.json`) and the commands (`bundle check|generate|run`, now `recipe check|generate` and `run`) were renamed with it.

Rules that follow from the decisions:

1. **Per-game data is allowed where a game needs it**: world map images and features, coordinate routes with move modes and arrival actions (BetterGI-style), a screen catalog of named screens with signatures, templates, ROIs and key bindings. **Recorded input is never replayed open-loop** (wording revised 2026-11-11): no tapes, no replay of recorded keystrokes or mouse moves on their own clock, and no use of Maa's record/replay controllers. Every input a run sends is decided from what the current frame shows. Recordings are allowed as material to learn from: `aliceloop record` logs a player's own inputs beside the video to build a route map and to read where events happen, and `follow` repeats a walkthrough by steering closed-loop toward the author's views at the progress it localizes, never by replaying the author's or the player's inputs. Training a model on such logs is allowed on the same terms: the model then decides from live frames. The rule exists so a run reacts to the game, which an open-loop replay cannot.
2. **No engine change per game.** Once the binary ships, every per-game need is recipe data and data repair is the mechanism. A need data cannot express is an *engine gap*: the outer loop stops and reports it instead of patching the engine.
3. **`needs_user` is not part of a run.** Runtime blockers go through an ordered resolver chain (§8.6).
4. **A run's model use is bounded, never free-form (revised 2026-10-30, twice).** A daily run still costs $0 on its happy path: a ranked decision calls the decider only when two or more candidates are eligible, and the model-backed resolvers only on a blocker. The first two stages choose among the recipe's own nodes or decline; the third, computer use, lets the configured LLM drive the screen with the inputs a desktop agent has (click, drag, key, typed text, wheel, a native-resolution crop), one step per call, only after the recipe's recoveries did not clear the blocker, and requires completion to be confirmed by the model on a fresh full-screen observation. All three share one per-run cap (`run_budget_usd`, `run_model_calls`) on top of the ledger's ceiling; a run without a key or with a cap of 0 makes no model calls. Building and repairing a recipe remain the open-ended model uses, always under a spend cap.
5. **No asynchronous decider.** Custom actions are short or are closed loops of their own; the loop between them is Maa's.

**Positioning (owner decision, 2026-11-02).** The slogan replaces "General low latency complex task actor framework based on llm", kept in [discussion.md](discussion.md) as history. "Actor framework" reads as Erlang or Akka, and "based on llm" reads as a model call on every step, which the run path exists to avoid. Each remaining word is a claim with a stated basis:

- **General:** the engine does not change per target (rule 2), and a target needs only pixels and an input path, with no SDK or engine access. Proved live on games on Windows only (§8.9). Reaching a target can still take data or a model: Aion 2 ignored injected input until Interception ([windows-input.md](windows-input.md)), and the ZZZ flash needed a trained classifier ([zzz_daily.md](zzz_daily.md)).
- **Low-latency:** a run has no model round trip on its happy path (rule 4). Measured pieces: one minimap observation about 50 ms on the simulator and one fix 76 ms on saved Genshin frames (§5); the ZZZ fight loop about 133 ms a frame while it ran OCR on every frame ([zzz_daily.md](zzz_daily.md)). There is no end-to-end comparison with an agent that calls a model per step, and a stuck run's model calls are not low-latency.
- **Compiled by an LLM:** the word means `aliceloop cook` (§9 D3), not `planner.Compile` ([compile.md](compile.md)). It describes the design, not yet a result: the cook has reached `verified` only in $0 dry runs on the simulator and has made no paid run ([harness.md](harness.md)). The recipes that pass live were written by hand through the same loop.

**Status (2026-10-28).** The ZZZ daily completed live on 2026-10-27 (through a console connection removed the next day) and every stage of the Genshin daily passed live on 2026-10-28 through `run --native` sequences, though never as one unbroken daily (§8.9). `run GAME RECIPE` with game launch, manifest conditions and recipe packaging exists since phase 2a (2026-10-28) and has not run against a game. The build harness exists since phase 2b (2026-10-28) and has made no paid run; `build --dry-run` verified the loop at $0 against the simulator. The console (phase 3, 2026-10-29) runs, manages and builds recipes from the browser through the same code; it has been driven against the simulator only.

---

## 2. Core Technical Constraints

1. **Language & Build:** Go **1.27.3+** with **`CGO_ENABLED=0`**. Must compile cleanly on `darwin/arm64`, `darwin/amd64`, `windows/amd64`, and `linux/amd64` without a C/C++ toolchain. Go 1.25 is the minimum of the official Maa Go binding (§8.2) and 1.27.3 that of MyGo, the desktop window's library (§2.4); `go.mod` declares `go 1.27.3` and CI installs Go 1.27.x. The Windows release build is linked with `-H=windowsgui`. Tests pass with no Maa libraries, no device and no API key; native tests skip without the runtime.
2. **Dynamic Library Loading:**
   - MaaFramework is loaded at runtime through the official binding `github.com/MaaXYZ/maa-framework-go/v4`, which uses `purego` on every platform, so the binary builds and runs when the shared libraries are absent. AliceLoop registers no custom component before the library has loaded (`maaext.Runtime.Load`).
   - `aliceloop runtime install` downloads the official `MaaXYZ/MaaFramework` release archive for the current OS/Arch into `~/.aliceloop/runtime/`, the MaaCommonAssets OCR models into `~/.aliceloop/runtime/resource` (`pkg/maaext/installer.go`), and the classifier models of `pkg/classifier` into `resource/model/classify/NAME.onnx`, where Maa resolves a `NeuralNetworkClassify` model (`pkg/maaext/install_classify.go`). A model is pinned by its release asset's SHA-256 and its own; none is shipped with AliceLoop or vendored into the repository. The first is `zzz_flash`, ZenlessZoneZero-OneDragon's flash classifier (GPL-3.0, published in OneDragon-YOLO's `zzz_model` release), which is why AliceLoop is GPL-3.0 since 2026-10-31.
3. **AliceLoop's own drivers:**
   - They sit behind a Maa custom controller (`maaext.DriverController`); recipes use Interception on Windows and Maa's own ADB controller on Android:
     - **`adb` driver:** Uses the `adb` CLI (`exec-out screencap -p`, `shell input tap/swipe/keyevent/text`).
     - **`win32` driver:** Uses pure-Go Windows API calls (`user32.dll`, `gdi32.dll` via `syscall.NewLazyDLL` behind `//go:build windows`, with clean stubs on `!windows`) for `FindWindowW`, `GetWindowRect`, `PrintWindow`/`BitBlt` capture, Interception device `DeviceIoControl` packets for all keyboard and mouse input (no DLL or CGO), including the elevated helper for higher-privilege targets (`run`'s native controller).
     - **`sim` driver:** Deterministic in-memory worlds used by `aliceloop selftest` and by the pipeline tests: a 3D patrol world and a menu. `sim.Menu` can draw its labels with a real font face so Maa's OCR can read them.
4. **Embedded Web UI (`//go:embed`) in a desktop window:** the console (`internal/webui`) accepts only loopback, same-origin requests: static pages and ES modules with no build step, one stylesheet with light and dark tokens, and a JSON API whose runs and builds stream as server-sent events (§9, phase 3). Runs write their evidence to disk (§8.7) and the console tails it. `aliceloop` alone (a double-click) or `aliceloop desktop` serves it on a free loopback port and shows it in one native window through [MyGo](https://github.com/egoist/mygo) (`github.com/egoist/mygo`, pure Go: WebView2, WKWebView or WebKitGTK loaded through `purego`); closing the window stops the console and exits. The window is only a webview on that server, so the console's rules are unchanged. It adds two things a browser page cannot have, through `desktop.Bridge` (2026-10-30): MyGo's bridge script reports every drop of files to WebView2, which hands Go their real paths (`Window.OnFileDrop`, beside the page's own drop event with the `File` objects), and the native open dialog (`mygo.Dialog.Open`); the console offers both to its pages over `/api/desktop` (`internal/webui/desktop.go`), since MyGo refuses calls from a page that is not the app's own, so the page binds no Go methods. `internal/desktop` holds the shell behind a `Shell` interface (tests use a fake, headless) and falls back to `serve`'s behaviour, the browser on `http://127.0.0.1:7788`, when no window can open (no webview runtime, no display). `aliceloop serve` keeps the browser console for headless hosts. Dependencies (2026-10-30): `pkg/deps` models what AliceLoop needs beside its binary as `Dependency` values with a fast `Check` (present, loadable, the version found) and an idempotent `Install` that does nothing when the check passes — the MaaFramework runtime, the OCR models and the classifier models (optional unless a recipe to run names one: `deps.ForRecipe`) over `maaext.Installer` (resumable downloads through one `maaext.Fetcher`, so tests use the in-memory release source of `pkg/deps/depstest`; a manifest that records every file's size and is written last; repair of missing or resized files) and the webview as a check-only, optional dependency from `internal/desktop`. A console started by `aliceloop` or `serve` holds a `deps.Manager`, installs what is missing at once in the background and publishes every state on its own hub; `GET /api/deps`, `POST /api/deps/install` and `GET /api/deps/events` serve it, every page's `common.js` shows the gate (the page inert and dimmed, one panel with the checks, progress, error and 安装依赖) until the required checks pass, and `POST /api/runs` and `POST /api/cooks` answer 503 meanwhile. `runtime install` and `doctor` go through the same dependencies; `run` and `cook` never install. A missing webview can only be acted on before the window exists: MyGo's Windows shell offers the Evergreen Bootstrapper in a native message box (downloaded, its Authenticode signature checked, run), else the console goes to the browser. A Windows GUI-subsystem binary opens no console window on a double-click; typed into a terminal it attaches to the terminal's console (`desktop.AttachConsole`) so commands still print, though the shell does not wait for it unless its output is redirected (README, The console). Updates (2026-10-31): `pkg/update` reads the repository's releases from the GitHub API (a token from `GH_TOKEN`, `GITHUB_TOKEN` or `gh auth token`, sent to the API host only, while the repository is private), picks the newest version (pre-releases only for a pre-release build), downloads this platform's binary through `maaext.Download`, checks it against the API's digest or `SHA256SUMS`, and swaps it in by two renames (`aliceloop.exe` → `.old`, `.new` → `aliceloop.exe`; Windows renames a running executable, and the next start removes `.old`). A console started by `aliceloop` or `serve` holds `webui.Updates`: it checks as it starts and every 12 hours while `update_check` is on, serves `GET /api/update`, `POST /api/update/check|install|restart` and `GET /api/update/events`, and every page's `update.js` shows a newer release as a bar with 更新并重启; installing and restarting are refused while a run or cook is live. The restart cancels the console's context, and `cmd/aliceloop` starts the new executable with the same arguments once the old console has shut down. A dev build (`main.version` unset: `0.0.0-dev`) never checks by itself and never replaces itself.

---

## 3. Repository Directory Structure

~~~text
portwatcher/aliceloop/
├── cmd/
│   └── aliceloop/
│       ├── main.go                  # CLI entrypoint (version, doctor, runtime, sandbox, recipe, run, cook, import, desktop, serve, selftest); no command runs desktop
│       ├── cook.go                  # cook [RECIPE_DIR]: the recipe cook harness with caps, attachments, the interactive flow; cook --dry-run
│       ├── recipe.go                # recipe check / generate / pack / install / list / remove
│       ├── run.go                   # run GAME RECIPE: flags and printing over pkg/runrecipe
│       ├── locate.go                # locate MAP: live frames localized in a 3D route map, logged for the Map page
│       ├── queue.go                 # run --queue: request files served through one connection
│       └── selftest.go              # offline checks: simulator leg, menu chain, example recipes
├── pkg/
│   ├── maaext/                      # AliceLoop as a Maa extension (official Go binding)
│   │   ├── runtime.go  installer.go # Runtime.Load: maa.Init from the installed release; runtime install (download.go resumable, archive.go, install_ocr.go, install_classify.go)
│   │   ├── controller.go            # DriverController: an AliceLoop driver as a Maa custom controller
│   │   ├── session.go               # resource + controller + tasker; Run; Maa node events to evidence
│   │   ├── components.go            # registers the custom nodes; frame observer
│   │   ├── recognitions.go          # AliceScreen, AliceCompare, AliceDecide
│   │   ├── heading.go  bearing.go   # AliceHeading, AliceBearing
│   │   ├── actions.go               # AliceRequire, AliceSnapshot, AliceVerifyDelta, AliceResolve
│   │   ├── macro.go                 # observed AliceRequire macros: watch, repeat, until, aim
│   │   ├── navigate.go  feature_match.go # AliceNavigate: the leg's controller I/O inside one action; the minimap's FeatureMatch
│   │   ├── probe.go                 # Session.Probe: recognition nodes on a fresh frame; Session.Block
│   │   ├── sequence.go              # Runner.RunPlan: start-screen check, skip_when, repeat, outcomes
│   │   ├── runner.go                # agent.Runner over a Session; --entry sequences for --queue
│   │   └── workbench.go             # a cook's session: one controller, reloadable resource, recognition probes
│   ├── runrecipe/                   # run GAME RECIPE as a function: recipe, target, plan, run.json (CLI and console)
│   ├── harness/                     # aliceloop cook: tool-use loop, tools, measurement rule, done criteria (D3); attachments, derivation; observer, uploads, Inspect
│   │   └── maabackend/              # the harness's live backend on a maaext.Workbench; model, live controller, dry-run wiring
│   ├── node/                        # node types: parameters, validation, logic; no binding import
│   ├── recipe/                      # recipe.json → Maa pipeline v2 JSON; manifest; attachments; pack, unpack, library
│   ├── launch/                      # find the game window or start the game; games.json
│   ├── cond/                        # condition grammar, input guards, exact numeric snapshots (§4)
│   ├── nav/                         # tracker, steering, HUD-coordinate, minimap and HUD-marker localizers (§5)
│   ├── map3d/                       # live localization in a 3D route map: the local model service (embedded server.py, run by model_python) and its client (§5)
│   ├── combat/                      # one fight from the screen: target, overhead bar, health, skill slots; faces, walks in, uses ready skills (AliceCombat, aliceloop combat)
│   ├── turn/                        # the smooth camera turn follow and combat share
│   ├── calib/                       # a machine's calibration of a game's controls (~/.aliceloop/calibration/<game>.json): gains, field of view, camera arm; a run's values take the recipe's place
│   ├── follow/                      # repeat a walkthrough's route by the author's views: track by path length, progress and orientation estimates, smooth turns, sprint (aliceloop follow)
│   ├── resolver/                    # blocker resolver chain; default pause-and-notify
│   ├── agent/                       # outer loop: compile → run → classify → repair, with caps
│   ├── evidence/                    # run identity and the per-run evidence directory
│   ├── planner/                     # target-independent compile requests: schema, assumptions, questions, repair, web search
│   ├── clarify/                     # planner question/answer types and hand-off
│   ├── transport/  jsonschema/      # OpenAI-compatible requests, spend guard hook, the Turner interface; strict schemas from Go types
│   ├── agentcli/                    # a local coding agent (Claude Code, Codex) as the model: its CLI per turn, the subscription as the provider
│   ├── spend/                       # persistent dollar ledger and pre-request reservations
│   ├── decider/                     # Decider interface, provider registry (llm, openai_decisions, jev, clef), escalation, the run cap
│   ├── operator/                    # computer use: an operator that drives the screen one step per model call
│   ├── config/                      # global config (~/.aliceloop/config.yaml & env vars)
│   ├── classifier/                  # the classifier models runtime install downloads: release asset, pinned digests, labels
│   ├── deps/                        # what AliceLoop needs installed: checks, idempotent installs, the console's Manager; depstest: a fake release source
│   ├── update/                      # AliceLoop's own updates: the newest GitHub release, a checked download, the executable swapped by renames
│   ├── actor/                       # typed event bus & supervisor
│   ├── bettergi/                    # BetterGI route/map/combat import into attachment packs
│   ├── sandbox/                     # Redroid Android container
│   └── bridge/
│       ├── driver.go                # TargetDriver and optional input interfaces
│       └── adb/  win32/  sim/       # AliceLoop's drivers and the simulator
├── internal/cooktui/                # cook's interactive terminal flow (Bubble Tea v2): prompt with pasted/dragged attachments, picks, live meter, inline questions
├── internal/desktop/                # the console's native window (MyGo shell, browser fallback, serve), the webview dependency and WebView2 offer, the Windows console attach
├── internal/webui/                  # embedded console: server.go (rules, routes), recipes.go, runs.go, tail.go, builds.go and builds_api.go (a running cook), cook_request.go (the start request), cook_uploads.go (staged attachments), cook_sessions.go (继续, base preview, drafts), desktop.go (the window's drops and file dialog), settings.go (the LLM endpoint or coding agent), deps.go (the dependency gate), maps.go (route maps for the Map page), maps_live.go (live fixes for it), hub.go (SSE)
│   └── static/                      # index.html (Run), library.html, cook.html, map.html (vendor/three: three.js), *.js modules (common.js: the dependency gate), style.css, gate.css
├── tools/routemap/                  # pipeline.py: a walkthrough video to a checked route map in stages, from one TOML description (docs/routemap.md); lightmap.py: VGGT-Omega windows chained into one frame, matches verified against the poses, keypoints triangulated; export_map.py: the map for the Map page (~/.aliceloop/maps/<name>/map.json) and its loc/ for live localization; fuse_depth.py: per-frame depth fused into a dense cloud (optional)
├── examples/
│   ├── zzz_daily/  genshin_daily/   # recipes: recipe.json, gen/ generators, pipeline/, image/
│   └── genshin_daily.txt            # the Genshin task book
└── docs/
~~~

---

## 4. Condition Grammar (`pkg/cond`)

`AliceRequire`, `AliceCompare` and the snapshot nodes share one condition grammar, kept from the deleted YAML engine because the live recipes depend on its exact semantics. A **reading** (`pkg/node`) supplies named strings from one fresh frame; a `cond.ROI` declares each name's type (`ocr_text`, `ocr_number`, `template`).

- **Predicates** on one reading: `contains`, `not_contains`, `equals` (case-insensitive after trimming), `matches` (an RE2 expression of 1–256 characters against the complete original reading; missing and blank readings never match), `empty`, `not_empty`, and `min`/`max` on the first number. `last_action` exists in the grammar but has no history on the pipeline path. `all` and `any` nest up to eight levels.
- **`compare`** (`NumericCompare`): `{left_roi, right_roi, op}` with `eq ne lt lte gt gte` over two `ocr_number` readings of the same frame. Each must be one complete ASCII signed decimal of at most 128 characters; it is compared exactly as a rational, so neighbouring large integers never collapse; ratios, units, separators, exponents and missing readings make every operator false, including `ne`.
- **Input guards** (`ValidateInputGuard`, `EvaluateInputGuard`): a condition that authorizes input needs positive current evidence on every satisfying path, so negative-only alternatives, `empty`, history and numeric bounds on non-numeric readings are refused at validation. Evaluation distinguishes *false* from *unknown*: a missing or blank referenced reading, or a numeric reading that is not one complete decimal, is an error, never a false that would let another branch act. Satisfaction uses `MatchStrict`, where `min`/`max` compare exact decimals instead of the first number.
- **Numeric snapshots** (`CaptureNumbers`, `NumericDelta.Verify`): a snapshot stores exact decimal strings, all or none; a delta check requires current − before to equal a constant or a captured amount times an optional captured factor and sign, exactly. Unknown or mismatching values never succeed. `AliceSnapshot`/`AliceVerifyDelta` keep snapshots in memory for the session (§8.8).

---

## 5. Navigation (`pkg/nav`)

`AliceNavigate` (§8.4) runs one navigation loop over four interfaces; the per-game data is templates, ROIs and key bindings, never a recorded route:

| Interface | Question | In this build | Reserved (declared, refused with `ErrNotImplemented`) |
| --- | --- | --- | --- |
| Localizer | Where am I, which way do I face? | `hud_coords` (coordinates printed on the HUD), `minimap` (a north-up minimap registered on a world map, below) | `map_marker` |
| Target source | Where is the goal? | `route_waypoint` (a coordinate route attachment), `hud_marker` (a marker on the live screen, below) | `map_poi` |
| Steering model | Which input closes the error? | `ground` (forward key and relative mouse yaw, jump when blocked) | `free_6dof` |
| Progress signal | Is the distance shrinking? | displacement between fixes; a progress deadline | — |

> **Plan (2026-11-04, partly implemented):** [video-route.md](video-route.md) proposes following a walkthrough video with a 3D map at the core: offline, a route skeleton with stateful events and a reconstructed map of camera poses and the character's reference centre trajectory, with sideways offsets allowed only where clearance is measured; at run time, localization in the map that may answer "unknown", in one coordinate frame and unit per segment, look-ahead subgoals along the reference trajectory, a controller that moves the character rather than the camera, leased key holds, expiring control decisions and a check that the agent can still return to air before each underwater action, legs that save their progress on an interrupt and resume, and a recovery ladder. The first piece came beside it (2026-11-05): **live localization in a 3D map** (`pkg/map3d`). A route map's `loc/` (`tools/routemap`, stage `locdb`) holds per keyframe the pose, the ALIKED keypoints with a 3D point and the AnyLoc descriptor, in the Map page's frame. The local model service, `server.py` embedded in the binary and run as its own process on loopback by the configured `model_python` (so the GPU models stay out of the CGO-free build and no weights ship), takes one raw RGBA frame per request: keypoints outside the HUD boxes, LightGlue against the keyframes near the last pose (AnyLoc retrieval over the whole map when it has none, and, since 2026-11-10, again when the tracked pose has too few inliers to be located, the better of the two counting), a pycolmap absolute pose, and the answer located, uncertain or lost; a located pose that jumps is uncertain until a second frame agrees. `aliceloop locate` feeds it a game window or a directory of frames and logs every fix, which the Map page draws live; it sends no input. On the RTX 5070 Ti one tracked 2560×1440 frame took 102 ms at the median in the service at its default 1280-pixel width ([video-route.md §13.11](video-route.md#1311-运行时定位服务)). Two controllers use it (2026-11-07). `AliceNavigate` has the localizer `map3d` (the map's name, HUD boxes, field of view and optionally the camera's arm to the character), the target `map_route` (the map's reference route; no route attachment, the map stays on the machine) and the steering `camera3d`, with the forward key held on a lease across observations; on the live game it turned the wrong way where the camera swings around the character and could not dive. `aliceloop follow` (`pkg/follow`) instead repeats the author's view at each point of the route with the forward key down, progress measured along the path and the camera's orientation dead-reckoned from the mouse moves sent since the last fix, after `aliceloop calibrate` measured the mouse's pixels per degree; it walked, dived and swam the whole Clione front stretch twice ([follow.md](follow.md)). Since 2026-11-10 the map is built without COLMAP or segmentation, from VGGT-Omega's poses and depth with keypoint tracks triangulated near each keyframe ([routemap.md](routemap.md)), and the follower estimates its progress as a belief over the route: it advances by the author's pace while the forward key is down, a fix whose view does not fit the mouse moves sent is set aside, fixes on stretches the map's check found blind are ignored, and a recipe node that hits only at known points of the route is a signal of where the actor is; these are verified on recorded video and in simulation, not yet in the game. Since 2026-11-11 the route followed is the actor's path, not the camera's: the camera hangs an arm behind the actor and swings sideways with every turn of the view, so steering by the camera's offset from its own path turned a turned view further (a loop gain above 1 behind an arm of about six map units). The arm is measured from the route itself, each fix's camera is brought to the actor by it, and the player's arm over the author's is measured from the leg's own fixes unless `arm_ratio` gives it ([follow.md §8](follow.md)); verified in simulation only. A recipe runs the same loop (`follow.Run`) as `AliceNavigate` with steering `follow`, through the session's own driver directly (`maaext.LiveInput`: captures beside 100 Hz mouse moves, not queued in Maa's controller), checking the leg's reflexes on every localized frame with the keys released while one runs.

**Differential coordinate probing** (`tracker.go`). A 3D game moves the character relative to the camera's current heading, so one frame's coordinates cannot say which way the camera faces. The tracker parses `(X, Y, Z)` or `(X, Y)` with `[-+]?\d+(?:\.\d+)?`, rejects single-frame OCR spikes faster than a plausible speed, and after a forward move of at least 0.15 units sets the heading $\theta = \text{atan2}(\Delta y, \Delta x)$. The signed error to the next waypoint is normalized to $[-180°, 180°]$; a chirality sign flips automatically when a turn increases the error (games differ on whether $+Y$ is north). Displacement below `stuck_threshold` for `stuck_observations` fixes after a move sets the stuck flag. Synthesized turns send $dx = \Delta\theta \cdot g$ mouse pixels, clamped to 150°, and the gain recalibrates as $g \leftarrow \tfrac12 g + \tfrac12\,\vert dx\vert/\vert\delta\vert$ from the measured heading change $\delta$; forward holds of known length teach the walking speed.

**Ground steering** (`steering.go`) probes while the heading is unknown, turns by a proportional yaw followed by a probe walk when the error exceeds `turn_tolerance_deg` (default 20), otherwise advances with a forward hold sized by the learned speed (capped by `walk_ms`), and jumps and strafes when stuck. Its commands are `nav.Choice` values (`nav.Step` key holds, taps, relative mouse moves and waits); `nav.Controls` holds the key bindings and initial gains with their defaults. `maaext` sends the steps through Maa's controller, `nav.Execute` through an AliceLoop driver (the simulator in tests and `selftest`).

**The minimap localizer** (`nav/minimap.go`, `node/minimap.go`, `maaext/feature_match.go`, 2026-10-31) localizes in a game whose HUD prints no coordinates but whose minimap is north-up (the map fixed, the player pointer rotating), without opening the map, the way BetterGI does. On every observation `nav.Minimap` crops the minimap circle from the frame, paints the outside of the circle and the pointer pure green, and runs Maa `FeatureMatch` (`green_mask`, SIFT unless the recipe names KAZE, AKAZE, BRISK or ORB) with the minimap as the template against a block of the recipe's `world_map` around the previous fix (by default twice the minimap's footprint on the map), re-centring once when the match touches the block's edge and falling back to the whole map when the block misses or the player is lost. A match needs `min_inliers` keypoints (default 20) and a box within 20% of the footprint `2 × radius × scale`. Maa caches templates by name for a resource's lifetime, so the per-frame template is handed over with `Context.OverrideImage` under one fixed name (`aliceloop/minimap-template.png`), never through the recipe's `image/` directory, and matched with `Context.RunRecognitionDirect` inside the `AliceNavigate` action. The fix's world-map pixel is converted to the route's `map_frame` coordinates (`MapFrame.Coordinate`), so the route, `arrival_radius`, `stuck_threshold` and `max_speed` stay in the frame's units; the route must be drawn in the localizer's frame. A `heading` reading (degrees clockwise from map north, such as `AliceHeading` on the pointer) becomes the fix's heading through `MapFrame.Heading`, so no probe walk is needed; without it, or on a frame where it misses, the tracker measures the heading from the displacement. A north-up map is seen from above, where turning right is clockwise, so the tracker's chirality starts at −1 for a frame with `y_axis: up` (the automatic flip still applies). Fixes carry no altitude: the leg ignores the waypoints' `z`. A frame without a fix (the minimap covered, a loading screen) sends no input; the leg observes again within its caps. On saved Genshin frames at the city map zoom (the deleted FFI adapter, 2026-10-26) a fix took 76 ms with a 384 px block and 168 ms with a 512 px block; across 52 frame pairs the median error was 1.6 map px. On the simulator's synthetic 900×600 map through Maa v5.14.3 (`TestMinimapLegRunsOnMaaFeatureMatch`) one observation — capture, `AliceHeading` and a fix in a 360 px block — took about 50 ms. The cost grows with the area searched; relocalizing over a large map costs seconds (§8.8). The `world_map` is decoded once per session and held in memory at 4 bytes a pixel, and one above 16384 px a side is refused: it is the region the recipe walks, not a whole continent.

**Authoring a minimap leg** ([harness.md](harness.md#maps)). A cook gets the `world_map` from an attached map image or stitches it from the game's own full-screen map (`map_stitch`: pans at one zoom, each translation measured by correlation, an unmeasurable pan refused). `map_frame_fit` fits the `map_frame` by least squares from landmarks, a world coordinate paired with the map pixel where a feature or template match finds it, refusing x and y scales that disagree. `minimap_probe` runs this localizer once (`MinimapSpec.NewMinimap`, the leg's own construction) on a stored frame through the cook's Maa backend, so `scale` (the matched box's side over the minimap's diameter, with `scale: 0` accepting any size) and the inlier margin over `min_inliers` are measured before the node is written; a hit on a live frame measures the minimap's square. On the simulator's minimap at 1/1.5 (`TestMinimapProbeMeasuresScaleThroughTheWorkbench`) a whole-map probe found the player within 1 px with 46 inliers and scale 1.500 in 0.55 s. A game that lets players move the HUD (Aion 2 does) gets an `anchor`: a template of a HUD element that moves with the minimap, cropped at cook time, and the offset from its box's top-left to the circle's centre. At the leg's start, and again after `after_lost` frames in a row without a fix (default 3), the leg template-matches the anchor on the frame (`AnchorIO.FindTemplate`, Maa's `TemplateMatch` in the Maa leg, `threshold` default 0.8) and puts the circle at the box plus the offset when the circle there lies inside the frame; a miss keeps the circle where it was, and without an anchor the circle stays at the recipe's pixels. The radius is not re-measured, so a HUD scaled rather than moved still needs new data, and the `heading` reading's node keeps its own ROI: on a moved HUD it misses, and the tracker measures the heading by walking. `TestMinimapLegFollowsAMovedHUDOnMaa` walks the simulator's patrol with the minimap moved 100 px left and 90 px down: the anchor found at the start, 3 waypoints in 16 steps, 8.2 s.

**HUD marker** (`nav.ScreenAngles`, `pkg/seek`, 2026-11-08). A marker's offset from the screen center gives the camera-relative bearing and pitch of a pinhole camera, $\text{bearing} = \text{atan}\big((x - w/2)/f\big)$, $\text{pitch} = \text{atan}\big((h/2 - y)/f\big)$ with $f = (w/2)/\tan(\text{fov}/2)$. `AliceNavigate` with the target `hud_marker` steers by that alone, with no localizer: a goal the game marks in the view, such as AION 2's red diamond over a mirror in the Subspace of Ascension, where a map from the walkthrough could not be built (the white flash of each Flight Circle breaks the reconstruction, [routemap.md](routemap.md)). The marker block names the recipe node whose boxes are the marker's candidates (a `TemplateMatch`, `FeatureMatch`, `ColorMatch` or `OCR` recognition; one that gives a single box for the frame is refused) and the nodes that say the character has arrived (never the marker node itself). The leg runs `seek.Run` like a follow leg: a perception loop reads the arrive nodes and then the marker node on each fresh capture, scaled to the recipe's `client_size` as Maa's own captures are, and a 10 ms control loop turns the view with `pkg/turn` until the tracked marker sits at `aim_y` (a third-person camera looks over the character, so a marker held at the centre sits behind it), the yaw only with steering `ground`, yaw and pitch with `camera3d` (flying or swimming, the character goes where the camera looks; it needs its own measured `pitch_px_per_degree`), holding forward while the marker is within `face_deg`. Candidates are tracked in angle space: the tracked marker is carried by the seeker's own turns since the frame, a candidate farther than `max_jump` from where they carried it is another marker or a false one, and a new marker (also the first) is taken only after it showed in one place on three frames in a row. Without the marker the course holds for `coast_ms` (a flash, the character flying in front of it) and boxes elsewhere are ignored meanwhile; then the view turns toward the side it was last seen on, at the height it was seen, and after `lost_ms` the leg fails. Arrival needs two frames in a row (one OCR miss is not one). `take_off` is tapped once the first frame shows the leg is not over (a flight that starts on the ground). The leg-level `progress_timeout_ms` fails a leg whose marker neither grew nor changed its direction while forward was held that long (a wall between); the localized legs' other fields (`arrival_radius`, `max_steps`, `max_lost`, stuck bounds, leg `coast_ms`) are refused. A tick that comes late (the game left the foreground) turns no more than 50 ms of smooth motion would (`turn.Step`), time away does not count toward `lost_ms`, and the marker is confirmed afresh after it. The leg keeps no progress, so one that ends early starts again from wherever the character is.

---

## 6. CLI Commands & User Workflow

1. `aliceloop doctor` — platform, ADB devices, the MaaFramework runtime loaded through the binding, its OCR models and the classifier models, configuration status; never prints keys.
2. `aliceloop runtime install [--dir PATH] [--no-ocr] [--no-models]` — the official release, the OCR models and the classifier models.
3. `aliceloop recipe check DIR` — loads `recipe.json`, validates it (§8.3), verifies attachment digests and that `pipeline/<name>.json` is the one it generates.
4. `aliceloop recipe generate DIR` — validates a hand-edited `recipe.json` and regenerates its pipeline.
5. `aliceloop recipe pack DIR [-o FILE.zip]`, `recipe install FILE.zip [--force]`, `recipe list`, `recipe remove NAME` — a recipe as a zip of its own files and the library of installed recipes (§8.3).
6. `aliceloop run GAME RECIPE [--entry NODE[:TIMEOUT]]... [--adb SERIAL] [--stop-on-blocker=false] [--launch-timeout 3m] [--timeout 10m] [--evidence-root PATH] [--queue DIR]` — checks its prerequisites (the runtime, the OCR models, the classifier models the recipe names, the controller) before it touches the game, finds or starts the game from the manifest, checks the start screen and runs the manifest's entries through one connection, through Maa's Tasker, and writes the evidence (§8.7); model calls only as the capped fallback of §8.6.
7. `aliceloop cook [RECIPE_DIR] [--task FILE | --prompt TEXT] [--attach PATH]... [--game PATH] [--resume] [--budget-usd 5] [--max-tool-calls 200] [--max-inputs 60] [--timeout 2h]` — cooks a recipe with a model until it is verified live (§8.7, [harness.md](harness.md)); with no task on a terminal, an interactive flow; an attached recipe is the base it derives from, an attached run's evidence (its directory or id) what it revises from; `cook --dry-run` runs the loop at $0 against the simulator.
8. `aliceloop import bettergi --scripts DIR --out DIR [--map DIR] [--combat DIR]` — an attachment pack from BetterGI's Genshin data ([bettergi_import.md](bettergi_import.md)).
9. `aliceloop sandbox [status|up|down]` — a Redroid Android target.
10. `aliceloop desktop` — the console below in a native window, and `aliceloop serve [--port 7788] [--no-browser]` — the same console in the browser: Run (pick a recipe and the game's path, start, stop, live entries, events, judged frames, blocker notice), Library (installed recipes and examples, import/export zip, remove, game paths), Cook (prompt first, as the terminal flow: the task with dropped, pasted or picked attachments typed like the terminal's, the game, the caps and cost, or 继续 a recent session; then the harness with caps or the $0 dry run: chat, questions, uploads, spend meter, recipe preview with ROIs over frames; 派生 on the Library derives from a recipe) and Settings (how a model is reached, in `config.yaml`, each value with its source: the API way with endpoint, key and price, or a local coding agent's subscription, Claude Code or Codex through its CLI (`pkg/agentcli`, [coding-agents.md](coding-agents.md)); the default budget; a guarded connection test; the version and updates, §2.4); every page shows a newer release as a bar with 更新并重启; `aliceloop` without a command runs `desktop`.
11. `aliceloop selftest [DIR...]` — the offline checks of §7; nonzero exit on failure.
12. `aliceloop update [--check]` — the newest GitHub release, installed in place of the executable unless `--check` (§2.4).
13. `aliceloop bench [--suite run|cook-dry|cook] [--scenario NAME]... [--seeds N] [--baseline FILE]` — the simulator's scenarios under seeded perturbations, run through the engine (or cooked by the scripted model, or by a real one on request), scored into results that compare across commits ([bench.md](bench.md)).
14. `aliceloop locate MAP (--window TITLE | --frames DIR) [--hud FILE] [--hfov DEG] [--seconds N] [--server URL]` — live frames localized in a 3D route map through the local model service, each fix logged to the map's `live/` for the Map page (§5); capture only, no input.
15. `aliceloop calibrate MAP --window TITLE --plan FILE [--hud FILE] [--hfov DEG] [--save GAME]` — what each control input does, measured by localizing before and after it in a 3D route map: the mouse's pixels per degree of yaw and pitch, walking speed, the camera's arm ([follow.md §3](follow.md)); `--save` writes them into the game's calibration profile on this machine, whose values a run then uses in place of the recipe's (`pkg/calib`).
16. `aliceloop follow MAP (--window TITLE | --frames DIR | --replay RUN | --simulate) ...` — repeat a stretch of a walkthrough by the author's views at the progress it localizes (§5, [follow.md](follow.md)); `--replay` and `--simulate` test the follower without the game.
17. `aliceloop combat --window TITLE --spec FILE [--fight --yaw-px N]` — read what a fight reads from the screen, or fight one fight without a recipe ([combat.md](combat.md)).
18. `aliceloop record --window TITLE [--fps N] [--seconds N]` — the game window as a video and every input with its time on the same clock, as material for a route map, never replayed (rule 1, [record.md](record.md)).

---

## 7. Verification & Acceptance Criteria

1. **CGO-free build:** `CGO_ENABLED=0 go build ./cmd/aliceloop` succeeds for `darwin/arm64`, `darwin/amd64`, `windows/amd64` and `linux/amd64`.
2. **Tests without native dependencies:** `CGO_ENABLED=0 go test ./...` and `go test -race ./...` pass with no Maa library, no device and no API key; the native tests in `pkg/maaext` run when the runtime is installed and skip otherwise.
3. **Selftest:** `aliceloop selftest` drives a navigation leg through the simulator's 3D patrol (three waypoints collected, an obstacle jumped), validates the built-in menu chain and generates its pipeline, and loads every `examples/*/recipe.json`; any failure exits nonzero.
4. **Recipes:** `aliceloop recipe check` passes on both example recipes, and their pipelines are the ones `recipe generate` writes.
5. **Simulator bench:** `aliceloop bench --baseline bench/baseline.json` runs every scenario of `bench/suite.json` through Maa's Tasker and OCR and fails on a pass rate below the baseline's minus the tolerance or a negative control that passes ([bench.md](bench.md)); it needs the runtime and a CJK font.
6. **Live runs** need the game, the account and the owner's approval; they are recorded in [verification.md](verification.md) and the per-game documents.

---

## 8. Recipes on MaaFramework

This section describes the code in `pkg/maaext`, `pkg/node`, `pkg/recipe`, `pkg/cond`, `pkg/resolver`, `pkg/agent`, `pkg/harness` and `pkg/evidence` as implemented. Statements marked *unverified* have not been exercised.

### 8.1 Division of labor

| Concern | Owner |
| --- | --- |
| Per-node recognition → action → `next` / `on_error`, `[JumpBack]` handlers, `timeout`, `rate_limit`, `max_hit`, anchors, `pre/post_wait_freezes`, `inverse` | Maa's Tasker |
| OCR, TemplateMatch, FeatureMatch, ColorMatch, NeuralNetwork*, And/Or; Click, Swipe, Scroll, keys, text input | Maa (§8.5) |
| Screen classification with a real `unknown` state, strict numeric comparison, ranked choice among eligible candidates | AliceLoop custom recognitions (§8.4) |
| Input authorized and located on one fresh frame, exact before/after resource deltas, closed-loop navigation legs, blocker resolution | AliceLoop custom actions (§8.4, §8.6) |
| Capture/input for the simulator, the elevated Windows helper and other AliceLoop drivers | `maaext.DriverController` (custom controller) |
| Compile, run, evidence, failure classification, data repair, caps | `pkg/agent` (§8.7) |

### 8.2 The Go binding

AliceLoop uses the official binding [`github.com/MaaXYZ/maa-framework-go/v4`](https://github.com/MaaXYZ/maa-framework-go) **v4.0.0**. It is pure Go over `purego` (no cgo), loads `MaaFramework`, `MaaToolkit`, `MaaAgentServer` and `MaaAgentClient` from one release at `maa.Init`, and provides in-process custom recognitions, actions and controllers, task/node/recognition/action details, event sinks, and `Context.RunRecognition` / `RunTask` / `RunActionDirect` / `OverrideNext`. Its README records MaaFramework v5.14.3 as the release its tests passed against, which is the version `aliceloop runtime install` installed here.

Verified on 2026-10-26:

- `CGO_ENABLED=0` `go vet`, `go build ./cmd/aliceloop` (the binary links the binding) and `go test -c ./pkg/maaext` for `windows/amd64`, `darwin/arm64`, `darwin/amd64` and `linux/amd64`.
- `go test ./...` passes with no Maa libraries present: every test that needs the native runtime skips when `Runtime.Load` reports `ErrUnavailable` (or no CJK font is found).
- Custom components are registered only on a `maa.Resource`, which exists only after `Runtime.Load` succeeded; importing the packages loads nothing (the binding's package init creates purego callback trampolines only).
- `aliceloop runtime install` is unchanged and keeps installing the official release; `pkg/maaext` finds it with `FindLibrary` / `FindResource` (`installer.go`).
- Runtime behavior on Windows 11 with MaaFramework v5.14.3 (§8.9). macOS and Linux runtime loading is *unverified* (built only).

Requirements the binding imposes: Go ≥ 1.25 (the repository moved from 1.22), `purego` v0.11.1, all four libraries from one release, and on Windows `maa.WithLibDir` calls `SetDllDirectoryW` for the whole process, which is not restored on `maa.Release`.

**The binding replaced AliceLoop's hand-rolled loader** (`pkg/bridge/maa`), which was deleted with the YAML engine on 2026-10-28 (§9, D1); its installer moved to `pkg/maaext/installer.go`. New code goes through the binding only.

### 8.3 The recipe

This section says why the recipe looks as it does; what it is, field by field, is [contract R](contract.md#r1). A recipe is a [Maa resource](https://github.com/MaaXYZ/MaaFramework/blob/main/docs/en_us/3.1-PipelineProtocol.md) directory with one AliceLoop file added:

~~~text
<recipe>/
  recipe.json            recipe.Recipe — the source the pipeline is generated from
  pipeline/<name>.json   Maa pipeline v2, generated by Recipe.MaaPipeline (never edited by hand)
  image/...              templates (attachments of kind image)
  routes/..., map/...    other attachments
~~~

`recipe.Recipe` is what a recipe author, and phase 2's build harness (§9, D3), writes. It holds the entry node, a **list** of nodes (not a map, so a strict JSON schema can describe it), the screen catalog, recipe-level `avoid` labels, the attachment manifest and the `client_size`: the client area in pixels that every ROI, template and pixel count is expressed in. A session sets Maa's target short side to it, so a window of the same aspect ratio at another size is scaled to the recipe's pixels and clicks are mapped back; a window of another aspect ratio is refused when the session opens, since no scaling maps it onto the recipe's data. Each node has one `recognition` and one `action`, each a `type` plus exactly the parameter block that type needs; `next` / `on_error` entries carry `jump_back` and `anchor`; timing fields map to Maa's `timeout`, `rate_limit`, `pre_delay`, `post_delay`, `max_hit`. Recognition types are Maa's `DirectHit`, `OCR`, `TemplateMatch`, `FeatureMatch`, `ColorMatch`, `NeuralNetworkClassify`, `And`, `Or` and the AliceLoop recognitions; action types are Maa's `DoNothing`, `Click`, `LongPress`, `Swipe`, `Scroll`, `ClickKey`, `LongPressKey`, `KeyDown` (always `auto_up`), `KeyUp`, `InputText`, `StopTask` and the AliceLoop actions. Maa's `Command` and `Shell` are deliberately absent: compiled data never starts a process. A strict JSON schema can be generated from these Go types (`pkg/jsonschema`); optional blocks are pointers.

`Recipe.Validate` checks names, a `client_size` (optional; without it captures keep their raw size) of two sides (at least 320×180), every reference (next, on_error, And/Or, targets, readings, decide candidates, reflexes, route attachments, screen signatures), one parameter block per type, each custom node's own validation, attachment kinds, clean relative paths and SHA-256 digests, and the static avoid rule: a `Click`/`LongPress` on OCR whose `expected` pattern matches an avoided label is refused, and so is a click on unconstrained OCR while avoid labels exist. Recipe-level avoid labels are also merged into every `AliceRequire` for the runtime check. `recipe.Load` verifies every attachment digest and refuses a pipeline file that differs from the one generated from `recipe.json`.

**Manifest (2026-10-28, §9 D2).** `recipe.json` also names its game and the sequence a run executes; neither changes the generated pipeline, and together they determine everything `run GAME RECIPE` does:

- `game`: `id` (lowercase, digits, underscores; the key of `~/.aliceloop/games.json`), `title`, `window_title` (a substring of the visible title), `process_name` (the executable's file name, optional; when set, a window of another process does not count), `language` (a tag such as `zh-CN`, the language of the recipe's OCR labels), `platform` (`windows` or `android`), `start_screen` (a screen of the catalog the entries start from; required when the recipe has a catalog), `other_start_screens` (further catalog screens the first entry also starts from, such as the title a freshly started client stops on) and `elevated`.
- `entries`: at most 64 `{name, description, timeout, optional, skip_when, repeat}` in order; `name` is a node, `timeout` a positive Go duration string, and an optional entry that fails does not stop the sequence. A name may repeat.
- **Conditions are nodes.** `skip_when` names a recognition node; before the entry, the run judges it on a fresh frame and a hit skips the entry. `repeat: {until, max, from}` closes a loop at its entry: after each pass the `until` node is judged on a fresh frame, and while it misses and fewer than `max` (1–20) passes ran, the run goes back to the block's first entry — the nearest entry named `from` at or before this one, or the entry itself without `from`. A condition node must be recognition-only: action `DoNothing`, no `next` or `on_error`, not `DirectHit` (always hits) and not `AliceDecide` (it narrows a next list). Its own `inverse` applies (§8.8: the probe applies it, since Maa's `RunRecognition` does not). Repeat blocks may not overlap or nest.
- `recoveries` (2026-10-30): at most 25 `{node, description}`, what the run's model-backed resolver (§8.6) may do on a blocker: it chooses one by description from the screen, or none, and the node runs as a sub-task. A recovery is a node of the recipe that leaves the game in a known state from an unknown one: a close-everything entry, a leave-the-domain entry, a single ESC press. Without the list, or without a configured model, a blocker goes straight to the last resolver.

`Recipe.Validate` checks both blocks: names, the start screens against the catalog, durations, condition nodes, pass bounds and blocks. The Genshin example's manifest uses them for the whole daily ([genshin_daily.md](genshin_daily.md)): the bench chain carries `skip_when: Cr.NoCraft`, and the challenge block from the first `LeaveAny` to `ClaimResin` repeats until `Rs.Spent`.

**Packaging and the library.** `recipe.Pack` zips exactly what a run loads — `recipe.json`, `pipeline/<name>.json`, `image/` and every attachment — after `Load` checked the directory. `recipe.Unpack` refuses absolute paths, drive letters, backslashes and dot components, links and other special files, members that are not the recipe's own files, duplicates, and archives over 10000 members or 1 GiB (a member longer than its header says too), strips one wrapping folder, and loads the result. `recipe.Library` installs into `~/.aliceloop/recipes/<name>/` (the recipe's name is what `run` takes; a second recipe of that name is refused unless `--force` replaces it; names starting with a dot are refused), records the install time and source in `.aliceloop-install.json` (never packed), lists and removes. `run` accepts a directory, an installed name or a `.zip`, which it unpacks to a temporary directory for that run.

| Attachment kind | Content |
| --- | --- |
| `image` | a template under `image/` |
| `world_map` | a world map image (PNG or JPEG), named by a `map_frame`; the minimap localizer matches the minimap on it, decoded once per session. A cook registers one attached to it or stitches one from the game's own map (`map_stitch`) |
| `map_features` | precomputed features of a world map (no consumer; Maa cannot use precomputed features, §8.8) |
| `route` | a `node.Route`: ordered absolute waypoints with `move` and an arrival `action` node, optionally in a named `frame` |
| `map_frame` | a `node.MapFrame`: how route coordinates map onto a `world_map` image (origin pixel, pixels per unit, y axis down or up), so routes imported from another tool and a map localizer share one space |
| `key_bindings` | the game's key bindings (no consumer yet) |

There is no attachment kind for recorded input: a recording ([record.md](record.md)) stays on the machine as material for a route map, never as recipe data that a run plays back.

`aliceloop import bettergi` produces route and map_frame attachments from BetterGI's Genshin data as an attachment pack (`manifest.json` lists recipe attachments plus external files such as the world map, which a pack never contains); see [bettergi_import.md](bettergi_import.md). A cook registers a map image attached to it as a `world_map` from its copy under `attachments/`, or stitches the game's own full-screen map into one ([harness.md](harness.md#maps)).

### 8.4 The node-type set

The normative list of node types, Maa's and AliceLoop's, is [contract R5](contract.md#r5), kept equal to the validator by a test; this table says what each AliceLoop type adds and why. All parameters are JSON objects decoded strictly (unknown fields are errors) and validated before anything runs; the types live in `pkg/node` and need no native library. A **reading** names an ordinary recognition node of the recipe and a kind: `text` (the joined OCR texts of the node's filtered results in reading order), `number` (the same text, which must be one complete ASCII decimal `[+-]?digits[.digits]`, ≤128 characters) or `presence` (`present` when the node hits). Conditions are the `pkg/cond` grammar (§4) with its input-guard rules: positive current evidence on every satisfying path, no history, empty or negative-only predicates, and unknown never counts as evidence.

| Node | Kind | What it adds to Maa | Per-game data it needs | Maa already covers |
| --- | --- | --- | --- | --- |
| `AliceScreen` | recognition | Classifies the frame against the screen catalog: exactly one signature hit names the screen, none is `unknown` (a real state that may be expected), several are `ambiguous` (never matches). One classification per identical frame is reused across the `next` list. | Screen catalog: screen names and their signature nodes | The signature recognitions themselves (OCR, TemplateMatch, And/Or) |
| `AliceCompare` | recognition | Strict exact-decimal comparison (`eq ne lt lte gt gte`) of two number readings, or a reading and a decimal constant, on the frame Maa is judging. A missing or malformed number misses, so a `gte`/`lt` pair both miss and `on_error` runs. | Number reading nodes (OCR with ROI and `expected`) | Reading the text; text matching via `expected` With `previous: {within_ms}` (2026-11-11) the reading is compared with its own readings by the same node over that window instead: `lt` hits when it fell below the highest of them, `gt` when it rose above the lowest; the first reading, or one after the window without readings, misses. The readings are kept for the session (`node.Trend`). |
| `AliceHeading` | recognition | Reads the facing a HUD marker shows (a minimap's player arrow) as whole degrees clockwise from up: the pixels of the marker's colour inside the ROI, their centroid and their apex. The hit's text is the degree, so a number reading can gate a camera turn (`AliceRequire` `move`). Too few or too many marker pixels miss. | The marker's ROI and colour range | ColorMatch counts pixels but has no direction |
| `AliceBearing` | recognition | Geometry between two things on the frame: from the first box of one node to the first box of another, the compass bearing (degrees clockwise from up, for a north-up map), the distance in pixels, or the signed turn from a facing node's heading to that bearing. The hit's text is the chosen number, so compare bands can pick a camera step. | Two recognition nodes (a map's player marker, an icon) and, for a turn, a heading node | — (pipelines have no geometry) |
| `AliceDecide` | recognition (optional) | Runs each candidate's own recognition; zero eligible misses, one is chosen locally unless it is marked `alternative`, two or more go to the decider (`pkg/decider`), then `OverrideNext` narrows this node's `next` to the choice. No model call unless several candidates are eligible. | Candidate nodes with descriptions, optionally marked `alternative`; optional rules text | First-hit-wins `next` order for mutually exclusive candidates |
| `AliceAbsent` | recognition | Hits when the named recognition node misses on the frame: a negation that can sit inside an And/Or and in a manifest condition, where Maa ignores a node's `inverse` (§8.8). An observation error is a miss with the error in the evidence. | The node to negate | `inverse`, on a top-level node only |
| `AliceRequire` | action | Captures a fresh frame, observes every reading on it, evaluates the guard, requires exactly one target box, refuses avoided labels on or overlapping it, then clicks the box center or taps a key via `RunActionDirect`; with `hold_ms` (1–10000, a key only) the key is held that long through the driver's finite `KeyHold` (Maa's `LongPressKey` for Maa's own controllers), with nothing observed while it is down. `move` (`dx`, `dy`, within ±4000) sends one relative mouse movement instead (a camera turn), and `macro` (1–40 key taps, holds and released-key waits, at most 20 s: one rotation of a four-character party) one timed key sequence: the session's driver runs it with its own timing, or Maa's key actions with local waits. Alone a macro is blind like a hold: the guard before it and the next fresh frame after it are the checks. An *observed* macro runs its keys in their own goroutine through the session's driver while Maa's callback thread captures fresh frames and runs the recipe's recognitions on them: `watch` lists nodes checked on every frame while it runs and between its repeats (a hit stops the macro, or with `key` taps that key at once, a reflex such as a parry on a flash, once per `cooldown_ms`; `every_ms` runs a costly item, an OCR crop, only that often; `min_rise` counts a color match's hit only when its matched pixel count rose by that many pixels over the previous frame, a flash and not a standing colour, the previous frame's count read below the node's threshold too); `repeat` runs it up to 60 times with a fresh frame between runs, so a fight's rotations follow one another without a pipeline round; a tapped key's `until` names a node that must hit on a later frame, the key tapped again every `retry_ms` and the macro failed after `until_ms` (a character switch verified on the HUD, as BetterGI's `Avatar.Switch` does); an `aim` step turns the camera toward the named node's box nearest the screen's centre line, `gain` units per pixel of offset per frame, until it is within `aim_tolerance` or `aim_ms` has passed (`aim_sweep` units with no box); `record_ms` saves a frame that often while the macro runs (100 ms or more apart, at most 120 per macro), the calibration evidence of what the watch nodes saw and missed. The native driver captures while keys are down (holds as down and up events around a local wait), so a reflex lands within a frame (86 ms a frame in a Genshin fight, 2026-10-28). The evidence records the runs, the frames, the interrupting node, reflex counts, the hits `min_rise` held back, the frames `record_ms` saved (`AliceMacroFrame` events) and aim offsets; each reflex is an `AliceReflex` event with the node's pixel count on its frame and the one before, and its frame (the first 8 of a macro, saved beside the capture loop). The authorization frame is saved. False, unknown or ambiguous evidence fails the action (→ `on_error`) without input — after `rescans` further frames (default 2, 500 ms apart, `AliceSnapshot` and `AliceVerifyDelta` alike): a single OCR read can miss a label the step's own recognition just saw (下一步 and 查看经营状况, 2026-10-30), and a counter can be mid-animation; each frame is judged whole, and the evidence records how many it took and why the first did not do. | Readings (OCR/Template nodes), avoid labels | `Click` on the recognition box — but Maa clicks the box found before `pre_delay`, with no re-check |
| `AliceSnapshot` | action | On a fresh frame, records 1–16 number readings as exact decimals under an id. A failed capture keeps the earlier baseline. | Number readings | — (pipelines have no numeric state) |
| `AliceVerifyDelta` | action | On a fresh frame, checks `current − snapshot` equals a constant or `amount × factor × sign` from the snapshot (exact rationals). A mismatch or unknown reading fails closed; a verified snapshot is consumed and cannot verify again. | Number readings | — |
| `AliceCombat` | action | One fight inside the action while the pipeline waits (`pkg/combat`): a capture loop reads the selected enemy's name and overhead bar, the character's health bar and each skill slot's brightness, and the recipe's far, unwanted and exit nodes a few times a second; a 10 ms loop turns the camera toward the enemy (`pkg/turn`), holds forward while it is far and faced, and presses the first usable skill in order, at least `gap_ms` apart, only on a frame under 0.5 s old whose exit nodes were read (they are read on every frame); a target the unwanted node marks is neither attacked nor walked at unless it hits the character; Tab once when nothing is selected at the start, while hit, and past an unwanted target; a learned skill slot no press darkens is only tried every 5 s and named in the evidence; `wait_for_hit_ms` makes it a defence that waits for a hit; ends when nothing wanted is selected or hitting for `end_after_ms` (with `ErrNoFight` when there never was anything to fight), an exit node hits, or `timeout_ms` passes. | The fight `spec` (boxes, colours, skills), the mouse's yaw gain, far/unwanted/exit nodes | Key and mouse primitives through the session's own driver; OCR in the recipe's nodes |
| `AliceNavigate` | action | One closed-loop leg inside the action while the pipeline waits: fresh capture → localizer → target → tracker (differential heading, chirality, stuck) → in-flight reflex → steering macro, until the last waypoint, with mandatory `max_steps` (1–5000) and `timeout_ms` caps, an optional `progress_timeout_ms` and `max_lost` (default 30), the run of frames without a fix that ends the leg; a shorter run is skipped with no input. Each waypoint's arrival action is a recipe node run as a sub-task. Reuses `pkg/nav` (`HUDCoords`, `Minimap`, `Tracker`, `Ground`). Steering `follow` (map3d and map_route only) runs `pkg/follow`'s loop instead: the author's view at each point of the walkthrough, `max_steps` counting localized frames. | Route attachment; coordinate reading node, or the minimap's circle, pointer and scale with a `world_map` and `map_frame` and an optional heading node; key bindings and initial gains (`controls`); reflex nodes; arrival action nodes | Key and mouse primitives; OCR for the coordinates; FeatureMatch for the minimap |
| `AliceResolve` | action | Hands a recognized blocker to the resolver chain (§8.6); succeeds when a resolver resolved it. | Blocker kind and reason | `on_error` routing and `[JumpBack]` return |

Parameter examples:

~~~json
{"expect": ["source"]}

{"node": "Read.AutoExit"}

{"left": {"name": "resin", "node": "Read.Resin", "kind": "number"}, "op": "gte", "value": "40"}

{"rules": "Prefer the characters screen.",
 "candidates": [{"node": "Tap.Character", "description": "Open 角色"}, {"node": "Tap.Bag", "description": "Open 背包"}]}

{"readings": [{"name": "page", "node": "Read.Page", "kind": "text"},
              {"name": "teleport", "node": "Find.Teleport", "kind": "text"}],
 "when": {"all": [{"roi": "page", "contains": "罪祸的终末"}, {"roi": "teleport", "equals": "传送"}]},
 "click": "teleport", "avoid": ["补充树脂"]}

{"roi": [108, 72, 64, 64], "lower": [0, 160, 200], "upper": [110, 255, 255]}

{"from": "Map.Player", "to": "Map.Bench", "facing": "Map.Player", "output": "turn"}

{"readings": [{"name": "heading", "node": "Read.Heading", "kind": "number"}],
 "when": {"all": [{"roi": "heading", "min": 103}, {"roi": "heading", "max": 269}]}, "move": {"dx": -40, "dy": 0}}

{"readings": [{"name": "timer", "node": "Read.Timer", "kind": "text"}], "when": {"roi": "timer", "contains": ":"},
 "macro": [{"key": 69}, {"wait_ms": 700}, {"key": 69}, {"wait_ms": 500}, {"key": 1, "hold_ms": 2000}]}

{"id": "before", "readings": [{"name": "gems", "node": "Read.Gems", "kind": "number"},
                              {"name": "price", "node": "Read.Price", "kind": "number"}]}

{"readings": [{"name": "gems", "node": "Read.Gems", "kind": "number"}],
 "checks": [{"snapshot": "before", "roi": "gems", "equals": {"amount_roi": "price", "sign": -1}}]}

A check may carry `"drift": "1"`: how far the change may exceed the expected one when the resource regenerates on a timer between the snapshot and the check (ZZZ battery 1 per 6 min, Genshin resin 1 per 8 min); a shortfall is never excused.

{"localizer": {"kind": "hud_coords", "coords": {"name": "pos", "node": "Read.Coords", "kind": "text"}},
 "target": {"kind": "route_waypoint", "route": "patrol"},
 "controls": {"forward": "W", "jump": "SPACE", "yaw_px_per_degree": 4},
 "arrival_radius": 40, "stuck_threshold": 6, "stuck_observations": 2,
 "reflexes": ["Popup.Close"], "max_steps": 200, "timeout_ms": 240000, "progress_timeout_ms": 60000}

{"localizer": {"kind": "minimap", "minimap": {"center": [1480, 190], "radius": 90, "arrow": 14, "frame": "world", "scale": 2.4,
                                             "block": 600, "min_inliers": 20, "detector": "SIFT",
                                             "heading": {"name": "facing", "node": "Read.Facing", "kind": "number"}}},
 "target": {"kind": "route_waypoint", "route": "chests"},
 "controls": {"forward": "W", "yaw_px_per_degree": 6},
 "arrival_radius": 3, "stuck_threshold": 0.5, "stuck_observations": 2, "max_steps": 300, "timeout_ms": 300000}

{"kind": "unknown_screen", "reason": "no menu step matched"}
~~~

The minimap block: `center`, `radius` and `arrow` (the radius around the centre the player pointer covers) are recipe client pixels, and the circle must lie inside `client_size` when the recipe declares one; `frame` names a `map_frame` attachment whose `image` is the `world_map`, and the route must be drawn in that frame; `scale` is world-map pixels per minimap pixel, measured once as the side of the box FeatureMatch finds for the masked minimap on the world map divided by `2 × radius`; `block` (default twice the footprint, at least the footprint, at most 32768), `min_inliers` (default 20, 4–1000) and `detector` are optional; `heading` names a number reading in degrees clockwise from map north, such as an `AliceHeading` node on the pointer; `anchor` (`{template, offset, threshold, after_lost}`) names an image attachment that moves with the minimap and the offset from its box to the circle's centre (§5).

`AliceNavigate` kinds in this build: localizers `hud_coords`, `minimap` and `map3d` (§5), targets `route_waypoint`, `map_route` and `hud_marker`, steering `ground`, `camera3d` and `follow`, waypoint move `walk`. `AliceCombat` fights one fight in the same continuous way ([combat.md](combat.md)). The localizer `map_marker`, the target `map_poi`, `free_6dof` steering and other move modes are declared but fail validation with `ErrNotImplemented`, so a recipe needing them reports an engine gap instead of running a guessed substitute. `pkg/nav` already implements `MapMarker`, `MapPOI` and `Free6DOF` for the legacy engine; wiring them into `RunLeg` is §9 M5.

A menu path needs no node: it is the order of one shared `next` list (later path steps first), with anchored OCR labels (`^圣遗物$` loses to `^圣遗物推荐$` because the latter comes first). `max_hit` bounds a label that keeps matching without progress, such as a page header equal to the button that opened it, after which the next list times out and `on_error` runs — Maa's equivalent of `no_change_repeats` for menus.

`AliceRequire` macros also accept a simultaneous key step:
`{"chord":[18,49],"hold_ms":80}` sends ALT+1 on Windows. It holds 2–4
distinct controller codes together, modifiers first, for 40–1000 ms (40 ms
by default). Custom drivers require `KeyToggle`; unsupported or unknown
keys reject the whole macro before any input. Modifiers are released in
reverse order even after a partial press failure or cancellation. The
final key uses the driver's finite hold, including Win32's focus-loss
check. Maa-owned controllers use matching down/up posts.

### 8.5 What Maa already covers

Nothing in this list is rebuilt by the pipeline path:

| Maa feature | What it replaced in the deleted YAML engine |
| --- | --- |
| `OCR` (`expected` regex, `replace`, `only_rec`, `color_filter`, `order_by`/`index`) | `ocr_text`, `ocr_number`, `screen_text` ROIs; `text_pattern` |
| `TemplateMatch` (methods 5/3/10001, `green_mask`, per-template thresholds) and 720p screenshot normalization | `pkg/bridge/ocr/template*.go` for unrotated templates (alpha masks become green masks) and `pkg/loop/templates.go` live scaling. Sessions use raw captured pixels, or with the recipe's `client_size` Maa's scaling to its short side (§8.3) |
| `FeatureMatch` (SIFT/KAZE/AKAZE/BRISK/ORB; scale and rotation invariant) | rotated-template search and map registration (*unverified* on game frames) |
| `ColorMatch` (RGB/HSV/GRAY ranges, `count`, `connected`) | `color` and `color_fraction` thresholds; `color_component` only partly (Maa's `connected` keeps the largest block, the deleted reader failed closed on several) |
| `NeuralNetworkClassify` (recipe block `classify {model, labels, expected}`; since 2026-10-31) / `NeuralNetworkDetect` (not in the recipe schema) | `yolo` ROIs. A classify node names an installed model (`model` is NAME, emitted as `NAME.onnx`), its class `labels` (by default the `pkg/classifier` table's) and the `expected` labels, emitted as Maa's class indices; the ROI is optional (the whole frame). Maa softmaxes the model's output, which for exported YOLO classifiers is already softmaxed, so a confident class of three scores about 0.58: the schema has no threshold and the top class decides. The engine stays game-agnostic: the model table only says what to download; which model a game uses and which class triggers what is recipe data. `recipe.ClassifierModels` lists a recipe's models for the run preflight |
| `And` / `Or` | `all` / `any` over recognitions |
| `Click`, `LongPress`, `Swipe`, `MultiSwipe`, `Scroll`, `ClickKey`, `LongPressKey`, `KeyDown` (`auto_up`), `KeyUp`, `InputText` | YAML step primitives |
| `[JumpBack]` next entries (Maa v5.1 replaced `interrupt` and `is_sub` with them) | reflexes and popup handlers between nodes |
| `on_error`, `timeout` (per next list), `rate_limit`, `max_hit`, `anchor`, `inverse`, `pre/post_wait_freezes` | escalation routing, stage timeouts, tick interval, no-change bounds, waits for a stable screen |

### 8.6 Resolver chain

`pkg/resolver` replaces `needs_user`. A `Resolver` answers a `Blocker` (kind, node, classified screen, reason, frame) with `Resolved`, `NotMine` or `Failed`, plus detail kept as evidence. `Chain{Resolvers, Last}` tries the resolvers in order and then `Last`; the first `Resolved` or `Failed` ends it, a resolver error counts as `Failed`, cancellation stops it at once, and a nil `Last` is `Stop` (fail immediately), so an unhandled blocker cannot wait forever. The last resolver is configurable:

- **`Pause` (default for `AliceResolve` when the session configures none):** notifies — an evidence event `resolver.notice`, the session's `Notify` sinks (`LogNotifier` for the CLI and console log; the hook where a push notification will attach) — then polls fresh frames every 2 s. It resolves when the classified screen changes to another known screen or, without a usable classification, when a 32×18 luminance grid differs from the blocker's frame by more than 0.08 on average; it never presses anything, and fails after 30 minutes (the run's wall cap still applies).
- **`Stop`:** for unattended runs and tests.

The configured computer-use operator attempts visible CAPTCHA challenges; specialized resolvers may also be supplied by the owner and placed before the last one. Explicit `captcha` blockers skip recipe-recovery ranking and reach computer use directly, so a refresh cannot count as a successful recovery. In a pipeline, a blocker is reached through `on_error` (a `DirectHit` node whose action is `AliceResolve` and whose `next` returns to the interrupted chain) or through a `[JumpBack]` entry whose recognition is `AliceScreen` expecting the blocker screen or `unknown`. A resolved `[JumpBack]` handler returns to its parent; Maa does not jump back on the `on_error` path, which is why the `on_error` handler names its continuation explicitly. The YAML engine's planner recovery was deleted with it; a model-backed resolver is one more `Resolver` before the last one (2026-10-30, `resolver.Model`).

**The run's fallback (`runrecipe.Fallback`)** is three stages behind one `decider.Cap` (at most `run_model_calls` calls and `run_budget_usd` dollars charged on the ledger since the run started, every request under the spend guard). *Which model answers what:* `decision_provider` is the first decider for every question — `AliceDecide`'s eligible candidates and a blocker's recoveries. A Jev-like provider (`jev`: TypeSafe Jev at `jev_endpoint`; `clef`: Cloudflare Clef on Workers AI, same wire format; `openai_decisions`: one `choice` question to `/decisions`) answers in a few hundred milliseconds with a calibrated probability per candidate and a confidence, sees the frame when `decision_images` is on, and is offered one extra option, *escalate this to a smarter model*; `decider.Escalating` hands the question, with the original candidates, to the configured LLM (`escalation: llm`, the default) when the first decider chose that option, answered below 0.5, or failed. `llm` as the provider asks the configured `model` directly through one strict `choose` function call, with the frame as an image. `decision_images: false` takes the frame off an `AliceDecide` question for every provider ([contract D1](contract.md#d1)); `llm` still sees a blocker's frame. The LLM is the only stage that can read text on the screen and reason about it; the Jev-like stage is the cheap first opinion, never the last word. Only `llm` and `openai_decisions` are priced by the ledger; a Jev-like endpoint is bounded by the call cap (and by the LLM's share once it escalates).

**`Model` (stage two).** On a blocker of its kinds (`unknown_screen` and `start_screen` by default; a resource delta is a fact no model changes) it sends the decider the blocker's frame (a PNG no wider than 1024 px), its state (kind, node, screen, reason, round, what was tried) and the recipe's `recoveries` (§8.3) plus "none", runs the chosen recovery node as a sub-task of the blocked task (`Blocker.Actor`), waits 1.5 s and observes: Resolved once the screen changed by Pause's rule, otherwise another round with the new frame (two at most), otherwise NotMine, so the configured last resolver pauses or stops as it would without a model. It declines a nested blocker (one a recovery's own chain raised, `Blocker.Nested`), a choice below 0.5 probability, a recipe without recoveries, and every decider error — the run's cap included — as NotMine, never Failed, and records what it ran in `Blocker.Tried` for the next stage.

**`Computer` (stage three, `pkg/operator`, `computer_use: on` by default).** On `unknown_screen`, `start_screen` or explicit `captcha`, the configured LLM operates the screen one request at a time, through one strict `act` call. The frame keeps its captured resolution by default and requests high image detail. `MaxWidth` can bound the overview; `zoom` selects a rectangle in the current view and returns its captured pixels without downsampling. Coordinates always refer to the displayed image: a crop's origin and scale are mapped back for input, after which the full overview returns. State includes the current screen, view rectangle, steps remaining, completion-verification flag and recoveries tried; history records inputs and results.

Actions are `click`, `double_click`, `right_click`, `drag` (`x,y` to `x2,y2`, 100–5000 ms), `zoom` (`x,y,width,height`), `key` (ESC, ENTER, SPACE, TAB, BACKSPACE, arrows, F1–F12, letters, digits), `type` (1–200 bytes, no controls), `scroll` (±1–10), `wait`, `done` and `give_up`. The session sends direct Maa Click, Swipe, ClickKey, InputText and Scroll actions, waits 1 s after input and observes. The model is instructed to solve sliders/puzzles with drags, ordered characters/pictures with successive clicks, and letter/digit images with exact case-sensitive text, including leading zeros. Failed challenges are reread and old input cleared before retrying. Windows InputText uses Interception for Latin letters, digits and spaces, through the target keyboard layout and Caps Lock state and the elevated helper when needed; unsupported text is rejected before input. It does not switch layouts or manipulate the clipboard. An active IME can still affect delivery and needs live verification.

The default blocker limit is 32 steps, including zoom and completion checks; the shared run cap still applies (20 calls by default, across every stage), with no automatic budget increase. The first `done` obtains a fresh full-screen observation, and the model must call `done` again on that view to resolve. Other actions reset verification. Completion is a model judgment rather than a luminance-grid change: a refreshed challenge is not success, while a small overlay disappearing can leave the same catalog screen. A missing observation, `give_up`, an exhausted step or run cap, a nested blocker, an unsupported kind or a model error declines to the configured last resolver. This does not change Pause's own screen-change rule. The model reads pixels itself; `avoid` remains a model rule, not an OCR-enforced check.

`run.json`'s `model` block records the provider, the escalation and computer-use settings, the calls made and refused, the escalations and what was charged; `doctor` and the Settings page say what a run would use or why a stage is off (no key, a cap of 0, no ledger ceiling, an unpriced model, `escalation: none`, `computer_use: off`). A resolved blocker continues at the handler node's `next`: a handler with none ends its entry as a pass, which the following entry then judges afresh.

### 8.7 Outer loop and evidence

~~~text
task book + attachments ──compile──▶ recipe dir ──recipe.Load──▶ run (Maa Tasker) ──▶ evidence
        ▲                                                                       │
        └────────── data repair ◀── classify: task_book_fact | attachment | engine_gap ──▶ stop and report
~~~

`agent.Loop` sequences four interfaces — `Compiler`, `Runner`, `Classifier`, `Repairer` — and enforces mandatory caps: dollars (read from the persistent `pkg/spend` ledger before every compile, run and repair; the loop's share is the charge since it started), wall time (one context for the whole loop) and attempts (1–50). A passing run ends it (`passed`); an `engine_gap` classification ends it with that failure as the owner's report and no repair; a task-book or attachment failure is repaired as data — a replaced task book text or replaced attachments, never code — and fed to the next compile with the previous recipe. A repair must answer the class it was asked for.

**Recipe construction (2026-10-28, §9 D3).** `aliceloop cook` (named `build` until 2026-10-30; `pkg/harness`, [harness.md](harness.md)) replaces the model-backed compiler: a tool-use loop over the configured endpoint in which the model screenshots, OCRs and matches live frames through a `maaext.Workbench` (one connected controller, a resource reloaded after every recipe change, recognitions run on stored frames inside a one-node probe task, so the engine is the one a run uses), patches `recipe.json`, confirms nodes with `test_node` and runs one entry at a time live. The harness refuses frame-space values (ROIs, rects, colour bounds, templates, `client_size`) that were not measured on a live frame unless they are recorded as assumptions, gates input until the start screen was classified and until each input node's recognition held on a live frame, and ends `verified` only when every manifest entry passed live from the start screen with stop-on-blocker, every screen, signature and frame-space node held on a live frame in its current definition, and no assumption is open. Dollars (the spend guard, a per-session ledger by default), tool calls, exploration inputs and wall time are mandatory caps; the session persists after every call and resumes. `harness.Compiler` is the loop's `Compiler`; the harness itself does not use `Runner`, `Classifier` or `Repairer`. A run's evidence feeds the next cook (2026-10-31): a run directory or run id attached to `aliceloop cook` becomes the session's `imported_runs`, the model is told where the run failed and reads its events and judged frames through `read_evidence` as live frames, and nothing of the run's outcome counts for the done criteria, so a recipe is revised from what a failed run observed without reproducing the failure first; the console's 修订 opens that cook from a recipe's last run and from a failed run.

`RuleClassifier` decides without a model: `ErrNotImplemented`, unknown node types and controller operations a driver does not support are engine gaps; two eligible decide candidates with no decider is a task-book fact (the book does not say which the owner wants); everything else defaults to an attachment problem. A model-backed classifier and repairer are not implemented; the loop is tested with scripted ones.

**Run identity and layout.** A run id is the UTC start time plus 32 random bits, `20261026T224600Z-3f9a1c2e`; it names the directories of a run:

~~~text
~/.aliceloop/runs/<recipe>/<run id>/    one `run GAME RECIPE` (created exclusively, never reused)
  run.json       the recipe and its recipe_digest (the SHA-256 of the recipe.json that ran), the game (executable, window, process, launched), the controller, the start check,
                 every pass of every entry (passed / failed / skipped, with its report), how each repeat ended, the error
  events.jsonl   the probes that judged the start screen and the conditions, and Maa's events of those one-node tasks
  frames/        the probes' frames (one per change of result) and run-level blockers
  maa/           Maa's log while no entry runs
  entries/<NN>-<name>-<pass>/   one pass of one entry:
    run.json       the pass's report
    events.jsonl   AliceLoop node events and Maa recognition/action/next events, in order
    frames/        frames AliceLoop nodes judged: authorizations, snapshots, deltas, blockers, the last leg frame
    maa/           Maa's log directory (maafw.log; recognition drawings when SaveDraw is set)
    task.json      Maa's task detail: each executed node with its recognition and action detail
~/.aliceloop/runs/<task>/<run id>/      one entry of a --queue request, or one attempt of agent.Loop (spend.json, repair.json)
~/.aliceloop/builds/<task>/<run id>/    the recipe compiled for that attempt (agent.Loop's WorkDir)
~~~

Maa's log directory is process-global and its file stays open, so a session points it at the directory of whatever runs (the run, or the pass of an entry) and moves it to `$TMP/aliceloop-maa-log` on close, where it also starts when Maa is first loaded without one; one process runs one pipeline at a time.

**`run GAME RECIPE`.** `pkg/launch` finds a visible window whose title contains `game.window_title` and whose process is `game.process_name` (`pkg/bridge/win32.ListWindows`), or starts `GAME` through `ShellExecuteEx` from its own directory — the `runas` verb when `game.elevated` is set and AliceLoop is not elevated (Windows' prompt for the game), `open` otherwise — and waits up to `--launch-timeout` (3 minutes) for the window and for its client area to reach the recipe's aspect ratio; a minimized window counts as ready (the driver restores it). The native controller then connects to that exact window (`win32.Driver.Window`); for an elevated game it starts the elevated helper as before, which asks again unless AliceLoop runs elevated (§8.8). `maaext.Runner.RunPlan` opens one session and, before any input, probes fresh frames until the screen is a start screen. `Session.Probe` is a one-node task defined only in the task's pipeline override, whose internal `AliceLoopProbe` action runs `Context.RunRecognition` and the catalog on one fresh frame and sends nothing. A game the run started may take until the launch budget ends, an attached one 20 seconds; then the screen is a `start_screen` blocker handed to the resolver chain through `AliceResolve` (`Session.Block`): `Stop` ends the run, `Pause` waits for a change and the check repeats (at most ten blockers). The steps then run with their own caps; a `skip_when` or `until` probe that cannot capture ends the run. `--entry` replaces the manifest's entries and skips the start check, for development.

### 8.8 Gaps: where Maa or the binding does not do what the design needs

| Gap | Effect | Handling |
| --- | --- | --- |
| Binding requires Go 1.25 | CI used 1.22 | Raised to 1.25 (go.mod, CI, README) |
| `maa.Init` needs all four libraries of one release | A partial or mixed runtime fails to load | `doctor` reports the binding load separately; the official archive contains all four |
| `WithLibDir` changes the Windows DLL search path process-wide | Child processes may search Maa's `bin` first | Documented; not worked around |
| Maa's log directory is process-global, its file kept open | One run's evidence at a time per process | Session moves the log off the run directory on close |
| Custom controller callbacks carry no context and return only a boolean | No cancellation or error detail inside a callback | `DriverController` bounds each driver call (30 s default) and keeps the last error; cancellation is `Tasker.PostStop` |
| Custom recognitions get a newly decoded image per call | No frame identity | `AliceScreen` reuses a classification by pixel hash |
| Maa's `Click` acts on the box recognized before `pre_delay` | No authorization on the input frame | `AliceRequire` |
| Pipelines have no numeric state | No before/after evidence | `node.Store` (in memory: snapshots do not survive a process restart, so a sequence split across processes cannot verify a delta begun in another) |
| OCR `expected` cannot exclude text | An avoided label can be clicked if a pattern matches it | Static check in `Recipe.Validate` plus the runtime check in `AliceRequire`; a Maa `Click` on a merged OCR line that also contains an avoided label remains possible, so consequential clicks use `AliceRequire` |
| The pipeline is blocked inside a custom action | `[JumpBack]` handlers cannot fire during a navigation leg | `AliceNavigate` runs its `reflexes` itself between steps |
| OCR detection can split one HUD line and misread at the cut (observed: `X1512Y1068 3Z1040`) | A coordinate parse error fails the leg | Data: recognition-only OCR (`only_rec`) over the exact HUD rectangle |
| `AliceScreen` runs every signature per frame | Cost grows with the catalog | Per-frame reuse; whether Maa caches OCR across nodes on one image is *unverified* |
| No uniqueness check in `ColorMatch`, no alpha masks or rotation search in `TemplateMatch` | The deleted engine's color-component, alpha-mask and rotated-template readers do not map 1:1 | FeatureMatch or green masks; a custom recognition only if a game needs it (an engine gap until then) |
| `FeatureMatch` re-detects keypoints in both images on every call and cannot use a precomputed world-map feature database | A minimap fix costs about 161 ms in a block around the previous fix, but relocalizing a lost player over a large map costs seconds (7.5 s at 4096², FeatureMatch spike) | The minimap localizer searches a block around the last fix (`block`, default twice the footprint) and the whole map only when that misses or the player is lost, so a large `world_map` makes every lost frame slow; a precomputed-feature matcher would be custom feature code outside Maa (engine gap until a game needs it) |
| Maa's record/replay controllers | Recorded input | Not used; forbidden |
| Maa retries a failed screencap at once until the node times out | A driver failing fast is called thousands of times; against the console adapter (one connection per call) this exhausted the local ports (15k TIME_WAIT, 2026-10-27) | `DriverController.Screencap` waits 200 ms after a failure |
| The console adapter (`run --controller-url`, removed on 2026-10-28): one bounded run of the deleted YAML engine per primitive, 323–382 ms per screencap, no held keys (the ZZZ combo ran as taps, the card list scrolls by wheel), about 15 s per primitive, the foreground refused to a helper from an earlier run, the helper lost with a run that timed out mid-capture | Enough for the ZZZ menus and its tap-only combat (§8.9); blind during a hold and too slow for reflexes; 15 permission prompts queued in four minutes once (Genshin, 2026-10-27) | Removed. `run --entry A --entry B` runs a sequence through one native session: one permission prompt per sequence, the helper owned by the process that sends the input, holds as down/up events the captures run between, per-entry caps and one close at the end. Windows still declines an unanswered prompt after about two minutes, so the first entry needs the owner at the PC |
| ROIs, templates and pixel counts are pixels of one client size, and captures were used at their raw size | The Genshin live test of 2026-10-27 22:40 found the client at 1920×1080 (the owner playing) and could not run against the 1600×900 recipe | The recipe declares its `client_size` (2026-10-28); the session sets Maa's target short side to it, so a window of the same aspect ratio at any size is scaled to the recipe's pixels and clicks are mapped back, and another aspect ratio is refused when the session opens. Verified live on 2026-10-28 only at the recipe's own size (the client at 1600×900, the first capture checked against it); scaling from another window size is *unverified*, and whether Maa also scales relative mouse moves (the `aim` gain would then vary with the window) is unknown. Another aspect ratio needs its own data, as in BetterGI |
| A failed or stopped task leaves Maa's last screencap job, or a callback on its way back, active for about one frame | `Session.Close` destroyed the tasker, controller and resource at once, the binding refused with `ErrInUse` ("object has an active call"), and that was printed beside the run's real error (two Genshin runs of 2026-10-28) | `Close` retries each Destroy while it reports `ErrInUse`, 20 ms apart for up to three seconds, and names the object in the error it gives up with (`maaext/close.go`) |
| `Context.RunRecognition` ignores a node's `inverse` (MaaFramework v5.14.3; `TestProbeJudgesAFrameWithoutInput`) | A manifest condition with `inverse: true` would be judged un-inverted | `Session.Probe` applies the condition node's own `inverse`; inside `And`/`Or` Maa ignores it as well, so a condition puts it on its top node only; `AliceAbsent` (2026-10-30) negates a node anywhere, inside an And/Or and in a manifest condition |
| An elevated game needs two Windows prompts when AliceLoop is not elevated: one to start the game (Windows demands it for an executable that requires administrator rights), one for the elevated helper | The owner approves both at the PC, each within about two minutes | Documented; from an Administrator terminal neither appears. A helper that starts the game itself (one prompt) would need a new helper request; not built |
| Through the elevated helper a frame was a PNG inside a JSON packet, encoded and decoded on each side | On 2026-10-28 a frame cost 0.48 s (59 captures at 301 ms average, the two OCR watch nodes 68 ms each); the Genshin rotation ran once in 18 s against the 11.5 s the shield allows, and the switch checks timed out | `capture_raw`: the helper sends the pixels after the response packet and `DriverController` captures through `bridge.RawCapturer`; the saving through the helper is still *unmeasured*: the overnight runs of 2026-10-28 ran from an elevated process without the helper, where a screencap took 49–53 ms (median), an OCR screen signature 63–67 ms and a fight frame 86 ms. The OCR watch nodes (the revive dialog, the won banner) run only every 600 ms through a watch item's `every_ms`, since both states persist for seconds |

| Windows refuses a foreground change to a process that did not send the last input (the foreground lock) | With Genshin in the foreground, the native driver could not activate the ZZZ window: plain `SetForegroundWindow` and the attached-input-queue attempt were both refused (2026-10-29 02:36, reproduced from an elevated PowerShell), so every click of a second game through one runner failed | `focusInputWindow` retries after an ALT tap through SendInput. An ALT written by Interception arrives as device input and did not lift the lock (2026-11-06 01:49: ZZZ stayed behind this app's window a minute after the owner's UAC click, while a SendInput ALT from the same elevated runner focused it); the tap reaches the window in front, never the target |
| After a stop the tasker reports Running for a moment longer than the job | The next entry's `SetRecorder` was refused with "a task is running" right after a timed-out entry (2026-10-29 03:21) | `runTask` waits up to five seconds for Running to clear after the job ends |

### 8.9 Verification status

Windows input changed to Interception on 2026-11-01. `run` and `cook` now use
one driver for keyboard, mouse buttons, relative and absolute movement, drags
and wheel input; Android keeps Maa's ADB controller. `--controller` and the
SendInput/PostMessage alternatives are removed (SendInput remains only for the
foreground-unlock ALT tap). Input devices are discovered
by hardware ID without interception filters or synthetic probe events; the
first keyboard and mouse remain bound until close. Pending presses, including
uncertain writes, are released on the same handles; failed releases remain
retryable, and whoever owns a connection closes it when it ends. Protocol and
release lifecycle tests run without Windows; Windows builds are cross-compiled.
Installation, focus acquisition and input delivery were checked live on
2026-11-02, with Aion 2 as the only game ([verification.md](verification.md)).
The live results below describe earlier input implementations, not Interception.
Setup, Windows' driver policies and the remaining checks are in
[windows-input.md](windows-input.md).

The existing startup dependency manager also manages the Windows driver:
`deps.Interception` downloads the official pinned archive with the shared
resumable downloader, verifies archive and installer hashes, and invokes the
shared Win32 UAC launcher. `Status.RestartRequired` keeps the gate closed while
Manager skips reinstallation and continues other dependencies. A kernel boot
timestamp receipt distinguishes awaiting restart from an unusable driver
after reboot; the latter is a manual device/system problem, never an install
loop. `runtime install`, `doctor` and Windows recipe preflight use that same
dependency. No driver or installer binary is bundled. Actual Windows setup
and reboot behavior remain unverified.

Verified on Windows 11 with MaaFramework v5.14.3 and its OCR models, offline, at $0:

- `TestMenuChainRunsThroughMaaTasker` — the selftest's menu chain 角色 → 圣遗物 → 圣遗物推荐 → 来源 → 传送 drawn with a system CJK font, read by Maa's OCR, driven by Maa's Tasker through `DriverController`: five taps, the resin purchase never visited, one ranked `AliceDecide` decision, the teleport authorized by `AliceRequire` and its frame saved.
- `TestMenuChainRefusesAnAmbiguousTeleport` — two 传送 buttons: `AliceRequire` refuses, `on_error` → `AliceResolve` → `Stop`, nothing teleports.
- `TestSpendingNodesVerifyTheExactChangeThroughMaa` — `AliceCompare` gates a purchase, `AliceSnapshot` records exact decimals, `AliceRequire` taps 购买, `AliceVerifyDelta` verifies −160; a receipt showing the wrong balance fails closed.
- `TestNavigateLegRunsInsideOneMaaAction` — one `AliceNavigate` action drives the simulator's 3D patrol from OCR coordinates: three waypoints, the obstacle detected as stuck and jumped, arrival sub-tasks, 14 steps.
- `TestMinimapLegRunsOnMaaFeatureMatch` (2026-10-31) — the same patrol with no coordinates on screen: a north-up minimap of a synthetic 900×600 `world_map` at 1/1.5 scale with a rotating pointer; every fix is Maa's FeatureMatch of the masked minimap through `OverrideImage` and `RunRecognitionDirect`, converted into a y-up `map_frame`, and the facing is `AliceHeading` on the pointer (130° read as 132° on the first frame). Three waypoints, the obstacle jumped, 15 steps in 6.8 s, about 50 ms per observation. Not yet run against a game.
- `TestAgentLoopRepairsAWrongSignatureThroughMaa` — the whole outer loop: a wrong screen signature fails, is classified `attachment`, a scripted repair is applied, and the rerun resumes from the page the game was left on and passes.
- CGO-free unit tests of every node type, the leg core against the simulator, the recipe format, the resolver chain, the loop's caps and the evidence layout.
- `go test -race ./...` with cgo enabled runs the same Maa Tasker tests under the race detector with no races reported.

Verified live on 2026-10-27 against Zenless Zone Zero (CN PC client, elevated, 1280×720 client) through the console adapter (`--controller-url`) and one `serve --keep-connected` console, after a single UAC approval, with no model configured; the console adapter was removed on 2026-10-28, and these runs have not been repeated on the current Interception path:

- Maa's Tasker captures through `DriverController` over the console adapter and the retained elevated helper, 326–354 ms per screencap.
- `examples/zzz_daily` entry `Handbook`: title → login event → monthly-card claim → city → F2 → handbook, every input an `AliceRequire` on a fresh frame (`DirectHit` readings serve fixed points: Maa returns the ROI as the box).
- Entry `Coffee`: `AliceSnapshot` battery 240 → 前往 → F on the barista → 汀曼特调 → 获得 confirmed → `AliceVerifyDelta` battery 320, delta exactly 80 ([zzz_daily.md](zzz_daily.md)).
- The whole daily, 08:18–10:24 JST on the same console: entries `Video` (promoter, 推荐上架, 开始营业 gated on three ColorMatch theme tabs), `Lottery` (one free snack box), `Coffee` (320 → 400 verified), `Rewards` (four claimed checks by ColorMatch) and `Combat` (four runs of the 丁尼 template; 300 → 200, 200 → 100, 101 → 1 verified by `AliceVerifyDelta`, the battery/cost ratio read by two crops that must agree through `AliceCompare`; finished on an observed 1). Reruns skipped every stage on observed evidence; completed cards are found by wheel `Scroll`.
- `AliceScreen` classified every judged frame as the expected screen or `unknown` (loading, an unrecognized greeting); no frame was misclassified or ambiguous.

Verified live on 2026-10-28 02:30–05:00 JST against Genshin Impact (CN PC client) through `run --native` `--entry` sequences started from an elevated process (no helper, no permission prompt), with no model configured: `examples/genshin_daily`'s heal, domain, IV fight (one observed macro with verified switches, an `aim` step and `watch` items, repeated through the fight), reward search and claims, Mondstadt teleport, bench walk, craft and commission entries; see [genshin_daily.md](genshin_daily.md).

Verified offline on 2026-10-28 (phase 2a) with the runtime installed: `Session.Probe` and `Session.Block` on the simulator (`TestProbeJudgesAFrameWithoutInput`), and `RunPlan`'s start check, `skip_when`, a repeat to its cap and an optional failure (`TestRunPlanSkipsRepeatsAndContinues`, `TestRunPlanStopsOnAnotherStartScreen`); `run GAME RECIPE` attached to a non-game window through the native controller, classified it `unknown` and stopped at the start-screen blocker with `run.json` written ([verification.md](verification.md)).

The native tests skip without the runtime, so CI (no Maa) does not execute them. *Unverified:* `run GAME RECIPE` against a game (starting one, the elevated start followed by the helper's prompt, the start-screen check on a real client, the Genshin manifest's `Cr.NoCraft` and `Rs.Spent` conditions, the whole daily as one run); macOS and Linux runtime loading; Maa's own Win32 and ADB controllers on a real window or device; `--native` through the elevated helper since frames cross its pipe raw; the model fallback (`AliceDecide`'s ranking, the model-backed resolver, escalation and computer use) against a game and a paid endpoint — the Jev and Clef wire formats are built from their documentation, and Jev's image form from third-party documentation only, with no account to test against — and `AliceAbsent` and the rescans on a live frame; `--queue`; an observed macro through a Maa controller's own key events; OCR latency under load; reflex latency under Maa's `rate_limit`.

---

## 9. Direction (2026-10-28)

The owner decided the following on 2026-10-28. They replace the earlier migration plan (whose steps M1–M5 built the pipeline path and ported the ZZZ and Genshin dailies; its last step, M6, is phase 1 below) and frame every later phase.

### D1. "Recipe" is the pipeline recipe; the YAML engine is deleted

- The Maa pipeline format (`pkg/recipe`, `recipe.json`, `run`) is the recipe. The YAML recipe engine — the tick loop, the YAML schema package, the blackboard, the actuator runner, the hand-rolled Maa FFI (except the installer, now in `pkg/maaext`), the legacy matchers the pipeline path does not use, the recipe-specific planner target, the `compile` and `run RECIPE_YAML` commands, the `.alice.yaml` examples and the console's recipe panels — is deleted, not kept beside the new path. Nothing is "legacy" after phase 1.
- `pkg/recipe` holds `recipe.Recipe`, `recipe.Load`, `recipe.Validate` and the pipeline generator. The condition grammar `pkg/node` needs moved to `pkg/cond` (§4); the navigation and control value types to `pkg/nav` (§5). A recipe directory is `recipe.json` + generated `pipeline/<name>.json` + `image/` + attachments.
- CLI: `recipe check DIR`, `recipe generate DIR`, `recipe pack/install/list/remove` (phase 2a), and `run` (D2).
- Kept and reused: `pkg/transport`, `pkg/jsonschema`, `pkg/clarify`, `pkg/spend`, `pkg/config`, `pkg/evidence`, `pkg/resolver`, `pkg/agent`, `pkg/node`, `pkg/maaext`, `pkg/nav`, `pkg/decider`, the drivers (`win32` with the elevated helper, `adb`, `sim`), `pkg/bettergi`, `pkg/sandbox`, and the target-independent compile infrastructure in `pkg/planner` (request envelope, assumptions, question rounds, validation repair, web search) for phase 2's harness.

### D2. Running a recipe takes two arguments and has a GUI launcher

- `aliceloop run GAME RECIPE` is the whole command: `GAME` the path of the game's executable (`-` reuses the path remembered per `game.id`), `RECIPE` a recipe directory, an installed name or a zip. Everything else comes from the recipe's manifest. Development flags: `--entry NAME[:T]`, `--adb SERIAL`, `--stop-on-blocker` (default on), `--launch-timeout`, `--evidence-root`, `--timeout`. Built in phase 2a (§8.7).
- `recipe.json` carries two manifest blocks, validated by `recipe.Validate` (§8.3): `game` (`id`, `title`, `window_title`, `process_name`, `language`, `platform`, `start_screen`, `elevated`) and the ordered `entries` (`name`, `description`, `timeout`, `optional`, and since phase 2a `skip_when` and `repeat`) that `run` executes; an optional entry that fails does not stop the sequence. Phase 2a added `game.other_start_screens`. Both example recipes carry them.
- `aliceloop` with no arguments is `aliceloop serve` (phase 2a): the web console is the GUI launcher, with Run, Library and Cook (then Build) pages (phase 3) and a Settings page for the model endpoint (2026-10-30). Since 2026-10-30 it is `aliceloop desktop`: the same console in a native MyGo window, so starting the GUI needs no terminal (§2.4).

### D3. Recipe construction becomes an agent harness

`aliceloop cook` (`pkg/harness`) is a tool-use loop over the owner's OpenAI-compatible endpoint that cooks a recipe until it is verified live, under spend, time and call caps, with tools such as `ask_user`, `ask_exe_dir`, `launch_game`, `screenshot`, `ocr`, `template_match`, `recipe_patch`, `recipe_check` and `run_entry`. It replaces `compile`. As built (phase 2b, [harness.md](harness.md)) it does not call `planner.Compile[T]`, whose single structured reply cannot see tool results; it reuses `pkg/jsonschema` (strict tool arguments), `pkg/clarify`, `pkg/transport` and the spend guard.

Revised on 2026-10-30: the command is `aliceloop cook` (it was `build`); `RECIPE_DIR` defaults to the current directory (a directory with `recipe.json` is continued, an empty or new one receives a new recipe, any other is refused); the task is optional, and with none on a terminal `cook` runs an interactive flow in the spirit of Claude Code's prompt, where files are pasted or dragged in; files given to a cook are typed by what they are (`--attach` without a terminal), and an attached recipe is the base a new recipe is derived from: copied and renamed, the model told what to change, the done criteria unchanged (nothing of the base's verification carries over; untouched nodes are re-confirmed, not re-measured). The console's Cook page got the same flow the same day: prompt first, attachments dropped, pasted or picked (a browser's files uploaded to a staging area and typed there with `harness.Attach`; the desktop window's drops attached by their real paths), the game, the caps and cost, then the cook; 继续 replaces the resume checkbox and 派生 on the Library derives from a recipe by name.

### D4. Standing rules

Where the code carries these out is [contract S](contract.md#s1).

- No model improvisation at run time. Revised on 2026-10-30: a run may call a model to choose among the recipe's own nodes — `AliceDecide`'s candidates, the manifest's `recoveries` on a blocker — or to decline; and, revised again the same day, once those recoveries did not clear a blocker, the configured LLM may operate the screen with ordinary computer-use inputs (click, drag, key, typed text, wheel, zoom), one step per call, at most 32 steps per blocker within the shared run caps, with completion confirmed on a fresh full-screen model turn. It never writes a recipe node. Everything runs under the per-run caps `run_budget_usd` and `run_model_calls` (the `$0` rule of 2026-10-28 was meant against the $20 spent on an open-ended run on 2026-10-25; the caps keep that guarantee). Spend caps are mandatory for every model use.
- The core build is CGO-free; tests pass with no Maa libraries, no device and no API key; native tests skip without the runtime.
- No open-loop replay of recorded input, no engine change per game; per-game knowledge lives in recipe data.
- The owner confirms every paid run and every push to `main`.

### Phases

| Phase | Work | State |
| --- | --- | --- |
| 1 | Delete the YAML engine (D1), rename the pipeline format to recipe, add the `game` and `entries` manifests (D2), offline `selftest`, docs | done on 2026-10-28 |
| 2a | `run GAME RECIPE` with game launch from the manifest, `skip_when`/`repeat` entry conditions, `recipe pack/install/list/remove`, `aliceloop` alone runs `serve` | built on 2026-10-28, offline-verified; not run against a game |
| 2b | The `build` harness (D3): `build` and `build --dry-run` (verified at $0 against the simulator through Maa) | built on 2026-10-28; no paid run yet |
| 2c | `build` becomes `cook` (D3, revised 2026-10-30): optional `RECIPE_DIR` and task, the interactive terminal flow, typed attachments (`--attach`, paste and drag), derivation from a base recipe, sessions under `~/.aliceloop/cooks`, the console's Cook page and API; then the Cook page as the whole flow with drag and drop, uploads, 继续 and 派生 | built on 2026-10-30; the terminal flow and the dry run verified at $0 (offline, through Maa and on piped keys); the page driven in a browser with scripted drops and pastes through a $0 dry run to `verified` and an install; no paid run, no derived cook on a real model, no physical drag into the desktop window |
| 3 | The console rewrite: Run, Library and Build (now Cook) pages behind `aliceloop` alone, over `pkg/runrecipe` and the harness's observer, upload and `Inspect` | built on 2026-10-29; driven in a browser against the simulator (a run and the dry-run build); no game, no paid build |

Gaps after phase 2a:

- Snapshots live in memory only (§8.8): a sequence split across processes cannot verify a delta begun in another; one `run` is one process, so its entries share them.
- The Genshin daily has no entry for the client's login door (it classifies as `unknown`), so a run that starts the game stops at the start check until someone clicks through it (or pauses with `--stop-on-blocker=false`); a rerun after the resin is spent stops at `DomainDoor`'s entrance before `Commission` ([genshin_daily.md](genshin_daily.md)).
- `--queue`, the ZZZ recipe on the current `run` path, and every part of `run GAME RECIPE` that touches a game have not run live.
