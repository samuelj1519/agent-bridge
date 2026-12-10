# 当前进度（单页看板）

- **当前阶段**：**M0 + M1 + M2 首版全部实现并真机实测通过**，进入 **M3（日常自用驱动演进）**
- **历史归档**：原 Rust 仓库已完整保留在兄弟目录 `../agent-bridge-legacy`

## 已核实的本机运行环境（2026-12-11）

| 工具 | 实测版本 / 状态 | 实测进展 |
| :--- | :--- | :--- |
| Go | `go1.27.4 darwin/arm64`（via `mise`） | `tools/check` 全绿（`0 issues`，10 个包 `-race` ~2.2s），生产代码 4,347 行 |
| `herdr-core` | `hc 0.1.20`（运行中） | 自动发现、`terminal.*` 读写、`events.subscribe` 亚秒级实时唤醒 |
| `herdr` | `herdr 0.9.5`（运行中） | 自动发现 `~/.config/herdr/herdr.sock`（Protocol 22），实时列出并观测本机多个活动 `agy` 工作窗格 |
| `rex` | 当前 `PATH` 未安装 | 已按官方 CLI / Server API + OSC 7501 完成 `internal/manager/rex` 适配并通过夹具单测 |
| `Antigravity` (`agy`) | `1.5.28` | 已实连 MCP 发起、审批并移交任务；作为 `herdr` 工作端可实时发现与观测 |
| `Codex` | `codex-cli 0.174.0` | 已实连 MCP 无缝接续 Antigravity 发起的任务；已验证 `records` 审批与编号菜单按键 |
| `Grok` | `grok 2.0.15` | 已实测在 `herdr-core` 中 `0.82s` 实时唤醒 `needs_approval` 并通过 `approve_once` 批准 |
| `dsh` | `0.2.2-rc.5` | 接入模板见 `configs/README.md`（`@deepseek-ai/dsh-mcp-client`） |

## 已完成里程碑

- **基线 `78b326f` & M0 `27e98bb` & M1 `246a5d1`**：单二进制 Go 骨架、SQLite WAL、6 工具 Streamable HTTP MCP、薄 CLI、`POST /hooks/event`、`herdr-core` 实时订阅与智能审批。
- **M2（本次交付，待提交）**：
  - `internal/manager/herdr`：`herdr 0.9.5` Protocol 22 适配器（`ping`/`agent.list`/`agent.read`/`agent.prompt`/`agent.send_keys`/`workspace.create`+`agent.start`/`events.subscribe`）。
  - `internal/manager/rex`：Superlogical Rex 适配器（`ls`/`run`/`send`/`send-key`/`capture`/`events --json` + OSC 7501）。
  - `internal/hud`：`embed.FS` 内嵌单页暗色 Web HUD（`http://127.0.0.1:4792/`）、`/api/events` SSE 实时推送、一键审批/发指令/看屏/复制原生 `attach` 命令，以及 `needs_approval`/`needs_input`/`failed` 防抖 macOS 系统通知（`osascript`，支持 `--no-notify` 关闭）。
  - 真机验证：新版 `agent-bridge daemon` 零配置同时发现 **2 个运行中管理器**（`herdr-core@0.1.20` + `herdr@0.9.5`），实时列出你本机所有 `herdr` 活动 `agy` 窗格，Web HUD 鉴权与接口全部正常。

## 下一步（M3）

1. 提交 M2 改动（待用户确认）。
2. 打开 `http://127.0.0.1:4792/` 体验本地 Web HUD，并在日常真实开发/调研中连续使用 1–2 周，按实际痛点增量优化。
