// Copyright (C) 2026 Yota Hamada
// SPDX-License-Identifier: GPL-3.0-or-later

// Package guard holds structural regression guards for this fork: tests that
// pass only while an invariant promised by FORK.md actually holds.
//
// license_test.go implements ruling R5 of the license-removal plan: deleting
// the old symbols makes *references to them* fail to compile — and nothing
// more (R1a). A future upstream rebase can re-introduce license gating under
// brand-new symbols and compile cleanly, so this guard additionally checks
// the *concept* with a token scan plus two cheap structural assertions
// (config reflection, embedded OpenAPI spec).
package guard

import (
	"bytes"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	api "github.com/dagucloud/dagu/v2/api/v1"
	"github.com/dagucloud/dagu/v2/internal/cmn/config"
)

// scanTokens is the reintroduction vocabulary from ruling R5 of the removal
// plan. Exact, case-sensitive substrings — deliberately NOT the bare word
// "license" (it fires on every SPDX header, LICENSING.md, info.license, …).
// Extend this list when a new upstream gate appears under new vocabulary.
var scanTokens = []string{
	"internal/license",
	"HasActiveLicense",
	"IsFeatureEnabled",
	"FeatureRBAC",
	"FeatureAudit",
	"FeatureSSO",
	"DAGU_LICENSE",
	"license.community_features",
	"console.dagu.sh",
	"/license/status",
	"/license/activate",
	"/license/deactivate",
	"Pro license",
	"communityAPIKeyLimit",
	// Added by the third-sync follow-up (T13/D12). The 2026-10-13 upstream
	// merge reintroduced the Dagu Cloud connector under brand-new symbols that
	// this scan did not know: it stayed green while the tree no longer
	// compiled, and only the compiler caught them (plan C4). `cloudreport`
	// also covers the `internal/cloudreport` import path.
	"LicenseManager",
	"CloudCredentials",
	"cloudreport",
	"WithCloudReport",
	// The removed CLI surface. The pre-merge fork's generated llms.txt still
	// advertised this line even though cli.md was already clean (plan C5), and
	// no token matched it — so the new `.txt` scope in scanExtensions below
	// could not have caught it. This token is also the one the post-sync docs
	// ladder greps for (`dagu license|DAGU_LICENSE|License Required`).
	"dagu license",
	// Added by the fourth sync (2026-10-24). Upstream reintroduced the Dagu
	// Cloud connector and the public-webhook relay under new symbols; the
	// list above stayed green through a merge that would not compile (plan
	// C4), so the vocabulary of that surface is pinned here. The package-path
	// forms catch imports; "Dagu Console" catches the user-facing name a
	// rebase would put back into copy, menus and docs; the dotted forms are
	// the config keys (`cloud.remote_access`, `cloud.report`) and the cloud
	// URL env var the connector needs.
	"internal/cloudaccess",
	"internal/cloudrelay",
	"internal/publicwebhook",
	"WithCloudAccess",
	"Dagu Console",
	"cloud.remote_access",
	"cloud.report",
	"DAGU_LICENSE_CLOUD_URL",
	// Added by the fourth sync (2026-10-24), post-merge cleanup. Upstream
	// grew a second way into the removed connector: a *call path* rather than
	// a package. The cloud relay handed the MCP server a `remoteCalls` hook so
	// that calls arriving from Dagu Cloud could decide steps waiting for a
	// person, gated by the cloud `remote_access` setting, and answered a
	// refusal with copy pointing at the deleted "Plan & features" page. With
	// the relay deleted the hook was always nil — dead, but it kept the
	// product name and a whole 403 story alive in the code, which is what the
	// package-path tokens above cannot see.
	"allowRemoteDecision",
	"Remote approvals are off",
	"remoteCalls",
}

// scanExtensions is the file scope from ruling R5.
var scanExtensions = map[string]bool{
	".go": true, ".ts": true, ".tsx": true, ".yaml": true, ".yml": true,
	".json": true, ".md": true, ".sh": true, ".mjs": true,
	// Added by the third-sync follow-up (T13/D12): HTML templates and plain
	// text were structurally out of scope, so `internal/service/frontend/
	// templates/base.gohtml` (hand-cleaned by this merge) and the regenerated
	// `llms.txt` (plan C5) could never trip this leg even while they advertised
	// license surface.
	".html": true, ".gohtml": true, ".tmpl": true, ".txt": true,
}

// skipDirNames excludes version control and build-output directories (R5:
// .git, ui/node_modules, ui/dist and any build output dir). Note that
// "build" is intentionally NOT here — internal/build is a source package.
var skipDirNames = map[string]bool{
	".git":         true,
	"node_modules": true,
	"dist":         true,
	".local":       true,
}

// tokenHit is one match: file (slash-separated, relative to the module
// root), 1-based line, and the token that matched.
type tokenHit struct {
	File  string
	Line  int
	Token string
}

// guardException is a documented, deliberately NARROW exemption: exactly one
// file × one token. Never a whole directory, never a whole extension. Every
// entry must still match at least one real occurrence in the tree — the
// anti-rot assertion below fails the test on a stale exception, so this list
// cannot silently accrete.
type guardException struct {
	File   string
	Token  string
	Reason string
}

// guardExceptions carries the only tolerated hits in the tree:
//
//  1. The decision-D1 legacy-compat fixture — a deletion-proof test proving
//     that old operator configs (legacy `license:` YAML block +
//     DAGU_LICENSE* env vars) still Load() without error and are ignored.
//     It is compatibility *evidence*, not a live feature; it must keep
//     naming the legacy keys or it proves nothing.
//  2. FORK.md — the removal record the plan mandates (PLAN §407): it must
//     name what was removed (the package path, the feature name, the now-
//     inert env vars). Rewording it to dodge this scan would make the record
//     less honest, so it is excepted here and declares itself honestly
//     (R1a: "state this honestly").
//  3. The fork's own de-licensing tests (the startup-banner test and the
//     config-schema guard) — their comments name "Dagu Console" precisely to
//     assert that it is absent, which is the same evidence category as (1).
var guardExceptions = []guardException{
	{
		File:   "internal/cmn/config/loader_test.go",
		Token:  "DAGU_LICENSE",
		Reason: "decision-D1 deletion-proof fixture TestLoad_LegacyLicenseKeysIgnored: legacy license env vars must be named to prove they still Load() silently ignored; not a live feature",
	},
	{
		File:   "FORK.md",
		Token:  "DAGU_LICENSE",
		Reason: "removal record must list the now-inert license env vars verbatim (PLAN §407 / decision D1); for humans, not gating",
	},
	{
		File:   "FORK.md",
		Token:  "internal/license",
		Reason: "removal record must name the package that was deleted (PLAN §407); for humans, not gating",
	},
	{
		File:   "FORK.md",
		Token:  "Pro license",
		Reason: "removal record names the removed feature by its real name; for humans, not gating",
	},
	{
		File:   "FORK.md",
		Token:  "dagu license",
		Reason: "removal record names the removed CLI subcommand verbatim, and states the post-sync docs-ladder grep that must keep finding it (PLAN §407 / plan C5); for humans, not gating",
	},
	// Added by the fourth sync (2026-10-24). The new tokens match the fork's
	// own de-licensing evidence — the removal record and the tests that assert
	// the removed surface stays removed. None of them gates a feature.
	{
		File:   "FORK.md",
		Token:  "DAGU_LICENSE_CLOUD_URL",
		Reason: "removal record must list the now-inert cloud-connector env var verbatim alongside the other DAGU_LICENSE* keys (plan D1/§11.3); for humans, not gating",
	},
	{
		File:   "internal/cmn/config/loader_test.go",
		Token:  "DAGU_LICENSE_CLOUD_URL",
		Reason: "same decision-D1 fixture as above: the legacy env map must name every DAGU_LICENSE* key it claims is ignored, including the cloud URL one reintroduced this window",
	},
	{
		File:   "internal/cmn/config/loader_test.go",
		Token:  "Dagu Console",
		Reason: "comment in the decision-D1 fixture explaining that the `cloud:` block it parses is the legacy Dagu Console connector and is ignored; naming it is the point of the fixture",
	},
	{
		File:   "internal/cmd/server_internal_test.go",
		Token:  "Dagu Console",
		Reason: "fork-written banner test whose comment asserts the startup banner mentions neither a license nor Dagu Console; the test is the guard for the reintroduction, not a reintroduction",
	},
	{
		File:   "internal/cmn/schema/config_schema_test.go",
		Token:  "Dagu Console",
		Reason: "fork-written schema guard test comment naming the removed license/Dagu Console config surface it asserts is absent; same category as the banner test",
	},
	// FORK.md's "Re-introduced surface that was also removed" record names the
	// packages, server options and product name it deleted, exactly like it
	// names internal/license and the DAGU_LICENSE* env vars. A removal record
	// that could not name the removed thing would be useless for a rebase.
	{
		File:   "FORK.md",
		Token:  "Dagu Console",
		Reason: "removal record names the removed product surface (plan §11.3 item 1); for humans, not gating",
	},
	{
		File:   "FORK.md",
		Token:  "internal/cloudaccess",
		Reason: "removal record must name the deleted cloud-connector packages so a rebase recognises them (plan §11.3 item 1)",
	},
	{
		File:   "FORK.md",
		Token:  "internal/cloudrelay",
		Reason: "removal record must name the deleted cloud-connector packages so a rebase recognises them (plan §11.3 item 1)",
	},
	{
		File:   "FORK.md",
		Token:  "cloudreport",
		Reason: "removal record must name the deleted reporter package (also matched by the internal/cloudreport path) so a rebase recognises it",
	},
	{
		File:   "FORK.md",
		Token:  "internal/publicwebhook",
		Reason: "removal record names the deleted public-webhook relay package together with the decision-D1 caveat that its data model stays inert",
	},
	{
		File:   "FORK.md",
		Token:  "WithCloudAccess",
		Reason: "removal record names the deleted server options so a rebase recognises them (plan §11.3 item 1)",
	},
	{
		File:   "FORK.md",
		Token:  "WithCloudReport",
		Reason: "removal record names the deleted server options so a rebase recognises them (plan §11.3 item 1)",
	},
	// The removal record also names the connector's *call path* (the fourth
	// sync's post-merge cleanup): the hook type it handed the MCP server and
	// the config key that gated it. This is the same category as the package
	// names above — a rebase must recognise the deleted seam.
	{
		File:   "FORK.md",
		Token:  "remoteCalls",
		Reason: "removal record names the deleted cloud-relay hook into the MCP step-decision path so a rebase recognises the seam",
	},
	{
		File:   "FORK.md",
		Token:  "cloud.remote_access",
		Reason: "removal record names the config key that gated the deleted remote-approvals path (plan §11.3 item 1)",
	},
}

// guardSelf is this file: it contains the token list itself and must not
// scan itself. Matched by full relative path so other files with the same
// basename stay in scope.
const guardSelf = "internal/guard/license_test.go"

// TestLicenseTokensAbsent (leg 1) walks the module once and fails, listing
// file:line: token for EVERY hit, if any reintroduction token survives the
// exception list.
//
// Invoke this package as `go test ./internal/guard/ -count=1` (the form the
// plan's acceptance uses, and what any Makefile/CI target must keep).
// Go's test-result cache is keyed on the *build inputs* of the test binary,
// not on the working tree this test reads: reintroducing a token in
// README.md, charts/, ui/src or any other file that is not a Go import of
// this package changes nothing the compiler sees, so a cached run would
// replay a stale PASS without re-walking. -count=1 disables only the result
// cache (compilation stays cached), forcing a fresh scan every time for
// ~2 s. It is the correct invocation precisely because this test's oracle is
// external state, not its own inputs.
func TestLicenseTokensAbsent(t *testing.T) {
	start := time.Now()
	root := moduleRoot(t)

	toks := make([][]byte, len(scanTokens))
	for i, tok := range scanTokens {
		toks[i] = []byte(tok)
	}
	spdxTag := []byte("SPDX-License-Identifier")

	var hits []tokenHit
	// Standard filepath.WalkDir callback, deliberately ordered so pruning
	// happens before any file access: directory entries are checked first
	// and excluded directories return fs.SkipDir, which stops WalkDir from
	// descending — no child of a pruned directory is ever listed, stat-ed
	// or opened. Only after the dir check does a regular file get its
	// extension/exclusion checks, and os.ReadFile (the first content
	// touch) runs last, for extension-matching, non-excluded files only.
	walkErr := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		// 1) Prune heavy directories before anything else.
		if d.IsDir() {
			if skipDirNames[d.Name()] {
				return fs.SkipDir // stop descent; children never enumerated
			}
			return nil
		}
		// 2) Skip symlinks/sockets/etc. without opening them.
		if !d.Type().IsRegular() {
			return nil
		}
		// 3) Cheap name-based filters before any file I/O.
		name := d.Name()
		if !scanExtensions[filepath.Ext(name)] {
			return nil
		}
		rel, relErr := filepath.Rel(root, path)
		if relErr != nil {
			return relErr
		}
		rel = filepath.ToSlash(rel)
		if rel == guardSelf || name == "LICENSING.md" ||
			strings.HasPrefix(name, "LICENSE") ||
			rel == "api/v1/oapi_20241018_mod.json" {
			return nil
		}
		// 4) First and only content read.
		content, readErr := os.ReadFile(path)
		if readErr != nil {
			return readErr
		}
		// Cheap pre-filter: only split into lines if the file can contain
		// at least one token at all (no per-line work for the common case).
		anyToken := false
		for _, tok := range toks {
			if bytes.Contains(content, tok) {
				anyToken = true
				break
			}
		}
		if !anyToken {
			return nil
		}
		for i, line := range bytes.Split(content, []byte("\n")) {
			// PLAN line 49 trap: SPDX headers appear in every source file.
			if bytes.Contains(line, spdxTag) {
				continue
			}
			for _, tok := range toks {
				if bytes.Contains(line, tok) {
					hits = append(hits, tokenHit{File: rel, Line: i + 1, Token: string(tok)})
				}
			}
		}
		return nil
	})
	if walkErr != nil {
		t.Fatalf("walking module root %s: %v", root, walkErr)
	}
	sort.Slice(hits, func(i, j int) bool {
		if hits[i].File != hits[j].File {
			return hits[i].File < hits[j].File
		}
		if hits[i].Line != hits[j].Line {
			return hits[i].Line < hits[j].Line
		}
		return hits[i].Token < hits[j].Token
	})

	excepted := func(h tokenHit) bool {
		for _, ex := range guardExceptions {
			if h.File == ex.File && h.Token == ex.Token {
				return true
			}
		}
		return false
	}

	// Anti-rot: every exception must still match at least one real
	// occurrence. An exception whose evidence disappeared fails the test
	// and must be removed — exemptions cannot go stale in silence.
	for _, ex := range guardExceptions {
		found := false
		for _, h := range hits {
			if h.File == ex.File && h.Token == ex.Token {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("stale guard exception: (%s, %q) matches no occurrence in the tree — delete the exception (%s)",
				ex.File, ex.Token, ex.Reason)
		}
	}

	var violations, kept []tokenHit
	for _, h := range hits {
		if excepted(h) {
			kept = append(kept, h)
		} else {
			violations = append(violations, h)
		}
	}
	// With -v this doubles as the pre-exception audit of the whole tree.
	for _, h := range kept {
		t.Logf("excepted: %s:%d: %s", h.File, h.Line, h.Token)
	}
	if len(violations) > 0 {
		var b strings.Builder
		fmt.Fprintf(&b, "license-gating token(s) reintroduced: %d hit(s) (%d excepted):\n",
			len(violations), len(kept))
		for _, h := range violations {
			fmt.Fprintf(&b, "  %s:%d: %s\n", h.File, h.Line, h.Token)
		}
		b.WriteString("If this is a reintroduction of license gating, remove it. If it is\n")
		b.WriteString("documentation that must name the removed feature (like FORK.md), add a\n")
		b.WriteString("narrow File+Token entry with a reason to guardExceptions and declare it\n")
		b.WriteString("honestly in FORK.md — never a directory or extension exemption.\n")
		t.Error(b.String())
	}
	t.Logf("scanned %s: %d raw hit(s), %d excepted, %d violation(s) in %s",
		root, len(hits), len(kept), len(violations), time.Since(start).Round(time.Millisecond))
}

// TestConfigTypesHaveNoLicenseField (leg 2, reflection) pins ruling R3 and
// decision D1's "legacy key is silently ignored" property: neither config
// type may expose a License field for a rebase to populate.
//
// Extended by the fourth sync (2026-10-24): the same merge reintroduced the
// Dagu Cloud connector as a `cloud:` block whose leaf types are
// RemoteAccessLevel/ReportLevel, so the leg now rejects those field names and
// type names too — a rebase that renames the top-level key but keeps the
// removed enum types still fails here.
func TestConfigTypesHaveNoLicenseField(t *testing.T) {
	// bannedFieldNames are mapstructure/json keys a rebase must not populate.
	bannedFieldNames := []string{"License", "Cloud"}
	// bannedTypeNames are the structs/enums that only ever existed inside the
	// removed license and cloud blocks.
	bannedTypeNames := []string{"LicenseConfig", "CloudConfig", "RemoteAccessLevel", "ReportLevel"}
	for _, sample := range []any{config.Config{}, config.Definition{}} {
		typ := reflect.TypeOf(sample)
		for _, name := range bannedFieldNames {
			if f, ok := typ.FieldByName(name); ok {
				t.Errorf("%s must not have a %s field (ruling R3 / decision D1); found field %q of type %s",
					typ.String(), name, f.Name, f.Type)
			}
		}
		for f := range typ.Fields() {
			tname := strings.TrimPrefix(f.Type.Name(), "*")
			for _, banned := range bannedTypeNames {
				if tname == banned {
					t.Errorf("%s.%s must not have type %s (removed license/cloud surface); found field %q of type %s",
						typ.String(), f.Name, banned, f.Name, f.Type)
				}
			}
		}
	}
}

// TestEmbeddedSpecHasNoLicenseSurface (leg 3) reads the OpenAPI spec
// compiled into the binary and fails if a stale codegen round reintroduced
// a /license/ path, a License-named operation or a License-named schema.
// The non-empty sanity check keeps this leg from passing vacuously.
//
// Extended by the fourth sync (2026-10-24) with the public-webhook relay: the
// 4 spec paths (/dags/{fileName}/webhook/public and its /regenerate, /sender
// and /missed siblings) and the 6 WebhookPublic-named operations/schemas they
// hang off are part of the removed paid surface, so they are asserted absent
// exactly like the license paths.
func TestEmbeddedSpecHasNoLicenseSurface(t *testing.T) {
	spec, err := api.GetSpec()
	if err != nil {
		t.Fatalf("api.GetSpec(): %v", err)
	}
	if spec.Paths == nil || spec.Paths.Len() == 0 {
		t.Fatalf("embedded OpenAPI spec has no paths — this leg cannot be trusted")
	}

	// bannedPathFragments are path prefixes/substrings of the removed surface.
	bannedPathFragments := []string{"/license/", "/webhook/public"}
	// bannedNameFragments are substrings of operationId / schema names that
	// only exist in the removed surface.
	bannedNameFragments := []string{"License", "WebhookPublic", "PublicWebhook"}

	matchesBanned := func(s string, frags []string) string {
		for _, f := range frags {
			if strings.Contains(s, f) {
				return f
			}
		}
		return ""
	}

	var problems []string
	for _, p := range spec.Paths.Keys() {
		if frag := matchesBanned(p, bannedPathFragments); frag != "" {
			problems = append(problems, "path "+p+" (matches "+frag+")")
		}
		if pi := spec.Paths.Value(p); pi != nil {
			for method, op := range pi.Operations() {
				if op == nil {
					continue
				}
				if frag := matchesBanned(op.OperationID, bannedNameFragments); frag != "" {
					problems = append(problems,
						fmt.Sprintf("operation %s %s (operationId %q matches %s)", strings.ToUpper(method), p, op.OperationID, frag))
				}
			}
		}
	}
	if spec.Components != nil {
		var schemas []string
		for name := range spec.Components.Schemas {
			schemas = append(schemas, name)
		}
		sort.Strings(schemas)
		for _, name := range schemas {
			if frag := matchesBanned(name, bannedNameFragments); frag != "" {
				problems = append(problems, "schema "+name+" (matches "+frag+")")
			}
		}
	}
	if len(problems) > 0 {
		sort.Strings(problems)
		t.Errorf("embedded OpenAPI spec exposes %d license surface(s):\n  %s",
			len(problems), strings.Join(problems, "\n  "))
	}
	t.Logf("embedded spec: %d path(s) checked, %d problem(s)", spec.Paths.Len(), len(problems))
}

// moduleRoot walks up from the test's working directory to the go.mod that
// anchors the tree the scan must cover.
func moduleRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatalf("go.mod not found above %s", dir)
		}
		dir = parent
	}
}
