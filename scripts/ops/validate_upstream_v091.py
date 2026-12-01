"""Run bounded regression suites and persist exact commands/results, never deploy."""
import argparse
import hashlib
import json
import os
from pathlib import Path
import subprocess
import time

ROOT = Path(__file__).resolve().parents[2]
OUT = ROOT / "docs/development/upstream-v091-integration/evidence"
PARSER_TESTS = [
    "test_upstream_v091_spreadsheet_types", "test_upstream_v091_docx", "test_source_combining_marks",
    "test_excel_parser", "test_xlsx_rows", "test_xlsx_strings", "test_docx_tables", "test_docx_merge",
    "test_source_locator", "test_source_locator_pdf",
    "test_table_cell_pipes", "test_mhtml_root", "test_markdown_table_fences", "test_html_table_footer",
    "test_mhtml_charset", "test_markdown_image_fences", "test_markdown_image_titles",
    "test_mhtml_implicit_root", "test_markdown_inline_images", "test_markdown_table_util",
    "test_html_parser", "test_mhtml_parser",
    "test_upstream_v091_percent_formats", "test_excel_readonly_merges",
    "test_excel_protected", "test_xlsx_styles_repair",
]


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("suite", choices=["parsers", "go-parsers", "metric", "retrieval"])
    parser.add_argument("--python", default="python")
    parser.add_argument("--go", default="go")
    parser.add_argument("--baseline", help="Immutable baseline commit; expected failures are retained as FAIL")
    parser.add_argument("--output-tag", help="Keep a named receipt without replacing earlier batch evidence")
    args = parser.parse_args()
    if args.suite == "parsers":
        command = [args.python, "-m", "unittest", "-v", *["docreader.tests." + t for t in PARSER_TESTS]]
    elif args.suite == "go-parsers":
        command = [args.go, "test", "-p", "2", "-count=1", "-v",
                   "./internal/infrastructure/chunker", "./internal/infrastructure/docparser"]
    else:
        package = "./internal/application/service" + ("/metric" if args.suite == "metric" else "")
        command = [args.go, "test", "-tags", "sqlite_fts5", "-p", "2", "-count=1", "-v", package]
        if args.suite == "retrieval":
            command += ["-run", "TestSearchHydrates|TestSearchRejectsChunk|TestIsSearchableChunk|"
                        "TestHybridSearchWithRerank|TestKnowledgeBaseSearch|TestResolveEmbedding|"
                        "TestValidateQueryEmbeddingDimension|TestGetQueryEmbedding"]
    if args.baseline:
        baseline = subprocess.check_output(["git", "rev-parse", args.baseline + "^{commit}"], cwd=ROOT).decode().strip()
        scratch = ROOT / ".git/upstream-v091-baseline" / args.suite
        scratch.mkdir(parents=True, exist_ok=True)
        if args.suite == "metric":
            paths = subprocess.check_output(["git", "ls-tree", "-r", "--name-only", baseline,
                                             "internal/application/service/metric"], cwd=ROOT).decode().splitlines()
            for path in paths:
                if path.endswith(".go") and not path.endswith("_test.go"):
                    (scratch / Path(path).name).write_bytes(subprocess.check_output(["git", "show", baseline + ":" + path], cwd=ROOT))
            test = ROOT / "internal/application/service/metric/upstream_baseline_test.go"
            (scratch / test.name).write_bytes(test.read_bytes())
            command = [args.go, "test", "-v", *[str(p) for p in sorted(scratch.glob("*.go"))]]
        elif args.suite == "parsers":
            path = "docreader/parser/excel_parser.py"
            file = scratch / "excel_parser.py"
            file.write_bytes(subprocess.check_output(["git", "show", baseline + ":" + path], cwd=ROOT))
            code = ("import importlib.util,sys,unittest; import docreader.parser.excel_parser; "
                    f"s=importlib.util.spec_from_file_location('docreader.parser.excel_parser',{str(file)!r}); "
                    "m=importlib.util.module_from_spec(s); s.loader.exec_module(m); "
                    "sys.modules[s.name]=m; "
                    "suite=unittest.defaultTestLoader.loadTestsFromName('docreader.tests.test_upstream_v091_spreadsheet_types'); "
                    "r=unittest.TextTestRunner(verbosity=2).run(suite); sys.exit(not r.wasSuccessful())")
            command = [args.python, "-c", code]
        else:
            parser.error("baseline mode currently supports parsers/metric only")
    env = os.environ.copy()
    env["GOTOOLCHAIN"] = "local"
    if os.name == "nt":
        env["CGO_LDFLAGS"] = env.get("CGO_LDFLAGS", "") + " -lssp"
    started = time.time()
    result = subprocess.run(command, cwd=ROOT, env=env, stdout=subprocess.PIPE, stderr=subprocess.STDOUT)
    receipt = {"suite": args.suite, "baseline": args.baseline, "status": "PASS" if result.returncode == 0 else "FAIL",
               "exit_code": result.returncode, "command": command, "duration_seconds": round(time.time() - started, 3),
               "head": subprocess.check_output(["git", "rev-parse", "HEAD"], cwd=ROOT).decode().strip(),
               "output": result.stdout.decode("utf-8", errors="replace"),
               "scope": "local regression only; not CI, live retrieval A/B or production acceptance"}
    if args.suite == "parsers":
        paths = list((ROOT / "docreader/parser").glob("*.py"))
    elif args.suite == "go-parsers":
        paths = list((ROOT / "internal/infrastructure/chunker").glob("*.go"))
        paths += list((ROOT / "internal/infrastructure/docparser").glob("*.go"))
    else:
        paths = list((ROOT / "internal/application/service" / ("metric" if args.suite == "metric" else "")).glob("*.go"))
    receipt["source_sha256"] = {p.relative_to(ROOT).as_posix(): hashlib.sha256(p.read_bytes()).hexdigest() for p in paths}
    OUT.mkdir(parents=True, exist_ok=True)
    suffix = args.output_tag or ("baseline" if args.baseline else "candidate")
    if not suffix or any(char not in "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-_" for char in suffix):
        parser.error("output-tag must contain only letters, digits, hyphens or underscores")
    destination = OUT / f"{args.suite}-{suffix}.json"
    destination.write_text(json.dumps(receipt, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")
    print(json.dumps({"receipt": str(destination), "status": receipt["status"], "exit_code": result.returncode}))
    if result.returncode and not args.baseline:
        raise SystemExit(result.returncode)


if __name__ == "__main__":
    main()
