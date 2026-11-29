#!/usr/bin/env python3
"""Isolated real-nginx/SSE experiment. Never starts KnowHub or any consumers."""
import argparse
import datetime as dt
import hashlib
import http.client
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import json
import os
from pathlib import Path
import shutil
import signal
import socket
import subprocess
import threading
import time
from urllib.parse import parse_qs, urlsplit


def require(condition, message):
    if not condition:
        raise RuntimeError(message)


class Timeline:
    def __init__(self, path):
        self.path = path
        self.lock = threading.Lock()
        self.started = time.monotonic()
        self.events = []

    def record(self, event, **values):
        row = dict(event=event, elapsed_seconds=time.monotonic()-self.started,
                   utc=dt.datetime.now(dt.timezone.utc).isoformat())
        row.update(values)
        with self.lock:
            self.events.append(row)
            with self.path.open('a', encoding='utf-8') as f:
                f.write(json.dumps(row, sort_keys=True)+'\n')

    def contains(self, event, **matches):
        with self.lock:
            return any(x['event'] == event and all(x.get(k) == v for k, v in matches.items())
                       for x in self.events)


class Backend:
    def __init__(self, name, timeline):
        self.name, self.timeline = name, timeline
        self.stopping = threading.Event()
        backend = self

        class Handler(BaseHTTPRequestHandler):
            protocol_version = 'HTTP/1.1'

            def log_message(self, *args):
                pass

            def do_GET(self):
                path = urlsplit(self.path)
                if path.path == '/whoami':
                    body = json.dumps(dict(backend=backend.name)).encode()
                    self.send_response(200)
                    self.send_header('Content-Type', 'application/json')
                    self.send_header('Content-Length', str(len(body)))
                    self.end_headers()
                    self.wfile.write(body)
                    return
                if path.path not in ('/stream', '/timeout-stream', '/no-tail'):
                    self.send_error(404)
                    return
                query = parse_qs(path.query)
                count = min(100, max(1, int(query.get('count', ['20'])[0])))
                interval = min(.2, max(.01, float(query.get('interval', ['.05'])[0])))
                tail = path.path != '/no-tail'
                backend.timeline.record('stream_started', backend=backend.name, path=path.path)
                self.send_response(200)
                self.send_header('Content-Type', 'text/event-stream')
                self.send_header('Cache-Control', 'no-cache')
                self.send_header('X-Accel-Buffering', 'no')
                self.send_header('Connection', 'close')
                self.end_headers()
                self.close_connection = True
                try:
                    for seq in range(1, count+1):
                        if backend.stopping.is_set():
                            return
                        payload = json.dumps(dict(backend=backend.name, seq=seq))
                        self.wfile.write(('id: '+str(seq)+'\nevent: chunk\ndata: '+payload+'\n\n').encode())
                        self.wfile.flush()
                        if path.path == '/timeout-stream' and seq == 2:
                            backend.stopping.wait(2)
                        elif backend.stopping.wait(interval):
                            return
                    if tail:
                        payload = json.dumps(dict(backend=backend.name, count=count))
                        self.wfile.write(('event: done\ndata: '+payload+'\n\n').encode())
                        self.wfile.flush()
                    backend.timeline.record('stream_finished', backend=backend.name,
                                            path=path.path, terminal_sent=tail)
                except (BrokenPipeError, ConnectionResetError, OSError):
                    backend.timeline.record('client_disconnected', backend=backend.name, path=path.path)

        self.server = ThreadingHTTPServer(('127.0.0.1', 0), Handler)
        self.server.daemon_threads = True
        self.thread = threading.Thread(target=self.server.serve_forever,
                                       kwargs=dict(poll_interval=.05), daemon=True)
        self.thread.start()
        self.port = self.server.server_address[1]

    def stop_accepting(self):
        self.server.shutdown()
        self.thread.join(2)
        self.timeline.record('backend_listener_stopped', backend=self.name)

    def close(self):
        self.stopping.set()
        self.server.shutdown()
        self.server.server_close()
        self.thread.join(2)


def wait_until(predicate, seconds=5):
    until = time.monotonic()+seconds
    while time.monotonic() < until:
        if predicate():
            return True
        time.sleep(.05)
    return False


def identity(port):
    connection = http.client.HTTPConnection('127.0.0.1', port, timeout=2)
    try:
        connection.request('GET', '/whoami', headers={'Connection': 'close'})
        response = connection.getresponse()
        require(response.status == 200, 'identity HTTP status failed')
        return json.loads(response.read())['backend']
    finally:
        connection.close()


def is_backend(port, expected):
    try:
        return identity(port) == expected
    except (OSError, http.client.HTTPException):
        return False


def read_stream(port, path, timeline, first=None, cancel_after=None):
    started = time.monotonic()
    result = dict(path=path, chunks=[], terminal=False, classification='not_started')
    connection = http.client.HTTPConnection('127.0.0.1', port, timeout=6)
    response = None
    try:
        connection.request('GET', path, headers={'Connection': 'close'})
        response = connection.getresponse()
        result['http_status'] = response.status
        require(response.status == 200, 'SSE HTTP status failed')
        event, data = '', ''
        while True:
            line = response.readline()
            if not line:
                result['classification'] = 'complete' if result['terminal'] else 'eof_without_terminal'
                break
            line = line.decode().rstrip('\r\n')
            if line.startswith('event: '):
                event = line[7:]
            elif line.startswith('data: '):
                data = line[6:]
            elif line == '' and data:
                value = json.loads(data)
                if event == 'chunk':
                    result['chunks'].append(value)
                    if first:
                        first.set()
                    if cancel_after and len(result['chunks']) >= cancel_after:
                        result['classification'] = 'client_cancelled'
                        break
                elif event == 'done':
                    result['terminal'] = True
                event, data = '', ''
    except http.client.IncompleteRead:
        result['classification'] = 'transport_incomplete'
    except (http.client.HTTPException, OSError) as error:
        result['classification'] = type(error).__name__
    finally:
        if response:
            response.close()
        connection.close()
        result['request_elapsed_seconds'] = time.monotonic()-started
        timeline.record('client_observation', **result)
    return result


def nginx_config(root, port, backend):
    return f'''daemon off;
pid {root}/nginx.pid;
error_log {root}/nginx.error.log info;
worker_processes 1;
events {{ worker_connections 64; }}
http {{
 access_log {root}/nginx.access.log;
 client_body_temp_path {root}/client-temp;
 proxy_temp_path {root}/proxy-temp;
 server {{
  listen 127.0.0.1:{port};
  location / {{
   proxy_pass http://127.0.0.1:{backend};
   proxy_http_version 1.1;
   proxy_buffering off;
   proxy_ignore_client_abort off;
   proxy_read_timeout 10s;
  }}
  location = /timeout-stream {{
   proxy_pass http://127.0.0.1:{backend};
   proxy_buffering off;
   proxy_ignore_client_abort off;
   proxy_read_timeout 500ms;
  }}
 }}
}}
'''


def run(output, nginx):
    output.mkdir(parents=True, exist_ok=True)
    require(not (output/'report.json').exists(), 'preserve prior report; use a new output directory')
    root = output.resolve()/'fixture-runtime'
    root.mkdir()
    timeline = Timeline(output/'timeline.jsonl')
    version = subprocess.run([nginx, '-v'], capture_output=True, text=True, check=True).stderr.strip()
    report = dict(version=1, nginx_version=version, production_changes=False,
                  source_sha=os.environ.get('SOURCE_SHA', 'unrecorded'),
                  probe_sha256=hashlib.sha256(Path(__file__).read_bytes()).hexdigest(),
                  business_sql_calls=0, model_calls=0, knowhub_consumers_started=0,
                  complete_app_roles_separated=False, cases={}, passed=False)
    backends, process, old_reader = [], None, None
    try:
        blue, green = Backend('blue', timeline), Backend('green', timeline)
        backends = [blue, green]
        with socket.socket() as reserve:
            reserve.bind(('127.0.0.1', 0))
            port = reserve.getsockname()[1]
        config = root/'nginx.conf'
        config.write_text(nginx_config(root, port, blue.port))
        command = [nginx, '-p', str(root)+'/', '-c', str(config)]
        subprocess.run(command+['-t'], check=True, capture_output=True, timeout=5)
        process = subprocess.Popen(command, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
        report['fixture'] = dict(proxy_port=port, blue_port=blue.port, green_port=green.port,
                                 nginx_master_pid=process.pid, bind='127.0.0.1')
        require(wait_until(lambda: is_backend(port, 'blue')), 'isolated nginx not ready')
        first, old = threading.Event(), {}
        def observe_old():
            old.update(read_stream(port, '/stream?count=30&interval=.1', timeline, first=first))
        old_reader = threading.Thread(target=observe_old, daemon=True)
        old_reader.start()
        require(first.wait(3), 'old SSE did not start')
        config.write_text(nginx_config(root, port, green.port))
        subprocess.run(command+['-t'], check=True, capture_output=True, timeout=5)
        subprocess.run(command+['-s', 'reload'], check=True, capture_output=True, timeout=5)
        timeline.record('nginx_reload_requested', old='blue', new='green')
        require(wait_until(lambda: is_backend(port, 'green')), 'new requests did not switch to green')
        require(old_reader.is_alive(), 'old stream ended before new upstream was observed')
        timeline.record('new_request_on_green_while_blue_stream_active')
        blue.stop_accepting()
        old_reader.join(5)
        require(not old_reader.is_alive(), 'old stream did not finish within fixture budget')
        require(old.get('classification') == 'complete' and old.get('terminal'), 'old stream lost its terminal event')
        require([x['seq'] for x in old['chunks']] == list(range(1, 31)), 'old SSE gaps or duplicates')
        require(all(x['backend'] == 'blue' for x in old['chunks']), 'old stream changed upstream')
        report['cases']['reload_and_natural_drain'] = dict(expectation_met=True, observation=old,
                                                        new_request_backend=identity(port))
        cancelled = read_stream(port, '/stream?count=100&interval=.03', timeline, cancel_after=3)
        require(cancelled['classification'] == 'client_cancelled' and not cancelled['terminal'], 'cancel misclassified')
        require(wait_until(lambda: timeline.contains('client_disconnected', backend='green', path='/stream'), 3),
                'upstream did not observe client cancellation')
        report['cases']['client_cancel'] = dict(expectation_met=True, observation=cancelled,
                                               upstream_disconnect_observed=True)
        timed_out = read_stream(port, '/timeout-stream?count=8&interval=.02', timeline)
        require(not timed_out['terminal'] and len(timed_out['chunks']) == 2, 'proxy timeout falsely completed')
        require(timed_out['request_elapsed_seconds'] < 3, 'proxy timeout did not bound the stalled upstream')
        require('upstream timed out' in (root/'nginx.error.log').read_text(), 'nginx did not record the real timeout')
        report['cases']['proxy_read_timeout'] = dict(expectation_met=True, observation=timed_out)
        no_tail = read_stream(port, '/no-tail?count=4&interval=.02', timeline)
        require(no_tail['classification'] == 'eof_without_terminal' and not no_tail['terminal'], 'missing tail accepted')
        require(len(no_tail['chunks']) == 4, 'missing-tail fixture did not deliver all four intended chunks')
        report['cases']['eof_without_terminal'] = dict(expectation_met=True, observation=no_tail)
        report['passed'] = True
        return report
    except Exception as error:
        report['failure'] = dict(type=type(error).__name__, message=str(error)[:250])
        raise
    finally:
        for backend in backends:
            backend.close()
        if old_reader:
            old_reader.join(2)
        if process:
            process.send_signal(signal.SIGQUIT)
            try:
                process.wait(5)
            except subprocess.TimeoutExpired:
                process.kill()
                process.wait(2)
                report['fixture_nginx_force_killed'] = True
        report['ended_at'] = dt.datetime.now(dt.timezone.utc).isoformat()
        (output/'report.json').write_text(json.dumps(report, indent=2), encoding='utf-8')


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--output', type=Path, required=True)
    parser.add_argument('--nginx', default=shutil.which('nginx'))
    args = parser.parse_args()
    require(os.name == 'posix' and args.nginx, 'requires Linux with a real nginx executable')
    result = run(args.output, args.nginx)
    print(json.dumps(result, sort_keys=True))
