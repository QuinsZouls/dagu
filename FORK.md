# Fork notes — all features, no Pro license

This repository is a fork of `dagucloud/dagu` that removes the proprietary
"Pro license" enforcement entirely. RBAC/user management, audit logging, SSO
(OIDC and trusted-proxy sign-in), incident management (providers, policies,
notification monitor) and API keys without an artificial cap are always
available. There is no license key, no activation step, no phone-home to the
vendor console, no `dagu license` CLI subcommand, and no `/api/v1/license/*`
endpoints.

This document records what was removed, why it was removed *that* way, which
limitations remain, and what to expect when rebasing onto upstream.

## What was removed, and why real deletion

The removal is a **real deletion, not a stub**. The gates, the checker/manager
types, the `internal/license` package, the CLI command, the API endpoints, the
config surface, the UI paywalls and the e2e/CI/chart plumbing are gone — no
always-true `Checker`, no pass-through wrapper, no "licensed" naming that
always returns `true`. A stub would keep thousands of lines of live-looking
dead code around and would keep the *concept* of a limited build alive, which
is exactly the confusion this fork exists to end. After the removal there is
one edition of Dagu; `config.Version` is the only build identity.

**Re-introduced surface that was also removed.** Upstream has repeatedly grown
new paid/telemetry surface since the original cut, and each sync re-removes it:

- the **Dagu Cloud connector** (`internal/cloudaccess`, `internal/cloudreport`,
  `internal/cloudrelay`, the `cloud:` config block with its
  `remote_access`/`report` keys, `DAGU_LICENSE_CLOUD_URL`, the
  `WithCloudAccess`/`WithCloudReport` server options and the "Dagu Console"
  navigation, monitoring offer and plan/feature pages in the UI);
- the **public-webhook relay** (`internal/publicwebhook`, `internal/webhooksig`,
  the `/dags/{fileName}/webhook/public{,/regenerate,/sender,/missed}` endpoints,
  the `public-webhooks` persistence collection and the `WebhookPublicURLCard`
  UI): inbound webhooks are served by this server only, through the ordinary
  per-DAG webhook token — there is no vendor-hosted public URL;
- the connector's **call path**: the relay used to hand the MCP server a
  `remoteCalls` hook so that `dagu_execute` calls arriving from Dagu Cloud
  could approve, reject or push back a step waiting for a person, gated by
  `cloud.remote_access` and refusing in copy that pointed at the deleted
  "Plan & features" page. With the relay gone the hook was always `nil`, so
  the hook, its 403 and its `attemptId` rule were dead; local decisions keep
  their own stale-attempt check (`attemptId`, when supplied, must name the
  attempt the caller read).

**Honest exception (decision D1).** The `WebhookPublic` *data model* in
`internal/auth/webhook.go` and its encrypt-at-rest plumbing in
`internal/persis/store/webhook.go` remain, inert: `Public` is `json:"-"` and
with every writer deleted it is always `nil`. Deleting it would mean editing
the webhook store and its round-trip tests for zero behavioural gain, so it is
kept upstream-verbatim and pinned by the guard's exception list instead.

**Honest limitation (read this before rebasing).** Deleting the old symbols
makes *references to those symbols* fail to compile — and nothing more. A
future upstream rebase that introduces a **new** gate with its **own new
symbols** (a fresh package, a fresh `if !entitled() { return 403 }`) compiles
cleanly and would silently re-gate features. Discipline cannot catch that.
The structural protection is the guard test in `internal/guard/license_test.go`,
which scans the tree for reintroduction tokens (license package paths, gate
symbols, `DAGU_LICENSE*`, console/activation URLs, the cloud-connector and
public-webhook package paths and config keys), asserts that `config.Config`
and `config.Definition` have no `License` or `Cloud` field (and no field of the
removed `LicenseConfig`/`CloudConfig`/`RemoteAccessLevel`/`ReportLevel` types),
and asserts that the embedded OpenAPI spec contains no `/license/` or
`/webhook/public` paths, no License- or WebhookPublic-named operationIds and no
such schemas. Two honest caveats about that guard:

1. The token list is a **curated heuristic**, not a proof of absence: a gate
   reintroduced under entirely new vocabulary (`entitlements`,
   `subscription`, …) is not caught until the list is extended. A green run
   means "none of the known gates are back", not "none can exist".
2. The guard carries a small, documented **exception list** of exact
   file×token pairs with stated reasons — this file (the removal record has
   to name what it documents) and the fork's own de-licensing evidence: the
   decision-D1 legacy-config fixture in `internal/cmn/config/loader_test.go`
   (it has to name the legacy env vars to prove they are ignored), the banner
   test in `internal/cmd/server_internal_test.go` and the schema guard in
   `internal/cmn/schema/config_schema_test.go` (both name "Dagu Console" in
   comments that assert it is absent). Deletion-proof evidence, not a live
   feature. Every exception is also asserted to still match a real occurrence,
   so a stale exception fails the test — exemptions cannot rot in silence.

Keep the guard green and extend its token list when a new upstream gate
appears.

## Config and environment compatibility (no deprecation shim)

The main config file is decoded by the non-strict viper/mapstructure path
(`internal/cmn/config/loader.go`, the plain `Unmarshal` around line 250).
Unknown keys were **always** ignored there: a YAML file containing a stale
`license:` block loads without error and without warning, before and after
this change. Because nothing ever broke, no deprecation shim, no pre-stripping
and no startup warning were added — a shim would only make the deleted section
look meaningful again. (Note the asymmetry: the editor-facing JSON schema
flags a stale `license:` block, while the runtime loader ignores it. Neither
is a crash.)

The environment variables `DAGU_LICENSE`, `DAGU_LICENSE_KEY`,
`DAGU_LICENSE_FILE`, `DAGU_LICENSE_COMMUNITY_FEATURES` and
`DAGU_LICENSE_CLOUD_URL` are now **inert**: they are not read, not mapped and
not warned about. Setting them changes nothing.

## On-disk license state is deliberately untouched

`$DAGU_HOME/data/license/` (activation files and the persistence collection)
is **not** migrated, **not** deleted and **not** warned about. Deleting a
user's files as a side effect of an upgrade would be worse than an orphan
directory, and leaving it in place means a downgrade to a licensed build still
finds its activation state. This is a deliberate non-action.

## What was deliberately NOT changed

License *policy* is untouched: `LICENSE`, `ui/LICENSE.md`, `LICENSING.md`,
every `SPDX-License-Identifier` header, `.goreleaser.yaml`, the
`artifacthub.io/license: GPL-3.0-or-later` chart annotation, the
`charts/dagu/LICENSE*` files and the OpenAPI `info.license` block all remain
exactly as upstream wrote them. The fork stays GPL-3.0-or-later; see
[LICENSING.md](./LICENSING.md).

On-disk state of the removed **Dagu Cloud connector** is likewise left alone:
`$DAGU_HOME/data/cloud/` (the connector's identity/registration files) is
deliberately **not** deleted, **not** migrated and **not** warned about — the
same non-action as `$DAGU_HOME/data/license/` above. An orphan directory is
better than an upgrade that eats user files, and nothing reads that directory
any more.

## Regenerating the API artifacts

The OpenAPI contract and its generated artifacts must be regenerated with the
real tools after any spec change — never hand-edited:

```sh
# from the repository root (installs the pinned codegen tools if missing)
make api

# from ui/ — regenerates the TypeScript client types
pnpm exec openapi-typescript --enum ../api/v1/api.yaml -o src/api/v1/schema.ts

# from the repository root — regenerates llms.txt from skills/dagu/**
make llms
```

`api/v1/api.gen.go`, `ui/src/api/v1/schema.ts` and `llms.txt` are generated; run
the matching command a second time and confirm `git diff --exit-code` stays clean
to prove the committed artifacts are true generator output. `llms.txt` matters
for this fork specifically: it is assembled from the skill reference docs, so a
line that upstream adds there (e.g. the `dagu license` command bullet) is fixed
in `skills/dagu/references/cli.md`, never in `llms.txt`.

## Expected rebase conflict sites

Measured against three real syncs of `dagucloud/dagu` into this branch, so this
list reflects what actually conflicts rather than what looks risky:

- A sync of 7 commits / 102 files produced **one** conflict, in `README.md`.
- A later sync of 17 commits / 333 files produced **no conflicts at all**.
- The fourth sync (2026-10-24): 100 upstream commits / **813 files**
  (+69 851 / −8 093) produced **23 conflicted paths / 43 conflict regions**.
  That was measured read-only with `git merge-tree <base> HEAD upstream/main`;
  `git merge` can report a slightly different number because it detects renames
  that `merge-tree` does not, so **reconcile by path set, not by count**.

The claim that these never conflict is **false as of the fourth sync** — all of
them did: `api/v1/api.yaml`, `api/v1/api.gen.go`,
`internal/service/frontend/server.go`, `internal/cmn/config/*`
(`config.go`, `loader.go`, `definition.go`, `loader_test.go`) and
`internal/cmn/schema/*`. What was true of the two small syncs was only that the
*removal* did not overlap upstream's hunks; once upstream edits the license/cloud
surface itself, every one of those files is a conflict site. The recurring shape
is: generated artifacts (`api.gen.go`, `ui/src/api/v1/schema.ts`,
`config.schema.json` — resolve by taking theirs and **regenerating**), the i18n
catalogues (`ui/src/i18n/staticMessages.ts`, `messages.ts` — the fork's pruned
key set), and the server/config wiring where the removed options were declared.

The real recurring hazard is **prose, not code**. Upstream's `README.md`
describes the CLI surface of a licensed build and enumerates `dagu license`
among the commands; taking that text verbatim re-introduces a claim this build
does not satisfy. Resolve by keeping upstream's wording **minus the license
command**, and by re-measuring the command count instead of trusting either
side's number:

```sh
go build -o /tmp/dagu ./cmd && /tmp/dagu --help |
  awk '/Available Commands:/,/^Flags:/' | grep -cE '^  [a-z]'
```

Both the earlier syncs and this one (2026-10-24) report **36** commands, and
`license` is not one of them — `dagu license --help` exits with
`unknown command "license" for "dagu"`.

After any sync, re-run the cheap ladder before pushing. The guard walks the
whole module (`.go`, `.ts/.tsx`, `.yaml/.yml`, `.json`, `.md`, `.sh`, `.mjs`,
`.html/.gohtml/.tmpl`, `.txt`), so it does see `charts/`, `.github/` and the
docs — but only for the tokens in its list, which is why the list has to grow
with each reintroduction:

```sh
go test -count=1 ./internal/guard/ ./internal/cmn/schema/ ./internal/cmn/config/
go fix -embedlit=false -diff ./...   # CI's "Check modernize" step; must be empty
golangci-lint run ./...              # must report 0 issues
grep -rniE 'dagu license|DAGU_LICENSE|License Required|Dagu Console|console\.dagu\.sh' \
  --include='*.md' --include='*.txt' . \
  | grep -vE '^(\./(LICENSE|LICENSING\.md|ui/LICENSE\.md|FORK\.md))'
```

When a conflict does land in generated code, resolve by re-applying the removal
(or regenerating), never by hand-merging generated code.
