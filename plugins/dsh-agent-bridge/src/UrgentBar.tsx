import * as React from 'react';
import { useLatchedApproval } from './ApprovalCard.tsx';
import { useWorkbench, withSpaceContext } from './store.ts';
import type { ResolvedSpaceProps, WorkbenchStore } from './types.ts';
import { copyText, filterSpaceSessions, stateLabel } from './utils.ts';

// ---- L2: Space-Scoped Urgent Alert Bar (auto-hides when L3 Workbench is already viewing it) ----
export function makeUrgentAlertBar(store: WorkbenchStore) {
  return withSpaceContext(function SpaceUrgentBar(props: ResolvedSpaceProps) {
    const snap = useWorkbench(store);
    const zh = snap.lang === 'zh';
    const sid = props.resolvedSessionId;
    const cwd = props.resolvedCwd;
    const [idx, setIdx] = React.useState(0);
    const [busy, setBusy] = React.useState(false);

    React.useEffect(() => {
      store.setActiveSpaceContext(sid, cwd);
    }, [sid, cwd]);

    const spaceSessions = React.useMemo(() => filterSpaceSessions(snap, cwd), [snap, cwd]);
    const alerts = React.useMemo(
      () =>
        spaceSessions.filter(
          (s) =>
            s.state === 'needs_approval' ||
            s.state === 'needs_input' ||
            (s.state === 'failed' && !snap.dismissedFailed[s.id]),
        ),
      [spaceSessions, snap.dismissedFailed],
    );

    const cur = alerts.length > 0 ? alerts[idx % alerts.length] : null;
    const curConflict = cur ? snap.conflicts[cur.id] || null : null;
    const latched = useLatchedApproval(cur, curConflict);

    if (!snap.connected || !cur) return null;

    const safeIdx = idx % alerts.length;
    const selectedInDock = store.getSelectedSessionId(spaceSessions, cwd);
    // Never duplicate the exact same approval card when the right Workbench is open on this worker.
    if (snap.dockVisible && selectedInDock === cur.id) return null;

    const draft = snap.drafts[cur.id] || '';
    const loginUrl = cur.alert?.category === 'auth_login' ? cur.alert?.suggestions?.[0] : undefined;

    const doApprove = async (decision: string) => {
      setBusy(true);
      await store.approveSession(cur.id, decision, latched.effectiveHash);
      setBusy(false);
    };

    return (
      <div className={`ab-urgent-bar${cur.state === 'failed' ? ' ab-failed' : ''}`}>
        <div className="ab-between">
          <div className="ab-row ab-grow">
            <span className={`ab-dot ${cur.state}`} />
            <strong>{`${cur.worker} (${cur.manager})`}</strong>
            <span className="ab-muted">{stateLabel(cur.state, zh)}</span>
            {cur.title ? <span className="ab-ellipsis ab-grow ab-muted">{cur.title}</span> : null}
          </div>
          <div className="ab-row">
            {alerts.length > 1 ? (
              <span className="ab-row">
                <span className="ab-muted">{`${safeIdx + 1}/${alerts.length}`}</span>
                <button
                  type="button"
                  className="ab-btn sm"
                  onClick={() => setIdx((safeIdx - 1 + alerts.length) % alerts.length)}
                >
                  ‹
                </button>
                <button
                  type="button"
                  className="ab-btn sm"
                  onClick={() => setIdx((safeIdx + 1) % alerts.length)}
                >
                  ›
                </button>
              </span>
            ) : null}
            <button type="button" className="ab-btn sm" onClick={() => store.openDockAndSelect(cur.id, cwd)}>
              {zh ? '在右侧查看' : 'Open'}
            </button>
          </div>
        </div>

        {latched.excerpt ? <pre className="ab-pre compact">{latched.excerpt}</pre> : null}

        {cur.state === 'needs_approval' ? (
          latched.changed ? (
            <div className="ab-row">
              <span className="ab-muted">
                {zh ? '检测到新的授权请求，旧按钮已锁定：' : 'New prompt detected — old buttons locked:'}
              </span>
              <button type="button" className="ab-btn primary" onClick={latched.loadLatest}>
                {zh ? '查看新授权' : 'Load new prompt'}
              </button>
            </div>
          ) : (
            <div className="ab-row">
              <button
                type="button"
                className="ab-btn primary"
                disabled={busy || !latched.effectiveHash}
                onClick={() => void doApprove('approve_once')}
              >
                {zh ? '允许一次' : 'Approve once'}
              </button>
              <button
                type="button"
                className="ab-btn warn"
                disabled={busy || !latched.effectiveHash}
                onClick={() => void doApprove('approve_session')}
              >
                {zh ? '本会话允许' : 'Allow session'}
              </button>
              <button
                type="button"
                className="ab-btn danger"
                disabled={busy || !latched.effectiveHash}
                onClick={() => void doApprove('deny')}
              >
                {zh ? '拒绝' : 'Deny'}
              </button>
              {cur.attach_cmd ? (
                <button
                  type="button"
                  className="ab-btn"
                  onClick={async () => {
                    await copyText(cur.attach_cmd!);
                    store.showToast(zh ? `已复制：${cur.attach_cmd}` : `Copied: ${cur.attach_cmd}`);
                  }}
                >
                  {zh ? '复制接管命令' : 'Copy attach'}
                </button>
              ) : null}
            </div>
          )
        ) : null}

        {cur.state === 'needs_input' ? (
          loginUrl ? (
            <div className="ab-row">
              <a
                href={loginUrl}
                target="_blank"
                rel="noopener noreferrer"
                className="ab-btn primary"
                style={{ textDecoration: 'none' }}
              >
                {zh ? '在浏览器打开登录链接' : 'Open login URL'}
              </a>
              <button
                type="button"
                className="ab-btn"
                onClick={async () => {
                  await copyText(loginUrl);
                  store.showToast(zh ? '已复制完整登录链接' : 'Copied login URL');
                }}
              >
                {zh ? '复制链接' : 'Copy URL'}
              </button>
              <button
                type="button"
                className="ab-btn danger"
                disabled={busy || !latched.effectiveHash}
                onClick={() => void doApprove('deny')}
              >
                {zh ? '取消 (Esc)' : 'Cancel (Esc)'}
              </button>
            </div>
          ) : (
            <div className="ab-row">
              <input
                className="ab-input ab-grow"
                value={draft}
                placeholder={zh ? '输入回复并按 Enter 发送给该工作 Agent…' : 'Type reply and press Enter…'}
                onChange={(e) => store.setDraft(cur.id, e.target.value)}
                onKeyDown={(e) => {
                  if (e.key === 'Enter' && !e.shiftKey && draft.trim()) {
                    e.preventDefault();
                    setBusy(true);
                    void store.sendInput(cur.id, draft).finally(() => setBusy(false));
                  }
                }}
              />
              <button
                type="button"
                className="ab-btn primary"
                disabled={busy || !draft.trim()}
                onClick={() => {
                  setBusy(true);
                  void store.sendInput(cur.id, draft).finally(() => setBusy(false));
                }}
              >
                {zh ? '发送' : 'Send'}
              </button>
            </div>
          )
        ) : null}

        {cur.state === 'failed' ? (
          <div className="ab-row">
            <button
              type="button"
              className="ab-btn primary"
              disabled={busy}
              onClick={() => {
                setBusy(true);
                void store.feedToAgent(cur.id).finally(() => setBusy(false));
              }}
            >
              {zh ? '交给左侧 DeepSeek 排查' : 'Ask DeepSeek'}
            </button>
            <button type="button" className="ab-btn" onClick={() => store.dismissFailed(cur.id)}>
              {zh ? '忽略' : 'Dismiss'}
            </button>
          </div>
        ) : null}
      </div>
    );
  });
}
