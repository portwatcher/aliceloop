# OpenAI Decisions and Astra

AliceLoop's Jev-like layer selects from supplied recipe macros at runtime.
OpenAI Decisions now implements that role directly. Astra is the separate slow
planner for natural-language compilation and exception recovery. This matches
the dual-system intention in `discussion.md`; the historical discussion is not
evidence that online decision making was active in earlier game runs.

## Configure

Put the API key alone in a private file outside the checkout, for example
`~/.aliceloop/openai_api_key`. Restrict access with the host's file permissions.
Never put the key into a recipe or commit it. In `~/.aliceloop/config.yaml`:

```yaml
base_url: https://api.openai.com/v1
api_key_file: ~/.aliceloop/openai_api_key
model: gpt-6-astra
llm_api: responses
reasoning_effort: low
timeout_seconds: 120
decision_provider: openai_decisions
decision_model: gpt-6-luna
decision_images: true
decision_timeout_ms: 10000
budget_usd: 18
spend_ledger: ~/.aliceloop/spend.json
```

Existing Maa runtime/device settings can remain in this file. `api_key` or
`ALICELOOP_API_KEY` takes precedence over the key file. `doctor` reports selected
models and credential presence, without printing credentials or making API calls.
The new fields are opt-in; no config retains the offline-compatible defaults.

`model` is deliberately independent from `decision_model`. The official
[Decisions guide](https://developers.openai.com/api/docs/guides/decisions) currently
supports `gpt-6-luna`; [Astra](https://developers.openai.com/api/docs/models/gpt-6-astra)
uses Responses here, without temperature or logprobs. A custom `jev_endpoint`
keeps its previous `{state, context, choices}` protocol and is used only when
`decision_provider` is empty. Do not point it at `/v1/decisions`.

## Structured compile output

Every compile request carries a strict JSON schema of the reply, generated from
the Go output type: Responses sends it as
`text: {format: {type: json_schema, name, schema, strict: true}}`, Chat
Completions as `response_format: {type: json_schema, json_schema: {...}}`.
Runtime recovery requests carry their own schema the same way. AliceLoop checks
every reply against the schema before recipe validation reads it, so a provider
that ignores the format still cannot pass malformed output through. There is
no YAML fallback: a provider must accept `json_schema` structured outputs.
[Compile output](compile.md) describes the reply and the attachment manifest.

## Bounded validation repair

`compile --validation-repair-rounds N` (`N` from 0 to 3, default 0) enables local
validation feedback after a completed model response violates the output schema
or fails recipe parsing or patch application. The next request contains the unchanged original conversation,
the exact invalid assistant response and the exact validator diagnostic. It asks
for a complete corrected recipe or patch while retaining all original guards and
requirements. It never edits the model output locally or relaxes the validator.
Only Responses `completed` or Chat Completions `finish_reason: stop` responses
qualify; legacy chat responses without a finish reason keep their original
single-pass behavior and do not trigger repair.

All requests retain the same context, model, output cap, search setting and
usage callback. Repair rounds consume their own bounded count independently of
clarifier rounds, with no reset after a question. Each repair reserves against
its expanded input and actual output cap before sending; failures without usage
retain their reservation as usual. Transport errors, timeout, incomplete output,
cancellation, budget refusal and invalid questions stop immediately.
Failed compilation does not overwrite an existing output recipe. Runtime decisions
and recovery are unchanged; this opt-in is not a transport retry policy.

## Web search during compilation

`planner_web_search: true` lets `compile` look up public game facts itself
(skill hold or charge durations, UI labels and menu names, recommended artifact
sets, crafting costs) instead of asking the user. It is off by default and
requires `llm_api: responses`; config loading rejects it with Chat Completions,
which never searches.

```yaml
llm_api: responses
planner_web_search: true
```

Each compile request then carries the Responses hosted
[web search tool](https://developers.openai.com/api/docs/guides/tools-web-search)
(`tools: [{type: web_search}]`) with `max_tool_calls: 3`; the API ignores
further search attempts in that response. A compilation makes one request per
question round plus the final one, so with three rounds it can run at most
twelve searches by default. Opt-in `compile --validation-repair-rounds N`
adds at most N requests under the same search cap (up to twenty-one searches
with three question rounds and three repair rounds); every request still passes
the persistent spend guard.
Requests use `store: false` and carry only the text of earlier rounds, so a
later round may repeat a search whose result the model did not write down.
Recovery and runtime requests never search. The planner is told to search only
for facts a step, condition, or plan item depends on, to keep asking the user
for account-specific facts (bindings, team, owned characters, their screen),
and to record each searched fact in the reply's `assumptions` with basis
`web_search`, its source site and how to calibrate it on the device. A searched
value is a starting point, not a calibrated one: the outer loop checks it on
the device and recompiles when it is wrong.

`compile` prints `Planner usage: requests N, … web searches M` after a
Responses compilation, successful or not; the console appends the same summary
to its compile log line. Searches are billed per call apart from tokens, and
their results also add input tokens; see the official pricing page before
enabling the flag. Search results are untrusted reference data. The text the
API returns may carry inline citations; output that is not clean JSON fails
the schema check, so the planner is told to keep citations inside
`assumptions`.

## What runs locally and what goes online

- Reflex guards and observed completion take priority locally. A single eligible
  macro and ordered task steps do not need a model call.
- With Decisions selected, all matching ordinary guarded macros can compete.
  If none match, unguarded macros compete. Failed guards are excluded before the
  request, using complete ROI readings rather than truncated tactical text.
- Each request contains task rules, compact observation and macro descriptions.
  `decision_images: true` also sends the current full screenshot at low detail;
  its default is false. Choose according to latency and input-token needs.
- The answer contains probabilities over known IDs. The app runs existing macro
  arguments. It rejects malformed answers, logs request failures, and falls back
  to guard order or the existing heuristic. A changed guard after a cloud response
  discards that decision before actuation.
- The request blocks the tactical loop until a response or timeout; reflex
  polling does not continue in the background during that wait. Cloud ranking
  must not be relied upon for millisecond parries or dodge counters. Character
  policies should compile into local reflex/hold/confirmed-follow-up recipes.

This improves selection across described situations without adding another
hardcoded ID rule for every variant. It does not create missing actions,
observations, navigation, or skills. Unknown screens need recognition and a
configured recovery trigger; switching the provider alone cannot make an
arbitrary game routine generalize. Calibrated ZZZ menus often have just one
eligible action, so enabling Decisions does not mean every tick makes an API
call. Earlier daily-game acceptance and later online-model checks are separate.

## Verification and costs

### Persistent API budget

Set a positive `budget_usd` in configuration or pass `--budget-usd` to `compile`,
`run`, and `serve`. `ALICELOOP_BUDGET_USD` overrides configuration; command flags
override both. For a job that must stop paid work at $18:

```sh
aliceloop compile -i task.txt -o task.alice.yaml --no-interactive --budget-usd 18
aliceloop run task.alice.yaml --no-recovery --max-ticks 100 --budget-usd 18
aliceloop serve --keep-connected --budget-usd 18
```

All three commands share `~/.aliceloop/spend.json` by default. `spend_ledger`,
`ALICELOOP_SPEND_LEDGER`, or `--spend-ledger PATH` select its location; `~/` is
expanded. Keep the same ledger throughout a bounded job. The cap is the total
charged plus outstanding reservations in that ledger, not an allowance for each
process or run. Opening it with a smaller cap tightens the cap; opening it with
a larger one does not raise it. There is no automatic reset. Deleting or changing
the ledger discards that job's accounting and must not be used to continue a
bounded job.

Before every model request, including compilation, Decisions, fallback vision
OCR, recovery, and hosted web search, the transport durably reserves a
conservative upper bound. Concurrent processes coordinate through the ledger.
Requests that cannot fit are refused before any network request is sent.
Timeouts, cancellation, HTTP failures, missing usage, or interrupted processes
retain the reservation; verified usage can settle it downward. The command
prints the cumulative ledger summary on exit, including failed runs.

Non-2xx HTTP errors retain the status and may include fixed, allowlisted machine
`error.code` / `error.type` values, such as `rate_limit_exceeded` or
`insufficient_quota`. The transport reads at most 16 KiB plus an overflow check;
oversized or malformed bodies contribute no fields. Messages, arbitrary codes,
raw bodies, URLs and credentials are never copied into these HTTP diagnostics.
A single decimal `Retry-After` from 0 through 86400 seconds is reported as
`retry_after_seconds`; dates, duplicates and other values are omitted. This is
diagnostic information only: there is no automatic retry, and HTTP errors keep
their full reservation even when an error body contains usage fields.

Budget mode fails closed on unreadable or malformed ledgers and unsupported
models or request formats, including custom providers whose prices are unknown.
Output formats are bounded too: only `text.format` on Responses and
`response_format` on Chat Completions, each plain text or a strict
`json_schema` with a name, a schema object and no other options. The schema
travels in the request body, so the input bound prices it like any other input
text.
The current price table supports `gpt-6-astra` and `gpt-6-luna`; Decisions
requires `gpt-6-luna`. Budget mode allows the official HTTPS API origin and
loopback services; unpriced external gateways are refused. Images reserve a
full context window, and hosted search reserves its possible additional context
turns as well as search fees. Either may exceed a small budget before sending.
Prices are conservative estimates maintained in `pkg/spend`, not a provider
invoice; cached input gets no discount. A request may be refused while some
budget remains because its full reservation must fit. `--no-recovery` prevents
planner recovery calls while leaving tactical Decisions enabled. Keep
`decision_images: false` when images are unnecessary.

For backward compatibility, an omitted budget (or configuration value zero)
leaves the guard disabled; explicitly passing `--budget-usd 0`, a negative
value, or a nonfinite number is an error. Set the cap on every process, or in
shared configuration, when the job has a hard spending limit. Ordinary offline
tests and selftest do not need a budget or credentials.

Ordinary `go test ./...` uses HTTP fixtures and skips paid checks. The fixtures
verify both protocols, image conversion, invalid/refused/incomplete outputs,
timeouts, cancellation, fallback order, selection of a second valid guarded
macro, rejection of an ineligible macro, and stale-guard rejection. For web
search they verify that the tool and `max_tool_calls` are sent only when enabled
on a Responses compile (not recovery, not Chat Completions), that
`web_search_call` items are counted and skipped when the text is read, and that
refusals, missing text, and invalid or citation-polluted output still fail. The
live check below turns web search off even when the config enables it; no live
search has been run.

For an explicitly authorized live check against your own configured account:

```powershell
$env:ALICELOOP_LIVE_OPENAI = '1'
$env:ALICELOOP_BUDGET_USD = '18'
go test -v -run '^TestLiveOpenAIDecisionsAndAstra$' -timeout 4m ./pkg/loop
```

This makes two bounded Decisions requests and one Astra compilation request,
using a synthetic frame; it does not connect to or control a game. It reports
latency and API token counts. Optional `ALICELOOP_LIVE_REPORT_DIR` saves a sanitized
JSON report and the compiled sample recipe. Unset the live opt-in after use.
The live check requires a positive configured budget and uses the same
persistent ledger as the CLI.

An authorized check on 2026-10-25 chose the intended stamina coffee and recommended
shelf from two differently worded observations, and compiled exact 1200 ms LMB
and 900 ms E holds while preserving the base recipe. Warm Decisions calls took
about 0.21–0.78 seconds; a separate first connection took about 3.3 seconds. Astra
compilation took about 2.2 seconds. These are smoke checks, not a generalization
benchmark or native combat validation.

As checked on that date, the official [Decisions guide](https://developers.openai.com/api/docs/guides/decisions)
lists $0.10 per million uncached input tokens and no output-token charge.
[Astra's model page](https://developers.openai.com/api/docs/models/gpt-6-astra)
lists $10 input and $50 output per million tokens, with separate cache pricing.
Cache writes, images, reasoning output, retries, and regional/long-context tiers
can affect costs. Read reported usage rather than treating the speculative
monthly estimates in `discussion.md` as a bill or budget. The persistent budget
above is opt-in and does not implement a monthly reset or account-wide billing
limit outside AliceLoop.
