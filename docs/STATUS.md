# 当前进度（单页看板）

- **当前阶段**：项目初始化完成，准备进入 **M0（核心骨架与 `herdr-core` 闭环）**
- **历史归档**：原 Rust 仓库已完整保留在兄弟目录 `../agent-bridge-legacy`

## 已核实的本机运行环境（2026-12-10）

| 工具 | 实测版本 / 状态 | 备注 |
| :--- | :--- | :--- |
| Go | `go1.27.4 darwin/arm64`（via `mise`） | 与 `go.mod` 一致 |
| `herdr-core` | `hc 0.1.20` | OpenRPC Generation 1，已核实 `terminal.*`（含 `send.if`）与 `events.subscribe` |
| `herdr` | `herdr 0.9.5` | Protocol 22，已核实 `agent.list/read/explain/prompt/send_keys/start/wait` |
| `rex` | 当前 `PATH` 未安装 | 接口按官方 Server API / CLI + OSC 7501 预留，M2 实测 |
| `dsh` | `0.2.2-rc.5` | 通过官方 `@deepseek-ai/dsh-mcp-client` 接入 MCP |
| `codex` | `codex-cli 0.174.0` | 原生 MCP Client + 可作工作端 |
| `agy` | `1.5.28` | 原生 MCP Client + 可作交互终端工作端 |
| `grok` | `2.0.15` | 可作交互终端工作端 |

## 已完成

- 基于精简版 `go-template` 创建全新 Go 仓库并启用快速 `.githooks/pre-commit`。
- 落地精简文档体系：`AGENTS.md`、`docs/SPEC.md`、`docs/architecture.md`、`docs/plan.md`、`docs/conventions.md`、`configs/README.md`、`skills/agent-bridge/SKILL.md`。
- 建立 `cmd/agent-bridge` 入口骨架与 `internal/manager` 核心契约及单测。

## 下一步（M0）

1. 征得依赖授权后引入 `github.com/modelcontextprotocol/go-sdk` 与纯 Go SQLite 驱动（`modernc.org/sqlite`）。
2. 实现 `internal/store`、`internal/manager/herdrcore`、`internal/worker` 与 `internal/mcpserver`。
3. 在本机 `herdr-core` + `Antigravity` 上跑通首个真实 `codex` 工作任务。
