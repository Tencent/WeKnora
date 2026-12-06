"""Render explicit completed semantic notes only; raw patches never imply completion."""
import collections,hashlib,json,re,subprocess
from pathlib import Path
ROOT=Path('E:/AIData/orca/WeKnora/kh-closeout-audit-1');OUT=Path(__file__).resolve().parent
PIN='bb8431d9c906371b325e2e71038877036375663b';FINAL='71c32af9273482e0dad013d0e3bea2f4d719516c'
assignment=json.loads((OUT/'assignment.json').read_text(encoding='utf8'))['records']
notes=json.loads((OUT/'notes.json').read_text(encoding='utf8'))
old=set(json.loads(Path('E:/AIData/Codex/knowhub-closeout-native/batch-1/completed-commits.json').read_text(encoding='utf8')))
def git(*args):return subprocess.check_output(['git',*args],cwd=ROOT)
assert git('rev-parse','HEAD').decode().strip()==PIN
def tree(ref):
 result={}
 for raw in git('ls-tree','-r','-z',ref).split(b'\0'):
  if raw:
   meta,path=raw.decode().split('\t',1);result[path]=meta.split()[2]
 return result
local=tree(PIN);upstream=tree(FINAL);commits={};coverage=[];md=['# Remaining batch 1 semantic review','',f'Fixed source `{PIN}`. Only explicit notes below are completed; old50 are excluded. No runtime, model, server or production operations.','']
for record in assignment:
 index=str(record['index']);sha=record['commit']
 if index not in notes:continue
 assert sha not in old
 note=notes[index];assert all(note[k] for k in ['difference','dependency_review','risk','source_references','read_ranges'])
 paths=git('diff-tree','--root','--no-commit-id','--name-only','-r','-z',sha).decode().split('\0');paths=[p for p in paths if p]
 refs={x.rsplit(':',1)[0] for x in note['source_references']}
 assert all(p in local for p in refs),(sha,refs-set(local))
 patch=OUT/record['diff'];raw=patch.read_bytes();assert raw==git('show','--format=','--no-ext-diff',sha)
 review={k:note[k] for k in ['decision','module','difference','dependency_review','risk']}
 review.update(reviewed_local_sha=PIN,upstream_final_sha=FINAL,semantic_review='REVIEWED',reviewed_upstream_paths=paths,local_blobs={p:local.get(p) for p in sorted(refs)},upstream_final_blobs={p:upstream.get(p) for p in paths},evidence_document='closeout-final-batch-1/module-report.md',validation='SOURCE_SEMANTIC_ONLY;TESTS_NOT_RUN;BUSINESS_NOT_RUN;PRODUCTION_NOT_RUN',validation_evidence=['closeout-final-batch-1/'+record['diff'],'closeout-final-batch-1/coverage.json'],source_references=note['source_references'],source_evidence=[{'path':paths[0],'covered_changed_paths':paths,'functions':[],'non_function_evidence':'Complete original patch and module/caller chain recorded explicitly; no invented symbol coverage. '+note['dependency_review'],'upstream_final_behavior':note['difference'],'local_behavior':note['difference']}],read_ranges=note['read_ranges'],repair_chain=note.get('chain',[]),diff_sha256=hashlib.sha256(raw).hexdigest())
 commits[sha]=review;coverage.append({'index':record['index'],'commit':sha,'diff':record['diff'],'diff_lines':record['diff_lines'],'diff_sha256':review['diff_sha256'],'changed_paths':paths,'read_ranges':note['read_ranges']})
 md.extend([f"## {record['index']}. {sha} — {note['decision']}",'',record['subject'],'',note['difference'],'',note['dependency_review'],'',note['risk'],'','Source: '+', '.join(note['source_references']),''])
def write(name,v):(OUT/name).write_text(json.dumps(v,ensure_ascii=False,indent=2)+'\n',encoding='utf8')
write('semantic-review-fragment.json',{'commits':commits});write('completed-commits.json',list(commits));write('coverage.json',{'source':PIN,'records':coverage});write('unfinished-commits.json',[r for r in assignment if r['commit'] not in commits]);write('accounting.json',{'prior50_untouched':True,'new_completed':len(commits),'remaining_of40':40-len(commits),'cumulative_batch':50+len(commits),'decisions':dict(collections.Counter(r['decision'] for r in commits.values())),'no_runtime_tests':True,'no_servers':True})
(OUT/'module-report.md').write_text('\n'.join(md),encoding='utf8')
print(json.dumps({'new_completed':len(commits),'remaining':40-len(commits)}))
