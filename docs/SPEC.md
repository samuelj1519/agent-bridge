# 产品方案（SPEC）

## 1. 产品定位与长期价值

**Agent Bridge 是跨终端管理器与跨对话宿主的「个人 AI 团队控制中枢（Control Hub）」。**

用户可以在任意熟悉的主 Agent（DeepSeek Harness、Codex、Antigravity）里，直接管理本机由 `herdr-core`、`herdr`、`rex`（及未来同类工具）托管的工作 Agent（`Agy`、`Codex`、`Grok`），并随时切换用户 Agent 继续未完成的工作。

**长期护城河（为什么不只是一个 `herdr-mcp` 壳）**：
1. **跨宿主无缝换端（Session Continuity）**：任务上下文、活动会话与事件时间线由本机单常驻 Daemon 托管；从 Codex 切到 DeepSeek Harness 或 Antigravity，只需 1 次工具调用即接回全部现场，无需复制聊天记录。
2. **语义压缩，极度省 Token（Noise → Signal）**：把底层管理器嘈杂的 ANSI 滚屏清洗、去重并提炼为结构化状态迁移与关键摘录，比直接喂原始终端输出节省 80%–90% 上下文 Token。
3. **跨后端统一抽象**：对上屏蔽 `herdr-core`、`herdr` TUI、`rex`（及未来 `tmux`/`cmux`/SSH 远端）协议差异，一套工具统一发现、启动、纠偏、观察和停止。
4. **高体验的异常与授权处理（Approval & Failure UX）**：工作 Agent 触发权限确认或报错时，既可在活跃对话中通过结构化事件卡处理，也可在对话空闲时通过 macOS 系统通知与本地 Web HUD（支持 `agent-bridge hud` 一键带令牌打开）秒级触达并安全处理。

---

## 2. 首版支持矩阵

| 层次 | 首版范围 | 接入原则 |
| :--- | :--- | :--- |
| **用户 Agent** | DeepSeek Harness (`dsh`)、Codex（Desktop/CLI）、Antigravity (`agy`/App) | **三端共用同一套本地 Streamable HTTP MCP 端点**（6 个精简工具，输入定义 `<1,000` tokens）与同名薄 CLI；同时为 `dsh` 提供可选零运行时依赖原生单空间工作台插件（`plugins/dsh-agent-bridge`，详见 [dsh-workbench-v2.md](dsh-workbench-v2.md)） |
| **下游管理器** | 核心：`herdr-core`、`herdr`（TUI）；兼容扩展：`rex` 及未来同类工具 | **路线 A**：完全由管理器托管工作 Agent 进程与 PTY，Bridge 不再自建 `node-worker` 包装层；用户随时可直接原生 `attach` |
| **工作 Agent** | `Agy`、`Codex`、`Grok` | 直接运行在管理器终端内；通过轻量声明式 `WorkerProfile` + 可选轻量 Hook 增强状态与审批识别，核心架构对工作端零硬编码分支 |

> **合规边界提醒**：`Agy` 作为工作端直接以交互终端方式运行在用户的 `herdr`/`rex` 窗格内，由用户本人调度，避免用第三方编排器违规封装其无头协议；使用个人订阅计划时仍遵守对应产品条款。

---

## 3. 核心交互与用户体验设计

### 3.1 实时双向通信（双通道，诚实应对宿主限制）

- **下半段（Bridge ↔ 管理器）**：真正毫秒级双向长连接（`events.subscribe` / `rex events --json` 推事件 + `send`/`keys`/`interrupt` 随时下发）。
- **上半段（用户 Agent ↔ Bridge）**：主流 MCP 宿主（`dsh`/`Codex`/`Antigravity`）是回合制对话客户端，空闲时 MCP Server 无法凭空唤醒新对话。因此采用**双通道**：
  1. **对话活跃态**：用户 Agent 调用 `bridge_watch` 阻塞等待，Bridge 收到下游事件后毫秒级唤醒返回，零轮询浪费（MCP Elicitation 交互表单与进度通知留作 v1.1 按需可选增强）。
  2. **对话空闲态**：Daemon 监听到 `needs_approval` / `needs_input` / `failed` 时，触发 **macOS 原生系统通知**（安装 `terminal-notifier` 时支持点击直开 Web HUD，否则回退 `osascript`），配合内置 **极简本地 Web HUD（`http://127.0.0.1:4792`，可执行 `agent-bridge hud` 一键免粘贴令牌打开）** 查看输出、批准/拒绝、回复提问、归档任务或复制原生接管命令。

### 3.2 特殊事件的高 UX 展示

| 事件类型 | 结构化事件卡字段 | 用户体验保障 |
| :--- | :--- | :--- |
| **授权请求 (`approval_required`)** | 工作端/目录、动作摘要、原始确认框关键 5–10 行、推荐选项（`approve_once` / `approve_session` / `deny`）、`screen_hash`、原生 `attach_cmd` | 审批提交时强制核对 `screen_hash` 未变；若屏幕已变或无法高置信度映射按键，**绝不盲打按键**，直接返回最新画面 + 一键回原生终端命令 |
| **失败与中断 (`failed`)** | 失败分类（`process_crashed` / `api_or_auth_error` / `manager_disconnected`）、退出码、清洗后最后 20 行关键错误、建议下一步（重试/纠偏/看完整日志/原生接管） | 避免只报「退出码 1」或倾倒 500 行乱码，让用户 Agent 能直接给出明确排障选项 |

### 3.3 中途切换用户 Agent 旅程

1. 用户在 **Codex** 说：“在 `/repo` 里让 `grok` 调研方案 A、让 `agy` 改模块 B”。Bridge 在 `herdr-core` 启动 2 个会话并建立 1 个 `Task`。
2. 离开对话后收到 macOS 通知：`agy` 请求运行测试命令 → 可直接在 Web HUD 点批准，或打开 **Antigravity** / **DeepSeek Harness** 空白对话问：“刚才 `/repo` 的两个任务进展如何？”
3. 新用户 Agent 调用 1 次 `bridge_status`，立即获得该 `Task` 的目标、最新交接摘要、两个活会话的实时状态及待办告警，无缝继续审批、纠偏或收尾。

---

## 4. 上游 MCP 工具契约（共 6 个，零底层事务原语）

不向模型暴露 `revision_digest`、`expected_reply_revision`、退出码 3 回查等底层概念。同名薄 CLI 复用同一接口：

| MCP 工具名 | 职责 | 关键参数与省 Token 设计 |
| :--- | :--- | :--- |
| `bridge_status` | 全局总览（换端首调） | 可选 `task_id` / `only_alerts`；返回紧凑状态表（活跃任务、会话状态、待审批/失败告警与上次交接摘要） |
| `bridge_start` | 发起工作会话 | `worker` (`codex`/`grok`/`agy`), `cwd`, `prompt`, 可选 `task_id`/`title`/`manager`；一句话直启，无需预写静态材料文件 |
| `bridge_send` | 发送多轮指令/纠偏 | `session_id`, `text`, 可选 `idempotency_key`；目标处于 `needs_approval` 时拒绝盲发文字并提示先处理审批 |
| `bridge_approve` | 响应授权/交互提示 | `session_id`, `decision` (`approve_once`/`approve_session`/`deny`/`custom_keys`), `expected_screen_hash` |
| `bridge_inspect` | 按需查看详细输出 | `session_id`, 可选 `lines`（默认 40）、`handoff_note`（更新任务交接摘要）、`task_status`（`active`/`paused`/`done` 归档任务）、`plan_nodes`（可选任务依赖 DAG 节点），或 `stop: true` 停止会话 |
| `bridge_watch` | 实时双向事件等待 | `session_id` 或 `task_id`, `timeout_sec`（默认 30，最大 120）；一旦触发 `needs_approval`/`needs_input`/`failed`/`idle`/`exited` 毫秒级返回事件卡 |
