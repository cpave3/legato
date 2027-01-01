// Embedded Legato extension for Pi (`pi -e <path>`).
// Registers Legato's MCP server (`legato mcp serve`) and exposes Legato-managed
// skills without modifying the operator's `~/.pi/agent/mcp.json` or `.pi/mcp.json`.

const MCP_ENV_KEYS = [
  "LEGATO_TASK_ID",
  "LEGATO_EXECUTION_ID",
  "LEGATO_CONFIG",
  "LEGATO_HOME",
  "LEGATO_BROKER_SOCKET",
  "LEGATO_BROKER_TOKEN",
  "LEGATO_AGENT_SOCKET",
  "LEGATO_AGENT_TOKEN",
  "LEGATO_HOLDER",
  "LEGATO_WORKFLOW_RUN_ID",
  "LEGATO_WORKFLOW_STEP_ID",
  "LEGATO_WORKFLOW_ATTEMPT_ID",
  "LEGATO_WORKFLOW_TASK_ID",
  "XDG_CONFIG_HOME",
  "XDG_DATA_HOME",
  "XDG_RUNTIME_DIR",
  "TMUX",
  "TMUX_TMPDIR",
  "HOME",
  "PATH",
];

function collectMcpEnv(): Record<string, string> {
  const env: Record<string, string> = {};
  for (const key of MCP_ENV_KEYS) {
    const val = process.env[key];
    if (val !== undefined && val !== "") {
      env[key] = val;
    }
  }
  for (const [key, val] of Object.entries(process.env)) {
    if (key.startsWith("LEGATO_") && val !== undefined && val !== "") {
      env[key] = val;
    }
  }
  return env;
}

export default function (pi: any) {
  // This model belongs to this one RPC process. Never change models.json.
  // The bridge reads both values back before admitting the first prompt.
  const requested = process.env.LEGATO_PI_EVAL_WINDOW;
  if (requested !== undefined) {
    pi.registerCommand("legato-eval", {
      description: "Controlled pure trial",
      handler: async () => {},
    });
    pi.on("session_start", (_event: unknown, ctx: any) => {
      const model = ctx.model;
      if (!model) return;
      model.legatoCapacity ??= model.contextWindow;
      const limit = Number(requested) || model.legatoCapacity;
      if (Number.isSafeInteger(limit) && limit > 0 && limit <= model.legatoCapacity)
        model.contextWindow = limit;
    });
  }

  if (process.env.LEGATO_PI_MCP === "1" && process.env.LEGATO_BIN) {
    pi.registerMcpServer("legato", {
      command: process.env.LEGATO_BIN,
      args: ["mcp", "serve"],
      env: collectMcpEnv(),
      exposure: "direct",
      description: "Legato session, task, workflow, knowledge, and UI tools.",
    });
  }

  const skillsDir = process.env.LEGATO_PI_SKILLS_DIR;
  if (skillsDir) {
    pi.on("resources_discover", () => ({
      skillPaths: [skillsDir],
    }));
  }
}
