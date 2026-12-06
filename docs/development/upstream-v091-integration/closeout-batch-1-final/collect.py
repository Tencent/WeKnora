"""Collect the remaining original diffs; collection is never review completion."""
import json,subprocess
from pathlib import Path
ROOT=Path('E:/AIData/orca/WeKnora/kh-closeout-audit-1')
OUT=Path(__file__).resolve().parent
PIN='bb8431d9c906371b325e2e71038877036375663b'
assert subprocess.check_output(['git','rev-parse','HEAD'],cwd=ROOT).decode().strip()==PIN
records=json.loads(Path('E:/AIData/Codex/knowhub-closeout-native/batch-1/unfinished-commits.json').read_text(encoding='utf8'))['records']
assert len(records)==40
(OUT/'diffs').mkdir(exist_ok=True)
for r in records:
 raw=subprocess.check_output(['git','show','--format=','--no-ext-diff',r['commit']],cwd=ROOT)
 p=OUT/'diffs'/(r['commit']+'.diff')
 if p.exists():assert p.read_bytes()==raw
 else:p.write_bytes(raw)
 r['diff_lines']=len(raw.splitlines())
 r['diff']='diffs/'+p.name
 r['review_status']='PENDING_UNTIL_EXPLICIT_SEMANTIC_NOTE'
(OUT/'assignment.json').write_text(json.dumps({'source':PIN,'records':records},ensure_ascii=False,indent=2)+'\n',encoding='utf8')
print(json.dumps({'collected':40,'completed_by_collection':0,'lines':{r['index']:r['diff_lines'] for r in records}}))
