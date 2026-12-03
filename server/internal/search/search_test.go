package search_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbtest"
	"github.com/JoshSLawrence/lookout-v3/server/internal/search"
)

// casesFile is the cases that this package and web/src/search.ts are both
// held to.
const casesFile = "testdata/search-cases.json"

type searchCase struct {
	Note    string   `json:"note"`
	Query   string   `json:"query"`
	Name    string   `json:"name"`
	Fields  []string `json:"fields"`
	Matches bool     `json:"matches"`
	Tier    *int     `json:"tier"`
}

type foldCase struct {
	Text   string `json:"text"`
	Folded string `json:"folded"`
}

type casesFileContents struct {
	About string       `json:"about"`
	Folds []foldCase   `json:"folds"`
	Cases []searchCase `json:"cases"`
}

func loadCases(t *testing.T) []searchCase {
	t.Helper()
	return loadFile(t).Cases
}

func loadFile(t *testing.T) casesFileContents {
	t.Helper()
	data, err := os.ReadFile(casesFile)
	if err != nil {
		t.Fatal(err)
	}
	var file casesFileContents
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&file); err != nil {
		t.Fatalf("read %s: %v", casesFile, err)
	}
	if len(file.Cases) == 0 || len(file.Folds) == 0 {
		t.Fatalf("%s has no cases or no folds", casesFile)
	}
	for _, c := range file.Cases {
		if c.Matches != (c.Tier != nil) {
			t.Fatalf("%s: %q against %q: a case that matches has a tier, and one that doesn't has none", casesFile, c.Query, c.Name)
		}
	}
	return file
}

// candidateSQL is a case's row, as a searched table has it: search_text, its
// fields folded in one, as accounts' generated column folds a member's
// name, email and username, and name_f, its name folded.
const candidateSQL = `(SELECT search_fold(@name::text || ' ' || array_to_string(@fields::text[], ' ')) AS search_text,
	search_fold(@name::text) AS name_f) c`

// match asks PostgreSQL whether the row matches q, and its tier.
func match(t *testing.T, pool *pgxpool.Pool, q search.Query, name string, fields []string) (bool, int) {
	t.Helper()
	args := pgx.NamedArgs{"name": name, "fields": fields}
	sql := "SELECT " + q.Match("c.search_text", "word", args) + ", " + q.Tier("c.name_f", "typed", args) + " FROM " + candidateSQL
	var matches bool
	var tier int
	if err := pool.QueryRow(t.Context(), sql, args).Scan(&matches, &tier); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	return matches, tier
}

// Every case in the shared file matches, or doesn't, and has its tier, in
// PostgreSQL: the server's copy of the rules.
func TestSharedCases(t *testing.T) {
	pool := dbtest.Migrated(t).App
	for _, c := range loadCases(t) {
		q, err := search.Parse(c.Query)
		if err != nil {
			t.Fatalf("Parse(%q): %v", c.Query, err)
		}
		matches, tier := match(t, pool, q, c.Name, c.Fields)
		if matches != c.Matches || (c.Matches && tier != *c.Tier) {
			want := "no match"
			if c.Matches {
				want = fmt.Sprintf("a match in tier %d", *c.Tier)
			}
			got := "no match"
			if matches {
				got = fmt.Sprintf("a match in tier %d", tier)
			}
			t.Errorf("%q against %q %q: got %s, want %s", c.Query, c.Name, c.Fields, got, want)
		}
	}
}

// search_fold folds each text in the shared file as the browser's fold does.
func TestSharedFolds(t *testing.T) {
	pool := dbtest.Migrated(t).App
	for _, f := range loadFile(t).Folds {
		var got string
		if err := pool.QueryRow(t.Context(), "SELECT search_fold($1)", f.Text).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != f.Folded {
			t.Errorf("search_fold(%q) = %q, want %q", f.Text, got, f.Folded)
		}
	}
}

func TestParse(t *testing.T) {
	for _, tc := range []struct {
		typed string
		words []string
		text  string
	}{
		{"", nil, ""},
		{"   ", nil, ""},
		{"\t \n", nil, ""},
		{"Ana", []string{"Ana"}, "Ana"},
		{"  ana   Schmidt ", []string{"ana", "Schmidt"}, "ana Schmidt"},
		{"50% a_b", []string{"50%", "a_b"}, "50% a_b"},
		// JavaScript's white space: the no-break spaces and U+FEFF, but
		// not U+0085, which Go's has.
		{"a\u00a0b\u202fc\ufeffd\u3000e", []string{"a", "b", "c", "d", "e"}, "a b c d e"},
		{"a\u0085b", []string{"a\u0085b"}, "a\u0085b"},
	} {
		q, err := search.Parse(tc.typed)
		if err != nil {
			t.Fatalf("Parse(%q): %v", tc.typed, err)
		}
		if !slices.Equal(q.Words(), tc.words) || q.Text() != tc.text || q.Empty() != (len(tc.words) == 0) {
			t.Errorf("Parse(%q) = %q, %q, empty %v; want %q, %q", tc.typed, q.Words(), q.Text(), q.Empty(), tc.words, tc.text)
		}
		terms, err := search.Terms(tc.typed)
		if err != nil || !slices.Equal(terms, tc.words) {
			t.Errorf("Terms(%q) = %q, %v; want %q", tc.typed, terms, err, tc.words)
		}
	}
}

// 200 characters is the limit, counted as characters, not bytes.
func TestParseLimit(t *testing.T) {
	for _, tc := range []struct {
		what  string
		typed string
		ok    bool
	}{
		{"200 letters", strings.Repeat("a", 200), true},
		{"200 letters of two bytes each", strings.Repeat("é", 200), true},
		{"201 letters", strings.Repeat("a", 201), false},
		{"200 letters and a space", strings.Repeat("a", 200) + " ", false},
	} {
		_, err := search.Parse(tc.typed)
		if tc.ok != (err == nil) || (err != nil && !errors.Is(err, search.ErrTooLong)) {
			t.Errorf("%s: Parse = %v, want ok %v, or ErrTooLong", tc.what, err, tc.ok)
		}
	}
}

// Close matches need 4 characters, the spaces between words counted.
func TestCloseMatchesNeedFourCharacters(t *testing.T) {
	for typed, want := range map[string]bool{
		"":        false,
		"and":     false,
		"  and  ": false,
		"a b":     false,
		"ande":    true,
		"a bc":    true,
		"anders":  true,
		"ånde":    true,
	} {
		q, err := search.Parse(typed)
		if err != nil {
			t.Fatal(err)
		}
		if got := q.CloseMatches(); got != want {
			t.Errorf("Parse(%q).CloseMatches() = %v, want %v", typed, got, want)
		}
	}
}

// A trigram index narrows a search once one of its words has a run of 3
// letters or digits, as typed: pg_trgm takes no trigram from others.
func TestNarrows(t *testing.T) {
	for typed, want := range map[string]bool{
		"":                    false,
		"an":                  false,
		"e a":                 false,
		"an an":               false,
		"æb":                  false,
		"ana":                 true,
		"e ana":               true,
		"  and  ":             true,
		"a b c ddd":           true,
		"007":                 true,
		"...":                 false,
		"a.b.c":               false,
		"ab-cd":               false,
		"ab-cde":              true,
		"e\u0301\u0301\u0301": false,
		"\u0301\u0301\u0301":  false,
		"zoë":                 true,
	} {
		q, err := search.Parse(typed)
		if err != nil {
			t.Fatal(err)
		}
		if got := q.Narrows(); got != want {
			t.Errorf("Parse(%q).Narrows() = %v, want %v", typed, got, want)
		}
	}
}

// An empty query matches every row, in the last tier, and adds no
// arguments.
func TestEmptyQuery(t *testing.T) {
	q, err := search.Parse("  ")
	if err != nil {
		t.Fatal(err)
	}
	args := pgx.NamedArgs{}
	if got := q.Match("search_text", "word", args); got != "true" {
		t.Errorf("Match = %q, want true", got)
	}
	if got := q.Tier("name_f", "typed", args); got != fmt.Sprint(search.TierOther) {
		t.Errorf("Tier = %q, want %d", got, search.TierOther)
	}
	if len(args) != 0 {
		t.Errorf("args = %v, want none", args)
	}
}

// What was typed is only ever an argument, never part of the SQL.
func TestQueryIsNeverInTheSQL(t *testing.T) {
	q, err := search.Parse(`ana'; DROP TABLE accounts; -- "x"`)
	if err != nil {
		t.Fatal(err)
	}
	args := pgx.NamedArgs{}
	cond, near := search.CloseMatchUnpinned(q, "search_text", "close", args)
	for _, sql := range []string{q.Match("search_text", "word", args), q.Tier("name_f", "typed", args), cond, near} {
		if strings.Contains(sql, "ana") || strings.Contains(sql, "DROP") || strings.Contains(sql, `"x"`) {
			t.Errorf("the SQL has what was typed in it: %s", sql)
		}
	}
}

// closer is where a query runs: a pool, or one connection of it.
type closer interface {
	Begin(ctx context.Context) (pgx.Tx, error)
}

// closeMatches returns which of names are close matches for typed, nearest
// first, as a list asks for them: in a transaction, with the threshold
// pinned by CloseMatch, unless pin is false.
func closeMatches(t *testing.T, db closer, typed string, names []string, pin bool) []string {
	t.Helper()
	q, err := search.Parse(typed)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	err = pgx.BeginFunc(t.Context(), db, func(tx pgx.Tx) error {
		args := pgx.NamedArgs{"names": names}
		cond, near := search.CloseMatchUnpinned(q, "c.search_text", "close", args)
		if pin {
			var err error
			if cond, near, err = q.CloseMatch(t.Context(), tx, "c.search_text", "close", args); err != nil {
				return err
			}
		}
		rows, err := tx.Query(t.Context(), `SELECT name FROM (SELECT name, search_fold(name) AS search_text FROM unnest(@names::text[]) name) c
			WHERE `+cond+` ORDER BY `+near+` DESC, name`, args)
		if err != nil {
			return err
		}
		got, err = pgx.CollectRows(rows, pgx.RowTo[string])
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return got
}

var closeNames = []string{"Anders Andersson", "Jan Andersson", "Ana Schmidt", "Ana Williams", "Bo Li", "Nathan Ng"}

// Close matches find a missing letter, or two swapped near a word's end,
// nearest first, and leave out what isn't near.
func TestCloseMatch(t *testing.T) {
	pool := dbtest.Migrated(t).App
	for _, tc := range []struct {
		typed string
		want  []string
	}{
		// A letter missing.
		{"andersn", []string{"Anders Andersson", "Jan Andersson"}},
		// Two letters swapped, near a word's end: swapped in the middle of a
		// short word, fewer trigrams are left than the threshold asks.
		{"williasm", []string{"Ana Williams"}},
		{"andersosn", []string{"Anders Andersson", "Jan Andersson"}},
		{"schmdit", nil},
		// Accents folded.
		{"ändersön", []string{"Anders Andersson", "Jan Andersson"}},
		{"qzxwv", nil},
	} {
		if got := closeMatches(t, pool, tc.typed, closeNames, true); !slices.Equal(got, tc.want) {
			t.Errorf("close matches for %q = %q, want %q", tc.typed, got, tc.want)
		}
	}
}

// The threshold is CloseMatchThreshold whatever the server, the database or
// the role sets pg_trgm.word_similarity_threshold to.
func TestCloseMatchThresholdIsPinned(t *testing.T) {
	if search.CloseMatchThreshold != 0.6 {
		t.Fatalf("CloseMatchThreshold = %v: change this test's cases with it", search.CloseMatchThreshold)
	}
	d := dbtest.Migrated(t)
	want := map[string][]string{
		// 0.5 from Ana Schmidt, which 0.3 would let in.
		"schmdit": nil,
		// 0.6 and more from the Anderssons, which 0.9 would leave out.
		"andersn": {"Anders Andersson", "Jan Andersson"},
	}
	for _, setting := range []string{"0.3", "0.9"} {
		if _, err := d.Admin.Exec(t.Context(), "ALTER DATABASE "+pgx.Identifier{d.Name}.Sanitize()+" SET pg_trgm.word_similarity_threshold = "+setting); err != nil {
			t.Fatal(err)
		}
		// A new connection, which takes the database's setting. Each query
		// runs on it, so the setting read after the pinned one is the
		// same connection's.
		conn, err := dbtest.OtherProcess(t, d.App).Acquire(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		changed := false
		for typed, w := range want {
			if got := closeMatches(t, conn, typed, closeNames, true); !slices.Equal(got, w) {
				t.Errorf("with the database's threshold at %s, close matches for %q = %q, want %q", setting, typed, got, w)
			}
			// The pin lasted only as long as its transaction.
			var after string
			if err := conn.QueryRow(t.Context(), "SELECT current_setting('pg_trgm.word_similarity_threshold')").Scan(&after); err != nil {
				t.Fatal(err)
			}
			if after != setting {
				t.Errorf("after a pinned close-match query, the connection's threshold is %s, want the database's %s", after, setting)
			}
			changed = changed || !slices.Equal(closeMatches(t, conn, typed, closeNames, false), w)
		}
		conn.Release()
		if !changed {
			t.Errorf("with the database's threshold at %s, unpinned close matches are as pinned ones: the test can't tell", setting)
		}
	}
}

// The generated columns hold each list's searched fields, folded (§5.7):
// a member's name, email and username, a Team's name, and an app
// registration's name and application (client) ID; and a member's name
// alone, to rank by.
func TestSearchTextColumns(t *testing.T) {
	d := dbtest.Migrated(t)
	ctx := t.Context()
	var account, team, app string
	err := d.App.QueryRow(ctx, `
		WITH a AS (
			INSERT INTO accounts (entra_tenant_id, entra_object_id, display_name, email, username)
			VALUES (gen_random_uuid(), gen_random_uuid(), ' Zoë  Müller ', 'Zoe.Muller@Contoso.example', 'ZMÜLLER@contoso.example')
			RETURNING id, search_text
		), o AS (
			INSERT INTO organizations (slug, name, created_by) SELECT 'contoso', 'Contoso', id FROM a RETURNING id
		), om AS (
			INSERT INTO organization_members (organization_id, account_id, role) SELECT o.id, a.id, 'admin' FROM o, a RETURNING organization_id, account_id
		), tm AS (
			INSERT INTO teams (organization_id, name, created_by) SELECT o.id, 'Paiement Équipe', a.id FROM o, a RETURNING id, organization_id, search_text
		), owner AS (
			-- Every Team keeps a Team owner.
			INSERT INTO team_members (team_id, organization_id, account_id, role) SELECT tm.id, tm.organization_id, om.account_id, 'owner' FROM tm, om
		)
		SELECT a.search_text, tm.search_text FROM a, tm`).Scan(&account, &team)
	if err != nil {
		t.Fatal(err)
	}
	if want := "zoe muller zoe.muller@contoso.example zmuller@contoso.example"; account != want {
		t.Errorf("an account's search_text = %q, want %q", account, want)
	}
	if want := "paiement equipe"; team != want {
		t.Errorf("a Team's search_text = %q, want %q", team, want)
	}
	// A member's name alone, folded, which member search ranks by.
	var name string
	if err := d.App.QueryRow(ctx, `SELECT search_name FROM accounts`).Scan(&name); err != nil {
		t.Fatal(err)
	}
	if want := "zoe muller"; name != want {
		t.Errorf("an account's search_name = %q, want %q", name, want)
	}
	err = d.App.QueryRow(ctx, `
		WITH t AS (
			INSERT INTO entra_tenants (tenant_id, organization_id, display_name, client_id, client_secret_key_version, client_secret_ciphertext)
			SELECT gen_random_uuid(), id, 'Contoso', gen_random_uuid(), 1, '\x00' FROM organizations RETURNING tenant_id, organization_id
		)
		INSERT INTO app_registrations (organization_id, entra_tenant_id, object_id, app_id, display_name)
		SELECT organization_id, tenant_id, gen_random_uuid(), '3F2C9A10-0000-4000-8000-000000000001', 'Payroll API' FROM t
		RETURNING search_text`).Scan(&app)
	if err != nil {
		t.Fatal(err)
	}
	if want := "payroll api 3f2c9a10-0000-4000-8000-000000000001"; app != want {
		t.Errorf("an app registration's search_text = %q, want %q", app, want)
	}
}

// Its plans are checked with the server's settings (dbtest.Main isn't
// called here).
func TestServerSettings(t *testing.T) {
	dbtest.CheckServerSettings(t)
}

// At 10,000 members, a search of 3 letters or more, and a close-match
// search, use the trigram index, so they stay fast as the Organization
// grows (§2). It checks the plan, not the clock, so it can't flake.
func TestSearchesUseTheTrigramIndex(t *testing.T) {
	d := dbtest.Migrated(t)
	ctx := t.Context()
	// Names of random hex digits, which never spell "and" (no n), and 30
	// Anderssons.
	for _, stmt := range []string{
		`INSERT INTO accounts (entra_tenant_id, entra_object_id, display_name, email, username)
			SELECT gen_random_uuid(), gen_random_uuid(), md5(n::text), md5(n::text) || '@contoso.example', md5(n::text)
			FROM generate_series(1, 9970) n`,
		`INSERT INTO accounts (entra_tenant_id, entra_object_id, display_name, email)
			SELECT gen_random_uuid(), gen_random_uuid(), 'Member ' || n || ' Andersson', 'andersson' || n || '@contoso.example'
			FROM generate_series(1, 30) n`,
	} {
		if _, err := d.App.Exec(ctx, stmt); err != nil {
			t.Fatal(err)
		}
	}
	// As autovacuum would; only the owner role may.
	if _, err := d.Owner.Exec(ctx, `VACUUM ANALYZE accounts`); err != nil {
		t.Fatal(err)
	}
	plan := func(where string, args pgx.NamedArgs) string {
		t.Helper()
		rows, err := d.App.Query(ctx, `EXPLAIN SELECT id FROM accounts WHERE `+where, args)
		if err != nil {
			t.Fatal(err)
		}
		lines, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			t.Fatal(err)
		}
		return strings.Join(lines, "\n")
	}
	for _, typed := range []string{"and", "andersson", "member 7 and"} {
		q, err := search.Parse(typed)
		if err != nil {
			t.Fatal(err)
		}
		args := pgx.NamedArgs{}
		if p := plan(q.Match("search_text", "word", args), args); !strings.Contains(p, "accounts_search_trgm_idx") {
			t.Errorf("a search for %q doesn't use accounts_search_trgm_idx:\n%s", typed, p)
		}
	}
	q, err := search.Parse("andersn")
	if err != nil {
		t.Fatal(err)
	}
	args := pgx.NamedArgs{}
	// As a list asks for them: with the threshold pinned.
	err = pgx.BeginFunc(ctx, d.App, func(tx pgx.Tx) error {
		cond, _, err := q.CloseMatch(ctx, tx, "search_text", "close", args)
		if err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `EXPLAIN SELECT id FROM accounts WHERE `+cond, args)
		if err != nil {
			return err
		}
		lines, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if p := strings.Join(lines, "\n"); err == nil && !strings.Contains(p, "accounts_search_trgm_idx") {
			t.Errorf("close matches for andersn don't use accounts_search_trgm_idx:\n%s", p)
		} else {
			t.Logf("close matches for andersn, pinned:\n%s", p)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

// What was typed is folded once a query, even under a generic plan, which
// pgx's cached statements come to use: an InitPlan, not a call of
// search_fold on each row's comparison (#432).
func TestTermIsFoldedOncePerQuery(t *testing.T) {
	pool := dbtest.Migrated(t).App
	q, err := search.Parse("anders")
	if err != nil {
		t.Fatal(err)
	}
	args := pgx.NamedArgs{}
	cond := q.Match("search_text", "word", args) + " AND " + q.Tier("search_text", "typed", args) + " < 4"
	// As a prepared statement's parameters.
	cond = strings.NewReplacer("@word_0", "$1", "@typed", "$2").Replace(cond)
	err = pgx.BeginFunc(t.Context(), pool, func(tx pgx.Tx) error {
		for _, stmt := range []string{
			"SET LOCAL plan_cache_mode = force_generic_plan",
			"PREPARE folded_once(text, text) AS SELECT id FROM accounts WHERE " + cond,
		} {
			if _, err := tx.Exec(t.Context(), stmt); err != nil {
				return fmt.Errorf("%s: %w", stmt, err)
			}
		}
		rows, err := tx.Query(t.Context(), "EXPLAIN (VERBOSE) EXECUTE folded_once('anders', 'anders')")
		if err != nil {
			return err
		}
		lines, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return err
		}
		plan := strings.Join(lines, "\n")
		// What's evaluated for each row: the scan's conditions and filter.
		perRow := false
		for _, line := range lines {
			if strings.Contains(line, "Cond:") || strings.Contains(line, "Filter:") {
				perRow = perRow || strings.Contains(line, "search_fold(")
			}
		}
		if perRow || !strings.Contains(plan, "InitPlan") {
			t.Errorf("the generic plan folds what was typed for each row:\n%s", plan)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
