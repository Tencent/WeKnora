"""Read-only production backup sizing and restart-policy gate; no secrets emitted."""
import datetime
import json
from pathlib import Path
import sys

sys.path.insert(0, 'E:/AIData/Codex/knowhub-quality-phase2-20261128/sid-release')
from quality_remote import execute

REMOTE = r'''
import datetime,json,os,pathlib,subprocess
def run(args):
 p=subprocess.run(args,capture_output=True,timeout=15)
 assert p.returncode==0,'read-only metadata command failed'
 return p.stdout
rows=json.loads(run(['docker','inspect','WeKnora-app','WeKnora-postgres']))
app,pg=rows
values=dict(v.split('=',1) for v in app['Config']['Env'] if '=' in v)
now=datetime.datetime.now(datetime.timezone.utc)
policy={'strategy':values.get('SOURCEID_VALIDATION_STRATEGY'),
 'lifecycle':values.get('SOURCEID_TLS_USERINFO_LIFECYCLE'),
 'approval_present':bool(values.get('SOURCEID_TLS_USERINFO_APPROVAL_REF','').strip()),
 'expires_at':values.get('SOURCEID_TLS_USERINFO_EXPIRES_AT'),
 'auto_migrate':values.get('AUTO_MIGRATE')}
policy['restart_allowed']=True
if policy['strategy']=='code_flow_tls_userinfo':
 try:
  deadline=datetime.datetime.fromisoformat((policy['expires_at'] or '').replace('Z','+00:00'))
  policy['restart_allowed']=policy['approval_present'] and policy['lifecycle']!='continuous_test' and deadline.tzinfo is not None and deadline>now+datetime.timedelta(minutes=30)
 except ValueError: policy['restart_allowed']=False
query="""BEGIN READ ONLY; SET LOCAL statement_timeout='5s'; SELECT json_build_object(
 'database_bytes',pg_database_size(current_database()),
 'table_data_bytes',(SELECT COALESCE(sum(pg_table_size(c.oid)),0) FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace WHERE n.nspname='public' AND c.relkind IN ('r','m')),
 'schema',(SELECT max(version) FROM schema_migrations),
 'dirty',(SELECT bool_or(dirty) FROM schema_migrations),
 'models',(SELECT count(*) FROM models),
 'processing_documents',(SELECT count(*) FROM knowledges WHERE deleted_at IS NULL AND parse_status IN ('pending','processing')),
 'running_syncs',(SELECT count(*) FROM sync_logs WHERE status='running'),
 'active_queries',(SELECT count(*) FROM pg_stat_activity WHERE datname=current_database() AND state='active'));
 COMMIT;"""
command=['docker','exec',pg['Id'],'sh','-c',
 'unset PGOPTIONS PGHOSTADDR PGSERVICE PGSERVICEFILE PGPASSFILE; PGPASSWORD="${POSTGRES_PASSWORD-}" exec psql -XqAt -w -h /var/run/postgresql -U "${POSTGRES_USER:-postgres}" -d "${POSTGRES_DB:-weknora}" -v ON_ERROR_STOP=1 -c "$1"','capacity-readonly',query]
database=json.loads(run(command))
memory={}
for line in pathlib.Path('/proc/meminfo').read_text().splitlines():
 key,value=line.split(':',1)
 if key in ('MemAvailable','SwapFree','SwapTotal'):memory[key]=int(value.split()[0])*1024
result={'utc':now.isoformat(),'read_only':True,'policy':policy,'database':database,
 'memory':memory,'load':list(os.getloadavg()),'cpus':os.cpu_count(),
 'disk_free':{p:os.statvfs(p).f_bavail*os.statvfs(p).f_frsize for p in ['/','/mnt/sata0']},
 'io_pressure':pathlib.Path('/proc/pressure/io').read_text(),
 'container_ids':{'app':app['Id'],'postgres':pg['Id']},'services_changed':False}
print(json.dumps(result))
'''

if __name__ == '__main__':
    result = json.loads(execute('production', REMOTE, timeout=70))
    stamp = datetime.datetime.now(datetime.timezone.utc).strftime('%Y%m%dT%H%M%SZ')
    out = Path(__file__).resolve().parents[2] / 'docs/development/upstream-v091-integration/evidence'
    dest = out / ('closeout-production-capacity-' + stamp + '.json')
    with dest.open('x', encoding='utf8') as stream:
        json.dump(result, stream, indent=2)
        stream.write('\n')
    print(json.dumps({'evidence':str(dest), 'result':result}))
