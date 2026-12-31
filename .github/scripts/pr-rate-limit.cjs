'use strict';

const { loadTrustLists } = require('./vouch-list.cjs');

const EXEMPT_ASSOCIATIONS = new Set(['OWNER', 'MEMBER', 'COLLABORATOR']);
const EXEMPT_BOTS = new Set([
  'dependabot[bot]',
  'dependabot-preview[bot]',
  'renovate[bot]',
  'github-actions[bot]',
]);
const KEEP_OPEN_LABEL = 'triage:keep-open';
const DENOUNCED_LABEL = 'vouch:denounced';

const DEFAULT_CONFIG = {
  maxPrsPerWindow: 3,
  windowHours: 24,
  maxOpenPrs: 3,
  rateLimitLabel: 'rate-limited',
  burstSweepWindowMinutes: 15,
  maxPages: 20,
};

function parsePositiveInt(value, fallback) {
  const parsed = Number.parseInt(String(value ?? ''), 10);
  return Number.isFinite(parsed) && parsed > 0 ? parsed : fallback;
}

function loadConfig(env = process.env) {
  return {
    maxPrsPerWindow: parsePositiveInt(env.MAX_PRS_PER_WINDOW, DEFAULT_CONFIG.maxPrsPerWindow),
    windowHours: parsePositiveInt(env.WINDOW_HOURS, DEFAULT_CONFIG.windowHours),
    maxOpenPrs: parsePositiveInt(env.MAX_OPEN_PRS, DEFAULT_CONFIG.maxOpenPrs),
    rateLimitLabel: (env.RATE_LIMIT_LABEL || DEFAULT_CONFIG.rateLimitLabel).trim(),
    burstSweepWindowMinutes: parsePositiveInt(
      env.BURST_SWEEP_WINDOW_MINUTES,
      DEFAULT_CONFIG.burstSweepWindowMinutes,
    ),
    maxPages: parsePositiveInt(env.MAX_PAGES, DEFAULT_CONFIG.maxPages),
  };
}

function normalizePr(item) {
  return {
    number: item.number,
    created_at: item.created_at,
    updated_at: item.updated_at || item.created_at,
    state: item.state,
    labels: (item.labels || []).map((l) => (typeof l === 'string' ? l : l.name)).filter(Boolean),
  };
}

function sortPrsAscending(prs) {
  return [...prs].sort((a, b) => {
    const diff = Date.parse(a.created_at) - Date.parse(b.created_at);
    return diff !== 0 ? diff : a.number - b.number;
  });
}

function hasLabel(pr, labelName) {
  const target = labelName.toLowerCase();
  return (pr.labels || []).some((name) => name.toLowerCase() === target);
}

/**
 * Returns PRs submitted in the rolling window ending at `targetPr.created_at`
 * (inclusive of `targetPr` and earlier PRs; tie-broken by PR number).
 */
function getPrsInWindowForSubmission(prsAscending, targetPr, windowMs) {
  const targetMs = Date.parse(targetPr.created_at);
  const startMs = targetMs - windowMs;
  return prsAscending.filter((p) => {
    const ms = Date.parse(p.created_at);
    if (ms < startMs) {
      return false;
    }
    if (ms < targetMs) {
      return true;
    }
    return ms === targetMs && p.number <= targetPr.number;
  });
}

async function fetchRecentPrs(github, { owner, repo, author, windowStartMs, maxPages, currentPr }) {
  const byNumber = new Map();
  let pages = 0;

  for await (const response of github.paginate.iterator(github.rest.issues.listForRepo, {
    owner,
    repo,
    creator: author,
    state: 'all',
    sort: 'created',
    direction: 'desc',
    per_page: 100,
  })) {
    pages += 1;
    let reachedOlderThanWindow = false;

    for (const item of response.data) {
      if (Date.parse(item.created_at) < windowStartMs) {
        reachedOlderThanWindow = true;
        break;
      }
      if (item.pull_request) {
        byNumber.set(item.number, normalizePr(item));
      }
    }

    if (reachedOlderThanWindow || pages >= maxPages) {
      break;
    }
  }

  if (currentPr && Date.parse(currentPr.created_at) >= windowStartMs && !byNumber.has(currentPr.number)) {
    byNumber.set(currentPr.number, normalizePr(currentPr));
  }

  return sortPrsAscending(byNumber.values());
}

async function fetchOpenPrs(github, { owner, repo, author, maxPages, currentPr }) {
  const byNumber = new Map();
  let pages = 0;

  for await (const response of github.paginate.iterator(github.rest.issues.listForRepo, {
    owner,
    repo,
    creator: author,
    state: 'open',
    sort: 'created',
    direction: 'desc',
    per_page: 100,
  })) {
    pages += 1;

    for (const item of response.data) {
      if (item.pull_request) {
        byNumber.set(item.number, normalizePr(item));
      }
    }

    if (pages >= maxPages) {
      break;
    }
  }

  if (currentPr && currentPr.state === 'open' && !byNumber.has(currentPr.number)) {
    byNumber.set(currentPr.number, normalizePr(currentPr));
  }

  return sortPrsAscending(byNumber.values());
}

/**
 * When an author has more than `maxOpenPrs` open PRs during an `opened` event,
 * an older closed PR that was reopened *after* `referenceCreatedMs` must rank
 * after the newly opened PR so reopening an old PR cannot evict a valid new PR.
 * Only inspects older PRs whose `updated_at >= referenceCreatedMs` (typically 0-1).
 */
async function resolveOpenPrOrder(
  github,
  { owner, repo, openPrs, referenceCreatedMs, maxOpenPrs, maxPages, core },
) {
  if (openPrs.length <= maxOpenPrs || !github.rest.issues.listEvents) {
    return openPrs;
  }

  const enteredOpenAtByNumber = new Map();
  for (const pr of openPrs) {
    const createdMs = Date.parse(pr.created_at);
    const updatedMs = Date.parse(pr.updated_at || pr.created_at);
    let enteredOpenMs = createdMs;

    if (createdMs < referenceCreatedMs && updatedMs >= referenceCreatedMs) {
      try {
        let pages = 0;
        for await (const response of github.paginate.iterator(github.rest.issues.listEvents, {
          owner,
          repo,
          issue_number: pr.number,
          per_page: 100,
        })) {
          pages += 1;
          for (const ev of response.data) {
            if (ev.event === 'reopened' && ev.created_at) {
              const reopenedMs = Date.parse(ev.created_at);
              if (reopenedMs > enteredOpenMs) {
                enteredOpenMs = reopenedMs;
              }
            }
          }
          if (pages >= maxPages) {
            break;
          }
        }
      } catch (error) {
        core.warning(`Failed to inspect reopen events for PR #${pr.number}: ${error?.message || error}`);
      }
    }

    enteredOpenAtByNumber.set(pr.number, enteredOpenMs);
  }

  return [...openPrs].sort((a, b) => {
    const diff = enteredOpenAtByNumber.get(a.number) - enteredOpenAtByNumber.get(b.number);
    return diff !== 0 ? diff : a.number - b.number;
  });
}

function buildComment({
  owner,
  repo,
  defaultBranch,
  author,
  exceedsWindow,
  exceedsOpen,
  recentCount,
  openCount,
  recentPrs,
  config,
}) {
  const encodedAuthor = encodeURIComponent(author);
  const openPrsUrl = `https://github.com/${owner}/${repo}/pulls?q=is%3Apr+is%3Aopen+author%3A${encodedAuthor}`;
  const allPrsUrl = `https://github.com/${owner}/${repo}/pulls?q=is%3Apr+author%3A${encodedAuthor}`;
  const contributingUrl = `https://github.com/${owner}/${repo}/blob/${defaultBranch}/CONTRIBUTING.md`;
  // Wrap PR numbers in backticks to avoid generating cross-reference timeline spam on other PRs.
  const recentSample = recentPrs
    .slice(0, config.maxPrsPerWindow)
    .map((p) => `\`#${p.number}\``)
    .join(', ');

  const enReasons = [];
  const zhReasons = [];

  if (exceedsWindow) {
    const sampleEn = recentSample ? ` (earliest in window: ${recentSample})` : '';
    const sampleZh = recentSample ? `（窗口内最早提交：${recentSample}）` : '';
    enReasons.push(
      `- **${config.windowHours}-hour submission limit**: You have submitted **${recentCount}** PRs in the past ${config.windowHours} hours (limit: **${config.maxPrsPerWindow}**; [view your PRs](${allPrsUrl}))${sampleEn}.`,
    );
    zhReasons.push(
      `- **${config.windowHours} 小时提交上限**：你在过去 ${config.windowHours} 小时内已提交 **${recentCount}** 个 PR（上限为 **${config.maxPrsPerWindow}** 个，[查看你的 PR](${allPrsUrl})）${sampleZh}。`,
    );
  }

  if (exceedsOpen) {
    enReasons.push(
      `- **Open PR limit**: You currently have **${openCount}** open PRs (limit: **${config.maxOpenPrs}**; [view your open PRs](${openPrsUrl})).`,
    );
    zhReasons.push(
      `- **Open PR 总数上限**：你当前处于 Open 状态的 PR 共 **${openCount}** 个（上限为 **${config.maxOpenPrs}** 个，[查看你的 Open PR](${openPrsUrl})）。`,
    );
  }

  return [
    `Thanks for your interest in contributing to WeKnora, @${author}!`,
    '',
    'This pull request has been automatically closed because your account exceeded our contributor PR limits:',
    '',
    ...enReasons,
    '',
    `Please review our [Contributing Guide](${contributingUrl}) before opening new pull requests:`,
    `- Wait until your rolling ${config.windowHours}-hour window has capacity and/or merge or close existing open PRs first.`,
    '- Do not use AI agents to batch-submit PRs. Every PR must be manually confirmed, locally self-reviewed, and re-tested.',
    '- Focus on real-world issues rather than contrived or practically unreachable edge cases.',
    '- If you believe this was closed in error, please leave a comment and a maintainer can reopen it.',
    '',
    '---',
    '',
    `感谢关注并参与 WeKnora 社区贡献，@${author}！`,
    '',
    '由于当前账号触发了社区贡献者 PR 限流策略，本 PR 已被自动关闭：',
    '',
    ...zhReasons,
    '',
    `在提交新的 PR 之前，请先阅读 [贡献者指南（CONTRIBUTING.md）](${contributingUrl})：`,
    `- 请等待 ${config.windowHours} 小时滚动窗口释放额度，或先推进、合并、关闭已有的 Open PR。`,
    '- 禁止使用 AI Agent 批量提交 PR；每个 PR 提交前均须人工确认，并在本地完成一轮自查 Review 与复测。',
    '- 请聚焦真实场景与实际问题，禁止瞄准极端边缘、现实中几乎不可能触发的 Case 提交。',
    '- 如确系误判，请在评论区说明，维护者核实后可手动重新打开。',
  ].join('\n');
}

function buildDenouncedComment({ owner, repo, defaultBranch, author }) {
  const bansUrl = `https://github.com/${owner}/${repo}/blob/${defaultBranch}/CONTRIBUTING.md#bans`;
  return [
    `Closing: @${author} is currently blocked from contributing to this repository, so this pull request will not be reviewed. See [bans](${bansUrl}).`,
    '',
    '---',
    '',
    `自动关闭：@${author} 当前已被限制向本仓库提交贡献，本 PR 将不会被审阅。详见 [CONTRIBUTING.md](${bansUrl})。`,
  ].join('\n');
}

async function ensureLabel(github, { owner, repo, name, color, description, core }) {
  try {
    await github.rest.issues.createLabel({
      owner,
      repo,
      name,
      color,
      description,
    });
  } catch (error) {
    // 422 means the label already exists; ignore it.
    if (error && error.status === 422) {
      return;
    }
    core.warning(`Failed to ensure label "${name}": ${error?.message || error}`);
  }
}

async function ensureRateLimitLabel(github, { owner, repo, labelName, core }) {
  return ensureLabel(github, {
    owner,
    repo,
    name: labelName,
    color: 'fbca04',
    description: 'Automatically closed due to contributor PR rate limits',
    core,
  });
}

async function closeRateLimitedPr(github, { owner, repo, prNumber, commentBody, labelName, core }) {
  // Close first so we never post an "automatically closed" comment if closing fails.
  await github.rest.pulls.update({
    owner,
    repo,
    pull_number: prNumber,
    state: 'closed',
  });

  try {
    await github.rest.issues.addLabels({
      owner,
      repo,
      issue_number: prNumber,
      labels: [labelName],
    });
  } catch (error) {
    core.warning(`Failed to add label "${labelName}" to PR #${prNumber}: ${error?.message || error}`);
  }

  await github.rest.issues.createComment({
    owner,
    repo,
    issue_number: prNumber,
    body: commentBody,
  });
}

async function enforcePrRateLimit({
  github,
  context,
  core,
  env = process.env,
  now = Date.now(),
  trustLists,
}) {
  const config = loadConfig(env);
  const { owner, repo } = context.repo;
  const eventPr = context.payload?.pull_request;
  const eventAction = context.payload?.action;
  const senderLogin = context.payload?.sender?.login || context.actor || '';

  if (!eventPr || !eventPr.user?.login) {
    core.info('No pull_request payload found; skipping.');
    return { status: 'skipped', reason: 'no_pull_request', closed: [] };
  }

  const author = eventPr.user.login;
  const authorLower = author.toLowerCase();
  const defaultBranch = context.payload?.repository?.default_branch || 'main';

  if (EXEMPT_ASSOCIATIONS.has(eventPr.author_association)) {
    core.info(`Author @${author} (${eventPr.author_association}) is exempt from PR rate limits.`);
    return { status: 'exempt', reason: eventPr.author_association, closed: [] };
  }

  if (EXEMPT_BOTS.has(authorLower)) {
    core.info(`Trusted bot @${author} is exempt from PR rate limits.`);
    return { status: 'exempt', reason: 'trusted_bot', closed: [] };
  }

  // Load VOUCHED.td and TRIAGE_EXEMPTIONS.td fail-closed from the trusted base checkout.
  const lists = trustLists || loadTrustLists();

  if (lists.exemptions.has(authorLower)) {
    core.info(`Author @${author} is listed in TRIAGE_EXEMPTIONS.td; exempt from PR limits.`);
    return { status: 'exempt', reason: 'triage_exemption', closed: [] };
  }

  // On GitHub, only the PR author or a repository collaborator/maintainer can reopen a PR.
  // If someone other than the author reopened it, treat it as an explicit maintainer override.
  if (eventAction === 'reopened' && senderLogin && senderLogin.toLowerCase() !== authorLower) {
    core.info(`PR #${eventPr.number} was reopened by @${senderLogin} (not author @${author}); honoring override.`);
    return { status: 'exempt', reason: 'maintainer_reopen', closed: [] };
  }

  const { data: freshPr } = await github.rest.pulls.get({
    owner,
    repo,
    pull_number: eventPr.number,
  });

  if (EXEMPT_ASSOCIATIONS.has(freshPr.author_association)) {
    core.info(`Author @${author} (${freshPr.author_association}) is exempt from PR rate limits.`);
    return { status: 'exempt', reason: freshPr.author_association, closed: [] };
  }

  if (freshPr.state !== 'open') {
    core.info(`PR #${freshPr.number} is already ${freshPr.state}; skipping.`);
    return { status: 'skipped', reason: 'already_closed', closed: [] };
  }

  const normalizedCurrentPr = normalizePr(freshPr);

  if (hasLabel(normalizedCurrentPr, KEEP_OPEN_LABEL)) {
    core.info(`PR #${freshPr.number} carries ${KEEP_OPEN_LABEL}; honoring maintainer override.`);
    return { status: 'exempt', reason: 'keep_open', closed: [] };
  }

  if (lists.denounced.has(authorLower)) {
    await ensureLabel(github, {
      owner,
      repo,
      name: DENOUNCED_LABEL,
      color: 'd1242f',
      description: 'Author is explicitly blocked by .github/VOUCHED.td',
      core,
    });
    const commentBody = buildDenouncedComment({ owner, repo, defaultBranch, author });
    await closeRateLimitedPr(github, {
      owner,
      repo,
      prNumber: normalizedCurrentPr.number,
      commentBody,
      labelName: DENOUNCED_LABEL,
      core,
    });
    core.info(`Closed PR #${normalizedCurrentPr.number}: @${author} is denounced in VOUCHED.td.`);
    return { status: 'denounced', closed: [normalizedCurrentPr.number] };
  }

  if (lists.vouched.has(authorLower)) {
    core.info(`Author @${author} is vouched in VOUCHED.td; exempt from PR rate limits.`);
    return { status: 'exempt', reason: 'vouched', closed: [] };
  }
  const currentCreatedMs = Date.parse(normalizedCurrentPr.created_at);
  const windowMs = config.windowHours * 60 * 60 * 1000;
  const burstWindowMs = config.burstSweepWindowMinutes * 60 * 1000;

  // For `opened`, anchor the 24h rolling window at the PR's own `created_at` so runner
  // queueing delays cannot shift a submission out of the window. Fetch slightly further back
  // (window + burstSweepWindow) so burst candidates can also be checked at their own `created_at`.
  // For `reopened`, anchor at `now` so reopening is allowed once the 24h cooldown has elapsed.
  const reopenReferenceMs = Math.max(now, currentCreatedMs);
  const fetchWindowStartMs =
    eventAction === 'opened'
      ? currentCreatedMs - burstWindowMs - windowMs
      : reopenReferenceMs - windowMs;
  const burstCutoffMs = currentCreatedMs - burstWindowMs;

  const [fetchedRecentPrs, rawOpenPrs] = await Promise.all([
    fetchRecentPrs(github, {
      owner,
      repo,
      author,
      windowStartMs: fetchWindowStartMs,
      maxPages: config.maxPages,
      currentPr: freshPr,
    }),
    fetchOpenPrs(github, {
      owner,
      repo,
      author,
      maxPages: config.maxPages,
      currentPr: freshPr,
    }),
  ]);

  const orderedOpenPrs =
    eventAction === 'opened'
      ? await resolveOpenPrOrder(github, {
          owner,
          repo,
          openPrs: rawOpenPrs,
          referenceCreatedMs: currentCreatedMs,
          maxOpenPrs: config.maxOpenPrs,
          maxPages: config.maxPages,
          core,
        })
      : rawOpenPrs;

  const openRankByNumber = new Map(orderedOpenPrs.map((p, idx) => [p.number, idx + 1]));
  const targetsToClose = [];

  // 1. Evaluate the triggering PR itself.
  let currentWindowPrs;
  let currentExceedsWindow;

  if (eventAction === 'reopened') {
    const activeWindowStartMs = reopenReferenceMs - windowMs;
    currentWindowPrs = fetchedRecentPrs.filter((p) => Date.parse(p.created_at) >= activeWindowStartMs);
    const activeRank = currentWindowPrs.findIndex((p) => p.number === normalizedCurrentPr.number) + 1;
    currentExceedsWindow = activeRank > config.maxPrsPerWindow;
  } else {
    currentWindowPrs = getPrsInWindowForSubmission(fetchedRecentPrs, normalizedCurrentPr, windowMs);
    currentExceedsWindow = currentWindowPrs.length > config.maxPrsPerWindow;
  }

  const currentOpenRank = openRankByNumber.get(normalizedCurrentPr.number) || 0;
  const currentExceedsOpen =
    eventAction === 'reopened'
      ? orderedOpenPrs.length > config.maxOpenPrs
      : currentOpenRank > config.maxOpenPrs;

  if (currentExceedsWindow || currentExceedsOpen) {
    targetsToClose.push({
      pr: normalizedCurrentPr,
      exceedsWindow: currentExceedsWindow,
      exceedsOpen: currentExceedsOpen,
      windowPrs: currentWindowPrs,
    });
  }

  // 2. Defense-in-depth burst sweep on `opened`: catches any other newly opened, un-labeled
  //    excess PRs from the same burst if concurrency queueing (>100 pending) ever drops a run.
  if (eventAction === 'opened') {
    for (const candidate of orderedOpenPrs) {
      if (candidate.number === normalizedCurrentPr.number) {
        continue;
      }
      if (hasLabel(candidate, config.rateLimitLabel)) {
        continue;
      }
      if (Date.parse(candidate.created_at) < burstCutoffMs) {
        continue;
      }

      const candWindowPrs = getPrsInWindowForSubmission(fetchedRecentPrs, candidate, windowMs);
      const candExceedsWindow = candWindowPrs.length > config.maxPrsPerWindow;
      const candOpenRank = openRankByNumber.get(candidate.number) || 0;
      const candExceedsOpen = candOpenRank > config.maxOpenPrs;

      if (candExceedsWindow || candExceedsOpen) {
        targetsToClose.push({
          pr: candidate,
          exceedsWindow: candExceedsWindow,
          exceedsOpen: candExceedsOpen,
          windowPrs: candWindowPrs,
        });
      }
    }
  }

  if (targetsToClose.length === 0) {
    core.info(
      `Author @${author} within limits: ${currentWindowPrs.length}/${config.maxPrsPerWindow} PRs in ${config.windowHours}h, ` +
        `${orderedOpenPrs.length}/${config.maxOpenPrs} open PRs.`,
    );
    return {
      status: 'allowed',
      recentCount: currentWindowPrs.length,
      openCount: orderedOpenPrs.length,
      closed: [],
    };
  }

  await ensureRateLimitLabel(github, {
    owner,
    repo,
    labelName: config.rateLimitLabel,
    core,
  });

  const closedNumbers = [];
  for (const target of targetsToClose) {
    const commentBody = buildComment({
      owner,
      repo,
      defaultBranch,
      author,
      exceedsWindow: target.exceedsWindow,
      exceedsOpen: target.exceedsOpen,
      recentCount: target.windowPrs.length,
      openCount: orderedOpenPrs.length,
      recentPrs: target.windowPrs,
      config,
    });

    await closeRateLimitedPr(github, {
      owner,
      repo,
      prNumber: target.pr.number,
      commentBody,
      labelName: config.rateLimitLabel,
      core,
    });

    closedNumbers.push(target.pr.number);
    core.info(
      `Closed PR #${target.pr.number} by @${author} ` +
        `(exceedsWindow=${target.exceedsWindow}, exceedsOpen=${target.exceedsOpen}).`,
    );
  }

  return {
    status: 'rate_limited',
    recentCount: currentWindowPrs.length,
    openCount: orderedOpenPrs.length,
    closed: closedNumbers,
  };
}

module.exports = {
  enforcePrRateLimit,
  loadConfig,
  EXEMPT_ASSOCIATIONS,
  EXEMPT_BOTS,
};
