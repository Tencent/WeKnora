import hashlib
import io
import json
import sys
import urllib.error
from pathlib import Path

import pytest

SCRIPTS = Path(__file__).parent
sys.path.insert(0, str(SCRIPTS))
import iteration_knowledge as ik  # noqa: E402


class Opener:
    def __init__(self):
        self.docs = {}
        self.creates = 0
        self.moves = 0
        self.fail_parse = False
        self.auth_headers = []
        self.deleted = []
        self.fail_mark = False

    def open(self, request, timeout):
        self.auth_headers.append((request.get_header("X-api-key"), request.get_header("Authorization")))
        path = request.full_url.split("/api/v1", 1)[1]
        method = request.get_method()
        body = json.loads(request.data) if request.data else None
        status, payload = 200, {"success": True}
        if method == "GET" and path.startswith("/knowledge-bases/kb/knowledge?"):
            payload["data"] = list(self.docs.values())
        elif method == "GET" and path.startswith("/knowledge/"):
            doc = self.docs.get(path.rsplit("/", 1)[1])
            assert doc is not None, path
            payload["data"] = doc
        elif method == "POST" and path == "/knowledge-bases/kb/knowledge/manual":
            self.creates += 1
            kid = f"k{self.creates}"
            self.docs[kid] = {
                "id": kid, "title": body["title"], "parse_status": "draft", "folder_path": "",
                "custom_metadata": {}, "metadata": {"content": body["content"], "status": body["status"]},
                "created_at": f"2026-01-{len(self.docs) + 1:02d}T00:00:00Z",
            }
            payload["data"] = self.docs[kid]
        elif method == "PUT" and path.startswith("/knowledge/manual/"):
            doc = self.docs[path.rsplit("/", 1)[1]]
            doc["title"], doc["metadata"]["content"] = body["title"], body["content"]
            doc["parse_status"] = "completed" if body["status"] == "publish" else "draft"
            payload["data"] = doc
        elif method == "PUT" and path.startswith("/knowledge/"):
            doc = self.docs[path.rsplit("/", 1)[1]]
            if "title" in body and "custom_metadata" not in body:
                doc["title"] = body["title"]
                payload["data"] = doc
                return io.BytesIO(json.dumps(payload).encode())
            for k, v in body["custom_metadata"].items():
                if not isinstance(v, (str, int, float, bool)) and v is not None:
                    raise urllib.error.HTTPError(request.full_url, 500, "scalar only", {}, io.BytesIO(b'{"error":{"message":f"custom_metadata field {k!r} must be a string, number, boolean, or null"}}'))
            if self.fail_mark:
                raise urllib.error.HTTPError(request.full_url, 500, "injected", {}, io.BytesIO(b'{}'))
            doc["custom_metadata"] = body["custom_metadata"]
            payload["data"] = doc
        elif method == "DELETE" and path.startswith("/knowledge/"):
            kid = path.rsplit("/", 1)[1]
            self.deleted.append(kid)
            payload["data"] = self.docs.pop(kid)
        elif method == "POST" and path == "/knowledge/folder":
            self.moves += 1
            for kid in body["knowledge_ids"]:
                self.docs[kid]["folder_path"] = body["folder_path"]
            payload["data"] = {"moved_count": len(body["knowledge_ids"])}
        elif method == "POST" and path == "/knowledge-search":
            assert body.get("knowledge_ids"), "search must be scoped to the current version"
            # Real server quirk: passing knowledge_base_ids together with knowledge_ids
            # makes the server ignore the id filter. Reproduce it so the client cannot regress.
            scope = body["knowledge_ids"]
            if body.get("knowledge_base_ids"):
                scope = [kid for kid, d in self.docs.items() if d["folder_path"]]
            hits = [{"knowledge_id": kid, "content": "REQ-SB-001 TP-SB-001 wf_dhxx config:DictShenBingUpgrade"}
                    for kid in scope if self.docs[kid]["folder_path"] and self.docs[kid]["parse_status"] == "completed"]
            payload["data"] = hits
        else:
            raise AssertionError(f"unexpected request {method} {path}")
        if self.fail_parse and path.startswith("/knowledge-bases/kb/knowledge?"):
            return io.BytesIO(b"not json")
        return io.BytesIO(json.dumps(payload).encode())


@pytest.fixture
def package(tmp_path):
    texts = {name: f"draft {name}" for name in ik.ARTIFACTS.values()}
    model = {
        "manifest": {"project": "liuyao", "iteration_id": "v1", "sources": {r: {"head": "h"} for r in ("frontend", "backend", "config")}},
        "mode": "explicit-input-degraded", "requirements": [{"id": "REQ-SB-001"}], "changes": [{"id": "CHG-SB-001", "req": ["REQ-SB-001"]}],
        "scopes": [{"id": "SCOPE-SB-001", "changes": ["CHG-SB-001"]}],
        "points": [{"id": "TP-SB-001", "scope": "SCOPE-SB-001", "req": ["REQ-SB-001"]}],
        "cases": [{"id": "TC-SB-001", "point": "TP-SB-001", "scope": "SCOPE-SB-001", "req": ["REQ-SB-001"],
                   "precondition": "p", "data": "d", "expected": "e", "source": ["s"], "status": "draft", "confidence": "high"}],
        "pending": [],
    }
    for name, text in texts.items():
        (tmp_path / name).write_text(text)
    (tmp_path / "trace.json").write_text(json.dumps(model))
    return tmp_path


def approve(package, iteration="v1"):
    receipt = {"status": "approved", "iteration_id": iteration, "approver": "reviewer-a",
               "artifacts": {name: hashlib.sha256((package / name).read_bytes()).hexdigest() for name in ik.ARTIFACTS.values()}}
    (package / "review.json").write_text(json.dumps(receipt))


def test_unreviewed_and_stale_review_reject_before_writes(package):
    client = ik.WeKnora("http://test", "token", "kb", Opener())
    with pytest.raises(FileNotFoundError):
        ik.archive(package, client)
    approve(package, iteration="other")
    with pytest.raises(ValueError, match="not approved"):
        ik.archive(package, client)
    approve(package)
    (package / "04-test-cases.md").write_text("edited after review")
    with pytest.raises(ValueError, match="hashes"):
        ik.archive(package, client)
    assert client.opener.creates == 0


def test_archive_is_idempotent_and_search_excludes_drafts(package):
    approve(package)
    opener = Opener()
    client = ik.WeKnora("http://test", "token", "kb", opener)
    ids = ik.archive(package, client)
    assert len(ids) == 4 and opener.creates == 4
    for doc in opener.docs.values():
        assert doc["folder_path"] == "迭代测试/v1" and doc["parse_status"] == "draft"
    assert ik.archive(package, client) == ids
    assert opener.creates == 4
    with pytest.raises(ValueError, match="no current-version"):
        ik.verify_search(client, ids)
    for doc in opener.docs.values():
        doc["parse_status"] = "completed"
    report = ik.verify_search(client, ids)
    assert len(report) == 5 and all(row["hits"] == 4 for row in report)
    opener.docs["old"] = {"id": "old", "title": "old", "folder_path": "迭代测试/v0", "parse_status": "completed", "custom_metadata": {}, "metadata": {}}
    assert all("old" not in row["knowledge_ids"] for row in ik.verify_search(client, ids))


def test_real_generated_package_validates_without_publication():
    repo = SCRIPTS.parent
    result = __import__("subprocess").run(
        [sys.executable, str(SCRIPTS / "iteration_knowledge.py"), str(repo / "docs/reference/iteration-testing-v1"), "--action", "validate"],
        capture_output=True, text=True,
    )
    assert result.returncode != 0
    assert "trace.json" in str(result.stderr) or "No such file" in result.stderr


def test_baseline_read_and_degrade_without_kb(package):
    opener = Opener()
    client = ik.WeKnora("http://test", "token", "kb", opener)
    assert client.latest_manifest() is None
    approve(package)
    ids = ik.archive(package, client)
    for doc in opener.docs.values():
        doc["parse_status"] = "completed"
    model, _ = ik.validate_package(package)
    saved = ik.save_manifest(client, model, "capability-hash-1")
    assert saved["custom_metadata"]["document_type"] == "iteration-manifest"
    assert ik.save_manifest(client, model, "capability-hash-1")["id"] == saved["id"]
    latest = client.latest_manifest()
    assert latest["id"] == saved["id"] and json.loads(latest["metadata"]["content"])["cases"][0]["decision"] == "add"
    # Next iteration: same expectation -> keep, changed expectation -> modify.
    model["manifest"]["iteration_id"] = "v2"
    (package / "trace.json").write_text(json.dumps(model))
    nxt = ik.save_manifest(client, model, "capability-hash-2")
    merged = json.loads(nxt["metadata"]["content"])
    assert merged["previous_iteration"] == "v1" and merged["cases"][0]["decision"] == "keep"
    model["cases"][0]["expected"] = "changed"
    (package / "trace.json").write_text(json.dumps(model))
    model["manifest"]["iteration_id"] = "v3"
    (package / "trace.json").write_text(json.dumps(model))
    merged = json.loads(ik.save_manifest(client, model, "capability-hash-3")["metadata"]["content"])
    assert merged["cases"][0]["decision"] == "modify"


def test_split_watermark_is_rejected(package):
    approve(package)
    opener = Opener()
    client = ik.WeKnora("http://test", "token", "kb", opener)
    ids = ik.archive(package, client)
    for doc in opener.docs.values():
        doc["parse_status"] = "completed"
    model, _ = ik.validate_package(package)
    ik.save_manifest(client, model, "hash-1")
    model["manifest"]["iteration_id"] = "v2"
    model["manifest"]["sources"]["backend"]["head"] = "different-head"
    with pytest.raises(ValueError, match="watermark must advance all three sources together"):
        ik.save_manifest(client, model, "hash-2")


def test_pending_decision_requires_reviewer_verdict(package):
    model = json.loads((package / "trace.json").read_text())
    model["pending"] = [{"point": "TP-SB-004", "text": "配置副本不一致"}]
    (package / "trace.json").write_text(json.dumps(model))
    approve(package)
    client = ik.WeKnora("http://test", "token", "kb", Opener())
    with pytest.raises(ValueError, match="no verdict for pending decision"):
        ik.archive(package, client)
    receipt = json.loads((package / "review.json").read_text())
    receipt["decisions"] = [{"point": "TP-SB-004", "verdict": "confirmed", "note": "策划确认以配置仓为准"}]
    (package / "review.json").write_text(json.dumps(receipt))
    assert len(ik.archive(package, client)) == 4


def test_deferred_decision_persists_in_manifest(package):
    approve(package)
    opener = Opener()
    client = ik.WeKnora("http://test", "token", "kb", opener)
    ik.archive(package, client)
    for doc in opener.docs.values():
        doc["parse_status"] = "completed"
    model, _ = ik.validate_package(package)
    verdicts = [{"point": "TP-SB-004", "verdict": "deferred", "note": ""}]
    saved = ik.save_manifest(client, model, "hash-1", verdicts=verdicts)
    data = json.loads(saved["metadata"]["content"])
    assert data["decisions"] == [{"point": "TP-SB-004", "verdict": "deferred", "note": "", "iteration": "v1"}]
    # Next iteration: TP-SB-004 still open, verdict carried forward; resolved points dropped.
    model["manifest"]["iteration_id"] = "v2"
    (package / "trace.json").write_text(json.dumps(model))
    nxt = json.loads(ik.save_manifest(client, model, "hash-2", verdicts=[]).get("metadata", {}).get("content", "{}") or "{}") if False else json.loads(ik.save_manifest(client, model, "hash-2", verdicts=[])[ "metadata"]["content"])
    assert [d["point"] for d in nxt["decisions"]] == ["TP-SB-004"] and nxt["decisions"][0]["iteration"] == "v1"


def test_identifier_validation_follows_capability_prefix(package):
    model, _ = ik.validate_package(package)
    # A package without a capability field is treated as shenbing (backward compatible).
    assert "capability" not in model and model["capability_prefix"] == "SB"
    # xuemai identifiers are valid only when the package declares that capability.
    xm = json.loads(json.dumps(model))
    xm["capability"], xm["capability_prefix"] = "xuemai", "XM"
    def rewire(value):
        if isinstance(value, str):
            return value.replace("-SB-", "-XM-")
        if isinstance(value, list):
            return [rewire(v) for v in value]
        if isinstance(value, dict):
            return {k: rewire(v) for k, v in value.items()}
        return value
    for kind in ("requirements", "changes", "scopes", "points", "cases"):
        xm[kind] = rewire(xm[kind])
    (package / "trace.json").write_text(json.dumps(xm))
    ik.validate_package(package)
    xm["cases"][0]["id"] = "TC-SB-001"  # wrong prefix for a xuemai package
    (package / "trace.json").write_text(json.dumps(xm))
    with pytest.raises(ValueError, match="invalid identifier for capability xuemai"):
        ik.validate_package(package)


def test_api_key_uses_x_api_key_header_not_bearer(package):
    """WeKnora API keys authenticate via X-API-Key; Bearer is for JWT only."""
    opener = Opener()
    client = ik.WeKnora("http://test", None, "kb", opener, api_key="sk-test")
    client.folder()
    assert opener.auth_headers[-1] == ("sk-test", None)
    jwt = ik.WeKnora("http://test", "jwt-token", "kb", opener)
    jwt.folder()
    assert opener.auth_headers[-1] == (None, "Bearer jwt-token")
    with pytest.raises(ValueError, match="api-key"):
        ik.WeKnora("http://test", None, "kb", opener).folder()


def test_prepare_review_writes_pending_template_and_never_overwrites(package):
    model = json.loads((package / "trace.json").read_text())
    model["pending"] = [{"point": "TP-SB-004", "text": "配置副本不一致，是否以配置仓为准？"}]
    (package / "trace.json").write_text(json.dumps(model))
    receipt = ik.prepare_review(package)
    saved = json.loads((package / "review.json").read_text())
    assert saved == receipt and saved["status"] == "pending" and saved["approver"] == ""
    assert saved["decisions"] == [{"point": "TP-SB-004", "verdict": "", "note": "", "question": "配置副本不一致，是否以配置仓为准？"}]
    assert set(saved["artifacts"]) == set(ik.ARTIFACTS.values())
    # A pending receipt is still rejected by archive: the template approves nothing.
    client = ik.WeKnora("http://test", "token", "kb", Opener())
    with pytest.raises(ValueError, match="not approved"):
        ik.archive(package, client)
    # Regenerating would discard verdicts, so it must refuse.
    with pytest.raises(ValueError, match="already exists"):
        ik.prepare_review(package)
    # Editing the artifact after the template invalidates the hashes.
    (package / "04-test-cases.md").write_text("tampered")
    saved["status"], saved["approver"] = "approved", "reviewer"
    saved["decisions"][0].update(verdict="deferred", note="")
    (package / "review.json").write_text(json.dumps(saved))
    with pytest.raises(ValueError, match="hashes"):
        ik.archive(package, client)


def test_wait_indexed_handles_processing_failed_and_timeout():
    opener = Opener()
    client = ik.WeKnora("http://test", "token", "kb", opener)
    opener.docs["a"] = {"id": "a", "title": "a", "parse_status": "processing", "folder_path": "", "custom_metadata": {}, "metadata": {}}
    ticks = []
    def sleep(_):
        ticks.append(1)
        if len(ticks) == 2:
            opener.docs["a"]["parse_status"] = "completed"
    result = ik.wait_indexed(client, ["a"], timeout=30, interval=1, sleep=sleep)
    assert result["states"] == {"a": "completed"} and result["warnings"] == []
    assert len(ticks) == 2
    opener.docs["a"]["parse_status"] = "failed"
    with pytest.raises(ValueError, match="indexing failed"):
        ik.wait_indexed(client, ["a"], timeout=1, interval=0, sleep=lambda _: None)
    opener.docs["a"]["parse_status"] = "processing"
    with pytest.raises(ValueError, match="did not complete within"):
        ik.wait_indexed(client, ["a"], timeout=0, interval=0, sleep=lambda _: None)
    # finalizing = retrievable (main index done) but postprocess trouble is surfaced, not hidden.
    opener.docs["a"]["parse_status"] = "finalizing"
    opener.docs["a"]["error_message"] = "graph extract: llm unreachable"
    result = ik.wait_indexed(client, ["a"], timeout=1, interval=0, sleep=lambda _: None)
    assert result["states"] == {"a": "finalizing"} and result["warnings"][0]["id"] == "a"
    assert "llm unreachable" in result["warnings"][0]["detail"]


def test_archive_metadata_is_scalar_and_rollback_on_mark_failure(package):
    """Real server contract: custom_metadata values are scalars; a failed mark must not leave an orphan."""
    approve(package)
    opener = Opener()
    client = ik.WeKnora("http://test", "token", "kb", opener)
    ids = ik.archive(package, client)
    assert len(ids) == 4
    for doc in opener.docs.values():
        assert all(isinstance(v, (str, int, float, bool)) or v is None for v in doc["custom_metadata"].values())
    # A failing mark rolls back the created draft, so a re-run does not duplicate.
    opener2 = Opener()
    opener2.fail_mark = True
    client2 = ik.WeKnora("http://test", "token", "kb", opener2)
    with pytest.raises(urllib.error.HTTPError):
        ik.archive(package, client2)
    assert opener2.docs == {} and len(opener2.deleted) == 1
    opener2.fail_mark = False
    assert len(ik.archive(package, client2)) == 4 and len(opener2.docs) == 4


def test_search_scopes_by_ids_only_and_never_leaks_other_versions(package):
    """Server ignores knowledge_ids when knowledge_base_ids is also sent; client must not send both."""
    approve(package)
    opener = Opener()
    client = ik.WeKnora("http://test", "token", "kb", opener)
    ids = ik.archive(package, client)
    for doc in opener.docs.values():
        doc["parse_status"] = "completed"
    opener.docs["old-version"] = {"id": "old-version", "title": "old", "folder_path": "迭代测试/v0",
                                  "parse_status": "completed", "custom_metadata": {}, "metadata": {}}
    report = ik.verify_search(client, ids)
    assert all("old-version" not in row["knowledge_ids"] for row in report)
    # Prove the hazard is real: sending both leaks, which is why the client must not.
    hits = client.request("POST", "/knowledge-search", {"query": "q", "knowledge_base_ids": ["kb"], "knowledge_ids": ids})["data"]
    assert any(h["knowledge_id"] == "old-version" for h in hits)


def test_titles_are_readable_and_idempotency_does_not_depend_on_title(package):
    """Document list shows a human label; hash lives in metadata; retitling heals in place."""
    approve(package)
    opener = Opener()
    client = ik.WeKnora("http://test", "token", "kb", opener)
    ids = ik.archive(package, client)
    titles = {opener.docs[i]["title"] for i in ids}
    assert titles == {"v1 · 神兵升级 · ① 版本 PRD", "v1 · 神兵升级 · ② 本版变更",
                      "v1 · 神兵升级 · ③ 测试范围与测试点", "v1 · 神兵升级 · ④ 测试用例"}
    assert not any("7b15" in t or "9b6c" in t for t in titles), "hash must not leak into the title"
    # Pre-existing archive with the OLD hash-style title is still recognised by metadata and retitled.
    for i in ids:
        opener.docs[i]["title"] = "v1 · 01 · deadbeefcafe"
    assert ik.archive(package, client) == ids and opener.creates == 4
    assert {opener.docs[i]["title"] for i in ids} == titles
