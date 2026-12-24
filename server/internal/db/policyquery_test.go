package db_test

import (
	"io/fs"
	"os"
	"regexp"
	"strings"
	"testing"
)

// A Rotation binding's Lifetime and offsets have one definition in SQL,
// binding_policy_view (migrations 00061 and 00088). TestQueriesResolveBindingValuesThroughTheView
// holds every query to it, so that one restating the rule, or the
// Organization-only rule from before Team defaults, fails here.

// orgDefaults matches the table of the Organization defaults.
var orgDefaults = regexp.MustCompile(`(?i)\borganization_defaults\b`)

// valueColumn matches a column of one of the five values, or its Lock.
var valueColumn = regexp.MustCompile(`(?i)\b(?:lifetime|rotation_threshold|heads_up_offset|deletion_warning_offset|grace_period)_(?:days|locked)\b`)

// builtinValue matches the arguments that pass Lookout's built-in defaults,
// which only a query resolving a binding's values needs.
var builtinValue = regexp.MustCompile(`\bbuiltin_(?:lifetime|threshold|heads_up|deletion_warning|grace_period)_days\b`)

// sqlComment is a line comment.
var sqlComment = regexp.MustCompile(`--[^\n]*`)

// policyQuery is one query: where it is, and its text without comments.
type policyQuery struct{ where, text string }

// problems are how q goes around binding_policy_view, if it does: naming
// the Organization defaults and a value or a Lock of one, which only the
// view may put together, or resolving a binding's values, which its
// built-in arguments give away, without the view.
func (q policyQuery) problems() []string {
	var out []string
	if orgDefaults.MatchString(q.text) {
		if c := valueColumn.FindString(q.text); c != "" {
			out = append(out, "reads "+c+" beside organization_defaults")
		}
	}
	if builtinValue.MatchString(q.text) && !strings.Contains(q.text, "binding_policy_view") {
		out = append(out, "resolves a binding's values without binding_policy_view")
	}
	return out
}

// sqlQueries are the queries of internal/db/queries, by sqlc name, but
// those of defaults.sql, which reads and writes the Organization defaults
// themselves.
func sqlQueries(t *testing.T) []policyQuery {
	t.Helper()
	queries := os.DirFS("queries")
	files, err := fs.Glob(queries, "*.sql")
	if err != nil || len(files) == 0 {
		t.Fatalf("no queries: %v", err)
	}
	var out []policyQuery
	for _, f := range files {
		if f == "defaults.sql" {
			continue
		}
		raw, err := fs.ReadFile(queries, f)
		if err != nil {
			t.Fatal(err)
		}
		for _, part := range strings.Split(string(raw), "-- name: ")[1:] {
			name, _, _ := strings.Cut(part, " ")
			out = append(out, policyQuery{where: f + " " + name, text: sqlComment.ReplaceAllString(part, "")})
		}
	}
	return out
}

// goQueries are the SQL a Go file of the server builds itself, such as the
// master list's filters: each raw string literal that mentions a table.
// Generated code and tests are left out; sqlQueries covers the former.
func goQueries(t *testing.T) []policyQuery {
	t.Helper()
	literal := regexp.MustCompile("`[^`]*`")
	var out []policyQuery
	internal := os.DirFS("..")
	err := fs.WalkDir(internal, ".", func(path string, d fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return err
		case d.IsDir() && d.Name() == "dbq":
			return fs.SkipDir
		case d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go"):
			return nil
		}
		raw, err := fs.ReadFile(internal, path)
		if err != nil {
			return err
		}
		for _, l := range literal.FindAllString(string(raw), -1) {
			if strings.Contains(l, "rotation_bindings") || strings.Contains(l, "organization_defaults") {
				out = append(out, policyQuery{where: path, text: sqlComment.ReplaceAllString(l, "")})
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// TestQueriesResolveBindingValuesThroughTheView checks only that a query
// resolving a binding's values names binding_policy_view, not that it uses
// the view's values: one that joins the view and still reads a binding's
// own b.rotation_threshold_days, say, passes here. The behaviour tests
// catch that: TestRotatorFollowsTheTeamThreshold,
// TestLifecycleFollowsTeamDefaults and TestRotatingFilterFollowsTeamThreshold
// in package httpapi, and TestBindingPolicyViewMatchesRotationpolicy here.
func TestQueriesResolveBindingValuesThroughTheView(t *testing.T) {
	queries := append(sqlQueries(t), goQueries(t)...)
	viewers := map[string]bool{}
	for _, q := range queries {
		for _, p := range q.problems() {
			t.Errorf("%s %s: read a binding's Lifetime and offsets from binding_policy_view", q.where, p)
		}
		if strings.Contains(q.text, "binding_policy_view") {
			viewers[q.where] = true
		}
	}
	// The queries that read the view: if one stops, it's found above, or it
	// no longer needs a binding's values, and this list says so.
	for _, want := range []string{
		"lifecycle.sql ListDueHeadsUps",
		"lifecycle.sql ListDueDeletionWarnings",
		"bindings.sql ListBindingsDueForRotation",
		"bindings.sql ListBindingsDueForCleanup",
		"bindings.sql ListSupersededClientSecrets",
		"app_registrations.sql ListGracePeriodsOf",
		"digests.sql ListUpcomingCleanups",
		"app_registrations.sql GetAppRegistrationSummary",
		"entra_tenants.sql CountRotationsUsingEntraConnection",
		"digests.sql ListUpcomingRotations",
		"registered_vaults.sql CountRotationsReaching",
		"entra/masterlist.go",
	} {
		if !viewers[want] {
			t.Errorf("%s doesn't read binding_policy_view", want)
		}
	}
}

// TestPolicyQueryCheckCatchesTheOldRule holds the check above to finding
// what it's for: the Organization-only rule that ListDueHeadsUps had before
// Team defaults, and a query that resolves values with no view.
func TestPolicyQueryCheckCatchesTheOldRule(t *testing.T) {
	for _, q := range []policyQuery{
		{"the old ListDueHeadsUps", `SELECT 1 FROM rotation_bindings b
			LEFT JOIN organization_defaults d ON d.organization_id = b.organization_id
			CROSS JOIN LATERAL (SELECT CASE WHEN d.heads_up_offset_locked THEN d.heads_up_offset_days
				ELSE coalesce(b.heads_up_offset_days, d.heads_up_offset_days, sqlc.arg(builtin_heads_up_days)::integer) END AS days) e`},
		{"a binding's own value and the built-in one", `SELECT coalesce(b.rotation_threshold_days, @builtin_threshold_days::integer)
			FROM rotation_bindings b`},
		{"an unaliased read", `SELECT rotation_threshold_locked FROM organization_defaults WHERE organization_defaults.rotation_threshold_locked`},
	} {
		if len(q.problems()) == 0 {
			t.Errorf("%s isn't caught", q.where)
		}
	}
	ok := policyQuery{"the Expiry warning offsets", `SELECT d.unmanaged_expiry_warning_offset_days FROM organizations org
		LEFT JOIN organization_defaults d ON d.organization_id = org.id`}
	if p := ok.problems(); len(p) > 0 {
		t.Errorf("%s is caught: %v", ok.where, p)
	}
}
