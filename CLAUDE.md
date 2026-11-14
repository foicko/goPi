# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## Project status

goPi is a Go reimplementation of the Pi coding agent (badlogic/pi-mono). Its primary purpose is **learning agent architecture**, so prefer clear, hand-written code over convenience libraries. Stage 1 is implemented (`ai/`, `ai/sse`, `ai/providers/anthropic`, print mode in `cmd/gopi`), plus infrastructure batch 1 (`ai/provider.go`, `ai/validate.go`, `ai/providers/faux`, `tools/shell`, `tools/env`, `tools/diff`, `protocol`); the agent, the four tools and context management are not written yet. Keep the sections below in sync as code lands. Communicate with the user in Chinese.

**Division of work** (decided 2026-11-13, see `docs/harness-plan.md`): the user writes the four core modules (Agent Loop, Event, Tool Use, Context: the `agent` package, the read/write/edit/bash tools and truncation in `tools/`, the system prompt, AGENTS.md loading, building context from the session tree, compaction, token estimation). Do not implement those unless explicitly asked; explain, review, point to the relevant `study/` file, or write tests and scaffolding instead. Claude implements the infrastructure A1–A9 listed in `docs/harness-plan.md` (stages 0–1 were also done by Claude on request), in batches 1–4 there; batch 1 is done. Packages marked `TODO(学习)` in their `doc.go` are the user's.

**Teach pi's source as a guided tour, with diagrams** (the user's request, 2026-11-13). When the user studies pi or asks how part of it works, lead them through the real code in `study/`, one focused lesson at a time, in the order of `awesome-learning/pi-codebase-map.md` ("阶段 2 的阅读顺序") or the current stage's tasks. The focus is how pi itself does it (the user said so on 2026-11-13; how to build the goPi version is secondary): each lesson says exactly what to read (file and function names), quotes the key code excerpts from `study/` and explains them piece by piece (what each line or branch does, why pi wrote it that way, which invariant or edge case it protects), walks the control flow, notes what to skip for now, and only then gives a short "how this maps to goPi" section. It ends with two or three questions about pi's code that check understanding, then offers the next lesson. Draw diagrams whenever structure, control flow, ordering or state is involved (call chains, loops and their exit conditions, event sequences, state machines, data shapes): an inline visual in the conversation, and the same diagram saved as a standalone SVG in `awesome-learning/images/` (named `lessonN-<topic>.svg`, generated from the widget SVG with `awesome-learning/images/gen_svg.py`, which inlines the styles and dark mode) and embedded in the notes. Record every lesson in `awesome-learning/pi-source-tour.md`.

**Save what is worth learning to `awesome-learning/`.** Knowledge from any conversation (concept explanations, the user's questions and their answers, design decisions with their reasons, pitfalls, comparisons with pi, still-open questions) goes into Markdown files there, in the same turn it comes up, without waiting to be asked. Follow the format in `awesome-learning/README.md`:
- One file per topic. Append to an existing topic file before creating a new one, and add any new file to the README index.
- Each entry records its date and the question that prompted it, and links to the relevant `study/` or source files (with line numbers where useful).
- Unresolved questions go to `awesome-learning/open-questions.md`. When one gets answered, move the answer into its topic file and mark the question resolved.
- Write in Chinese. Distill, do not paste whole replies, and link rather than duplicate content that already lives in `docs/` or `study/README.md`.
- `docs/notes/` belongs to the user (their own stage notes). `awesome-learning/` is where Claude records knowledge from conversations.

Repository layout beyond the Go packages:
- `study/`: tracked copies of the pi-mono files worth studying, grouped by stage (`00-overview` … `08-context-management`). `study/README.md` is the reading guide. The `.ts` files carry Chinese learning comments (a `/** 【学习导读】 */` header plus `// 【注】` lines), and their code is byte-for-byte pi's. When adding comments there, never change code, and refer to locations by function name, not line number. All `.md` files there are full Chinese translations of pi's docs (only comments inside code blocks are translated; code, JSON and ASCII diagrams stay verbatim). The clean originals are in `reference/pi-mono/`.
- `docs/roadmap.md`: the 8 implementation stages, each with its study material and a definition of done. `docs/learning-tasks.md` breaks the current stage into numbered tasks (T0.x, T1.x, …) with read/do/done-when/questions; expand the next stage there when the user finishes one, and when the user names a task number, review against that task's done-when. `docs/notes/` holds the user's per-stage notes.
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
go run ./cmd/gopi -p "hi"                # print mode (needs ANTHROPIC_API_KEY; ANTHROPIC_BASE_URL/GOPI_MODEL for compatible endpoints)
GOPI_LIVE_TEST=1 go test ./ai/providers/anthropic -run Live -v   # real two-turn call, skipped by default
go test ./ai/providers/anthropic -run Golden -update             # rewrite the request golden file
```

Offline tests replay recorded SSE in `ai/providers/*/testdata/` (recorded from DeepSeek's compatible endpoints; see the READMEs there). Never write API keys into the repository.

## Architecture (agreed design)

Layering mirrors pi-mono, with a **Web UI instead of a TUI**:

- `ai/`: unified LLM layer (messages, content blocks, streaming events, usage). Content blocks and messages are sealed interfaces with `type`/`role`-dispatched JSON; `ai.Event` is a flat struct carrying only deltas (no shared `partial`, which would race); `ai.EventStream` wraps a channel, exposes `All() iter.Seq[Event]` (break cancels the producer) and `Result()`, and hands the final message over via a field set before `close`. `ai.TransformMessages` cleans history before every request; `ai/sse` is the protocol-agnostic SSE splitter. Providers live in `ai/providers/*` and are **hand-written over `net/http` + SSE, not vendor SDKs**, on purpose. Two wire APIs are supported: Anthropic Messages (first), then OpenAI Responses (`ai/providers/openai`). OpenAI Chat Completions is deferred (decided 2026-11-13): it has no block boundaries and needs many per-vendor quirks (pi's `detectCompat`), so do not add it unless the user asks; its study file and recorded fixtures are kept for later. There is no per-vendor provider catalog: any compatible endpoint is reached by configuring base URL, key and API type, and it must speak one of the two APIs. The shared abstraction is extracted only once a second API exists.
- `agent/`: the agent loop (stream assistant message → run tool calls → append results → repeat), its event types, steering/abort, and the tool-approval hook. **It must not import anything HTTP or UI-related**: it only emits events and accepts commands. All UIs (the CLI print mode and the web server) are adapters over it.
- `tools/`: read, write, edit (exact-string replacement), bash, plus output truncation (the user's). Underneath, Claude's `tools/env` (the `Env` interface every tool goes through; `Local` and an in-memory `Memory` for tests), `tools/shell` (shell detection, timeout, process-tree kill, GBK decoding) and `tools/diff` (Myers line diff; `Display` matches pi's `generateDiffString` byte for byte).
- `protocol/`: event type names, the `Runner` interface the agent implements (`Run(ctx, RunRequest, RunIO)`; abort = cancel ctx, `RunIO.Approve` blocks for approval), `Envelope`, `Recorder`, `Check`/`CheckStream`. No HTTP; server, CLI and evals all drive the agent through it.
- `session/`: append-only JSONL where each entry has `id`/`parentId`, forming a tree (branching, compaction entries).
- `cmd/gopi`: the web server. The frontend is React + TypeScript built with Vite (decided 2026-11-13); the build output in `web/dist/` is embedded with `go:embed`, and Vite's dev server proxies `/api` to the Go server during development. Keep the reducer over events pure (`useReducer`), render model Markdown without `dangerouslySetInnerHTML`, and vendor nothing from CDNs.

Web layer conventions:
- Commands go through POST (`/api/sessions/{id}/prompt|steer|abort`), and events stream to the browser over **SSE** (`GET /api/sessions/{id}/events`), using stdlib `net/http` ServeMux patterns with no framework.
- Each session's agent runs in its own goroutine and is decoupled from the HTTP connection. Reconnects replay missed events via `Last-Event-ID`.
- An Inspector view shows the exact request sent to the model each turn, the raw SSE stream, and token/cache usage. Keep the data needed for this available from the agent/ai layers.
- Security: bind to `127.0.0.1` only, require a random startup token on every API call, and validate the `Origin`/`Host` headers (the bash tool makes DNS rebinding a real risk).

## Invariants that are easy to break

- After an abort, every `tool_use` must still get a matching `tool_result` (synthesize one); otherwise the next API call fails with 400.
- Preserve Anthropic thinking blocks and their signatures verbatim. Thinking from a different model is dropped when replaying the history (pi's `transformMessages`); an unsigned thinking block from the same model (e.g. after an abort) is sent as plain text.
- Cancellation flows through `context.Context` end to end (HTTP abort → agent → provider stream → tool subprocess).
- Windows specifics: the bash tool prefers Git Bash and falls back to PowerShell. Kill whole process trees (a Job Object on Windows, `Setpgid` on Unix). Command output may be GBK/CP936 on Chinese Windows. The edit tool must handle CRLF.
