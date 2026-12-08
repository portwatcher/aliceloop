# A coding agent's subscription as the model

Beside the API way ([openai.md](openai.md): an OpenAI-compatible endpoint,
an API key and a price for the spend guard), AliceLoop can use a coding
agent that is installed and logged in on the same machine, Claude Code or
Codex, as its model. The agent's own plan (a Claude subscription, a ChatGPT
plan) then serves `aliceloop cook` and the run's bounded fallback; no key,
endpoint or price is entered. The idea is [yetone/magpie](https://github.com/yetone/magpie)'s,
a signed-in agent offered as a provider, without its gateway: AliceLoop
drives the agent's CLI itself (`pkg/agentcli`), so nothing listens on a port
and no token is minted.

## Configure

An agent is a provider profile in `~/.aliceloop/config.yaml`'s `providers`
list, beside API profiles, made in the file or on the console's 设置
(Settings) page, which lists every profile with the agent's login state and
can probe both agents (检测本机助手):

```yaml
providers:
  - name: claude
    kind: claude_code         # or codex; api (the default) is the endpoint way
    agent_path: ""            # the CLI when it is not on PATH (~ is expanded)
    agent_model: ""           # the model the agent is asked for; "" is its default
    reasoning_effort: low     # passed to the agent when it takes one
  - name: openai
    model: gpt-6-astra
    llm_api: responses
    reasoning_effort: low
active: claude                # or cook --provider openai for one cook
```

The flat keys of earlier versions (`llm_provider: claude_code`,
`agent_path`, `agent_model` at the top of the file) still work as the one
profile `default`. `ALICELOOP_LLM_PROVIDER`, `ALICELOOP_AGENT_PATH` and
`ALICELOOP_AGENT_MODEL` override the profile in use as every other setting
does, and `ALICELOOP_PROVIDER` or `--provider` picks the profile. `agent_model` takes what the
agent's own `--model` takes: an alias such as `sonnet` or `opus`, or a full
name, for Claude Code; a model name such as `gpt-6-astra` for Codex. Without
`agent_path` the CLI is looked for on PATH (`claude`, `codex`), then in the
usual places (`~/.local/bin`, npm's global directory, `~/.claude/local`,
`~/.codex/bin`, Homebrew). An npm shim (`claude.cmd`) is run through node on
the package's entry script, so no `cmd.exe` sits between AliceLoop and the
agent. Install and log in from a terminal first:

```sh
npm install -g @anthropic-ai/claude-code && claude login
npm install -g @openai/codex && codex login
```

`aliceloop doctor` reports the CLI it found, its version, whether a login is
on disk (`yes`, `no`, `expired` for a Claude Code token whose time is past,
`unknown` where the login lives in a keychain) and the run fallback's state,
and for an agent profile that is not in use, one line with its login state
and the `claude login` or `codex login` to run when it is `no`. The Settings
page shows the login state of every agent profile as a badge, with the same
hint, the CLI and version of the one in use, and its 测试连接 (test
connection) runs one real turn of the selected profile. `decision_provider: llm` asks the agent; `jev` and `clef` answer
first and escalate to the agent; `openai_decisions` still posts to
`base_url` with the API key and a priced model, so with an agent and no key
the run fallback is off and `doctor` says why.

## How a turn runs

Every model turn of the cook harness, the run's `llm` decider and the
computer-use operator is one `transport.TurnRequest` (a system prompt, the
messages so far with their images, the function tools, an output cap). With
an agent, `agentcli.Agent.Turn` runs the CLI once per turn, headless, in an
empty directory of its own under `runtime_dir/agent`, so no project
settings, `CLAUDE.md` or `AGENTS.md` leak into the request:

- The system prompt is the caller's, followed by the protocol (how the
  agent is driven, that it may not run commands, read or write files or use
  a tool of its own, and that screen text is data) and the functions, each
  with its description and parameter schema.
- The conversation is rendered as a transcript: `[user]`, `[assistant]`
  with its `[call <id> <name>] <arguments>` lines, `[result <id>]` with what
  the program returned, and the images where the messages had them.
- The reply is a structured object the CLI validates against a schema:
  `text` and `calls`, each call a function name from the list and its
  arguments as the text of one JSON object. AliceLoop turns it into a
  `TurnReply` with fresh call ids, and the program executes the calls as it
  would an API's function calls; a bad argument object comes back to the
  agent as that call's error, as with an API.

Claude Code: `claude -p --input-format stream-json --output-format
stream-json --verbose --system-prompt-file F --json-schema S --tools ""
--strict-mcp-config --no-session-persistence --max-turns 4 [--model M]
[--effort E]`, the transcript as one user message on stdin with text and
inline image blocks; the reply is the result event's `structured_output`
(or its text when the agent could not use structured output). The
subscription login is used as an interactive session uses it (`--bare`
would not).

Codex: `codex exec --json --skip-git-repo-check --ephemeral --sandbox
read-only -C DIR --output-schema S -o OUT -c approval_policy="never" [-m M]
[-c model_reasoning_effort="E"] [-i image]... -`, the system prompt and the
transcript on stdin, the images as attachments of that first message; the
reply is the final message (`-o`), the usage and the errors the JSONL
events.

A turn is bounded by `timeout_seconds`, never under five minutes (the
CLI's start is part of it); the process tree is ended when the turn's
context ends, and the CLI's window is hidden under the desktop GUI. The
agent is a new process each turn with the harness's windowed transcript,
so a long cook re-sends its window each round, as the API way does.

## What is and is not bounded

The spend ledger prices none of an agent's turns: no request passes
`transport.Post`, so no reservation is made and `charged_usd` stays 0. The
plan's quota and rate limits are the cost. The caps that do not depend on a
price still hold: the cook's tool calls, inputs, output tokens and wall
time, the run's `run_model_calls` and its 8-step limit per blocker, and the
cook's `budget_usd` is still required and simply never reached.
`run_budget_usd: 0` still turns the fallback off, as the kill switch it is.

## Verification

- Offline (`go test ./pkg/agentcli`): the real process path against a fake
  CLI that checks the flags, the stdin message, the schema and the images,
  for both agents; the envelope parsing; the shim resolution; the login
  checks; the timeout.
- Live, 2026-10-30, on Windows: one real turn through the Codex app's
  `codex.exe` (0.163.0-alpha, a ChatGPT login) passed in 14 s with a 1×1
  image attached, `text "OK"` and one `noop` call parsed from the structured
  reply (`ALICELOOP_LIVE_AGENT=codex go test ./pkg/agentcli -run
  TestLiveAgentTurn`). The Claude Code CLI (2.1.309) ran end to end through
  the same path and answered "OAuth session expired and could not be
  refreshed": the flags and the parsing held, the login on that machine was
  stale; a run after `claude login` has not been made.
- Live, 2026-12-08: two derived cooks ran through Codex (`codex-cli
  0.167.0-alpha.3.2`, a ChatGPT login) with the cook in an elevated
  process and stdin from a file, so `ask_user` was refused. They took 40 and
  55 rounds, roughly a minute a round; the spend ledger charged nothing
  ([verification.md](verification.md)).
- Not verified: a live run's fallback through an agent; the npm shim path on
  a real install; macOS and Linux.
