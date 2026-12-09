import os
import tempfile
import unittest
from unittest import mock

from docreader.parser.doc_parser import DocParser


class DocExecutableProbeTests(unittest.TestCase):
    def _probe(self) -> object:
        parser = DocParser.__new__(DocParser)
        return parser._try_find_executable_path(
            "docreader-probe-not-a-real-tool",
            possible_path=[],
            environment_variable=[],
        )

    def test_missing_path_tool_returns_none_instead_of_raising(self):
        # A Windows host without Git/POSIX tools has no `which` on PATH. The
        # old subprocess probe raised FileNotFoundError before it could report
        # "not found"; the portable probe returns None instead.
        with tempfile.TemporaryDirectory() as empty_bin:
            with mock.patch.dict(os.environ, {"PATH": empty_bin}):
                self.assertIsNone(self._probe())


if __name__ == "__main__":
    unittest.main()
