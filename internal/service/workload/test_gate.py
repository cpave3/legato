import contextlib
import tempfile
import threading
import time
import unittest
from pathlib import Path

import gate


class GateTest(unittest.TestCase):
    def test_locks_and_admission(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            info = dict(playing=False, engines=0, slots=2, displays=1,
                        load=0, max_load=4, free_mib=8000, reserve_mib=2000)
            gate.prepare(root, 2, 1)

            @contextlib.contextmanager
            def job(*args):
                with contextlib.ExitStack() as stack:
                    gate.admit(root, stack, lambda: info, gate.parse(["run", *args, "--", "true"]))
                    yield

            with job("--engine", "--suite", "shared"):
                with job("--display"):
                    for other in (["--engine"], ["--display"], ["--measure"],
                                  ["--suite", "exclusive"], ["--play"]):
                        with self.assertRaises(BlockingIOError), job(*other):
                            pass
                with job("--suite", "shared"):
                    pass
            with job("--blender"):
                with self.assertRaises(BlockingIOError), job("--blender"):
                    pass
            with job("--measure"):
                with self.assertRaises(BlockingIOError), job("--engine"):
                    pass
            for key, value in (("playing", True), ("engines", 2), ("load", 5), ("free_mib", 100)):
                before = info[key]
                info[key] = value
                with self.assertRaises(BlockingIOError), job("--engine"):
                    pass
                info[key] = before
            with self.assertRaises(OSError):
                gate.status(root)

    def test_measurement_has_priority_and_rechecks_play_after_wait(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            gate.prepare(root, 1, 1)
            result = []

            def measure():
                args = gate.parse(["run", "--measure", "--wait", "--", "true"])
                with contextlib.ExitStack() as stack:
                    try:
                        gate.admit(root, stack, lambda: {"playing": True}, args)
                    except BlockingIOError as error:
                        result.append(str(error))

            with contextlib.ExitStack() as active:
                gate.lock(root, active, "measure", shared=True)
                thread = threading.Thread(target=measure)
                thread.start()
                for _ in range(100):
                    try:
                        with contextlib.ExitStack() as reader:
                            gate.lock(root, reader, "priority", shared=True)
                    except BlockingIOError:
                        break
                    time.sleep(0.01)
                else:
                    self.fail("new readers could still start")
            thread.join(2)
            self.assertEqual(result, ["playing or unknown"])

    def test_play_is_unknown_on_read_failure_and_counts_include_workers(self):
        with tempfile.TemporaryDirectory() as tmp:
            proc = Path(tmp)
            for pid in ("100", "101"):
                (proc / pid).mkdir()
                (proc / pid / "comm").write_text("Godot\n")
            (proc / "100/cmdline").write_bytes(b"godot\0--headless\0")
            (proc / "101/cmdline").write_bytes(b"godot\0--path\0/private/player\0")
            self.assertEqual(gate.scan(proc, ("godot",)), (True, 2))
            (proc / "101/cmdline").write_bytes(b"godot\0--\0--legato-worker\0")
            self.assertEqual(gate.scan(proc, ("godot",)), (False, 2))
            (proc / "101/cmdline").unlink()
            with self.assertRaises(OSError):
                gate.scan(proc, ("godot",))
            with self.assertRaises(OSError):
                gate.scan(proc / "missing", ("godot",))


if __name__ == "__main__":
    unittest.main()
