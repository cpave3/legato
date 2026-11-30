const stateEvents = [
  'session.start', 'session.end', 'turn.start', 'turn.complete',
  'permission.request', 'permission.resolved', 'question.request', 'question.resolved',
  'background.start', 'background.exit', 'agent.spawn', 'agent.finish',
];
const observerEvents = new Set(['message.append']);
const stateFields = [
  'sessionId', 'reason', 'name', 'parentSessionId', 'turnId', 'source',
  'requestId', 'toolName', 'decision', 'messageId', 'jobId', 'exitCode', 'agentId', 'background',
];
const hookTimeout = 10_000;
// At exit Chimera gives every end hook two seconds together.
const usageFlushTimeout = 1500;

function beforeDeadline(promise, deadline) {
  let timer;
  return Promise.race([
    promise,
    new Promise((_, reject) => {
      timer = setTimeout(() => reject(new Error('Legato link exceeded 10s deadline')), Math.max(0, deadline - Date.now()));
    }),
  ]).finally(() => clearTimeout(timer));
}

// usageReporter sends what each model request used to a link of its own, so
// it never holds up a hook, and losing it never fails the session's link.
// Each record has an ID, so one written twice is counted once.
function usageReporter() {
  const run = globalThis.crypto.randomUUID();
  const queue = [];
  let count = 0;
  let child;
  let pump;

  async function drain($) {
    for (let failures = 0; queue.length;) {
      try {
        if (!child) {
          const started = $.process.spawn({ argv: [$.env.get('LEGATO_BIN'), 'agent', 'link', 'chimera', '--usage'] });
          const ended = () => { if (child === started) child = undefined; };
          started.exitPromise.then(ended, ended);
          (async () => { for await (const _ of started.output); })().catch(() => {});
          child = started;
        }
        await child.write(JSON.stringify(queue[0]) + '\n');
        queue.shift();
        failures = 0;
      } catch {
        child = undefined;
        // The records wait for the next request's.
        if (++failures === 3) return;
      }
    }
  }

  function start($) {
    pump ??= drain($).catch(() => {}).finally(() => { pump = undefined; });
    return pump;
  }

  return {
    add($, fields) {
      if (!(fields.inputTokens > 0) && !(fields.outputTokens > 0)) return;
      const record = { requestId: `${run}:${++count}`, at: new Date().toISOString(), ...fields };
      if ($.session.isSubagent) record.subagent = true;
      const hook = $.env.get('LEGATO_HOOK_NAME');
      if (hook) record.hook = hook;
      if (queue.length >= 1000) queue.shift();
      queue.push(record);
      start($);
    },
    async close($) {
      const flush = async () => {
        if (queue.length) await start($);
        if (!child) return;
        const last = child;
        last.close();
        await last.exitPromise;
      };
      await beforeDeadline(flush(), Date.now() + usageFlushTimeout).catch(() => {});
    },
  };
}

export async function register(on) {
  const usage = usageReporter();
  on('turn.step', async ($, event, next) => {
    try {
      return await next();
    } finally {
      const used = event.usage;
      if (used && $.env.get('LEGATO_TASK_ID')) {
        try {
          usage.add($, {
            model: event.model, inputTokens: used.inputTokens, outputTokens: used.outputTokens,
            cachedInputTokens: used.cachedInputTokens,
          });
        } catch {}
      }
    }
  });
  // Chimera does not say what the request that compacts a conversation
  // used: Legato estimates it from the context before and after.
  on('compaction.end', async ($, event, next) => {
    if (event.success && $.env.get('LEGATO_TASK_ID')) {
      try {
        const model = $.session.model;
        usage.add($, {
          model: `${model.providerId}/${model.modelId}`, inputTokens: event.tokensBefore,
          outputTokens: event.tokensAfter, cachedInputTokens: 0, compaction: true,
        });
      } catch {}
    }
    return next();
  });

  const queue = [];
  let seq = 0;
  let child;
  let output;
  let pump;
  let failure;
  let inFlight;
  let activeContext;

  async function drain($) {
    if (!child) {
      child = $.process.spawn({ argv: [$.env.get('LEGATO_BIN'), 'agent', 'link', 'chimera'] });
      output = (async () => {
        for await (const chunk of child.output) {
          if (chunk.stream === 'stderr') await activeContext.ui.log(chunk.text.trimEnd(), { to: 'debug' });
        }
      })().catch(error => { failure = error; });
      // Observe rejection immediately, even if the session is still open.
      child.exitPromise.catch(error => { failure = error; });
    }
    while (queue.length) {
      if (failure) throw failure;
      const record = queue[0];
      inFlight = record;
      const deadline = Date.now() + hookTimeout;
      // Retry the same seq; the link deduplicates a write accepted before a failure.
      await beforeDeadline((async () => {
        for (let attempt = 0; ; attempt++) {
          if (failure) throw failure;
          if (Date.now() >= deadline) throw new Error('Legato link exceeded 10s deadline');
          try {
            await child.write(JSON.stringify(record) + '\n');
            return;
          } catch (error) {
            if (attempt === 2 || Date.now() >= deadline) throw error;
            await new Promise(resolve => setTimeout(resolve, 25 * (attempt + 1)));
          }
        }
      })(), deadline);
      queue.shift();
      inFlight = undefined;
    }
  }

  function startPump($) {
    if (!pump && !failure) {
      pump = Promise.resolve().then(() => drain($)).catch(error => { failure = error; }).finally(() => {
        pump = undefined;
        if (queue.length && !failure) startPump($);
      });
    }
    return pump;
  }

  for (const type of [...stateEvents, ...observerEvents]) {
    on(type, async ($, event, next) => {
      if (!$.env.get('LEGATO_TASK_ID')) return next();
      // Beside the session's own last records, never before them.
      const flushed = type === 'session.end' && event.reason !== 'switch' ? usage.close($) : undefined;
      if ($.session.isSubagent) {
        await flushed;
        return next();
      }
      activeContext = $;
      if (failure) throw failure;
      const deadline = Date.now() + hookTimeout;
      // Message bodies, permission args and error text can exceed the pipe's
      // line limit; the link needs only lifecycle and activity metadata.
      const record = { type, cwd: $.session.cwd, seq: ++seq };
      for (const field of stateFields) {
        if (event[field] !== undefined) record[field] = event[field];
      }
      for (const field of ['command', 'description']) {
        if (event[field] !== undefined) record[field] = event[field].slice(0, 4096);
      }
      if (type === 'session.start') {
        record.serverUrl = await beforeDeadline($.server.url(), deadline);
        record.version = $.chimera.version;
        record.apiVersion = $.api.version;
      }
      // A hard bound trades hook latency for lossless critical records. When
      // only critical/in-flight records remain, backpressure rather than grow
      // memory. A wedged link fails visibly after 10s instead of dropping state.
      while (queue.length >= 1000) {
        const oldest = queue.findIndex(item => item !== inFlight && observerEvents.has(item.type));
        if (oldest !== -1) {
          queue.splice(oldest, 1);
          break;
        }
        if (observerEvents.has(type)) return next();
        await beforeDeadline(startPump($), deadline);
        if (failure) throw failure;
      }
      queue.push(record);
      startPump($);
      if (type === 'session.end' && event.reason !== 'switch') {
        do {
          await beforeDeadline(startPump($), deadline);
          if (failure) throw failure;
        } while (queue.length);
        await beforeDeadline(Promise.resolve(child.close()), deadline);
        const result = await beforeDeadline(child.exitPromise, deadline);
        await beforeDeadline(output, deadline);
        if (failure) throw failure;
        if (result.code !== 0) throw new Error(`Legato link exited: ${result.code ?? result.signal}`);
        await flushed;
      }
      return next();
    });
  }
}
