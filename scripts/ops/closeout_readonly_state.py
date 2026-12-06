"""Refresh bounded release state using established, pinned DPAPI connectors.

Never prints configuration, credentials, document bodies, identities or logs.
The historical admission script is parsed for its remote read-only program;
its top-level code and private receipt writes are not executed.
"""
import argparse
import ast
import datetime
import importlib.util
import json
from pathlib import Path
import sys

ROOT = Path(__file__).resolve().parents[2]
EVIDENCE = ROOT / 'docs/development/upstream-v091-integration/evidence'


def load(name, path):
    spec = importlib.util.spec_from_file_location(name, path)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


RUNTIME = r'''
import datetime,json,os,pathlib,re,subprocess
def run(args):
    return subprocess.check_output(args,timeout=12)
names=json.loads(run(['docker','ps','--format','{{json .Names}}']).decode().replace('\n',' ,').rstrip(' ,').join(['[',']']))
selected=[n for n in names if any(s in n.lower() for s in ('weknora','knowhub','docreader','paradedb'))]
assert len(selected)<=16
rows=json.loads(run(['docker','inspect']+selected))
result={'utc':datetime.datetime.now(datetime.timezone.utc).isoformat(),'read_only':True,'services':[],
 'disk_free':{p:os.statvfs(p).f_bavail*os.statvfs(p).f_frsize for p in ['/','/mnt/sata0']},
 'load':list(os.getloadavg()),'cpu_count':os.cpu_count(),
 'pressure':{k:pathlib.Path('/proc/pressure',k).read_text() for k in ['io','memory','cpu']}}
for row in rows:
 image=json.loads(run(['docker','image','inspect',row['Image']]))[0]
 result['services'].append({'name':row['Name'],'id':row['Id'],'image_id':row['Image'],
 'revision':(image['Config'].get('Labels') or {}).get('org.opencontainers.image.revision'),
 'running':row['State']['Running'],'health':row['State'].get('Health',{}).get('Status'),
 'oom':row['State']['OOMKilled'],'restarts':row['RestartCount'],
 'memory_limit':row['HostConfig']['Memory'],'memory_swap':row['HostConfig']['MemorySwap']})
apps=[r for r in rows if r['Name'].lower().endswith(('-app','_app_1')) or r['Config'].get('Labels',{}).get('com.docker.compose.service')=='app']
pgs=[r for r in rows if 'postgres' in r['Name'].lower() or r['Config'].get('Labels',{}).get('com.docker.compose.service')=='postgres']
assert len(apps)==1 and len(pgs)==1
a=dict(x.split('=',1) for x in apps[0]['Config'].get('Env',[]) if '=' in x)
p=dict(x.split('=',1) for x in pgs[0]['Config'].get('Env',[]) if '=' in x)
db=a.get('DB_NAME',p.get('POSTGRES_DB','weknora'));role=p.get('POSTGRES_USER','postgres')
assert all(re.fullmatch('[A-Za-z0-9_.-]{1,128}',v) for v in [db,role])
sql="BEGIN READ ONLY; SET LOCAL statement_timeout='3s'; SELECT json_build_object('version',(SELECT max(version) FROM schema_migrations),'dirty',(SELECT bool_or(dirty) FROM schema_migrations),'active_queries',(SELECT count(*) FROM pg_stat_activity WHERE datname=current_database() AND state='active')); COMMIT;"
shell='unset PGHOSTADDR PGSERVICE PGSERVICEFILE PGOPTIONS PGDATABASE PGUSER PGHOST PGPORT PGAPPNAME PGPASSFILE; PGPASSWORD="${POSTGRES_PASSWORD-}" exec psql "$@"'
result['schema']=json.loads(run(['docker','exec','--user','postgres',pgs[0]['Id'],'sh','-c',shell,'release-readonly','-X','-q','-A','-t','-w','-h','/var/run/postgresql','-U',role,'-d',db,'-v','ON_ERROR_STOP=1','-c',sql]))
print(json.dumps(result))
'''


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('action', choices=['test-admission', 'test-runtime', 'production-runtime'])
    args = parser.parse_args()
    if args.action == 'test-admission':
        original = Path('E:/code/WeKnora/.git/check-test-host-readmission-current.py')
        tree = ast.parse(original.read_text(encoding='utf8'))
        code = next(ast.literal_eval(n.value) for n in tree.body if isinstance(n, ast.Assign)
                    and any(isinstance(t, ast.Name) and t.id == 'remote' for t in n.targets))
        host = load('closeout_test_host', ROOT / 'scripts/ops/upstream_v091_test_host.py')
        with host.connect() as client:
            result = json.loads(host.execute(client, code, 45))
        guard = load('closeout_guard', ROOT / 'scripts/ops/upstream_v091_resource_guard.py')
        result['existing_admission'] = {a: guard.admission_reasons(result['admission_snapshot'], a)
                                        for a in ['stage', 'start']}
        summary = {'utc': result['observed_utc'], 'snapshot': result['admission_snapshot'],
                   'admission': result['existing_admission'],
                   'mysql_3306': result['port_3306_listening'], 'container_count': len(result['containers'])}
    else:
        if args.action == 'test-runtime':
            host = load('closeout_test_host', ROOT / 'scripts/ops/upstream_v091_test_host.py')
            with host.connect() as client:
                result = json.loads(host.execute(client, RUNTIME, 90))
        else:
            sys.path.insert(0, 'E:/AIData/Codex/knowhub-quality-phase2-20261128/sid-release')
            from quality_remote import execute
            result = json.loads(execute('production', RUNTIME, timeout=90))
        summary = result
    stamp = datetime.datetime.now(datetime.timezone.utc).strftime('%Y%m%dT%H%M%SZ')
    dest = EVIDENCE / f'closeout-{args.action}-{stamp}.json'
    with dest.open('x', encoding='utf8') as out:
        json.dump(result, out, indent=2)
        out.write('\n')
    print(json.dumps({'evidence': str(dest), 'result': summary}))


if __name__ == '__main__':
    main()
