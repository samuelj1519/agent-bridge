# 当前进度（单页看板）

- **当前阶段**：**M0–M3.2 + DSH 单空间多 Agent 工作台 v1/v2（Slice 0 / 2A / 2B / 2C）已全部完成并实机验证**，进入日常长期自用阶段
- **历史归档**：原 Rust 仓库已完整保留在兄弟目录 `../agent-bridge-legacy`

## 已核实的本机运行环境（2026-12-11）

| 工具 | 实测版本 / 状态 | 实测进展 |
| :--- | :--- | :--- |
| Go | `go1.27.5 darwin/arm64`（via `mise` + 项目 `mise.toml`） | `tools/check full` 全绿（`0 issues`，10 个包 `-race`，DSH 插件 `typecheck` + `check:build` + `node --test` 12/12）；`govulncheck` `0` 漏洞 |
| `dn` (DevNorm) | `1.4.0` | `.devnorm/config.json`、便携式托管 `.githooks/pre-commit` + `.githooks/pre-push` 及 CI `test-guard` 已就绪（`dn audit` `blockers: []`, `uncovered: []`） |
| `herdr-core` | `hc 0.1.20`（运行中） | 自动发现、`terminal.*` 读写、`events.subscribe` 亚秒级实时唤醒 |
| `herdr` | `herdr 0.9.5`（运行中） | 自动发现 `~/.config/herdr/herdr.sock`（Protocol 22），实时观测并自动对账多个 `agy` 窗格 |
| `rex` | `rex 1.0.1`（`/Applications/Rex.app`，API rev 31） | 自动发现本机 Rex Server，真机通过 `block ls`/`process`/`program_status`/`capture` 读取运行中的 `codex` 窗格 |
| `Antigravity` (`agy`) | `1.5.28` | 已实连 MCP 发起、审批并移交任务；作为 `herdr` 工作端可实时发现 |
| `Codex` | `codex-cli 0.174.0` | 已实连 MCP 无缝接续任务；已验证 `records` 审批与编号菜单按键 |
| `Grok` | `grok 2.0.15` | 已实测在 `herdr-core` 中 `0.82s` 实时唤醒 `needs_approval` 并通过 `approve_once` 批准 |
| `dsh` | `0.2.2-rc.5` | Web 端实机跑通单空间工作台插件（`plugins/dsh-agent-bridge`）：L1 状态胶囊、L2 预警条、L3 彩色 ANSI 终端/宽屏多窗 Grid、单空间群聊与 `@agent`/`@all` 路由、只读 Git Diff 卡片与涌现式 Mini-DAG（Electron Desktop 端 `not_run`） |

## 已完成里程碑

- **`78b326f` → `27e98bb` (M0) → `246a5d1` (M1) → `22bbca8` (M2) → `d44f5c6` (安全加固 & DevNorm)**：单二进制 Go Daemon、SQLite WAL、6 工具 Streamable HTTP MCP、薄 CLI、`POST /hooks/event`、内嵌 Web HUD + SSE + macOS 通知与首轮只读安全审查加固。
- **M3.1 + M3.2（本次增量）**：
  - **状态与审批稳固**：`bridge_approve` 后乐观切换 `working` 消除紧接 `bridge_watch` 误唤醒；修复 `[y/a/n]`、`❯` 高亮游标、行尾 `\r`、`./esc-*` 路径误判及位置参数 `-` 前缀 `--` 防护；`bridge_start` 校验绝对路径 `cwd`；修复 `Start`/`Subscribe` 并发竞态。
  - **长稳生命周期**：启动与重连双向对账消失会话为 `exited`；管理器重启后 `NativeID` 复用自动解绑旧 `task_id`；`bridge_inspect` / CLI / HUD 支持 `task_status: done` 归档任务并定时修剪 7 天旧事件；透传 `ExitCode` 并兼容已关闭终端写 `handoff_note`。
  - **`rex 1.0.1` 真实 `block` 协议重写与真机闭环**：自动探测 `/Applications/Rex.app` 内置 `rex`，全面改用 `whoami`、`ls` + `block ls`、`block call process/program_status`、`run --label --focus=false`（`.block_ids[0]`）、`send -b` + `send-key enter`、`capture -b --trim`、`block close` 与 `rex focus`。
  - **运维与体验打磨**：MCP 启用 `Stateless: true`（并对支持请求级 `ClientInfo` 的客户端自动提取归属）；`http.Server` 绑定 `BaseContext` 实现带 SSE 连接秒级退出；强制校验回环 `--listen` 与 HUD CSP 响应头；新增 `agent-bridge hud` 一键免粘贴令牌打开 Web HUD 与可选 `configs/com.agent-bridge.daemon.plist`；修复全部子命令 `--help` 与便携式 `.githooks/pre-push`。
- **DSH 单空间多 Agent 工作台 v1 + v2（`fb23508` → `199fc8e` → `b5ae335` → `8b363bf` → 本次 Slice 2C）**：
  - **Phase 1 & Slice 0（`fb23508`, `199fc8e`）**：`1 DSH Window = 1 Space` 单空间工作台、TOCTOU 审批 hash 锁定与 3s grace、Codex OAuth/交互提示检测、`herdr 0.9.5` Protocol 22 `result.read.text` 修复；方案 B TypeScript + JSX + dev-only `esbuild` 打包为单一零运行时依赖 `client.js`（外部化 `react`，`node --test` 8/8 通过）。
  - **Slice 2A（`b5ae335`）**：Go `manager.ANSIReader` + `worker.SanitizeANSI` + HUD 专用 `/api/inspect` 与 `POST /api/inspect/batch`（25 行 `screen_hash` 与独立 `render_hash` 分离）；自研 SGR 彩色渲染器（支持分号/冒号/256 色/TrueColor 与浅深色 WCAG AA 调色板）及宽屏/全屏 `[单窗 | 全部并排 Grid]`（`<760px` 自动回落）。
  - **Slice 2B（`8b363bf`）**：`GET /api/space/feed`、`GET /api/space/git`（强制 `--no-ext-diff --no-textconv`、DSH 工作区绑定、脏文件白名单阻断 `.gitignore` 敏感文件与路径/符号链接逃逸）、`/hooks/event` 工具进度富化、单空间群聊流、`@agent` 消歧 / `@all` 安全分发与 Antigravity 风格可展开 Git Diff 卡片。
  - **Slice 2C（本次提交）**：SQLite `PRAGMA user_version = 1` 迁移 `tasks.plan_json`、Kahn 判环与 `taskLocks` 单写者、`bridge_inspect` 可选 `*[]PlanNode`（6 工具输入定义严格 `< 3600` 字符 / `< 900` Token）、`POST /api/task/plan` 原子单节点补丁及流程无关的 AI 涌现式 Mini-DAG（无依赖严格 `0px` 隐藏）。

## 剩余缺口与待验证项

- `dsh` Electron Desktop IPC 端实测（`not_run`；Web Profile 已全量 Chrome E2E 验证，`~/.dsh/profiles/desktop` 暂未修改）。
- `rex 1.0.1` `SpawnSession`/`SendInput`/`Interrupt` 写入路径与 `rex capture --format=vt` 实机 TUI hash 一致性探查（当前保守走 `--format=text` + 语义高亮降级）。
- MCP Elicitation 交互表单（按连续自用后的实际体验决定是否在后续版本引入）。
