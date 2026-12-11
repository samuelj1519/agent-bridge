# DSH 单空间多 Agent 工作台 v2 架构设计与实施计划

> **状态**：已通过独立非作者前审（DevNorm `formal` + `prior_review`: **APPROVE**，审阅会话 `ddf27d95`）  
> **基线提交**：`main@fb23508`（Phase 1 单空间工作台 + `herdr` Protocol 22 `ReadScreen` 修复 + TOCTOU 审批锁 + Codex 交互/OAuth 检测）  
> **适用原则**：Route A（进程/PTY 生命周期完全委托给 `herdr-core` / `herdr` / `rex`）、6 个 MCP 工具输入定义 `<1k` Token 预算、单文件 SQLite WAL 前向迁移、零重型前端框架。

---

## 1. 问题定义与减法核对（Subtraction First）

### 1.1 真实用户场景

Phase 1 已将 DSH 插件收敛为「**1 个 DSH 窗口 = 1 个 Space**」的单空间工作台，跑通了右侧栏实时看屏、OAuth 浏览器登录卡片和防误点审批。但在同一 Space 内并行驱动多个工作 Agent（如同时运行 `codex`、`agy`、`grok`）时，仍有 4 处核心体验缺口：

1. **终端缺乏色彩与并行全景**：当前仅支持单 Tab 纯文本看屏，丢失语法/Diff/错误高亮，无法在宽屏或全屏下同时观察本 Space 全部 Agent 终端。
2. **多 Agent 协作缺乏统一对话流**：各 Agent 各自为政，缺少类似群聊的按时间汇总流、`@agent` / `@all` 路由以及 Antigravity 风格的可折叠工作卡片（变更文件列表与可展开 Diff）。
3. **跨 Agent 依赖缺乏轻量全局进度视图**：不同用户开发习惯差异极大（有的有严格阶段，有的完全自由探索），缺乏既不强加流程模板、又能在存在明确依赖时自动浮现进度的轻量化视图。
4. **单文件手写 `React.createElement` 已接近维护上限**：Phase 1 的 `client.js` 已达 1,916 行，继续叠加群聊、Diff 卡片、ANSI 渲染、多窗 Grid 和 Mini-DAG 将导致状态耦合和回归风险陡增。

### 1.2 明确减法（不做清单）

为防止架构与复杂度反弹，v2 明确排除以下设计：

- **不引入** `xterm.js` / Canvas 终端模拟器，也**不在 Bridge 内自建 VT 光标布局模拟器**：本插件只做行导向 SGR 读屏渲染与高置信度按键注入，原生交互接管继续走 `attach_cmd`（严格守住 Route A）。
- **不引入** ComfyUI 自由连线编辑器、React Flow、Vite 或 Tailwind：不要求用户手动连线画图，不引入重型前端构建生态。
- **不做** 基于 TUI 终端输出正则抓屏的反推工具卡片：不同 CLI（`agy`/`codex`/`grok`）随时改版，只消费稳定数据源（Bridge 事件流 + 只读 `git status/diff` + 可选 `/hooks/event`）。
- **不强加** 固定开发流程模板（如强绑 Plan→Code→Test）：无依赖关系时 Mini-DAG 彻底隐藏（`0px`）。
- **不新增** 第 7 个 MCP 工具、不新增第三方 Go 依赖。

---

## 2. 关键架构决策与方案对比

以下决策均已在前期讨论中确认，并对比至少 2 个真实备选方案：

| 决策域 | 选定方案 | 备选方案与否决理由 | 批准状态 |
| :--- | :--- | :--- | :--- |
| **前端工程化** | **方案 B：`plugins/dsh-agent-bridge/src/` (TypeScript + JSX) + 仅 dev 依赖 `esbuild` 编译为单文件提交的 `client.js`（外部化 `react`）** | 1. 方案 A（继续手写无构建 `h(...)` JS）：超过 2,000 行后难以维护且无静态类型约束。<br>2. 方案 C（Vite + Tailwind + xterm.js + React Flow）：构建链和产物体积过重，与 DSH 原生插件轻量化定位冲突。 | 用户已明确批准方案 B |
| **彩色终端渲染** | **Go `manager.ANSIReader` 可选接口 + 自研 ~120 行 SGR ANSI→React 渲染器 + 非 ANSI 后端语义高亮降级** | `xterm.js`（~300KB+，需同步行列宽与光标定位，在多窗 Grid 下内存和重绘开销过大，且违背 Route A 只读预览定位）。 | 用户已确认 |
| **工作卡片数据源** | **稳定源驱动：SQLite `events` 群聊流 + 只读 `GET /api/space/git`（`status/diff`）+ 可选 `/hooks/event` 富化** | 正则抓取 TUI 屏幕反推 Read/Edit/Bash 卡片（极脆、跨版本/跨 Agent 必然大面积误报）。 | 用户已确认 |
| **流程与进度视图** | **流程无关的 AI 涌现式 Mini-DAG（仅在存在 `depends_on` 依赖时自动出现，否则 `0px` 隐藏）** | 1. 固定 SDLC 阶段条（与无固定流程用户冲突）。<br>2. ComfyUI 可拖拽画布（用户多一步画图负担，屏幕利用率低）。 | 用户已确认 |

### 2.1 前提事实核验（基于本机实测与当前代码）

- **DSH 插件加载契约**：`plugins/dsh-agent-bridge/client.js` 通过 `window.__ModuleLoader__.load({ id: '@local/dsh-agent-bridge', factory(require) { ... } })` 注入，只依赖 `require('react')`，且**必须返回 `{ inject: ['slots', 'connection', 'sidebarRightTabs', 'sidebarRight'], apply(ctx) { ... } }`**（缺少 `inject` 将导致 Cordis 不注入槽位与侧栏服务而静默失效）。
- **DSH 通信与鉴权契约**：沿用 `ctx.connection.fetch.register` 精确路由 `/api/agent-bridge/rpc` 与 `/api/agent-bridge/events`（Web + Electron Desktop IPC 通用，强制 `peer.principal.kind === 'owner'`，严禁使用 `ctx.connection.rpc.intercept('/api', ...)` 覆盖 `typertGateway`）。
- **审批 TOCTOU 指纹契约**：`internal/mcpserver/hub.go` 中 `Hub.Approve` 与 `Hub.Inspect` 统一使用 `canonicalScreenHash(cleanedText)`（严格为规范清洗后的**最后 25 行** `worker.TailLines(text, 25)` 的 SHA-256 前 8 字节），绝非任意行数的整屏哈希。
- **下游管理器实测 ANSI 能力与边界**：
  - `herdr 0.9.5`：`agent.read` 传 `"format": "ansi"` 返回真实 256 色 SGR ANSI（位于 `result.read.text`，fallback `result.text`）；仅设 `strip_ansi: false` 不会输出 ANSI。若遇到旧版或不支持 `format: "ansi"` 返回 RPC 错误，自动回退 `ReadScreen`（`ANSI: false`）。
  - `rex 1.0.1`：`rex capture` 无 `--lines` 参数且默认最多导出 64 MiB 滚动缓冲；`--format=vt` 输出包含完整 VT 控制序列（光标移动/清屏），而 `ReadScreen`（供 `Hub.Approve`）使用 `--format=text`。因此 Slice 2A 中必须先实测 `rex capture --format=vt` 在真实 TUI 块上剥离非 SGR 序列后是否与 `--format=text` 保持 `canonicalScreenHash` 一致：**若包含光标布局控制序列导致不一致，则保持 `rex` 走 `ReadScreen`（`ANSI: false` + 语义高亮降级），绝不在 Bridge 中引入 VT 终端模拟器**；同时对 `rex` 捕获增加输出缓冲上限防护，避免批量轮询时高内存占用。
  - `herdr-core 0.1.20`：`terminal.read` 仅返回纯文本，客户端自动降级为轻量语义高亮。
- **Go 质量检查脚本**：`tools/check/main.go` 当前跳过 `.*`、`artifacts`、`vendor`，**未跳过 `node_modules`**；Slice 0 需同步在 `tools/check/main.go` 跳过 `node_modules`，防止本地安装前端开发依赖后被 Go 检查器扫描。
- **运行环境**：Go `1.27.4`、`go-sdk v1.9.1`、`jsonschema-go v0.4.3`、Node `v26.13.1`、npm `11.20.0`。

---

## 3. 系统架构与接口契约

```mermaid
flowchart LR
    subgraph DSHClient["DSH Client UI (client.js <- esbuild <- src/*.tsx)"]
        DAG["Mini-DAG 阶段条<br/>(无依赖时 0px 隐藏)"]
        CHAT["群聊工作流视图<br/>(Space Feed + Git Diff 卡片 + @agent/@all)"]
        TERM["彩色终端视图<br/>(单窗 Tab / 全屏 Grid + SGR 渲染)"]
    end

    subgraph DSHHost["DSH Host 插件 (plugins/dsh-agent-bridge/index.js)"]
        RPC["/api/agent-bridge/rpc<br/>/api/agent-bridge/events<br/>(Owner Peer + Space CWD 绑定)"]
    end

    subgraph Daemon["agent-bridge Go Daemon (127.0.0.1 + Bearer + LocalhostGuard)"]
        HUD["internal/hud<br/>/api/inspect (HUD DTO)<br/>/api/inspect/batch<br/>/api/space/feed<br/>/api/space/git<br/>/api/task/plan"]
        HUB["internal/mcpserver Hub<br/>(单会话审批锁 + 单任务计划锁 + 6 MCP Tools)"]
        DB["internal/store<br/>SQLite WAL (user_version=1)<br/>tasks.plan_json"]
        ADP["internal/manager<br/>Adapter + optional ANSIReader"]
    end

    DSHClient <-->|"DSH Fetch/SSE"| RPC
    RPC <-->|"Loopback HTTP + Bearer"| HUD
    HUD <--> HUB
    HUB <--> DB
    HUB <--> ADP
    HUD -.->|"只读 exec git (2s timeout, --no-ext-diff)"| GIT["Workspace Git Repo"]
```

### 3.1 前端工程化契约（方案 B，Slice 0）

目录结构（全部收口在 `plugins/dsh-agent-bridge/`）：

```text
plugins/dsh-agent-bridge/
├── package.json              # 新增 devDependencies: esbuild, typescript, @types/react; scripts: build, typecheck, test, check:build
├── tsconfig.json             # strict: true, noEmit: true, jsx: "react", module: "ESNext", moduleResolution: "bundler",
│                             # esModuleInterop: true, allowImportingTsExtensions: true, lib: ["ES2022","DOM","DOM.Iterable"]
├── scripts/build-client.mjs  # esbuild CJS 打包并包裹 window.__ModuleLoader__.load(...) -> client.js（支持 --check 防漂移）
├── src/
│   ├── entry.tsx             # 导出 inject = ['slots','connection','sidebarRightTabs','sidebarRight'] 与 apply(ctx)
│   ├── store.ts              # Space 状态机、SSE 订阅、TOCTOU 审批 hash 锁定、可见性节流
│   ├── styles.ts             # 注入单一样式标签（遵循 --dsw-alias-* token 与明暗主题）
│   ├── types.ts              # 与 Go Daemon / DSH RPC 对齐的共享 TS 类型
│   ├── ansi.ts               # 纯函数：SGR ANSI 解析器（含冒号与分号格式）+ 16/256/TrueColor 调色板 + 语义高亮 (2A)
│   ├── TerminalView.tsx      # 彩色终端单窗 + 宽屏/全屏 Grid 并排视图 (2A)
│   ├── ChatView.tsx          # Space 群聊流 + 连续步骤折叠 + @agent/@all 输入框 (2B)
│   ├── GitDiffCard.tsx       # 变更文件列表 + 轻量 Unified Diff 着色卡片 (2B)
│   ├── dag.ts                # 纯函数：Kahn 拓扑分层与环检测（可被 index.test.mjs 直接 import 单测）(2C)
│   ├── MiniDag.tsx           # Mini-DAG SVG 渲染 + 多任务选择 + 点击联动与手动覆盖 (2C)
│   ├── ApprovalCard.tsx      # 独立复用的 TOCTOU 审批卡片与 OAuth 登录卡片
│   └── ToolViews.tsx         # 6 个 MCP 工具内联渲染卡片
├── client.js                 # 编译产物（提交入库，确保 dsh plugin add 零构建即装即用）
├── index.js                  # DSH Host 插件（ESM，零第三方运行依赖）
└── index.test.mjs            # Node 内置测试（零 npm 依赖：覆盖 Host + client.js 装载与 inject/apply 契约 + 纯函数）
```

**包装器与构建约束**：
- 所有 `src/*.tsx` 统一采用 `import * as React from 'react';` 约定，配合 `esbuild` classic JSX 变换（`jsx: 'transform'`、`jsxFactory: 'React.createElement'`、`jsxFragment: 'React.Fragment'`、`external: ['react']`、`format: 'cjs'`、`platform: 'browser'`、`target: 'es2022'`），**完全不依赖 `react/jsx-runtime`**，避免 CJS/ESM `.default` 互操作差异。
- `scripts/build-client.mjs` 先在内存中构建，再原子写入 `client.js`（失败绝不破坏旧产物）；`'use strict';` 必须置于 `factory(require)` 首行：
  ```js
  /* Auto-generated by scripts/build-client.mjs — do not edit directly. */
  window.__ModuleLoader__.load({
    id: '@local/dsh-agent-bridge',
    factory(require) {
      'use strict';
      var module = { exports: {} };
      var exports = module.exports;
      /* <esbuild cjs output> */
      return module.exports;
    },
  });
  ```
- 仓库根 `.gitignore` 增加 `node_modules/`，`tools/check/main.go` 跳过 `node_modules` 目录；同时**提交** `plugins/dsh-agent-bridge/client.js` 与 `plugins/dsh-agent-bridge/package-lock.json`：
  - 用户执行 `dsh plugin add ./plugins/dsh-agent-bridge` 无需安装任何 npm 依赖。
  - `node --test plugins/dsh-agent-bridge/index.test.mjs` 保持零 npm 依赖可随时运行：加载并执行 `registered.factory(stubRequire)`，断言 `mod.inject` 精确包含 `['slots', 'connection', 'sidebarRightTabs', 'sidebarRight']` 且 `typeof mod.apply === 'function'`，并通过 Node 26 原生 TS type-stripping 直接导入无副作用纯模块（`src/ansi.ts`、`src/dag.ts` 等，纯模块内部相对导入使用显式 `.ts` 扩展名或保持自包含）。
  - 产物防漂移校验通过显式命令 `npm run check:build`（`node scripts/build-client.mjs --check`）在开发与门禁阶段执行，不让 `node --test` 依赖 `node_modules`。
- **无自动安装约束**（遵循 DevNorm `implement` 卡）：运行时绝不自动执行 `npm install`；`esbuild`/`typescript`/`@types/react` 仅在开发构建时显式安装一次并锁定 `package-lock.json`。

---

### 3.2 Phase 2A：彩色终端与多窗并排契约

#### 3.2.1 Go `manager.ANSIReader` 可选接口与 `worker.SanitizeANSI`

在 `internal/manager/manager.go` 保持现有 8 方法 `Adapter` 不变，新增可选接口：

```go
// ANSIReader is optionally implemented by adapters that can capture line-oriented SGR ANSI sequences.
type ANSIReader interface {
    ReadScreenANSI(ctx context.Context, sess Session, lines int) (ScreenSnapshot, error)
}
```

扩展 `ScreenSnapshot`（向后兼容）：
- `Text string`：规范清洗后的纯文本（供 `canonicalScreenHash`、审批检测、`ExtractProgressLine` 使用）。
- `ScreenHash string`：适配器可填默认值，但 **Hub/HUD/Batch 对外返回的 `screen_hash` 永远统一由 `canonicalScreenHash(snap.Text)`（严格取最后 25 行纯文本）计算**，确保与 `Hub.Approve` 100% 一致，绝不因 `lines=45` 或是否开启 ANSI 产生漂移。
- `ANSIText string`：经 `worker.SanitizeANSI(raw, lines)` 清洗后的 SGR 彩色文本（仅当 `ANSI == true` 时非空）。
- `ANSI bool`：标识是否包含原生终端 SGR 序列。

新增并加固 `internal/worker` 的 ANSI 清洗函数：
1. **升级 `CleanScreen` 的正则覆盖范围**（修复既有缺口）：
   - 将 `csiPattern` 扩展为完整 ECMA-48 参数字符集 `\x1b\[[0-9:;<=>?]*[ -/]*[@-~]`（覆盖 ITU T.416 冒号 SGR 如 `38:2::r:g:b`、`4:3` 与 Kitty 键盘序列 `<=>`）；
   - 增加 DCS/APC/PM/SOS 字符串剥离（`\x1b[PX^_][^\x1b]*(?:\x1b\\|\x07)`）。
2. **新增 `worker.SanitizeANSI(raw string, maxLines int) string`**：
   - 仅保留标准 SGR 序列（`ESC [ [0-9;:]* m`），剥离全部 OSC（含超链接/窗口标题）、非 `m` CSI、DCS/APC/PM/SOS、BEL、NUL 等控制符；
   - 逐行处理 `\r` 覆写与尾部 `maxLines` 截取时，维护当前活跃 SGR 状态并在每行开头重放或按行正确闭合（避免 `\r` 或切分丢失样式或跨行串色）；
   - 单行上限 4 KiB、总长上限 128 KiB：**严格按 UTF-8 rune 与完整 SGR 序列边界截断**（绝不截断半个多字节字符或半段 `\x1b[38;...` 序列），触发截断时追加 `\x1b[0m`。

各后端实现：
- `internal/manager/herdr`：实现 `ReadScreenANSI`，调用 `agent.read` 传 `{"target": sess.NativeID, "source": "recent", "lines": lines, "format": "ansi"}`；若返回 RPC 错误则自动回退 `ReadScreen`（`ANSI: false`）。成功时分别由同一份原始 `rawText` 生成 `ANSIText = worker.SanitizeANSI(rawText, lines)` 与 `Text = worker.CleanScreen(rawText, lines)`，单测强制校验 `canonicalScreenHash(ReadScreenANSI.Text) == canonicalScreenHash(ReadScreen.Text)`。
- `internal/manager/rex`：先用本机真实 TUI 块验证 `rex capture --format=vt` 剥离非 SGR 序列后是否与 `--format=text` 保持行布局及 `canonicalScreenHash` 一致；若 `--format=vt` 含光标布局指令破坏一致性，则 `rex` **不实现 `ANSIReader`**，继续走 `--format=text` + 客户端语义高亮（零 VT 模拟器蔓延）。无论哪种模式，均对 `rex capture` 输出做有界读取/尾部截断，避免 64 MiB 滚动缓冲在批量轮询下造成内存峰值。
- `internal/manager/herdrcore`：不实现 `ANSIReader`，`Hub` 自动回退 `ReadScreen`（`ANSI: false`）。

#### 3.2.2 后端 HTTP 与 DSH RPC 契约（零 MCP Schema 泄漏）

1. **隔离 MCP 结构体，扩展 HUD 路由 `POST /api/inspect`**：
   - **绝不向 MCP `InspectInput` / `InspectOutput` 添加 `ansi` / `ansi_screen` / `render_hash` 字段**（`go-sdk` 会自动将导出字段编入 `inputSchema` / `outputSchema`）。
   - 在 `internal/hud` 定义专用请求/响应 DTO（嵌套或调用 `hub.InspectScreen(ctx, in, ansi)`），在 HUD 请求携带 `ansi: true` 时返回 `ansi_screen`、`ansi` 与 `render_hash`。
2. **`render_hash` 独立计算规则（严禁回退 25 行 `screen_hash`）**：
   - `render_hash = manager.HashScreen(fmt.Sprintf("%t:%d\n%s", isANSI, lines, renderedPayload))`，其中 `renderedPayload` 为客户端本次实际用于渲染的文本（`ANSIText` 当 `isANSI==true`，否则为全量 `lines` 的 `Text`）。
   - 这样即使 `herdr-core` 或 `ansi: false` 下前 20 行滚动变化，或客户端调整 `lines` 从 45→80，`render_hash` 也会精确变化，绝不误判 `unchanged: true`。
3. **新增 `POST /api/inspect/batch`**（仅 HUD/插件 HTTP 路由，不增加 MCP 工具）：
   - 请求：
     ```json
     {
       "session_ids": ["s-aaa", "s-bbb"],
       "lines": 45,
       "ansi": true,
       "known_hashes": { "s-aaa": "render_hash_1" }
     }
     ```
   - 边界与一致性规则：
     - 空 `session_ids` 返回 `200 {"items": []}`；对 `session_ids` 去重后再校验，去重后 `> 8` 返回 `400`；`lines` 钳位 `[10, 120]`（默认 `45`）；
     - 并发读取上界 `4` goroutine，单会话超时 `2s`；
     - 每个成功项始终返回最新的 `screen_hash`（25 行规范哈希）、`render_hash`、`state`、`progress`、`alert`（若有活跃告警）；
     - 仅当 `known_hashes[id] == render_hash` **且当前无活跃 `alert`** 时，返回 `unchanged: true` 并省略 `screen`/`ansi_screen` 正文（确保 Hook 触发 `needs_approval` 但屏幕未变时仍能及时送达告警卡片）；
     - 单会话失败不拖垮整批，该项返回 `{ "session_id": id, "error": "..." }`。
4. **DSH Host RPC**：在 `index.js` 增加 `agentBridge/inspectBatch`，同步用每项的 25 行 `screen_hash` 更新 `observedHashes`。

#### 3.2.3 客户端 ANSI 渲染与多窗 Grid

- `src/ansi.ts`（纯 TS 模块，可由 `node --test` 直接单测）：
  - 完整 SGR 状态机：支持 `0` 重置、`1/2/3/4/9/22/23/24/29` 样式、`30-37/90-97` 前景、`40-47/100-107` 背景、`39/49` 默认色，**同时支持分号与冒号格式**（`38;5;n` / `38:5:n`、`38;2;r;g;b` / `38:2::r:g:b`、`48;...` / `48:...`、`4:3` 下划线子参数）；未知参数静默忽略不崩。
  - 检测 `document.body.hasAttribute('data-ds-dark-theme')`（并监听 `MutationObserver`），为浅色/深色主题提供两套独立 16 色 ANSI 调色板，保证正文对比度 `>= 4.5:1`（WCAG 2.2 AA）。
  - 当 `ansi === false` 时启用确定性单行语义着色（`+`/`-`/`@@` Diff 行、`error`/`FAIL`/`panic`、`PASS`/`ok`、`$`/`❯` 提示符、`path:line`）。
- `src/TerminalView.tsx`：
  - 顶部模式切换：`[对话 | 终端]`；终端视图内提供 `[单窗 | 全部并排]` 切换；
  - 基于 `ResizeObserver`：当容器宽度 `< 760px` 时自动回落单窗并提示「拉宽右侧栏或点击全屏可并排查看」，杜绝横向溢出与不可读窄列；
  - 并排 Grid：`grid-template-columns: repeat(auto-fit, minmax(380px, 1fr))`；默认最多展开 4 个活跃终端，其余 `idle`/`exited` 窗格折叠为顶部状态胶囊，点击置顶展开；
  - 每个窗格卡片包含：状态圆点 + `worker@manager` + 快捷审批浮条（复用 `ApprovalCard`，遵守 hash 锁定）+ 彩色终端视口 + 单窗快捷输入框；
  - **轮询背压**：`document.hidden === true` 或右侧栏关闭时暂停 `inspectBatch` 轮询，仅保留 SSE 轻量通知；用户切回页面立即触发一次增量刷新。

---

### 3.3 Phase 2B：单空间群聊、`@agent` 路由与稳定源 Antigravity 卡片

#### 3.3.1 后端 API 契约

1. **新增 `GET /api/space/feed`**（`?cwd=<abs>&since=<seq>&limit=<n>&task_ids=<csv>&session_ids=<csv>`）：
   - 校验：`cwd` 必填且 `filepath.IsAbs(cwd)`，`limit` 钳位 `[1, 200]`（默认 `80`）。
   - 路径归一化：Go 侧 `matchesWorkspacePath` 在比对前尝试 `filepath.EvalSymlinks`（处理 macOS `/var` ↔ `/private/var`），路径已不存在时回退 `filepath.Clean` 词法比对。
   - **分页与空集语义（`store.ListSpaceEvents`）**：
     - 收集属于本 Space 的 `sessionIDs`（按 `matchesWorkspacePath(s.Cwd, cwd)` ∪ 请求传入的 `session_ids`）与 `taskIDs`（按 `matchesWorkspacePath(t.WorkspaceDir, cwd)` ∪ 请求传入的 `task_ids`）；
     - 若 `sessionIDs` 与 `taskIDs` **均为空**，直接短路返回 `nil, nil`（绝不生成非法 SQL `IN ()`）；
     - **`afterSeq == 0`（首次加载）**：镜像 `store.ListSessionEvents`，先 `ORDER BY seq DESC LIMIT ?` 取**最新** `limit` 条，再外层 `ORDER BY seq ASC` 按时间正序返回；
     - **`afterSeq > 0`（增量拉取）**：`WHERE seq > ? ORDER BY seq ASC LIMIT ?`；
     - **`max_seq` 不变式**：结果非空时取末条 `seq`；结果为空时，若 `afterSeq > 0` 返回 `afterSeq`，若 `afterSeq == 0` 返回 `store.MaxEventSeq(ctx)`（确保客户端游标永不回退为 `0`）。
   - **事件类型对齐与补齐**：
     - `Hub.Send` 当前落库 `Kind: "user_sent"`（`payload: {"text": ...}`）：保持该 Kind 不变，同时在 `Hub.Send` 成功后补充 `h.broadcast(Signal{...})` 唤醒 SSE，并在 feed 映射为 `kind: "user_prompt"`（摘要按 UTF-8 `[]rune` 截断至 500 字符）；
     - `Hub.Inspect` 写入非空 `HandoffNote` 时，补充落库 `Kind: "handoff"` 事件并广播 SSE，在 feed 映射为 `kind: "handoff"`；
     - `IngestHookEvent` 兼容现有 `hook_<state>`，同时支持可选 `tool_name`（如 `read`/`edit`/`bash`/`test`）与 `files`（`[]string`，最多 20 项）：当请求仅上报 `tool_name` 且未提供 `state` 时，仅记录 `Kind: "hook_tool"` 事件并广播进度，**绝不覆写当前会话的 `needs_approval` 状态**；feed 映射为 `hook_tool`（有 `tool_name`）或 `hook_state`。
     - 响应结构：
       ```json
       {
         "items": [
           {
             "seq": 142,
             "kind": "user_prompt | approval_resolved | state_changed | hook_tool | hook_state | session_started | handoff",
             "session_id": "s-abc",
             "task_id": "t-1",
             "worker": "codex",
             "manager": "herdr",
             "title": "codex-backend",
             "state": "working",
             "summary": "Edit internal/hud/hud.go",
             "tool_name": "edit",
             "files": ["internal/hud/hud.go"],
             "detail": "...",
             "created_at": 1765432100000
           }
         ],
         "max_seq": 142
       }
       ```
2. **新增只读 `GET /api/space/git`**（`?cwd=<abs>` 与 `?cwd=<abs>&file=<rel>`）：
   - **信任边界与安全护栏（强制执行）**：
     1. **双层鉴权与作用域绑定**：
        - DSH Host 侧（`index.js` `agentBridge/spaceGit`）：强制验证 `peer.principal.kind === 'owner'`，并且**强制校验请求 `cwd` 匹配当前 DSH 会话工作区**（优先读取 `agentsSvc?.get?.(dshSessionId)?.session?.meta?.cwd` 或已绑定的 `watch.getPolicy(dshSid).cwd`），拒绝跨目录探测。
        - Go Daemon 侧（`internal/hud`）：挂载在 `LocalhostGuard` + `Bearer` 鉴权之后（本机单用户信任模型），校验 `cwd` 必须为绝对路径、`os.Stat` 为目录并 `EvalSymlinks`。
     2. **防 `.git/config` RCE 与挂起**：所有 `git` 子进程均通过 `exec.CommandContext`（超时 `2s`）直接传参（严禁 shell），固定注入 `GIT_TERMINAL_PROMPT=0`，并强制携带：
        `-c core.fsmonitor=false -c core.quotepath=false -c diff.external= --no-ext-diff --no-textconv`（其中 `--no-ext-diff --no-textconv` 置于 `diff` 子命令后）。超时错误显式映射为 **HTTP `504`**（绕过 `writeJSON` 默认的 `400`）。
     3. **仓库探测**：运行 `git -C <cwd> rev-parse --show-toplevel`；非 Git 目录返回 HTTP `200 {"is_git": false}`（前端静默隐藏卡片）；成功时对 `repoRoot` 执行 `EvalSymlinks`。
     4. **列表模式（无 `file`）**：
        - 使用 NUL 分隔解析 `git -C <repoRoot> status --porcelain=v1 -z -uall`（上限 200 文件，精确处理含空格、中文及重命名 `R old\0new` 路径）；
        - 检测是否有 `HEAD`（`git -C <repoRoot> rev-parse --verify HEAD`）：有 `HEAD` 时运行 `git -C <repoRoot> diff --numstat -z --no-ext-diff --no-textconv HEAD`，无 `HEAD`（初始仓库）时合并 `--cached` 与工作区 `git diff --numstat -z`；
        - 返回 `{ "is_git": true, "branch": "...", "dirty_count": 3, "files": [{ "path": "...", "status": "M|A|D|R|??", "added": 42, "removed": 5 }], "truncated": false }`（未跟踪 `??` 文件返回 `status: "??", added: 0, removed: 0`，前端渲染 `new` 徽章而非误导性 `(+0 / -0)`）。
     5. **单文件 Diff 模式（带 `file=<rel>`）**：
        - **防 `.gitignore` 敏感文件泄露**：先获取当前 `git status --porcelain=v1 -z -uall` 变更集合，**仅允许查询集合中存在的脏/未跟踪文件**；任何被 `.gitignore` 忽略（如 `.env`、`*.pem`）或未修改文件一律返回 `400/403` 拒绝！
        - **路径与符号链接安全校验**：
          - 禁止空串、绝对路径、含 `\x00`；
          - 计算 `cleaned := filepath.Clean(file)`、`target := filepath.Join(repoRoot, cleaned)`、`rel, err := filepath.Rel(repoRoot, target)`，拒绝 `rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator))`（正确放行合法文件名如 `..foo`）；
          - 调用 `os.Lstat(target)`：
            - 若文件存在：未跟踪文件（`??`）要求 `info.Mode().IsRegular()`（拒绝符号链接与 FIFO，防止逃逸 `repoRoot` 或阻塞 2s）；若为符号链接且属已跟踪文件，由 `git diff` 安全展示链接目标文本变更而非解引用外部文件；
            - 若返回 `os.ErrNotExist`（已删除的已跟踪文件 `D`）：校验其最近存在的祖先目录 `EvalSymlinks` 仍在 `repoRoot` 内，仅允许走已跟踪 `git diff` 路径（不调用 `EvalSymlinks(target)`，彻底避免已删文件报错）。
        - **命令执行与退出码处理**：
          - 已跟踪文件：有 `HEAD` 用 `git -C <repoRoot> diff --no-ext-diff --no-textconv HEAD -- <cleaned>`；无 `HEAD` 回退 `git diff --cached -- <cleaned>`（若空则 `git diff -- <cleaned>`）；
          - 未跟踪普通文件（`??`）：运行 `git -C <repoRoot> diff --no-index --no-ext-diff --no-textconv -- /dev/null <target>`，**显式将退出码 `0` 和 `1` 均视为成功**（`git diff --no-index` 对非空文件固定返回 `1`），退出码 `>= 2` 或超时视为错误；
          - 输出硬上限：**300 行或 64 KiB**（按 rune/行截断），超出设 `truncated: true`；检测 `Binary files ... differ` 或 NUL 字节返回 `binary: true`。
3. **DSH Host RPC**：在 `index.js` 新增 `agentBridge/spaceFeed`（自动附加 `dshSessionId` 对应的 `ownedTaskIds` 与 `ownedSessionIds`）与 `agentBridge/spaceGit`（强制校验 `cwd` 归属当前 DSH 会话工作区）。

#### 3.3.2 群聊交互与 `@agent` / `@all` 路由规则

- **连续步骤折叠（Antigravity 风格）**：同一 `session_id` 在同一轮次内连续产生的 `state_changed(working)`/`hook_tool` 事件自动折叠为 1 张可展开步骤卡；`user_prompt`、`needs_approval`、`failed`、`handoff`、`idle` 独立成气泡展示。
- **Git 变更卡片（`GitDiffCard.tsx`）**：
  - 有变更时展示折叠摘要条（`工作区变更 · 3 files (+84 / -12)`），无变更或 `is_git: false` 时安静隐藏；
  - 未跟踪文件显示 `new` 标签；点击单文件按需拉取 `agentBridge/spaceGit({ cwd, file })`，以 ~60 行 Unified Diff 着色器展示（深浅色对比度 `>= 4.5:1`）。
- **`@agent` / `@all` 输入路由**：
  - 输入 `@` 弹出本 Space 存活 Agent 补全菜单（`@all`、`@<title>`、`@<worker>`、`@<shortId>`）；
  - **同名 Worker 消歧**：若本 Space 仅有 1 个 `codex`，`@codex` 直接路由给它；若存在多个同名 `codex`，输入框显式提示歧义（要求从补全选择 `@<title>` / `@<shortId>` 或显式使用 `@all`），**绝不静默任选其一**；
  - 未显式 `@` 时路由至当前焦点 Agent，并在输入框上方清晰标注「发送给：`codex@herdr (s-xxxx)`」；
  - **`@all` 安全分发规则**：
    - 基于最新 `Status` 快照（含屏幕检测出的 `DetectInteractiveState` `needs_approval`）筛选，仅向处于 `working` 或 `idle` 的会话发送；
    - 自动跳过 `needs_approval`、`needs_input`、`failed`、`exited` 会话，**绝不向待审批会话盲发文本**；
    - 为每次 `@all` 生成 `batchId`，逐会话构造 `idempotency_key = "dsh:" + batchId + ":" + sessionId` 投递；
    - 发送完成后以系统回执气泡展示成功/跳过/失败明细；若全部失败，保留输入框原文不清空。

---

### 3.4 Phase 2C：流程无关的 AI 涌现式 Mini-DAG

#### 3.4.1 SQLite 前向迁移（`PRAGMA user_version = 1`）

在 `internal/store/store.go` 的 `Open()` 中（`SetMaxOpenConns(1)` 之后）执行确定性前向迁移：

```sql
-- 当 PRAGMA user_version < 1 时在单一事务中执行：
-- 1. 查询 PRAGMA table_info(tasks) 确认是否已存在 plan_json 列（幂等防护）
-- 2. 若不存在则执行：
ALTER TABLE tasks ADD COLUMN plan_json TEXT NOT NULL DEFAULT '';
-- 3. 设置：
PRAGMA user_version = 1;
```

- **兼容性与恢复**：旧库无缝平滑升级，原有记录 `plan_json = ''`；迁移失败时事务回滚且 `Open()` 返回显式错误（绝不静默进入半迁移状态）。

#### 3.4.2 数据结构与并发安全校验

```go
// PlanNode describes one optional dependency node in a task's emergent execution graph.
type PlanNode struct {
    ID        string   `json:"id"`
    Label     string   `json:"label"`
    Status    string   `json:"status,omitempty"`     // pending (default) | running | done | failed | skipped
    SessionID string   `json:"session_id,omitempty"` // optional bound Bridge session ID
    DependsOn []string `json:"depends_on,omitempty"` // upstream node IDs
}
```

> **关键契约**：`Status` 必须带 `omitempty`，确保 `jsonschema-go` 不会将其列入 JSON Schema `required`，从而允许 MCP 调用方省略 `status` 并由服务端默认填充为 `pending`。

**服务端单写者与校验（`Hub.UpdateTaskPlan` / `Hub.PatchTaskPlanNode`）**：
1. 在 `Hub` 维护按 `task_id` 粒度的 `taskLocks map[string]*sync.Mutex`，序列化 AI 全量写入与人类单节点状态覆盖，防止并发写丢更新；
2. 节点数 `0 <= len(nodes) <= 24`（`[]` 表示清空计划图）；
3. 每个 `ID` 非空、唯一且符合 `[a-zA-Z0-9_-]{1,32}`，`Label` 非空（上限 64 rune）；
4. `Status` 缺省补为 `"pending"`，否则必须属于 `{pending, running, done, failed, skipped}`；
5. `DependsOn` 仅允许引用同列表内已存在的 `ID`，禁止自环；
6. 服务端运行 **Kahn 拓扑排序判环**：存在环时返回 `400`（`plan_nodes contains a dependency cycle`）拒绝落库；
7. 写入成功后广播任务级 SSE `Signal`（携带 `TaskID`、`SessionID` 留空且加 `omitempty`，使 `WatchCoordinator` 自动忽略不触发 LLM 唤醒，同时驱动 DSH Client SSE 实时刷新 Mini-DAG），保证多窗口同步。

#### 3.4.3 MCP 契约与 `<1k` Token 预算控制

- **保持 6 个 MCP 工具不变**（不新增 `bridge_plan`）。
- `InspectInput` 增加可选字段：
  ```go
  PlanNodes *[]PlanNode `json:"plan_nodes,omitempty" jsonschema:"optional task DAG nodes"`
  ```
  使用指针 `*[]PlanNode` 精确区分三种语义：
  - 未传（`nil`）：保留任务现有计划图不变；
  - 传入空数组（`&[]PlanNode{}`）：清空任务计划图；
  - 传入非空节点：校验判环后替换任务计划图。
- **未绑定会话与已关闭终端行为**：在 `Hub.Inspect` 中若传入 `plan_nodes` 但 `sess.TaskID == ""`，返回与 `task_status` 一致的显式错误（`session is not bound to a task`）；写入成功后置 `savedTaskMeta = true`，确保已关闭终端仍可更新/收尾计划图。
- `TaskSummary` 增加 `PlanNodes []PlanNode \`json:"plan_nodes,omitempty"\``：当 `plan_json` 为空时完全省略，日常零响应 Token 增量。
- 新增 `POST /api/task/plan`（HUD/DSH 插件专用）：
  - 支持两种原子操作：
    1. 单节点状态补丁：`{ "task_id": "t-1", "node_id": "n2", "status": "skipped" }`（在 `taskLock` 内读改写，绝不与 AI 全量更新冲突丢节点）；
    2. 整体替换/清空：`{ "task_id": "t-1", "plan_nodes": [...] }`。
- **精确可验证的 MCP `<1k` Token 预算门禁**：
  - 实测当前 `go-sdk v1.9.1` 6 个工具的 LLM 输入定义（`name + description + inputSchema`）约 3,620 字符（~905 Token）。
  - Slice 2C 同步精简 `StartInput` / `InspectInput` / `StatusInput` 的冗余描述文本，使新增 `plan_nodes` 后，通过真实 MCP `tools/list` 读取到的 6 个工具的 `name + description + inputSchema` 总长度严格满足：**工具数 `== 6` 且 `len(inputDefsJSON) < 3600` 字符（`< 900` 估算 Token，留足余量 `< 1000`）**。

#### 3.4.4 Mini-DAG 呈现与涌现规则（`src/dag.ts` + `src/MiniDag.tsx`）

- **自动显隐（流程无关核心）**：
  - 仅检查当前活跃 DAG 任务；若当前 Space 存在多个带 DAG 的活跃任务，优先展示当前焦点 Agent 所属任务的 DAG，并在左侧提供紧凑任务切换胶囊；
  - 若节点数为 `0` 或**不存在任何 `depends_on` 边**（纯自由探索 / 单步任务），组件返回 `null`（**高度严格 `0px`**，零视觉打扰）；
  - 仅当至少存在 1 条有效 `depends_on` 边时，在工作台顶部自动浮现紧凑流向图（高度 `<= 64px`，可横向滚动，带「折叠」按钮）。
- **状态实时映射**：若节点绑定了 `session_id` 且节点自身未被人工标为 `done`/`skipped`，其展示态自动与该会话实时态对齐（`working`→蓝点、`needs_approval`/`needs_input`→黄点、`failed`→红点、`idle`/`exited`→沿用节点声明状态）。
- **交互联动**：点击节点定位到绑定的 Agent；节点操作菜单提供可逆的 `标记完成` / `跳过此步` / `恢复待办`（走原子单节点补丁 `POST /api/task/plan`）。

---

## 4. 关键分支矩阵（Allow / Deny / Failure / Recovery）

| 关键路径 | Allow（正常） | Deny / Reject（拒绝） | Failure（异常） | Recovery & 单写者复核 |
| :--- | :--- | :--- | :--- | :--- |
| **前端构建 (`esbuild`)** | `tsc --noEmit` 通过，原子输出含 `'use strict'`、`inject` 与 `apply` 的 `client.js` | 类型错误或非法外部 `import`（除 `react` 外）阻断构建 | `esbuild` 失败时不覆盖旧 `client.js` | `index.test.mjs` 执行 `factory(stubRequire)` 断言 `inject` + `apply`；异常可 `git checkout -- client.js` |
| **`POST /api/inspect/batch`** | 去重并发读屏，返回 25 行 `screen_hash` 与独立 `render_hash`；命中 `known_hashes` 且无告警时返回 `unchanged: true` | 去重后 `> 8` 返回 `400`；非回环/无 Bearer 返回 `401/403` | 单会话超时（`2s`）或退出，仅该项带 `error`，其余正常返回；`herdr` ANSI 报错自动回退 `ReadScreen` | `screen_hash` 永远等于 25 行 `canonicalScreenHash`，与 `Hub.Approve` 完全一致 |
| **审批卡片（全视图复用）** | `expected_screen_hash` 与实时 25 行纯文本 hash 一致 → 发送按键 + 3s grace | hash 变化 → `ErrScreenChanged` 拒绝注入并回传最新屏幕 | 无法高置信度匹配菜单 → 拒绝盲按并返回 `attach_cmd` | 前端 `shownApproval` 锁定旧 hash 直到用户显式加载新提示；单会话 `sessionLock` 串行化 |
| **`GET /api/space/git`** | DSH 校验 `cwd` 属于本窗工作区；有效仓库返回 `-z` 状态列表；合法脏/未跟踪文件返回 <=300 行 Diff（`--no-index` 接受 exit 0/1） | 非 Owner、跨工作区 `cwd`、`.gitignore` 敏感文件（如 `.env`）、`..` 逃逸、非普通文件 `--no-index` → `400/401/403` | 非 Git 目录返回 `200 {is_git:false}`；已删文件走 tracked diff；无 `HEAD` 回退 `--cached`；2s 超时返回 `504` | 前端收到 `is_git:false` 静默隐藏；强制 `--no-ext-diff --no-textconv -c diff.external=` 杜绝 `.git/config` 命令执行 |
| **`GET /api/space/feed`** | `since=0` 返回最新 `limit` 条正序；`since>0` 返回增量；空集安全返回 `{items:[], max_seq}` | 非绝对 `cwd` 返回 `400`；无 Bearer 返回 `401` | 无匹配会话/任务时直接短路返回空数组，不构造非法 SQL `IN ()` | `Hub.Send`/`Inspect(HandoffNote)` 补齐事件与 SSE 广播；`max_seq` 永不回退为 `0` |
| **`@agent` / `@all` 路由** | `@all` 基于最新 `Status` 仅向本 Space `working`/`idle` 会话发送，带每会话幂等键 | 跳过 `needs_approval`（含屏幕检测）/ `needs_input`/`failed`/`exited`；同名多 Worker `@codex` 显式报错消歧 | 部分会话失败时回执列明细；全部失败时保留输入框原文 | 幂等键防重试重复投递；用户可一键重试失败会话 |
| **`plan_nodes` 写入与迁移** | 无环 DAG 校验通过后在 `taskLock` + 单写者 SQLite 写入；单节点补丁原子更新并广播 SSE | 含环、超 24 节点、悬空 `depends_on`、未绑定任务会话、非法状态 → `400` 拒绝 | 迁移报错时事务回滚并中止启动（绝不半迁移） | `*[]PlanNode` 区分省略 vs 清空 `[]`；清空即恢复 `0px` 隐藏；`status` 带 `omitempty` 兼容 MCP 校验 |

---

## 5. 垂直切片实施计划与验收门禁

遵循 DevNorm 垂直切片原则：每个切片独立端到端可运行、可验证、可回滚，适合单次干净上下文交付。

| 切片 | 目标与改动范围 | 初始状态 → 操作 → 独立预期 | 验证入口与阶段门禁 |
| :--- | :--- | :--- | :--- |
| **Slice 0：方案 B 构建基座与 1:1 迁移** | 1. 根 `.gitignore` 增加 `node_modules/`，`tools/check/main.go` 跳过 `node_modules`<br>2. `plugins/dsh-agent-bridge/package.json`（dev 依赖 `esbuild`/`typescript`/`@types/react`）、`tsconfig.json`、`scripts/build-client.mjs`（含 `--check`）<br>3. 将 Phase 1 `client.js` 拆分为 `src/{entry,store,styles,types,ApprovalCard,ToolViews}.tsx`（`entry.tsx` 导出 `inject` + `apply`）并编译产出 `client.js` | **初始**：Phase 1 基线（`fb23508`）<br>**操作**：`npm run typecheck && npm run build && npm run check:build && node --test` + `go run ./tools/check`<br>**预期**：零 TS 错误；`client.js` 仅外部引用 `react`、无 `react/jsx-runtime`、首行 `'use strict'`、`factory(stubRequire)` 返回精确 4 项 `inject` 与 `apply`；`tools/check` 跳过 `node_modules` 全绿；真实 DSH Web Chrome E2E 全部 Phase 1 交互 1:1 无回归、`console.errors == []` | `go run ./tools/check` + `npm run typecheck && npm run build && npm run check:build` + `node --test plugins/dsh-agent-bridge/index.test.mjs` + Chrome E2E 截屏自检 + `dn gate commit` |
| **Slice 2A：彩色终端与多窗并排 Grid** | 1. Go：`worker.CleanScreen` 补齐冒号 SGR/DCS/APC、`worker.SanitizeANSI`（按 rune/SGR 边界截断与样式延续）、`manager.ANSIReader`、`herdr` ANSI 读屏及降级、`rex` 实测决定是否开启 ANSI + 缓冲上限、HUD 专用 `/api/inspect` DTO（零 MCP Schema 改动）、`POST /api/inspect/batch`（25 行 `screen_hash` + 独立 `render_hash`）<br>2. DSH：`agentBridge/inspectBatch`、`src/ansi.ts`（分号+冒号 SGR + 语义高亮 + 深浅调色板）、`src/TerminalView.tsx`（单窗 + 宽屏 Grid + 窄栏自动降级） | **初始**：本机 `herdr`/`herdr-core` 运行真实会话<br>**操作**：(1) 对比 `herdr` `ReadScreenANSI` 与 `ReadScreen` 的 25 行 `screen_hash`；(2) `/api/inspect/batch` 测试 `known_hashes`、无告警 `unchanged:true`、有告警透传 `alert`、`ansi:false` 改 1–20 行刷新；(3) 宽屏切换 `[全部并排]`、窄栏 `<760px` 及浅/深主题<br>**预期**：25 行 `screen_hash` 100% 一致；`herdr` 显示真实色彩、`herdr-core` 降级语义高亮；`render_hash` 准确感知上屏变化与 `lines` 变化；深浅色对比度 `>= 4.5:1`；窄栏零横向溢出 | `go run ./tools/check` + `npm run typecheck && npm run build && npm run check:build` + `node --test`（含 `src/ansi.ts` 冒号/分号/256/TrueColor 单测）+ Chrome E2E 宽/窄/深/浅主题截屏与 overflow/a11y 检查 |
| **Slice 2B：单空间群聊、`@agent` 与 Antigravity Git 卡片** | 1. Go：`store.ListSpaceEvents`（`since=0` 最新倒取正排 + 空集短路）、`GET /api/space/feed`（含 `session_ids` + `max_seq` 保护）、`Hub.Send`/`Inspect(HandoffNote)` SSE 广播、`HookEvent` `tool_name`/`files`（不覆写 `needs_approval`）、`GET /api/space/git`（`-z` 解析、`--no-ext-diff --no-textconv`、`.gitignore` 阻断、已删文件/无 `HEAD`/`--no-index` exit 1/504 超时）<br>2. DSH：`agentBridge/spaceFeed`、`agentBridge/spaceGit`（强制 DSH 会话 `cwd` 绑定）、`src/ChatView.tsx`、`src/GitDiffCard.tsx`、`@agent` 消歧与 `@all` 安全分发 | **初始**：Space 内有 2 个会话（含 1 个 `needs_approval`），工作区含已修改/已删除/未跟踪/`.env` 忽略文件及 1 个非 Git/无 `HEAD` 夹具<br>**操作**：(1) 首次打开拉取 `since=0` 群聊流；(2) 发送 `@all`；(3) 请求已修改/已删除/未跟踪/`.env`/`../etc/passwd` Diff；(4) 打开非 Git 目录<br>**预期**：(1) 显示最新事件且 `max_seq` 正确；(2) `@all` 跳过 `needs_approval` 并回报明细；(3) 已修改/已删/未跟踪 Diff 正常着色，未跟踪带 `new` 标记，`.env` 与 `../etc/passwd` 被 `400/403` 拦截；(4) 非 Git 返回 `{is_git:false}` 且 UI 安静隐藏 | `go run ./tools/check`（含路径穿越/符号链接/`.gitignore`/已删文件/无 `HEAD`/`--no-index` exit 1/504 超时/`since=0` 分页单测）+ `npm run typecheck && npm run build && npm run check:build` + `node --test` + Chrome E2E 实测 |
| **Slice 2C：流程无关 AI 涌现式 Mini-DAG** | 1. Go：SQLite `PRAGMA user_version = 1` 迁移 `tasks.plan_json`、`PlanNode`（`status,omitempty`）+ Kahn 判环 + `taskLocks` 单写者、`bridge_inspect` `*[]PlanNode`（含未绑定报错与已关闭终端兼容）、`POST /api/task/plan`（支持原子单节点补丁）+ SSE 广播、MCP 6 工具 `<1k` Token 断言<br>2. DSH：`agentBridge/taskPlan`、`src/dag.ts`、`src/MiniDag.tsx`（0px 隐藏、多任务切换、实时状态映射、点击定位与原子 skip/done） | **初始**：旧版 SQLite 数据库打开并自动升级至 `user_version=1`<br>**操作**：(1) 真实 MCP 客户端调用 `bridge_inspect`（省略 `status`、省略 `plan_nodes`、传 `[]` 清空、传含环图）；(2) 无依赖时打开工作台；(3) 写入 3 节点有依赖 DAG 并点击节点/手动标 `skipped`<br>**预期**：(1) 省略 `status` 自动补 `pending` 校验通过，含环返回 `400`，MCP `tools/list` 6 工具输入定义 `< 3600` 字符（`< 900` Token）；(2) 无依赖时 Mini-DAG 高度严格 `0px`；(3) 有依赖时正确分层连线、实时变色、单节点补丁持久化且多窗同步 | `go run ./tools/check`（含旧库迁移、Kahn 判环、真实 MCP `CallTool` 校验、`tools/list` `<1k` Token 断言、并发单节点补丁测试）+ `npm run typecheck && npm run build && npm run check:build` + `node --test`（含 `src/dag.ts` 单测）+ Chrome E2E 0px 与有图截屏核验 |

---

## 6. 风险与回退策略

1. **`esbuild` 产物在 Web / Electron Desktop 双端差异**：仅外部引用 `react` 且显式导出 `inject` + `apply`。每轮切片均在真实 `dsh --profile web` 无头 Chrome 中执行 E2E 检查，且不修改 `~/.dsh/profiles/desktop` 直至整体稳定。
2. **多窗 Grid 轮询与内存开销**：限制去重后每批最多 8 会话、后端并发上限 4、单会话 2s 超时、`render_hash` 去重、`rex` 捕获有界截断及 `document.hidden` 自动停轮询。
3. **Git 仓库超大未提交变更与安全边界**：列表截断 200 文件、单文件 Diff 截断 300 行 / 64 KiB、2s 超时、`--no-ext-diff --no-textconv -c diff.external=`、强制校验 DSH 会话工作区与脏文件白名单。
4. **回滚路径**：每个垂直切片独立提交；任何切片若在实机验证中出现阻塞，均可按单提交粒度安全 `git revert`（Slice 2C 的 `tasks.plan_json` 列带 `DEFAULT ''`，对旧代码完全只增不破）。
