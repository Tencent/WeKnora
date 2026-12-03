import hashlib
import json
import subprocess
import sys
import threading
import urllib.error
import urllib.request
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path

import pytest

SCRIPTS = Path(__file__).parent
REPOS = Path.home() / "GitHub"
SPEC = SCRIPTS.parent / "docs/reference/iteration-testing-v1/iteration.yaml"


def run(*args):
    result = subprocess.run([sys.executable, *map(str, args)], capture_output=True, text=True)
    assert result.returncode == 0, result.stderr
    return result


class IsolatedWeKnora(BaseHTTPRequestHandler):
    docs = {}

    def log_message(self, *args):
        pass

    def reply(self, data, status=200):
        body = json.dumps({"success": True, "data": data}, ensure_ascii=False).encode()
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def do_GET(self):
        if self.path.startswith("/api/v1/knowledge-bases/kb/knowledge?"):
            self.reply(list(self.docs.values()))
        elif self.path.startswith("/api/v1/knowledge/"):
            self.reply(self.docs[self.path.rsplit("/", 1)[1]])

    def do_POST(self):
        body = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
        if self.path == "/api/v1/knowledge-bases/kb/knowledge/manual":
            kid = f"k{len(self.docs) + 1}"
            self.docs[kid] = {"id": kid, "title": body["title"], "parse_status": "draft", "folder_path": "",
                              "custom_metadata": {}, "metadata": {"content": body["content"], "status": body["status"]}}
            self.reply(self.docs[kid])
        elif self.path == "/api/v1/knowledge/folder":
            for kid in body["knowledge_ids"]:
                self.docs[kid]["folder_path"] = body["folder_path"]
            self.reply({"moved_count": len(body["knowledge_ids"])})
        elif self.path == "/api/v1/knowledge-search":
            hits = [{"knowledge_id": kid, "content": "REQ-SB-001 TP-SB-001 wf_dhxx config:DictShenBingUpgrade"}
                    for kid in body["knowledge_ids"] if self.docs[kid]["parse_status"] == "completed"]
            self.reply(hits)

    def do_PUT(self):
        body = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
        doc = self.docs[self.path.rsplit("/", 1)[1]]
        if "custom_metadata" in body:
            doc["custom_metadata"] = body["custom_metadata"]
        elif "title" in body and "content" not in body:
            doc["title"] = body["title"]
        else:
            doc["title"], doc["metadata"]["content"] = body["title"], body["content"]
            doc["parse_status"] = "completed" if body["status"] == "publish" else "draft"
        self.reply(doc)


@pytest.fixture
def server():
    IsolatedWeKnora.docs = {}
    httpd = ThreadingHTTPServer(("127.0.0.1", 0), IsolatedWeKnora)
    thread = threading.Thread(target=httpd.serve_forever, daemon=True)
    thread.start()
    yield f"http://127.0.0.1:{httpd.server_port}"
    httpd.shutdown()
    thread.join()
    httpd.server_close()


def approve(package, iteration="2026-11-24-shenbing-sample"):
    names = ("01-version-prd.md", "02-changes.md", "03-test-impact.md", "04-test-cases.md")
    model = json.loads((package / "trace.json").read_text())
    (package / "review.json").write_text(json.dumps({
        "status": "approved", "iteration_id": iteration, "approver": "isolated-test-reviewer",
        "artifacts": {name: hashlib.sha256((package / name).read_bytes()).hexdigest() for name in names},
        "decisions": [{"point": item["point"], "verdict": "deferred", "note": "isolated fixture: cross-client expectation stays open"}
                      for item in model.get("pending", []) if item.get("point")],
    }))


def test_real_sample_through_review_archive_and_filtered_search(tmp_path, server):
    package = tmp_path / "package"
    run(SCRIPTS / "iteration_evidence.py", SPEC, "--repos-root", REPOS, "--out", package)
    run(SCRIPTS / "iteration_pipeline.py", package, "--out", package)
    run(SCRIPTS / "iteration_knowledge.py", package, "--action", "validate")
    before = len(IsolatedWeKnora.docs)
    denied = subprocess.run([sys.executable, str(SCRIPTS / "iteration_knowledge.py"), str(package), "--base-url", server,
                             "--kb-id", "kb", "--token", "test", "--action", "archive"], capture_output=True, text=True)
    assert denied.returncode != 0 and len(IsolatedWeKnora.docs) == before
    approve(package)
    args = [SCRIPTS / "iteration_knowledge.py", package, "--base-url", server, "--kb-id", "kb", "--token", "test"]
    first = json.loads(run(*args, "--action", "archive").stdout)
    second = json.loads(run(*args, "--action", "archive").stdout)
    assert first["ids"] == second["ids"] and len(IsolatedWeKnora.docs) == 4
    denied_search = subprocess.run([sys.executable, *map(str, args), "--action", "search"], capture_output=True, text=True)
    assert denied_search.returncode != 0 and "no current-version" in denied_search.stderr
    for doc in IsolatedWeKnora.docs.values():
        doc["parse_status"] = "completed"
    completed = json.loads(run(*args, "--action", "search").stdout)
    assert len(completed["search"]) == 5 and all(row["hits"] > 0 for row in completed["search"])
    for doc in IsolatedWeKnora.docs.values():
        assert doc["folder_path"] == "迭代测试/2026-11-24-shenbing-sample"
        assert doc["metadata"]["content"] == (package / doc["custom_metadata"]["artifact"]).read_text()
    IsolatedWeKnora.docs["old"] = {"id": "old", "title": "old", "folder_path": "迭代测试/v0", "parse_status": "completed", "custom_metadata": {}, "metadata": {}}
    assert all("old" not in row["knowledge_ids"] for row in json.loads(run(*args, "--action", "search").stdout)["search"])


def test_publication_requires_authorization_and_preserves_reviewed_body(tmp_path, server):
    package = tmp_path / "package"
    run(SCRIPTS / "iteration_evidence.py", SPEC, "--repos-root", REPOS, "--out", package)
    run(SCRIPTS / "iteration_pipeline.py", package, "--out", package)
    approve(package)
    args = [SCRIPTS / "iteration_knowledge.py", package, "--base-url", server, "--kb-id", "kb", "--token", "test"]
    archived = json.loads(run(*args, "--action", "archive").stdout)
    denied = subprocess.run([sys.executable, *map(str, args), "--action", "publish"], capture_output=True, text=True)
    assert denied.returncode != 0 and "authorization" in denied.stderr
    assert all(doc["parse_status"] == "draft" for doc in IsolatedWeKnora.docs.values())
    published = json.loads(run(*args, "--action", "publish", "--publish-approved").stdout)
    assert published["published"][:4] == sorted(archived["ids"]) and len(published["published"]) == 5
    for kid in archived["ids"] + [published["published"][-1]]:
        doc = IsolatedWeKnora.docs[kid]
        assert doc["parse_status"] == "completed"
        if doc["custom_metadata"]["document_type"] == "iteration":
            assert doc["metadata"]["content"] == (package / doc["custom_metadata"]["artifact"]).read_text()
    again = json.loads(run(*args, "--action", "publish", "--publish-approved").stdout)
    assert again["published"] == published["published"] and len(IsolatedWeKnora.docs) == 5
    baseline = json.loads(run(*args, "--action", "baseline").stdout)
    assert baseline["baseline"]["iteration_id"] == "2026-11-24-shenbing-sample"
    assert baseline["baseline"]["sources"]["backend"]["head"] == json.loads((package / "input-manifest.json").read_text())["sources"]["backend"]["head"]
    report = json.loads(run(*args, "--action", "search").stdout)
    assert len(report["search"]) == 5 and all(row["hits"] > 0 for row in report["search"])


def test_watermark_cannot_move_backwards_or_split(tmp_path, server):
    package = tmp_path / "package"
    run(SCRIPTS / "iteration_evidence.py", SPEC, "--repos-root", REPOS, "--out", package)
    run(SCRIPTS / "iteration_pipeline.py", package, "--out", package)
    approve(package)
    args = [SCRIPTS / "iteration_knowledge.py", package, "--base-url", server, "--kb-id", "kb", "--token", "test"]
    run(*args, "--action", "archive")
    run(*args, "--action", "publish", "--publish-approved")
    baseline_doc = next(d for d in IsolatedWeKnora.docs.values() if d["custom_metadata"].get("document_type") == "iteration-manifest")
    saved = json.loads(baseline_doc["metadata"]["content"])
    assert all(case["decision"] == "add" for case in saved["cases"]) and saved["previous_iteration"] is None
    # A new iteration with an older backend head must not advance the watermark.
    manifest = json.loads((package / "input-manifest.json").read_text())
    manifest["iteration_id"] = "older-iteration"
    manifest["sources"]["backend"]["head"] = "14185920a7593cb38be73d689c49c89df4383ee5"
    (package / "input-manifest.json").write_text(json.dumps(manifest))
    run(SCRIPTS / "iteration_pipeline.py", package, "--out", package)
    approve(package, "older-iteration")
    older_args = [SCRIPTS / "iteration_knowledge.py", package, "--base-url", server, "--kb-id", "kb", "--token", "test"]
    run(*older_args, "--action", "archive")
    result = subprocess.run([sys.executable, *map(str, older_args), "--action", "publish", "--publish-approved"], capture_output=True, text=True)
    assert result.returncode != 0, result.stdout
    assert "watermark" in result.stderr.lower()
    latest = json.loads(run(*older_args, "--action", "baseline").stdout)
    assert latest["baseline"]["iteration_id"] == "2026-11-24-shenbing-sample"


def test_baseline_readback_feeds_next_iteration_decision(tmp_path, server):
    package = tmp_path / "package"
    run(SCRIPTS / "iteration_evidence.py", SPEC, "--repos-root", REPOS, "--out", package)
    run(SCRIPTS / "iteration_pipeline.py", package, "--out", package)
    approve(package)
    args = [SCRIPTS / "iteration_knowledge.py", package, "--base-url", server, "--kb-id", "kb", "--token", "test"]
    run(*args, "--action", "archive")
    run(*args, "--action", "publish", "--publish-approved")
    baseline = json.loads(run(*args, "--action", "baseline").stdout)
    saved = baseline["baseline"]
    assert saved["decision_status"] == "reviewed" and saved["case_status"] == "reviewed"
    assert len(saved["cases"]) == 3 and all(c["decision"] == "add" for c in saved["cases"])
    assert [d["verdict"] for d in saved["decisions"]] == ["deferred"] and saved["decisions"][0]["iteration"] == saved["iteration_id"]
    assert set(saved["sources"]) == {"frontend", "backend", "config"}
    # Simulate the next iteration consuming this baseline: same heads, regenerated drafts.
    manifest = json.loads((package / "input-manifest.json").read_text())
    manifest["reviewed_baseline"] = {k: v for k, v in saved.items() if k != "cases"} | {"cases": saved["cases"]}
    manifest["iteration_id"] = "next-iteration"
    (package / "input-manifest.json").write_text(json.dumps(manifest))
    for role in manifest["sources"]:
        manifest["sources"][role]["head"] = manifest["sources"][role]["head"] + "-next"
    (package / "input-manifest.json").write_text(json.dumps(manifest))
    run(SCRIPTS / "iteration_pipeline.py", package, "--out", package)
    model = json.loads((package / "trace.json").read_text())
    assert model["mode"] == "baseline-available"
    assert all(p["baseline_decision"] == "review" and p["baseline_source"] == "2026-11-24-shenbing-sample" for p in model["points"])


def test_publish_wait_async_indexing_then_five_question_search(tmp_path, server):
    """Async indexing: docs are 'processing' first; --wait must poll to completed before searching."""
    package = tmp_path / "package"
    run(SCRIPTS / "iteration_evidence.py", SPEC, "--repos-root", REPOS, "--out", package)
    run(SCRIPTS / "iteration_pipeline.py", package, "--out", package)
    approve(package)
    args = [SCRIPTS / "iteration_knowledge.py", package, "--base-url", server, "--kb-id", "kb", "--token", "test"]
    run(*args, "--action", "archive")
    run(*args, "--action", "publish", "--publish-approved")
    # Simulate a real asynchronous worker: everything is still processing right after publish.
    for doc in IsolatedWeKnora.docs.values():
        doc["parse_status"] = "processing"
    too_early = subprocess.run([sys.executable, *map(str, args), "--action", "search", "--wait", "--wait-timeout", "1"], capture_output=True, text=True)
    assert too_early.returncode != 0 and "did not complete" in too_early.stderr
    for doc in IsolatedWeKnora.docs.values():
        doc["parse_status"] = "completed"
    report = json.loads(run(*args, "--action", "search", "--wait").stdout)
    assert len(report["search"]) == 5 and all(r["hits"] > 0 for r in report["search"])
    assert {i for r in report["search"] for i in r["knowledge_ids"]} <= set(report["ids"])
