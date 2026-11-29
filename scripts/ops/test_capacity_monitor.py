import datetime as dt
import json
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

import capacity_monitor as monitor
import capacity_archive as archive


class CapacityTests(unittest.TestCase):
    def disk(self, free):
        class V:
            f_bavail = free
            f_frsize = 1
        return V()

    def test_warning_and_release_boundary_are_separate(self):
        for root, sata, warning, blocked in [(8,20,False,False),(7,19,True,False),
                                            (6,10,True,False),(5,10,True,True),
                                            (8,9,True,True)]:
            with patch.object(monitor.os, 'statvfs', create=True, side_effect=[self.disk(root*monitor.GIB),self.disk(sata*monitor.GIB)]), \
                 patch.object(monitor.os, 'stat', side_effect=[type('S',(),{'st_dev':1})(),type('S',(),{'st_dev':2})()]):
                out = monitor.disks()
                self.assertEqual(any(x['warning'] for x in out.values()), warning)
                self.assertEqual(any(x['release_blocked'] for x in out.values()), blocked)

    def test_missing_sata_mount_is_rejected(self):
        with patch.object(monitor.os,'statvfs',create=True,return_value=self.disk(50*monitor.GIB)), \
             patch.object(monitor.os,'stat',return_value=type('S',(),{'st_dev':1})()):
            with self.assertRaises(ValueError):
                monitor.disks()

    @unittest.skipUnless(__import__('os').name == 'posix', 'fcntl lock requires Unix')
    def test_daily_catalog_failure_is_visible_without_repeated_queries(self):
        with tempfile.TemporaryDirectory() as tmp, \
             patch.object(monitor,'disks',return_value={'root':dict(warning=False,release_blocked=False)}), \
             patch.object(monitor,'database',side_effect=RuntimeError('never leak')) as db:
            first = dt.datetime(2026,11,29,1,tzinfo=dt.timezone.utc)
            a = monitor.collect(tmp,now=first)
            b = monitor.collect(tmp,now=first+dt.timedelta(minutes=5))
            self.assertTrue(a['warning'])
            self.assertTrue(b['release_blocked'])
            self.assertEqual(db.call_count,1)
            monitor.collect(tmp,now=first+dt.timedelta(days=1))
            self.assertEqual(db.call_count,2)
            manifest = monitor.sealed_manifest(tmp,'2026-11-30')
            self.assertEqual(len(manifest['files']),3)
            self.assertFalse(any(x['name']=='samples-2026-11-30.jsonl' for x in manifest['files']))
            self.assertNotIn('never leak',Path(tmp,'status.json').read_text())

    def test_archive_verifies_existing_and_refuses_corruption(self):
        with tempfile.TemporaryDirectory() as tmp:
            class SFTP:
                def get(self, source, dest):
                    Path(dest).write_bytes(b'abc')
            item=dict(name='samples-2026-11-28.jsonl',bytes=3,
                      sha256=__import__('hashlib').sha256(b'abc').hexdigest())
            with patch.object(archive,'sync_directory',wraps=archive.sync_directory) as sync:
                receipt=archive.pull(SFTP(),'/fixed',{'files':[item]},tmp)
                self.assertTrue(receipt['verified'])
                self.assertFalse(receipt['source_deleted'])
                self.assertEqual(sync.call_count,2)
            Path(tmp,item['name']).write_bytes(b'bad')
            with self.assertRaises(ValueError):
                archive.pull(SFTP(),'/fixed',{'files':[item]},tmp)
            item['name']='../escape'
            with self.assertRaises(ValueError):
                archive.pull(SFTP(),'/fixed',{'files':[item]},tmp)

    @unittest.skipUnless(__import__('os').name == 'posix', 'fcntl lock requires Unix')
    def test_growth_uses_observed_prior_day_and_clock_rollback_is_rejected(self):
        with tempfile.TemporaryDirectory() as tmp, \
             patch.object(monitor,'disks',return_value={'root':dict(warning=False,release_blocked=False)}), \
             patch.object(monitor,'database',side_effect=[dict(database_bytes=100,category_bytes={'wiki':20}),
                                                        dict(database_bytes=130,category_bytes={'wiki':25})]):
            first=dt.datetime(2026,11,28,1,tzinfo=dt.timezone.utc)
            monitor.collect(tmp,now=first)
            monitor.collect(tmp,now=first+dt.timedelta(days=1))
            second=json.loads(Path(tmp,'catalog-2026-11-29.json').read_text())
            self.assertEqual(second['growth']['database_bytes'],30)
            self.assertEqual(second['growth']['category_bytes']['wiki'],5)
            with self.assertRaises(ValueError):
                monitor.collect(tmp,now=first)

    def test_duplicate_plan_preserves_protected_and_unarchived(self):
        with tempfile.TemporaryDirectory() as tmp:
            files=[]
            for name in ['current','rollback','recovery','duplicate']:
                p=Path(tmp,name);p.write_bytes(b'abc')
                files.append(dict(path=str(p),bytes=3,sha256='a'*64))
            protected=dict(current=[files[0]['path']],validated_rollback=[files[1]['path']],active_recovery=[files[2]['path']])
            self.assertFalse(archive.duplicate_plan(files,protected,[])['candidates'])
            receipt=dict(verified=True,files=[dict(sha256='a'*64,bytes=3)])
            out=archive.duplicate_plan(files,protected,[receipt])
            self.assertEqual([x['path'] for x in out['candidates']],[files[3]['path']])
            self.assertTrue(all(Path(x['path']).exists() for x in files))


if __name__ == '__main__':
    unittest.main()
