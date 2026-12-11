# 当前进度（单页看板）

- **当前阶段**：**M0–M2 + 安全加固（`d44f5c6`）+ M3.1 & M3.2 稳固与三管理器真机闭环已完成**，进入日常长期自用阶段
- **历史归档**：原 Rust 仓库已完整保留在兄弟目录 `../agent-bridge-legacy`

## 已核实的本机运行环境（2026-12-11）

| 工具 | 实测版本 / 状态 | 实测进展 |
| :--- | :--- | :--- |
| Go | `go1.27.4 darwin/arm64`（via `mise`） | `tools/check` 全绿（`0 issues`，10 个包 `-race`）；`govulncheck` `0` 漏洞 |
| `dn` (DevNorm) | `1.1.0` | `.devnorm/config.json` 与便携式 `.githooks/pre-push` 已就绪 |
| `herdr-core` | `hc 0.1.20`（运行中） | 自动发现、`terminal.*` 读写、`events.subscribe` 亚秒级实时唤醒 |
| `herdr` | `herdr 0.9.5`（运行中） | 自动发现 `~/.config/herdr/herdr.sock`（Protocol 22），实时观测并自动对账多个 `agy` 窗格 |
| `rex` | `rex 1.0.1`（`/Applications/Rex.app`，API rev 31） | 自动发现本机 Rex Server，真机通过 `block ls`/`process`/`program_status`/`capture` 读取运行中的 `codex` 窗格 |
| `Antigravity` (`agy`) | `1.5.28` | 已实连 MCP 发起、审批并移交任务；作为 `herdr` 工作端可实时发现 |
| `Codex` | `codex-cli 0.174.0` | 已实连 MCP 无缝接续任务；已验证 `records` 审批与编号菜单按键 |
| `Grok` | `grok 2.0.15` | 已实测在 `herdr-core` 中 `0.82s` 实时唤醒 `needs_approval` 并通过 `approve_once` 批准 |
| `dsh` | `0.2.2-rc.5` | 接入模板见 `configs/README.md`（真实桌面 MCP 接入 `not_run`） |

## 已完成里程碑

- **`78b326f` → `27e98bb` (M0) → `246a5d1` (M1) → `22bbca8` (M2) → `d44f5c6` (安全加固 & DevNorm)**：单二进制 Go Daemon、SQLite WAL、6 工具 Streamable HTTP MCP、薄 CLI、`POST /hooks/event`、内嵌 Web HUD + SSE + macOS 通知与首轮只读安全审查加固。
- **M3.1 + M3.2（本次增量）**：
  - **状态与审批稳固**：`bridge_approve` 后乐观切换 `working` 消除紧接 `bridge_watch` 误唤醒；修复 `[y/a/n]`、`❯` 高亮游标、行尾 `\r`、`./esc-*` 路径误判及位置参数 `-` 前缀 `--` 防护；`bridge_start` 校验绝对路径 `cwd`；修复 `Start`/`Subscribe` 并发竞态。
  - **长稳生命周期**：启动与重连双向对账消失会话为 `exited`；管理器重启后 `NativeID` 复用自动解绑旧 `task_id`；`bridge_inspect` / CLI / HUD 支持 `task_status: done` 归档任务并定时修剪 7 天旧事件；透传 `ExitCode` 并兼容已关闭终端写 `handoff_note`。
  - **`rex 1.0.1` 真实 `block` 协议重写与真机闭环**：自动探测 `/Applications/Rex.app` 内置 `rex`，全面改用 `whoami`、`ls` + `block ls`、`block call process/program_status`、`run --label --focus=false`（`.block_ids[0]`）、`send -b` + `send-key enter`、`capture -b --trim`、`block close` 与 `rex focus`。
  - **运维与体验打磨**：MCP 启用 `Stateless: true`（并对支持请求级 `ClientInfo` 的客户端自动提取归属）；`http.Server` 绑定 `BaseContext` 实现带 SSE 连接秒级退出；强制校验回环 `--listen` 与 HUD CSP 响应头；新增 `agent-bridge hud` 一键免粘贴令牌打开 Web HUD 与可选 `configs/com.agent-bridge.daemon.plist`；修复全部子命令 `--help` 与便携式 `.githooks/pre-push`。

## 剩余缺口与待验证项

- `dsh` 真实桌面 MCP 接入（`not_run`，待用户有空实测）。
- `rex 1.0.1` `SpawnSession`/`SendInput`/`Interrupt` 写入路径（已在夹具单测全覆盖；为避免打扰当前桌面 `Rex.app` 窗口，本次真机验证仅执行了无副作用的 `Discover`/`ListSessions`/`ReadScreen`）。
- MCP Elicitation 交互表单（按连续自用 2 周后的实际体验决定是否在 v1.1 引入）。
