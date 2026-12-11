import * as React from 'react';
import { AuthLoginCard, WorkbenchApprovalCard } from './ApprovalCard.tsx';
import { SpaceChatView } from './ChatView.tsx';
import { MiniDagStrip } from './MiniDag.tsx';
import { useWorkbench, withSpaceContext } from './store.ts';
import { AnsiScreen, TerminalGridView } from './TerminalView.tsx';
import type { ResolvedSpaceProps, WorkbenchStore } from './types.ts';
import { baseName, copyText, filterSpaceSessions, relTime, stateLabel } from './utils.ts';

// ---- L3: Right Sidebar Tab Chip Title ----
export function makeTabTitle(store: WorkbenchStore) {
  return withSpaceContext(function WorkbenchTabTitle(props: ResolvedSpaceProps) {
    const snap = useWorkbench(store);
    const zh = snap.lang === 'zh';
    const spaceSessions = React.useMemo(
      () => filterSpaceSessions(snap, props.resolvedCwd),
      [snap, props.resolvedCwd],
    );
    const alertCount = spaceSessions.filter(
      (s) => s.state === 'needs_approval' || s.state === 'needs_input' || s.state === 'failed',
    ).length;

    return (
      <span style={{ display: 'inline-flex', alignItems: 'center', gap: '5px' }}>
        <span>{zh ? '工作台' : 'Workbench'}</span>
        {alertCount > 0 ? <span className="ab-badge warn">{String(alertCount)}</span> : null}
      </span>
    );
  });
}

// ---- L3: Single-Space Workbench Body (Horizontal Agent Tabs + Full Live Screen) ----
export function makeWorkbenchBody(store: WorkbenchStore) {
  return withSpaceContext(function SingleSpaceWorkbench(props: ResolvedSpaceProps) {
    const snap = useWorkbench(store);
    const zh = snap.lang === 'zh';
    const sid = props.resolvedSessionId;
    const cwd = props.resolvedCwd;
    const spaceName = baseName(cwd) || (zh ? '当前空间' : 'Current space');

    const [showStart, setShowStart] = React.useState(false);
    const [showGear, setShowGear] = React.useState(false);
    const [viewMode, setViewMode] = React.useState<'terminal' | 'timeline'>('terminal');
    const [screenLines, setScreenLines] = React.useState(40);
    const [confirmStopId, setConfirmStopId] = React.useState('');
    const [handoffDraft, setHandoffDraft] = React.useState('');
    const [busy, setBusy] = React.useState(false);

    const [startWorkerKind, setStartWorkerKind] = React.useState('codex');
    const [startPrompt, setStartPrompt] = React.useState('');
    const [startManager, setStartManager] = React.useState('');
    const [startCwdOverride, setStartCwdOverride] = React.useState('');
    const [showStartMore, setShowStartMore] = React.useState(false);
    const [containerWidth, setContainerWidth] = React.useState(0);

    const wbRef = React.useRef<HTMLDivElement | null>(null);

    React.useEffect(() => {
      store.setActiveSpaceContext(sid, cwd);
    }, [sid, cwd]);

    React.useEffect(() => {
      store.trackDockMount(true);
      void store.refresh();
      return () => store.trackDockMount(false);
    }, []);

    React.useEffect(() => {
      const el = wbRef.current;
      if (!el) return;
      const update = () => setContainerWidth(el.clientWidth || 0);
      update();
      if (typeof ResizeObserver === 'undefined') return;
      const ro = new ResizeObserver(update);
      ro.observe(el);
      return () => ro.disconnect();
    }, []);

    const spaceSessions = React.useMemo(() => filterSpaceSessions(snap, cwd), [snap, cwd]);
    const selectedId = store.getSelectedSessionId(spaceSessions, cwd);
    const selected = spaceSessions.find((s) => s.id === selectedId) || null;
    const inspected = selected ? snap.inspectCache[selected.id] || null : null;
    const conflict = selected ? snap.conflicts[selected.id] || null : null;
    const steerDraft = selected ? snap.drafts[selected.id] || '' : '';

    const isWideForGrid = containerWidth === 0 || containerWidth >= 760;
    const isChatMode = snap.primaryMode === 'chat';
    const effectiveGridMode = !isChatMode && snap.terminalLayout === 'grid' && isWideForGrid && spaceSessions.length > 0;

    // Fetch fresh screen whenever selected session changes in single-pane terminal mode.
    React.useEffect(() => {
      if (!isChatMode && !effectiveGridMode && selected?.id) {
        void store.inspectSession(selected.id, screenLines).catch(() => {});
      }
    }, [selected?.id, screenLines, effectiveGridMode, isChatMode]);

    const runAction = async (fn: () => Promise<unknown>) => {
      setBusy(true);
      try {
        await fn();
      } catch (err) {
        store.showToast(err instanceof Error ? err.message : String(err), true);
      } finally {
        setBusy(false);
      }
    };

    const handleStart = async (e: React.FormEvent) => {
      e.preventDefault();
      const targetCwd = (startCwdOverride || cwd).trim();
      if (!targetCwd || !startPrompt.trim()) {
        store.showToast(zh ? '请填写任务指令和工作目录' : 'Prompt and cwd are required', true);
        return;
      }
      await runAction(async () => {
        await store.startWorker({
          worker: startWorkerKind,
          cwd: targetCwd,
          prompt: startPrompt.trim(),
          manager: startManager,
        });
        setStartPrompt('');
        setShowStart(false);
      });
    };

    const effectiveAuthHash = conflict?.screenHash || selected?.screen_hash || '';

    return (
      <div
        ref={wbRef}
        className="ab-wb"
        onClick={() => {
          if (showGear) setShowGear(false);
        }}
      >
        {/* Clean 1-line Header */}
        <div className="ab-wb-header">
          <div className="ab-space-title ab-grow">
            <span className={`ab-dot ${snap.connected ? 'idle' : 'failed'}`} />
            <span className="ab-ellipsis" title={cwd || ''}>
              {snap.showAllSpaces
                ? zh
                  ? '本机全部空间'
                  : 'All spaces'
                : zh
                  ? `空间：${spaceName}`
                  : `Space: ${spaceName}`}
            </span>
            {snap.showAllSpaces ? (
              <button type="button" className="ab-btn sm" onClick={() => store.setShowAllSpaces(false)}>
                {zh ? '切回当前空间' : 'Back to space'}
              </button>
            ) : null}
          </div>
          <div className="ab-row">
            {snap.connected ? (
              <div className="ab-seg" role="group" aria-label={zh ? '工作台视图切换' : 'Workbench view'}>
                <button
                  type="button"
                  className={`ab-seg-btn${isChatMode ? ' active' : ''}`}
                  onClick={() => store.setPrimaryMode('chat')}
                >
                  {zh ? '对话' : 'Chat'}
                </button>
                <button
                  type="button"
                  className={`ab-seg-btn${!isChatMode ? ' active' : ''}`}
                  onClick={() => store.setPrimaryMode('terminal')}
                >
                  {zh ? '终端' : 'Terminal'}
                </button>
              </div>
            ) : null}
            {snap.connected && !isChatMode && spaceSessions.length > 0 ? (
              <div className="ab-seg" role="group" aria-label={zh ? '终端布局切换' : 'Terminal layout'}>
                <button
                  type="button"
                  className={`ab-seg-btn${snap.terminalLayout === 'single' ? ' active' : ''}`}
                  onClick={() => store.setTerminalLayout('single')}
                >
                  {zh ? '单窗' : 'Single'}
                </button>
                <button
                  type="button"
                  className={`ab-seg-btn${snap.terminalLayout === 'grid' ? ' active' : ''}`}
                  title={zh ? '在宽屏或全屏下并排查看全部终端' : 'View all terminals side-by-side in wide/fullscreen mode'}
                  onClick={() => store.setTerminalLayout('grid')}
                >
                  {zh ? '全部并排' : 'Grid'}
                </button>
              </div>
            ) : null}
            <button
              type="button"
              className={`ab-btn sm${showStart ? ' active' : ' primary'}`}
              onClick={(e) => {
                e.stopPropagation();
                setShowStart((v) => !v);
                setShowGear(false);
              }}
            >
              {zh ? '+ 新建 Agent' : '+ New Agent'}
            </button>
            <button
              type="button"
              className={`ab-btn sm${showGear ? ' active' : ''}`}
              title={zh ? '工作台设置与低频操作' : 'Workbench settings'}
              onClick={(e) => {
                e.stopPropagation();
                setShowGear((v) => !v);
              }}
            >
              ⚙
            </button>
          </div>
        </div>

        {/* Gear Popover (tucks away Watch policy, Handoff note, Escape hatch, Language) */}
        {showGear ? (
          <div className="ab-popover" onClick={(e) => e.stopPropagation()}>
            <div className="ab-pop-section">
              <div className="ab-pop-label">
                {zh ? '后台与左侧对话同步方式' : 'Background sync with conversation'}
              </div>
              <div className="ab-row">
                <button
                  type="button"
                  className={`ab-btn sm${snap.watch?.mode === 'quiet' ? ' active' : ''}`}
                  onClick={() => void runAction(() => store.setWatch({ mode: 'quiet', taskId: '' }))}
                >
                  {zh ? '静默同步' : 'Quiet'}
                </button>
                <button
                  type="button"
                  className={`ab-btn sm${snap.watch?.mode === 'active' ? ' active' : ''}`}
                  onClick={() => void runAction(() => store.setWatch({ mode: 'active', taskId: selected?.task_id || '' }))}
                >
                  {zh ? '完成自动汇报' : 'Auto-report'}
                </button>
                <button
                  type="button"
                  className={`ab-btn sm${snap.watch?.mode === 'off' ? ' active' : ''}`}
                  onClick={() => void runAction(() => store.setWatch({ mode: 'off', taskId: '' }))}
                >
                  {zh ? '关闭' : 'Off'}
                </button>
              </div>
              <div className="ab-muted" style={{ fontSize: '11px' }}>
                {zh
                  ? '静默同步不额外触发回合、不烧 Token；审批永远仅限本人点击。'
                  : 'Quiet injects summaries with 0 extra turns; approvals are always user-only.'}
              </div>
            </div>

            <div className="ab-divider" />

            <div className="ab-pop-section">
              <div className="ab-pop-label">
                {zh ? '跨端交接备注（切换 Codex / Antigravity 用）' : 'Cross-agent handoff note'}
              </div>
              <div className="ab-row">
                <input
                  className="ab-input ab-grow"
                  value={handoffDraft}
                  placeholder={zh ? '写下当前进度…' : 'Progress summary…'}
                  onChange={(e) => setHandoffDraft(e.target.value)}
                />
                <button
                  type="button"
                  className="ab-btn sm primary"
                  disabled={busy || !selected || !handoffDraft.trim()}
                  onClick={() =>
                    void runAction(async () => {
                      if (!selected) return;
                      await store.saveHandoff(selected.id, handoffDraft.trim());
                      setHandoffDraft('');
                      setShowGear(false);
                    })
                  }
                >
                  {zh ? '保存' : 'Save'}
                </button>
              </div>
            </div>

            <div className="ab-divider" />

            <div className="ab-between">
              <span style={{ fontSize: '12px' }}>{zh ? '临时查看本机全部空间' : 'Show all spaces'}</span>
              <button
                type="button"
                className={`ab-btn sm${snap.showAllSpaces ? ' active' : ''}`}
                onClick={() => {
                  store.setShowAllSpaces(!snap.showAllSpaces);
                  setShowGear(false);
                }}
              >
                {snap.showAllSpaces ? (zh ? '已开启' : 'On') : zh ? '关闭' : 'Off'}
              </button>
            </div>

            <div className="ab-between">
              <span style={{ fontSize: '12px' }}>{zh ? '界面语言 / Language' : 'Language'}</span>
              <button type="button" className="ab-btn sm" onClick={() => store.setLang(zh ? 'en' : 'zh')}>
                {zh ? '切换 English' : '切换中文'}
              </button>
            </div>
          </div>
        ) : null}

        {/* Inline "+ New Agent" Launch Drawer */}
        {showStart && snap.connected ? (
          <form className="ab-start-panel" onSubmit={(e) => void handleStart(e)}>
            <div className="ab-row">
              <select
                className="ab-select"
                style={{ width: '110px' }}
                value={startWorkerKind}
                onChange={(e) => setStartWorkerKind(e.target.value)}
              >
                <option value="codex">Codex</option>
                <option value="grok">Grok</option>
                <option value="agy">Agy</option>
              </select>
              <span className="ab-muted ab-ellipsis ab-grow" title={startCwdOverride || cwd}>
                {startCwdOverride || cwd || (zh ? '请填写目录' : 'Set directory')}
              </span>
              <button type="button" className="ab-btn sm" onClick={() => setShowStartMore((v) => !v)}>
                {showStartMore ? (zh ? '收起' : 'Less') : zh ? '后端/目录' : 'More'}
              </button>
            </div>
            {showStartMore ? (
              <div className="ab-row">
                <select
                  className="ab-select"
                  style={{ width: '120px' }}
                  value={startManager}
                  onChange={(e) => setStartManager(e.target.value)}
                >
                  <option value="">{zh ? '自动后端' : 'Auto'}</option>
                  <option value="herdr-core">herdr-core</option>
                  <option value="herdr">herdr</option>
                  <option value="rex">rex</option>
                </select>
                <input
                  className="ab-input ab-grow"
                  value={startCwdOverride || cwd}
                  placeholder={zh ? '工作目录绝对路径' : 'Absolute cwd'}
                  onChange={(e) => setStartCwdOverride(e.target.value)}
                />
              </div>
            ) : null}
            <textarea
              className="ab-textarea"
              rows={2}
              value={startPrompt}
              placeholder={
                zh
                  ? `在 ${spaceName} 中派发给 ${startWorkerKind} 的任务指令…`
                  : `Instruction for ${startWorkerKind} in ${spaceName}…`
              }
              onChange={(e) => setStartPrompt(e.target.value)}
            />
            <div className="ab-between">
              <span className="ab-muted" style={{ fontSize: '11px' }}>
                {zh ? '启动后自动归入当前工作空间' : 'Automatically attached to this space'}
              </span>
              <div className="ab-row">
                <button type="button" className="ab-btn sm" onClick={() => setShowStart(false)}>
                  {zh ? '取消' : 'Cancel'}
                </button>
                <button type="submit" className="ab-btn sm primary" disabled={busy || !startPrompt.trim()}>
                  {zh ? '启动' : 'Launch'}
                </button>
              </div>
            </div>
          </form>
        ) : null}

        {/* Daemon Offline State */}
        {!snap.connected ? (
          <div className="ab-empty">
            <strong>{zh ? '本机 agent-bridge daemon 未连接' : 'Local agent-bridge daemon offline'}</strong>
            <div className="ab-muted">
              {zh ? '请先在本机运行 agent-bridge daemon' : 'Start agent-bridge daemon locally'}
            </div>
            <div className="ab-row">
              <button type="button" className="ab-btn primary" onClick={() => void store.refresh()}>
                {zh ? '重试连接' : 'Retry'}
              </button>
              <button
                type="button"
                className="ab-btn"
                onClick={async () => {
                  await copyText('agent-bridge daemon');
                  store.showToast(zh ? '已复制启动命令' : 'Copied');
                }}
              >
                {zh ? '复制命令' : 'Copy'}
              </button>
            </div>
          </div>
        ) : null}

        {/* Process-Agnostic AI-Emergent Mini-DAG (strictly 0px hidden when no depends_on edges exist) */}
        {snap.connected ? (
          <MiniDagStrip
            cwd={cwd}
            sessions={spaceSessions}
            selected={selected}
            snap={snap}
            zh={zh}
            store={store}
            onSelectSession={(sessionId) => store.selectSession(sessionId, cwd)}
          />
        ) : null}

        {/* Single-Space Group Chat + Antigravity Git Diff View */}
        {snap.connected && isChatMode ? (
          <SpaceChatView
            cwd={cwd}
            sessions={spaceSessions}
            selected={selected}
            snap={snap}
            zh={zh}
            busy={busy}
            store={store}
            runAction={runAction}
            onJumpTerminal={(sessionId) => {
              store.selectSession(sessionId, cwd);
              store.setPrimaryMode('terminal');
            }}
          />
        ) : null}

        {/* Horizontal Agent Tab Bar (hidden in Chat mode or expanded multi-pane Grid) */}
        {snap.connected && !isChatMode && spaceSessions.length > 0 && !effectiveGridMode ? (
          <div className="ab-tabbar">
            {spaceSessions.map((s) => {
              const isSel = selected && selected.id === s.id;
              const shortTitle =
                s.title && s.title !== s.worker && !s.title.startsWith(`${s.worker} (`)
                  ? s.title.slice(0, 18)
                  : '';
              return (
                <button
                  key={s.id}
                  type="button"
                  className={`ab-tab${isSel ? ' active' : ''}`}
                  title={`${s.worker}@${s.manager} · ${stateLabel(s.state, zh)}\n${s.cwd || ''}`}
                  onClick={() => store.selectSession(s.id, cwd)}
                >
                  <span className={`ab-dot ${s.state}`} />
                  <span>{s.worker}</span>
                  {shortTitle ? <span className="ab-tab-sub">{`· ${shortTitle}`}</span> : null}
                  <span className="ab-tab-sub">{s.manager}</span>
                </button>
              );
            })}
          </div>
        ) : null}

        {/* Empty Space State (clean & focused — zero noise from other projects) */}
        {snap.connected && !isChatMode && spaceSessions.length === 0 ? (
          <div className="ab-empty">
            <div style={{ fontWeight: 600 }}>
              {zh ? `「${spaceName}」当前没有运行中的工作 Agent` : `No active workers in ${spaceName}`}
            </div>
            <div className="ab-muted">
              {zh
                ? '你可以直接在左侧让 DeepSeek 派活，或点下方按钮立即拉起一个工作 Agent。'
                : 'Ask DeepSeek on the left to dispatch work, or launch one directly below.'}
            </div>
            <button type="button" className="ab-btn primary" onClick={() => setShowStart(true)}>
              {zh ? '+ 在当前空间新建 Agent' : '+ Launch Agent here'}
            </button>
          </div>
        ) : null}

        {/* Multi-Pane Side-by-Side Grid View (when wide >= 760px) */}
        {snap.connected && effectiveGridMode ? (
          <TerminalGridView
            sessions={spaceSessions}
            snap={snap}
            cwd={cwd}
            zh={zh}
            busy={busy}
            store={store}
            runAction={runAction}
            onFocusSingle={() => store.setTerminalLayout('single')}
          />
        ) : null}

        {/* Main 80% Live Content Area for Selected Worker (single-pane or narrow auto-fallback) */}
        {snap.connected && !isChatMode && selected && !effectiveGridMode ? (
          <>
            <div className="ab-wb-main">
              {snap.terminalLayout === 'grid' && !isWideForGrid ? (
                <div className="ab-narrow-banner">
                  {zh
                    ? '当前栏宽较窄（<760px），已自动回落单窗；拉宽右侧栏或点击右上角全屏即可并排查看全部终端。'
                    : 'Pane width <760px — auto-switched to single view. Widen sidebar or expand fullscreen for side-by-side grid.'}
                </div>
              ) : null}
              {selected.state === 'needs_approval' ? (
                <WorkbenchApprovalCard
                  session={selected}
                  conflict={conflict}
                  busy={busy}
                  zh={zh}
                  onApprove={(decision, hash) => void runAction(() => store.approveSession(selected.id, decision, hash))}
                />
              ) : null}

              {selected.state === 'needs_input' && selected.alert?.category === 'auth_login' ? (
                <AuthLoginCard
                  session={selected}
                  effectiveHash={effectiveAuthHash}
                  busy={busy}
                  zh={zh}
                  store={store}
                  onCancel={() => void runAction(() => store.approveSession(selected.id, 'deny', effectiveAuthHash))}
                />
              ) : null}

              {/* Main Live Screen / Timeline Panel (occupies remaining height!) */}
              <div className="ab-screen-wrap">
                <div className="ab-screen-bar">
                  <div className="ab-row ab-grow">
                    <span
                      className={`ab-badge${
                        selected.state === 'needs_approval' || selected.state === 'needs_input'
                          ? ' warn'
                          : selected.state === 'failed'
                            ? ' err'
                            : ''
                      }`}
                    >
                      {stateLabel(selected.state, zh)}
                    </span>
                    <span className="ab-muted ab-ellipsis ab-grow" title={selected.progress || selected.cwd}>
                      {selected.progress || selected.cwd || selected.id}
                    </span>
                  </div>
                  <div className="ab-row">
                    <button
                      type="button"
                      className={`ab-btn sm${viewMode === 'terminal' ? ' active' : ''}`}
                      onClick={() => setViewMode('terminal')}
                    >
                      {zh ? '实时画面' : 'Screen'}
                    </button>
                    <button
                      type="button"
                      className={`ab-btn sm${viewMode === 'timeline' ? ' active' : ''}`}
                      onClick={() => setViewMode('timeline')}
                    >
                      {zh ? '记录' : 'Log'}
                    </button>
                    {viewMode === 'terminal' ? (
                      <button
                        type="button"
                        className="ab-btn sm"
                        title={zh ? '切换显示行数' : 'Toggle line count'}
                        onClick={() => setScreenLines((n) => (n === 40 ? 120 : 40))}
                      >
                        {`${screenLines}${zh ? '行' : 'L'}`}
                      </button>
                    ) : null}
                    <button
                      type="button"
                      className="ab-btn sm"
                      title={zh ? '立即刷新画面' : 'Refresh screen'}
                      onClick={() => void runAction(() => store.inspectSession(selected.id, screenLines))}
                    >
                      ↻
                    </button>
                  </div>
                </div>

                {viewMode === 'terminal' ? (
                  <AnsiScreen inspected={inspected} zh={zh} />
                ) : (
                  <div className="ab-timeline">
                    {(inspected?.timeline || []).map((ev) => (
                      <div key={ev.seq} className="ab-timeline-item">
                        <span className="ab-muted" style={{ flexShrink: 0 }}>
                          {relTime(ev.created_at, zh)}
                        </span>
                        <span className="ab-grow">{ev.summary}</span>
                      </div>
                    ))}
                    {(inspected?.timeline || []).length === 0 ? (
                      <div className="ab-muted">
                        {zh
                          ? '该窗格为外部原生终端自动纳管，暂无 Bridge 派单记录。'
                          : 'Externally discovered terminal — no bridge milestones yet.'}
                      </div>
                    ) : null}
                  </div>
                )}
              </div>

              {/* 3 High-Frequency Actions */}
              <div className="ab-wb-actions">
                <div className="ab-row">
                  <button
                    type="button"
                    className="ab-btn"
                    disabled={busy}
                    title={zh ? '将清洗后的当前输出发送给左侧 DeepSeek 诊断分析' : 'Send cleaned screen to DeepSeek conversation'}
                    onClick={() => void runAction(() => store.feedToAgent(selected.id))}
                  >
                    {zh ? '交给左侧 DeepSeek 分析' : 'Ask DeepSeek'}
                  </button>
                  {selected.attach_cmd ? (
                    <button
                      type="button"
                      className="ab-btn"
                      title={selected.attach_cmd}
                      onClick={async () => {
                        await copyText(selected.attach_cmd!);
                        store.showToast(zh ? `已复制：${selected.attach_cmd}` : `Copied: ${selected.attach_cmd}`);
                      }}
                    >
                      {zh ? '复制接管命令' : 'Copy attach'}
                    </button>
                  ) : null}
                </div>

                {confirmStopId === selected.id ? (
                  <div className="ab-row">
                    <button
                      type="button"
                      className="ab-btn danger"
                      disabled={busy}
                      onClick={() =>
                        void runAction(async () => {
                          setConfirmStopId('');
                          await store.stopSession(selected.id);
                        })
                      }
                    >
                      {zh ? '确认停止' : 'Confirm stop'}
                    </button>
                    <button type="button" className="ab-btn" onClick={() => setConfirmStopId('')}>
                      {zh ? '取消' : 'Cancel'}
                    </button>
                  </div>
                ) : (
                  <button
                    type="button"
                    className="ab-btn danger"
                    disabled={busy}
                    onClick={() => setConfirmStopId(selected.id)}
                  >
                    {zh ? '停止' : 'Stop'}
                  </button>
                )}
              </div>
            </div>

            {/* Direct Steering Input Footer */}
            <div className="ab-wb-footer">
              <input
                className="ab-input ab-grow"
                disabled={selected.state === 'needs_approval' || selected.state === 'exited'}
                value={steerDraft}
                placeholder={
                  selected.state === 'needs_approval'
                    ? zh
                      ? '请先完成上方授权确认，再发送文字指令'
                      : 'Resolve approval above before sending text'
                    : zh
                      ? `直接向 ${selected.worker} 发送指令或纠偏（Enter 发送）…`
                      : `Message ${selected.worker} directly (Enter)…`
                }
                onChange={(e) => store.setDraft(selected.id, e.target.value)}
                onKeyDown={(e) => {
                  if (e.key === 'Enter' && !e.shiftKey && steerDraft.trim()) {
                    e.preventDefault();
                    void runAction(() => store.sendInput(selected.id, steerDraft));
                  }
                }}
              />
              <button
                type="button"
                className="ab-btn primary"
                disabled={busy || selected.state === 'needs_approval' || selected.state === 'exited' || !steerDraft.trim()}
                onClick={() => void runAction(() => store.sendInput(selected.id, steerDraft))}
              >
                {zh ? '发送' : 'Send'}
              </button>
            </div>
          </>
        ) : null}

        {/* Crisp Toast Notification */}
        {snap.toast ? <div className={`ab-toast${snap.toast.isError ? ' err' : ''}`}>{snap.toast.text}</div> : null}
      </div>
    );
  });
}
