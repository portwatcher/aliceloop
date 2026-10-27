# AliceLoop (`portwatcher/aliceloop`) — Architecture & Implementation Design

> **Slogan:** General low latency complex task actor framework based on llm  
> **Domain:** `aliceloop.com`  
> **Repository:** `github.com/portwatcher/aliceloop`

---

## 1. Objective

AliceLoop is an agent layer on top of [MaaFramework](https://github.com/MaaXYZ/MaaFramework) (owner decision, 2026-10-26). Maa's Tasker runs each game's pipeline — recognize, act, follow `next`, run `[JumpBack]` handlers and `on_error` — and AliceLoop supplies what Maa lacks:

- **Custom nodes** for the three things that distinguish AliceLoop from a hand-written Maa project: closed-loop open-world navigation, irreversible-spending safety, and bounded model integration; plus screen classification and blocker resolution (§8.4, §8.6).
- **Custom controllers** for targets Maa does not drive itself: the deterministic simulator, the permission-scoped elevated Windows helper, the retained console (§8.2).
- **The outer loop** that compiles a natural-language task book and its per-game attachments into a bundle, runs it, reads the run's evidence, classifies a failure, repairs data and reruns within hard caps on dollars, wall time and attempts (§8.7).

Rules that follow from the decision:

1. **Per-game data is allowed where a game needs it**: world map images and features, coordinate routes with move modes and arrival actions (BetterGI-style), a screen catalog of named screens with signatures, templates, ROIs and key bindings. **Recorded input is never allowed**: no tapes, no replay of recorded keystrokes, and no use of Maa's record/replay controllers.
2. **No engine change per game.** Once the binary ships, every per-game need is bundle data and data repair is the mechanism. A need data cannot express is an *engine gap*: the outer loop stops and reports it instead of patching the engine.
3. **The YAML recipe is retired as the runtime format.** The compile target is a bundle (§8.3): a Maa pipeline plus AliceLoop node parameters plus an attachment manifest. The task book stays the source. The legacy recipe engine described in §4–§7 still runs `.alice.yaml` files until it is removed (§9).
4. **`needs_user` is not part of the pipeline path.** Runtime blockers go through an ordered resolver chain (§8.6).
5. **Daily runs cost $0 in model calls once the data exists.** A ranked decision is an optional custom recognition that calls a decider only when two or more candidates are eligible; compile and repair are the planned model uses.
6. **No asynchronous decider.** Custom actions are short or are closed loops of their own; the loop between them is Maa's.

**Status (2026-10-26).** The pipeline path is implemented on branch `claude/maa-extension-arch-449388` and verified against the simulator through MaaFramework v5.14.3 on Windows 11 (§8.9). Not yet done: compile emitting bundles (a separate structured-compile change), model-backed failure classification and repair, live game runs on the pipeline path, and removal of the legacy engine (§9).

---

## 2. Core Technical Constraints

1. **Language & Build:** Go **1.25+** with **`CGO_ENABLED=0`**. Must compile cleanly on `darwin/arm64`, `darwin/amd64`, `windows/amd64`, and `linux/amd64` without a C/C++ toolchain. Go 1.25 is the minimum of the official Maa Go binding (§8.2); `go.mod` declares `go 1.25.0` and CI installs Go 1.25.x.
2. **Dynamic Library Loading:**
   - MaaFramework is loaded at runtime through the official binding `github.com/MaaXYZ/maa-framework-go/v4`, which uses `purego` on every platform, so the binary builds and runs when the shared libraries are absent. AliceLoop registers no custom component before the library has loaded (`maaext.Runtime.Load`).
   - `aliceloop runtime install` downloads the official `MaaXYZ/MaaFramework` release archive for the current OS/Arch into `~/.aliceloop/runtime/` (unchanged).
   - The legacy driver's hand-rolled loader (`pkg/bridge/maa/loader_*.go`, `api.go`) still serves the legacy engine and is removed with it (§9).
3. **Zero-Dependency Native Fallback Drivers:**
   - AliceLoop keeps its own drivers. In the pipeline path they sit behind a Maa custom controller (`maaext.DriverController`); Maa's own ADB and Win32 controllers are preferred where they work:
     - **`adb` native driver:** Uses the `adb` CLI / socket protocol (`exec-out screencap -p`, `shell input tap/swipe/keyevent/text`) so Android USB and LAN ADB targets work out-of-the-box on macOS and Windows.
     - **`win32` native driver:** Uses pure-Go Windows API calls (`user32.dll`, `gdi32.dll` via `syscall.NewLazyDLL` behind `//go:build windows`, with clean no-op stubs on `!windows`) for `FindWindowW`, `GetWindowRect`, `PrintWindow`/`BitBlt` screen capture, `SendInput`, and `PostMessageW`, including the elevated helper for higher-privilege targets.
     - **`sim` driver:** Deterministic in-memory worlds used by `aliceloop selftest` and by the pipeline tests. `sim.Menu` can draw its labels with a real font face so Maa's OCR can read them.
4. **Embedded Web UI (`//go:embed`):**
   - Bundle a clean, single-page real-time dashboard inside the binary using Go's `embed` package. Serving `aliceloop serve` or `aliceloop run --ui` opens `http://127.0.0.1:7788` displaying live screen frames, Blackboard telemetry, choice probability bars, and Actor logs over WebSocket. The console shows legacy recipe runs only; pipeline runs write their evidence to disk (§8.7).

---

## 3. Repository Directory Structure

Packages marked *legacy* belong to the recipe engine and are scheduled for removal or reduction in §9.

~~~text
portwatcher/aliceloop/
├── cmd/
│   └── aliceloop/
│       ├── main.go                  # CLI entrypoint (run, compile, serve, doctor, runtime, selftest, bundle)
│       └── bundle.go                # bundle check / bundle run through Maa's Tasker
├── pkg/
│   ├── maaext/                      # AliceLoop as a Maa extension (official Go binding)
│   │   ├── runtime.go               # Runtime.Load: maa.Init from the installed release; log directory
│   │   ├── controller.go            # DriverController: an AliceLoop driver as a Maa custom controller
│   │   ├── session.go               # resource + controller + tasker; Run; Maa node events to evidence
│   │   ├── components.go            # registers the custom nodes; frame observer
│   │   ├── recognitions.go          # AliceScreen, AliceCompare, AliceDecide
│   │   ├── actions.go               # AliceRequire, AliceSnapshot, AliceVerifyDelta, AliceResolve
│   │   ├── navigate.go              # AliceNavigate: the leg's controller I/O inside one action
│   │   └── runner.go                # agent.Runner over a Session
│   ├── node/                        # node types: parameters, validation, logic; no binding import
│   ├── bundle/                      # compile target: aliceloop.json → Maa pipeline v2 JSON; attachments
│   ├── resolver/                    # blocker resolver chain; default pause-and-notify
│   ├── agent/                       # outer loop: compile → run → classify → repair, with caps
│   ├── evidence/                    # run identity and the per-run evidence directory
│   ├── config/
│   │   └── config.go                # Global config (~/.aliceloop/config.yaml & env vars)
│   ├── recipe/                      # legacy: .alice.yaml schema; condition/compare/snapshot semantics reused by pkg/node
│   ├── actor/                       # typed EventBus & supervisor
│   ├── blackboard/                  # legacy: WorldState blackboard
│   ├── nav/                         # Localizer / TargetSource / Steering / tracker, reused by AliceNavigate; minimap.go prototype localizer (FeatureMatch)
│   ├── bridge/
│   │   ├── driver.go                # Unified TargetDriver & OCRRecognizer interfaces
│   │   ├── maa/                     # installer.go (runtime install); feature_match.go (FeatureMatch via MaaResourceOverrideImage); legacy hand-rolled FFI driver
│   │   ├── adb/  win32/  sim/       # native drivers and the simulator
│   │   ├── console/                 # legacy: retained-console adapter
│   │   └── ocr/                     # legacy: home-grown template, color and UI-geometry matchers
│   ├── clarify/                     # planner question/answer types and hand-off
│   ├── decider/                     # Decider interface and providers; used by AliceDecide
│   ├── planner/                     # LLM compiler (legacy recipe output) and legacy recovery
│   ├── spend/                       # persistent dollar ledger and pre-request reservations
│   ├── loop/                        # legacy: recipe tick engine, selftest scenarios
│   └── actuator/                    # legacy: macro runner and humanizer
├── internal/webui/                  # embedded console
├── examples/                        # legacy .alice.yaml recipes and task books
└── docs/
~~~

---

## 4. Legacy Recipe Specification (`.alice.yaml`)

> Legacy runtime format, retired as the compile target on 2026-10-26 (§1). `aliceloop run` still executes these recipes through the legacy engine until §9 M6.

AliceLoop tasks are defined declaratively in `.alice.yaml`. A user can write this file manually or generate it from natural language using `aliceloop compile`. An optional `plan` section lists the macro tasks (each referencing stage IDs or ordered task IDs) that the engine tracks and the console displays; see [planner questions and the tracker](clarifier.md).

~~~yaml
version: "1.0"
name: "aion2_verteron_chest_and_ore_patrol"
description: "Patrol Verteron candidate coordinates, monitor flight gauge, gather ores and open Hidden Cubes."

target:
  # driver: "auto" | "maa_adb" | "maa_win32" | "adb" | "win32" | "sim"
  driver: "auto"
  platform: "windows"                # "android" | "windows"
  adb_serial: "127.0.0.1:5555"       # Used when platform == "android" (USB serial or LAN IP:Port)
  window_title: "AION2"              # Used when platform == "windows"
  screen_width: 1920
  screen_height: 1080

perception:
  tick_interval_ms: 250
  # Regions of Interest (ROIs) in normalized [x, y, w, h] (0.0 to 1.0) or pixel coordinates
  rois:
    minimap_coords:
      rect: [0.85, 0.02, 0.14, 0.05]
      type: "ocr_coords"             # Parses (X, Y, Z) or (X, Y) numbers
    center_prompt:
      rect: [0.40, 0.45, 0.25, 0.15]
      type: "ocr_text"               # Detects "[F] Open", "[F] Gather", etc.
    flight_gauge:
      rect: [0.42, 0.88, 0.16, 0.04]
      type: "ocr_number"             # Reads remaining flight percentage

knowledge:
  game_rules: |
    1. If center_prompt contains "Open" or "Gather" or "[F]", immediately choose `interact_f` with highest priority.
    2. If `is_stuck` is true, choose `unstuck_jump_fly` to clear terrain obstacles.
    3. If `flight_gauge` drops below 30, choose `use_flight_potion`.
    4. When `distance_to_waypoint` > 4.0 meters:
       - If `angle_error_deg` > 20, choose `turn_right`.
       - If `angle_error_deg` < -20, choose `turn_left`.
       - Otherwise choose `move_forward_probe`.
    5. When `distance_to_waypoint` <= 4.0 meters and no interaction prompt is visible, choose `spiral_search_f`.

navigation:
  arrival_radius: 4.0
  stuck_threshold_dist: 0.6
  stuck_ticks: 4
  waypoints:
    - { id: "cube_altamia_01", x: 1240.0, y: 850.0, z: 110.0, tag: "hidden_cube" }
    - { id: "cube_altamia_02", x: 1285.5, y: 890.0, z: 125.0, tag: "hidden_cube" }
    - { id: "ore_mithril_01",  x: 1310.0, y: 920.0, z: 105.0, tag: "ore" }

choices:
  - id: "interact_f"
    description: "Press F immediately to gather material or open Hidden Cube and mark waypoint visited"
    mark_waypoint_visited: true
    steps:
      - { action: "key_tap", key: "F", repeat: 2, interval_ms: 120 }
      - { action: "wait", duration_ms: 2500 }

  - id: "move_forward_probe"
    description: "Move forward along current camera heading for 400ms to advance and sample differential heading"
    steps:
      - { action: "key_hold", key: "W", duration_ms: 400 }

  - id: "turn_left"
    description: "Rotate camera left toward the target waypoint"
    steps:
      - { action: "mouse_move_rel", dx: -180, dy: 0, duration_ms: 180 }
      - { action: "key_hold", key: "W", duration_ms: 300 }

  - id: "turn_right"
    description: "Rotate camera right toward the target waypoint"
    steps:
      - { action: "mouse_move_rel", dx: 180, dy: 0, duration_ms: 180 }
      - { action: "key_hold", key: "W", duration_ms: 300 }

  - id: "unstuck_jump_fly"
    description: "Jump and glide upward + strafe to escape obstacle or cliff ledge"
    steps:
      - { action: "key_tap", key: "SPACE", repeat: 2, interval_ms: 150 }
      - { action: "key_hold", key: "D", duration_ms: 500 }
      - { action: "key_hold", key: "W", duration_ms: 400 }

  - id: "spiral_search_f"
    description: "Perform localized micro-step search while tapping F near candidate spot"
    mark_waypoint_visited: true
    steps:
      - { action: "key_hold", key: "W", duration_ms: 200 }
      - { action: "key_tap", key: "F", repeat: 2, interval_ms: 100 }
      - { action: "mouse_move_rel", dx: 240, dy: 0, duration_ms: 150 }
      - { action: "key_hold", key: "D", duration_ms: 200 }
      - { action: "key_tap", key: "F", repeat: 2, interval_ms: 100 }

  - id: "use_flight_potion"
    description: "Press hotkey 5 to consume Super Flight Potion when flight gauge is low"
    steps:
      - { action: "key_tap", key: "5", repeat: 1, interval_ms: 100 }
~~~

The movement choices of this sample (`move_forward_probe`, `turn_left`, `turn_right`, `unstuck_jump_fly`) replace the ground steering model's synthesized macros (§5.1). Steering selects them locally while a waypoint is out of reach; the decider ranks the unguarded choices only on arrival. Without them the engine synthesizes proportional turns and probes from `navigation.controls`. [examples/aion2_gathering.alice.yaml](../examples/aion2_gathering.alice.yaml) guards the interaction and the potion so they preempt steering.

---

## 5. Legacy Engine: Component Specifications & Algorithms

> §5 describes the legacy recipe tick engine (`pkg/loop`) that `aliceloop run` uses for `.alice.yaml` files. On the pipeline path, Maa's Tasker replaces the tick loop and §8.4–§8.5 give the equivalents; `pkg/nav`'s localizers, tracker and steering (§5.1) and the condition, compare and snapshot semantics (§5.2, §5.8) are reused there unchanged.

### 5.1 Localization & Navigation (`pkg/nav`, `pkg/loop/navigation.go`)

The engine runs one navigation loop. A recipe declares which implementation of four interfaces a game uses; the per-game data is templates, ROIs, and key bindings, never a recorded route:

| Interface | Question | Implementations | Per-game data |
| --- | --- | --- | --- |
| Localizer | Where am I, which way do I face? | `hud_coords` (coordinates printed on the HUD); `map_marker` (the player marker on the game's full map); optionally `navigation.heading_roi`, a north-up minimap arrow read on every frame; `none` | the coordinate ROI; the map's open/close macro, its observed completion, the player template, an optional view-cone color |
| Target source | Where is the goal? | `waypoints` (the recipe's list); `map_poi` (an icon template or a map label found on the same map frame); `hud_marker` (a tracked marker on the live screen plus an OCR distance readout); the interaction prompt when near, as the stage's `until` | waypoint coordinates; a POI template or label; a marker template or color and a distance ROI |
| Steering model | Which input closes the error? | `ground` (forward key and relative mouse yaw, jump when blocked); `free_6dof` (mouse pitch and yaw, roll keys, thrust) | key bindings (`navigation.controls`), initial gains |
| Progress signal | Is the distance shrinking? | displacement between fixes; the distance readout; the `motion` ROI | thresholds |

A **leg** is the recipe-level waypoint route, or a stage with `navigate: {target, poi, text, arrival_radius, stuck_threshold}`. Each tick of a leg the loop localizes, locates the target, updates the progress signal, and stores a navigation view on the blackboard: distance, signed angle error, heading, stuck flag, and a `navigation` summary (localizer, target, steering, units, arrival, calibrated yaw gain). When no reflex or guarded choice matches, the steering model chooses the next command **locally**, like a reflex: walking never waits for a decision request, so a cloud decider is only consulted for real choices. Arrival is the stage's `until` (usually the interaction prompt) or, for a leg without `until`, the distance falling under the arrival radius in the target's units (world units, map pixels, readout units). On arrival without the cue, `ground` looks around (`spiral_search_nav`, or the recipe's `spiral_search_*`).

The game's own aids come first: teleporting is a UI leg (§5.5), a tracked quest or navigation marker is a `hud_marker` target, an autopilot is a choice. Differential probing covers only the last stretch nothing tracks.

#### hud_coords: differential coordinate probing

Because 3D games move the character relative to the **camera's current heading** when `W` is pressed, static coordinates `(X, Y, Z)` from a single frame cannot tell the agent which way the camera is facing. AliceLoop solves this universally without reading game memory using **Differential Coordinate Probing** (`tracker.go`), shared by every localizer that does not see the heading directly:

1. **Coordinate Extraction (`coords.go`):**
   - Extract floating-point/integer tuples `(X, Y, Z)` or `(X, Y)` from raw OCR strings using regex `[-+]?\d+(?:\.\d+)?`.
   - Filter out single-frame OCR glitches: if `||P_now - P_prev|| > max_plausible_speed * dt`, mark reading as noisy and retain previous valid position for 1 tick.
2. **Differential Heading Vector (`tracker.go`):**
   - Given previous position $P_{t-1} = (x_{t-1}, y_{t-1})$ and current position $P_t = (x_t, y_t)$ after a forward movement action:
     $$\vec{v}_{\text{move}} = (x_t - x_{t-1}, \; y_t - y_{t-1})$$
   - If $\Vert{}\vec{v}_{\text{move}}\Vert{} \ge 0.15$, update the estimated camera heading angle:
     $$\theta_{\text{heading}} = \text{atan2}(\Delta y, \Delta x)$$
   - Given active nearest unvisited waypoint $W = (x_w, y_w, z_w)$, compute target vector:
     $$\vec{v}_{\text{target}} = (x_w - x_t, \; y_w - y_t)$$
     $$\theta_{\text{target}} = \text{atan2}(y_w - y_t, \; x_w - x_t)$$
   - Compute signed angular error $\Delta \theta \in [-180^\circ, +180^\circ]$:
     $$\Delta \theta = \text{normalize\_deg}\left((\theta_{\text{target}} - \theta_{\text{heading}}) \times \frac{180}{\pi}\right)$$
     where positive means turn left/counter-clockwise or right depending on coordinate chirality (auto-calibrated if error increases after a turn).
3. **Auto-Chirality Calibration:**
   - Different games use either $+Y = \text{North}$ or $+Y = \text{South}$. Store a `chiralitySign` (`+1` or `-1`). If executing `turn_right` increases $\vert{}\Delta \theta\vert{}$ instead of decreasing it on the next probe, flip `chiralitySign` automatically.
4. **Stuck Detection:**
   - If the last command translated the actor (`move_forward_probe`, `turn_left`, `turn_right`, `thrust_forward`) and $\Vert{}\vec{v}_{\text{move}}\Vert{} < \text{stuck\_threshold\_dist}$ for `stuck_ticks` consecutive fixes, set `IsStuck = true`. Reset once displacement exceeds the threshold or after executing an `unstuck_*` action. The `motion` ROI is a second displacement signal (below).
5. **Turn Gain Calibration:**
   - Synthesized turns send $dx = \Delta\theta \cdot g$ mouse pixels, clamped to 150°. After each turn the measured heading change $\delta$ (in the commanded sense) updates $g \leftarrow \tfrac{1}{2} g + \tfrac{1}{2}\,\vert dx\vert / \vert\delta\vert$; a rotation the wrong way is left to chirality. Forward holds of known length also teach the walking speed, so an advance covers most of the remaining distance in one hold.
6. **Context Slicer (`BuildTacticalStateJSON`):**
   - Never send all 3,000+ waypoints to the Decider. Output a compact JSON object (under 300 tokens):

~~~json
{
  "tick": 42,
  "position": {"x": 1240.2, "y": 842.0, "z": 110.0},
  "active_waypoint": {"id": "cube_altamia_01", "x": 1240.0, "y": 850.0, "z": 110.0, "tag": "hidden_cube"},
  "remaining_waypoints": 3,
  "distance_to_waypoint": 8.0,
  "elevation_diff_z": 0.0,
  "heading_known": true,
  "angle_error_deg": 4.2,
  "is_stuck": false,
  "navigation": {"localizer": "hud_coords", "target": "waypoints", "steering": "ground", "target_id": "cube_altamia_01", "units": "world", "arrived": false, "bearing_known": true, "yaw_px_per_degree": 5.8, "fixes": 12},
  "roi_readings": {
    "center_prompt": "[F] Open Hidden Cube",
    "flight_gauge": "78"
  },
  "last_action": "move_forward_probe"
}
~~~

#### map_marker and map_poi: the game's own map

Games without a coordinate HUD, such as Genshin Impact, still have a full map. `navigation.map` declares how to use it:

~~~yaml
perception:
  rois:
    center_prompt: {rect: [0.40, 0.55, 0.20, 0.08], type: ocr_text}
    map_title:     {rect: [0.00, 0.00, 1.00, 0.08], type: ocr_text}
    map_player:    {rect: [0.00, 0.09, 1.00, 0.91], type: template, template: templates/map_player.png}
    bench_icon:    {rect: [0.00, 0.09, 1.00, 0.91], type: template, template: templates/map_alchemy.png}
navigation:
  localizer: map_marker
  arrival_radius: 12          # map pixels at the reset zoom
  stuck_threshold_dist: 3
  controls: {forward: W, jump: SPACE, yaw_px_per_degree: 4}
  map:
    open: [{action: key_tap, key: M}, {action: wheel, dy: 10}, {action: wheel, dy: -2}]
    opened: {roi: map_title, contains: "蒙德"}
    close: [{action: key_tap, key: ESC}]
    player: map_player
    cone: {color: "#5ac8ff", tolerance: 0.05, radius: 26}
stages:
  - id: to_bench
    navigate: {target: map_poi, poi: bench_icon}
    until: {roi: center_prompt, contains: "合成"}
~~~

- **Opening and closing** are declared macros with observed completion: the open steps run (zoom reset included), the loop polls fresh frames until `opened` matches, recognizes the player and the leg's POI on that one frame, runs the close steps, and waits until `closed` matches (by default, until `opened` no longer does). Interrupt checks are suspended while the map hides the world. A map that does not open or close within `timeout_ms` (default 5000), or a frame without the marker or the POI, is a problem for escalation (§5.6).
- **Positions are map pixels relative to the POI.** The player's pixel minus the POI's pixel, both measured on the same frame, so the map's pan between openings cancels out; the zoom must be reset by the open macro. The fix is refreshed only after a command moved the actor.
- **Search cost**: opaque templates run coarse-to-fine above a fixed comparison budget: a shrunken pass ranks candidate positions and orientations, and the strongest few are rescored at full resolution with neighboring orientations. Masked templates instead scan all full-resolution positions and visible pixels. A coarse result supplies only an initial score; exact integral RGB bounds over disjoint visible rectangles reject candidates that cannot beat it, without losing matches to transparent-background averaging. Perception supplies the acceptance threshold so absent targets do not require ranking low-scoring candidates. Small searches stay exhaustive. Scans check cancellation between rows.
- **Template support**: single and rotated matchers share the alpha cutoff (at least 50% opacity); an entirely transparent asset is invalid. Binary masks are recommended: alpha describes known image support, not scene compositing. Opaque resizing retains Catmull-Rom interpolation; masked resizing uses bilinear interpolation and keeps only fully supported output pixels, preventing transparent edges from becoming dark comparison samples. Sparse support may vanish on downscale; that fails closed instead of fabricating a location.
- **Opt-in sampling**: `sampling: half_pixel` on a non-rotated template scans the complete ROI at all four X/Y phases in `{0, 0.5}`. Every original alpha-supported sample and the original threshold remain effective; bilinear neighbors must also fit within the ROI. All phases finish before common overlap suppression and candidate-limit validation. The option bounds scene support to 16M pixels, template canvas to 1M pixels, and combined raw candidates to 100,000; overflow, invalid input or cancellation returns no partial result. Omission preserves integer matching. Readings include phase and support; `TextBlock` boxes retain the integer floor of the sampled origin. Nominal single-best readings keep that existing meaning, not a uniqueness claim. They search at least two complete candidates internally; direct map anchors and `tap_match` reject ambiguity rather than trusting the best block. A private per-capture proof lets map recognition and anchor validation share the complete result, including zero/multiple matches. It binds owned frozen pixels, capture time, full ROI parameters and the effective scaled-template pixel digest, with copied result slices; it is never taken from OCR blocks, the Blackboard, a prior frame or an anchor. Loaded template assets remain immutable for the engine's existing size cache. A fractional direct anchor proves a direct location only: if the target later disappears, tracking stops before the integer occlusion geometry or deep-occlusion exception. A new direct frame may establish a new anchor; integer-phase anchors retain existing tracking. `target_occlusion` rejects a player ROI with non-integer sampling because its alpha geometry has no fractional-origin model.
- **Heading policy** is `navigation.map.heading: template` by default. A rotated player template (drawn pointing up) supplies a heading; a valid view cone overrides it (`ColorDirection`: the mean offset of cone-colored pixels between `inner` and `radius` pixels of the marker). The optional `heading_roi` remains a live minimap-arrow source. Without visual heading, the tracker uses displacement after a forward probe, with chirality correction. Set `heading: displacement` when a marker's angle is ambiguous: rotations still locate it, but their angles are ignored. This mode rejects `map.cone` and `navigation.heading_roi`, so only observed movement can establish heading. A stationary probe keeps heading unknown and counts toward stuck detection. Map pixels grow downward, so a right turn increases heading.
- **POIs** are an icon template (`poi: bench_icon`) or a map label read by an OCR ROI (`poi: map_labels, text: 冒险家协会`), where the exact label beats a longer one containing it. Template ROIs named by `map.player` and by `map_poi` legs are matched on map frames only, never on every tick.
- **Temporary target occlusion** is opt-in with `map.target_occlusion: {max_fixes: 3, max_age_ms: 30000}` (hard caps 8 and 60000). A uniquely matched POI and fresh player on one frozen capture establish a runtime anchor, discarded when the navigation leg changes. If a later fresh player covers at least 1% of the target's actual template support with its rotated alpha mask throughout the registration uncertainty, a translation can project the hidden POI from that direct anchor. When enough target pixels remain uncovered (at least 8 and 10% of support), their RGB score must still meet the original ROI threshold; removing or replacing a partially visible target is not occlusion. Distributed, distinctive nearby texture patches must agree; changed size/zoom, repetitive or weak texture and inconsistent correspondences fail closed. Inferred frames never replace the anchor, and fix/age limits require a new direct observation. The reading explicitly says `tracked`, with anchor capture/time, age, count, translation, support, score, residual and covered fraction. This mode requires a single non-rotated target template and positive declared world observations on every satisfiable `until` path, so registration cannot prove arrival or task success. It creates no persistent map asset, learned route or fixed location.

Coverage and visibility use different conservative support bounds. The original matching mask still proves real overlap. For visibility, the original player asset's nonzero alpha support is transformed at the same live size and observed angle, retaining every positive bilinear resampling contribution. This possible-support mask does not add a dilation radius, angle range, target-dependent trimming or registration search. It prevents partially supported transform edges from being treated as certainly visible target pixels. If the certain mask leaves enough target samples to require verification but the possible mask leaves fewer than 8 or 10%, tracking stops; uncertainty cannot invoke the deeply hidden exception. Readings distinguish `registered_certain_visible` from verified `visible` and record `visibility_support bilinear_possible`.

If the projected target's remaining pixels fail their threshold, local alignment may refine its position only inside the registration's 1–2 pixel uncertainty. A fixed quarter-pixel grid accounts for simultaneous occlusion and raster phase; every nonzero bilinear neighbor must be outside the possible player support before a sample is considered visible. Every candidate is scored on the same common visible target samples (excluding the union of all interpolation footprints), also has to pass the original threshold on its full remaining support, and must retain real alpha overlap. Distinct candidate objects fail closed; adjacent pixels of one occurrence may share a match. Evidence records the original and chosen boxes, offset, common score and fractional phase (`occluded_phase`); the direct anchor remains unchanged.

Insufficient alpha overlap does not justify occlusion. A separate full-support verification can account for raster phase by bilinearly sampling the current frame on a half-pixel grid, still limited to the existing 1–2 pixel registration uncertainty. It compares every original alpha-supported template sample for every candidate at the unchanged ROI threshold; it does not discard pixels or widen the search. Distinct candidate objects, missing support, out-of-ROI sampling and cancellation fail closed. This remains a tracked fix against the original anchor, with the same age/fix caps and world-evidence arrival requirement; `verification full_support_phase` and the fractional offset distinguish it from partial-visibility inference.

#### Selecting a detected map icon

Teleport selection is distinct from ground steering. A `template` ROI may set
`max_matches: 32` to retain distinct occurrences instead of only the best score.
The local matcher checks every position against the similarity threshold, stops
bad positions early, then suppresses boxes with intersection-over-union above
0.3. It checks cancellation between rows. The limit is 2–64; exceeding it or a
dense candidate field returns an error rather than hiding a possibly nearer
target. This mode does not support rotated templates.

~~~yaml
perception:
  rois:
    anchors: {rect: [0, 0, 1, 1], type: template, template: icons/anchor.png, threshold: 0.94, max_matches: 32}
    workshop: {rect: [0, 0, 1, 1], type: template, template: icons/workshop.png, threshold: 0.94}
choices:
  - id: select_anchor
    description: Select the map anchor nearest the workshop
    steps: [{action: tap_match, roi: anchors, nearest_to: workshop}]
~~~

`tap_match` captures a new frame immediately before its one click and recognizes
both ROIs on that frame. It selects the candidate nearest the anchor center,
regardless of candidate confidence once the threshold passes. The anchor must be
unique; template anchors are searched for a second occurrence even when their
ordinary ROI reading uses single-best matching. A `screen_text` anchor instead
requires `anchor_text` and one exact normalized label. No anchor, no target,
multiple anchors, or an ambiguous nearest distance prevents input. The relative
distance gap `(second - nearest) / second` must reach `distance_gap` (default
0.1); exact ties always fail. Without `nearest_to`, exactly one target is required.

The action taps the detected center in captured pixels without coordinate scaling
or jitter, emits its capture and selection as a `match_target` event, and accepts
no repeat or fixed coordinates. Ordinary choices open the map and observe their
completion; the map localizer's open/close macros remain input-only. Use the
existing `screen_text` UI leg for labels and menus, including a map's overlapping
icon chooser and teleport confirmation. Asset crops locate symbols; they do not
encode a route or menu layout.

#### Prototype: a minimap localizer

`nav.Minimap` (not in the recipe schema yet) localizes without opening the
map, the way BetterGI does. It crops the north-up minimap from every frame and
paints the outside of the circle and the player arrow pure green. It then runs
Maa `FeatureMatch` (SIFT, `green_mask`) with the minimap as the template,
against a block of a pre-baked world map around the previous fix. When the
block misses, it searches the whole map. The center of the result box is the
player's absolute map position. Maa caches templates by name for a resource's
lifetime and does not re-read a file it has already loaded. The bridge
therefore hands every per-frame template over through
`MaaResourceOverrideImage` under one fixed name, never through the bundle's
`image/` directory. On saved Genshin frames at the city map zoom, a fix took 76 ms with a
384 px block and 168 ms with a 512 px block. Across 52 frame pairs the median error was 1.6 map px.
The cost grows with the block's area, because Maa detects keypoints in the map
block on every call.

#### hud_marker: a tracked marker on screen

Games that draw the goal on the HUD declare `navigation.hud_marker: {marker: ROI, distance: ROI, fov_deg: 90}` and use `navigate: {target: hud_marker}`. The marker must be exactly one current box from a template, color, color_component or selected full-frame screen_text ROI; its offset from the screen center gives the camera-relative bearing and pitch of a pinhole camera, $\text{bearing} = \text{atan}\big((x - w/2)/f\big)$ and $\text{pitch} = \text{atan}\big((h/2 - y)/f\big)$ with $f = (w/2)/\tan(\text{fov}/2)$. A marker pinned to the screen edge, as games draw off-screen markers, gives a direction only and is excluded from gain calibration. The distance readout accepts thousands separators and converts kilometers to meters, so the progress signal stays continuous.

A `color_component` marker uses one current connected signal selected by declared HSV and area bounds; ambiguity stops observation. With no distance readout, a HUD leg requires an observed `until` condition and cannot complete from bearing alone. The default synthesized search for a missing marker only rotates the camera; user-provided search macros retain their explicit behavior. Progress comes from current bearing, pitch or distance changes, not component area or animation.

Text targets use the same source and steering with `navigation.hud_marker: {marker: screen, marker_text: Guide}`. The marker ROI must be active full-frame `screen_text` with `rect: [0, 0, 1, 1]`. A 1–64-Unicode-character `marker_text` selects exactly one complete current OCR block, case-sensitive after trimming surrounding whitespace; internal whitespace is retained, with no substring or fuzzy matching. The current frame must contain that block within its bounds. Missing, duplicate, clipped or invalid boxes stop navigation without recovery or a search input, and clear the previous bearing. An observed stage `until` is mandatory even with a distance readout; the label is a steering target, not evidence that interaction is possible. Center bearing/pitch or an actual distance readout can show progress; changes in label size cannot defeat the unchanged-observation limit. A valid arrival cue may complete the stage before locating the target, so a disappearing label after interaction does not prevent completion. Explicit screen hazards still run first. Validation requires positive world evidence on every arrival branch and rejects conditions that the target label alone could satisfy, even when combined with action history.

Each leg may override the global marker with `navigate: {target: hud_marker, poi: screen, text: Guide}`. `poi` selects its source, while `text` applies only to full-frame `screen_text`; omit text for a template or color marker. The override retains the camera FOV but clears the global distance readout, which belongs to another target; it therefore requires `until`. A complete stage override also works without global `navigation.hud_marker`. One effective-source resolver is used by validation, navigation and the arrival dependency check. A new leg clears the prior goal, speed, bearing and command while retaining camera gains. This permits a text target followed by a color target within one recipe without mixing their coordinates or distance evidence.

An independent arrival prompt can remain valid after a nearby marker splits or
leaves its useful detection scale. On the main tick only, ambiguity of the
current HUD navigation marker is retained until the same frame's explicit
safety and independent completion conditions have been evaluated. A marker
used by those conditions, numeric verification or repeat-entry/exit conditions
is not eligible for this deferral. If arrival is not established, the original
error and frame stop the run before navigation, decisions or input. Cancellation,
other perception errors and captures taken before an input remain strict; no
ambiguous marker is selected or treated as an absent-but-navigable signal.

#### Steering models

- **ground**: probe while the heading is unknown; turn when $\vert\Delta\theta\vert >$ `turn_tolerance_deg` (default 20) by a proportional mouse yaw followed by a probe walk, so the next fix measures the new heading; otherwise advance with a forward hold sized by the learned speed (capped by `walk_ms`); jump, strafe, and walk (`unstuck_jump`) when stuck; use the recipe's `ascend_*`/`fly_up` or `descend_*`/`fly_down` when the elevation difference exceeds the arrival radius. With a non-text HUD marker hidden, it yaws to find it; a missing text target stops.
- **free_6dof**: servo the HUD marker toward the screen center with mouse yaw and pitch (`invert_pitch` for inverted controls); when `roll_left`/`roll_right` are bound and the marker sits far off-axis, roll it onto the nearer vertical axis first and then pitch, the usual technique for craft that pitch faster than they yaw; thrust once the marker is within the tolerance; reverse and sidestep (`unstuck_reverse`) when the readout stops shrinking after thrusts; yaw to search when no marker is visible. Yaw, pitch, and roll gains recalibrate from the marker's movement after each command and learn an inverted axis.
- **Overrides.** Recipe choices without a guard named `move_forward_probe`, `turn_left`, `turn_right`, or prefixed `unstuck_`, `spiral_search_` replace the synthesized macro for that command, so calibrated per-game macros remain possible. Reflexes and guarded choices still come first: a prompt-guarded interaction or a stuck reflex preempts steering.
- **Near-target search.** When a map fix proves arrival but the stage's interaction cue is still absent, the ground loop makes a short turn and forward probe, then refreshes the map fix. Its observed displacement updates heading, speed and stuck detection; the actual yaw input participates in gain calibration. This searches around an already localized target, and does not supply a target for an unmarked scene. Custom search overrides retain unknown actuator metadata instead of inventing a forward-motion model.
- **Navigation no-change checks.** An active navigation leg measures accepted fresh position/heading changes, or HUD bearing/distance changes, instead of using incidental world text as movement evidence. Displacements below the configured stuck threshold accumulate against the last progress baseline; missing or noisy observations cannot erase that baseline. Changing action labels, capture counters or calibration metadata does not reset the stop count. Three unchanged executions therefore still stop when that limit is configured, while actual motion with static text does not.

#### Progress, motion, and stuck

A `motion` ROI scores the mean luminance change inside its rectangle between consecutive observations. Stillness after a choice marked `moves: true`, for `stuck_ticks` observations, sets `is_stuck`, exposed as a synthetic reading so reflexes can guard on it; it is combined with the navigation stuck flag. The same sample is taken between the steps of a moving macro, at most once per tick interval, so a blocked walk interrupts the hold rather than being noticed after it. Motion scores and the stuck flag are excluded from escalation's observation fingerprint.

### 5.2 Tactical Decider (`pkg/decider`)

Implement the `Decider` interface:

~~~go
type ScoredChoice struct {
    ChoiceID    string  `json:"choice_id"`
    Probability float64 `json:"probability"`
    Reason      string  `json:"reason,omitempty"`
}

type Decider interface {
    Name() string
    RankChoices(ctx context.Context, stateJSON string, knowledgeRules string, choices []recipe.Choice) ([]ScoredChoice, error)
}
~~~

Provide **four implementations**:
0. **`OpenAIDecisionsDecider` (`openai_decisions.go`):**
   - Explicit `decision_provider: openai_decisions` uses `POST /v1/decisions` with independent `decision_model: gpt-6-luna`. A typed choice question maps recipe IDs/descriptions to a validated probability distribution; refusals and incomplete/invalid distributions fail into the logged fallback.
   - Receives compact state, task rules, and optionally the current frame. Several matching ordinary guards can compete. Reflexes and observed completion remain local; failed guards cannot be selected. A selected guarded action is rechecked on a fresh frame. The cloud request is synchronous and bounded by `decision_timeout_ms`; this does not provide continuous reflex polling during the request.
   - A slow planner can independently use `model: gpt-6-astra`, `llm_api: responses`, and `reasoning_effort: low`. Compilation/recovery and fallback OCR use Responses without incompatible sampling/logprob parameters. See [configuration and verification](openai.md).
1. **`JevCloudDecider` (`jev_cloud.go`):**
   - Calls the Jev Decision API endpoint (configurable via `ALICELOOP_JEV_ENDPOINT` and `ALICELOOP_JEV_API_KEY`, defaulting to TypeSafe Jev compatible payload: `{"state": ..., "context": ..., "choices": [...]}`).
   - Parses returned probabilities and sorts choices in descending order of probability.
2. **`OpenAILogprobsDecider` (`openai_logprobs.go`):**
   - Works with OpenAI API, vLLM, SGLang, llama.cpp server, or Ollama (`/v1/chat/completions`).
   - Maps each candidate `Choice` to a single-character token key (`"A"`, `"B"`, `"C"`, ...).
   - Sends a compact system prompt + `stateJSON` asking the model to output ONLY the single letter of the best choice, with `max_tokens: 1`, `temperature: 0.0`, `logprobs: true`, `top_logprobs: 10`.
   - Extracts log-probabilities for the valid choice letters from `choices[0].logprobs.content[0].top_logprobs`, applies $\text{softmax}(z_i) = \frac{e^{z_i}}{\sum_j e^{z_j}}$ to produce calibrated probabilities summing to `1.0`.
   - If the backend does not return `logprobs`, falls back cleanly to parsing the returned single letter and assigning probability `0.95` to the matched choice.
3. **`RuleHeuristicDecider` (`heuristic.go`):**
   - Deterministic, ultra-fast (under 1ms) rule evaluator used when no API key is configured or as an emergency fallback on network timeout:
     - Legacy selection evaluates `when` guards against complete current-frame ROI readings: the first matching reflex wins, otherwise the first matching guarded choice runs in recipe order. Only unguarded choices reach the legacy decider when no trigger matches. With OpenAI Decisions, ordinary guarded choices compete as described above; API failures fall back to their recipe order. Ordered tasks retain their explicit sequence.
     - Checks `roi_readings["center_prompt"]` for interaction keywords $\to$ boosts `interact_*` to `0.95`.
     - Checks `is_stuck == true` $\to$ boosts `unstuck_*` to `0.92`.
     - Evaluates `distance_to_waypoint` and `angle_error_deg` to score `turn_left`, `turn_right`, `move_forward_probe`, and `spiral_search_*`, or selects a `fallback: true` choice for coordinate-free loops.

#### Local color measurements (`pkg/bridge/ocr`, `pkg/loop`)

HUD meters and repeated selection indicators can use local color measurements
instead of OCR or a template for every character. `color_fraction` reads the
matching pixel fraction as a number, including zero. Optional
`color_axis: horizontal` (columns) or `vertical` (rows) counts slices with at
least `min_coverage` matching pixels (default `0.1`), reducing interference from
numbers over a meter. The result is colored coverage, not a claim of an exact
resource percentage. A low-meter action must also require an independent
current-frame HUD presence signal; a hidden meter also has zero coverage.

`color_rank` compares equal slices of one ROI and returns the one-based distinct
slice index. For example, `rank: {parts: 4, axis: vertical, order: min,
min_gap: 0.08, reference_min: 0.12}` selects a slice with less matching color
than every neighbor. Every other slice must meet the reference bound, and the
winner must differ from the runner-up by `min_gap`; ties, absent indicators and
missing reference slices return an empty reading. `order: max` requires
`reference_max` instead. Both use the ordinary `color` and `tolerance` fields;
numeric/rank types reject `threshold`. Colors, rectangles and rank geometry
belong in the game's assets. The engine has no character or game-specific
selection logic.

`color_component` locates a unique eight-connected color signal using `component: {hue: [300, 330], min_saturation: 0.7, min_value: 0.7, min_area: 0.0002, max_area: 0.02}`. Hue endpoints are in [0,360) degrees, using 0 for red (a decreasing pair wraps through red); saturation/value and matching-pixel area fractions are 0–1. Area bounds apply to the complete declared ROI, including full-frame regions. No candidates yield no reading; multiple qualifying components are an error, never a largest/first-match choice. Optional `connect_radius` (0–0.05, default 0) associates nearby fragments using square dilation of radius `ceil(connect_radius × ROI shorter side)` followed by eight-connectivity. Groups may join transitively through intervening matching fragments. Dilation contributes no signal pixels: area counts and bounding boxes use only original HSV matches, and multiple qualifying groups still fail closed. Two sliding-window passes keep work linear in ROI pixels, independent of radius; both passes check cancellation. Bounds use current pixels and retain original frame coordinates. The component path checks cancellation while scanning and traversing, and discards partial results. Colors and bounds are generic signal parameters; there is no scene template, fixed target position or inferred distance.

Conditions also support `matches`, a RE2 expression limited to 256 Unicode characters. It searches the complete current original ROI reading, preserving case and spacing; `(?i)` explicitly enables case-insensitivity. For example, `matches: '(?:^|\s)合成(?:\s|$)'` matches an independent interaction label and rejects `合成台`. It does not extract a numeric substring. Missing or whitespace-only readings fail even when the expression can match empty text; `matches` cannot combine with `empty: true`. Invalid/unsupported expressions fail validation. The predicate composes with `all`/`any`, guarded choices, stage completion, lazy current-frame interrupts and bounded repeats.

Conditions can compare two current-frame numeric observations directly:

~~~yaml
when:
  all:
    - compare: {left_roi: available, right_roi: required, op: gte}
    - compare: {left_roi: held_count, right_roi: capacity, op: lt}
~~~

`compare` supports `eq`, `ne`, `lt`, `lte`, `gt`, and `gte`; both operands must
name declared `ocr_number` ROIs. It works in `when`, stage `until`, `goal`,
`wait_until`, and anomalies, including nested `all`/`any`. Validation and
stage-completion scope checks include both references. Fresh conditional and
reflex observations read both operands from the same captured frame and keep
the usual lazy prerequisite checks.

After trimming surrounding whitespace, each reading must match the complete
ASCII signed integer/decimal format `[+-]?[0-9]+(\.[0-9]+)?`, with at most 128
characters. Signs and negative values are valid; commas, units, ratios,
exponents, Unicode lookalikes and missing readings fail closed, including for
`ne`. Bounded exact decimal comparison avoids float rounding of large counts.
Existing `min`/`max` retain their first-number behavior; `compare` does not
extract numbers from text. Use one quantity per calibrated numeric ROI.
`compare` has no arithmetic or history. Explicit stage snapshots and exact
resource deltas are separate mandatory checks (§5.8), not guard expressions.

### 5.3 Humanized Actuator (`pkg/actuator`)

To prevent server-side behavioral entropy detection in games like *Aion 2*:
1. **Cubic Bézier Mouse / Swipe Trajectory (`humanizer.go`):**
   - Given a start point $P_0$ and target point $P_3$ (or relative camera delta $\Delta x, \Delta y$), generate two randomized control points $P_1, P_2$ offset perpendicularly from the straight line by $10\% \sim 25\%$ of the segment length.
   - Sample $N$ intermediate points along:
     $$B(t) = (1-t)^3 P_0 + 3(1-t)^2 t P_1 + 3(1-t) t^2 P_2 + t^3 P_3, \quad t \in [0, 1]$$
   - Add small Gaussian noise $\mathcal{N}(0, \sigma^2)$ to click coordinates and $\pm 8\%$ timing jitter to `duration_ms` and `interval_ms`.
2. **Primitive Execution (`runner.go`):**
   - Text taps use `loop.locateFreshText` for a new capture per tap, including repeats. It reads only the selected active text ROIs and configured safety signals from that frame, preserving text-only cleanup even when unrelated navigation markers are unavailable. It requires one distinct valid captured box under the existing case-insensitive substring match; duplicate reports of the same physical text box are deduplicated. Cached Blackboard boxes and prior wait success cannot authorize a click; missing/ambiguous text and cancellation fail before input.
   - Supports `tap` (x, y), `tap_text` (text, roi), `swipe` (x1, y1, x2, y2, duration_ms), `key_tap` (key, repeat, interval_ms), `key_hold` (key, duration_ms), `key_down` (key), `key_up` (key), `mouse_click` (key, repeat, interval_ms), `mouse_hold` (key, duration_ms), `mouse_down` (key, default LMB), `mouse_up` (key, default LMB), `mouse_move_rel` (dx, dy, duration_ms), `wheel` (dy, optional x and y, interval_ms), `wait` (duration_ms), and `text` (text). Keys and mouse buttons pressed via `key_down`/`mouse_down` are automatically released on macro completion, timeout, or interruption.
   - **Conditional hold.** A press ends on an observation rather than a duration by pairing `mouse_down` (or `key_down`) with a `wait_until` and the matching release: `mouse_down LMB` → `wait_until {roi: charge_bar_top, not_empty: true}` → `mouse_up LMB` holds a charged attack until a color ROI over the top of its charge bar fills. The press is tracked like any held key, so a timeout or reflex interrupt releases it before the loop observes again; `bridge.KeyToggle` drivers treat `LMB`/`RMB`/`MMB` as keys, and win32 sends them as `SendInput` button events.
   - **Wheel.** `wheel` turns `dy` notches, positive scrolling down (toward the user, as on a web page); Windows counts the opposite direction as positive, and the driver flips the sign. The runner sends one notch per driver call, with `interval_ms` (humanized unless `timing: exact`) and interrupt checks between notches, because games often apply one step per wheel message. Drivers opt in through `bridge.WheelInput`: win32 focuses the window, moves the cursor to `x`,`y` when given, and sends `MOUSEEVENTF_WHEEL` events (through the elevated helper when the target needs it); ADB and Maa ADB swipe 120 pixels per notch from `x`,`y`, so an Android recipe's `wheel` must name a position.
   - Synchronous interrupt checks run between steps and inside waits, repeated-click intervals, and toggle-capable holds. A 50ms wait polling interval excludes capture/OCR latency. Reflex macros cannot interrupt themselves; lazy conditions can reject absent color events before OCR. Optional color increases and choice cooldowns reduce repeated background triggers. Input telemetry does not establish game-confirmed parries.
   - Recipes containing reflexes enable the runner's `CheckAfterWait`: a successful `wait_until` proves only its own cue, so the following step still checks fresh reflex/safety signals. The optional terminal reflex fields `stop_after: true` and mandatory `stop_timeout_ms: 1–30000` run one already-selected observed cleanup macro and then return `ErrReflexStopped`, never task completion. Success, cue timeout, input error and cancellation cannot return to normal selection or recovery. Terminal reflexes cannot also be complete choices or ordered tasks. Existing stage/goal completion priority remains unchanged; guards should distinguish victory from emergency.
   - Only after a terminal reflex is actually selected, its declared steps receive a bounded context derived from the original run context rather than the stage child. This permits cleanup past the interrupted stage's absolute deadline without renewing ordinary work; parent cancellation remains authoritative. The previous macro first releases held inputs, and release failure prevents cleanup. A fresh safety check runs before cleanup's first input and security checks remain active throughout it. Explicit `wait_until` transitions supply page evidence; missing/unknown pages stop rather than invoke another branch or guess. The terminal path preserves underlying errors, advances no stage/task checkpoint, and makes a bounded final no-input capture when the parent still permits it. This is a stop for the current run, not persisted policy for a new run/resume.
   - **Timed remote primitives.** Optional `bridge.TimedMouseMover` and `bridge.TimedWheelInput` move a bounded curve or wheel sequence to a high-latency controller in one request. Delegation is limited to one second of motion or total wheel intervals; longer operations retain local subdivision and visual checks. The caller applies duration/interval jitter once; the remote runner uses exact timing, generates the curve, and applies wheel position jitter once. Relative deltas stay unscaled, explicit wheel positions use captured pixels, and nil leaves the cursor in place. Drivers without these interfaces retain local subdivision and polling. The console implementation waits for completion or cancels and joins its owned run; it does not provide intermediate screenshots or local visual reflex checks during the delegated action. Its timeout includes the full wheel interval sequence. The legacy console wheel schema cannot represent an explicit `(0,0)` position separately from nil, so the timed adapter rejects that position instead of silently changing it.
   - `wait_until` confirms a recipe condition on fresh frames before a follow-up, with a required timeout. Timeout skips the remaining macro without recording completion, and releases held inputs. `timing: exact` disables random duration/interval jitter for charge-sensitive steps; blocking capture and host latency remain.

A standalone dynamic recipe can end through guarded terminal reflexes without a success goal or `complete` choice. Such cleanup never sets completion. If decision selection has no eligible choice or otherwise fails, the engine publishes the existing fresh observation and PNG before returning; it does not add a capture or input to obtain that error evidence.

Macros may branch through `choose` with 2–8 `cases`, each containing an observed `when` and nonempty `steps`. The entire static tree is validated before input: at most four choose levels and 128 steps including unselected alternatives, with nested ROI references and platform restrictions checked. The observer checks security first and evaluates every case on one frame; missing readings, no match or several matches are errors. The selected continuation is inserted into the existing execution queue, so held-key ownership, subsequent interrupt checks and the original context/deadline remain intact. There is no default branch, loop, fall-through, new context or model call. Map open/close macros and the recovery planner's eight simple inputs reject branches.

Each `wait_until` and built-in map open/close wait owns a separate observation counter governed by `no_change_repeats`. The first failed fresh sample counts as one; the configured consecutive unchanged count returns `ErrConditionNoProgress`, a terminal error distinct from the ordinary conditional timeout. It cannot resume normal work or recovery and applies inside terminal cleanup too. Security, cancellation and successful observations take precedence. Map waits compare the observed predicate with their desired result, including the default close rule that waits for `opened` to become false; they do not borrow a preceding macro's counter. The screen-text signature excludes background countdown digits and weak OCR noise; only explicitly referenced non-screen readings may supply numerical progress. Additional safety captures do not double-count samples. A new wait resets this counter alone, never the stage deadline or the terminal cleanup's total bound.

`tap_text.require` / `tap_ocr_text.require` authorizes a consequential text tap with a complete current page guard on the same fresh image as its unique text box. A prior wait or branch cannot substitute for this check. Both require and case guards reject history, synthetic/empty predicates and paths supported only by absent words; all referenced active non-map ROIs must be nonempty, with complete numeric readings. A failed requirement stops the macro and emits the current authorization evidence rather than skipping to another input. This supports `wait_until any(confirmation, failure)` followed by a locally observed `choose`, while each branch's click remains separately authorized against page changes.

`tap_text.text_relation` / `tap_ocr_text.text_relation` optionally restricts repeated target labels with `{below: Materials}`. It requires an explicitly named full-frame `screen_text` ROI and a 1–64-character anchor. The locator identifies exactly one anchor by exact case-insensitive, whitespace-normalized text and keeps only target boxes whose top is strictly greater than that anchor's bottom. A positive gap is required, so touching or overlapping boxes are rejected. Matching target boxes retain the ordinary substring rule and must resolve uniquely; all matching bounds are checked before filtering. Only identical physical text boxes are deduplicated, with confidence differences ignored. The anchor, candidates, complete `require` guard and safety predicates share one fresh capture, including each repeated tap. Missing/ambiguous anchors or targets and cancellation cannot fall back to a cached box, first match or nearest coordinate. This is a text relationship, not a page-specific asset, and does not establish resource or page authorization by itself.

### 5.4 Target Drivers (`pkg/bridge`)

Define the unified `TargetDriver` interface:

~~~go
type TextBlock struct {
    Text       string  `json:"text"`
    Confidence float64 `json:"confidence"`
    X          int     `json:"x"`
    Y          int     `json:"y"`
    W          int     `json:"w"`
    H          int     `json:"h"`
}

type TargetDriver interface {
    Name() string
    Connect(ctx context.Context) error
    Screencap(ctx context.Context) (image.Image, []byte, error) // Returns decoded image & PNG bytes
    RecognizeROI(ctx context.Context, img image.Image, rect [4]float64, roiType string) (string, []TextBlock, error)
    Tap(ctx context.Context, x, y int) error
    Swipe(ctx context.Context, x1, y1, x2, y2 int, durationMs int) error
    KeyTap(ctx context.Context, key string) error
    KeyHold(ctx context.Context, key string, durationMs int) error
    MouseMoveRel(ctx context.Context, dx, dy int) error
    Close() error
}
~~~

- **MaaFramework Driver (`pkg/bridge/maa`):**
  - Uses `purego` (`darwin`/`linux`) and `syscall.NewLazyDLL` (`windows`) to dynamically bind `MaaFramework` C API symbols (`MaaVersion`, `MaaAdbControllerCreate`, `MaaWin32ControllerCreate`, `MaaControllerPostConnection`, `MaaControllerPostScreencap`, `MaaControllerPostClick`, `MaaControllerPostSwipe`, `MaaResourceCreate`, `MaaTaskerCreate`) when `MaaFramework` shared library exists inside `~/.aliceloop/runtime/` or `ALICELOOP_MAA_LIB_PATH`.
  - If `MaaFramework` library is not installed on disk, automatically delegates to `adb.Driver` (on Android targets) or `win32.Driver` (on Windows targets) so `aliceloop` never crashes due to missing C++ binaries.
  - OCR recipes without a vision endpoint check for the Maa library and OCR resource bundle before target connection. Higher-privilege Windows targets use the native permission-scoped helper for capture and input, with controller-free Maa OCR in the original process. Foreground Windows recipes use native capture and scan codes by default unless explicit Maa capture/keyboard methods are selected. OCR crops retain their original frame coordinates, and completed recognition caches are cleared.
- **Existing console adapter (`pkg/bridge/console`):**
  - A Windows target may add `controller_url` pointing to a plain HTTP loopback IP origin. The factory removes only that field from the target sent to the retained console; every other target field must match the original connection exactly. The console must be dedicated exclusively to this adapter while connected, because its public API has no transactional run ownership protocol.
  - Every primitive or finite key batch becomes one bounded ordered task through `/api/recipe` and `/api/run`, with no ROIs, one task, `stop_only`, `no_recovery: true`, and two maximum ticks. That remote task cannot invoke a tactical model or planner. The new engine keeps perception, navigation, decision ranking, and spending guards. Controller-free `maa.LocalOCR` recognizes the captured frames locally and has no vision API fallback.
  - `Screencap` starts an input-free 1 ms wait task. The next explicit `Screencap` supplies post-action evidence; input methods return no internal image. Captured-pixel coordinates are converted back into the unchanged target's reference dimensions before the old runner scales them.
  - The adapter supports finite taps, holds, swipes, wheel, and relative camera movement. It does not implement `bridge.KeyToggle`: held keys are released at every remote macro boundary and the old console does not publish intermediate capture frames during a hold. Finite holds therefore have no perception interrupt until they return; cancellation still stops the owned remote run and waits until it is idle. Separate down/up primitives fail explicitly. Each primitive also incurs HTTP/capture latency and the retained console's normal input humanization.
  - Failed or cancelled accepted runs are stopped and joined before returning. A lost start response is checked against a unique task ID, or the unchanged pre-start event while the exclusive console is still connecting; uncertain release is reported as an error. Closing this adapter releases its local OCR resources while preserving the original console's approved controller.
  - Each primitive subscribes to the console's public WebSocket diagnostics before submission. Success requires its unique task tick, the matching finished identity, and the terminal result published after controller cleanup; `completed=true` alone cannot hide a release failure. Missing or broken terminal evidence fails closed under the operation deadline. Failure messages are attached to the returned error and forwarded into the caller's evidence log; closing this diagnostic stream does not disconnect the retained controller.
  - A success terminal message received before this task's own tick and finish is ignored. Legacy terminal messages have no task ID, so exclusive ownership and joining each prior operation remain required; the old API cannot authenticate arbitrary delayed events from another controller client.
  - Input primitives do not return cached frame evidence. `Screencap` uses a separate no-input wait run: a successful native capture precedes its matching tick, and the console processes that PNG before its finished snapshot. The adapter checks that snapshot identity before and after reading the image cache. Thus the image belongs to the current capture run even if its optional final screenshot failed; it never claims the old WebSocket carries PNG bytes or proves an intermediate held-input condition.
  - Optional `bridge.TimedKeyTapBatch` delegates only repeated single taps of one key separated by explicit exact waits. Each tap is normalized to a finite 40 ms hold and released before its interval. The entire chain, including pulses, must fit 1000 ms; no partial retry follows a dispatch failure. Different keys, conditions, holds and locators are barriers; a macro with any active held key cannot batch. Non-exact waits, repeat shorthand and longer chains retain the old path. Before and after a batch the runner invokes its fresh safety/interrupt check, even for the first or last macro step. Inside the batch there is no local visual sampling, so anomaly observation can be deferred by up to the bounded input window plus capture/cleanup latency. The old no-ROI/no-stage recipe does not install visual interrupts or make model calls. The console requires an observed start within one second and enforces a separate input deadline at that unique tick's timestamp plus one second; delayed delivery cannot restart the clock. Only the matching finished identity stops this timer, and its timestamp must satisfy the same bound. Final capture is conservatively included in this execution bound, while the terminal cleanup handshake can take longer. Parent cancellation and stage deadlines remain effective. All accepted failures stop and join the owned run and require terminal cleanup evidence; inability to confirm cleanup is reported. This protocol preserves the existing exclusive-console requirement and does not promise real-time OS scheduling or fresh action-run screenshots.
- **ADB Driver (`pkg/bridge/adb`):**
  - Connects to USB device or LAN IP (`adb connect HOST:PORT`).
  - Captures screen via `adb -s SERIAL exec-out screencap -p` and decodes PNG in memory.
  - Injects touch/keys via `adb -s SERIAL shell input tap/swipe/keyevent`.
- **Win32 Driver (`pkg/bridge/win32`):**
  - On Windows (`//go:build windows`), locates target window by partial title using `EnumWindows` + `GetWindowTextW`.
  - Captures window client area into an `image.RGBA` using `GetDC` + `CreateCompatibleDC` + `CreateCompatibleBitmap` + `PrintWindow` (with `PW_RENDERFULLCONTENT = 0x00000002` so DirectX/UE5 windows can be captured) + `GetDIBits`.
  - Sends keyboard scan codes and relative camera movement via `SendInput`, using the complete Windows `INPUT` union layout. Keyboard and camera actions require foreground focus. Key holds release on cancellation or focus loss, including through the elevated controller. Pointer clicks/swipes use `PostMessageW` (`WM_LBUTTONDOWN`/`WM_LBUTTONUP`/`WM_MOUSEMOVE`).
  - Elevated sessions require a matching `ready` handshake and monotonically numbered requests. Cancellation sends a control packet for the active or just-finished request, drains its normal response, and requires a separate same-ID release ACK before any next request. The helper joins the operation and releases session-held keys/buttons; operation release errors are retained. The client allows two seconds independently of the expired request for cleanup, then closes the pipe on missing/invalid/failed ACK, without automatic elevation retry. Parent EOF cancels the worker and exits. A native operation that cannot join is never raced by mutable-driver destruction: only a pre-bound, state-independent release path may run before helper exit. Failed key-up remains tracked for cleanup, and foreground acquisition rechecks cancellation before fresh input. Old running helpers cannot adopt this protocol in place.
  - On non-Windows (`//go:build !windows`), compiles cleanly and returns a descriptive error if invoked directly.

Numeric/text ROI extraction accepts optional `text_group`: zero keeps the entire unique `text_pattern` match, while a positive index selects one declared capture after the whole pattern matches exactly once. For a calibrated combined quantity field, `^([0-9]+)/([0-9]+)$` with groups 1 and 2 preserves the complete pair before yielding strict numeric operands. Missing/ambiguous matches and absent or whitespace-only groups supply no reading; positive group output is trimmed. Validation rejects negative indices, missing patterns, unavailable groups and non-OCR types. This does not infer field order, units, prices or arithmetic from labels.

### 5.5 UI Navigation (`screen_text`, `pkg/loop/ui.go`, `pkg/decider/ui.go`)

`ui.focus: {key_hint: F, target: Craft, scroll_dy: 1, max_steps: 6}` selects a row through its observed key hint, as an alternative to `path` or `selector`. Full-frame connected components propose compact, filled, bright neutral key caps; these proposals never authorize input. Before enlargement, only the detected cap's external padding is replaced with white; every pixel inside its rectangle is retained, so adjacent pointers and scenery cannot become OCR context. Local OCR must read exactly one requested letter key at confidence ≥0.9, with a valid glyph box centered inside the cap and ≥75% of its area on the cap, associated with one nearby full-screen text row. The target must occur exactly once in the same aligned row group. This supports that visual key-cap style only; no per-menu ROI, template, pixel offset or model call is involved. `key_hint` is A–Z, `scroll_dy` is ±1, and `max_steps` is 1–32.

Before every focus input the engine captures again and binds safety, completion, the key and selected row to that frame. It scrolls one notch then observes again, or activates the verified target once and waits for the real `until`. Positive completion evidence is mandatory and the target label alone is rejected. Missing/ambiguous key hints, changed groups, a return to an earlier selected row, cancellation and the scroll bound stop before another input. `avoid` still rejects selected/target labels. Fresh focus evidence counts as a known screen; the reserved `ui_focus` reading records the selected row. Actual row changes count as progress, while geometry jitter, internal step counters and retained focus readings cannot reset the unchanged-observation stop. After activation, absent hints may be loading, but never cause reactivation or fabricated progress. Evidence freezes the input frame and readings; stage changes clear focus state.

Menus, dailies, and teleport panels are navigated from the whole screen's text, as discussed in [turn 3](discussion.md): full-screen OCR returns every text block with its box, the blocks become candidate actions, a decider ranks them against the task, and the engine taps the chosen box. No per-page ROI exists, so a new game needs no page-by-page calibration:

~~~yaml
perception:
  rois:
    screen:      {rect: [0, 0, 1, 1], type: screen_text}
    resin_count: {rect: [0.80, 0.02, 0.18, 0.05], type: ocr_number, text_pattern: '\d+/\d+'}
stages:
  - id: domain
    ui:
      goal: 打开桑多涅推荐圣遗物的来源并传送到秘境
      path: [角色, 圣遗物, 圣遗物推荐, 来源, 传送]
      avoid: [补充, 购买, 原石]
    until: {roi: screen, contains: 秘境}
~~~

- A `screen_text` ROI asks the driver for OCR over its rect and keeps all blocks with their boxes; its reading is their joined text, so ordinary conditions (`contains`) read the whole screen. Maa OCR returns per-block boxes; a vision OCR endpoint returns one block per ROI and is unsuitable for this ROI type.
- A stage with `ui: {goal, path, avoid, roi}` turns each tick's blocks into candidates in reading order, dropping blocks that contain an `avoid` entry; resource rules such as "never buy resin" are enforced here, not by the ranker. Local path matching searches all remaining blocks so dense inventories cannot hide a footer action; only the subsequent model ranking list is capped at 20.
- With a `path`, the visible candidate for the **furthest** path label is tapped locally, without a decision request: a page that already shows a later step skips ahead, and an exact label beats a longer one containing it, so a page header "圣遗物" loses to the button "圣遗物推荐". When no path label is visible, the engine emits `ui_wait:path` and waits for the next tick observation, including on blank transition frames. It never ranks unrelated text or executes an unguarded fallback for an explicit path. Reflexes and matching guarded choices retain their normal priority. Path waits count toward the same UI no-progress limit as taps.
- Without a `path` or `selector`, the candidates and stage's unguarded choices go to the decider with a `ui` block in the tactical state: the goal, plan item in progress, labels already tapped, and each candidate's ID, text, and center. OpenAI Decisions sees each candidate as `Tap the on-screen text "…" at x,y` and may receive the screenshot. The offline heuristic scores the overlap of a label's words (or CJK characters) with the goal and plan item, favors labels matching more of the goal, and discounts labels already tapped, so a header repeating the last button does not win; when nothing relates it takes a `fallback: true` choice or reports the problem.
- The chosen block is tapped at its center in captured pixels (humanized, never rescaled). The stage completes on its observed `until`.
- `ui.selector` is an alternative to `path` for an unlabeled framed control beside readable text. For example, `{anchor_pattern: '^4$', below: Recommendations, above: Attributes, order: topmost, adjacent: left, shape: square}` chooses a text row between two uniquely visible labels, then the uniquely nearest closed square on its left. `order` is `unique` (default), `topmost`, or `bottommost`; `adjacent` is `left` or `right`. Missing boundaries, tied rows, missing controls and ambiguous neighbors stop rather than fall back to a model guess. `avoid` removes text anchors and rejects selected controls intersecting forbidden text. The ROI must cover the entire frame.
- A circular row instead uses `{shape: circle, below: Rewards, above: Balance, order: leftmost, expected_count: 4, index_roi: claimed}` without `anchor_pattern` or `adjacent`. Both unique textual boundaries and `expected_count` (2–32) are mandatory. Full-frame gradient-normal voting proposes circular borders; each quadrant must have radial edge support. Detection is bounded and cancellable, and overflow returns an error rather than an incomplete list. Text glyphs and circular decorations inside detected square cards are excluded. Similar-size, vertically aligned candidates are sorted horizontally. Every consecutive expected-count window must satisfy bounded size/alignment variation and nearly equal spacing; it qualifies only if neither neighboring candidate extends the same regular row. Thus a distant isolated circle can remain separate while a contiguous extra member prevents every truncated subset. Duplicate or overlapping candidates reject their component, and exactly one complete window may qualify. No fixed maximum horizontal gap or page-specific count is introduced. Optional `index_roi` must name an active `ocr_number` ROI; its value from the same captured observation must be a pure, nonnegative ASCII integer (whitespace trimmed, at most 20 digits), within the observed row. Omission selects index zero. Invalid/missing/out-of-range indices, extra/missing circles or multiple rows produce no tap and no model request. `avoid` applies to section boundaries and any text intersecting the selected circle. Localized geometry does not establish eligibility; use `ui.require` to authorize current input and a later stage `until` to establish its result.
- An explicit aligned peer group uses `{shape: circle, below: Rewards, above: Balance, order: rightmost, group: aligned_peers, expected_count: 5}`. It shares the full-frame section, card and text exclusions above, but requires an entire same-size/same-height connected component of exactly 2–32 declared members, without imposing equal horizontal spacing. Whole-group size/alignment limits reject transitive drift. A missing or extra peer, duplicate/overlapping members, multiple qualifying groups or another candidate overlapping the selected endpoint’s horizontal extent prevents selection; a farther decoration outside the size/height peer bounds cannot become a replacement peer. Invalid raw circle/card rectangles are rejected, not discarded to obtain uniqueness. There is no bare rightmost mode, `index_roi` is forbidden, and `group` is not accepted by the existing leftmost row or square modes. Its action ID is `ui_tap:rightmost circle`. `ui.require` causes group selection and authorization to be repeated on the same final fresh capture as safety/completion, so an earlier group or eligibility reading cannot authorize the tap.
- The square selector detects opposing vertical edges and verifies both horizontal and vertical borders in the same frame as OCR, tolerating rounded corners. It uses relative text size, row alignment and edge distance to associate controls; recognized text glyphs and contained decorative boxes are excluded. These are geometric candidates, not proof of clickability: supported square controls need an observable closed border, and the stage's `until` proves that the click achieved its goal. No menu asset, fixed offset or per-page rectangle is involved. Detection is bounded, cancellable, local, and emits a `ui_control` event with the source screenshot before tapping.
- A goal without a path finding no candidate, a ranking that finds nothing related, or `no_change_repeats` UI actions on the same stable menu (default 3 taps or path waits) is a problem for escalation (§5.6), which receives the screenshot. Alternating labels does not reset the count. Progress uses reliable text and relative positions, tolerating small OCR variations and animation; explicit numeric/resource ROI changes remain progress. A first readable page after a blank transition resets progress; losing OCR text alone does not.
- Explicit ROIs remain for numeric readings (resin, counts, distances), interaction prompts, and combat cues, where a fixed region and a `text_pattern` are more reliable than ranking.
- A recipe whose stages are all `navigate` or `ui` legs needs no choices of its own.

An optional `ui.require` uses the same positive, pure-current condition contract as `tap_text.require`. Before ranking, a false or unknown requirement stops with no model call. Every resulting automatic tap, wheel notch or focus activation then uses a final new capture: safety and completion are checked first, followed by the requirement and target localization on that same frame. Selector/path geometry is recomputed; a model-selected text intent must still have one exact current match. No further observation is inserted between that authorization and its finite input. Referenced ROIs must be active and non-map-only; empty/history/synthetic predicates and negative-only guards are invalid, and all current readings must be nonempty with strict numeric syntax. A required free-form UI goal cannot dispatch unguarded fallback macros, which would need separate per-step authorization. Independently guarded choices/reflexes retain their existing priority. Default UI goals without `require` retain their existing behavior; previous-stage completion alone never supplies this new authorization.

### 5.6 Escalation (`pkg/loop/escalation.go`)

> On the pipeline path, `on_error`, `timeout`, `max_hit` and the resolver chain (§8.6) take this role; `needs_user` does not exist there.

No model decides whether the run is stuck. Deterministic local triggers do, and the slow planner only answers, a bounded number of times:

| Trigger | Condition |
| --- | --- |
| anomaly | a configured `when` matches; `needs_user: true` stops immediately (captchas) |
| exception | the legacy `exception` ROI reads text |
| no change | the same choice executed `no_change_repeats` times without changed observations; screen-text menus additionally count across labels/macros using stable text/positions, while navigation retains its own checks |
| stage timeout | an absolute `stage_timeout_ms` per stage, ordered task, or goal run; live work shares a wall deadline from before its first capture, while simulations use the tick clock |
| progress timeout | optional `progress_timeout_ms` since stage start or the latest verified improvement of a navigation target's historical best distance; first fixes, turns, oscillation and unrelated readings cannot renew it |
| unknown screen | no guarded choice/anomaly matched and no fresh navigation fix was accepted for `unknown_screen_ms`; cached positions and rejected fixes do not refresh the timer |
| navigation | the map did not open or close in time, or its frame lacks the player marker or the leg's POI; three unstuck attempts in a row without progress |
| UI | no candidate for a goal without a path, nothing related to the goal, ambiguous text-associated control, or repeated taps/path waits on a stable screen |

Live stage expiry is terminal, not a planner trigger. One deadline context covers
capture, recognition, navigation, decisions and macro execution, including holds
and waits. Ordinary ticks retain the same absolute stage start; a new stage or
bounded repeat pass starts a new clock. Successful recovery for another trigger
retains its existing clock-reset behavior. Expiry cancels work, skips following
input, and releases held keys through the driver's cleanup path. Late synchronous
results cannot authorize input or ordinary completion. Cleanup may outlast the
deadline; release and driver-close failures are joined with the original error,
never hidden by cancellation or normal stage/condition interrupts. Context-aware
drivers are required for prompt interruption of blocking operations. No timeout
configuration preserves the existing unbounded behavior, and simulations keep
their virtual tick clock.

`progress_timeout_ms` is independent of the absolute stage cap and defaults to
zero (disabled), with the same 3600000ms maximum. The effective live deadline is
the earlier bound. Its current progress signal is deliberately narrow: a fresh,
accepted, non-noisy navigation fix with a finite nonnegative distance must improve
the historical best by at least the leg's spatial stuck threshold (minimum 0.01).
Baselines are retained separately for each leg, target, units and captured frame
size. A first fix only creates a baseline; changing targets or resizing does not
reset the clock, and returning to a previous target/size retains its old best.
Only the capture timestamp can advance the clock, never recognition completion,
capture counters, heading changes, image/text changes or action IDs. Missing,
reused, future or rejected observations do not renew it. Menus and other stages
without a reliable distance signal keep the initial conservative bound; this
does not claim general UI or combat progress recognition. Verified stage changes
and bounded repeat passes initialize new clocks and clear distance baselines.

The old deadline is checked before accepting an improvement and again when
replacing the current tick context, including its saved wall bound if a timer
callback was delayed. The replacement still descends from the original run
context and retains the absolute stage cap. Thus progress can authorize the rest
of that tick while slow captures cannot revive expired work. No-progress expiry
returns terminal `ErrProgressDeadline` without recovery, and retains the same
held-input release and joined-error guarantees. `no_change_repeats` remains an
independent, unchanged stop condition. A useful policy for a slow but advancing
navigation leg is 120000ms without progress plus a 600000ms absolute cap; neither
restarting a run nor splitting a leg is evidence that the previous run progressed.

Explicit screen anomalies and legacy exception/captcha cues are checked on a
fresh tick before stage/goal completion, noisy-coordinate rejection, navigation
map input, or decisions. A matching `needs_user` anomaly takes precedence over
recoverable anomalies regardless of declaration order. The same checks precede
condition success and subsequent input on fresh macro, map and target-locator
frames; terminal checks remain active during map macros, reflexes and recovery.
Custom runner callbacks are composed with safety checks, not allowed to disable
them. `needs_user` and `stop_only` stop on that observation without a recovery
request, retain its screenshot/readings, and release held inputs. Safety polling
has the driver's existing limits: a delegated bounded input with no intermediate
capture does not provide continuous visual monitoring. No matching explicit
screen condition means no safety stop is inferred.

Known-screen age uses the screenshot return time recorded before recognition
for the matching world observation or fresh accepted navigation fix, not the
end of expensive recognition. Drivers do not expose hardware capture time. Cached,
rejected and future-dated fixes do not refresh it. Real-time deadlines are
checked after navigation computation, including that elapsed time. A concrete
navigation failure takes precedence over the generic unknown-screen message;
anomalies, captcha handling, no-change bounds and stage timeouts still win.

On other recoverable triggers the engine stops input, then calls the planner once with the problem, the stage, the last five actions, the tactical state, and the current screenshot. The accepted answers are a validated macro of at most eight short steps or `needs_user`. `max_per_stage` and `max_total` cap requests; the next trigger ends the run with its reason and the checkpoint intact. Without a configured planner the trigger ends the run with its reason; `stop_only: true` in the recipe, `run --no-recovery`, or the console's run option does the same while a configured decider keeps ranking actions, which is the policy for staged live tests. Motion scores and the stuck flag are excluded from the observation fingerprint, so a scrolling view is not mistaken for progress.

---

### 5.7 Bounded Stage Groups (`pkg/recipe/repeat.go`, `pkg/loop/repeat.go`)

A stage can finish an observed do-while group.

An optional `repeat.skip_when` supplies a positively observed first-entry exit.
At `from`, iteration one checks this condition after safety checks and before
stage completion or input. True skips through the group's final stage; false
admits the group; missing or invalid evidence stops without input. Predicates
must use current non-map observations active at `from`, complete numeric values,
and positive conditions rather than `empty`, `not_contains`, history or synthetic
flags. Proofs are bounded to 16 readings and 65536 bytes per reading.

Both admission and skip decisions are atomically checkpointed before input as
`group_entries` with the source, iteration and exact readings. This includes
false decisions: a resumed first stage may already have performed input, so a
new "already done" reading cannot bypass its unfinished work or mandatory numeric
delta checks. A verified skip allows only that group's snapshots to be absent;
simultaneous skip evidence and baseline history are rejected before connecting
the driver. Checks outside a skippable group cannot depend on its snapshots.
`group_skipped` and `group_entered` events preserve the original frame and proof.
Later iterations use the existing `while` rule without reconsidering the entry
condition. Omission retains the original do-while behavior. For example, without
an entry skip:

```yaml
stages:
  - id: work
    until: {roi: screen, contains: Collected}
  - id: check_resource
    until: {roi: screen, contains: Resource}
    repeat:
      from: work
      while: {roi: remaining, min: 1}
      max_iterations: 5
```

The endpoint must have an `until`. Only the fresh frame that satisfies it
can choose the repeat branch; blackboard history is not consulted. Every
ROI referenced anywhere in `while` must be declared, active in that stage,
nonempty, and outside the map-only set. Numeric predicates require
`ocr_number` and complete decimal readings, compared exactly; invalid or
missing numbers cannot masquerade as a false condition. History predicates,
synthetic stuck readings and `empty` are rejected. An observed false condition
advances; true returns to the earlier `from` stage. Without `skip_when`, eligibility
for the first pass must be established separately.

Groups are contiguous and cannot overlap or nest. `max_iterations` is required
and allows 1–100 total passes including the first. If the condition remains
true at the limit, the run stops unfinished without a recovery request. A
complete choice cannot bypass the endpoint. Repeat counters and stage index
are saved in one atomic checkpoint before the next pass can act; resume
rejects missing, extra or out-of-range counters. Backward transitions clear
navigation anchors, UI progress and the stage progress baseline, retaining
global tick and recovery limits. Plan steps remain open until the group exits.

### 5.8 Numeric Stage Evidence

Use an observed source stage to capture strict decimal readings before an
action consumes resources, then verify the difference on a later observed stage:

```yaml
stages:
  - id: before
    until: {roi: screen, contains: Ready}
    snapshot: [owned, unit_cost, quantity]
  - id: after
    until: {roi: screen, contains: Receipt}
    verify_delta:
      - snapshot: before
        roi: owned
        equals: {amount_roi: unit_cost, factor_roi: quantity, sign: -1}
```

The current `owned` minus captured `owned` must equal captured `unit_cost`
times captured `quantity` times `sign` (default +1). The factor is optional;
`equals: {value: "-1"}` instead specifies one constant exact decimal change,
without other operands. This bounded operation uses exact rational arithmetic,
not an expression evaluator. All quantities must be active, non-map
`ocr_number` ROIs; all operands must belong to the named earlier stage's
snapshot. At most 16 readings or checks are allowed per stage.

Both capture and verification run only on the same fresh frame satisfying
that stage's `until`, before advancing. If both fields are present, verification
runs first. A missing/invalid quantity or a mismatched difference stops without
recovery or further input; `complete` choices cannot bypass the checks. Numeric
events retain the source frame and exact before/after/expected values, including
mismatch evidence. A failed capture never replaces a valid baseline.

With a state path, the snapshot, next stage and repeat counters are saved in one
atomic checkpoint before another stage may act. Repeated sources bind to the
source group's iteration and are captured again only when that source stage is
observed again. Resume validates required history and epochs before connecting
the driver; it never fills missing history with post-consumption observations.
An unvisited source may have no record, while a return jump retains only its
immediately previous iteration. Checkpoint failure stops before further input.
This does not make external actions exactly-once: a resumed consuming stage
must observe its receipt/state before choosing whether to send input again.

## 6. CLI Commands & User Workflow

Implement the following subcommands in `cmd/aliceloop/main.go`:

1. `aliceloop version` — Prints version, OS/Arch, and available drivers.
2. `aliceloop doctor` — Checks environment readiness:
   - Checks `adb` binary availability and lists connected USB/LAN Android devices.
   - Checks `MaaFramework` runtime status in `~/.aliceloop/runtime/`, and whether the Go binding can load it (`Maa binding`).
   - Checks configured LLM / Jev API keys (`ALICELOOP_API_KEY`, `ALICELOOP_BASE_URL`, `ALICELOOP_JEV_API_KEY`).
3. `aliceloop runtime install` — Resolves the latest `MaaXYZ/MaaFramework` GitHub release for the host OS/Arch (`MAA-macos-arm64`, `MAA-win-x86_64`, `MAA-linux-x86_64`) and downloads/extracts the dynamic libraries into `~/.aliceloop/runtime/`.
4. `aliceloop compile -i PROMPT_FILE -o OUTPUT_RECIPE_YAML` — Uses the Slow LLM Planner (`pkg/planner/compiler.go`) to convert a natural language task description + coordinate list into a validated `.alice.yaml` recipe.
   - `--base RECIPE_YAML` compiles only an action/observation patch, then merges it into the calibrated workflow before validation. Missing observations/bindings can be reported explicitly. Character-specific conditions, long holds, signal responses and follow-up confirmations belong in recipe data; the engine has no ZZZ-specific team policy. See [playstyle compilation](playstyles.md).
   - When a user is reachable (a terminal, or the web console), the planner may first return an `ask_user` question round; answers rejoin the same conversation for at most three rounds. `--answers FILE` scripts the answers and `--no-interactive` fails instead of prompting. The compiled recipe's `plan` is printed as the macro task tracker. See [planner questions](clarifier.md).
5. `aliceloop run RECIPE_YAML [--ui] [--max-ticks N] [--driver auto|maa|adb|win32|sim]` — Starts the Actor loop:
   - Initializes Blackboard, TargetDriver, TacticalDecider, and Actuator.
   - Optionally launches the embedded Web UI on `http://127.0.0.1:7788` when `--ui` is passed.
   - Runs perception $\to$ navigation (localizer, target, progress) $\to$ steering or decider probability ranking $\to$ humanized actuation until the recipe's completion condition or interruption. Coordinate-free `stages` advance only after observed `until` conditions, with checkpointed stage indexes and a fresh observation at each transition. Stage-scoped ROIs and title-anchored OCR support moving daily-task cards. `text_pattern` can reject ambiguous numeric OCR before conditions are evaluated.
6. `aliceloop serve [--port 7788] [--keep-connected]` — Starts the standalone Web Console allowing users to compile task descriptions (answering the planner's questions in the page), load recipes, follow the macro task tracker, inspect live WebSocket telemetry, and trigger runs from the browser. The optional flag retains one Windows controller bound to the same target window across runs; each run releases held input, and console shutdown closes the controller. The web server itself does not request elevation.
7. `aliceloop bundle check DIR` — Loads a compiled bundle (`aliceloop.json`), validates it, verifies attachment digests and the generated pipeline. `aliceloop bundle generate DIR` validates a hand-edited `aliceloop.json` and regenerates its pipeline. `aliceloop bundle run DIR (--window TITLE [--native | --controller-url URL] | --adb SERIAL) [--entry NODE] [--stop-on-blocker] [--timeout 10m]` runs it (or one entry node) through Maa's Tasker with Maa's Win32 or ADB controller, with AliceLoop's Win32 driver (including the elevated helper) behind `DriverController`, or with the Windows connection a `serve --keep-connected` console retains (`--controller-url`, the console adapter behind `DriverController`, so one UAC approval serves every run), and writes the evidence of §8.7. It makes no model calls. Verified against the real ZZZ window through `--controller-url` (§8.9); `--native`, Maa's Win32 controller and ADB are unverified on real targets.
8. `aliceloop selftest` — Runs four offline closed-loop scenarios through the full Actor pipeline (perception, localization, steering or decider ranking, Bézier actuation) with the heuristic decider:
   - **3D patrol** (`hud_coords`, `waypoints`, `ground`): 3 waypoints (`cube_altamia_01`, `cube_altamia_02`, `ore_mithril_01`), an obstacle that triggers `is_stuck` on tick 3, and synthetic HUD frames with rendered coordinate text `(X, Y, Z)` and `[F] Open` prompts; all 3 collected within 40 ticks.
   - **Map walk** (`map_marker`, `map_poi`, `ground`): a world without a coordinate HUD whose full map centers on the player with a different pan on every opening and starts at the wrong zoom; the open macro resets the zoom, the player marker and a bench icon are template-matched, the view cone gives the heading, a rock blocks the walk until the steering jumps, and a second leg finds the adventurers' guild by its map label; craft and claim within 60 ticks.
   - **Free flight** (`hud_marker`, `free_6dof`): a station behind, left, and above the ship, drawn as a magenta marker pinned to the screen edge while off screen, with a distance readout; the ship rolls, pitches, and yaws the marker to the center, thrusts, reverses out of a debris snag detected by the stalled readout, and docks within 60 ticks.
   - **Menu chain** (`screen_text`): 角色 → 圣遗物 → 圣遗物推荐 → 来源 → 传送 on a menu tree with repeated page headers and a resin purchase that must never be tapped, with one whole-screen ROI; teleported within 20 ticks.
   - Exits with code `0` after printing each scenario's ticks and invariants, and nonzero when any scenario misses its invariants.

---

## 7. Verification & Acceptance Criteria (Definition of Done)

Before completing the goal, verify ALL of the following steps:

1. **Dependency & Build Check:**
   - `CGO_ENABLED=0 go build -o aliceloop ./cmd/aliceloop` succeeds with zero warnings or errors.
2. **Cross-Compilation Check:**
   - `CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -o aliceloop.exe ./cmd/aliceloop` succeeds.
   - `CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build -o aliceloop-darwin-arm64 ./cmd/aliceloop` succeeds.
   - `darwin/amd64` and `linux/amd64` build the same way (CI builds all four).
   - The binary links the Maa binding; the same four targets also build `go test -c ./pkg/maaext`.
3. **Unit Tests Check:**
   - `CGO_ENABLED=0 go test -v ./...` passes 100%, covering:
     - `pkg/blackboard`: Coordinate regex parsing, differential heading calculation ($\Delta X, \Delta Y \to \Delta \theta$), chirality auto-flip, and stuck detection.
     - `pkg/decider`: Softmax calibration over logprobs, Jev JSON payload serialization, and heuristic fallback ranking.
     - `pkg/actuator`: Cubic Bézier curve interpolation and Gaussian jitter bounds.
     - `pkg/recipe`: `.alice.yaml` parsing and validation of `examples/aion2_gathering.alice.yaml` and `examples/gacha_daily.alice.yaml`.
   - With `aliceloop runtime install` done and a CJK system font present (or `ALICELOOP_TEST_CJK_FONT`), `go test ./pkg/maaext` also runs the Maa Tasker tests of §8.9; without the runtime they skip.
4. **End-to-End Closed-Loop Self-Test:**
   - `./aliceloop selftest` completes the patrol (recovering from simulated terrain collision with `unstuck_jump_fly` and collecting all 3 targets), the map walk, the free flight, and the menu chain, and exits with status `0`.
   - `./aliceloop doctor` outputs a clean diagnostic table.

---

## 8. AliceLoop as a MaaFramework Extension (pipeline path)

This section describes the code in `pkg/maaext`, `pkg/node`, `pkg/bundle`, `pkg/resolver`, `pkg/agent` and `pkg/evidence` as implemented. Statements marked *unverified* have not been exercised.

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

Verified on this branch:

- `CGO_ENABLED=0` `go vet`, `go build ./cmd/aliceloop` (the binary links the binding) and `go test -c ./pkg/maaext` for `windows/amd64`, `darwin/arm64`, `darwin/amd64` and `linux/amd64`.
- `go test ./...` passes with no Maa libraries present: every test that needs the native runtime skips when `Runtime.Load` reports `ErrUnavailable` (or no CJK font is found).
- Custom components are registered only on a `maa.Resource`, which exists only after `Runtime.Load` succeeded; importing the packages loads nothing (the binding's package init creates purego callback trampolines only).
- `aliceloop runtime install` is unchanged and keeps installing the official release; `pkg/maaext` finds it with the same `FindLibrary` / `FindResource` as the legacy driver.
- Runtime behavior on Windows 11 with MaaFramework v5.14.3 (§8.9). macOS and Linux runtime loading is *unverified* (built only).

Requirements the binding imposes: Go ≥ 1.25 (the repository moved from 1.22), `purego` v0.11.1, all four libraries from one release, and on Windows `maa.WithLibDir` calls `SetDllDirectoryW` for the whole process, which is not restored on `maa.Release`.

**Decision: the binding replaces `pkg/bridge/maa`'s hand-rolled loader; on this branch it sits beside it.** The binding covers every symbol `api.go` binds (the PNG-encoded image buffer calls become raw image buffers) and adds the callback, detail and context APIs a hand-rolled loader would have to re-implement and re-verify against each Maa ABI. The old loader stays only because the legacy engine still drives targets through `maa.Driver`, whose Win32 path (elevated-helper split, native capture fallback) passed live ZZZ runs that cannot be re-verified without the game window. It is deleted with the legacy engine rather than ported (§9, M6); `installer.go` stays. New code must not call the old FFI.

### 8.3 Compile target: the bundle

A bundle is a [Maa resource bundle](https://github.com/MaaXYZ/MaaFramework/blob/main/docs/en_us/3.1-PipelineProtocol.md) directory with one AliceLoop file added:

~~~text
<bundle>/
  aliceloop.json         bundle.Bundle — the source the pipeline is generated from
  pipeline/<name>.json   Maa pipeline v2, generated by Bundle.MaaPipeline (never edited by hand)
  image/...              templates (attachments of kind image)
  routes/..., map/...    other attachments
~~~

`bundle.Bundle` is what the compiler targets. It holds the entry node, a **list** of nodes (not a map, so a strict JSON schema can describe it), the screen catalog, bundle-level `avoid` labels and the attachment manifest. Each node has one `recognition` and one `action`, each a `type` plus exactly the parameter block that type needs; `next` / `on_error` entries carry `jump_back` and `anchor`; timing fields map to Maa's `timeout`, `rate_limit`, `pre_delay`, `post_delay`, `max_hit`. Recognition types are Maa's `DirectHit`, `OCR`, `TemplateMatch`, `FeatureMatch`, `ColorMatch`, `And`, `Or` and the AliceLoop recognitions; action types are Maa's `DoNothing`, `Click`, `LongPress`, `Swipe`, `Scroll`, `ClickKey`, `LongPressKey`, `KeyDown` (always `auto_up`), `KeyUp`, `InputText`, `StopTask` and the AliceLoop actions. Maa's `Command` and `Shell` are deliberately absent: compiled data never starts a process. The structured-compile work generates its JSON schema from these Go types; optional blocks are pointers.

`Bundle.Validate` checks names, every reference (next, on_error, And/Or, targets, readings, decide candidates, reflexes, route attachments, screen signatures), one parameter block per type, each custom node's own validation, attachment kinds, clean relative paths and SHA-256 digests, and the static avoid rule: a `Click`/`LongPress` on OCR whose `expected` pattern matches an avoided label is refused, and so is a click on unconstrained OCR while avoid labels exist. Bundle-level avoid labels are also merged into every `AliceRequire` for the runtime check. `bundle.Load` verifies every attachment digest and refuses a pipeline file that differs from the one generated from `aliceloop.json`.

| Attachment kind | Content |
| --- | --- |
| `image` | a template under `image/` |
| `world_map`, `map_features` | a world map image and precomputed features, for map/minimap localization (no consumer yet; Maa cannot use precomputed features, §8.8) |
| `route` | a `node.Route`: ordered absolute waypoints with `move` and an arrival `action` node, optionally in a named `frame` |
| `map_frame` | a `node.MapFrame`: how route coordinates map onto a `world_map` image (origin pixel, pixels per unit, y axis down or up), so routes imported from another tool and a map localizer share one space |
| `key_bindings` | the game's key bindings (no consumer yet) |

There is no attachment kind for recorded input.

`aliceloop import bettergi` produces route and map_frame attachments from BetterGI's Genshin data as an attachment pack (`manifest.json` lists bundle attachments plus external files such as the world map, which a pack never contains); see [bettergi_import.md](bettergi_import.md).

### 8.4 The node-type set

All parameters are JSON objects decoded strictly (unknown fields are errors) and validated before anything runs; the types live in `pkg/node` and need no native library. A **reading** names an ordinary recognition node of the bundle and a kind: `text` (the joined OCR texts of the node's filtered results in reading order), `number` (the same text, which must be one complete ASCII decimal `[+-]?digits[.digits]`, ≤128 characters) or `presence` (`present` when the node hits). Conditions are the legacy engine's `recipe.Condition` grammar with its input-guard rules: positive current evidence on every satisfying path, no history, empty or negative-only predicates, and unknown never counts as evidence.

| Node | Kind | What it adds to Maa | Per-game data it needs | Maa already covers |
| --- | --- | --- | --- | --- |
| `AliceScreen` | recognition | Classifies the frame against the screen catalog: exactly one signature hit names the screen, none is `unknown` (a real state that may be expected), several are `ambiguous` (never matches). One classification per identical frame is reused across the `next` list. | Screen catalog: screen names and their signature nodes | The signature recognitions themselves (OCR, TemplateMatch, And/Or) |
| `AliceCompare` | recognition | Strict exact-decimal comparison (`eq ne lt lte gt gte`) of two number readings, or a reading and a decimal constant, on the frame Maa is judging. A missing or malformed number misses, so a `gte`/`lt` pair both miss and `on_error` runs. | Number reading nodes (OCR with ROI and `expected`) | Reading the text; text matching via `expected` |
| `AliceHeading` | recognition | Reads the facing a HUD marker shows (a minimap's player arrow) as whole degrees clockwise from up: the pixels of the marker's colour inside the ROI, their centroid and their apex. The hit's text is the degree, so a number reading can gate a camera turn (`AliceRequire` `move`). Too few or too many marker pixels miss. | The marker's ROI and colour range | ColorMatch counts pixels but has no direction |
| `AliceBearing` | recognition | Geometry between two things on the frame: from the first box of one node to the first box of another, the compass bearing (degrees clockwise from up, for a north-up map), the distance in pixels, or the signed turn from a facing node's heading to that bearing. The hit's text is the chosen number, so compare bands can pick a camera step. | Two recognition nodes (a map's player marker, an icon) and, for a turn, a heading node | — (pipelines have no geometry) |
| `AliceDecide` | recognition (optional) | Runs each candidate's own recognition; zero eligible misses, one is chosen locally, two or more go to the decider (`pkg/decider`), then `OverrideNext` narrows this node's `next` to the choice. No model call unless several candidates are eligible. | Candidate nodes with descriptions; optional rules text | First-hit-wins `next` order for mutually exclusive candidates |
| `AliceRequire` | action | Captures a fresh frame, observes every reading on it, evaluates the guard, requires exactly one target box, refuses avoided labels on or overlapping it, then clicks the box center or taps a key via `RunActionDirect`; with `hold_ms` (1–10000, a key only) the key is held that long through the driver's finite `KeyHold` (Maa's `LongPressKey` for Maa's own controllers), with nothing observed while it is down. `move` (`dx`, `dy`, within ±4000) sends one relative mouse movement instead (a camera turn), and `macro` (1–40 key taps, holds and released-key waits, at most 20 s: one rotation of a four-character party) one timed key sequence: the session's driver runs it with its own timing (the console's retained controller runs a timed segment as one run; the `Foreground` wrapper forwards it, which it did not until 2026-10-27, when every step took the console's round trip and a rotation planned at 11 s took 20 s live), or Maa's key actions with local waits. Alone a macro is blind like a hold: the guard before it and the next fresh frame after it are the checks. An *observed* macro runs its keys in their own goroutine through the session's driver while Maa's callback thread captures fresh frames and runs the bundle's recognitions on them: `watch` lists nodes checked on every frame while it runs and between its repeats (a hit stops the macro, or with `key` taps that key at once, a reflex such as a parry on a flash, once per `cooldown_ms`); `repeat` runs it up to 60 times with a fresh frame between runs, so a fight's rotations follow one another without a pipeline round; a tapped key's `until` names a node that must hit on a later frame, the key tapped again every `retry_ms` and the macro failed after `until_ms` (a character switch verified on the HUD, as BetterGI's `Avatar.Switch` does); an `aim` step turns the camera toward the named node's box nearest the screen's centre line, `gain` units per pixel of offset per frame, until it is within `aim_tolerance` or `aim_ms` has passed (`aim_sweep` units with no box). The console runs one thing at a time, so its timed segments stay blind and the frames come between them; the native driver captures while keys are down (holds as down and up events around a local wait), so a reflex lands within a frame. The evidence records the runs, the frames, the interrupting node, reflex counts and aim offsets. The authorization frame is saved. False, unknown or ambiguous evidence fails the action (→ `on_error`) without input. | Readings (OCR/Template nodes), avoid labels | `Click` on the recognition box — but Maa clicks the box found before `pre_delay`, with no re-check |
| `AliceSnapshot` | action | On a fresh frame, records 1–16 number readings as exact decimals under an id. A failed capture keeps the earlier baseline. | Number readings | — (pipelines have no numeric state) |
| `AliceVerifyDelta` | action | On a fresh frame, checks `current − snapshot` equals a constant or `amount × factor × sign` from the snapshot (exact rationals). A mismatch or unknown reading fails closed; a verified snapshot is consumed and cannot verify again. | Number readings | — |
| `AliceNavigate` | action | One closed-loop leg inside the action while the pipeline waits: fresh capture → localizer → target → tracker (differential heading, chirality, stuck) → in-flight reflex → steering macro, until the last waypoint, with mandatory `max_steps` (1–5000) and `timeout_ms` caps and an optional `progress_timeout_ms`. Each waypoint's arrival action is a bundle node run as a sub-task. Reuses `pkg/nav` (`HUDCoords`, `Tracker`, `Ground`). | Route attachment; coordinate reading node; key bindings and initial gains (`controls`); reflex nodes; arrival action nodes | Key and mouse primitives; OCR for the coordinates; FeatureMatch/TemplateMatch for future localizers |
| `AliceResolve` | action | Hands a recognized blocker to the resolver chain (§8.6); succeeds when a resolver resolved it. | Blocker kind and reason | `on_error` routing and `[JumpBack]` return |

Parameter examples:

~~~json
{"expect": ["source"]}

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

{"localizer": {"kind": "hud_coords", "coords": {"name": "pos", "node": "Read.Coords", "kind": "text"}},
 "target": {"kind": "route_waypoint", "route": "patrol"},
 "controls": {"forward": "W", "jump": "SPACE", "yaw_px_per_degree": 4},
 "arrival_radius": 40, "stuck_threshold": 6, "stuck_observations": 2,
 "reflexes": ["Popup.Close"], "max_steps": 200, "timeout_ms": 240000, "progress_timeout_ms": 60000}

{"kind": "unknown_screen", "reason": "no menu step matched"}
~~~

`AliceNavigate` kinds in this build: localizer `hud_coords`, target `route_waypoint`, steering `ground`, waypoint move `walk`. The localizers `minimap` (minimap registered on the world map with FeatureMatch) and `map_marker`, the targets `map_poi` and `hud_marker`, `free_6dof` steering and other move modes are declared but fail validation with `ErrNotImplemented`, so a bundle needing them reports an engine gap instead of running a guessed substitute. `pkg/nav` already implements `HUDMarker`, `MapMarker`, `MapPOI` and `Free6DOF` for the legacy engine; wiring them into `RunLeg` is §9 M5.

The legacy `ui.path` "furthest visible label" rule needs no node: it is the order of one shared `next` list (later path steps first), with anchored OCR labels (`^圣遗物$` loses to `^圣遗物推荐$` because the latter comes first). `max_hit` bounds a label that keeps matching without progress, such as a page header equal to the button that opened it, after which the next list times out and `on_error` runs — Maa's equivalent of `no_change_repeats` for menus.

### 8.5 What Maa already covers

Nothing in this list is rebuilt by the pipeline path:

| Maa feature | Replaces in the legacy engine |
| --- | --- |
| `OCR` (`expected` regex, `replace`, `only_rec`, `color_filter`, `order_by`/`index`) | `ocr_text`, `ocr_number`, `screen_text` ROIs; `text_pattern` |
| `TemplateMatch` (methods 5/3/10001, `green_mask`, per-template thresholds) and 720p screenshot normalization | `pkg/bridge/ocr/template*.go` for unrotated templates (alpha masks become green masks) and `pkg/loop/templates.go` live scaling. Sessions default to raw captured pixels; `SessionOptions.ResizeScreenshots` selects Maa's 720p normalization for 720p templates (*unverified* with `DriverController`) |
| `FeatureMatch` (SIFT/KAZE/AKAZE/BRISK/ORB; scale and rotation invariant) | rotated-template search and map registration (*unverified* on game frames) |
| `ColorMatch` (RGB/HSV/GRAY ranges, `count`, `connected`) | `color` and `color_fraction` thresholds; `color_component` only partly (Maa's `connected` keeps the largest block, the legacy reader failed closed on several) |
| `NeuralNetworkDetect` / `Classify` | `yolo` ROIs |
| `And` / `Or` | `all` / `any` over recognitions |
| `Click`, `LongPress`, `Swipe`, `MultiSwipe`, `Scroll`, `ClickKey`, `LongPressKey`, `KeyDown` (`auto_up`), `KeyUp`, `InputText` | recipe step primitives |
| `[JumpBack]` next entries (Maa v5.1 replaced `interrupt` and `is_sub` with them) | reflexes and popup handlers between nodes |
| `on_error`, `timeout` (per next list), `rate_limit`, `max_hit`, `anchor`, `inverse`, `pre/post_wait_freezes` | escalation routing, stage timeouts, tick interval, no-change bounds, waits for a stable screen |

### 8.6 Resolver chain

`pkg/resolver` replaces `needs_user`. A `Resolver` answers a `Blocker` (kind, node, classified screen, reason, frame) with `Resolved`, `NotMine` or `Failed`, plus detail kept as evidence. `Chain{Resolvers, Last}` tries the resolvers in order and then `Last`; the first `Resolved` or `Failed` ends it, a resolver error counts as `Failed`, cancellation stops it at once, and a nil `Last` is `Stop` (fail immediately), so an unhandled blocker cannot wait forever. The last resolver is configurable:

- **`Pause` (default for `AliceResolve` when the session configures none):** notifies — an evidence event `resolver.notice`, the session's `Notify` sinks (`LogNotifier` for the CLI and console log; the hook where a push notification will attach) — then polls fresh frames every 2 s. It resolves when the classified screen changes to another known screen or, without a usable classification, when a 32×18 luminance grid differs from the blocker's frame by more than 0.08 on average; it never presses anything, and fails after 30 minutes (the run's wall cap still applies).
- **`Stop`:** for unattended runs and tests.

No captcha solver exists; resolvers for specific blockers are supplied by the owner and placed before the last one. In a pipeline, a blocker is reached through `on_error` (a `DirectHit` node whose action is `AliceResolve` and whose `next` returns to the interrupted chain) or through a `[JumpBack]` entry whose recognition is `AliceScreen` expecting the blocker screen or `unknown`. A resolved `[JumpBack]` handler returns to its parent; Maa does not jump back on the `on_error` path, which is why the `on_error` handler names its continuation explicitly. The legacy planner recovery (`pkg/planner/recovery.go`) is not part of the chain; a model-backed resolver would be one more `Resolver` behind the spend guard (not implemented).

### 8.7 Outer loop and evidence

~~~text
task book + attachments ──compile──▶ bundle dir ──bundle.Load──▶ run (Maa Tasker) ──▶ evidence
        ▲                                                                       │
        └────────── data repair ◀── classify: task_book_fact | attachment | engine_gap ──▶ stop and report
~~~

`agent.Loop` sequences four interfaces — `Compiler`, `Runner`, `Classifier`, `Repairer` — and enforces mandatory caps: dollars (read from the persistent `pkg/spend` ledger before every compile, run and repair; the loop's share is the charge since it started), wall time (one context for the whole loop) and attempts (1–50). A passing run ends it (`passed`); an `engine_gap` classification ends it with that failure as the owner's report and no repair; a task-book or attachment failure is repaired as data — a replaced task book text or replaced attachments, never code — and fed to the next compile with the previous bundle. A repair must answer the class it was asked for.

`RuleClassifier` decides without a model: `ErrNotImplemented`, unknown node types and controller operations a driver does not support are engine gaps; two eligible decide candidates with no decider is a task-book fact (the book does not say which the owner wants); everything else defaults to an attachment problem. A model-backed classifier, repairer and the bundle-emitting compiler are not implemented here; the loop is tested with scripted ones.

**Run identity and layout.** A run id is the UTC start time plus 32 random bits, `20261026T224600Z-3f9a1c2e`; it names both directories of an attempt:

~~~text
~/.aliceloop/runs/<task>/<run id>/      evidence (created exclusively, never reused)
  run.json       attempt, task, bundle path, report, classified failure, spend, times (`bundle run`: the report)
  events.jsonl   AliceLoop node events and Maa recognition/action/next events, in order
  frames/        frames AliceLoop nodes judged: authorizations, snapshots, deltas, blockers, the last leg frame
  maa/           Maa's log directory (maafw.log; recognition drawings when SaveDraw is set)
  task.json      Maa's task detail: each executed node with its recognition and action detail
  spend.json     the ledger snapshot before and after the run (when a ledger is configured)
  repair.json    the repair proposed after this attempt
~/.aliceloop/bundles/<task>/<run id>/   the bundle compiled for that attempt
~~~

Maa's log directory is process-global and its file stays open, so a session points it at the run directory and moves it to `$TMP/aliceloop-maa-log` on close; one process runs one pipeline at a time.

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
| Pipelines have no numeric state | No before/after evidence | `node.Store` (in memory: snapshots do not survive a process restart, unlike the legacy checkpoint) |
| OCR `expected` cannot exclude text | An avoided label can be clicked if a pattern matches it | Static check in `Bundle.Validate` plus the runtime check in `AliceRequire`; a Maa `Click` on a merged OCR line that also contains an avoided label remains possible, so consequential clicks use `AliceRequire` |
| The pipeline is blocked inside a custom action | `[JumpBack]` handlers cannot fire during a navigation leg | `AliceNavigate` runs its `reflexes` itself between steps |
| OCR detection can split one HUD line and misread at the cut (observed: `X1512Y1068 3Z1040`) | A coordinate parse error fails the leg | Data: recognition-only OCR (`only_rec`) over the exact HUD rectangle |
| `AliceScreen` runs every signature per frame | Cost grows with the catalog | Per-frame reuse; whether Maa caches OCR across nodes on one image is *unverified* |
| No uniqueness check in `ColorMatch`, no alpha masks or rotation search in `TemplateMatch` | Legacy color-component, alpha-mask and rotated-template recipes do not map 1:1 | FeatureMatch or green masks; a custom recognition only if a game needs it (an engine gap until then) |
| `FeatureMatch` re-detects keypoints in both images on every call and cannot use a precomputed world-map feature database | A minimap fix costs about 161 ms in a block around the previous fix, but relocalizing a lost player over a large map costs seconds (7.5 s at 4096², FeatureMatch spike) | Search a block around the last fix or a coarse region hint; a precomputed-feature matcher would be custom feature code outside Maa (engine gap until a game needs it) |
| Maa's record/replay controllers | Recorded input | Not used; forbidden |
| Maa retries a failed screencap at once until the node times out | A driver failing fast is called thousands of times; against the console adapter (one connection per call) this exhausted the local ports (15k TIME_WAIT, 2026-10-27) | `DriverController.Screencap` waits 200 ms after a failure |
| Windows grants the foreground only to the process that received the last input event, elevated or not | A retained elevated helper refuses foreground clicks and keys once the owner switched windows | `bundle run --controller-url` activates the game before each input (`win32.Foreground`: synthetic Alt tap to the current foreground window, then `SetForegroundWindow`); the game must be allowed to come to the front during a run |
| The console adapter runs one bounded legacy recipe per primitive | 323–382 ms per screencap through the retained helper (one WebSocket and several HTTP calls each) | Enough for menus; combat reflexes need a long-lived pipeline process that owns the helper itself (`bundle serve`, not built) |
| The console adapter has no held keys (`KeyToggle`), so Maa's `KeyDown`/`LongPressKey` and held-button drags fail | The ZZZ combo runs as taps (about 10 s per gated iteration, enough for 基础材料模拟 at S rank); a drag of the handbook's card list does not scroll | Taps; the card list scrolls with `Scroll` (wheel). Finite holds (walking, a charged attack) are `AliceRequire` with `hold_ms`, sent as the console's `key_hold` (2026-10-27, offline only). A hold that ends on an observation needs `bundle serve` or a `KeyToggle` in the adapter |
| Every console primitive is bounded to about 15 s, and the console connects its target (Windows' permission prompt for an elevated game) inside the first primitive | The first capture was cancelled while the prompt was up and Maa's retry started another one: 15 prompts queued in four minutes (Genshin, 2026-10-27) | `bundle run --controller-url` waits for one capture bounded only by `--timeout` (`console.Driver.WaitConnected`) before Maa's first screencap, and restores a minimized game window first (a capture-only run sends no input that would). A prompt left unanswered was declined about two minutes after it appeared (30 times on 2026-10-27), so the first run still needs the owner at the PC |
| A `bundle run` that ends on its `--timeout` while a console capture is in flight cancels it (`maa: object has an active call`) | The retained elevated helper exited with that run (Genshin, 2026-10-27, 13:09 JST), and the next run needed a new permission prompt | Not fixed: through the console use entries that end themselves; an `Observe` that loops until the deadline is for direct controllers only |

### 8.9 Verification status

Verified on Windows 11 with MaaFramework v5.14.3 and its OCR bundle, offline, at $0:

- `TestMenuChainRunsThroughMaaTasker` — the selftest's menu chain 角色 → 圣遗物 → 圣遗物推荐 → 来源 → 传送 drawn with a system CJK font, read by Maa's OCR, driven by Maa's Tasker through `DriverController`: five taps, the resin purchase never visited, one ranked `AliceDecide` decision, the teleport authorized by `AliceRequire` and its frame saved.
- `TestMenuChainRefusesAnAmbiguousTeleport` — two 传送 buttons: `AliceRequire` refuses, `on_error` → `AliceResolve` → `Stop`, nothing teleports.
- `TestSpendingNodesVerifyTheExactChangeThroughMaa` — `AliceCompare` gates a purchase, `AliceSnapshot` records exact decimals, `AliceRequire` taps 购买, `AliceVerifyDelta` verifies −160; a receipt showing the wrong balance fails closed.
- `TestNavigateLegRunsInsideOneMaaAction` — one `AliceNavigate` action drives the simulator's 3D patrol from OCR coordinates: three waypoints, the obstacle detected as stuck and jumped, arrival sub-tasks, 14 steps.
- `TestAgentLoopRepairsAWrongSignatureThroughMaa` — the whole outer loop: a wrong screen signature fails, is classified `attachment`, a scripted repair is applied, and the rerun resumes from the page the game was left on and passes.
- CGO-free unit tests of every node type, the leg core against the simulator, the bundle format, the resolver chain, the loop's caps and the evidence layout.
- `go test -race ./...` with cgo enabled runs the same Maa Tasker tests under the race detector with no races reported.

Verified live on 2026-10-27 against Zenless Zone Zero (CN PC client, elevated, 1280×720 client) through `bundle run --controller-url` and one `serve --keep-connected` console, after a single UAC approval, with no model configured:

- Maa's Tasker captures through `DriverController` over the console adapter and the retained elevated helper, 326–354 ms per screencap.
- `examples/zzz_daily_bundle` entry `Handbook`: title → login event → monthly-card claim → city → F2 → handbook, every input an `AliceRequire` on a fresh frame (`DirectHit` readings serve fixed points: Maa returns the ROI as the box).
- Entry `Coffee`: `AliceSnapshot` battery 240 → 前往 → F on the barista → 汀曼特调 → 获得 confirmed → `AliceVerifyDelta` battery 320, delta exactly 80 ([zzz_daily.md](zzz_daily.md#pipeline-bundle-2026-10-27)).
- The whole daily, 08:18–10:24 JST on the same console: entries `Video` (promoter, 推荐上架, 开始营业 gated on three ColorMatch theme tabs), `Lottery` (one free snack box), `Coffee` (320 → 400 verified), `Rewards` (four claimed checks by ColorMatch) and `Combat` (four runs of the 丁尼 template; 300 → 200, 200 → 100, 101 → 1 verified by `AliceVerifyDelta`, the battery/cost ratio read by two crops that must agree through `AliceCompare`; finished on an observed 1). Reruns skipped every stage on observed evidence; completed cards are found by wheel `Scroll`.
- `AliceScreen` classified every judged frame as the expected screen or `unknown` (loading, an unrecognized greeting); no frame was misclassified or ambiguous.

The native tests skip without the runtime, so CI (no Maa) does not execute them. *Unverified:* macOS and Linux runtime loading; Maa's own Win32 and ADB controllers and `--native` on a real window or device; OCR latency under load; reflex latency under Maa's `rate_limit`.

---

## 9. Migration Plan

Each step lands separately and shrinks the legacy engine. Steps that touch a game need an owner-approved live run before the next deletion.

| Step | Work | Files |
| --- | --- | --- |
| M1 (done, this branch) | Binding, custom nodes, bundle format, resolver chain, outer loop, evidence, `bundle check/run`, `doctor` binding check | `pkg/maaext`, `pkg/node`, `pkg/bundle`, `pkg/resolver`, `pkg/agent`, `pkg/evidence`, `cmd/aliceloop/bundle.go`, `go.mod`, CI |
| M2 | `compile` emits bundles: JSON schema from `pkg/bundle` types, `needs_user` removed from the compile protocol; an `agent.Compiler` over it; YAML output removed afterwards | `pkg/planner/compiler.go`, `schema_guide.go`, `pkg/transport`, `pkg/clarify`, `cmd/aliceloop/compile.go` (structured-compile session) |
| M3 | Model-backed `agent.Classifier` / `agent.Repairer` behind the spend guard; optional planner-backed resolver | `pkg/agent`, `pkg/planner` |
| M4 (started: ZZZ full daily live, 2026-10-27) | Port the live-verified tasks to bundles and verify live: the ZZZ daily first (fixed coordinates, no walking), then Genshin menus. Stages become nodes; `ui.path` becomes ordered `next`; `tap_text.require` becomes `AliceRequire`; `snapshot`/`verify_delta` become nodes; reflexes become `[JumpBack]` ColorMatch nodes; anomalies become `AliceScreen` + `AliceResolve` | `examples/zzz_daily*.alice.yaml`, `docs/zzz_daily*.md`, `examples/genshin_daily.txt` |
| M5 | Navigation localizers on Maa. `minimap`: the FeatureMatch spike's `nav.Minimap` with its `FeatureMatcher` implemented on the binding — the masked minimap crop is the template, delivered each frame with `Context.OverrideImage` (file templates are cached stale), matched with `RunRecognitionDirect(FeatureMatch)` on a block of the `world_map` attachment around the previous fix, in the route's `map_frame`; measured 52/52 fixes, median 1.6 px, about 161 ms per fix on saved Genshin frames (no live run, no real pre-baked map yet). Then `map_marker`/`map_poi` with pipeline nodes that open and close the map, `hud_marker` via `nav.HUDMarker`, `free_6dof`. The spike's additions to the hand-rolled FFI (`pkg/bridge/maa/feature_match.go`) move to the binding | `pkg/node/leg.go`, `pkg/node/navigate.go`, `pkg/maaext/navigate.go`, `pkg/nav/minimap.go` |
| M6 | Delete the legacy engine once M4/M5 pass live (one commit per group) | see below |

M6 deletion groups, in order:

1. **Template matcher and the 2026-10-26 sampling/occlusion patches**, once Maa `TemplateMatch`/`FeatureMatch` pass on the saved live frames: `pkg/bridge/ocr/template.go`, `template_masked.go`, `template_scale.go`, `template_matches.go`, `template_phase.go`, `template_half_pixel.go`, `template_refine.go`, `template_occlusion.go`, `template_occluder_support.go` and their tests; `pkg/loop/template_sampling.go`, `templates.go` (live template scaling, replaced by Maa's 720p screenshot normalization), `map_occlusion.go`, `map_evidence.go`; `pkg/nav/map_registration.go`; `pkg/recipe/map_occlusion.go`.
2. **UI geometry readers** (square/circle selectors, key-hint focus), which Maa lacks: port one as a custom recognition only if a bundle needs it, otherwise delete `pkg/bridge/ocr/circles.go`, `controls.go`, `key_hints.go`, `pkg/nav/ui_*.go`, `pkg/loop/ui*.go`, `pkg/recipe/ui*.go`, `pkg/decider/ui.go`.
3. **Color and motion readers** replaced by `ColorMatch` and wait-freezes: `pkg/bridge/ocr/color_measure.go`, `color_component*.go`, `motion.go`; `pkg/loop/color_*.go`, `motion.go`; `pkg/recipe/color*.go`. `pkg/bridge/ocr/recognizer.go` (paid vision OCR fallback) goes with them.
4. **The tick engine**: `pkg/loop` (selftest scenarios move to bundle tests), `pkg/blackboard`, `pkg/actuator/runner.go` (keep `humanizer.go` if `DriverController` gains humanized input), `pkg/planner/recovery.go`, and `pkg/recipe` except the condition grammar — `condition.go`, `compare.go`, `input_guard.go`, `snapshot.go` and the strict matcher in `repeat.go` move to a small `pkg/cond`; `Controls`, `Waypoint`, `Point`, `Step` and `Choice` move to `pkg/nav` and `pkg/decider`.
5. **The hand-rolled Maa FFI and the old console adapter**: `pkg/bridge/maa/api.go`, `loader.go`, `loader_unix.go`, `loader_windows.go`, `driver.go`, `local_ocr.go` and their tests (keep `installer.go`); `pkg/bridge/console` once `serve` keeps a Maa session instead; `internal/webui` switches to pipeline runs and their `events.jsonl`.

Size today: the legacy engine is about 14,000 non-test lines (`pkg/loop` 5.6k, `pkg/recipe` 3.2k, `pkg/bridge/ocr` 2.5k, the Maa FFI 0.7k, `pkg/bridge/console` 0.8k, `pkg/actuator` 0.6k, `pkg/blackboard` 0.3k) with about 15,000 lines of tests; the pipeline path added about 4,500 non-test lines.
