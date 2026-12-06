"""Render only inherited materialized reviews plus explicitly completed continuations."""
import collections
import copy
import hashlib
import json
from pathlib import Path
import runpy
import subprocess

OUT = Path(__file__).resolve().parent
REPO = Path('E:/AIData/orca/WeKnora/kh-closeout-audit-3')
OLD = REPO / 'docs/development/upstream-v091-integration/closeout-batch-3'
SOURCE = 'bb8431d9c906371b325e2e71038877036375663b'
def read(path): return json.loads(path.read_text(encoding='utf8'))
def write(name, value): (OUT/name).write_text(json.dumps(value, ensure_ascii=False, indent=2)+'\n', encoding='utf8')
def git(*args): return subprocess.check_output(['git',*args],cwd=REPO)
assert git('rev-parse','HEAD').decode().strip()==SOURCE
assignment = read(OLD/'assignment.json')
fragment = copy.deepcopy(read(OLD/'semantic-reviews.fragment.json'))
original = set(fragment['commits'])
assert len(original)==53
coverage = read(OLD/'coverage.json')
cov = {r['commit']:r for r in coverage}
notes = runpy.run_path(str(OUT/'review_notes.py'))['REVIEWS']
continuations = read(OUT/'continuation-notes.json')
assert len({r['prefix'] for r in continuations})==len(continuations)
current = {line.split('\t',1)[1]:line.split('\t',1)[0].split()[2] for line in git('ls-tree','-r',SOURCE).decode().splitlines()}
for note in continuations:
    matches=[r for r in assignment['records'] if r['commit'].startswith(note['prefix'])]
    assert len(matches)==1
    item=matches[0]; sha=item['commit']; paths=cov[sha]['actual_changed_paths']
    assert sha not in fragment['commits']
    parent=git('rev-parse',sha+'^').decode().strip()
    def blobs(ref): return {line.split('\t',1)[1]:line.split('\t',1)[0].split()[2] for line in git('ls-tree','-r',ref).decode().splitlines()}
    prior=blobs(parent); upstream=blobs(sha)
    anchors={}
    for anchor in note['anchors']:
        path,_,symbol=anchor.partition(':')
        assert path in current, anchor
        text=git('show',SOURCE+':'+path).decode('utf8')
        lines=[i for i,line in enumerate(text.splitlines(),1) if symbol and symbol in line]
        assert not symbol or lines, anchor
        anchors[anchor]={'path':path,'blob':current[path],'lines':lines,'command':'git show '+SOURCE+':'+path}
    complete={'commit':sha,'parent':parent,'local':SOURCE,'decision':note['decision'],'source_scope':'Complete original diff, including tests/docs; purpose-specific final implementations and active callers. Source only, no runtime certification.','behavior':note['behavior'],'differences':note['final'],'dependencies':note['anchors'],'risk':note['risk'],'runtime':'NOT_RUN','chain':note['chain']}
    digest=hashlib.sha256(json.dumps(complete,ensure_ascii=False,sort_keys=True).encode()).hexdigest()
    deps=sorted({a.partition(':')[0] for a in note['anchors']}-set(paths))
    fragment['commits'][sha]={'decision':note['decision'],'upstream_prs':item.get('prs',[]),'reviewed_local_sha':SOURCE,'historical_inventory_baseline':fragment['historical_inventory_baseline'],'original_parent_sha':parent,'original_commit_paths':paths,'original_parent_blobs':{p:prior.get(p) for p in paths},'original_blobs':{p:upstream.get(p) for p in paths},'local_blobs':{p:current.get(p) for p in paths},'source_evidence':[{'path':p,'covered_changed_paths':[p],'original_patch':str(OLD/'patches'/(sha+'.patch')),'source_note_sha256':digest,'local_behavior':note['final'],'non_function_evidence':note['behavior']} for p in paths],'final_source_anchor_locations':anchors,'difference':note['final'],'dependency_review':'Purpose-specific callers and boundary chain: '+'; '.join(note['anchors']),'dependency_bindings':{p:current.get(p) for p in deps},'risk':note['risk'],'validation':'SOURCE_ONLY_RUNTIME_NOT_RUN','configuration_migration_review':'No migration introduced in original patch; no configuration or database changes performed.','complete_source_note':complete,'canonical_original_patch_sha256':cov[sha]['patch_sha256'],'baseline_reconfirmation':'New bounded review at bb8431d9; original 972 unchanged.','evidence_document':'closeout-batch-3/continuation-report.md','status':'REVIEWED_SOURCE_ONLY','independent_new_semantic_review_count':1,'first_public_original_coverage_count':1,'recovered_private_review_count':0}
done=set(fragment['commits'])
pending=[{'commit':r['commit'],'subject':r['subject'],'paths':cov[r['commit']]['actual_changed_paths'],'reason':'Incomplete semantic continuation; inherited unrendered note alone does not qualify.'} for r in assignment['records'] if r['commit'] not in done]
for sha,row in fragment['commits'].items():
    patch=OLD/'patches'/(sha+'.patch')
    assert hashlib.sha256(patch.read_bytes()).hexdigest()==row['canonical_original_patch_sha256']
    assert set(row['original_commit_paths'])==set(cov[sha]['actual_changed_paths'])
    for evidence in row['source_evidence']: evidence['original_patch']=str(patch)
write('semantic-reviews.fragment.json',fragment)
write('completed-commits.json',[r['commit'] for r in assignment['records'] if r['commit'] in done])
write('unfinished-commits.json',pending)
write('reconciliation.json',{'source_sha':SOURCE,'assignment':90,'old_handoff':49,'old_materialized_fragment':53,'inherited_notes':len(notes),'original_unrendered_notes':[n['prefix'] for n in notes if not any(k.startswith(n['prefix']) for k in original)],'unrendered_notes_excluded':[n['prefix'] for n in notes if not any(k.startswith(n['prefix']) for k in done)],'inherited_materialized_records_retained':53,'new_complete_continuations':len(continuations),'eligible_total':len(done),'unfinished':len(pending),'decisions':dict(collections.Counter(r['decision'] for r in fragment['commits'].values())),'runtime':'NOT_RUN','formal_matrix_modified':False,'note':'Inherited 53 source reviews retain their authorship. They are not 53 new reviews by this continuation agent. Unrendered notes are excluded until complete original diff and final source verification by this continuation.'})
write('validation.json',{'source_pin':'PASS','assignment_partition':'PASS' if len(done)+len(pending)==90 else 'FAIL','original_diff_hashes_and_changed_path_sets':'PASS','new_final_anchor_resolution':'PASS','runtime':'NOT_RUN','source_files_modified':False,'formal_matrix_modified':False})
report=['# Batch 3 continuation: '+str(len(done))+'/90 eligible source records\n\n',
        'Frozen source: `'+SOURCE+'`. No production source, formal inventory/matrix, server, database or model API was changed or executed. No commit, PR or deployment was created.\n\n',
        'Count reconciliation: inherited HANDOFF=49, materialized fragment/completed=53, handwritten notes=58. The five unrendered notes were excluded until independently reading their complete original text diffs (binary icon additions by path/size metadata), final implementations and relevant callers/boundaries. The continuation completed those five and two additional commits. Therefore the deliverable retains 53 inherited records and adds seven verified continuations: 60 eligible, 30 unfinished. Inherited 53 records retain prior authorship; they are not 53 new reviews in this continuation.\n\n',
        'The original 53 detailed module notes remain at `'+str(OLD/'module-report.md')+'`; original patches remain in that directory\'s `patches/` without a second copy. Absolute patch pointers in the native fragment resolve there. The coordinator can copy/rebase those pointers when publishing the batch. The historical inventory baseline remains separate from the frozen review SHA.\n\n',
        'The inherited development queue has three findings: deletion-queue probe failure propagation, atomic document source-generation ownership, conditional memory derived-vector synchronization. No fix is implemented by this audit. No additional proven development gap was added by the seven continuations.\n\n',
        'Three inherited source anchors deliberately have no symbol/line location: `scripts/dev.sh:case CMD` is a loose textual case-dispatch locator, and the deleted root `package-lock.json` and `docs/code-slimming-audit.md` are explicitly explained absences. These do not imply successful runtime checks. All continuation anchors resolve to the frozen tree.\n\n',
        'Validation checks source pin, exact assignment partition, canonical original patch provenance, original changed-path coverage and final anchors. Provenance hashes supplement semantic notes and are not used as the equivalence conclusion. Product tests, PostgreSQL, browser, race, model calls and deployments: **NOT_RUN**.\n\n']
for n in continuations:
    sha=next(r['commit'] for r in assignment['records'] if r['commit'].startswith(n['prefix']))
    report.extend(['## '+sha+' — '+n['decision']+'\n\n', n['behavior']+'\n\n',n['final']+'\n\n','Source: '+'; '.join(n['anchors'])+'.\n\n','Limits: '+n['risk']+'\n\n'])
report.append('## Unfinished — do not count\n\n')
report.extend('- `'+r['commit']+'` '+r['subject']+'\n' for r in pending)
(OUT/'continuation-report.md').write_text(''.join(report),encoding='utf8')
print(json.dumps({'eligible':len(done),'new':len(continuations),'pending':len(pending)}))
