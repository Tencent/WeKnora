import importlib.util
import os
from pathlib import Path
import tempfile
import subprocess
import sys
import unittest
from unittest.mock import patch

spec = importlib.util.spec_from_file_location(
    "guard", Path(__file__).with_name("upstream_v091_resource_guard.py"))
guard = importlib.util.module_from_spec(spec)
spec.loader.exec_module(guard)


def healthy():
    return dict(available_memory=28 * guard.GIB, swap_total=8 * guard.GIB,
                swap_free=8 * guard.GIB, available_disk=17 * guard.GIB,
                cpu_count=16, load1=2, io_full_avg10=0, memory_full_avg10=0,
                docker_available=True, memory_limit=True, swap_limit=True,
                active_task_containers=0)


class ResourceAdmissionTests(unittest.TestCase):
    def test_launchers_fail_before_detached_work(self):
        source = Path(__file__).with_name("upstream_v091_test_host.py")
        spec = importlib.util.spec_from_file_location("launcher", source)
        launcher = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(launcher)
        for action in ("start", "start-engine"):
            with self.subTest(action=action), \
                    patch.object(launcher, "connect"), \
                    patch.object(launcher.subprocess, "check_output", return_value=b"a" * 40 + b"\n"), \
                    patch.object(launcher, "execute", side_effect=RuntimeError("BLOCKED: capacity")) as execute, \
                    patch.object(sys, "argv", [str(source), action, "--sha", "a" * 40]):
                with self.assertRaisesRegex(RuntimeError, "BLOCKED"):
                    launcher.main()
                self.assertEqual(execute.call_count, 1)
                self.assertIn("require_admission", execute.call_args.args[1])

    def test_engine_worker_cannot_bypass_launcher_admission(self):
        source = Path(__file__).with_name("upstream_v091_engine_regression.py")
        result = subprocess.run([sys.executable, str(source)], capture_output=True, text=True, timeout=5)
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("BLOCKED: launch through", result.stderr)

    def test_observed_preincident_pressure_is_refused(self):
        snapshot = healthy()
        snapshot.update(available_memory=3069896 * 1024, swap_total=8388604 * 1024,
                        swap_free=0, load1=29.62, available_disk=17688875008,
                        swap_limit=False)
        reasons = guard.admission_reasons(snapshot, "start-engine")
        self.assertEqual(len(reasons), 4)
        self.assertTrue(any("MemAvailable" in reason for reason in reasons))
        self.assertTrue(any("swap is" in reason for reason in reasons))
        self.assertTrue(any("load exceeds" in reason for reason in reasons))
        self.assertTrue(any("kernel cannot" in reason for reason in reasons))

    def test_healthy_capacity_admits_one_bounded_job(self):
        self.assertEqual(guard.admission_reasons(healthy(), "start"), [])

    def test_unsupported_swap_control_refuses_runtime_but_allows_safe_staging(self):
        snapshot = healthy()
        snapshot["swap_limit"] = False
        self.assertTrue(guard.admission_reasons(snapshot, "start-engine"))
        self.assertEqual(guard.admission_reasons(snapshot, "stage"), [])
        snapshot["swap_total"] = snapshot["swap_free"] = 0
        self.assertEqual(guard.admission_reasons(snapshot, "start-engine"), [])

    def test_actual_peak_must_fit_with_disk_reserve(self):
        self.assertEqual(guard.admission_reasons(healthy(), "artifacts", 9 * guard.GIB), [])
        self.assertTrue(guard.admission_reasons(healthy(), "artifacts", 10 * guard.GIB))

    def test_memory_peak_and_pressure_stop_admission(self):
        self.assertTrue(guard.admission_reasons(healthy(), "start", peak_memory_bytes=25 * guard.GIB))
        for key, value in [("io_full_avg10", 10), ("memory_full_avg10", 1)]:
            with self.subTest(key=key):
                snapshot = healthy()
                snapshot[key] = value
                self.assertTrue(guard.admission_reasons(snapshot, "stage"))

    def test_unknown_daemon_and_orphan_task_containers_are_not_replayed(self):
        for update in [dict(docker_available=False), dict(memory_limit=False),
                       dict(active_task_containers=None), dict(active_task_containers=1)]:
            with self.subTest(update=update):
                snapshot = healthy()
                snapshot.update(update)
                self.assertTrue(guard.admission_reasons(snapshot, "start"))

    def test_bad_request_and_failed_probe_never_admit(self):
        with self.assertRaises(ValueError):
            guard.admission_reasons(healthy(), "ignore-limits")
        with self.assertRaises(ValueError):
            guard.admission_reasons(healthy(), "stage", -1)
        with patch.object(guard, "read_snapshot", side_effect=OSError("probe unavailable")):
            with self.assertRaises(OSError):
                guard.require_admission("start")
        with patch.object(guard, "read_snapshot", return_value=dict(healthy(), swap_limit=False)):
            with self.assertRaisesRegex(RuntimeError, "BLOCKED"):
                guard.require_admission("start-engine")

    @unittest.skipUnless(os.name == "posix", "host lease uses Linux flock")
    def test_execution_lease_is_exclusive_and_released_on_exit(self):
        with tempfile.TemporaryDirectory() as directory:
            first = guard.acquire_execution_lease(directory)
            try:
                with self.assertRaises(BlockingIOError):
                    guard.acquire_execution_lease(directory)
            finally:
                first.close()
            with guard.acquire_execution_lease(directory):
                pass

    @unittest.skipUnless(os.name == "posix", "host lease uses Linux O_NOFOLLOW")
    def test_execution_lease_does_not_follow_a_replaced_symlink(self):
        with tempfile.TemporaryDirectory() as directory:
            target = Path(directory) / "unrelated"
            target.write_text("preserve")
            (Path(directory) / ".resource-execution.lock").symlink_to(target)
            with self.assertRaises(OSError):
                guard.acquire_execution_lease(directory)
            self.assertEqual(target.read_text(), "preserve")


if __name__ == "__main__":
    unittest.main()
