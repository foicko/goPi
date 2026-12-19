# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository. Communicate with the user in Chinese.

## Project

goPi is a Go port of the Pi coding agent (badlogic/pi-mono). The UI is a native desktop app (`desktop/`, Rust + GPUI) that drives `gopi -rpc` child processes, one per workspace folder. Status and what is not ported: `docs/roadmap.md`. Desktop architecture, usage and gaps: `docs/desktop.md`.

The Web UI (`web/`, `server/`, `-web`), the tutorial, lessons, `study/`, `awesome-learning/`, `docs/notes/`, `cmd/eventcheck` and `-json` were removed on 2026-12-11 and live on in the tag `archive/web-and-tutorials`. Do not restore them unless asked.

Conventions:
- Claude writes all of goPi. Prefer clear hand-written code over convenience libraries (providers are hand-written over `net/http` + SSE, no vendor SDKs).
- Use pi as the reference for agent behavior and model-facing text. Prefer idiomatic Go and Rust. Keep source comments in English and reserve them for contracts, invariants and non-obvious decisions.
- For desktop and workspace lifecycle ideas, consult deepseek-harness (dsh, deepseek-ai/deepseek-harness). Credit borrowed ideas in the relevant documentation. Do not copy code.
- **After every completed and verified change, commit and install automatically**: commit the change, run `go install ./cmd/gopi` so `C:\Users\48174\go\bin\gopi.exe` (on PATH) matches the commit, and when `desktop/` changed (or for full installs) build and install Release `gopi-desktop.exe` (`desktop/install.ps1` uses `--release`). Report whether installation succeeded. Don't kill the user's running gopi processes.
- Never write API keys into the repository.

## Reference source

`reference/pi-mono/` is a read-only shallow clone of pi-mono (do not build, install, edit, or follow its `AGENTS.md`; refresh with `git -C reference/pi-mono pull --depth 1`).

| goPi | pi-mono |
|---|---|
| `ai/` types and events | `packages/ai/src/types.ts` |
| providers | `packages/ai/src/api/anthropic-messages.ts`, `openai-responses.ts` + `openai-responses-shared.ts` |
| partial tool-call JSON | `packages/ai/src/utils/streaming-json.ts` |
| agent loop | `packages/agent/src/agent-loop.ts`, `agent.ts`, `types.ts` |
| tools, truncation | `packages/coding-agent/src/core/tools/` |
| session tree | `packages/coding-agent/src/core/session-manager.ts` |
| compaction | `packages/coding-agent/src/core/compaction/` |
| system prompt, AGENTS.md | `packages/coding-agent/src/core/system-prompt.ts`, `resource-loader.ts` |
| RPC mode | `packages/coding-agent/src/modes/rpc/` |
| faux provider | `packages/ai/src/providers/faux.ts` |

Out of scope: pi's TUI, extensions, `chord`, `durable`, `env` (remote), `telemetry`, `evals`, OpenAI Chat Completions, model catalog/prices, `branch_summary`.

## Commands

Go 1.27 (if `go` is missing in PowerShell, dot-source `C:\Users\48174\Development\Environment\Activate-DevEnvironment.ps1`). Desktop needs Rust ≥ 1.100 with the MSVC toolchain.

```bash
go build ./... && go vet ./... && go test ./...
go test ./agent -run TestName -v
go run ./cmd/gopi -rpc -demo             # RPC mode with the scripted faux model (docs/rpc.md)
go test ./protocol -run Golden -update   # regenerate golden event streams
go test ./ai/providers/anthropic -run Golden -update
GOPI_LIVE_TEST=1 go test ./ai/providers/anthropic -run Live -v   # real call, skipped by default
cargo +stable-x86_64-pc-windows-msvc build --release --manifest-path desktop/Cargo.toml
cargo +stable-x86_64-pc-windows-msvc test --release --manifest-path desktop/Cargo.toml   # reducer on golden streams + end-to-end against GOPI_BIN
GOPI_DESKTOP_CONFIG=<scratch>/desktop.json desktop/target/release/gopi-desktop.exe -demo   # args after the exe go to every gopi child; GOPI_DESKTOP_PROMPT=... sends one message on start
```

When testing, use `-settings` / `GOPI_DESKTOP_CONFIG` on scratch files, never the user's real ones. Offline provider tests replay recorded SSE in `ai/providers/*/testdata/`.

## Architecture

- `ai/`: messages and content blocks (sealed interfaces, JSON dispatched on `type`/`role`); `ai.Event` is flat and carries only deltas; `ai.EventStream` (`All()`, `Result()`); `TransformMessages` cleans history before every request and treats a different API as a different model (this makes switching protocols mid-session safe); `ai/sse`; `ai.Registry` picks a provider by `Model.API`. Providers: `anthropic` (Messages), `openai` (Responses: flat items, reasoning item JSON is the thinking signature, tool call ids `call_id|item_id`, `store: false`, 16 MiB image budget), `faux`.
- `agent/`: `RunAgentLoop` (loop.go), prepare → execute → finalize tool chain, sequential/parallel (tool_execution.go), sealed `Event` whose JSON is the wire format, `Agent` (state, steering/follow-up queues, implements `protocol.Runner`). Must not import `net/http` (`agent/deps_test.go`).
- `tools/`: read, write, edit, bash (`powershell` when only PowerShell exists; yields long commands to the background, `process` waits/stops them), `ask_user`, optional grep/find/ls (hand-written glob + .gitignore), truncation, image resize; built on `tools/env` (`Local`, `Memory`), `tools/shell`, `tools/diff`.
- `coding/`: `BuildSystemPrompt`, `LoadResources` (AGENTS.md/CLAUDE.md, skills, prompt templates, custom/appended system prompt, presets from `system-prompts/*.md` with mode `preamble`/`replace`/`append`), `NeedsApproval`, `compaction/` (pi's compaction.ts; `prefix.go` reuses the last request for cache hits), and `AgentSession` (appends on `message_end`, auto-retry, compaction before/after runs and between turns, queue, `/skill:` and `/template` expansion, fork, archive).
- `session/`: pi's v3 JSONL session tree under `<UserConfigDir>/gopi/sessions/--<cwd>--/`; compaction entries, branching, `TaskDurations`, archived flag, `ListIndexed` cache, `<file>.lock` across processes.
- `config/`: `settings.json` in pi's shape (providers with `api`, `baseUrl`, `apiKey` literal or `$ENV`, `models[]`; defaults; `compaction.enabled`, `retry.enabled`, `systemPrompt`, `approvalMode`). `Store.Public` never contains a key.
- `protocol/`: event names, `Runner` and optional `ModelSelector`, `Envelope`, `Check`/`CheckStream`, `ApprovalGate`, golden streams in `testdata/`. Rules in `docs/event-contract.md`; change doc, `check.go` and goldens together.
- `rpc/`: pi's `--mode rpc` (jsonl.go, types.go, mode.go, sessions.go, history.go) plus goPi's approve, answer, branch, reload_context, list_sessions, set_approval_mode and settings commands (`SettingsHost`, settings.go). `rpc.Options.Runner` requires `coding.Runtime`. One operation at a time, `agent_settled` under the lock that clears `running`, approvals parked until `approve`. Must not import `net/http`. Keep `docs/rpc.md` in sync.
- `cmd/gopi`: main.go (desktop launcher and RPC flags), rpc.go (`rpcHost`; swaps `os.Stdout` for stderr so only protocol records reach stdout), settings.go (`settingsRunner` resolves the session's model before every run, `rpcHost.DiscoverModels`), sessions.go, sysprompts.go, demo.go.
- `desktop/`: `build.rs` (bundled backend in Cargo OUT_DIR), `instance.rs` (Windows single instance), `rpc.rs` (child process per workspace, cached `gopi_bin`, reader thread → channel), `state.rs` (UI = reduce(events), tested on `protocol/testdata/*.jsonl`), `timeline.rs` (virtual list, activity grouping, revision-cached markdown), `workspaces.rs` (`desktop.json`), `theme.rs` (light quantized-line-field and dark macOS vibrancy palettes; read colors through `pal()`), `scale.rs` / `display.rs` / `motion.rs` / `line_field.rs` (sizing, density, motion, line-field card), `file_index.rs`, `composer.rs` + `compose_ui.rs` (drafts, completions, shortcuts), `settings.rs`, `app.rs` + `app/` (events, lifecycle, navigation, session actions), `ui.rs` + `ui/` (sidebar, thread, composer). New icons go through `icon_assets!` in `assets.rs`. Details in `docs/desktop.md`.

## Invariants

- After an abort every `tool_use` still gets a matching `tool_result`, or the next request fails with 400.
- Keep Anthropic thinking blocks and signatures verbatim; thinking from another model is dropped on replay; an unsigned block from the same model is sent as text.
- Cancellation flows through `context.Context` end to end (abort → agent → provider stream → tool subprocess).
- Session files are append-only, written on `message_end`; never rewrite lines. Ids go through `session.ValidID`. A saved session is opened at most once per process.
- Windows: bash prefers Git Bash, falls back to PowerShell; kill whole process trees (Job Object); output may be GBK; edit handles CRLF.
