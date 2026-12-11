export const CSS_TEXT = `
  .ab-pill {
    display: inline-flex; align-items: center; gap: 6px;
    height: 28px; padding: 0 11px; border-radius: 999px;
    border: 1px solid var(--dsw-alias-border-subtle, rgba(128,128,128,0.28));
    background: var(--dsw-alias-bg-surface, transparent);
    color: var(--dsw-alias-text-primary, inherit);
    font-size: 12px; font-weight: 500; cursor: pointer;
    white-space: nowrap; transition: background 120ms ease, border-color 120ms ease;
  }
  .ab-pill:hover { background: var(--dsw-alias-bg-hover, rgba(128,128,128,0.12)); }
  .ab-pill.ab-alert {
    border-color: var(--dsw-alias-warning-border, #f59e0b);
    background: var(--dsw-alias-warning-bg, rgba(245,158,11,0.12));
  }
  .ab-dot {
    width: 7px; height: 7px; border-radius: 50%; flex-shrink: 0;
    background: var(--dsw-alias-text-tertiary, #94a3b8);
  }
  .ab-dot.working, .ab-dot.starting { background: #3b82f6; }
  .ab-dot.needs_approval, .ab-dot.needs_input { background: #f59e0b; }
  .ab-dot.failed { background: #ef4444; }
  .ab-dot.idle { background: #10b981; }
  .ab-dot.exited { background: #94a3b8; }

  .ab-urgent-bar {
    display: flex; flex-direction: column; gap: 8px;
    padding: 10px 12px; margin-bottom: 8px; border-radius: 10px;
    border: 1px solid var(--dsw-alias-warning-border, rgba(245,158,11,0.55));
    background: var(--dsw-alias-bg-elevated, var(--dsw-alias-bg-surface, rgba(245,158,11,0.06)));
    color: var(--dsw-alias-text-primary, inherit);
    font-size: 13px;
  }
  .ab-urgent-bar.ab-failed {
    border-color: var(--dsw-alias-danger-border, rgba(239,68,68,0.55));
  }

  .ab-row { display: flex; align-items: center; gap: 6px; flex-wrap: wrap; }
  .ab-between { display: flex; align-items: center; justify-content: space-between; gap: 8px; }
  .ab-grow { flex: 1 1 auto; min-width: 0; }
  .ab-ellipsis { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .ab-muted { color: var(--dsw-alias-text-secondary, #64748b); font-size: 12px; }

  .ab-btn {
    display: inline-flex; align-items: center; justify-content: center; gap: 4px;
    height: 28px; padding: 0 10px; border-radius: 7px; font-size: 12px; font-weight: 500;
    border: 1px solid var(--dsw-alias-border-subtle, rgba(128,128,128,0.28));
    background: var(--dsw-alias-bg-surface, transparent);
    color: var(--dsw-alias-text-primary, inherit);
    cursor: pointer; white-space: nowrap; transition: background 100ms ease;
  }
  .ab-btn.sm { height: 24px; padding: 0 8px; font-size: 11px; }
  .ab-btn:hover:not(:disabled) { background: var(--dsw-alias-bg-hover, rgba(128,128,128,0.1)); }
  .ab-btn:disabled { opacity: 0.45; cursor: not-allowed; }
  .ab-btn.primary {
    background: var(--dsw-alias-accent-bg, #2563eb);
    border-color: var(--dsw-alias-accent-bg, #2563eb);
    color: #ffffff;
  }
  .ab-btn.primary:hover:not(:disabled) { opacity: 0.92; background: var(--dsw-alias-accent-bg, #2563eb); }
  .ab-btn.warn { border-color: rgba(245,158,11,0.6); color: #b45309; }
  .ab-btn.danger { border-color: rgba(239,68,68,0.55); color: #dc2626; }
  .ab-btn.active {
    background: var(--dsw-alias-bg-selected, rgba(37,99,235,0.12));
    border-color: var(--dsw-alias-accent-border, rgba(37,99,235,0.45));
  }

  .ab-input, .ab-select, .ab-textarea {
    width: 100%; box-sizing: border-box;
    padding: 7px 10px; border-radius: 7px; font-size: 12px;
    border: 1px solid var(--dsw-alias-border-subtle, rgba(128,128,128,0.3));
    background: var(--dsw-alias-bg-input, var(--dsw-alias-bg-surface, transparent));
    color: var(--dsw-alias-text-primary, inherit);
    font-family: inherit;
  }
  .ab-input.ab-grow { width: auto; flex: 1 1 0; min-width: 0; }

  .ab-wb {
    position: relative; display: flex; flex-direction: column; height: 100%; min-height: 0;
    color: var(--dsw-alias-text-primary, inherit);
    font-size: var(--dsh-content-font-size, 13px);
  }
  .ab-wb-header {
    display: flex; align-items: center; justify-content: space-between; gap: 8px;
    padding: 8px 12px; flex-shrink: 0;
    border-bottom: 1px solid var(--dsw-alias-border-subtle, rgba(128,128,128,0.18));
  }
  .ab-space-title {
    display: inline-flex; align-items: center; gap: 6px;
    font-size: 13px; font-weight: 600; min-width: 0;
  }

  .ab-tabbar {
    display: flex; align-items: center; gap: 4px;
    padding: 6px 10px 0; overflow-x: auto; flex-shrink: 0;
    border-bottom: 1px solid var(--dsw-alias-border-subtle, rgba(128,128,128,0.18));
  }
  .ab-tab {
    display: inline-flex; align-items: center; gap: 6px;
    padding: 7px 11px; border: none; border-bottom: 2px solid transparent;
    background: transparent; color: var(--dsw-alias-text-secondary, #64748b);
    font-size: 12px; font-weight: 500; cursor: pointer; white-space: nowrap;
    border-radius: 6px 6px 0 0; transition: color 100ms ease, background 100ms ease;
  }
  .ab-tab:hover { background: var(--dsw-alias-bg-hover, rgba(128,128,128,0.08)); color: var(--dsw-alias-text-primary, inherit); }
  .ab-tab.active {
    color: var(--dsw-alias-text-primary, inherit); font-weight: 600;
    border-bottom-color: var(--dsw-alias-accent-bg, #2563eb);
    background: var(--dsw-alias-bg-subtle, rgba(37,99,235,0.06));
  }
  .ab-tab-sub { font-size: 10px; opacity: 0.7; }

  .ab-wb-main {
    flex: 1 1 auto; min-height: 0; display: flex; flex-direction: column;
    padding: 10px 12px; gap: 10px; overflow: hidden;
  }
  .ab-approval-card {
    display: flex; flex-direction: column; gap: 8px; padding: 10px 12px;
    border-radius: 9px; flex-shrink: 0;
    border: 1px solid var(--dsw-alias-warning-border, rgba(245,158,11,0.55));
    background: var(--dsw-alias-warning-bg, rgba(245,158,11,0.08));
  }
  .ab-screen-wrap {
    flex: 1 1 auto; min-height: 140px; display: flex; flex-direction: column;
    border: 1px solid var(--dsw-alias-border-subtle, rgba(128,128,128,0.2));
    border-radius: 9px; overflow: hidden;
    background: var(--dsw-alias-bg-code, rgba(15,23,42,0.04));
  }
  .ab-screen-bar {
    display: flex; align-items: center; justify-content: space-between; gap: 8px;
    padding: 6px 10px; flex-shrink: 0;
    border-bottom: 1px solid var(--dsw-alias-border-subtle, rgba(128,128,128,0.16));
    background: var(--dsw-alias-bg-subtle, rgba(128,128,128,0.04));
  }
  .ab-pre {
    margin: 0; padding: 10px 12px; flex: 1 1 auto; overflow: auto;
    font-family: var(--dsh-font-family-code, ui-monospace, SFMono-Regular, Menlo, monospace);
    font-size: var(--dsh-code-font-size, 12px);
    line-height: 1.5; white-space: pre-wrap; word-break: break-word;
    color: var(--dsw-alias-text-primary, inherit);
  }
  .ab-pre.compact { max-height: 150px; border-radius: 6px; padding: 8px 10px; background: var(--dsw-alias-bg-code, rgba(15,23,42,0.05)); }

  .ab-wb-actions {
    display: flex; align-items: center; justify-content: space-between; gap: 8px;
    flex-wrap: wrap; flex-shrink: 0;
  }
  .ab-wb-footer {
    display: flex; align-items: center; gap: 8px; padding: 8px 12px; flex-shrink: 0;
    border-top: 1px solid var(--dsw-alias-border-subtle, rgba(128,128,128,0.18));
  }

  .ab-popover {
    position: absolute; top: 44px; right: 12px; z-index: 40; width: 276px;
    padding: 12px; border-radius: 10px; display: flex; flex-direction: column; gap: 10px;
    border: 1px solid var(--dsw-alias-border-subtle, rgba(128,128,128,0.28));
    background: var(--dsw-alias-bg-elevated, var(--dsw-alias-bg-surface, #ffffff));
    box-shadow: 0 10px 28px rgba(0,0,0,0.16);
  }
  body[data-ds-dark-theme] .ab-popover {
    background: var(--dsw-alias-bg-elevated, #1e293b);
  }
  .ab-pop-section { display: flex; flex-direction: column; gap: 6px; }
  .ab-pop-label { font-size: 11px; font-weight: 600; color: var(--dsw-alias-text-secondary, #64748b); }
  .ab-divider { height: 1px; background: var(--dsw-alias-border-subtle, rgba(128,128,128,0.18)); }

  .ab-empty {
    flex: 1 1 auto; display: flex; flex-direction: column; align-items: center; justify-content: center;
    gap: 10px; padding: 28px 20px; text-align: center;
  }
  .ab-start-panel {
    padding: 12px; display: flex; flex-direction: column; gap: 8px; flex-shrink: 0;
    border-bottom: 1px solid var(--dsw-alias-border-subtle, rgba(128,128,128,0.2));
    background: var(--dsw-alias-bg-subtle, rgba(128,128,128,0.04));
  }
  .ab-toast {
    position: absolute; bottom: 58px; left: 50%; transform: translateX(-50%);
    z-index: 50; max-width: 90%; padding: 7px 12px; border-radius: 8px;
    font-size: 12px; font-weight: 500;
    background: rgba(15, 23, 42, 0.92); color: #f8fafc;
    box-shadow: 0 6px 18px rgba(0,0,0,0.2);
  }
  .ab-toast.err { background: rgba(185, 28, 28, 0.94); color: #ffffff; }
  .ab-badge {
    display: inline-flex; align-items: center; padding: 1px 6px; border-radius: 999px;
    font-size: 11px; font-weight: 500;
    border: 1px solid var(--dsw-alias-border-subtle, rgba(128,128,128,0.28));
  }
  .ab-badge.warn { border-color: rgba(245,158,11,0.65); color: #d97706; }
  .ab-badge.err { border-color: rgba(239,68,68,0.65); color: #dc2626; }
  .ab-timeline { display: flex; flex-direction: column; gap: 6px; padding: 10px 12px; overflow: auto; flex: 1 1 auto; }
  .ab-timeline-item {
    display: flex; align-items: baseline; gap: 8px; font-size: 12px;
    padding: 5px 8px; border-radius: 6px;
    background: var(--dsw-alias-bg-subtle, rgba(128,128,128,0.06));
  }
  .ab-tool-card {
    border: 1px solid var(--dsw-alias-border-subtle, rgba(128,128,128,0.22));
    border-radius: 8px; padding: 7px 10px; margin: 4px 0; font-size: 12px;
    background: var(--dsw-alias-bg-surface, transparent);
  }
  .ab-tool-head {
    display: flex; align-items: center; justify-content: space-between; gap: 8px;
    cursor: pointer; user-select: none;
  }

  .ab-term-line { display: block; min-height: 1.5em; }
  .ab-term-dim { opacity: 0.68; }
  .ab-term-bold { font-weight: 600; }
  .ab-term-italic { font-style: italic; }
  .ab-term-underline { text-decoration: underline; }
  .ab-term-strike { text-decoration: line-through; }

  .ab-seg {
    display: inline-flex; align-items: center; padding: 2px; border-radius: 7px;
    border: 1px solid var(--dsw-alias-border-subtle, rgba(128,128,128,0.24));
    background: var(--dsw-alias-bg-subtle, rgba(128,128,128,0.06));
  }
  .ab-seg-btn {
    border: none; background: transparent; color: var(--dsw-alias-text-secondary, #64748b);
    height: 22px; padding: 0 8px; border-radius: 5px; font-size: 11px; font-weight: 500;
    cursor: pointer; white-space: nowrap;
  }
  .ab-seg-btn.active {
    background: var(--dsw-alias-bg-selected, rgba(37,99,235,0.16));
    color: var(--dsw-alias-text-primary, inherit);
    box-shadow: inset 0 0 0 1px var(--dsw-alias-accent-border, rgba(37,99,235,0.45));
    font-weight: 600;
  }

  .ab-narrow-banner {
    padding: 6px 10px; border-radius: 7px; font-size: 11px; flex-shrink: 0;
    border: 1px solid var(--dsw-alias-border-subtle, rgba(128,128,128,0.22));
    background: var(--dsw-alias-bg-subtle, rgba(128,128,128,0.05));
    color: var(--dsw-alias-text-secondary, #64748b);
  }

  .ab-grid-wrap {
    flex: 1 1 auto; min-height: 0; display: flex; flex-direction: column; gap: 8px;
    padding: 10px 12px; overflow: hidden;
  }
  .ab-grid-collapsed {
    display: flex; align-items: center; gap: 6px; flex-wrap: wrap; flex-shrink: 0;
  }
  .ab-grid {
    flex: 1 1 auto; min-height: 0; overflow: auto;
    display: grid; gap: 10px;
    grid-template-columns: repeat(auto-fit, minmax(380px, 1fr));
    grid-auto-rows: minmax(280px, 1fr);
  }
  .ab-grid-cell {
    display: flex; flex-direction: column; min-width: 0; min-height: 260px;
    border: 1px solid var(--dsw-alias-border-subtle, rgba(128,128,128,0.22));
    border-radius: 9px; overflow: hidden;
    background: var(--dsw-alias-bg-code, rgba(15,23,42,0.04));
  }
  .ab-grid-cell.ab-cell-alert {
    border-color: var(--dsw-alias-warning-border, rgba(245,158,11,0.65));
  }
  .ab-grid-cell.ab-cell-failed {
    border-color: var(--dsw-alias-danger-border, rgba(239,68,68,0.65));
  }
  .ab-grid-head {
    display: flex; align-items: center; justify-content: space-between; gap: 6px;
    padding: 6px 10px; flex-shrink: 0;
    border-bottom: 1px solid var(--dsw-alias-border-subtle, rgba(128,128,128,0.16));
    background: var(--dsw-alias-bg-subtle, rgba(128,128,128,0.04));
  }
  .ab-grid-foot {
    display: flex; align-items: center; gap: 6px; padding: 6px 8px; flex-shrink: 0;
    border-top: 1px solid var(--dsw-alias-border-subtle, rgba(128,128,128,0.16));
    background: var(--dsw-alias-bg-surface, transparent);
  }

  .ab-chat-wrap {
    flex: 1 1 auto; min-height: 0; display: flex; flex-direction: column; overflow: hidden;
  }
  .ab-chat-top {
    padding: 8px 12px 0; display: flex; flex-direction: column; gap: 8px; flex-shrink: 0;
  }
  .ab-chat-feed {
    flex: 1 1 auto; min-height: 0; overflow: auto;
    padding: 10px 12px; display: flex; flex-direction: column; gap: 8px;
  }
  .ab-chat-msg {
    display: flex; flex-direction: column; gap: 4px;
    padding: 8px 10px; border-radius: 9px; font-size: 12px;
    border: 1px solid var(--dsw-alias-border-subtle, rgba(128,128,128,0.2));
    background: var(--dsw-alias-bg-surface, transparent);
  }
  .ab-chat-msg.user {
    align-self: flex-end; max-width: 88%;
    border-color: var(--dsw-alias-accent-border, rgba(37,99,235,0.4));
    background: var(--dsw-alias-bg-selected, rgba(37,99,235,0.08));
  }
  .ab-chat-msg.receipt {
    font-size: 11px; padding: 6px 10px;
    background: var(--dsw-alias-bg-subtle, rgba(128,128,128,0.06));
  }
  .ab-chat-msg.receipt.err {
    border-color: rgba(239,68,68,0.45); color: #dc2626;
  }
  .ab-step-card {
    border: 1px solid var(--dsw-alias-border-subtle, rgba(128,128,128,0.2));
    border-radius: 8px; padding: 6px 10px; font-size: 12px;
    background: var(--dsw-alias-bg-subtle, rgba(128,128,128,0.04));
  }
  .ab-step-head {
    display: flex; align-items: center; justify-content: space-between; gap: 8px;
    cursor: pointer; user-select: none;
  }
  .ab-step-list {
    margin-top: 6px; padding-top: 6px; display: flex; flex-direction: column; gap: 4px;
    border-top: 1px solid var(--dsw-alias-border-subtle, rgba(128,128,128,0.14));
  }
  .ab-git-card {
    border: 1px solid var(--dsw-alias-border-subtle, rgba(128,128,128,0.22));
    border-radius: 9px; overflow: hidden;
    background: var(--dsw-alias-bg-subtle, rgba(128,128,128,0.03));
  }
  .ab-git-head {
    display: flex; align-items: center; justify-content: space-between; gap: 8px;
    padding: 7px 10px; cursor: pointer; user-select: none; font-size: 12px;
  }
  .ab-git-files {
    border-top: 1px solid var(--dsw-alias-border-subtle, rgba(128,128,128,0.16));
    max-height: 260px; overflow: auto;
  }
  .ab-git-row {
    display: flex; align-items: center; justify-content: space-between; gap: 8px;
    width: 100%; padding: 5px 10px; border: none; background: transparent;
    color: var(--dsw-alias-text-primary, inherit); font-size: 12px; cursor: pointer; text-align: left;
  }
  .ab-git-row:hover { background: var(--dsw-alias-bg-hover, rgba(128,128,128,0.08)); }
  .ab-diff-box {
    margin: 0; padding: 6px 8px; max-height: 220px; overflow: auto;
    border-top: 1px solid var(--dsw-alias-border-subtle, rgba(128,128,128,0.14));
    border-bottom: 1px solid var(--dsw-alias-border-subtle, rgba(128,128,128,0.14));
    font-family: var(--dsh-font-family-code, ui-monospace, SFMono-Regular, Menlo, monospace);
    font-size: 11px; line-height: 1.45; white-space: pre;
    background: var(--dsw-alias-bg-code, rgba(15,23,42,0.04));
  }
  .ab-diff-line { display: block; padding: 0 4px; }
  .ab-diff-line.add { background: rgba(22, 163, 74, 0.14); color: #15803d; }
  .ab-diff-line.del { background: rgba(220, 38, 38, 0.12); color: #b91c1c; }
  .ab-diff-line.hunk { color: #0e7490; font-weight: 600; }
  .ab-diff-line.meta { color: var(--dsw-alias-text-secondary, #64748b); }
  body[data-ds-dark-theme] .ab-diff-line.add { background: rgba(74, 222, 128, 0.14); color: #86efac; }
  body[data-ds-dark-theme] .ab-diff-line.del { background: rgba(248, 113, 113, 0.15); color: #fca5a5; }
  body[data-ds-dark-theme] .ab-diff-line.hunk { color: #67e8f9; }
  .ab-stat-add { color: #15803d; font-weight: 600; font-size: 11px; }
  .ab-stat-del { color: #b91c1c; font-weight: 600; font-size: 11px; }
  body[data-ds-dark-theme] .ab-stat-add { color: #4ade80; }
  body[data-ds-dark-theme] .ab-stat-del { color: #f87171; }
  .ab-composer {
    position: relative; display: flex; flex-direction: column; gap: 5px;
    padding: 8px 12px; flex-shrink: 0;
    border-top: 1px solid var(--dsw-alias-border-subtle, rgba(128,128,128,0.18));
  }
  .ab-mention-menu {
    position: absolute; bottom: 100%; left: 12px; right: 12px; margin-bottom: 4px; z-index: 30;
    border-radius: 8px; padding: 4px; display: flex; flex-direction: column; gap: 2px;
    border: 1px solid var(--dsw-alias-border-subtle, rgba(128,128,128,0.28));
    background: var(--dsw-alias-bg-elevated, #ffffff);
    box-shadow: 0 8px 20px rgba(0,0,0,0.14);
  }
  body[data-ds-dark-theme] .ab-mention-menu {
    background: var(--dsw-alias-bg-elevated, #1e293b);
  }
  .ab-mention-item {
    display: flex; align-items: center; justify-content: space-between; gap: 8px;
    padding: 5px 8px; border: none; border-radius: 6px; background: transparent;
    color: var(--dsw-alias-text-primary, inherit); font-size: 12px; cursor: pointer; text-align: left;
  }
  .ab-mention-item:hover { background: var(--dsw-alias-bg-hover, rgba(128,128,128,0.12)); }

  .ab-dag-strip {
    display: flex; flex-direction: column; flex-shrink: 0;
    border-bottom: 1px solid var(--dsw-alias-border-subtle, rgba(128,128,128,0.18));
    background: var(--dsw-alias-bg-subtle, rgba(128,128,128,0.03));
  }
  .ab-dag-bar {
    display: flex; align-items: center; justify-content: space-between; gap: 8px;
    padding: 4px 12px;
  }
  .ab-dag-title { font-size: 11px; font-weight: 600; color: var(--dsw-alias-text-secondary, #64748b); }
  .ab-dag-scroll {
    overflow-x: auto; padding: 0 10px 6px;
  }
  .ab-dag-canvas { position: relative; }
  .ab-dag-svg { position: absolute; inset: 0; pointer-events: none; }
  .ab-dag-edge {
    fill: none; stroke: var(--dsw-alias-border-subtle, rgba(100,116,139,0.55)); stroke-width: 1.5;
  }
  .ab-dag-node {
    position: absolute; box-sizing: border-box;
    display: inline-flex; align-items: center; gap: 5px;
    padding: 0 6px 0 8px; border-radius: 7px; font-size: 11px; font-weight: 500;
    border: 1px solid var(--dsw-alias-border-subtle, rgba(128,128,128,0.32));
    background: var(--dsw-alias-bg-surface, #ffffff);
    color: var(--dsw-alias-text-primary, inherit);
    cursor: pointer; user-select: none;
  }
  body[data-ds-dark-theme] .ab-dag-node {
    background: var(--dsw-alias-bg-elevated, #1e293b);
  }
  .ab-dag-node.running { border-color: rgba(59,130,246,0.65); }
  .ab-dag-node.needs_approval { border-color: rgba(245,158,11,0.75); }
  .ab-dag-node.failed { border-color: rgba(239,68,68,0.7); }
  .ab-dag-node.done { border-color: rgba(16,185,129,0.6); }
  .ab-dag-node.skipped { opacity: 0.62; text-decoration: line-through; }
  .ab-dag-node.selected { box-shadow: 0 0 0 1.5px var(--dsw-alias-accent-bg, #2563eb); }
  .ab-dag-more {
    border: none; background: transparent; color: var(--dsw-alias-text-secondary, #64748b);
    padding: 0 2px; font-size: 12px; line-height: 1; cursor: pointer;
  }
  .ab-dag-actions {
    display: flex; align-items: center; gap: 6px; padding: 4px 2px 2px; flex-wrap: wrap;
  }
`;
