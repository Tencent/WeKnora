"""Offline dry-run inventory. Never infer historical folder provenance.

Usage: python scripts/ops/wiki_quality_plan.py --audit evidence.json --output DIR
The output includes every scoped folder and KB; it contains business metadata
and should remain in the internal incident archive, outside public Git history.
"""
import argparse
import csv
import hashlib
import json
from pathlib import Path


def write_csv(path, rows):
    if not rows:
        path.write_text('', encoding='utf-8-sig')
        return
    columns = list(dict.fromkeys(k for row in rows for k in row))
    with path.open('w', encoding='utf-8-sig', newline='') as f:
        writer = csv.DictWriter(f, fieldnames=columns)
        writer.writeheader()
        writer.writerows(rows)


def build_plan(audit):
    # This collector has no trusted provenance/retention evidence for historical
    # rows. Empty counts alone never authorize soft deletion or reassociation.
    folders = audit['folders'] or []
    scopes = []
    for scope in audit['scopes'] or []:
        row = {k: v for k, v in scope.items() if k != 'wiki_config'}
        row['empty_percent'] = round(100 * row['empty_folder_count'] / row['folder_count'], 4) if row['folder_count'] else 0
        row['action'] = 'retain_pending_provenance_review'
        scopes.append(row)
    return {'dry_run': True, 'delete_candidates': [], 'association_repairs': [],
            'requires_review': audit['page_anomalies'] or [], 'folder_anomalies': audit['folder_anomalies'] or [],
            'folders': folders, 'scopes': scopes,
            'reason': 'Historical origin and retention intent are unproven. Active KB work is not per-folder ownership evidence.'}


def main():
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument('--audit', required=True, type=Path)
    p.add_argument('--output', required=True, type=Path)
    args = p.parse_args()
    raw = args.audit.read_bytes()
    evidence = json.loads(raw)
    plan = build_plan(evidence['audit'])
    args.output.mkdir(parents=True, exist_ok=True)
    write_csv(args.output / 'knowledge-bases.csv', plan.pop('scopes'))
    write_csv(args.output / 'folders.csv', plan.pop('folders'))
    write_csv(args.output / 'page-types.csv', evidence['audit']['page_types'] or [])
    write_csv(args.output / 'task-states.csv', evidence['audit']['pending_ops'] or [])
    write_csv(args.output / 'checkpoints.csv', evidence['audit']['checkpoints'] or [])
    plan['evidence_sha256'] = hashlib.sha256(raw).hexdigest()
    (args.output / 'dry-run.json').write_text(json.dumps(plan, ensure_ascii=False, indent=2), encoding='utf8')
    print(json.dumps({'output': str(args.output), 'delete_candidates': 0,
                      'association_repairs': 0, 'requires_review': len(plan['requires_review'])}))


if __name__ == '__main__':
    main()
