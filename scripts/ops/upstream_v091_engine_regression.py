"""Task-only disposable regressions via the healthy local Engine API, no CLI."""
import datetime
import hashlib
import http.client
import json
import os
from pathlib import Path
import socket
import struct
import sys
import time
from urllib.parse import quote, urlencode

if '_resource_lease' not in globals():
    raise RuntimeError('BLOCKED: launch through upstream_v091_test_host.py with resource admission and lease')

ROOT = Path(sys.argv[1])
SHA = sys.argv[2]
assert socket.gethostname() == 'aqyfzx10' and os.geteuid() == 1000
assert ROOT == Path('/mnt/sata0/knowhub-feishu-v2-builds/upstream-v091-20261202') / SHA[:12]
assert ROOT.resolve() == ROOT and ROOT.stat().st_uid == 1000
assert json.loads((ROOT / 'manifest.json').read_text())['source_sha'] == SHA
RESULTS = ROOT / 'api-results'
RESULTS.mkdir(mode=0o700)
ARTIFACTS = ROOT / 'artifacts'
assert (ARTIFACTS / 'source-sha.txt').read_text().strip() == SHA
for line in (ARTIFACTS / 'SHA256SUMS').read_text().splitlines():
    digest, name = line.split()
    assert name in ('service.test', 'metric.test', 'source-sha.txt')
    assert hashlib.sha256((ARTIFACTS / name).read_bytes()).hexdigest() == digest
PROJECT = 'knowhub-upstream-v091-api-' + SHA[:12]
rows = []


def api(method, path, body=None, raw=False):
    connection = http.client.HTTPConnection('localhost', timeout=30)
    connection.sock = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
    connection.sock.settimeout(30)
    connection.sock.connect('/var/run/docker.sock')
    payload = json.dumps(body).encode() if body is not None else None
    try:
        connection.request(method, '/v1.42' + path, payload,
                           {'Content-Type': 'application/json'} if payload is not None else {})
        response = connection.getresponse()
        data = response.read(32 * 1024 * 1024)
        if response.status not in (200, 201, 204):
            raise RuntimeError('Engine API status %s: %s' % (response.status, data[:500].decode('utf8', 'replace')))
        return data if raw else json.loads(data) if data else None
    finally:
        connection.close()


def inspect_owned(identifier):
    value = api('GET', '/containers/' + identifier + '/json')
    assert value['Config']['Labels'].get('knowhub.task') == 'upstream-v091'
    assert value['Config']['Labels'].get('knowhub.source') == SHA
    return value


def create(name, image, command, host, env=None, **extra):
    # Admission verifies kernel support first; never silently rely on an
    # unsupported memory-only limit while swap remains unlimited.
    assert host.get('Memory', 0) > 0
    host = dict(host, MemorySwap=host['Memory'])
    host.setdefault('PidsLimit', 256)
    api('GET', '/images/' + quote(image, safe='') + '/json')
    value = {'Image': image, 'Cmd': command, 'Labels': {'knowhub.task': 'upstream-v091', 'knowhub.source': SHA},
             'HostConfig': host, 'Env': env or [], **extra}
    identifier = api('POST', '/containers/create?' + urlencode({'name': PROJECT + '-' + name}), value)['Id']
    inspect_owned(identifier)
    api('POST', '/containers/' + identifier + '/start')
    return identifier


def decoded_logs(data):
    output = bytearray()
    while len(data) >= 8 and data[0] in (0, 1, 2) and data[1:4] == b'\x00\x00\x00':
        length = struct.unpack('>I', data[4:8])[0]
        output.extend(data[8:8 + length])
        data = data[8 + length:]
    output.extend(data)
    return bytes(output)


def run_test(name, image, command, host, env):
    started = datetime.datetime.now(datetime.timezone.utc).isoformat()
    identifier = create(name, image, command, host, env,
                        WorkingDir='/source/internal/application/service', Entrypoint=[])
    deadline = time.monotonic() + 600
    while time.monotonic() < deadline:
        state = inspect_owned(identifier)['State']
        if not state['Running']:
            break
        time.sleep(2)
    else:
        api('POST', '/containers/' + identifier + '/stop?t=10')
        raise RuntimeError(name + ' timed out; only own test container stopped')
    body = decoded_logs(api('GET', '/containers/' + identifier + '/logs?stdout=1&stderr=1', raw=True))
    (RESULTS / (name + '.log')).write_bytes(body)
    row = {'name': name, 'status': 'PASS' if state['ExitCode'] == 0 else 'FAIL', 'exit_code': state['ExitCode'],
           'container_id': identifier, 'started_utc': started, 'log_sha256': hashlib.sha256(body).hexdigest()}
    rows.append(row)
    (RESULTS / 'results.json').write_text(json.dumps({'source_sha': SHA, 'checks': rows}, indent=2))
    if row['status'] != 'PASS':
        raise RuntimeError(name + ' failed; exact logs retained')


postgres = None
try:
    available = int(next(line.split()[1] for line in Path('/proc/meminfo').read_text().splitlines()
                         if line.startswith('MemAvailable:'))) * 1024
    assert available >= 1536 * 1024 * 1024, 'less than isolated 1.5GiB runtime headroom'
    postgres = create('postgres', 'paradedb/paradedb:v0.22.2-pg17',
                      ['postgres', '-c', 'shared_buffers=64MB', '-c', 'max_connections=20'],
                      {'NetworkMode': 'none', 'Memory': 512 * 1024 * 1024, 'NanoCpus': 1000000000,
                       'Tmpfs': {'/var/lib/postgresql/data': 'rw,size=256m'}},
                      ['POSTGRES_HOST_AUTH_METHOD=trust', 'POSTGRES_DB=upstream_v091'],
                      Healthcheck={'Test': ['CMD', 'pg_isready', '-U', 'postgres', '-d', 'upstream_v091'],
                                   'Interval': 2000000000, 'Timeout': 3000000000, 'Retries': 30})
    for _ in range(60):
        if inspect_owned(postgres)['State'].get('Health', {}).get('Status') == 'healthy':
            break
        time.sleep(2)
    else:
        raise RuntimeError('isolated PostgreSQL readiness timeout')
    host = {'NetworkMode': 'container:' + postgres, 'Memory': 1024 * 1024 * 1024,
            'NanoCpus': 1000000000, 'PidsLimit': 256,
            'Binds': [str(ROOT / 'source') + ':/source:ro', str(ARTIFACTS) + ':/artifacts:ro',
                      '/home/aqyfzx/go/pkg/mod:/home/aqyfzx/go/pkg/mod:ro']}
    env = ['GOMAXPROCS=1', 'JIEBA_DICT_DIR=/home/aqyfzx/go/pkg/mod/github.com/yanyiwu/gojieba@v1.4.7/deps/cppjieba/dict',
           'WEKNORA_UPSTREAM_TEST_POSTGRES_DSN=postgres://postgres@127.0.0.1:5432/upstream_v091?sslmode=disable']
    image = 'knowhub-build/golang:1.26-bookworm-ustc'
    run_test('linux-metric', image, ['/artifacts/metric.test', '-test.v'], host, env)
    pattern = ('TestUpstreamV091|TestSearchHydrates|TestSearchRejectsChunk|TestIsSearchableChunk|'
               'TestHybridSearchWithRerank|TestResolveEmbedding|TestValidateQueryEmbeddingDimension|'
               'TestGetQueryEmbedding|TestApplyParserRuleOverrides|TestEvaluation|TestPortalSearchParentSlots|'
               'TestPortalSourceLocators|TestPortalSearchHydrates|ParentSlot|SearchParentPool')
    run_test('linux-retrieval', image, ['/artifacts/service.test', '-test.v', '-test.run', pattern], host, env)
    status = {'status': 'PASS', 'source_sha': SHA, 'scope': 'real test-server synthetic regression, not business A/B',
              'business_mutations': False, 'production_changes': False}
except Exception as error:
    status = {'status': 'FAIL', 'source_sha': SHA, 'error': str(error), 'production_changes': False}
finally:
    if postgres:
        try:
            if inspect_owned(postgres)['State']['Running']:
                api('POST', '/containers/' + postgres + '/stop?t=15')
        except Exception as error:
            status['stop_error'] = str(error)
            status['status'] = 'FAIL'
    (RESULTS / 'done.json').write_text(json.dumps(status, indent=2))
    print(json.dumps(status), flush=True)
