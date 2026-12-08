"""Persist validation receipts even if the editor or tool session restarts."""
import datetime
import argparse
import json
import os
from pathlib import Path
import subprocess
import sys

root = Path(__file__).resolve().parents[2]
parser = argparse.ArgumentParser()
parser.add_argument('--only', choices=['frontend-focused', 'frontend-types', 'go-wiki-focused', 'frontend-build'])
args = parser.parse_args()
stamp = datetime.datetime.now(datetime.timezone.utc).strftime('%Y%m%dT%H%M%SZ')
out = root / 'docs/qa/wiki-directory-quality/validation' / stamp
out.mkdir(parents=True)
env = dict(os.environ, GOSUMDB='sum.golang.org')
if os.name == 'nt':
    # pg_query_go enables stack protection; this MinGW distribution needs its
    # existing runtime linked explicitly. Keep the fix scoped to validation.
    env['CGO_LDFLAGS'] = (env.get('CGO_LDFLAGS', '') + ' -lssp').strip()
checks = [
    ('frontend-focused', ['node', 'node_modules/tsx/dist/cli.mjs', '--test',
      'src/views/knowledge/wiki/wikiDirectoryState.test.ts', 'src/views/knowledge/wiki/wikiPageGroupTotals.test.ts',
      'src/views/knowledge/wiki/wikiFolderRefresh.test.ts', 'src/views/knowledge/wiki/WikiBrowserRefresh.test.ts',
      'src/i18n/localeKeyAudit.test.ts'], root / 'frontend'),
    ('frontend-types', ['node', 'node_modules/vue-tsc/bin/vue-tsc.js', '--build'], root / 'frontend'),
    ('go-wiki-focused', ['go', 'test', './internal/application/repository', './internal/application/service',
      './cmd/wiki-folder-quality', '-run', 'Test.*(MaterializeWikiFolder|Folder|Taxonomy|PruneEmpty|WikiInputTrace)',
      '-count=1', '-timeout=10m'], root),
    ('frontend-build', ['node', 'node_modules/vite/bin/vite.js', 'build'], root / 'frontend'),
]
receipts = []
for name, argv, cwd in checks:
    if args.only and args.only != name:
        continue
    row = {'name': name, 'argv': argv, 'started_utc': datetime.datetime.now(datetime.timezone.utc).isoformat(), 'status': 'RUNNING'}
    receipts.append(row)
    (out / 'receipt.json').write_text(json.dumps(receipts, indent=2), encoding='utf8')
    with (out / (name + '.log')).open('wb') as log:
        try:
            p = subprocess.run(argv, cwd=cwd, env=env, stdout=log, stderr=subprocess.STDOUT, timeout=1200)
            row['exit_code'] = p.returncode
            row['status'] = 'PASS' if p.returncode == 0 else 'FAIL'
        except subprocess.TimeoutExpired:
            row['status'] = 'TIMEOUT'
    row['finished_utc'] = datetime.datetime.now(datetime.timezone.utc).isoformat()
    (out / 'receipt.json').write_text(json.dumps(receipts, indent=2), encoding='utf8')
    print(json.dumps(row), flush=True)
print(json.dumps({'receipts': str(out)}))
sys.exit(any(r['status'] != 'PASS' for r in receipts))
