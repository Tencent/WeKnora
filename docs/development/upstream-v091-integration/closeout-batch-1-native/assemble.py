"""Assemble only explicit completed source-review notes; never infer semantic coverage."""
import collections
import copy
import functools
import hashlib
import json
from pathlib import Path
import shutil
import subprocess

OUT = Path(__file__).resolve().parent
REPO = Path('E:/AIData/orca/WeKnora/kh-closeout-audit-1')
OLD = REPO / 'docs/development/upstream-v091-integration/closeout-batch-1'
SOURCE = 'bb8431d9c906371b325e2e71038877036375663b'
BASELINE = '221065525c6b3f67de36816db59d1f97eaf30b7a'
UPSTREAM = '71c32af9273482e0dad013d0e3bea2f4d719516c'

def read(p):
    return json.loads(p.read_text(encoding='utf8'))

def write(name, obj):
    (OUT / name).write_text(json.dumps(obj, ensure_ascii=False, indent=2) + '\n', encoding='utf8')

@functools.lru_cache(maxsize=4096)
def git(*args):
    return subprocess.check_output(['git', '--no-optional-locks', '-C', str(REPO), *args])

assert git('rev-parse', 'HEAD').decode().strip() == SOURCE
records = read(OLD / 'input.json')['records']
old = read(OUT / 'inherited-semantic-review-fragment.json')['commits']
completed_old = read(OLD / 'completed-commits.json')['commits']
assert len(records) == 90 and len(old) == 35 and set(old) == set(completed_old)
for sha, note in old.items():
    assert note['reviewed_local_sha'] == SOURCE
    assert note['semantic_review'] == 'REVIEWED'
    assert note['decision'] in ('ALREADY_PRESENT', 'PARTIAL')
    assert note['difference'] and note['dependency_review'] and note['risk']
    assert set(note['reviewed_upstream_paths']) == set(next(r for r in records if r['commit'] == sha)['paths'])

new = read(OUT / 'notes.json')
new.update(read(OUT / 'continuation-notes.json'))
# The original patch's extension half was removed from this repository.
# This is an explicitly reviewed PARTIAL disposition, not proof of external parity.
new['34']['decision'] = 'PARTIAL'
new['34']['difference'] = new['34']['difference'].replace('DEFER', 'PARTIAL')
new['34']['risk'] = 'PARTIAL is reviewed repository scope only: handoff UI exists, extension capture parity is unverified outside this repository. Exact external source/packaged-extension inspection remains a separate follow-up; do not restore old patches blindly. No runtime tests run.'
assert not {records[int(i)-1]['commit'] for i in new}.intersection(old)
commits = copy.deepcopy(old)
for sha, note in commits.items():
    note['review_provenance'] = 'Inherited completed full-diff/final-source review; assignment, note completeness and source binding rechecked here. Not presented as 35 new reviews or blanket independent runtime revalidation.'
for index, note in new.items():
    r = records[int(index)-1]
    commits[r['commit']] = {
        **note,
        'reviewed_local_sha': SOURCE,
        'upstream_final_sha': UPSTREAM,
        'historical_inventory_baseline': BASELINE,
        'semantic_review': 'REVIEWED',
        'reviewed_upstream_paths': r['paths'],
        'validation': 'SOURCE_SEMANTIC_REVIEW_ONLY;TESTS_NOT_RUN;BUSINESS_NOT_RUN;PRODUCTION_NOT_RUN',
        'review_provenance': 'Original diff and final behavior/call boundaries independently read in native continuation; six inherited draft notes reconciled, including corrected final README scope.',
        'revalidates_historical_972': False,
    }

output_refs = set()
reference_checks = []
for sha, note in commits.items():
    assert sha in {r['commit'] for r in records}
    for ref in note['source_references']:
        path, line = ref.rsplit(':', 1)
        raw = git('show', SOURCE + ':' + path)
        assert 0 < int(line) <= len(raw.splitlines()), ref
        output_refs.add(path)
        reference_checks.append({'commit': sha, 'reference': ref, 'exists_at_pinned_source': True,
                                 'reference_check_is_semantic_proof': False})
    evidence = 'diffs/' + sha + '.diff'
    target = OUT / evidence
    target.parent.mkdir(exist_ok=True)
    origin = OLD / evidence
    if target.exists():
        assert target.read_bytes() == origin.read_bytes()
    else:
        shutil.copyfile(origin, target)
    note['evidence_document'] = 'closeout-batch-1/module-report.md'
    note['validation_evidence'] = ['closeout-batch-1/' + evidence, 'closeout-batch-1/coverage.json']
    note['diff_sha256'] = hashlib.sha256(origin.read_bytes()).hexdigest()
    note['local_blobs'] = {p: git('rev-parse', SOURCE + ':' + p).decode().strip() for p in {ref.rsplit(':', 1)[0] for ref in note['source_references']}}
    note['coverage_basis'] = 'Explicit per-commit difference/dependency/risk note and final-source references; diff hashes and source bindings are supplementary, never semantic decisions.'

coverage = read(OUT / 'inherited-coverage.json')['records']
pending = []
for row in coverage:
    sha = row['commit']
    row['semantic_status'] = 'REVIEWED' if sha in commits else 'PENDING'
    row['counts_as_new_review'] = sha in commits
    if sha in commits:
        row.update(decision=commits[sha]['decision'], module=commits[sha]['module'], source_references=commits[sha]['source_references'])
        row.pop('pending_reason', None)
    else:
        reason = 'Full original diff and final implementation/caller/security review not yet completed. No coverage inferred from path overlap, ancestry, hashes or other commits.'
        row['pending_reason'] = reason
        pending.append({'index': row['index'], 'commit': sha, 'subject': row['subject'], 'reason': reason})

assert len(commits) + len(pending) == 90
other_overlap = []
for number in (2, 3):
    other_path = Path(f'E:/AIData/orca/WeKnora/kh-closeout-audit-{number}/docs/development/upstream-v091-integration/closeout-batch-{number}/input.json')
    if not other_path.exists():
        other_path = Path(f'C:/Users/admin/AppData/Local/Temp/knowhub-20261206-closeout/audit-{number}.json')
    other_records = read(other_path)['records']
    overlap = set(r['commit'] for r in records) & set(r['commit'] for r in other_records)
    assert not overlap
    other_overlap.append({'batch': number, 'overlap': []})

summary = {'source_sha': SOURCE, 'historical_inventory_baseline': BASELINE, 'upstream_final_sha': UPSTREAM,
           'assigned': 90, 'completed': len(commits), 'pending': len(pending),
           'inherited_completed': 35, 'continuation_new_completed': len(new),
           'decisions': dict(collections.Counter(x['decision'] for x in commits.values())),
           'full_batch_complete': len(commits) == 90, 'historical_original853_queue_changed': False,
           'historical_review_count_unchanged_by_this_artifact': 972,
           'cross_batch_mutual_exclusion': other_overlap,
           'validation': 'Readonly source audit. No test server, model, build, runtime, DB or deployment operations.'}
write('semantic-review-fragment.json', {'schema_version': 1, 'batch': 'closeout-batch-1', 'summary': summary, 'commits': commits})
write('completed-commits.json', {'source_sha': SOURCE, 'commits': list(commits)})
write('unfinished-commits.json', {'source_sha': SOURCE, 'records': pending})
write('coverage.json', {'summary': summary, 'records': coverage})
write('accounting.json', summary)
queue = read(OUT / 'inherited-development-queue.json')['items']
queue.extend([
    {'id': 'Q2', 'source_commit': records[52]['commit'], 'decision': 'PARTIAL', 'priority': 'high',
     'title': 'Scope successful protected-file blob caches to authenticated context and clear on identity transitions',
     'source_sha': SOURCE, 'introduced_in_this_release': False,
     'production_to_candidate_paths_unchanged': ['frontend/src/utils/security.ts', 'frontend/src/utils/protectedFileAccess.ts', 'frontend/src/stores/auth.ts'],
     'baseline_production': 'dfcc585b0a3f647f958bc27b9ae4cc29322bb1de', 'candidate': 'fefa6157039d22cc9e4eb0e5d3624c2ef07908eb',
     'evidence': ['frontend/src/utils/security.ts:215', 'frontend/src/utils/security.ts:582', 'frontend/src/utils/security.ts:705', 'frontend/src/stores/auth.ts:20', 'frontend/src/stores/auth.ts:461', 'frontend/src/components/UserMenu.vue:464'],
     'trigger': 'Load source successfully under A; retain SPA document while sharing is withdrawn or tenant/account switches; render otherwise accessible Markdown containing the identical storage source. Source-only cache provides the previous blob/card before a new authorization check; non-raster cards do not enter image hydration.',
     'expected': 'Scope success-cache rendering and preview-card reuse to current authorization context; invalidate and revoke old object URLs on principal/tenant/embed transitions; do not let late inflight responses repopulate a retired context. Preserve bounded completion retry and stable rendering.',
     'future_validation': 'Deterministic successful fetch then scope/token/tenant/logout transition for both raster and non-raster; subsequent denied GET must not reveal old blob in new scope. Also assert existing successful completion recovery and embed credentials remain correct. Browser acceptance required; static finding alone is not a server authorization bypass.',
     'implementation_status': 'NOT_STARTED; source finding only; release owner informed existing-production scope'},
    {'id': 'Q3', 'source_commit': records[33]['commit'], 'decision': 'PARTIAL', 'priority': 'normal',
     'title': 'Verify overlay capture semantics in pinned official BrowserSkill 0.3.1',
     'source_sha': SOURCE, 'evidence': ['scripts/browserskill-release.json:1', 'frontend/src/views/chat/components/BrowserTaskPreview.vue:19'],
     'trigger': 'The handoff UI is present but vendored screenshot overlay patch was removed by a89a5a2c in favor of official extension source da6bf4eed2dd7256567e152df8c903c87f6598c3.',
     'expected': 'Inspect exact external extension source or packaged artifact and verify repeated UI-preview captures keep overlays stable while agent screenshots retain suppression; retain task ownership/document revision checks.',
     'future_validation': 'Read pinned task-preview/capture implementation and run bounded local extension/browser acceptance; do not restore removed patches merely on absent paths.',
     'implementation_status': 'NOT_STARTED; external source/runtime acceptance not performed'}
])
write('development-queue.json', {'source_sha': SOURCE, 'items': queue})
lines = ['# Closeout batch 1 source review continuation', '',
         f'Pinned source `{SOURCE}`; actual reviewed coverage **{len(commits)}/90**, **{len(pending)} pending**.', '',
         '35 prior completed notes are preserved with explicit provenance and verified assignment/source bindings. '
         f'{len(new)} additional dispositions were independently reconciled against original diffs and final behavior. '
         'The existing 972 matrix and production source were not changed. No tests, model calls, servers or deployments were run.', '',
         'PARTIAL is an audited feature gap, never a claim that implementation/runtime acceptance passed. '
         'The browser extension half and successful blob-cache scope gap remain explicit follow-ups. '
         'The latter already exists at production dfcc585b; the frozen candidate does not introduce it.', '']
for i, r in enumerate(records, 1):
    if r['commit'] not in commits:
        continue
    n = commits[r['commit']]
    lines += [f"## {i}. {r['commit']} — {r['subject']}", '', f"**{n['decision']}** · {n['module']}", '', n['difference'], '',
              'Final caller/boundary: ' + n['dependency_review'], '', 'Limit: ' + n['risk'], '',
              'Final source: ' + ', '.join('`' + x + '`' for x in n['source_references']), '',
              '[Original full diff](diffs/' + r['commit'] + '.diff).', '']
lines += ['## Pending (zero credit)', ''] + [f"- {r['index']}. `{r['commit']}`: {r['subject']}" for r in pending]
(OUT / 'module-report.md').write_text('\n'.join(lines) + '\n', encoding='utf8')
write('structural-validation.json', {'status': 'PASS', 'source': SOURCE, 'completed': len(commits), 'pending': len(pending),
      'explicit_notes_only': True, 'cross_batch_overlap': [], 'pinned_source_reference_checks': len(reference_checks),
      'reference_checks_are_not_semantic_completion': True, 'tests_run': False, 'production_changes': False,
      'corrected_inherited_note': '85: final README condensed by 87; exact Seatbelt wording no longer present',
      'historical35_repeated_as_new': False})
print(json.dumps(summary))
