"""Render only explicit completed notes; hashes supplement semantic reasoning."""
import collections,hashlib,json,re,subprocess
from pathlib import Path
ROOT=Path('E:/AIData/orca/WeKnora/kh-closeout-audit-3')
OUT=Path(__file__).resolve().parent
OLD=Path('E:/AIData/Codex/knowhub-closeout-native/batch-3')
PATCH=ROOT/'docs/development/upstream-v091-integration/closeout-batch-3/patches'
PIN='bb8431d9c906371b325e2e71038877036375663b'
FINAL='71c32af9273482e0dad013d0e3bea2f4d719516c'
def git(*args):return subprocess.check_output(['git',*args],cwd=ROOT)
def tree(ref):
 result={}
 for raw in git('ls-tree','-r','-z',ref).split(b'\0'):
  if raw:
   meta,path=raw.decode().split('\t',1);result[path]=meta.split()[2]
 return result
def write(name,value):(OUT/name).write_text(json.dumps(value,ensure_ascii=False,indent=2)+'\n',encoding='utf8')
assert git('rev-parse','HEAD').decode().strip()==PIN
notes=json.loads((OUT/'notes.json').read_text(encoding='utf8'))
unfinished=json.loads((OLD/'unfinished-commits.json').read_text(encoding='utf8'))
assigned={r['commit']:r for r in unfinished};assert len(assigned)==30 and set(notes)<=set(assigned)
old=json.loads((OLD/'semantic-reviews.fragment.json').read_text(encoding='utf8'))['commits'];assert not set(notes)&set(old)
local,final=tree(PIN),tree(FINAL);commits={};coverage=[];report=['# Third batch final continuation','',f'Frozen source `{PIN}`. New completed {len(notes)}/30; prior 60 are unchanged and excluded from this delta.','', 'No source/formal matrix/server/model/DB/test/deployment changes. Hashes are provenance only.','']
for sha,n in notes.items():
 assert n['full_original_diff_read'] and all(n[k] for k in ['behavior','final','dependency_review','risk','anchors'])
 raw=(PATCH/(sha+'.patch')).read_bytes();original=git('show','--format=fuller','--find-renames',sha)
 # Captured patches may use identical git text with Windows transport CRLF.
 assert raw.replace(b'\r\n',b'\n')==original.replace(b'\r\n',b'\n'),sha
 paths=git('diff-tree','--root','--no-commit-id','--name-only','-r','-z',sha).decode().strip('\0').split('\0')
 assert set(paths)==set(assigned[sha]['paths'])
 anchors={}
 for anchor in n['anchors']:
  path=anchor.split(':',1)[0];assert path in local,anchor
  content=git('show',PIN+':'+path).decode('utf8')
  symbol=anchor.split(':',1)[1] if ':' in anchor else ''
  if symbol:assert symbol in content,(sha,anchor)
  anchors[path]=local[path]
 evidence=[]
 for path in paths:
  evidence.append({'path':path,'covered_changed_paths':[path],'functions':[],
   'non_function_evidence':'Full original diff reviewed; implementation symbols and moved callers are identified in the commit-level final anchors, without inventing per-path symbols.',
   'upstream_final_behavior':n['behavior'],'local_behavior':n['final'],
   'original_patch':str(PATCH/(sha+'.patch'))})
 review={'decision':n['decision'],'module':n['module'],'semantic_review':'REVIEWED',
  'reviewed_local_sha':PIN,'upstream_final_sha':FINAL,'difference':n['final'],
  'dependency_review':n['dependency_review'],'risk':n['risk'],'validation':'SOURCE_ONLY;TESTS_NOT_RUN;RUNTIME_NOT_RUN;PRODUCTION_NOT_RUN',
  'local_blobs':{**{path:local.get(path) for path in paths},**anchors},
  'upstream_final_blobs':{path:final.get(path) for path in paths},'source_evidence':evidence,
  'evidence_document':'closeout-batch-3-final/module-report.md','validation_evidence':['closeout-batch-3-final/coverage.json'],
  'canonical_original_patch_sha256':hashlib.sha256(raw).hexdigest(),'source_references':n['anchors'],
  'review_provenance':'New bounded full-diff/final-source review. Prior delivered60 not recounted.'}
 commits[sha]=review
 coverage.append({'commit':sha,'changed_paths':paths,'raw_diff_lines':len(raw.splitlines()),'raw_diff_sha256':hashlib.sha256(raw).hexdigest(),'final_anchors':n['anchors'],'complete_semantic_review':True})
 report.extend([f'## {sha} — {n["decision"]}', '',n['behavior'],'',n['final'],'',n['dependency_review'],'','Source: '+ '; '.join(n['anchors']), '', 'Limits: '+n['risk'],''])
write('semantic-review-fragment.json',{'schema_version':1,'source_sha':PIN,'commits':commits})
write('completed-commits.json',list(commits))
write('unfinished-commits.json',[r for sha,r in assigned.items() if sha not in commits])
write('coverage.json',{'source':PIN,'new_completed':len(commits),'remaining':30-len(commits),'records':coverage})
write('validation.json',{'status':'PASS','checks':['exact30 partition','prior60 disjoint','full original diff provenance','final source anchor resolution','explicit semantic notes'],'new_completed':len(commits),'remaining':30-len(commits),'runtime':'NOT_RUN','production':'NOT_RUN'})
write('development-queue.json',{'scope':'New findings only; existing inherited queue remains separate','items':[dict(n['development'],commits=[sha]) for sha,n in notes.items() if n.get('development')]})
(OUT/'module-report.md').write_text('\n'.join(report),encoding='utf8')
print(json.dumps({'new_completed':len(commits),'prior60_unchanged':True,'remaining':30-len(commits),'decisions':dict(collections.Counter(r['decision'] for r in commits.values()))}))
