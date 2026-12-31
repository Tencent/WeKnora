import test from 'node:test';
import assert from 'node:assert/strict';
import { createRequire } from 'node:module';

const require = createRequire(import.meta.url);
const {
  CLOSING_LABEL,
  KEEP_OPEN_LABEL,
  REBASE_LABEL,
  TRUSTED_LABEL,
  decide,
  sweep,
} = require('./pr-cleanup.cjs');

const HOUR_MS = 60 * 60 * 1000;
const DAY_MS = 24 * HOUR_MS;
const NOW = Date.parse('2026-12-31T12:00:00Z');
const EMPTY_LISTS = { vouched: new Set(), denounced: new Map(), exemptions: new Set() };

function makeNode(overrides = {}) {
  return {
    number: 100,
    state: 'OPEN',
    mergeable: 'MERGEABLE',
    baseRefName: 'main',
    updatedAt: new Date(NOW - 10 * DAY_MS).toISOString(),
    authorAssociation: 'FIRST_TIME_CONTRIBUTOR',
    author: { login: 'external-dev', __typename: 'User' },
    labels: { nodes: [] },
    timelineItems: { nodes: [] },
    ...overrides,
  };
}

test('decide requests rebase for conflicting unvouched PR and skips vouched/maintainer/keep-open PRs', () => {
  assert.equal(decide(makeNode({ mergeable: 'CONFLICTING' }), EMPTY_LISTS, NOW), 'request-rebase');

  // Exempt by VOUCHED.td
  assert.equal(
    decide(makeNode({ mergeable: 'CONFLICTING' }), {
      ...EMPTY_LISTS,
      vouched: new Set(['external-dev']),
    }, NOW),
    'skip',
  );

  // Exempt by vouch:trusted label
  assert.equal(
    decide(
      makeNode({ mergeable: 'CONFLICTING', labels: { nodes: [{ name: TRUSTED_LABEL }] } }),
      EMPTY_LISTS,
      NOW,
    ),
    'skip',
  );

  // Exempt by authorAssociation
  assert.equal(
    decide(makeNode({ mergeable: 'CONFLICTING', authorAssociation: 'MEMBER' }), EMPTY_LISTS, NOW),
    'skip',
  );

  // Exempt by triage:keep-open
  assert.equal(
    decide(
      makeNode({ mergeable: 'CONFLICTING', labels: { nodes: [{ name: KEEP_OPEN_LABEL }] } }),
      EMPTY_LISTS,
      NOW,
    ),
    'skip',
  );
});

test('decide handles needs-rebase lifecycle (skip while active, close after 7d idle, clear when rebased)', () => {
  // Active within 7 days -> keep open
  assert.equal(
    decide(
      makeNode({
        mergeable: 'CONFLICTING',
        updatedAt: new Date(NOW - 3 * DAY_MS).toISOString(),
        labels: { nodes: [{ name: REBASE_LABEL }] },
      }),
      EMPTY_LISTS,
      NOW,
    ),
    'skip',
  );

  // Idle >= 7 days and still conflicting -> close
  assert.equal(
    decide(
      makeNode({
        mergeable: 'CONFLICTING',
        updatedAt: new Date(NOW - 8 * DAY_MS).toISOString(),
        labels: { nodes: [{ name: REBASE_LABEL }] },
      }),
      EMPTY_LISTS,
      NOW,
    ),
    'close-conflict',
  );

  // Conflict resolved -> clear label
  assert.equal(
    decide(
      makeNode({
        mergeable: 'MERGEABLE',
        updatedAt: new Date(NOW - 1 * HOUR_MS).toISOString(),
        labels: { nodes: [{ name: REBASE_LABEL }] },
      }),
      EMPTY_LISTS,
      NOW,
    ),
    'clear-rebase',
  );
});

test('decide handles 72h triage:closing grace window and clears notice on any new activity', () => {
  const labeledTime = NOW - 80 * HOUR_MS;

  // No activity since label, > 72h elapsed -> close
  assert.equal(
    decide(
      makeNode({
        updatedAt: new Date(labeledTime + 2000).toISOString(),
        labels: { nodes: [{ name: CLOSING_LABEL }] },
        timelineItems: {
          nodes: [{ createdAt: new Date(labeledTime).toISOString(), label: { name: CLOSING_LABEL } }],
        },
      }),
      EMPTY_LISTS,
      NOW,
    ),
    'close-notice',
  );

  // Author replied or pushed after label -> clear notice
  assert.equal(
    decide(
      makeNode({
        updatedAt: new Date(labeledTime + 2 * HOUR_MS).toISOString(),
        labels: { nodes: [{ name: CLOSING_LABEL }] },
        timelineItems: {
          nodes: [{ createdAt: new Date(labeledTime).toISOString(), label: { name: CLOSING_LABEL } }],
        },
      }),
      EMPTY_LISTS,
      NOW,
    ),
    'clear-notice',
  );

  // Within 72h window -> wait
  const recentLabel = NOW - 24 * HOUR_MS;
  assert.equal(
    decide(
      makeNode({
        updatedAt: new Date(recentLabel).toISOString(),
        labels: { nodes: [{ name: CLOSING_LABEL }] },
        timelineItems: {
          nodes: [{ createdAt: new Date(recentLabel).toISOString(), label: { name: CLOSING_LABEL } }],
        },
      }),
      EMPTY_LISTS,
      NOW,
    ),
    'skip',
  );
});

test('sweep respects dryRun and executes actions cleanly when enforced', async () => {
  const labeledTime = NOW - 80 * HOUR_MS;
  const prs = [
    makeNode({ number: 1, mergeable: 'CONFLICTING' }),
    makeNode({
      number: 2,
      updatedAt: new Date(labeledTime).toISOString(),
      labels: { nodes: [{ name: CLOSING_LABEL }] },
      timelineItems: {
        nodes: [{ createdAt: new Date(labeledTime).toISOString(), label: { name: CLOSING_LABEL } }],
      },
    }),
  ];

  const actions = [];
  const github = {
    async graphql(query, vars) {
      if (query.includes('pullRequests(')) {
        return {
          repository: { pullRequests: { pageInfo: { hasNextPage: false, endCursor: null }, nodes: prs } },
        };
      }
      const pr = prs.find((p) => p.number === vars.number);
      return { repository: { pullRequest: pr } };
    },
    rest: {
      issues: {
        async createLabel() {},
        async createComment({ issue_number, body }) {
          actions.push({ type: 'comment', issue_number, body });
        },
        async addLabels({ issue_number, labels }) {
          actions.push({ type: 'addLabels', issue_number, labels });
        },
        async removeLabel({ issue_number, name }) {
          actions.push({ type: 'removeLabel', issue_number, name });
        },
      },
      pulls: {
        async update({ pull_number, state }) {
          actions.push({ type: 'updatePull', pull_number, state });
        },
      },
    },
  };
  const core = { info() {}, warning() {} };
  const context = { repo: { owner: 'Tencent', repo: 'WeKnora' } };

  // Dry run should mutate nothing
  const dryCounts = await sweep({
    github,
    context,
    core,
    dryRun: true,
    trustLists: EMPTY_LISTS,
    now: NOW,
    mergeableWaitMs: 0,
    writePauseMs: 0,
  });
  assert.deepEqual(dryCounts, { 'request-rebase': 1, 'close-notice': 1 });
  assert.equal(actions.length, 0);

  // Enforced run performs expected mutations
  const realCounts = await sweep({
    github,
    context,
    core,
    dryRun: false,
    trustLists: EMPTY_LISTS,
    now: NOW,
    mergeableWaitMs: 0,
    writePauseMs: 0,
  });
  assert.deepEqual(realCounts, { 'request-rebase': 1, 'close-notice': 1 });
  assert.ok(actions.some((a) => a.type === 'addLabels' && a.issue_number === 1 && a.labels.includes(REBASE_LABEL)));
  assert.ok(actions.some((a) => a.type === 'updatePull' && a.pull_number === 2 && a.state === 'closed'));
  assert.ok(actions.some((a) => a.type === 'removeLabel' && a.issue_number === 2 && a.name === CLOSING_LABEL));
});
