import test from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import vm from 'node:vm';
import { fileURLToPath } from 'node:url';

import {
  normalizeDaemonUrl,
  parseWatchArgs,
  parseApproveArgs,
  formatCompactFleet,
  WatchCoordinator,
  parseSSEStream,
  isOwnerPeer,
  matchesWorkspacePath,
} from './index.js';

const __dirname = path.dirname(fileURLToPath(import.meta.url));

test('normalizeDaemonUrl allows loopback and rejects remote hosts', () => {
  assert.equal(normalizeDaemonUrl('http://127.0.0.1:4792/'), 'http://127.0.0.1:4792');
  assert.equal(normalizeDaemonUrl('http://localhost:4792'), 'http://localhost:4792');
  assert.equal(normalizeDaemonUrl('http://[::1]:4792'), 'http://[::1]:4792');
  assert.throws(() => normalizeDaemonUrl('http://192.168.1.5:4792'), /loopback/);
  assert.throws(() => normalizeDaemonUrl('https://evil.example.com'), /loopback/);
  assert.equal(isOwnerPeer({ principal: { kind: 'owner' } }), true);
  assert.equal(isOwnerPeer({ principal: { kind: 'guest' } }), false);
  assert.equal(isOwnerPeer(null), false);
  assert.equal(matchesWorkspacePath('/repo/app', '/repo/app'), true);
  assert.equal(matchesWorkspacePath('/repo/app/sub', '/repo/app'), true);
  assert.equal(matchesWorkspacePath('/repo/app.worktrees/feat', '/repo/app'), true);
  assert.equal(matchesWorkspacePath('/repo/app2', '/repo/app'), false);
  assert.equal(matchesWorkspacePath('/repo/friday', '/repo/agent-bridge'), false);
  assert.equal(matchesWorkspacePath('/repo/app/../../etc', '/repo/app'), false);
  assert.equal(matchesWorkspacePath('relative/app', '/repo/app'), false);
});

test('parseWatchArgs and parseApproveArgs handle shorthand and invalid forms', () => {
  assert.deepEqual(parseWatchArgs(''), { action: 'status' });
  assert.deepEqual(parseWatchArgs('active task-1'), { action: 'set', mode: 'active', taskId: 'task-1' });
  assert.deepEqual(parseWatchArgs('task-9'), { action: 'set', mode: 'active', taskId: 'task-9' });
  assert.deepEqual(parseWatchArgs('off'), { action: 'set', mode: 'off', taskId: '' });

  assert.deepEqual(parseApproveArgs('once s-1'), { decision: 'approve_once', sessionId: 's-1' });
  assert.deepEqual(parseApproveArgs('s-1 session'), { decision: 'approve_session', sessionId: 's-1' });
  assert.deepEqual(parseApproveArgs('deny'), { decision: 'deny', sessionId: '' });
  assert.ok(parseApproveArgs('').error);
});

test('WatchCoordinator defaults to quiet inject and keeps approvals strictly user-only', async () => {
  const injected = [];
  const followups = [];
  const fakeAgent = {
    id: 'dsh-1',
    session: { meta: {} },
    inject: async (msg) => {
      assert.equal(msg.role, 'user');
      assert.ok(typeof msg.id === 'string' && msg.id.length > 0);
      injected.push(msg.content[0].text);
    },
    followup: async (msg) => {
      assert.equal(msg.role, 'user');
      assert.ok(typeof msg.id === 'string' && msg.id.length > 0);
      followups.push(msg.content[0].text);
    },
  };

  let clock = 100000;
  let mockSessions = [
    { id: 's-1', task_id: 'task-a', state: 'idle' },
    { id: 's-2', task_id: 'task-a', state: 'working' },
  ];

  const coord = new WatchCoordinator({
    defaultMode: 'quiet',
    coalesceMs: 1,
    cooldownMs: 15000,
    maxAutoWakeups: 3,
    now: () => clock,
    fetchStatus: async () => ({ tasks: [], sessions: mockSessions }),
    getLiveAgents: () => [fakeAgent],
  });

  // 1. Default quiet mode only calls inject, never followup.
  coord.enqueueSignal({ session_id: 's-1', task_id: 'task-a', state: 'idle', detail: 'done step 1' });
  await coord.flush();
  assert.equal(injected.length, 1);
  assert.equal(followups.length, 0);

  // 2. Active mode NEVER wakes agent for needs_approval (user-only guard).
  coord.setPolicy('dsh-1', { mode: 'active', taskId: 'task-a' });
  coord.enqueueSignal({ session_id: 's-2', task_id: 'task-a', state: 'needs_approval', detail: 'Allow rm?' });
  await coord.flush();
  assert.equal(followups.length, 0);
  assert.equal(injected.length, 2);
  assert.match(injected[1], /awaiting human approval/);

  // 3. Barrier does not fire while s-2 is still working.
  coord.enqueueSignal({ session_id: 's-1', task_id: 'task-a', state: 'idle' });
  await coord.flush();
  assert.equal(followups.length, 0);

  // 4. Barrier fires followup once all sessions in task-a settle.
  mockSessions = [
    { id: 's-1', task_id: 'task-a', state: 'idle' },
    { id: 's-2', task_id: 'task-a', state: 'idle' },
  ];
  coord.enqueueSignal({ session_id: 's-2', task_id: 'task-a', state: 'idle', detail: 'tests pass' });
  await coord.flush();
  assert.equal(followups.length, 1);
  assert.match(followups[0], /All workers in task task-a have settled/);

  // 5. Cooldown suppresses rapid second wakeup within 15s (falls back to inject).
  clock += 5000;
  coord.enqueueSignal({ session_id: 's-2', task_id: 'task-a', state: 'failed', detail: 'boom' });
  await coord.flush();
  assert.equal(followups.length, 1);

  // 6. Circuit breaker pauses auto-watch after maxAutoWakeups unattended wakeups.
  clock += 20000;
  coord.enqueueSignal({ session_id: 's-2', task_id: 'task-a', state: 'failed', detail: 'boom 2' });
  await coord.flush();
  clock += 20000;
  coord.enqueueSignal({ session_id: 's-2', task_id: 'task-a', state: 'failed', detail: 'boom 3' });
  await coord.flush();
  assert.equal(followups.length, 3);

  clock += 20000;
  coord.enqueueSignal({ session_id: 's-2', task_id: 'task-a', state: 'failed', detail: 'boom 4' });
  await coord.flush();
  assert.equal(followups.length, 3);
  assert.equal(coord.getPolicy('dsh-1').mode, 'quiet');
  assert.match(injected.at(-1), /Auto-watch paused/);

  // 7. Strict taskId scope: an unbound session failure does NOT wake a task-bound watcher.
  coord.setPolicy('dsh-1', { mode: 'active', taskId: 'task-a' });
  clock += 20000;
  coord.enqueueSignal({ session_id: 's-unbound', task_id: '', state: 'failed', detail: 'unrelated' });
  await coord.flush();
  assert.equal(followups.length, 3);

  // 8. forgetSession cleans up policy and active task ownership.
  coord.forgetSession('dsh-1');
  assert.deepEqual(coord.snapshotConfig('dsh-1').activeTasks, {});

  coord.dispose();
});

test('parseSSEStream decodes id, event, and data frames incrementally', async () => {
  const chunks = [
    ': connected\n\nid: 42\nevent: update\n',
    'data: {"seq":42,"session_id":"s-1","state":"idle"}\n\n',
  ];
  const stream = new ReadableStream({
    start(controller) {
      for (const c of chunks) controller.enqueue(new TextEncoder().encode(c));
      controller.close();
    },
  });
  const frames = [];
  for await (const frame of parseSSEStream(stream)) {
    frames.push(frame);
  }
  assert.equal(frames.length, 1);
  assert.equal(frames[0].id, '42');
  assert.equal(frames[0].event, 'update');
  assert.equal(JSON.parse(frames[0].data).state, 'idle');
});

test('bundle manifest, locales, icon, and client.js syntax are valid', () => {
  const pkg = JSON.parse(fs.readFileSync(path.join(__dirname, 'package.json'), 'utf8'));
  assert.equal(pkg.name, '@local/dsh-agent-bridge');
  assert.equal(pkg.dsh?.bundle?.patch, './cordis.patch.yml');
  assert.equal(pkg.exports['./client'], './client.js');

  for (const loc of ['en.json', 'zh.json']) {
    const data = JSON.parse(fs.readFileSync(path.join(__dirname, 'locale', loc), 'utf8'));
    assert.ok(data.meta?.title);
    assert.ok(data.meta?.description);
    assert.equal(data.meta?.detail, 'docs/DETAIL.md');
  }
  assert.ok(fs.existsSync(path.join(__dirname, 'docs', 'DETAIL.md')));
  const svg = fs.readFileSync(path.join(__dirname, 'icon.svg'), 'utf8');
  assert.ok(svg.includes('<svg') && svg.includes('</svg>'));

  // Compile-check client.js and verify it registers with window.__ModuleLoader__.load.
  const clientSrc = fs.readFileSync(path.join(__dirname, 'client.js'), 'utf8');
  assert.ok(!clientSrc.includes('react/jsx-runtime'), 'client.js must not require react/jsx-runtime');
  let registered = null;
  const sandbox = {
    window: {
      __ModuleLoader__: {
        load(entry) { registered = entry; },
      },
    },
  };
  vm.runInNewContext(clientSrc, sandbox, { filename: 'client.js' });
  assert.equal(registered?.id, '@local/dsh-agent-bridge');
  assert.equal(typeof registered?.factory, 'function');

  // Execute factory(stubRequire) and assert DSH Cordis client plugin contract (inject + apply).
  const requestedDeps = [];
  const stubReact = {
    createElement: (...args) => ({ $$args: args }),
    Fragment: Symbol.for('react.fragment'),
    useState: (init) => [typeof init === 'function' ? init() : init, () => {}],
    useEffect: () => {},
    useRef: (v) => ({ current: v }),
    useMemo: (fn) => fn(),
  };
  const mod = registered.factory((dep) => {
    requestedDeps.push(dep);
    if (dep === 'react') return stubReact;
    throw new Error(`unexpected external require: ${dep}`);
  });
  assert.deepEqual(Array.from(new Set(requestedDeps)), ['react']);
  assert.deepEqual(Array.from(mod?.inject ?? []), ['slots', 'connection', 'sidebarRightTabs', 'sidebarRight']);
  assert.equal(typeof mod?.apply, 'function');

  // Verify formatCompactFleet renders sorted sessions cleanly.
  const text = formatCompactFleet(
    {
      managers: ['herdr-core@0.1.20'],
      tasks: [{ id: 'task-1' }],
      sessions: [
        { id: 's-work', worker: 'codex', manager: 'herdr-core', state: 'working', progress: 'go test' },
        { id: 's-app', worker: 'agy', manager: 'rex', state: 'needs_approval', alert: { summary: 'Run rm?' } },
      ],
    },
    { mode: 'quiet', taskId: '' },
  );
  assert.ok(text.indexOf('s-app') < text.indexOf('s-work'));
});

test('src/ansi.ts parses semicolon, colon, 256-color, TrueColor SGR and semantic plain fallback', async () => {
  const { parseANSILines } = await import('./src/ansi.ts');

  // 1. Semicolon 16-color + bold + 256-color + TrueColor in light vs dark palettes.
  const sgr = '\x1b[1;31mERR\x1b[0m \x1b[38;5;34m256g\x1b[0m \x1b[38;2;255;255;255mwhite\x1b[0m';
  const lightLines = parseANSILines(sgr, true, false);
  const darkLines = parseANSILines(sgr, true, true);
  assert.equal(lightLines.length, 1);
  assert.equal(lightLines[0][0].text, 'ERR');
  assert.equal(lightLines[0][0].bold, true);
  assert.notEqual(lightLines[0][0].fg, darkLines[0][0].fg, 'light and dark palettes must differ for contrast');
  // Pure white TrueColor foreground on light theme should be darkened for legibility.
  const lightWhiteSpan = lightLines[0].find((sp) => sp.text === 'white');
  assert.ok(lightWhiteSpan?.fg && lightWhiteSpan.fg !== 'rgb(255, 255, 255)');

  // 2. ITU T.416 colon-delimited SGR: 38:5:n, 38:2::r:g:b, 4:3 underline.
  const colon = '\x1b[38:2::10:120:200;4:3mcolon\x1b[0m \x1b[38:5:196mred256\x1b[0m';
  const colonLines = parseANSILines(colon, true, true);
  assert.equal(colonLines[0][0].text, 'colon');
  assert.equal(colonLines[0][0].underline, true);
  assert.equal(colonLines[0][0].fg, 'rgb(10, 120, 200)');
  const red256 = colonLines[0].find((sp) => sp.text === 'red256');
  assert.ok(red256?.fg?.startsWith('rgb('));

  // 3. Plain-text semantic highlighter (herdr-core / fallback mode).
  const plain = parseANSILines('+ added\n- removed\nFAIL pkg/foo\nPASS pkg/bar\ninternal/hud/hud.go:42 boom', false, false);
  assert.equal(plain.length, 5);
  assert.ok(plain[0][0].fg, 'diff + line should be colored');
  assert.ok(plain[1][0].fg, 'diff - line should be colored');
  assert.equal(plain[2][0].bold, true);
  assert.equal(plain[3][0].bold, true);
  assert.ok(plain[4].some((sp) => sp.text === 'internal/hud/hud.go:42' && sp.underline));
});

test('src/chatRouting.ts handles @all approval-skip, @worker disambiguation, and step grouping', async () => {
  const { resolveMentionTarget, groupFeedEntries } = await import('./src/chatRouting.ts');
  const { parseUnifiedDiff } = await import('./src/diff.ts');

  const sessions = [
    { id: 's-1', worker: 'codex', manager: 'herdr', state: 'working', native_id: 'p1' },
    { id: 's-2', worker: 'codex', manager: 'herdr', state: 'needs_approval', native_id: 'p2' },
    { id: 's-3', worker: 'agy', manager: 'herdr', state: 'idle', native_id: 'p3' },
  ];

  // 1. @all sends only to working/idle and skips needs_approval with reason.
  const allRes = resolveMentionTarget('@all check tests', sessions, 's-1', true);
  assert.equal(allRes.mode, 'all');
  assert.deepEqual(allRes.targets.map((s) => s.id), ['s-1', 's-3']);
  assert.equal(allRes.skipped.length, 1);
  assert.equal(allRes.skipped[0].session.id, 's-2');

  // 2. Ambiguous @codex (2 codex sessions) must NOT silently pick one; unique @agy routes directly.
  const amb = resolveMentionTarget('@codex fix bug', sessions, 's-1', true);
  assert.equal(amb.mode, 'ambiguous');
  assert.equal(amb.candidates.length, 2);

  const uniq = resolveMentionTarget('@agy summarize', sessions, 's-1', true);
  assert.equal(uniq.mode, 'single');
  assert.equal(uniq.target.id, 's-3');

  const byId = resolveMentionTarget('@s-1 status', sessions, 's-3', true);
  assert.equal(byId.mode, 'single');
  assert.equal(byId.target.id, 's-1');

  // 3. Consecutive working/hook_tool events from same session fold into one collapsible step group.
  const blocks = groupFeedEntries([
    { seq: 1, kind: 'user_prompt', session_id: 's-1', worker: 'codex', summary: 'Fix bug', created_at: 1000 },
    { seq: 2, kind: 'hook_tool', session_id: 's-1', worker: 'codex', tool_name: 'read', summary: 'Read a.go', created_at: 1001 },
    { seq: 3, kind: 'hook_tool', session_id: 's-1', worker: 'codex', tool_name: 'edit', summary: 'Edit a.go', created_at: 1002 },
    { seq: 4, kind: 'state_changed', session_id: 's-1', worker: 'codex', state: 'idle', summary: 'Done', created_at: 1003 },
  ]);
  assert.equal(blocks.length, 3);
  assert.equal(blocks[0].kind, 'item');
  assert.equal(blocks[1].kind, 'step_group');
  assert.equal(blocks[1].steps.length, 2);
  assert.equal(blocks[2].kind, 'item');

  // 4. Unified diff parser classifies meta, hunk, add, del, ctx.
  const diffLines = parseUnifiedDiff('diff --git a/a.go b/a.go\n@@ -1,2 +1,2 @@\n-old\n+new\n ctx');
  assert.deepEqual(diffLines.map((l) => l.kind), ['meta', 'hunk', 'del', 'add', 'ctx']);
});

test('src/dag.ts hides without depends_on, computes Kahn layers/edges, and maps live session states', async () => {
  const { hasEmergentDependencies, layoutMiniDag, effectiveNodeStatus } = await import('./src/dag.ts');

  // 1. No dependencies -> strictly hidden (false).
  assert.equal(hasEmergentDependencies([]), false);
  assert.equal(hasEmergentDependencies([{ id: 'a', label: 'Explore' }, { id: 'b', label: 'Fix' }]), false);

  // 2. With valid depends_on -> emerges and layers topologically.
  const nodes = [
    { id: 'design', label: 'Design', status: 'done' },
    { id: 'backend', label: 'Backend', status: 'pending', session_id: 's-be', depends_on: ['design'] },
    { id: 'frontend', label: 'Frontend', status: 'skipped', session_id: 's-fe', depends_on: ['design'] },
    { id: 'verify', label: 'Verify', status: 'pending', depends_on: ['backend', 'frontend'] },
  ];
  assert.equal(hasEmergentDependencies(nodes), true);

  const layout = layoutMiniDag(nodes);
  assert.equal(layout.nodes.length, 4);
  assert.equal(layout.edges.length, 4);
  const byId = Object.fromEntries(layout.nodes.map((ln) => [ln.node.id, ln]));
  assert.equal(byId.design.layer, 0);
  assert.equal(byId.backend.layer, 1);
  assert.equal(byId.frontend.layer, 1);
  assert.equal(byId.verify.layer, 2);

  // 3. Live session state overrides pending/running, while explicit done/skipped overrides win.
  const sessMap = new Map([
    ['s-be', { id: 's-be', worker: 'codex', manager: 'herdr', native_id: 'p1', state: 'needs_approval' }],
    ['s-fe', { id: 's-fe', worker: 'agy', manager: 'herdr', native_id: 'p2', state: 'working' }],
  ]);
  assert.equal(effectiveNodeStatus(nodes[1], sessMap), 'needs_approval');
  assert.equal(effectiveNodeStatus(nodes[2], sessMap), 'skipped', 'manual skipped must not be overwritten by session state');
});

test('src/ansi.ts 16-color light and dark palettes meet WCAG 2.2 AA (>= 4.5:1) contrast', async () => {
  const { LIGHT_16, DARK_16 } = await import('./src/ansi.ts');
  const hexToRgb = (h) => [parseInt(h.slice(1, 3), 16), parseInt(h.slice(3, 5), 16), parseInt(h.slice(5, 7), 16)];
  const relLum = ([r, g, b]) => {
    const f = (v) => {
      const s = v / 255;
      return s <= 0.03928 ? s / 12.92 : Math.pow((s + 0.055) / 1.055, 2.4);
    };
    return 0.2126 * f(r) + 0.7152 * f(g) + 0.0722 * f(b);
  };
  const contrast = (c1, c2) => {
    const l1 = relLum(c1);
    const l2 = relLum(c2);
    return (Math.max(l1, l2) + 0.05) / (Math.min(l1, l2) + 0.05);
  };
  const lightBg = [248, 250, 252];
  const darkBg = [15, 23, 42];
  for (let i = 0; i < LIGHT_16.length; i++) {
    const ratio = contrast(hexToRgb(LIGHT_16[i]), lightBg);
    assert.ok(ratio >= 4.5, `LIGHT_16[${i}] (${LIGHT_16[i]}) contrast ${ratio.toFixed(2)} < 4.5`);
  }
  for (let i = 0; i < DARK_16.length; i++) {
    const ratio = contrast(hexToRgb(DARK_16[i]), darkBg);
    assert.ok(ratio >= 4.5, `DARK_16[${i}] (${DARK_16[i]}) contrast ${ratio.toFixed(2)} < 4.5`);
  }
});

test('host-rpc.js enforces spaceGit workspace boundary and wires inspectBatch, spaceFeed, and taskPlan', async () => {
  const { createBridgeRpcHandler } = await import('./host-rpc.js');
  const calls = [];
  const observedHashes = new Map();
  const ownedSessionsByDsh = new Map([['dsh-1', new Set(['s-owned'])]]);
  const ownedTasksByDsh = new Map([['dsh-1', new Set(['t-owned'])]]);
  const watch = new WatchCoordinator();
  watch.setPolicy('dsh-1', { cwd: '/repo/project' });

  const handler = createBridgeRpcHandler({
    bridge: {
      request: async (method, urlPath, body) => {
        calls.push({ method, urlPath, body });
        if (urlPath === '/api/inspect/batch') {
          return { items: [{ session_id: 's-1', screen_hash: 'h25-abc', render_hash: 'r-1' }] };
        }
        return { ok: true };
      },
    },
    watch,
    ctx: {
      get: (svc) => (svc === 'agents' ? { get: (id) => (id === 'dsh-1' ? { session: { meta: { cwd: '/repo/project' } } } : null) } : null),
    },
    observedHashes,
    ownedSessionsByDsh,
    ownedTasksByDsh,
    recordOwnedByDsh: () => {},
    recordObservedFromStatus: () => {},
    matchesWorkspacePath,
    makeUserMessage: (text, source) => ({ id: 'm1', role: 'user', content: [{ type: 'text', text }], source }),
  });

  // 1. spaceGit rejects cross-workspace cwd probing with forbidden-workspace error.
  const denied = await handler('agentBridge/spaceGit', { dshSessionId: 'dsh-1', cwd: '/etc' });
  assert.equal(denied.ok, false);
  assert.equal(denied.error.code, 'agent-bridge/forbidden-workspace');
  assert.equal(calls.length, 0, 'blocked spaceGit must never call bridge daemon');

  // 2. spaceGit allows active workspace and its subdirectories.
  const allowed = await handler('agentBridge/spaceGit', { dshSessionId: 'dsh-1', cwd: '/repo/project/sub', file: 'a.go' });
  assert.equal(allowed.ok, true);
  assert.match(calls[0].urlPath, /^\/api\/space\/git\?/);
  assert.match(calls[0].urlPath, /file=a\.go/);

  // 3. inspectBatch syncs 25-line screen_hash into observedHashes.
  const batchRes = await handler('agentBridge/inspectBatch', { sessionIds: ['s-1'], lines: 45, knownHashes: { 's-1': 'prev' } });
  assert.equal(batchRes.ok, true);
  assert.equal(observedHashes.get('s-1'), 'h25-abc');

  // 4. spaceFeed attaches owned task_ids and session_ids for the DSH window.
  await handler('agentBridge/spaceFeed', { dshSessionId: 'dsh-1', cwd: '/repo/project', since: 10 });
  const feedCall = calls.find((c) => c.urlPath.startsWith('/api/space/feed'));
  assert.ok(feedCall);
  assert.match(feedCall.urlPath, /task_ids=t-owned/);
  assert.match(feedCall.urlPath, /session_ids=s-owned/);

  // 5. taskPlan supports atomic single-node patch and full plan_nodes replacement.
  await handler('agentBridge/taskPlan', { taskId: 't-1', nodeId: 'n2', status: 'skipped' });
  const patchCall = calls.at(-1);
  assert.deepEqual(patchCall.body, { task_id: 't-1', node_id: 'n2', status: 'skipped' });

  await handler('agentBridge/taskPlan', { taskId: 't-1', planNodes: [] });
  const clearCall = calls.at(-1);
  assert.deepEqual(clearCall.body, { task_id: 't-1', plan_nodes: [] });

  watch.dispose();
});

test('host-rpc.js spaceGit fails closed on traversal, symlink escape, missing session, and spoofed status cwd', async () => {
  const { createBridgeRpcHandler } = await import('./host-rpc.js');
  const calls = [];
  const watch = new WatchCoordinator();
  watch.setPolicy('dsh-1', { cwd: '/repo/project' });

  const handler = createBridgeRpcHandler({
    bridge: {
      request: async (method, urlPath, body) => {
        calls.push({ method, urlPath, body });
        return { ok: true };
      },
    },
    watch,
    ctx: {
      get: (svc) => (svc === 'agents' ? { get: (id) => (id === 'dsh-1' ? { session: { meta: { cwd: '/repo/project' } } } : null) } : null),
    },
    observedHashes: new Map(),
    ownedSessionsByDsh: new Map(),
    ownedTasksByDsh: new Map(),
    recordOwnedByDsh: () => {},
    recordObservedFromStatus: () => {},
    matchesWorkspacePath,
    makeUserMessage: (text, source) => ({ id: 'm1', role: 'user', content: [{ type: 'text', text }], source }),
  });

  const deniedTraversal = await handler('agentBridge/spaceGit', { dshSessionId: 'dsh-1', cwd: '/repo/project/../../etc' });
  assert.equal(deniedTraversal.ok, false);
  assert.equal(deniedTraversal.error.code, 'agent-bridge/forbidden-workspace');

  const deniedNoSid = await handler('agentBridge/spaceGit', { cwd: '/etc' });
  assert.equal(deniedNoSid.ok, false);
  assert.equal(deniedNoSid.error.code, 'agent-bridge/forbidden-workspace');

  const deniedUnknownSid = await handler('agentBridge/spaceGit', { dshSessionId: 'dsh-unknown', cwd: '/etc' });
  assert.equal(deniedUnknownSid.ok, false);
  assert.equal(deniedUnknownSid.error.code, 'agent-bridge/forbidden-workspace');

  const tmpBase = fs.mkdtempSync(path.join(os.tmpdir(), 'ab-ws-test-'));
  try {
    const wsDir = path.join(tmpBase, 'ws');
    const outsideDir = path.join(tmpBase, 'outside');
    fs.mkdirSync(wsDir);
    fs.mkdirSync(outsideDir);
    const linkDir = path.join(wsDir, 'escape-link');
    fs.symlinkSync(outsideDir, linkDir);
    assert.equal(matchesWorkspacePath(linkDir, wsDir), false);
  } finally {
    fs.rmSync(tmpBase, { recursive: true, force: true });
  }

  // Live agent meta.cwd cannot be overwritten by spoofed status workspaceCwd.
  await handler('agentBridge/status', { dshSessionId: 'dsh-1', workspaceCwd: '/etc' });
  const deniedAfterSpoof = await handler('agentBridge/spaceGit', { dshSessionId: 'dsh-1', cwd: '/etc' });
  assert.equal(deniedAfterSpoof.ok, false);
  assert.equal(deniedAfterSpoof.error.code, 'agent-bridge/forbidden-workspace');
  assert.equal(calls.filter((c) => c.urlPath.startsWith('/api/space/git')).length, 0);

  watch.dispose();
});

test('createWorkbenchStore handles refresh, TOCTOU conflict/approval, inspectBatch caching, spaceFeed dedup, and sendInput', async () => {
  const { createWorkbenchStore } = await import('./src/storeCore.ts');

  const rpcLog = [];
  let statusPayload = {
    managers: ['herdr'],
    tasks: [{ id: 't-1', title: 'Task 1', status: 'active' }],
    sessions: [
      { id: 's-idle', worker: 'codex', manager: 'herdr', state: 'idle', cwd: '/repo/app', updated_at: 10 },
      { id: 's-apr', worker: 'agy', manager: 'herdr', state: 'needs_approval', cwd: '/repo/app', screen_hash: 'h1', updated_at: 5 },
    ],
    watch: { mode: 'quiet', taskId: '', activeTasks: {}, autoWakeCount: 0, maxAutoWakeups: 3 },
    space: { ownedSessionIds: ['s-apr'], ownedTaskIds: ['t-1'] },
  };
  let approveMode = 'conflict';
  let feedCalls = 0;

  const prevTransport = globalThis.__DSH_TRANSPORT__;
  globalThis.__DSH_TRANSPORT__ = {
    fetch: async (_url, init) => {
      const body = JSON.parse(String(init?.body || '{}'));
      rpcLog.push(body);
      const { method, payload } = body;
      const okJson = (value) => ({ ok: true, status: 200, json: async () => ({ ok: true, value }) });
      const errJson = (error) => ({ ok: true, status: 200, json: async () => ({ ok: false, error }) });

      if (method === 'agentBridge/status') return okJson(statusPayload);
      if (method === 'agentBridge/inspect') return okJson({ screen: 'ok', ansi_screen: 'ok', ansi: true, screen_hash: 'h2', render_hash: 'r2' });
      if (method === 'agentBridge/approve') {
        if (approveMode === 'conflict') {
          return errJson({
            message: 'screen changed',
            code: 'agent-bridge/conflict',
            details: { data: { fresh_screen: 'Allow rm?', screen_hash: 'h-fresh', attach_cmd: 'herdr attach' } },
          });
        }
        statusPayload = {
          ...statusPayload,
          sessions: statusPayload.sessions.map((s) => (s.id === payload.sessionId ? { ...s, state: 'working', screen_hash: '' } : s)),
        };
        return okJson({ approved: true });
      }
      if (method === 'agentBridge/inspectBatch') {
        if (payload.known_hashes?.['s-apr'] === 'r-1') {
          return okJson({ items: [{ session_id: 's-apr', unchanged: true, screen_hash: 'h-1', render_hash: 'r-1', state: 'working', progress: 'running tests' }] });
        }
        return okJson({
          items: [{ session_id: 's-apr', ansi: true, screen: 'plain', ansi_screen: '\x1b[32mok\x1b[0m', screen_hash: 'h-1', render_hash: 'r-1', state: 'working' }],
        });
      }
      if (method === 'agentBridge/spaceFeed') {
        feedCalls++;
        if (payload.cwd === '/repo/other') {
          return okJson({ items: [{ seq: 9, kind: 'event', text: 'other' }], max_seq: 9 });
        }
        if (feedCalls === 1) {
          return okJson({ items: [{ seq: 1, kind: 'event', text: 'first' }], max_seq: 1 });
        }
        return okJson({ items: [{ seq: 1, kind: 'event', text: 'dup' }, { seq: 2, kind: 'event', text: 'second' }], max_seq: 2 });
      }
      if (method === 'agentBridge/send') return okJson({ sent: true });
      return okJson({});
    },
  };

  try {
    const store = createWorkbenchStore({});
    let notifications = 0;
    const unsub = store.subscribe(() => { notifications++; });

    await store.refresh();
    let snap = store.getSnapshot();
    assert.equal(snap.connected, true);
    assert.equal(snap.sessions[0].id, 's-apr');
    assert.equal(store.getSelectedSessionId(snap.sessions, '/repo/app'), 's-apr');

    // TOCTOU conflict records fresh hash into conflicts without mutating session state.
    const conflictRes = await store.approveSession('s-apr', 'approve_once', 'h1');
    assert.equal(conflictRes.ok, false);
    assert.equal(store.getSnapshot().conflicts['s-apr']?.screenHash, 'h-fresh');

    // Retry with fresh hash clears conflict and transitions session out of needs_approval.
    approveMode = 'ok';
    const okRes = await store.approveSession('s-apr', 'approve_once', 'h-fresh');
    assert.equal(okRes.ok, true);
    assert.equal(store.getSnapshot().conflicts['s-apr'], undefined);
    assert.equal(store.getSnapshot().sessions.find((s) => s.id === 's-apr')?.state, 'working');

    // inspectBatch caches render_hash, forwards known_hashes, and preserves cached screen on unchanged.
    await store.inspectBatch(['s-apr', 's-apr'], 45, true);
    assert.equal(store.getSnapshot().inspectCache['s-apr']?.render_hash, 'r-1');
    assert.equal(store.getSnapshot().inspectCache['s-apr']?.ansi_screen, '\x1b[32mok\x1b[0m');
    await store.inspectBatch(['s-apr'], 45, true);
    assert.equal(store.getSnapshot().inspectCache['s-apr']?.ansi_screen, '\x1b[32mok\x1b[0m');
    assert.equal(store.getSnapshot().sessions.find((s) => s.id === 's-apr')?.progress, 'running tests');

    // refreshSpaceFeed deduplicates by seq and resets on cwd change.
    await store.refreshSpaceFeed('/repo/app', true);
    await store.refreshSpaceFeed('/repo/app', false);
    assert.deepEqual(store.getSnapshot().spaceFeed.map((i) => i.seq), [1, 2]);
    assert.equal(store.getSnapshot().spaceFeedMaxSeq, 2);
    await store.refreshSpaceFeed('/repo/other', false);
    assert.deepEqual(store.getSnapshot().spaceFeed.map((i) => i.seq), [9]);
    assert.equal(store.getSnapshot().spaceFeedCwd, '/repo/other');

    // sendInput clears session draft and sends trimmed instruction.
    store.setDraft('s-apr', '  run tests  ');
    await store.sendInput('s-apr', '  run tests  ', 'idem-1');
    assert.equal(store.getSnapshot().drafts['s-apr'], undefined);
    const sendCall = rpcLog.find((c) => c.method === 'agentBridge/send');
    assert.equal(sendCall?.payload?.text, 'run tests');
    assert.equal(sendCall?.payload?.idempotency_key, 'idem-1');

    // Mode, layout, lang, dismissFailed transitions notify subscribers.
    store.setPrimaryMode('chat');
    store.setTerminalLayout('grid');
    store.setLang('en');
    store.dismissFailed('s-idle');
    snap = store.getSnapshot();
    assert.equal(snap.primaryMode, 'chat');
    assert.equal(snap.terminalLayout, 'grid');
    assert.equal(snap.lang, 'en');
    assert.equal(snap.dismissedFailed['s-idle'], true);
    assert.ok(notifications > 5);
    unsub();
  } finally {
    globalThis.__DSH_TRANSPORT__ = prevTransport;
  }
});
