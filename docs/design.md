# AliceLoop (`portwatcher/aliceloop`) — Architecture & Implementation Design

> **Slogan:** General low latency complex task actor framework based on llm  
> **Domain:** `aliceloop.com`  
> **Repository:** `github.com/portwatcher/aliceloop`

---

## 1. Objective & Goal for Autonomous Implementation

Build **AliceLoop**, a cross-platform, zero-CGO (`CGO_ENABLED=0`), single-binary Actor framework written in Go that automates complex, repetitive tasks in both **2D/3D Android games (via USB or LAN ADB)** and **Windows Native PC applications/games (via Win32 window capture & input injection)**.

AliceLoop implements a **Fast/Slow Dual-System Embodied AI Architecture**:
- **System 2 (Slow Planner - LLM API):** Compiles natural language task descriptions and raw coordinate lists into structured recipes (`.alice.yaml`), manages dynamic context, and resolves unexpected UI popups, captchas, or deadlocks using multimodal vision.
- **System 1 (Tactical Decider - OpenAI Decisions / Jev-compatible API / Local Logprobs):** Ranks eligible semantic macro-actions (`Choices`) using a bounded structured state slice and optional screenshot. Cloud latency is measured, not guaranteed to fit a combat reaction window. Deterministic reflexes and single eligible actions execute locally.
- **Perception & Actuation Layer (MaaFramework + Native Drivers):** Performs high-frequency screen capture, ROI-based OCR (reading 3D coordinates `(X, Y, Z)` and interaction prompts like `[F] Open`), template matching, differential heading calculation, and humanized Bézier curve input injection.

When this implementation goal is complete, running `go build ./cmd/aliceloop` MUST produce a working `aliceloop` (or `aliceloop.exe`) binary that passes all unit tests (`go test ./...`), passes end-to-end closed-loop self-tests (`./aliceloop selftest`), and can immediately attach to a real Android ADB device or Windows native window.

---

## 2. Core Technical Constraints

1. **Language & Build:** Go 1.22+ with **`CGO_ENABLED=0`**. Must compile cleanly on `darwin/arm64`, `darwin/amd64`, `windows/amd64`, and `linux/amd64` without requiring a C/C++ compiler toolchain.
2. **Dynamic Library Loading (`purego` / Lazy DLL):**
   - Integration with `MaaFramework` (`MaaFramework.dll` on Windows, `libMaaFramework.dylib` on macOS, `libMaaFramework.so` on Linux) MUST use dynamic runtime loading (`github.com/ebitengine/purego` on Unix/macOS and `syscall.NewLazyDLL` on Windows) so the binary builds and runs even when `MaaFramework` shared libraries are not yet present on disk.
   - Include a built-in `aliceloop runtime install` command that downloads the official `MaaXYZ/MaaFramework` release archive for the current OS/Arch into `~/.aliceloop/runtime/`.
3. **Zero-Dependency Native Fallback Drivers:**
   - In addition to the `maa` driver, AliceLoop MUST include built-in, zero-dependency native drivers:
     - **`adb` native driver:** Uses the `adb` CLI / socket protocol (`exec-out screencap -p`, `shell input tap/swipe/keyevent/text`) so Android USB and LAN ADB targets work out-of-the-box on macOS and Windows.
     - **`win32` native driver:** Uses pure-Go Windows API calls (`user32.dll`, `gdi32.dll` via `syscall.NewLazyDLL` behind `//go:build windows`, with clean no-op stubs on `!windows`) for `FindWindowW`, `GetWindowRect`, `PrintWindow`/`BitBlt` screen capture, `SendInput`, and `PostMessageW`.
     - **`sim` driver:** A deterministic in-memory 3D world + UI simulator used by `aliceloop selftest` to verify 3D differential coordinate navigation, obstacle unstuck logic, OCR parsing, and Jev probability ranking without hardware attached.
4. **Embedded Web UI (`//go:embed`):**
   - Bundle a clean, single-page real-time dashboard inside the binary using Go's `embed` package. Serving `aliceloop serve` or `aliceloop run --ui` opens `http://127.0.0.1:7788` displaying live screen frames, Blackboard telemetry (`X, Y, Z`, heading angle, nearest waypoint), live Jev choice probability bars, and Actor logs over WebSocket.

---

## 3. Repository Directory Structure

~~~text
portwatcher/aliceloop/
├── cmd/
│   └── aliceloop/
│       └── main.go                  # CLI entrypoint (run, compile, serve, doctor, runtime, selftest)
├── pkg/
│   ├── config/
│   │   └── config.go                # Global config (~/.aliceloop/config.yaml & env vars)
│   ├── recipe/
│   │   ├── schema.go                # .alice.yaml data structures & validation
│   │   └── loader.go                # YAML/JSON parser & state persistence
│   ├── actor/
│   │   ├── bus.go                   # Typed publish/subscribe EventBus & Actor Mailbox runtime
│   │   └── supervisor.go            # Actor lifecycle orchestration & panic recovery
│   ├── blackboard/
│   │   ├── state.go                 # Thread-safe WorldState Blackboard
│   │   ├── spatial.go               # 3D Waypoint KD-tree/nearest search, Differential Heading math
│   │   └── coord_parser.go          # Robust regex/OCR parser for (X, Y, Z) coordinates
│   ├── bridge/
│   │   ├── driver.go                # Unified TargetDriver & OCRRecognizer interfaces
│   │   ├── maa/
│   │   │   ├── loader_unix.go       # //go:build !windows — purego dlopen wrapper for MaaFramework
│   │   │   ├── loader_windows.go    # //go:build windows — LazyDLL wrapper for MaaFramework.dll
│   │   │   ├── driver.go            # MaaAdbController / MaaWin32Controller / MaaTasker OCR wrapper
│   │   │   └── installer.go         # Downloads MaaFramework release assets to ~/.aliceloop/runtime
│   │   ├── adb/
│   │   │   └── driver.go            # Native USB & LAN ADB controller (screencap, tap, swipe, keyevent)
│   │   ├── win32/
│   │   │   ├── driver_windows.go    # //go:build windows — Win32 HWND capture & SendInput/PostMessage
│   │   │   └── driver_stub.go       # //go:build !windows — Cross-platform stub
│   │   ├── ocr/
│   │   │   └── recognizer.go        # Pluggable OCR: MaaOCR -> OpenAI Vision OCR -> Regex SimOCR
│   │   └── sim/
│   │       └── driver.go            # Built-in 3D coordinate & UI simulator for selftest
│   ├── clarify/
│   │   ├── clarify.go               # Planner question/answer types, scripted answers
│   │   ├── console.go               # Terminal prompt for compile
│   │   └── broker.go                # Blocking hand-off to the web console
│   ├── decider/
│   │   ├── decider.go               # TacticalDecider interface & ScoredChoice types
│   │   ├── jev_cloud.go             # TypeSafe Jev API client (State + Choices -> Probabilities)
│   │   ├── openai_logprobs.go       # Self-hosted/Cloud OpenAI-compatible 1-token Logprobs ranker
│   │   └── heuristic.go             # Offline deterministic fallback ranker for testing
│   ├── planner/
│   │   ├── compiler.go              # Natural language + coordinate dump -> .alice.yaml compiler
│   │   └── recovery.go              # Slow LLM multimodal exception & Captcha resolver
│   └── actuator/
│       ├── humanizer.go             # Cubic Bézier curve generator + Gaussian timing/spatial jitter
│       └── runner.go                # Macro-action primitive executor (tap, swipe, key_seq, turn, spiral)
├── internal/
│   └── webui/
│       ├── server.go                # HTTP + WebSocket telemetry & MJPEG/PNG frame server
│       └── static/
│           └── index.html           # Embedded dark-mode dashboard (no external build step required)
├── examples/
│   ├── aion2_gathering.alice.yaml   # Example: 3D MMO coordinate patrol, flight gauge & chest opening
│   ├── gacha_daily.alice.yaml       # Example: 2D/3D mobile ADB UI navigation & combat rotation macro
│   └── zzz_daily_battery.alice.yaml # Example: Zenless Zone Zero daily battery clear with reactive parries
├── design.md
├── go.mod
└── README.md
~~~

---

## 4. Recipe Specification (`.alice.yaml`)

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

---

## 5. Detailed Component Specifications & Algorithms

### 5.1 Spatial Blackboard & Differential Coordinate Navigation (`pkg/blackboard`)

Because 3D games move the character relative to the **camera's current heading** when `W` is pressed, static coordinates `(X, Y, Z)` from a single frame cannot tell the agent which way the camera is facing. AliceLoop solves this universally without reading game memory using **Differential Coordinate Probing**:

1. **Coordinate Extraction (`coord_parser.go`):**
   - Extract floating-point/integer tuples `(X, Y, Z)` or `(X, Y)` from raw OCR strings using regex `[-+]?\d+(?:\.\d+)?`.
   - Filter out single-frame OCR glitches: if `||P_now - P_prev|| > max_plausible_speed * dt`, mark reading as noisy and retain previous valid position for 1 tick.
2. **Differential Heading Vector (`spatial.go`):**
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
   - If the last action was a movement action (`move_forward_probe`, `turn_left`, `turn_right`) and $\Vert{}\vec{v}_{\text{move}}\Vert{} < \text{stuck\_threshold\_dist}$ for `stuck_ticks` consecutive ticks, set `Blackboard.IsStuck = true`. Reset `IsStuck = false` once displacement exceeds the threshold or after executing an `unstuck_*` action.
5. **Context Slicer (`BuildTacticalStateJSON`):**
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
  "roi_readings": {
    "center_prompt": "[F] Open Hidden Cube",
    "flight_gauge": "78"
  },
  "last_action": "move_forward_probe"
}
~~~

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

### 5.3 Humanized Actuator (`pkg/actuator`)

To prevent server-side behavioral entropy detection in games like *Aion 2*:
1. **Cubic Bézier Mouse / Swipe Trajectory (`humanizer.go`):**
   - Given a start point $P_0$ and target point $P_3$ (or relative camera delta $\Delta x, \Delta y$), generate two randomized control points $P_1, P_2$ offset perpendicularly from the straight line by $10\% \sim 25\%$ of the segment length.
   - Sample $N$ intermediate points along:
     $$B(t) = (1-t)^3 P_0 + 3(1-t)^2 t P_1 + 3(1-t) t^2 P_2 + t^3 P_3, \quad t \in [0, 1]$$
   - Add small Gaussian noise $\mathcal{N}(0, \sigma^2)$ to click coordinates and $\pm 8\%$ timing jitter to `duration_ms` and `interval_ms`.
2. **Primitive Execution (`runner.go`):**
   - Supports `tap` (x, y), `tap_text` (text, roi), `swipe` (x1, y1, x2, y2, duration_ms), `key_tap` (key, repeat, interval_ms), `key_hold` (key, duration_ms), `key_down` (key), `key_up` (key), `mouse_click` (key, repeat, interval_ms), `mouse_hold` (key, duration_ms), `mouse_down` (key, default LMB), `mouse_up` (key, default LMB), `mouse_move_rel` (dx, dy, duration_ms), `wheel` (dy, optional x and y, interval_ms), `wait` (duration_ms), and `text` (text). Keys and mouse buttons pressed via `key_down`/`mouse_down` are automatically released on macro completion, timeout, or interruption.
   - **Conditional hold.** A press ends on an observation rather than a duration by pairing `mouse_down` (or `key_down`) with a `wait_until` and the matching release: `mouse_down LMB` → `wait_until {roi: charge_bar_top, not_empty: true}` → `mouse_up LMB` holds a charged attack until a color ROI over the top of its charge bar fills. The press is tracked like any held key, so a timeout or reflex interrupt releases it before the loop observes again; `bridge.KeyToggle` drivers treat `LMB`/`RMB`/`MMB` as keys, and win32 sends them as `SendInput` button events.
   - **Wheel.** `wheel` turns `dy` notches, positive scrolling down (toward the user, as on a web page); Windows counts the opposite direction as positive, and the driver and the recorder flip the sign. The runner sends one notch per driver call, with `interval_ms` (humanized unless `timing: exact`) and interrupt checks between notches, because games often apply one step per wheel message. Drivers opt in through `bridge.WheelInput`: win32 focuses the window, moves the cursor to `x`,`y` when given, and sends `MOUSEEVENTF_WHEEL` events (through the elevated helper when the target needs it); ADB and Maa ADB swipe 120 pixels per notch from `x`,`y`, so an Android recipe's `wheel` must name a position. Raw Input recordings accumulate high-resolution wheel deltas into whole notches and compile runs of one direction into one `wheel` step whose `interval_ms` spreads the notches over the recorded span.
   - Synchronous interrupt checks run between steps and inside waits, repeated-click intervals, and toggle-capable holds. A 50ms wait polling interval excludes capture/OCR latency. Reflex macros cannot interrupt themselves; lazy conditions can reject absent color events before OCR. Optional color increases and choice cooldowns reduce repeated background triggers. Input telemetry does not establish game-confirmed parries.
   - `wait_until` confirms a recipe condition on fresh frames before a follow-up, with a required timeout. Timeout skips the remaining macro without recording completion, and releases held inputs. `timing: exact` disables random duration/interval jitter for charge-sensitive steps; blocking capture and host latency remain.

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
- **ADB Driver (`pkg/bridge/adb`):**
  - Connects to USB device or LAN IP (`adb connect HOST:PORT`).
  - Captures screen via `adb -s SERIAL exec-out screencap -p` and decodes PNG in memory.
  - Injects touch/keys via `adb -s SERIAL shell input tap/swipe/keyevent`.
- **Win32 Driver (`pkg/bridge/win32`):**
  - On Windows (`//go:build windows`), locates target window by partial title using `EnumWindows` + `GetWindowTextW`.
  - Captures window client area into an `image.RGBA` using `GetDC` + `CreateCompatibleDC` + `CreateCompatibleBitmap` + `PrintWindow` (with `PW_RENDERFULLCONTENT = 0x00000002` so DirectX/UE5 windows can be captured) + `GetDIBits`.
  - Sends keyboard scan codes and relative camera movement via `SendInput`, using the complete Windows `INPUT` union layout. Keyboard and camera actions require foreground focus. Key holds release on cancellation or focus loss, including through the elevated controller. Pointer clicks/swipes use `PostMessageW` (`WM_LBUTTONDOWN`/`WM_LBUTTONUP`/`WM_MOUSEMOVE`).
  - On non-Windows (`//go:build !windows`), compiles cleanly and returns a descriptive error if invoked directly.

### 5.5 Tapes, Checkpoints & Coordinate-Free Stuck Detection (`pkg/recipe/tape.go`, `pkg/planner/tape.go`, `pkg/loop/motion.go`)

Games such as Genshin Impact show no `(X, Y, Z)` HUD, so the differential navigation of §5.1 has no position to work from. The engine does not try to invent locomotion there, and it does not replay a recording blind either; a macro recorder would do that. It uses a **tape** as reference material:

- A tape is what a person (through `aliceloop record`, Windows Raw Input) or an earlier run (`run --trace`) did once, as an exact-timing input timeline, together with frames of the screen captured along the way and the readings the recipe's ROIs gave on each frame. Human input is recorded only while the target has focus; losing focus closes recorded holds, and the stop key works globally. Elevated targets use the same approved controller helper for Raw Input and capture, with a bounded event queue polled over the authenticated pipe; stopping drains final events and overflow fails recording. Presses are kept as `key_down`/`key_up` pairs so chords survive; presses under 80ms collapse to `key_tap`; wheel notches in one direction become one `wheel` step. Frames are stored downscaled beside the tape file.
- `aliceloop compile --tape` gives the planner the step timeline and up to twelve key frames (the first frame, the frame after each input, and the last, thinned by unchanged readings and low motion). The planner returns ordinary `stages`: each `until` is a **checkpoint**, an observation grounded in a key frame; each stage's one choice references a **segment** of the tape as `{action: tape, from: I, to: J}`, which the compiler expands into the recorded steps; each stage names the frame that showed its checkpoint, stored as `reference: {tape, frame, readings}`.
- The engine then runs a staged recipe it already understands. Arrival is the observed checkpoint, never elapsed time. A missed checkpoint is caught at that stage by escalation (§5.6), which shows the planner the reference frame next to the current screen.
- The recording's window size does not bind the run. The recorder notes whether the cursor was visible: a visible-cursor click is a menu action and becomes a `tap` at its client pixel (a drag a `swipe`, a wheel run keeps its position); a hidden-cursor click is combat or camera input and stays a button press. The compiler writes the tape's client size into `target.screen_width`/`screen_height`, so positions scale to whatever size the window has at run time, templates are rescaled to the live frame, and normalized ROI rects already follow the window. Only a change of aspect ratio needs new rects.

~~~yaml
perception:
  rois:
    center_prompt: {rect: [0.40, 0.45, 0.25, 0.15], type: ocr_text}
    minimap:       {rect: [0.02, 0.02, 0.14, 0.22], type: ocr_text}
    world:         {rect: [0.10, 0.20, 0.80, 0.60], type: motion}
navigation:
  motion_roi: world
  motion_stuck_threshold: 0.01
stages:
  - id: to_fountain
    until: {roi: minimap, contains: "喷泉"}
    reference: {tape: tapes/mondstadt_bench.tape.json, frame: tapes/mondstadt_bench.tape.frames/000007.png, readings: {minimap: "喷泉广场"}}
  - id: to_bench
    until: {roi: center_prompt, contains: "合成"}
    reference: {tape: tapes/mondstadt_bench.tape.json, frame: tapes/mondstadt_bench.tape.frames/000013.png, readings: {center_prompt: "F 合成"}}
escalation: {stage_timeout_ms: 20000, no_change_repeats: 3, unknown_screen_ms: 10000, max_per_stage: 2}
choices:
  - id: walk_to_fountain
    stage: to_fountain
    description: Segment 0–11 of the tape, from the gate waypoint
    moves: true
    steps: [{action: key_down, key: W, timing: exact}, {action: wait, duration_ms: 2300, timing: exact}, {action: mouse_move_rel, dx: -140, duration_ms: 160, timing: exact}, {action: key_up, key: W, timing: exact}]
  - id: unstuck_jump
    description: Jump when the view stops changing while walking
    reflex: true
    when: {roi: is_stuck, not_empty: true}
    steps: [{action: key_tap, key: SPACE}]
~~~

A `motion` ROI scores the mean luminance change inside its rectangle between consecutive observations. Stillness after a choice marked `moves: true`, for `stuck_ticks` observations, sets `is_stuck`, exposed as a synthetic reading so reflexes can guard on it. The same sample is taken between the steps of a moving macro, at most once per tick interval, so a blocked walk interrupts the hold rather than being noticed after it. Motion scores and the stuck flag are excluded from escalation's observation fingerprint.

### 5.6 Escalation (`pkg/loop/escalation.go`)

No model decides whether the run is stuck. Deterministic local triggers do, and the slow planner only answers, a bounded number of times:

| Trigger | Condition |
| --- | --- |
| anomaly | a configured `when` matches; `needs_user: true` stops immediately (captchas) |
| exception | the legacy `exception` ROI reads text |
| no change | the same choice executed `no_change_repeats` times with an identical observation before each |
| stage timeout | a stage, ordered task, or goal run exceeds `stage_timeout_ms` on the tick clock |
| unknown screen | no guarded choice or anomaly matched for `unknown_screen_ms` |

On a trigger the engine stops input, then calls the planner once with the problem, the stage, the last five actions, and, when the stage carries a `reference`, the tape frame and readings that showed its checkpoint, so the answer explains the difference rather than guessing. The accepted answers are a validated macro of at most eight short steps or `needs_user`. `max_per_stage` and `max_total` cap requests; the next trigger ends the run with its reason and the checkpoint intact. Motion scores and the stuck flag are excluded from the observation fingerprint, so a scrolling view is not mistaken for progress.

---

## 6. CLI Commands & User Workflow

Implement the following subcommands in `cmd/aliceloop/main.go`:

1. `aliceloop version` — Prints version, OS/Arch, and available drivers.
2. `aliceloop doctor` — Checks environment readiness:
   - Checks `adb` binary availability and lists connected USB/LAN Android devices.
   - Checks `MaaFramework` runtime status in `~/.aliceloop/runtime/`.
   - Checks configured LLM / Jev API keys (`ALICELOOP_API_KEY`, `ALICELOOP_BASE_URL`, `ALICELOOP_JEV_API_KEY`).
3. `aliceloop runtime install` — Resolves the latest `MaaXYZ/MaaFramework` GitHub release for the host OS/Arch (`MAA-macos-arm64`, `MAA-win-x86_64`, `MAA-linux-x86_64`) and downloads/extracts the dynamic libraries into `~/.aliceloop/runtime/`.
4. `aliceloop compile -i PROMPT_FILE -o OUTPUT_RECIPE_YAML` — Uses the Slow LLM Planner (`pkg/planner/compiler.go`) to convert a natural language task description + coordinate list into a validated `.alice.yaml` recipe.
   - `--base RECIPE_YAML` compiles only an action/observation patch, then merges it into the calibrated workflow before validation. Missing observations/bindings can be reported explicitly. Character-specific conditions, long holds, signal responses and follow-up confirmations belong in recipe data; the engine has no ZZZ-specific team policy. See [playstyle compilation](playstyles.md).
   - `--tape TAPE_JSON` attaches a reference recording (§5.5). The model receives the step timeline and key frames and returns stages whose checkpoints are observed; `{action: tape, from, to}` steps and integer `reference: {frame}` entries are expanded by the compiler. A tape cannot be combined with `--base`.
   - When a user is reachable (a terminal, or the web console), the planner may first return an `ask_user` question round; answers rejoin the same conversation for at most three rounds. `--answers FILE` scripts the answers and `--no-interactive` fails instead of prompting. The compiled recipe's `plan` is printed as the macro task tracker. See [planner questions](clarifier.md).
5. `aliceloop run RECIPE_YAML [--ui] [--max-ticks N] [--driver auto|maa|adb|win32|sim] [--trace TAPE_JSON]` — Starts the Actor loop (`--trace` keeps the executed inputs and every observed frame with its readings as a tape):
   - Initializes Blackboard, TargetDriver, TacticalDecider, and Actuator.
   - Optionally launches the embedded Web UI on `http://127.0.0.1:7788` when `--ui` is passed.
   - Runs perception $\to$ spatial differential update $\to$ decider probability ranking $\to$ humanized actuation until the recipe's completion condition or interruption. Coordinate-free `stages` advance only after observed `until` conditions, with checkpointed stage indexes and a fresh observation at each transition. Stage-scoped ROIs and title-anchored OCR support moving daily-task cards. `text_pattern` can reject ambiguous numeric OCR before conditions are evaluated.
6. `aliceloop serve [--port 7788] [--keep-connected]` — Starts the standalone Web Console allowing users to compile task descriptions (answering the planner's questions in the page), load recipes, follow the macro task tracker, inspect live WebSocket telemetry, and trigger runs from the browser. The optional flag retains one Windows controller bound to the same target window across runs; each run releases held input, and console shutdown closes the controller. The web server itself does not request elevation.
7. `aliceloop selftest` — Runs an end-to-end automated closed-loop simulation using `sim.Driver`:
   - Spawns a simulated 3D environment with 3 waypoints (`cube_altamia_01`, `cube_altamia_02`, `ore_mithril_01`), an obstacle that triggers `is_stuck` on tick 3, and synthetic HUD images containing rendered coordinate text `(X, Y, Z)` and `[F] Open` prompts.
   - Runs the full Actor pipeline (Perception $\to$ OCR Coordinate Parser $\to$ Differential Heading Calculation $\to$ Obstacle Unstuck $\to$ Decider Probability Ranking $\to$ Bézier Actuator) until all 3 waypoints are visited and collected.
   - Exits with code `0` and prints a detailed execution report if all waypoints are cleared within 40 ticks.
8. `aliceloop record -o TAPE_JSON --window TITLE [--recipe RECIPE_YAML] [--name NAME] [--anchor TEXT] [--stop-key F12] [--frame-ms 500] [--max-seconds 600]` — Windows only. Captures the target's foreground keyboard and mouse input through Raw Input while frames of the target window are stored every `--frame-ms` and after each input, with the recipe's ROI readings when one is given, until the global stop key. The result is a tape for `compile --tape` (§5.5); the recording never injects input and is never executed as a whole.

---

## 7. Verification & Acceptance Criteria (Definition of Done)

Before completing the goal, verify ALL of the following steps:

1. **Dependency & Build Check:**
   - `CGO_ENABLED=0 go build -o aliceloop ./cmd/aliceloop` succeeds with zero warnings or errors.
2. **Cross-Compilation Check:**
   - `CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -o aliceloop.exe ./cmd/aliceloop` succeeds.
   - `CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build -o aliceloop-darwin-arm64 ./cmd/aliceloop` succeeds.
3. **Unit Tests Check:**
   - `CGO_ENABLED=0 go test -v ./...` passes 100%, covering:
     - `pkg/blackboard`: Coordinate regex parsing, differential heading calculation ($\Delta X, \Delta Y \to \Delta \theta$), chirality auto-flip, and stuck detection.
     - `pkg/decider`: Softmax calibration over logprobs, Jev JSON payload serialization, and heuristic fallback ranking.
     - `pkg/actuator`: Cubic Bézier curve interpolation and Gaussian jitter bounds.
     - `pkg/recipe`: `.alice.yaml` parsing and validation of `examples/aion2_gathering.alice.yaml` and `examples/gacha_daily.alice.yaml`.
4. **End-to-End Closed-Loop Self-Test:**
   - `./aliceloop selftest` runs the 3D patrol & gathering scenario to completion, recovers from simulated terrain collision using `unstuck_jump_fly`, collects all 3 targets, and exits with status `0`.
   - `./aliceloop doctor` outputs a clean diagnostic table.
