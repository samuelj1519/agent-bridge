import * as React from 'react';
import type { RawSpaceProps, ResolvedSpaceProps, WorkbenchState, WorkbenchStore } from './types.ts';

export { createWorkbenchStore } from './storeCore.ts';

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
