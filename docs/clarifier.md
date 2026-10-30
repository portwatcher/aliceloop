# Planner questions (ask_user)

When a person can answer, the planner may ask for account-specific facts
before it compiles, the way interactive coding agents request input; when
nobody can answer, it never waits and records what it assumed instead.
`pkg/clarify` holds the question and answer types and three ways to answer
them; `planner.Compile` runs the rounds. The reply format itself is described
in [compile infrastructure](compile.md).

`aliceloop cook` asks through the same types: its `ask_user` tool sends one
round of 1–4 questions, and `ask_exe_dir` one question of kind `path` (an
existing file, the game's executable). In the interactive flow they are
answered in its question view (`internal/cooktui`); otherwise on a terminal
they go to `clarify.Console`, with `--answers FILE` to `clarify.Scripted`, and `--game
PATH` (or an attached `.exe`) answers the path question in advance ([harness.md](harness.md)). No
command calls the planner, and the console is a stub without a clarification
panel (the console's file picker for path questions is phase 3). Until 2026-10-28 the YAML recipe also
carried a `plan` of macro tasks that the tick engine tracked and the console
displayed; that tracker was deleted with the engine (git history up to
fca43f2).

## How a question round works

Every compile request carries a strict JSON schema of the reply. Only when
`CompileOptions.Clarifier` is set and rounds remain does that schema contain
an `ask_user` branch; the model then sets either `ask_user` or `result`:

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

The schema bounds the round (1–4 questions, IDs matching `^[a-z0-9_]{1,64}$`,
at most 6 options each). `clarify.Request.Validate` then checks unique IDs and
lengths (reason up to 500 characters, question 1–1000, header 40, option label
1–200 and unique, option description 500); a round that fails is an error, not
a repair opportunity. The planner numbers the round, hands it to the
clarifier, and appends the model's request and the answers to the same
conversation before asking again, as a tool call and its result would be. Free
text is always accepted, so options are suggestions. An empty answer is a
skip; the model is told a skipped question was declined and must not be asked
again. At most three rounds run per compilation (`clarify.MaxRounds`, or
`CompileOptions.MaxRounds`); the model is told the budget up front and how
many rounds remain with each set of answers. The request after the last round
offers no `ask_user` branch, so the model must return a result.

The guide asks for one fact per question (a duration, a threshold, a key, a
name, a choice between interpretations) and tells the model to spread a broad
topic such as a combat rotation over several questions rather than one
compound question. While rounds remain and the answers leave gaps the user
could fill from memory, the model is to ask again. Work outside the
conversation (screenshots, templates or calibration on the device, engine
capabilities the schema lacks) and items the user declined are never
questions: the model assumes them and lists each one in `assumptions`.

Questions are only for account-specific facts: key bindings, the team and
rotation the user plays, characters and items they own, cues their own screen
shows, thresholds they choose, and which interpretation they intend. Public
game facts that are the same for every player (skill hold or charge durations,
UI labels, recommended artifact sets, crafting costs) are never asked, since
the user would have to look them up. With web search on (Responses only) the
planner searches for them and records each one in `assumptions` with basis
`web_search`, its source site, and how to calibrate it on the device. Without
search, a public fact the result depends on is assumed and recorded the same
way with basis `default` or `inference`. Changing balances and required
quantities are read on the screen at run time, never asked. Setup, bounds and
costs are in [OpenAI configuration](openai.md#web-search-during-compilation).

Without a clarifier the reply schema has no question branch and the model
proceeds on recorded assumptions.

## pkg/clarify

`Clarifier` has one method, `Ask(ctx, Request) ([]Answer, error)`, which
blocks until the user answers, declines, or the context ends. A `Request` is a
round number, an optional reason and its `Question`s (`id`, `header`,
`question`, `options`, `multi_select`, `kind`: empty for text, `path` for an
existing file, which the terminal re-prompts for until the file exists); an `Answer` is `id`, `selected`
option labels, free `text`, and `skipped`.

`clarify.Normalize` returns exactly one answer per question, in question
order: unknown IDs are dropped, missing or empty answers become skips, a
single-select question keeps one selection, and selections that match no
option are kept as free text. `clarify.FormatAnswers` renders the normalized
answers as the user message the planner sends next.

Three implementations exist:

- `clarify.Console` asks on a terminal (`clarify.IsTerminal` tells whether a
  stream is one). A number picks an option, several numbers separated by
  commas answer a multi-select question, other text is a free answer, and an
  empty line skips. An invalid number re-prompts; closed input is an error,
  and cancellation ends the wait.
- `clarify.Scripted` answers from a prepared map; a question without an entry
  is skipped. `clarify.ParseAnswers` reads such a map from JSON, either an
  object keyed by question ID or an array of `{"id", "selected", "text",
  "skipped"}` objects:

  ```json
  {"sprint": "Shift", "team": ["Sandrone", "Bennett"], "route": {"skipped": true}}
  ```

  A value is a string (free text), a list of option labels, or an answer
  object.
- `clarify.Broker` hands a round to an asynchronous client such as a web page.
  `OnRequest` publishes the round, `Pending` returns it, and `Submit(round,
  answers)` delivers answers; answers for a stale round, a second submission,
  or a submission with nothing pending are rejected, and only one round can
  be pending at a time.

## Verification

Tests cover request validation and normalization, answer parsing in both
shapes, scripted answers, the terminal prompt's number, text, skip,
re-prompt, closed-input and cancellation paths, the path question (a missing
file re-prompts, quotes are stripped, an unknown kind is refused), and the broker's round
matching and cancellation. The planner's tests cover the compile loop against
a local fake model: guide injection, conversation retention, the round cap
closing the question branch, invalid question rounds and clarifier failures,
no question branch without a clarifier, and question and repair budgets
staying independent. No live model was called;
model question quality and search quality are not measured by these tests.
