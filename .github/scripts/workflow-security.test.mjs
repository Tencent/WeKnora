import test from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { createRequire } from 'node:module';

const require = createRequire(import.meta.url);
const { loadTrustLists } = require('./vouch-list.cjs');

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const GITHUB_DIR = path.resolve(__dirname, '..');
const WORKFLOWS_DIR = path.join(GITHUB_DIR, 'workflows');

const workflowFiles = fs
  .readdirSync(WORKFLOWS_DIR)
  .filter((name) => name.endsWith('.yml') || name.endsWith('.yaml'))
  .sort();

const readWorkflow = (name) => fs.readFileSync(path.join(WORKFLOWS_DIR, name), 'utf8');

function extractJobs(content) {
  const parts = content.split(/^jobs:\s*$/m);
  if (parts.length < 2) return {};
  const body = parts[1];
  const result = {};
  for (const block of body.split(/^(?=  [\w-]+:\s*$)/m)) {
    const match = /^  ([\w-]+):\s*$/m.exec(block);
    if (match) {
      result[match[1]] = block;
    }
  }
  return result;
}

test('every workflow declares explicit top-level permissions', () => {
  assert.ok(workflowFiles.length > 0, 'expected workflow files');
  for (const file of workflowFiles) {
    const content = readWorkflow(file);
    assert.match(
      content,
      /^permissions:/m,
      `${file} must declare top-level permissions (least privilege)`,
    );
  }
});

test('every external GitHub Action reference is pinned to a full 40-char commit SHA', () => {
  const usesRe = /^\s*(?:-\s+)?uses:\s*([^\s#]+)/gm;
  const pinnedRe = /^[^@\s]+@[0-9a-f]{40}$/;

  for (const file of workflowFiles) {
    const content = readWorkflow(file);
    for (const match of content.matchAll(usesRe)) {
      const ref = match[1];
      if (ref.startsWith('./') || ref.startsWith('docker://')) continue;
      assert.match(
        ref,
        pinnedRe,
        `${file}: action "${ref}" must be pinned to a 40-char lowercase commit SHA`,
      );
    }
  }
});

test('read-only actions/checkout steps set persist-credentials: false', () => {
  for (const file of workflowFiles) {
    const content = readWorkflow(file);
    const jobs = extractJobs(content);

    for (const [jobName, block] of Object.entries(jobs)) {
      const lines = block.split('\n');
      for (let i = 0; i < lines.length; i += 1) {
        const line = lines[i];
        const checkoutMatch = /^(\s*)(?:-\s+)?uses:\s*actions\/checkout@/.exec(line);
        if (!checkoutMatch) continue;

        const baseIndent = checkoutMatch[1].length + (line.trimStart().startsWith('- ') ? 2 : 0);
        const stepLines = [];
        for (let j = i + 1; j < lines.length; j += 1) {
          const nxt = lines[j];
          if (nxt.trim() === '') {
            stepLines.push(nxt);
            continue;
          }
          const indent = nxt.length - nxt.trimStart().length;
          if (indent < baseIndent || (indent <= checkoutMatch[1].length && nxt.trimStart().startsWith('- '))) {
            break;
          }
          stepLines.push(nxt);
        }

        const stepText = stepLines.join('\n');
        // Jobs that intentionally push commits back to git pass an explicit token (e.g. update-homebrew).
        if (/^\s+token:\s+/m.test(stepText)) continue;

        assert.match(
          stepText,
          /^\s+persist-credentials:\s*false\b/m,
          `${file} (${jobName}): actions/checkout must set persist-credentials: false`,
        );
      }
    }
  }
});

test('pull_request_target workflows never check out untrusted PR heads or execute project build commands', () => {
  const forbiddenRefRe = /ref:\s*.*(?:pull_request\.head|refs\/pull\/)/;
  const forbiddenExecRe = /\b(?:npm\s+(?:ci|install|run|test)|pnpm\s+|go\s+(?:build|test|run)|uv\s+|python3?\s+|make\s+)/;

  for (const file of workflowFiles) {
    const content = readWorkflow(file);
    if (!/^\s+pull_request_target:/m.test(content)) continue;

    assert.doesNotMatch(
      content,
      forbiddenRefRe,
      `${file}: pull_request_target workflow must never check out untrusted PR head ref`,
    );
    assert.doesNotMatch(
      content,
      forbiddenExecRe,
      `${file}: pull_request_target workflow must never execute project build/test/install commands`,
    );
  }
});

test('release-lite.yml never grants contents: write to build jobs', () => {
  const content = readWorkflow('release-lite.yml');
  // Top-level must be read-only
  const topSection = content.split(/^jobs:\s*$/m)[0];
  assert.doesNotMatch(topSection, /contents:\s*write/, 'release-lite.yml top-level must not grant contents: write');

  const jobs = extractJobs(content);
  for (const buildJob of ['build-frontend', 'build-binary', 'build-desktop-app']) {
    assert.ok(jobs[buildJob], `expected job ${buildJob} in release-lite.yml`);
    assert.doesNotMatch(
      jobs[buildJob],
      /contents:\s*write/,
      `release-lite.yml:${buildJob} must not hold contents: write`,
    );
  }
});

test('trust lists (.github/VOUCHED.td and .github/TRIAGE_EXEMPTIONS.td) are valid', () => {
  const lists = loadTrustLists(GITHUB_DIR);
  assert.ok(lists.vouched instanceof Set);
  assert.ok(lists.denounced instanceof Map);
  assert.ok(lists.exemptions instanceof Set);
});
