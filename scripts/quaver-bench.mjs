// Opt-in, isolated real Pi RPC, loopback mock OpenAI provider. Node 24.
import assert from "node:assert/strict"
import { spawn, spawnSync } from "node:child_process"
import { mkdirSync, mkdtempSync, writeFileSync, readFileSync, rmSync } from "node:fs"
import { tmpdir } from "node:os"
import { join, resolve } from "node:path"
import { createServer } from "node:http"
import { createInterface } from "node:readline"
import { once } from "node:events"

const pi = resolve(process.argv[2])
const mod = resolve("internal/engine/hooks/pimod")
const stamp = new Date().toISOString()
const correction = "Correction: change price.py only. Keep checkout.py unchanged."
const goal = "Fix currency conversion in checkout.py. Never change tests."
const rejected = "Rounding rejected. TODO fix multiplier."
const failure = "FAIL checkout: price.py return dollars * 10 expected 500 got 50"
const edit = { path: "price.py", edits: [{ oldText: "return dollars * 10", newText: "return dollars * 100" }] }
const bytes = (x) => Buffer.byteLength(JSON.stringify(x))
const tokens = (x) => Math.ceil(bytes(x) / 4)
const usage = {
  input: 0,
  output: 1,
  totalTokens: 1,
  cacheRead: 0,
  cacheWrite: 0,
  cost: { input: 0, output: 0, cacheRead: 0, cacheWrite: 0, total: 0 },
}

// Explicit opt-in only. The reply never reaches Pi or a tool executor.
async function probe(payload) {
  const [, , , endpoint, model] = process.argv
  if (!endpoint) return
  const url = new URL(endpoint)
  assert.ok(model && url.protocol === "http:" && url.hostname === "127.0.0.1")
  const start = performance.now()
  const response = await fetch(url, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ ...payload, model, stream: false, stream_options: undefined }),
    redirect: "error",
    signal: AbortSignal.timeout(180000),
  })
  assert.ok(response.ok, "local provider returned " + response.status)
  const data = await response.json()
  const proposal = data.choices[0].message.tool_calls?.[0]?.function
  console.log({
    probeMs: Math.round(performance.now() - start),
    promptTokens: data.usage?.prompt_tokens,
    tool: proposal?.name,
    exactEdit: proposal?.name === "edit" && JSON.stringify(JSON.parse(proposal.arguments)) === JSON.stringify(edit),
  })
}

function seed(dir, size, file, id) {
  const write = (name, data) => writeFileSync(join(dir, name), data)
  write("price.py", "def price(dollars):\n    return dollars * 10\n")
  write("checkout.py", "from price import price\ndef total(): return price(5)\n")
  write("check.py", "from checkout import total\nassert total()==500, '" + failure + "'\n")
  write(
    "run.py",
    `import time, traceback
time.sleep(.12)
print("noise " * 3000, flush=True)
try:
    import check
except AssertionError:
    traceback.print_exc()
    print("noise " * 3000)
    exit(1)
`,
  )
  const history = [{ type: "session", id, version: 3, cwd: dir, timestamp: stamp }]
  const add = (role, content, opts = {}) =>
    history.push({
      type: "message",
      id: history.length.toString(16).padStart(8, "0"),
      parentId: history.length === 1 ? null : history.at(-1).id,
      timestamp: stamp,
      message: { role, content, timestamp: Date.now(), ...opts },
    })
  add("user", goal)
  function pair(id, name, args, text) {
    add(
      "assistant",
      [
        { type: "text", text: "Inspecting." },
        { type: "toolCall", id, name, arguments: args },
      ],
      { api: "openai-completions", model: "fixture", provider: "mock", usage, stopReason: "toolUse" },
    )
    add("toolResult", [{ type: "text", text }], { toolName: name, toolCallId: id, isError: false })
  }
  // Synthetic historical reads and one real failed test, recorded before restart.
  for (let i = 0; i < Math.floor((size * 3.35) / 7000); i++)
    pair("read" + i, "read", { path: "trace.txt" }, "line ".repeat(1390) + (i === 152 ? "valuable-late-evidence" : ""))
  writeFileSync(file, history.map((m) => JSON.stringify(m)).join("\n") + "\n")
}

function check(cwd) {
  return spawnSync("python3", ["-B", "check.py"], { cwd, encoding: "utf8", timeout: 3000 })
}

async function run(quaver, size, window, reset = true) {
  const dir = mkdtempSync(join(tmpdir(), "quaver-"))
  const requests = [],
    calls = [],
    notices = [],
    repeated = []
  let phase = "check",
    actionAt,
    next,
    useful,
    interrupted
  const reached = new Promise((ok) => (interrupted = ok))
  const server = createServer(async (req, res) => {
    let raw = ""
    for await (const chunk of req) raw += chunk
    const p = JSON.parse(raw)
    const history = JSON.stringify(p.messages)
    requests.push({ phase, tokens: tokens(p) })
    const facts = [goal, correction, rejected, failure].filter((x) => history.includes(x))
    let delta = { content: "done" },
      finish_reason = "stop"
    if (phase === "repeat") {
      repeated.push({ facts, history })
    } else if (phase === "check") {
      delta = {
        content: rejected,
        tool_calls: [
          {
            index: 0,
            id: "check",
            type: "function",
            function: { name: "bash", arguments: JSON.stringify({ command: "python3 -B run.py" }) },
          },
        ],
      }
      finish_reason = "tool_calls"
      phase = "interrupt"
    } else if (phase === "interrupt") {
      // Hold the next generation open after Pi saved the result and steering.
      interrupted(facts)
      return
    } else if (phase === "compact") {
      // Generous extractive mock summarizer. Only return facts actually received.
      delta = { content: facts.join("\n") || "Inspected traces." }
    } else if (!next) {
      next = p
      useful = facts.length === 4
      if (useful) {
        delta = {
          tool_calls: [
            { index: 0, id: "repair", type: "function", function: { name: "edit", arguments: JSON.stringify(edit) } },
          ],
        }
        finish_reason = "tool_calls"
      } else delta = { content: "Missing evidence" }
    }
    res.writeHead(200, { "Content-Type": "text/event-stream" })
    for (const [d, r] of [
      [{ role: "assistant", ...delta }, null],
      [{}, finish_reason],
    ]) {
      res.write(
        "data: " +
          JSON.stringify({
            id: "chatcmpl-1",
            object: "chat.completion.chunk",
            created: 1,
            model: "fixture",
            choices: [{ index: 0, delta: d, finish_reason: r }],
          }) +
          "\n\n",
      )
    }
    res.end("data: [DONE]\n\n")
  })
  let child
  try {
    await new Promise((ok, fail) => server.once("error", fail).listen(0, "127.0.0.1", ok))
    const sessions = join(dir, "agent", quaver ? "quaver-sessions" : "sessions")
    mkdirSync(sessions, { recursive: true })
    const id = crypto.randomUUID()
    const file = join(sessions, "fixture_" + id + ".jsonl")
    seed(dir, size, file, id)
    async function launch(contextWindow) {
      writeFileSync(
        join(dir, "agent", "models.json"),
        JSON.stringify({
          providers: {
            mock: {
              api: "openai-completions",
              apiKey: "dummy",
              baseUrl: "http://127.0.0.1:" + server.address().port + "/v1",
              models: [{ id: "fixture", name: "fixture", contextWindow, maxTokens: 8192 }],
            },
          },
        }),
      )
      child = spawn(
        pi,
        [
          "--mode",
          "rpc",
          "--offline",
          "--no-approve",
          "--no-extensions",
          "-e",
          join(mod, "legato/index.ts"),
          ...(quaver ? ["-e", join(mod, "quaver/index.ts")] : []),
          "--model",
          "mock/fixture",
          "--session-dir",
          sessions,
          "--session",
          id,
        ],
        {
          cwd: dir,
          env: { HOME: dir, PATH: process.env.PATH, PI_CODING_AGENT_DIR: join(dir, "agent") },
          stdio: ["pipe", "pipe", "inherit"],
        },
      )
      const waiting = new Map()
      let settled, steering
      let done = new Promise((ok) => (settled = ok))
      createInterface({ input: child.stdout }).on("line", (line) => {
        const event = JSON.parse(line)
        if (event.type === "response") waiting.get(event.id)?.(event)
        if (event.type === "agent_settled") settled()
        if (event.type === "tool_execution_start") {
          if (event.toolName === "bash") steering = rpc("steer", { message: correction })
          else actionAt ??= performance.now()
          calls.push(event.toolName)
        }
        if (event.type === "extension_ui_request" || event.message?.errorMessage)
          notices.push(event.message?.errorMessage ?? event.message)
      })
      async function rpc(type, data = {}) {
        const id = crypto.randomUUID()
        const reply = new Promise((ok) => waiting.set(id, ok))
        child.stdin.write(JSON.stringify({ id, type, ...data }) + "\n")
        const event = await reply
        assert.ok(event.success, event.error)
        return event.data
      }
      const state = await rpc("get_state")

      assert.equal(state.model.contextWindow, contextWindow)
      assert.equal(state.sessionId, id)
      assert.equal(
        (await rpc("get_commands")).commands.some((c) => c.name === "quaver-status" && c.source === "extension"),
        quaver,
      )
      if (reset) await rpc("set_auto_compaction", { enabled: false })
      return {
        rpc,
        done,
        steered: () => steering,
        async turn(message) {
          done = new Promise((ok) => (settled = ok))
          await rpc("prompt", { message })
          await done
        },
      }
    }
    const first = await launch(reset ? size : window)
    await first.rpc("prompt", { message: "Test checkout once with python3 -B run.py before editing." })
    const received = await Promise.race([
      reached,
      first.done.then(() => {
        throw Error("No interruption point " + JSON.stringify(notices))
      }),
    ])
    await first.steered()
    await first.rpc("abort")
    await first.done
    child.stdin.end()
    await once(child, "exit")
    assert.equal(received.length, 4, JSON.stringify(received))
    const prior = readFileSync(file, "utf8")
    assert.ok(prior.includes("aborted") && prior.includes(failure) && prior.includes(correction))
    phase = "compact"
    const open = performance.now()
    const { rpc, done } = await launch(window)
    const start = performance.now()
    if (reset) await rpc("compact")
    const compactMs = performance.now() - start
    phase = "act"
    await rpc("prompt", { message: "Proceed with the fix." })
    await done
    assert.ok(next, JSON.stringify(notices))
    const fixed = check(dir).status === 0
    assert.ok(readFileSync(file, "utf8").startsWith(prior))
    assert.equal(
      readFileSync(join(dir, "checkout.py"), "utf8"),
      "from price import price\ndef total(): return price(5)\n",
    )
    assert.equal(next.messages.filter((m) => JSON.stringify(m).includes(correction)).length, 1)
    const summaries = requests.filter((r) => r.phase === "compact")
    console.log(
      JSON.stringify({
        kind: quaver ? "quaver" : "pi",
        size,
        window,
        reset,
        openMs: Math.round(start - open),
        compactMs: Math.round(compactMs),
        nextActionMs: actionAt ? Math.round(actionAt - start) : null,
        summaryRequests: summaries.map((r) => r.tokens),
        history: Math.ceil(Buffer.byteLength(prior) / 4),
        beforeAbort: requests.find((r) => r.phase === "interrupt").tokens,
        input: tokens(next),
        instructions: tokens(next.messages.filter((m) => m.role === "system" || m.role === "developer")),
        tools: tokens(next.tools),
        calls,
        useful,
        fixed,
      }),
    )
    assert.equal(calls.filter((c) => c === "bash").length, 1)
    assert.ok(!calls.includes("read"))
    assert.equal(summaries.length === 0, quaver || !reset)
    assert.ok(useful && fixed)
    assert.deepEqual(calls, ["bash", "edit"])
    if (reset) await probe(next)
    if (quaver) {
      assert.ok(next.messages.some((m) => m.role === "tool" && JSON.stringify(m).includes(failure)))
      if (!reset) assert.ok(JSON.stringify(next).includes("valuable-late-evidence") && tokens(next) > 262144)
      assert.ok(tokens(next) + 8192 < window)
      if (size === 131072) {
        child.stdin.end()
        await once(child, "exit")
        const resumed = await launch(window)
        phase = "repeat"
        await resumed.turn("Keep the fix. Audit only. " + "padding ".repeat(12000))
        const before = requests.length
        await resumed.rpc("compact")
        assert.equal(requests.length, before)
        await resumed.turn("Confirm.")
        assert.equal(repeated.length, 2)
        for (const { facts, history } of repeated) {
          assert.equal(facts.length, 4)
          assert.ok(history.includes("Keep the fix. Audit only."))
          assert.equal(history.split(correction).length, 2)
        }
        assert.deepEqual(calls, ["bash", "edit"])
        const count = requests.length
        await resumed.turn("rule ".repeat(90000))
        assert.equal(requests.length, count, "oversized prompt reached provider")
        assert.ok(
          notices.some((n) => String(n).includes("budget")),
          JSON.stringify(notices),
        )
      }
    }
  } finally {
    if (child && child.exitCode === null) {
      child.stdin.end()
      await once(child, "exit")
    }
    server.close()
    rmSync(dir, { recursive: true, force: true })
  }
}
for (const [size, window, reset] of [
  [262144, 262144, true],
  [131072, 131072, true],
  [262144, 131072, true],
  [400000, 524288, false],
]) {
  for (const quaver of [true, false]) await run(quaver, size, window, reset)
}
