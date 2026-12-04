#!/usr/bin/env python3
"""Bounded host capacity observations; never deletes business assets or logs.

All timestamps and daily segments use UTC. No application credentials are read.
"""
import argparse
import datetime as dt
import hashlib
import json
import os
from pathlib import Path
import subprocess
import sys

GIB = 1024 ** 3
SQL = """
BEGIN READ ONLY;
SET LOCAL statement_timeout='5s';
SET LOCAL lock_timeout='500ms';
SELECT json_build_object('database_bytes',pg_database_size(current_database()),
 'relations',COALESCE(json_agg(x),'[]'::json)) FROM (
 SELECT n.nspname AS schema,c.relname AS name,c.relkind AS kind,
 COALESCE(am.amname,'') AS method,pg_relation_size(c.oid) AS bytes,
 c.reltuples AS estimated_rows,st.n_live_tup,st.n_dead_tup,
 st.last_analyze,st.last_autoanalyze,
 CASE WHEN c.relname LIKE 'wiki_%' THEN 'wiki'
 WHEN am.amname IN ('hnsw','ivfflat') THEN 'vector'
 WHEN am.amname='bm25' THEN 'bm25' ELSE 'other' END AS category
 FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace
 LEFT JOIN pg_am am ON am.oid=c.relam
 LEFT JOIN pg_stat_user_tables st ON st.relid=c.oid
 WHERE n.nspname='public' AND c.relkind IN ('r','i','m','p')
) x;
ROLLBACK;
"""


def atomic_json(path, value):
    path = Path(path)
    tmp = path.with_name(path.name + '.tmp')
    with tmp.open('w', encoding='utf-8') as f:
        json.dump(value, f, sort_keys=True, separators=(',', ':'))
        f.write('\n')
        f.flush()
        os.fsync(f.fileno())
    os.replace(tmp, path)


def disks(root='/', sata='/mnt/sata0'):
    result = {}
    for name, path, warning, floor in [('root', root, 8, 6), ('sata', sata, 20, 10)]:
        # statvfs is constant cost, uses non-superuser available blocks.
        s = os.statvfs(path)
        available = s.f_bavail * s.f_frsize
        result[name] = dict(path=path, available_bytes=available,
                            warning_bytes=warning * GIB, release_floor_bytes=floor * GIB,
                            warning=available < warning * GIB,
                            release_blocked=available < floor * GIB)
    # A missing SATA mount must not silently measure the root filesystem twice.
    if os.stat(root).st_dev == os.stat(sata).st_dev:
        raise ValueError('sata_mount_not_distinct')
    return result


def database(container):
    command = ['docker', 'exec', '-i', container, 'sh', '-c',
               'exec psql -X -q -t -A -v ON_ERROR_STOP=1 -U "$POSTGRES_USER" -d "$POSTGRES_DB"']
    p = subprocess.run(command, input=SQL, text=True, capture_output=True, timeout=12)
    if p.returncode:
        # PostgreSQL stderr may include sensitive settings; expose category only.
        raise RuntimeError('database_catalog_query_failed')
    value = json.loads(p.stdout)
    value['scope'] = 'catalog estimates; main relation forks; not exact business row counts'
    value['physical_limit'] = 'custom AM auxiliary files, WAL and free space are not attributed by relation bytes'
    value['category_bytes'] = {key: sum(r['bytes'] for r in value['relations'] if r['category'] == key)
                               for key in ('wiki', 'vector', 'bm25', 'other')}
    return value


def collect(state, root='/', sata='/mnt/sata0', container='WeKnora-postgres', now=None):
    now = now or dt.datetime.now(dt.timezone.utc)
    state = Path(state)
    state.mkdir(parents=True, exist_ok=True, mode=0o750)
    # Both manual invocations and systemd use the same nonblocking process lock.
    import fcntl
    with (state / '.lock').open('a') as lock:
        fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        stamp = now.isoformat()
        if (state / 'status.json').exists():
            last = json.loads((state / 'status.json').read_text(encoding='utf-8'))
            if dt.datetime.fromisoformat(last['observed_at']) > now:
                raise ValueError('clock_moved_backwards')
        record = dict(version=1, observed_at=stamp, disks={}, errors=[])
        try:
            record['disks'] = disks(root, sata)
        except (OSError, ValueError) as error:
            record['errors'].append({'stage': 'disk', 'type': type(error).__name__})
        day = now.strftime('%Y-%m-%d')
        catalog_path = state / ('catalog-' + day + '.json')
        # One bounded catalog query per UTC day, including at most one failure.
        # Failed daily collection remains visible until the next daily attempt.
        if not catalog_path.exists():
            catalog = dict(version=1, observed_at=stamp)
            try:
                catalog['database'] = database(container)
                previous = sorted(p for p in state.glob('catalog-????-??-??.json')
                                  if p.name < catalog_path.name)
                if previous:
                    old = json.loads(previous[-1].read_text(encoding='utf-8'))
                    if 'database' in old:
                        current_db, old_db = catalog['database'], old['database']
                        catalog['growth'] = dict(since=old['observed_at'],
                            database_bytes=current_db['database_bytes']-old_db['database_bytes'],
                            category_bytes={k: v-old_db['category_bytes'].get(k,0)
                                            for k,v in current_db['category_bytes'].items()})
            except (RuntimeError, ValueError, OSError, subprocess.TimeoutExpired) as error:
                catalog['error'] = dict(stage='database', type=type(error).__name__)
            atomic_json(catalog_path, catalog)
        catalog = json.loads(catalog_path.read_text(encoding='utf-8'))
        record['catalog'] = dict(file=catalog_path.name, observed_at=catalog['observed_at'],
                                 healthy='database' in catalog)
        if 'error' in catalog:
            record['errors'].append(catalog['error'])
        record['warning'] = bool(record['errors']) or any(x['warning'] for x in record['disks'].values())
        record['release_blocked'] = bool(record['errors']) or any(x['release_blocked'] for x in record['disks'].values())
        # Each day is a separate segment. Prior segments are immutable, available
        # for off-host pull. No unarchived segment is ever silently discarded.
        with (state / ('samples-' + day + '.jsonl')).open('a', encoding='utf-8') as f:
            f.write(json.dumps(record, sort_keys=True, separators=(',', ':')) + '\n')
            f.flush()
            os.fsync(f.fileno())
        atomic_json(state / 'status.json', record)
        return record


def sealed_manifest(state, today=None):
    today = today or dt.datetime.now(dt.timezone.utc).strftime('%Y-%m-%d')
    entries = []
    for prefix, suffix in [('samples-', '.jsonl'), ('catalog-', '.json')]:
        for path in sorted(Path(state).glob(prefix + '????-??-??' + suffix)):
            day = path.name[len(prefix):-len(suffix)]
            dt.date.fromisoformat(day)
            # Daily catalog is immutable as soon as written; the current day's
            # sample stream is still open and must wait for UTC midnight.
            if day > today or (day == today and prefix == 'samples-') or path.is_symlink() or not path.is_file():
                continue
            h = hashlib.sha256()
            with path.open('rb') as f:
                for block in iter(lambda: f.read(1024 * 1024), b''):
                    h.update(block)
            entries.append(dict(name=path.name, bytes=path.stat().st_size, sha256=h.hexdigest()))
    return dict(version=1, sealed_before=today, files=entries)


def main():
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument('command', choices=['collect', 'gate', 'manifest'])
    p.add_argument('--state', default='/var/lib/knowhub-capacity')
    p.add_argument('--root', default='/')
    p.add_argument('--sata', default='/mnt/sata0')
    p.add_argument('--postgres-container', default='WeKnora-postgres')
    args = p.parse_args()
    if args.command == 'manifest':
        out = sealed_manifest(args.state)
    elif args.command == 'gate':
        # Release gate always checks fresh filesystem state, never a stale file.
        observed = disks(args.root, args.sata)
        out = dict(disks=observed, release_blocked=any(x['release_blocked'] for x in observed.values()))
    else:
        out = collect(args.state, args.root, args.sata, args.postgres_container)
        if out['warning']:
            print('<4>KnowHub capacity warning; inspect /var/lib/knowhub-capacity/status.json', file=sys.stderr)
    print(json.dumps(out, sort_keys=True))
    return 2 if out.get('release_blocked') else 0


if __name__ == '__main__':
    try:
        sys.exit(main())
    except (OSError, ValueError, RuntimeError) as error:
        print(json.dumps(dict(error='capacity_operation_failed', type=type(error).__name__)))
        sys.exit(2)
