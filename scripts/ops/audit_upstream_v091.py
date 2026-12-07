"""Reproducible, read-only upstream inventory; semantic review stays explicit."""
import argparse
import collections
import hashlib
import json
import re
import subprocess
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
OUT = ROOT / "docs/development/upstream-v091-integration"
TAGS = ["v0.8.0", "v0.8.2", "v0.8.3", "v0.9.0", "v0.9.1"]


def git(*args):
    return subprocess.check_output(["git", *args], cwd=ROOT).decode("utf-8")


def patch_ids(revision):
    log = subprocess.Popen(
        ["git", "log", "--no-ext-diff", "--no-textconv", "--no-merges", "--pretty=medium", "-p", revision],
        cwd=ROOT, stdout=subprocess.PIPE,
    )
    result = subprocess.run(["git", "patch-id", "--stable"], cwd=ROOT,
                            stdin=log.stdout, stdout=subprocess.PIPE, check=True)
    log.stdout.close()
    if log.wait():
        raise RuntimeError("git log failed")
    return {commit: patch for patch, commit in
            (line.split() for line in result.stdout.decode().splitlines())}


def domain(paths):
    joined = " ".join(paths).lower()
    for name, tokens in [
        ("evaluation", ("evaluation", "/metric/")),
        ("wiki", ("wiki",)),
        ("retrieval", ("retriev", "rerank", "search", "embedding")),
        ("parsing", ("docreader", "docparser", "chunker", "sourceloc")),
        ("datasource", ("datasource", "feishu", "confluence")),
        ("models", ("model", "auto_tag")),
        ("assistant-runtime", ("sandbox", "browser", "credential", "agent")),
        ("schema", ("migrations/",)),
        ("frontend", ("frontend/",)),
    ]:
        if any(token in joined for token in tokens):
            return name
    return "other"


def tree(ref):
    result = {}
    for line in git("ls-tree", "-r", ref).splitlines():
        metadata, path = line.split("\t", 1)
        result[path] = metadata.split()[2]
    return result


def apply_semantic_reviews(rows, local_tree):
    """Keep human source reviews separate from regenerated patch-id evidence."""
    path = OUT / "semantic-reviews.json"
    if not path.exists():
        return
    reviews = json.loads(path.read_text(encoding="utf-8"))
    indexed = {row["commit"]: row for row in rows}
    for row in rows:
        if "semantic_evidence" in row:
            row.pop("semantic_evidence")
            row.pop("changed_review_paths", None)
            row["semantic_review"] = "PENDING"
            row["decision"] = "ALREADY_PRESENT" if row["presence_evidence"] != "UNRESOLVED" else "ADAPT"
            row["validation"] = "NOT_RUN"
            row["dependency_review"] = "PENDING: inspect same-path successor chain and caller contracts"
            row["risk"] = "pending semantic/security/migration review"
    allowed = {"ALREADY_PRESENT", "BETTER_LOCAL", "PARTIAL", "MERGE", "ADAPT", "DEFER", "REJECT", "NOT_APPLICABLE"}
    for commit, review in reviews["commits"].items():
        if commit not in indexed or review["decision"] not in allowed:
            raise ValueError("invalid semantic review commit or decision: " + commit)
        row = indexed[commit]
        changed = [name for name, blob in review["local_blobs"].items() if local_tree.get(name) != blob]
        row["semantic_review"] = "STALE" if changed else "REVIEWED"
        row["semantic_evidence"] = review
        row["changed_review_paths"] = changed
        row["decision"] = review["decision"]
        discovered_prs = review.get("upstream_prs", [])
        if any(not isinstance(pr, int) or isinstance(pr, bool) or pr <= 0 for pr in discovered_prs):
            raise ValueError("invalid reviewed upstream PR: " + commit)
        row["prs"] = sorted(set(row["prs"]) | {str(pr) for pr in discovered_prs}, key=int)
        if review.get("domain"):
            row["domain"] = review["domain"]
        for field in ("dependency_review", "risk", "validation"):
            row[field] = review[field]


def refresh_semantic_only(baseline_ref="origin/main"):
    """Refresh reviewed decisions without recomputing immutable patch histories."""
    path = OUT / "commit-inventory.json"
    inventory = json.loads(path.read_text(encoding="utf-8"))
    baseline = git("rev-parse", "--verify", baseline_ref + "^{commit}").strip()
    if inventory["baseline"] != baseline or any(
        inventory["tags"][tag] != git("rev-parse", tag + "^{commit}").strip() for tag in TAGS
    ):
        raise ValueError("baseline or upstream tags changed; run the complete inventory first")
    apply_semantic_reviews(inventory["commits"], tree(baseline))
    inventory["semantic_counts"] = dict(collections.Counter(r["semantic_review"] for r in inventory["commits"]))
    path.write_text(json.dumps(inventory, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")
    write_matrix(inventory)
    print(json.dumps({"baseline": baseline, "semantic_counts": inventory["semantic_counts"]}))


def main(baseline_ref="origin/main"):
    OUT.mkdir(parents=True, exist_ok=True)
    baseline = git("rev-parse", "--verify", baseline_ref + "^{commit}").strip()
    ancestor = git("merge-base", baseline, TAGS[-1]).strip()
    ancestors = set(git("rev-list", baseline).splitlines())
    upstream_ids = patch_ids(f"{TAGS[0]}..{TAGS[-1]}")
    local_ids = patch_ids(f"{ancestor}..{baseline}")
    equivalents = collections.defaultdict(list)
    for commit, patch in local_ids.items():
        equivalents[patch].append(commit)
    local_tree, final_tree = tree(baseline), tree(TAGS[-1])
    rows, interval_counts, changes = [], {}, []
    for start, end in zip(TAGS, TAGS[1:]):
        interval = f"{start}..{end}"
        # Full patches, including test, migration and configuration changes,
        # are consumed here. Hashes make the exact inspected input traceable.
        patch = subprocess.check_output(
            ["git", "diff", "--no-ext-diff", "--no-textconv", "--binary", start, end], cwd=ROOT)
        changes.append({"interval": interval, "diff_sha256": hashlib.sha256(patch).hexdigest(),
                        "diff_bytes": len(patch), "stat": git("diff", "--stat", start, end),
                        "name_status": git("diff", "--name-status", start, end)})
        records = git("log", "--reverse", "--no-merges", "--format=%x1e%H%x1f%s",
                      "--name-only", interval).split("\x1e")
        count = 0
        for record in records:
            if not record.strip():
                continue
            header, _, names = record.strip().partition("\n")
            commit, subject = header.split("\x1f", 1)
            paths = [path for path in names.splitlines() if path]
            patch_id = upstream_ids.get(commit)
            equivalent = equivalents.get(patch_id, []) if patch_id else []
            evidence = "ANCESTRY" if commit in ancestors else "PATCH_ID" if equivalent else "UNRESOLVED"
            row = {"commit": commit, "subject": subject, "interval": interval,
                   "prs": re.findall(r"#(\d+)", subject), "domain": domain(paths),
                   "patch_id": patch_id, "equivalent_local_commits": equivalent,
                   "presence_evidence": evidence,
                   "decision": "ALREADY_PRESENT" if evidence != "UNRESOLVED" else "ADAPT",
                   "semantic_review": "PENDING", "paths": paths,
                   "local_paths": [p for p in paths if p in local_tree],
                   "identical_final_blobs": [p for p in paths if p in local_tree and
                                              local_tree[p] == final_tree.get(p)],
                   "tests": [p for p in paths if "test" in p.lower()],
                   "migrations": [p for p in paths if p.startswith("migrations/")],
                   "configuration": [p for p in paths if p.endswith((".yaml", ".yml", ".toml"))
                                     or "config" in p.lower() or "env" in p.lower()],
                   "dependency_review": "PENDING: inspect same-path successor chain and caller contracts",
                   "risk": "pending semantic/security/migration review",
                   "validation": "NOT_RUN"}
            rows.append(row)
            count += 1
        interval_counts[interval] = count
    by_path = collections.defaultdict(list)
    for row in rows:
        for path in row["paths"]:
            by_path[path].append(row["commit"])
    for row in rows:
        row["same_path_chain"] = [p for p in row["paths"] if len(by_path[p]) > 1]
    apply_semantic_reviews(rows, local_tree)
    inventory = {"baseline": baseline, "merge_base": ancestor,
                 "tags": {tag: git("rev-parse", tag + "^{commit}").strip() for tag in TAGS},
                 "interval_counts": interval_counts,
                 "counts": dict(collections.Counter(r["presence_evidence"] for r in rows)),
                 "semantic_counts": dict(collections.Counter(r["semantic_review"] for r in rows)),
                 "notice": "Exhaustive commit inventory is not completed semantic feature review.",
                 "path_fix_chains": {p: chain for p, chain in by_path.items() if len(chain) > 1},
                 "commits": rows}
    (OUT / "commit-inventory.json").write_text(json.dumps(inventory, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")
    (OUT / "interval-source-diffs.json").write_text(json.dumps(changes, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")
    write_matrix(inventory)
    print(json.dumps({k: v for k, v in inventory.items() if k not in ("commits", "path_fix_chains")}, ensure_ascii=False))


def write_matrix(inventory):
    baseline, ancestor = inventory["baseline"], inventory["merge_base"]
    rows = inventory["commits"]
    lines = ["# 上游完整提交覆盖清单", "", f"远端基线：`{baseline}`；共同祖先：`{ancestor}`。", "",
             "此文件由 `scripts/ops/audit_upstream_v091.py` 生成。覆盖所有非 merge 提交；merge 的最终树变化包含在区间源码差异中。",
             "`ALREADY_PRESENT/PENDING` 仅表示祖先或稳定 patch-id；REVIEWED 项另有最终源码、调用链及测试证据。",
             "`ADAPT/PENDING` 是待语义核查项，不能算作缺失结论或已批准移植。专项人工结论见 02。",
             "完整路径、测试、配置、迁移、最终 blob 相同项和同路径修复链见 commit-inventory.json。", "",
             "| 区间 | 提交/PR | 主题 | 专项 | 决策/证据 | 当前路径（前两项） | 语义核查/验证 |",
             "|---|---|---|---|---|---|---|"]
    for row in rows:
        url = "https://github.com/Tencent/WeKnora/commit/" + row["commit"]
        prs = " ".join(f"[#{p}](https://github.com/Tencent/WeKnora/pull/{p})" for p in row["prs"])
        paths = "<br>".join("`" + p + "`" for p in row["local_paths"][:2]) or "无同路径文件"
        lines.append(f"| {row['interval']} | [{row['commit'][:9]}]({url}) {prs} | "
                     f"{row['subject'].replace('|', '&#124;')} | {row['domain']} | "
                     f"{row['decision']}/{row['presence_evidence']} | {paths} | "
                     f"{row['semantic_review']}/{row['validation']} |")
    (OUT / "01-upstream-feature-matrix.md").write_text("\n".join(lines) + "\n", encoding="utf-8")


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("--semantic-only", action="store_true")
    parser.add_argument("--baseline-ref", default="origin/main",
                        help="Explicit frozen commit/ref; defaults to freshly fetched origin/main")
    args = parser.parse_args()
    if args.semantic_only:
        refresh_semantic_only(args.baseline_ref)
    else:
        main(args.baseline_ref)
