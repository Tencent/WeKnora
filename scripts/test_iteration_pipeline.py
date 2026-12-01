import json
import re
import subprocess
import sys
from pathlib import Path

import pytest

SCRIPTS = Path(__file__).parent
ROOT = SCRIPTS.parent
REPOS = Path.home() / "GitHub"
SPEC = ROOT / "docs/reference/iteration-testing-v1/iteration.yaml"


def run(*args, ok=True):
    result = subprocess.run([sys.executable, *map(str, args)], capture_output=True, text=True)
    if ok:
        assert result.returncode == 0, result.stderr
    else:
        assert result.returncode != 0
    return result


@pytest.fixture(scope="module")
def original(tmp_path_factory):
    package = tmp_path_factory.mktemp("pipeline-original") / "package"
    run(SCRIPTS / "iteration_evidence.py", SPEC, "--repos-root", REPOS, "--out", package)
    run(SCRIPTS / "iteration_pipeline.py", package, "--out", package)
    return package


def load_documents(package):
    model = json.loads((package / "trace.json").read_text())
    docs = {name: (package / name).read_text() for name in
            ("01-version-prd.md", "02-changes.md", "03-test-impact.md", "04-test-cases.md")}
    return model, docs


def test_real_sample_trace_and_conditional_71(original):
    model, docs = load_documents(original)
    assert model["predicate"] == "false"
    assert model["mode"] == "explicit-input-degraded"
    case = docs["04-test-cases.md"].split("### TC-SB-001\n")[1].split("### TC-SB-002")[0]
    assert "71_10007" in case and "71_10026" in docs["01-version-prd.md"]
    assert "ConditionNotEnough" in case and "id=13 不变" in case and "材料仍为 300 个" in case
    for prefix, collection in (("REQ", model["requirements"]), ("CHG", model["changes"]),
                               ("TP", model["points"]), ("TC", model["cases"])):
        assert len({item["id"] for item in collection}) == len(collection)
        assert {f"{prefix}-SB-{i:03d}" for i in range(1, len(collection) + 1)} == {item["id"] for item in collection}
    assert len(model["cases"]) == 3 and len(model["pending"]) == 1
    assert docs["03-test-impact.md"].index("## 受影响的测试范围") < docs["03-test-impact.md"].index("## 测试点")
    for path in re.findall(r"\]\((evidence/[^)]+)\)", docs["01-version-prd.md"]):
        assert (original / path).is_file(), path


def test_predicate_change_changes_cases(original, tmp_path):
    changed = tmp_path / "changed"
    run(SCRIPTS / "iteration_evidence.py", SPEC, "--repos-root", REPOS, "--out", changed)
    package = json.loads((changed / "change-package.json").read_text())
    target = changed / package["sources"]["backend"]["files"][1]["head"]["artifact"]
    source = target.read_text()
    assert "func checkTianMingTaiNode" in source
    target.write_text(source.replace("return false", "return true"))
    run(SCRIPTS / "iteration_pipeline.py", changed, "--out", changed)
    control, control_docs = load_documents(changed)
    _, original_docs = load_documents(original)
    assert control["predicate"] == "true"
    assert "ConditionNotEnough" in original_docs["04-test-cases.md"]
    assert "ConditionNotEnough" not in control_docs["04-test-cases.md"]
    assert "操作成功" in control_docs["04-test-cases.md"] and "ConditionNotEnough" not in control_docs["04-test-cases.md"]
    assert len(control["cases"]) == 3 and len(control["pending"]) == 1
    assert "TC-XM-" not in control_docs["04-test-cases.md"]  # capability registry keeps outputs separated


def test_changed_condition_changes_test_data(original, tmp_path):
    changed = tmp_path / "condition-change"
    run(SCRIPTS / "iteration_evidence.py", SPEC, "--repos-root", REPOS, "--out", changed)
    package = json.loads((changed / "change-package.json").read_text())
    target = changed / package["sources"]["config"]["files"][0]["head"]["artifact"]
    rows = json.loads(target.read_text())
    for row in rows:
        if row["id"] == 13:
            row["condition"] = "71_19999"
            row["consume"] = "2_999999_7"
    target.write_text(json.dumps(rows, ensure_ascii=False))
    run(SCRIPTS / "iteration_pipeline.py", changed, "--out", changed)
    model, docs = load_documents(changed)
    assert "71_19999" in docs["04-test-cases.md"] and "999999" in docs["04-test-cases.md"]
    assert "71_19999" in docs["01-version-prd.md"]
    assert model["cases"][0]["expected"].endswith("材料仍为 107 个")


def test_unproven_source_stops_generation(original, tmp_path):
    changed = tmp_path / "unproven"
    run(SCRIPTS / "iteration_evidence.py", SPEC, "--repos-root", REPOS, "--out", changed)
    package = json.loads((changed / "change-package.json").read_text())
    target = changed / package["sources"]["backend"]["files"][0]["head"]["artifact"]
    target.write_text(target.read_text().replace("IsMoreConditionMet(conf.Condition)", "UnknownCheck(conf.Condition)"))
    result = run(SCRIPTS / "iteration_pipeline.py", changed, "--out", changed, ok=False)
    assert "cannot prove" in result.stderr
    assert not (changed / "04-test-cases.md").exists()


def test_missing_prd_evidence_stops_generation(original, tmp_path):
    changed = tmp_path / "missing-prd"
    run(SCRIPTS / "iteration_evidence.py", SPEC, "--repos-root", REPOS, "--out", changed)
    package = json.loads((changed / "change-package.json").read_text())
    target = changed / package["prd_sources"][0]["head"]["artifact"]
    target.write_text("# unrelated planning note\n")
    result = run(SCRIPTS / "iteration_pipeline.py", changed, "--out", changed, ok=False)
    assert "planning evidence" in result.stderr
    assert not (changed / "01-version-prd.md").exists()


def test_reviewed_baseline_and_conflict_are_visible(original, tmp_path):
    import shutil
    package = json.loads((original / "change-package.json").read_text())
    source_hash = package["sources"]["backend"]["files"][0]["head"]["sha256"]
    baseline = tmp_path / "baseline"
    shutil.copytree(original, baseline)
    manifest = json.loads((baseline / "input-manifest.json").read_text())
    manifest["reviewed_baseline"] = {
        "iteration_id": "previous-reviewed", "decision_status": "reviewed", "case_status": "reviewed",
        "sources": {role: {"head": "previous-head"} for role in ("frontend", "backend", "config")},
        "capability_source_hash": source_hash, "decisions": [], "cases": [],
    }
    (baseline / "input-manifest.json").write_text(json.dumps(manifest))
    run(SCRIPTS / "iteration_pipeline.py", baseline, "--out", baseline)
    model, docs = load_documents(baseline)
    assert model["mode"] == "baseline-available" and model["baseline_conflict"] == []
    assert all(p["baseline_decision"] == "review" and p["baseline_source"] == "previous-reviewed" for p in model["points"])
    assert "降级" not in docs["02-changes.md"]
    manifest["reviewed_baseline"]["capability_source_hash"] = "not-the-frozen-source"
    (baseline / "input-manifest.json").write_text(json.dumps(manifest))
    run(SCRIPTS / "iteration_pipeline.py", baseline, "--out", baseline)
    model, _ = load_documents(baseline)
    assert len(model["baseline_conflict"]) == 1
    assert any("指纹" in p["text"] for p in model["pending"])


def test_invalid_or_unreviewed_baseline_is_rejected(original, tmp_path):
    import shutil
    baseline = tmp_path / "invalid-baseline"
    shutil.copytree(original, baseline)
    manifest = json.loads((baseline / "input-manifest.json").read_text())
    manifest["reviewed_baseline"] = {"iteration_id": "previous", "sources": {"frontend": {"head": "x"}, "backend": {"head": "y"}, "config": {"head": "z"}}}
    (baseline / "input-manifest.json").write_text(json.dumps(manifest))
    result = run(SCRIPTS / "iteration_pipeline.py", baseline, "--out", baseline, ok=False)
    assert "must be reviewed" in result.stderr


def test_second_real_capability_uses_same_entry(original, tmp_path):
    """xuemai (composite key, config export lacks 71_ rows) must flow through the same generator."""
    spec = ROOT / "docs/reference/iteration-testing-v1/iteration-xuemai.yaml"
    package = tmp_path / "xuemai"
    run(SCRIPTS / "iteration_evidence.py", spec, "--repos-root", REPOS, "--out", package)
    run(SCRIPTS / "iteration_pipeline.py", package, "--out", package)
    model, docs = load_documents(package)
    assert model["capability"] == "xuemai" and model["predicate"] == "false"
    assert {c["id"] for c in model["cases"]} == {"TC-XM-001"} and model["cases"][0]["point"] == "TP-XM-002"
    assert "id=1000001/level=0 → id=1000001/level=1" in model["cases"][0]["expected"]
    points = {p["id"]: p for p in model["points"]}
    assert points["TP-XM-001"]["decision"] == "review"  # config export has no 71_ row: cannot assert rejection
    assert len(model["pending"]) == 1 and "42 行" in model["pending"][0]["text"]
    assert "SB-" not in docs["04-test-cases.md"] and "SB-" not in docs["01-version-prd.md"]
    shenbing, _ = load_documents(original)
    assert shenbing["capability"] == "shenbing" and len(shenbing["cases"]) == 3


def test_config_record_diff_is_available_to_generator(tmp_path):
    spec = ROOT / "docs/reference/iteration-testing-v1/iteration-xuemai.yaml"
    package = tmp_path / "xuemai-diff"
    run(SCRIPTS / "iteration_evidence.py", spec, "--repos-root", REPOS, "--out", package)
    evidence = json.loads((package / "change-package.json").read_text())
    diff = evidence["sources"]["config"]["files"][0]["record_diff"]
    # Config export is byte-identical base->head; the 71_ rows live only in the client copy.
    assert diff["key"] == ["id", "level"] and diff["old_rows"] == diff["new_rows"] == 252
    assert diff["added"] == diff["removed"] == diff["modified"] == 0
    copy = evidence["sources"]["frontend"]["files"][2]
    client = json.loads((package / copy["head"]["artifact"]).read_text())
    assert sum(1 for r in client if str(r.get("condition", "")).startswith("71_")) == 42


def test_generated_package_validates_for_both_capabilities(original, tmp_path):
    sys.path.insert(0, str(SCRIPTS))
    import iteration_knowledge as ik
    ik.validate_package(original)
    spec = ROOT / "docs/reference/iteration-testing-v1/iteration-xuemai.yaml"
    package = tmp_path / "xuemai-validate"
    run(SCRIPTS / "iteration_evidence.py", spec, "--repos-root", REPOS, "--out", package)
    run(SCRIPTS / "iteration_pipeline.py", package, "--out", package)
    model, _ = ik.validate_package(package)
    assert model["capability_prefix"] == "XM" and {c["id"] for c in model["cases"]} == {"TC-XM-001"}
