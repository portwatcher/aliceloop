# Model endpoint, spend guard and Decisions

AliceLoop talks to an OpenAI-compatible endpoint (OpenAI's own API, another
provider or gateway with the same wire format, or a local server) in two roles that the code
keeps separate: the planner (`pkg/planner`, see
[compile infrastructure](compile.md)), and the deciders (`pkg/decider`) that
rank two or more eligible candidates. Every request goes through
`pkg/transport`, which can enforce a persistent spending ceiling
(`pkg/spend`). The dual-system idea comes from [discussion.md](discussion.md);
that historical discussion is not evidence about measured behavior.

`aliceloop cook` (named `build` until 2026-10-30) calls the model: the recipe cook harness
([harness.md](harness.md), decision D3) is a tool-use loop over this
endpoint (`base_url`, `model`, `llm_api`, `reasoning_effort`, the key, and
`pricing` for a model without a built-in price), every request guarded by a
spend ledger, under mandatory dollar, tool-call, input and time caps. `run` builds one decider from the same
configuration for its bounded fallback (design §8.6, since 2026-10-30):
`AliceDecide`'s ranking of two or more eligible candidates and the
model-backed resolver that offers the recipe's `recoveries` on a blocker,
both inside a `decider.Capped` bounded by `run_budget_usd` and
`run_model_calls` per run; a node with one eligible candidate is chosen
locally, and without a key or with a cap of 0 a run makes no model calls.
No command calls the planner, and `doctor` only reports the configuration below. Until 2026-10-28
the YAML tick engine also used these models for runtime tactical decisions,
recovery and vision OCR fallback; that code is in git history up to fca43f2.

## Configure

This page is the API way, a provider profile of `kind: api` (the default;
`llm_provider: api` in the flat keys). The other way is a local coding
agent's subscription, `kind: claude_code` or `codex`, which needs no
endpoint, key or price and is described in [coding-agents.md](coding-agents.md);
the other settings below (the reasoning effort, the budget, the run caps,
the decision providers other than `openai_decisions`) apply to both.

Several profiles can be kept side by side in `config.yaml`'s `providers`
list, each with its own endpoint, model, price and key file; `active` names
the one `cook`, run's fallback and `doctor` use, and `--provider NAME` on
`cook` or `run` picks another for one invocation (`ALICELOOP_PROVIDER` sits
between the two). The profile in use is copied over the flat settings
before the environment is applied (`pkg/config/profiles.go`), so the spend
guard prices its model at its own `base_url`'s origin exactly as before, and
`ALICELOOP_MODEL` and the other variables override whichever profile is in
use. Without a list, the flat keys are the one profile `default`.

There are three ways to set the endpoint, with one precedence order: a
command flag where one exists (today only `cook --budget-usd`, over
`budget_usd`), then the `ALICELOOP_*` environment, then
`~/.aliceloop/config.yaml`, then the default. `config.LoadPath` and
`config.Parse` return each setting's source with the configuration
(`config.Sources`: `env`, `file` or `default`; `flag` for a command that marks
one; a profile's fields count as `file`), and `config.EnvVar` names a
setting's variable. The console's 设置 (Settings) page reads the file through
`GET /api/settings`, edits the profiles through `/api/settings/profiles`
(add, edit, duplicate, delete) and `/api/settings/active`, and the settings
beside them through `PUT /api/settings` (the README's console section).
`aliceloop doctor` prints the profile in use and one line per other profile
(its model, `base_url` and whether its key file is there), then the
effective model, `base_url`, API and effort with their sources, whether a
key is set and from where, and the guard's price for the model.

Put the API key alone in a private file outside the checkout. A profile
reads `~/.aliceloop/keys/<name>` by default, which the Settings page writes
with mode 0600 in a 0700 directory when a key is typed there, or the file
its `api_key_file` names, for example `~/.aliceloop/openai_api_key`,
restricted with the host's file permissions. Never put the key into a recipe
or commit it; a profile with an `api_key` of its own is refused. In
`~/.aliceloop/config.yaml`:

```yaml
providers:
  - name: openai
    kind: api            # or claude_code / codex (coding-agents.md)
    base_url: https://api.openai.com/v1
    model: gpt-6-astra
    llm_api: responses
    reasoning_effort: low
    # key: ~/.aliceloop/keys/openai, or api_key_file: ~/.aliceloop/openai_api_key
  - name: gateway
    base_url: https://gateway.example/v1
    model: local-model
    pricing:             # only for a model without a built-in price
      input_usd_per_m: 0.5 # USD per million input tokens
      output_usd_per_m: 2  # USD per million output tokens
active: openai
planner_web_search: false
timeout_seconds: 120
decision_provider: openai_decisions
decision_model: gpt-6-luna
decision_images: false
decision_timeout_ms: 10000
budget_usd: 18
spend_ledger: ~/.aliceloop/spend.json
```

Maa runtime and device settings can share this file. Each string field also
has an `ALICELOOP_` environment variable (`ALICELOOP_PROVIDER`, `ALICELOOP_API_KEY`,
`ALICELOOP_BASE_URL`, `ALICELOOP_MODEL`, `ALICELOOP_LLM_API`, ...), as do
`ALICELOOP_BUDGET_USD`, `ALICELOOP_DECISION_TIMEOUT_MS` and the prices,
`ALICELOOP_PRICE_INPUT_USD_PER_M` and `ALICELOOP_PRICE_OUTPUT_USD_PER_M`; the
environment overrides the file and the profile in use. Between `api_key` and `api_key_file`, the one
from the higher source supplies the key, and `api_key` on a tie (so
`ALICELOOP_API_KEY_FILE` beats an `api_key` in the file); `~/` is expanded in
the key file and ledger paths. Without a file the defaults are
`https://api.openai.com/v1`, `gpt-4o-mini` over Chat Completions (which has no
built-in price, so a cook needs `pricing` or another model),
`decision_model: gpt-6-luna`, a 5000 ms decision timeout, a 30 s request
timeout and the ledger `~/.aliceloop/spend.json`, with no budget.

Loading rejects: an `llm_api` other than `responses` or `chat_completions`
(empty means Chat Completions); `planner_web_search` without
`llm_api: responses`; a `decision_provider` other than `openai_decisions` or
empty; `openai_decisions` with a `decision_model` other than `gpt-6-luna`;
`decision_timeout_ms` outside 100–60000; an unknown `reasoning_effort`;
`gpt-6-astra` without Responses or with effort `none` or `minimal` (Astra's own
API contract; no other model name is checked); in a `providers` list, a
profile without a valid name, two of one name, an unknown key or an
`api_key` in a profile, a model key at the top of the file beside the list,
and an `active` (or `--provider`, `ALICELOOP_PROVIDER`) that names no
profile; any profile breaking the rules here, in use or not; only one of the two `pricing`
values, or a price that is negative, nonfinite or above 10000 USD per million
tokens; `timeout_seconds` outside 1–600; a negative or nonfinite budget; and
base or Jev URLs that are not http(s). A model the guard cannot price still
loads; `doctor` reports it as `REFUSED`, `cook` refuses it before the first
request, and a run's fallback is off (`doctor`'s `Run fallback` line says
why). `doctor` prints the LLM settings
with their sources, whether a key is set, the guard's price, whether web search
is on, the budget, whether a Jev endpoint and key are set, and the Decisions
settings; it never prints credentials or calls the API.

`model` is independent of `decision_model`. The official
[Decisions guide](https://developers.openai.com/api/docs/guides/decisions)
supports `gpt-6-luna`; [Astra](https://developers.openai.com/api/docs/models/gpt-6-astra)
is used through Responses, without temperature or logprobs.

## Responses and Chat Completions

The planner sends Responses requests (`llm_api: responses`) as `input`
messages, converting text parts to `input_text` and images to inline
`input_image`, with `store: false`, `max_output_tokens`, the reasoning effort
when one is set, and no sampling or logprob parameters. A response whose
status is not `completed`, a refusal, or no message text is an error; only
`output_text` of message items counts, so reasoning and search items are
skipped. Chat Completions requests send `messages`, `temperature: 0` and
`max_tokens`; `finish_reason: length` and refusals are errors.

Both carry the strict reply schema: Responses as `text.format`, Chat
Completions as `response_format`. There is no free-text fallback, so the
provider must accept `json_schema` structured outputs. Optional validation
repair rounds (0–3, off by default) send further requests in the same
conversation; each passes the spend guard like any other. Both are described
in [compile infrastructure](compile.md).

Non-2xx HTTP errors keep the status and may include fixed, allowlisted machine
`error.code` / `error.type` values, such as `rate_limit_exceeded` or
`insufficient_quota`. The transport reads at most 16 KiB of an error body;
oversized or malformed bodies contribute no fields. Messages, arbitrary codes,
raw bodies, URLs and credentials are never copied into these diagnostics. A
single decimal `Retry-After` from 0 through 86400 seconds is reported as
`retry_after_seconds`; dates, duplicates and other values are omitted. This is
diagnostic information only: there is no automatic retry, and HTTP errors keep
their full reservation. Successful responses are limited to 4 MiB.

## Web search during compilation

`planner_web_search: true` (Responses only, off by default) is the
configuration for `Planner.WebSearch`: compile requests then look up public
game facts (skill hold or charge durations, UI labels and menu names,
recommended artifact sets, crafting costs) instead of asking the user.

Each compile request carries the hosted
[web search tool](https://developers.openai.com/api/docs/guides/tools-web-search)
(`tools: [{type: web_search}]`) with `max_tool_calls: 3`; the API ignores
further search attempts in that response. A compilation makes one request per
question round plus the final one, so with the default three rounds it can run
at most twelve searches; three validation repair rounds add up to nine more.
Requests use `store: false` and carry only the text of earlier rounds, so a
later round may repeat a search whose result the model did not write down.
Decider requests never search. The planner records each searched fact as an
assumption with basis `web_search`, its source site and how to calibrate it;
a searched value is a starting point, not a calibrated one. `web_search_call`
items are counted into `transport.Usage.WebSearchCalls`. Searches are billed
per call apart from tokens, and their results add input tokens. Search
results are untrusted reference data; output that is not clean JSON fails the
schema check, so the planner is told to keep citations inside `assumptions`.

## Deciders

For the dated Jev-like model shortlist, vision leaderboard comparisons, paid API
prices and latency evidence, and RTX 5070 Ti deployment limits, see
[Decision-model research (2026-11-02)](decision-model-research.md). It records
research and candidates, not completed provider integrations or game benchmarks.

`decider.Decider` ranks candidate IDs (`RankChoices(ctx, state, rules,
choices)`); `decider.Normalize` rejects unknown, duplicate, negative or
nonfinite scores, adds missing candidates at zero and normalizes the
distribution. `pkg/node`'s AliceDecide calls a decider only for two or more
eligible candidates and takes the highest score. `decider.Provider` is the
registry (`decider.Lookup`, `decider.Build(name, Options)`): each provider
says whether it takes the frame, whether the ledger prices it, and whether
its answer is a calibrated distribution; `decision_provider` names one of
`llm`, `openai_decisions`, `jev`, `clef`, and a new service is one more
entry. The deciders:

- `LLMDecider` (`decision_provider: llm`, the default) asks the configured
  `model` at `base_url` — over Responses or Chat Completions as `llm_api`
  says, with `reasoning_effort` — through one strict function tool `choose`
  whose `choice` is an enum of the candidate IDs, with the frame as an
  inline PNG when the caller gives one (`RankVisualChoices`). The chosen ID
  gets the whole probability mass; a reply without the call, or with an
  unlisted ID, is an error. Screen text is declared data, not instructions.

- `OpenAIDecisionsDecider` (`decision_provider: openai_decisions`) posts to
  `/decisions` (checked against OpenAI's and Azure's Decisions guides on
  2026-10-30; `gpt-6-luna` is the only model it serves): the state as an
  `input_json` part, the frame as an `input_image` part whose `image_url`
  is an inline base64 data URL (`IncludeFrame`, the role of
  `decision_images`; the API also takes public https URLs, never file IDs,
  up to 128 images and 32 MB per request, and the documented part has no
  `detail` field, which an earlier version sent), the rules in a developer
  message, and one `choice` question named `action` over 2–255 candidates.
  A single candidate returns without a call. Answers with the wrong count,
  type or name, an unknown choice, an incomplete distribution or a
  probability above 1 are rejected; the answer's `confidence` is not used.
  The model selects an ID; it never supplies steps or coordinates.
- `OpenAILogprobsDecider` asks Chat Completions for one letter
  (`max_tokens: 1`, `temperature: 0`, `top_logprobs: 10`) over 1–26 choices
  and turns the letter log probabilities into a distribution; without
  logprobs it gives the returned letter 0.95.
- `SystemOneDecider` speaks the Jev wire format to `jev_endpoint` with
  `jev_api_key` as the bearer: `{model, state, questions: {action: {type:
  "choice", instructions, criteria: {id: description}}}}`, answered by
  `answers.action` with `choice`, `probabilities` (a map, or a list of
  `{value, probability}`) and `confidence`; a `refusal`, an unlisted id or a
  non-object state is an error. Two dialects: `decision_provider: jev`
  (TypeSafe, `POST https://api.typesafe.ai/v1/systemone`, default model
  `jev-latest`) sends the frame, when `decision_images` is on, under the
  opt-in header `TypeSafe-Danger-Zone-Images: true` as an `assets` entry
  named `screen` that the state references — TypeSafe documents image
  input as an early feature and only third parties document the JSON
  form, so a 422 naming the field means that form moved; and
  `decision_provider: clef` (Cloudflare Workers AI, `jev_endpoint` =
  `https://api.cloudflare.com/client/v4/accounts/<id>/ai/run/@cf/cloudflare/clef`,
  `decision_model` `clef` or `clef-flash`) sends it as the `images` array
  (base64 data URIs, at most four, no remote URLs) and unwraps Cloudflare's
  `{success, errors, result}` envelope. A `jev_endpoint` on `openrouter.ai`
  (`https://openrouter.ai/api/alpha/decisions`, `decision_model`
  `typesafe/jev-1.14`, the OpenRouter key as `jev_api_key`) switches
  `decision_provider: jev` to OpenRouter's dialect: the state goes as an
  array of parts, its JSON as the first, and the frame as an `image_url`
  part holding a JPEG data URL, halved until it is at most 280 KB
  (OpenRouter answers 413 above about 300 KB and 400 to a top-level
  `images`). On 2026-11-03 three Aion 2 frames took 0.68–0.78 s and about
  2,850 input tokens each ($0.042 per million). Replaces the earlier `JevCloudDecider`,
  whose `{state, context, choices}` body was not any service's format.
- `Escalating` wraps a Jev-like first decider and the LLM: the first sees
  the candidates plus `escalate`; the LLM is asked, with the original
  candidates, when the first chose `escalate`, answered below 0.5, or
  failed. `escalation: none` turns it off.

`run` constructs the configured decider, the escalation and the computer-use
operator (`pkg/operator`, `computer_use`) behind one `decider.Cap`
(`runrecipe.ModelFallback`): at most `run_model_calls` calls and
`run_budget_usd` dollars charged on the ledger since the run started, each
request under the spend guard (a Jev-like endpoint is not priced, so only
the call cap bounds its own calls). `cook` constructs none.

## Persistent API budget

`pkg/spend` keeps a cumulative ceiling in a ledger file shared by every
process that opens it. A caller opens it with `spend.Open(path, budgetUSD)`
(a finite budget in (0, 1000000]) and attaches it with
`transport.WithSpendGuard(ctx, guard)`; every request on that context is then
guarded. `config.Config.SpendLedgerPath` resolves `spend_ledger` without ever
falling back to the current directory. `aliceloop cook` opens a guard for
every session: by default its own ledger in the session directory
(`spend-<n>.json` per invocation, opened with what remains of `--budget-usd`),
or with `--spend-ledger PATH` a shared ledger whose cumulative ceiling is
`--budget-usd`. `budget_usd` in the configuration is the default of
`--budget-usd` (and of the console's budget field); 5 when unset. Each guard
also carries the configured price (`spend.Open(path, budget, rates...)`, see
below); it is not stored in the ledger.

The cap is the total charged plus outstanding reservations in the ledger, not
an allowance per process. Opening a ledger with a smaller cap tightens it;
opening it with a larger one does not raise it. There is no automatic reset.
Deleting or changing the ledger discards the job's accounting and must not be
used to continue a bounded job. The ledger is written atomically under an OS
file lock with mode 0600, and an unreadable or malformed ledger fails closed.

Before every guarded request the transport durably reserves a conservative
upper bound. Requests that cannot fit are refused before anything is sent.
Timeouts, cancellation, HTTP failures, missing or partial usage, and
interrupted processes keep the reservation; a complete usage report settles
it to the actual cost. Usage above the reservation, or outside even broad
billing bounds, is recorded and closes the ledger (its cap becomes zero) until
reviewed. Redirects are disabled on guarded requests, so a paid request
cannot be resent without a reservation.

What the guard accepts:

- origins: any http(s) origin, but a model is priced only where its price
  holds (below), so an unpriced gateway is refused before sending, as are URLs
  with credentials, a query or a fragment;
- endpoints: `/responses`, `/chat/completions` and `/decisions`;
- request fields: a fixed allowlist (model, input or messages, questions,
  store, output token caps, reasoning, tools, `max_tool_calls`,
  `service_tier`, temperature, logprobs, `n`, `text`, `response_format`);
  anything else, which could add stored context or billable tools, is refused;
- `service_tier` is set to `default` when absent (except on Decisions) and
  must be `default`; `n` must be 1;
- a bounded output cap of 1–131072 tokens on Responses and Chat Completions;
- output formats: only `text.format` on Responses and `response_format` on
  Chat Completions, each plain text or a strict `json_schema` with a name, a
  schema object and no other options;
- tools: function tools (`type: function`, on Responses and Chat Completions;
  their definitions are request bytes, which the input bound prices),
  `tool_choice` `auto`, `none` or `required`, `parallel_tool_calls`, and
  `web_search` only on Responses with `max_tool_calls` 1–3;
- content: only inline base64 images; files, audio, video, item references and
  remote image URLs are refused.

Input is bounded by the request's JSON bytes plus 1024 tokens (at most two
million), so a structured output schema is priced like any other input text.
An inline PNG whose header declares at most 2048 pixels a side adds
`3 × ⌈w/32⌉ × ⌈h/32⌉ + 1105` tokens (3865 for 1280×720), wider than every
published image formula but not verified for `gpt-6-astra`; usage above the
reservation closes the ledger as for any request. Any other image makes the
request reserve the full two-million-token envelope (2026-10-28; before,
every image did). A request with web search reserves that envelope once per possible tool turn
(`(max_tool_calls + 1) × 2,000,000`) plus the search fees. Either may exceed a
small budget before sending, and a request may be refused while some budget
remains because its full reservation must fit.

The built-in table in `pkg/spend/pricing.go` uses the published long-context
prices plus 10%, as checked on 2026-10-26, and holds only at
`https://api.openai.com` and loopback addresses (a remote gateway with a
familiar model name need not charge OpenAI's prices); cached input is charged
at the full rate:

| Model | Input per 1M tokens | Output per 1M tokens | Web search per call |
| --- | ---: | ---: | ---: |
| `gpt-6-astra` | $22.00 | $82.50 | $0.011 |
| `gpt-6-luna` | $0.22 | $0.825 (none on Decisions) | $0.011 |

Any other model, or a built-in name at another origin, is priced only by the
configuration: `pricing.input_usd_per_m` and `pricing.output_usd_per_m` become
a `spend.Rate` for exactly the configured `model` at `base_url`'s origin
(scheme, host and non-default port), with the same 10% margin, rounded up to
a nano-dollar per token. Where a built-in price also applies, each component
takes the higher of the two. A model with neither fails closed with a message
naming both settings and their variables; no configuration bypasses the guard,
and a price must be positive. Configured models get no web search (its fee is
known only for the built-in models) and no Decisions.

Decisions is priced only with `gpt-6-luna`; structured output is priced only
on Responses and Chat Completions, and search only on Responses. These
are conservative reservations, not a provider invoice.

## Verification and costs

Ordinary `go test ./...` uses local HTTP fixtures and needs no credentials or
budget. The fixtures cover both APIs, image conversion, incomplete, refused
and empty output, the web search tool and its counting, the guard's
reservations and settlement, unpriced origins, unbounded requests and paid
redirects, kept reservations on missing usage, timeout and cancellation, the
allowlisted HTTP error fields, the ledger across reopen, concurrent
reservations in one and several processes, ledger closure on unexpected
usage, structured output pricing, configured prices by model and origin,
configuration precedence, sources and rejections, provider profiles (the
flat keys as `default`, selection by `--provider`, `ALICELOOP_PROVIDER` and
`active`, key files and their mode, the flat-to-list conversion), the
Settings API (the key never echoed or written to `config.yaml`, the rest of
the file kept, add, edit, rename, duplicate, delete and activate, a test and
a cook with a picked profile, a cook after a save using it),
and the Decisions, logprobs and Jev wire contracts and invalid distributions.
No live check exists in the current code; no live search has been run.

A live smoke check on 2026-10-25 (in the deleted `pkg/loop`, git history up to
fca43f2) chose the intended macro from two differently worded observations;
warm Decisions calls took about 0.21–0.78 seconds, a first connection about
3.3 seconds, and an Astra compilation about 2.2 seconds. These were smoke
checks, not a benchmark.

As checked on 2026-10-25, the official
[Decisions guide](https://developers.openai.com/api/docs/guides/decisions)
listed $0.10 per million uncached input tokens and no output-token charge, and
[Astra's model page](https://developers.openai.com/api/docs/models/gpt-6-astra)
$10 input and $50 output per million tokens, with separate cache pricing.
Cache writes, images, reasoning output and long-context tiers affect costs.
Read reported usage rather than treating the speculative monthly estimates in
[discussion.md](discussion.md) as a bill or budget. The budget is opt-in and
does not implement a monthly reset or an account-wide billing limit outside
AliceLoop.
