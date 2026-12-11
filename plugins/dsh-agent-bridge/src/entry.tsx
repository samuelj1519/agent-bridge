import { makeSpacePill } from './SpacePill.tsx';
import { createWorkbenchStore } from './store.ts';
import { CSS_TEXT } from './styles.ts';
import { makeToolView } from './ToolViews.tsx';
import { PLUGIN_ID, STYLE_ID, TAB_KIND, type DshClientContext } from './types.ts';
import { makeUrgentAlertBar } from './UrgentBar.tsx';
import { makeTabTitle, makeWorkbenchBody } from './Workbench.tsx';

export const inject = ['slots', 'connection', 'sidebarRightTabs', 'sidebarRight'] as const;

export function apply(ctx: DshClientContext): void {
  ctx.effect(() => {
    let el = document.getElementById(STYLE_ID);
    let created = false;
    if (!el) {
      el = document.createElement('style');
      el.id = STYLE_ID;
      el.textContent = CSS_TEXT;
      document.head.appendChild(el);
      created = true;
    }
    return () => {
      if (created && el.parentNode) el.parentNode.removeChild(el);
    };
  }, 'agent-bridge: workbench styles');

  const store = createWorkbenchStore(ctx);
  ctx.effect(() => store.startStreaming(), 'agent-bridge: SSE stream');

  if (typeof ctx.on === 'function') {
    ctx.effect(
      () =>
        ctx.on!('connection/reset', () => {
          void store.refresh();
        }),
      'agent-bridge: connection reset',
    );
  }

  ctx.effect(
    () =>
      ctx.sidebarRightTabs.register({
        id: PLUGIN_ID,
        kind: TAB_KIND,
        priority: 'extension',
        title: () => (store.getSnapshot().lang === 'zh' ? '工作台' : 'Workbench'),
        guide: [
          {
            id: 'agent-bridge-workbench',
            order: 40,
            title: () => (store.getSnapshot().lang === 'zh' ? 'Agent Bridge 工作台' : 'Agent Bridge Workbench'),
            description: () =>
              store.getSnapshot().lang === 'zh'
                ? '单工作空间专注管理本项目的并行工作 Agent（Codex / Grok / Agy）'
                : 'Single-space workbench for parallel worker agents in this workspace',
          },
        ],
      }),
    'agent-bridge: right sidebar tab definition',
  );

  const WorkbenchBody = makeWorkbenchBody(store);
  const TabTitle = makeTabTitle(store);
  const SpacePill = makeSpacePill(store);
  const UrgentBar = makeUrgentAlertBar(store);

  ctx.slots.inject('sidebar.right.pane.tab', () =>
    ctx.slots.register({ name: 'sidebar.right.pane.tab', key: PLUGIN_ID }, WorkbenchBody),
  );
  ctx.slots.inject('sidebar.right.pane.tab.title', () =>
    ctx.slots.register({ name: 'sidebar.right.pane.tab.title', key: PLUGIN_ID }, TabTitle),
  );
  ctx.slots.inject('conversation.session.header.utilities', () =>
    ctx.slots.register({ name: 'conversation.session.header.utilities', id: 'agent-bridge-pill', order: 25 }, SpacePill),
  );
  ctx.slots.inject('conversation.hero.options', () =>
    ctx.slots.register({ name: 'conversation.hero.options', id: 'agent-bridge-hero-pill', order: 25 }, SpacePill),
  );
  ctx.slots.inject('conversation.input.dock', () =>
    ctx.slots.register({ name: 'conversation.input.dock', id: 'agent-bridge-urgent', order: 10 }, UrgentBar),
  );

  const toolNames = [
    'bridge_status',
    'bridge_start',
    'bridge_send',
    'bridge_approve',
    'bridge_inspect',
    'bridge_watch',
  ];
  ctx.slots.inject('tool.call.toolview', () => {
    const disposers = toolNames.map((shortName) =>
      ctx.slots.register(
        { name: 'tool.call.toolview', key: `mcp__agent-bridge__${shortName}` },
        makeToolView(store, shortName),
      ),
    );
    return () => {
      for (const d of disposers) d();
    };
  });
}
