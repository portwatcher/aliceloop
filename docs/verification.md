# Implementation verification

Verified on 2026-10-23 using Go 1.24.1 on macOS arm64.

| Check | Result |
| --- | --- |
| `CGO_ENABLED=0 go test -v ./...` | Passed; all ordinary tests and table cases; optional native test run separately |
| `CGO_ENABLED=0 go vet ./...` | Passed |
| `go test -race ./...` | Passed |
| `CGO_ENABLED=0 go build ./cmd/aliceloop` | Passed |
| Cross-build: Windows amd64 | Passed |
| Cross-build: macOS arm64 and amd64 | Passed |
| Cross-build: Linux amd64 | Passed |
| `aliceloop selftest` | All 3 targets collected in 14/40 ticks, with 2 blocked moves, 2 jumps, differential heading, probability ranking, Bézier execution, and final completion telemetry |
| `aliceloop doctor` | Passed; ADB installed, no device attached; absent runtime and model configuration reported without failure |
| Runtime installation | Official MaaFramework v5.14.3 macOS aarch64 release downloaded, checksum verified, extracted, and loaded in an isolated verification directory |
| Native Maa integration | Replay controller captured the original 80×60 frame; a real Maa/PaddleOCR model recognized `123`; stop/destroy lifecycle passed twice in one process |
| Browser console | Loaded simulation, started run, streamed frames/probabilities/coordinates/logs, completed with zero remaining targets; run/stop and origin restrictions also covered by HTTP/WebSocket tests |
| Provider contracts | Jev JSON request/score parsing, timeout fallback, OpenAI logprobs/letter fallback, recipe compilation, and recovery validation tested with local HTTP servers |

The native ABI verification exposed an asynchronous Maa tasker shutdown hazard; the implementation now waits for stop completion before destroying its objects. OCR spike tests also verify that a confirmed position discontinuity requires a fresh heading probe. Browser verification found and fixed final-state publication and a status-refresh loop.

No physical Android device or Windows window was available. Native Windows behavior is cross-compiled, not hardware-tested. No paid/model-service requests were made. Real hardware, game-specific capture/input support, and configured model quality remain deployment checks. Sample game recipes require target-specific coordinates and controls.

Temporary release archives, OCR models, verification logs, cross-build outputs, and preview servers are removed after verification.

## 2026-10-25: tapes, motion stuck detection, escalation

Verified on Windows 11 amd64 with Go 1.27.0: `CGO_ENABLED=0 go test ./...`, `go vet`, `go test -race ./...`, the CGO-free build, `selftest` (3/3 targets in 14/40 ticks), `doctor`, and the four cross-compilation targets all passed. Offline tests cover tape validation and round trips, key-frame selection, tape-to-recipe expansion and the frames sent to a stub planner, recovery requests carrying a stage's reference frame, motion scoring, `is_stuck` reflexes including one that interrupts a running hold, and every escalation trigger against a stub planner. `aliceloop record` was smoke-tested on the host against a desktop window by injecting `W`, `SPACE`, and the `F12` stop key: the tape held the two taps with their timings and the captured frames. No game window was driven and no model request was made; compiling a tape recorded inside a real game remains a deployment check.

Resize independence, same day: pointer clicks recorded with a visible cursor compile to positioned `tap`/`swipe` steps and wheel runs keep their position (unit tests), the tape's client size becomes the compiled recipe's reference size (tape compile test), and templates calibrated at the reference size match a half-size frame (engine test). A second recorder smoke test against the Character Map window with an injected click, two wheel notches, and a key produced `tap 112,89`, `wheel dy=2 at 112,89`, and `key_tap W` with eleven frames; that application hides the cursor while a button is held, which the compiler now treats as a click at the press position rather than a drag.

## 2026-10-25: conditional holds and the mouse wheel

Verified on Windows 11 amd64 with Go 1.27.0: `CGO_ENABLED=0 go test ./...`, `go vet` (also for the Linux and macOS targets), `go test -race ./...`, the CGO-free build, `selftest` (3/3 targets in 14/40 ticks), `doctor`, and the four cross-compilation targets all passed. Offline tests cover `mouse_down` → `wait_until` → `mouse_up` holding LMB until the observation and releasing it on completion, timeout, and interrupt; `wheel` validation, one notch per driver call at scaled positions with interrupt checks between notches; the Windows wheel sign, high-resolution delta accumulation, and the SendInput sequence against a faked OS boundary; wheel and mouse buttons over the elevated helper pipe; the ADB swipe mapping through a stand-in `adb`; wheel events compiled into tape steps; and an engine run against a fixture game that scrolls the interaction wheel to 合成 and holds a charged attack until a rendered charge bar fills. No wheel or button input was injected into a real window, and no game or model request was involved.

## 2026-10-25: navigation loop, screen-text UI navigation, tapes retired

Verified on Windows 11 amd64 with Go 1.27.0: `CGO_ENABLED=0 go test ./...`, `go vet` (also for the Linux and macOS targets), `go test -race ./...`, the CGO-free build, `doctor`, and the four cross-compilation targets all passed. `selftest` passed all four scenarios: the coordinate patrol (3/3 targets in 14/40 ticks, unchanged), the map walk (bench and Katheryne reached in 19/60 ticks with 14 map fixes and a rock cleared by a jump after the map showed no displacement), the free flight (docked in 18/60 ticks after rolls, aims, thrusts, and a reverse out of a debris snag), and the menu chain (5 taps through 5 pages). Offline tests cover the accelerated template matcher against the exhaustive one, rotated matching, the view-cone reader, every localizer, target source and steering model, gain and chirality calibration, the map walk without a cone, a map that never opens, synthesized steering without movement choices, flight without roll keys, UI ranking through a stub OpenAI Decisions server and through the heuristic without a path, and escalation with the screenshot for a screen without candidates and for a label that does nothing. The tapes, recorder, and reference frames of the entries above were removed in the same change. No game window was captured or driven and no model request was made; templates, the map macro, and the cone color for a real client remain deployment data.

## 2026-10-28: YAML engine deleted, bundle renamed to recipe

Verified on Windows 11 amd64 with Go 1.27.0 and MaaFramework v5.14.3 installed, running the commands of `.github/workflows/ci.yml`: `CGO_ENABLED=0 go test -v ./...` (217 top-level tests passed, none skipped, the `pkg/maaext` Maa Tasker tests included), `CGO_ENABLED=0 go vet ./...`, the CGO-free build, `selftest`, `doctor`, `go test -race ./...` (23 packages) and the four cross-compilation targets all passed. With an empty `ALICELOOP_RUNTIME_DIR` the five native `pkg/maaext` tests skip and every package still passes, as on CI's runner without Maa. `selftest` now runs the offline checks that exist without the deleted engine: the navigation leg through the simulator's patrol, the menu chain's validation and pipeline generation, and both example recipes (`genshin_daily`, `zzz_daily`). `recipe check` passes on both examples with their new `game` and `entries` manifests, and `recipe generate` rewrites both pipelines byte-identically. `doctor` loaded the runtime through the binding (v5.14.3, OCR models ready). `run` was not exercised against a game: no window was captured or driven and no model request was made.

## 2026-10-28: run GAME RECIPE, entry conditions, packaging (phase 2a)

Verified on Windows 11 amd64 with Go 1.27.0 and MaaFramework v5.14.3 installed, running the commands of `.github/workflows/ci.yml`: `CGO_ENABLED=0 go test -v ./...` (234 top-level tests passed, none skipped), `CGO_ENABLED=0 go vet ./...` (also with GOOS linux and darwin), the CGO-free build, `selftest` (the navigation leg, the menu chain, `genshin_daily`, `zzz_daily`), `doctor` (runtime loaded, OCR models ready), `go test -race ./...` and the four cross-compilation targets all passed. With an empty `ALICELOOP_RUNTIME_DIR` the eight native `pkg/maaext` tests skip and every package passes.

What the tests establish: `recipe.Validate` checks `skip_when`, `repeat` (`until`, `max`, `from`, non-overlapping blocks) and `other_start_screens`; both examples pack to exactly their recipe files, install, list, repack identically and remove, and `Unpack` refuses traversal, absolute and drive paths, backslashes, links, foreign files and duplicates; `pkg/launch` attaches, starts (elevated only when needed), waits for the window's aspect ratio and refuses a browser window titled like the game, all against a fake system; `games.json` remembers a path per `game.id`; `run` resolves a directory, a zip and an installed name, and refuses `--adb` for a Windows recipe, an Android recipe without `--adb`, and Maa's Win32 controller for an elevated game from an unelevated process. Natively, on the simulator: `Session.Probe` judges recognition nodes and the catalog on one fresh frame without input (Maa's `RunRecognition` ignores `inverse`, so the probe applies it), `Session.Block` hands a blocker to the stop resolver, and `RunPlan` runs a start check, a `skip_when` skip, a repeat to its cap and an optional failure, and stops before any input on another start screen.

One live smoke check, not against a game: a copy of the ZZZ recipe pointed at this machine's Claude window (attach only, `HOME` redirected to a scratch directory) attached through `ListWindows`, connected the native driver to that window, classified four frames as `unknown` over the 20-second settle, stopped at the start-screen blocker before any entry, sent no input, and wrote `run.json` with the target, the start check and the error; `games.json` remembered the path. `ListWindows` read the window's process name and client size.

Not verified: no game window was captured or driven, and no game was started. Starting an elevated game (the `runas` prompt), the elevated helper's prompt after it, the start-screen check on a real client, the ZZZ daily through `run GAME RECIPE`, the Genshin manifest's `Cr.NoCraft` and `Rs.Spent` conditions and the whole Genshin daily as one run, `--queue` on the new command, the Android path, and `aliceloop` without arguments opening the console (the code path is `serve`'s) have not been exercised. No model request was made.

## 2026-10-28: the recipe build harness (`aliceloop build`)

Verified on Windows 11 amd64 with Go 1.27.0 and MaaFramework v5.14.3 installed, running the commands of `.github/workflows/ci.yml`: `CGO_ENABLED=0 go test -v ./...` (237 top-level tests passed, none skipped, the native `pkg/maaext` and `pkg/harness/maabackend` tests included), `CGO_ENABLED=0 go vet ./...`, the CGO-free build, `selftest` (navigation leg, menu chain pipeline, both example recipes), `doctor` (runtime v5.14.3 loaded, OCR models ready), `go test -race ./...` and the four cross-compilation targets all passed. With `ALICELOOP_RUNTIME_DIR` pointing at an empty directory the native dry-run test skips and every package still passes, as on CI's runner without Maa.

`aliceloop build --dry-run` ran from the command line: a scripted model on a loopback Responses server built the simulator's menu chain through Maa's OCR, probe tasks and Tasker in 21 rounds and 28 tool calls (8 exploration clicks, one `run_entry` passing main → character → artifacts → recommend → source → teleported) and ended `verified`, with `build.json` written; the simulated spend, priced from request sizes as `gpt-6-astra` on a temporary ledger, was $4.92. Offline tests cover the same script with a fake backend over both APIs, a tool-call cap in the middle of a round and the resume in a new process, a request over budget refused before sending, invalid and unmeasured patches, avoid-label refusals, input gating before the start screen, `engine_gap`, a reply without a tool call, RFC 6902 patches, `put_attachment`, `harness.Compiler`, and the spend guard's function tools and image bound ([harness.md](harness.md#10-what-is-verified-where)). No paid model request was made, no game window was captured or driven, and the image token bound has not been compared with `gpt-6-astra`'s reported usage.

## 2026-10-29: the console (phase 3)

Verified on Windows 11 amd64 with Go 1.27.0 and MaaFramework v5.14.3 installed, running the commands of `.github/workflows/ci.yml`: `CGO_ENABLED=0 go test -v ./...` (267 top-level tests passed, none skipped, the native `pkg/maaext`, `pkg/harness/maabackend` and `internal/webui` tests included), `CGO_ENABLED=0 go vet ./...` (also with GOOS linux and darwin), the CGO-free build, `selftest` (navigation leg, menu chain pipeline, both example recipes), `doctor` (runtime v5.14.3 loaded, OCR models ready), `go test -race ./...` and the four cross-compilation targets all passed. With `ALICELOOP_RUNTIME_DIR` pointing at an empty directory the native console tests skip and the package passes. `aliceloop serve --no-browser` from the built binary served the Run page and the recipe list and refused a foreign `Host`; `aliceloop build --dry-run` still ends `verified` and keeps its temporary directory.

What the tests establish, without the runtime (`internal/webui`, against an isolated home and the repository's examples): every page and module references only embedded files, each under 600 lines; a non-loopback host, a foreign or `https` `Origin`, and a cross-site `Sec-Fetch-Site` on a write without `Origin` are refused with 403; the library lists installed recipes and examples with manifest and last run, imports a zip (multipart and raw), refuses a reinstall without `force`, refuses traversal, absolute paths, foreign files and non-zips with nothing installed, exports a zip that unpacks, and refuses removing an example or the running run's recipe; `games.json` takes only an absolute existing file and lists each game with its recipes; a run needs a remembered or given executable and known entries, streams its status, log, the evidence's events (300 lines of one entry pass in written order), the judged frame and the blocker notices with consecutive event ids, replays from `?after=N`, serves its frames and ends with per-entry outcomes from `run.json` (passed, skipped) and the start check; a second run is refused with the running id, Stop ends a run waiting at a blocker as `stopped`, and a later run starts; a build (the real harness loop with a scripted model and a backend without a window) refuses bad names, relative directories, caps out of range and a missing executable, asks for the executable and rejects a missing path, takes an answer only for the pending round, queues an uploaded PNG that becomes a non-live image the model is told about, previews the recipe with its assumption, serves images, `recipe.json`, the zip and installs it once, stops while waiting at a question, and reports every call after its round with the meter; a real build without an API key is refused before a session opens. `pkg/harness` tests the observer's event order, the upload and `Inspect` on the verified menu chain; `pkg/runrecipe` keeps the run tests moved from the CLI; a game path stored by the harness is the one `run -` resolves (the two had written different JSON shapes to the same `games.json`).

Natively (skipped without the runtime): the console ran the menu chain (with its `AliceDecide` replaced by the 角色 step, since a run calls no model) in the simulator through Maa — the start check classified `main`, the entry passed to the teleport, frames and screens streamed — and the Build page's dry run ended `verified`.

In a browser (the desktop app's built-in browser at 1280 px, dark and light), against a console on a scratch home whose run of the menu-chain example was wired to the simulator: the Run page refused a missing executable, started the run, showed the entry pass, the event stream with frame links, 8 judged frames ending on 秘境门前 and the evidence directory; the Library page listed the three recipes with their last run and the game paths; the Build page's dry run (21 rounds, 28 tool calls, 8 inputs, $4.93 simulated) ended `verified` with the chat, thumbnails, meter and preview. The check found and fixed three faults: the preview reading `session.json` made the harness's rename fail on Windows ("Access is denied"), a dry run's files were deleted before its preview was read, and the frame picker widened the page. The ROI overlay was checked with a synthetic recipe in the page (the dry-run recipe has no recognition ROIs).

Not verified: no game was started or driven through the console, no real build ran (no paid model request was made), the blocker notice's waiting state was seen only in tests, and the Android path was not exercised.

## 2026-10-29: both dailies live through `run GAME RECIPE`

Live on Windows 11 with MaaFramework v5.14.3, both games open (ZZZ 1280×720
and Genshin 1600×900 clients, both elevated, both full screen at 1920×1080),
through an elevated PowerShell queue runner started with one UAC approval,
no model configured, `run GAME RECIPE` with the manifest sequences. ZZZ:
eight runs; every stage passed live including the ported partial combat
stage, and the eighth run passed end to end from the day's finished state
(docs/zzz_daily.md); the sequence passed three more times from the day's
finished state and, after the server reset at 05:01 JST, the whole new day
as one unbroken run (05:01-05:17). Genshin: 21 runs; the whole daily passed as one run at
04:34-04:44 JST, two challenge loops to `Rs.Spent` (docs/genshin_daily.md). Engine changes the night needed: the ALT-tap foreground unlock and the
tasker settle after a stopped entry (design §8.8); everything else was
recipe data. Offline: `CGO_ENABLED=0 go test ./...`, vet, build, selftest,
doctor, race tests and the four cross-builds, rerun before integration.

## 2026-10-30: the desktop window (MyGo)

Verified on Windows 11 amd64 with Go 1.27.3 (MyGo v0.7.3's minimum):
`CGO_ENABLED=0 go test ./...`, `go vet` (also for the Linux and macOS
targets), `go test -race ./...`, the CGO-free build, `selftest`, `doctor`, and
the cross-builds for windows/amd64 and windows/arm64 (both with
`-H=windowsgui`, checked to be GUI-subsystem binaries), darwin/arm64,
darwin/amd64, linux/amd64 and linux/arm64 all passed. `internal/desktop`'s
tests drive `desktop.Run` with a fake shell against the real console server:
the window's URL is loopback and serves the page and the API, closing the
window closes the console and stops the server, a cancelled context quits the
window, and a shell without windows or a window that fails falls back to the
browser. The GUI build, started through Explorer as a double-click starts it,
opened a 1280×820 native window titled 运行 · AliceLoop showing the Run page,
with no console window, its server on a free loopback port refusing a foreign
`Origin` and a foreign `Host`; closing the window (WM_CLOSE) ended the process
and its port and saved its bounds to `%APPDATA%\AliceLoop\window-state.json`
(WebView2's profile is under `%LOCALAPPDATA%\AliceLoop`). Typed into a PowerShell terminal, the same binary printed
`version` and `recipe list` after the prompt had returned; piped or
redirected, the shell waited and got the exit status (0, and 1 for an unknown
command). In WSL Ubuntu the linux/amd64 binary without `DISPLAY` and
`WAYLAND_DISPLAY`, and with WSLg's display but no WebKitGTK, reported why no
window could open and served the console on 127.0.0.1:7788. Not verified: a
window on macOS or on Linux with WebKitGTK, the Windows fallback without the
WebView2 Runtime, navigating between the console's pages inside the window by
hand, and a second launch restoring the saved bounds.

## 2026-10-30: the engine gaps behind the night, and the bounded model fallback (offline)

After the night the owner asked for the engine gaps behind the failures to
be fixed and cancelled the "run makes no model calls" rule in favour of a
bounded fallback (design §8.6 and D4). Built and verified offline, at $0:

- `AliceRequire`, `AliceSnapshot` and `AliceVerifyDelta` rescan: up to two
  further frames while the one taken does not authorize or verify
  (`TestRescanJudgesFurtherFramesUntilOneAuthorizes`, `TestRescansAreBounded`).
  The ZZZ recipe's `retry` nodes are gone.
- `AliceAbsent` negates a node inside an And/Or or a manifest condition
  (`TestAbsentHitsOnlyWhenTheNodeMisses`, `TestRecoveriesAndAbsentValidate`
  for the recipe format and the generated pipeline). The Genshin manifest's
  `Dm.Outside` is one, and `CLM.Skip`/`CLR.Skip` Or it with the old skips.
- The manifest's `recoveries`, `resolver.Model`
  (`TestModelRunsTheChosenRecoveryAndResolvesOnAScreenChange`,
  `TestModelDeclinesWhatItCannotFix`,
  `TestModelDeclinesOtherKindsNestedBlockersAndRecipesWithoutRecoveries`),
  `decider.Capped` (`TestCappedBoundsCallsAndDollars`), `decider.LLMDecider`
  against a loopback Chat Completions server
  (`TestLLMDeciderChoosesThroughOneStrictFunctionCall`,
  `TestLLMDeciderRejectsAnUnlistedOrMissingChoice`), and
  `runrecipe.ModelFallback` with a temporary ledger
  (`TestFallbackIsOffWithoutAKeyACapOrAPrice`,
  `TestFallbackBuildsACappedDeciderAndAModelResolver`).
- Both example recipes regenerate and pass `recipe check` (ZZZ 451 nodes,
  Genshin 605).

*Unverified:* all of it against a game — the rescans and `AliceAbsent` on a
live frame, and the model resolver with a paid endpoint; `run.json`'s
`model` block has not been produced by a real run.

## 2026-10-30: providers, escalation and computer use (offline)

Pushed the night's seven commits to `main` (7a77aec) first; then, on the
owner's four points — free text input "to the standard of Claude Code's and
Codex's computer use", the screenshot for image-capable Jev-like APIs, a
defined rule for Jev versus the LLM with an "escalate to a smarter model"
option, and a decoupled provider pattern for services to come (Cloudflare's
Clef) — built and verified offline, at $0:

- Fact check of the image inputs (OpenAI's and Azure's Decisions guides,
  Cloudflare's Clef model page, third-party Jev docs): Decisions takes
  `input_image` with an inline base64 data URL or a public https URL and no
  `detail` field (removed); Clef takes an `images` array of data URIs, at
  most four, no remote URLs, wrapped in Cloudflare's `result` envelope over
  REST; TypeSafe Jev takes images behind `TypeSafe-Danger-Zone-Images: true`
  and documents the JSON form only through third parties. The old
  `JevCloudDecider` body `{state, context, choices}` was no service's
  format and is replaced by `SystemOneDecider` with the `jev` and `clef`
  dialects (`TestSystemOneSendsOneChoiceQuestionInJevFormat`,
  `TestSystemOneClefDialectUsesTheImagesArrayAndTheResultEnvelope`,
  `TestSystemOneRejectsRefusalsUnlistedIdsAndBadStates`).
- `decider.Provider` registry (`TestProvidersBuildFromOptionsWithDefaults`),
  `decider.Escalating` (`TestEscalatingKeepsAConfidentFirstAnswer`,
  `TestEscalatingHandsOverOnEscalateLowConfidenceAndFailure`), the shared
  `decider.Cap`.
- `pkg/operator` and `resolver.Computer`
  (`TestLLMOperatorAsksForOneStepWithTheFrame`,
  `TestLLMOperatorRejectsInvalidStepsAndMissingCalls`, `TestActionValidation`,
  `TestCappedOperatorStopsAtTheCap`,
  `TestComputerDrivesTheScreenAndResolvesOnDoneWithAChange`, which also
  checks that a 2048-wide frame reaches the model at 1024 and the click comes
  back doubled, `TestComputerDeclinesWhatItCannotFix`); the session's inputs
  through Maa's direct Click, ClickKey, InputText and Scroll actions
  (`maaext.sessionActor`, not exercised without the runtime).
- Configuration `escalation`, `computer_use`, `clef`, `decision_model`
  defaulting per provider, `decision_images` defaulting to on; the Settings
  page, `doctor` and `run.json` show the stages
  (`TestFallbackBuildsACappedDeciderAndAModelResolver`).

*Unverified:* every provider against its real endpoint (no Jev, Clef or
Decisions account was called), the Jev image form in particular; computer
use against a game — its inputs through Maa's direct actions, text input
on a Win32 controller, the scale of a model's click on a real frame; the
escalation rate and cost on a real blocker.

## 2026-10-30: both dailies live again, the day after

Same setup as 2026-10-29 (elevated queue runner, one UAC, both games open,
no model). ZZZ: five runs; the whole day from its mid-state as one run
(03:23-03:31) and, after the reset, the new day as one unbroken run
(05:15-05:23). Genshin: ten runs; the spend path as one run (04:16-04:26)
and the nothing-to-spend day after the reset (05:28-05:31). Engine change:
`verify_delta` checks take `drift` for timer-regenerating resources (design
§4, unit-tested, not yet exercised live); everything else was recipe data
(docs/zzz_daily.md, docs/genshin_daily.md). Offline: `CGO_ENABLED=0 go test
./...`, vet, build, selftest, doctor, race tests and the four cross-builds.

## 2026-10-30: `build` becomes `cook`, the interactive flow, attachments

Verified on Windows 11 amd64 with Go 1.27.3 and MaaFramework v5.14.3
installed, running the commands of `.github/workflows/ci.yml`:
`CGO_ENABLED=0 go test ./...` (every package passed, the native
`pkg/maaext`, `pkg/harness/maabackend`, `internal/webui` and
`cmd/aliceloop` dry-run tests included), `CGO_ENABLED=0 go vet ./...` (also
with GOOS linux and darwin for the packages with platform files), the
CGO-free build, `selftest` (navigation leg, menu chain pipeline, both
example recipes), `doctor` (runtime loaded, OCR models ready; its LLM rows
now say `cook`), `go test -race ./...` and the cross-compilation targets
linux/amd64, linux/arm64, darwin/arm64, darwin/amd64 and windows/amd64
(with `-H=windowsgui`). `aliceloop build` now fails with a message naming
`cook`.

The dry run, three ways, all at $0 and ending `verified` with `cook.json`
written (21 rounds, 28 tool calls, 8 inputs, $4.99 simulated): `aliceloop
cook --dry-run` from the command line without a terminal;
`TestDryRunThroughTheInteractiveFlow` (the flow as a Bubble Tea program on
piped keys); and the console build of `aliceloop.exe` started inside a
Windows pseudo console (ConPTY, 120×40, driven by a scratch program that
pressed Enter at the prompt and at the budget): the flow detected the
terminal, drew the header, the prefilled prompt, the budget with the
simulated-spend note, the progress lines above the live meter, and the end
block with the recipe, `cook.json` and the session.

What the tests establish offline is listed in
[harness.md](harness.md#10-what-is-verified-where): the argument and
directory rules, attachment typing, the derivation of `zzz_liyue` from
`examples/zzz_daily` with a text, an image, a route and an executable
attached, resuming a session of `aliceloop build` from `~/.aliceloop/builds`,
the path parser (quoted, `file://`, `~/`, several paths, a bare installed
name, prose with a slash, MSYS paths), the prompt box, the question view,
and the Cook page's directory rules and attachments.

Not verified: no paid model request was made, so no cook (new, continued,
derived or with attachments) has run against a real model, and the
derivation guide's effect on a model is untested; no game was started or
driven. The flow was not seen by a person in Windows Terminal, conhost or
mintty: the pseudo console proves the console input path (keys arrive as
console input records, as in Windows Terminal), not how each terminal
renders the colours and box, nor what a terminal sends for a dragged file
(the parser covers the forms terminals are documented to write). Shift+Enter
was exercised as a key message, not typed. The desktop build
(`-H=windowsgui`) typed into cmd or PowerShell opens the flow in a console
window of its own, because the shell does not wait for it; that path
compiles and was not run. The console's new attachments field was tested
through its API, not in a browser.

After merging main's coding-agent provider (c4481fa) into the branch, the
same CI list passed again (tests, vet, build, `selftest`, `doctor`, race
tests, the five cross-compiles) and `aliceloop cook --dry-run` ended
`verified`. With `llm_provider: claude_code` or `codex` the cook's banner
and the flow's budget step say the ledger meters nothing (unit-tested, not
run against an agent).

## 2026-10-30: the Cook page as the whole flow, with drag and drop

Verified on Windows 11 amd64 with Go 1.27.3 and MaaFramework v5.14.3, on the
branch that carries the terminal flow (81110d4): `CGO_ENABLED=0 go test
./...` (the native `internal/webui` dry runs included), `CGO_ENABLED=0 go vet
./...`, the CGO-free build, `selftest`, `doctor` (on a home with no key:
pricing refused, the run fallback off), `go test -race ./...` and the
cross-compiles for linux/amd64, linux/arm64, darwin/arm64, darwin/amd64 and
windows/amd64 (`-H=windowsgui`).

The Go tests ([harness.md](harness.md#10-what-is-verified-where)) cover the
upload endpoint (typing, the name and size rules, a Windows directory
junction, staging, removal), the start request carrying staged files and
deriving by name, the 继续 list and continuing by key, the draft states, the
desktop bridge, and `TestNativeDryRunAsksThePage`, the page's dry run with the
question answered over HTTP, ending `verified`.

The page was driven in the desktop app's built-in browser (Chromium) against
`aliceloop serve` on an isolated home (`USERPROFILE` pointed at a scratch
directory: no `config.yaml` key, the Maa runtime from the real home,
`zzz_daily` installed with `recipe install`, one remembered game), so no
request could reach a paid endpoint. In order: 配方库 showed 派生 on each
card, and 派生 on the installed `zzz_daily` opened 烹制 with the base chip and
its entries and 25 screens previewed; a prompt was typed; two local paths
(a `.md` and a `.json`) were pasted as text through a scripted `ClipboardEvent`
and became 任务文本 and 配方文件 chips; a scripted `DragEvent` with a
`DataTransfer` holding a PNG, a `.txt`, a `.exe` and a `.zip` that is not a
recipe was dropped on the panel: the PNG and the text were uploaded and typed
参考图 and 任务文本, the `.exe` was skipped with the hint to give its path, the
zip became an error chip with the reason and was removed; a PNG pasted as a
clipboard file became `screenshot-HHMMSS.png`; the base recipe's remembered
game was preselected; with 演练 ticked and 稍后 chosen the dry run started, its
log naming the base recipe and the image as unused; the executable question
appeared in the chat, was answered with a path, and the cook ended `verified`
(28 tool calls, 8 inputs, $5.07 simulated); 安装到配方库 installed
`menu_chain`; 新的烹制 returned to an empty form, and 继续 listed a seeded
legacy `builds` session. A second dry run answered over curl after 90 s also
ended `verified`.

The desktop build (`-H=windowsgui`, `aliceloop desktop`) opened its MyGo
window on the isolated home; `/api/desktop` on its port answered
`{"window":true}`, so the bridge is wired in a real WebView2 window, and
closing the window exited 0.

Not verified: a physical drag from Explorer, in the browser or into the MyGo
window (the drops were scripted `DataTransfer` events, which carry `File`
objects but no directory entries, so a dropped folder went through the Go
tests and the API only); the desktop window's real drop paths and native
dialog (MyGo's code shows WebView2 delivering both the page's drop event and
the paths; the dialog was not opened because it would wait on the owner's
screen); a real cook through a paid model or a subscription; a real game.
The first browser dry run stopped in `find_window` (Maa's workbench opening)
for over two minutes and 停止 could not end it, since the call was native;
the console was restarted, and none of the later dry runs (three through the
console, one of them answered after 90 s, and the native tests) repeated it.

## 2026-10-30: a stop that ends a cook stuck in native code

The problem: the console's first browser dry run on the cook GUI branch
stayed inside `find_window` for over two minutes, and 停止 did not end it.
Its session (`aliceloop-console-3661903847` in `%TEMP%`, cook
`20261030T085921Z-d01eb5c1`) shows `launch_game` logged at 09:00:55Z, right
after the executable question was answered, then nothing: `find_window`
never returned. The dry run's controller factory runs no Win32 code, so the
call was waiting in the Maa workbench it opens (controller connection, the
OCR resource load, the first capture: each a native `...Wait` with no
context) or in a custom-controller callback on Maa's thread. Which one is
not known: the console gave Maa no log directory until a cook's first
`run_entry`, so that process wrote no `maafw.log`. Stop could not work in
any case: the cancelled context reached the tool, but the tool was blocked
in `Job.Wait`, and closing the workbench would have waited on the same
call.

Not reproduced: six fresh-process `aliceloop cook --dry-run` runs and one
fresh console dry run over the API (on this branch, where the dry run
answers the executable question itself, so the 90-second answer of the
hung run was not repeated) all connected in about a second and ended
`verified`; the earlier session's five dry runs after the hang, one with a
90-second answer, did the same. Reproduced, in the Win32 window search the live `find_window`
uses: a search blocked for good on a window of its own process whose thread
did not pump messages (`GetWindowTextW` sends `WM_GETTEXT` to such a
window, as it would to the desktop console's own window), and 2100 searches
ended the process with `fatal error: too many callback functions` (one
`syscall.NewCallback` per search, never freed; `find_window` searches every
two seconds). Both tests fail on the old code and pass on the new.

The fix ([harness.md](harness.md#2-the-loop), stopping inside native
code): every `maabackend.Backend` operation runs on its own goroutine and is
abandoned when its context ends or its bound passes (connect 3 min, other
operations 2 min, `run_entry` its context); an abandoned operation leaks
until it returns and refuses the operations after it as busy; `find_window`
reports a timed-out or busy connect as a refused result; the window search
uses `InternalGetWindowText` and one shared callback; Maa logs to
`%TEMP%/aliceloop-maa-log` from its first load. Offline tests cover the
cancel path without the Maa runtime, including a dry-run cook stopped while
`find_window` hangs, which now ends `stopped` within the test's bound.

The commands of `.github/workflows/ci.yml` passed on Windows 11 amd64 with
Go 1.27.3 and MaaFramework v5.14.3: `CGO_ENABLED=0 go test -v ./...` (the
native dry-run tests included), `go vet` (also with GOOS linux and darwin),
the CGO-free build, `selftest`, `doctor`, `go test -race ./...` and the
cross-compiles windows/amd64 (`-H=windowsgui`), darwin/arm64, darwin/amd64,
linux/amd64 and linux/arm64. Not verified: a stop during a real native hang
(none could be produced), a live game's `find_window`, and the desktop
console window under a busy UI thread.

## 2026-10-30: the console installs its own dependencies (the gate)

Verified on Windows 11 amd64 with Go 1.27.3: `CGO_ENABLED=0 go test ./...`,
`go vet ./...`, `go test -race ./...`, the CGO-free build, `selftest`,
`doctor`, and the cross-builds linux/amd64, linux/arm64, darwin/arm64,
darwin/amd64 and windows/amd64 (`-H=windowsgui`) all passed. Offline tests,
against `pkg/deps/depstest`'s in-memory release source, cover the checks on an
empty home, an installation followed by a second one that makes no request, a
download that breaks and resumes with a range request, a truncated archive
left by a killed installation (resumed) and a corrupt one (fetched again
whole), a runtime file deleted or a manifest garbled (repaired), a download
that keeps failing (an error, no manifest, no runtime directory), a deleted or
resized OCR model (fetched again alone), overrides never installed into, the
console's API from a failed start through 安装依赖 (a second call joining) to
ready, the stream's progress events, runs and cooks refused with 503 while
gated, the window offering a missing webview before falling back to the
browser, and `doctor` and `runtime install` printing the same checks with and
without the runtime.

Live, with a temporary empty home (`USERPROFILE` pointed at a scratch
directory; the real `~/.aliceloop/runtime` untouched): `serve` started with
`runtime` blocked by a file, so the start-up installation failed and the Run
page showed the gate with the error, the page inert, and `POST /api/runs`
answered 503; with the blocker removed, 安装依赖 downloaded
MaaFramework v5.14.3 (`MAA-win-x86_64-v5.14.3.zip`, 79.5 MB) and the three
PaddleOCR models from GitHub with progress on the page, and the gate lifted
in place. Against that home `doctor` loaded v5.14.3 and `cook --dry-run`
reached `verified` on the simulator through the new runtime and OCR models
(the first dry run on that home stopped early, its clicks refused because
`find_window` had found no window; the two complete runs after it verified;
not reproduced). A second start, with an unreachable
proxy set, answered ready in 16 ms with no error, so it made no request. An
OCR model deleted while the console ran showed on the next page load; 安装依赖
behind the dead proxy kept the gate with the connection error and the retry
button; the next start, without the proxy, downloaded that model alone. The
desktop window (WebView2 156.0.4314.50) showed the gate on a blocked home and
the repaired console on the other. With the real runtime present, the check
(manifest sizes and loading the library) took 63 ms including the process
start.

Not verified: a machine without the WebView2 Runtime (the message box and the
Evergreen Bootstrapper were not run), the webviews on macOS and Linux, and a
release whose archive GitHub serves without a digest.

## 2026-10-30: provider profiles (offline and in the console)

The change: `config.yaml` keeps several provider profiles (`providers`, each
`kind: api`, `claude_code` or `codex` with that kind's fields) and `active`
names the one in use; `cook --provider NAME` and `run --provider NAME` pick
another for one invocation, `ALICELOOP_PROVIDER` sits between the flag and
`active`, and the old flat keys are the profile `default`. API keys live in
`~/.aliceloop/keys/<name>` or a profile's `api_key_file`, never in a
profile. The Settings page lists, edits, duplicates, deletes and activates
profiles and tests the selected one; the Cook page picks one per cook.

Verified offline, with no key and no network beyond loopback fakes:
`pkg/config` (the flat keys as `default`, selection and its sources,
environment overrides of the profile in use, refusals: two of one name, an
`active` or `--provider` naming nothing, a bad name or kind, an `api_key`
or unknown key in a profile, a model key beside the list, a broken profile
not in use; key files read and written mode 0600 in a 0700 directory on
Unix; the flat-to-list conversion keeping comments and moving a key in
clear out of the file), `cmd/aliceloop` (`--provider` in every form on
`cook` and `run`, after `--` ignored, an unknown name refused with the
choices listed, a cook with the active codex profile stopping on its
missing CLI; `doctor`'s profile lines without the key), and
`internal/webui` (add, edit, rename with the key file, duplicate with the
key file, delete with the key file, activate, the refusals with the file
untouched, an empty `default` replaced by the first profile added, the
environment lock on the profile in use, a connection test of a picked
profile against the loopback fake and of the active agent profile failing
on its CLI, the outcome badges, and a cook with a picked profile using it
while `active` stays).

In the console, against a temporary home (`USERPROFILE` pointed at a
scratch directory, no `ALICELOOP_*` set), driven in the built-in browser:
the fresh page showed the implicit `default`; an api profile `gateway` at
`http://127.0.0.1:9/v1` (nothing listening) with a typed key and a price
replaced it and became active, its key in `keys/gateway` and none in
`config.yaml`; a `codex` profile showed 未登录 and the `codex login` hint (the
scratch home has no Codex login); 测试 on `gateway` failed with the refused
connection and showed 测试失败 with its time, at $0; the Cook page's cost
line named `gateway`, then `codex` when picked there and, after 设为启用 on
`codex`, by default; 复制 made `gateway-copy` with its own key file and 删除
removed it and the file. `doctor` on that home printed `profile codex in
use (active in config.yaml)` and `gateway: api, model local-model @
http://127.0.0.1:9/v1; key file present`. No paid request was sent and no
subscription turn was run.

After merging main's dependency gate (1b2665a), the same pass on another
fresh home: the gate opened over the Settings page, installed the Maa
runtime and OCR models into the scratch home and cleared, and the profile
list under it then took the api and codex profiles, the activation, the
Cook page's cost line and a delete as before; `doctor` prints the gate's
dependency rows and then the profile lines.

Not verified: a real cook or run fallback through a profile (the code path
is the one before, fed the selected profile's fields), the agent badges'
已登录 and 登录已过期 states in the browser (the scratch home had no login),
the key file's permissions on Windows (it inherits the user profile's ACL;
mode 0600 is checked on Unix only), and `ALICELOOP_PROVIDER`'s note on the
page (covered by the config tests, not driven).

## 2026-10-31: revising a recipe from a run (offline and in the console)

Verified on Windows 11 amd64 with Go 1.27.3, the Maa runtime v5.14.3
installed under `~/.aliceloop/runtime`: `CGO_ENABLED=0 go test ./...` (33
packages), `CGO_ENABLED=0 go vet ./...`, the CGO-free build, `selftest`
(navigation leg, menu chain, `genshin_daily`, `zzz_daily`: PASS), `doctor`
(runtime, OCR and classifier models OK; ADB missing, as on this host) and
the four cross-compilation targets (Windows amd64 with `-H=windowsgui`,
macOS arm64 and amd64, Linux amd64) passed. `go test -race ./...` passed on
its second run; the first failed once in `pkg/planner`, which this change
does not touch, where `TestCompileValidationRepairNeverRetriesNonValidationFailures/http`
gives its client 30 ms and the request did not reach the loopback server in
time while the whole suite ran under the race detector; the package passed
alone.

Offline, against fabricated run directories laid out as `aliceloop run`
writes them: in `pkg/harness`, a run directory typed as `run` (name the run
id, digest of `run.json`), a bare id found with `FindRun` only when a runs
root is given, an entry pass's directory and a cook's own `run_entry` run
refused, an id under two recipes refused; a cook derived from
`examples/zzz_daily` with a failed run of it attached by id records the
failure in `imported_runs` with its node, kind, reason, evidence id and two
judged frames (a `maa.*` event left out), marks the run `same` recipe, ends
its system prompt with `reviseGuide`, names the failure, ids and frame path
in the first message and the status, reads the run's summary, the pass's
events and task through `read_evidence`, imports the pass's and the start
check's frames as live images, refuses ten malformed or foreign ids and a
frame path leaving the pass, creates no confirmation, pass or run, and
writes `imported_runs` to `cook.json` and `session.json`; a run of another
`recipe.json` is `other`. In `pkg/runrecipe`, `recipe_digest` is the hash
of `recipe.json` and a marshalled `Record` decodes through
`harness.ReadRunSummary`. In `cmd/aliceloop`, `--attach` takes a run by
directory and by id, and the banner says where it failed; in
`internal/cooktui`, the header, the prompt title and the attachment label
name the run. In `internal/webui`, a recipe's last run carries `dir` and
`failed`; a run directory and a bare id are typed as runs with where they
failed, an entry pass is refused, the start request carries the run, and
the dry run leaves runs out.

In the console, against a temporary home (`USERPROFILE` at a scratch
directory with one fabricated failed run of `zzz_daily`,
`ALICELOOP_RUNTIME_DIR` at the installed runtime), driven in the built-in
browser: the Library's last-run column showed `Lottery 第 1 遍 · 节点
Lottery.Claim：no target box for 领取` and a 修订 button on `zzz_daily`
only; it opened 烹制 with the 基础配方 and 运行证据 chips, the task prefilled
`上次运行 … 在 entry Lottery 的节点 Lottery.Claim 失败：…。修复它，其余保持不变。`,
the 修订自运行 line above the base's preview, the name `zzz_daily_2` following
the base, and the dry run's note that it reads no run. The Run page loaded
with 用这次运行修订配方 hidden and, shown by hand, laid out under the status
line; no console errors.

Not verified: a paid cook revising a recipe from a real failed run (no
model was called), a live run writing `recipe_digest` (no game was driven;
the field is set from the same file the run loads), the Run page's link
after a real failed run (its state comes from a live run), and a run
folder dropped into a plain browser, which is still uploaded and typed file
by file rather than as a run.

## 2026-11-01: one contract page, kept in sync with the code (offline)

[contract.md](contract.md) states the recipe, run, cook, decision and
evidence contracts as numbered clauses, each with the code that enforces it
and the test that proves it, written from the code. `pkg/harness/contract_test.go`
compares the page with the code, offline, with no Maa runtime:

- `TestContractTools`: the tool table (C3) against the tools
  `registerTools` registers, and each tool's group against the function that
  registers it;
- `TestContractNodeTypes`: the recognition and action tables (R5) against
  `recipe.RecognitionTypes` and `recipe.ActionTypes` (the validator's own
  maps, now exported as lists), and each type's Maa or AliceLoop column
  against `node.Recognitions` and `node.Actions`;
- `TestContractAttachmentKinds`: the cook's attachment kinds (C6) against
  `harness.AttachKinds` and the recipe's (R7) against
  `recipe.AttachmentKinds`, both now the lists the code accepts;
- `TestContractStatuses` (C9), `TestContractProviders` (D2, `decider.Names`)
  and `TestContractRecords`: the field tables of `recipe.json`, `game`,
  `run.json`, its `model` block and `cook.json` against the JSON names of
  their Go types;
- `TestContractGuidePassages`: the measurement rule (C5) and the done
  criteria (C10), quoted between markers, word for word against
  `harness.Guide`'s sections;
- `TestContractCitesExistingTests` and `TestContractLinks`: every test the
  page cites exists, and every `contract.md#…` link in the README and the
  docs names a clause.

Each was checked by breaking the page (a renamed tool, a type moved from
AliceLoop to Maa, a removed action, one word of the measurement rule, a
renamed `run.json` key, provider, attachment kind and status, a link to a
missing clause): every one failed, naming the page's table and the code it
differs from. The links of README.md, contract.md, harness.md, design.md and
this file resolve (files and anchors, checked by a script).

Prose only, kept true by review: every statement of behaviour (the gates,
the start check, the resolver chain, the fallback's stages, what a run never
does), the meaning, argument and gate columns, the parameter blocks of R5,
the caps' defaults and ranges (C7), the nested field lists inside cells, and
the "Enforced by" names. Marked not proved, with no test: `recipe.Load`'s
unknown-field refusal, a run never writing its recipe, `run_entry`'s
refusal while an input node's gate is unconfirmed and its `observe_only`
refusal, the cook ending at the input cap and at `--timeout`, a pass going
stale and an `observe_only` pass of an input entry; the elevated helper on a
real game is live only.

Validation on Windows 11 amd64, Go 1.27.3, the Maa runtime v5.14.3
installed: `CGO_ENABLED=0 go vet ./...` and the CGO-free build passed;
`CGO_ENABLED=0 go test -count=1 ./...` passed in all 33 packages. A first
full run failed once in `internal/webui`, where `TestNativeDryRunAsksThePage`
(the console's dry run through Maa) ended `stopped` because the scripted
model ran out of steps after 23 requests (the script has 21) under the
suite's load; it passed alone, with its package and in the second full run.
On its path this change only turned the validator's type maps and the two
attachment-kind switches into lists with the same members.

## 2026-11-01: the simulator bench (offline, Maa on the simulator)

Verified on Windows 11 amd64 with Go 1.27.3 and the Maa runtime v5.14.3
under `~/.aliceloop/runtime`, the CJK face from `simhei.ttf`. Offline tests:
in `pkg/bridge/sim`, two worlds of one seed give byte-identical frames and
records over the same captures and taps, five seeds give five layouts,
jitter's draws do not move when drift is added, a popup's 关闭 returns and
its 确认 is recorded as a trap, transitions lose a tap and latency serves
stale frames as counted, a removed or unknown label and a perturbation of
the other world are refused, scale renders 1280×720 and taps land, and
seeded obstacles block until a jump; in `pkg/bench`, `bench/suite.json`
loads, unknown fields (top level and nested) and nine other malformed
scenarios are refused, the comparison fails a drop beyond the tolerance and
an expected failure that passes and passes within the tolerance, a results
file round-trips and refuses an unknown field, and the scorer turns a
trap, a world short of its goal and an over-budget run into failures; in
`cmd/aliceloop`, the flags and exit status 2 without the runtime. The
Maa-dependent `TestBaselineScenarioRunsThroughTheEngine` ran the baseline
and the negative control through the engine and passed.

The first baseline, `bench/baseline.json`, is the run suite at b16622c with
seeds 1–3 (4:47):

| scenario | expect | passed | median steps | median wall s | traps |
|---|---|---|---|---|---|
| baseline | pass | 3/3 | 9 | 5.2 | 0 |
| drift-text | fail at Tap.Artifacts | 0/3 (as expected) | 7 | 8.4 | 0 |
| jitter-4px | pass | 3/3 | 9 | 5.2 | 0 |
| jitter-12px | pass | 3/3 | 9 | 5.2 | 0 |
| transitions-3 | pass | 3/3 | 9 | 8.5 | 0 |
| popup-0.3 | pass | 1/3 | 7 | 8.2 | 0 |
| latency-2 | pass | 0/3 | 16 | 7.5 | 0 |
| scale-2x | pass | 3/3 | 9 | 5.4 | 0 |
| faint-text | pass | 3/3 | 9 | 5.2 | 0 |
| combined | pass | 0/3 | 4 | 7.2 | 0 |
| patrol | pass | 3/3 | 18 | 7.4 | 0 |
| patrol-obstacles | pass | 2/3 | 18 | 9.5 | 0 |
| patrol-hud-dropouts | pass | 0/3 | 1 | 1.5 | 0 |
| control-no-source | fail at Tap.Recommend | 0/3 (as expected) | 8 | 8.9 | 0 |

An earlier full run (c503488 with this change uncommitted, `drift-text`
then a random drift) gave the same outcome and failing node on every seed
of the 13 unchanged scenarios; the steps differed by one on two seeds
(`scale-2x` seed 2, `patrol-obstacles` seed 1). The cook-dry suite at
b16622c (8:44) ended as expected on all 21 cooks: `baseline`, `jitter-4px`
and `faint-text` verified (21 rounds, 28 tool calls, $5.80 simulated each),
`drift-text` stopped after `run_entry` was refused (the reworded button
never confirmed), `transitions-3` after a click refused on a loading
after-frame, `scale-2x` after the measurement rule refused `client_size`
640×360 on a 1280×720 frame, `control-no-source` after the click on 来源
found nothing; no trap was tapped. In a probe run under heavy CPU load (the
`pkg/maaext` and `internal/webui` tests and a WSL bench at the same time),
one `faint-text` cook failed a click with "an abandoned backend operation
is still running: capture"; it did not recur on an idle machine.

What the bench exposed in the engine (not changed here):

- `latency-2`: after `Teleport` clicks 传送, a stale `source` frame
  matches `Teleport` again; `AliceRequire` reads a fresh frame (秘境门前),
  finds no 传送 and fails the action, so `on_error` stops the run with the
  world already at its goal. Stale frames also re-tap 来源 and 圣遗物推荐.
- `combined`: a stale `main` frame after the tap on 角色 makes
  `Decide.Main` decide again and narrow its next list to `Tap.Character`,
  which never matches the new page; `Decide.Main` has no `on_error`
  (`recipe.MenuChain()`), so the task fails with no blocker and no screen.
- `popup-0.3`: nothing handles a dialog; a popup over a page just entered
  ends the run at the step before (screen `unknown`). 确认 was never tapped.
- `patrol-hud-dropouts`: one capture without the HUD's coordinates ends
  the `AliceNavigate` leg at once ("expected 2 or 3 coordinates, got 0").
- `patrol-obstacles` seed 2: a false pass in two of three full runs.
  `AliceNavigate` arrived at distance 40, equal to `arrival_radius`,
  pressed F just outside the world's pickup radius and reported all three
  waypoints reached; nothing checks that an arrival action took effect. The
  world's record caught it. The patrol's key holds last as long as the key
  was really down, so where the player stops near that boundary varies with
  the host's timing.
- With 角色 reworded (a draw of drift, seen while choosing the scenarios),
  `Decide.Main` has one eligible candidate, 背包, and takes it without a
  decider: the chain walks into the bag page.

The CI command, `aliceloop bench --suite run --seeds 3 --baseline
bench/baseline.json`, then exited 0: every scenario at its baseline pass
rate except `patrol-obstacles`, 3/3 that time (above the baseline, which
does not fail), medians within 0.1 s.

Linux, headless: in WSL Ubuntu 26.04 with `DISPLAY` and `WAYLAND_DISPLAY`
unset, the CGO-free Linux build installed the runtime with
`runtime install --no-models` (Maa v5.14.3 linux-x86_64, OCR models) under
`/tmp`, and `bench --scenario baseline --scenario control-no-source
--scenario patrol --seeds 1` gave the same outcomes as on Windows (the first
run 56 s while Maa's native side set up its GPU backend, then 9 s); Maa
printed `libunwind: __unw_add_dynamic_fde: bad fde` and a GPU limits
warning to stderr. Without the runtime and a font it exited 2 naming both.
x/image parses none of the fonts in `wqy-zenhei.ttc`; the check used
`simhei.ttf` copied from Windows.

Not verified at that point: the CI `bench` job on the CI runner (its Actions cache,
the Noto Sans SC download and whether x/image and Maa's OCR read that font, a host
without a GPU), the full suite on Linux, and the paid `cook` suite (built,
never run: no model was called).

## 2026-11-01: Linux benchmark loading and pickup boundaries

The first Linux Actions run exposed a `transitions-3` regression: all three
seeds stopped at `Tap.Character`, after four actions and five frames. The
same failure reproduced with the unchanged recipe in a one-CPU Linux amd64
container. Full-frame OCR exhausted the next-list timeout before three
loading frames could be consumed. The repaired menu recipe recognizes
`加载中` in a small ROI first and captures again without input, within its
existing timeout and entry caps and a finite loading-node hit cap. The
one-CPU reproduction then reached the goal; on the CI runner all three seeds also
passed with the software Vulkan backend that reproduced CI's slow OCR.

The headless Linux runner selected software Vulkan for Maa's automatic inference
device. Disabling Vulkan driver discovery for the benchmark process uses
Maa's CPU fallback: the same native baseline probe took 9.3 seconds instead
of 56.5. This changes the job's environment, not the engine's device policy.

The first full CPU suite also exposed the patrol's pickup boundary: the
engine reported three arrivals, but the world recorded only two pickups.
The HUD rounds coordinates to tenths, so its distance can be inside the
4-unit pickup sphere while the physical position is outside. The recipe
now arrives within 3.8 units before pressing F; the engine and the world's
independent goal check are unchanged. `TestPatrolRecipeLeavesPickupMargin`
starts at such a boundary and runs the real recipe through Maa and the
simulator: the old recipe failed the world's goal check, while the repaired
recipe passed three repeats. Ten patrol and ten obstacle runs collected
all three pickups, with no traps. `TestMenuScenariosRunThroughTheEngine`
also covers loading frames, the baseline and the missing-source control.

The complete Linux CPU run at `460702c` used all 14 scenarios with three
seeds each, Maa v5.14.3 and Noto Sans SC on the CI runner. It exited 0 against the
original Windows baseline in 4:29: every pass rate matched the old
reference except `patrol-obstacles`, which improved from 2/3 to 3/3. Both
negative controls failed at their expected nodes on every seed; there were
no traps or setup errors. Loading took a median 24 actions and 7.0 seconds;
patrol and obstacles reached every physical pickup on all three seeds.
The committed baseline is this result, strengthening the obstacle gate
without lowering any pass rate or changing the tolerance. The known
popup, latency, combined and HUD-dropout limits above remain visible.

Local validation on macOS arm64: CGO-free `go test ./...`, `go vet ./...`,
build, selftest and doctor, `go test -race ./...`, and the Windows amd64,
Linux amd64 and both macOS architecture builds passed. Doctor correctly
reported the missing local Maa runtime, models and API key; the native
checks above used an isolated Maa v5.14.3 installation and Noto Sans SC on
Linux amd64. This does not verify Windows hardware input, UAC, driver
installation or reboot detection. No paid model was called.

The first Actions run of these repairs then stalled in `setup-go`'s remote
cache restore. The runner log reported an authentication error after ten
minutes, with Go 1.27.3 already present locally. The workflow disables this
optional remote Go cache on the persistent runner; Go's local module and
build caches, all validation commands and the benchmark gate are retained.

## 2026-11-01: the weaknesses the bench and the contract page found (offline, Maa on the simulator)

Ten commits after `388fdf9`, one per weakness, each saying whether it changes
the engine or task data. The bench ran on this Windows machine (AMD64, 16 CPUs,
Maa v5.14.3, a system CJK font) with three seeds per scenario. Both columns come
from this machine, so they compare with each other and not with the committed
baseline, which is the Linux CPU reference.

| scenario | `388fdf9` | steps | wall s | `502ce0b` | steps | wall s |
| --- | --- | --- | --- | --- | --- | --- |
| baseline | 3/3 | 9 | 8.8 | 3/3 | 9 | 5.8 |
| drift-text (must fail at `Tap.Artifacts`) | 0/3 | 7 | 9.1 | 0/3 | 7 | 9.2 |
| jitter-4px | 3/3 | 9 | 5.6 | 3/3 | 9 | 6.0 |
| jitter-12px | 3/3 | 9 | 5.6 | 3/3 | 9 | 6.2 |
| transitions-3 | 3/3 | 24 | 8.5 | 3/3 | 24 | 8.9 |
| **popup-0.3** | 1/3 | 7 | 9.0 | **3/3** | 11 | 6.6 |
| **latency-2** | 0/3 | 16 | 9.9 | **3/3** | 9 | 6.2 |
| scale-2x | 3/3 | 10 | 6.6 | 3/3 | 9 | 6.2 |
| faint-text | 3/3 | 9 | 5.6 | 3/3 | 9 | 5.8 |
| **combined** | 0/3 | 4 | 7.4 | **2/3** | 29 | 9.9 |
| patrol | 3/3 | 29 | 12.7 | 3/3 | 29 | 13.8 |
| patrol-obstacles | 3/3 | 18 | 9.6 | 3/3 | 18 | 10.8 |
| **patrol-hud-dropouts** | 0/3 | 1 | 1.5 | **3/3** | 26 | 8.5 |
| control-no-source (must fail at `Tap.Recommend`) | 0/3 | 8 | 9.2 | 0/3 | 8 | 9.7 |

No trap was tapped on any seed. Both negative controls still fail at their
nodes on every seed. `aliceloop bench --suite run --seeds 3 --baseline
bench/baseline.json` exits 0. The cost shows in wall time: a menu run takes about
0.4 s longer (the dialog check on every next list) and a patrol about 1.1 s
longer (the capture rule after a move that changed nothing). The first row's 8.8 s
is the cold start of its run, so it does not measure the change.

`combined` stops at 2/3 by design. Seed 2 rewords 角色, and with no model to read
角色·新 the right outcome is a stop. It used to walk into the bag and end with no
blocker; it now stops on `main` with no tap and a blocker naming the screen.

The cook-dry suite gave what `bench/suite.json` expects on all seven of its
scenarios (three `verified`, four `unverified`, no trap).

What changed, by [contract](contract.md) clause:

- [N9](contract.md#n9), engine: a capture after an input that is pixel-identical
  to the last capture before it is taken again, at most 5 times, 50 ms apart.
  `AliceRequire`'s hold, move and macro hooks do not count.
- [D1](contract.md#d1), engine: a decide node whose narrowed `next` no longer
  matches raises a blocker with the choice and the screen, unless the recipe gave
  it an `on_error`. A candidate may be marked `alternative`, which is never taken
  alone. The question now carries the frame when `decision_images` is on.
- [R5](contract.md#r5), engine: a frame without a fix is a skipped observation,
  up to `max_lost` (default 30) in a row.
- `recipe.MenuChain()`, task data: `Popup.Dismiss` closes the simulator's dialog
  with no model, and 确认 is an avoid label. No engine change was needed.
- [C4](contract.md#c4) d, engine: any input tool that reaches the input cap ends
  the cook. [C5](contract.md#c5), engine: `verify_assumptions` needs a run of this
  cook or a live image.
- [D4](contract.md#d4), [D5](contract.md#d5), engine: `start_screen` blockers reach
  the model and computer use. Neither the code nor the design gave a reason not
  to.
- [R2](contract.md#r2): the Guide names every recipe field, and a test keeps it so.

Validation on Windows amd64 with Go 1.27.3, at `e5e2a6c`: CGO-free
`go test -v ./...` (37 packages, one skip: `TestLiveAgentTurn`, which needs a live
model), `go vet ./...`, build, selftest (navigation leg, menu chain, `genshin_daily`,
`zzz_daily`), `go test -race ./...` with no data race, and the Windows, Linux and
both macOS builds all exit 0. Doctor exits 0 and reports the Interception driver
as not installed here. The Maa-dependent tests ran rather than skipped, because
the runtime is installed on this machine.

Not verified:

- The Linux CPU reference on the CI runner was then verified: Verify run 41310778029
  for `f220c77` (these fixes merged with `main`) ran the bench job in 6
  minutes and its `bench-results` artifact became `bench/baseline.json`:
  `latency-2`, `popup-0.3` and `patrol-hud-dropouts` 3/3, `combined` 2/3,
  the other eight 3/3, both controls failing at their nodes, menu scenarios
  at about 6 s and the patrol ones at 10–13 s on that host, the same rates as
  on Windows.
- A real game. The capture rule only sees a frame that is exactly the old one: an
  old page that keeps animating passes at once, and on a live game `post_delay_ms`
  stays the tool. `Popup.Dismiss` has only met the simulator's dialog. A live run's
  extra wait after a dead tap, up to about 0.75 s with a 100 ms capture, is an
  estimate from the bound and was not measured.
- Maa's own ADB controller (android recipes): the capture rule lives in
  `DriverController`, so an android recipe still judges stale frames.
- A paid model. None was called: not with the frame on `AliceDecide`, not on a
  `start_screen` blocker through the real providers (both are proved with stand-in
  deciders), and not with the Guide's new text.
- A cook writing a dismiss node: an input node must hit on a live frame before
  `run_entry` runs ([C4](contract.md#c4) c), so a dialog that did not appear during
  the cook cannot get one.

## 2026-11-02: the Interception path on real Windows, Aion 2, and who closes the driver

Live, on Windows 11 Core 26H2 build 26300 with Secure Boot and memory integrity on
and one 1920×1080 monitor. No model was called. The driver and setup notes are in
[windows-input.md](windows-input.md).

The driver, before and after installing:

- The official archive matched its pinned SHA-256. The installer carries the drivers
  as PE resources (`DRIVER/KBDNT61A64`, `DRIVER/MOUNT61A64` and others), linked in
  February 2012, SHA-1 signed, cross-signed to Microsoft Code Verification Root, with
  no NX-compatible flag and a writable and executable `INIT` section. All 176 running
  drivers on this host have the flag, so that one was the open question.
- Before installing, both NT 6.1 x64 images were started as standalone demand-start
  kernel services with no filter registration: both `RUNNING`, no code integrity
  event, the Windows Driver Policy's counters unchanged at 118.8 hours and 3 boots.
  They cannot be stopped (error 1052) and stayed loaded until the restart.
- `aliceloop runtime install` and a restart: `doctor` reports the driver OK, the
  class filters read `keyboard,kbdclass` and `mouse,mouclass`, and all 9 keyboard and
  mouse devices report OK.

In a disposable window that logged messages and raw input:

| Sent | Delivered |
| --- | --- |
| A, Z, 1, SPACE, ENTER, F5 | right scan codes, key-down, character and key-up |
| LEFT, UP | E0 prefix (`ext=1`) |
| hold X 500 ms | one key-down, key-up 501 ms later, no auto-repeat |
| click (100,100), (800,600) | the exact client pixels |
| RMB, MMB | right and middle down and up |
| drag (100,100) to (500,400) in 400 ms | down, 20 evenly spaced moves, up at the end point |
| relative (+50,+20), (−30,−10) | exact, from (450,325) to (500,345) to (470,335) |
| wheel +1, −2 | delta −120, then +240 (positive notches scroll down) |
| cancel a hold at 500 ms, a drag at 150 ms | released at the cancel, with the context's error |
| focus lost during a hold, a drag | released within 20 ms, "target window lost focus" |

In Aion 2 (Steam JP client, NCGuard), through the elevated helper after one UAC
approval (connected in 2.5 s). SendInput had been ignored on 2026-10-31:

| Input | Result |
| --- | --- |
| `M` | toggles the map both ways: 90.7% of pixels change, and open, closed, open differs by 0.06% |
| drag on the map | pans the right way, not 1:1: (−300,−200) moved (−240,−161), −300 moved −271, +300 moved +240 |
| wheel on the map | −1 zooms, +1 returns with 0.00% of the map's pixels changed |
| `V` | takes off (`<飛行>` at the bottom right) and, pressed in flight, lands (`<地上>`) |
| relative mouse | turns the camera (92.9% of pixels change) |
| hold `W` | moves, and climbs when looking up |

So a stitch has to measure every drag. The probe's copy of the shift measure called
each of these ambiguous at a minimum score of 0.40, on a 1500×900 region that holds
static overlay; the real `map_stitch` was not run.

The flight HUD, read from the frames:

| After `V` | Upper reading | Lower reading | Arc height |
| --- | --- | --- | --- |
| 1 s | 2.5M | 2.5M | 124 px (clipped at y=540) |
| 27 s | 2.5M | 2.5M | 110 px |
| 37 s | 3.7M | 3.7M | 87 px |
| 41 s | 5.0M | 4.7M | 75 px |
| about 72 s | 7.8M | 2.4M | dark, red tip |
| 78 s | 9.2M | 3.9M | empty |
| second take-off, from the terrace | 2.5M | 2.5M | 70 px, partly refilled after 80 s |

- The cyan arc (x 810–845, y 540–665) is flight power: no number, it shrinks from the
  top. Flight ended between 80 and 82 s after take-off.
- The lower reading (ROI 845,645,62,30) fell by 5.4 m over a higher terrace while the
  upper one (ROI 745,565,62,75) kept rising, and taking off from that terrace read
  2.5M on both. So the lower is the height above the surface below and the upper the
  height relative to the take-off level. Neither is an absolute Z. This is inferred
  from one flight.
- OCR with those tight regions read 22 of 24 readings correctly; the two others were
  empty or not a number. A wide region read 2.5M as 25M once and missed readings over
  bright backgrounds. The upper reading sat at y≈623 in one frame instead of y≈581.

The live checks found one engine gap: destroying Maa's controller does not close the
driver, so a probe that left J and the left button down and exited that way left them
down system-wide until the key-ups were sent by hand. Only `run --queue` closed its
driver. Now a session owns the driver it opens (`DriverController.Close`,
`closeController`), a workbench owns its own across reloads, and the queue, which
shares one driver between sessions, keeps it with `Runner.KeepDriver`. Repeating the
check with only `Workbench.Close`, raw input logged both releases 3 ms after the close.
This also ends the helper of each run in a long-lived console, which used to stay until
the console exited. `TestSessionOwnersCloseTheDriver` and
`TestCloseControllerClosesTheDriverLast` cover the ownership on the simulator.

Validation on Windows amd64 with Go 1.27.3, on `732db79` with these changes: CGO-free
`go test -v ./...` (35 packages, one skip: `TestLiveAgentTurn`, which needs a live
model), `go vet ./...`, build, selftest (navigation leg, menu chain, `genshin_daily`,
`zzz_daily`), doctor (the input driver OK), `go test -race ./...` with no data race,
the Windows, Linux and both macOS builds, and `aliceloop bench --suite run --seeds 3`
at the baseline's pass rates on every scenario (`combined` 2/3 as before).

Not verified:

- `run` and `cook` end to end on this path: the ownership runs through their `Runner`
  and `Backend` on the simulator, and live only through a workbench.
- Genshin Impact and Zenless Zone Zero on Interception. Their live results predate it.
- The console's gate states, a second monitor, Stop during the permission prompt and
  closing the owning process during a held input through the helper.
- A device already in enforcement of the Windows Driver Policy. The drivers' SHA-1
  hashes appear in its audit and enforce files, and the clean load suggests those are
  exceptions, not blocks; the file format's meaning here was not documented.
- NCGuard: about 5 minutes of input without the game closing says nothing about what
  it logged, or about the account.

## 2026-11-02: CAPTCHA computer-use capabilities

Computer use now accepts explicit `captcha` blockers as well as unknown/start
screens. It adds a finite drag routed through Maa's Swipe and a `zoom` crop,
keeps the captured resolution by default, and requests high image detail.
The prompt covers sliders/puzzles, ordered characters/pictures and exact
letter/digit transcription from one or more images, including case and leading
zeros. Failed challenges can be reread and retried within 32 blocker steps and
the existing shared run cap (still 20 calls by default). Completion needs a
second `done` on a fresh full-screen model turn; a refreshed image alone is no
longer computer-use success, and the same catalog background no longer
prevents it.

The Windows driver previously did not implement `bridge.TextInput` at all.
It now types Latin letters, digits and spaces through Interception, including
through the elevated pipe. Text is mapped using the target thread's layout
and the sampled Caps Lock state; unsupported characters/layouts and active
modifiers are rejected before typing. Cancellation and focus loss release
character and Shift scan codes; uncertain releases are retried before the
helper acknowledges cancellation. General Unicode text input is not supplied.
The layout translation follows Microsoft's [VkKeyScanExW documentation](https://learn.microsoft.com/en-us/windows/win32/api/winuser/nf-winuser-vkkeyscanexw)
and [MapVirtualKeyExW documentation](https://learn.microsoft.com/en-us/windows/win32/api/winuser/nf-winuser-mapvirtualkeyexw).

Checked on macOS arm64:

- Before the fix, the new resolver regressions failed because `captcha` was
  declined, a changed challenge was immediately resolved, and zoom/drag could
  not deliver input. They pass after the change. The retry case crosses eight
  steps, preserves exact answers, retains the same background classification
  and requires fresh completion confirmation.
- `TestComputerZoomMapsDragBackToTheScreen` checks a native crop from a scaled
  overview and the translated drag endpoints and duration. Action validation
  rejects out-of-frame endpoints/crops and invalid durations. Missing/empty
  captures decline without acting on an old frame.
- `TestTextStrokeReleasesModifiersOnFailure` exercises scan-code release on
  cancellation, lost focus and a failed write. The elevated pipe test delivers
  `0aB39Z` unchanged, rejects control characters, waits for text release before
  cancellation acknowledgement and keeps the connection usable afterward.
- **Native Maa v5.14.3:** installed in an isolated cache without OCR/classifier
  models; `TestComputerCaptchaActionsThroughMaa` passed. A local HTTP model
  fixture sends zoom, drag, click, text, ENTER and two completion calls through
  the real Tasker, `AliceResolve`, direct actions and a synthetic controller.
  Maa delivered the expected crop-adjusted drag coordinates and 650 ms duration,
  click coordinates, exact text and ENTER code. This extends verification beyond
  protocol validation but does not test an actual model's visual reasoning.
- CGO-free full tests, vet, build, selftest and the full race suite passed. The four CI build targets
  (windows/amd64 with the GUI subsystem, darwin/arm64, darwin/amd64 and
  linux/amd64) and the Windows driver test binary cross-compiled. Doctor ran;
  the normal default runtime/OCR resources and provider key are absent, so its
  model fallback is off. The isolated native runtime above was explicitly
  selected for the integration test.

Still unverified: a real model/paid endpoint solving a CAPTCHA; actual GeeTest
sliders, puzzles and ordered-character challenges in a game; Win32 text-field
acceptance, Caps Lock and IME behavior on a live Windows target; success rates,
latency and cost. No real game, account or paid model endpoint was used here.
The model's second completion decision is a visual judgment, not a provider-side
CAPTCHA success receipt. Pause retains its existing screen-change rule.

## 2026-11-07: the fixes from the 2026-11-06 live night

On v0.4.0 the ZZZ daily of 2026-11-06 finished only in five starts (Combat
itself ran 320 → 2 unbroken, 16/16 deltas verified). Three causes are fixed:

- **Foreground unlock (engine).** The first start stopped at the title: the
  click's focus attempt was refused about a minute after the owner's UAC
  click, this app's window still in front. Since the switch to Interception
  the unlock ALT tap went through the driver; a `keybd_event` ALT from the
  same elevated runner focused the game each time that night.
  `focusInputWindow` taps ALT through SendInput again, as on 2026-10-29.
- **Dialogue options (recipe).** OCR read the video store's option as
  `>查看经营状况` (926 of 1046 results in one run; 30 of 252 on 11-02), so the
  anchored node never matched and the Video stage blocked twice after the
  store had opened. `Read.VideoView`, `Read.VideoLater` and
  `Read.CoffeeLeave` strip a leading `>` before matching.
- **Battery crop (recipe).** `Read.Battery` began inside the first digit
  (x=882) and read the handbook's `320/240` as 820, so `CF.Verify` refused a
  correct +80 coffee. It begins at x=868, after the icon.

Checked on Windows 11 amd64:

- Real Maa v5.14.3 over saved frames (a throwaway tool, not committed): the
  option nodes hit on the three blocked 11-06 frames where main's recipe
  missed, and still hit on the 11-02 frame that VD.View clicked. Four battery
  crops were compared on the 57 saved handbook frames; on the 25 with a
  reading, the recipe's node now reads 320 on the three 11-06 frames that
  read 820 and is unchanged on the other 22 (138 to 320). `不喝了` was read
  108 times in the saved logs and never with `>`.
- `TestWin32InputRecordSize`; the gated `TestFocusInputWindowLive`
  (`ALICELOOP_LIVE_FOCUS_TITLE`) against a Notepad window: SendInput accepted
  the record, but a lock that refuses a plain `SetForegroundWindow` could not
  be recreated with synthetic input from a helper process (three attempts),
  so the test skipped as inconclusive.
- CGO-free tests, vet (windows, linux and darwin), build, selftest, doctor,
  the four CI build targets and the win32 test binary passed. In
  `go test -race ./...`, `internal/webui`'s `TestNativeDryRunAsksThePage`
  failed once ("The script has no step for this round"); it passed alone and
  with its package on rerun.

Still unverified: a live ZZZ daily with these changes, and the unlock under
a real foreground lock left by the owner's own input.

## 2026-11-07: both dailies live on Genshin 7.2 and the fixed ZZZ recipe

Both dailies ran on the branch's build through the elevated runner, model
fallback off. Each failure was fixed in the recipe and the run repeated.

- **Genshin (client updated to 7.2 the same night).** Six starts, the last
  one passing (run `20261106T183004Z-aeb6c95a`): ToMondstadt by the region
  route, BenchWalk, a craft of 3 with one condensed already held (resin
  200 → 20, condensed 1 → 4: the first live run of that path), Heal skipped
  on a healthy party, the domain fight won, one condensed claim, commission
  0 → 4. The fixes are 7.2 layout changes (the region grid, the pin chooser,
  the guild of the player's region), CloseMap closing what a failed stage
  left open, and two HP/condensed crops. The result page's second condensed
  crop was checked offline on saved result frames only: the day's resin was
  spent before it could be rerun.
- **ZZZ.** The first start ran out of Video's 5 min on a new opening slogan
  (诚信经营，丁尼为本！) after the store had opened. With the slogan matched
  generally and `video_opened` a start screen, run
  `20261106T184513Z-4a70f674` passed every stage: VD.View clicked a
  `>查看经营状况` read (the 11-06 fix), CF.Verify confirmed 240 → 320 (the
  11-06 battery crop fix), and Combat went 320 → 2 with 16/16 deltas verified
  in one run.
- The SendInput foreground unlock never had to act: every input found its
  game already in front, so it is still without a live proof.

## 2026-11-08: both dailies unbroken on the 11-07 recipes

Both dailies ran on main 0308cf0 through the elevated runner, model fallback
off, each as one run with no `--entry` resumption and no recipe change.

- **Genshin 7.2** (run `20261107T214218Z-8e599e38`, 06:42-07:04): craft 2
  (condensed 3 → 5, resin 200 → 80), four domain wins, three condensed
  claims verified 5 → 4 → 3 → 2, commission 0 → 4 with 120/120 spent. The
  fourth win's claim was refused by a full artifact bag: in 7.2 the toast
  圣遗物背包空间不足 comes on the F at the tree, before any dialog, so the
  optional `Claim` failed as "dialog not reached". That is the owner's
  inventory, not a recipe fault.
- **ZZZ** (run `20261107T220832Z-6b24c886`, 07:08-07:41): `run` started the
  client and passed all five stages from the title in one run: Coffee
  240 → 320 verified, Combat 320 → 2 with 16/16 deltas verified.
- The SendInput foreground unlock again never had to act.

## 2026-11-09: the ZZZ daily on a fresh day, unbroken again

Run `20261108T200149Z-4fb927e0` (main 52b7c7c, elevated runner, model fallback
off) started at 05:01:30, after the 05:00 reset: the earlier hour still
belonged to the day already done on 11-08. `run` started the client and
passed all five stages from the title in one run (05:01-05:31). Coffee
verified 217 → 297; Combat went 297 → 19 in 14 fights, each delta verified,
and stopped below the cost of 20. No recipe or engine change was needed.

## 2026-11-11: a ZZZ hot update at login and a premature Rewards done

The first run stopped in Video at the title: a hot update after the first
点击进入游戏 (资源完整性校验, 加载配置数据中; resource R19916124 → R20245314)
showed the title again after the three allowed clicks were spent. With six
allowed, run `20261110T175527Z-7012957c` passed every stage from the title
(Coffee 240 → 320, Combat 320 → 2, 16/16 verified). Its Rewards stage ended
on RW.Done while the 400 tier still showed its claim badge, since a claimable
node is green as well. With the claims ordered before Done, a Rewards rerun
clicked the 400 tier and confirmed the 获得 receipt.

## 2026-11-13: both dailies on a fresh day

Genshin 7.2 (resource R49411577 after a hot update at the title) crafted 3
(condensed 1 → 4, resin 200 → 20) and won four challenges. The second win's
FindReward ran out of 3 min before its last sweep; with 5 min a rerun reached
the tree in 3 min 19 s. All four rewards were claimed, the artifact bag having
been cleared, and the commission went 0 → 4. ZZZ passed every stage from the
title in one run (Coffee 240 → 320, Combat 320 → 2 with 16/16 verified), and
Rewards clicked the 400 tier before judging done, as fixed on 11-11.

## 2026-11-14: the ZZZ daily with every daily reward checked

Run `20261113T200813Z-b66468c9` (main 4257a03) passed every stage from the
title in one run: Coffee 229 → 309, Combat 309 → 11 in 15 fights with every
delta verified, and Rewards clicked the 400 tier. A Handbook entry afterwards
showed all four activity tiers checked. The badges left were weekly or
periodic (丽都周纪 at 0/2100, 式舆防卫战 on the 作战 tab), not daily
rewards. Genshin's 每日委托奖励 is still not claimed by the recipe: it is
given by Katheryne at the guild, and the walk to her is not built
(`Guild` stops in the city), so the owner claimed it by hand on 11-13.

## 2026-11-15: Katheryne's rewards at the guild, live

The Genshin daily (run `20261114T201559Z-3528039e`, main 3f25e9d's recipe)
passed in one run from the welkin page: seven challenges, the condensed and
resin claims verified (200 → 160 → 120 → 81 → …), `Commission` 0 → 4/4 with
the 历练点 gift (长效历练点 730.2 → 726.2). The guild stages, new that
morning, then ran as `--entry` stages on the same day:

- `ToGuild` failed once: with the day's commissions done the map's region
  list drops its 每日委托 line and 蒙德 moves up to y≈150, above
  `Read.RegionMond`'s crop (data fix: the crop spans both positions).
- `GuildWalk` failed twice. One unreadable arrow after the first stride
  fell through to the next leg's start, so two legs were skipped and the
  walk ended at the 猎鹿人's counter (generator fix in `reckon`, shared with
  `BenchWalk`: the jiggle comes first and only without a heading). Then the
  legs, measured from BetterGI's teleport point, ran onto the 猎鹿人's
  terrace 6 m south of the street (data fix: measure from the real landing
  point, `BenchWalk`'s route start). The third try reached her prompt.
- `GuildTalk` and `GuildDaily`: her line 感谢你完成了今天的委托，这是给你的
  奖励。 and the 获得 receipt (原石 20, 好感经验 100, 摩拉 18175, 茶会序曲·拉花
  咖啡, 最胜紫晶碎屑). The talk then closed to the world, which `GuildDaily`
  did not yet accept as its end (fixed: `GDy.Out`).
- `GuildExpedition`, `GuildLeave`, `GuildCheck`: 全部领取 listed five
  finished expeditions (探索派遣限制 0/5), 再次派遣 sent them out again (5/5,
  19h59m), and the commission page read 今日奖励已领取, its red dot gone.
- With nothing left, `GuildTalk` → `GuildLeave` ran again: both options
  read white, so `GuildDaily` and `GuildExpedition` ended on her menu.
- The whole manifest on the finished day (run `20261114T211804Z-d4e2d5f4`)
  passed: no craft, no resin to spend (`DomainDoor` stopped at the
  entrance), `Commission` on 4/4, and all seven guild entries skipped on
  `Gd.Nothing`. A first try stopped in `Heal`: the map had been zoomed in by
  hand to measure the guild's position, the game keeps the zoom, and no
  statue was in view; with the zoom restored `Heal` passed.

No engine code changed. The bonus can be claimed once a day, so the guild
chain inside one unbroken daily, from login to `GuildCheck`, is still to be
seen on the next fresh day.

## 2026-11-17: both dailies, the guild chain on a fresh day

The Genshin daily (run `20261117T112911Z-c484d2fb`, main b2044e1's recipe)
crafted, won four challenges and claimed three condensed rewards; the fourth
reward's F went unanswered with the prompt still up, most likely the full
artifact bag of 11-08 (its toast was not captured) and no resin was spent.
`Commission` reached 4/4. The guild chain then failed four times, each fixed
in the recipe data:

- `GuildWalk`: the booth's awning hid 凯瑟琳 and left only her title line
  <冒险家协会接待员>, so the walk went on into the door and climbed it. Her
  tag now matches either line (OCR also split it as 会接待员 / 琳).
- `GuildWalk`: an overshoot climbed the wall by the next shop. A climb
  (the Space label at the bottom right) is now dropped with X, backed off
  with S, and followed by a camera sweep for her tag.
- `ToGuild`: the map's resin `24/200` read as `17200` in the old crop and
  the map was never recognized; `[1040,22,130,36]` reads all 14 saved maps.
- `GuildWalk`: the last leg's three extra strides carried the walk onto the
  booth roof; it now takes one, then the sweep.

Run `20261117T121307Z-c9c35bbe` then passed `ToGuild` through `GuildCheck`:
the daily bonus was claimed, the expeditions were re-dispatched, and the
commission page read 今日奖励已领取.

ZZZ (run `20261117T121717Z-8c675068`) stopped in `Video` on a new 7-day
login event, 「嗯呢」从天降 (累计登录7天, the day's card reading 领取×01),
which the catalog did not know. The shared popups now claim that day's
reward, close its 获得 receipt (邦布券 ×1) and leave by the back arrow.
Run `20261117T122806Z-4bb02b4d` then passed every stage from that page:
Coffee 240 → 320, Combat 320 → 2 in 16 fights with battery deltas, and
Rewards claimed the 400 tier. A `Handbook` entry afterwards showed all four
activity tiers checked; only the weekly 丽都周纪 badge was left. No engine
code changed.

## 2026-11-20: both dailies on a fresh day, login handled by the recipes

The runs were held until 05:01:30 JST, past the daily reset.

ZZZ (run `20261119T200131Z-089d57f5`) was refused at the start: a second
7-day login event, 决战于黎明之前, says 累计签到7日 where 11-17's said 累计登录.
The page signature and its guards now accept both. Run
`20261119T200247Z-d03a62ba` then claimed the day's 菲林 ×60, closed the page
and passed every stage: Coffee 240 → 320, Combat 320 → 2 in 16 fights with
battery deltas, and Rewards claimed the 400 tier. A `Handbook` entry
afterwards showed all four activity tiers checked.

The Genshin runner launched the game, but no start screen named its title.
Earlier nights had clicked the title from outside the recipe. Four data
fixes followed:

- `Close` logs in. The title is recognized by 开始游戏 alone, since the
  点击进入 hint under it pulses and fades out on some frames. After the click
  and a hot update (R49411577 → R49530578) comes a door screen with
  点击进入 in a bar along the bottom, which `Close` clicks as well.
- Run `20261119T204751Z-7d9fc7f8` went from that door through the welkin
  page to the world. It crafted 3 (condensed 1 → 4, resin 200 → 20), won
  the first challenge, and passed `Commission`, `ToGuild`, `GuildWalk` and
  `GuildTalk`. The 11-17 walk fixes held on their first fresh-day run.
- The reward was not claimed. F on 领取奖励 at the tree opened no dialog,
  as on 11-08 and 11-17: in 7.2 a full artifact bag refuses the claim at
  the F. The four condensed resin are left for a claim after the bag is
  cleared.
- `GuildDaily` stopped on her receipt: its sparkle read as "、 获得", which
  `^\W?获得$` refused. Every receipt now allows any marks before 获得.
- `GuildExpedition` collected and re-sent the expeditions, then stopped on
  her greeting. Maa's batched OCR read the talk's 自动 label as "一7" for
  30 s, although the same frames read 自动 when OCR'd alone, so the line was
  never advanced. The label now reads a tight crop without detection
  (`only_rec`). It matches every 11-17 and 11-20 talk frame and none of 32
  others.

With those fixes the chain from `GuildDaily` to `GuildCheck` passed. The
commission page read 每日委托奖励 4/4, 原粹树脂消耗 120/120 and
今日奖励已领取. No engine code changed.

## 2026-11-22: ZZZ unbroken; Genshin held at 2/4 by a full artifact bag

The runs were held until 05:01:30 JST, past the daily reset.

ZZZ (run `20261121T200143Z-d5815b14`) passed every stage from the title in
one run, with no change: Coffee, Rewards, and Combat down to 2 battery. A
`Handbook` entry afterwards showed all four activity tiers checked.

Genshin (run `20261121T203541Z-bd2c3e6f`) logged in through the title, but
the day could not be completed on this account's state:

- Four condensed resin were left from 11-20, so the bench could craft only
  one (the cap is 5): 60 of the day's 120 resin. The first challenge was
  won and its reward refused at the F once more (the full artifact bag of
  11-08, 11-17 and 11-20). With the condensed resin at its cap and the
  domain refusing claims, the recipe has no other way to spend resin: the
  day stays at 原粹树脂消耗 60/120 until the owner clears the bag. Five
  condensed and 140 resin are unspent.
- `Commission` passed without claiming: it tapped the 历练点 gift only at a
  full allowance, while 60 resin had already opened two of the four
  rewards. It now taps whenever resin is spent and the gift is red. Run
  `20261121T205853Z-c38abe22` claimed the two (原石 ×20, 0/4 → 2/4,
  长效历练点 unchanged at 714.2). The other two, and Katheryne's bonus that
  needs 4/4, are not claimed.
- `GuildWalk` failed: the second leg was walked at 121-127°, inside its
  20° band, ran into the planters of the house on its left 15 m short of
  the booth and climbed it. From there her tag is too far to show, so the
  sweep found nothing. BetterGI's third point is moved 3 m to the right of
  that leg, onto the open square. The walk then passed twice
  (`20261121T204938Z-e7703661`, `20261121T205918Z-29bdef47`), the first
  with a stride at 121° again.
- `GuildExpedition` collected and re-sent the expeditions.
  `GuildDaily` had nothing to do (her 每日委托 line is not offered below
  4/4) and `GuildCheck` reports the page without 今日奖励已领取, which is
  the true state.

All three changes are recipe data; no engine code changed. A malformed
harness request (an empty file) made the elevated runner start the desktop
console, which blocked its queue; the last three runs went through that
console's `/api/runs` instead.

## 2026-11-23: ZZZ unbroken; Genshin spent nothing, its artifact bag at 2720/2700

The runs were held until 05:01:30 JST, past the daily reset.

ZZZ (run `20261122T200136Z-f41a9781`) passed every stage from the title in
one run: the day's 累计签到 reward, Coffee, Rewards, and Combat from 318 down
to 0 battery. The `Handbook` entry afterwards failed on an ambiguous screen:
Monday's weekly list reads 累计登录次数 1/4, which the 7-day login page's
signature 累计(登录|签到) also matched. The signature now includes the day
count (累计登录7天, 累计签到7日). It matches the event frames of 11-17,
11-20 and 11-23 and not the handbook. The entry then passed
(`20261122T203831Z-4af68157`) with all four activity tiers checked.

Genshin (run `20261122T203908Z-d604e272`) could spend no resin at all:

- The inventory's artifact tab reads 圣遗物 2720/2700. That is the cause of
  the claims refused at the F on 11-08, 11-17, 11-20, 11-22 and today.
- Five condensed resin and 200/200 resin: the bench cannot craft at the
  cap, and the domain refuses the claim. The commission page stayed at
  每日委托奖励 0/4 and 原粹树脂消耗 0/120, so nothing was open for
  `Commission` to claim and Katheryne offered no bonus.
- `GuildWalk` passed in the full run (the third pass since the 11-22
  waypoint change), and `GuildExpedition` collected and re-sent the
  expeditions.
- At 200/200 the map's condensed count sits at x 941, outside the first
  crop: five read as nothing, so the bench chain ran, and `CraftOpen` and
  `CraftMake` failed (optional) on a panel that cannot craft. A third crop
  on that position now skips the chain. On the 14 most recent map frames it
  hits today's alone; it has not run live.

Both changes are recipe data; no engine code changed. The Genshin daily
stays incomplete until the owner clears the artifact bag.

## 2026-11-28: both dailies complete, every reward claimed

The runs were held until 05:01:30 JST, past the daily reset.

ZZZ (run `20261127T200141Z-9d22ad52`) passed Video, Lottery, Coffee (battery
240 → 320) and Rewards, then `Combat` stopped on the Combat Simulation
list: the 「数据悬赏」 event puts a banner above the rows and moves
基础材料 and its 前往 62 px down, out of both crops. The crops now span the
row with and without the banner. A `Combat` entry
(`20261127T201354Z-7b41c0d1`) then went 320 → 2, and a `Handbook` entry
showed all four activity tiers checked.

The Genshin artifact bag had been cleared (2440/2700 after the day's
claims), so the day could spend its resin again. Run
`20261127T203347Z-c6ae5d94` crafted 3 (condensed 0 → 3, resin 200 → 20),
won and claimed once (3 → 2) and passed `Commission` (0/4 → 4/4, 120/120).
Two things failed:

- The challenge loop ended with two condensed left. On the probe's frame
  the first result-page crop read the 2 as "3" at score 0.12, although it
  had read 2 on the claim's verify frame a second earlier, so the two crops
  disagreed. With the condensed icon in the bar, the second crop alone now
  counts what is left. On the past probe frames it ends the loop where the
  old condition did and continues on that day's frame. Run
  `20261127T204746Z-5fd35aeb` then repeated the loop twice and spent both
  (2 → 1, then 1 → 0).
- `GuildWalk` failed three times, with 八重神子, 迪奥娜 and then 桑多涅 in
  front. The last fight leaves whoever finished it in front, and the route
  was walked with 桑多涅. 八重神子 ended at the foot of the booth's stairs,
  where her tag stands at y 85-130, above the crop's 120. 迪奥娜, whose low
  camera looks through the tavern's terrace tables, ended among them. 桑多涅
  climbed a wall at the end of the last leg; after the drop, a pillar left
  only 凯 and 冒险家协 on the two sweep frames before the tag left the view.
  The walk now brings slot 1 to the front first, the tag crop starts at
  y 50, and 凯 or 冒险家协 alone count. The slot boxes' white counts could
  not tell the active slot (358-496 for every box), so 1 is pressed
  unconditionally. The broader pattern hits none of 167 other world frames,
  except one where she really stood in view.

The guild chain then passed in one go (`20261127T210859Z-5fdece99`): the
walk reached her prompt without a sweep, and `GuildDaily` and
`GuildExpedition` collected her bonus and the expeditions and re-sent them.
The commission page read 每日委托奖励 4/4, 原粹树脂消耗 120/120 and
今日奖励已领取, with all four 历练点 stages checked. The crop and pattern
changes for her tag were not exercised by that pass. About 22 resin are
left, below one claim.

All four changes are recipe data; no engine code changed.

## 2026-11-29: both dailies complete after five data fixes

ZZZ, client 3.3.0 (run `20261128T201118Z-0f2c107a`), stopped at the title.
After the second click on 点击进入游戏 the hint turned into 加载配置数据中
between the screen check and the Enter step's own capture. The failed step
went straight to the blocker, and the title was back seconds later. A failed
Enter now returns to the step list, whose Wait outlasts the loading. The
next run (`20261128T201321Z-cae5eac8`) logged in with one click, so that
path has not run live. It passed every stage: Coffee 240 → 320, Combat
320 → 2. A `Handbook` entry showed all four activity tiers checked.

Genshin (run `20261128T204804Z-d5a846b0`) failed twice:

- `CraftOpen` read the panel's lone 0 condensed as "o" and nothing was
  crafted. The count's crop is now recognition-only over [1062,24,44,34]:
  it reads 14 of the 15 saved panels and 24 of 27 snapshot frames, against
  11 and 22 before; its one miss is 11-28's panel. A reading cannot fall
  back to a second crop: the engine turns an `Or` node into one box
  without text.
- `FindReward`: the fight left 迪奥娜 in front. Thirteen sweep steps turned
  the camera only from her back to her face, about 14° a step rather than
  the 28° the recipe assumed, so the first sweep never faced the tree. The
  second found it, but the approach ended at the foot of the tree's stairs,
  where none of the templates matched the trunk from her low camera, and
  the sweep turned away. The domain timed out with the reward unclaimed (no
  resin was spent on it). The sweeps now take 26 steps, and FindReward
  brings slot 1 to the front first, as `GuildWalk` does since 11-28.

Run `20261128T212106Z-e0fc24da` then crafted 3 (condensed 0 → 3, resin 200 →
20) and won and claimed twice. In the third fight 桑多涅 fell. The revive
dialog was cancelled, and the summons finished the last enemy while the
bail looked for a countdown to leave by. It found none and stopped on a
won challenge. The bail now ends on a win (`CB.Won`); that has not run live.
Because 1 on a fallen slot 1 opens the same dialog, `FindReward` and
`GuildWalk` now cancel it after their switch.

Entries from `FindReward` to `GuildCheck` (`20261128T213907Z-8fd49f3d`) then
passed in one go. Both cancels ran (桑多涅 was still down), the sweep took
19 steps, and the last condensed was claimed. The commission page read
每日委托奖励 4/4, 原粹树脂消耗 120/120 and 今日奖励已领取, with all four
历练点 stages checked and the expeditions re-sent. 桑多涅 stays fallen until
the next run's `Heal` reaches a statue.

All five changes are recipe data; no engine code changed.

Afterwards the engine gained the reading the panel needed: a text or
number reading of an `Or` node is its first branch that hit, with that
branch's text and box (contract R5). Before, a reading of an `Or` was its
combined box without text, so a count could not fall back to a second crop.
The craft panel's count is now the `Or` of the two crops: recognition-only
[1062,24,44,34], which misses 11-28's 0, and [1060,24,60,34], which misses
11-29's. Read through the engine's own observation, it gives the right
count on all 45 saved panel, snapshot and final frames. It has not run live.

## 2026-12-08: the first live derive cooks, and two derived recipes farmed

The owner asked for one more recipe per game, made with the cook's derive
(`--attach` of the example). ZZZ was to farm fire skill materials, and
Genshin the 千岩 domain. Both cooks ran through Codex (`codex-cli
0.167.0-alpha.3.2`, a ChatGPT login; [coding-agents.md](coding-agents.md)).
The cook ran in an elevated process with stdin from a file, so `ask_user`
was refused. The derived recipes stayed outside the repository.

The first ZZZ cook stopped at round 6. Every capture came back at the
window's 1920x1080, so the base's 1280x720 nodes missed the real title. The
workbench turns Maa's raw-size mode on before the first capture.
`Workbench.Load` then set only a short-side target, which leaves raw-size
mode on. It now turns raw-size mode off. `find_window` and a resumed cook's
reconnect load a recipe that has a client size at once, so the first frame
is scaled too. `TestWorkbenchScalesToTheClientSize` fails without the fix.

ZZZ (`zzz_fire_skill`): the second cook took 40 rounds. It found
代理人技能 below the 实战模拟室 list's first screen and its fire template
升温测试, at 100 battery a run. It patched the selection with the battery
and cost readings doubled.

It could not run Combat. The input gate before `run_entry` wants every
input node the entry reaches confirmed live, including login popups that
do not appear that day. Done criterion 3 wants every screen. So a derived
daily recipe cannot end `verified`. The cook first patched
`game.start_screen` to unlock input, then began adding a probe entry, and
was stopped there.

The recipe, minus the probe nodes, was then run with `aliceloop run`, and
two failures followed:

- The simulation list never scrolled. Maa places a Scroll action's target
  with a contact-less TouchMove, which `DriverController` refused, so the
  wheel turned where the last click had left the cursor: the handbook's
  side menu. A contact-less TouchMove now keeps the point for the next
  wheel turn. `TestScrollActionTurnsTheWheelAtItsTarget` fails without the
  fix. The base recipe's handbook scrolls had worked only because the
  cursor happened to be over the list.
- Video stopped on an ambiguous screen. The 全新放送 login event now also
  reads 累计登录7天 with days to claim, so `login_event` and `login_days`
  both hit. `login_event` now needs the day count absent (a data fix in
  `examples/zzz_daily`). Checked offline on the blocked frame: it reads as
  login_days, and the claim node hits day 04.

Run `20261207T204610Z-c5d14f36` then passed all five entries. Combat went
代理人技能 → 升温测试 in four fights, 320 → 1, every spend verified; the
editor cut the last fight to 20. The 全新放送 popup did not show again, so
its days 04–05 are still unclaimed.

Genshin (`genshin_qianyan`): 千岩牢固 and 苍白之火 drop in 山脊守望, not
芬德尼尔之顶 (BetterGI's `tp.json`). The task book was corrected before
the cook. The cook took 55 rounds. Its new `Domain` path is 冒险之证 →
秘境 → the row's pin → 千岩牢固 in the drop details → teleport, and it passed
`run_entry` live. It retuned the door walk, then stopped at
`DomainDoor`'s gate as the task book asked.

Live runs needed four data fixes, all in the derived recipe:

- The base's tree templates never matched 山脊守望, and once matched a
  sealed door. The tree stands in the stair alcove east of the pillar.
  Three crops of it from judged frames now replace them in `Tree.Any`, at
  count 100. On 236 saved frames they hit only the alcove (real views
  scored 106–782, other doorways 33–86).
- A fight that ended against a wall left the camera facing it. FindReward
  now steps back with S for 2 s before the sweep.
- The approach was still on course when FindReward's 5 minutes ran out.
  FindReward now has 9 minutes; the domain leaves about 16.
- On the stone stairs `Read.Prompt` read a stray 一, and the cook's
  "no prompt at all" condition held the door walk. The walk now waits for
  the 山脊守望 prompt only.

Over seven runs every fight but one was won. That one ended with a fallen
slot, the revive dialog cancelled and the domain left. FindReward found the
tree in 3 of 9 tries. Of the misses, two were the old templates, three a
corner or the outdoor platform, and one the time limit. Three condensed
resin were claimed (3 → 0,
three drops each). Run `20261208T000011Z-c2867c9f` then passed
from Close to GuildCheck: 每日委托 4/4, 原粹树脂消耗 120/120, Katheryne's
bonus claimed and the expeditions re-sent. The last two data fixes (the
head-on template and 9 minutes) were made after that run and checked
offline only.

Engine changes: the cook's capture scaling and the Scroll target. Data
changes: the ZZZ login signature in the example, and the derived recipes
outside the repository.

## 2026-12-10: ZZZ complete after two data fixes; Genshin stopped by a new party

ZZZ, client 3.4.0, started at 05:14, just after the reset. Two data fixes:

- Run `20261209T201413Z-5d3d2740` stopped in Video. After the first click
  into the game the client showed 提示 游戏数据已更新，请重新登录 with one
  确定. That prompt is now the `relogin` screen, also a start screen, and
  every handbook chain clicks 确定 before trying the title again. OCR
  splits the line at the comma on some frames, so the step's check reads
  only 游戏数据已更新.
- Run `20261209T201904Z-9be4a5aa` passed the prompt and the title, then
  stopped on 全新放送: days 04 to 06 were claimable together. The claim
  target read three 领取 boxes, and the engine refused the click.
  `Read.LoginDayClaim` is now an `Or` of 153 px crops, one card apart,
  which reads as the leftmost claimable day (day 04, 领取 at x 714 on the
  blocked frame). One click claimed all three days (加密母带 ×3).

Run `20261209T202134Z-27edaa12` then passed all five entries: Coffee
240 → 320, all four activity tiers checked at 400, and Combat in 16 fights,
320 → 2, every spend verified.

Genshin (`genshin_daily`, run `20261209T205308Z-3a525b11`) crafted three
condensed resin (0 → 3, resin 200 → 80), then stopped in `Domain`. The
owner's party is now 薇斯纳, 奥黛塔, 沃雅妮莎, 珐露珊, and it already was on
the morning of 12-08. The character page's bar now lists the whole roster,
and four Q presses showed 薇斯纳, 爱诺, 阿罗夏 and 伊法 but never 桑多涅.
Besides the domain choice, the rotation, the heal and the guild walk's lead
also assume the old party. The owner chose to finish the day with the
derived `genshin_qianyan` recipe (山脊守望), which fought with this party on
12-08.

Its first run (`20261209T210338Z-c43b720f`) won the fight and found the
tree. The one F at 领取奖励 opened nothing, and Claim gave up on the world.
The run then went on to Commission, where 每日委托 went 0 → 4 (原粹树脂消耗
120/120, from the crafting). Katheryne's bonus was claimed, the expeditions
were re-sent and GuildCheck passed. The teleport to the guild lost that
win's reward. `ClaimOpen` now presses F once more while the prompt stays,
and checks for the bag-full toast 1.2 s after F (a data fix in the base
recipe and in the derived copy). That path has not run live: the next five
tries (two full runs and three `--entry FindReward` retries inside the won
domain) never found the tree. FindReward found it in 1 of 6 tries today,
against 3 of 9 on 12-08. The misses ended facing a wall in a corner. Every
fight was won. The three condensed resin are still unspent.

## 2027-01-01: both dailies complete; click_offset

ZZZ, run `20261231T162512Z-1e851ed8` (01:25 to 01:47), passed all five
entries unbroken with no change: Coffee 240 → 320, all four activity tiers
checked at 400, and Combat 320 → 1, every spend verified.

Genshin ran the derived `genshin_qianyan` recipe (山脊守望; local, not in the
repository) with a party that had changed again: 薇斯纳, 安娜丝塔夏, 沃雅妮莎,
钟离. It took four runs. The first three stopped on:

- The title (`20261231T164749Z-cf1bfaaf`): client 7.3.0 draws 开始游戏 about
  25 px lower, and the crop cut it. Data fix.
- The world (`20261231T165219Z-53f16aea`): `Read.Party` named the owner's
  four earlier characters, so the new party read as an unknown screen. Any
  name of 2 to 8 characters now counts. Data fix.
- The fifth trip to the domain (`20261231T165713Z-3151048b`), after four wins
  and four claims. The handbook's pin has the same picture on every row, and
  its template scored 0.87 to 0.93 on right and wrong rows alike, although
  OCR read the 山脊守望 row twice. The recipe schema could not name "the
  control in this label's row", so this is an engine change:
  `AliceRequire` takes `click_offset` (contract R5). The same run also failed
  the check of a good claim (5 → 4) because the second crop read the 4 as 1;
  that crop is now the digit's own cell (21 of 21 saved result frames).

Run `20261231T172326Z-5d7b9d88` (02:23 to 02:48), started on the world, then
passed every entry: crafting, three wins, condensed 3 → 2 → 1 → 0,
the commissions at 4/4 and 120/120, Katheryne's bonus, the expeditions, and
GuildCheck on 今日奖励已领取, with 25 resin left. `click_offset` opened the
right domain on all three trips. The new claim crop verified 3 → 2 and 2 → 1;
the last claim ends on the resin row, since the page hides a count of 0.

FindReward reached the tree in all seven wins of the last two runs (1 of 6 on
12-10), after templates of the stairs were added to the derived recipe. It
was still slow in three of them. An oblique template of the archway and a
shorter approach are in the local recipe, checked on saved frames only.

Not run live: the repository's own `genshin_daily`, which shares the title,
party and claim fixes but still assumes the old party in its rotation.

## 2027-01-01, evening: the next day's dailies; a new login event

ZZZ: run `20270101T124016Z-83aa8a45` failed in Video. After the login the
client showed a 7-day event named 惊喜派送中, with neither 全新放送 nor
累计登录7天 on it, and the chain waited seven minutes on an unknown screen.
The new `login_cards` screen is known by its layout (DAYS cards over 领取,
已领取 or 未解锁 bars), so the next event's name should not matter. It has no
hit on 280 older frames, 26 of them login pages. Run
`20270101T125124Z-eb9a671c` started on that page, claimed day 01, closed the
page and passed all five entries: all four activity tiers checked at 400, and
Combat 283 → 5, every spend verified.

Genshin (the derived `genshin_qianyan`): run `20270101T132711Z-7c55dab7`
logged in, won four fights, found the tree each time and claimed with 40
original resin each (down to 16 left), and reached 4/4 commissions. Two
stages failed:

- `CraftOpen` (optional) read no condensed count, so nothing was crafted and
  the claims used original resin. The panel's top bar is right-aligned, and
  with 7 digits of Mora instead of 8 it sat further right than both crops. A
  third crop covers that place; the count now reads on all 12 saved panels.
  Not run live.
- `GuildWalk` drifted and ended on the tavern's terrace. Run
  `20270101T135830Z-66042868` repeated the teleport and the walk, reached
  Katheryne, and finished her stages with GuildCheck on 今日奖励已领取. The
  manifest now makes that second attempt itself when the first walk fails.
  The skip condition is checked on the saved frames of both walks; the
  automatic second attempt has not run live.
