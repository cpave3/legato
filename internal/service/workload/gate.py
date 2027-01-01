#!/usr/bin/python3 -I
"""Cooperative Linux workload gate. Only 'serve' inspects the host."""
import argparse
import contextlib
import fcntl
import json
import os
import socket
import subprocess
import sys
from pathlib import Path


def scan(proc, prefixes):
    playing, engines = False, 0
    for pid in proc.iterdir():
        if not pid.name.isdecimal():
            continue
        try:
            name = (pid / "comm").read_text(errors="replace").strip().lower()
            if not name.startswith(prefixes) or pid.stat().st_uid != os.getuid():
                continue
            args = (pid / "cmdline").read_bytes().split(b"\0")
            engines += 1
            if b"--headless" not in args and b"--legato-worker" not in args:
                playing = True
        except (FileNotFoundError, ProcessLookupError):
            # Only a vanished process can safely be ignored.
            if pid.exists():
                raise
    return playing, engines


def prepare(root, slots, displays):
    root.mkdir(mode=0o700, parents=True, exist_ok=True)
    names = ["play", "priority", "measure", "suite", "blender", "server"]
    names.extend(f"engine-{i}" for i in range(slots))
    names.extend(f"display-{i}" for i in range(displays))
    for name in names:
        (root / (name + ".lock")).touch(mode=0o600)


def lock(root, stack, name, shared=False, wait=False):
    file = stack.enter_context((root / (name + ".lock")).open("rb"))
    mode = fcntl.LOCK_SH if shared else fcntl.LOCK_EX
    try:
        fcntl.flock(file, mode if wait else mode | fcntl.LOCK_NB)
    except BlockingIOError:
        raise BlockingIOError(name + " busy") from None
    return file


def slot(root, stack, name, count):
    for i in range(count):
        try:
            lock(root, stack, f"{name}-{i}")
            return
        except BlockingIOError:
            continue
    raise BlockingIOError("no free " + name + " slot")


def status(root):
    with socket.socket(socket.AF_UNIX) as client:
        client.settimeout(3)
        client.connect(str(root / "status.sock"))
        with client.makefile("rb") as stream:
            info = json.loads(stream.readline(4096))
    if type(info.get("playing")) is not bool:
        raise OSError("play state unknown")
    return info


def admit(root, stack, read, args):
    lock(root, stack, "play", shared=not args.play)
    if args.play:
        return
    # Close admission while an exclusive measurement drains existing jobs.
    with contextlib.ExitStack() as priority:
        lock(root, priority, "priority", shared=not args.measure)
        lock(root, stack, "measure", shared=not args.measure, wait=args.wait)
    if args.suite:
        lock(root, stack, "suite", shared=args.suite == "shared")
    if args.blender:
        lock(root, stack, "blender")
    info = read()
    if info["playing"] is not False:
        raise BlockingIOError("playing or unknown")
    if info["load"] >= info["max_load"] or info["free_mib"] < info["reserve_mib"]:
        raise BlockingIOError("load or memory limit")
    if args.engine or args.display:
        if info["engines"] >= info["slots"]:
            raise BlockingIOError("engine limit")
        slot(root, stack, "engine", info["slots"])
    if args.display:
        slot(root, stack, "display", info["displays"])


def parse(argv):
    parser = argparse.ArgumentParser()
    parser.add_argument("--dir", type=Path, default=Path("/run/legato-workload/gate"))
    sub = parser.add_subparsers(dest="action", required=True)
    sub.add_parser("status")
    run = sub.add_parser("run")
    for flag in ("play", "engine", "display", "measure", "wait", "blender"):
        run.add_argument("--" + flag, action="store_true")
    run.add_argument("--suite", choices=["shared", "exclusive"])
    run.add_argument("command", nargs=argparse.REMAINDER)
    serve = sub.add_parser("serve")
    serve.add_argument("--engine-prefix", action="append", required=True)
    for name in ("slots", "displays", "max-load", "reserve-mib"):
        serve.add_argument("--" + name, type=int, required=True)
    args = parser.parse_args(argv)
    if args.action == "run":
        if args.wait and not args.measure:
            parser.error("--wait requires --measure")
        if args.command[:1] != ["--"] or len(args.command) < 2:
            parser.error("expected -- command")
    return args


def sample(args, proc):
    prefixes = tuple(prefix.lower() for prefix in args.engine_prefix)
    playing, engines = scan(proc, prefixes)
    try:
        with contextlib.ExitStack() as stack:
            lock(args.dir, stack, "play", shared=True)
    except BlockingIOError:
        playing = True
    load = float((proc / "loadavg").read_text().split()[0])
    memory = (proc / "meminfo").read_text().splitlines()
    available = next(line for line in memory if line.startswith("MemAvailable:"))
    return dict(playing=playing, engines=engines, slots=args.slots,
                displays=args.displays, load=load, max_load=args.max_load,
                free_mib=int(available.split()[1]) // 1024, reserve_mib=args.reserve_mib)


def serve(args, proc=Path("/proc")):
    if not (1 <= args.displays <= args.slots <= 64 and args.max_load > 0 and
            args.reserve_mib > 0 and all(args.engine_prefix)):
        raise ValueError("invalid workload limits or engine prefix")
    prepare(args.dir, args.slots, args.displays)
    path = args.dir / "status.sock"
    with contextlib.ExitStack() as stack, socket.socket(socket.AF_UNIX) as server:
        lock(args.dir, stack, "server")
        path.unlink(missing_ok=True)
        server.bind(str(path))
        server.listen(8)
        while True:
            client, _ = server.accept()
            with client:
                # No request protocol. The only possible response is a
                # fresh aggregate. Never return process names or arguments.
                try:
                    info = sample(args, proc)
                except (OSError, ValueError, IndexError, StopIteration):
                    info = {"playing": None}
                try:
                    client.settimeout(1)
                    client.sendall(json.dumps(info).encode() + b"\n")
                except OSError:
                    pass


def main(args):
    if args.action == "serve":
        serve(args)
    elif args.action == "status":
        print(json.dumps(status(args.dir)))
    else:
        with contextlib.ExitStack() as stack:
            admit(args.dir, stack, lambda: status(args.dir), args)
            return subprocess.call(args.command[1:])


if __name__ == "__main__":
    try:
        sys.exit(main(parse(sys.argv[1:])))
    except (OSError, ValueError, KeyError) as error:
        sys.exit(f"workload unavailable: {error}")
