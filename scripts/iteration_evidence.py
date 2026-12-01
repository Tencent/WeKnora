#!/usr/bin/env python3
"""Freeze a path-scoped iteration evidence package from local Git commits."""

import argparse
import hashlib
import json
import subprocess
from pathlib import Path, PurePosixPath

ROLES = ("frontend", "backend", "config")
# Table key registry: a declared key is used for record-level comparison only
# after it is proven unique in both snapshots; otherwise the table falls back to
# whole-file observation and is marked UNVERIFIED. Never guess a key.
TABLE_KEYS = {
    "DictShenBingUpgrade": ("id",),
    "DictXuemaiShengXing": ("id", "level"),
}
PREVIEW_LIMIT = 10


def record_diff(rows_before, rows_after, path):
    """Compare two JSON table snapshots by the registry key, or explain why not."""
    table = PurePosixPath(path).stem
    key = TABLE_KEYS.get(table)
    out = {"file": path, "old_rows": len(rows_before), "new_rows": len(rows_after)}
    if key is None:
        return {**out, "record_comparison": "UNVERIFIED: table has no registered key; only row counts observed"}
    keyed = lambda rows: {tuple(r.get(k) for k in key): r for r in rows}
    before, after = keyed(rows_before), keyed(rows_after)
    if len(before) != len(rows_before) or len(after) != len(rows_after):
        return {**out, "record_comparison": f"UNVERIFIED: registered key {key} is not unique in both snapshots"}
    added = sorted(set(after) - set(before), key=repr)
    removed = sorted(set(before) - set(after), key=repr)
    modified = sorted((k for k in set(before) & set(after) if before[k] != after[k]), key=repr)
    label = lambda k: "/".join(str(x) for x in k)
    return {**out, "key": list(key), "added": len(added), "removed": len(removed), "modified": len(modified),
            "ids_preview": {"added": [label(k) for k in added[:PREVIEW_LIMIT]], "removed": [label(k) for k in removed[:PREVIEW_LIMIT]],
                            "modified": [label(k) for k in modified[:PREVIEW_LIMIT]]},
            "preview_limit": PREVIEW_LIMIT,
            "changes_preview": [{"key": label(k), "fields": sorted(f for f in set(before[k]) | set(after[k]) if before[k].get(f) != after[k].get(f))}
                                for k in modified[:PREVIEW_LIMIT]]}


def git(repo, *args):
    result = subprocess.run(
        ["git", "--literal-pathspecs", "-C", repo, *args], capture_output=True, check=True
    )
    return result.stdout


def commit(repo, ref):
    return git(repo, "rev-parse", "--verify", "--end-of-options", f"{ref}^{{commit}}").decode().strip()


def literal_path(path):
    parsed = PurePosixPath(path)
    if not parsed.parts or parsed.is_absolute() or ".." in parsed.parts or parsed.as_posix() != path:
        raise ValueError(f"expected a literal repository-relative path: {path!r}")
    return path


def collect(spec, root, out):
    if set(spec["sources"]) != set(ROLES):
        raise ValueError("sources must contain frontend, backend and config")
    manifest = {
        "project": spec["project"], "iteration_id": spec["iteration_id"],
        "capability": spec.get("capability", "shenbing"),
        "scope": "explicit_paths", "status": "draft", "sources": {}, "prd_sources": [],
    }
    evidence = {"sources": {}, "prd_sources": [], "alignment_checks": []}
    repos = {}
    artifacts = {}

    def save(name, data):
        artifacts[name] = data
        return {"artifact": name, "sha256": hashlib.sha256(data).hexdigest()}

    def snapshot(repo, rev, path, name):
        if rev is None:
            return None
        entry = git(repo, "ls-tree", "-z", rev, "--", path)
        if not entry:
            return None
        mode, kind, oid = entry.split(b"\t", 1)[0].split()
        if kind != b"blob" or mode not in (b"100644", b"100755"):
            raise ValueError(f"expected a regular Git file: {path}")
        return save(name, git(repo, "cat-file", "blob", oid.decode()))

    def file_evidence(repo, path, base, head, name):
        path = literal_path(path)
        before = snapshot(repo, base, path, f"{name}/base.blob")
        after = snapshot(repo, head, path, f"{name}/head.blob")
        if before is None and after is None:
            raise ValueError(f"path absent from selected commits: {path}")
        patch = None
        if base is not None:
            patch = save(f"{name}/diff.patch", git(
                repo, "diff", "--no-ext-diff", "--no-textconv", "--no-renames", "--binary", base, head, "--", path
            ))
        return {
            "path": path, "base_state": "unknown" if base is None else "present" if before else "absent",
            "base": before, "head": after, "diff": patch,
        }

    for role in ROLES:
        source = spec["sources"][role]
        repo = (root / literal_path(source["repo"])).resolve()
        if not repo.is_relative_to(root) or Path(git(repo, "rev-parse", "--show-toplevel").decode().strip()).resolve() != repo:
            raise ValueError(f"expected a Git repository inside --repos-root: {repo}")
        repos[role] = repo
        head = commit(repo, source["head"])
        base = commit(repo, source["base"]) if source["base"] is not None else None
        paths = source["paths"]
        if not isinstance(paths, list) or not paths or len(paths) != len(set(paths)):
            raise ValueError(f"{role}.paths must be a nonempty list of unique paths")
        manifest["sources"][role] = {"repo": source["repo"], "base": base, "head": head}
        evidence["sources"][role] = {
            "comparison": "available" if base else "unavailable",
            "files": [file_evidence(repo, path, base, head, f"evidence/{role}/{i}") for i, path in enumerate(paths)],
        }

    for i, prd in enumerate(spec.get("prd_sources", [])):
        role = prd["source"]
        repo = repos[role]
        head = commit(repo, prd["head"])
        base = commit(repo, prd["base"]) if prd["base"] is not None else None
        manifest["prd_sources"].append({"source": role, "path": prd["path"], "base": base, "head": head})
        evidence["prd_sources"].append({
            "source": role, **file_evidence(repo, prd["path"], base, head, f"evidence/prd/{i}")
        })

    def digest(role, path):
        for file in evidence["sources"][role]["files"]:
            if file["path"] == path:
                return file["head"]["sha256"] if file["head"] else None
        raise ValueError(f"copy comparison references an unselected path: {role}:{path}")

    for pair in spec.get("consumer_copies", []):
        authority = digest("config", pair["config_path"])
        copy = digest(pair["source"], pair["path"])
        status = "unavailable" if authority is None or copy is None else (
            "same_bytes" if authority == copy else "different_bytes"
        )
        evidence["alignment_checks"].append({
            **pair, "config_sha256": authority, "copy_sha256": copy, "status": status,
        })

    # Record-level config comparison for every registered table present in both snapshots.
    for file in evidence["sources"]["config"]["files"]:
        if file["base"] and file["head"] and file["path"].endswith(".json"):
            try:
                before = json.loads((artifacts[file["base"]["artifact"]]))
                after = json.loads((artifacts[file["head"]["artifact"]]))
            except json.JSONDecodeError:
                continue
            if isinstance(before, list) and isinstance(after, list):
                file["record_diff"] = record_diff(before, after, file["path"])

    # Validate and collect before touching the output; never replace a prior batch.
    out.mkdir(parents=True, exist_ok=False)
    for name, data in artifacts.items():
        target = out / name
        target.parent.mkdir(parents=True, exist_ok=True)
        target.write_bytes(data)
    for name, payload in (("input-manifest", manifest), ("change-package", evidence)):
        (out / f"{name}.json").write_text(json.dumps(payload, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("spec", type=Path, help="iteration.yaml in JSON syntax (a YAML subset)")
    parser.add_argument("--repos-root", type=Path, required=True)
    parser.add_argument("--out", type=Path, required=True, help="new directory for local drafts and evidence")
    args = parser.parse_args()
    try:
        collect(json.loads(args.spec.read_text(encoding="utf-8")), args.repos_root.resolve(), args.out)
    except subprocess.CalledProcessError as exc:
        parser.exit(1, f"git: {exc.stderr.decode(errors='replace').strip()}\n")
    except (OSError, ValueError, KeyError, TypeError) as exc:
        parser.exit(1, f"iteration evidence: {exc}\n")


if __name__ == "__main__":
    main()
