package notify_test

import (
	"maps"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/mail"
	"github.com/JoshSLawrence/lookout-v3/server/internal/notify"
)

// adminOptOut records that account, an Organization admin, opted out of
// groups of Organization admin email.
func (e *env) adminOptOut(account uuid.UUID, groups ...notify.Group) {
	e.t.Helper()
	for _, g := range groups {
		if _, err := e.pool.Exec(e.t.Context(), `INSERT INTO organization_admin_email_opt_outs (organization_id, account_id, email_group)
			VALUES ($1, $2, $3)`, e.admin.OrgID, account, string(g)); err != nil {
			e.t.Fatal(err)
		}
	}
}

// clearAdminOptOuts deletes every Organization admin's Opt-out.
func (e *env) clearAdminOptOuts() {
	e.t.Helper()
	if _, err := e.pool.Exec(e.t.Context(), `DELETE FROM organization_admin_email_opt_outs`); err != nil {
		e.t.Fatal(err)
	}
}

// TestOrganizationAdminOptOutGroups: an Organization admin who opted out of
// a group of Organization admin email doesn't get its kinds as an
// Organization admin, and gets every other group's; the other admins, and
// the extra addresses, get it as before. An extra address that is the
// admin's own address doesn't override their choice.
func TestOrganizationAdminOptOutGroups(t *testing.T) {
	e := newEnv(t)
	e.setMailConnection()
	org := e.admin.OrgID
	if _, err := e.pool.Exec(t.Context(), `UPDATE accounts SET email = 'avery@contoso.example' WHERE id = $1`, e.admin.AccountID); err != nil {
		t.Fatal(err)
	}
	erin := e.account(org, "admin", "erin@contoso.example", "Erin.UPN@contoso.example")
	e.adminAddress("ERIN.upn@contoso.example", true, true, true)
	e.adminAddress("it-admins@contoso.example", true, true, true)
	deliver := e.deliverAll(e.deliverer(notify.Resolvers(e.pool)...))

	for _, off := range notify.AdminGroups {
		e.clearAdminOptOuts()
		e.adminOptOut(erin, off)
		for k, g := range adminKinds {
			want := map[string]string{
				"avery@contoso.example":     "organization_admin",
				"it-admins@contoso.example": "organization_admin_address",
			}
			if g != off {
				want["erin@contoso.example"] = "organization_admin"
			}
			if got := deliver(notify.Event{Kind: k, OrganizationAdmins: true, Data: teamData{"Contoso", ""}}); !maps.Equal(got, want) {
				t.Errorf("Erin opted out of %s: %s (%s) went to %v, want %v", off, k, g, got, want)
			}
		}
	}

	// Every admin opted out of everything: only the extra address is left,
	// and nothing stops that.
	e.clearAdminOptOuts()
	e.adminOptOut(erin, notify.AdminGroups...)
	e.adminOptOut(e.admin.AccountID, notify.AdminGroups...)
	for k := range adminKinds {
		want := map[string]string{"it-admins@contoso.example": "organization_admin_address"}
		if got := deliver(notify.Event{Kind: k, OrganizationAdmins: true, Data: teamData{"Contoso", ""}}); !maps.Equal(got, want) {
			t.Errorf("every admin opted out: %s went to %v, want %v", k, got, want)
		}
	}

	// A row left for someone no longer an admin stops nothing they get
	// another way, and they don't get Organization admin email anyway.
	if _, err := e.pool.Exec(t.Context(), `UPDATE organization_members SET role = 'member' WHERE account_id = $1`, erin); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"erin.upn@contoso.example":  "organization_admin_address",
		"it-admins@contoso.example": "organization_admin_address",
	}
	if got := deliver(notify.Event{Kind: notify.KindCheckFailing, OrganizationAdmins: true, Data: teamData{"Contoso", ""}}); !maps.Equal(got, want) {
		t.Errorf("Erin, now a member: %v, want %v", got, want)
	}
}

// TestOrganizationAdminOptOutKeepsOtherPaths: an Organization admin's
// Opt-out removes only the Organization admin path (admin-email.md §4,
// D11). On the binding's Team they get Rotation failed as a member, with
// the Team's footer; having opted out of the Team's Needs attention too,
// their own Subscription still reaches them, and they're still told the
// error, as an Organization admin may know the vault (mayKnowVault). An
// admin who opted out of nothing gets it as an Organization admin, as
// before.
func TestOrganizationAdminOptOutKeepsOtherPaths(t *testing.T) {
	const secret = "The Registered vault Payments production refused Lookout."
	e := newEnv(t)
	e.setMailConnection()
	ctx := t.Context()
	org := e.admin.OrgID
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := e.pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`UPDATE accounts SET email = 'avery@contoso.example' WHERE id = $1`, e.admin.AccountID)
	blake := e.account(org, "member", "blake@contoso.example", "")
	erin := e.account(org, "admin", "erin@contoso.example", "")
	frank := e.account(org, "admin", "frank@contoso.example", "")
	payments := e.team(org, blake)
	e.member(payments, erin)
	e.member(payments, e.admin.AccountID)
	name := e.teamName(payments)

	tenant, app := uuid.New(), uuid.New()
	exec(`INSERT INTO entra_tenants (tenant_id, organization_id, display_name, client_id, client_secret_key_version, client_secret_ciphertext)
		VALUES ($1, $2, 'Contoso', gen_random_uuid(), 1, '\x00')`, tenant, org)
	exec(`INSERT INTO app_registrations (id, organization_id, entra_tenant_id, object_id, app_id, display_name)
		VALUES ($1, $2, $3, gen_random_uuid(), gen_random_uuid(), 'Payroll API')`, app, org, tenant)
	exec(`INSERT INTO claims (app_registration_id, organization_id, team_id, method) VALUES ($1, $2, $3, 'organization_admin')`, app, org, payments)
	exec(`INSERT INTO subscriptions (organization_id, account_id, event_kinds, app_registration_name_pattern)
		VALUES ($1, $2, ARRAY['rotation_failed'], 'Payroll*')`, org, frank)

	// Avery opted out of nothing. Erin, on the Team, and Frank, with a
	// Subscription, opted out of Needs attention as Organization admins.
	e.adminOptOut(erin, notify.GroupAttention)
	e.adminOptOut(frank, notify.GroupAttention)
	d := e.deliverer(notify.Resolvers(e.pool)...)
	d.PublicBaseURL = "https://lookout.contoso.example"
	failed := notify.Event{
		Kind: notify.KindRotationFailed, TeamMembersOf: &payments, AppRegistrationID: &app, OrganizationAdmins: true,
		Data: notify.RotationFailedData{OrganizationName: "Contoso", TeamName: name, AppRegistrationName: "Payroll API", Failures: 5, Error: secret},
	}
	send := func() (map[string]string, map[string]mail.Sent) {
		t.Helper()
		before := len(e.mailer.Sent())
		id := e.record(failed)
		if err := d.Deliver(t.Context(), id, false); err != nil {
			t.Fatal(err)
		}
		sent := map[string]mail.Sent{}
		for _, s := range e.mailer.Sent()[before:] {
			sent[strings.ToLower(s.Message.To)] = s
		}
		return e.reasons(id), sent
	}

	reasons, sent := send()
	if want := map[string]string{
		"avery@contoso.example": "organization_admin",
		"blake@contoso.example": "team_member/" + name,
		"erin@contoso.example":  "team_member/" + name,
		"frank@contoso.example": "subscription",
	}; !maps.Equal(reasons, want) {
		t.Errorf("reasons = %v, want %v", reasons, want)
	}
	stop := "https://lookout.contoso.example/o/contoso/notifications?team=" + payments.String() + "&stop=attention"
	if got := sent["erin@contoso.example"].Message.Text; !strings.Contains(got, "Stop Needs attention emails from the "+name+" Team:\n"+stop+"\n") ||
		strings.Contains(got, "as an Organization admin") {
		t.Errorf("Erin's footer is the Team's:\n%s", got)
	}
	adminStop := "https://lookout.contoso.example/o/contoso/notifications?as=organization-admin&stop=attention"
	if got := sent["avery@contoso.example"].Message.Text; !strings.Contains(got, "Stop Needs attention emails as an Organization admin:\n"+adminStop+"\n") {
		t.Errorf("Avery's footer, want a link to %s:\n%s", adminStop, got)
	}
	for who, s := range sent {
		if !strings.Contains(strings.Join(strings.Fields(s.Message.Text), " "), secret) {
			t.Errorf("%s isn't told the error", who)
		}
	}

	// Erin opts out of the Team's Needs attention too, and Frank's
	// Subscription goes: Erin gets nothing, and Frank nothing.
	e.optOut(payments, erin, notify.GroupAttention)
	exec(`DELETE FROM subscriptions WHERE account_id = $1`, frank)
	reasons, _ = send()
	if want := map[string]string{
		"avery@contoso.example": "organization_admin",
		"blake@contoso.example": "team_member/" + name,
	}; !maps.Equal(reasons, want) {
		t.Errorf("with both Opt-outs: reasons = %v, want %v", reasons, want)
	}
}
