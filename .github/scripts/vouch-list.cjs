'use strict';

const fs = require('node:fs');
const path = require('node:path');

const LOGIN_PATTERN = '[A-Za-z0-9](?:[A-Za-z0-9]|-(?=[A-Za-z0-9])){0,38}';
const EXEMPTION_LINE_RE = new RegExp(`^github:(${LOGIN_PATTERN})$`);
const VOUCH_LINE_RE = new RegExp(`^github:(${LOGIN_PATTERN})$`);
const DENOUNCE_LINE_RE = new RegExp(`^-github:(${LOGIN_PATTERN})\\s+(.+)$`);

const VOUCHED_FILENAME = 'VOUCHED.td';
const EXEMPTIONS_FILENAME = 'TRIAGE_EXEMPTIONS.td';

/**
 * Parses `.github/TRIAGE_EXEMPTIONS.td`.
 * Fails closed on malformed or duplicate entries.
 * Returns a Set of lowercase GitHub logins.
 */
function parseExemptions(text, sourceName = EXEMPTIONS_FILENAME) {
  if (typeof text !== 'string') {
    throw new Error(`${sourceName}: expected string content`);
  }

  const logins = new Set();
  const lines = text.split(/\r?\n/);

  for (let i = 0; i < lines.length; i += 1) {
    const line = lines[i].trim();
    if (line === '' || line.startsWith('#')) {
      continue;
    }

    const match = EXEMPTION_LINE_RE.exec(line);
    if (!match) {
      throw new Error(`${sourceName}:${i + 1}: malformed entry "${line}"`);
    }

    const login = match[1].toLowerCase();
    if (logins.has(login)) {
      throw new Error(`${sourceName}:${i + 1}: duplicate entry "${line}"`);
    }
    logins.add(login);
  }

  return logins;
}

/**
 * Parses `.github/VOUCHED.td`.
 * Fails closed on malformed lines, duplicates, missing denounce reasons, or
 * any login listed as both vouched and denounced.
 * Returns `{ vouched: Set<string>, denounced: Map<string, string> }`.
 */
function parseVouchList(text, sourceName = VOUCHED_FILENAME) {
  if (typeof text !== 'string') {
    throw new Error(`${sourceName}: expected string content`);
  }

  const vouched = new Set();
  const denounced = new Map();
  const lines = text.split(/\r?\n/);

  for (let i = 0; i < lines.length; i += 1) {
    const line = lines[i].trim();
    if (line === '' || line.startsWith('#')) {
      continue;
    }

    const vouchMatch = VOUCH_LINE_RE.exec(line);
    if (vouchMatch) {
      const login = vouchMatch[1].toLowerCase();
      if (vouched.has(login)) {
        throw new Error(`${sourceName}:${i + 1}: duplicate vouched entry "${line}"`);
      }
      if (denounced.has(login)) {
        throw new Error(`${sourceName}:${i + 1}: "${login}" is both vouched and denounced`);
      }
      vouched.add(login);
      continue;
    }

    const denounceMatch = DENOUNCE_LINE_RE.exec(line);
    if (denounceMatch) {
      const login = denounceMatch[1].toLowerCase();
      const reason = denounceMatch[2].trim();
      if (denounced.has(login)) {
        throw new Error(`${sourceName}:${i + 1}: duplicate denounced entry "${line}"`);
      }
      if (vouched.has(login)) {
        throw new Error(`${sourceName}:${i + 1}: "${login}" is both vouched and denounced`);
      }
      denounced.set(login, reason);
      continue;
    }

    throw new Error(`${sourceName}:${i + 1}: malformed entry "${line}"`);
  }

  return { vouched, denounced };
}

/**
 * Loads both trust lists from the given `.github` directory.
 * Fails closed if either file is missing or malformed.
 */
function loadTrustLists(githubDir = path.resolve(__dirname, '..')) {
  const vouchedPath = path.join(githubDir, VOUCHED_FILENAME);
  const exemptionsPath = path.join(githubDir, EXEMPTIONS_FILENAME);

  const vouchedText = fs.readFileSync(vouchedPath, 'utf8');
  const exemptionsText = fs.readFileSync(exemptionsPath, 'utf8');

  const { vouched, denounced } = parseVouchList(vouchedText, `.github/${VOUCHED_FILENAME}`);
  const exemptions = parseExemptions(exemptionsText, `.github/${EXEMPTIONS_FILENAME}`);

  return { vouched, denounced, exemptions };
}

module.exports = {
  EXEMPTIONS_FILENAME,
  VOUCHED_FILENAME,
  loadTrustLists,
  parseExemptions,
  parseVouchList,
};
