#!/usr/bin/env python3
"""Operator-only, source-scoped Markdown intake pilot for an isolated WeKnora KB."""

import argparse
import fcntl
import hashlib
import json
import os
import re
import subprocess
import sys
import tempfile
from pathlib import Path
from time import time_ns
from urllib.error import URLError
from urllib.parse import quote

from iteration_evidence import commit, git, literal_path
from iteration_knowledge import WeKnora


def save(path, state):
    with tempfile.NamedTemporaryFile(mode="w", encoding="utf-8", dir=path.parent, delete=False) as out:
        tmp = Path(out.name)
        try:
            json.dump(state, out, ensure_ascii=False, indent=2)
            out.flush()
            os.replace(tmp, path)
        finally:
            tmp.unlink(missing_ok=True)


def search(client, kid, question):
    hits = client.search(question, [kid])
    if not hits or any(h.get("knowledge_id") != kid or not h.get("content") for h in hits):
        raise ValueError("expected nonempty evidence scoped to the selected document")
    return hits


def run(args, client):
    path = args.state
    scope = [client.base_url, client.kb_id, args.index_profile, args.mode]
    # ponytail: one operator-local lock; a shared worker pool needs transactional reservations.
    with path.with_suffix(path.suffix + ".lock").open("a") as lock:
        fcntl.flock(lock, fcntl.LOCK_EX)
        if args.action == "init":
            if path.exists():
                raise ValueError("pilot state already exists")
            source = json.loads(args.source.read_text())
            fields = ("logical_document", "project", "path", "clause", "location")
            if any(not isinstance(source.get(k), str) or not source[k].strip() for k in fields):
                raise ValueError("source requires logical_document, project, path, clause and location")
            literal_path(source["path"])
            source = {key: source[key] for key in fields}
            save(path, {"schema": 2, "scope": scope, "source": source, "versions": {},
                        "receipts": [], "current": None})
            return {"source": source, "status": "initialized"}
        state = json.loads(path.read_text())
        if state.get("schema") != 2:
            raise ValueError("legacy state; use a fresh file for this source")
        if state["scope"] != scope:
            raise ValueError("pilot scope/index profile/mode mismatch; use separate state")
        source = state["source"]
        versions = state["versions"]
        if args.action == "status":
            return state
        if args.action in ("sync", "upload"):
            if args.action == "sync":
                if not re.fullmatch(r"[0-9a-f]{40}|[0-9a-f]{64}", args.commit):
                    raise ValueError("sync requires a full immutable Git commit")
                rev = commit(args.repo, args.commit)
                if rev != args.commit:
                    raise ValueError("sync requires a Git commit, not a tag object")
                raw = git(args.repo, "cat-file", "blob", f'{rev}:{source["path"]}')
                location = f'{source["project"]}@{rev}:{source["path"]}'
            else:
                raw, location = args.file.read_bytes(), args.file.name
            body = raw.decode("utf-8")
            if not body.strip():
                raise ValueError("expected nonblank UTF-8 Markdown")
            digest = hashlib.sha256(raw).hexdigest()
            ref = digest if args.mode == "incremental" else f"{digest}:{len(state['receipts']) + 1}"
            version = versions.setdefault(ref, {"id": None, "origin": None, "publish_requested": False,
                                                "sha256": digest})
            if args.action == "sync" and version["origin"] is None:
                version["origin"] = {"commit": rev, "location": location}
            state["receipts"].append({"action": args.action, "location": location, "sha256": digest,
                                      "ref": ref, "received_ns": time_ns()})
            save(path, state)
            result = {"ref": ref, "sha256": digest, "id": version["id"], "reused": True}
            if version["publish_requested"]:
                return result
            title = f'{source["logical_document"]} · {source["clause"]} · {ref}'
            if not version["id"]:
                version["id"] = client.create(title, body)["id"]
                save(path, state)
            kid = version["id"]
            # A lost publish response can be reconciled from the existing document.
            if client.get(kid).get("parse_status") == "draft":
                client.publish(kid, title, body)
            version["publish_requested"] = True
            save(path, state)
            return {**result, "id": kid, "reused": False}
        ref = args.ref if args.action in ("confirm", "retry") else args.candidate or state["current"]
        if ref not in versions or not versions[ref]["publish_requested"]:
            raise ValueError("no selected submitted document")
        version = versions[ref]
        kid = version["id"]
        status = client.get(kid).get("parse_status")
        if args.action == "retry":
            if ref == state["current"] or status not in ("failed", "cancelled"):
                raise ValueError("only failed or cancelled non-current documents can be retried")
            client.request("POST", f"/knowledge/{quote(kid, safe='')}/reparse")
            return {"id": kid, "status": "retry_requested"}
        if status not in ("completed", "finalizing"):
            raise ValueError(f"selected document not searchable: {status}")
        if args.action == "confirm" and (not version["origin"] or state["current"] not in (None, ref)):
            raise ValueError("only initial GitLab evidence can become current; replacement is outside this pilot")
        hits = search(client, kid, args.question)
        if args.action == "confirm":
            if not args.expect.strip() or not any(args.expect in hit["content"] for hit in hits):
                raise ValueError("search did not return the independently expected clause text")
            state["current"] = ref
            save(path, state)
        deliveries = [r for r in state["receipts"] if r["ref"] == ref]
        return {"source": source, "origin": version["origin"], "sha256": version["sha256"],
                "knowledge_id": kid, "hits": hits, "deliveries": deliveries,
                "receipt_to_readback_ms": (time_ns() - deliveries[-1]["received_ns"]) // 1_000_000}


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__)
    for arg in ("state", "base-url", "kb-id", "index-profile"):
        parser.add_argument("--" + arg, required=True, type=Path if arg == "state" else str)
    parser.add_argument("--mode", choices=("incremental", "full"), default="incremental")
    commands = parser.add_subparsers(dest="action", required=True)
    for command, fields in {
        "init": [("source", Path)], "sync": [("repo", Path), ("commit", str)], "upload": [("file", Path)],
        "confirm": [("ref", str), ("question", str), ("--expect", str)], "retry": [("ref", str)],
        "query": [("question", str), ("--candidate", str)], "status": [],
    }.items():
        sub = commands.add_parser(command)
        for name, kind in fields:
            sub.add_argument(name, type=kind, required=True) if name == "--expect" else sub.add_argument(name, type=kind)
    args = parser.parse_args(argv)
    client = WeKnora(args.base_url, os.getenv("WEKNORA_TOKEN"), args.kb_id, api_key=os.getenv("WEKNORA_API_KEY"))
    try:
        print(json.dumps(run(args, client), ensure_ascii=False))
    except (OSError, ValueError, KeyError, URLError, subprocess.CalledProcessError) as exc:
        print(f"pilot: {exc}", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
