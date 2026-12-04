"""Validate recorded source evidence without changing the frozen audit baseline."""
import collections
import json
from pathlib import Path
import re
import subprocess

ROOT = Path(__file__).resolve().parents[2]
DOCS = ROOT / "docs/development/upstream-v091-integration"
ALLOWED = {"ALREADY_PRESENT", "BETTER_LOCAL", "PARTIAL", "MERGE", "ADAPT", "DEFER", "REJECT"}


def git(*args):
    return subprocess.check_output(["git", *args], cwd=ROOT, text=True, encoding="utf8").strip()


def main():
    inventory = json.loads((DOCS / "commit-inventory.json").read_text(encoding="utf8"))
    reviews = json.loads((DOCS / "semantic-reviews.json").read_text(encoding="utf8"))["commits"]
    baseline = inventory["baseline"]
    assert re.fullmatch(r"[0-9a-f]{40}", baseline)
    tree = {}
    for line in git("ls-tree", "-r", baseline).splitlines():
        metadata, path = line.split("\t", 1)
        tree[path] = metadata.split()[2]
    upstream_tree = {}
    for line in git("ls-tree", "-r", inventory["tags"]["v0.9.1"]).splitlines():
        metadata, path = line.split("\t", 1)
        upstream_tree[path] = metadata.split()[2]
    rows = {r["commit"]: r for r in inventory["commits"]}
    assert len(rows) == len(inventory["commits"]) == 1242
    actual_counts = collections.Counter(r["semantic_review"] for r in rows.values())
    assert dict(actual_counts) == inventory["semantic_counts"]
    for sha, review in reviews.items():
        assert re.fullmatch(r"[0-9a-f]{40}", sha) and sha in rows
        assert review["decision"] in ALLOWED
        row = rows[sha]
        assert row["semantic_evidence"] == review and row["decision"] == review["decision"]
        assert review["upstream_final_sha"] == inventory["tags"]["v0.9.1"]
        for path, blob in review.get("upstream_final_blobs", {}).items():
            assert upstream_tree.get(path) == blob, (sha, path, "upstream final blob differs")
        changed = [p for p, blob in review["local_blobs"].items() if tree.get(p) != blob]
        assert row["changed_review_paths"] == changed
        assert row["semantic_review"] == ("STALE" if changed else "REVIEWED")
        assert (DOCS / review["evidence_document"]).is_file()
        assert all(review[k] for k in ("difference", "dependency_review", "risk", "validation"))
        evidence = review.get("source_evidence", [])
        if evidence:
            paths = set(git("diff-tree", "--no-commit-id", "--name-only", "-r", sha).splitlines())
            covered = {p for item in evidence for p in item["covered_changed_paths"]}
            assert paths <= covered, (sha, sorted(paths - covered))
            for item in evidence:
                assert isinstance(item["functions"], list)
                assert all(isinstance(name, str) and name for name in item["functions"])
                # Documentation, declarations, templates, configuration and
                # anonymous tests need explicit evidence, not invented symbols.
                assert item["functions"] or item.get("non_function_evidence")
                assert item["upstream_final_behavior"] and item["local_behavior"]
            assert "???" not in json.dumps(review, ensure_ascii=False), sha
    assert len(reviews) == actual_counts["REVIEWED"] + actual_counts["STALE"]
    remaining = sum(r["presence_evidence"] == "UNRESOLVED" and r["semantic_review"] == "PENDING"
                    for r in rows.values())
    print(json.dumps({"baseline": baseline, "semantic_counts": actual_counts,
                      "original_unresolved_remaining": remaining, "validation": "PASS"}))


if __name__ == "__main__":
    main()
