package httpapi_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
)

// sender is a sender mailbox whose domain isn't in ASCII, but which
// Postgres's lower(), as Go's, folds to fabrikam.example.
const nonASCIISender = "lookout@FABRİKAM.example"

// TestNonASCIISenderSeedsNoAllowedDomain: a Mail connection whose sender
// mailbox's domain isn't in ASCII allows no domain, though it folds to
// one that is: neither the first save nor migration 00040 checks it only
// after lower-casing.
func TestNonASCIISenderSeedsNoAllowedDomain(t *testing.T) {
	parallel(t)
	o := newMasterListOrg(t)
	h := o.h
	secret := mailSecret
	req := mailSettings(&secret)
	req.SenderMailbox = nonASCIISender
	wantStatus(t, h.call(o.avery, http.MethodPut, "/api/v1/orgs/contoso/mail-connection", req), http.StatusOK)
	if s := h.extraSettings(o.avery); len(s.Domains) != 0 || s.AnyDomain || s.Version != 0 {
		t.Errorf("after the first Mail connection: %+v, want no domain", s)
	}

	// Migration 00040 seeds the same way.
	h.migrateTo(39)
	h.migrateToLatest()
	if s := h.extraSettings(o.avery); len(s.Domains) != 0 {
		t.Errorf("after migration 00040: %v, want no domain", s.Domains)
	}
	// An ASCII one, mixed case, is seeded lower-cased.
	h.migrateTo(39)
	h.exec(`UPDATE mail_connections SET sender_mailbox = 'Lookout@Fabrikam.Example'`)
	h.migrateToLatest()
	if s := h.extraSettings(o.avery); len(s.Domains) != 1 || s.Domains[0] != "fabrikam.example" {
		t.Errorf("after migration 00040 with an ASCII sender: %v, want fabrikam.example", s.Domains)
	}
}

// TestDigestCountsSkipNonASCIIDomains: an extra address saved before
// Lookout refused domains not in ASCII is left out of the digests' counts,
// as the Deliverer leaves it out, though its address_key folds to an
// allowed domain, and even with Any domain.
func TestDigestCountsSkipNonASCIIDomains(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	h.exec(`INSERT INTO team_extra_addresses (organization_id, team_id, address, address_key) VALUES ($1, $2, $3, 'it@fabrikam.example')`,
		o.orgID, o.payments.Id, "it@fabrİkam.example")
	h.exec(`INSERT INTO organization_digest_extra_addresses (organization_id, address, address_key) VALUES ($1, $2, 'leaders@fabrikam.example')`,
		o.orgID, "leaders@fabrİkam.example")
	h.exec(`INSERT INTO organization_digest_extra_schedule (organization_id) VALUES ($1)`, o.orgID)
	q := dbq.New(h.pool)
	for _, anyDomain := range []bool{false, true} {
		h.exec(`UPDATE organizations SET extra_address_any_domain = $2, extra_address_domains = '{contoso.example,fabrikam.example}' WHERE id = $1`,
			o.orgID, anyDomain)
		team, err := q.CountTeamDigestRecipients(t.Context(), dbq.CountTeamDigestRecipientsParams{OrganizationID: o.orgID, TeamID: o.payments.Id})
		if err != nil {
			t.Fatal(err)
		}
		if team.ExtraAddresses != 0 {
			t.Errorf("any domain %v: the Team digest counts %d extra addresses, want 0", anyDomain, team.ExtraAddresses)
		}
		org, err := q.ListOrganizationDigestExtraRecipients(t.Context(), dbq.ListOrganizationDigestExtraRecipientsParams{OrganizationID: o.orgID})
		if err != nil {
			t.Fatal(err)
		}
		if len(org) != 0 {
			t.Errorf("any domain %v: the Organization digest goes to %v, want none", anyDomain, org)
		}
	}
	// An ASCII one beside them is counted.
	h.exec(`INSERT INTO team_extra_addresses (organization_id, team_id, address, address_key) VALUES ($1, $2, 'ops@fabrikam.example', 'ops@fabrikam.example')`,
		o.orgID, o.payments.Id)
	if d := decode[api.TeamDigest](t, h.call(o.blake, http.MethodGet, teamDigestPath(o.payments.Id), nil)); d.ExtraAddresses != 1 {
		t.Errorf("the Team digest counts %d extra addresses, want 1", d.ExtraAddresses)
	}
}

// TestAllowedDomainsCheck: the database holds only lower-case ASCII
// domains in extra_address_domains: labels of letters, digits and hyphens,
// none starting or ending with one, joined by dots.
func TestAllowedDomainsCheck(t *testing.T) {
	parallel(t)
	o := newClaimsOrg(t)
	h := o.h
	set := func(domains []string) error {
		_, err := h.pool.Exec(t.Context(), `UPDATE organizations SET extra_address_domains = $2 WHERE id = $1`, o.orgID, domains)
		return err
	}
	for _, domains := range [][]string{
		{"a,b"}, {"."}, {"-"}, {"a..b"}, {"-a.example"}, {"a-.example"}, {".a"}, {"a."}, {"a b"}, {""},
		{"Contoso.example"}, {"ops@contoso.example"}, {"fabrİkam.example"}, {"contoso.example", "x..y"},
	} {
		if err := set(domains); err == nil || !strings.Contains(err.Error(), "organizations_extra_address_domains_check") {
			t.Errorf("%q: %v, want the check to refuse it", domains, err)
		}
	}
	for _, domains := range [][]string{
		{}, {"contoso.example"}, {"localhost"}, {"xn--bcher-kva.example", "eu-west.contoso.example", "a1.b2"},
	} {
		if err := set(domains); err != nil {
			t.Errorf("%q: %v", domains, err)
		}
	}
}
