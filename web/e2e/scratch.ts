import { execFileSync, spawn } from "node:child_process"
import { chmodSync, existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs"
import { homedir, tmpdir } from "node:os"
import { join } from "node:path"
import { fileURLToPath } from "node:url"

// A scratch Legato for the browser tests, made as docs/agents/scratch-instance.md
// says: its own binary, config, database, data folder, runtime folders, tmux
// server and port, and every command run through a wrapper that drops the
// session's Legato variables. Nothing here reaches a running Legato.

export const repoRoot = fileURLToPath(new URL("../..", import.meta.url)).replace(/\/$/, "")
export const WEB_PORT = Number(process.env.LEGATO_E2E_PORT ?? 39871)
export const webOrigin = `http://localhost:${WEB_PORT}`

export interface ScratchState {
  dir: string
  tmuxDir: string
  wrapper: string
  binary: string
  pid: number
  token: string
  taskId: string
  designs: Record<string, string>
}

const STATE_ENV = "LEGATO_E2E_STATE"
const HEAVY_LOCK = join(homedir(), ".nuget", "packages", ".legato-heavy.lock")

function heavy(command: string, args: string[], cwd: string) {
  // Heavy builds share one lock with the other agents on this machine.
  if (existsSync(join(homedir(), ".nuget", "packages"))) execFileSync("flock", [HEAVY_LOCK, command, ...args], { cwd, stdio: "inherit" })
  else execFileSync(command, args, { cwd, stdio: "inherit" })
}

function run(state: Pick<ScratchState, "wrapper" | "binary">, ...args: string[]): string {
  return execFileSync(state.wrapper, [state.binary, ...args], { cwd: repoRoot, encoding: "utf8", stdio: ["ignore", "pipe", "pipe"] })
}

function json<T>(text: string): T {
  // A command may print a notice before its JSON.
  const start = text.indexOf("{")
  return JSON.parse(text.slice(start)) as T
}

export async function startScratch(): Promise<ScratchState> {
  const dirs: string[] = []
  let pid = 0
  try {
    return await start(dirs, started => { pid = started })
  } catch (err) {
    // A setup that fails leaves nothing behind.
    // codeeval-ignore lost-errors/empty-handler: a setup that failed may have no process left to kill; its folders are removed either way
    if (pid) try { process.kill(-pid, "SIGKILL") } catch { /* gone */ }
    for (const dir of dirs) rmSync(dir, { recursive: true, force: true })
    throw err
  }
}

function buildBinary(dir: string): string {
  if (process.env.LEGATO_E2E_BIN) return process.env.LEGATO_E2E_BIN
  const binary = join(dir, "legato")
  // The binary embeds the web UI it serves: build that first when it is missing.
  if (!existsSync(join(repoRoot, "internal", "server", "static", "dist", "index.html"))) heavy("pnpm", ["-C", "web", "run", "build"], repoRoot)
  heavy("go", ["build", "-o", binary, "./cmd/legato"], repoRoot)
  return binary
}

function writeConfig(dir: string): string {
  const config = join(dir, "config.yaml")
  writeFileSync(config, [
    "db:",
    `  path: ${join(dir, "legato.db")}`,
    `data_dir: ${join(dir, "data")}`,
    "web:",
    "  tls:",
    "    enabled: false",
    "board:",
    "  columns:",
    "    - name: Backlog",
    "    - name: Doing",
    "    - name: Review",
    "    - name: Done",
    "",
  ].join("\n"))
  return config
}

function writeWrapper(dir: string, config: string, tmuxDir: string): string {
  const xdg = join(dir, "xdg")
  mkdirSync(xdg)
  const wrapper = join(dir, "scratch")
  writeFileSync(wrapper, [
    "#!/bin/sh",
    "exec env -u LEGATO_SANDBOXED -u LEGATO_BROKER_SOCKET -u LEGATO_BROKER_TOKEN \\",
    "  -u LEGATO_TASK_ID -u LEGATO_EXECUTION_ID -u LEGATO_SOCKET -u LEGATO_BIN \\",
    "  -u CLAUDE_CODE_PLUGIN_DIRS -u TMUX \\",
    `  LEGATO_CONFIG=${config} XDG_RUNTIME_DIR=${xdg} TMUX_TMPDIR=${tmuxDir} \\`,
    '  "$@"',
    "",
  ].join("\n"))
  chmodSync(wrapper, 0o755)
  return wrapper
}

function required(value: string | undefined, what: string): string {
  if (!value) throw new Error(`${what} printed no ID`)
  return value
}

// A task, and the sample designs on it.
function seed(state: ScratchState) {
  run(state, "columns", "sync")
  const created = json<{ data?: { id?: string } }>(run(state, "task", "create", "Designs in the browser", "--json"))
  state.taskId = required(created.data?.id, "task create")
  for (const name of ["hostile", "sidebar", "checkout"]) {
    const submitted = json<{ design?: { id: string } }>(run(state, "design", "submit", join(repoRoot, "testdata", "designs", name), "--task", state.taskId, "--json"))
    state.designs[name] = required(submitted.design?.id, `design submit of ${name}`)
  }
}

async function answers(url: string): Promise<boolean> {
  try {
    return (await fetch(url)).ok
  } catch { // codeeval-ignore lost-errors/error-to-success: a server that is not up yet refuses the connection; the caller keeps asking until it answers or times out
    return false
  }
}

async function waitForHealth(log: string) {
  const deadline = Date.now() + 30_000
  while (!(await answers(`${webOrigin}/health`))) {
    if (Date.now() > deadline) throw new Error(`the scratch Legato did not answer on ${webOrigin}; see ${log}`)
    await new Promise(done => setTimeout(done, 250))
  }
}

async function start(dirs: string[], started: (pid: number) => void): Promise<ScratchState> {
  // Short folders: they hold sockets, whose paths are limited.
  const dir = mkdtempSync("/tmp/lgd-")
  const tmuxDir = mkdtempSync("/tmp/lgdt-")
  dirs.push(dir, tmuxDir)
  const binary = buildBinary(dir)
  const wrapper = writeWrapper(dir, writeConfig(dir), tmuxDir)
  const state: ScratchState = { dir, tmuxDir, wrapper, binary, pid: 0, token: "", taskId: "", designs: {} }
  seed(state)

  const server = spawn(wrapper, [binary, "serve", "--port", String(WEB_PORT)], { cwd: repoRoot, detached: true, stdio: ["ignore", "ignore", "ignore"] })
  server.unref()
  state.pid = server.pid ?? 0
  started(state.pid)
  await waitForHealth(join(dir, "data", "logs", "legato.log"))
  // The server makes the token when it starts.
  state.token = required(run(state, "auth", "token").trim().split(/\s+/).pop(), "auth token")
  const statePath = join(dir, "state.json")
  writeFileSync(statePath, JSON.stringify(state))
  process.env[STATE_ENV] = statePath
  return state
}

export function scratchState(): ScratchState {
  const path = process.env[STATE_ENV]
  if (!path) throw new Error(`${STATE_ENV} is not set: the global setup did not run`)
  return JSON.parse(readFileSync(path, "utf8")) as ScratchState
}

export async function stopScratch() {
  const path = process.env[STATE_ENV]
  if (!path || !existsSync(path)) return
  const state = scratchState()
  if (state.pid) {
    // The wrapper execs legato, so the process group is the server's.
    // codeeval-ignore lost-errors/empty-handler: the scratch server may have exited already; there is nothing left to stop
    try { process.kill(-state.pid, "SIGTERM") } catch { /* already gone */ }
    for (let i = 0; i < 40; i++) {
      try { process.kill(state.pid, 0) } catch { break }
      await new Promise(done => setTimeout(done, 100))
    }
    // codeeval-ignore lost-errors/empty-handler: the scratch server stopped on SIGTERM; there is nothing left to kill
    try { process.kill(-state.pid, "SIGKILL") } catch { /* stopped */ }
  }
  // codeeval-ignore lost-errors/empty-handler: a run that started no agent has no tmux server of its own to stop
  try { execFileSync(state.wrapper, ["tmux", "kill-server"], { stdio: "ignore" }) } catch { /* no tmux server ran */ }
  rmSync(state.dir, { recursive: true, force: true })
  rmSync(state.tmuxDir, { recursive: true, force: true })
}

// scratchRun runs the scratch Legato's CLI, as an agent of its would.
export function scratchRun(...args: string[]): string {
  return run(scratchState(), ...args)
}

export const screenshotDir = process.env.LEGATO_E2E_SCREENSHOTS ?? join(tmpdir(), "legato-design-screenshots")
