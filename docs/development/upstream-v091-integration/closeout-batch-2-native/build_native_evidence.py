"""Assemble only hand-authored completed reviews; never infer semantic status."""
import hashlib,json,pathlib,subprocess,shutil
P=pathlib.Path(__file__).resolve().parent
R=pathlib.Path('E:/AIData/orca/WeKnora/kh-closeout-audit-2')
OLD=R/'docs/development/upstream-v091-integration/closeout-batch-2'
SHA='bb8431d9c906371b325e2e71038877036375663b'
def read(p):return json.loads(p.read_text(encoding='utf8'))
def write(name,obj):(P/name).write_text(json.dumps(obj,ensure_ascii=False,indent=2)+'\n',encoding='utf8')
def git(*args):return subprocess.check_output(['git','-C',str(R),*args])
assert git('rev-parse',SHA).decode().strip()==SHA
assigned=read(OLD/'assigned.json')['records']
formal=read(OLD/'semantic-review-fragment.json')
# Frozen committed delivery, rather than worktree's continuation-extended files.
delivered=json.loads(git('show','4dd3216183d25b7050a42562f78a34b788f1afa7:docs/development/upstream-v091-integration/closeout-batch-2/semantic-review-fragment.json'))
assert len(delivered['commits'])==41
notes=read(P/'new-conclusions.json')+[read(P/'security-48-conclusion.json')]+read(P/'preview-docs-conclusions.json')+read(P/'session-settings-conclusions.json')
assert len({n['index'] for n in notes})==len(notes)
tree={}
for line in git('ls-tree','-r',SHA).decode('utf8').splitlines():
 meta,path=line.split('\t',1);tree[path]=meta.split()[2]
sources={};commits={};coverage=[]
(P/'modules').mkdir(exist_ok=True);(P/'diffs').mkdir(exist_ok=True)
for n in notes:
 r=assigned[n['index']-1];commit=r['commit'];assert commit not in delivered['commits']
 olddiff=next((OLD/'diffs').glob(str(n['index']).zfill(2)+'-*'))
 actual=git('show','--format=fuller','--no-ext-diff','--no-renames',commit)
 # Preserve the original review input bytes and verify it really is this Git diff.
 cached=olddiff.read_bytes()
 assert actual.replace(b'\r\n',b'\n').rstrip()==cached.replace(b'\r\n',b'\n').rstrip()
 (P/'diffs'/olddiff.name).write_bytes(actual)
 for path,ranges in n['ranges'].items():
  lines=git('show',SHA+':'+path).decode('utf8').splitlines()
  dst=sources.setdefault(path,{'blob':tree[path],'ranges':{}})
  for start,end in ranges:
   assert start<=len(lines)
   end=min(end,len(lines));dst['ranges'][str(start)+'..'+str(end)]=[str(i)+': '+lines[i-1] for i in range(start,end+1)]
 doc='modules/native-'+str(n['index']).zfill(2)+'.md'
 (P/doc).write_text('# Native continuation '+str(n['index'])+'\n\nFrozen source: '+SHA+'\n\n'+commit+' — '+n['decision']+'\n\n'+n['difference']+'\n\n'+n['dependency_review']+'\n\n'+n['risk']+'\n',encoding='utf8')
 commits[commit]={'decision':n['decision'],'semantic_review':'REVIEWED','reviewed_local_sha':SHA,'upstream_final_sha':'71c32af9273482e0dad013d0e3bea2f4d719516c','reviewed_upstream_paths':r['paths'],'local_blobs':{q:tree[q] for q in n['ranges']},'evidence_document':'closeout-batch-2-native/'+doc,'difference':n['difference'],'dependency_review':n['dependency_review'],'risk':n['risk'],'validation':'SOURCE_REVIEW_ONLY;TESTS_NOT_RUN;BUSINESS_NOT_RUN;PRODUCTION_NOT_RUN','validation_evidence':['closeout-batch-2-native/source-evidence.json','closeout-batch-2-native/diffs/'+olddiff.name]}
 coverage.append({'index':n['index'],'commit':commit,'full_actual_diff_read':True,'diff_lines':len(actual.splitlines()),'diff_sha256':hashlib.sha256(actual).hexdigest(),'final_paths':list(n['ranges']),'decision':n['decision']})
write('semantic-review-fragment.json',{'schema_version':1,'commits':commits})
write('completed-commits.json',list(commits))
write('source-evidence.json',{'reviewed_local_sha':SHA,'files':sources})
write('coverage.json',{'source_sha':SHA,'new_native_completed':len(commits),'records':coverage})
inherited=read(OLD/'continuation-only-fragment.json')
assert len(inherited['commits'])==6 and not(set(inherited['commits'])&set(commits))
write('inherited-six-fragment-not-recounted.json',inherited)
write('unfinished-commits.json',[r for r in assigned if r['commit'] not in delivered['commits'] and r['commit'] not in inherited['commits'] and r['commit'] not in commits])
write('development-queue.json',{'items':[{'commit':assigned[33]['commit'],'decision':'PARTIAL','priority':'LOW','issue':'Final recent-session sidebar dropped fork reveal/scroll watcher; user copy/time/fork navigation preserved. Adapt feedback to visibleRecentSessions/SessionSidebarRow; do not restore obsolete grouped list watcher.','source_evidence':'modules/native-34.md'}],'inherited_partial_queue':'Existing continuation index14 Feishu source_created_at staging gap is preserved in original continuation evidence; not independently recounted here.'})
write('validation.json',{'source_sha':SHA,'native_completed':len(commits),'original_formal_completed_untouched':41,'inherited_six_not_independently_recounted':6,'pending_after_union':90-41-6-len(commits),'original_workspace_mutations':False,'source_diff_identity':'PASS;NOT_SEMANTIC_DECISION_BASIS','server_or_model_calls':False,'tests':'NOT_RUN'})
print(json.dumps({'new_native_completed':len(commits),'inherited_six':6,'pending_after_union':90-41-6-len(commits)}))
