# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## Project status

goPi is a Go reimplementation of the Pi coding agent (badlogic/pi-mono). Its primary purpose is **learning agent architecture**, so prefer clear, hand-written code over convenience libraries. Stages 1–4 are implemented (2026-11-14): `ai/` with the Anthropic provider and `faux`, the `agent` loop, the four tools in `tools/`, `coding/` (system prompt, assembly and `AgentSession`), `protocol/`, the CLI print mode with terminal approval and `-json`, the Web UI (`server/` + the React app in `web/`), a settings page backed by `config/` (added 2026-11-14 at the user's request), and stage 4: sessions on disk (`session/`), restoring them in the Web UI and with `-c`, and automatic retry of transient errors. Not written yet: AGENTS.md, compaction and branching UI (stage 5), steering/follow-up over HTTP (stage 6; the loop and `agent.Agent` already support them), the Inspector (7) and OpenAI Responses (8). Keep the sections below in sync as code lands. Communicate with the user in Chinese.

**Division of work** (changed 2026-11-14; the user finds pi's TS hard to read and wants to learn from the Go version): Claude writes all of goPi, including the agent loop, events, the four tools, truncation and context management. The user learns by reading the Go code through guided lessons. Port pi faithfully: the same structure, function names (Go-cased) and behavior, and pi's English texts verbatim (tool descriptions, error messages, truncation notices, system prompt; pi is MIT). Every Go file starts with a comment naming the pi file it ports and a function mapping, and each function's comment names its pi counterpart before explaining in Chinese what it does and why. Where goPi differs from pi on purpose (mostly `docs/event-contract.md`), say so in the comment. Build order and status are in `docs/roadmap.md`; the plan agreed on 2026-11-14 is to build stages 2 and 3 (CLI and Web usable) in one go, then teach. The infrastructure list A1–A9 in `docs/harness-plan.md` still describes the non-core pieces.

**Teach goPi's Go code as a guided tour, with diagrams** (the user's request; Go instead of TS since 2026-11-14). Lead the user through the real Go code one focused lesson at a time, in the order of the index `awesome-learning/gopi-tour.md`. Each lesson says exactly what to read (file and function names), quotes the key Go excerpts and explains them piece by piece (what each line or branch does, why it is written that way, which invariant or edge case it protects), walks the control flow, notes what to skip for now, and ends with two or three questions that check understanding, then offers the next lesson. Mention pi only by file and function name (e.g. "对应 agent-loop.ts 的 `runLoop`"); never quote TS code. Draw diagrams whenever structure, control flow, ordering or state is involved (call chains, loops and their exit conditions, event sequences, state machines, data shapes): an inline visual in the conversation, and the same diagram saved as a standalone SVG in `awesome-learning/images/` (named `gopi-lessonN-<topic>.svg`, generated from the widget SVG with `awesome-learning/images/gen_svg.py`, which inlines the styles and dark mode) and embedded in the notes. Record each lesson in its own file, `awesome-learning/gopi-tour/lessonN-<topic>.md` (image links are `../images/…`, with previous/next navigation at the top and bottom), and add a linked row for it to the index table in `awesome-learning/gopi-tour.md`. The earlier TS tour (`awesome-learning/pi-source-tour/`, lessons 1–6) is kept but paused.

**Save what is worth learning to `awesome-learning/`.** Knowledge from any conversation (concept explanations, the user's questions and their answers, design decisions with their reasons, pitfalls, comparisons with pi, still-open questions) goes into Markdown files there, in the same turn it comes up, without waiting to be asked. Follow the format in `awesome-learning/README.md`:
- One file per topic. Append to an existing topic file before creating a new one, and add any new file to the README index.
- Each entry records its date and the question that prompted it, and links to the relevant `study/` or source files (with line numbers where useful).
- Unresolved questions go to `awesome-learning/open-questions.md`. When one gets answered, move the answer into its topic file and mark the question resolved.
- Write in Chinese. Distill, do not paste whole replies, and link rather than duplicate content that already lives in `docs/` or `study/README.md`.
- `docs/notes/` belongs to the user (their own stage notes). `awesome-learning/` is where Claude records knowledge from conversations.

Repository layout beyond the Go packages:
- `study/`: tracked copies of the pi-mono files worth studying, grouped by stage (`00-overview` … `08-context-management`). `study/README.md` is the reading guide. The `.ts` files carry Chinese learning comments (a `/** 【学习导读】 */` header plus `// 【注】` lines), and their code is byte-for-byte pi's. When adding comments there, never change code, and refer to locations by function name, not line number. All `.md` files there are full Chinese translations of pi's docs (only comments inside code blocks are translated; code, JSON and ASCII diagrams stay verbatim). The clean originals are in `reference/pi-mono/`.
- `docs/roadmap.md`: the 8 implementation stages, each with its study material and a definition of done. `docs/learning-tasks.md` breaks the stages into numbered tasks (T0.x, T1.x, …) with read/do/done-when/questions; since 2026-11-14 Claude implements them, so a task's done-when is Claude's acceptance check and its questions are answered in the matching gopi-tour lesson. `docs/notes/` holds the user's per-stage notes.
- The Go module path is `gopi`.
- `docs/event-contract.md`: the wire event contract between the agent and every frontend; `protocol.Check` enforces it and `protocol/testdata/*.jsonl` are golden streams (`go test ./protocol -run Golden -update` regenerates them). Change all three together.
- `web/prototype/`: a static Web UI prototype driven by a mock event stream (`mock-agent.js` emits pi-shaped `AgentEvent`s plus the goPi extensions `request_sent` / `tool_approval_*`). Run it with the `webui-prototype` launch config. Its design rationale and event contract draft are in `docs/webui-prototype.md`. The real frontend should keep its "UI = reduce(events)" structure.

## Reference source (pi-mono)

`reference/pi-mono/` is a shallow clone of https://github.com/badlogic/pi-mono (commit `275dde4`, 2026-11-12), kept for reading only. Do not build it, `npm install` it, edit it, or follow its `AGENTS.md`. To refresh it, run `git -C reference/pi-mono pull --depth 1`. Where to look when porting:

| goPi | pi-mono |
|---|---|
| `ai/` types and streaming events | `packages/ai/src/types.ts` |
| Anthropic / OpenAI providers | `packages/ai/src/api/anthropic-messages.ts`, `openai-responses.ts` + `openai-responses-shared.ts` (`openai-completions.ts` only if Chat Completions is revived) |
| Partial tool-call JSON parsing | `packages/ai/src/utils/streaming-json.ts` |
| Agent loop and events | `packages/agent/src/agent-loop.ts`, `agent.ts`, `types.ts` |
| Tools and truncation | `packages/coding-agent/src/core/tools/` (`edit-diff.ts`, `bash.ts`, `powershell.ts`, `truncate.ts`) |
| Session tree (JSONL) | `packages/coding-agent/src/core/session-manager.ts` |
| Compaction | `packages/coding-agent/src/core/compaction/` |
| System prompt and AGENTS.md loading | `packages/coding-agent/src/core/system-prompt.ts`, `resource-loader.ts` |
| Event protocol for non-TUI frontends | `packages/coding-agent/src/modes/rpc/`, `modes/json-event.ts` |
| Fake provider for tests | `packages/ai/src/providers/faux.ts` |

Scope: port only `ai`, `agent`, and the core of `coding-agent`. `schema` is replaced by a Go JSON Schema library. `chord`, `durable`, `env`, `telemetry`, `evals`, and `tui` are out of scope, and `mcp`/`codemode` are optional late-stage extras. Tools should run through a small execution-environment interface (the idea behind `env`), without implementing remote execution.

## Toolchain and commands

Go 1.27 is installed on this Windows host (see `C:\Users\48174\AGENTS.md` for SDK locations; in PowerShell, dot-source `C:\Users\48174\Development\Environment\Activate-DevEnvironment.ps1` if `go` is not on PATH).

```bash
go build ./...
go vet ./...
go test ./...
go test ./agent -run TestLoopName -v     # single test
go run ./cmd/gopi -p "hi"                # print mode (needs ANTHROPIC_API_KEY; ANTHROPIC_BASE_URL/GOPI_MODEL for compatible endpoints); -yes skips approval, -json prints Envelope JSONL
go run ./cmd/gopi -json -yes -p "..." | go run ./cmd/eventcheck   # check a live event stream against the contract
go run ./cmd/gopi -web                   # Web UI on 127.0.0.1:8787; open the printed /api/auth?token=… URL; starts without a key (enter it on the settings page)
go run ./cmd/gopi -c -p "..."            # continue the most recent session of this cwd; -no-session saves nothing; -session-dir picks another directory
go run ./cmd/gopi -web -settings path/to/settings.json   # use another settings file (e.g. a scratch one when testing, so the real one is untouched)
go run ./cmd/gopi -web -demo             # same with the scripted faux model (no key, no network); launch config `gopi-web`. Demo sessions are not saved unless -session-dir is given; a message containing "重试" fakes one 529 to show auto-retry
GOPI_LIVE_TEST=1 go test ./ai/providers/anthropic -run Live -v   # real two-turn call, skipped by default
go test ./ai/providers/anthropic -run Golden -update             # rewrite the request golden file
npm --prefix web install                 # frontend (Node is in the SDK inventory; use npm.cmd in PowerShell)
npm --prefix web run build               # writes web/dist, which go:embed picks up on the next go build
npm --prefix web test                    # reducer tests replaying protocol/testdata/*.jsonl
npm --prefix web run dev                 # Vite on :5173 proxying /api; start gopi with -dev-origin http://localhost:5173
```

Offline tests replay recorded SSE in `ai/providers/*/testdata/` (recorded from DeepSeek's compatible endpoints; see the READMEs there). Live runs used `ANTHROPIC_BASE_URL=https://api.deepseek.com/anthropic` with `-model deepseek-flash`. Never write API keys into the repository. `web/dist/` is not committed except the placeholder `.keep` (so `go build` works without Node; the server then shows a "build the frontend first" page).

## Architecture (agreed design)

Layering mirrors pi-mono, with a **Web UI instead of a TUI**:

- `ai/`: unified LLM layer (messages, content blocks, streaming events, usage). Content blocks and messages are sealed interfaces with `type`/`role`-dispatched JSON; `ai.Event` is a flat struct carrying only deltas (no shared `partial`, which would race); `ai.EventStream` wraps a channel, exposes `All() iter.Seq[Event]` (break cancels the producer) and `Result()`, and hands the final message over via a field set before `close`. `ai.TransformMessages` cleans history before every request; `ai/sse` is the protocol-agnostic SSE splitter. Providers live in `ai/providers/*` and are **hand-written over `net/http` + SSE, not vendor SDKs**, on purpose. Two wire APIs are supported: Anthropic Messages (first), then OpenAI Responses (`ai/providers/openai`). OpenAI Chat Completions is deferred (decided 2026-11-13): it has no block boundaries and needs many per-vendor quirks (pi's `detectCompat`), so do not add it unless the user asks; its study file and recorded fixtures are kept for later. There is no per-vendor provider catalog: any compatible endpoint is reached by configuring base URL, key and API type, and it must speak one of the two APIs. The shared abstraction is extracted only once a second API exists.
- `agent/`: ports pi's packages/agent file by file. `RunAgentLoop`/`runLoop`/`streamAssistantResponse` (loop.go), the prepare → execute → finalize tool chain with sequential and parallel modes (tool_execution.go; parallel is the default, approvals still happen one at a time), the sealed `Event` interface whose JSON is the wire format (events.go), and `Agent` (agent.go: state, steering/follow-up queues, one run at a time, implements `protocol.Runner`, wires `RunIO.Approve` into `BeforeToolCall`). Deliberate differences from pi (hook errors become error messages; after an abort the remaining tool calls get "Operation aborted" results in the same turn and no extra model request) are listed in `awesome-learning/go-design.md`. **It must not import anything HTTP or UI-related** (`go list -deps ./agent` has no `net/http`).
- `tools/`: read, write, edit, bash (named `powershell` when only PowerShell is found), truncation, path normalization and the per-file mutation queue, each file a port of the pi file named in its header. Tools are `*agent.Tool` values built from an `env.Env`; tests run on `env.Memory`. Underneath, `tools/env` (the `Env` interface; `Local` and an in-memory `Memory`), `tools/shell` (shell detection, timeout, process-tree kill, GBK decoding) and `tools/diff` (Myers line diff; `Display` matches pi's `generateDiffString` byte for byte).
- `coding/`: `BuildSystemPrompt` (pi's system-prompt.ts sections: preamble, tools, rules, cwd) and `New`, which assembles tools + prompt into an `agent.Agent`; `NeedsApproval` (everything except read) is the shared approval policy.
- `config/`: user settings (model, base URL, API key, thinking level, max tokens) in `os.UserConfigDir()/gopi/settings.json`, outside the repo. Precedence: flags written on the command line > settings file > env vars (`ANTHROPIC_API_KEY`, `ANTHROPIC_BASE_URL`, `GOPI_MODEL`) > defaults. `Store.Apply` validates, then writes only the fields the user changed (atomic temp-file rename); `Store.Public` is what the browser sees and never contains the key (only `hasApiKey`/`apiKeyHint`/`apiKeySource`).
- `protocol/`: event type names, the `Runner` interface the agent implements (`Run(ctx, RunRequest, RunIO)`; abort = cancel ctx, `RunIO.Approve` blocks for approval), `Envelope`, `Recorder`, `Check`/`CheckStream`, plus the runtime side shared by CLI and server: the `tool_approval_*`/`agent_settled` event types and `ApprovalGate` (skip/"always" memory/emit around an `Ask` function). No HTTP.
- `session/`: ports pi's session-manager.ts. Append-only JSONL in pi's v3 format (header line, then entries with `id`/`parentId` forming a tree; the current conversation is the path from the leaf to the root). `Entry` is a flat struct like `ai.Event`; unknown entry types and message roles are kept verbatim and skipped in the context. The file is created only when the first user/assistant message is appended. Files live in `<UserConfigDir>/gopi/sessions/--<cwd>--/<timestamp>_<uuidv7>.jsonl`. `BuildSessionContext` has no compaction yet (stage 5).
- `coding.AgentSession` (agent_session.go, pi's agent-session.ts subset): wraps `agent.Agent` + `session.Manager` and implements `protocol.Runner`. It appends every message on `message_end`, records model/thinking changes before a run, and retries transient errors (`ai.IsRetryableAssistantError`, `ai.RetryPolicy`, pi's defaults 3 tries from 2 s doubling) by dropping the failed reply from the agent's history and calling `Continue`, emitting `auto_retry_start`/`auto_retry_end`. The failed reply stays in the file; `TransformMessages` drops it on replay.
- `server/`: knows only `protocol.Runner`. session.go is the per-session runtime (in-memory event log numbered from 1, fan-out with a buffered channel per subscriber and drop-on-full, approvals parked until `POST /approve`, `agent_settled` emitted under the same lock that clears `running`); store.go the `SessionStore` interface (create, open saved, list saved; `memoryStore` when none is given); server.go the routes (the list merges open and saved sessions; a saved session is opened on first access, once, and its log starts with `session_loaded`); sse.go (SSE ids are `<epoch>-<n>` so a Last-Event-ID from before a restart replays from 1); security.go; static.go. The event log itself is never persisted: messages are the durable state.
- `cmd/gopi`: flags and wiring for print mode (print.go, approve.go), web mode (web.go), `-demo` (demo.go), settings (settings.go: `modelFor`, a provider that reads the key at request time, and `settingsRunner`, which applies the current model and thinking level to the `AgentSession` before every Run, so saved settings reach existing and restored sessions from their next message; without a key Run fails and the UI shows it via `agent_settled.errorMessage`) and sessions (sessions.go: `fileStore` implements `server.SessionStore` over `session/`; print mode picks new / `-c` / in-memory). `cmd/eventcheck` runs `protocol.CheckStream` on a JSONL file or stdin.
- `web/`: React + TypeScript + Vite (pinned versions in `web/package.json`). `src/state/reducer.ts` is the pure reducer from Envelopes to the view (ignores ids already seen, so reconnect replays are safe; `session_loaded` always resets the view and is rebuilt by `fromMessages`; retries add notice items); `src/api.ts` (fetch + EventSource); components reuse the prototype's CSS (`src/styles.css` is a copy of `web/prototype/styles.css`, `src/app.css` adds to it). Markdown goes through react-markdown (no raw HTML). Nothing is loaded from CDNs.

Web layer conventions:
- Settings are not events: `GET /api/settings` and `PUT /api/settings` (`server.SettingsStore`, satisfied by `*config.Store`); `/api/info` is computed per request so the UI shows the current model.
- Commands go through POST (`/api/sessions/{id}/prompt|abort|approve`; `steer` comes in stage 6), and events stream to the browser over **SSE** (`GET /api/sessions/{id}/events`), using stdlib `net/http` ServeMux patterns with no framework. A prompt while running gets 409; the browser learns everything else from events.
- Each session's agent runs in its own goroutine and is decoupled from the HTTP connection. Reconnects replay missed events via `Last-Event-ID`.
- An Inspector view shows the exact request sent to the model each turn, the raw SSE stream, and token/cache usage. Keep the data needed for this available from the agent/ai layers.
- Security: bind to a loopback address only, require a random startup token on every API call (exchanged once at `/api/auth?token=…` for an HttpOnly SameSite=Strict cookie, since EventSource cannot send headers), and validate the `Origin`/`Host` headers (the bash tool makes DNS rebinding a real risk).

## Invariants that are easy to break

- After an abort, every `tool_use` must still get a matching `tool_result` (synthesize one); otherwise the next API call fails with 400.
- Preserve Anthropic thinking blocks and their signatures verbatim. Thinking from a different model is dropped when replaying the history (pi's `transformMessages`); an unsigned thinking block from the same model (e.g. after an abort) is sent as plain text.
- Cancellation flows through `context.Context` end to end (HTTP abort → agent → provider stream → tool subprocess).
- Session files are append-only and written only on `message_end`; never rewrite or delete lines. A retried failure stays in the file, so replaying a session relies on `TransformMessages` dropping errored/aborted assistant messages. Session ids from URLs go through `session.ValidID` before they touch the file system, and a saved session must be opened at most once per process (two agents appending to one file corrupt the tree).
- Windows specifics: the bash tool prefers Git Bash and falls back to PowerShell. Kill whole process trees (a Job Object on Windows, `Setpgid` on Unix). Command output may be GBK/CP936 on Chinese Windows. The edit tool must handle CRLF.
