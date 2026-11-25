package httpapi_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbtest"
	"github.com/JoshSLawrence/lookout-v3/server/internal/httpapi"
)

// smallPool is a migrated test database's app role pool with only conns
// connections, so that downloads can exhaust it.
func smallPool(t *testing.T, conns int32) *pgxpool.Pool {
	t.Helper()
	cfg := dbtest.Migrated(t).App.Config().Copy()
	cfg.MaxConns = conns
	pool, err := pgxpool.NewWithConfig(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

// seedAuditEntries adds n system entries to orgID's audit log, from
// yesterday.
func seedAuditEntries(t *testing.T, pool *pgxpool.Pool, orgID uuid.UUID, n int) {
	t.Helper()
	if _, err := pool.Exec(t.Context(), `INSERT INTO audit_entries (organization_id, acting_role, action, target_type, target_id, created_at)
		SELECT $1, 'system', 'connection.rotated', 'entra_tenant', g::text, now() - interval '1 day'
		FROM generate_series(1, $2::int) g`, orgID, n); err != nil {
		t.Fatal(err)
	}
}

// download is the outcome of one download in TestAuditExportsDontStallTheAPI.
type download struct {
	status     int
	code       string
	retryAfter string
	err        error
}

// TestAuditExportsDontStallTheAPI runs many downloads at once against a
// small database pool. A download takes one connection, so they can't hold
// some connections while waiting for more and deadlock the pool, even with
// no cap on them; and with the API's cap, which turns the rest away with
// 429, other requests stay quick meanwhile.
func TestAuditExportsDontStallTheAPI(t *testing.T) {
	for _, tc := range []struct {
		name   string
		capped bool
	}{
		{"at the API's cap", true},
		{"uncapped", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const conns = 4
			pool := smallPool(t, conns)
			opts := harnessOptions{pool: pool}
			if !tc.capped {
				opts.auditExports = httpapi.NewAuditExportLimiter(4 * 1000)
			}
			h := newHarness(t, opts)
			avery := h.signedIn("operator")
			org := h.createOrg(avery, "Contoso", "contoso")
			seedAuditEntries(t, pool, org.Id, 5000)

			// A client that gives up, so a deadlocked pool fails the test
			// rather than hanging it.
			client := &http.Client{Jar: avery.Jar, Transport: avery.Transport, Timeout: 30 * time.Second}
			const downloads = 40
			results := make([]download, downloads)
			var wg sync.WaitGroup
			for i := range downloads {
				wg.Go(func() {
					results[i] = get(t.Context(), client, h.base+exportPath("contoso", url.Values{"format": {"csv"}}))
				})
			}

			// Meanwhile, other requests are answered promptly.
			for range 10 {
				began := time.Now()
				res := h.get(avery.Client, "/api/v1/me")
				if res.StatusCode >= http.StatusInternalServerError {
					// The response doesn't say why, but the log does.
					t.Logf("GET /api/v1/me failed after %s; the API's errors:\n%s", time.Since(began), loggedErrors(h))
				}
				wantStatus(t, res, http.StatusOK)
				if took := time.Since(began); tc.capped && took > 2*time.Second {
					t.Errorf("GET /api/v1/me took %s while downloads ran", took)
				}
			}
			wg.Wait()

			made := 0
			for i, r := range results {
				switch {
				case r.err != nil:
					t.Errorf("download %d failed: %v", i, r.err)
				case r.status == http.StatusOK:
					made++
				case tc.capped && r.status == http.StatusTooManyRequests:
					if r.code != "audit_export_busy" || r.retryAfter != "5" {
						t.Errorf("download %d: 429 with code %q and Retry-After %q", i, r.code, r.retryAfter)
					}
				default:
					t.Errorf("download %d: status %d", i, r.status)
				}
			}
			if made == 0 {
				t.Error("no download was made")
			}
			if !tc.capped && made != downloads {
				t.Errorf("%d of %d uncapped downloads were made", made, downloads)
			}
			if n := exportsRecorded(t, h, "contoso"); n != made {
				t.Errorf("%d downloads audited, want %d", n, made)
			}
		})
	}
}

// loggedErrors are the errors the API has logged.
func loggedErrors(h *harness) string {
	var out []string
	for line := range strings.Lines(h.logs.String()) {
		if strings.Contains(line, `"level":"ERROR"`) {
			out = append(out, line)
		}
	}
	return strings.Join(out, "")
}

// get downloads target with c, reading the whole body.
func get(ctx context.Context, c *http.Client, target string) download {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return download{err: err}
	}
	res, err := c.Do(req)
	if err != nil {
		return download{err: err}
	}
	defer func() { _ = res.Body.Close() }()
	body, err := io.ReadAll(res.Body)
	if err != nil {
		return download{err: err}
	}
	d := download{status: res.StatusCode, retryAfter: res.Header.Get("Retry-After")}
	if res.StatusCode != http.StatusOK {
		var e api.Error
		if err := json.Unmarshal(body, &e); err != nil {
			return download{err: err}
		}
		d.code = e.Code
	}
	return d
}

// TestAuditExportBusy checks the answer while every download slot is
// taken: 429, with how long to wait, and nothing audited.
func TestAuditExportBusy(t *testing.T) {
	parallel(t)
	limiter := httpapi.NewAuditExportLimiter(8)
	h := newHarness(t, harnessOptions{auditExports: limiter})
	avery := h.signedIn("operator")
	h.createOrg(avery, "Contoso", "contoso")
	blake := h.join(avery, "contoso", "member")
	path := exportPath("contoso", url.Values{"format": {"json"}})

	release := limiter.Hold()
	res := h.get(avery.Client, path)
	wantError(t, res, http.StatusTooManyRequests, "audit_export_busy")
	if got := res.Header.Get("Retry-After"); got != "5" {
		t.Errorf("Retry-After %q, want 5", got)
	}
	if n := exportsRecorded(t, h, "contoso"); n != 0 {
		t.Errorf("%d downloads turned away were audited", n)
	}
	// Someone who may not download learns that, not that it's busy.
	wantError(t, h.get(blake.Client, path), http.StatusForbidden, "organization_admin_required")

	release()
	wantStatus(t, h.get(avery.Client, path), http.StatusOK)
}
