# Compile output

`aliceloop compile` asks the planner model for one JSON reply whose shape is
fixed by a strict JSON schema sent with the request. This page describes that
reply, how the schema is produced, the assumptions the planner returns instead
of stopping, and the attachment manifest. Questions and the macro task tracker
are described in [planner questions](clarifier.md).

## The reply

```json
{"assumptions": [
   {"assumption": "The interact key is F.", "basis": "default", "source": null,
    "reason": "The request names no binding for interacting.",
    "verify": "Press F beside an interactable object and confirm the prompt is consumed."}],
 "result": {"version": "1.0", "name": "craft_resin", "...": "..."}}
```

`result` is the complete recipe, or with `--base` a patch (`choices`,
`remove_choices`, `rois`, `knowledge`). When a clarifier is reachable and
question rounds remain, the schema also has `ask_user`, and exactly one of
`ask_user` and `result` is set. Without a clarifier the schema has no question
branch at all, so the model cannot stop to ask.

Responses sends the schema as
`text: {format: {type: json_schema, name: aliceloop_recipe, schema, strict: true}}`;
Chat Completions as `response_format: {type: json_schema, json_schema: {...}}`.
A patch uses the name `aliceloop_recipe_patch`. AliceLoop checks every reply
against the schema before anything else reads it: invalid JSON, a missing or
unknown field, a wrong type, an enum or range violation is reported as
`planner reply violates the output schema: $.result.choices[0]...` and never
reaches recipe validation. A reply that passes is converted to the recipe's
own JSON and parsed by `pkg/recipe` with its strict decoder, defaults and
validator, unchanged. There is no YAML fallback; the provider must support
`json_schema` structured outputs. Truncated output (Responses `incomplete`,
Chat Completions `finish_reason: length`) fails before parsing.

## Assumptions

Compilation never waits for a person. When an observation, binding, asset or
fact is missing, the planner takes a public fact from web search when
`planner_web_search` is on, and otherwise a conservative default or an
inference from the request and evidence. Each one is listed with:

| Field | Meaning |
| --- | --- |
| `assumption` | the assumed fact or value, specific enough to check |
| `basis` | `web_search`, `default` or `inference` |
| `source` | the source site or URL for `web_search` (required there), otherwise null |
| `reason` | why it was needed and what depends on it |
| `verify` | how the outer loop confirms or refutes it on the device |

The CLI writes them beside the recipe (`daily.alice.yaml` gets
`daily.alice.assumptions.json`, rewritten on every compile and `[]` when there
are none) and prints them; the web console lists them under the compile panel
and returns them from `GET /api/compile`. Library callers get them from
`Planner.CompileTask`. An assumed screen position or cue is not calibration:
the outer loop checks each assumption and recompiles when one is wrong.

## How the schema is made

`pkg/jsonschema` derives the schema from a Go type, so the type stays the
single source:

- every struct field is listed and required, and objects forbid additional
  properties, as strict mode demands;
- a field with `omitempty` or a pointer is nullable, and null means the field
  is omitted and takes its default; `Field.Optional` marks fields without
  `omitempty` whose zero value is defaulted;
- maps become arrays of `{name, value}` entries, since strict schemas cannot
  describe free-form keys; fixed arrays such as `rect` get exact item counts;
- named struct types go under `$defs`, which also covers recursive conditions;
- properties keep declaration order, which models follow when they write, so
  ROIs come before the choices that use them.

`Contract.Decode` validates a reply and returns the type's canonical JSON;
`Contract.Wire` is the inverse, used by fixtures and `planner.StrictReply`.
Descriptions and constraints that the Go type cannot carry live in an
annotation table, `pkg/planner/recipe_schema.go`, keyed by type and field.
Every bound there mirrors a check in `pkg/recipe`, and a test round-trips
every example recipe through the schema to prove it rejects nothing the
validator accepts. To compile to another target type, build a contract for
that type with its own annotations and replace the function that accepts the
canonical result (`recipe.Parse` / `recipe.ApplyPatch` today); the envelope,
assumptions, validator and transport stay as they are.

## What moved out of the guide

The prose guide in `pkg/planner/schema_guide.go` now explains semantics only.
Rules the schema states were moved into it: enums (drivers, platforms, ROI
types, step actions, timing, compare operators, localizer, steering, heading,
selector order/shape/adjacency, color axes, rank order), numeric ranges
(tick interval, cooldown, stop timeout, wait timeout, durations, intervals,
repeats, rotations, max matches, tolerances, hue, saturation, area, connect
radius, rank parts and gap, focus steps, selector counts, escalation limits,
occlusion limits, cone radius, field of view, controls), list sizes (rect,
hue, choose cases, map open/close steps, snapshot and delta checks, UI path and
avoid, plan, question rounds), required fields and the field-level facts that
were spelled out in the YAML example. Measured on the strings sent:

| Guide part | Before (bytes) | After (bytes) |
| --- | ---: | ---: |
| schema semantics | 38,125 | 33,263 |
| playstyle | 1,718 | 1,545 |
| clarifier | 2,328 | 2,057 |
| web search | 1,032 | 926 |
| patch | 1,151 | 704 |
| autonomy (new) | — | 587 |
| **total** | **44,354** | **39,082** |

The schema itself adds 25,811 bytes to a full-recipe request (26,926 with the
question branch; 11,555 and 12,670 for a patch). The spend guard prices it as
input like any other request text.

These rules could not move, because strict schemas cannot relate fields to
each other or count characters, and remain in prose (or in the validator only):

- cross-field requirements and exclusions: `stop_after` needs `reflex` and
  `stop_timeout_ms` and excludes `complete`; stages exclude tasks, waypoints
  and goal; `matches` excludes `empty`; `choose` takes only `cases`;
  `until`/`timeout_ms` only on `wait_until`; `require` and `text_relation`
  only on text taps; rank `min`/`max` order needs `reference_min`/`max`;
  the square, circle-row and right-endpoint selector forms; `max_matches`
  without rotations; roll keys in pairs; `min_area` at most `max_area`;
  `inner` below `radius`; hue endpoints differ;
- references between parts: declared ROI names and their types, stage IDs,
  task IDs, the final stage rules, active ROIs per stage;
- string lengths in characters (1–64 labels, 1–300 goals, 1–128 patterns),
  which strict mode cannot express, are stated in field descriptions;
- the recommendation of 2–12 plan items stays prose; the schema enforces the
  validator's hard cap of 32.

## Attachment manifest

`compile --attach DIR` (or the console's **Attachment folder**) supplies
per-game data the recipe may reference. `DIR/manifest.json`:

```json
{"attachments": [
  {"name": "bench_icon", "kind": "template", "path": "templates/bench.png",
   "description": "Crafting bench map icon.", "coverage": "Teyvat map at default zoom"},
  {"name": "routes", "kind": "route", "path": "routes",
   "description": "Daily route files; daily.json is the commission loop.", "coverage": "Mondstadt and Liyue"}
]}
```

`kind` is one of `template`, `route`, `map`, `screen_catalog`, `roi_set`,
`key_bindings` or `other`. Loading fails on unknown fields, duplicate or
malformed names (1–64 letters, digits, `_`, `-`, `.`), multi-line or empty
descriptions and coverage (at most 300 characters each), and paths that are
absolute, leave `DIR`, or do not exist. The model receives the manifest as a
text message, never file contents, with each entry's `ref`: the path the
recipe should use. The CLI makes refs relative to the output recipe, which is
how `recipe.Load` resolves template paths; the console uses absolute paths.
After compilation, every string in the result that points into the
attachment directory must name a manifest entry, or a file inside a directory
entry, that exists; otherwise the compilation fails (and may be repaired).

## Verification

Offline tests against local HTTP fixtures cover: strict-mode invariants of
every contract variant; the lossless schema round trip of every example
recipe; that both APIs carry the strict schema with declaration order intact;
schema violations rejected before recipe validation and their repair rounds;
truncated and cut-off replies; assumptions, including a web search fact with
its source and malformed assumptions; the question branch closing without a
clarifier and after the last round; manifest validation, references, and that
no attachment content reaches a request; the guard's allowlist for
`text.format` and `response_format`, its refusals and the input pricing of
schema bytes; the CLI sidecar and refs; and the console's `attach` field and
assumptions. No live model was called.
