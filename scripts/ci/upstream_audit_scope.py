"""Skip only the complete Go suite for narrowly bounded audit documents."""
import json
import os
from pathlib import Path
import re
import subprocess


AUDIT_DOCUMENT = re.compile(
    r"docs/development/upstream-v091-integration/(?:"
    r"[0-9]{2,3}-[a-z0-9-]+\.md|"
    r"(?:commit-inventory|semantic-reviews|interval-source-diffs)\.json|"
    r"evidence/[a-z0-9._-]+\.json)"
)
COMMIT = re.compile(r"[0-9a-fA-F]{40}")


def audit_documents_only(paths):
    return bool(paths) and all(AUDIT_DOCUMENT.fullmatch(p) for p in paths)


def classify(base, head, repo=Path('.')):
    if any(not COMMIT.fullmatch(s or '') or s == '0' * 40 for s in (base, head)):
        return False, 'missing_or_invalid_commit'
    try:
        # Disabling rename detection keeps the deleted executable path visible
        # when a code file is moved into an otherwise allowed document path.
        raw = subprocess.check_output(
            ['git', 'diff', '--no-ext-diff', '--no-textconv', '--no-renames',
             '--name-only', '-z', base, head], cwd=repo, stderr=subprocess.PIPE,
            timeout=30,
        )
        paths = raw.decode('utf8').split('\0')
        if paths[-1] == '':
            paths.pop()
    except (OSError, subprocess.SubprocessError, UnicodeError):
        return False, 'history_unavailable'
    only_docs = audit_documents_only(paths)
    return only_docs, 'audit_documents_only' if only_docs else 'runtime_or_unknown_changes'


if __name__ == '__main__':
    only_docs, reason = classify(os.getenv('AUDIT_SCOPE_BASE'), os.getenv('AUDIT_SCOPE_HEAD'))
    run_backend = not only_docs
    with Path(os.environ['GITHUB_OUTPUT']).open('a', encoding='utf8') as output:
        output.write('run_backend=' + str(run_backend).lower() + '\n')
    print(json.dumps({'run_complete_backend': run_backend, 'reason': reason}))
