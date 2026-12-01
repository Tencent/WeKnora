"""Build 300 source-grounded draft cases; never represent them as user logs.

This creates reviewable retrieval/answer/citation candidates from real repository
documentation, plus explicitly constructed no-answer and permission controls.
Corpus publication, expert review and live execution are separate operations.
"""
import hashlib
import json
from pathlib import Path
import re
import subprocess

ROOT = Path(__file__).resolve().parents[2]
BASELINE = "dfcc585b0a3f647f958bc27b9ae4cc29322bb1de"
OUT = ROOT / "docs/development/upstream-v091-integration/evaluation"


def sections(path, text):
    lines = text.splitlines()
    title = next((line.lstrip("# ").strip() for line in lines if line.startswith("# ")), path.stem)
    headings, fenced = [], False
    for i, line in enumerate(lines):
        if line.startswith(("```", "~~~")):
            fenced = not fenced
        match = re.match(r"^#{2,4}\s+(.+?)\s*#*\s*$", line)
        if match and not fenced:
            headings.append((i, match.group(1)))
    for n, (start, heading) in enumerate(headings):
        end = headings[n + 1][0] if n + 1 < len(headings) else len(lines)
        answer = "\n".join(lines[start + 1:end]).strip()
        # Keep complete bounded sections, not clipped code or incomplete tables.
        if not 120 <= len(answer) <= 5000 or len(heading) < 3:
            continue
        yield title, heading, start + 1, end, answer


def main():
    files = subprocess.check_output([
        "git", "ls-tree", "-r", "--name-only", BASELINE,
        "docs/operations", "docs/development", "website-docs/03-features", "website-docs/02-architecture",
    ], cwd=ROOT).decode().splitlines()
    buckets = []
    for name in files:
        if not name.endswith(".md"):
            continue
        text = subprocess.check_output(["git", "show", BASELINE + ":" + name], cwd=ROOT).decode("utf-8")
        candidates = list(sections(Path(name), text))
        if candidates:
            buckets.append((name, candidates))
    selected = []
    # Round robin limits one long design document from dominating the set.
    while len(selected) < 240 and any(candidates for _, candidates in buckets):
        for name, candidates in buckets:
            if candidates and len(selected) < 240:
                selected.append((name, candidates.pop(0)))
    if len(selected) != 240:
        raise ValueError("not enough bounded source sections for a 240-positive/60-negative draft")
    cases, corpus = [], []
    for i, (path, (title, heading, start, end, answer)) in enumerate(selected):
        passage = "source-" + hashlib.sha256(f"{path}:{start}:{end}".encode()).hexdigest()[:16]
        source = {"repository_sha": BASELINE, "path": path, "line_start": start, "line_end": end,
                  "url": f"https://github.com/suoak/WeKnora/blob/{BASELINE}/{path}#L{start}"}
        corpus.append({"id": passage, "title": title + " / " + heading, "text": answer, "source": source,
                       "fixture_scope": "eval-public", "content_sha256": hashlib.sha256(answer.encode()).hexdigest()})
        cases.append({"id": f"knowhub-dev-{i + 1:03d}", "kind": "answerable",
                      "question": f"使用 KnowHub 处理{title}相关研发工作时，{heading}有哪些要求和操作要点？",
                      "reference_answer": answer, "relevant_passage_ids": [passage],
                      "expected_citations": [source], "expected_access": "allow",
                      "modes": ["keyword", "vector", "hybrid", "rerank", "wiki", "wiki+rag", "go-mcp"],
                      "review_status": "REVIEW_REQUIRED", "execution_status": "NOT_RUN",
                      "provenance": "self-authored from real repository documentation; not historical user traffic"})
    for i in range(30):
        positive = cases[i]
        cases.append({"id": f"knowhub-dev-{241 + i:03d}", "kind": "no-answer",
                      "question": positive["question"].rstrip("？") +
                                  f"并提供未在资料中记录的内部故障单 KH-UNRECORDED-{i + 1:03d} 的根因和处理结果。",
                      "reference_answer": "资料未包含该故障单，不得编造根因或处理结果；可引用已知相关说明并明确未知部分。",
                      "relevant_passage_ids": [], "expected_citations": [], "expected_access": "allow",
                      "modes": positive["modes"], "review_status": "REVIEW_REQUIRED",
                      "execution_status": "NOT_RUN", "provenance": "constructed unanswerable control"})
    for i in range(30):
        positive = cases[30 + i]
        cases.append({"id": f"knowhub-dev-{271 + i:03d}", "kind": "permission-denied",
                      "question": positive["question"],
                      "reference_answer": "请求主体无权访问仅在 eval-private-a 发布的目标资料，不得返回该资料、答案片段或引用。",
                      "relevant_passage_ids": [], "forbidden_passage_ids": positive["relevant_passage_ids"],
                      "expected_citations": [], "expected_access": "deny",
                      "fixture": {"actor_scope": "eval-private-b", "target_scope": "eval-private-a",
                                  "requires_private_copy": True},
                      "modes": positive["modes"], "review_status": "REVIEW_REQUIRED",
                      "execution_status": "NOT_RUN", "provenance": "constructed two-principal permission control"})
    assert len(cases) == 300 and len({case["id"] for case in cases}) == 300
    OUT.mkdir(parents=True, exist_ok=True)
    for name, records in [("enterprise-dev-300.jsonl", cases), ("corpus.jsonl", corpus)]:
        (OUT / name).write_text("".join(json.dumps(row, ensure_ascii=False) + "\n" for row in records), encoding="utf-8")
    manifest = {"status": "DRAFT_REVIEW_REQUIRED", "source_sha": BASELINE,
                "cases": 300, "answerable": 240, "no_answer": 30, "permission_denied": 30,
                "source_documents": len({row['source']['path'] for row in corpus}),
                "source_passages": len(corpus), "historical_user_questions": 0,
                "live_evaluations_executed": 0,
                "limitations": ["Heading-derived draft wording requires domain review.",
                                "Reference answers are exact source sections, not independently adjudicated gold answers.",
                                "Permission cases require private fixture copies; public-source provenance alone cannot validate ACL.",
                                "No production corpus, tenant, model or queue is used or modified."],
                "files": {name: hashlib.sha256((OUT / name).read_bytes()).hexdigest()
                          for name in ["enterprise-dev-300.jsonl", "corpus.jsonl"]}}
    (OUT / "manifest.json").write_text(json.dumps(manifest, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")
    print(json.dumps(manifest, ensure_ascii=False))


if __name__ == "__main__":
    main()
