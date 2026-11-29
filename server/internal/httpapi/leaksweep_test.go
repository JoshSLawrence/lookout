package httpapi_test

import (
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/JoshSLawrence/lookout-v3/server/internal/mail"
)

// leakSweep collects every place a credential could end up while a test
// runs, then searches all of them for the test's canary values: every row
// of every table in the database, River's jobs (their arguments, metadata
// and errors) included; every line Lookout logged, at every level; every
// HTTP response, headers included; every email, as sent; and any error
// the test saw. Each value is searched for as is and in the encodings a
// store might hold it in, so a value written to a bytea column shows up
// in the dump's hex as well.
type leakSweep struct {
	h *harness
	// texts are the captured places, by name, other than the database and
	// the harness's logs, which check reads itself.
	texts map[string]*strings.Builder
	// logs are log buffers besides the harness's, by name.
	logs map[string]*lockedBuffer
}

func newLeakSweep(h *harness) *leakSweep {
	return &leakSweep{h: h, texts: map[string]*strings.Builder{}, logs: map[string]*lockedBuffer{}}
}

// note adds text to the place called where.
func (s *leakSweep) note(where string, text ...string) {
	b := s.texts[where]
	if b == nil {
		b = &strings.Builder{}
		s.texts[where] = b
	}
	for _, t := range text {
		b.WriteString(t)
		b.WriteByte('\n')
	}
}

// keep adds a response, its status, headers and body, to the HTTP
// responses, and returns it.
func (s *leakSweep) keep(res *response) *response {
	var b strings.Builder
	fmt.Fprintf(&b, "%s %s -> %d\n", res.method, res.path, res.StatusCode)
	for k, vs := range res.Header {
		for _, v := range vs {
			fmt.Fprintf(&b, "%s: %s\n", k, v)
		}
	}
	b.Write(res.Body)
	s.note("the HTTP responses", b.String())
	return res
}

// err adds an error the test saw, as the job queue and logs would print
// it.
func (s *leakSweep) err(what string, err error) {
	if err != nil {
		s.note("the errors returned", fmt.Sprintf("%s: %v | %+v | %#v", what, err, err, err))
	}
}

// log adds a log buffer besides the harness's.
func (s *leakSweep) log(name string, buf *lockedBuffer) { s.logs[name] = buf }

// knownLeak is a leak a test expects, because it's a confirmed finding not
// yet fixed: the canary called value appears in the place called where.
// The sweep reports it as an expected failure instead of failing, and
// fails if it no longer happens, so the entry is removed once it's fixed.
type knownLeak struct {
	value, where string
	// reason says what leaks and why, and names the finding.
	reason string
}

// finding is one canary value found in one place, in one encoding.
type finding struct{ value, encoding, where string }

func (f finding) String() string {
	return fmt.Sprintf("canary %q (%s) appears in %s", f.value, f.encoding, f.where)
}

// encodings are the forms a value may be stored or printed in.
func encodings(v string) map[string]string {
	j, _ := json.Marshal(v)
	return map[string]string{
		"as is":       v,
		"hex":         hex.EncodeToString([]byte(v)),
		"base64":      base64.StdEncoding.EncodeToString([]byte(v)),
		"base64url":   base64.RawURLEncoding.EncodeToString([]byte(v)),
		"JSON string": strings.Trim(string(j), `"`),
		"URL-encoded": url.QueryEscape(v),
	}
}

// minCanaryLength keeps canaries long enough that a match isn't chance.
const minCanaryLength = 16

// places captures every place, by name.
func (s *leakSweep) places() map[string]string {
	s.h.t.Helper()
	out := dumpTables(s.h.t, s.ownerPool())
	out["Lookout's logs"] = s.h.logs.String()
	for name, buf := range s.logs {
		out[name] = buf.String()
	}
	var emails strings.Builder
	// Every email the Mailer was given, including those that failed.
	for _, sent := range s.h.mail.Attempted() {
		raw, err := mail.Compose(sent.Connection, sent.Message, time.Now())
		if err != nil {
			s.h.t.Fatalf("compose a sent email to sweep it: %v", err)
		}
		for _, part := range []string{sent.Message.To, sent.Message.Subject, sent.Message.Text, sent.Message.HTML, string(raw)} {
			emails.WriteString(part)
			emails.WriteByte('\n')
		}
	}
	out["the emails"] = emails.String()
	for name, b := range s.texts {
		out[name] = b.String()
	}
	return out
}

// inPart is how much of the start of a value the sweep looks for on its own,
// as graphtest.Leaked does: an answer may echo part of a value, which Lookout
// may keep, cut short or after a word of its own.
const inPart = 12

// find returns every place each value appears, in any encoding, or its first
// inPart characters do, in any encoding too: a bytea column's part comes out
// of the dump as hex. inPart is a multiple of 3, so a part's base64 is the
// start of its value's. Values may start alike, as a test's fixed values do,
// so the parts are looked for in each place with every value that's there
// whole, in every encoding, taken out: a part counts only where it isn't part
// of a whole value, which is found as itself.
func (s *leakSweep) find(values map[string]string) []finding {
	s.h.t.Helper()
	places := s.places()
	var wholes []string
	for _, name := range sortedKeys(values) {
		v := values[name]
		if len(v) < minCanaryLength {
			s.h.t.Fatalf("canary %q is %d characters: too short to search for", name, len(v))
		}
		for _, form := range encodings(v) {
			wholes = append(wholes, form)
		}
	}
	// The longest first, so that none is taken out in part.
	sort.Slice(wholes, func(i, j int) bool { return len(wholes[i]) > len(wholes[j]) })
	pairs := make([]string, 0, 2*len(wholes))
	for _, w := range wholes {
		pairs = append(pairs, w, "")
	}
	withoutWholes := strings.NewReplacer(pairs...)
	rest := map[string]string{}
	var out []finding
	for _, name := range sortedKeys(values) {
		v := values[name]
		encs := encodings(v)
		for _, where := range sortedKeys(places) {
			found := false
			for _, enc := range sortedKeys(encs) {
				if strings.Contains(places[where], encs[enc]) {
					out = append(out, finding{value: name, encoding: enc, where: where})
					found = true
					break
				}
			}
			if found {
				continue
			}
			r, ok := rest[where]
			if !ok {
				r = withoutWholes.Replace(places[where])
				rest[where] = r
			}
			parts := encodings(v[:inPart])
			for _, enc := range sortedKeys(parts) {
				if strings.Contains(r, parts[enc]) {
					out = append(out, finding{value: name, encoding: "in part, " + enc, where: where})
					break
				}
			}
		}
	}
	return out
}

// check fails the test for each place a value appears, apart from the
// known leaks, which it reports as expected failures. A known leak that
// no longer happens fails the test too, so its entry is removed.
func (s *leakSweep) check(values map[string]string, known ...knownLeak) {
	t := s.h.t
	t.Helper()
	r := s.evaluate(values, known)
	for _, f := range r.leaks {
		t.Errorf("leak: %s", f)
	}
	for _, e := range r.expected {
		t.Logf("expected failure (known leak): %s", e)
	}
	for _, k := range r.stale {
		t.Errorf("the known leak of canary %q in %s no longer happens: remove it from the test's known leaks (%s)", k.value, k.where, k.reason)
	}
}

// sweepResult is what a sweep found: leaks, known leaks that happened as
// expected, and known leaks that didn't happen.
type sweepResult struct {
	leaks    []finding
	expected []string
	stale    []knownLeak
}

func (s *leakSweep) evaluate(values map[string]string, known []knownLeak) sweepResult {
	s.h.t.Helper()
	var r sweepResult
	seen := make([]bool, len(known))
	for _, f := range s.find(values) {
		i := slices.IndexFunc(known, func(k knownLeak) bool { return k.value == f.value && k.where == f.where })
		if i < 0 {
			r.leaks = append(r.leaks, f)
			continue
		}
		seen[i] = true
		r.expected = append(r.expected, f.String()+": "+known[i].reason)
	}
	for i, k := range known {
		if !seen[i] {
			r.stale = append(r.stale, k)
		}
	}
	return r
}

func (s *leakSweep) ownerPool() *pgxpool.Pool {
	if s.h.db != nil {
		return s.h.db.Owner
	}
	return s.h.pool
}

// dumpTables returns every row of every table outside Postgres's own
// schemas, as JSON, by table. bytea columns come out as hex. It fails the
// test if any table can't be read, so no table is skipped silently.
func dumpTables(t *testing.T, pool *pgxpool.Pool) map[string]string {
	t.Helper()
	rows, err := pool.Query(t.Context(), `SELECT schemaname, tablename FROM pg_catalog.pg_tables
		WHERE schemaname NOT IN ('pg_catalog', 'information_schema') ORDER BY 1, 2`)
	if err != nil {
		t.Fatal(err)
	}
	type table struct{ schema, name string }
	tables, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (table, error) {
		var x table
		err := r.Scan(&x.schema, &x.name)
		return x, err
	})
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, x := range tables {
		var dump *string
		if err := pool.QueryRow(t.Context(), `SELECT jsonb_agg(x)::text FROM `+pgx.Identifier{x.schema, x.name}.Sanitize()+` x`).Scan(&dump); err != nil {
			t.Fatalf("dump %s.%s: %v", x.schema, x.name, err)
		}
		if dump != nil {
			out["table "+x.name] = *dump
		}
	}
	for _, want := range []string{"river_job", "entra_tenants", "mail_connections", "audit_entries"} {
		if _, ok := out["table "+want]; !ok && !slices.ContainsFunc(tables, func(x table) bool { return x.name == want }) {
			t.Fatalf("the dump has no table %s: it isn't reading every table", want)
		}
	}
	return out
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// leakProbeArgs is a River job that carries a canary, for the sweep's
// self-test.
type leakProbeArgs struct {
	Probe string `json:"probe"`
}

func (leakProbeArgs) Kind() string { return "leak_probe" }
