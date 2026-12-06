"""Read-only Git evidence helpers; all generated files stay beside this script."""
import hashlib,json,re,subprocess,sys
from pathlib import Path
OUT=Path(__file__).resolve().parent
ROOT=OUT.parents[3]
PIN='60bbce22544c4e8568d725c63f6fe5d9ea38696d'
FINAL='71c32af9273482e0dad013d0e3bea2f4d719516c'
SCOPE=Path('E:/AIData/orca/WeKnora/kh-closeout-coordination/docs/development/upstream-v091-integration/closeout-coordinator-retrieval-editor-parser/batch-2-remaining-after-review.json')
ORIGINAL=Path('E:/AIData/Codex/knowhub-closeout-final/batch-2/unfinished-commits.json')
DIFFS=OUT.parent/'closeout-batch-2/diffs'
def read(p):return json.loads(p.read_text(encoding='utf-8'))
def write(p,v):p.write_text(json.dumps(v,ensure_ascii=False,indent=2)+'\n',encoding='utf-8')
def git(*args):return subprocess.check_output(['git',*args],cwd=ROOT)
def tree(ref):
    result={}
    for row in git('ls-tree','-r','-z',ref).split(b'\0'):
        if row:
            meta,path=row.decode('utf-8').split('\t',1);result[path]=meta.split()[2]
    return result
def build():
    scope=read(SCOPE);original=read(ORIGINAL);notes=read(OUT/'notes.json')
    assert len(scope)==18 and len(original)==29
    local,upstream=tree(PIN),tree(FINAL)
    records={}
    for sha,n in notes.items():
        assert sha in {x['commit'] for x in scope}
        paths=[p.decode('utf-8') for p in git('diff-tree','--root','--no-commit-id','--name-only','-r','-z',sha).split(b'\0') if p]
        diff=next(DIFFS.glob('*'+sha+'*.diff'))
        initial=tree(sha)
        records[sha]={**n,'semantic_review':'REVIEWED','reviewed_local_sha':PIN,'upstream_final_sha':FINAL,'reviewed_upstream_paths':paths,'original_commit_blobs':{p:initial.get(p) for p in paths},
          'local_blobs':{p:local.get(p) for p in n['local_paths']},'upstream_final_blobs':{p:upstream.get(p) for p in paths},
          'evidence_document':'closeout-batch-2-resumed/README.md','validation':'SOURCE_SEMANTIC_REVIEW_ONLY;TESTS_NOT_RUN;BUSINESS_NOT_RUN;PRODUCTION_NOT_RUN',
          'original_diff':str(diff.relative_to(ROOT)).replace('\\','/'),'original_diff_sha256':hashlib.sha256(diff.read_bytes()).hexdigest(),
          'original_diff_lines':len(diff.read_bytes().splitlines())}
    write(OUT/'semantic-review-fragment.json',{'schema_version':1,'source_sha':PIN,'commits':records})
    write(OUT/'completed-commits.json',list(records))
    write(OUT/'unfinished-commits.json',[r for r in scope if r['commit'] not in records])
    write(OUT/'development-queue.json',[{'commit':sha,**n['development']} for sha,n in notes.items() if n.get('development')])
    write(OUT/'scope-snapshot.json',{'source_sha':PIN,'original_29':original,'latest_18':scope,'excluded_coordinator_commits':[r['commit'] for r in original if r['commit'] not in {x['commit'] for x in scope}]})
    report=OUT/'README.md'
    if report.exists():
        content=report.read_text(encoding='utf-8')
        content=re.sub(r'Currently \*\*\d+ additional commit[s]? reviewed; \d+ worker commits pending\*\*',f'Currently **{len(records)} additional commits reviewed; {len(scope)-len(records)} worker commits pending**',content)
        report.write_text(content,encoding='utf-8')
    print(json.dumps({'additional_completed':len(records),'worker_pending':len(scope)-len(records),'coordinator_owned_excluded':len(original)-len(scope)}))
if __name__=='__main__':
    if len(sys.argv)>1 and sys.argv[1]=='delta':
        lines=git('diff',sys.argv[2],sys.argv[3],'--',*sys.argv[6:]).decode('utf-8').splitlines();a=int(sys.argv[4]);b=int(sys.argv[5])
        print('\n'.join(f'{i+1}: {lines[i]}' for i in range(a-1,min(b,len(lines)))))
    elif len(sys.argv)>1 and sys.argv[1]=='show':
        lines=git('show',sys.argv[2]).decode('utf-8').splitlines();a=int(sys.argv[3]);b=int(sys.argv[4])
        print('\n'.join(f'{i+1}: {lines[i]}' for i in range(a-1,min(b,len(lines)))))
    elif len(sys.argv)>1 and sys.argv[1]=='diff':
        p=next(DIFFS.glob('*'+sys.argv[2]+'*.diff'));lines=p.read_text(encoding='utf-8').splitlines();a=int(sys.argv[3]);b=int(sys.argv[4])
        print('\n'.join(f'{i+1}: {lines[i]}' for i in range(a-1,min(b,len(lines)))))
    else:build()
