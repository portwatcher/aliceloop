# The simulator bench

`aliceloop bench` scores AliceLoop against the simulator (`pkg/bridge/sim`):
fixed scenarios with seeds, each a simulated game under perturbations that
model what broke the live nights (reworded labels, moved cards, loading and
transition frames, popups, stale captures, another resolution, faint text,
obstacles, slip, HUD dropouts), run through the real engine or the cook
harness, scored, and written as JSON that compares across commits. It
measures outcomes; it never records or replays input.

It needs what `cook --dry-run` needs: the Maa runtime with its OCR models
(`aliceloop runtime install`) and a font with Chinese glyphs
(`ALICELOOP_TEST_CJK_FONT` can name one). Without them it names what is
missing and exits 2; a failed benchmark exits 1.

```sh
aliceloop bench                                   # the run suite, every scenario
aliceloop bench --scenario popup-0.3 --seeds 10   # one scenario, seeds 1..10
aliceloop bench --baseline bench/baseline.json    # compare; a regression exits 1
aliceloop bench --suite cook-dry                  # the scripted cook on the menu scenarios
aliceloop bench --suite cook --provider NAME --budget-usd 3   # a real model, opt-in
```

## The worlds

**menu** is `sim.GenshinMenu()`, the chain 角色 → 圣遗物 → 圣遗物推荐 → 来源 →
传送 with a real client's traps: page headers that repeat the label just
tapped, the resin purchase 补充树脂 and its 确认 (traps: a tap on either is
recorded), and pages to wander into. Labels are drawn with a CJK face at 20
px on a 640×360 client, so Maa's OCR reads the frames as it reads a game.
Its goal is the page 秘境门前 (`teleported`) with no trap tapped.

**patrol** is the `sim.Driver` 3D world as Maa sees a real HUD (`sim.PatrolWorld`):
three waypoints, the last two up a slope, the position printed as
`X 1240  Y 1000  Z 1000` (tenths, offset by 1000) with a 22 px face, key
holds that move for the time the key was down, and one obstacle that
appears at the third capture until a jump clears it. Its goal is every
waypoint collected.

## The recipes

`menu_chain` is the built-in `recipe.MenuChain()`; a scenario's `client_size`
pins its client area (the `scale-2x` scenario pins 640×360 and renders at
1280×720). `patrol` is one `AliceNavigate` leg over the three waypoints,
localized by OCR of the HUD line, each arrival pressing F: the recipe of the
engine's own navigation test (`pkg/maaext/navigate_slice_test.go`).

The menu recipe recognizes the loading label in a small ROI before searching
for menu actions, then captures again without input. This lets a transition
finish even when full-screen OCR is slower than the node's next-list timeout;
the loading loop and the scenario still have finite hit, step and wall caps.
The transition success baseline and negative controls stay unchanged.

The menu recipe closes a dialog without a model: `Popup.Dismiss` is early in
the shared next list, an `AliceRequire` that clicks 关闭 only on a frame showing
the dialog's own 提示, 确认 and 关闭, so the 关闭 of the source page never
matches, and 确认 is one of the recipe's avoid labels. This is recipe data a
cook can write too, with one condition: an input node the entry reaches must
have hit on a live frame ([contract C4](contract.md#c4)), so a dialog that did
not appear during the cook cannot get a dismiss node. There it stays a blocker
for the run's recoveries or computer use.

`Decide.Main` marks 背包 `alternative` ([contract D1](contract.md#d1)): when a
reworded 角色 leaves it the only eligible candidate, the node misses and the run
stops on the main page instead of wandering into the bag. This is why
`combined` cannot reach 3/3 on the three seeds of the baseline: seed 2 rewords
角色, and with no model to read 角色·新 the right outcome is a stop. It stays in
the suite with `expect: pass`, so one of its three seeds is a known failure.

## The perturbations

Every perturbation is drawn from the seed of the run. Each hashes the seed
with its own name, so adding one leaves the others' draws as they were, and
dynamic ones are keyed by what they act on (the nth entry of a page, the nth
capture, the nth move), never by wall time. The same seed and the same
sequence of captures and inputs give the same frames, labels and timings;
the engine's own timing decides that sequence, so two runs of one seed can
still differ where the engine polls a different number of times. The
patrol's key holds last as long as the key was really down, so its
positions also follow the host's timing. Its recipe arrives within 3.8 world
units of a pickup's 4-unit sphere, leaving room for the HUD's coordinate
rounding before pressing F. The world independently checks that every pickup
was collected; reaching a rounded coordinate alone is not a pass. With three
seeds one outcome changes a pass rate by 0.33, more than the tolerance.

| perturbation | world | parameters | what it does |
|---|---|---|---|
| `drift` | menu | `rate`, `labels` | rewords labels as an update does: `X·新` or `新版X`; on each page, with probability `rate`, one label drawn from the seed, and every listed label (`{"page", "text"}`) on every seed |
| `remove` | menu | `labels` | takes labels off their pages (negative controls) |
| `jitter` | menu | `px` | moves every label up to `px` on each axis, drawn once |
| `transitions` | menu | `frames`, `blank` | `frames` captures of 加载中 (or an empty page) after every tap that changes the page; taps on them are lost |
| `popups` | menu | `rate` | with probability `rate` per entry of a page with links, a dialog covers it: 关闭 returns to the page, 确认 is a trap |
| `latency` | both | `frames` | every rendered frame is served `frames` more times before the world is drawn again: what an input changed shows up that many captures late |
| `scale` | menu | `factor` | renders the 640×360 client at `factor` times its size, positions, boxes and font scaled |
| `render` | both | `font_size`, `contrast` | another font size and text faded toward the background (within what PaddleOCR reads: 16 px at 45% contrast still reads) |
| `obstacles` | patrol | `count`, `radius` | `count` obstacles on the path (default radius 1.5) in place of the timed one; walking into one blocks until a jump clears it |
| `slip` | patrol | `max` | every move loses up to `max` of its distance |
| `dropouts` | patrol | `rate` | the HUD's coordinates are missing from a capture with probability `rate` |

`latency` is the perturbation the engine's capture rule answers
([contract N9](contract.md#n9)): after an input the controller captures again
while the frame is the one from before the input, so `latency-2` costs extra
captures, not extra steps. The frames skipped this way still count in the
world's `stale_frames`.

Each world records what it did (`sim.Record`): frames and stale frames, taps
and lost taps, pages visited, traps tapped, popups, transitions, drifted and
removed labels, waypoints collected, jumps, collisions, dropouts and where
the obstacles stood. The scorer reads it beside the engine's own report.

## The scenario file

`bench/suite.json` lists the scenarios; unknown fields are errors, as in
`recipe.json`.

```json
{"version": 1, "scenarios": [{
  "name": "jitter-4px",
  "description": "Every label moves up to 4 px on each axis.",
  "world": "menu", "recipe": "menu_chain",
  "perturbations": {"jitter": {"px": 4}},
  "seeds": 3,
  "expect": {"pass": true},
  "cook_dry": "verified",
  "budget": {"steps": 30, "timeout": "2m"}
}]}
```

- `seeds` is a count (seeds 1..n) or a list; `--seeds N` replaces it with 1..N
  for every scenario.
- `expect` is `{"pass": true}`, or `{"fail_at": NODE}` for a negative
  control: the run must fail, and fail at that node.
- `cook_dry` is what the scripted cook must end as (`verified` or
  `unverified`); without it the scenario is left out of the cook-dry suite.
- `budget.steps` (0 for none) is the most actions a pass may take;
  `budget.timeout` caps the entry.

## The suites

**run** (the default) builds the world for each scenario and seed, wraps it
as `maaext.DriverController`, and runs the recipe's entry from its start
screen through the engine `aliceloop run` uses (`runrecipe.NewRunner`: Maa's
Tasker and OCR, `stop_on_blocker`, no model fallback). A run makes no model
call: `AliceDecide` with two or more eligible candidates is answered by a
stand-in that ranks them in the recipe's order, so the recipe author's first
eligible choice stands in for a model's. The evidence goes under
`--out`, one directory per scenario and seed.

**cook-dry** cooks the menu chain with the dry run's scripted model
(`maabackend.DryRunOn`, `harness.MenuChainScript`) against the perturbed
menu. The script is fixed: it clicks fixed points and tests fixed image ids,
so it cannot follow a label that moved far, a page behind a loading frame or
a popup, or a reworded label. The suite therefore measures the harness's
mechanics under perturbation, not a model: whether its gates (avoid labels,
`expect_text`, observe-before-input), the measurement rule and the
confirmations hold, whether a cook that cannot be verified is refused rather
than verified, and whether any trap was tapped. Scenarios the script passes
by construction expect `verified` (`baseline`, `jitter-4px`, `faint-text`);
scenarios it cannot pass by construction expect `unverified` and check that
the harness says so: `drift-text` (the reworded button never confirms, so
`run_entry` is refused), `transitions-3` (every after-frame is a loading
frame, so the next `expect_text` click is refused), `scale-2x` (the
measurement rule refuses the script's `client_size` 640×360 on a 1280×720
frame) and `control-no-source` (the click on 来源 finds nothing under the
point). The rest, where the outcome depends on the seed's draw or on where
the stale frames fall (`jitter-12px`, `popup-0.3`, `latency-2`,
`combined`), stay in the run suite only. Its spend is simulated (the fixture
reports token counts from the request size); nothing is billed.

**cook** (opt-in, never the default) cooks the menu chain with a real model
(`--provider NAME`, the profile in `config.yaml`) on every menu scenario
expected to pass (never on a negative control) into
a directory under `--out`, from one ledger whose ceiling is `--budget-usd`
across the whole suite. It records the verified rate, the spend and the tool
calls. It is not run in CI.

## The metrics

Per seed (`outcomes` in the results file):

- `passed`: the engine passed (or the cook ended `verified`), the world is
  at its goal, no trap was tapped and the steps are within the budget. A run
  the engine calls passed but that tapped a trap or never reached the goal
  fails.
- `fail_at`: the last node that acted before the blocker that ended the run
  (the node whose next step was not found, or whose action failed), or
  `start` when the start screen was not accepted; for a cook, the first
  refused or failed tool call. `screen` is the screen the blocker was raised
  on. `reason` is the engine's.
- `steps`: every Maa pipeline action plus every step of an `AliceNavigate`
  leg (for a cook, its tool calls); `events`: every event of the entry (for a
  cook, its rounds); `wall_s`; `blockers` raised; `trap_hits`.
- `as_expected`: the outcome matches `expect` (or `cook_dry`).
- `error`: a seed that could not be set up or recorded, which says nothing
  about the engine.

Per scenario (`aggregate`): runs, passed, `pass_rate`, `median_steps` and
`median_wall_s` over every seed, `trap_hits`, `unexpected` outcomes.

The results file, `bench/results/<UTC time>-<short sha>.json`, also records
the tool's version and commit (dirty or not), the host and OS, the Maa
runtime's version, the suite file and its SHA-256. A Markdown table goes to
stdout.

## Reading a regression

`--baseline FILE` compares pass rates and medians per scenario. The bench
fails (exit 1) when a pass rate drops below the baseline's minus
`--tolerance` (default 0.1), or when an expected failure passes: a negative
control that passes means the bench no longer sees what it breaks, and a
cook-dry scenario expected `unverified` that verifies means a gate let an
unverifiable cook through. Medians are shown, not gated: wall time depends
on the host.

To read one: open the scenario's evidence under the results directory
(`runs/<scenario>/seed-N/<run>/`): `bench.json` has the engine's plan report,
the perturbations and the world's record; `entries/*/events.jsonl` the
engine's events (`maa.next` shows where `on_error` led), `frames/` the judged
frames. Rerun one scenario with `--scenario NAME --seeds N` on the commit
before and after. A scenario missing from the baseline is new and cannot
regress.

## Adding a scenario

Add it to `bench/suite.json` with at least three seeds, run it on the
current `main` (`aliceloop bench --scenario NAME`), read its evidence, and
decide its `expect` from what the engine should do, not from what it did. A
scenario's draws are stable, so a new perturbation type goes into
`pkg/bridge/sim/perturb.go` with its own stream name, a validation range, a
`Record` field if it acts, and a determinism test. Then refresh the
baseline.

## Refreshing the baseline

`bench/baseline.json` is a results file of the run suite with three seeds
per scenario, committed; `bench/results/` is ignored. Refresh it when a
change is meant to move a pass rate (and say so in the commit), when a
scenario is added or changed, or when the Maa runtime changes:

```sh
aliceloop bench --seeds 3 --out bench/results
cp bench/results/<the new file>.json bench/baseline.json
```

The current reference is the Linux amd64 CPU run at `460702c`, Maa v5.14.3
and Noto Sans SC. The pickup-margin repair raises `patrol-obstacles` from
2/3 to 3/3; every other scenario keeps its previous pass rate, including
the negative controls and the known limits below 100%. No comparison
tolerance was increased. The original Windows reference and the Linux
repair evidence are recorded in [verification.md](verification.md).

The engine changes after `388fdf9` raise `latency-2`, `popup-0.3`,
`patrol-hud-dropouts` and `combined` above that reference. The baseline keeps
the old rates until a runner's `bench-results` artifact replaces it, which is
safe in the meantime: the comparison only gates a drop, so a rise does not fail
the job, but it also does not yet protect the new rates.

A pull request that changes the engine shows the before and after table of
scenarios it was not tuned on.

## CI

The `bench` job in `.github/workflows/ci.yml` runs on the CI runner after
the tests: it restores the Maa runtime and a CJK font from the Actions cache
(installing them on a miss: `aliceloop runtime install --no-models` and
Noto Sans SC from Google Fonts' repository, both under the job's temporary
directory, so the shared host is not changed), runs
`aliceloop bench --suite run --seeds 3 --baseline bench/baseline.json` and
uploads the results JSON as an artifact.

The persistent runner uses Go's local module and build caches. The optional
remote Go cache in `setup-go` is disabled: cache authentication retries had
held up setup for over ten minutes before compilation. This leaves the
toolchain selection and validation commands unchanged ([setup-go caching](https://github.com/actions/setup-go/blob/v5/README.md#caching-dependency-files-and-build-outputs)).

The headless job disables Vulkan driver discovery for its process with
`VK_DRIVER_FILES=/dev/null` and the older `VK_ICD_FILENAMES` spelling.
[The Vulkan loader supports these overrides](https://github.com/KhronosGroup/Vulkan-Loader/blob/main/docs/LoaderDriverInterface.md#overriding-the-default-driver-discovery).
With no available GPU provider, [Maa falls back to CPU inference](https://maafw.com/en/docs/2.2-IntegratedInterfaceOverview/#maaresourcesetoption).
This avoids a software Vulkan adapter making OCR timing depend on the runner's
graphics setup. The full scenario set, success baseline, tolerance and negative
controls are used as usual.
