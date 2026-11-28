// Copyright (C) 2026 Yota Hamada
// SPDX-License-Identifier: GPL-3.0-or-later

/**
 * Catalog hygiene guard for the static message catalog (staticMessages.ts)
 * and the keyed catalog (messages.ts). See PLAN.md §2 decision D6.
 *
 * Leg (a) — missing keys: every literal key passed to I18nText/I18nTemplate
 *   (`text=`), translateStatic(...) or ts(...) must exist in
 *   staticMessages.en; every literal key passed to t(...) must exist in
 *   messages.en. Dynamic arguments (variables, template interpolation,
 *   ternaries) are intentionally not resolved — only literals are checked.
 *   A missing key renders the raw English string in every locale, so tsc
 *   cannot catch it (lookup keys are plain strings).
 *
 *   Two shapes of source are read past rather than flagged, because neither
 *   is a caller of the catalog:
 *   - a key written inside a comment (`ts('...')` appears in the JSDoc of
 *     src/testing/jsxLiterals.ts as an example), and
 *   - a `t(...)` call in a file that binds its own `t` to translateStatic
 *     (features/visual-editor/references/monacoHover.ts), whose literals
 *     belong to staticMessages, not to the keyed catalog.
 *
 *   Keys that production source uses and no catalog holds are listed in
 *   KNOWN_MISSING below with the reason they carry no entry.
 *
 * Leg (b) — orphan keys: every key in staticMessages.en must appear as a
 *   string literal somewhere in production source (ui/src minus i18n/,
 *   minus the generated api/v1/schema.ts, minus __tests__). Test files are
 *   deliberately not counted: they match rendered text, they never consume
 *   the catalog, and several of them assert the ABSENCE of strings (e.g.
 *   "License Required"). Keys that never appear verbatim in source —
 *   template-built keys and legacy copy with no remaining producer — are
 *   listed explicitly in ALLOWLIST below.
 */
import { existsSync, readFileSync, readdirSync } from 'node:fs';
import { join, relative } from 'node:path';
import { describe, expect, it } from 'vitest';
import { messages } from '../messages';
import { staticMessages } from '../staticMessages';

const CWD = process.cwd();
const SRC = existsSync(join(CWD, 'src/i18n/staticMessages.ts'))
  ? join(CWD, 'src')
  : join(CWD, 'ui/src');

function walk(dir: string, out: string[] = []): string[] {
  for (const name of readdirSync(dir, { withFileTypes: true })) {
    const p = join(dir, name.name);
    if (name.isDirectory()) walk(p, out);
    else out.push(p);
  }
  return out;
}

/** Production sources that consume the catalogs. */
function isProdSource(p: string): boolean {
  if (!/\.(ts|tsx)$/.test(p)) return false;
  if (p.includes('/i18n/')) return false;
  if (p.endsWith(join('api', 'v1', 'schema.ts'))) return false;
  if (p.includes('__tests__')) return false;
  return true;
}

function unescape(s: string): string {
  return s.replace(/\\(.)/g, (_m, c: string) =>
    c === 'n' ? '\n' : c === 't' ? '\t' : c
  );
}

/** A match inside a comment is documentation, not a catalog lookup. */
const COMMENT_LINE = /^\s*(?:\/\/|\*|\/\*)/;
function inComment(src: string, index: number): boolean {
  const lineStart = src.lastIndexOf('\n', index) + 1;
  return COMMENT_LINE.test(src.slice(lineStart, index));
}

/** A module that binds `t` to translateStatic translates static keys, so its
 * literal `t('...')` calls do not read the keyed catalog. */
const STATIC_TRANSLATOR_ALIAS =
  /const\s+t\s*=\s*\([^)]*\)\s*=>\s*translateStatic\(/;

/** Extract every single/double-quoted (and interpolation-free template)
 * string literal. Source is scanned line by line: TS string literals never
 * span lines, and line-scoped matching keeps stray apostrophes in JSX text
 * from swallowing neighbouring literals. */
const STRING_LITERAL =
  /'((?:\\.|[^'\\])*)'|"((?:\\.|[^"\\])*)"|`((?:\\.|[^`\\$])*)`/g;
function collectLiterals(src: string, into: Set<string>): void {
  for (const line of src.split('\n')) {
    STRING_LITERAL.lastIndex = 0;
    let m: RegExpExecArray | null;
    while ((m = STRING_LITERAL.exec(line))) {
      const value = unescape(m[1] ?? m[2] ?? m[3] ?? '');
      if (value) into.add(value);
    }
  }
}

type Site = { key: string; site: string };

/** Literal `text=` arguments of <I18nText> / <I18nTemplate> tags. */
function collectTagTextLiterals(src: string, file: string): Site[] {
  const out: Site[] = [];
  for (const tag of ['<I18nText', '<I18nTemplate']) {
    let idx = src.indexOf(tag);
    while (idx !== -1) {
      // Scan the tag span: quote-aware, brace-depth-aware, stop at `>`.
      let i = idx + tag.length;
      let depth = 0;
      let quote = '';
      let end = src.length;
      while (i < src.length) {
        const c = src[i];
        if (quote) {
          if (c === '\\') {
            i += 2;
            continue;
          }
          if (c === quote) quote = '';
        } else if (c === "'" || c === '"' || c === '`') {
          quote = c;
        } else if (c === '{') {
          depth++;
        } else if (c === '}') {
          depth--;
        } else if (depth === 0 && c === '>') {
          end = i;
          break;
        }
        i++;
      }
      const span = src.slice(idx, end);
      const m =
        /text\s*=\s*(?:\{\s*)?(?:"((?:\\.|[^"\\])*)"|'((?:\\.|[^'\\])*)')/.exec(
          span
        );
      if (m && !inComment(src, idx)) {
        const line = src.slice(0, idx).split('\n').length;
        out.push({
          key: unescape(m[1] ?? m[2] ?? ''),
          site: `${file}:${line}`,
        });
      }
      idx = src.indexOf(tag, idx + tag.length);
    }
  }
  return out;
}

const enStatic = staticMessages.en as Record<string, string>;
const enMessages = messages.en as Record<string, string>;

const prodFiles = walk(SRC).filter(isProdSource);

const prodLiterals = new Set<string>();
const missingStatic: Site[] = [];
const missingMessages: Site[] = [];

for (const f of prodFiles) {
  const src = readFileSync(f, 'utf8');
  const file = relative(SRC, f);
  const lineOf = (index: number) => src.slice(0, index).split('\n').length;
  const staticAlias = STATIC_TRANSLATOR_ALIAS.test(src);
  collectLiterals(src, prodLiterals);

  for (const site of collectTagTextLiterals(src, file)) {
    if (!(site.key in enStatic)) missingStatic.push(site);
  }

  let m: RegExpExecArray | null;
  const tsRe = /\bts\(\s*(['"])((?:\\.|(?!\1)[^\\])*)\1/g;
  while ((m = tsRe.exec(src))) {
    if (inComment(src, m.index)) continue;
    const key = unescape(m[2] ?? '');
    if (!(key in enStatic)) {
      missingStatic.push({ key, site: `${file}:${lineOf(m.index)}` });
    }
  }
  const staticRe = /\btranslateStatic\(\s*[^,()]+,\s*(['"])((?:\\.|(?!\1)[^\\])*)\1/g;
  while ((m = staticRe.exec(src))) {
    if (inComment(src, m.index)) continue;
    const key = unescape(m[2] ?? '');
    if (!(key in enStatic)) {
      missingStatic.push({ key, site: `${file}:${lineOf(m.index)}` });
    }
  }
  const tRe = /(?<![\w.$])t\(\s*(['"])((?:\\.|(?!\1)[^\\])*)\1/g;
  while ((m = tRe.exec(src))) {
    if (inComment(src, m.index)) continue;
    const key = unescape(m[2] ?? '');
    if (staticAlias) {
      if (!(key in enStatic)) {
        missingStatic.push({ key, site: `${file}:${lineOf(m.index)}` });
      }
    } else if (!(key in enMessages)) {
      missingMessages.push({ key, site: `${file}:${lineOf(m.index)}` });
    }
  }
}

/**
 * Keys that production source passes to a catalog, but that no locale holds.
 * Each row is a copy gap rather than a lookup bug: the English text of a
 * static key is the key itself, so adding one means writing it in all five
 * locales at once — the key-parity and French-text rules in messages.test.ts
 * and french.test.ts reject an English-only entry. No translation of these
 * strings exists anywhere in this tree (they are absent from every
 * ui/src/i18n/locales file and from every message module), so they wait for a
 * translation pass instead of being invented here. Drop a row the moment its
 * key lands in the catalogs; the last test below fails on a row that is no
 * longer missing.
 *
 * The producers, all of which this tree took verbatim from upstream:
 * - components/WorkspaceDeprecationNotice.tsx (the v3.0 workspace notice),
 * - pages/notifications/index.tsx and
 *   features/dags/components/dag-details/notifications/NotificationSections.tsx
 *   (channel save/delete errors, "Headers", "Client secret", "Refresh token",
 *   "Missing channel"),
 * - pages/artifacts/index.tsx (artifact list copy),
 * - features/dags/components/dag-editor/DAGSpec.tsx ("Valid with warnings"),
 * - features/workflow-workspace/dock/CachedLogs.tsx ("Cached from run {id}";
 *   the w14c module holds the longer key "Cached from run {id}: {step}").
 */
const KNOWN_MISSING = new Set<string>([
  'All artifact files are displayed.',
  'All time',
  'Cached from run {id}',
  'Client secret',
  'Failed to delete channel',
  'Failed to save channel',
  'Headers',
  'Loading more artifacts...',
  'Missing channel',
  'No artifacts found',
  'Refresh token',
  'Valid with warnings',
  'Workspaces become projects in v3.0',
  'v3.0 moves these settings into projects with a migration command. No action is needed now.',
  '· selective list, use the run to view all files',
]);

/**
 * Keys in staticMessages.en that never appear as a plain literal in
 * production source. Two honest categories live side by side:
 *
 * 1. Dynamically built — the key only exists as the *result* of a template
 *    literal (e.g. `` ts(`Delete {count} ${suffix}`) `` in
 *    features/dag-runs/components/common/DAGRunBatchActions.tsx, or
 *    <I18nText text={`${size} lines`} /> in
 *    features/dags/components/dag-execution/LogPageSizeSelect.tsx) or is
 *    dispatched through a variable prop (e.g. priority labels "High"/"Low").
 *
 * 2. Legacy copy with no remaining producer. T9 may only prune keys
 *    matching /[Ll]icense/ (see PLAN.md §4 card T9), so these stay in the
 *    catalog and in this baseline until a dedicated cleanup card prunes
 *    them.
 */
const ALLOWLIST = new Set<string>([
  '! Please',
  '). To deactivate, remove the environment variable and restart Dagu.',
  ', and',
  '. Are you sure?',
  '. Discard changes?',
  '. Password reset is available for all admins.',
  '. Please',
  '1. Scope',
  '100 lines',
  '1000 lines',
  '10000 lines',
  '2. Send notifications',
  '3. Effective rules',
  '500 lines',
  '5000 lines',
  '? This action cannot be undone.',
  '? This cannot be undone.',
  'Activate',
  'Activating...',
  'Activation failed',
  'Add',
  'Add "',
  'Add another route',
  'Allow callers to select an approved profile with',
  'Are you sure you want to',
  'Are you sure you want to delete',
  'Audit logs',
  'Available Tools (',
  'Change',
  'Check now',
  'Checking…',
  'Choose how requests authenticate to this webhook. If you enable HMAC, callers must send',
  'Choose what this server reports',
  'Choose what to report',
  'Commands (',
  'Community Edition',
  'Community installs can manage up to 2 API keys.',
  'Connect for free',
  'Connected to {workspace}.',
  'Control what teammates can view and change.',
  'Copy server ID',
  'Could not cancel the request. Try again.',
  'Could not change what this server reports.',
  'Could not dismiss the notice.',
  'Create API keys beyond the Community limit of two.',
  'Create and test notification channels before using them in routes.',
  'Dagu uses the most specific configured scope: workflow, then workspace, then Global.',
  'Danger zone',
  'Deactivate',
  'Deactivating...',
  'Deactivation failed',
  'Default for every workflow unless a workspace or workflow is configured.',
  'Default for every workflow unless workspace or workflow settings are configured.',
  'Delete {count} Run',
  'Delete {count} Runs',
  'Discard local changes to',
  'Disconnect',
  'Disconnect this server',
  'Disconnected. Running in community mode.',
  'Disconnecting...',
  'Do you want to',
  'Do you want to dequeue',
  'Each channel can have one route per scope. Edit its events above, or add another channel.',
  'Email Delivery',
  'Existing keys remain active. Revoke a key to create another, or move to Team or Pro to remove the limit.',
  'Expired',
  'Expires',
  'Expires in {count} day',
  'Expires in {count} days',
  'Expires in {time}',
  'Expires today',
  'Features',
  'Free',
  'Global rules apply by default. Workspace and workflow settings override them only when configured.',
  'Grace period',
  'Health and run status',
  'Health only',
  'High',
  'Incident routing',
  'Included',
  'Included in Team and Pro',
  'Individual secrets that DAGs reference with',
  'Inherit Global',
  'Interactive shell connection to local server as',
  'Last check-in',
  'Last report',
  'Loaded',
  'Low',
  'Manage plan & features',
  'Managed by',
  'Medium',
  'Modified',
  'More API keys',
  'Multiple executions:',
  'Need a new Slack, email, webhook, or Telegram destination?',
  'No enabled route currently sends notifications.',
  'No runs on',
  // Placeholder key with no production literal: the calendar producer that
  // built it (`features/dashboard/DashboardTimechart`) was removed upstream,
  // and the i18n suites (`I18nProvider.test.tsx`, `messages.test.ts`) keep it
  // as the exemplar of `{var}` interpolation in all three locales. Catalog
  // entry restored, so this row is the only reason it is not an orphan.
  'No runs on {date}',
  'Not included',
  'Not now',
  'Not reporting',
  'Not reporting since {time}',
  'Not yet',
  'Open and resolve incidents when workflows fail.',
  'Open feature',
  'Override Global with workspace-specific rules.',
  'Overrides Global for workflows in this workspace.',
  'Overrides Global for {workspace}.',
  'Page {page} of {total}',
  'Partial Success',
  'Password reset remains available to administrators.',
  'Plan',
  'Plan & features',
  'Producing step is not a dependency',
  'Reports',
  'Reschedule {count} Run',
  'Reschedule {count} Runs',
  'Reset Password for',
  'Resolved during a run (',
  'Retry {count} Run',
  'Retry {count} Runs',
  'Role and workspace access are',
  'Role-based access',
  'Routes are disabled for this scope.',
  'Run history paused until {time}',
  'Run one of the example workflows from the ',
  'Running Tasks (',
  'Searching',
  'Select a workspace to configure this.',
  'Server',
  'Server ID',
  'Set by an environment variable',
  'Set in configuration',
  'Setup guide',
  'Showing',
  'Sibling Properties (',
  'Sign in through your organization’s identity provider.',
  'Sign the exact input shown in the HMAC examples with your secret and send the hex digest in',
  'Single sign-on',
  'Start a workflow from the ',
  'Start free trial',
  'Supports tokens such as',
  'The Free plan supports up to 2 API keys.',
  'This DAG inherits',
  'This DAG uses',
  'This will re-execute',
  'This will remove',
  'This workspace',
  'This workspace currently inherits Global rules.',
  'This workspace currently inherits Global rules. Workspace routes are ignored until Configure Workspace is selected.',
  'Trace who changed or ran workflows.',
  'Trial',
  'Turn off',
  'Turn on',
  'Turning off…',
  'Untracked',
  'Update available: v',
  'Update “',
  'Use operational events',
  'Use the Global rules for this workspace.',
  'Use your webhook HMAC secret as',
  'User management features (create, edit, delete) require a',
  'Uses Global until configured.',
  'View last report',
  'View plans',
  'Waiting for approval',
  'What to report',
  'When any selected event happens',
  'Wiki pages under',
  'Workspace access is',
  'You have unsaved changes in',
  'Your Dagu',
  'at sign-in.',
  'channel',
  'computed from the exact signature input shown below. Requests with',
  'contact your administrator',
  'env var.',
  'event',
  'expires in {count} day',
  'expires in {count} days',
  'expires today',
  'from sync tracking? Files remain in the remote repository.',
  'from sync tracking? This does not delete the file from the remote repository.',
  'from the remote repository and sync state. This action cannot be undone.',
  'from the remote repository, local disk, and sync state. This action cannot be undone.',
  'from {scope}',
  'has expired. Features will be disabled on',
  'in the DAG YAML. It can also be inherited from',
  'is available as',
  'items? This cannot be undone.',
  'managed by',
  'missing item',
  'more',
  'more step',
  'of',
  'or',
  'or containing a',
  'page to activate one.',
  'renew',
  'renew now',
  'renew to avoid disruption',
  'routing unless you set a DAG override.',
  'selected DAG run',
  'send to',
  'send to {channel}',
  'sign',
  'soon',
  'sync item',
  'tasks settled',
  'this webhook?',
  'to a new path.',
  'to avoid disruption',
  'to expose selected request headers as',
  'to see activity here.',
  'to update',
  'trial',
  'updated by',
  'upgrade',
  'upgrade now',
  'upgrade to avoid disruption',
  'wikilink appear here.',
  '{level}, last report {time}',
  '{plan} plan',
  '· Run',
  '” will be removed for everyone with access to this workspace scope. Workflows are not affected.',
]);

const formatSites = (sites: Site[]) =>
  sites.map((s) => `  ${s.key}  <- ${s.site}`).join('\n');

const unlisted = (sites: Site[]) =>
  sites.filter((s) => !KNOWN_MISSING.has(s.key));

describe('static message catalog usage', () => {
  it('every literal key used via I18nText/I18nTemplate/translateStatic/ts exists in staticMessages.en', () => {
    const missing = unlisted(missingStatic);
    expect(
      missing,
      `keys used in ui/src but missing from staticMessages.en:\n${formatSites(
        missing
      )}`
    ).toEqual([]);
  });

  it('every literal key used via t() exists in messages.en', () => {
    const missing = unlisted(missingMessages);
    expect(
      missing,
      `keys used in ui/src but missing from messages.en:\n${formatSites(
        missing
      )}`
    ).toEqual([]);
  });

  it('every key in staticMessages.en is referenced by production source (or allowlisted)', () => {
    const unexpected = Object.keys(enStatic)
      .filter((k) => !prodLiterals.has(k) && !ALLOWLIST.has(k))
      .sort();
    expect(
      unexpected,
      `orphaned static keys (not a literal in ui/src, not in ALLOWLIST):\n  ${unexpected.join(
        '\n  '
      )}`
    ).toEqual([]);
  });

  it('allowlist stays in sync with the catalog', () => {
    const stale = [...ALLOWLIST]
      .filter((k) => k in enStatic ? prodLiterals.has(k) : true)
      .sort();
    expect(
      stale,
      `stale ALLOWLIST entries (now referenced, or no longer catalog keys):\n  ${stale.join(
        '\n  '
      )}`
    ).toEqual([]);
  });

  it('known missing keys stay in sync with the producers', () => {
    const used = new Set(
      [...missingStatic, ...missingMessages].map((s) => s.key)
    );
    const stale = [...KNOWN_MISSING].filter((k) => !used.has(k)).sort();
    expect(
      stale,
      `stale KNOWN_MISSING rows (no longer missing, so now in a catalog or no longer used):\n  ${stale.join(
        '\n  '
      )}`
    ).toEqual([]);
  });
});
