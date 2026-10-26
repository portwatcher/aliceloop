# Compile a team and playstyle from natural language

AliceLoop's engine executes generic observations, conditions and inputs. The
sample ZZZ daily recipe supplies one baseline combat strategy; it is not a
universal strategy for every character or team. `gold_flash` and `red_flash`
are color presets, without a built-in parry/dodge meaning in the engine.

Describe the desired playstyle in a text file, then compile it through your
configured OpenAI-compatible planner endpoint:

```powershell
.\aliceloop.exe compile -i my-playstyle.txt --base examples/zzz_daily.alice.yaml -o my-daily.alice.yaml
.\aliceloop.exe run my-daily.alice.yaml --ui
```

An optional `--image current-game.png` supplies a reference screenshot. The
planner needs `ALICELOOP_BASE_URL` (and a key if the service requires one), plus
a suitable model. Review and calibrate the generated recipe before unattended
use; schema validation establishes executability, not strategy correctness.

## What to describe

Include the team, each character's job, the actual key bindings, and:

- A visible cue identifying the active character; a planned switch alone does
  not prove that the switch succeeded.
- The rotation order, resource/charge requirements, exact holds versus taps,
  and when switching is allowed.
- Each character's response to each attack signal. One can dodge a yellow
  flash while another uses an assist. A general rule must not override the
  character-specific branches.
- A detectable follow-up cue and the maximum wait for it, or an explicitly
  calibrated timing sequence when no detectable cue exists. Do not invent a
  universal counter-ready text label; actual games may need supplied templates
  or other calibrated observations.
- What to do when identity, resources, or a follow-up cue cannot be confirmed.

For example, once the observations and bindings have been supplied, instructions
can express:

> 保留已有日常流程。甲角色平时长按普攻1200毫秒，再长按E900毫秒，关闭随机时间扰动。
> 甲遇黄光用闪避反击，乙遇黄光用支援；红光优先，两人都闪避。
> 闪避后最多等500毫秒，实际看到已提供的反击可用信号才点普攻；没看到就放弃本次反击。
> 未知当前角色时等待，不根据预定换人动作猜角色。

These are illustrative durations and roles, not a verified ZZZ team rotation.
If required observations, bindings, or timing-sensitive cues are missing, the
planner does not stop: it uses a conservative default or inference and returns
each such value as an assumption with how to verify it on the device, which the
CLI writes beside the recipe. On a terminal or in the web console the planner
can instead ask for those items first; see [planner questions](clarifier.md). No live action is taken by `compile`.

## Adapting a calibrated routine

`--base` sends the validated recipe as context and asks the model for an action
and observation patch. The merger retains target details, navigation, ordered
tasks, stages, and their completion conditions. Omitted choices and ROIs are
retained. A patch can contain:

```yaml
choices: []         # Full definitions of only the changed/new choices
remove_choices: []  # Explicit existing IDs to remove
rois: {}           # Full definitions of only changed/new observations
knowledge: {game_rules: "Updated context, if needed"}
```

An existing choice ID replaces that choice and inherits its stage when omitted.
Edited/new choices have priority in their listed order, followed by unchanged
choices in their original order. Remove or narrow conflicting universal combat
rules when introducing character-specific responses. The final merged recipe
is validated, including referenced observations and task/stage relationships.
The base object is never mutated. To change target or workflow structure,
compile a complete new recipe without `--base`.

## Timing and confirmed follow-ups

`mouse_hold` and `key_hold` preserve long presses. `timing: exact` disables the
default random duration/interval jitter, so a configured charge threshold is
not randomly shortened. It does not guarantee precise game-frame timing;
interrupt checks and host/capture latency remain.

A follow-up can use `wait_until` between the defensive input and attack:

```yaml
steps:
  - {action: key_tap, key: RMB}
  - action: wait_until
    until: {roi: supplied_counter_cue, not_empty: true}
    timeout_ms: 500
  - {action: mouse_click, key: LMB}
```

The observation must be declared and calibrated. The runner polls fresh frames;
it does not substitute a successful input attempt for a successful dodge. A
timeout or late cue skips the remaining steps and releases held input, then the
dynamic loop observes again. A confirmed cue permits the immediate next step
without an extra interrupt-check capture. Capture/OCR itself may overrun a short
window. In offline mode, an absent synthetic cue times out immediately.

## Verification boundaries

Tests cover two actors choosing different responses to the same yellow signal,
both actors dodging red, exact LMB/E holds, unknown identity, absent/late counter
cues, interruption, release, and retaining a calibrated daily workflow while
patching combat. The compiler transport test uses a local mock model response;
it does not measure real model understanding. No live planner endpoint was
configured during this validation. These capabilities do not establish a
measured real-game dodge-counter success rate. The baseline daily recipe's
fixed counter timing remains a strategy to replace/calibrate for the actual
team.
