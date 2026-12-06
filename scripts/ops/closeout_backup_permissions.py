"""Complete private role/ACL/TLS configuration backup after the bounded full dump."""
import datetime
import json
from pathlib import Path
import sys

sys.path.insert(0, 'E:/AIData/Codex/knowhub-quality-phase2-20261128/sid-release')
from quality_remote import execute

REMOTE = r'''
import datetime,hashlib,json,os,pathlib,resource,subprocess,tarfile
os.umask(0o077)
root=pathlib.Path('/mnt/sata0/knowhub-release-closeout-20261206')
assert root.resolve()==root and root.stat().st_mode&0o777==0o700
state=json.loads((root/'offhost-stream-status.json').read_text())
assert state['phase']=='encrypted_source_stream_complete' and state['schema_after']=={'schema':3055,'dirty':False},'full encrypted source stream not complete'
assert not (root/'permissions-backup-requested.json').exists(),'inspect prior outcome before repeating'
rows=json.loads((root/'containers.private.json').read_text())
pg=rows[-1]
env=dict(v.split('=',1) for v in pg['Config']['Env'] if '=' in v)
role=env.get('POSTGRES_USER','postgres');database=env.get('POSTGRES_DB','weknora')
prefix=['docker','exec','--user','postgres',pg['Id'],'sh','-c','unset PGOPTIONS PGHOSTADDR PGSERVICE PGSERVICEFILE PGPASSFILE; PGPASSWORD="${POSTGRES_PASSWORD-}" exec "$@"','permission-backup']
result={'phase':'requested','production_services_changed':False,'credentials_output':False}
(root/'permissions-backup-requested.json').write_text(json.dumps(result))
def export(args,name):
 dest=root/name
 def bounded():resource.setrlimit(resource.RLIMIT_FSIZE,(64*1024**2,64*1024**2))
 with dest.open('xb') as out, (root/'permissions-errors.private.log').open('ab') as log:
  p=subprocess.run(prefix+args,stdout=out,stderr=log,timeout=90,preexec_fn=bounded)
  assert p.returncode==0 and 0<dest.stat().st_size<64*1024**2,'private permission archive failed'
 return {'bytes':dest.stat().st_size,'sha256':hashlib.sha256(dest.read_bytes()).hexdigest()}
result['roles']=export(['pg_dumpall','-w','-h','/var/run/postgresql','-U',role,'--globals-only'],'roles.private.sql')
result['schema_with_ownership_and_acl']=export(['pg_dump','-w','-h','/var/run/postgresql','-U',role,'-d',database,'--schema-only','-Fc'],'schema-with-acl.private.dump')
files=[];total=0
for row in rows:
 for mount in row.get('Mounts',[]):
  source=pathlib.Path(mount['Source'])
  if mount['Type']!='bind' or not source.is_dir() or mount['Destination'] not in ('/etc/knowhub','/etc/knowhub/mcp-tls'):continue
  assert source.is_absolute() and source.resolve()==source and not source.is_symlink()
  for path in source.rglob('*'):
   assert not path.is_symlink(),'configuration symlink requires separate review'
   if path.is_file():
    assert path.stat().st_size<=2*1024**2
    total+=path.stat().st_size;assert total<=64*1024**2 and len(files)<512
    files.append(path)
dest=root/'mounted-tls-configuration.private.tar'
with tarfile.open(dest,'x') as archive:
 for index,path in enumerate(files):archive.add(str(path),arcname='files/'+str(index),recursive=False)
(root/'mounted-tls-mapping.private.json').write_text(json.dumps([str(p) for p in files]))
result.update(phase='permissions_config_backup_complete',mounted_configuration_files=len(files),mounted_configuration_bytes=total,tls_archive_sha256=hashlib.sha256(dest.read_bytes()).hexdigest(),utc=datetime.datetime.now(datetime.timezone.utc).isoformat())
(root/'permissions-backup-status.json').write_text(json.dumps(result,indent=2))
print(json.dumps(result))
'''

if __name__ == '__main__':
    compile(REMOTE, 'private-permission-backup', 'exec')
    result = json.loads(execute('production', REMOTE, timeout=240))
    dest = Path(__file__).resolve().parents[2] / 'docs/development/upstream-v091-integration/evidence'
    stamp = datetime.datetime.now(datetime.timezone.utc).strftime('%Y%m%dT%H%M%SZ')
    with (dest / ('closeout-production-permissions-backup-' + stamp + '.json')).open('x', encoding='utf8') as out:
        json.dump(result, out, indent=2)
        out.write('\n')
    print(json.dumps(result))
