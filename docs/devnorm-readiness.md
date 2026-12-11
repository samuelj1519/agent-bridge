# DevNorm 全流程就绪度排查与补全方案

> **排查日期**：2026-12-11  
> **基线提交**：`main@c77302e`（Phase 1 + Phase 2 Slice 0 / 2A / 2B / 2C 已完成）  
> **总体结论**：项目当前**约 70% 就绪**，**尚不能**原封不动按 DevNorm 正式标准从头到尾跑通全闭环（实测 `dn gate integrate` 因缺少 `fullCmd` 直接失败，且前端检查未接入本地门禁与 GitHub CI）。补齐下方 **6 项基础设施与测试缺口** 后，即可 100% 端到端跑通 DevNorm 标准全流程。

---

## 一、已记下的 Phase 2 补全方案（原 3 步闭环）

1. **升级门禁配置（[.devnorm/config.json](../.devnorm/config.json)）**：
   - 注册 `quickCmd`、`fullCmd`、`fixCmd`，同步 `hooksInstalled: true`。
   - 将 `plugins/dsh-agent-bridge` 的 `node --test`、`typecheck`、`check:build`（防 `src/` 与 `client.js` 漂移）纳入本地门禁与 `fullCmd`；`fullCmd` 叠加 `go run ./tools/check vuln`。
2. **补齐安全边界与对比度单测（[plugins/dsh-agent-bridge/index.test.mjs](../plugins/dsh-agent-bridge/index.test.mjs)）**：
   - 为 `index.js` 新增的 4 个 Host RPC 补上独立单测：
     - `agentBridge/spaceGit` 拒绝跨 DSH 会话工作区 `cwd` 探测；
     - `agentBridge/inspectBatch` 同步更新 25 行 `observedHashes`；
     - `agentBridge/spaceFeed` 自动附加 `ownedTaskIds` / `ownedSessionIds`；
     - `agentBridge/taskPlan` 转发单节点补丁与全量数组。
   - 在 `src/ansi.ts` 单测中增加 WCAG 2.2 AA 对比度计算断言（浅/深色 16 色调色板对背景对比度 `>= 4.5:1`）。
3. **补跑 Phase 2 正式独立非作者代码终审（`formal-review-gate`）**：
   - 对 Phase 2 完整改动（`fb23508..HEAD`）走 `dn candidate pin --author <session>` + 全新上下文非作者审阅会话 `dn review open` / 亲自执行全量检查 / 核对测试保护与 diff unslop / `dn review sign`。

---

## 二、项目全链路 DevNorm 逐阶段排查结果

| DevNorm 阶段 | 核心要求 | 实测现状 | 状态 | 具体阻塞点与实测证据 |
| :--- | :--- | :--- | :---: | :--- |
| **0. 初始化与 Hooks**<br>(`dn init`, `.devnorm`, `.githooks`) | `.devnorm/config.json` 完整配置；Hooks 覆盖提交与推送；不误扫第三方目录 | 1. `core.hooksPath = .githooks` 已设，但 `.devnorm/config.json` 仍为 `"hooksInstalled": false`；<br>2. [.githooks/pre-commit](../.githooks/pre-commit) 第 4 行 `find` 仅排除了 `.*` / `artifacts` / `vendor`，**未排除 `node_modules`**，且因非 `devnorm-managed` 钩子被 `dn init` 跳过 | ❌ 阻塞 | 需为 `.githooks/pre-commit` 补上 `-o -path '*/node_modules'`（或统一接入 `dn gate commit`），并更新 `.devnorm/config.json` |
| **1. 任务路由**<br>(`dn route`) | 自动或明确区分 `direct` vs `formal` 与必读阶段卡 | `dn route` 运行正常，但对本项目核心路径默认返回 `direct`，目前靠人工对照 `dn explain prior-design-review` 升级 `formal` | ⚠️ 偏弱 | 在 [AGENTS.md](../AGENTS.md) 明确写死本项目必走 `formal` 的触发清单（MCP 6 工具契约、SQLite 迁移、安全/路径边界、DSH 核心交互旅程） |
| **2. 方案设计与前审**<br>(`design` + `prior-review`) | >=2 方案对比、减法核对、新会话非作者前审 `APPROVE` | 本轮已真实完整跑通（[dsh-workbench-v2.md](dsh-workbench-v2.md) 两轮非作者前审 `APPROVE`） | ✅ 畅通 | 无结构性阻塞 |
| **3. 实现、测试与防削弱**<br>(`implement` + `tdd` + `ui` + `dn guard tests`) | 全仓库统一校验、测试保护、可复跑 UI 运行时自检 | 1. Go 侧 [tools/check](../tools/check/main.go) 全绿，但**完全未覆盖 `plugins/dsh-agent-bridge/`**；<br>2. `index.js` 4 个新 RPC（含 `spaceGit` 工作区拦截）缺单测；<br>3. Chrome E2E 脚本在临时 `scratch/` 目录，未沉淀到仓库内 | ❌ 缺口 | 需提供统一检查命令覆盖 Go + DSH 插件、补齐 Host RPC 与 WCAG 对比度单测、并沉淀一键 UI 自检脚本 |
| **4. 独立非作者终审**<br>(`dn candidate pin` + `dn review`) | 固定候选 → 独立分支/worktree → 非作者新会话亲自验证关键路径并 `dn review sign` | `dn handoff` 实测 `stateStore.present: false`、`latestCandidate: null`、`reviews: []`；Phase 2 直接在 `main` 上连续提交，未启用候选与终审闭环 | ❌ 未启用 | 正式任务须强制在 `.worktrees/<task>` 独立分支开发，实现后运行 `dn candidate pin` 并由非作者执行 `dn review open` + 实跑 + `dn review sign` |
| **5. 可信全量集成与交付**<br>(`dn gate integrate` + `dn gate push` + CI) | 更新 `main` 前执行 `dn gate integrate`（`fullCmd`）；远端推送走 `--atomic` + `dn gate push` 回读 + CI 校验 | 1. **实测 `dn gate integrate` 直接报错**：`missing-fullCmd: target integration requires registered fullCmd in .devnorm/config.json`；<br>2. [.github/workflows/check.yml](../.github/workflows/check.yml) **只跑 Go**，未跑 DSH 插件 `typecheck` / `check:build` / `node --test`；<br>3. `git remote -v` 为空（尚未绑定远端仓库，故远端回读与 CI 分支保护暂未启用） | ❌ 硬阻塞 | 1. 在 `.devnorm/config.json` 注册 `fullCmd`；<br>2. 在 `.github/workflows/check.yml` 新增 DSH 插件检查 job；<br>3. 若需远端协作/发布，按需绑定远端并开启分支保护 |
| **6. 交接与报告**<br>(`dn handoff`, `dn report check`) | 结构化交接快照与诚实报告校验 | 实测 `dn handoff` 与 `dn report check` 均正常退出码 `0` | ✅ 畅通 | 无结构性阻塞 |

---

## 三、推荐分步落地顺序（最小改动，不堆仪式）

### 第一步：打通本地与 CI 完整 DevNorm 门禁（立即可做，纯本机无破坏）
1. 新增统一检查脚本（或扩展 `tools/check`）串起 Go 检查与 DSH 插件检查（`node --test` + 在安装 `node_modules` 时执行 `typecheck` & `check:build`，CI 显式执行 `npm ci && npm run typecheck && npm run check:build && npm test`）。
2. 更新 [.devnorm/config.json](../.devnorm/config.json)：补齐 `quickCmd`、`fullCmd`（含 `govulncheck`）、`fixCmd`、`hooksInstalled: true`，确保 `dn gate commit` 与 `dn gate integrate` 双双通过。
3. 修复 [.githooks/pre-commit](../.githooks/pre-commit) 排除 `node_modules`，同步更新 [.github/workflows/check.yml](../.github/workflows/check.yml) 增加前端插件 job，并在 [AGENTS.md](../AGENTS.md) 明确本项目 `formal` 路由触发清单与 `.worktrees/` 开发分支约定。

### 第二步：补齐测试缺口与可复跑 UI 自检
1. 在 [plugins/dsh-agent-bridge/index.test.mjs](../plugins/dsh-agent-bridge/index.test.mjs) 补齐 Host RPC（尤其 `spaceGit` 跨工作区拦截、`inspectBatch`、`spaceFeed`、`taskPlan`）单测与 `src/ansi.ts` WCAG AA 对比度数值断言。
2. 将 Chrome E2E 运行时自检精简沉淀为仓库内可复跑脚本（如 `plugins/dsh-agent-bridge/scripts/e2e-check.mjs`，不引入外部 npm 依赖）。

### 第三步：跑通一次完整的 `formal` 终审闭环验证
1. 在独立分支/worktree 中验证完整链路：`dn route` → `dn candidate pin` → 非作者新会话 `dn review open`（核对 Phase 2 完整改动 `fb23508..HEAD` 与测试保护并亲自跑 `fullCmd`）→ `dn review sign` → `dn gate integrate --base main` → `dn report check`。
2. 远端绑定（可选）：等你决定推送到 GitHub 时，再单独授权绑定 `origin` 并验证 `git push --atomic` + `dn gate push` + GitHub Actions 双端全绿。
