import * as React from 'react';
import {
  TAB_KIND,
  type DshClientContext,
  type InspectBatchItem,
  type InspectOutput,
  type RawSpaceProps,
  type ResolvedSpaceProps,
  type SessionSummary,
  type SpaceFeedItem,
  type SpaceGitFileDiff,
  type SpaceGitSummary,
  type StartWorkerInput,
  type WorkbenchState,
  type WorkbenchStore,
} from './types.ts';
import { copyText, filterSpaceSessions, resolveApiUrl, sleepWithAbort, sortSessions } from './utils.ts';

interface RpcError extends Error {
  code?: string;
  details?: {
    data?: {
      fresh_screen?: string;
      screen_hash?: string;
      attach_cmd?: string;
    };
  };
}

export function createWorkbenchStore(ctx: DshClientContext): WorkbenchStore {
  let state: WorkbenchState = {
    connected: false,
    offlineError: '',
    managers: [],
    tasks: [],
    sessions: [],
    watch: { mode: 'quiet', taskId: '', activeTasks: {}, autoWakeCount: 0, maxAutoWakeups: 3 },
    space: { ownedSessionIds: [], ownedTaskIds: [] },
    selectedBySpace: {},
    showAllSpaces: false,
    lang: 'zh',
    dockVisible: false,
    primaryMode: 'terminal',
    terminalLayout: 'single',
    spaceFeed: [],
    spaceFeedMaxSeq: 0,
    spaceFeedCwd: '',
    spaceGit: null,
    spaceGitCwd: '',
    gitDiffCache: {},
    chatReceipts: [],
    dismissedFailed: {},
    drafts: {},
    conflicts: {},
    inspectCache: {},
    toast: null,
  };

  const listeners = new Set<() => void>();
  let refreshSeq = 0;
  let debounceTimer: ReturnType<typeof setTimeout> | null = null;
  let toastTimer: ReturnType<typeof setTimeout> | null = null;
  let activeDshSessionId = '';
  let activeWorkspaceCwd = '';
  let dockMountCount = 0;

  const emit = () => {
    for (const fn of listeners) {
      try {
        fn();
      } catch {
        // noop
      }
    }
  };

  const setState = (patch: Partial<WorkbenchState>) => {
    state = { ...state, ...patch };
    emit();
  };

  const showToast = (text: string, isError = false) => {
    if (toastTimer) clearTimeout(toastTimer);
    const id = Date.now() + Math.random();
    setState({ toast: { text, isError, id } });
    toastTimer = setTimeout(() => {
      toastTimer = null;
      setState({ toast: null });
    }, isError ? 4200 : 2600);
  };

  const rpc = async <T = any>(endpoint: string, payload: Record<string, unknown> = {}): Promise<T> => {
    const doFetch = globalThis.__DSH_TRANSPORT__?.fetch ?? globalThis.fetch.bind(globalThis);
    const resp = await doFetch(resolveApiUrl('rpc'), {
      method: 'POST',
      headers: { 'content-type': 'application/json' },
      body: JSON.stringify({ method: endpoint, payload }),
    });
    if (!resp.ok) throw new Error(`HTTP ${resp.status} (${endpoint})`);
    const res = (await resp.json()) as {
      ok?: boolean;
      value?: T;
      error?: { message?: string; code?: string; details?: RpcError['details'] };
    };
    if (!res || !res.ok) {
      const err = new Error(res?.error?.message || `RPC ${endpoint} failed`) as RpcError;
      err.code = res?.error?.code || 'rpc/error';
      err.details = res?.error?.details;
      throw err;
    }
    return res.value as T;
  };

  const currentSpaceKey = (cwd?: string) => (state.showAllSpaces ? '__ALL__' : cwd || activeWorkspaceCwd || '__ALL__');

  const getSelectedSessionId = (spaceSessions: SessionSummary[], cwd?: string) => {
    const key = currentSpaceKey(cwd);
    const saved = state.selectedBySpace[key];
    if (saved && spaceSessions.some((s) => s.id === saved)) return saved;
    return spaceSessions[0]?.id || '';
  };

  const inspectSession = async (
    sessionId: string,
    lines = 40,
    extra: Record<string, unknown> = {},
  ): Promise<InspectOutput | null> => {
    if (!sessionId) return null;
    const out = await rpc<InspectOutput>('agentBridge/inspect', {
      sessionId,
      lines,
      ansi: true,
      ...extra,
    });
    setState({
      inspectCache: { ...state.inspectCache, [sessionId]: out },
    });
    return out;
  };

  const inspectBatch = async (sessionIds: string[], lines = 45, ansi = true): Promise<void> => {
    const unique = Array.from(new Set(sessionIds.filter(Boolean))).slice(0, 8);
    if (unique.length === 0) return;
    const knownHashes: Record<string, string> = {};
    for (const id of unique) {
      const cached = state.inspectCache[id];
      if (cached?.render_hash) knownHashes[id] = cached.render_hash;
    }
    const out = await rpc<{ items?: InspectBatchItem[] }>('agentBridge/inspectBatch', {
      session_ids: unique,
      lines,
      ansi,
      known_hashes: knownHashes,
    });
    const items = out?.items || [];
    if (items.length === 0) return;

    const nextCache = { ...state.inspectCache };
    let sessionsChanged = false;
    const patchById = new Map<string, InspectBatchItem>();
    for (const item of items) {
      if (!item || !item.session_id || item.error) continue;
      patchById.set(item.session_id, item);
      const prev = nextCache[item.session_id];
      if (item.unchanged && prev) {
        nextCache[item.session_id] = {
          ...prev,
          screen_hash: item.screen_hash || prev.screen_hash,
          render_hash: item.render_hash || prev.render_hash,
          alert: item.alert,
        };
      } else {
        nextCache[item.session_id] = {
          ...(prev || {}),
          screen: item.screen ?? prev?.screen ?? '',
          ansi_screen: item.ansi ? (item.ansi_screen ?? prev?.ansi_screen ?? '') : '',
          ansi: Boolean(item.ansi),
          screen_hash: item.screen_hash || prev?.screen_hash || '',
          render_hash: item.render_hash || prev?.render_hash || '',
          alert: item.alert,
        };
      }
    }

    const nextSessions = state.sessions.map((s) => {
      const p = patchById.get(s.id);
      if (!p) return s;
      const nextState = p.state || s.state;
      const nextHash = p.screen_hash || s.screen_hash;
      const nextProg = p.progress || s.progress;
      if (nextState !== s.state || nextHash !== s.screen_hash || nextProg !== s.progress || p.alert !== s.alert) {
        sessionsChanged = true;
        return { ...s, state: nextState, screen_hash: nextHash, progress: nextProg, alert: p.alert ?? s.alert };
      }
      return s;
    });

    setState(sessionsChanged ? { inspectCache: nextCache, sessions: nextSessions } : { inspectCache: nextCache });
  };

  const refresh = async () => {
    const seq = ++refreshSeq;
    try {
      const data = await rpc<{
        managers?: string[];
        tasks?: WorkbenchState['tasks'];
        sessions?: SessionSummary[];
        watch?: WorkbenchState['watch'];
        space?: WorkbenchState['space'];
      }>('agentBridge/status', {
        dshSessionId: activeDshSessionId,
        workspaceCwd: activeWorkspaceCwd,
        progress: true,
      });
      if (seq !== refreshSeq) return data;
      const prevById = new Map(state.sessions.map((s) => [s.id, s]));
      const sessions = sortSessions(data.sessions || []);
      setState({
        connected: true,
        offlineError: '',
        managers: data.managers || [],
        tasks: data.tasks || [],
        sessions,
        watch: data.watch || state.watch,
        space: data.space || state.space,
      });
      if (dockMountCount > 0) {
        const spaceList = filterSpaceSessions(state, activeWorkspaceCwd);
        const selId = getSelectedSessionId(spaceList, activeWorkspaceCwd);
        if (selId) {
          const prev = prevById.get(selId);
          const next = sessions.find((s) => s.id === selId);
          if (
            next &&
            (!state.inspectCache[selId] ||
              !prev ||
              prev.state !== next.state ||
              prev.updated_at !== next.updated_at)
          ) {
            void inspectSession(selId, 40).catch(() => {});
          }
        }
        if (state.primaryMode === 'chat' && activeWorkspaceCwd) {
          void refreshSpaceFeed(activeWorkspaceCwd, false).catch(() => {});
        }
      }
      return data;
    } catch (err) {
      if (seq !== refreshSeq) return null;
      const message = err instanceof Error ? err.message : String(err);
      setState({ connected: false, offlineError: message });
      return null;
    }
  };

  const scheduleRefresh = () => {
    if (debounceTimer) return;
    debounceTimer = setTimeout(() => {
      debounceTimer = null;
      void refresh();
    }, 150);
  };

  const selectSession = (sessionId: string, cwd?: string) => {
    const key = currentSpaceKey(cwd);
    setState({ selectedBySpace: { ...state.selectedBySpace, [key]: sessionId } });
    if (sessionId) void inspectSession(sessionId, 40).catch(() => {});
  };

  const approveSession = async (sessionId: string, decision: string, expectedScreenHash: string) => {
    const zh = state.lang === 'zh';
    try {
      const res = await rpc('agentBridge/approve', {
        sessionId,
        decision,
        expectedScreenHash,
      });
      const nextConflicts = { ...state.conflicts };
      delete nextConflicts[sessionId];
      // Optimistically transition this session out of needs_approval immediately so
      // the approval box disappears without waiting for the backend poll round-trip.
      const optimisticSessions = state.sessions.map((s) =>
        s.id === sessionId ? { ...s, state: 'working', alert: undefined, screen_hash: '' } : s,
      );
      setState({ conflicts: nextConflicts, sessions: optimisticSessions });
      const decisionText =
        decision === 'approve_once'
          ? zh
            ? '已允许一次'
            : 'Approved once'
          : decision === 'approve_session'
            ? zh
              ? '已本会话允许'
              : 'Allowed for session'
            : zh
              ? '已拒绝'
              : 'Denied';
      showToast(decisionText);
      await refresh();
      void inspectSession(sessionId, 40).catch(() => {});
      return { ok: true, res };
    } catch (rawErr) {
      const err = rawErr as RpcError;
      const fresh = err?.details?.data;
      if (fresh && (fresh.fresh_screen || fresh.screen_hash)) {
        setState({
          conflicts: {
            ...state.conflicts,
            [sessionId]: {
              screenHash: fresh.screen_hash || '',
              freshScreen: fresh.fresh_screen || '',
              attachCmd: fresh.attach_cmd || '',
              message: err.message,
            },
          },
        });
        showToast(zh ? '终端画面已变化，请确认最新画面后再点' : 'Screen changed — review fresh screen', true);
      } else {
        showToast(err?.message || String(rawErr), true);
      }
      return { ok: false, error: err?.message || String(rawErr) };
    }
  };

  const sendInput = async (sessionId: string, text: string, idempotencyKey?: string) => {
    const zh = state.lang === 'zh';
    const clean = String(text || '').trim();
    if (!clean) return;
    try {
      await rpc('agentBridge/send', {
        sessionId,
        text: clean,
        ...(idempotencyKey ? { idempotency_key: idempotencyKey } : {}),
      });
      const nextDrafts = { ...state.drafts };
      delete nextDrafts[sessionId];
      setState({ drafts: nextDrafts });
      showToast(zh ? '已发送指令' : 'Instruction sent');
      await refresh();
      void inspectSession(sessionId, 40).catch(() => {});
    } catch (err) {
      showToast(err instanceof Error ? err.message : String(err), true);
      throw err;
    }
  };

  const refreshSpaceFeed = async (cwd: string, reset = false): Promise<void> => {
    const targetCwd = String(cwd || activeWorkspaceCwd || '').trim();
    if (!targetCwd) return;
    const switchedCwd = targetCwd !== state.spaceFeedCwd;
    const since = reset || switchedCwd ? 0 : state.spaceFeedMaxSeq;
    const out = await rpc<{ items?: SpaceFeedItem[]; max_seq?: number }>('agentBridge/spaceFeed', {
      dshSessionId: activeDshSessionId,
      cwd: targetCwd,
      since,
      limit: 80,
    });
    const incoming = Array.isArray(out?.items) ? out.items : [];
    const nextMaxSeq = typeof out?.max_seq === 'number' ? out.max_seq : since;
    if (reset || switchedCwd) {
      setState({
        spaceFeed: incoming,
        spaceFeedMaxSeq: nextMaxSeq,
        spaceFeedCwd: targetCwd,
      });
      return;
    }
    if (incoming.length === 0) {
      if (nextMaxSeq !== state.spaceFeedMaxSeq) {
        setState({ spaceFeedMaxSeq: nextMaxSeq });
      }
      return;
    }
    const existingSeqs = new Set(state.spaceFeed.map((it) => it.seq));
    const merged = [...state.spaceFeed];
    for (const item of incoming) {
      if (!existingSeqs.has(item.seq)) merged.push(item);
    }
    setState({
      spaceFeed: merged.slice(-200),
      spaceFeedMaxSeq: Math.max(state.spaceFeedMaxSeq, nextMaxSeq),
      spaceFeedCwd: targetCwd,
    });
  };

  const refreshSpaceGit = async (cwd: string): Promise<void> => {
    const targetCwd = String(cwd || activeWorkspaceCwd || '').trim();
    if (!targetCwd) return;
    try {
      const out = await rpc<SpaceGitSummary>('agentBridge/spaceGit', {
        dshSessionId: activeDshSessionId,
        cwd: targetCwd,
      });
      setState({
        spaceGit: out || { is_git: false },
        spaceGitCwd: targetCwd,
        gitDiffCache: {},
      });
    } catch {
      // Keep chat & terminal responsive even if git status fails or times out.
    }
  };

  const loadGitFileDiff = async (cwd: string, file: string): Promise<SpaceGitFileDiff> => {
    const targetCwd = String(cwd || activeWorkspaceCwd || '').trim();
    const cacheKey = `${targetCwd}::${file}`;
    try {
      const out = await rpc<SpaceGitFileDiff>('agentBridge/spaceGit', {
        dshSessionId: activeDshSessionId,
        cwd: targetCwd,
        file,
      });
      setState({ gitDiffCache: { ...state.gitDiffCache, [cacheKey]: out } });
      return out;
    } catch (err) {
      const failed: SpaceGitFileDiff = {
        is_git: true,
        file,
        error: err instanceof Error ? err.message : String(err),
      };
      setState({ gitDiffCache: { ...state.gitDiffCache, [cacheKey]: failed } });
      return failed;
    }
  };

  const addChatReceipt = (text: string, isError = false) => {
    const receipt = { id: `${Date.now()}-${Math.random()}`, text, isError, createdAt: Date.now() };
    setState({ chatReceipts: [...state.chatReceipts.slice(-19), receipt] });
  };

  const patchTaskPlanNode = async (taskId: string, nodeId: string, status: string) => {
    const zh = state.lang === 'zh';
    const out = await rpc<{ plan_nodes?: WorkbenchState['tasks'][number]['plan_nodes'] }>('agentBridge/taskPlan', {
      task_id: taskId,
      node_id: nodeId,
      status,
    });
    if (Array.isArray(out?.plan_nodes)) {
      const nextTasks = state.tasks.map((t) => (t.id === taskId ? { ...t, plan_nodes: out.plan_nodes } : t));
      setState({ tasks: nextTasks });
    }
    showToast(zh ? '已更新协作节点状态' : 'Updated flow node');
    await refresh();
  };

  const startWorker = async (input: StartWorkerInput) => {
    const zh = state.lang === 'zh';
    const out = await rpc<{ session_id?: string; task_id?: string }>('agentBridge/start', {
      ...input,
      dshSessionId: activeDshSessionId,
    });
    showToast(zh ? `已启动 ${input.worker}` : `Started ${input.worker}`);
    await refresh();
    if (out?.session_id) {
      selectSession(out.session_id, activeWorkspaceCwd);
    }
    return out;
  };

  const stopSession = async (sessionId: string) => {
    const zh = state.lang === 'zh';
    await rpc('agentBridge/inspect', { sessionId, stop: true, lines: 40 });
    showToast(zh ? '已发送中断信号' : 'Interrupt sent');
    await refresh();
    void inspectSession(sessionId, 40).catch(() => {});
  };

  const saveHandoff = async (sessionId: string, handoffNote: string) => {
    const zh = state.lang === 'zh';
    await rpc('agentBridge/inspect', { sessionId, handoffNote, lines: 25 });
    showToast(zh ? '已保存跨端交接备注' : 'Handoff note saved');
    await refresh();
  };

  const setWatch = async (patch: { mode?: string; taskId?: string }) => {
    const zh = state.lang === 'zh';
    if (!activeDshSessionId) {
      showToast(zh ? '当前窗口尚未绑定会话，无法修改同步模式' : 'No active DSH session', true);
      return;
    }
    const nextWatch = await rpc<WorkbenchState['watch']>('agentBridge/watchConfig', {
      dshSessionId: activeDshSessionId,
      cwd: activeWorkspaceCwd,
      ...patch,
    });
    setState({ watch: nextWatch });
    const modeText =
      nextWatch.mode === 'active'
        ? zh
          ? '已切换：全部完成/报错自动汇报'
          : 'Watch: Active'
        : nextWatch.mode === 'off'
          ? zh
            ? '已关闭后台同步'
            : 'Watch: Off'
          : zh
            ? '已切换：静默同步（不额外消耗回合）'
            : 'Watch: Quiet';
    showToast(modeText);
  };

  const feedToAgent = async (sessionId: string, instruction?: string) => {
    const zh = state.lang === 'zh';
    const res = await rpc<{ sent?: boolean; promptText?: string }>('agentBridge/feedToAgent', {
      dshSessionId: activeDshSessionId,
      sessionId,
      instruction,
    });
    if (res?.sent) {
      showToast(zh ? '已发给左侧 DeepSeek 分析' : 'Sent to DeepSeek conversation');
    } else if (res?.promptText) {
      const ok = await copyText(res.promptText);
      showToast(
        ok
          ? zh
            ? '当前为新建空白页，已复制诊断现场到剪贴板，粘贴发送即可'
            : 'Copied worker context — paste into composer to start'
          : zh
            ? '请先在左侧发送一条消息激活对话'
            : 'Send a message first to activate session',
      );
    }
  };

  const openDockAndSelect = (sessionId: string, cwd?: string) => {
    if (sessionId) selectSession(sessionId, cwd);
    try {
      ctx.sidebarRight?.openTab?.(TAB_KIND);
    } catch {
      // noop
    }
  };

  const startStreaming = () => {
    const ac = new AbortController();
    let lastEventId = '';
    let retryMs = 1500;
    const doFetch = globalThis.__DSH_TRANSPORT__?.fetch ?? globalThis.fetch.bind(globalThis);
    const eventsUrl = resolveApiUrl('events');

    const consume = async () => {
      while (!ac.signal.aborted) {
        let reader: ReadableStreamDefaultReader<Uint8Array> | null = null;
        try {
          const headers: Record<string, string> = { Accept: 'text/event-stream' };
          if (lastEventId) headers['Last-Event-ID'] = lastEventId;
          const resp = await doFetch(eventsUrl, { method: 'GET', headers, signal: ac.signal });
          if (!resp.ok || !resp.body) throw new Error(`HTTP ${resp.status}`);
          retryMs = 1500;
          void refresh();
          reader = resp.body.getReader();
          const decoder = new TextDecoder();
          let buf = '';
          while (!ac.signal.aborted) {
            const { value, done } = await reader.read();
            if (done) break;
            buf += decoder.decode(value, { stream: true });
            let nl: number;
            while ((nl = buf.indexOf('\n')) !== -1) {
              let line = buf.slice(0, nl);
              buf = buf.slice(nl + 1);
              if (line.endsWith('\r')) line = line.slice(0, -1);
              if (line.startsWith('id:')) lastEventId = line.slice(3).trim();
              else if (line.startsWith('data:')) scheduleRefresh();
            }
          }
        } catch (err) {
          if (!ac.signal.aborted) {
            setState({
              connected: false,
              offlineError: err instanceof Error ? err.message : 'Daemon event stream disconnected',
            });
          }
        } finally {
          if (reader) {
            try {
              await reader.cancel();
            } catch {
              // noop
            }
            try {
              reader.releaseLock();
            } catch {
              // noop
            }
          }
        }
        if (ac.signal.aborted) break;
        await sleepWithAbort(retryMs, ac.signal);
        retryMs = Math.min(retryMs * 2, 15000);
      }
    };

    void refresh();
    void consume();

    // Refresh live terminal screen every 2.5s ONLY while workbench tab is mounted, document is visible,
    // and a worker in this space is active.
    const pollTimer = setInterval(() => {
      if (dockMountCount <= 0 || !state.connected) return;
      if (typeof document !== 'undefined' && document.hidden) return;
      const spaceList = filterSpaceSessions(state, activeWorkspaceCwd);
      if (state.terminalLayout === 'grid' && spaceList.length > 0) {
        const ids = spaceList.slice(0, 8).map((s) => s.id);
        void inspectBatch(ids, 45, true).catch(() => {});
      } else {
        const selId = getSelectedSessionId(spaceList, activeWorkspaceCwd);
        const sel = spaceList.find((s) => s.id === selId);
        if (sel && (sel.state === 'working' || sel.state === 'starting' || sel.state === 'needs_approval')) {
          void inspectSession(sel.id, 40).catch(() => {});
        }
      }
      if (spaceList.some((s) => s.state === 'working' || s.state === 'starting')) {
        void refresh();
      }
    }, 2500);

    const onVisibility = () => {
      if (typeof document !== 'undefined' && !document.hidden && dockMountCount > 0) {
        void refresh();
      }
    };
    if (typeof document !== 'undefined') {
      document.addEventListener('visibilitychange', onVisibility);
    }

    return () => {
      ac.abort();
      clearInterval(pollTimer);
      if (typeof document !== 'undefined') {
        document.removeEventListener('visibilitychange', onVisibility);
      }
      if (debounceTimer) clearTimeout(debounceTimer);
      if (toastTimer) clearTimeout(toastTimer);
    };
  };

  return {
    getSnapshot: () => state,
    subscribe: (fn) => {
      listeners.add(fn);
      return () => listeners.delete(fn);
    },
    setActiveSpaceContext: (sessionId, cwd) => {
      let changed = false;
      if (sessionId && sessionId !== activeDshSessionId) {
        activeDshSessionId = sessionId;
        changed = true;
      }
      if (cwd !== undefined && cwd !== activeWorkspaceCwd) {
        activeWorkspaceCwd = cwd;
        changed = true;
      }
      if (changed) void refresh();
    },
    trackDockMount: (mounted) => {
      dockMountCount = Math.max(0, dockMountCount + (mounted ? 1 : -1));
      setState({ dockVisible: dockMountCount > 0 });
    },
    setShowAllSpaces: (v) => setState({ showAllSpaces: Boolean(v) }),
    setPrimaryMode: (mode) => setState({ primaryMode: mode === 'chat' ? 'chat' : 'terminal' }),
    setTerminalLayout: (layout) => setState({ terminalLayout: layout === 'grid' ? 'grid' : 'single' }),
    setLang: (lang) => setState({ lang: lang === 'en' ? 'en' : 'zh' }),
    setDraft: (sessionId, text) => setState({ drafts: { ...state.drafts, [sessionId]: text } }),
    dismissFailed: (sessionId) => setState({ dismissedFailed: { ...state.dismissedFailed, [sessionId]: true } }),
    getSelectedSessionId,
    selectSession,
    showToast,
    refresh,
    inspectSession,
    inspectBatch,
    approveSession,
    sendInput,
    refreshSpaceFeed,
    refreshSpaceGit,
    loadGitFileDiff,
    addChatReceipt,
    patchTaskPlanNode,
    startWorker,
    stopSession,
    saveHandoff,
    setWatch,
    feedToAgent,
    openDockAndSelect,
    startStreaming,
  };
}

export function useWorkbench(store: WorkbenchStore): WorkbenchState {
  const [snap, setSnap] = React.useState<WorkbenchState>(() => store.getSnapshot());
  React.useEffect(() => {
    setSnap(store.getSnapshot());
    return store.subscribe(() => setSnap(store.getSnapshot()));
  }, [store]);
  return snap;
}

// Hook-safe adapter reading DSH's exact sessionId + workspace cwd from props.useSessions
// (verified in @deepseek-ai/dsh-client-ui-sidebar-files/src/client/FilesBody.tsx).
export function withSpaceContext(
  Inner: React.ComponentType<ResolvedSpaceProps>,
): React.ComponentType<RawSpaceProps> {
  function WithSessionsHook(props: RawSpaceProps) {
    const sid = props.sessionId || '';
    const cwd = props.useSessions!((s) => s?.byId?.[sid]?.cwd || '');
    return React.createElement(Inner, { ...props, resolvedSessionId: sid, resolvedCwd: props.cwd || cwd || '' });
  }

  return function SpaceContextWrapper(props: RawSpaceProps) {
    if (typeof props?.useSessions === 'function') {
      return React.createElement(WithSessionsHook, props);
    }
    return React.createElement(Inner, {
      ...props,
      resolvedSessionId: props?.sessionId || '',
      resolvedCwd: props?.cwd || '',
    });
  };
}
