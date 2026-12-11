import * as React from 'react';
import type { ApprovalConflict, SessionSummary, WorkbenchStore } from './types.ts';
import { copyText } from './utils.ts';

export interface LatchedApproval {
  sessionId: string;
  hash: string;
  excerpt: string;
}

/**
 * Freeze the approval prompt hash the user actually read so background 2.5s polls
 * NEVER silently hot-swap expected_screen_hash under the user's cursor (TOCTOU guard).
 */
export function useLatchedApproval(
  session: SessionSummary | null,
  conflict: ApprovalConflict | null,
): {
  changed: boolean;
  effectiveHash: string;
  excerpt: string;
  loadLatest: () => void;
} {
  const [shown, setShown] = React.useState<LatchedApproval | null>(null);
  const latestHash = session ? conflict?.screenHash || session.screen_hash || '' : '';
  const latestExcerpt = session ? conflict?.freshScreen || session.alert?.excerpt || '' : '';

  React.useEffect(() => {
    if (!session || session.state !== 'needs_approval') {
      if (shown !== null) setShown(null);
      return;
    }
    if (!shown || shown.sessionId !== session.id) {
      if (latestHash) {
        setShown({ sessionId: session.id, hash: latestHash, excerpt: latestExcerpt });
      }
    } else if (conflict?.screenHash && conflict.screenHash !== shown.hash) {
      setShown({
        sessionId: session.id,
        hash: conflict.screenHash,
        excerpt: conflict.freshScreen || latestExcerpt,
      });
    }
  }, [session?.id, session?.state, latestHash, conflict?.screenHash]);

  const changed = Boolean(
    session &&
      session.state === 'needs_approval' &&
      shown &&
      shown.sessionId === session.id &&
      latestHash &&
      shown.hash !== latestHash,
  );

  return {
    changed,
    effectiveHash: shown?.hash || latestHash,
    excerpt: shown?.excerpt || latestExcerpt,
    loadLatest: () => {
      if (session) {
        setShown({ sessionId: session.id, hash: latestHash, excerpt: latestExcerpt });
      }
    },
  };
}

export function WorkbenchApprovalCard(props: {
  session: SessionSummary;
  conflict: ApprovalConflict | null;
  busy: boolean;
  zh: boolean;
  onApprove: (decision: string, hash: string) => void;
}) {
  const { session, conflict, busy, zh, onApprove } = props;
  const latched = useLatchedApproval(session, conflict);

  return (
    <div className="ab-approval-card">
      <div className="ab-between">
        <strong style={{ fontSize: '12px' }}>
          {latched.changed
            ? zh
              ? '⚠ 终端已出现新的授权请求，旧卡片已锁定'
              : '⚠ New approval prompt detected — old card locked'
            : conflict
              ? zh
                ? '⚠ 终端画面已变化，请确认最新内容'
                : '⚠ Screen changed — confirm latest prompt'
              : zh
                ? '⚠ 需要你的授权确认'
                : '⚠ Approval required'}
        </strong>
        <span className="ab-muted">{`${session.worker}@${session.manager}`}</span>
      </div>
      {latched.excerpt ? <pre className="ab-pre compact">{latched.excerpt}</pre> : null}
      {latched.changed ? (
        <div className="ab-row">
          <button type="button" className="ab-btn primary" onClick={latched.loadLatest}>
            {zh ? '查看并切换到新授权' : 'Load new prompt'}
          </button>
        </div>
      ) : (
        <div className="ab-row">
          <button
            type="button"
            className="ab-btn primary"
            disabled={busy || !latched.effectiveHash}
            onClick={() => onApprove('approve_once', latched.effectiveHash)}
          >
            {zh ? '✓ 允许一次' : 'Approve once'}
          </button>
          <button
            type="button"
            className="ab-btn warn"
            disabled={busy || !latched.effectiveHash}
            onClick={() => onApprove('approve_session', latched.effectiveHash)}
          >
            {zh ? '本会话允许' : 'Allow session'}
          </button>
          <button
            type="button"
            className="ab-btn danger"
            disabled={busy || !latched.effectiveHash}
            onClick={() => onApprove('deny', latched.effectiveHash)}
          >
            {zh ? '✗ 拒绝' : 'Deny'}
          </button>
        </div>
      )}
    </div>
  );
}

export function AuthLoginCard(props: {
  session: SessionSummary;
  effectiveHash: string;
  busy: boolean;
  zh: boolean;
  store: WorkbenchStore;
  onCancel: () => void;
}) {
  const { session, effectiveHash, busy, zh, store, onCancel } = props;
  const loginUrl = session.alert?.suggestions?.[0];
  if (!loginUrl) return null;

  return (
    <div className="ab-approval-card">
      <div className="ab-between">
        <strong style={{ fontSize: '12px' }}>{zh ? '🔐 需要浏览器登录认证' : '🔐 Browser login required'}</strong>
        <span className="ab-muted">{`${session.worker}@${session.manager}`}</span>
      </div>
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
          {zh ? '复制完整链接' : 'Copy URL'}
        </button>
        <button type="button" className="ab-btn danger" disabled={busy || !effectiveHash} onClick={onCancel}>
          {zh ? '取消 (Esc)' : 'Cancel (Esc)'}
        </button>
      </div>
    </div>
  );
}
