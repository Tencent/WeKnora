"""Create one private bounded online production backup; never changes services."""
import argparse
import hashlib
import json
from pathlib import Path
import sys

sys.path.insert(0, 'E:/AIData/Codex/knowhub-quality-phase2-20261128/sid-release')
from quality_remote import execute

REMOTE_ROOT = '/mnt/sata0/knowhub-release-closeout-20261206'
WORKER = r'''
import datetime,hashlib,json,os,pathlib,resource,shutil,subprocess,time,traceback
os.umask(0o077)
root=pathlib.Path('/mnt/sata0/knowhub-release-closeout-20261206')
assert os.geteuid()==0 and root.resolve()==root and root.stat().st_mode&0o777==0o700
state={'phase':'preflight','services_changed':False,'restored':False,'started_utc':datetime.datetime.now(datetime.timezone.utc).isoformat()}
def save():
 temp=root/'backup-status.next'
 temp.write_text(json.dumps(state,indent=2))
 os.replace(str(temp),str(root/'backup-status.json'))
def run(args,timeout=20):
 p=subprocess.run(args,capture_output=True,timeout=timeout)
 assert p.returncode==0,'private metadata command failed'
 return p.stdout
def digest(path):
 h=hashlib.sha256()
 with path.open('rb') as f:
  for chunk in iter(lambda:f.read(2*1024**2),b''):h.update(chunk)
 return h.hexdigest()
def capacity():
 available=next(int(line.split()[1])*1024 for line in pathlib.Path('/proc/meminfo').read_text().splitlines() if line.startswith('MemAvailable:'))
 io=pathlib.Path('/proc/pressure/io').read_text().splitlines()
 full=float(next(v.split('=')[1] for line in io if line.startswith('full ') for v in line.split() if v.startswith('avg10=')))
 assert available>2*1024**3 and os.getloadavg()[0]<2*os.cpu_count() and full<10,'backup capacity guard refused'
 assert shutil.disk_usage(root).free>12*1024**3,'backup disk reserve refused'
 return {'available_bytes':available,'io_full_avg10':full,'disk_free':shutil.disk_usage(root).free}
def export(args,path,cap,timeout):
 assert not path.exists()
 capacity()
 assert shutil.disk_usage(root).free>cap+10*1024**3,'archive cap would exhaust disk reserve'
 def child_limits():
  os.nice(19)
  resource.setrlimit(resource.RLIMIT_FSIZE,(cap,cap))
 with path.open('xb') as out, (root/'backup-operations.private.log').open('ab') as log:
  try:p=subprocess.run(args,stdout=out,stderr=log,timeout=timeout,preexec_fn=child_limits)
  except subprocess.TimeoutExpired:
   cancel_own_dump()
   raise
  out.flush();os.fsync(out.fileno())
 if p.returncode:
  cancel_own_dump()
  raise RuntimeError('bounded archive failed; partial preserved')
 assert 0<path.stat().st_size<cap
 return {'bytes':path.stat().st_size,'sha256':digest(path)}
def cancel_own_dump():
 try:
  query("SELECT pg_cancel_backend(pid) FROM pg_stat_activity WHERE application_name='knowhub-closeout-backup-20261206' AND pid<>pg_backend_pid()")
 except Exception:pass
names=['WeKnora-app','WeKnora-frontend','WeKnora-docreader','WeKnora-mcp','WeKnora-postgres']
try:
 save();state['capacity_before']=capacity();save()
 rows=json.loads(run(['docker','inspect']+names))
 assert len(rows)==5 and all(r['State']['Running'] for r in rows)
 images=json.loads(run(['docker','image','inspect']+list(dict.fromkeys(r['Image'] for r in rows))))
 byimage={r['Id']:r for r in images}
 assert all(byimage[r['Image']]['Config']['Labels']['org.opencontainers.image.revision']=='dfcc585b0a3f647f958bc27b9ae4cc29322bb1de' for r in rows[:2])
 pg=rows[-1]
 shell='unset PGHOSTADDR PGSERVICE PGSERVICEFILE PGOPTIONS PGDATABASE PGUSER PGHOST PGPORT PGPASSFILE; export PGPASSWORD="${POSTGRES_PASSWORD-}"; exec "$@"'
 pgenv=dict(v.split('=',1) for v in pg['Config']['Env'] if '=' in v)
 role=pgenv.get('POSTGRES_USER','postgres');database=pgenv.get('POSTGRES_DB','weknora')
 prefix=['docker','exec','--user','postgres',pg['Id'],'sh','-c',shell,'closeout-backup']
 def query(sql):
  return run(prefix+['psql','-XqAt','-w','-h','/var/run/postgresql','-U',role,'-d',database,'-v','ON_ERROR_STOP=1','-c',sql])
 schema=json.loads(query("BEGIN READ ONLY;SET LOCAL statement_timeout='5s';SELECT json_build_object('version',max(version),'dirty',bool_or(dirty)) FROM schema_migrations;COMMIT;"))
 assert schema=={'version':3055,'dirty':False}
 state['baseline_schema']=schema
 if (root/'containers.private.json').exists():
  prior=json.loads((root/'containers.private.json').read_text())
  assert [(r['Id'],r['Image']) for r in prior]==[(r['Id'],r['Image']) for r in rows],'saved runtime baseline changed'
 (root/'containers.private.json').write_text(json.dumps(rows))
 (root/'images.private.json').write_text(json.dumps(images))
 configs=root/'configuration';configs.mkdir(mode=0o700,exist_ok=True)
 paths=set();required=set()
 for index,row in enumerate(rows):
  labels=row['Config'].get('Labels') or {}
  paths.update(p for p in labels.get('com.docker.compose.project.config_files','').split(',') if p)
  if index<4:required.update(p for p in labels.get('com.docker.compose.project.config_files','').split(',') if p)
  working=labels.get('com.docker.compose.project.working_dir')
  if working and (pathlib.Path(working)/'.env').is_file():paths.add(str(pathlib.Path(working)/'.env'))
  for mount in row.get('Mounts',[]):
   source=pathlib.Path(mount['Source'])
   if mount['Type']=='bind' and source.is_file() and source.stat().st_size<16*1024**2:paths.add(str(source))
 mapping=[];missing=[]
 for i,source in enumerate(sorted(paths)):
  p=pathlib.Path(source)
  assert p.is_absolute()
  if not p.is_file():
   assert source not in required,'application compose configuration is missing'
   missing.append(source);continue
  assert p.stat().st_size<16*1024**2
  dest=configs/('%03d'%i)
  if dest.exists():assert digest(dest)==digest(p),'configuration changed after partial preflight'
  else:shutil.copyfile(p,dest)
  os.chmod(dest,0o600)
  mapping.append({'source':str(p),'copy':dest.name,'sha256':digest(dest)})
 (configs/'mapping.private.json').write_text(json.dumps(mapping))
 (configs/'unavailable-historical-postgres-compose.private.json').write_text(json.dumps(missing))
 for setting in ['config_file','hba_file','ident_file']:
  path=query('SHOW '+setting).decode().strip()
  dest=configs/('postgres-'+setting+'.private')
  assert path.startswith('/') and not dest.exists()
  run(['docker','cp',pg['Id']+':'+path,str(dest)])
  os.chmod(dest,0o600)
 state['unavailable_historical_postgres_compose_files']=len(missing)
 state['effective_postgres_configuration_copied']=True
 state['configuration_files']=len(mapping);state['phase']='schema_backup';save()
 dumpbase=prefix+['env','PGAPPNAME=knowhub-closeout-backup-20261206','nice','-n','19','pg_dump','-w','-h','/var/run/postgresql','-U',role,'-d',database,'-Fc','-Z','3','--no-owner','--no-acl','--lock-wait-timeout=2s']
 state['schema_archive']=export(dumpbase+['--schema-only'],root/'schema3055.dump',64*1024**2,120);save()
 state['phase']='database_backup';save()
 state['database_archive']=export(dumpbase,root/'database3055.dump',32*1024**3,1800);save()
 with (root/'database3055.dump').open('rb') as source:
  listed=subprocess.run(['docker','exec','-i','--user','postgres',pg['Id'],'pg_restore','--list'],stdin=source,stdout=subprocess.PIPE,stderr=subprocess.PIPE,timeout=30)
 assert listed.returncode==0 and b'schema_migrations' in listed.stdout
 (root/'database-toc.private.txt').write_bytes(listed.stdout)
 state['archive_listing_verified']=True;state['phase']='rollback_images_backup';save()
 state['rollback_images_archive']=export(['docker','image','save']+list(dict.fromkeys(r['Image'] for r in rows[:4])),root/'rollback-images.tar',10*1024**3,900)
 after=json.loads(run(['docker','inspect']+names))
 assert all(a['Id']==b['Id'] and a['Image']==b['Image'] and a['State']['Running'] for a,b in zip(rows,after))
 state.update(phase='backup_complete',schema_after=json.loads(query("SELECT json_build_object('version',max(version),'dirty',bool_or(dirty)) FROM schema_migrations")),capacity_after=capacity(),finished_utc=datetime.datetime.now(datetime.timezone.utc).isoformat())
 assert state['schema_after']==schema
 save()
except Exception as error:
 state.update(phase='backup_failed_partial_preserved',error_type=type(error).__name__,failed_at_utc=datetime.datetime.now(datetime.timezone.utc).isoformat())
 save()
 with (root/'backup-error.private.log').open('a') as log:traceback.print_exc(file=log)
'''


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('action', choices=['start', 'status', 'resume-config-preflight'])
    args = parser.parse_args()
    if args.action in ('start', 'resume-config-preflight'):
        prepare = 'assert not root.exists(), "inspect prior operation; never relaunch blindly"\nroot.mkdir(mode=0o700)\n'
        if args.action == 'resume-config-preflight':
            prepare = (
                'old=json.loads((root/"backup-requested.json").read_text())\n'
                + 'state=json.loads((root/"backup-status.json").read_text())\n'
                + 'assert state["phase"]=="backup_failed_partial_preserved" and not pathlib.Path("/proc/"+str(old["pid"])).exists()\n'
                + 'assert not any((root/name).exists() for name in ("schema3055.dump","database3055.dump","rollback-images.tar"))\n'
                + 'saved=root/"initial-config-preflight-failure.json"\nassert not saved.exists()\nsaved.write_text(json.dumps(state))\n'
            )
        code = (
            'import pathlib,os,json,subprocess,hashlib\nos.umask(0o077)\n'
            + 'root=pathlib.Path(' + repr(REMOTE_ROOT) + ')\n'
            + prepare
            + 'source=' + repr(WORKER) + '\n'
            + '(root/"backup-worker.py").write_text(source)\n'
            + 'with (root/"supervisor.private.log").open("ab") as log:\n'
            + ' p=subprocess.Popen(["python3",str(root/"backup-worker.py")],stdin=subprocess.DEVNULL,stdout=log,stderr=log,start_new_session=True)\n'
            + 'result={"phase":"backup_requested_once","pid":p.pid,"worker_sha256":hashlib.sha256(source.encode()).hexdigest(),"services_changed":False}\n'
            + '(root/"backup-requested.json").write_text(json.dumps(result))\nprint(json.dumps(result))\n'
        )
    else:
        code = (
            'import pathlib,json\nroot=pathlib.Path(' + repr(REMOTE_ROOT) + ')\n'
            + 'requested=json.loads((root/"backup-requested.json").read_text())\n'
            + 'state=json.loads((root/"backup-status.json").read_text()) if (root/"backup-status.json").exists() else requested\n'
            + 'state["archive_sizes"]={p.name:p.stat().st_size for p in root.iterdir() if p.name in ("schema3055.dump","database3055.dump","rollback-images.tar")}\nprint(json.dumps(state))\n'
        )
    result = json.loads(execute('production', code, timeout=45))
    print(json.dumps(result))


if __name__ == '__main__':
    main()
