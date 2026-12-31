# AliceLoop contract

What a recipe is, what a run does, what a cook does, what a model may decide during a run and what both leave behind, on one page, written from the code.

## 0. How to read

Clause ids: **R** the recipe (`recipe.json` and its directory), **N** a run (`aliceloop run GAME RECIPE`), **C** a cook (`aliceloop cook`, the console's 烹制), **D** the decisions a run may hand to a model, **E** the evidence, **S** the standing rules. Each clause has the anchor of its id (`contract.md#c4`).

A clause is a statement, then **Enforced by** (the function or file that makes it true) and **Proved by** (the test that fails when it stops being true), or **not proved** when no test does, so the gap stays visible. "(Maa)" marks a test that needs the MaaFramework runtime and skips without it, so CI does not run it; "live" marks what only a run against a game has shown ([verification.md](verification.md)).

The lists between `<!-- sync:… -->` markers and the two passages between `<!-- guide:… -->` markers are compared with the code by `pkg/harness/contract_test.go`, which also checks that every test cited below exists and every link to a clause resolves; the rest is prose kept true by review. Change a clause in the commit that changes its code; a failing sync test says which side to update.

[harness.md](harness.md) holds the cook's mechanics (request formats, the spend guard, stopping inside native code, the console's API, the dry run, cost and the verification history); [design.md](design.md) the rationale (§8) and the owner's decisions (§9). Where either disagrees with this page, the code and this page win.

`harness.Build` is one cook session. The type keeps the name of the former `aliceloop build` command (renamed `cook` on 2026-10-30), and `harness.Guide`, the cook's system prompt, still calls the cook "the build".

## R. Recipe

<a id="r1"></a>**R1. A recipe is a directory** Maa loads as a resource: `recipe.json` (`recipe.Recipe`, version `aliceloop.recipe/1`), `pipeline/<name>.json` generated from it by `Recipe.MaaPipeline` and never edited by hand, `image/` (templates) and the attachment files. Loading decodes `recipe.json` strictly (an unknown field is an error), validates it (R2–R8), checks every attachment's SHA-256 and refuses a pipeline that differs from the generated one.\
*Enforced by* `recipe.Load`, `Recipe.Write` (`pkg/recipe/files.go`). *Proved by* `TestWriteLoadPinsAttachmentsAndThePipeline`, `TestMenuChainBecomesAMaaPipeline`; `Load`'s unknown-field refusal: not proved (a patch's: `TestJSONPatch`).

<a id="r2"></a>**R2. `recipe.json`** has these fields and no others.

<!-- sync:recipe-fields -->

| Field | Meaning |
| --- | --- |
| `version` | `aliceloop.recipe/1` |
| `name` | `^[A-Za-z0-9_.-]{1,96}$`: the pipeline file's name and the library key (R9) |
| `game` | which game, and how `run` finds it (R3) |
| `client_size` | `[w, h]`, 320×180 to 16384 a side: the client pixels every roi, rect, template and pixel count is in. A session scales a capture of the same aspect ratio to it and refuses another aspect ratio; absent, captures keep their size |
| `entry` | a node: what a one-node `agent.Runner` run posts; `run GAME RECIPE` executes `entries` |
| `nodes` | 1–2000 nodes with unique names (R4, R5) |
| `screens` | the screen catalog `{name, signature}`, each signature a node: what `AliceScreen` and the start check classify by |
| `avoid` | labels no input may target (R6) |
| `attachments` | per-game files pinned by digest (R7) |
| `entries` | the sequence a run executes, at most 64 (R8, N5) |
| `recoveries` | at most 25 `{node, description}` (1–200 characters), the nodes the model resolver may run on a blocker (D4) |
| `self_calibrate` | optional: `when` (a condition node), up to 32 `mask` boxes `[x, y, w, h]` within `client_size`, `yaw_px_per_degree`, `pitch_px_per_degree`, `hfov_deg` (yaw gain or field of view required); `run` measures the camera's mouse gain before the first entry ([selfcal.md](selfcal.md)) |
| `state` | optional: the run's estimated state, 1–64 `readings` `{name, node, kind, every_ms, valid_when}` and 1–96 `fields` `{name, type (bool, number, gauge, enum, text), from, pattern, full, cases, map, default, estimate, invalidate_on}`; `AliceState` judges it ([state-design.md](state-design.md)) |
| `combat` | optional, needs `state`: the game's profile for fights (`pkg/fight`, [combat.md](combat.md)): `roles` (for each role a fight judges, a condition on the state), `numbers` (the state field of `target.hp`, `target.distance` and `self.hp`), `marker` (the target's mark on the screen: boxes, colour, least pixels, `hfov_deg`), `sight` (optional: a detector of the enemies' name plates, `model`, `foes`, `conf`, `boxes`, `hfov_deg`; needs `model_python`, [sight.md](sight.md)), `acquire`, `face`, `approach`, `rotation`, `evade`, `deselect`, `loot`, `reach`, `lead`, `keys`, `move`, `camera`, `timing`. An `AliceCombat` node with a `fight` block fights by it |

<!-- /sync -->

`harness.Guide` names each of these and those of `game`, `entries`, `repeat` and `recoveries`, `version` aside, which the harness writes. `recoveries` is written with `json_patch`: `set` does not take it.\
*Enforced by* `Recipe.Validate` (`recipe.go`), `harness.Guide`. *Proved by* `TestContractRecords` (the table), `TestValidationRefusesUnsafeOrDanglingData`, `TestRecoveriesAndAbsentValidate`, `TestGuideNamesEveryRecipeField`.

<a id="r3"></a>**R3. `game`** names the game and how a run reaches it.

<!-- sync:game-fields -->

| Field | Meaning |
| --- | --- |
| `id` | `^[a-z0-9][a-z0-9_]{0,63}$`, the key of `~/.aliceloop/games.json` |
| `title` | the game's name, not blank |
| `window_title` | the visible window title, exact or a substring |
| `process_name` | the executable's file name, no path; a window of another process is not the game |
| `language` | the client's language tag (`zh-CN`), the language of the OCR labels |
| `platform` | `windows` or `android` |
| `start_screen` | the catalog screen the entries start from; required when there is a catalog |
| `other_start_screens` | further catalog screens the first entry may start from; needs `start_screen` |
| `elevated` | the game runs as administrator: `run` starts it with `runas`, input goes through the elevated helper |

<!-- /sync -->

*Enforced by* `Game.validate` (`manifest.go`). *Proved by* `TestContractRecords` (the table), `TestManifestBlocksAreValidated`, `TestEntryConditionsAreValidated`.

<a id="r4"></a>**R4. A node** is `{name, recognition, action, next, on_error, timeout_ms, rate_limit_ms, pre_delay_ms, post_delay_ms, max_hit, inverse, anchor}`. Its recognition and its action are each a `type` plus exactly the parameter block that type needs (R5); a recognition may add an `roi`. `next` and `on_error` hold at most 64 `{node, jump_back, anchor}`; timings and `max_hit` are 0–3600000 (Maa's −1, wait forever, is refused). Every name the recipe references must be one of its nodes: next and on_error (anchors aside), And/Or members, targets, readings, decide candidates, the absent and bearing nodes, macro watch, until and aim nodes, reflexes, signatures, entries, conditions and recoveries.\
*Enforced by* `Recipe.Validate`, `validateNode`, `only` (`validate.go`). *Proved by* `TestValidationRefusesUnsafeOrDanglingData`, `TestMinimapLegValidatesItsReferences`.

<a id="r5"></a>**R5. The node types** are exactly those the validator accepts: Maa's own, which Maa runs, and AliceLoop's (`pkg/node`), registered as Maa custom recognitions and actions by `pkg/maaext`. Maa's `Command` and `Shell` are absent (recipe data never starts a process), and so are its other types (`NeuralNetworkDetect`, `MultiSwipe`, `Custom`); no type replays recorded input.

<!-- sync:recognitions -->

| Recognition | From | Block | Meaning |
| --- | --- | --- | --- |
| `DirectHit` | Maa | — | always hits; with an `roi` the roi is the box (a fixed point) |
| `OCR` | Maa | `ocr` | text matching a regex of `expected`, a box per match |
| `TemplateMatch` | Maa | `image` | a template under `image/` (method 5, 3 or 10001, thresholds, green mask) |
| `FeatureMatch` | Maa | `image` | a template matched scale- and rotation-invariantly (`count`, `detector`) |
| `ColorMatch` | Maa | `color` | at least `count` pixels inside `lower..upper` (method 4 RGB, 40 HSV, 6 GRAY), optionally connected |
| `NeuralNetworkClassify` | Maa | `classify` | an installed classifier model over the roi or the frame; hits when its top class is an `expected` label |
| `And` | Maa | `all_of` | every named node hits |
| `Or` | Maa | `any_of` | one of the named nodes hits; as a reading it is its first branch that hit, an OCR branch with its text and box, so a count can fall back to a second crop (an `And` reads as its combined box, without text) |
| `AliceScreen` | AliceLoop | `screen` | classifies the frame by the catalog (one signature hit names the screen, none is `unknown`, a real state, several `ambiguous`, which never matches); hits when the screen is in `expect` |
| `AliceCompare` | AliceLoop | `compare` | exact-decimal comparison of a number reading with another or a constant, or (`previous`, 2026-11-11) with its own readings by this node over the last `within_ms`: `lt` fell below the highest, `gt` rose above the lowest; a missing number, or no reading in the window, misses |
| `AliceDecide` | AliceLoop | `decide` | 2–26 candidates; the eligible ones decide which `next` follows (D1) |
| `AliceHeading` | AliceLoop | `heading` | the facing a HUD marker shows, in degrees clockwise from up, as the hit's text |
| `AliceBearing` | AliceLoop | `bearing` | the bearing, distance or turn between two nodes' boxes, as the hit's text |
| `AliceAbsent` | AliceLoop | `absent` | hits when the named node misses: a negation inside And/Or and in conditions |
| `AliceState` | AliceLoop | `state` | updates the run's estimated state from the frame (the recipe's `state` block, [state-design.md](state-design.md)), then hits when `when` is true on it; a field unknown or stale makes a condition unknown, which never hits |

<!-- /sync -->

<!-- sync:actions -->

| Action | From | Block | Meaning |
| --- | --- | --- | --- |
| `DoNothing` | Maa | — | no input |
| `Click` | Maa | — | a tap on the node's box, another node's box (`target.node`) or a `rect`, plus `offset`, as recognized before `pre_delay` |
| `LongPress` | Maa | — | a held tap of `duration_ms` |
| `Swipe` | Maa | — | from `target` to `end` over `duration_ms` |
| `Scroll` | Maa | — | the wheel by `dx`/`dy`, multiples of 120 |
| `ClickKey` | Maa | — | taps `keys` (controller key codes) |
| `LongPressKey` | Maa | — | holds `keys` for `duration_ms` |
| `KeyDown` | Maa | — | presses one key (`auto_up`) |
| `KeyUp` | Maa | — | releases one key |
| `InputText` | Maa | — | types `text` |
| `StopTask` | Maa | — | ends the task |
| `AliceRequire` | AliceLoop | `require` | on a fresh frame: observes its readings, needs `when` to hold on positive evidence and exactly one target box free of avoided labels, then sends one click (at the box's center, or moved from it by `click_offset` to a point on the same frame), key, bounded hold, relative `move` or timed `macro` (optionally observed: `watch`, `repeat`, `until`, `aim`); a frame that does not authorize is retried on up to `rescans` (default 2) frames 500 ms apart, then the node fails with no input |
| `AliceSnapshot` | AliceLoop | `snapshot` | records 1–16 number readings as exact decimals under an `id` |
| `AliceVerifyDelta` | AliceLoop | `verify_delta` | checks the exact change against a snapshot (a constant, or `amount × factor × sign`, with an optional `drift` for a regenerating resource); fails closed and consumes the snapshot |
| `AliceNavigate` | AliceLoop | `navigate` | one closed-loop leg along a `route` attachment, localized by HUD coordinates or a minimap on a `world_map`, under step and time caps; a frame without a fix sends no input and is skipped, up to `max_lost` (default 30) in a row; or, with the target `hud_marker`, at a marker on the live screen until an arrive node hits, with no localizer (`pkg/seek`); the reserved kinds (`map_marker`, `map_poi`, `free_6dof`) fail validation |
| `AliceCombat` | AliceLoop | `combat` | one fight under a `timeout_ms` cap, read from the screen several times a second: faces the selected enemy's overhead bar with small mouse moves, walks in while the recipe's `far` node hits, circles it in reach (`strafe_ms`), steps back while a `close` node hits, rolls aside (`evade`) on a `danger` node, a danger zone's colour or a heavy hit, jumps and then gives up a walk that does not arrive, uses the first ready skill of the `spec` in order (a slot's icon brightness, fixed or learned from its presses, the skill's own interval, a gap between presses), drinks below a health share, selects an enemy only while hit or to turn on what hits it, and ends once nothing is selected or hits for `end_after_ms` or an `exit` node hits; keys are released however it ends. With a `fight` block (`mode`, `wait_for_hit_ms`, `timeout_ms`, `roles`) in place of `combat`, the fight runs by the recipe's `combat` block on the engine of `pkg/fight`: phases chosen every tick from the recipe's state, presses confirmed by their effect, a kill counted only with evidence ([combat.md](combat.md)) |
| `AliceResolve` | AliceLoop | `resolve` | hands a blocker `{kind, reason}` to the resolver chain (N6) |

<!-- /sync -->

*Enforced by* `recognitionBlocks` and `actionBlocks` (`validate.go`, listed by `recipe.RecognitionTypes` and `recipe.ActionTypes`), `node.Recognitions`, `node.Actions`; a reading's boxes by `observation` and, for an `Or`, `orBranchBoxes` (`pkg/maaext`). *Proved by* `TestContractNodeTypes` (the tables), `TestValidationRefusesUnsafeOrDanglingData` (a `Command` refused), `TestNavigateReservedKindsReportTheGap`; each AliceLoop type by its `pkg/node` test (`TestScreenUnknownIsARealStateAndAmbiguityFailsClosed`, `TestCompareIsStrictAndUnknownMisses`, `TestDecideCallsTheDeciderOnlyForTwoOrMoreEligible`, `TestHeadingReadsTheArrowApexClockwiseFromUp`, `TestBearingComputesDirectionDistanceAndTurn`, `TestAbsentHitsOnlyWhenTheNodeMisses`, `TestRequireAuthorizesOneTargetOnOneFrame`, `TestRescansAreBounded`, `TestSnapshotVerifyIsExactAndConsumesTheBaseline`, `TestLegRunsReflexesAndEnforcesCaps`, `TestLegSkipsFramesWithoutAFixUpToABound`) and through Maa by `TestMenuChainRunsThroughMaaTasker` (Maa) and `TestSpendingNodesVerifyTheExactChangeThroughMaa` (Maa); an `Or` reading by `TestOrReadingIsItsFirstBranchThatHit` and `TestOrReadingFallsBackThroughMaa` (Maa).

<a id="r6"></a>**R6. Refusals that matter.** Unknown fields (R1) and invalid or duplicate names (R2, R4). An `AliceRequire` guard needs positive current evidence on every satisfying path: an empty or negative-only condition is refused. The recipe's `avoid` labels join every `AliceRequire`'s own; a Maa `Click` or `LongPress` on an OCR node whose `expected` pattern matches an avoided label is refused, and so is one on unconstrained OCR while `avoid` is declared. Whether a frame-space value was measured is **not** the validator's concern: a hand-written recipe is trusted as data, and the measurement rule binds the cook (C5).\
*Enforced by* `Recipe.checkAvoid`, `validateAction` (`validate.go`), `node.RequireParams.Validate`, `cond` input guards. *Proved by* `TestValidationRefusesUnsafeOrDanglingData` (avoided label, any text, negative guard), `TestMenuChainBecomesAMaaPipeline` (avoid merged), `TestRequireRejectsNegativeOnlyGuards`, `TestInputGuardNeedsPositiveCurrentEvidence`, `TestRequireRefusesFalseUnknownAmbiguousAndAvoided`.

An `AliceRequire` macro step may be `{"chord":[18,49],"hold_ms":80}`:
2–4 distinct nonnegative 32-bit controller codes held together, with
modifiers first. Chords cannot also specify a key, wait, until or aim.
`hold_ms` is 0–1000, with an effective minimum/default of 40 ms, and counts
once toward the macro duration. Custom drivers reject unsupported chords
or unknown codes before input; attempted presses are released in reverse order
on failure or cancellation. Existing fresh-frame authorization applies.

<a id="r7"></a>**R7. Attachments** are files inside the directory, each `{id, kind, path, sha256, source}` with a unique id, a clean relative slash path and the file's SHA-256. `Load` refuses a changed file, decodes routes and map frames strictly, needs a route's `frame` to be a `map_frame` and a minimap leg's route to be drawn in its localizer's frame, and a `world_map` of at most 16384 px a side. There is no kind for recorded input.

<!-- sync:recipe-attachments -->

| Kind | Content |
| --- | --- |
| `image` | a template, under `image/` |
| `world_map` | a world map image (PNG or JPEG) a minimap localizer matches on |
| `map_features` | precomputed features of a world map (no consumer) |
| `route` | a `node.Route`: ordered waypoints with moves and arrival nodes, optionally in a `frame` |
| `map_frame` | a `node.MapFrame`: how route coordinates map onto a `world_map` |
| `key_bindings` | the game's key bindings (no consumer) |

<!-- /sync -->

*Enforced by* `validateAttachments`, `recipe.AttachmentKinds`, `Load` (`files.go`). *Proved by* `TestWriteLoadPinsAttachmentsAndThePipeline`, `TestRoutesNameADeclaredMapFrame`, `TestMinimapLegNeedsItsRouteInTheFrame`, `TestWorldMapRefusesAContinent`, `TestValidationRefusesUnsafeOrDanglingData` (recorded input), `TestContractAttachmentKinds`.

<a id="r8"></a>**R8. Entries.** At most 64 `{name, description, timeout, optional, skip_when, repeat}`: `name` is a node, `timeout` a positive Go duration. `skip_when` and `repeat.until` name condition nodes, which must be recognition-only (`DoNothing`, no `next` or `on_error`), not `DirectHit` (always hits) and not `AliceDecide`. `repeat` is `{until, max (1–20), from}`; `from` names an entry at or before this one, and repeat blocks do not overlap. What a run does with them is N5.\
*Enforced by* `validateEntries`, `conditionNode` (`manifest.go`). *Proved by* `TestEntryConditionsAreValidated`, `TestManifestLeavesThePipelineUnchanged`.

<a id="r9"></a>**R9. Digests, pack, install, resolve.** `recipe.Hash` is the SHA-256 used everywhere: attachment digests, a recipe's `recipe_digest` (of its `recipe.json`) in `run.json` and `cook.json`, and the digests of cook attachments. `recipe pack` zips exactly `recipe.Files` (`recipe.json`, the pipeline, `image/`, the attachments) after `Load`; `recipe install` unpacks with `Unpack`'s refusals (absolute, `..`, backslash and drive paths, links, foreign members, over 10000 members or 1 GiB), loads the result and installs it under its name, refusing a second recipe of that name without `--force`. `run`, `derive` and cook attachments resolve a recipe argument the same way: a `.zip` (unpacked to a temporary directory), a directory, or an installed name.\
*Enforced by* `recipe.Pack`, `Unpack`, `Library.Install`, `recipe.Resolve` (`pack.go`, `library.go`, `resolve.go`). *Proved by* `TestExamplesPackInstallListRemove`, `TestUnpackRefusesUnsafeArchives`, `TestRunResolvesTheRecipe`, `TestRecordCarriesTheRecipeDigest`.

## N. Run

<a id="n1"></a>**N1. Two inputs.** `aliceloop run GAME RECIPE`: `GAME` is the executable, or `-` for the path `~/.aliceloop/games.json` remembers for `game.id` (a path given is checked and remembered); `RECIPE` is resolved as in R9. Everything else comes from the manifest. The flags only develop or operate: `--entry NODE[:T]` (replaces the entries and skips the start check), `--adb`, `--stop-on-blocker` (default true), `--provider`, `--timeout`, `--launch-timeout`, `--evidence-root`, `--queue`. The console's Run calls the same `runrecipe.Prepare` and `Prepared.Run`.\
*Enforced by* `parseRun` (`cmd/aliceloop/run.go`), `runrecipe.Prepare`. *Proved by* `TestRunParsesFlagsAnywhere`, `TestRunResolvesTheRecipe`, `TestGamesRemembersThePathPerGame`.

<a id="n2"></a>**N2. Preflight.** Before the game is touched: the recipe loads (R1); the MaaFramework runtime loads; the OCR models and every classifier model the recipe's classify nodes name are installed; the controller fits the recipe and the host (an android recipe needs `--adb` and an executable `adb_path`; a windows recipe needs Windows and the Interception input driver installed and usable, which the dependency manager installs and a Windows restart completes, [windows-input.md](windows-input.md)). A failure starts nothing, shows no permission prompt and remembers no game path, and its message names the fix.\
*Enforced by* `runrecipe.Preflight`, `checkController` (`preflight.go`), `deps.Interception`. *Proved by* `TestRunOnAnEmptyHomeTouchesNothing`, `TestPreflightRequiresTheRecipesClassifierModels`, `TestPreflightPassesWithItsPrerequisites`, `TestAndroidRunNeedsADB`, `TestRunRefusesATargetItCannotDrive`.

<a id="n3"></a>**N3. Find or start, connect.** A visible window whose title contains `window_title` and whose process is `process_name` is the game; without one, `GAME` starts from its own directory, with `runas` when `elevated` is set and AliceLoop is not elevated, and the run waits up to `--launch-timeout` (3 min) for the window and its aspect ratio. On Windows the controller is AliceLoop's Win32 driver: capture by PrintWindow/BitBlt, keyboard and mouse input as Interception driver packets to the window in the foreground, through the elevated helper for an elevated game; an android recipe uses Maa's ADB controller. There is no controller selector. One connection serves the whole run and closes with it, releasing any key or button still down.\
*Enforced by* `runrecipe.PrepareTarget`, `windowController` (`target.go`), `launch.Ensure`, `win32.Driver`, `Session.Close`. *Proved by* `TestEnsureAttachesToARunningGame`, `TestEnsureStartsTheGameAndWaitsForItsWindow`, `TestEnsureStartsPlainlyWhenAlreadyElevatedOrNotNeeded`, `TestEnsureRefusals`, `TestSessionOwnersCloseTheDriver`; the helper's prompt and foreground input on a real game: live only.

<a id="n4"></a>**N4. The start check.** Before any input, fresh frames are classified every 2 s without input until one shows `start_screen` or one of `other_start_screens`. A game the run started may change on its own until its launch deadline, an attached one for 20 s; after that the screen is a `start_screen` blocker (N6), which a model may clear (D4, D5), and once a resolver resolved it the check repeats, at most ten blockers. `--entry` and a recipe without a start screen skip it.\
*Enforced by* `maaext.checkStart` (`sequence.go`), `Session.Probe`, `Session.Block`. *Proved by* `TestRunPlanStopsOnAnotherStartScreen` (Maa), `TestProbeJudgesAFrameWithoutInput` (Maa).

<a id="n5"></a>**N5. Entries in order.** Each entry is one Maa task posted from its node under its own `timeout`. Before it, a `skip_when` node judged on a fresh frame skips it on a hit. A failed entry ends the run unless it is `optional`. After the last entry of a repeat block, its `until` node is judged on a fresh frame; on a miss with fewer than `max` passes, the run goes back to the block's first entry. A condition that cannot be judged ends the run. The run passes when every entry that is not optional passed or was skipped. The whole run is bounded by every entry's timeout times its passes, plus the start budget, plus one hour.\
*Enforced by* `maaext.StepsFromRecipe`, `Runner.RunPlan`, `runSteps`, `Plan.MaxDuration` (`sequence.go`), `Prepared.Run`. *Proved by* `TestPlanStepsFromTheManifest`, `TestRunPlanSkipsRepeatsAndContinues` (Maa).

<a id="n6"></a>**N6. Blockers and the resolver chain.** A blocker is an `AliceResolve` node the pipeline reached (its `kind` and `reason`), an `AliceDecide` whose choice no longer matches (D1), the start check's `start_screen`, or a `stalled` task: a recipe whose state declares progress gets the engine's `Alice.Stalled` candidate at the head of every next list that decides on the state, and it raises the blocker once the state's stall period passed without progress; each time the chain clears a stall the next stall skips the resolvers that cleared it, until the task progresses ([state-design.md §8](state-design.md#8-技能)). The session hands it to the chain: the fallback's resolvers (D4, D5) when the run has a model, then the last resolver. With `--stop-on-blocker` (the default) the last is `Stop`, which fails the blocker; otherwise `Pause` notifies (log, console, a `resolver.notice` event), polls every 2 s, resolves once the screen changed (another known screen, or a luminance-grid distance over 0.08), never presses anything and fails after 30 min. A resolved blocker lets `AliceResolve` succeed (its `next`, or a `[JumpBack]` return); an unresolved one fails it and `on_error` runs. A blocker raised while a recovery runs is nested.\
*Enforced by* `resolver.Chain`, `Stop`, `Pause` (`pkg/resolver`), `maaext.Components.resolve` (`actions.go`), `runrecipe.NewRunner`. *Proved by* `TestChainStopsAtTheFirstResolvedOrFailed`, `TestPauseNotifiesAndResumesWhenTheScreenChanges`, `TestPauseUsesPixelsWithoutACatalogAndTimesOut`, `TestMenuChainRefusesAnAmbiguousTeleport` (Maa).

<a id="n7"></a>**N7. The only model use is the bounded fallback** (D): the decision provider for `AliceDecide` and for a blocker's recoveries, the escalation to the LLM, and computer use once the recoveries did not clear a blocker, all under one per-run cap. Without a key, a cap or a ledger ceiling, the fallback is off, the run makes no model call, and `AliceDecide` with two or more eligible candidates misses.\
*Enforced by* `runrecipe.ModelFallback`, `planFallback`, `NewRunner` (`fallback.go`, `runrecipe.go`). *Proved by* `TestFallbackIsOffWithoutAKeyACapOrAPrice`, `TestFallbackBuildsACappedDeciderAndAModelResolver`, `TestDecideCallsTheDeciderOnlyForTwoOrMoreEligible`.

<a id="n8"></a>**N8. What a run never does.** It invents no node: a model chooses among the recipe's own `AliceDecide` candidates or recoveries, or none, and never writes a node, a coordinate or a key. It sends no input outside the recipe's nodes except the fallback's computer use (D5). It remembers nothing across runs: the recipe is only read, snapshots live in the run's process, and a failed preflight remembers no path; what a run observed reaches the next recipe only through a cook that attaches its evidence (C8). It writes its evidence (E1, E2).\
*Enforced by* `resolver.Model` (choices are recoveries plus `none`), `node.DecideParams.Choose`, `resolver.Computer`, `recipe.Load` (read-only). *Proved by* `TestModelRunsTheChosenRecoveryAndResolvesOnAScreenChange`, `TestDecideCallsTheDeciderOnlyForTwoOrMoreEligible`, `TestRunOnAnEmptyHomeTouchesNothing`; "never writes the recipe": not proved.

<a id="n9"></a>**N9. A capture is not older than the input before it.** On AliceLoop's own controller (`DriverController`: every Windows run, the simulator, a cook's window), a capture after an input that comes back pixel-identical to the last capture before that input is taken again, at most 5 more times, 50 ms apart; then it is served as it is, because the input changed nothing. So a next list, an `AliceRequire`, an `AliceDecide` or a probe does not judge the frame the input was aimed at as if it came after it. A frame that differs passes at once, so `post_delay_ms` remains the tool for an old page that keeps animating. The driver hooks of `AliceRequire`'s `hold_ms`, `move` and `macro` do not count as inputs here, because a watch reacts on every frame. Maa's own ADB controller (an android recipe) has no such rule.\
*Enforced by* `DriverController.Screencap`, `input` (`controller.go`). *Proved by* `TestCaptureAfterAnInputIsNotOlderThanTheInput`, and through the engine by the bench's `latency-2`; against a real game: not shown.

## C. Cook

<a id="c1"></a>**C1. A cook** (`aliceloop cook [RECIPE_DIR]`, the terminal flow, the console's 烹制) is one `harness.Build` writing one recipe directory, which names the recipe. A directory with `recipe.json` is continued; a missing or empty one (or one holding only `cook.json` and `attachments/`) receives a new recipe; any other is refused, and so is deriving into a directory that holds a recipe. A tool never calls a model.\
*Enforced by* `harness.Open`, `CheckRecipeDir`, `RecipeName` (`harness.go`, `derive.go`). *Proved by* `TestCheckRecipeDir`, `TestCookRecipeDirRules`.

<a id="c2"></a>**C2. The loop.** A round is one model request and the tool calls it returned, executed in order. The request is the system prompt (`harness.Guide`, plus `deriveGuide` when deriving and `reviseGuide` when runs are attached), the tools (C3) and the messages: the task (task book, recipe directory, what each attachment became, the reference images with the first request only), one line per call for rounds older than the window, the window (the newest 8–16 rounds in full; the pixels of the two newest image-bearing rounds only) and a status message (round, caps left, window, whether input tools are enabled, the open done criteria, open assumptions, uploaded and attached images, the base and the attached runs, the recipe summary). Before each request the cook ends `verified` when every done criterion holds, `capped` when a cap is reached; a reply without a tool call ends it `stopped`. The session is saved after every reply and every call.\
*Enforced by* `Build.Run`, `round`, `request` (`loop.go`), `Build.status` (`prompt.go`). *Proved by* `TestMenuChainScriptEndsVerified`, `TestReplyWithoutToolCallStops`, `TestObserverAndInspect`.

<a id="c3"></a>**C3. The tools.** Arguments are decoded strictly against each tool's JSON schema; a refusal is an ordinary result the model reads. Gates: *window* needs `find_window` first; *input* is the start-screen gate, the input cap and the avoid-label OCR (C4).

<!-- sync:tools -->

| Group | Tool | Arguments | Gate |
| --- | --- | --- | --- |
| setup | `ask_user` | reason, 1–4 questions | refused when no user is reachable |
| setup | `ask_exe_dir` | question, reask | needs `game.id`; an attached `.exe` or the remembered path answers first |
| setup | `launch_game` | wait_s (0–300) | needs a stored executable |
| setup | `find_window` | title or null, timeout_s (0–300) | connects the cook's controller; a connect stuck in native code is refused, not retried |
| observe | `screenshot` | — | window; classifies the live frame (C4) |
| observe | `show_image` | image, rect | — |
| observe | `ocr` | image, roi, only_rec, expected | a hit on a live frame measures (C5) |
| observe | `template_match` | image, template, roi, threshold, method, green_mask | as `ocr` |
| observe | `color_match` | image, roi, method, lower, upper, count, connected | as `ocr`, bounds included |
| observe | `feature_match` | image, template, roi, count, detector | as `ocr` |
| observe | `crop_template` | image, rect, name | a live frame only; writes `image/<name>.png` |
| observe | `test_node` | image, 1–16 nodes | a hit on a live frame confirms the node, its classification the screen |
| recipe | `recipe_get` | part, node | — |
| recipe | `recipe_patch` | ops, assumptions, verify_assumptions | kept only if it validates, the pipeline generates and the measurement rule holds (C5) |
| recipe | `recipe_check` | — | — |
| live | `run_entry` | entry, timeout_s (1–1800), observe_only, stop_on_blocker | window; `recipe.Load` passes; `observe_only` refused when the entry reaches an input node; otherwise input gates and every input node's gate confirmed (C4) |
| live | `read_evidence` | run, part, node, frame, offset, limit | a `run_entry` run of this cook or an attached run's id (E5) |
| live | `click` | x, y, expect_text | window, input; the point not on an avoid label, `expect_text` under it |
| live | `key` | key | window, input; no avoid label visible |
| live | `scroll` | x, y, notches (±10) | as `key` |
| live | `key_hold` | key, ms (50–5000) | as `key` |
| live | `drag` | x, y, x2, y2, ms (50–5000) | window, input; neither end on an avoid label |
| maps | `map_stitch` | id, roi, from, pans (1–64), ms, settle_ms, min_score | window, input; each pan guarded like `drag`, refused up front when the pans outnumber the inputs left |
| maps | `map_frame_fit` | id, image, units, points (2–64), tolerance | — |
| maps | `minimap_probe` | image, minimap, near | a hit on a live frame measures the minimap's square |
| end | `finish` | summary | ends `verified` only when every done criterion holds |
| end | `report_engine_gap` | need, tried, node_kind | ends `engine_gap` |

<!-- /sync -->

*Enforced by* `registerTools` and `define` (`tools.go`), `Build.dispatch`. *Proved by* `TestContractTools` (the table against the registered tools), `TestMenuChainScriptEndsVerified`, `TestFindWindowRefusesAnAbandonedConnect`, `TestMapStitchRefusesAnUnmeasurablePan`, `TestEngineGapEndsTheBuild`.

<a id="c4"></a>**C4. Gates.** (a) *Start screen:* input tools, `map_stitch` and a `run_entry` that is not `observe_only` are refused until a live frame was classified as `game.start_screen` (by `screenshot`, an after-frame, `test_node` or a run). (b) *Avoid labels:* before each input the harness OCRs a fresh frame and refuses a point (or a drag's end) on a box containing an avoid label (the recipe's `avoid` plus `harness.DefaultAvoid`: real-money and account actions), and a `key`, `scroll` or `key_hold` while one is visible anywhere; recipe nodes are bound by R6, not by the defaults. (c) *Confirmed gates:* a `run_entry` that sends input needs, for every input node the entry reaches, its own recognition (not a `DirectHit`), its target node and its `AliceRequire` readings to have hit on a live frame, and the screens an `AliceScreen` recognition expects to have been classified live, all in their current definitions, so a handler for something that did not appear during the cook (a dialog's dismiss node) keeps `run_entry` refused. (d) *Input cap:* each input counts against `--max-inputs`, a `map_stitch` per pan; at the cap every input is refused, and the cook ends `capped` (`inputs`) when any input tool reached it.\
*Enforced by* `Build.inputAllowed`, `dispatch` (`tools.go`), `guardInput`, `runEntry` (`tools_live.go`), `gates`, `inputNodes`, `confirmScreen` (`verify.go`), `isInput` (`loop.go`). *Proved by* `TestInputToolsWaitForTheStartScreen` (a), `TestClickRefusesAnAvoidedLabel`, `TestDragIsGuardedLikeAClick` (b), `TestMapStitchRefusesAnUnmeasurablePan` (d, a stitch over the cap), `TestInputCapEndsTheCookWhateverToolReachedIt` (d); (c) and the `observe_only` refusal: not proved.

<a id="c5"></a>**C5. The measurement rule**, verbatim from `harness.Guide`:

<!-- guide:measurement -->

```text
The harness never writes a frame-space value you did not measure on a live
frame. Frame-space values: recognition.roi, action target/end rect,
ColorMatch and AliceHeading colour bounds, image templates, client_size,
the square [x-r, y-r, 2r, 2r] around an AliceNavigate minimap's circle, and
a minimap anchor's template and box corner (centre minus offset), measured
when a measured box starts there. A value is measured when it equals the
roi of an ocr/template_match/color_match/feature_match call on a live frame
that hit, or a box such a call returned (also crop_template's rect, and
boxes test_node returned; the minimap square also when minimap_probe hit on
a live frame); colour bounds when a color_match with the same method and
bounds hit; a template when crop_template wrote it; client_size when it
equals a live frame's size. Otherwise recipe_patch refuses the value unless
an entry of its assumptions names the field ("<node>/recognition.roi",
"client_size", ...). Open assumptions keep the build unverified until a
passing run hits the node or verify_assumptions cites live evidence. Live
frames: screenshots, input after-frames, judged frames of runs. Coordinates
are always full-frame pixels, never those of the downscaled copy you see.
```

<!-- /guide -->

The rule checks new or changed values only, so values a derived recipe copied pass unchanged (C8). Control magnitudes (relative moves, notches, hold and wait times, macro timings) are not frame-space values; a run verifies them. Live frames are also `map_stitch`'s frames, the frame before a `run_entry` and an attached run's judged frames once `read_evidence` registers them; uploaded screenshots, attached images and the stitched canvas are not. A live hit closes a node's assumptions on recognition fields, and on action fields only when the node acted in a passing run; `verify_assumptions` needs a run of this cook or a live image as its evidence; a call does not count by itself, since `recipe_get` succeeds too.\
*Enforced by* `recipePatch`, `verifyAssumption` (`tools_recipe.go`), `unmeasured`, `frameValues` (`measure.go`), `recognize`, `addLive` (`tools_observe.go`), `confirmNode` (`verify.go`). *Proved by* `TestContractGuidePassages` (the text), `TestPatchRefusesInvalidAndUnmeasuredData`, `TestVerifyAssumptionsNeedLiveEvidence`, `TestMinimapCircleIsAFrameSpaceValue`, `TestMinimapAnchorIsFrameSpace`, `TestMinimapProbeOnAReferenceImageMeasuresNothing`, `TestUploadIsAStoredImage`, `TestAttachedMapBecomesAWorldMap`.

<a id="c6"></a>**C6. Attachments.** A file given to a cook (`--attach`, a paste or drop in the terminal flow or on 烹制) is typed by what it is; at most one recipe and one executable.

<!-- sync:attachments -->

| Kind | What | What the cook does with it |
| --- | --- | --- |
| `recipe` | a directory with `recipe.json`, a recipe `.zip` or an installed name | the base to derive from (C8) |
| `run` | a run's evidence directory (its `run.json` has `recipe` and `entries`) or a bare run id under `~/.aliceloop/runs` | read where it is into `imported_runs` (E5); evidence to revise from (C8) |
| `text` | `.txt`, `.md`, `.markdown`, `.text`, UTF-8, at most 256 KiB | appended to the task |
| `image` | a PNG, JPEG or GIF | a reference image, not live, sent with the first request; copied to `attachments/` so a map can be registered as a `world_map` |
| `executable` | a `.exe` | answers `ask_exe_dir` |
| `file` | anything else (a route, JSON, YAML, a BetterGI export), at most 64 MiB | copied to `attachments/`, its text shown when small, registered with `put_attachment` when used |

<!-- /sync -->

*Enforced by* `Attacher.Attach`, `checkAttachments`, `harness.AttachKinds`, `placeFiles` (`attach.go`), `importRuns` (`revise.go`). *Proved by* `TestAttachTypesFilesByWhatTheyAre`, `TestAttachTypesRuns`, `TestContractAttachmentKinds`, `TestDeriveWithAttachments`, `TestCookAttachesARun`.

<a id="c7"></a>**C7. Caps and resume.** Every cap is mandatory.

| Cap | Default | Range | Counts |
| --- | --- | --- | --- |
| `--budget-usd` | `budget_usd`, else 5 | (0, 1000] | dollars the session's ledger charged, across resumes |
| `--max-tool-calls` | 200 | 1–5000 | tool calls over the session's life |
| `--max-inputs` | 60 | 0–2000 | inputs over the session's life (C4 d) |
| `--timeout` | 2h | (0, 24h] | wall time of this invocation |
| `--max-output-tokens` | 8192 | 256–131072 | each response, reasoning included |
| `--image-long-side` | 1280 | 256–2048 | the long side of the copies the model sees |

A reached cap ends the cook `capped` with the cap named; the round's remaining calls are recorded as not executed. With a coding agent as the provider the ledger meters nothing and the budget is never reached. `cook RECIPE_DIR --resume [--session ID]` loads the newest (or named) session, also of the former `build`, reconnects the window, rereads the recipe, marks calls that never ran, and continues.\
*Enforced by* `Caps.Validate` (`caps.go`), `capReached`, `endOnError` (`loop.go`), `SessionLedger`, `markUnexecuted` (`harness.go`), `ResumeDir`. *Proved by* `TestCapStopsMidRoundAndResumeFinishes`, `TestSpendGuardRefusesARequestOverBudget`, `TestCookRefusesBadArgumentsAndCaps`, `TestResumeFindsLegacySessions`; the timeout cap: not proved.

<a id="c8"></a>**C8. Derive and revise: nothing carries over.** A derived cook copies the base's own files under the new name and is told what to change; its done criteria are evaluated on its own session, so every screen, node and entry is confirmed again live, while copied values pass `recipe_patch` unmeasured (C5). An attached run confirms nothing and creates no pass; its judged frames are live frames of the game for measuring and testing, and `recipe_match` says whether it ran this very `recipe.json`. When the failure is the game's state rather than the data, the model asks.\
*Enforced by* `derive`, `deriveGuide` (`derive.go`), `importRuns`, `matchRecipe`, `importFrame`, `reviseGuide` (`revise.go`, `tools_live.go`). *Proved by* `TestDeriveWithAttachments`, `TestReviseFromARun`, `TestImportedRunOfAnotherVersion`.

<a id="c9"></a>**C9. End statuses.** A cook is `running` until it ends with one of these, written to `session.json` and to `cook.json` (E4).

<!-- sync:statuses -->

| Status | When |
| --- | --- |
| `verified` | every done criterion holds (checked before every request, and by `finish`) |
| `capped` | a cap was reached; `cap` names it (`budget`, `tool_calls`, `inputs`, `timeout`); `--resume` continues |
| `engine_gap` | the model called `report_engine_gap`; the gap is classed `reserved_kind`, `controller_op` or `missing_node` |
| `stopped` | interrupted, a reply without a tool call, or a fatal error; `--resume` continues |

<!-- /sync -->

*Enforced by* `Build.end`, `endOnError`, `writeRecord` (`loop.go`, `verify.go`). *Proved by* `TestContractStatuses`, `TestMenuChainScriptEndsVerified`, `TestCapStopsMidRoundAndResumeFinishes`, `TestEngineGapEndsTheBuild`, `TestReplyWithoutToolCallStops`.

<a id="c10"></a>**C10. Done criteria**, verbatim from `harness.Guide`:

<!-- guide:done -->

```text
1. recipe_check passes; the manifest has entries, game.start_screen and a
measured client_size.
2. Every manifest entry has a passing run_entry from game.start_screen with
stop_on_blocker (observe_only only if the entry sends no input), against
the current definitions of the nodes it reaches.
3. Every catalog screen was classified on a live frame, and every signature
and every node with frame-space data hit on a live frame, in its current
definition.
4. No assumption is open.
Call finish when you believe they hold. If you reply without a tool call,
the build stops.
```

<!-- /guide -->

"Current definition" is a digest of the node and everything it references; a patch to any of them makes a pass or a confirmation stale. A pass counts only from `game.start_screen` (not `other_start_screens`).\
*Enforced by* `evaluate`, `entryDigest`, `nodeDigest`, `catalogDigest` (`verify.go`), `runEntry` (`counts_for_done`). *Proved by* `TestContractGuidePassages` (the text), `TestMenuChainScriptEndsVerified`, `TestPatchRefusesInvalidAndUnmeasuredData` (an open assumption blocks); a stale pass and an `observe_only` pass of an input entry: not proved.

## D. Decision

<a id="d1"></a>**D1. `AliceDecide`.** Every candidate's own recognition runs on the frame. None eligible: a miss. One: chosen locally, no model, unless the recipe marked it `alternative`, which is then a miss with the reason in its evidence: eligibility only says a label is on the frame, so a candidate that is merely a side door is not taken by elimination when an update rewords the wanted label. An unmarked lone candidate is still taken; the guard is recipe data, and nothing checks a candidate's description against the node's rules without a model. Two or more: the run's decider ranks the eligible candidates by their descriptions and the node's `rules`, with the node and the screen as state and, with `decision_images` on (the default), the frame at most 1024 px wide, and the top choice narrows the node's `next`. Without a decider (the fallback off, or a cook's `run_entry`) the node misses with the reason in its evidence. The narrowed `next` is judged on later frames; when the choice no longer matches there, the node's own `on_error` runs, and a node without one raises an `unknown_screen` blocker naming the choice and the screen it was made on (N6), after which, if a resolver clears it, the node decides again.\
*Enforced by* `node.DecideParams.Choose` (`decide.go`), `maaext.Components.decide`, `narrow`, `decideBlocker` (`recognitions.go`), `runrecipe.ModelFallback`. *Proved by* `TestDecideCallsTheDeciderOnlyForTwoOrMoreEligible`, `TestDecideNeverTakesALoneAlternative`, `TestDecideSendsTheFrameWithItsQuestion`, `TestDecideFramesFollowDecisionImages`, `TestDecideSendsItsFrameThroughMaa` (Maa), `TestDecideBlockerSaysWhatWasDecidedAndDecidesAgain`, `TestMenuChainRunsThroughMaaTasker` (Maa), `TestDecideThatNarrowedToNothingRaisesABlocker` (Maa), `TestDecideKeepsTheRecipesOwnOnError` (Maa).

<a id="d2"></a>**D2. `decision_provider`** picks the run's first decider.

<!-- sync:providers -->

| Provider | Answers with | Priced by the ledger | Needs |
| --- | --- | --- | --- |
| `llm` (default) | one chosen id through a strict `choose` function call | yes | the configured LLM (`model`, `base_url`, a key, or a coding agent) |
| `openai_decisions` | a calibrated distribution (`gpt-6-luna` by default) | yes | `base_url`, a key |
| `jev` | a calibrated distribution (`jev-latest`) | no: only the call cap bounds it | `jev_endpoint` |
| `clef` | a calibrated distribution (`clef`, Workers AI) | no: only the call cap bounds it | `jev_endpoint` |

<!-- /sync -->

*Enforced by* `decider.providers`, `decider.Build` (`provider.go`), `config.Provider`. *Proved by* `TestContractProviders`, `TestProvidersBuildFromOptionsWithDefaults`, `TestSystemOneSendsOneChoiceQuestionInJevFormat`, `TestDecisionsProtocolImagesAndDistribution`, `TestLLMDeciderChoosesThroughOneStrictFunctionCall`.

<a id="d3"></a>**D3. Escalation.** A Jev-like first decider (`jev`, `clef`, `openai_decisions`) is offered one extra choice, `escalate`; the LLM gets the question with the original choices when the first chose it, answered with a top probability below 0.5, or failed. `escalation: none` turns this off; with `llm` as the provider it does not apply.\
*Enforced by* `decider.Escalating` (`escalate.go`), `planFallback`. *Proved by* `TestEscalatingHandsOverOnEscalateLowConfidenceAndFailure`, `TestEscalatingKeepsAConfidentFirstAnswer`.

<a id="d4"></a>**D4. Recoveries on a blocker.** On an `unknown_screen`, `start_screen` or `stalled` blocker (other kinds pass to later resolvers, including computer use for `captcha`) of a recipe with `recoveries`, the decider sees the blocker's frame (at most 1024 px wide), its state and the recoveries plus `none`; the chosen recovery runs as a sub-task, and after 1.5 s the blocker is resolved if the screen changed, else a second round follows. `none`, a probability below 0.5, a decider error (the cap included) or a nested blocker hand it on (NotMine).\
*Enforced by* `resolver.Model` (`model.go`). *Proved by* `TestModelRunsTheChosenRecoveryAndResolvesOnAScreenChange`, `TestModelDeclinesWhatItCannotFix`, `TestModelDeclinesOtherKindsNestedBlockersAndRecipesWithoutRecoveries`, `TestModelAndComputerTakeAStartScreenBlocker`, `TestStartScreenBlockerReachesTheModelsRecovery` (Maa).

<a id="d5"></a>**D5. Computer use.** With `computer_use` on and the LLM usable, an `unknown_screen`, `start_screen`, `stalled` or `captcha` blocker reaches the LLM after recipe recoveries decline. Every step carries the captured frame (full resolution by default, high image detail), state, rules and history. Actions are `click`, `double_click`, `right_click`, `drag` (two in-frame endpoints, 100–5000 ms), `zoom` (a bounded native-resolution crop), `key` (the existing whitelist), `type` (1–200 bytes, no controls), `scroll` (±1–10), `wait`, `done` and `give_up`. Input coordinates map from the current view to the controller. Windows text input supports Latin letters, digits and spaces through Interception and the elevated helper, preserving case according to the target layout and Caps Lock; unsupported text is rejected before typing. The default limit is 32 steps per blocker, still under D6's shared cap. The first `done` obtains a fresh full-screen observation; a second `done` confirms it. Other actions reset verification; a changed challenge alone does not resolve, and an unchanged background classification does not prevent completion. Missing observations decline.\
*Enforced by* `resolver.Computer`, `operator.Action.Validate`, `maaext.sessionActor`, `win32.Driver.InputText`. *Proved by* `TestComputerRetriesCaptchaAndVerifiesFreshCompletion`, `TestComputerDoesNotTreatAChangedChallengeAsSuccess`, `TestComputerZoomMapsDragBackToTheScreen`, `TestComputerDeclinesWhatItCannotFix`, `TestActionValidation`, `TestTextStrokeReleasesModifiersOnFailure`, `TestElevatedControllerDeliversExactCaptchaText`, `TestComputerCaptchaActionsThroughMaa` (Maa).


<a id="d6"></a>**D6. Caps and the `model` block.** One meter per run bounds every call of D1–D5: at most `run_model_calls` calls (default 20) and `run_budget_usd` dollars (default 0.5) charged on the spend ledger since the run started, under the ledger's `budget_usd` ceiling. A refused call costs nothing, is counted and is "no decision". The fallback is off for an unknown provider, a cap of 0, `jev`/`clef` without `jev_endpoint`, or an LLM or priced provider without a key, a ledger ceiling or a price (a coding agent needs only its CLI). `run.json`'s `model` block records it.

<!-- sync:model-record -->

| Key | Meaning |
| --- | --- |
| `provider`, `model` | the first decider and its model |
| `escalation`, `computer_use` | `llm`, `n/a` or `off: why` |
| `budget_usd`, `max_calls` | the run's caps |
| `calls`, `refused` | calls admitted and refused by the cap |
| `escalations` | questions handed to the LLM |
| `charged_usd` | what the ledger charged during the run |
| `off` | why the run had no model |

<!-- /sync -->

*Enforced by* `decider.Cap`, `decider.Capped` (`cap.go`, `capped.go`), `operator.Capped`, `runrecipe.Fallback.Record`. *Proved by* `TestContractRecords` (the table), `TestCappedBoundsCallsAndDollars`, `TestCappedOperatorStopsAtTheCap`, `TestFallbackIsOffWithoutAKeyACapOrAPrice`, `TestFallbackWithACodingAgentNeedsNoKeyOrPrice`.

## E. Evidence

<a id="e1"></a>**E1. A run's directory** is `~/.aliceloop/runs/<recipe>/<run id>/` (`--evidence-root` moves the root), created exclusively; a run id is the UTC start time and 32 random bits (`20261031T101500Z-3f9a1c2e`). It holds `run.json` (E2), `events.jsonl` and `frames/` of the start check, the conditions and run-level blockers, `maa/`, and one `entries/<NN>-<name>-<pass>/` per pass: `run.json` (`{run_id, dir, success, error, failed_node, failed_kind, failed_text}`), `events.jsonl` (AliceLoop's and Maa's events in order), `frames/` (what AliceLoop nodes judged), `maa/` and `task.json` (Maa's node detail).\
*Enforced by* `evidence.Open`, `runrecipe.Prepared.Run`, `EntryRuns`, `maaext.Runner.runStep`. *Proved by* `TestRunDirectoryIsExclusiveAndComplete`, `TestRunPlanSkipsRepeatsAndContinues` (Maa).

<a id="e2"></a>**E2. `run.json`** of a run.

<!-- sync:run-record -->

| Key | Meaning |
| --- | --- |
| `recipe`, `recipe_dir` | the recipe's name and the directory that ran |
| `recipe_digest` | SHA-256 of the `recipe.json` that ran |
| `game` | `{id, executable, window, process, launched, pid, device}` |
| `controller` | `interception` (Windows) or `adb` |
| `started`, `ended` | RFC 3339 times |
| `model` | the fallback's use (D6) |
| `start` | the start check: `{want, screen, accepted, polls, blockers}` |
| `self_calibration` | the camera's calibration before the first entry (`self_calibrate`): `{outcome (confirmed, updated, rejected, skipped), reason, known, yaw_px_per_degree, pitch_px_per_degree, invert_pitch, circles, pitch, linear, seconds, profile}` ([selfcal.md](selfcal.md)) |
| `entries` | every pass: `{index, name, pass, outcome (passed, failed, skipped), optional, skip_when, report, error}` |
| `repeats` | how each repeat block ended: `{from, to, until, passes, until_hit}` |
| `passed`, `error` | the verdict and the error that ended the run |

<!-- /sync -->

*Enforced by* `runrecipe.Record`, `maaext.PlanReport`. *Proved by* `TestContractRecords`, `TestRecordCarriesTheRecipeDigest`.

<a id="e3"></a>**E3. A cook's session** is `~/.aliceloop/cooks/<recipe>/<session id>/`: `session.json` (version `aliceloop.cook/1`; `aliceloop.build/1` is still read), `tools.jsonl` (one event per call), `images/` (full frames and the model's copies), `runs/<recipe>/<run id>/` (each `run_entry`, laid out as an entry pass, its `run.json` `{entry, observe_only, stop_on_blocker, from_screen, report}`) and `spend-<n>.json` (the n-th invocation's ledger).\
*Enforced by* `harness.Open`, `Session.save` (`session.go`), `runEntry`. *Proved by* `TestSessionFileRoundTrips`, `TestCapStopsMidRoundAndResumeFinishes`.

<a id="e4"></a>**E4. `cook.json`** is written next to `recipe.json` when a cook ends.

<!-- sync:cook-record -->

| Key | Meaning |
| --- | --- |
| `version` | `aliceloop.cook/1` |
| `from`, `attachments`, `imported_runs` | the base, the attachments, the attached runs (E5) |
| `status`, `cap`, `engine_gap`, `reason` | how it ended (C9) |
| `session`, `session_dir` | the session (E3) |
| `recipe_digest` | SHA-256 of `recipe.json` at the end |
| `open` | the done criteria still open |
| `passes`, `confirmations`, `assumptions` | each entry's passing run, each confirmation's evidence, the assumptions |
| `counters` | tool calls, inputs, requests, spend, invocations, wall time |
| `started`, `ended` | the session's times |

<!-- /sync -->

*Enforced by* `harness.CookRecord`, `writeRecord` (`verify.go`). *Proved by* `TestContractRecords`, `TestDeriveWithAttachments`, `TestReviseFromARun`.

<a id="e5"></a>**E5. `imported_runs`.** An attached run is read once, where it is: `{id, dir, recipe, recipe_digest, recipe_match (same, other or empty), game, started, ended, passed, error, start, entries, failed}`, each failure with its node, kind, reason, evidence id and last six judged frames. `read_evidence` takes `<run id>` (the record and the start check) and `<run id>/<NN>-<entry>-<pass>` (one pass); nothing else resolves.\
*Enforced by* `harness.ReadRun`, `ImportedRun.evidenceDir`, `importedDir` (`revise.go`). *Proved by* `TestReviseFromARun`, `TestAttachTypesRuns`, `TestImportedRunOfAnotherVersion`.

## S. Standing rules

The owner's standing rules are [design.md §9 D4](design.md#d4-standing-rules); this page carries them out as follows.

<a id="s1"></a>**S1. No improvisation at run time:** [N7](#n7), [N8](#n8), [D1](#d1)–[D6](#d6): a model chooses only among the recipe's own nodes, and operates the screen only under the caps.

<a id="s2"></a>**S2. Spend caps are mandatory for every model use:** [C7](#c7), [D6](#d6).

<a id="s3"></a>**S3. No open-loop replay of recorded input; per-game knowledge is recipe data:** [R5](#r5), [R7](#r7), [N8](#n8).

<a id="s4"></a>**S4. A cook writes no frame-space value a live frame did not measure, unless an open assumption names it, and an open assumption keeps the recipe unverified:** [C5](#c5), [C10](#c10). The validator does not check this ([R6](#r6)): a hand-written recipe is trusted as data.

<a id="s5"></a>**S5. CGO-free, tests without Maa, devices or keys:** every "Proved by" above runs offline except those marked (Maa).

<a id="s6"></a>**S6. The owner confirms paid runs and pushes:** outside the code; no clause enforces it.
