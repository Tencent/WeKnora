#!/usr/bin/env python3
"""Review gate and idempotent WeKnora archive client for iteration drafts."""

import argparse
import hashlib
import json
import os
import re
import urllib.error
import urllib.parse
import urllib.request
from pathlib import Path

ARTIFACTS = {"01": "01-version-prd.md", "02": "02-changes.md", "03": "03-test-impact.md", "04": "04-test-cases.md"}
# Human-readable labels for the knowledge-base document list. The artifact hash
# stays in custom_metadata for idempotency; it must never be in the title.
ARTIFACT_LABELS = {"01": "① 版本 PRD", "02": "② 本版变更", "03": "③ 测试范围与测试点", "04": "④ 测试用例"}
CAPABILITY_LABELS = {"shenbing": "神兵升级", "xuemai": "血脉升星"}
FOLDER = "迭代测试"
INDEXING = ("pending", "processing", "finalizing", "completed")
QUESTIONS = (
    "神兵升级当前行条件不满足时返回什么",
    "多级升级中任一行条件不满足是否扣费",
    "空条件是否阻断神兵升级",
    "条件71配置与客户端副本差异如何处理",
    "神兵升级规则的来源是什么",
)


class WeKnora:
    def __init__(self, base_url, token, kb_id, opener=None, api_key=None):
        self.base_url = base_url.rstrip("/")
        self.token, self.kb_id, self.api_key = token, kb_id, api_key
        self.opener = opener or urllib.request.build_opener(urllib.request.ProxyHandler({}))

    def request(self, method, path, body=None):
        data = None if body is None else json.dumps(body, ensure_ascii=False).encode()
        headers = {"Content-Type": "application/json"}
        if not (self.api_key or self.token):
            raise ValueError("WeKnora client needs an api-key or a token")
        # WeKnora API keys authenticate via X-API-Key, not Authorization: Bearer.
        if self.api_key:
            headers["X-API-Key"] = self.api_key
        elif self.token:
            headers["Authorization"] = "Bearer " + self.token
        request = urllib.request.Request(self.base_url + "/api/v1" + path, data=data, method=method, headers=headers)
        with self.opener.open(request, timeout=30) as response:
            payload = response.read()
        try:
            return json.loads(payload) if payload else None
        except json.JSONDecodeError as exc:
            raise ValueError(f"non-JSON WeKnora response for {method} {path}") from exc

    def folder(self):
        """List every document under the iteration folder, recursively."""
        return self.request("GET", f"/knowledge-bases/{self.kb_id}/knowledge?" + urllib.parse.urlencode({
            "page": 1, "page_size": 1000, "folder_path": FOLDER, "folder_recursive": "true",
            "sort_by": "file_name", "sort_order": "asc",
        }))["data"]

    def get(self, knowledge_id):
        return self.request("GET", f"/knowledge/{knowledge_id}")["data"]

    def search(self, query, knowledge_ids):
        # Scope by knowledge_ids ONLY. Passing knowledge_base_ids together with
        # knowledge_ids makes the server ignore the id filter and leak other
        # versions of the same knowledge base into the results.
        return self.request("POST", "/knowledge-search", {
            "query": query, "knowledge_ids": knowledge_ids, "match_count": 20,
        })["data"]

    def create(self, title, content):
        return self.request("POST", f"/knowledge-bases/{self.kb_id}/knowledge/manual", {
            "title": title, "content": content, "status": "draft", "tag_ids": [],
            "channel": "iteration-testing-v1",
        })["data"]

    def publish(self, knowledge_id, title, content):
        return self.request("PUT", f"/knowledge/manual/{knowledge_id}", {
            "title": title, "content": content, "status": "publish", "tag_ids": [],
        })["data"]

    def mark(self, knowledge_id, metadata):
        return self.request("PUT", f"/knowledge/{knowledge_id}", {"custom_metadata": metadata})["data"]

    def delete(self, knowledge_id):
        return self.request("DELETE", f"/knowledge/{knowledge_id}")

    def move(self, ids, path):
        return self.request("POST", "/knowledge/folder", {"kb_id": self.kb_id, "knowledge_ids": ids, "folder_path": path})

    def manifest_for(self, iteration_id):
        """Return the reviewed iteration manifest of one version, or None."""
        return next((k for k in self.folder()
                     if k.get("folder_path") == f"{FOLDER}/{iteration_id}"
                     and k.get("custom_metadata", {}).get("document_type") == "iteration-manifest"
                     and k.get("custom_metadata", {}).get("status") == "reviewed"), None)

    def latest_manifest(self):
        """Return the newest reviewed, indexed iteration manifest: the watermark."""
        rows = [k for k in self.folder()
                if k.get("custom_metadata", {}).get("document_type") == "iteration-manifest"
                and k.get("custom_metadata", {}).get("status") == "reviewed"
                and k.get("parse_status") in INDEXING]
        return max(rows, key=lambda k: k.get("created_at", "")) if rows else None


def validate_package(package):
    model = json.loads((package / "trace.json").read_text(encoding="utf-8"))
    if model.get("mode") not in ("baseline-available", "explicit-input-degraded"):
        raise ValueError("unknown generation mode")
    texts = {name: (package / name).read_text(encoding="utf-8") for name in ARTIFACTS.values()}
    ids = lambda prefix, rows: {row["id"] for row in rows}
    # Resolve the capability prefix once and surface it on the model so callers
    # (archive, search, tests) never re-derive it differently.
    prefix = model.get("capability_prefix") or {"shenbing": "SB", "xuemai": "XM"}.get(model.get("capability", "shenbing"))
    if not prefix:
        raise ValueError(f"cannot resolve capability prefix for: {model.get('capability')}")
    model["capability_prefix"] = prefix
    pattern = rf"(REQ|CHG|SCOPE|TP|TC)-{re.escape(prefix)}-\d{{3}}"
    for row in model["requirements"] + model["changes"] + model["scopes"] + model["points"] + model["cases"]:
        if not re.fullmatch(pattern, row["id"]):
            raise ValueError(f"invalid identifier for capability {model.get('capability', 'shenbing')}: {row['id']}")
    for change in model["changes"]:
        if not set(change["req"]) <= ids("REQ", model["requirements"]):
            raise ValueError(f"broken change requirement link: {change['id']}")
    for scope in model["scopes"]:
        if not set(scope["changes"]) <= ids("CHG", model["changes"]):
            raise ValueError(f"broken scope change link: {scope['id']}")
    for point in model["points"]:
        if not set(point["req"]) <= ids("REQ", model["requirements"]) or point["scope"] not in ids("SCOPE", model["scopes"]):
            raise ValueError(f"broken test point link: {point['id']}")
    for case in model["cases"]:
        point = next((p for p in model["points"] if p["id"] == case["point"]), None)
        if point is None or case["scope"] not in ids("SCOPE", model["scopes"]):
            raise ValueError(f"broken case link: {case['id']}")
        if not set(case["req"]) <= set(point["req"]):
            raise ValueError(f"case requirement outside test point: {case['id']}")
        if not (case["precondition"] and case["data"] and case["expected"] and case["source"]):
            raise ValueError(f"incomplete case: {case['id']}")
        if case["status"] != "draft" or case["confidence"] not in ("high", "medium", "low"):
            raise ValueError(f"invalid generated case state: {case['id']}")
        if any(word in case["expected"] for word in ("待确认", "可能", "或许")):
            raise ValueError(f"unresolved expected result: {case['id']}")
    for name, text in texts.items():
        for target in re.findall(r"\]\(([^)]+)\)", text):
            if not (package / target).is_file():
                raise ValueError(f"broken artifact link in {name}: {target}")
    return model, texts


def review_receipt(package, expected_iteration, approver=None):
    receipt = json.loads((package / "review.json").read_text(encoding="utf-8"))
    if receipt.get("status") != "approved" or receipt.get("iteration_id") != expected_iteration:
        raise ValueError("review receipt is not approved for this iteration")
    if not str(receipt.get("approver", "")).strip():
        raise ValueError("review receipt has no approver")
    if approver is not None and receipt["approver"] != approver:
        raise ValueError("review receipt approver mismatch")
    if receipt.get("artifacts") != {name: hashlib.sha256((package / name).read_bytes()).hexdigest() for name in ARTIFACTS.values()}:
        raise ValueError("reviewed artifact hashes do not match the package")
    # Every pending question raised by generation needs an explicit reviewer
    # verdict; an open question silently becoming an expectation is forbidden.
    model, _ = validate_package(package)
    verdicts = {v["point"]: v for v in receipt.get("decisions", [])}
    for item in model["pending"]:
        point = item.get("point")
        if point and point not in verdicts:
            raise ValueError(f"review receipt has no verdict for pending decision: {point}")
    for point, verdict in verdicts.items():
        if verdict.get("verdict") not in ("confirmed", "rejected", "deferred"):
            raise ValueError(f"invalid decision verdict: {point}")
        if verdict["verdict"] != "deferred" and not str(verdict.get("note", "")).strip():
            raise ValueError(f"decision without evidence note: {point}")
    return receipt


def archive(package, client, approver=None):
    """Create the four reviewed drafts once; re-runs return the same ids.

    A document that fails marking, moving or readback is deleted again, so a
    failed run never leaves an orphan that a re-run would duplicate.
    """
    model, texts = validate_package(package)
    receipt = review_receipt(package, model["manifest"]["iteration_id"], approver)
    version_folder = f"{FOLDER}/{model['manifest']['iteration_id']}"
    # custom_metadata values must be scalars (server contract); encode heads as a stable string.
    heads = ";".join(f"{role}={model['manifest']['sources'][role]['head']}" for role in sorted(model["manifest"]["sources"]))
    ids = []
    for number, name in ARTIFACTS.items():
        digest = receipt["artifacts"][name]
        capability = CAPABILITY_LABELS.get(model.get("capability", "shenbing"), model.get("capability", ""))
        title = f"{model['manifest']['iteration_id']} · {capability} · {ARTIFACT_LABELS[number]}"
        expected = {"document_type": "iteration", "project": model["manifest"]["project"],
                    "iteration_id": model["manifest"]["iteration_id"], "artifact": name,
                    "artifact_hash": digest, "status": "reviewed", "reviewed_by": receipt["approver"],
                    "source_heads": heads, "mode": model["mode"]}
        matches = [k for k in client.folder()
                   if k.get("folder_path") == version_folder
                   and k.get("custom_metadata", {}).get("artifact") == name
                   and k.get("custom_metadata", {}).get("artifact_hash") == digest]
        if len(matches) > 1:
            raise ValueError(f"duplicate archived artifacts: {name}")
        if matches:
            current = client.get(matches[0]["id"])
            if (current["folder_path"] != version_folder
                    or current["custom_metadata"].get("status") != "reviewed"
                    or current["metadata"]["content"] != texts[name]):
                raise ValueError(f"existing archive differs from the reviewed package: {name}")
            if current["title"] != title:
                client.request("PUT", f"/knowledge/{current['id']}", {"title": title})
                if client.get(current["id"])["title"] != title:
                    raise ValueError(f"could not refresh archived title: {name}")
            ids.append(current["id"])
            continue
        knowledge = client.create(title, texts[name])
        kid = knowledge["id"]
        try:
            client.mark(kid, expected)
            client.move([kid], version_folder)
            readback = client.get(kid)
            if (readback["custom_metadata"] != expected or readback["folder_path"] != version_folder
                    or readback["metadata"]["content"] != texts[name]):
                raise ValueError(f"archive readback failed: {kid}")
        except Exception:
            client.delete(kid)
            raise
        ids.append(kid)
    final = {k["id"]: k for k in client.folder()}
    for knowledge_id in ids:
        if final[knowledge_id]["folder_path"] != version_folder or final[knowledge_id]["custom_metadata"].get("status") != "reviewed":
            raise ValueError("archive idempotency readback failed")
    return ids


def wait_indexed(client, ids, timeout=120, interval=2, sleep=None):
    """Block until every document is retrievable; report (not hide) postprocess trouble.

    A document is retrievable once its main processing finished (chunks are
    embedded). `finalizing` means optional post-processing (graph extraction,
    summary, questions) is still running or failed; that does not block search
    but is surfaced as a warning instead of being mistaken for completion.
    """
    import time
    sleep = sleep or time.sleep
    deadline = time.monotonic() + timeout
    seen, warnings = {}, []
    while True:
        docs = {k["id"]: k for k in client.folder() if k["id"] in ids}
        seen = {kid: d.get("parse_status") for kid, d in docs.items()}
        bad = {k: v for k, v in seen.items() if v in ("failed", "cancelled", "deleting")}
        if bad:
            raise ValueError(f"indexing failed for {bad}")
        ready = [kid for kid, d in docs.items() if d.get("parse_status") in ("completed", "finalizing")]
        if len(ready) == len(ids):
            for kid in ready:
                d = docs[kid]
                if d.get("parse_status") == "finalizing":
                    err = d.get("error_message") or ""
                    try:
                        stage = (client.request("GET", f"/knowledge/{kid}/spans").get("data") or {}).get("last_error") or {}
                        err = err or str(stage.get("message") or stage.get("code") or "")
                    except Exception:
                        pass
                    warnings.append({"id": kid, "stage": "postprocess", "detail": err[:160]})
            return {"states": seen, "warnings": warnings}
        if time.monotonic() >= deadline:
            raise ValueError(f"indexing did not complete within {timeout}s: {seen}")
        sleep(interval)


def verify_search(client, ids, questions=QUESTIONS):
    answers = []
    for query in questions:
        hits = client.search(query, ids)
        if not hits:
            raise ValueError(f"search returned no current-version evidence: {query}")
        for hit in hits:
            if hit.get("knowledge_id") not in ids:
                raise ValueError("search returned a document outside the reviewed version")
            # A hit must carry a traceability anchor: requirement/test-point id, a
            # source path, or the condition-71 marker used by the pending-question section.
            if not any(token in hit.get("content", "") for token in ("REQ-", "TP-", "TC-", "wf_dhxx", "config:", "71_")):
                raise ValueError(f"search hit has no requirement/source anchor: {query}")
        answers.append({"query": query, "hits": len(hits), "knowledge_ids": sorted({h["knowledge_id"] for h in hits})})
    return answers


def prepare_review(package):
    """Write a pending review.json with artifact hashes and the decisions a reviewer must give.

    This never approves anything: status stays 'pending' until a human sets it.
    """
    model, _ = validate_package(package)
    receipt = {
        "status": "pending", "iteration_id": model["manifest"]["iteration_id"],
        "approver": "", "reviewed_at": "",
        "artifacts": {name: hashlib.sha256((package / name).read_bytes()).hexdigest() for name in ARTIFACTS.values()},
        "decisions": [{"point": item["point"], "verdict": "", "note": "", "question": item["text"]}
                      for item in model["pending"] if item.get("point")],
    }
    target = package / "review.json"
    if target.exists():
        raise ValueError("review.json already exists; edit it instead of regenerating (would discard verdicts)")
    target.write_text(json.dumps(receipt, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")
    return receipt


def build_manifest(previous, model, capability_hash, verdicts=None):
    """Merge the reviewed baseline with this iteration: watermark, decisions, cases."""
    old_cases = {c["point"]: c for c in (previous or {}).get("cases", [])}
    current_points = {p["id"] for p in model["points"]}
    cases = []
    for case in model["cases"]:
        old = old_cases.get(case["point"])
        decision = "add" if old is None else ("keep" if old["expected"] == case["expected"] else "modify")
        cases.append({"id": case["id"], "point": case["point"], "expected": case["expected"], "decision": decision})
    cases += [{**c, "decision": "retire"} for point, c in old_cases.items() if point not in current_points]
    # This iteration's reviewer verdicts replace same-point history; older
    # verdicts survive only where the point is no longer generated.
    verdicts = verdicts or []
    decisions = [d for d in (previous or {}).get("decisions", []) if d["point"] not in current_points]
    decisions += [{**v, "iteration": model["manifest"]["iteration_id"]} for v in verdicts]
    return {"iteration_id": model["manifest"]["iteration_id"],
            "sources": {role: {"head": src["head"]} for role, src in model["manifest"]["sources"].items()},
            "decision_status": "reviewed", "case_status": "reviewed",
            "capability_source_hash": capability_hash,
            "decisions": decisions,
            "previous_iteration": (previous or {}).get("iteration_id"), "cases": cases}


def save_manifest(client, model, capability_hash, verdicts=None):
    """Persist the version manifest once; re-runs return the existing document."""
    existing = client.manifest_for(model["manifest"]["iteration_id"])
    if existing:
        return existing
    previous = client.latest_manifest()
    previous_data = json.loads(client.get(previous["id"])["metadata"]["content"]) if previous else None
    if previous_data:
        old, new = previous_data["sources"], {role: {"head": src["head"]} for role, src in model["manifest"]["sources"].items()}
        moved = [role for role in new if new[role]["head"] != old[role]["head"]]
        if moved and len(moved) != len(new):
            raise ValueError(f"watermark must advance all three sources together; would move only: {moved}")
    data = build_manifest(previous_data, model, capability_hash, verdicts)
    body = json.dumps(data, ensure_ascii=False, indent=2)
    title = f"{model['manifest']['iteration_id']} · 迭代清单与水位线"
    doc = client.create(title, body)
    heads = ";".join(f"{role}={data['sources'][role]['head']}" for role in sorted(data["sources"]))
    metadata = {"document_type": "iteration-manifest", "project": model["manifest"]["project"],
                "iteration_id": model["manifest"]["iteration_id"], "status": "reviewed",
                "capability_source_hash": capability_hash, "source_heads": heads}
    client.mark(doc["id"], metadata)
    client.move([doc["id"]], f"{FOLDER}/{model['manifest']['iteration_id']}")
    published = client.publish(doc["id"], title, body)
    readback = client.get(published["id"])
    if (readback["metadata"]["content"] != body or readback["custom_metadata"] != metadata
            or readback["folder_path"] != f"{FOLDER}/{model['manifest']['iteration_id']}"):
        raise ValueError("watermark readback failed")
    return readback


def publish(package, client):
    """Publish the archived, reviewed artifacts; idempotent; never touches unarchived drafts."""
    model, texts = validate_package(package)
    receipt = review_receipt(package, model["manifest"]["iteration_id"])
    version_folder = f"{FOLDER}/{model['manifest']['iteration_id']}"
    listing = [k for k in client.folder() if k["folder_path"] == version_folder and k["custom_metadata"].get("status") == "reviewed"]
    artifacts = [k for k in listing if k["custom_metadata"].get("document_type") == "iteration"]
    if len(artifacts) != 4 or {k["custom_metadata"]["artifact"] for k in artifacts} != set(ARTIFACTS.values()):
        raise ValueError("publication requires the four archived, reviewed artifacts")
    published = []
    for doc in sorted(artifacts, key=lambda k: k["custom_metadata"]["artifact"]):
        name = doc["custom_metadata"]["artifact"]
        if doc["custom_metadata"]["artifact_hash"] != receipt["artifacts"][name]:
            raise ValueError(f"archived artifact differs from the review receipt: {name}")
        if doc["parse_status"] in INDEXING:
            published.append(doc["id"])
            continue
        current = client.publish(doc["id"], doc["title"], texts[name])
        if current["parse_status"] not in INDEXING:
            raise ValueError(f"publication did not enter the indexing path: {doc['id']}")
        published.append(current["id"])
    manifest = save_manifest(client, model, model["evidence"]["sources"]["backend"]["files"][0]["head"]["sha256"],
                             verdicts=review_receipt(package, model["manifest"]["iteration_id"]).get("decisions", []))
    published.append(manifest["id"])
    return published


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("package", type=Path)
    parser.add_argument("--base-url", default=os.environ.get("WEKNORA_BASE_URL", "http://127.0.0.1:8080"))
    parser.add_argument("--kb-id", default=os.environ.get("WEKNORA_KB_ID"))
    parser.add_argument("--token", default=os.environ.get("WEKNORA_TOKEN"))
    parser.add_argument("--api-key", default=os.environ.get("WEKNORA_API_KEY"))
    parser.add_argument("--publish-approved", action="store_true", help="explicit human authorization for real publication")
    parser.add_argument("--wait", action="store_true", help="with --action search: poll until indexing completes before searching")
    parser.add_argument("--wait-timeout", type=int, default=120)
    parser.add_argument("--action", choices=("validate", "review", "baseline", "archive", "search", "publish"), required=True)
    args = parser.parse_args()
    try:
        model, _ = validate_package(args.package)
        iteration = model["manifest"]["iteration_id"]
        if args.action == "validate":
            print("package is traceable; approval receipt not required for validation")
            return
        if args.action == "review":
            receipt = prepare_review(args.package)
            print(json.dumps({"review": str(args.package / "review.json"), "status": receipt["status"],
                              "must_decide": [d["point"] for d in receipt["decisions"]],
                              "next": "set status=approved, approver, and a verdict per decision; then --action archive"},
                             ensure_ascii=False, indent=2))
            return
        if not args.kb_id or not (args.api_key or args.token):
            raise ValueError("--kb-id and --api-key (or WEKNORA_KB_ID/WEKNORA_API_KEY) are required")
        client = WeKnora(args.base_url, args.token, args.kb_id, api_key=args.api_key)
        if args.action == "baseline":
            doc = client.latest_manifest()
            if not doc:
                print(json.dumps({"baseline": None, "degradation": "knowledge base has no reviewed iteration manifest; explicit inputs required"}, ensure_ascii=False, indent=2))
            else:
                print(json.dumps({"baseline": json.loads(doc["metadata"]["content"]), "document_id": doc["id"]}, ensure_ascii=False, indent=2))
            return
        if args.action == "archive":
            ids = archive(args.package, client)
            print(json.dumps({"ids": ids, "parse_status": "draft"}, ensure_ascii=False, indent=2))
            return
        if args.action == "publish":
            if not args.publish_approved:
                raise ValueError("publication requires an explicit --publish-approved authorization")
            print(json.dumps({"published": publish(args.package, client), "note": "asynchronous indexing; use --action search to verify completed retrieval"}, ensure_ascii=False, indent=2))
            return
        listing = [k for k in client.folder() if k["folder_path"] == f"{FOLDER}/{iteration}" and k["custom_metadata"].get("status") == "reviewed"]
        ids = [k["id"] for k in listing if k["custom_metadata"].get("document_type") == "iteration"]
        if not ids:
            raise ValueError("no reviewed documents for this iteration")
        waited = wait_indexed(client, ids, timeout=args.wait_timeout) if args.wait else None
        print(json.dumps({"ids": ids, "indexing": waited, "search": verify_search(client, ids)}, ensure_ascii=False, indent=2))
    except urllib.error.HTTPError as exc:
        parser.exit(1, f"WeKnora HTTP {exc.code}: {exc.read().decode(errors='replace')}\n")
    except (OSError, ValueError, KeyError, TypeError) as exc:
        parser.exit(1, f"iteration knowledge: {exc}\n")


if __name__ == "__main__":
    main()
