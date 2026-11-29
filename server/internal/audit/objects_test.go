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
	want := []audit.Object{{Type: audit.TargetAccount, ID: s.member.String()}, {Type: audit.TargetMailConnection, ID: s.org.String()}}
	for _, id := range sorted(team, related) {
		want = append(want, audit.Object{Type: audit.TargetTeam, ID: id})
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
	if got := read(t, s.org, f).Objects; len(got) != 0 {
		t.Errorf("objects %v, from a detail the reader isn't sent", got)
	}

	// The other Organization's page names its own Team, by the same ID as
	// ours, and not ours.
	if got := read(t, s.other, audit.Filter{AdminDetails: true}).Objects; len(got) != 0 {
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
// however many objects of however many kinds it names, and a page that
// names none, only the first.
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
				"n":                    i,
			},
		})
		s.record(t, s.org, audit.Entry{Action: audit.MailConnectionUpdated, TargetType: audit.TargetMailConnection, TargetID: s.org.String(),
			Related: audit.ForEntraTenant(uuid.New())})
	}
	s.record(t, s.other, audit.Entry{Action: audit.InvitationSent, TargetType: audit.TargetInvitation, TargetID: uuid.NewString()})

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
		{"an Organization admin's full page", s.org, audit.Filter{AdminDetails: true}, 2, true},
		{"a member's full page", s.org, audit.Filter{}, 2, true},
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
// by its own type, and not when it's another Organization's, or gone.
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

	for _, tc := range []struct {
		typ                string
		ours, theirs, gone uuid.UUID
	}{
		{audit.TargetAppRegistration, our.apps[0], their.apps[0], uuid.New()},
		{audit.TargetRotationBinding, our.bindings[0], their.bindings[0], uuid.New()},
		{audit.TargetTeam, our.teams[0], their.teams[0], uuid.New()},
		{audit.TargetAccount, our.members[0], their.members[0], uuid.New()},
		{audit.TargetEntraTenant, our.tenants[0], their.tenants[0], uuid.New()},
		{audit.TargetKeyVaultConnection, our.kvConnections[0], their.kvConnections[0], uuid.New()},
		{audit.TargetKeyVault, our.vaults[0], their.vaults[0], uuid.New()},
		// The Mail connection's ID is its Organization's.
		{audit.TargetMailConnection, ours, theirs, quiet},
	} {
		t.Run(tc.typ, func(t *testing.T) {
			// Each Organization's audit log names all three, by target.
			for _, org := range []uuid.UUID{ours, quiet} {
				for _, id := range []uuid.UUID{tc.ours, tc.theirs, tc.gone} {
					if err := audit.Record(ctx, dbq.New(d.Owner), audit.Entry{
						Organization: &org, Actor: audit.System(), Action: audit.InvitationSent,
						TargetType: tc.typ, TargetID: id.String(),
					}); err != nil {
						t.Fatal(err)
					}
				}
			}
			read := func(org uuid.UUID) []audit.Object {
				t.Helper()
				p, err := audit.ListOrganization(ctx, d.App, org, audit.Filter{Action: audit.InvitationSent, AdminDetails: true}, 0, audit.MaxPageSize)
				if err != nil {
					t.Fatal(err)
				}
				var got []audit.Object
				for _, o := range p.Objects {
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
