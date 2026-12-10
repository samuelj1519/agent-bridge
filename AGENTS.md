# Agent instructions

Before editing, check the working directory, Git branch, uncommitted changes, and task scope. Preserve other contributors' changes.

## Read order (keep context lean)

1. `docs/STATUS.md` — current milestone, verified local tool versions, and active tasks.
2. `docs/SPEC.md` & `docs/architecture.md` — product scope, MCP tools, and adapter contracts.
3. `docs/plan.md` & `docs/conventions.md` — phased milestones and Go coding/check rules.

## Project layout

- `cmd/agent-bridge` — single binary entrypoint (daemon, MCP endpoint, thin CLI), signal wiring, and I/O.
- `internal/manager` — unified `Adapter` contract and backend implementations (`herdr-core`, `herdr`, `rex`).
- `internal/worker` — declarative worker profiles (`codex`, `grok`, `agy`) and screen/hook event extraction.
- `internal/store` — single SQLite (WAL) store (`tasks`, `sessions`, `events`).
- `internal/mcpserver` — concise Streamable HTTP MCP server (6 tools + Elicitation).
- `internal/hud` — lightweight local Web HUD and macOS notifications.

## Engineering guardrails (0→1 discipline)

- Route A only: delegate process/PTY lifecycle to `herdr-core`, `herdr`, or `rex`; never reinvent a worker-wrapper daemon inside managers.
- Keep it simple: single SQLite WAL file, zero multi-format migration matrices, zero TLA+ ceremony, zero artificial 100% coverage mocks.
- Validate on real workflows and real local managers early instead of building synthetic multi-day test harnesses.

## DevNorm workflow & quality checks

- Route non-trivial tasks with `dn route --task "<summary>"` and follow its `class` (`direct` vs `formal`) and listed micro-cards.
- Add or update focused tests when behavior changes (`go test -race ./internal/... ./cmd/...`). Never weaken existing test assertions (`dn guard tests`).
- Before finishing, run `go run ./tools/check` (`gofmt`, `go vet`, `golangci-lint`, `go test -race`) with zero errors; run `dn gate commit` before committing and `dn report check` when closing formal reviews.
- Use `go run ./tools/check fmt` to format and `go run ./tools/check vuln` before releases.
- Run a fresh-context read-only review for package-boundary, protocol, or security-sensitive changes.

## Confirm before acting

Confirm with the user before:
- Committing, pushing, publishing, or running remote Git operations.
- Adding third-party Go dependencies or changing license terms.
- Modifying user host configs (`~/.config/*`, desktop profiles) or running destructive actions on real workspaces.
