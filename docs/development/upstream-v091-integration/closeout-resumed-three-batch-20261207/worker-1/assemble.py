"""Render only explicitly completed source reviews; never infer completion."""
import hashlib, json, subprocess
from pathlib import Path

ROOT = Path(__file__).resolve().parents[4]
OUT = Path(__file__).resolve().parent
CACHE = Path('E:/AIData/Codex/knowhub-closeout-final/batch-1')
PIN = '60bbce22544c4e8568d725c63f6fe5d9ea38696d'
UP = '71c32af9273482e0dad013d0e3bea2f4d719516c'

def git(*args):
    return subprocess.check_output(['git', *args], cwd=ROOT)

def tree(ref):
    result = {}
    for row in git('ls-tree', '-rz', ref).split(b'\0'):
        if row:
            meta, path = row.decode().split('\t', 1)
            result[path] = meta.split()[2]
    return result

def write(name, value):
    (OUT / name).write_text(json.dumps(value, ensure_ascii=False, indent=2) + '\n', encoding='utf8')

assigned = json.loads((CACHE / 'unfinished-commits.json').read_text(encoding='utf8'))
assert len(assigned) == 35
notes = json.loads((OUT / 'notes.json').read_text(encoding='utf8'))
local, upstream = tree(PIN), tree(UP)
commits = {}
readme = [
    '# Batch 1 resumed source audit', '',
    f'Local comparison is pinned to `{PIN}`; final upstream is `{UP}`. Worktree HEAD is intentionally not the comparison source.', '',
    'Scope is exactly the 35 entries in the prior batch-1 unfinished list. Previously accepted evidence and other batches are excluded. The original diff cache is reused read-only. Production candidate fefa6157 and subsequent main changes are independent.', '',
    'Only entries with an explicit completed semantic note below count as additionally reviewed. Reading, collection, hash equality, ancestry and overlapping paths never complete an entry. Original diff hashes and Git blob IDs make evidence reproducible; they do not substitute for the behavioral analysis.', '',
    'Source review only. No servers, models, builds, deployments or runtime tests were run. No production source or formal matrix, inventory or review files were edited.', '',
]
for record in assigned:
    sha = record['commit']
    if sha not in notes:
        continue
    note = notes[sha]
    assert note['semantic_review'] == 'REVIEWED'
    raw = (CACHE / record['diff']).read_bytes()
    assert raw == git('show', '--format=', '--no-ext-diff', sha)
    paths = [p for p in git('diff-tree', '--root', '--no-commit-id', '--name-only', '-r', '-z', sha).decode().split('\0') if p]
    refs = sorted({r.rsplit(':', 1)[0] for r in note['source_references']})
    assert all(p in local for p in refs)
    result = dict(note)
    result.update(reviewed_local_sha=PIN, upstream_final_sha=UP,
                  reviewed_upstream_paths=paths,
                  local_blobs={p: local.get(p) for p in sorted(set(paths) | set(refs))},
                  upstream_final_blobs={p: upstream.get(p) for p in sorted(set(paths) | set(refs))},
                  evidence_document='closeout-batch-1-resumed/README.md',
                  validation='SOURCE_SEMANTIC_ONLY;TESTS_NOT_RUN;BUSINESS_NOT_RUN;PRODUCTION_NOT_RUN',
                  validation_evidence=[str(CACHE / record['diff']), 'closeout-batch-1-resumed/README.md'],
                  original_diff=str(CACHE / record['diff']),
                  diff_sha256=hashlib.sha256(raw).hexdigest())
    assert set(p for e in result['source_evidence'] for p in e['covered_changed_paths']) == set(paths)
    commits[sha] = result
    readme += [f"## {record['index']}. {sha} — {note['decision']}", '', record['subject'], '',
               note['difference'], '', note['dependency_review'], '', note['risk'], '',
               'Local references: ' + ', '.join(note['source_references']), '',
               'Read coverage: ' + '; '.join(note['read_ranges']), '']
write('semantic-review-fragment.json', {'commits': commits})
write('completed-commits.json', list(commits))
write('unfinished-commits.json', [r for r in assigned if r['commit'] not in commits])
queue = [q for note in notes.values() for q in note.get('development_queue', [])]
write('development-queue.json', {'reviewed_local_sha': PIN, 'items': queue})
readme.insert(5, f'Additional completed: **{len(commits)} / 35**. Pending: **{35-len(commits)}**. Development queue: **{len(queue)}** items. These are batch-local counts, not a formal total-ledger update.\n')
(OUT / 'README.md').write_text('\n'.join(readme), encoding='utf8')
print(json.dumps({'additional_completed': len(commits), 'pending': 35-len(commits), 'development_queue': len(queue)}))
