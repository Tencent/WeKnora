"""Run real Markdown modules without importing unrelated optional Office engines."""

import argparse
import json
from pathlib import Path
import sys
import types
import unittest


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--baseline", action="store_true")
    parser.add_argument("--full-dependencies", action="store_true")
    args = parser.parse_args()
    root = Path(__file__).resolve().parents[2]
    sys.path.insert(0, str(root))
    previous = sys.modules.get("docreader.parser")
    package = types.ModuleType("docreader.parser")
    package.__path__ = [str(root / "docreader/parser")]
    if not args.full_dependencies:
        sys.modules["docreader.parser"] = package
    try:
        names = ["docreader.tests.test_markdown_original_source"]
        if not args.baseline:
            names += [
                "docreader.tests.test_markdown_image_fences",
                "docreader.tests.test_markdown_table_fences",
                "docreader.tests.test_markdown_image_titles",
            ]
            if args.full_dependencies:
                names.append("docreader.tests.test_markdown_inline_images")
        suite = unittest.defaultTestLoader.loadTestsFromNames(names)
        result = unittest.TextTestRunner(verbosity=2).run(suite)
        skipped = len(result.skipped)
        proof = {
            "tests_run": result.testsRun,
            "failures": [test.id() for test, _ in result.failures],
            "errors": [test.id() for test, _ in result.errors],
            "skipped": skipped,
            "optional_package_initialization_only": (
                "REAL_LOCKED_DEPENDENCIES" if args.full_dependencies
                else "BYPASSED_NO_SUBJECT_OR_DEPENDENCY_MOCKS"
            ),
            "full_docreader_service": "NOT_RUN",
        }
        print(json.dumps(proof))
        if args.baseline:
            assert result.testsRun == 4 and len(result.failures) == 6, proof
            assert not result.errors and not skipped, proof
        else:
            assert result.wasSuccessful() and not skipped, proof
    finally:
        if previous is None:
            sys.modules.pop("docreader.parser", None)
        else:
            sys.modules["docreader.parser"] = previous


if __name__ == "__main__":
    main()
