import hashlib
import json
import subprocess
import sys
from pathlib import Path

SCRIPT = Path(__file__).with_name("iteration_evidence.py")
SCRIPTS = Path(__file__).parent


def git(repo, *args):
    return subprocess.check_output(["git", "-C", str(repo), *args]).strip().decode()


def test_collects_pinned_evidence(tmp_path):
    repos = tmp_path / "repos"
    repos.mkdir()
    for role in ("frontend", "backend", "config"):
        repo = repos / role
        repo.mkdir()
        git(repo, "init", "-q")
        git(repo, "config", "user.name", "test")
        git(repo, "config", "user.email", "test@example.invalid")
        git(repo, "commit", "--allow-empty", "-qm", "base")
        (repo / "rule").write_text(role)
        (repo / "excluded").write_text("not an input")
        git(repo, "add", ".")
        git(repo, "commit", "-qm", "head")
        (repo / "rule").write_text("dirty")
    sources = {
        role: {"repo": role, "base": "HEAD~1", "head": "HEAD", "paths": ["rule"]}
        for role in ("frontend", "backend", "config")
    }
    sources["config"]["base"] = None
    spec = tmp_path / "iteration.yaml"
    spec.write_text(json.dumps({
        "project": "example", "iteration_id": "v1", "sources": sources,
        "prd_sources": [{"source": "backend", "path": "rule", "base": "HEAD~1", "head": "HEAD"}],
        "consumer_copies": [{"source": "frontend", "path": "rule", "config_path": "rule"}],
    }))
    out = tmp_path / "out"
    cmd = [sys.executable, SCRIPT, spec, "--repos-root", repos, "--out", out]
    subprocess.run(cmd, check=True)
    manifest = json.loads((out / "input-manifest.json").read_text())
    evidence = json.loads((out / "change-package.json").read_text())
    assert manifest["sources"]["backend"]["head"] == git(repos / "backend", "rev-parse", "HEAD")
    assert evidence["sources"]["config"]["comparison"] == "unavailable"
    assert evidence["sources"]["config"]["files"][0]["base_state"] == "unknown"
    files = evidence["sources"]["frontend"]["files"]
    assert [f["path"] for f in files] == ["rule"]
    assert files[0]["base_state"] == "absent"
    assert (out / files[0]["head"]["artifact"]).read_text() == "frontend"
    assert files[0]["head"]["sha256"] == hashlib.sha256(b"frontend").hexdigest()
    assert len(evidence["prd_sources"]) == 1
    assert evidence["alignment_checks"][0]["status"] == "different_bytes"
    assert subprocess.run(cmd, capture_output=True).returncode != 0
    assert (out / files[0]["head"]["artifact"]).read_text() == "frontend"


def test_record_diff_uses_registered_key_and_refuses_unproven_keys():
    sys.path.insert(0, str(SCRIPTS.parent))
    import iteration_evidence as ev
    before = [{"id": 1, "level": 0, "v": "a"}, {"id": 1, "level": 1, "v": "b"}]
    after = [{"id": 1, "level": 0, "v": "a"}, {"id": 1, "level": 1, "v": "c"}, {"id": 2, "level": 0, "v": "d"}]
    d = ev.record_diff(before, after, "x/DictXuemaiShengXing.json")
    assert d["key"] == ["id", "level"] and d["added"] == 1 and d["modified"] == 1 and d["removed"] == 0
    assert d["ids_preview"]["modified"] == ["1/1"] and d["changes_preview"][0]["fields"] == ["v"]
    # Single 'id' is not registered for this table: must not silently dedupe 252->42.
    unknown = ev.record_diff(before, after, "x/DictUnknown.json")
    assert unknown["record_comparison"].startswith("UNVERIFIED") and "key" not in unknown
    # A registered key that is not unique in the data is refused, not guessed.
    dup = ev.record_diff([{"id": 1, "level": 0}, {"id": 1, "level": 0}], after, "x/DictXuemaiShengXing.json")
    assert "not unique" in dup["record_comparison"] and "added" not in dup
