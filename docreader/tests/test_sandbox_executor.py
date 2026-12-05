import os
import shlex
import signal
import subprocess
import sys
import tempfile
import time
import unittest
from pathlib import Path
from unittest.mock import ANY, Mock, call, patch

from docreader.parser.office_process import SandboxExecutor


def _mock_process(pid=4321):
    process = Mock(pid=pid)
    process.stdout = Mock()
    process.stderr = Mock()
    return process


@unittest.skipUnless(os.name == "posix", "process-group cleanup is POSIX-specific")
class TestSandboxExecutorProcessGroup(unittest.TestCase):
    def test_timeout_kills_whole_process_group(self):
        """A timed-out command must terminate its parent and descendants."""
        with tempfile.TemporaryDirectory() as temp_dir:
            child_pid_file = Path(temp_dir) / "child.pid"
            command = [
                "sh",
                "-c",
                f"sleep 30 & echo $! > {shlex.quote(str(child_pid_file))}; wait",
            ]
            executor = SandboxExecutor(default_timeout=1)

            with self.assertRaises(RuntimeError):
                executor.execute_in_sandbox(command)

            child_pid = int(child_pid_file.read_text().strip())
            deadline = time.monotonic() + 1
            while True:
                try:
                    os.kill(child_pid, 0)
                except ProcessLookupError:
                    break
                if time.monotonic() >= deadline:
                    self.fail("timed-out command left a child process running")
                time.sleep(0.01)

    def test_timeout_returns_when_descendant_leaves_process_group(self):
        """setsid descendants can survive killpg; cleanup must still return."""
        with tempfile.TemporaryDirectory() as temp_dir:
            child_pid_file = Path(temp_dir) / "child.pid"
            command = [
                sys.executable,
                "-c",
                (
                    "import os, time\n"
                    f"pid_file = {str(child_pid_file)!r}\n"
                    "if os.fork() == 0:\n"
                    "    os.setsid()\n"
                    "    with open(pid_file, 'w', encoding='utf-8') as handle:\n"
                    "        handle.write(str(os.getpid()))\n"
                    "    time.sleep(60)\n"
                    "time.sleep(30)\n"
                ),
            ]
            executor = SandboxExecutor(default_timeout=1)
            started = time.monotonic()
            with self.assertRaises(RuntimeError):
                executor.execute_in_sandbox(command)
            self.assertLess(
                time.monotonic() - started,
                4,
                "timeout cleanup hung waiting on an escaped descendant",
            )

            deadline = time.monotonic() + 2
            while not child_pid_file.exists() or not child_pid_file.stat().st_size:
                if time.monotonic() >= deadline:
                    self.fail("escaped child did not write its pid file")
                time.sleep(0.01)
            child_pid = int(child_pid_file.read_text().strip())
            try:
                os.kill(child_pid, 0)
            except ProcessLookupError:
                self.fail("expected setsid descendant to survive process-group kill")
            try:
                os.kill(child_pid, signal.SIGKILL)
            except ProcessLookupError:
                pass


class TestSandboxExecutorMock(unittest.TestCase):
    @unittest.skipUnless(os.name == "posix", "POSIX signals are required")
    def test_posix_timeout_terminates_group_and_reaps_process(self):
        process = _mock_process()
        process.communicate.side_effect = [subprocess.TimeoutExpired(["soffice"], 1)]
        process.wait.side_effect = [
            subprocess.TimeoutExpired(["soffice"], 0.5),
            0,
        ]

        with (
            patch("docreader.parser.office_process.os.name", "posix"),
            patch(
                "docreader.parser.office_process.subprocess.Popen", return_value=process
            ) as popen,
            patch("docreader.parser.office_process.os.killpg") as killpg,
            patch(
                "docreader.parser.office_process.time.monotonic", side_effect=[0, 0.5]
            ),
            patch("docreader.parser.office_process.time.sleep") as sleep,
        ):
            with self.assertRaisesRegex(RuntimeError, "timeout after 1"):
                SandboxExecutor(default_timeout=1)._run(["soffice"], {})

        popen.assert_called_once_with(
            ["soffice"],
            stdout=subprocess.PIPE,
            stderr=subprocess.PIPE,
            env=ANY,
            start_new_session=True,
        )
        killpg.assert_has_calls(
            [
                call(4321, signal.SIGTERM),
                call(4321, signal.SIGKILL),
            ]
        )
        sleep.assert_not_called()
        self.assertEqual(process.communicate.call_args_list, [call(timeout=1)])
        self.assertEqual(
            process.wait.call_args_list,
            [call(timeout=0.5), call(timeout=1.0)],
        )
        process.stdout.close.assert_called_once_with()
        process.stderr.close.assert_called_once_with()

    @unittest.skipUnless(os.name == "posix", "POSIX signals are required")
    def test_posix_timeout_waits_full_grace_period_when_child_exits_early(self):
        process = _mock_process()
        process.communicate.side_effect = [subprocess.TimeoutExpired(["soffice"], 1)]
        process.wait.side_effect = [0, 0]

        with (
            patch("docreader.parser.office_process.os.name", "posix"),
            patch(
                "docreader.parser.office_process.subprocess.Popen", return_value=process
            ),
            patch("docreader.parser.office_process.os.killpg") as killpg,
            patch(
                "docreader.parser.office_process.time.monotonic", side_effect=[10, 10.2]
            ),
            patch("docreader.parser.office_process.time.sleep") as sleep,
        ):
            with self.assertRaisesRegex(RuntimeError, "timeout after 1"):
                SandboxExecutor(default_timeout=1)._run(["soffice"], {})

        self.assertAlmostEqual(sleep.call_args.args[0], 0.3)
        killpg.assert_has_calls(
            [
                call(4321, signal.SIGTERM),
                call(4321, signal.SIGKILL),
            ]
        )
        self.assertEqual(process.communicate.call_args_list, [call(timeout=1)])
        self.assertEqual(
            process.wait.call_args_list,
            [call(timeout=0.5), call(timeout=1.0)],
        )

    @unittest.skipUnless(os.name == "posix", "POSIX signals are required")
    def test_posix_timeout_reaps_when_group_already_exited(self):
        process = _mock_process()
        process.communicate.side_effect = [subprocess.TimeoutExpired(["soffice"], 1)]
        process.wait.side_effect = [
            subprocess.TimeoutExpired(["soffice"], 0.5),
            0,
        ]

        with (
            patch("docreader.parser.office_process.os.name", "posix"),
            patch(
                "docreader.parser.office_process.subprocess.Popen", return_value=process
            ),
            patch(
                "docreader.parser.office_process.os.killpg",
                side_effect=ProcessLookupError,
            ) as killpg,
            patch(
                "docreader.parser.office_process.time.monotonic", side_effect=[0, 0.5]
            ),
            patch("docreader.parser.office_process.time.sleep") as sleep,
        ):
            with self.assertRaisesRegex(RuntimeError, "timeout after 1"):
                SandboxExecutor(default_timeout=1)._run(["soffice"], {})

        self.assertEqual(killpg.call_count, 2)
        sleep.assert_not_called()
        self.assertEqual(process.wait.call_args_list[-1], call(timeout=1.0))

    @unittest.skipUnless(os.name == "posix", "POSIX signals are required")
    def test_posix_timeout_reaps_when_killpg_raises_permission_error(self):
        process = _mock_process()
        process.communicate.side_effect = [subprocess.TimeoutExpired(["soffice"], 1)]
        process.wait.side_effect = [
            subprocess.TimeoutExpired(["soffice"], 0.5),
            0,
        ]

        with (
            patch("docreader.parser.office_process.os.name", "posix"),
            patch(
                "docreader.parser.office_process.subprocess.Popen", return_value=process
            ),
            patch(
                "docreader.parser.office_process.os.killpg",
                side_effect=PermissionError,
            ) as killpg,
            patch(
                "docreader.parser.office_process.time.monotonic", side_effect=[0, 0.5]
            ),
            patch("docreader.parser.office_process.time.sleep") as sleep,
        ):
            with self.assertRaisesRegex(RuntimeError, "timeout after 1"):
                SandboxExecutor(default_timeout=1)._run(["soffice"], {})

        self.assertEqual(killpg.call_count, 2)
        sleep.assert_not_called()
        self.assertEqual(process.wait.call_args_list[-1], call(timeout=1.0))
        process.stdout.close.assert_called_once_with()

    @unittest.skipUnless(os.name == "posix", "POSIX signals are required")
    def test_posix_timeout_returns_when_final_wait_times_out(self):
        process = _mock_process()
        process.communicate.side_effect = [subprocess.TimeoutExpired(["soffice"], 1)]
        process.wait.side_effect = [
            subprocess.TimeoutExpired(["soffice"], 0.5),
            subprocess.TimeoutExpired(["soffice"], 1.0),
            subprocess.TimeoutExpired(["soffice"], 1.0),
        ]

        with (
            patch("docreader.parser.office_process.os.name", "posix"),
            patch(
                "docreader.parser.office_process.subprocess.Popen", return_value=process
            ),
            patch("docreader.parser.office_process.os.killpg"),
            patch(
                "docreader.parser.office_process.time.monotonic", side_effect=[0, 0.5]
            ),
            patch("docreader.parser.office_process.time.sleep"),
        ):
            with self.assertRaisesRegex(RuntimeError, "timeout after 1"):
                SandboxExecutor(default_timeout=1)._run(["soffice"], {})

        self.assertEqual(process.kill.call_count, 1)
        process.stdout.close.assert_called_once_with()
        process.stderr.close.assert_called_once_with()

    def test_non_posix_timeout_kills_direct_child_and_reaps_process(self):
        process = _mock_process()
        process.communicate.side_effect = [subprocess.TimeoutExpired(["soffice"], 1)]
        process.wait.return_value = 0

        with (
            patch("docreader.parser.office_process.os.name", "nt"),
            patch(
                "docreader.parser.office_process.subprocess.Popen", return_value=process
            ) as popen,
            patch("docreader.parser.office_process.os.killpg", create=True) as killpg,
        ):
            with self.assertRaisesRegex(RuntimeError, "timeout after 1"):
                SandboxExecutor(default_timeout=1)._run(["soffice"], {})

        popen.assert_called_once_with(
            ["soffice"],
            stdout=subprocess.PIPE,
            stderr=subprocess.PIPE,
            env=ANY,
            start_new_session=False,
        )
        process.kill.assert_called_once_with()
        killpg.assert_not_called()
        self.assertEqual(process.communicate.call_args_list, [call(timeout=1)])
        self.assertEqual(process.wait.call_args_list, [call(timeout=1.0)])
        process.stdout.close.assert_called_once_with()
        process.stderr.close.assert_called_once_with()


@unittest.skipUnless(sys.platform == "linux", "Linux converter isolation")
class OfflineConversionTest(unittest.TestCase):
    def test_inherited_filter_and_clean_environment(self):
        # Check socket creation itself. No network connection is attempted.
        program = """
import os, socket, subprocess, sys
assert 'GRPC_AUTH_TOKEN' not in os.environ and 'NO_PROXY' not in os.environ
socket.socket(socket.AF_UNIX).close()
for family in (socket.AF_INET, socket.AF_INET6):
    try:
        socket.socket(family)
    except PermissionError:
        continue
    raise AssertionError('Internet socket was allowed')
"""
        with patch.dict(os.environ, GRPC_AUTH_TOKEN="test", NO_PROXY="*"):
            _, stderr, code = SandboxExecutor().execute_in_sandbox(
                [
                    sys.executable,
                    "-c",
                    "import subprocess,sys; subprocess.check_call([sys.executable,'-c',sys.argv[1]])",
                    program,
                ]
            )
        self.assertEqual(code, 0, stderr)


class NativeFormatTest(unittest.TestCase):
    def test_disguised_html_does_not_start_office(self):
        from docreader.parser.doc_parser import DocParser
        from docreader.parser.excel_convert import convert_excel_to_xlsx_bytes
        from docreader.parser.ppt_convert import convert_ppt_to_pptx_bytes

        payload = b"<html><body>plain fixture</body></html>"
        with patch.object(
            SandboxExecutor, "execute_in_sandbox", side_effect=AssertionError
        ):
            self.assertIsNone(convert_excel_to_xlsx_bytes(payload, ".et"))
            self.assertIsNone(convert_ppt_to_pptx_bytes(payload, ".dps"))
            self.assertIsNone(DocParser(file_type="doc").convert_bytes_to_docx(payload))


if __name__ == "__main__":
    unittest.main()
