"""Archive exact running production APP/Frontend/DocReader/MCP images without changing services."""
import json,sys
sys.path.insert(0,'E:/AIData/Codex/knowhub-quality-phase2-20261128/sid-release')
from quality_remote import execute
WORKER=r'''
import datetime,hashlib,json,os,pathlib,signal,subprocess,tarfile,time,traceback
os.umask(0o077)
root=pathlib.Path('/mnt/sata0/knowhub-release-closeout-20261206');assert root.resolve()==root and root.stat().st_mode&0o777==0o700
status=root/'rollback-images-status.json';assert not status.exists()
state={'phase':'preflight','pid':os.getpid(),'services_changed':False,'started_utc':datetime.datetime.now(datetime.timezone.utc).isoformat()}
def save():status.write_text(json.dumps(state,indent=2))
save();process=None
try:
 baseline=json.loads((root/'containers.private.json').read_text())[:4]
 rows=json.loads(subprocess.check_output(['docker','inspect']+[r['Id'] for r in baseline],timeout=15))
 assert all(a['Id']==b['Id'] and a['Image']==b['Image'] and a['State']['Running'] for a,b in zip(rows,baseline))
 ids=list(dict.fromkeys(r['Image'] for r in rows))
 images=json.loads(subprocess.check_output(['docker','image','inspect']+ids,timeout=15));estimated=sum(r['Size'] for r in images)
 capacity=estimated*12//10+512*1024**2;assert capacity<12*1024**3
 fs=os.statvfs(root);assert fs.f_bavail*fs.f_frsize>capacity+10*1024**3
 avail=next(int(l.split()[1])*1024 for l in pathlib.Path('/proc/meminfo').read_text().splitlines() if l.startswith('MemAvailable:'))
 full=float(dict(x.split('=') for x in pathlib.Path('/proc/pressure/io').read_text().splitlines()[1].split()[1:])['avg10'])
 assert avail>2*1024**3 and os.getloadavg()[0]<2*os.cpu_count() and full<10
 def deadline(*_):raise TimeoutError('bounded rollback image backup')
 signal.signal(signal.SIGALRM,deadline);signal.alarm(1200)
 dest=root/'rollback-images.tar';assert not dest.exists();digest=hashlib.sha256();size=0
 state.update(phase='exporting_exact_rollback_images',image_count=len(ids),image_ids=ids,maximum_bytes=capacity);save()
 with dest.open('xb') as out,(root/'rollback-image-export-errors.private.log').open('xb') as log:
  process=subprocess.Popen(['nice','-n','19','docker','image','save']+ids,stdout=subprocess.PIPE,stderr=log)
  last=time.monotonic()
  while True:
   b=process.stdout.read(1024**2)
   if not b:break
   size+=len(b);assert size<=capacity;out.write(b);digest.update(b)
   if time.monotonic()-last>15:state['bytes_exported']=size;save();last=time.monotonic()
  assert process.wait(timeout=90)==0
  out.flush();os.fsync(out.fileno())
 state.update(phase='verifying_rollback_archive_structure',bytes_exported=size,sha256=digest.hexdigest());save()
 with tarfile.open(dest,'r:') as tar:
  member=tar.getmember('manifest.json');assert member.size<1024**2
  manifest=json.load(tar.extractfile(member));configs=[]
  for m in manifest:
   config=tar.getmember(m['Config']);assert config.isfile() and config.size<2*1024**2
   raw=tar.extractfile(config).read();identity='sha256:'+hashlib.sha256(raw).hexdigest();assert identity in ids
   row=json.loads(raw);layers=row['rootfs']['diff_ids'];assert len(layers)==len(m['Layers'])
   for name,expected in zip(m['Layers'],layers):
    layer=tar.getmember(name);assert layer.isfile();h=hashlib.sha256()
    with tar.extractfile(layer) as stream:
     for b in iter(lambda:stream.read(2*1024**2),b''):h.update(b)
    assert 'sha256:'+h.hexdigest()==expected,'rollback layer digest mismatch'
   configs.append(identity)
  assert set(configs)==set(ids)
 after=json.loads(subprocess.check_output(['docker','inspect']+[r['Id'] for r in baseline],timeout=15))
 assert all(a['Id']==b['Id'] and a['Image']==b['Image'] and a['State']['Running'] for a,b in zip(after,baseline))
 state.update(phase='PASS_ROLLBACK_IMAGES_CONFIGS_AND_ALL_LAYERS_VERIFIED',finished_utc=datetime.datetime.now(datetime.timezone.utc).isoformat());save()
except BaseException as e:
 state.update(phase='FAILED_OR_UNKNOWN_PRESERVED_NO_REPLAY',error_type=type(e).__name__);save()
 with (root/'rollback-image-trace.private.log').open('a') as log:traceback.print_exc(file=log)
 if process and process.poll() is None:process.terminate()
finally:signal.alarm(0)
'''
if __name__=='__main__':
 assert len(sys.argv)==2 and sys.argv[1] in ('start','status')
 if sys.argv[1]=='start':
  code='import json,os,pathlib,subprocess\nos.umask(0o077)\nroot=pathlib.Path("/mnt/sata0/knowhub-release-closeout-20261206")\nassert not (root/"rollback-images-requested.json").exists() and not (root/"rollback-images-status.json").exists()\nsource='+repr(WORKER)+'\n(root/"rollback-images-worker.py").write_text(source)\nwith (root/"rollback-image-supervisor.private.log").open("xb") as log:\n p=subprocess.Popen(["python3",str(root/"rollback-images-worker.py")],stdin=subprocess.DEVNULL,stdout=log,stderr=log,start_new_session=True)\nresult={"pid":p.pid,"phase":"requested_once","services_changed":False}\n(root/"rollback-images-requested.json").write_text(json.dumps(result));print(json.dumps(result))'
 else:code='import pathlib;print(pathlib.Path("/mnt/sata0/knowhub-release-closeout-20261206/rollback-images-status.json").read_text())'
 compile(code,'rollback-images-operation','exec')
 print(execute('production',code,timeout=30))
