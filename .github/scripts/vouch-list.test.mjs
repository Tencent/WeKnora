import test from 'node:test';
import assert from 'node:assert/strict';
import { createRequire } from 'node:module';

const require = createRequire(import.meta.url);
const { loadTrustLists, parseExemptions, parseVouchList } = require('./vouch-list.cjs');

test('parseExemptions parses valid entries case-insensitively and ignores comments/blanks', () => {
  const logins = parseExemptions(`
    # Core maintainers
    github:Alice-Dev
    github:bob123

  `);
  assert.deepEqual([...logins], ['alice-dev', 'bob123']);
});

test('parseExemptions allows an empty comment-only file', () => {
  const logins = parseExemptions('# comment only\n\n');
  assert.equal(logins.size, 0);
});

test('parseExemptions fails closed on malformed entries, denouncements, and duplicates', () => {
  assert.throws(() => parseExemptions('-github:alice banned'), /malformed entry/);
  assert.throws(() => parseExemptions('github:alice # inline comment'), /malformed entry/);
  assert.throws(() => parseExemptions('alice'), /malformed entry/);
  assert.throws(() => parseExemptions('github:-bad'), /malformed entry/);
  assert.throws(() => parseExemptions('github:Alice\ngithub:alice\n'), /duplicate entry/);
});

test('parseVouchList parses vouched and denounced entries with reasons', () => {
  const { vouched, denounced } = parseVouchList(`
    # Vouched and denounced list
    github:TrustedUser
    -github:SpamBot Opened 100 automated PRs in 24 hours
  `);
  assert.deepEqual([...vouched], ['trusteduser']);
  assert.equal(denounced.get('spambot'), 'Opened 100 automated PRs in 24 hours');
});

test('parseVouchList fails closed on conflicting, duplicate, or reasonless entries', () => {
  assert.throws(() => parseVouchList('-github:nocomment'), /malformed entry/);
  assert.throws(
    () => parseVouchList('github:alice\n-github:Alice spam\n'),
    /both vouched and denounced/,
  );
  assert.throws(
    () => parseVouchList('-github:alice spam\ngithub:alice\n'),
    /both vouched and denounced/,
  );
  assert.throws(() => parseVouchList('github:alice\ngithub:ALICE\n'), /duplicate vouched/);
  assert.throws(
    () => parseVouchList('-github:bob a\n-github:BOB b\n'),
    /duplicate denounced/,
  );
});

test('repository VOUCHED.td and TRIAGE_EXEMPTIONS.td parse cleanly', () => {
  const lists = loadTrustLists();
  assert.ok(lists.vouched instanceof Set);
  assert.ok(lists.denounced instanceof Map);
  assert.ok(lists.exemptions instanceof Set);
});
