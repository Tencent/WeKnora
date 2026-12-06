"""Bounded old-application smoke against only the isolated migrated schema DB."""
import datetime
import importlib.util
import json
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
REMOTE = r'''
import datetime,hashlib,json,os,pathlib,subprocess,time,traceback
root=pathlib.Path('/mnt/sata0/knowhub-feishu-v2-builds/closeout-schema-migration-20261206')
name='knowhub-closeout-old-app-schema3061'
image='sha256:3744cf32c7abdae00f6de9eabfcfd8b1b134d75d7dacb94dd0fb89840667d5b0'
expected_binary='cdb485f98840eac7bff518d4ffb1b03391e157d7014b910992eae46a7ebc38c0'
database='knowhub_closeout_migration_3055_20261206'
os.umask(0o077)
assert root.resolve()==root and root.stat().st_uid==os.getuid()
assert not (root/'rollback-requested.json').exists(),'inspect prior outcome; no blind retry'
state={'phase':'preflight','source_sha':'dfcc585b0a3f647f958bc27b9ae4cc29322bb1de','schema':3061,'production_changed':False,'whole_environment_created':False,'model_calls_requested':False}
identity=None
def save(): (root/'rollback-status.json').write_text(json.dumps(state,indent=2))
def run(args,data=None,timeout=30):
 p=subprocess.run(args,input=data,capture_output=True,timeout=timeout)
 with (root/'rollback-operations.private.log').open('ab') as log:log.write(p.stdout+p.stderr)
 assert p.returncode==0,'private isolated rollback operation failed'
 return p.stdout
try:
 namespace={};exec(GUARD,namespace)
 state['admission']=namespace['require_admission']('start',2*1024**3)
 lease=namespace['acquire_execution_lease']('/mnt/sata0/knowhub-feishu-v2-builds/upstream-v091-20261202')
 assert json.loads((root/'migration-status.json').read_text())['phase']=='schema_migration_pass'
 assert subprocess.run(['docker','inspect',name],capture_output=True).returncode!=0
 selected=run(['docker','ps','--filter','label=com.docker.compose.project=knowhub-feishu-v2-d6e99d894d3a','--format','{{.ID}}']).decode().split()
 rows=json.loads(run(['docker','inspect']+selected));assert len(rows)==8
 app=next(r for r in rows if r['Config']['Labels']['com.docker.compose.service']=='app')
 pg=next(r for r in rows if r['Config']['Labels']['com.docker.compose.service']=='postgres')
 networks=set(app['NetworkSettings']['Networks'])&set(pg['NetworkSettings']['Networks']);assert len(networks)==1
 network=next(iter(networks))
 original=dict(v.split('=',1) for v in app['Config']['Env'] if '=' in v)
 pgenv=dict(v.split('=',1) for v in pg['Config']['Env'] if '=' in v)
 role=pgenv.get('POSTGRES_USER','postgres')
 prefix=['docker','exec','-i','--user','postgres',pg['Id'],'sh','-c','unset PGOPTIONS PGHOSTADDR PGSERVICE PGSERVICEFILE PGPASSFILE; PGPASSWORD="${POSTGRES_PASSWORD-}" exec psql "$@"','rollback-sentinel','-XqAt','-w','-h','/var/run/postgresql','-U',role,'-d',database,'-v','ON_ERROR_STOP=1']
 def sql(q):return run(prefix,q.encode())
 assert sql('SELECT version::text||\'|\'||dirty::text FROM schema_migrations').strip()==b'3061|false'
 (root/'rollback-requested.json').write_text(json.dumps(state))
 actual=run(['docker','run','--rm','--network','none','--memory','128m','--memory-swap','128m','--cpus','0.25','--entrypoint','sha256sum',image,'/app/WeKnora']).decode().split()[0]
 assert actual==expected_binary,'old app binary differs from running production; stop'
 state['binary_sha256']=actual;state['exact_production_binary_match']=True
 sql("INSERT INTO evaluation_dataset_versions(tenant_id,dataset_id,version,question_count,passage_count,payload) VALUES(91001,'rollback-sentinel','v1',1,1,'{}'); INSERT INTO user_enterprise_profiles(user_id,real_name,last_synced_at) VALUES('closeout-sentinel','Synthetic retained profile',now());")
 values={
  'PATH':'/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin',
  'DB_DRIVER':'postgres','DB_HOST':pg['Name'].lstrip('/'),'DB_PORT':'5432','DB_USER':original.get('DB_USER',role),'DB_PASSWORD':original.get('DB_PASSWORD',pgenv.get('POSTGRES_PASSWORD','')),'DB_NAME':database,
  'AUTO_MIGRATE':'false','REDIS_ADDR':'','REDIS_PASSWORD':'','APP_PORT':'8080','GIN_MODE':'release','GOMAXPROCS':'1','GOMEMLIMIT':'700MiB',
  'JWT_SECRET':'synthetic-closeout-only-32-character-secret','OIDC_AUTH_ENABLE':'false','SOURCEID_ENABLE':'false','INIT_ADMIN_EMAIL':'',
  'LOCAL_STORAGE_BASE_DIR':'/tmp/rollback-files','STORAGE_TYPE':'local','DOCREADER_ADDR':original.get('DOCREADER_ADDR','docreader:50051')}
 envfile=root/'rollback-synthetic.private.env'
 assert all('\n' not in value for value in values.values())
 envfile.write_text(''.join(key+'='+value+'\n' for key,value in values.items()))
 state['phase']='old_application_start';save()
 identity=run(['docker','run','-d','--name',name,'--network',network,'--memory','1g','--memory-swap','1g','--cpus','1','--pids-limit','256','--env-file',str(envfile),'--entrypoint','/app/WeKnora',image]).decode().strip()
 for attempt in range(60):
  observed=json.loads(run(['docker','inspect',identity]))[0]
  if not observed['State']['Running']:raise RuntimeError('old application exited; inspect private log')
  check=subprocess.run(['docker','exec',identity,'curl','--silent','--fail','--max-time','2','http://127.0.0.1:8080/health'],capture_output=True,timeout=5)
  if check.returncode==0:break
  time.sleep(1)
 else:raise RuntimeError('old application health timeout')
 state['old_application_health_http_200']=True
 retained=json.loads(sql("BEGIN READ ONLY;SELECT json_build_object('schema',(SELECT max(version) FROM schema_migrations),'dirty',(SELECT bool_or(dirty) FROM schema_migrations),'dataset_preserved',EXISTS(SELECT 1 FROM evaluation_dataset_versions WHERE tenant_id=91001 AND dataset_id='rollback-sentinel'),'profile_preserved',EXISTS(SELECT 1 FROM user_enterprise_profiles WHERE user_id='closeout-sentinel' AND real_name='Synthetic retained profile'),'old_user_preserved',EXISTS(SELECT 1 FROM users WHERE id='closeout-sentinel'));COMMIT;"))
 assert retained['schema']==3061 and retained['dirty'] is False and all(retained[k] for k in ['dataset_preserved','profile_preserved','old_user_preserved'])
 state['retained_data']=retained
 state['phase']='old_application_retained_schema_smoke_pass'
except Exception as error:
 state.update(phase='old_application_rollback_smoke_failed',error_type=type(error).__name__)
 with (root/'rollback-trace.private.log').open('a') as log:traceback.print_exc(file=log)
finally:
 if identity:
  observed=json.loads(run(['docker','inspect',identity]))[0]
  if observed['State']['Running']:
   run(['docker','kill','--signal=TERM',identity])
   for attempt in range(40):
    observed=json.loads(run(['docker','inspect',identity]))[0]
    if not observed['State']['Running']:break
    time.sleep(1)
  run(['docker','logs',identity])
  if not observed['State']['Running']:
   state['isolated_exit_code']=observed['State']['ExitCode'];state['isolated_oom']=observed['State']['OOMKilled']
   run(['docker','rm',identity]);state['isolated_container_removed']=True
  else:state['isolated_container_retained_running_no_force_kill']=True
 state['finished_utc']=datetime.datetime.now(datetime.timezone.utc).isoformat();save()
print(json.dumps(state))
'''


if __name__ == '__main__':
    spec = importlib.util.spec_from_file_location('rollback_test_host', ROOT / 'scripts/ops/upstream_v091_test_host.py')
    host = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(host)
    code = 'GUARD=' + repr(host.resource_guard_source()) + '\n' + REMOTE
    compile(code, 'isolated-retained-schema-old-app', 'exec')
    with host.connect() as client:
        result = json.loads(host.execute(client, code, 160))
    stamp = datetime.datetime.now(datetime.timezone.utc).strftime('%Y%m%dT%H%M%SZ')
    dest = ROOT / 'docs/development/upstream-v091-integration/evidence' / ('closeout-retained-schema-rollback-' + stamp + '.json')
    with dest.open('x', encoding='utf8') as out:
        json.dump(result, out, indent=2)
        out.write('\n')
    print(json.dumps({'evidence':str(dest), 'result':result}))
