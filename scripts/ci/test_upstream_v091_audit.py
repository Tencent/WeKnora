"""Exercise real Git object names without depending on host filename rules."""
import os
from pathlib import Path
import subprocess
import tempfile
import unittest
from unittest.mock import patch

import upstream_v091_audit as audit


class LiteralSourcePaths(unittest.TestCase):
    def test_tree_and_diff_preserve_quoted_names(self):
        with tempfile.TemporaryDirectory(prefix="knowhub-audit-paths-") as directory:
            root = Path(directory)
            subprocess.run(["git", "init", "--quiet", str(root)], check=True)

            def git(*args, data=None):
                return subprocess.check_output(["git", *args], cwd=root, input=data)

            git("config", "core.quotePath", "true")
            blob = git("hash-object", "-w", "--stdin", data=b"evidence\n").strip().decode()
            names = ["技术 规格.png", 'quoted"name.txt', "line\nbreak.txt", "tab\tname.txt", " trailing "]
            tree = git("mktree", "-z", data=b"".join(
                ("100644 blob " + blob + "\t" + name + "\0").encode("utf8") for name in names
            )).strip().decode()
            env = dict(os.environ, GIT_AUTHOR_NAME="Audit fixture", GIT_AUTHOR_EMAIL="audit@example.invalid",
                       GIT_COMMITTER_NAME="Audit fixture", GIT_COMMITTER_EMAIL="audit@example.invalid")
            commit = subprocess.check_output(["git", "commit-tree", tree], cwd=root,
                                             input=b"isolated fixture\n", env=env).strip().decode()
            with patch.object(audit, "ROOT", root):
                self.assertEqual({name: blob for name in names}, audit.source_tree(commit))
                self.assertEqual(set(names), audit.changed_paths(commit))


if __name__ == "__main__":
    unittest.main()
