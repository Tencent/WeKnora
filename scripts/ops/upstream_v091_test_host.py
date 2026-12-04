"""Stage and test only this task on the existing pinned ordinary-user test host.

Uses the established DPAPI connector; credentials never enter archives/receipts.
No production services, host configuration, old data, or queues are modified.
"""
import argparse
import hashlib
import importlib.util
import json
import logging
from pathlib import Path
import shlex
import subprocess
import tarfile

ROOT = Path(__file__).resolve().parents[2]
PARENT = "/mnt/sata0/knowhub-feishu-v2-builds/upstream-v091-20261202"


def resource_guard_source():
    return (ROOT / "scripts/ops/upstream_v091_resource_guard.py").read_text(encoding="utf8")


def require_remote_resources(client, action, planned_disk_bytes):
    code = (
        "import json,os,socket\n"
        "assert socket.gethostname()=='aqyfzx10' and os.geteuid()==1000\n"
        "namespace={'__name__':'task_resource_guard'}\n"
        f"exec({resource_guard_source()!r},namespace)\n"
        f"print(json.dumps(namespace['require_admission']({action!r},{planned_disk_bytes})))\n"
    )
    return json.loads(execute(client, code, 30))


def worker_resource_bootstrap(remote, action):
    # The process-held lease survives the launcher's SSH disconnect. A second
    # worker fails before creating containers; a daemon timeout is never retried.
    return (
        "_resource_namespace={'__name__':'task_resource_guard'}\n"
        f"exec({resource_guard_source()!r},_resource_namespace)\n"
        f"_resource_lease=_resource_namespace['acquire_execution_lease']({PARENT!r})\n"
        "try:\n"
        f" _resource_receipt=_resource_namespace['require_admission']({action!r})\n"
        "except Exception as _resource_error:\n"
        f" __import__('pathlib').Path({remote!r},'resource-admission.json').write_text("
        "__import__('json').dumps({'status':'BLOCKED','error':str(_resource_error)}))\n"
        " raise\n"
        f"__import__('pathlib').Path({remote!r},'resource-admission.json').write_text("
        "__import__('json').dumps(_resource_receipt))\n"
    )


def connect():
    import paramiko

    # Same CurrentUser-DPAPI credential and pinned known_hosts. A saturated
    # host fails promptly; timed-out launches must be inspected, never replayed.
    spec = importlib.util.spec_from_file_location("crypto", "E:/AIData/Codex/sourceid-ssh.py")
    crypto = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(crypto)
    logging.getLogger("paramiko.transport").setLevel(logging.CRITICAL)
    client = paramiko.SSHClient()
    client.load_host_keys(str(Path.home() / ".ssh/known_hosts"))
    client.set_missing_host_key_policy(paramiko.RejectPolicy())
    password = crypto.crypt(Path("E:/AIData/Codex/secure/sourceid-test-host.ssh.dpapi").read_bytes(), False).decode()
    try:
        client.connect("172.30.232.42", username="aqyfzx", password=password, allow_agent=False,
                       look_for_keys=False, timeout=10, banner_timeout=15, auth_timeout=15)
    finally:
        password = None
    return client


def execute(client, code, timeout=120):
    _, out, err = client.exec_command("python3 -u -c " + shlex.quote(code), timeout=timeout)
    body, error = out.read(), err.read()
    exit_code = out.channel.recv_exit_status()
    if exit_code:
        raise RuntimeError("remote script failed: " + error.decode("utf-8", "replace")[-2000:])
    return body.decode("utf-8")


WORKER = r'''
import datetime,hashlib,json,os,pathlib,socket,subprocess,time
assert socket.gethostname()=='aqyfzx10' and os.geteuid()==1000
root=pathlib.Path(ROOT);assert root.resolve()==root and root.stat().st_uid==os.geteuid()
source=root/'source';results=root/'results';results.mkdir(exist_ok=True)
artifacts=root/'artifacts'
assert (artifacts/'source-sha.txt').read_text().strip()==SHA
for line in (artifacts/'SHA256SUMS').read_text().splitlines():
 digest,name=line.split();p=artifacts/name
 assert name in ('service.test','metric.test','source-sha.txt')
 assert hashlib.sha256(p.read_bytes()).hexdigest()==digest
rows=[]
def run(name,argv,timeout=1800):
 row={'name':name,'started_utc':datetime.datetime.now(datetime.timezone.utc).isoformat()}
 with (results/(name+'.log')).open('xb') as log:
  try:row['exit_code']=subprocess.run(argv,stdout=log,stderr=subprocess.STDOUT,timeout=timeout).returncode
  except subprocess.TimeoutExpired:row['exit_code']=124
 row['status']='PASS' if row['exit_code']==0 else 'FAIL';rows.append(row)
 (results/'results.json').write_text(json.dumps({'source_sha':SHA,'scope':'isolated Linux and ParadeDB regression; not production acceptance','checks':rows},indent=2))
 if row['exit_code']:raise RuntimeError(name+' failed')
project='knowhub-upstream-v091-'+SHA[:12]
pg=project+'-postgres'
try:
 run('image-material',['docker','image','inspect','knowhub-build/golang:1.26-bookworm-ustc','paradedb/paradedb:v0.22.2-pg17'],120)
 run('postgres-create',['docker','run','-d','--name',pg,'--label','knowhub.task=upstream-v091',
  '--network','none','--memory','512m','--memory-swap','512m','--cpus','1','--pids-limit','256',
  '--tmpfs','/var/lib/postgresql/data:rw,size=256m',
  '-e','POSTGRES_HOST_AUTH_METHOD=trust','-e','POSTGRES_DB=upstream_v091','paradedb/paradedb:v0.22.2-pg17',
  'postgres','-c','shared_buffers=64MB','-c','max_connections=20'],120)
 ready=False
 for i in range(60):
  p=subprocess.run(['docker','exec',pg,'pg_isready','-U','postgres','-d','upstream_v091'],capture_output=True,timeout=30)
  if p.returncode==0:ready=True;break
  time.sleep(1)
 assert ready,'disposable PostgreSQL did not become ready'
 common=['docker','run','--rm','--label','knowhub.task=upstream-v091','--network','container:'+pg,
  '--cpus','1','--memory','1g','--memory-swap','1g','--pids-limit','256',
  '-v',str(source)+':/source:ro','-v',str(artifacts)+':/artifacts:ro',
  '-v','/home/aqyfzx/go/pkg/mod:/home/aqyfzx/go/pkg/mod:ro',
  '-e','GOMAXPROCS=1','-e','JIEBA_DICT_DIR=/home/aqyfzx/go/pkg/mod/github.com/yanyiwu/gojieba@v1.4.7/deps/cppjieba/dict',
  '-e','WEKNORA_UPSTREAM_TEST_POSTGRES_DSN=postgres://postgres@127.0.0.1:5432/upstream_v091?sslmode=disable',
  '-w','/source/internal/application/service','knowhub-build/golang:1.26-bookworm-ustc']
 run('linux-metric',common+['/artifacts/metric.test','-test.v'],300)
 run('linux-retrieval',common+['/artifacts/service.test','-test.v','-test.run',
  'TestUpstreamV091|TestSearchHydrates|TestSearchRejectsChunk|TestIsSearchableChunk|TestHybridSearchWithRerank|TestResolveEmbedding|TestValidateQueryEmbeddingDimension|TestGetQueryEmbedding'],600)
 (results/'done.json').write_text(json.dumps({'status':'PASS','source_sha':SHA,'production_changes':False}))
except Exception as error:
 (results/'done.json').write_text(json.dumps({'status':'FAIL','source_sha':SHA,'error':str(error),'production_changes':False}))
'''


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("action", choices=["preflight", "stage", "artifacts", "start", "status", "cleanup",
                                          "start-engine", "engine-status"])
    parser.add_argument("--sha", required=True)
    parser.add_argument("--artifact-dir", type=Path)
    args = parser.parse_args()
    sha = subprocess.check_output(["git", "rev-parse", args.sha + "^{commit}"], cwd=ROOT).decode().strip()
    remote = PARENT + "/" + sha[:12]
    guard = ("import os,pathlib,socket,json; "
             "assert socket.gethostname()=='aqyfzx10' and os.geteuid()==1000; "
             f"root=pathlib.Path({remote!r}); ")
    with connect() as client:
        if args.action == "cleanup":
            code = guard + r'''
import datetime,shutil,subprocess
before=shutil.disk_usage('/mnt/sata0')
p=subprocess.run(['docker','image','prune','--force','--filter','until=168h'],capture_output=True,text=True,timeout=600)
after=shutil.disk_usage('/mnt/sata0')
print(json.dumps({'observed_utc':datetime.datetime.now(datetime.timezone.utc).isoformat(),
 'authorization':'user authorized historical image and backup cleanup on 2026-12-02',
 'scope':'dangling images older than seven days; Docker retains all container references',
 'exit_code':p.returncode,'free_before_bytes':before.free,'free_after_bytes':after.free,
 'free_delta_bytes':after.free-before.free,'docker_output':p.stdout,'error':p.stderr,
 'volumes_removed':False,'containers_removed':False,'backups_removed':False}))
'''
            body = execute(client, code, 650)
            data = json.loads(body)
            evidence = ROOT / "docs/development/upstream-v091-integration/evidence"
            evidence.mkdir(parents=True, exist_ok=True)
            (evidence / "test-host-image-cleanup.json").write_text(json.dumps(data, indent=2) + "\n", encoding="utf-8")
            print(json.dumps({k: v for k, v in data.items() if k not in ("docker_output", "error")}))
        elif args.action == "preflight":
            code = guard + "\nimport subprocess\n"
            code += "for args in [['df','-h','/mnt/sata0'],['free','-m'],['uptime'],['docker','image','inspect','knowhub-build/golang:1.26-bookworm-ustc','--format','{{.Id}}']]:\n p=subprocess.run(args,capture_output=True,text=True,timeout=90);print(json.dumps({'command':args,'exit_code':p.returncode,'stdout':p.stdout}),flush=True)\n"
            print(execute(client, code, 150))
        elif args.action == "stage":
            archive = ROOT / ".git/upstream-v091-candidate.tar.gz"
            subprocess.run(["git", "-c", "core.autocrlf=false", "-c", "core.eol=lf", "archive",
                            "--format=tar.gz", "--output=" + str(archive), sha], cwd=ROOT, check=True)
            digest = hashlib.sha256(archive.read_bytes()).hexdigest()
            with tarfile.open(archive) as source_archive:
                peak = archive.stat().st_size + sum(m.size for m in source_archive.getmembers() if m.isfile())
            require_remote_resources(client, args.action, peak)
            code = guard + "\nbase=root.parent.parent;assert base.resolve()==base and base.stat().st_uid==os.geteuid();root.parent.mkdir(mode=0o700,exist_ok=True);root.mkdir(mode=0o700,exist_ok=True);assert root.resolve()==root and root.stat().st_uid==os.geteuid()\n"
            execute(client, code)
            with client.open_sftp() as sftp:
                try:
                    existing = sftp.stat(remote + "/source.tar.gz")
                    assert existing.st_size == archive.stat().st_size, "existing archive differs; refuse overwrite"
                except FileNotFoundError:
                    with sftp.open(remote + "/source.tar.gz", "wx") as out, archive.open("rb") as incoming:
                        out.set_pipelined(True)
                        while data := incoming.read(1024 * 1024):
                            out.write(data)
                    sftp.chmod(remote + "/source.tar.gz", 0o600)
            code = guard + f"\nimport hashlib,tarfile\narchive=root/'source.tar.gz';assert hashlib.sha256(archive.read_bytes()).hexdigest()=={digest!r}\nsource=root/'source';source.mkdir(mode=0o700,exist_ok=True)\nif (root/'manifest.json').exists():\n assert json.loads((root/'manifest.json').read_text())['source_sha']=={sha!r}\n print('already staged');raise SystemExit(0)\nassert not any(source.iterdir()),'partial extraction must be inspected before resume'\nwith tarfile.open(archive) as tar:\n for m in tar.getmembers():\n  target=(source/m.name).resolve();assert source in target.parents or source==target\n  if m.issym():assert source in (target.parent/m.linkname).resolve().parents\n tar.extractall(source)\n(root/'manifest.json').write_text(json.dumps({{'source_sha':{sha!r},'archive_sha256':{digest!r}}}))\nprint(json.dumps({{'source_sha':{sha!r},'archive_sha256':{digest!r},'status':'STAGED'}}))\n"
            print(execute(client, code))
        elif args.action == "artifacts":
            assert args.artifact_dir is not None
            assert (args.artifact_dir / "source-sha.txt").read_text().strip() == sha
            peak = sum((args.artifact_dir / name).stat().st_size
                       for name in ("service.test", "metric.test", "source-sha.txt", "SHA256SUMS"))
            require_remote_resources(client, args.action, peak)
            execute(client, guard + "(root/'artifacts').mkdir(mode=0o700);print('artifact directory prepared')")
            with client.open_sftp() as sftp:
                for name in ("service.test", "metric.test", "source-sha.txt", "SHA256SUMS"):
                    local = args.artifact_dir / name
                    with sftp.open(remote + "/artifacts/" + name, "wx") as out, local.open("rb") as incoming:
                        out.set_pipelined(True)
                        while data := incoming.read(1024 * 1024):
                            out.write(data)
                    sftp.chmod(remote + "/artifacts/" + name, 0o700 if name.endswith(".test") else 0o600)
            print(json.dumps({"source_sha": sha, "status": "ARTIFACTS_STAGED"}))
        elif args.action == "start-engine":
            require_remote_resources(client, args.action, 1024**3)
            operator = subprocess.check_output(["git", "rev-parse", "HEAD"], cwd=ROOT).decode().strip()
            worker = subprocess.check_output(
                ["git", "show", operator + ":scripts/ops/upstream_v091_engine_regression.py"], cwd=ROOT)
            worker = worker_resource_bootstrap(remote, args.action).encode("utf8") + worker
            digest = hashlib.sha256(worker).hexdigest()
            name = "engine-worker-" + digest + ".py"
            execute(client, guard + "\nassert root.resolve()==root and root.stat().st_uid==os.geteuid()\n"
                    + f"assert json.loads((root/'manifest.json').read_text())['source_sha']=={sha!r}\n"
                    + "assert not (root/'engine-worker.pid').exists() and not (root/'api-results').exists(),"
                    + "'already launched; inspect instead of replaying'\n")
            with client.open_sftp() as sftp:
                with sftp.open(remote + "/" + name, "wx") as outgoing:
                    outgoing.write(worker)
                sftp.chmod(remote + "/" + name, 0o600)
            code = guard + f"\nimport hashlib,subprocess\nworker=root/{name!r}\n"
            code += f"assert hashlib.sha256(worker.read_bytes()).hexdigest()=={digest!r}\n"
            code += "log=(root/'engine-worker.log').open('xb')\n"
            code += f"p=subprocess.Popen(['python3','-u',str(worker),str(root),{sha!r}],"
            code += "stdout=log,stderr=subprocess.STDOUT,start_new_session=True)\n"
            code += "(root/'engine-worker.pid').write_text(str(p.pid))\n"
            code += f"(root/'engine-worker-provenance.json').write_text(json.dumps({{'harness_sha256':{digest!r},"
            code += f"'source_sha':{sha!r},'operator_revision':{operator!r}}}))\n"
            code += f"print(json.dumps({{'status':'STARTED','pid':p.pid,'source_sha':{sha!r}}}))\n"
            print(execute(client, code))
        elif args.action == "engine-status":
            code = guard + "\nresult={'manifest':json.loads((root/'manifest.json').read_text())}\n"
            code += "for name in ['results.json','done.json']:\n p=root/'api-results'/name\n"
            code += " if p.exists():result[name]=json.loads(p.read_text())\n"
            code += "result['harness']=json.loads((root/'engine-worker-provenance.json').read_text())\n"
            code += "admission=root/'resource-admission.json'\nif admission.exists():result['resource_admission']=json.loads(admission.read_text())\n"
            code += "result['worker_tail']=(root/'engine-worker.log').read_text()[-3000:]\n"
            code += "print(json.dumps(result))\n"
            data = json.loads(execute(client, code))
            evidence = ROOT / "docs/development/upstream-v091-integration/evidence"
            evidence.mkdir(parents=True, exist_ok=True)
            path = evidence / ("test-host-" + sha[:12] + "-engine.json")
            path.write_text(json.dumps(data, indent=2) + "\n", encoding="utf-8")
            print(json.dumps(data))
        elif args.action == "start":
            require_remote_resources(client, args.action, 1024**3)
            guarded_worker = worker_resource_bootstrap(remote, args.action) + WORKER
            code = guard + f"\nimport subprocess\nassert json.loads((root/'manifest.json').read_text())['source_sha']=={sha!r}\nassert not (root/'worker.pid').exists(),'already started; inspect results instead of retrying'\nworker=root/'worker.py';worker.write_text('ROOT='+{remote!r}.__repr__()+'\\nSHA='+{sha!r}.__repr__()+'\\n'+{guarded_worker!r})\nlog=(root/'worker.log').open('xb');p=subprocess.Popen(['python3','-u',str(worker)],stdout=log,stderr=subprocess.STDOUT,start_new_session=True);(root/'worker.pid').write_text(str(p.pid));print(json.dumps({{'pid':p.pid,'source_sha':{sha!r},'status':'STARTED'}}))\n"
            print(execute(client, code))
        else:
            code = guard + "\nresult={'manifest':json.loads((root/'manifest.json').read_text())}\n"
            code += "for name in ['results.json','done.json']:\n p=root/'results'/name\n"
            code += " if p.exists():result[name]=json.loads(p.read_text())\n"
            code += "p=root/'worker.log'\nif p.exists():result['worker_tail']=p.read_text()[-3000:]\n"
            code += "admission=root/'resource-admission.json'\n"
            code += "if admission.exists():result['resource_admission']=json.loads(admission.read_text())\n"
            code += "print(json.dumps(result))\n"
            body = execute(client, code)
            data = json.loads(body)
            evidence = ROOT / "docs/development/upstream-v091-integration/evidence"
            evidence.mkdir(parents=True, exist_ok=True)
            (evidence / ("test-host-" + sha[:12] + ".json")).write_text(json.dumps(data, indent=2) + "\n", encoding="utf-8")
            print(body)


if __name__ == "__main__":
    main()
