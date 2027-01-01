'use strict';

const { loadTrustLists } = require('./vouch-list.cjs');

const HOUR_MS = 60 * 60 * 1000;
const DEFAULT_CONFLICT_IDLE_DAYS = 7;
const DEFAULT_NOTICE_HOURS = 72;
const MAX_REQUESTS_PER_RUN = 100;
const MAX_CLOSES_PER_RUN = 50;
const MAX_RECHECKS_PER_RUN = 150;
const WRITE_PAUSE_MS = 1000;
const MERGEABLE_WAIT_MS = 120_000;
const READ_ATTEMPTS = 4;
const READ_RETRY_MS = 5000;
// GitHub stamps a label event and the PR's updatedAt a few seconds apart.
const SAME_MOMENT_MS = 15_000;

const REBASE_LABEL = 'needs-rebase';
const CLOSING_LABEL = 'triage:closing';
const KEEP_OPEN_LABEL = 'triage:keep-open';
const TRUSTED_LABEL = 'vouch:trusted';
const UNVOUCHED_LABEL = 'vouch:unvouched';
const EXEMPT_ASSOCIATIONS = new Set(['OWNER', 'MEMBER', 'COLLABORATOR']);

const SWEEP_QUERY = `
  query ($owner: String!, $repo: String!, $cursor: String) {
    repository(owner: $owner, name: $repo) {
      pullRequests(states: OPEN, first: 50, after: $cursor) {
        pageInfo { hasNextPage endCursor }
        nodes {
          number
          mergeable
          baseRefName
          updatedAt
          authorAssociation
          author { login __typename }
          labels(first: 100) { nodes { name } }
          timelineItems(itemTypes: [LABELED_EVENT], last: 20) {
            nodes { ... on LabeledEvent { createdAt label { name } } }
          }
        }
      }
    }
  }`;

const RECHECK_QUERY = `
  query ($owner: String!, $repo: String!, $number: Int!) {
    repository(owner: $owner, name: $repo) {
      pullRequest(number: $number) {
        state
        mergeable
        updatedAt
        authorAssociation
        labels(first: 100) { nodes { name } }
      }
    }
  }`;

const pause = (ms) => new Promise((resolve) => setTimeout(resolve, ms));

async function readGraphQL(github, query, variables, sleep = pause) {
  for (let attempt = 1; ; attempt += 1) {
    try {
      return await github.graphql(query, variables);
    } catch (error) {
      const transient = typeof error?.status === 'number' && error.status >= 500;
      if (attempt === READ_ATTEMPTS || !transient) {
        throw error;
      }
      await sleep(attempt * READ_RETRY_MS);
    }
  }
}

function labeledAt(pr, name) {
  const target = name.toLowerCase();
  const nodes = pr.timelineItems?.nodes || [];
  const last = nodes.filter((ev) => (ev?.label?.name || '').toLowerCase() === target).at(-1);
  return last?.createdAt ? Date.parse(last.createdAt) : undefined;
}

function isExemptFromConflictSweep(pr, { exemptions, vouched }, labels) {
  if (pr.author?.__typename === 'Bot') return true;
  if (EXEMPT_ASSOCIATIONS.has(pr.authorAssociation)) return true;
  if (labels.has(TRUSTED_LABEL)) return true;
  const login = (pr.author?.login || '').toLowerCase();
  if (!login) return false;
  return exemptions.has(login) || vouched.has(login);
}

/**
 * Pure decision function for PR conflict & triage-closing grace windows.
 * Activity is anything that advances `pr.updatedAt` (comment, push, review, label).
 */
function decide(
  pr,
  trustLists,
  now,
  {
    conflictIdleMs = DEFAULT_CONFLICT_IDLE_DAYS * 24 * HOUR_MS,
    noticeMs = DEFAULT_NOTICE_HOURS * HOUR_MS,
  } = {},
) {
  const labels = new Set((pr.labels?.nodes || []).map((l) => l.name.toLowerCase()));
  if (labels.has(KEEP_OPEN_LABEL)) return 'skip';

  const updatedAt = Date.parse(pr.updatedAt);

  // 1. 72-hour grace window following a triage closure notice.
  if (labels.has(CLOSING_LABEL)) {
    const since = labeledAt(pr, CLOSING_LABEL);
    if (since === undefined) return 'unknown-notice';
    // Any new activity after the label sends the PR back to triage.
    if (updatedAt - since > SAME_MOMENT_MS) return 'clear-notice';
    return now - since >= noticeMs ? 'close-notice' : 'skip';
  }

  // 2. 7-day merge conflict window for non-trusted external contributors.
  const exempt = isExemptFromConflictSweep(pr, trustLists, labels);
  const subject = !exempt;

  if (labels.has(REBASE_LABEL)) {
    if (!subject || pr.mergeable === 'MERGEABLE') return 'clear-rebase';
    const idle = now - updatedAt >= conflictIdleMs;
    return idle && pr.mergeable === 'CONFLICTING' ? 'close-conflict' : 'skip';
  }

  return subject && pr.mergeable === 'CONFLICTING' ? 'request-rebase' : 'skip';
}

function guideLink(context, anchor) {
  return `https://github.com/${context.repo.owner}/${context.repo.repo}/blob/main/CONTRIBUTING.md#${anchor}`;
}

function buildRebaseRequestComment(context, baseRefName, conflictDays) {
  const link = guideLink(context, 'conflict-window');
  return [
    `This PR currently has merge conflicts with \`${baseRefName}\`. Please rebase it or merge \`${baseRefName}\` into your branch.`,
    '',
    `If it still conflicts after **${conflictDays} days** with no activity, it will be closed automatically (see [conflict window](${link})).`,
    '',
    '---',
    '',
    `本 PR 当前与 \`${baseRefName}\` 分支存在合并冲突，请执行 rebase 或合并最新 \`${baseRefName}\` 解决冲突。`,
    '',
    `如在 **${conflictDays} 天**内无任何新活动且仍处于冲突状态，本 PR 将被自动关闭（详见 [CONTRIBUTING.md](${link})）。`,
  ].join('\n');
}

function buildCloseConflictComment(context, baseRefName, conflictDays) {
  const link = guideLink(context, 'conflict-window');
  return [
    `Closing: this PR still conflicts with \`${baseRefName}\` and has had no activity for ${conflictDays} days since the rebase request.`,
    '',
    `To continue, rebase the branch and comment here or open a focused replacement PR linking this one. See [conflict window](${link}).`,
    '',
    '---',
    '',
    `自动关闭：本 PR 在发出冲突提醒后已超过 ${conflictDays} 天无新活动，且仍与 \`${baseRefName}\` 存在合并冲突。`,
    '',
    `如需继续推进，请解决冲突后在此评论说明，或提交新的聚焦 PR 并关联本 PR。详见 [CONTRIBUTING.md](${link})。`,
  ].join('\n');
}

function buildCloseNoticeComment(context, noticeHours) {
  const link = guideLink(context, 'closure-and-reconsideration');
  return [
    `Closing: ${noticeHours} hours have passed since the triage notice above with no activity on this PR.`,
    '',
    `To ask for reconsideration, address the notice and comment here, or open a focused replacement PR linking this one. See [closure and reconsideration](${link}).`,
    '',
    '---',
    '',
    `自动关闭：分诊提示已发出超过 ${noticeHours} 小时且期间无任何新回复或提交。`,
    '',
    `如需重新审阅，请按上方说明补充或整改后在此评论，或重新提交聚焦 PR 并关联本 PR。详见 [CONTRIBUTING.md](${link})。`,
  ].join('\n');
}

async function ensureManagedLabels(github, context, core) {
  const managed = [
    {
      name: REBASE_LABEL,
      color: 'd93f0b',
      description: 'Conflicts with base branch; closes after 7 days with no activity',
    },
    {
      name: CLOSING_LABEL,
      color: 'e99695',
      description: 'Closes 72 hours after this label is added unless there is new activity',
    },
    {
      name: KEEP_OPEN_LABEL,
      color: '0e8a16',
      description: 'Exempts this PR from automated rate-limit, conflict, and triage closures',
    },
  ];
  for (const label of managed) {
    try {
      await github.rest.issues.createLabel({ ...context.repo, ...label });
    } catch (error) {
      if (error?.status !== 422) {
        core.warning(`Failed to ensure label "${label.name}": ${error?.message || error}`);
      }
    }
  }
}

async function removeLabel(github, context, number, name) {
  try {
    await github.rest.issues.removeLabel({ ...context.repo, issue_number: number, name });
  } catch (error) {
    if (error?.status !== 404) throw error;
  }
}

async function sweep({
  github,
  context,
  core,
  dryRun = true,
  trustLists,
  now = Date.now(),
  conflictIdleDays = DEFAULT_CONFLICT_IDLE_DAYS,
  noticeHours = DEFAULT_NOTICE_HOURS,
  sleep = pause,
  mergeableWaitMs = MERGEABLE_WAIT_MS,
  writePauseMs = WRITE_PAUSE_MS,
}) {
  const lists = trustLists || loadTrustLists();
  const repo = { owner: context.repo.owner, repo: context.repo.repo };
  const conflictIdleMs = conflictIdleDays * 24 * HOUR_MS;
  const noticeMs = noticeHours * HOUR_MS;

  const listOpenPrs = async () => {
    const prs = [];
    for (let cursor = null; ;) {
      const page = (await readGraphQL(github, SWEEP_QUERY, { ...repo, cursor }, sleep)).repository
        .pullRequests;
      prs.push(...page.nodes);
      if (!page.pageInfo.hasNextPage) return prs;
      cursor = page.pageInfo.endCursor;
    }
  };

  // GitHub computes mergeability lazily; query once to trigger computation, wait if UNKNOWN.
  let prs = await listOpenPrs();
  if (prs.some((pr) => pr.mergeable === 'UNKNOWN') && mergeableWaitMs > 0) {
    await sleep(mergeableWaitMs);
    prs = await listOpenPrs();
  }

  // Rotate starting offset daily so per-run caps never starve the same PRs.
  const start = (Math.floor(now / (24 * HOUR_MS)) * MAX_RECHECKS_PER_RUN) % (prs.length || 1);
  prs = [...prs.slice(start), ...prs.slice(0, start)];

  if (!dryRun) {
    await ensureManagedLabels(github, context, core);
  }

  const count = {};
  let rechecks = 0;

  for (const pr of prs) {
    const { number } = pr;
    let action = decide(pr, lists, now, { conflictIdleMs, noticeMs });
    if (action === 'skip') continue;

    if (action === 'unknown-notice') {
      core.warning(`#${number}: cannot determine when ${CLOSING_LABEL} was applied; leaving open.`);
      continue;
    }

    if (action === 'request-rebase' && (count[action] ?? 0) >= MAX_REQUESTS_PER_RUN) continue;

    if (action.startsWith('close')) {
      if ((count['close-conflict'] ?? 0) + (count['close-notice'] ?? 0) >= MAX_CLOSES_PER_RUN) {
        continue;
      }
      if (rechecks >= MAX_RECHECKS_PER_RUN) continue;
      rechecks += 1;

      const fresh = (await readGraphQL(github, RECHECK_QUERY, { ...repo, number }, sleep))
        .repository.pullRequest;
      if (!fresh || fresh.state !== 'OPEN') continue;
      action = decide({ ...pr, ...fresh }, lists, now, { conflictIdleMs, noticeMs });
      if (!action.startsWith('close')) continue;
    }

    count[action] = (count[action] ?? 0) + 1;
    core.info(`#${number} ${action}${dryRun ? ' (dry run)' : ''}`);
    if (dryRun) continue;

    if (action === 'request-rebase') {
      await github.rest.issues.createComment({
        ...repo,
        issue_number: number,
        body: buildRebaseRequestComment(context, pr.baseRefName, conflictIdleDays),
      });
      await github.rest.issues.addLabels({
        ...repo,
        issue_number: number,
        labels: [REBASE_LABEL],
      });
    } else if (action === 'clear-rebase') {
      await removeLabel(github, context, number, REBASE_LABEL);
    } else if (action === 'clear-notice') {
      await removeLabel(github, context, number, CLOSING_LABEL);
    } else {
      const conflict = action === 'close-conflict';
      // Close first so we never claim closure if the state update fails.
      await github.rest.pulls.update({
        ...repo,
        pull_number: number,
        state: 'closed',
      });
      await github.rest.issues.createComment({
        ...repo,
        issue_number: number,
        body: conflict
          ? buildCloseConflictComment(context, pr.baseRefName, conflictIdleDays)
          : buildCloseNoticeComment(context, noticeHours),
      });
      // Remove trigger label so a maintainer reopen won't be re-closed on the next run.
      await removeLabel(github, context, number, conflict ? REBASE_LABEL : CLOSING_LABEL);
    }

    if (writePauseMs > 0) {
      await sleep(writePauseMs);
    }
  }

  const summary = Object.entries(count).map(([k, n]) => `${n} ${k}`);
  core.info(
    `${dryRun ? 'Dry run. ' : ''}${prs.length} open PRs inspected: ${summary.join(', ') || 'nothing to do'}.`,
  );
  return count;
}

module.exports = {
  CLOSING_LABEL,
  KEEP_OPEN_LABEL,
  REBASE_LABEL,
  TRUSTED_LABEL,
  UNVOUCHED_LABEL,
  decide,
  sweep,
};
