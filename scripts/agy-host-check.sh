#!/usr/bin/env bash
# Checks what Legato's Antigravity support depends on, on the machine it runs
# on (LEG-890). Run it on the host, then once more inside an Antigravity
# agent's sandbox (start an Antigravity agent and run it from its folder):
#
#   scripts/agy-host-check.sh [out-dir]
#
# It never prints or saves a token, a credential file's name or contents, or
# an account's name: it reports exit codes, the key names of agy's usage
# JSON (every string value replaced), and ACP protocol answers (method,
# update kinds, option IDs). It spends one short model turn.
set -uo pipefail

out=${1:-./agy-host-check}
mkdir -p "$out"
agy=${AGY:-$(command -v agy || echo "$HOME/.local/bin/agy")}
echo "agy: $agy"
if [ ! -x "$agy" ]; then
  echo "agy not found: set AGY=/path/to/agy" >&2
  exit 1
fi
"$agy" --version 2>/dev/null | head -1 | sed 's/^/version: /'
echo "sandboxed: ${LEGATO_SANDBOXED:-0}"

echo
echo "== 1. Is the login one a sandboxed agent can use? (file storage, no D-Bus)"
env -u DBUS_SESSION_BUS_ADDRESS AGY_CLI_FORCE_FILE_TOKEN_STORAGE=1 "$agy" usage --json >"$out/usage.raw.json" 2>/dev/null
file_status=$?
echo "file-stored login: exit $file_status"
"$agy" usage --json >/dev/null 2>&1
echo "login as this shell has it: exit $?"

echo
echo "== 2. The usage JSON's shape (strings scrubbed) -> $out/usage.shape.json"
if [ "$file_status" = 0 ] && command -v python3 >/dev/null; then
  python3 -I - "$out/usage.raw.json" "$out/usage.shape.json" <<'PY'
import json, sys
def scrub(value, key=""):
    if isinstance(value, dict):
        return {k: scrub(v, k) for k, v in value.items()}
    if isinstance(value, list):
        return [scrub(v, key) for v in value]
    if isinstance(value, str):
        # Times and enum-like words are kept; anything else could name a person.
        if key.endswith("time") or key.endswith("_at") or key in ("unit", "kind", "type", "tier", "window", "period"):
            return value
        return "<string>"
    return value
data = json.load(open(sys.argv[1]))
json.dump(scrub(data), open(sys.argv[2], "w"), indent=2)
def paths(value, prefix=""):
    if isinstance(value, dict):
        for k, v in value.items():
            yield from paths(v, f"{prefix}.{k}" if prefix else k)
    elif isinstance(value, list):
        for v in value[:1]:
            yield from paths(v, prefix + "[]")
    else:
        yield f"{prefix}: {type(value).__name__}"
for line in sorted(set(paths(data))):
    print("  " + line)
PY
fi
rm -f "$out/usage.raw.json"

echo
echo "== 3. ACP: initialize, session/new, one prompt, set_config_option, session/close"
if ! command -v python3 >/dev/null; then
  echo "python3 is needed for the ACP probe" >&2
  exit 1
fi
work=$(mktemp -d)
AGY_CLI_FORCE_FILE_TOKEN_STORAGE=1 python3 -I - "$agy" "$work" "$out" <<'PY'
import json, subprocess, sys, threading, queue, time
agy, work, out = sys.argv[1], sys.argv[2], sys.argv[3]
proc = subprocess.Popen([agy, "acp"], stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=open(out + "/acp.stderr.log", "w"), cwd=work, text=True, bufsize=1)
inbox = queue.Queue()
def reader():
    for line in proc.stdout:
        try:
            inbox.put(json.loads(line))
        except ValueError:
            pass
    inbox.put(None)
threading.Thread(target=reader, daemon=True).start()
seq = [0]
updates = {}
requests = []
def send(msg):
    msg["jsonrpc"] = "2.0"
    proc.stdin.write(json.dumps(msg) + "\n"); proc.stdin.flush()
def call(method, params, timeout=120):
    seq[0] += 1
    mine = seq[0]
    send({"id": mine, "method": method, "params": params})
    deadline = time.time() + timeout
    while time.time() < deadline:
        try:
            m = inbox.get(timeout=1)
        except queue.Empty:
            continue
        if m is None:
            return None, {"message": "agy exited"}
        if m.get("method") == "session/update":
            kind = m["params"]["update"].get("sessionUpdate")
            updates[kind] = updates.get(kind, 0) + 1
            if kind == "usage_update":
                updates["usage_update keys"] = sorted(m["params"]["update"].keys())
            continue
        if "method" in m and "id" in m:
            requests.append(m["method"])
            if m["method"] == "elicitation/create":
                schema = m["params"].get("requestedSchema", {})
                print("  elicitation: mode", m["params"].get("mode"), "properties", {k: v.get("type") for k, v in schema.get("properties", {}).items()})
                send({"id": m["id"], "result": {"action": "decline"}})
            else:
                print("  request:", m["method"], "options", [o.get("kind") for o in m["params"].get("options", [])])
                send({"id": m["id"], "result": {"outcome": {"outcome": "cancelled"}}})
            continue
        if m.get("id") == mine:
            return m.get("result"), m.get("error")
    return None, {"message": "timed out"}

result, error = call("initialize", {"protocolVersion": 1, "clientCapabilities": {"elicitation": {"form": {}}}, "clientInfo": {"name": "legato-check", "version": "0"}})
print("initialize:", "error " + str(error) if error else "ok, loadSession=%s" % result.get("agentCapabilities", {}).get("loadSession"))
result, error = call("session/new", {"cwd": work, "mcpServers": [], "_meta": {"antigravity": {"systemPrompt": {"append": "Answer in one word."}}}})
if error:
    print("session/new: error", error.get("code"), error.get("message"))
    sys.exit(2)
session = result["sessionId"]
print("session/new: ok")
print("  modes:", [m.get("id") for m in (result.get("modes") or {}).get("availableModes", [])], "current", (result.get("modes") or {}).get("currentModeId"))
for option in result.get("configOptions") or []:
    print("  config option:", option.get("id"), option.get("category"), option.get("type"), "choices", len(option.get("options") or []))
result, error = call("session/prompt", {"sessionId": session, "prompt": [{"type": "text", "text": "Say ok."}]})
print("session/prompt:", "error " + str(error) if error else "stopReason=%s, result keys %s" % (result.get("stopReason"), sorted(result.keys())))
print("  updates seen:", updates)
print("  requests seen:", requests)
result, error = call("session/load", {"sessionId": session, "cwd": work, "mcpServers": []}, timeout=60)
print("session/load (same process):", "error %s" % error if error else "ok", "updates now", updates)
result, error = call("session/load", {"sessionId": "no-such-session", "cwd": work, "mcpServers": []}, timeout=60)
print("session/load (unknown):", "error code %s" % (error or {}).get("code"))
call("session/close", {"sessionId": session}, timeout=15)
proc.stdin.close()
try:
    proc.wait(timeout=20)
    print("exit after stdin closed:", proc.returncode)
except subprocess.TimeoutExpired:
    proc.kill()
    print("agy did not exit within 20 s of its stdin closing")
PY
rm -rf "$work"
echo
echo "Done. Share $out/usage.shape.json and this output; $out/acp.stderr.log is agy's own log (check it holds no account details before sharing)."
