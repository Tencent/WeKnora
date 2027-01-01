'use strict';

const MARKER = '<!-- weknora-test-delta -->';

const NET_CASES_TO_REPORT = 10;
const NET_LINES_TO_REPORT = 250;
const NEW_TEST_FILES_TO_REPORT = 2;

const TEST_FILE_PATTERNS = [
  /_test\.go$/,
  /(^|\/)tests?\//,
  /(^|\/)__tests__\//,
  /(^|\/)testdata\//,
  /\.(test|spec|e2e|integration)\.[cm]?[jt]sx?$/,
  /(^|\/)test_[^/]+\.py$/,
  /_test\.py$/,
];

const GO_TEST_CASE_RE = /^\s*func\s+(Test|Benchmark|Fuzz|Example)[A-Z0-9_]\w*\s*\(/;
const JS_TEST_CASE_RE = /^\s*(?:it|test)(?:\.(?:only|skip|concurrent|todo|each))?\s*\(/;
const PY_TEST_CASE_RE = /^\s*(?:async\s+)?def\s+test_\w+\s*\(/;

const SIZE_LABELS = [
  { name: 'size:XS', color: '009900', description: '0-9 changed non-test lines' },
  { name: 'size:S', color: '77bb00', description: '10-29 changed non-test lines' },
  { name: 'size:M', color: 'eebb00', description: '30-99 changed non-test lines' },
  { name: 'size:L', color: 'ee9900', description: '100-499 changed non-test lines' },
  { name: 'size:XL', color: 'ee5500', description: '500-999 changed non-test lines' },
  { name: 'size:XXL', color: 'ee0000', description: '1,000+ changed non-test lines' },
];

function isTestFile(filePath) {
  return TEST_FILE_PATTERNS.some((re) => re.test(filePath));
}

function classifyTestLanguage(filePath) {
  if (filePath.endsWith('.go')) return 'go';
  if (/\.[cm]?[jt]sx?$/.test(filePath)) return 'js';
  if (filePath.endsWith('.py')) return 'py';
  return 'other';
}

function isTestCaseLine(lang, lineContent) {
  if (lang === 'go') return GO_TEST_CASE_RE.test(lineContent);
  if (lang === 'js') return JS_TEST_CASE_RE.test(lineContent);
  if (lang === 'py') return PY_TEST_CASE_RE.test(lineContent);
  return false;
}

function parseNumstat(text) {
  let nonTestLines = 0;
  let testLines = 0;

  for (const raw of text.split('\n')) {
    if (!raw.trim()) continue;
    const parts = raw.split('\t');
    if (parts.length < 3) continue;
    const additions = parts[0] === '-' ? 0 : Number.parseInt(parts[0], 10) || 0;
    const deletions = parts[1] === '-' ? 0 : Number.parseInt(parts[1], 10) || 0;
    const filePath = parts.slice(2).join('\t');
    const changed = additions + deletions;

    if (isTestFile(filePath)) {
      testLines += changed;
    } else {
      nonTestLines += changed;
    }
  }

  return { nonTestLines, testLines, totalLines: nonTestLines + testLines };
}

function resolveSizeLabel(changedLines) {
  if (changedLines < 10) return 'size:XS';
  if (changedLines < 30) return 'size:S';
  if (changedLines < 100) return 'size:M';
  if (changedLines < 500) return 'size:L';
  if (changedLines < 1000) return 'size:XL';
  return 'size:XXL';
}

/**
 * Counts net test cases, net test lines, and newly added standalone test files
 * from a unified `git diff -U0` output.
 */
function countTestDelta(diff) {
  const kinds = { go: 0, js: 0, py: 0 };
  let netLines = 0;
  const newTestFiles = [];

  let currentPath = null;
  let file = null;

  const flush = () => {
    if (file && file.isNewTest && isTestFile(file.target)) {
      newTestFiles.push(file.target);
    }
  };

  for (const line of diff.split('\n')) {
    if (line.startsWith('diff --git ')) {
      flush();
      currentPath = null;
      const target = line.replace(/^diff --git a\/\S+ b\//, '');
      file = { target, isNewTest: false };
      continue;
    }
    if (line.startsWith('new file mode') && file) {
      file.isNewTest = true;
      continue;
    }
    if (line.startsWith('rename from ') && file) {
      const source = line.slice(12);
      file.isNewTest = !isTestFile(source);
      continue;
    }
    if (line.startsWith('--- ')) {
      const source = line.slice(4).replace(/^a\//, '');
      currentPath = isTestFile(source) ? source : null;
      continue;
    }
    if (line.startsWith('+++ ')) {
      const target = line.slice(4).replace(/^b\//, '');
      if (target !== '/dev/null') {
        currentPath = isTestFile(target) ? target : null;
      }
      continue;
    }
    if (!currentPath) continue;

    const sign = line[0] === '+' ? 1 : line[0] === '-' ? -1 : 0;
    if (sign === 0) continue;

    netLines += sign;
    const lang = classifyTestLanguage(currentPath);
    if (lang !== 'other' && isTestCaseLine(lang, line.slice(1))) {
      kinds[lang] += sign;
    }
  }
  flush();

  return {
    kinds,
    netCases: kinds.go + kinds.js + kinds.py,
    netLines,
    newTestFiles,
  };
}

function renderTestDeltaComment(delta, { owner = 'Tencent', repo = 'WeKnora' } = {}) {
  if (
    delta.netCases < NET_CASES_TO_REPORT &&
    delta.netLines < NET_LINES_TO_REPORT &&
    delta.newTestFiles.length < NEW_TEST_FILES_TO_REPORT
  ) {
    return null;
  }

  const signed = (n) => (n > 0 ? `+${n}` : String(n));
  const breakdown = [
    delta.kinds.go !== 0 ? `Go ${signed(delta.kinds.go)}` : null,
    delta.kinds.js !== 0 ? `JS/TS ${signed(delta.kinds.js)}` : null,
    delta.kinds.py !== 0 ? `Python ${signed(delta.kinds.py)}` : null,
  ]
    .filter(Boolean)
    .join(', ');

  const lines = [
    MARKER,
    `This PR changes the test suite by **${signed(delta.netCases)} test cases**` +
      `${breakdown ? ` (${breakdown})` : ''} and **${signed(delta.netLines)} net test lines**.`,
  ];

  if (delta.newTestFiles.length > 0) {
    const sample = delta.newTestFiles.slice(0, 8).map((f) => `\`${f}\``).join(', ');
    const more = delta.newTestFiles.length > 8 ? ` (+${delta.newTestFiles.length - 8} more)` : '';
    lines.push(
      '',
      `New test files (${delta.newTestFiles.length}): ${sample}${more}.`,
      'Prefer extending an existing test file or table-driven test over adding standalone files for a single fix.',
    );
  }

  lines.push(
    '',
    `> Reminder: Prefer focused real-path regression tests over speculative edge-case matrices or artificial internal mocks. See [CONTRIBUTING.md](https://github.com/${owner}/${repo}/blob/main/CONTRIBUTING.md).`,
    '',
    `> 提示：请优先补充贴近真实调用链路的定向回归测试，避免为极端边缘场景堆砌冗余单测或失真 Mock。详见 [CONTRIBUTING.md](https://github.com/${owner}/${repo}/blob/main/CONTRIBUTING.md)。`,
  );

  return lines.join('\n');
}

module.exports = {
  MARKER,
  SIZE_LABELS,
  countTestDelta,
  isTestFile,
  parseNumstat,
  renderTestDeltaComment,
  resolveSizeLabel,
};
