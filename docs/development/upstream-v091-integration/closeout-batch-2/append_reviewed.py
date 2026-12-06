"""Append only delivered semantic reviews; preserve historical audit evidence."""
import collections
import copy
import hashlib
import importlib.util
import json
from pathlib import Path
import subprocess

ROOT = Path(__file__).resolve().parents[4]
OUT = ROOT / "docs/development/upstream-v091-integration"
BATCH = Path(__file__).resolve().parent
PIN = "bb8431d9c906371b325e2e71038877036375663b"


def read(path):
    return json.loads(path.read_text(encoding="utf-8"))


def write(path, value):
    path.write_text(json.dumps(value, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")


def main():
    ledger = read(OUT / "semantic-reviews.json")
    inventory = read(OUT / "commit-inventory.json")
    additions = read(BATCH / "semantic-review-fragment.json")["commits"]
    completed = set(read(BATCH / "completed-commits.json"))
    assert len(additions) == len(completed) == 41 and set(additions) == completed
    original = copy.deepcopy(ledger["commits"])
    assert len(original) == 972 and not completed.intersection(original)
    rows = {r["commit"]: r for r in inventory["commits"]}
    assert len(rows) == 1242 and all(rows[c]["semantic_review"] == "PENDING" for c in additions)
    tree = {}
    for line in subprocess.check_output(["git", "ls-tree", "-r", PIN], cwd=ROOT).decode().splitlines():
        meta, path = line.split("\t", 1)
        tree[path] = meta.split()[2]
    for commit, review in additions.items():
        assert review["reviewed_local_sha"] == PIN
        assert all(tree.get(path) == blob for path, blob in review["local_blobs"].items())
        assert (OUT / review["evidence_document"]).is_file()
        for path in review["validation_evidence"]:
            assert (OUT / path).is_file()
        row = rows[commit]
        row.update(semantic_review="REVIEWED", semantic_evidence=review, changed_review_paths=[])
        for key in ("decision", "dependency_review", "risk", "validation"):
            row[key] = review[key]
    for item in read(BATCH / "coverage.json")["records"]:
        assert hashlib.sha256((BATCH / item["diff"]).read_bytes()).hexdigest() == item["diff_sha256"]
    ledger["commits"].update(additions)
    assert all(ledger["commits"][c] == value for c, value in original.items())
    inventory["semantic_counts"] = dict(collections.Counter(r["semantic_review"] for r in rows.values()))
    inventory["review_source_pins"] = {commit: PIN for commit in additions}
    inventory["closeout_incremental_reviews"] = {
        "source_sha": PIN,
        "new_reviewed": 41,
        "historical_reviews_preserved": 972,
        "historical_reviews_revalidated": False,
        "notice": "Historical inventory baseline and original review pins are retained; this is not a fresh whole-source audit.",
    }
    assert inventory["semantic_counts"] == {"PENDING": 229, "REVIEWED": 1013}
    write(OUT / "semantic-reviews.json", ledger)
    write(OUT / "commit-inventory.json", inventory)
    spec = importlib.util.spec_from_file_location("inventory_writer", ROOT / "scripts/ops/audit_upstream_v091.py")
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    module.write_matrix(inventory)
    matrix = OUT / "01-upstream-feature-matrix.md"
    text = matrix.read_text(encoding="utf-8")
    note = (
        "增量收尾：本批41项在 `" + PIN + "` 完成源码语义审核，累计1013/1242、剩余229。"
        "原972项与各自历史审核版本保持不变，未声称已在新版本全部重新验证。"
        "完整批次第二批仍有49项未完成；其余工作区的未交付片段不计数。\n\n"
    )
    matrix.write_text(text.replace("\n\n", "\n\n" + note, 1), encoding="utf-8")
    receipt = {
        "result": "PASS",
        "checks": ["41 exact delivered commits", "no overlap with 972", "frozen local bindings", "evidence paths", "90 raw diff checksums", "972 records unchanged"],
        "reviewed": 1013,
        "pending": 229,
        "scope": "Source evidence integration only; not runtime acceptance, production release, or old-chain revalidation.",
    }
    write(BATCH / "coordinator-integration.json", receipt)
    print(json.dumps(receipt))


if __name__ == "__main__":
    main()
