# 当前进度（单页看板）

- **当前阶段**：**M1 全部实现并真机实测通过**，准备进入 **M2（`herdr 0.9.5` + `rex` 适配 + macOS 通知 + 本地 Web HUD）**
- **历史归档**：原 Rust 仓库已完整保留在兄弟目录 `../agent-bridge-legacy`

## 已核实的本机运行环境（2026-12-11）

| 工具 | 实测版本 / 状态 | 实测进展 |
| :--- | :--- | :--- |
| Go | `go1.27.4 darwin/arm64`（via `mise`） | `tools/check` 全绿（`0 issues`，7 个包 `-race` ~1.3s） |
| `herdr-core` | `hc 0.1.20`（运行中） | 已实测自动发现、`terminal.*` 读写与 `events.subscribe` 亚秒级 `status`/`records` 实时推送 |
| `herdr` | `herdr 0.9.5` | Protocol 22，已核实 `agent.*` Schema，M2 实现 |
| `rex` | 当前 `PATH` 未安装 | 接口按 Server API / CLI + OSC 7501 预留，M2 实现 |
| `Antigravity` (`agy`) | `1.5.28` | 已实连 `http://127.0.0.1:4792/mcp` 发起、审批并移交任务 |
| `Codex` | `codex-cli 0.174.0` | 已实连 MCP 无缝接续 Antigravity 发起的 `herdr-core` 任务；已验证 `records["startup/*"]` 审批与编号菜单按键 |
| `Grok` | `grok 2.0.15` | 已实测在 `herdr-core` 中 **0.82s** 实时唤醒 `needs_approval`（`Trust this folder?`）并通过 `approve_once` 安全批准 |
| `dsh` | `0.2.2-rc.5` | 接入模板见 `configs/README.md`（`@deepseek-ai/dsh-mcp-client`） |

## 已完成

- **基线 `78b326f` & M0 `27e98bb`**：全新 Go 仓库骨架、SQLite WAL、6 工具 Streamable HTTP MCP Server、`herdr-core` 适配。
- **M1（本次交付，待提交）**：
  - 修复真测 4 项协议细节：安全 `herdr-core` terminal `name` + `labels["bridge.title"]`、`records` + `status` 优先级汇总、原生 `events.subscribe` `{type, terminal, data}` 推送解析（屏蔽 `title`/`foreground` 噪音）、Codex/Grok 自适应审批按键（`ResolveApprovalKeys` + 编号选项自动提取）。
  - 新增 `POST /hooks/event` 轻量结构化 Hook 回调端点（Bearer 鉴权，直接唤醒 `bridge_watch`）。
  - 补齐全部 6 个同名薄 CLI 子命令（`status`/`start`/`send`/`approve`/`inspect`/`watch`，直接复用本地 MCP 端点）。
  - 实机验证：Antigravity 发起 + 审批 → 零历史 Codex 接续改文件；Grok `0.82s` 实时 `watch` 唤醒与 `approve_once`；薄 CLI 全流程通过。

## 下一步（M2）

1. 提交 M1 改动（待用户确认）。
2. 实现 `internal/manager/herdr`（Protocol 22 `agent.*`）与 `internal/manager/rex` 适配器。
3. 实现 `internal/hud`（`embed.FS` 单页本地 Web HUD + SSE + macOS 原生系统通知），解决对话空闲时的实时审批与失败触达。
