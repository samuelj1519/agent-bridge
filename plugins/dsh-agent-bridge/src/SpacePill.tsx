import * as React from 'react';
import { useWorkbench, withSpaceContext } from './store.ts';
import type { ResolvedSpaceProps, WorkbenchStore } from './types.ts';
import { filterSpaceSessions } from './utils.ts';

// ---- L1: Space-Scoped Status Pill (in Header & Blank New Session Hero) ----
export function makeSpacePill(store: WorkbenchStore) {
  return withSpaceContext(function SpaceStatusPill(props: ResolvedSpaceProps) {
    const snap = useWorkbench(store);
    const zh = snap.lang === 'zh';
    const sid = props.resolvedSessionId;
    const cwd = props.resolvedCwd;

    React.useEffect(() => {
      store.setActiveSpaceContext(sid, cwd);
    }, [sid, cwd]);

    const spaceSessions = React.useMemo(() => filterSpaceSessions(snap, cwd), [snap, cwd]);
    const alerts = spaceSessions.filter(
      (s) => s.state === 'needs_approval' || s.state === 'needs_input' || s.state === 'failed',
    );
    const working = spaceSessions.filter((s) => s.state === 'working' || s.state === 'starting');

    let dotClass = 'ab-dot';
    let label = zh ? '工作台' : 'Workbench';
    if (!snap.connected) {
      label = zh ? '工作台 · 离线' : 'Workbench · Off';
    } else if (alerts.length > 0) {
      dotClass = alerts.some((a) => a.state === 'failed') ? 'ab-dot failed' : 'ab-dot needs_approval';
      label = zh ? `工作台 · ${alerts.length} 待处理` : `Workbench · ${alerts.length} alert`;
    } else if (working.length > 0) {
      dotClass = 'ab-dot working';
      label = zh ? `工作台 · ${working.length} 运行中` : `Workbench · ${working.length}`;
    } else if (spaceSessions.length > 0) {
      dotClass = 'ab-dot idle';
      label = zh ? `工作台 · ${spaceSessions.length}` : `Workbench · ${spaceSessions.length}`;
    }

    return (
      <button
        type="button"
        className={`ab-pill${alerts.length > 0 ? ' ab-alert' : ''}`}
        title={zh ? '打开当前项目的工作 Agent 工作台' : 'Open workspace agent workbench'}
        onClick={() => store.openDockAndSelect(alerts[0]?.id || spaceSessions[0]?.id || '', cwd)}
      >
        <span className={dotClass} />
        <span>{label}</span>
      </button>
    );
  });
}
