import test from 'node:test';
import assert from 'node:assert/strict';
import { createRequire } from 'node:module';

const require = createRequire(import.meta.url);
const { enforcePrRateLimit } = require('./pr-rate-limit.cjs');

const HOUR_MS = 60 * 60 * 1000;
const MINUTE_MS = 60 * 1000;
const SECOND_MS = 1000;
const BASE_NOW = Date.parse('2026-12-11T12:00:00Z');

/**
 * Lightweight in-memory GitHub repository simulator implementing the exact
 * Octokit endpoints consumed by enforcePrRateLimit, including pagination
 * and issue timeline events (`issues.listEvents`).
 */
function createFakeGitHub({ items = [], existingLabels = [], eventsByNumber = {}, pageSize = 100 } = {}) {
  const store = items.map((item) => ({
    ...item,
    updated_at: item.updated_at || item.created_at,
    labels: (item.labels || []).map((l) => (typeof l === 'string' ? { name: l } : { ...l })),
  }));
  const eventsMap = new Map(
    Object.entries(eventsByNumber).map(([num, evs]) => [Number(num), evs.map((e) => ({ ...e }))]),
  );
  const labels = new Set(existingLabels.map((l) => l.toLowerCase()));
  const comments = [];
  const logs = { info: [], warning: [] };
  const apiCalls = { listForRepo: 0, listEvents: 0 };

  const core = {
    info: (msg) => logs.info.push(msg),
    warning: (msg) => logs.warning.push(msg),
  };

  function queryIssues({ creator, state = 'open', sort = 'created', direction = 'desc' }) {
    const list = store.filter((item) => {
      if (creator && item.user.login.toLowerCase() !== creator.toLowerCase()) {
        return false;
      }
      if (state !== 'all' && item.state !== state) {
        return false;
      }
      return true;
    });

    list.sort((a, b) => {
      const key = sort === 'created' ? 'created_at' : 'updated_at';
      const diff = Date.parse(a[key]) - Date.parse(b[key]);
      const tie = diff !== 0 ? diff : a.number - b.number;
      return direction === 'desc' ? -tie : tie;
    });

    return list;
  }

  const github = {
    rest: {
      pulls: {
        async get({ pull_number }) {
          const found = store.find((item) => item.number === pull_number && item.pull_request);
          if (!found) {
            const err = new Error(`PR #${pull_number} not found`);
            err.status = 404;
            throw err;
          }
          return { data: { ...found } };
        },
        async update({ pull_number, state }) {
          const found = store.find((item) => item.number === pull_number && item.pull_request);
          if (!found) {
            const err = new Error(`PR #${pull_number} not found`);
            err.status = 404;
            throw err;
          }
          found.state = state;
          return { data: { ...found } };
        },
      },
      repos: {
        async listPullRequestsAssociatedWithCommit({ commit_sha }) {
          const found = store.filter(
            (item) => item.pull_request && item.head && item.head.sha === commit_sha,
          );
          return { data: found.map((item) => ({ ...item })) };
        },
      },
      issues: {
        listForRepo: Symbol('issues.listForRepo'),
        listEvents: Symbol('issues.listEvents'),
        async createLabel({ name }) {
          const key = name.toLowerCase();
          if (labels.has(key)) {
            const err = new Error('Validation Failed: already_exists');
            err.status = 422;
            throw err;
          }
          labels.add(key);
          return { data: { name } };
        },
        async addLabels({ issue_number, labels: toAdd }) {
          const found = store.find((item) => item.number === issue_number);
          if (!found) {
            throw new Error(`Issue #${issue_number} not found`);
          }
          for (const name of toAdd) {
            labels.add(name.toLowerCase());
            if (!found.labels.some((l) => l.name.toLowerCase() === name.toLowerCase())) {
              found.labels.push({ name });
            }
          }
          return { data: found.labels };
        },
        async createComment({ issue_number, body }) {
          comments.push({ issue_number, body });
          return { data: { id: comments.length, body } };
        },
      },
    },
    paginate: {
      async *iterator(endpoint, params) {
        let all;
        if (endpoint === github.rest.issues.listForRepo) {
          apiCalls.listForRepo += 1;
          all = queryIssues(params);
        } else if (endpoint === github.rest.issues.listEvents) {
          apiCalls.listEvents += 1;
          all = eventsMap.get(params.issue_number) || [];
        } else {
          throw new Error(`Unexpected paginate endpoint: ${String(endpoint)}`);
        }

        const size = Math.min(pageSize, params.per_page || 100);
        if (all.length === 0) {
          yield { data: [] };
          return;
        }
        for (let i = 0; i < all.length; i += size) {
          yield { data: all.slice(i, i + size) };
        }
      },
    },
  };

  function makeContext(prNumber, { action = 'opened', sender } = {}) {
    const pr = store.find((item) => item.number === prNumber && item.pull_request);
    assert.ok(pr, `PR #${prNumber} must exist in simulator`);
    return {
      repo: { owner: 'Tencent', repo: 'WeKnora' },
      actor: sender || pr.user.login,
      payload: {
        action,
        pull_request: { ...pr },
        sender: { login: sender || pr.user.login },
        repository: { default_branch: 'main' },
      },
    };
  }

  function makeWorkflowRunContext(
    prNumber,
    { linked = true, headSha, event = 'pull_request' } = {},
  ) {
    const pr = store.find((item) => item.number === prNumber && item.pull_request);
    assert.ok(pr, `PR #${prNumber} must exist in simulator`);
    return {
      repo: { owner: 'Tencent', repo: 'WeKnora' },
      actor: 'github-actions[bot]',
      payload: {
        workflow_run: {
          event,
          head_sha: headSha || pr.head?.sha || `sha-${prNumber}`,
          pull_requests: linked ? [{ number: prNumber }] : [],
          head_repository: { owner: { login: pr.user.login } },
        },
        sender: { login: 'github-actions[bot]' },
        repository: { default_branch: 'main' },
      },
    };
  }

  return {
    github,
    core,
    store,
    eventsMap,
    comments,
    labels,
    logs,
    apiCalls,
    makeContext,
    makeWorkflowRunContext,
  };
}

function makePr(number, author, createdAtMs, opts = {}) {
  return {
    number,
    user: { login: author },
    author_association: opts.association || 'FIRST_TIME_CONTRIBUTOR',
    state: opts.state || 'open',
    created_at: new Date(createdAtMs).toISOString(),
    updated_at: new Date(opts.updatedAtMs ?? createdAtMs).toISOString(),
    labels: opts.labels || [],
    ...(opts.headSha ? { head: { sha: opts.headSha } } : {}),
    pull_request: { url: `https://api.github.com/repos/Tencent/WeKnora/pulls/${number}` },
  };
}

function makeIssue(number, author, createdAtMs, opts = {}) {
  return {
    number,
    user: { login: author },
    author_association: opts.association || 'NONE',
    state: opts.state || 'open',
    created_at: new Date(createdAtMs).toISOString(),
    updated_at: new Date(opts.updatedAtMs ?? createdAtMs).toISOString(),
    labels: opts.labels || [],
  };
}

test('maintainers and trusted bots are exempt from both limits', async () => {
  for (const [author, association] of [
    ['org-owner', 'OWNER'],
    ['org-member', 'MEMBER'],
    ['repo-collab', 'COLLABORATOR'],
    ['dependabot[bot]', 'CONTRIBUTOR'],
  ]) {
    const items = Array.from({ length: 25 }, (_, i) =>
      makePr(i + 1, author, BASE_NOW - (25 - i) * MINUTE_MS, { association }),
    );
    const sim = createFakeGitHub({ items });

    const res = await enforcePrRateLimit({
      github: sim.github,
      context: sim.makeContext(25),
      core: sim.core,
      now: BASE_NOW,
    });

    assert.equal(res.status, 'exempt');
    assert.deepEqual(res.closed, []);
    assert.equal(sim.comments.length, 0);
    assert.equal(sim.store.find((p) => p.number === 25).state, 'open');
  }
});

test('allows first 3 PRs in 24h and closes the 4th with bilingual comment and label', async () => {
  const items = [
    makePr(101, 'alice', BASE_NOW - 5 * HOUR_MS),
    makePr(102, 'alice', BASE_NOW - 3 * HOUR_MS),
    makePr(103, 'alice', BASE_NOW - 1 * HOUR_MS),
  ];
  const sim = createFakeGitHub({ items });

  const third = await enforcePrRateLimit({
    github: sim.github,
    context: sim.makeContext(103),
    core: sim.core,
    now: BASE_NOW,
  });
  assert.equal(third.status, 'allowed');
  assert.equal(sim.comments.length, 0);

  // 4th PR within 24h must be closed
  sim.store.push(makePr(104, 'alice', BASE_NOW));
  const fourth = await enforcePrRateLimit({
    github: sim.github,
    context: sim.makeContext(104),
    core: sim.core,
    now: BASE_NOW,
  });

  assert.equal(fourth.status, 'rate_limited');
  assert.deepEqual(fourth.closed, [104]);
  const pr104 = sim.store.find((p) => p.number === 104);
  assert.equal(pr104.state, 'closed');
  assert.ok(pr104.labels.some((l) => l.name === 'rate-limited'));
  assert.equal(sim.comments.length, 1);
  assert.match(sim.comments[0].body, /24-hour submission limit/);
  assert.match(sim.comments[0].body, /24 小时提交上限/);
  assert.match(sim.comments[0].body, /CONTRIBUTING\.md/);
  assert.doesNotMatch(sim.comments[0].body, /Open PR limit/);
  // Ensure PR numbers are wrapped in backticks (no bare #101 cross-references).
  assert.match(sim.comments[0].body, /`#101`/);
  assert.doesNotMatch(sim.comments[0].body, /(^|[^`])#101/);
});

test('anchors 24h submission window at PR created_at so runner queue delay cannot bypass the limit', async () => {
  const firstSubmittedMs = BASE_NOW - 24 * HOUR_MS + MINUTE_MS; // 23h59m before BASE_NOW
  const items = [
    makePr(151, 'delayed-user', firstSubmittedMs),
    makePr(152, 'delayed-user', firstSubmittedMs + HOUR_MS),
    makePr(153, 'delayed-user', firstSubmittedMs + 2 * HOUR_MS),
    // 4th PR submitted 23h59m after #151 (inside the 24h window)
    makePr(154, 'delayed-user', BASE_NOW),
  ];
  const sim = createFakeGitHub({ items });

  // Workflow runner executes 2 minutes late (after #151 is 24h01m old relative to `now`).
  const resDelayed = await enforcePrRateLimit({
    github: sim.github,
    context: sim.makeContext(154, { action: 'opened' }),
    core: sim.core,
    now: BASE_NOW + 2 * MINUTE_MS,
  });
  assert.equal(resDelayed.status, 'rate_limited');
  assert.deepEqual(resDelayed.closed, [154]);

  // A genuinely later PR submitted 24h01m after #151 (when #151 is outside the 24h window) is allowed
  // if only 3 PRs exist in its 24h window.
  const sim2 = createFakeGitHub({
    items: [
      makePr(161, 'on-time-user', BASE_NOW - 24 * HOUR_MS - MINUTE_MS),
      makePr(162, 'on-time-user', BASE_NOW - 20 * HOUR_MS),
      makePr(163, 'on-time-user', BASE_NOW - 10 * HOUR_MS),
      makePr(164, 'on-time-user', BASE_NOW),
    ],
  });
  const resAllowed = await enforcePrRateLimit({
    github: sim2.github,
    context: sim2.makeContext(164, { action: 'opened' }),
    core: sim2.core,
    now: BASE_NOW + 2 * MINUTE_MS,
  });
  assert.equal(resAllowed.status, 'allowed');
});

test('counts closed PRs in 24h window and blocks self-reopening a rate-limited PR', async () => {
  const items = [
    makePr(201, 'spammer', BASE_NOW - 4 * HOUR_MS, { state: 'closed' }),
    makePr(202, 'spammer', BASE_NOW - 3 * HOUR_MS, { state: 'closed' }),
    makePr(203, 'spammer', BASE_NOW - 2 * HOUR_MS, { state: 'closed' }),
    makePr(204, 'spammer', BASE_NOW - 10 * MINUTE_MS, { state: 'open' }),
  ];
  const sim = createFakeGitHub({ items });

  const opened = await enforcePrRateLimit({
    github: sim.github,
    context: sim.makeContext(204, { action: 'opened' }),
    core: sim.core,
    now: BASE_NOW,
  });
  assert.equal(opened.status, 'rate_limited');
  assert.deepEqual(opened.closed, [204]);

  // Spammer clicks Reopen on #204
  sim.store.find((p) => p.number === 204).state = 'open';
  const reopenedByAuthor = await enforcePrRateLimit({
    github: sim.github,
    context: sim.makeContext(204, { action: 'reopened', sender: 'spammer' }),
    core: sim.core,
    now: BASE_NOW + MINUTE_MS,
  });
  assert.equal(reopenedByAuthor.status, 'rate_limited');
  assert.deepEqual(reopenedByAuthor.closed, [204]);
  assert.equal(sim.store.find((p) => p.number === 204).state, 'closed');

  // Maintainer manually reopens #204 to grant an exception -> honored
  sim.store.find((p) => p.number === 204).state = 'open';
  const reopenedByMaintainer = await enforcePrRateLimit({
    github: sim.github,
    context: sim.makeContext(204, { action: 'reopened', sender: 'repo-maintainer' }),
    core: sim.core,
    now: BASE_NOW + 2 * MINUTE_MS,
  });
  assert.equal(reopenedByMaintainer.status, 'exempt');
  assert.equal(reopenedByMaintainer.reason, 'maintainer_reopen');
  assert.equal(sim.store.find((p) => p.number === 204).state, 'open');
});

test('allows normal user to reopen their own valid PR or an older PR within open limit', async () => {
  const items = [
    makePr(300, 'bob', BASE_NOW - 72 * HOUR_MS, { state: 'open' }), // reopened old PR from 3 days ago
    makePr(301, 'bob', BASE_NOW - 3 * HOUR_MS, { state: 'open' }),
    makePr(302, 'bob', BASE_NOW - 2 * HOUR_MS, { state: 'open' }),
    makePr(303, 'bob', BASE_NOW - 1 * HOUR_MS, { state: 'open' }),
  ];
  const sim = createFakeGitHub({ items });

  // Reopening #302 (rank 2 <= 3 in 24h) is allowed
  const res1 = await enforcePrRateLimit({
    github: sim.github,
    context: sim.makeContext(302, { action: 'reopened', sender: 'bob' }),
    core: sim.core,
    now: BASE_NOW,
  });
  assert.equal(res1.status, 'allowed');

  // Reopening old #300 (created 3 days ago, outside 24h window) is allowed when open PRs <= 20
  const res2 = await enforcePrRateLimit({
    github: sim.github,
    context: sim.makeContext(300, { action: 'reopened', sender: 'bob' }),
    core: sim.core,
    now: BASE_NOW,
  });
  assert.equal(res2.status, 'allowed');
});

test('enforces max 20 open PRs across paginated issues and closes only the reopened PR when over cap', async () => {
  const items = [];
  // Add 30 plain issues to force multi-page pagination (pageSize=10) and ensure issues are ignored.
  for (let i = 1; i <= 30; i += 1) {
    items.push(makeIssue(i, 'carol', BASE_NOW - (60 + i) * HOUR_MS));
  }
  // 20 existing open PRs from previous days (none updated recently)
  for (let i = 1; i <= 20; i += 1) {
    items.push(makePr(100 + i, 'carol', BASE_NOW - (50 - i) * HOUR_MS));
  }
  // 21st newly opened PR today (24h count = 1, open count = 21)
  items.push(makePr(121, 'carol', BASE_NOW - 2 * MINUTE_MS));

  const sim = createFakeGitHub({ items, pageSize: 10 });
  const resOpen = await enforcePrRateLimit({
    github: sim.github,
    context: sim.makeContext(121, { action: 'opened' }),
    core: sim.core,
    now: BASE_NOW,
  });

  assert.equal(resOpen.status, 'rate_limited');
  assert.deepEqual(resOpen.closed, [121]);
  // No older PR had updated_at >= #121.created_at, so listEvents was never called.
  assert.equal(sim.apiCalls.listEvents, 0);
  assert.match(sim.comments[0].body, /Open PR limit/);
  assert.doesNotMatch(sim.comments[0].body, /24-hour submission limit/);

  // Reopening an OLD closed PR (#50, created 10 days ago) when Carol already has 20 open PRs
  // including a brand-new valid PR (#120 created 5 min ago).
  sim.store.find((p) => p.number === 120).created_at = new Date(BASE_NOW - 5 * MINUTE_MS).toISOString();
  sim.store.push(
    makePr(50, 'carol', BASE_NOW - 240 * HOUR_MS, {
      state: 'open',
      updatedAtMs: BASE_NOW,
    }),
  );

  const resReopen = await enforcePrRateLimit({
    github: sim.github,
    context: sim.makeContext(50, { action: 'reopened', sender: 'carol' }),
    core: sim.core,
    now: BASE_NOW,
  });

  assert.equal(resReopen.status, 'rate_limited');
  // Must close ONLY #50 (the reopened PR), NEVER #120 (a valid recently opened PR).
  assert.deepEqual(resReopen.closed, [50]);
  assert.equal(sim.store.find((p) => p.number === 50).state, 'closed');
  assert.equal(sim.store.find((p) => p.number === 120).state, 'open');
});

test('interleaved 20th opened PR and subsequent reopen of an old PR keeps the valid 20th PR open', async () => {
  // Author has 19 existing open PRs (#1..#19), opens valid #20 at T=0, then reopens old #5 at T+2s.
  // Even when #20's workflow runs while #5 is already open, #20 must stay open and #5 must be closed.
  const openTimeMs = BASE_NOW;
  const reopenTimeMs = BASE_NOW + 2 * SECOND_MS;
  const items = Array.from({ length: 19 }, (_, i) =>
    makePr(100 + i + 1, 'erin', openTimeMs - (60 - i) * HOUR_MS),
  );
  items.push(makePr(200, 'erin', openTimeMs)); // valid 20th PR
  items.push(
    makePr(50, 'erin', openTimeMs - 240 * HOUR_MS, {
      state: 'open',
      updatedAtMs: reopenTimeMs,
    }),
  );

  const sim = createFakeGitHub({
    items,
    eventsByNumber: {
      50: [
        { event: 'closed', created_at: new Date(openTimeMs - 100 * HOUR_MS).toISOString() },
        { event: 'reopened', created_at: new Date(reopenTimeMs).toISOString() },
      ],
    },
  });

  // Run 1: #200 (`opened`) runs first while #50 is already visible as open.
  const resOpened = await enforcePrRateLimit({
    github: sim.github,
    context: sim.makeContext(200, { action: 'opened' }),
    core: sim.core,
    now: reopenTimeMs + SECOND_MS,
  });
  assert.equal(resOpened.status, 'allowed');
  assert.equal(sim.apiCalls.listEvents, 1); // Only #50 had updated_at >= #200.created_at
  assert.equal(sim.store.find((p) => p.number === 200).state, 'open');

  // Run 2: queued #50 (`reopened`) runs next and is closed as the 21st open PR.
  const resReopened = await enforcePrRateLimit({
    github: sim.github,
    context: sim.makeContext(50, { action: 'reopened', sender: 'erin' }),
    core: sim.core,
    now: reopenTimeMs + 5 * SECOND_MS,
  });
  assert.equal(resReopened.status, 'rate_limited');
  assert.deepEqual(resReopened.closed, [50]);
  assert.equal(sim.store.find((p) => p.number === 50).state, 'closed');
  assert.equal(sim.store.find((p) => p.number === 200).state, 'open');
});

test('burst sweep catches concurrency-dropped excess PRs without closing valid or pre-labeled PRs', async () => {
  const items = [
    // Valid first 3 PRs in burst
    makePr(401, 'burst-bot', BASE_NOW - 60 * SECOND_MS),
    makePr(402, 'burst-bot', BASE_NOW - 50 * SECOND_MS),
    makePr(403, 'burst-bot', BASE_NOW - 40 * SECOND_MS),
    // Excess PRs whose intermediate workflow runs were dropped by concurrency queueing
    makePr(404, 'burst-bot', BASE_NOW - 30 * SECOND_MS),
    makePr(405, 'burst-bot', BASE_NOW - 20 * SECOND_MS),
    makePr(406, 'burst-bot', BASE_NOW - 10 * SECOND_MS),
    // Previously rate-limited PR manually reopened by a maintainer (carries rate-limited label)
    makePr(400, 'burst-bot', BASE_NOW - 35 * SECOND_MS, { labels: ['rate-limited'] }),
  ];

  const sim = createFakeGitHub({ items });

  const res = await enforcePrRateLimit({
    github: sim.github,
    context: sim.makeContext(406, { action: 'opened' }),
    core: sim.core,
    now: BASE_NOW,
  });

  assert.equal(res.status, 'rate_limited');
  // #401, #402, #403 stay open (within first 3); #400 stays open (already labeled -> maintainer override);
  // #404, #405, #406 are closed.
  assert.deepEqual(res.closed.sort((a, b) => a - b), [404, 405, 406]);
  for (const n of [400, 401, 402, 403]) {
    assert.equal(sim.store.find((p) => p.number === n).state, 'open', `PR #${n} should stay open`);
  }
  for (const n of [404, 405, 406]) {
    assert.equal(sim.store.find((p) => p.number === n).state, 'closed', `PR #${n} should be closed`);
  }
});

test('skips PR that was already closed before the job ran', async () => {
  const items = [
    makePr(501, 'dave', BASE_NOW - 3 * HOUR_MS),
    makePr(502, 'dave', BASE_NOW - 2 * HOUR_MS),
    makePr(503, 'dave', BASE_NOW - 1 * HOUR_MS),
    makePr(504, 'dave', BASE_NOW, { state: 'closed' }),
  ];
  const sim = createFakeGitHub({ items });

  const res = await enforcePrRateLimit({
    github: sim.github,
    context: sim.makeContext(504, { action: 'opened' }),
    core: sim.core,
    now: BASE_NOW,
  });

  assert.equal(res.status, 'skipped');
  assert.equal(res.reason, 'already_closed');
  assert.equal(sim.comments.length, 0);
});

test('workflow_run payload enforces the same limits as a direct pull_request payload', async () => {
  const items = [
    makePr(601, 'frank', BASE_NOW - 5 * HOUR_MS),
    makePr(602, 'frank', BASE_NOW - 3 * HOUR_MS),
    makePr(603, 'frank', BASE_NOW - 1 * HOUR_MS),
  ];
  const sim = createFakeGitHub({ items });

  const third = await enforcePrRateLimit({
    github: sim.github,
    context: sim.makeWorkflowRunContext(603),
    core: sim.core,
    now: BASE_NOW,
  });
  assert.equal(third.status, 'allowed');
  assert.equal(sim.comments.length, 0);

  sim.store.push(makePr(604, 'frank', BASE_NOW));
  const fourth = await enforcePrRateLimit({
    github: sim.github,
    context: sim.makeWorkflowRunContext(604),
    core: sim.core,
    now: BASE_NOW,
  });

  assert.equal(fourth.status, 'rate_limited');
  assert.deepEqual(fourth.closed, [604]);
  assert.equal(sim.store.find((p) => p.number === 604).state, 'closed');
  assert.equal(sim.comments.length, 1);
  assert.match(sim.comments[0].body, /24-hour submission limit/);
});

test('workflow_run payload resolves a fork PR from head_sha when pull_requests is empty', async () => {
  const items = [
    makePr(611, 'grace', BASE_NOW - 4 * HOUR_MS, { headSha: 'sha-611' }),
    makePr(612, 'grace', BASE_NOW - 3 * HOUR_MS, { headSha: 'sha-612' }),
    makePr(613, 'grace', BASE_NOW - 2 * HOUR_MS, { headSha: 'sha-613' }),
    makePr(614, 'grace', BASE_NOW, { headSha: 'sha-614' }),
  ];
  const sim = createFakeGitHub({ items });

  const res = await enforcePrRateLimit({
    github: sim.github,
    context: sim.makeWorkflowRunContext(614, { linked: false, headSha: 'sha-614' }),
    core: sim.core,
    now: BASE_NOW,
  });

  assert.equal(res.status, 'rate_limited');
  assert.deepEqual(res.closed, [614]);
  assert.equal(sim.store.find((p) => p.number === 614).state, 'closed');
});

test('workflow_run payload derives opened vs reopened from timeline events', async () => {
  const items = [
    makePr(621, 'heidi', BASE_NOW - 5 * HOUR_MS, { state: 'closed' }),
    makePr(622, 'heidi', BASE_NOW - 4 * HOUR_MS, { state: 'closed' }),
    makePr(623, 'heidi', BASE_NOW - 3 * HOUR_MS, { state: 'closed' }),
    makePr(624, 'heidi', BASE_NOW - 10 * MINUTE_MS, { state: 'open' }),
  ];
  const sim = createFakeGitHub({ items });

  // Author reopened #624: timeline shows a reopened event by the author -> still limited.
  sim.eventsMap.set(624, [
    { event: 'reopened', created_at: new Date(BASE_NOW - MINUTE_MS).toISOString(), actor: { login: 'heidi' } },
  ]);
  const reopenedByAuthor = await enforcePrRateLimit({
    github: sim.github,
    context: sim.makeWorkflowRunContext(624),
    core: sim.core,
    now: BASE_NOW,
  });
  assert.equal(reopenedByAuthor.status, 'rate_limited');
  assert.deepEqual(reopenedByAuthor.closed, [624]);

  // Maintainer reopened #624: timeline shows a reopened event by a maintainer -> honored.
  sim.store.find((p) => p.number === 624).state = 'open';
  sim.eventsMap.set(624, [
    { event: 'closed', created_at: new Date(BASE_NOW - 2 * MINUTE_MS).toISOString(), actor: { login: 'heidi' } },
    { event: 'reopened', created_at: new Date(BASE_NOW - MINUTE_MS).toISOString(), actor: { login: 'repo-maintainer' } },
  ]);
  const reopenedByMaintainer = await enforcePrRateLimit({
    github: sim.github,
    context: sim.makeWorkflowRunContext(624),
    core: sim.core,
    now: BASE_NOW,
  });
  assert.equal(reopenedByMaintainer.status, 'exempt');
  assert.equal(reopenedByMaintainer.reason, 'maintainer_reopen');
  assert.equal(sim.store.find((p) => p.number === 624).state, 'open');
});

test('workflow_run payload ignores runs that were not triggered by pull_request events', async () => {
  const items = [makePr(631, 'ivan', BASE_NOW - HOUR_MS)];
  const sim = createFakeGitHub({ items });

  const res = await enforcePrRateLimit({
    github: sim.github,
    context: sim.makeWorkflowRunContext(631, { event: 'push' }),
    core: sim.core,
    now: BASE_NOW,
  });

  assert.equal(res.status, 'skipped');
  assert.equal(res.reason, 'not_pull_request_event');
  assert.equal(sim.comments.length, 0);
});
