# 当前进度（单页看板）

- **当前阶段**：**M0 核心实现与本机实测完成**，准备进入 **M1（三用户端实连 + 审批/失败闭环 + 薄 CLI）**
- **历史归档**：原 Rust 仓库已完整保留在兄弟目录 `../agent-bridge-legacy`

## 已核实的本机运行环境（2026-12-10）

| 工具 | 实测版本 / 状态 | 备注 |
| :--- | :--- | :--- |
| Go | `go1.27.4 darwin/arm64`（via `mise`） | 与 `go.mod` 一致 |
| `herdr-core` | `hc 0.1.20`（运行中） | 已实测自动发现 `~/.local/state/herdr-core/default/default.sock` 并经 MCP 读回实时终端 `t1` |
| `herdr` | `herdr 0.9.5` | Protocol 22，已核实 `agent.list/read/explain/prompt/send_keys/start/wait` |
| `rex` | 当前 `PATH` 未安装 | 接口按官方 Server API / CLI + OSC 7501 预留，M2 实测 |
| `dsh` | `0.2.2-rc.5` | 通过官方 `@deepseek-ai/dsh-mcp-client` 接入 MCP |
| `codex` | `codex-cli 0.174.0` | 原生 MCP Client + 可作工作端 |
| `agy` | `1.5.28` | 原生 MCP Client + 可作交互终端工作端 |
| `grok` | `2.0.15` | 可作交互终端工作端 |

## 已完成

- **基线提交 `78b326f`**：完成全新 Go 仓库初始化、精简文档体系与快速 `.githooks/pre-commit`。
- **M0 核心落地（全仓生产代码 ~1,935 行，含单测合计 3,568 行）**：
  - `internal/store`：单文件 SQLite WAL（`tasks`/`sessions`/`events` + 幂等去重）。
  - `internal/worker`：`codex`/`grok`/`agy` 声明式 Profile、ANSI 清洗与审批/失败告警卡片提取。
  - `internal/manager/herdrcore`：`herdr-core 0.1.20` 自动发现、`terminal.*` 读写控制与 `events.subscribe` 实时推送。
  - `internal/mcpserver` & `cmd/agent-bridge daemon`：Streamable HTTP MCP Server（6 工具、Bearer Token、Localhost 防 DNS Rebinding、实时 `bridge_watch`、`screen_hash` 审批防误点）。
- **验证结果**：`go run ./tools/check` 全绿（`0 issues`，7 个包 `-race` 全部通过，~1.5s）；实机只读连上本机 `herdr-core@0.1.20` 并通过真实 MCP 协议跑通 `initialize -> tools/list -> bridge_status`。

## 下一步（M1）

1. 提交当前 M0 代码（待用户确认）。
2. 在 Antigravity / Codex / DeepSeek Harness 中接入本地 `agent-bridge daemon`（`http://127.0.0.1:4792/mcp`），用真实仓库跑通「发起 `codex`/`grok` → 真实审批 → 切换用户 Agent 接续」闭环。
3. 补齐同名薄 CLI 子命令（`status`/`start`/`send`/`approve`/`inspect`/`watch`）与可选 `POST /hooks/event` 轻量回调。
