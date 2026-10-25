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
twelve searches.
Requests use `store: false` and carry only the text of earlier rounds, so a
later round may repeat a search whose result the model did not write down.
Recovery and runtime requests never search. The planner is told to search only
for facts a step, condition, or plan item depends on, to keep asking the user
for account-specific facts (bindings, team, owned characters, their screen),
and to record each searched fact in `knowledge.game_rules` as
`UNVERIFIED (web search, <source site>): …; calibrate on the device`. A searched
value is a starting point, not a calibrated one: check it on the device and
replace the note once it is confirmed.

`compile` prints `Planner usage: requests N, … web searches M` after a
Responses compilation, successful or not; the console appends the same summary
to its compile log line. Searches are billed per call apart from tokens, and
their results also add input tokens; see the official pricing page before
enabling the flag. Search results are untrusted reference data. The text the
API returns may carry inline citations; output that is not clean JSON or YAML
fails validation as before, so the planner is told to keep citations inside
`knowledge.game_rules`.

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
go test -v -run '^TestLiveOpenAIDecisionsAndAstra$' -timeout 4m ./pkg/loop
```

This makes two bounded Decisions requests and one Astra compilation request,
using a synthetic frame; it does not connect to or control a game. It reports
latency and API token counts. Optional `ALICELOOP_LIVE_REPORT_DIR` saves a sanitized
JSON report and the compiled sample recipe. Unset the live opt-in after use.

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
monthly estimates in `discussion.md` as a bill or budget. No automatic monthly
spending limit is implemented by these adapters.
