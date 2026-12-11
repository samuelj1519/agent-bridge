import * as React from 'react';
import { parseANSILines, type AnsiSpan } from './ansi.ts';
import { AuthLoginCard, WorkbenchApprovalCard } from './ApprovalCard.tsx';
import type { ApprovalConflict, InspectOutput, SessionSummary, WorkbenchState, WorkbenchStore } from './types.ts';
import { stateLabel } from './utils.ts';

function readIsDarkTheme(): boolean {
  if (typeof document === 'undefined' || !document.body) return false;
  if (document.body.hasAttribute('data-ds-dark-theme')) return true;
  const dt = document.documentElement?.getAttribute('data-theme') || document.body.getAttribute('data-theme');
  if (dt === 'dark') return true;
  if (dt === 'light') return false;
  return Boolean(document.documentElement?.classList?.contains('dark'));
}

export function useDarkTheme(): boolean {
  const [dark, setDark] = React.useState<boolean>(() => readIsDarkTheme());

  React.useEffect(() => {
    if (typeof document === 'undefined' || !document.body || typeof MutationObserver === 'undefined') return;
    const sync = () => setDark(readIsDarkTheme());
    sync();
    const obs = new MutationObserver(sync);
    obs.observe(document.body, { attributes: true, attributeFilter: ['data-ds-dark-theme', 'data-theme', 'class'] });
    if (document.documentElement) {
      obs.observe(document.documentElement, { attributes: true, attributeFilter: ['data-theme', 'class'] });
    }
    return () => obs.disconnect();
  }, []);

  return dark;
}

function renderSpan(span: AnsiSpan, key: number): React.ReactNode {
  const classes: string[] = [];
  if (span.bold) classes.push('ab-term-bold');
  if (span.dim) classes.push('ab-term-dim');
  if (span.italic) classes.push('ab-term-italic');
  if (span.underline) classes.push('ab-term-underline');
  if (span.strike) classes.push('ab-term-strike');

  const style: React.CSSProperties | undefined =
    span.fg || span.bg ? { color: span.fg, backgroundColor: span.bg } : undefined;

  if (classes.length === 0 && !style) {
    return span.text;
  }
  return (
    <span key={key} className={classes.length > 0 ? classes.join(' ') : undefined} style={style}>
      {span.text}
    </span>
  );
}

export function AnsiScreen(props: {
  inspected: InspectOutput | null;
  zh: boolean;
  compact?: boolean;
}) {
  const { inspected, zh, compact } = props;
  const dark = useDarkTheme();
  const preRef = React.useRef<HTMLPreElement | null>(null);
  const stickBottomRef = React.useRef(true);

  const isANSI = Boolean(inspected?.ansi && inspected?.ansi_screen);
  const rawText = isANSI ? inspected?.ansi_screen || '' : inspected?.screen || '';

  const lines = React.useMemo(() => parseANSILines(rawText, isANSI, dark), [rawText, isANSI, dark]);

  React.useEffect(() => {
    const el = preRef.current;
    if (el && stickBottomRef.current) {
      el.scrollTop = el.scrollHeight;
    }
  }, [rawText]);

  const handleScroll = () => {
    const el = preRef.current;
    if (!el) return;
    stickBottomRef.current = el.scrollHeight - el.scrollTop - el.clientHeight < 36;
  };

  if (!rawText) {
    return (
      <pre ref={preRef} className={`ab-pre${compact ? ' compact' : ''}`}>
        {inspected
          ? zh
            ? '（当前终端暂无文本输出）'
            : '(terminal screen is empty)'
          : zh
            ? '正在读取实时终端画面…'
            : 'Loading live screen…'}
      </pre>
    );
  }

  return (
    <pre ref={preRef} className={`ab-pre${compact ? ' compact' : ''}`} onScroll={handleScroll}>
      {lines.map((spans, lineIdx) => (
        <span key={lineIdx} className="ab-term-line">
          {spans.map((sp, spanIdx) => renderSpan(sp, spanIdx))}
        </span>
      ))}
    </pre>
  );
}

const MAX_DEFAULT_EXPANDED_PANES = 4;

export function TerminalGridView(props: {
  sessions: SessionSummary[];
  snap: WorkbenchState;
  cwd: string;
  zh: boolean;
  busy: boolean;
  store: WorkbenchStore;
  runAction: (fn: () => Promise<unknown>) => Promise<void>;
  onFocusSingle: (sessionId: string) => void;
}) {
  const { sessions, snap, cwd, zh, busy, store, runAction, onFocusSingle } = props;
  const [pinnedIds, setPinnedIds] = React.useState<string[]>([]);

  // Expand up to 4 active/highest-priority sessions by default, plus any explicitly pinned session.
  const { expanded, collapsed } = React.useMemo(() => {
    const pinnedSet = new Set(pinnedIds);
    const exp: SessionSummary[] = [];
    const col: SessionSummary[] = [];
    for (const s of sessions) {
      const isUrgentOrActive =
        s.state === 'needs_approval' ||
        s.state === 'needs_input' ||
        s.state === 'failed' ||
        s.state === 'working' ||
        s.state === 'starting';
      if (pinnedSet.has(s.id) || (exp.length < MAX_DEFAULT_EXPANDED_PANES && (isUrgentOrActive || exp.length < 4))) {
        exp.push(s);
      } else {
        col.push(s);
      }
    }
    return { expanded: exp, collapsed: col };
  }, [sessions, pinnedIds]);

  const expandedIdsKey = expanded.map((s) => s.id).join(',');

  // Fetch initial batch screens immediately when expanded set changes.
  React.useEffect(() => {
    if (!expandedIdsKey) return;
    void store.inspectBatch(expandedIdsKey.split(','), 45, true).catch(() => {});
  }, [expandedIdsKey, store]);

  const togglePin = (id: string) => {
    setPinnedIds((prev) => (prev.includes(id) ? prev.filter((x) => x !== id) : [...prev, id]));
  };

  return (
    <div className="ab-grid-wrap">
      {collapsed.length > 0 ? (
        <div className="ab-grid-collapsed">
          <span className="ab-muted" style={{ fontSize: '11px' }}>
            {zh ? '已折叠空闲窗格：' : 'Collapsed panes:'}
          </span>
          {collapsed.map((s) => (
            <button
              key={s.id}
              type="button"
              className="ab-btn sm"
              title={zh ? '点击展开到并排网格' : 'Click to expand in grid'}
              onClick={() => togglePin(s.id)}
            >
              <span className={`ab-dot ${s.state}`} />
              <span>{`${s.worker}@${s.manager}`}</span>
              <span className="ab-muted">{stateLabel(s.state, zh)}</span>
            </button>
          ))}
        </div>
      ) : null}

      <div className="ab-grid">
        {expanded.map((s) => {
          const inspected = snap.inspectCache[s.id] || null;
          const conflict: ApprovalConflict | null = snap.conflicts[s.id] || null;
          const draft = snap.drafts[s.id] || '';
          const effectiveAuthHash = conflict?.screenHash || s.screen_hash || '';
          const cellAlertClass =
            s.state === 'failed'
              ? ' ab-cell-failed'
              : s.state === 'needs_approval' || s.state === 'needs_input'
                ? ' ab-cell-alert'
                : '';

          return (
            <div key={s.id} className={`ab-grid-cell${cellAlertClass}`}>
              <div className="ab-grid-head">
                <div className="ab-row ab-grow" style={{ minWidth: 0 }}>
                  <span className={`ab-dot ${s.state}`} />
                  <strong style={{ fontSize: '12px' }}>{s.worker}</strong>
                  <span className="ab-muted" style={{ fontSize: '11px' }}>
                    {s.manager}
                  </span>
                  <span
                    className={`ab-badge${
                      s.state === 'needs_approval' || s.state === 'needs_input'
                        ? ' warn'
                        : s.state === 'failed'
                          ? ' err'
                          : ''
                    }`}
                  >
                    {stateLabel(s.state, zh)}
                  </span>
                  {inspected?.ansi ? (
                    <span className="ab-muted" style={{ fontSize: '10px' }}>
                      ANSI
                    </span>
                  ) : null}
                </div>
                <div className="ab-row">
                  <button
                    type="button"
                    className="ab-btn sm"
                    title={zh ? '切到单窗专注视图' : 'Focus single pane'}
                    onClick={() => {
                      store.selectSession(s.id, cwd);
                      onFocusSingle(s.id);
                    }}
                  >
                    {zh ? '聚焦' : 'Focus'}
                  </button>
                  <button
                    type="button"
                    className="ab-btn sm"
                    title={zh ? '立即刷新该窗格' : 'Refresh pane'}
                    onClick={() => void runAction(() => store.inspectSession(s.id, 45))}
                  >
                    ↻
                  </button>
                </div>
              </div>

              {s.state === 'needs_approval' ? (
                <div style={{ padding: '8px 8px 0' }}>
                  <WorkbenchApprovalCard
                    session={s}
                    conflict={conflict}
                    busy={busy}
                    zh={zh}
                    onApprove={(decision, hash) => void runAction(() => store.approveSession(s.id, decision, hash))}
                  />
                </div>
              ) : null}

              {s.state === 'needs_input' && s.alert?.category === 'auth_login' ? (
                <div style={{ padding: '8px 8px 0' }}>
                  <AuthLoginCard
                    session={s}
                    effectiveHash={effectiveAuthHash}
                    busy={busy}
                    zh={zh}
                    store={store}
                    onCancel={() => void runAction(() => store.approveSession(s.id, 'deny', effectiveAuthHash))}
                  />
                </div>
              ) : null}

              <AnsiScreen inspected={inspected} zh={zh} />

              <div className="ab-grid-foot">
                <input
                  className="ab-input ab-grow"
                  disabled={s.state === 'needs_approval' || s.state === 'exited'}
                  value={draft}
                  placeholder={
                    s.state === 'needs_approval'
                      ? zh
                        ? '请先完成上方授权…'
                        : 'Resolve approval above…'
                      : zh
                        ? `向 ${s.worker} 发指令 (Enter)…`
                        : `Send to ${s.worker} (Enter)…`
                  }
                  onChange={(e) => store.setDraft(s.id, e.target.value)}
                  onKeyDown={(e) => {
                    if (e.key === 'Enter' && !e.shiftKey && draft.trim()) {
                      e.preventDefault();
                      void runAction(() => store.sendInput(s.id, draft));
                    }
                  }}
                />
                <button
                  type="button"
                  className="ab-btn sm primary"
                  disabled={busy || s.state === 'needs_approval' || s.state === 'exited' || !draft.trim()}
                  onClick={() => void runAction(() => store.sendInput(s.id, draft))}
                >
                  {zh ? '发' : 'Send'}
                </button>
              </div>
            </div>
          );
        })}
      </div>
    </div>
  );
}
