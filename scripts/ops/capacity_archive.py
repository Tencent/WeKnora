#!/usr/bin/env python3
"""Verify off-host capacity segments and plan exact duplicate artifact removal.

Archive transport uses an existing authenticated SFTP session; no credentials
are persisted here. Receipts cover completed immutable files only. No deletion.
"""
import hashlib
import json
import os
from pathlib import Path
import re

SEGMENT = re.compile(r'(?:samples-\d{4}-\d{2}-\d{2}\.jsonl|catalog-\d{4}-\d{2}-\d{2}\.json)\Z')


def sync_directory(path):
    """Persist renames on POSIX. Windows stdlib provides no directory fsync."""
    if os.name != 'posix':
        return False
    fd = os.open(str(path), os.O_RDONLY | os.O_DIRECTORY)
    try:
        os.fsync(fd)
    finally:
        os.close(fd)
    return True


def digest(path):
    h = hashlib.sha256()
    with Path(path).open('rb') as f:
        for block in iter(lambda: f.read(1024 * 1024), b''):
            h.update(block)
    return h.hexdigest()


def pull(sftp, remote_state, manifest, destination):
    """Pull sealed monitor files; verify existing copies rather than overwrite.

    Caller obtains manifest through the same pinned SSH host. Remote paths are
    fixed by operator and basename-validated; a mismatch leaves source intact.
    """
    destination = Path(destination)
    destination.mkdir(parents=True, exist_ok=True)
    completed = []
    for item in manifest['files']:
        if not SEGMENT.fullmatch(item['name']) or not re.fullmatch('[a-f0-9]{64}', item['sha256']):
            raise ValueError('invalid_manifest')
        path = destination / item['name']
        if path.is_symlink():
            raise ValueError('archive_symlink')
        if not path.exists():
            tmp = path.with_name(path.name + '.part')
            if tmp.is_symlink():
                raise ValueError('archive_symlink')
            sftp.get(remote_state.rstrip('/') + '/' + item['name'], str(tmp))
            with tmp.open('r+b') as f:
                os.fsync(f.fileno())
            if tmp.stat().st_size != item['bytes'] or digest(tmp) != item['sha256']:
                raise ValueError('archive_hash_mismatch')
            os.replace(tmp, path)
            sync_directory(destination)
        if path.stat().st_size != item['bytes'] or digest(path) != item['sha256']:
            raise ValueError('existing_archive_hash_mismatch')
        completed.append(item)
    receipt = dict(version=1, source=remote_state, files=completed,
                   verified=True, source_deleted=False,
                   directory_fsync_supported=os.name == 'posix')
    receipt_name = hashlib.sha256(json.dumps(receipt, sort_keys=True).encode()).hexdigest()
    receipt_path = destination / ('receipt-' + receipt_name + '.json')
    receipt_tmp = receipt_path.with_name(receipt_path.name + '.tmp')
    if receipt_tmp.is_symlink() or receipt_path.is_symlink():
        raise ValueError('archive_symlink')
    with receipt_tmp.open('w', encoding='utf-8') as f:
        json.dump(receipt, f, sort_keys=True)
        f.flush()
        os.fsync(f.fileno())
    os.replace(receipt_tmp, receipt_path)
    sync_directory(destination)
    return receipt


def duplicate_plan(candidates, protected, archive_receipts):
    """An explicit inventory only: no recursive discovery, no deletion command.

    protected must include current, validated rollback, and active recovery
    assets, including referenced parents. Candidate hashes are precomputed by
    the release/archive process, avoiding large disk reads during monitoring.
    Archive receipts must come from a verified off-host archive operation.
    """
    required = {'current', 'validated_rollback', 'active_recovery'}
    if set(protected) != required or any(not isinstance(protected[k], list) for k in required):
        raise ValueError('complete_protection_inventory_required')
    protected_paths = [Path(x).resolve() for paths in protected.values() for x in paths]
    archived = {(x['sha256'], x['bytes']) for r in archive_receipts if r.get('verified') is True
                for x in r['files']}
    by_hash = {}
    for item in candidates:
        path = Path(item['path'])
        if not path.is_absolute() or path.is_symlink() or not path.is_file():
            raise ValueError('exact_regular_file_required')
        path = path.resolve()
        if path.stat().st_size != item['bytes']:
            raise ValueError('candidate_changed')
        protected_asset = any(path == x or x in path.parents for x in protected_paths)
        by_hash.setdefault((item['sha256'], item['bytes']), []).append(
            dict(item, path=str(path), protected=protected_asset))
    result = []
    for key, items in by_hash.items():
        # Keep one on-host copy in addition to every protected asset. A hash
        # claim alone is a candidate, never authorization to unlink a file.
        keep = next((x for x in items if x['protected']), items[0])
        for item in items:
            if item is not keep and not item['protected'] and key in archived:
                result.append(dict(item, action='review_exact_duplicate', retained=keep['path'],
                                   requires='reverify source hash and all live references before removal'))
    return dict(version=1, candidates=result, deletions_performed=0)
