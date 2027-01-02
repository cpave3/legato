#!/usr/bin/python3 -I
"""A small 'flatpak run' interface inside the outer sandbox."""
import json
import os
import subprocess
import sys

def check_path(path):
    resolved = os.path.realpath(path)
    if resolved == "/" or resolved.split("/")[1] in ("dev", "proc", "run", "sys"):
        sys.exit("flatpak path refused: " + path)


apps = dict(pair.split("=") for pair in "@APPS@".split())
source = None
args = sys.argv[1:]
options = ["--sandbox", "--clear-env", "--no-session-bus", "--no-a11y-bus",
           "--no-documents-portal", "--unshare=network", "--die-with-parent"]
# Include only the caller's project and explicit test paths from the
# outer sandbox. Flatpak --sandbox discards manifest filesystem grants.
check_path(os.getcwd())
options.append("--filesystem=" + os.getcwd())
if not args or args.pop(0) != "run":
    sys.exit("only flatpak run is supported")

while args and args[0].startswith("-"):
    arg = args.pop(0)
    if arg in ("--user", "--system") and source is None:
        source = arg[2:]
        continue
    if arg in ("--env", "--filesystem") and args:
        arg += "=" + args.pop(0)
    if arg in ("--nodevice=input", "--no-session-bus", "--no-a11y-bus",
               "--no-documents-portal", "--die-with-parent",
               "--nosocket=session-bus", "--nosocket=system-bus",
               "--nosocket=pulseaudio", "--nosocket=wayland", "--nosocket=x11"):
        options.append(arg)
    elif arg.startswith("--filesystem=/"):
        check_path(arg.split("=", 1)[1].split(":", 1)[0])
        options.append(arg)
    elif arg.startswith(("--env=XDG_DATA_HOME=/",
                         "--env=XDG_CONFIG_HOME=/", "--env=XDG_CACHE_HOME=/")):
        options.append(arg)
    else:
        sys.exit("flatpak option refused: " + arg)
if not args or args[0] not in apps or (source and apps[args[0]] != source):
    sys.exit("flatpak app refused")
gate = "/run/legato-workload/gate.py"
if "@GATE@":
    try:
        result = subprocess.check_output([gate, "status"])
        playing = json.loads(result)["playing"]
    except (OSError, subprocess.CalledProcessError, KeyError, ValueError):
        sys.exit("workload gate unavailable")
    if playing is not False:
        sys.exit("workload blocked during play")

home = os.path.join("/tmp/legato-apps", args[0])
os.makedirs(home, mode=0o700, exist_ok=True)
options.extend(["--filesystem=" + home, "--env=HOME=" + home])
for key, default in (("XDG_DATA_HOME", "data"), ("XDG_CONFIG_HOME", "config"),
                     ("XDG_CACHE_HOME", "cache")):
    prefix = "--env=" + key + "="
    path = next((arg[len(prefix):] for arg in reversed(options)
                 if arg.startswith(prefix)), os.environ.get(key))
    if not path or not os.path.isabs(path):
        path = os.path.join(home, default)
    check_path(path)
    os.makedirs(path, mode=0o700, exist_ok=True)
    options.append("--filesystem=" + path)
    options.append(prefix + path)

if os.environ.get("LEGATO_RENDER_NODE"):
    options.append("--device=dri")
    if os.environ.get("DISPLAY", "").startswith(":") and "--nosocket=x11" not in options:
        options.append("--socket=x11")

binary = "/run/legato-workload/flatpak"
os.execv(binary, ["flatpak", "run", *options, *args])
