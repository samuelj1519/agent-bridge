# 当前进度（单页看板）

- **当前阶段**：**M0 + M1 + M2 首版完成 + 独立新鲜上下文只读审查与安全加固完成 + 轻量 DevNorm (`dn`) 已接入**，进入 **M3（日常自用）**
- **历史归档**：原 Rust 仓库已完整保留在兄弟目录 `../agent-bridge-legacy`

## 已核实的本机运行环境（2026-12-11）

| 工具 | 实测版本 / 状态 | 实测进展 |
| :--- | :--- | :--- |
| Go | `go1.27.4 darwin/arm64`（via `mise`） | `tools/check` 全绿（`0 issues`，10 个包 `-race` ~1.7s） |
| `dn` (DevNorm) | `1.1.0` | 已初始化 `.devnorm/config.json`（`quickCmd: go run ./tools/check`）并接入 `AGENTS.md` |
| `herdr-core` | `hc 0.1.20`（运行中） | 自动发现、`terminal.*` 读写、`events.subscribe` 亚秒级实时唤醒 |
| `herdr` | `herdr 0.9.5`（运行中） | 自动发现 `~/.config/herdr/herdr.sock`（Protocol 22），实时观测多个 `agy` 窗格 |
| `rex` | 当前 `PATH` 未安装 | `internal/manager/rex` 已实现并通过夹具单测（真机待安装后实测） |
| `Antigravity` (`agy`) | `1.5.28` | 已实连 MCP 发起、审批并移交任务；作为 `herdr` 工作端可实时发现 |
| `Codex` | `codex-cli 0.174.0` | 已实连 MCP 无缝接续任务；已验证 `records` 审批与编号菜单按键 |
| `Grok` | `grok 2.0.15` | 已实测在 `herdr-core` 中 `0.82s` 实时唤醒 `needs_approval` 并通过 `approve_once` 批准 |
| `dsh` | `0.2.2-rc.5` | 接入模板见 `configs/README.md`（真实桌面接入 `not_run`） |

## 已完成里程碑

- **基线 `78b326f` → M0 `27e98bb` → M1 `246a5d1` → M2 `22bbca8`**：单二进制 Go Daemon、SQLite WAL、6 工具 Streamable HTTP MCP、薄 CLI、`POST /hooks/event`、`herdr-core`/`herdr`/`rex` 适配器、内嵌 Web HUD + SSE + macOS 通知。
- **独立只读审查与安全加固（本次工作区，待提交）**：
  - 修复 2 项 P0：消除 Web HUD 内联 `onclick` DOM XSS（改用 `data-*` 委托事件 + 单引号转义 + 保留输入框草稿）；加固 `ResolveApprovalKeys`（仅解析底部连续菜单、词边界匹配防 `deny` 误点批准、未知提示 fail-closed）。
  - 修复 7 项 P1：全路由 `LocalhostGuard`（Host DNS Rebinding + CSRF/Origin 校验，鉴权 fail-closed）；统一 `Inspect`/`Status`/`Watch`/`Approve` 25 行规范 `screen_hash` 与单会话串行锁，软拒绝在 MCP 返回完整 `fresh_screen` + `attach_cmd`；`rex` 参数加 `--` 防注入；`herdrcore`/`herdr` 订阅握手超时与 `context.AfterFunc` 取消；MCP `SessionTimeout: 30m` 防泄漏；`Watch` 先注册再查库防漏唤醒 + 周期发现新启动管理器与重连对账；`Send` 幂等键按会话隔离且瞬态失败回滚。
  - 修复关键 P2：`osascript` 改用 `on run argv` 安全传参 + 异步通知防阻塞；修正 `herdr` `attach_cmd` 与错误态映射；校验 `POST /hooks/event` 状态枚举；`Start` 失败回滚空任务。

## 剩余缺口与下一步

- 待提交本次「DevNorm 接入 + 独立审查加固」改动（待用户确认）。
- 未真机实测项：`rex` 真机实测（未安装）、`dsh` 真实桌面 MCP 接入（`not_run`）、MCP Elicitation 交互表单（按日常自用需求在 M3 决定）。
