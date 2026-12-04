import json
from pathlib import Path
import shutil
import stat
import subprocess
import tempfile
import unittest

from upstream_audit_scope import audit_documents_only, classify


PREFIX = 'docs/development/upstream-v091-integration/'


class AuditScopeTests(unittest.TestCase):
    def test_only_narrow_audit_data_is_eligible(self):
        self.assertTrue(audit_documents_only([
            PREFIX + '137-next-module-source-review.md',
            PREFIX + 'semantic-reviews.json', PREFIX + 'commit-inventory.json',
            PREFIX + 'interval-source-diffs.json', PREFIX + 'evidence/pr-467.json',
        ]))

    def test_code_config_tests_and_business_corpus_require_full_suite(self):
        for path in ['internal/handler/wiki.go', 'frontend/src/utils/authRefresh.ts',
                     'config/config.yaml', 'migrations/versioned/003059.up.sql',
                     'docker/Dockerfile.app', '.github/workflows/portal-final-gate.yml',
                     'scripts/ci/upstream_audit_scope.py', 'internal/service_test.go',
                     PREFIX + 'evaluation/enterprise-dev-300.jsonl',
                     PREFIX + 'evaluation/corpus.jsonl', PREFIX + 'script.py']:
            with self.subTest(path=path):
                self.assertFalse(audit_documents_only([PREFIX + '01-upstream-feature-matrix.md', path]))

    def test_empty_unknown_nested_and_noncanonical_paths_require_full_suite(self):
        self.assertFalse(audit_documents_only([]))
        for path in ['README.md', PREFIX + 'evidence/nested/result.json',
                     PREFIX + '../runtime.json', PREFIX + 'evidence/result.json\n',
                     PREFIX + 'evidence/result.json/extra', PREFIX.replace('/', '\\') + 'evidence/result.json']:
            with self.subTest(path=path):
                self.assertFalse(audit_documents_only([path]))


class GitHistoryScopeTests(unittest.TestCase):
    def setUp(self):
        self.repo = Path(tempfile.mkdtemp(prefix='knowhub-audit-scope-')).resolve()
        self.addCleanup(self.remove_fixture)
        self.git('init', '-q')
        self.write('internal/sample.go', 'package sample\n')
        self.write(PREFIX + '01-upstream-feature-matrix.md', '# source\n')
        self.base = self.commit()

    def remove_fixture(self):
        self.assertEqual(self.repo.resolve().parent, Path(tempfile.gettempdir()).resolve())
        self.assertTrue(self.repo.name.startswith('knowhub-audit-scope-'))
        self.assertFalse(self.repo.is_symlink())
        def remove_readonly_file(function, path, error):
            target = Path(path)
            self.assertIn(self.repo, target.resolve().parents)
            self.assertFalse(target.is_symlink())
            if not isinstance(error[1], PermissionError) or not target.is_file():
                raise error[1]
            target.chmod(target.stat().st_mode | stat.S_IWRITE)
            function(path)

        shutil.rmtree(self.repo, onerror=remove_readonly_file)

    def git(self, *args):
        return subprocess.check_output(['git', *args], cwd=self.repo, stderr=subprocess.PIPE).decode().strip()

    def write(self, path, content):
        target = self.repo / path
        target.parent.mkdir(parents=True, exist_ok=True)
        target.write_text(content, encoding='utf8')

    def commit(self):
        self.git('add', '.')
        self.git('-c', 'user.name=CI fixture', '-c', 'user.email=fixture@example.invalid',
                 'commit', '-qm', 'fixture')
        return self.git('rev-parse', 'HEAD')

    def test_real_document_commit_can_skip_complete_backend(self):
        self.write(PREFIX + 'evidence/source.json', json.dumps({'count': 1}))
        self.assertEqual(classify(self.base, self.commit(), self.repo), (True, 'audit_documents_only'))

    def test_code_renamed_into_document_still_requires_complete_backend(self):
        target = self.repo / (PREFIX + 'evidence/renamed.json')
        target.parent.mkdir(parents=True)
        (self.repo / 'internal/sample.go').rename(target)
        self.assertFalse(classify(self.base, self.commit(), self.repo)[0])

    def test_unavailable_zero_or_invalid_history_requires_complete_backend(self):
        for base in ['f' * 40, '0' * 40, '', None, 'main; echo ignored']:
            with self.subTest(base=base):
                self.assertFalse(classify(base, self.base, self.repo)[0])
        self.assertFalse(classify(self.base, self.base, self.repo)[0])


if __name__ == '__main__':
    unittest.main()
