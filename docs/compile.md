# Compile infrastructure

`pkg/planner` sends one task description to the planner model and returns a
validated result of a caller-chosen Go type, together with the assumptions the
model made instead of stopping. The package is target-independent: a
`planner.Target[T]` says what a request compiles to, and
`planner.Compile[T]` runs the request envelope, question rounds, validation
repair, hosted web search and attachment manifest around it. Question rounds
are described in [planner questions](clarifier.md); endpoints, the spend guard
and pricing in [OpenAI configuration](openai.md).

No command calls the planner today. Until 2026-10-28 its only target was the
YAML recipe of the deleted tick engine (`aliceloop compile`, with its schema
guide, base-recipe patches, recovery and the console's compile panel); that
code is in git history up to fca43f2. The `aliceloop cook` harness
(pkg/harness, decision D3; `build` until 2026-10-30) does not call it either: a cook is a tool-use
conversation whose steps depend on tool results, which one structured reply
cannot see ([harness.md](harness.md#8-pkgagent-and-pkgplanner)). The harness
reuses the pieces underneath (strict schemas from `pkg/jsonschema`,
`pkg/clarify`, the transport and the spend guard). `Compile` stays as the
tested one-shot path for a structured result.

## The API

```go
c, err := planner.Compile(ctx, p, planner.Target[T]{
	Name:         "aliceloop_example", // names the structured output format
	Instructions: "...",               // opens the system prompt
	Annotations:  annotations,         // enums, bounds, descriptions for T's schema
	Validate:     func(*T) error {...}, // local validation; nil accepts what the schema accepts
}, prompt, planner.CompileOptions{
	Image:                  png,       // optional reference screenshot
	Clarifier:              clarifier, // nil: the model cannot ask
	MaxRounds:              0,         // question rounds; 0 means clarify.MaxRounds (3)
	MaxOutputTokens:        0,         // per response; 0 means 8192, at most 131072
	ValidationRepairRounds: 0,         // 0..3, default off
	Attachments:            attachments, // optional manifest, see below
})
// c.Result is *T; c.Assumptions lists what the model assumed.
```

`planner.Planner` carries the endpoint: `BaseURL`, `APIKey`, `Model`, `API`
(`responses`, or anything else for Chat Completions), `ReasoningEffort`,
`WebSearch`, an optional `*http.Client` and an `OnUsage` callback that
receives every response's token and search counts (`transport.UsageTotal`
sums them per job). Compile refuses an empty prompt, a target without a name,
and out-of-range output or repair limits before sending anything.

The system prompt is `Target.Instructions` followed by fixed guides that
describe the envelope, not the result: the question rules when a clarifier is
present, the web search rules when search is on, and the autonomy rule that
compilation never waits for a person.

## The reply

```json
{"assumptions": [
   {"assumption": "The interact key is F.", "basis": "default", "source": null,
    "reason": "The request names no binding for interacting.",
    "verify": "Press F beside an interactable object and confirm the prompt is consumed."}],
 "result": {"...": "the target's own JSON"}}
```

`result` is the target type. When a clarifier is reachable and question
rounds remain, the schema also has `ask_user`, and exactly one of `ask_user`
and `result` is set. Without a clarifier the schema has no question branch at
all, so the model cannot stop to ask.

Responses sends the schema as
`text: {format: {type: json_schema, name: <Target.Name>, schema, strict: true}}`;
Chat Completions as `response_format: {type: json_schema, json_schema: {...}}`.
Every reply is checked against the schema before anything else reads it:
invalid JSON, a missing or unknown field, a wrong type, an enum or range
violation is reported as `planner reply violates the output schema: ...` and
never reaches the target's validation. A reply that passes is converted to
the target type's own JSON, decoded strictly (unknown fields rejected) and
passed to `Target.Validate`; a failure there is
`planner produced an invalid result: ...`. There is no free-text fallback; the
provider must support `json_schema` structured outputs. Truncated output
(Responses status other than `completed`, Chat Completions
`finish_reason: length`) and refusals fail before parsing.

## Assumptions

Compilation never waits for a person. When an observation, binding, asset or
fact is missing, the model takes a public fact from web search when search is
on, and otherwise a conservative default or an inference from the request and
evidence. Each one is returned with:

| Field | Meaning |
| --- | --- |
| `assumption` | the assumed fact or value, specific enough to check |
| `basis` | `web_search`, `default` or `inference` |
| `source` | the source site or URL for `web_search` (required there), otherwise null |
| `reason` | why it was needed and what depends on it |
| `verify` | how the outer loop confirms or refutes it on the device |

An empty `assumption`, `reason` or `verify`, or a `web_search` assumption
without a source, is a schema violation. The caller decides where assumptions
go; an assumed screen position or cue is not calibration, and the outer loop
is meant to check each one on the device and recompile when it is wrong.

## Validation repair

`ValidationRepairRounds` (0–3, default 0) permits a bounded repair exchange
after a completed reply violates the output schema, fails `Target.Validate`,
or references an attachment the manifest does not cover. The next request
keeps the whole conversation and appends the exact invalid reply and the
exact error, with an instruction to preserve every requirement and guard and
return one complete corrected result. The planner never edits model output
itself. Only Responses `completed` or Chat Completions `finish_reason: stop`
replies qualify (a legacy chat reply without a finish reason gets one pass).
Transport errors, timeouts, cancellation, truncation, a spend-guard refusal,
and a question round that passes the schema but fails `clarify` validation
stop immediately. Repairs have their own budget, independent of question
rounds, which never resets; every repair request passes the spend guard like
any other.

## How the schema is made

`pkg/jsonschema` derives the schema from a Go type, so the type stays the
single source:

- every struct field is listed and required, and objects forbid additional
  properties, as strict mode demands;
- a field with `omitempty` or a pointer is nullable, and null means the field
  is omitted and takes its default; `Field.Optional` marks fields without
  `omitempty` whose zero value is defaulted, `Field.Required` the reverse;
- maps become arrays of `{key, value}` entries (`Field.Key` renames the key),
  since strict schemas cannot describe free-form keys; fixed-size arrays get
  exact item counts;
- named struct types go under `$defs`, which also covers recursive types;
- properties keep declaration order, which models follow when they write.

Descriptions and constraints the Go type cannot carry are
`jsonschema.Annotations`, keyed `Type.field`. A target's annotations are
merged with the envelope's own (assumption fields, question bounds), and each
target's two variants (with and without `ask_user`) are generated once and
cached by target name. `Contract.Decode` validates a reply and returns the
type's canonical JSON; `Contract.Wire` is the inverse.
`planner.StrictReply` and `planner.StrictQuestions` render a result or a
question round as the strict reply a given request asks for, so offline
fixtures and replay tools can stand in for the model.

## Web search

With `Planner.WebSearch` on and `API` `responses`, every compile request
carries the hosted `web_search` tool with `max_tool_calls: 3`
(`planner.MaxWebSearchCalls`), including question and repair rounds. Chat
Completions never searches. The guide tells the model to search only for
public game facts the result depends on, never for account-specific facts,
and to record every searched fact as a `web_search` assumption with its
source. Costs and the request count bound are in
[OpenAI configuration](openai.md#web-search-during-compilation).

## Attachment manifest

`planner.LoadAttachments(DIR)` reads per-game data a result may reference
from `DIR/manifest.json`:

```json
{"attachments": [
  {"name": "bench_icon", "kind": "template", "path": "templates/bench.png",
   "description": "Crafting bench map icon.", "coverage": "Teyvat map at default zoom"},
  {"name": "routes", "kind": "route", "path": "routes",
   "description": "Daily route files; daily.json is the commission loop.", "coverage": "Mondstadt and Liyue"}
]}
```

`kind` is one of `template`, `route`, `map`, `screen_catalog`, `roi_set`,
`key_bindings` or `other`. Loading fails on unknown fields, a manifest over
1 MiB, more than 256 entries, duplicate or malformed names (1–64 letters,
digits, `_`, `-`, `.`), multi-line or empty descriptions and coverage (at most
300 characters each), and paths that are absolute, leave `DIR`, or do not
exist. The model receives the manifest as a separate text message, never file
contents, with each entry's ref: `Attachments.Ref` plus the entry's path.
`Ref` defaults to `DIR`; a caller that saves the result elsewhere sets it to
the directory's path relative to that location. After decoding, every string
in the result that starts with the ref prefix must name a manifest entry, or a
file inside a directory entry, that exists; otherwise the compilation fails
(and may be repaired).

## Verification

Offline tests in `pkg/planner` and `pkg/jsonschema` compile to a small test
target against local HTTP fixtures. They cover: strict-mode invariants of both
contract variants and schema generation, `$defs` and round trips; that both
APIs carry the strict schema; schema violations rejected before the target's
validation, and their repair rounds; truncated and refused replies; the output
token limit across rounds and invalid limits that send nothing; assumptions,
including a web search fact with its source and malformed assumptions; the
question branch closing without a clarifier and after the last round;
validation repair limits, context retention, budget interplay with the spend
guard and cancellation; web search sent only on Responses when enabled; and
manifest validation, references, and that no attachment content reaches a
request. No live model was called.
