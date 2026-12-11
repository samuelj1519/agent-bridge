/**
 * Host RPC dispatcher for `/api/agent-bridge/rpc`, separated from Cordis lifecycle wiring
 * so every workspace security boundary and RPC route is directly unit-testable.
 */
export function createBridgeRpcHandler(deps) {
  const {
    bridge,
    watch,
    ctx,
    observedHashes,
    ownedSessionsByDsh,
    ownedTasksByDsh,
    recordOwnedByDsh,
    recordObservedFromStatus,
    matchesWorkspacePath,
    makeUserMessage,
  } = deps;

  return async function handleBridgeRpc(endpoint, body = {}, signal) {
    switch (endpoint) {
      case 'agentBridge/status': {
        const params = new URLSearchParams();
        if (body.taskId) params.set('task_id', String(body.taskId));
        if (body.onlyAlerts) params.set('only_alerts', '1');
        if (body.includeDone) params.set('include_done', '1');
        if (body.progress !== false) params.set('progress', '1');
        const qs = params.toString();
        const dshSid = body.dshSessionId ? String(body.dshSessionId) : '';
        if (dshSid && body.workspaceCwd) {
          // Never allow caller-supplied workspaceCwd to overwrite a live agent's authoritative meta.cwd.
          const agentsSvc = typeof ctx?.get === 'function' ? ctx.get('agents') : ctx?.agents;
          const liveCwd = String(agentsSvc?.get?.(dshSid)?.session?.meta?.cwd || '').trim();
          const effectiveCwd = liveCwd || String(body.workspaceCwd).trim();
          const cur = watch.getPolicy(dshSid);
          if (effectiveCwd && cur.cwd !== effectiveCwd) {
            watch.setPolicy(dshSid, { cwd: effectiveCwd });
          }
        }
        const status = await bridge.request('GET', `/api/status${qs ? `?${qs}` : ''}`, undefined, signal);
        recordObservedFromStatus(status);
        return {
          ok: true,
          value: {
            ...status,
            watch: watch.snapshotConfig(dshSid),
            space: {
              ownedSessionIds: dshSid ? Array.from(ownedSessionsByDsh.get(dshSid) ?? []) : [],
              ownedTaskIds: dshSid ? Array.from(ownedTasksByDsh.get(dshSid) ?? []) : [],
            },
          },
        };
      }
      case 'agentBridge/start': {
        const out = await bridge.request(
          'POST',
          '/api/start',
          {
            worker: body.worker,
            cwd: body.cwd,
            prompt: body.prompt,
            task_id: body.task_id || body.taskId || '',
            title: body.title || '',
            manager: body.manager || '',
            user_agent: 'dsh',
          },
          signal,
        );
        if (body.dshSessionId) {
          recordOwnedByDsh(String(body.dshSessionId), out?.session_id, out?.task_id);
        }
        return { ok: true, value: out };
      }
      case 'agentBridge/inspect': {
        const out = await bridge.request(
          'POST',
          '/api/inspect',
          {
            session_id: body.session_id || body.sessionId,
            lines: body.lines || 40,
            ansi: Boolean(body.ansi),
            handoff_note: body.handoff_note || body.handoffNote || '',
            task_status: body.task_status || body.taskStatus || '',
            user_agent: 'dsh',
            stop: Boolean(body.stop),
            force_kill: Boolean(body.force_kill || body.forceKill),
          },
          signal,
        );
        if (out?.session?.id && out?.screen_hash) {
          observedHashes.set(out.session.id, out.screen_hash);
        }
        return { ok: true, value: out };
      }
      case 'agentBridge/inspectBatch': {
        const sessionIds = Array.isArray(body.session_ids || body.sessionIds)
          ? (body.session_ids || body.sessionIds).map((id) => String(id))
          : [];
        const knownHashes = body.known_hashes || body.knownHashes || {};
        const out = await bridge.request(
          'POST',
          '/api/inspect/batch',
          {
            session_ids: sessionIds,
            lines: body.lines || 45,
            ansi: body.ansi !== false,
            known_hashes: knownHashes,
          },
          signal,
        );
        for (const item of out?.items ?? []) {
          if (item?.session_id && item?.screen_hash) {
            observedHashes.set(item.session_id, item.screen_hash);
          }
        }
        return { ok: true, value: out };
      }
      case 'agentBridge/send': {
        const out = await bridge.request(
          'POST',
          '/api/send',
          {
            session_id: body.session_id || body.sessionId,
            text: body.text,
            idempotency_key: body.idempotency_key || body.idempotencyKey || '',
          },
          signal,
        );
        return { ok: true, value: out };
      }
      case 'agentBridge/approve': {
        const out = await bridge.request(
          'POST',
          '/api/approve',
          {
            session_id: body.session_id || body.sessionId,
            decision: body.decision,
            expected_screen_hash: body.expected_screen_hash || body.expectedScreenHash,
            custom_keys: body.custom_keys || body.customKeys,
          },
          signal,
        );
        return { ok: true, value: out };
      }
      case 'agentBridge/taskStatus': {
        const out = await bridge.request(
          'POST',
          '/api/task/status',
          {
            task_id: body.task_id || body.taskId,
            status: body.status,
          },
          signal,
        );
        return { ok: true, value: out };
      }
      case 'agentBridge/taskPlan': {
        const payload = {
          task_id: body.task_id || body.taskId,
        };
        if (body.node_id || body.nodeId) {
          payload.node_id = body.node_id || body.nodeId;
          payload.status = body.status;
        } else if (Array.isArray(body.plan_nodes || body.planNodes)) {
          payload.plan_nodes = body.plan_nodes || body.planNodes;
        }
        const out = await bridge.request('POST', '/api/task/plan', payload, signal);
        return { ok: true, value: out };
      }
      case 'agentBridge/spaceFeed': {
        const dshSid = String(body.dshSessionId || '');
        const cwd = String(body.cwd || '').trim();
        if (!cwd) {
          return { ok: true, value: { items: [], max_seq: Number(body.since || 0) } };
        }
        const params = new URLSearchParams();
        params.set('cwd', cwd);
        if (body.since) params.set('since', String(body.since));
        if (body.limit) params.set('limit', String(body.limit));
        const ownedTasks = dshSid ? Array.from(ownedTasksByDsh.get(dshSid) ?? []) : [];
        const ownedSess = dshSid ? Array.from(ownedSessionsByDsh.get(dshSid) ?? []) : [];
        if (ownedTasks.length > 0) params.set('task_ids', ownedTasks.join(','));
        if (ownedSess.length > 0) params.set('session_ids', ownedSess.join(','));
        const out = await bridge.request('GET', `/api/space/feed?${params.toString()}`, undefined, signal);
        return { ok: true, value: out };
      }
      case 'agentBridge/spaceGit': {
        const dshSid = String(body.dshSessionId || '').trim();
        const reqCwd = String(body.cwd || '').trim();
        if (!reqCwd) {
          return { ok: true, value: { is_git: false } };
        }
        // Fail closed: require an active DSH session with a bound workspace cwd and canonical path match
        // so spaceGit cannot probe arbitrary host directories or escape via `..` / symlinks.
        const agentsSvc = typeof ctx?.get === 'function' ? ctx.get('agents') : ctx?.agents;
        const liveAgent = dshSid ? agentsSvc?.get?.(dshSid) : null;
        const boundCwd = String(liveAgent?.session?.meta?.cwd || (dshSid ? watch.getPolicy(dshSid).cwd : '') || '').trim();
        if (!dshSid || !boundCwd || !matchesWorkspacePath(reqCwd, boundCwd)) {
          return {
            ok: false,
            error: {
              code: 'agent-bridge/forbidden-workspace',
              message: 'requested cwd is outside the active DSH workspace',
              details: {},
            },
          };
        }
        const params = new URLSearchParams();
        params.set('cwd', reqCwd);
        if (body.file) params.set('file', String(body.file));
        const out = await bridge.request('GET', `/api/space/git?${params.toString()}`, undefined, signal);
        return { ok: true, value: out };
      }
      case 'agentBridge/watchConfig': {
        const dshSessionId = String(body.dshSessionId || '');
        if (body.mode !== undefined || body.taskId !== undefined || body.cwd !== undefined) {
          if (!dshSessionId) {
            return {
              ok: false,
              error: { code: 'agent-bridge/invalid', message: 'dshSessionId is required', details: {} },
            };
          }
          watch.setPolicy(dshSessionId, { mode: body.mode, taskId: body.taskId, cwd: body.cwd });
        }
        return { ok: true, value: watch.snapshotConfig(dshSessionId) };
      }
      case 'agentBridge/feedToAgent': {
        const dshSessionId = String(body.dshSessionId || '');
        const workerSessionId = String(body.sessionId || body.session_id || '');
        if (!workerSessionId) {
          return {
            ok: false,
            error: { code: 'agent-bridge/invalid', message: 'sessionId is required', details: {} },
          };
        }
        const detail = await bridge.request(
          'POST',
          '/api/inspect',
          { session_id: workerSessionId, lines: 40 },
          signal,
        );
        const s = detail.session ?? {};
        const promptText = [
          `[工作 Agent 现场汇报 — ${s.worker || 'worker'}@${s.manager || ''} (${workerSessionId})]`,
          `状态: ${s.state || 'unknown'} | 目录: ${s.cwd || '-'}${s.task_id ? ` | 任务: ${s.task_id}` : ''}`,
          detail.alert?.summary ? `告警: ${detail.alert.summary}` : '',
          '',
          '清洗后的最新终端输出：',
          '```text',
          detail.screen || '(empty)',
          '```',
          '',
          body.instruction || '请帮我分析当前状态、定位问题，并给出或执行下一步操作。',
        ].filter(Boolean).join('\n');

        const agentsSvc = typeof ctx?.get === 'function' ? ctx.get('agents') : ctx?.agents;
        const agent = dshSessionId ? agentsSvc?.get?.(dshSessionId) : null;
        if (!agent || typeof agent.followup !== 'function') {
          return {
            ok: true,
            value: {
              sent: false,
              mode: 'clipboard_fallback',
              sessionId: workerSessionId,
              promptText,
            },
          };
        }
        watch.noteHumanTurn(dshSessionId);
        await agent.followup(makeUserMessage(promptText, { kind: 'user' }));
        return { ok: true, value: { sent: true, mode: 'followup', sessionId: workerSessionId } };
      }
      default:
        return {
          ok: false,
          error: { code: 'agent-bridge/not-found', message: `unknown method ${endpoint}`, details: {} },
        };
    }
  };
}
