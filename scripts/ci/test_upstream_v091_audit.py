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


class IncrementalReviewPins(unittest.TestCase):
    def test_mixed_pins_retain_history_and_reject_unmerged_sources(self):
        with tempfile.TemporaryDirectory(prefix="knowhub-audit-pins-") as directory:
            root = Path(directory)
            subprocess.run(["git", "init", "--quiet", str(root)], check=True)
            env = dict(os.environ, GIT_AUTHOR_NAME="Audit fixture", GIT_AUTHOR_EMAIL="audit@example.invalid",
                       GIT_COMMITTER_NAME="Audit fixture", GIT_COMMITTER_EMAIL="audit@example.invalid")

            def git(*args, data=None):
                return subprocess.check_output(["git", *args], cwd=root, input=data, env=env).strip().decode()

            def commit(content, parent=None):
                blob = git("hash-object", "-w", "--stdin", data=content)
                tree = git("mktree", data=("100644 blob " + blob + "\tmodule.go\n").encode())
                parents = ["-p", parent] if parent else []
                return git("commit-tree", tree, *parents, data=b"fixture\n"), blob

            old, old_blob = commit(b"historical source\n")
            newer, new_blob = commit(b"later reviewed source\n", old)
            unrelated, _ = commit(b"unmerged source\n", old)
            git("update-ref", "HEAD", newer)
            reviews = {
                "old-review": {"reviewed_local_sha": old, "local_blobs": {"module.go": old_blob}},
                "new-review": {"reviewed_local_sha": newer, "local_blobs": {"module.go": new_blob}},
            }
            inventory = {"baseline": old, "review_source_pins": {"new-review": newer}}
            with patch.object(audit, "ROOT", root):
                trees = audit.local_review_trees(inventory, reviews)
                self.assertEqual(old_blob, trees["old-review"]["module.go"])
                self.assertEqual(new_blob, trees["new-review"]["module.go"])
                # The historical row would be stale if it were silently repinned.
                self.assertNotEqual(old_blob, trees["new-review"]["module.go"])
                with self.assertRaises(AssertionError):
                    audit.local_review_trees({"baseline": old, "review_source_pins": {"pending": newer}}, reviews)
                with self.assertRaises(AssertionError):
                    audit.local_review_trees({"baseline": old, "review_source_pins": {"new-review": old}}, reviews)
                reviews["new-review"]["reviewed_local_sha"] = unrelated
                with self.assertRaises(subprocess.CalledProcessError):
                    audit.local_review_trees({"baseline": old, "review_source_pins": {"new-review": unrelated}}, reviews)


if __name__ == "__main__":
    unittest.main()
