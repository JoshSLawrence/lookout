package audit_test

import (
	"context"
	"slices"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/JoshSLawrence/lookout-v3/server/internal/audit"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbtest"
)

// objectsScene is two Organizations, each with an Account that's its
// member and a Team, and the first with a Mail connection.
type objectsScene struct {
	pool              *pgxpool.Pool
	org, other        uuid.UUID
	member, outsider  uuid.UUID
	team, otherTeam   uuid.UUID
	alsoTeam          uuid.UUID
	gone, goneAccount uuid.UUID
}

func newObjectsScene(t *testing.T, d *dbtest.DB) *objectsScene {
	t.Helper()
	s := &objectsScene{
		pool: d.Owner, org: uuid.New(), other: uuid.New(), member: uuid.New(), outsider: uuid.New(),
		team: uuid.New(), otherTeam: uuid.New(), alsoTeam: uuid.New(), gone: uuid.New(), goneAccount: uuid.New(),
	}
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := d.Owner.Exec(t.Context(), sql, args...); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	for _, a := range []uuid.UUID{s.member, s.outsider, s.goneAccount} {
		exec(`INSERT INTO accounts (id, entra_tenant_id, entra_object_id, display_name) VALUES ($1, $2, $3, 'Someone')`, a, uuid.New(), uuid.New())
	}
	exec(`INSERT INTO organizations (id, slug, name, created_by) VALUES ($1, 'contoso', 'Contoso', $3), ($2, 'fabrikam', 'Fabrikam', $3)`,
		s.org, s.other, s.member)
	exec(`INSERT INTO organization_members (organization_id, account_id, role) VALUES ($1, $3, 'member'), ($2, $4, 'member')`,
		s.org, s.other, s.member, s.outsider)
	// A Team keeps a Team owner from the moment it's created, so both go in
	// at once.
	err := pgx.BeginFunc(t.Context(), d.Owner, func(tx pgx.Tx) error {
		for _, team := range []struct{ id, org, owner uuid.UUID }{
			{s.team, s.org, s.member}, {s.alsoTeam, s.org, s.member}, {s.otherTeam, s.other, s.outsider},
		} {
			if _, err := tx.Exec(t.Context(), `INSERT INTO teams (id, organization_id, name, created_by) VALUES ($1, $2, $3, $4)`,
				team.id, team.org, "Team "+team.id.String()[:8], team.owner); err != nil {
				return err
			}
			if _, err := tx.Exec(t.Context(), `INSERT INTO team_members (team_id, organization_id, account_id, role) VALUES ($1, $2, $3, 'owner')`,
				team.id, team.org, team.owner); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	exec(`INSERT INTO mail_connections (organization_id, tenant_id, client_id, sender_mailbox, client_secret_ciphertext, client_secret_key_version, updated_by)
		VALUES ($1, $2, $3, 'lookout@contoso.example', '\x01', 1, $4)`, s.org, uuid.New(), uuid.New(), s.member)
	return s
}

// record writes an entry to org's audit log.
func (s *objectsScene) record(t *testing.T, org uuid.UUID, e audit.Entry) {
	t.Helper()
	e.Organization = &org
	if e.Actor.Role == "" {
		e.Actor = audit.System()
	}
	if err := audit.Record(t.Context(), dbq.New(s.pool), e); err != nil {
		t.Fatal(err)
	}
}

// withoutOrganization is p's objects but the Organization's settings,
// which an Organization admin's every page offers.
func withoutOrganization(p audit.Page) []audit.Object {
	return slices.DeleteFunc(slices.Clone(p.Objects), func(o audit.Object) bool { return o.Type == audit.TargetOrganization })
}

func objectIDs(p audit.Page, typ string) []string {
	var out []string
	for _, o := range p.Objects {
		if o.Type == typ {
			out = append(out, o.ID)
		}
	}
	return out
}

// A page's objects are those its entries name, by target, related object
// or details at any depth, that exist in its own Organization and that the
// reader may open: every kind for an Organization admin, and app
// registrations, Rotation bindings and Teams for anyone else. A detail the
// reader isn't sent is never resolved.
func TestPageObjects(t *testing.T) {
	d := dbtest.Migrated(t)
	s := newObjectsScene(t, d)
	ctx := t.Context()

	team, related := s.team, s.alsoTeam
	// The Team by its target.
	s.record(t, s.org, audit.Entry{Action: audit.TeamCreated, TargetType: audit.TargetTeam, TargetID: team.String(),
		Related: audit.ForTeam(team), Details: map[string]any{"team": "Payments"}})
	// A Team deleted since, and another Organization's, by target.
	s.record(t, s.org, audit.Entry{Action: audit.TeamDeleted, TargetType: audit.TargetTeam, TargetID: s.gone.String(),
		Related: audit.ForTeam(s.gone)})
	s.record(t, s.org, audit.Entry{Action: audit.TeamDeleted, TargetType: audit.TargetTeam, TargetID: s.otherTeam.String(),
		Related: audit.ForTeam(s.otherTeam)})
	// Members by details, a change's from and to, inside another object:
	// one a member, one that never was, and another Organization's.
	s.record(t, s.org, audit.Entry{
		Action: audit.TeamOwnershipTransferred, TargetType: audit.TargetTeam, TargetID: team.String(),
		Related: audit.ForTeam(team),
		Details: map[string]any{
			"from":     map[string]any{"accountId": s.member.String()},
			"to":       map[string]any{"accountId": s.goneAccount.String()},
			"replaced": []any{map[string]any{"accountId": map[string]any{"from": s.outsider.String(), "to": "not an ID"}}},
		},
	})
	// The other Team by its related field, and the Mail connection.
	s.record(t, s.org, audit.Entry{Action: audit.TeamDigestSent, TargetType: audit.TargetTeam, TargetID: "digest",
		Related: audit.ForTeam(related)})
	s.record(t, s.org, audit.Entry{Action: audit.MailConnectionUpdated, TargetType: audit.TargetMailConnection, TargetID: s.org.String(),
		Related: audit.ForEntraTenant(uuid.New())})
	// The other Organization's own entry naming the Team, which isn't its.
	s.record(t, s.other, audit.Entry{Action: audit.TeamCreated, TargetType: audit.TargetTeam, TargetID: team.String(),
		Related: audit.ForTeam(team)})

	read := func(t *testing.T, org uuid.UUID, f audit.Filter) audit.Page {
		t.Helper()
		p, err := audit.ListOrganization(ctx, d.App, org, f, 0, audit.MaxPageSize)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	sorted := func(ids ...uuid.UUID) []string {
		out := make([]string, len(ids))
		for i, id := range ids {
			out[i] = id.String()
		}
		slices.Sort(out)
		return out
	}

	admin := read(t, s.org, audit.Filter{AdminDetails: true})
	// With the Organization's settings, on every page of an Organization
	// admin's (TestPageObjectsOfferTheOrganization).
	want := []audit.Object{
		{Type: audit.TargetAccount, ID: s.member.String()}, {Type: audit.TargetMailConnection, ID: s.org.String()},
		{Type: audit.TargetOrganization, ID: s.org.String()},
	}
	for _, id := range sorted(team, related) {
		want = append(want, audit.Object{Type: audit.TargetTeam, ID: id})
	}
	// A Team named names its settings too.
	for _, id := range sorted(team, related) {
		want = append(want, audit.Object{Type: audit.ObjectTeamSettings, ID: id})
	}
	if !slices.Equal(admin.Objects, want) {
		t.Errorf("an Organization admin's objects are %v, want %v", admin.Objects, want)
	}

	// Anyone else gets the Teams, and not the member or the Mail
	// connection, whose pages are Organization admins'.
	member := read(t, s.org, audit.Filter{})
	if got := member.Objects; len(got) != 2 || !slices.Equal(objectIDs(member, audit.TargetTeam), sorted(team, related)) {
		t.Errorf("a member's objects are %v, want only the Teams %v", got, sorted(team, related))
	}

	// What the reader isn't sent isn't resolved: the related Team, left out
	// of the entry's details, is still named by its field, so name it only
	// in details this time.
	s.record(t, s.org, audit.Entry{Action: audit.KeyVaultShared, TargetType: audit.TargetKeyVault, TargetID: uuid.NewString(),
		Details: map[string]any{"teamId": s.alsoTeam.String()}})
	f := audit.Filter{Action: audit.KeyVaultShared, AdminDetails: true}
	if got := objectIDs(read(t, s.org, f), audit.TargetTeam); !slices.Equal(got, sorted(related)) {
		t.Fatalf("the Team the details name: %v, want %v", got, sorted(related))
	}
	f.WithoutDetails = map[audit.Action][]string{audit.KeyVaultShared: {"teamId"}}
	if got := withoutOrganization(read(t, s.org, f)); len(got) != 0 {
		t.Errorf("objects %v, from a detail the reader isn't sent", got)
	}

	// The other Organization's page names its own Team, by the same ID as
	// ours, and not ours.
	if got := withoutOrganization(read(t, s.other, audit.Filter{AdminDetails: true})); len(got) != 0 {
		t.Errorf("the other Organization's objects are %v, want none: the Team it names isn't its", got)
	}
}

// queryCounter counts the queries a pool runs.
type queryCounter struct{ n atomic.Int64 }

func (c *queryCounter) TraceQueryStart(ctx context.Context, _ *pgx.Conn, _ pgx.TraceQueryStartData) context.Context {
	c.n.Add(1)
	return ctx
}

func (c *queryCounter) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

// A full page costs one query for its entries and one for its objects,
// however many objects of however many kinds it names, the reader's Teams
// included, and a page that names none, only the first.
func TestPageObjectsTakeOneQuery(t *testing.T) {
	d := dbtest.Migrated(t)
	s := newObjectsScene(t, d)
	for i := range audit.MaxPageSize {
		// Each names one of every kind, all different, and some exist.
		s.record(t, s.org, audit.Entry{
			Action: audit.KeyVaultConnectionChanged, TargetType: audit.TargetKeyVault, TargetID: uuid.NewString(),
			Related: audit.ForAppRegistration(uuid.New(), uuid.New(), new(uuid.New())),
			Details: map[string]any{
				"accountId": s.member.String(), "teamId": s.team.String(), "bindingId": uuid.NewString(),
				"keyVaultConnectionId": map[string]any{"from": uuid.NewString(), "to": uuid.NewString()},
				"keyId":                uuid.NewString(), "keyIds": []any{uuid.NewString(), uuid.NewString()},
				"extraAddressId": uuid.NewString(), "membershipRequestId": uuid.NewString(),
				"n": i,
			},
		})
		// And the kinds named by target, by an Account.
		for _, typ := range []string{audit.TargetClaimRequest, audit.TargetInvitation, audit.TargetSubscription, audit.TargetBulkAction, audit.TargetOrganization} {
			id := uuid.NewString()
			if typ == audit.TargetOrganization {
				id = s.org.String()
			}
			s.record(t, s.org, audit.Entry{Action: audit.InvitationSent, TargetType: typ, TargetID: id,
				Actor: audit.Account(s.member, audit.RoleOrganizationAdmin)})
		}
		s.record(t, s.org, audit.Entry{Action: audit.MailConnectionUpdated, TargetType: audit.TargetMailConnection, TargetID: s.org.String(),
			Related: audit.ForEntraTenant(uuid.New())})
	}
	// An entry that names nothing with a place.
	s.record(t, s.other, audit.Entry{Action: audit.InvitationSent, TargetType: "perf", TargetID: uuid.NewString()})

	cfg := d.App.Config().Copy()
	counter := &queryCounter{}
	cfg.ConnConfig.Tracer = counter
	pool, err := pgxpool.NewWithConfig(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)

	for _, tc := range []struct {
		name    string
		org     uuid.UUID
		f       audit.Filter
		queries int64
		objects bool
	}{
		{"an Organization admin's full page", s.org, audit.Filter{AdminDetails: true, Reader: s.member}, 2, true},
		{"a member's full page", s.org, audit.Filter{Reader: s.member}, 2, true},
		{"a page that names nothing with a page", s.other, audit.Filter{AdminDetails: true}, 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			counter.n.Store(0)
			p, err := audit.ListOrganization(t.Context(), pool, tc.org, tc.f, 0, audit.MaxPageSize)
			if err != nil {
				t.Fatal(err)
			}
			if got := counter.n.Load(); got != tc.queries {
				t.Errorf("%d entries took %d queries, want %d", len(p.Entries), got, tc.queries)
			}
			if tc.objects && (len(p.Entries) != audit.MaxPageSize || len(p.Objects) == 0) {
				t.Errorf("%d entries and %d objects, want a full page that names some", len(p.Entries), len(p.Objects))
			}
		})
	}
}

// Every kind of object is offered when it's in the reader's Organization,
// by its own type, as the API names it, and not when it's another
// Organization's, or gone. Each is named the way its entries name it: by
// target, by a detail, and a client secret by its key ID beside its app
// registration.
func TestPageObjectsOfEveryKind(t *testing.T) {
	d := dbtest.Migrated(t)
	ctx := t.Context()
	ours, theirs, quiet := uuid.New(), uuid.New(), uuid.New()
	insertOrganization(t, d.Owner, ours, "contoso")
	insertOrganization(t, d.Owner, theirs, "fabrikam")
	// An Organization with no Mail connection, whose own is gone.
	insertOrganization(t, d.Owner, quiet, "tailspin")
	our, their := newObjectRows(1), newObjectRows(1)
	insertObjectRows(t, d.Owner, ours, our)
	insertObjectRows(t, d.Owner, theirs, their)
	// The reader, whose Subscriptions they are, and who's on every Team.
	reader := our.members[0]
	// Kinds named by the same ID as another.
	sameID := map[string]string{
		"team": "team", "team_settings": "team", "mail_connection": "organization", "organization": "organization",
	}

	byTarget := func(typ string) func(id uuid.UUID) audit.Entry {
		return func(id uuid.UUID) audit.Entry { return audit.Entry{TargetType: typ, TargetID: id.String()} }
	}
	byDetail := func(key string) func(id uuid.UUID) audit.Entry {
		return func(id uuid.UUID) audit.Entry {
			return audit.Entry{TargetType: "perf", TargetID: "1", Details: map[string]any{key: id.String()}}
		}
	}
	type kindCase struct {
		// typ is the type as the API names it: AuditObject's.
		typ                string
		ours, theirs, gone uuid.UUID
		entry              func(id uuid.UUID) audit.Entry
	}
	cases := []kindCase{
		{"app_registration", our.apps[0], their.apps[0], uuid.New(), byTarget(audit.TargetAppRegistration)},
		{"rotation_binding", our.bindings[0], their.bindings[0], uuid.New(), byTarget(audit.TargetRotationBinding)},
		{"team", our.teams[0], their.teams[0], uuid.New(), byTarget(audit.TargetTeam)},
		{"account", our.members[0], their.members[0], uuid.New(), byTarget(audit.TargetAccount)},
		{"entra_tenant", our.tenants[0], their.tenants[0], uuid.New(), byTarget(audit.TargetEntraTenant)},
		{"key_vault_connection", our.kvConnections[0], their.kvConnections[0], uuid.New(), byTarget(audit.TargetKeyVaultConnection)},
		{"key_vault", our.vaults[0], their.vaults[0], uuid.New(), byTarget(audit.TargetKeyVault)},
		// The Mail connection's ID is its Organization's.
		{"mail_connection", ours, theirs, quiet, byTarget(audit.TargetMailConnection)},
		// A client secret by its key ID, beside its app registration's ID,
		// as in a Note's entry or a Subscription's; the neighbour's beside
		// its own app registration's.
		{"client_secret", our.secrets[0], their.secrets[0], uuid.New(), func(id uuid.UUID) audit.Entry {
			app := our.apps[0]
			if id == their.secrets[0] {
				app = their.apps[0]
			}
			return audit.Entry{TargetType: "perf", TargetID: "1", Details: map[string]any{
				"clientSecret": map[string]any{"appRegistrationId": app.String(), "keyId": id.String()},
			}}
		}},
		{"claim_request", our.claims[0], their.claims[0], uuid.New(), byTarget(audit.TargetClaimRequest)},
		{"transfer_request", our.transfers[0], their.transfers[0], uuid.New(), byTarget(audit.TargetTransferRequest)},
		{"membership_request", our.memberships[0], their.memberships[0], uuid.New(), byTarget(audit.TargetMembershipRequest)},
		{"invitation", our.invitations[0], their.invitations[0], uuid.New(), byTarget(audit.TargetInvitation)},
		{"extra_address", our.teamExtras[0], their.teamExtras[0], uuid.New(), byDetail("extraAddressId")},
		// The Organization digest's extra addresses are the same kind.
		{"extra_address", our.orgExtras[0], their.orgExtras[0], uuid.New(), byDetail("extraAddressId")},
		// So are Organization admin email's.
		{"extra_address", our.adminExtras[0], their.adminExtras[0], uuid.New(), byDetail("extraAddressId")},
		// A Team's settings are named by the Team.
		{"team_settings", our.teams[0], their.teams[0], uuid.New(), byDetail("teamId")},
		{"subscription", our.subscriptions[0], their.subscriptions[0], uuid.New(), byTarget(audit.TargetSubscription)},
		// A bulk action, which the reader prepared; one purged is gone.
		{"bulk_action", our.bulkActions[0], their.bulkActions[0], uuid.New(), byTarget(audit.TargetBulkAction)},
	}
	// Every kind has a case, but the Organization's settings, which
	// TestPageObjectsOfferTheOrganization covers.
	for _, typ := range audit.ObjectTypes {
		if typ != audit.TargetOrganization && !slices.ContainsFunc(cases, func(c kindCase) bool { return c.typ == typ }) {
			t.Errorf("no case for %s", typ)
		}
	}
	for _, tc := range cases {
		t.Run(tc.typ, func(t *testing.T) {
			// Each Organization's audit log names all three.
			for _, org := range []uuid.UUID{ours, quiet} {
				for _, id := range []uuid.UUID{tc.ours, tc.theirs, tc.gone} {
					e := tc.entry(id)
					e.Organization, e.Actor, e.Action = &org, audit.System(), audit.InvitationSent
					if err := audit.Record(ctx, dbq.New(d.Owner), e); err != nil {
						t.Fatal(err)
					}
				}
			}
			read := func(org uuid.UUID) []audit.Object {
				t.Helper()
				p, err := audit.ListOrganization(ctx, d.App, org,
					audit.Filter{Action: audit.InvitationSent, AdminDetails: true, Reader: reader}, 0, audit.MaxPageSize)
				if err != nil {
					t.Fatal(err)
				}
				var got []audit.Object
				for _, o := range p.Objects {
					// A Team is offered with its settings, and the Mail
					// connection with the Organization's settings, by the same
					// ID, which their own cases check.
					if o.Type != tc.typ && sameID[o.Type] == sameID[tc.typ] && sameID[o.Type] != "" {
						continue
					}
					if o.ID == tc.ours.String() || o.ID == tc.theirs.String() || o.ID == tc.gone.String() {
						got = append(got, o)
					}
				}
				return got
			}
			if got, want := read(ours), []audit.Object{{Type: tc.typ, ID: tc.ours.String()}}; !slices.Equal(got, want) {
				t.Errorf("our page offers %v, want only our own %v", got, want)
			}
			// Tailspin has none of them: not ours, not theirs, and not its own
			// Mail connection, which it doesn't have.
			if got := read(quiet); len(got) != 0 {
				t.Errorf("an Organization with none of them is offered %v", got)
			}
		})
	}
}

// An Organization admin is offered the Organization's settings, by its ID,
// on any page with an entry, as sentences name them in words alone ("the
// Organization defaults"); anyone else never is, and an empty page offers
// nothing.
func TestPageObjectsOfferTheOrganization(t *testing.T) {
	d := dbtest.Migrated(t)
	ctx := t.Context()
	org, quiet := uuid.New(), uuid.New()
	insertOrganization(t, d.Owner, org, "contoso")
	insertOrganization(t, d.Owner, quiet, "tailspin")
	if err := audit.Record(ctx, dbq.New(d.Owner), audit.Entry{
		Organization: &org, Actor: audit.System(), Action: audit.OrphanHandlingChanged,
		TargetType: audit.TargetOrganization, TargetID: org.String(),
	}); err != nil {
		t.Fatal(err)
	}
	read := func(org uuid.UUID, f audit.Filter) []audit.Object {
		t.Helper()
		p, err := audit.ListOrganization(ctx, d.App, org, f, 0, audit.MaxPageSize)
		if err != nil {
			t.Fatal(err)
		}
		return p.Objects
	}
	if got, want := read(org, audit.Filter{AdminDetails: true}), []audit.Object{{Type: "organization", ID: org.String()}}; !slices.Equal(got, want) {
		t.Errorf("an Organization admin is offered %v, want %v", got, want)
	}
	if got := read(org, audit.Filter{}); len(got) != 0 {
		t.Errorf("a member is offered %v, want nothing", got)
	}
	if got := read(quiet, audit.Filter{AdminDetails: true}); len(got) != 0 {
		t.Errorf("an empty page offers %v, want nothing", got)
	}
}

// A page's objects come from its entries as they're sent: a detail left out
// for the reader is never resolved, even of a kind they may open. Here an
// Organization admin's filter leaves out what only a Team's members see
// (TeamDetailsSeenBy), which no real reader has, so that only the order of
// the two keeps the vault out.
func TestPageObjectsResolveOnlyWhatIsSent(t *testing.T) {
	d := dbtest.Migrated(t)
	ctx := t.Context()
	org := uuid.New()
	insertOrganization(t, d.Owner, org, "contoso")
	rows := newObjectRows(1)
	insertObjectRows(t, d.Owner, org, rows)
	vault := rows.vaults[0]
	if err := audit.Record(ctx, dbq.New(d.Owner), audit.Entry{
		Organization: &org, Actor: audit.System(), Action: audit.BindingCreated,
		TargetType: audit.TargetRotationBinding, TargetID: rows.bindings[0].String(),
		Related: audit.ForAppRegistration(rows.apps[0], rows.tenants[0], &rows.teams[0]),
		Details: map[string]any{"registeredVaultId": vault.String(), "registeredVault": "Vault 1"},
	}); err != nil {
		t.Fatal(err)
	}
	offered := func(f audit.Filter) bool {
		t.Helper()
		f.Action, f.AdminDetails = audit.BindingCreated, true
		p, err := audit.ListOrganization(ctx, d.App, org, f, 0, audit.MaxPageSize)
		if err != nil {
			t.Fatal(err)
		}
		return slices.Contains(p.Objects, audit.Object{Type: audit.TargetKeyVault, ID: vault.String()})
	}
	if !offered(audit.Filter{}) {
		t.Fatal("the binding's Registered vault isn't offered when it's sent")
	}
	// A viewer on another Team isn't sent the vault, so isn't offered it.
	if offered(audit.Filter{TeamDetailsSeenBy: &audit.Viewer{Account: rows.members[0], Teams: []uuid.UUID{uuid.New()}}}) {
		t.Error("the binding's Registered vault is offered though its ID was left out of the entry")
	}
}

// A deleted Team's claim and Membership requests are kept, with no Team,
// and the Requests list still shows them, by the Team's name: they're
// offered to an Organization admin and to their requester, and the Team
// isn't, so the web links them without its filter.
func TestPageObjectsOfferADeletedTeamsRequests(t *testing.T) {
	d := dbtest.Migrated(t)
	ctx := t.Context()
	org := uuid.New()
	insertOrganization(t, d.Owner, org, "contoso")
	rows := newObjectRows(2)
	insertObjectRows(t, d.Owner, org, rows)
	// The first member made every request; the second is a member on no
	// Team, who reads as an Organization admin.
	requester, admin := rows.members[0], rows.members[1]
	gone := rows.teams[0]
	// Deleting the Team sets its requests' Team to none (migrations 00013
	// and 00027), and takes its Team members with it.
	if _, err := d.Owner.Exec(ctx, `DELETE FROM teams WHERE id = $1`, gone); err != nil {
		t.Fatal(err)
	}
	var left int
	if err := d.Owner.QueryRow(ctx, `SELECT count(*) FROM claim_requests WHERE id = $1 AND team_id IS NULL`,
		rows.claims[0]).Scan(&left); err != nil || left != 1 {
		t.Fatalf("the deleted Team's claim request isn't kept with no Team: %d, %v", left, err)
	}
	for _, e := range []audit.Entry{
		{TargetType: audit.TargetClaimRequest, TargetID: rows.claims[0].String(), Related: audit.ForTeam(gone)},
		{TargetType: audit.TargetMembershipRequest, TargetID: rows.memberships[0].String(), Related: audit.ForTeam(gone)},
	} {
		e.Organization, e.Action, e.Actor = &org, audit.InvitationSent, audit.System()
		if err := audit.Record(ctx, dbq.New(d.Owner), e); err != nil {
			t.Fatal(err)
		}
	}
	for name, f := range map[string]audit.Filter{
		"an Organization admin": {AdminDetails: true, Reader: admin},
		"their requester":       {Reader: requester},
	} {
		t.Run(name, func(t *testing.T) {
			f.Action = audit.InvitationSent
			p, err := audit.ListOrganization(ctx, d.App, org, f, 0, audit.MaxPageSize)
			if err != nil {
				t.Fatal(err)
			}
			got := map[string][]string{}
			for _, o := range p.Objects {
				got[o.Type] = append(got[o.Type], o.ID)
			}
			if want := []string{rows.claims[0].String()}; !slices.Equal(got["claim_request"], want) {
				t.Errorf("claim_request: offered %v, want %v", got["claim_request"], want)
			}
			if want := []string{rows.memberships[0].String()}; !slices.Equal(got["membership_request"], want) {
				t.Errorf("membership_request: offered %v, want %v", got["membership_request"], want)
			}
			if len(got["team"]) != 0 || len(got["team_settings"]) != 0 {
				t.Errorf("the deleted Team is offered: %v", got)
			}
		})
	}
}

// The kinds whose reader depends on the object are offered as the
// Requests list, a Team's tabs and the Notifications page show them: to a
// member who isn't an Organization admin, a claim request of one of their
// Teams, or their own; a Transfer request from or to one of their Teams, or
// their own; a Membership request to join a Team they own, or
// their own; the settings of their own Teams, and not another's; the extra
// addresses of the Teams they own; and their own Subscription. Never an
// Invitation, the Organization's settings, its digest's extra addresses or
// a member's page. An Organization admin is offered every one of them but
// another member's Subscription.
func TestPageObjectsFollowTheReader(t *testing.T) {
	d := dbtest.Migrated(t)
	ctx := t.Context()
	org := uuid.New()
	insertOrganization(t, d.Owner, org, "contoso")
	rows := newObjectRows(3)
	insertObjectRows(t, d.Owner, org, rows)
	// The first member owns every Team, made every request and has every
	// Subscription; reader and admin are the other two.
	owner, reader, admin := rows.members[0], rows.members[1], rows.members[2]
	onTeam, owned, otherTeam := rows.teams[0], rows.teams[1], rows.teams[2]
	readerClaim, readerRequest, readerSubscription, adminSubscription := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	readerBulkAction := uuid.New()
	readerTransfer, toReaderTeam := uuid.New(), uuid.New()
	for _, step := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO team_members (team_id, organization_id, account_id, role) VALUES ($1, $3, $4, 'member'), ($2, $3, $4, 'owner')`,
			[]any{onTeam, owned, org, reader}},
		// The reader's own requests, for the Team they're not on, one
		// decided since.
		{`INSERT INTO claim_requests (id, organization_id, app_registration_id, team_id, team_name, requested_by, justification,
				status, decided_at)
			VALUES ($1, $2, $3, $4, 'Other', $5, 'Mine', 'denied', now())`, []any{readerClaim, org, rows.apps[2], otherTeam, reader}},
		{`INSERT INTO membership_requests (id, organization_id, team_id, team_name, requested_by) VALUES ($1, $2, $3, 'Other', $4)`,
			[]any{readerRequest, org, otherTeam, reader}},
		// A Transfer request they sent, from the Team they're not on, and
		// one from that Team to the Team they're on.
		{`INSERT INTO transfer_requests (id, organization_id, app_registration_id, from_team_id, from_team_name, to_team_id,
				to_team_name, requested_by, status, decided_at)
			VALUES ($1, $3, $4, $5, 'Other', NULL, 'Elsewhere', $6, 'cancelled', now()),
				($2, $3, $4, $5, 'Other', $7, 'Ours', $8, 'declined', now())`,
			[]any{readerTransfer, toReaderTeam, org, rows.apps[2], otherTeam, reader, onTeam, owner}},
		{`INSERT INTO subscriptions (id, organization_id, account_id, event_kinds) VALUES ($1, $3, $4, ARRAY['rotated']), ($2, $3, $5, ARRAY['rotated'])`,
			[]any{readerSubscription, adminSubscription, org, reader, admin}},
		{`INSERT INTO bulk_actions (id, organization_id, account_id, action, selection, expired_before, status, started_at, ended_at)
			VALUES ($1, $2, $3, 'app_registrations.clean_up_expired', '{}', now(), 'finished', now(), now())`,
			[]any{readerBulkAction, org, reader}},
	} {
		if _, err := d.Owner.Exec(ctx, step.sql, step.args...); err != nil {
			t.Fatalf("%s: %v", step.sql, err)
		}
	}

	record := func(e audit.Entry) {
		t.Helper()
		e.Organization, e.Action = &org, audit.InvitationSent
		if e.Actor.Role == "" {
			e.Actor = audit.System()
		}
		if err := audit.Record(ctx, dbq.New(d.Owner), e); err != nil {
			t.Fatal(err)
		}
	}
	targets := map[string][]uuid.UUID{
		audit.TargetClaimRequest:      append(slices.Clone(rows.claims), readerClaim),
		audit.TargetTransferRequest:   append(slices.Clone(rows.transfers), readerTransfer, toReaderTeam),
		audit.TargetMembershipRequest: append(slices.Clone(rows.memberships), readerRequest),
		audit.TargetSubscription:      append(slices.Clone(rows.subscriptions), readerSubscription, adminSubscription),
		audit.TargetInvitation:        rows.invitations,
		audit.TargetBulkAction:        append(slices.Clone(rows.bulkActions), readerBulkAction),
		audit.TargetOrganization:      {org},
	}
	for typ, ids := range targets {
		for _, id := range ids {
			record(audit.Entry{TargetType: typ, TargetID: id.String()})
		}
	}
	for _, id := range slices.Concat(rows.teamExtras, rows.orgExtras, rows.adminExtras) {
		record(audit.Entry{TargetType: "perf", TargetID: "1", Details: map[string]any{"extraAddressId": id.String()}})
	}
	for _, team := range rows.teams {
		record(audit.Entry{TargetType: "perf", TargetID: "1", Related: audit.ForTeam(team)})
	}
	record(audit.Entry{TargetType: "perf", TargetID: "1", Actor: audit.Account(owner, audit.RoleTeamOwner),
		Related: audit.ForAppRegistration(rows.apps[0], rows.tenants[0], nil), Details: map[string]any{"keyId": rows.secrets[0].String()}})

	offered := func(f audit.Filter) map[string][]string {
		t.Helper()
		f.Action = audit.InvitationSent
		p, err := audit.ListOrganization(ctx, d.App, org, f, 0, audit.MaxPageSize)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string][]string{}
		for _, o := range p.Objects {
			out[o.Type] = append(out[o.Type], o.ID)
		}
		return out
	}
	sorted := func(ids ...uuid.UUID) []string {
		out := make([]string, len(ids))
		for i, id := range ids {
			out[i] = id.String()
		}
		slices.Sort(out)
		return out
	}
	check := func(t *testing.T, got map[string][]string, want map[string][]string) {
		t.Helper()
		for _, typ := range audit.ObjectTypes {
			if !slices.Equal(got[typ], want[typ]) {
				t.Errorf("%s: offered %v, want %v", typ, got[typ], want[typ])
			}
		}
	}

	t.Run("a Team member and Team owner", func(t *testing.T) {
		check(t, offered(audit.Filter{Reader: reader}), map[string][]string{
			"app_registration": sorted(rows.apps[0]),
			"team":             sorted(rows.teams...),
			"client_secret":    sorted(rows.secrets[0]),
			// On their Team, of the Team they own, and their own to another.
			"claim_request": sorted(rows.claims[0], rows.claims[1], readerClaim),
			// From either of their Teams, to one of them, and their own;
			// not the other Team's to elsewhere.
			"transfer_request": sorted(rows.transfers[0], rows.transfers[1], readerTransfer, toReaderTeam),
			// Of the Team they own, and their own; not of the Team they're
			// only a Team member of.
			"membership_request": sorted(rows.memberships[1], readerRequest),
			// Their two Teams', and not the other Team's.
			"team_settings": sorted(onTeam, owned),
			// The Team they own's only: never the Organization digest's or
			// Organization admin email's.
			"extra_address": sorted(rows.teamExtras[1]),
			"subscription":  sorted(readerSubscription),
			// The one they prepared, and not another member's.
			"bulk_action": sorted(readerBulkAction),
		})
	})
	t.Run("an Organization admin on no Team", func(t *testing.T) {
		check(t, offered(audit.Filter{AdminDetails: true, Reader: admin}), map[string][]string{
			"app_registration":   sorted(rows.apps[0]),
			"team":               sorted(rows.teams...),
			"account":            sorted(owner),
			"entra_tenant":       sorted(rows.tenants[0]),
			"client_secret":      sorted(rows.secrets[0]),
			"claim_request":      sorted(append(slices.Clone(rows.claims), readerClaim)...),
			"transfer_request":   sorted(append(slices.Clone(rows.transfers), readerTransfer, toReaderTeam)...),
			"membership_request": sorted(append(slices.Clone(rows.memberships), readerRequest)...),
			"team_settings":      sorted(rows.teams...),
			"extra_address":      sorted(slices.Concat(rows.teamExtras, rows.orgExtras, rows.adminExtras)...),
			"invitation":         sorted(rows.invitations...),
			"organization":       sorted(org),
			// Their own, and not another member's.
			"subscription": sorted(adminSubscription),
			// Everyone's, as the result page is.
			"bulk_action": sorted(append(slices.Clone(rows.bulkActions), readerBulkAction)...),
		})
	})
}
