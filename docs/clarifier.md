# Planner questions and the macro task tracker

`aliceloop compile` turns a task description into a recipe. When a person can
answer, the planner may first ask for account-specific facts it cannot infer,
the way interactive coding agents request input; when nobody can answer, it
never waits and instead records what it assumed. The compiled recipe carries a
`plan`: the macro tasks whose status the engine tracks during a run. Both the
CLI and the web console present the questions, the assumptions and the
tracker. The reply format itself is described in [compile output](compile.md).

## How a question round works

The compilation schema supports bounded observed macro alternatives through `choose.cases` and same-frame page authorization through text-step `require`. The planner should encode complete known page predicates, never infer a confirmation target from a button label alone. If multiple next pages have been observed, a bounded `wait_until` can accept either complete page before `choose` selects the one present. Missing or ambiguous evidence stops; there is no guessed default branch. These steps remain part of their original stage/task/terminal reflex and do not create a new plan milestone or successful outcome.

Every compile request carries a strict JSON schema of the reply. Only when a
clarifier is available (a terminal, `--answers`, or the web console) and
rounds remain does that schema contain an `ask_user` branch; the model then
sets either `ask_user` or `result`:

```json
{"ask_user": {"reason": "The sprint binding is missing.",
  "questions": [
    {"id": "sprint", "header": "Sprint", "question": "Which key sprints?",
     "options": [{"label": "Shift", "description": null}, {"label": "RMB", "description": "right mouse button"}],
     "multi_select": null},
    {"id": "team", "header": null, "question": "Who is in the team, in slot order?", "options": null, "multi_select": true}
  ]},
 "assumptions": [],
 "result": null}
```

The schema bounds the round (1–4 questions, at most 6 options each);
AliceLoop also checks unique IDs and lengths, presents it, and appends the model's request and the user's answers to
the same conversation before asking the model again, as a tool call and its
result would be. Free text is always accepted, so options are suggestions. An
empty answer is a skip; the model is told a skipped question was declined and
must not ask it again. At most three rounds run per compilation
(`clarify.MaxRounds`); the model is told the budget up front and how many
rounds remain with each set of answers. The request after the last round
offers no `ask_user` branch, so the model must return a result.

Optional `compile --validation-repair-rounds N` (0–3, default 0) allows a separate
bounded repair exchange after a completed reply violates the output schema or
its recipe/patch fails validation. It sends the actual invalid response and the
schema or validator error in the same conversation, retaining all answers and
original requirements. Repair attempts do not consume question rounds, and
questions do not reset the repair limit. Every extra request uses the same usage
accounting and persistent spend guard. A question that passes the schema but
fails validation (duplicate IDs, overlong text), a transport failure, timeout,
incomplete or truncated response or cancellation is not a validation-repair
opportunity.

The guide asks for one fact per question (a duration, a threshold, a key, a
name) and tells the model to spread a broad topic such as a combat rotation over
several questions rather than one compound question. While rounds remain and
the answers leave gaps the user could fill from memory, the model is to ask
again. Work outside the conversation (screenshots, templates or calibration on
the device, engine capabilities the schema lacks) and items the user declined
are never questions: the model assumes them and lists each one in
`assumptions`.

Questions are only for account-specific facts: key bindings, the team and
rotation the user plays, characters and items they own, cues their own screen
shows, thresholds they choose, and which interpretation they intend. Public game
facts that are the same for every player (skill hold or charge durations, UI
labels, recommended artifact sets, crafting costs) are never asked, since the
user would have to look them up. With `planner_web_search: true` (Responses
only, off by default) the planner searches for them, at most three searches per
request, and records each one in `assumptions` with basis `web_search`, its
source site, and how to calibrate it on the device. Without search, a public
fact a step depends on is assumed and recorded the same way with basis
`default` or `inference`. Setup, bounds, and costs are in
[OpenAI Decisions and Astra](openai.md#web-search-during-compilation).

Changing balances and required quantities are runtime observations. When
calibrated `ocr_number` ROIs are available, the planner can use
`compare: {left_roi: available, right_roi: required, op: gte}` in a condition
instead of asking the user for a transient amount or writing a sample value
into a guard. Both readings must be complete signed decimal numbers; missing
or ambiguous readings do not satisfy the comparison. Missing calibration is an
assumption to verify on the device, never presented as calibrated. This comparison does not add arithmetic or remembered
before/after values; see [numeric conditions](design.md#52-tactical-decider-pkgdecider).

Without a reachable user (no terminal, or `--no-interactive` without
`--answers`), the reply schema has no question branch and the model proceeds on
recorded assumptions. With an answers file, a question it does not answer is a
skip, and the model assumes the value instead.

## CLI

```powershell
.\aliceloop.exe compile -i task.txt -o task.alice.yaml
```

On a terminal the questions appear inline. Type a number to pick an option,
several numbers separated by commas for a multi-select question, free text for
anything else, or press Enter to skip. Ctrl+C cancels the compilation.

For automation, prepare the answers once:

```json
{"sprint": "Shift", "team": ["Sandrone", "Bennett"], "route": {"skipped": true}}
```

```powershell
.\aliceloop.exe compile -i task.txt -o task.alice.yaml --answers answers.json
```

A value may be a string (free text), a list of option labels, or an answer
object; an array of `{"id", "selected", "text", "skipped"}` objects is also
accepted. `--no-interactive` never prompts, which keeps CI from blocking; the
planner then proceeds on recorded assumptions. After a successful compilation
the CLI writes the assumptions beside the recipe (`task.alice.yaml` gets
`task.alice.assumptions.json`, rewritten on every compile, `[]` when there are
none), prints each with its basis and how to verify it, and prints the macro
tasks; `run` prints the same list when the run ends and logs
`plan n/m complete; now: …` lines as progress moves. A Responses compilation
also prints `Planner usage:` with requests, tokens, and web searches, whether it
succeeded or not.

## Web console

The console's **Compile from text** panel takes the task description. **Adapt
the loaded recipe** sends the recipe in the editor as the base, which is the
`--base` patch workflow. **Attachment folder** is the `--attach` equivalent: a
directory on the console host whose `manifest.json` lists per-game data; the
model sees the manifest only. Assumptions appear under the panel after a
compile. When the planner asks, the **Clarification** panel
shows the round with radio buttons, checkboxes, and a free-text field per
question; **Submit answers** continues, **Skip all** declines the round. The
compiled recipe lands in the recipe editor for review and **Load recipe**. The
**Task tracker** panel lists the macro tasks after a load or compile and
updates during a run.

Endpoints, all loopback and same-origin like the rest of the console:

| Call | Behavior |
| --- | --- |
| `POST /api/compile` `{"prompt", "use_base", "attach"}` | Start a compilation; 400 without a configured planner or with an invalid attachment manifest, 409 while one runs |
| `GET /api/compile` | `running`, the pending `question`, and the finished `recipe`, `name`, `plan`, `assumptions`, or `error` |
| `POST /api/answer` `{"round", "answers"}` | Deliver answers; a stale round is rejected with 409 |
| `POST /api/compile/cancel` | Cancel the running compilation |

The event stream carries `question` events (`clarify` holds the round),
`compiled` events, and `plan` events; `/api/status` and `/api/recipe` include
the current plan so a reloaded page shows it.

## The `plan` section

```yaml
plan:
  - id: resin
    title: 合成浓缩树脂
    detail: Craft while resin, cores, and the five-item cap allow.
    stages: [bench, craft]
    evidence: Material counts before and after the craft.
  - id: farm
    title: 刷圣遗物
    stages: [domain]
```

Items reference stage IDs in a `stages` recipe or choice IDs in an ordered
`tasks` recipe, in execution order, up to 32 items. Validation rejects unknown
references and duplicate IDs. When the planner omits `plan`, the engine
derives one item per stage, one per distinct ordered task (titled by the
choice description), or a single item for waypoint and goal recipes. Base
adaptation patches retain the base plan.

An item is `completed` when every referenced stage or task has finished (or
the run completed), `in_progress` while any reference is current or only some
have finished, and `pending` otherwise. The engine publishes the tracker when
the run starts, whenever a stage is verified or an ordered task finishes, and
when the run ends; the final list is part of the run result.

A bounded stage group can return from its final stage with
`repeat: {from: work, while: {roi: remaining, min: 1}, max_iterations: 5}`.
The upper limit includes the first pass. Its condition uses the same fresh
observation that verified the final stage; missing or invalid observations
stop instead of choosing the exit. Counters survive checkpoint resume, and
the tracker keeps group steps open until the group exits. The planner records
a missing limit or observation asset as an assumption, never a transient
inventory count. Repetition does not infer eligibility for the first pass.

## Verification

Tests cover request validation and normalization, the terminal prompt's
number, text, skip, re-prompt, closed-input, and cancellation paths, the web
broker's round matching, the compile loop (guide injection, conversation
retention, the round cap closing the question branch, invalid question
payloads, no question branch without a clarifier, assumptions),
plan validation and status derivation, engine plan events across stages, and
the console's compile, question, answer, cancel, and status endpoints against
a local fake model. A Responses fixture compiles with a question round and web
search on, checking that both requests carry the bounded tool, that the guide
states the account-specific and unverified-fact rules, that the searched fact
returns as a `web_search` assumption with its source, and that searches are
counted. No live model was called; model question quality and search quality
are not measured by these tests.
