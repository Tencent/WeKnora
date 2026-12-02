import json
import os
import subprocess
import sys
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from threading import Thread


import pytest


@pytest.mark.parametrize("mode", ["full", "incremental"])
def test_one_source_via_weknora_http(tmp_path, mode):
    docs, jobs = {}, []

    class API(BaseHTTPRequestHandler):
        def handle_request(self):
            assert self.headers['X-API-Key'] == 'isolated-key'
            path = self.path.removeprefix('/api/v1')
            raw_body = self.rfile.read(int(self.headers.get('Content-Length', 0)))
            body = json.loads(raw_body) if raw_body else None
            if path == '/knowledge-bases/test/knowledge/manual' and self.command == 'POST':
                assert body['status'] == 'draft'
                kid = str(len(docs) + 1)
                docs[kid] = {'id': kid, 'parse_status': 'draft'}
                data = docs[kid]
            elif path.startswith('/knowledge/manual/') and self.command == 'PUT':
                kid = path.split('/')[-1]
                assert body['status'] == 'publish'
                docs[kid].update(parse_status='pending', content=body['content'])
                jobs.append(kid)
                data = docs[kid]
            elif path.endswith('/reparse') and self.command == 'POST':
                kid = path.split('/')[-2]
                assert docs[kid]['parse_status'] == 'failed'
                docs[kid]['parse_status'] = 'pending'
                jobs.append(kid)
                data = docs[kid]
            elif path == '/knowledge-search' and self.command == 'POST':
                assert len(body['knowledge_ids']) == 1 and 'knowledge_base_ids' not in body
                data = [{'knowledge_id': kid, 'content': docs[kid]['content']}
                        for kid in body['knowledge_ids'] if docs[kid]['parse_status'] == 'completed']
            else:
                assert self.command == 'GET' and path.startswith('/knowledge/')
                data = docs[path.split('/')[-1]]
            self.send_response(200)
            self.end_headers()
            self.wfile.write(json.dumps({'data': data}).encode())

        do_GET = do_POST = do_PUT = handle_request

    source = Path.home() / 'GitHub/wf_dhxx'
    sha = '606df21c9cbf7ccc03e357dd9ed6e10dc65aca4c'
    rule = 'doc/天命台条件限制.md'
    # Portable equivalent when the separately managed real sample is not present.
    real = subprocess.run(['git', '-C', str(source), 'cat-file', 'blob', f'{sha}:{rule}'], capture_output=True)
    if real.returncode:
        source = tmp_path / 'repo'
        source.mkdir()
        rule = 'rule.md'
        (source / rule).write_text('神兵升级：条件 71 使用天命台节点 ID。')
        subprocess.run(['git', 'init', '-q', source], check=True)
        subprocess.run(['git', '-C', source, 'add', rule], check=True)
        subprocess.run(['git', '-C', source, '-c', 'user.name=QA', '-c', 'user.email=qa@example.test',
                        '-c', 'commit.gpgsign=false', 'commit', '-qm', 'sample'], check=True)
        sha = subprocess.check_output(['git', '-C', source, 'rev-parse', 'HEAD'], text=True).strip()
        raw = (source / rule).read_bytes()
    else:
        raw = real.stdout
    renamed = tmp_path / 'renamed.md'
    renamed.write_bytes(raw)
    changed = tmp_path / 'revision.md'
    changed.write_bytes(raw + '\n候选修改：条件 71 暂停使用。\n'.encode())
    spec = tmp_path / 'source.json'
    spec.write_text(json.dumps({'logical_document': 'rule', 'clause': '71', 'project': 'planning',
                                'path': rule, 'location': 'condition 71'}))
    with ThreadingHTTPServer(('127.0.0.1', 0), API) as server:
        thread = Thread(target=server.serve_forever)
        thread.start()
        try:
            def pilot(*args, ok=True):
                result = subprocess.run([sys.executable, Path(__file__).with_name('iteration_pilot.py'),
                                         '--state', tmp_path / 'state.json', '--base-url',
                                         f'http://127.0.0.1:{server.server_port}', '--kb-id', 'test',
                                         '--index-profile', 'test', '--mode', mode, *args], capture_output=True, text=True,
                                        env={**os.environ, 'WEKNORA_API_KEY': 'isolated-key'})
                assert (result.returncode == 0) == ok, result.stderr
                return json.loads(result.stdout) if ok else result.stderr

            pilot('init', spec)
            a = pilot('sync', source, sha)
            pilot('confirm', a['ref'], '条件 71', '--expect', '71', ok=False)
            docs[a['id']]['parse_status'] = 'completed'
            current = pilot('confirm', a['ref'], '条件 71', '--expect', '71')
            assert current['origin']['commit'] == sha
            assert current['source']['location'] == 'condition 71'
            duplicate = pilot('upload', renamed)
            assert duplicate['sha256'] == a['sha256']
            if mode == 'incremental':
                assert duplicate['reused'] and duplicate['id'] == a['id'] and jobs == [a['id']]
            else:
                assert not duplicate['reused'] and duplicate['id'] != a['id']
                assert jobs == [a['id'], duplicate['id']]
                docs[duplicate['id']]['parse_status'] = 'completed'
            repeat = pilot('query', '条件 71', '--candidate', duplicate['ref'])
            assert repeat['hits'][0]['content'] == raw.decode()
            assert len(pilot('status')['receipts']) == 2
            b = pilot('upload', changed)
            ingest_jobs = len(jobs)
            assert ingest_jobs == (2 if mode == 'incremental' else 3)
            docs[b['id']]['parse_status'] = 'failed'
            assert pilot('query', '条件 71')['knowledge_id'] == a['id']
            pilot('retry', b['ref'])
            assert len(jobs) == ingest_jobs + 1 and jobs[-1] == b['id']
            docs[b['id']]['parse_status'] = 'completed'
            preview = pilot('query', '条件 71', '--candidate', b['ref'])
            assert '候选修改' in preview['hits'][0]['content']
            assert pilot('query', '条件 71')['hits'][0]['content'] == raw.decode()
            assert all(item['receipt_to_readback_ms'] >= 0 for item in (current, repeat, preview))
        finally:
            server.shutdown()
            thread.join()
