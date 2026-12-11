# agent-bridge

**Personal AI Fleet Control Hub** — drive coding/research worker agents (`Agy`, `Codex`, `Grok`) managed by `herdr-core`, `herdr`, or `rex` from any User Agent you prefer (`DeepSeek Harness`, `Codex`, `Antigravity`), with real-time bidirectional events, clear approval/failure UX, and seamless User Agent switching mid-task.

## Highlights

- **Route A thin control plane**: delegates terminal & process lifecycles to `herdr-core` / `herdr` / `rex` directly — you can always attach natively with zero lock-in.
- **One local daemon, all User Agents**: single Go binary exposing a concise **6-tool Streamable HTTP MCP** endpoint (`<1k` tool schema tokens) plus matching thin CLI subcommands.
- **Seamless mid-task handoff**: start work in `Codex`, approve a tool request from macOS notifications or `Antigravity`, and wrap up in `DeepSeek Harness` — shared state lives in one local SQLite WAL database.
- **Signal over noise**: strips noisy ANSI scrollback into clean state transitions, structured approval cards (guarded by screen hash), and actionable failure summaries.

## Requirements

- macOS ARM64 (primary target; Linux supported for CI and headless use)
- Go `1.27.5` (pinned in `mise.toml`; C compiler for `go test -race`)
- At least one terminal agent manager: `herdr-core` (`hc`), `herdr`, or `rex`
- Node `24+` (optional, for running `plugins/dsh-agent-bridge` tests and `esbuild` client builds)

## Quick commands

```sh
go run ./cmd/agent-bridge --help
go run ./cmd/agent-bridge --version
go run ./tools/check          # gofmt, go vet, golangci-lint, go test -race, and DSH plugin checks
go run ./tools/check full     # full trusted checks (includes plugin typecheck, check:build, and govulncheck)
go run ./tools/check fmt      # format Go files in place
go run ./tools/check vuln     # govulncheck (on demand / pre-release)
```

Enable fast local pre-commit checks (`gofmt` + `go vet`):

```sh
chmod +x .githooks/pre-commit
git config core.hooksPath .githooks
```

## Documentation

- [Product Spec (`docs/SPEC.md`)](docs/SPEC.md) — positioning, UX flows, MCP tools, and approval/failure cards
- [Architecture & Tech Choices (`docs/architecture.md`)](docs/architecture.md) — Route A design, real manager RPC mappings, storage, and Go stack rationale
- [Implementation Plan (`docs/plan.md`)](docs/plan.md) — M0–M3 roadmap and real-world acceptance criteria
- [Current Status (`docs/STATUS.md`)](docs/STATUS.md) — live progress and verified local environment
- [Go Conventions (`docs/conventions.md`)](docs/conventions.md) — coding style and daily checks
- [DSH Single-Space Workbench v2 (`docs/dsh-workbench-v2.md`)](docs/dsh-workbench-v2.md) — optional DeepSeek Harness native plugin (`plugins/dsh-agent-bridge`) architecture and slices
- [Client Setup (`configs/README.md`)](configs/README.md) & [Universal Skill (`skills/agent-bridge/SKILL.md`)](skills/agent-bridge/SKILL.md)

[MIT](LICENSE).
