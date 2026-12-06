"""Append only conclusions authored after full diff/final source review."""
import collections,copy,hashlib,json,subprocess
from pathlib import Path
ROOT=Path('E:/AIData/orca/WeKnora/kh-closeout-audit-2')
OUT=Path(__file__).resolve().parent
OLD=ROOT/'docs/development/upstream-v091-integration/closeout-batch-2'
NATIVE=Path('E:/AIData/Codex/knowhub-closeout-native/batch-2')
PIN='bb8431d9c906371b325e2e71038877036375663b'
FINAL='71c32af9273482e0dad013d0e3bea2f4d719516c'
def read(path):return json.loads(path.read_text(encoding='utf8'))
def write(name,v):(OUT/name).write_text(json.dumps(v,ensure_ascii=False,indent=2)+'\n',encoding='utf8')
def git(*args):return subprocess.check_output(['git',*args],cwd=ROOT)
def tree(ref):
 result={}
 for x in git('ls-tree','-r','-z',ref).split(b'\0'):
  if x:
   meta,path=x.decode().split('\t',1);result[path]=meta.split()[2]
 return result
local=tree(PIN);upstream=tree(FINAL)
def main():
 notes=read(OUT/'conclusions.json')
 inherited=read(NATIVE/'inherited-six-fragment-not-recounted.json')['commits']
 assigned=read(OLD/'assigned.json')
 if isinstance(assigned,dict):assigned=assigned.get('records',assigned.get('commits',assigned.get('assigned')))
 bysha={r['commit']:r for r in assigned}
 formal=set(read(OLD/'completed-commits.json'))
 # This old completion file contains the six continuation rows as well;
 # the immutable formally integrated set is the first delivery at 4dd3216.
 formal=set(json.loads(git('show','4dd3216:docs/development/upstream-v091-integration/closeout-batch-2/completed-commits.json')))
 previous=set(read(NATIVE/'semantic-review-fragment.json')['commits'])
 records={};coverage=[];queue=[]
 for sha,note in notes.items():
  assert sha in bysha and sha not in formal and sha not in previous
  raw=git('show','--format=fuller','--no-ext-diff','--no-renames',sha)
  paths=[x.decode() for x in git('diff-tree','--root','--no-commit-id','--name-only','-r','-z',sha).split(b'\0') if x]
  if sha in inherited:r=copy.deepcopy(inherited[sha])
  else:r={'decision':note['decision'],'reviewed_local_sha':PIN,'upstream_final_sha':FINAL,'semantic_review':'REVIEWED','reviewed_upstream_paths':paths,'difference':note['difference'],'dependency_review':note['dependency_review'],'risk':note['risk'],'validation':'SOURCE_SEMANTIC_REVIEW_ONLY;TESTS_NOT_RUN;BUSINESS_NOT_RUN;PRODUCTION_NOT_RUN','local_blobs':{p:local.get(p) for p in note['local_paths']}}
  assert all(local.get(p)==v for p,v in r['local_blobs'].items())
  r['decision']=note.get('decision',r['decision'])
  for key in ['difference','dependency_review','risk']:
   if note.get(key):r[key]=note[key]
  r['independent_reverification']=note['reverification']
  r['source_references']=note['references']
  r['local_blobs'].update({p:local.get(p) for p in note.get('local_paths',[])})
  r['upstream_final_blobs']={p:upstream.get(p) for p in paths}
  r['evidence_document']='closeout-batch-2-final/module-report.md'
  r['validation_evidence']=['closeout-batch-2-final/coverage.json','closeout-batch-2-final/diffs/'+sha+'.diff']
  r['review_origin']='Independent full-diff and final caller/boundary review in this final continuation; not inferred from inherited completion status.'
  (OUT/'diffs').mkdir(exist_ok=True);(OUT/'diffs'/ (sha+'.diff')).write_bytes(raw)
  records[sha]=r
  coverage.append({'commit':sha,'original_paths':paths,'full_original_diff_reviewed':True,'diff_sha256':hashlib.sha256(raw).hexdigest(),'diff_bytes':len(raw),'decision':r['decision'],'final_references':note['references']})
  if note.get('development'):queue.append({'commit':sha,**note['development']})
 remaining=[r for sha,r in bysha.items() if sha not in formal|previous|set(records)]
 assert len(bysha)==90 and len(formal)==41 and len(previous)==11
 write('semantic-review-fragment.json',{'schema_version':1,'source_sha':PIN,'commits':records})
 write('completed-commits.json',list(records));write('unfinished-commits.json',remaining)
 write('coverage.json',{'source_sha':PIN,'records':coverage});write('development-queue.json',queue)
 write('validation.json',{'source_sha':PIN,'new_completed':len(records),'remaining':len(remaining),'prior_formal41_not_recounted':True,'prior_native11_not_recounted':True,'inherited_six_reverified':sorted(set(records)&set(inherited)),'decisions':dict(collections.Counter(r['decision'] for r in records.values())),'source_bindings':'PASS','runtime':'NOT_RUN','original_workspace_modified':False})
 report=['# Batch 2 final continuation\n',f'Frozen source `{PIN}`. This continuation actually reviewed **{len(records)}** additional commits; **{len(remaining)}** remain unfinished. Prior formal 41 and native 11 are excluded from additions. No runtime tests, servers, model API, migration, deployment or production edits.\n']
 for sha,r in records.items():
  report += [f'## {sha} — {r["decision"]}\n',r['difference']+'\n',r['dependency_review']+'\n',r['independent_reverification']+'\n','Limits: '+r['risk']+'\n','Final source: '+', '.join(r['source_references'])+'\n',f'Original full diff: [diffs/{sha}.diff](diffs/{sha}.diff).\n']
 (OUT/'module-report.md').write_text('\n'.join(report),encoding='utf8')
 print(json.dumps({'new_completed':len(records),'remaining':len(remaining),'source_only':True}))
if __name__=='__main__':main()
