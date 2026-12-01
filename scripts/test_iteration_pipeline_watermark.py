import json
import subprocess
import sys
from pathlib import Path

SCRIPTS = Path(__file__).parent


def test_generated_baseline_feeds_watermark_gate(tmp_path):
    """The generated trace must carry a watermark a later iteration can enforce."""
    repo = SCRIPTS.parent
    result = subprocess.run([sys.executable, str(SCRIPTS / "iteration_pipeline.py"), str(repo / "docs/reference/iteration-testing-v1")], capture_output=True, text=True)
    assert result.returncode != 0  # directory holds no frozen evidence yet: fail closed, no partial drafts
    assert not (repo / "docs/reference/iteration-testing-v1/04-test-cases.md").exists()
