import test from 'node:test';
import assert from 'node:assert/strict';
import { createRequire } from 'node:module';

const require = createRequire(import.meta.url);
const {
  MARKER,
  countTestDelta,
  isTestFile,
  parseNumstat,
  renderTestDeltaComment,
  resolveSizeLabel,
} = require('./pr-size.cjs');

test('isTestFile classifies Go, JS/TS, Python, and testdata paths', () => {
  assert.equal(isTestFile('internal/handler/session_test.go'), true);
  assert.equal(isTestFile('frontend/src/views/Chat.test.ts'), true);
  assert.equal(isTestFile('docreader/tests/test_parser.py'), true);
  assert.equal(isTestFile('mcp-server/test_empty_resource_ids.py'), true);
  assert.equal(isTestFile('internal/handler/session.go'), false);
  assert.equal(isTestFile('frontend/src/views/Chat.vue'), false);
});

test('parseNumstat separates non-test and test changed lines', () => {
  const numstat = [
    '12\t4\tinternal/handler/chat.go',
    '150\t10\tinternal/handler/chat_test.go',
    '-\t-\tassets/logo.png',
    '3\t1\tfrontend/src/App.vue',
  ].join('\n');

  assert.deepEqual(parseNumstat(numstat), {
    nonTestLines: 20,
    testLines: 160,
    totalLines: 180,
  });
});

test('resolveSizeLabel maps changed line thresholds accurately', () => {
  assert.equal(resolveSizeLabel(0), 'size:XS');
  assert.equal(resolveSizeLabel(9), 'size:XS');
  assert.equal(resolveSizeLabel(10), 'size:S');
  assert.equal(resolveSizeLabel(30), 'size:M');
  assert.equal(resolveSizeLabel(100), 'size:L');
  assert.equal(resolveSizeLabel(500), 'size:XL');
  assert.equal(resolveSizeLabel(1000), 'size:XXL');
});

test('countTestDelta counts Go, JS/TS, and Python test cases and new standalone test files', () => {
  const diff = [
    'diff --git a/internal/foo/bar_test.go b/internal/foo/bar_test.go',
    'new file mode 100644',
    '--- /dev/null',
    '+++ b/internal/foo/bar_test.go',
    '@@ -0,0 +1,6 @@',
    '+package foo',
    '+func TestAlpha(t *testing.T) {}',
    '+func TestBeta(t *testing.T) {}',
    'diff --git a/frontend/src/a.test.ts b/frontend/src/a.test.ts',
    'new file mode 100644',
    '--- /dev/null',
    '+++ b/frontend/src/a.test.ts',
    '@@ -0,0 +1,3 @@',
    '+it("works", () => {})',
    '+test("also works", () => {})',
    'diff --git a/docreader/tests/test_x.py b/docreader/tests/test_x.py',
    '--- a/docreader/tests/test_x.py',
    '+++ b/docreader/tests/test_x.py',
    '@@ -1 +1,2 @@',
    '+def test_parse_pdf():',
    '+    pass',
  ].join('\n');

  const delta = countTestDelta(diff);
  assert.deepEqual(delta.kinds, { go: 2, js: 2, py: 1 });
  assert.equal(delta.netCases, 5);
  assert.equal(delta.netLines, 7);
  assert.deepEqual(delta.newTestFiles, ['internal/foo/bar_test.go', 'frontend/src/a.test.ts']);

  const comment = renderTestDeltaComment(delta);
  assert.ok(comment);
  assert.ok(comment.startsWith(MARKER));
  assert.match(comment, /New test files \(2\)/);
});

test('renderTestDeltaComment returns null below thresholds', () => {
  assert.equal(
    renderTestDeltaComment({ kinds: { go: 2, js: 0, py: 0 }, netCases: 2, netLines: 40, newTestFiles: [] }),
    null,
  );
});
