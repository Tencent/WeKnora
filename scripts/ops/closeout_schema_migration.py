"""Restore only production schema to an isolated DB in the existing test PostgreSQL."""
import datetime
import hashlib
import importlib.util
import json
from pathlib import Path
import subprocess
import sys

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, 'E:/AIData/Codex/knowhub-quality-phase2-20261128/sid-release')
from quality_remote import execute

PIN = 'bb8431d9c906371b325e2e71038877036375663b'
STAGE = '/mnt/sata0/knowhub-feishu-v2-builds/closeout-schema-migration-20261206'
REMOTE = r'''
import datetime,hashlib,json,os,pathlib,subprocess,traceback
root=pathlib.Path(STAGE)
assert root.resolve()==root and root.stat().st_uid==os.getuid() and root.stat().st_mode&0o777==0o700
state={'phase':'preflight','schema_only':True,'business_data_copied':False,'new_containers':False,'production_changed':False}
def save():
 (root/'migration-status.json').write_text(json.dumps(state,indent=2))
def run(args,data=None,timeout=30):
 p=subprocess.run(args,input=data,stdout=subprocess.PIPE,stderr=subprocess.PIPE,timeout=timeout)
 if p.returncode:
  with (root/'migration-errors.private.log').open('ab') as log:log.write(p.stderr)
  raise RuntimeError('isolated database operation failed; inspect private log')
 return p.stdout
try:
 namespace={};exec(GUARD,namespace)
 state['admission']=namespace['require_admission']('start',4*1024**3)
 lease=namespace['acquire_execution_lease']('/mnt/sata0/knowhub-feishu-v2-builds/upstream-v091-20261202')
 names=run(['docker','ps','--format','{{.Names}}']).decode().splitlines()
 selected=[n for n in names if n.startswith('knowhub-feishu-v2-d6e99d894d3a-')]
 assert len(selected)==8
 rows=json.loads(run(['docker','inspect']+selected))
 pg=next(r for r in rows if r['Config']['Labels']['com.docker.compose.service']=='postgres')
 app=next(r for r in rows if r['Config']['Labels']['com.docker.compose.service']=='app')
 env=dict(v.split('=',1) for v in pg['Config']['Env'] if '=' in v)
 role=env.get('POSTGRES_USER','postgres')
 database='knowhub_closeout_migration_3055_20261206'
 prefix=['docker','exec','-i','--user','postgres',pg['Id'],'sh','-c','unset PGOPTIONS PGHOSTADDR PGSERVICE PGSERVICEFILE PGPASSFILE; PGPASSWORD="${POSTGRES_PASSWORD-}" exec psql "$@"','isolated-migration','-XqAt','-w','-h','/var/run/postgresql','-U',role,'-v','ON_ERROR_STOP=1']
 def sql(q,db=database):return run(prefix+['-d',db],q.encode(),90)
 assert sql("SELECT count(*) FROM pg_database WHERE datname='"+database+"'",'postgres').strip()==b'0'
 state['phase']='create_isolated_database';save()
 sql('CREATE DATABASE '+database+' TEMPLATE template0','postgres')
 state['phase']='restore_schema_only';save()
 archive=root/'schema3055.dump'
 assert hashlib.sha256(archive.read_bytes()).hexdigest()==SCHEMA_SHA
 restore=['docker','exec','-i','--user','postgres',pg['Id'],'sh','-c','unset PGOPTIONS PGHOSTADDR PGSERVICE PGSERVICEFILE PGPASSFILE; PGPASSWORD="${POSTGRES_PASSWORD-}" exec pg_restore "$@"','schema-only-restore','-w','-h','/var/run/postgresql','-U',role,'-d',database,'--no-owner','--no-acl','--exit-on-error']
 run(restore,archive.read_bytes(),120)
 sql("INSERT INTO schema_migrations(version,dirty) VALUES(3055,false); INSERT INTO tenants(id,name,business,status) VALUES(91001,'closeout-schema-sentinel','synthetic','active'); INSERT INTO users(id,username,email,password_hash,is_active) VALUES('closeout-sentinel','closeout-sentinel','sentinel@example.invalid','synthetic-disabled',true);")
 state['phase']='migrate_3055_to_3061';save()
 state['migrations']=[]
 for item in MIGRATIONS:
  source=(root/item['name']).read_bytes()
  assert hashlib.sha256(source).hexdigest()==item['sha256']
  version=item['version']
  sql('UPDATE schema_migrations SET version='+str(version)+',dirty=true;')
  sql('BEGIN; SET LOCAL lock_timeout=\'2s\'; SET LOCAL statement_timeout=\'60s\';\n'+source.decode()+'\nUPDATE schema_migrations SET dirty=false; COMMIT;')
  state['migrations'].append({'version':version,'sha256':item['sha256'],'result':'PASS'});save()
 result=json.loads(sql("BEGIN READ ONLY;SELECT json_build_object('schema',(SELECT max(version) FROM schema_migrations),'dirty',(SELECT bool_or(dirty) FROM schema_migrations),'old_tenant_preserved',EXISTS(SELECT 1 FROM tenants WHERE id=91001 AND name='closeout-schema-sentinel'),'old_user_preserved',EXISTS(SELECT 1 FROM users WHERE id='closeout-sentinel'),'profiles_table',to_regclass('user_enterprise_profiles') IS NOT NULL,'evaluation_table',to_regclass('evaluation_runs') IS NOT NULL,'oauth_tz_columns',(SELECT count(*) FROM information_schema.columns WHERE table_schema='public' AND ((table_name='mcp_oauth_tokens' AND column_name IN ('expires_at','created_at','updated_at')) OR (table_name='mcp_oauth_clients' AND column_name IN ('created_at','updated_at'))) AND data_type='timestamp with time zone'));COMMIT;"))
 assert result['schema']==3061 and result['dirty'] is False and result['old_tenant_preserved'] and result['old_user_preserved'] and result['profiles_table'] and result['evaluation_table'] and result['oauth_tz_columns']==5
 after=json.loads(run(['docker','inspect']+selected))
 assert {(r['Id'],r['Image']) for r in rows}=={(r['Id'],r['Image']) for r in after}
 state.update(phase='schema_migration_pass',database=database,result=result,finished_utc=datetime.datetime.now(datetime.timezone.utc).isoformat(),retained_schema_rollback_runtime='NOT_RUN',production_backup_restore='NOT_RUN',existing_container_identities_unchanged=True)
 save()
except Exception as error:
 state.update(phase='isolated_migration_failed_preserved',error_type=type(error).__name__)
 save()
 with (root/'migration-trace.private.log').open('a') as log:traceback.print_exc(file=log)
print(json.dumps(state))
'''


def main():
    module_path = ROOT / 'scripts/ops/upstream_v091_test_host.py'
    spec = importlib.util.spec_from_file_location('closeout_test_connector', module_path)
    host = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(host)
    schema = execute('production', "import pathlib,sys; sys.stdout.buffer.write(pathlib.Path('/mnt/sata0/knowhub-release-closeout-20261206/schema3055.dump').read_bytes())", timeout=30)
    schema_sha = hashlib.sha256(schema).hexdigest()
    assert schema_sha == '40f8f40f6199f6b87ce442d572c73d00fb3f3c3913ccdd71e913a44d9028e517'
    migrations = []
    payloads = {'schema3055.dump': schema}
    for version in range(3056, 3062):
        paths = list((ROOT / 'migrations/versioned').glob(f'{version:06d}_*.up.sql'))
        assert len(paths) == 1
        relative = paths[0].relative_to(ROOT).as_posix()
        source = subprocess.check_output(['git', 'show', PIN + ':' + relative], cwd=ROOT)
        payloads[paths[0].name] = source
        migrations.append({'version':version, 'name':paths[0].name, 'sha256':hashlib.sha256(source).hexdigest()})
    code = 'STAGE=' + repr(STAGE) + '\nGUARD=' + repr(host.resource_guard_source()) + '\nSCHEMA_SHA=' + repr(schema_sha) + '\nMIGRATIONS=' + repr(migrations) + '\n' + REMOTE
    compile(code, 'isolated-production-schema-migration', 'exec')
    with host.connect() as client:
        host.require_remote_resources(client, 'stage', 4 * 1024**3)
        sftp = client.open_sftp()
        try:
            sftp.mkdir(STAGE, mode=0o700)
            for name, data in payloads.items():
                with sftp.open(STAGE + '/' + name, 'wx') as out:
                    out.write(data)
                sftp.chmod(STAGE + '/' + name, 0o600)
        finally:
            sftp.close()
        result = json.loads(host.execute(client, code, 240))
    stamp = datetime.datetime.now(datetime.timezone.utc).strftime('%Y%m%dT%H%M%SZ')
    dest = ROOT / 'docs/development/upstream-v091-integration/evidence' / ('closeout-isolated-schema-migration-' + stamp + '.json')
    with dest.open('x', encoding='utf8') as stream:
        json.dump(result, stream, indent=2)
        stream.write('\n')
    print(json.dumps({'evidence':str(dest), 'result':result}))


if __name__ == '__main__':
    main()
