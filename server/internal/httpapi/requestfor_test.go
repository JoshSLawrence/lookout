package httpapi_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/bindings"
	"github.com/JoshSLawrence/lookout-v3/server/internal/bulk"
	"github.com/JoshSLawrence/lookout-v3/server/internal/httpapi"
	"github.com/JoshSLawrence/lookout-v3/server/internal/notify"
	"github.com/JoshSLawrence/lookout-v3/server/internal/session"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
)

// The request builder: one valid request for every operation in
// openapi.yaml, against a scene of two Organizations with an Account in
// each role. TestRoleMatrix sends each request as every role; sweeps that
// need "a request that reaches the handler" for every operation (CSRF,
// audit completeness) can reuse it through requestFor.
//
// A request that consumes what it names (deleting a Team, cancelling a
// claim request, cleaning up a client secret) gets a fresh one for each
// call, made by the Organization admin before the request is sent, so
// every request can succeed for a role that's allowed it, in any order.

// persona is a role an Account can have, as TestRoleMatrix exercises it.
type persona string

const (
	asSignedOut persona = "signed out"
	// asNonMember is a plain member of the other Organization only.
	asNonMember persona = "non-member"
	// asOperator is a Platform operator who is in no Organization.
	asOperator persona = "Platform operator"
	asMember   persona = "Organization member"
	// asDual is a plain member of the Organization under test and an
	// Organization admin and Team owner in the other one.
	asDual persona = "member of two Organizations"
	// asOtherOwner is a plain member who is the Team owner of another
	// Team, and, like the Team owner, an Entra owner of every fresh app
	// registration: owning a Team, or the app registration in Entra,
	// mustn't reach a Team they don't own.
	asOtherOwner persona = "owner of another Team"
	asTeamMember persona = "Team member"
	asTeamOwner  persona = "Team owner"
	asAdmin      persona = "Organization admin"
)

// personas are every persona, least privileged first.
var personas = []persona{asSignedOut, asNonMember, asOperator, asMember, asDual, asOtherOwner, asTeamMember, asTeamOwner, asAdmin}

// matrixScene is the fixture: alpha, the Organization under test, with an
// Account in each role, and bravo, the other Organization, which the
// non-member and the member of two Organizations belong to.
type matrixScene struct {
	h            *harness
	alpha, bravo *matrixOrg
	// as is each persona's browser. The signed-out one has no session.
	as map[persona]*browser
	n  int
}

// matrixOrg is one Organization of the scene and its objects. Each has an
// Organization admin, a plain member who never signs in, a Team, an Entra
// tenant whose app registration the Team claims, with a rotated Rotation
// binding, a Mail connection, and Subscriptions.
type matrixOrg struct {
	s          *matrixScene
	slug, name string
	id         uuid.UUID
	admin      *browser
	// members are the personas that are members of this Organization, and
	// mayAsk those of them that are plain members on none of its Teams, so
	// may ask to join one.
	members map[persona]*browser
	mayAsk  map[persona]bool
	// teamOwner and teamMember hold those roles on team and on every
	// fresh Team; teamMember may be nil. entraOwners are the Entra object
	// IDs, the Team owner's and the owner of another Team's, that every
	// fresh app registration lists as Entra owners, so the Team owner may
	// claim it directly.
	teamOwner, teamMember *browser
	entraOwners           []uuid.UUID
	// memberID is a plain member who never signs in.
	memberID   uuid.UUID
	tenant     azure.FakeTenantSeed
	tenantName string
	team       api.Team
	// app is claimed by team, and binding is a Rotation binding of its
	// first client secret, rotated once.
	app      api.AppRegistration
	binding  api.RotationBinding
	vaultURI string
	mail     api.SetMailConnectionRequest
	// memberSubscriptionID is memberID's own Subscription.
	memberSubscriptionID uuid.UUID
}

func newMatrixScene(t *testing.T) *matrixScene {
	t.Helper()
	// Member searches are rate-limited as in production. Each persona
	// searches once per test, well within a burst.
	h := newHarness(t, harnessOptions{memberSearches: httpapi.NewMemberSearchLimiter(nil)})
	h.spaceKeyVaultChecks()
	s := &matrixScene{h: h, as: map[persona]*browser{}}
	avery := h.signedIn("operator")
	s.as[asOperator] = avery
	s.as[asSignedOut] = &browser{Client: newBrowser(t, h.srv), csrf: "no-session"}

	s.alpha = s.newOrg(avery, "Contoso Matrix", "contoso-matrix")
	s.bravo = s.newOrg(avery, "Fabrikam Matrix", "fabrikam-matrix")
	a, b := s.alpha, s.bravo
	s.as[asAdmin] = a.admin
	a.members[asAdmin], b.members[asAdmin] = a.admin, b.admin

	// Alpha's personas.
	ownerObjectID, otherOwnerObjectID := uuid.New(), uuid.New()
	for _, p := range []struct {
		persona persona
		tenant  uuid.UUID
		object  uuid.UUID
	}{
		{asMember, uuid.New(), uuid.New()},
		{asTeamMember, uuid.New(), uuid.New()},
		// The Team owners' home Entra tenant is alpha's, so being an Entra
		// owner of an app registration there counts.
		{asTeamOwner, a.tenant.TenantID, ownerObjectID},
		{asOtherOwner, a.tenant.TenantID, otherOwnerObjectID},
		{asDual, uuid.New(), uuid.New()},
	} {
		id := s.account(string(p.persona), p.tenant, p.object)
		s.addMember(a, id, api.RoleMember)
		s.as[p.persona] = s.browserFor(id)
		a.members[p.persona] = s.as[p.persona]
	}
	a.teamOwner, a.teamMember = s.as[asTeamOwner], s.as[asTeamMember]
	a.entraOwners = []uuid.UUID{ownerObjectID, otherOwnerObjectID}
	// The owner of another Team is on none of the Teams requests name, so
	// may ask to join them.
	a.mayAsk[asMember], a.mayAsk[asDual], a.mayAsk[asOtherOwner] = true, true, true

	// Bravo's: the non-member of alpha is a plain member here, and the
	// member of two Organizations an Organization admin and Team owner.
	nm := s.account(string(asNonMember), uuid.New(), uuid.New())
	s.addMember(b, nm, api.RoleMember)
	s.as[asNonMember] = s.browserFor(nm)
	b.members[asNonMember] = s.as[asNonMember]
	b.mayAsk[asNonMember] = true
	s.addMember(b, s.as[asDual].accountID, api.RoleAdmin)
	b.members[asDual] = s.as[asDual]
	b.teamOwner = s.as[asDual]

	// Avery leaves both, so is a Platform operator in no Organization.
	for _, o := range []*matrixOrg{a, b} {
		wantStatus(t, h.call(o.admin, http.MethodDelete, "/api/v1/orgs/"+o.slug+"/members/"+avery.accountID.String(), nil), http.StatusNoContent)
		o.populate()
	}
	// The owner of another Team creates it, so owns it.
	h.createTeam(s.as[asOtherOwner], a.slug, "Other Team")
	if me := h.meOf(avery); len(me.Organizations) != 0 || !me.IsPlatformOperator {
		t.Fatalf("the Platform operator should be in no Organization: %+v", me)
	}
	return s
}

// newOrg creates an Organization with its own Organization admin and plain
// member, and registers and syncs a fake Entra tenant of its own.
func (s *matrixScene) newOrg(avery *browser, name, slug string) *matrixOrg {
	h := s.h
	h.t.Helper()
	org := h.createOrg(avery, name, slug)
	o := &matrixOrg{s: s, slug: slug, name: name, id: org.Id, members: map[persona]*browser{}, mayAsk: map[persona]bool{}}
	adminID := s.account(name+" Admin", uuid.New(), uuid.New())
	s.addMember(o, adminID, api.RoleAdmin)
	o.admin = s.browserFor(adminID)
	o.memberID = s.account(name+" Member", uuid.New(), uuid.New())
	s.addMember(o, o.memberID, api.RoleMember)

	o.tenant = azure.FakeTenantSeed{
		TenantID: uuid.New(), DisplayName: name, ClientID: uuid.New(),
		ClientSecret: "fake-" + slug + "-connection-secret", WriteMode: azure.WriteModeTenantWide,
	}
	h.graph.AddTenant(o.tenant)
	o.tenantName = name + " tenant"
	h.registerFakeTenant(o.admin, slug, o.tenant, o.tenantName)
	h.sync(o.tenant.TenantID)
	return o
}

// populate gives the Organization its Team, claimed app registration,
// Rotation binding, Mail connection and Subscriptions.
func (o *matrixOrg) populate() {
	h := o.s.h
	h.t.Helper()
	h.allowUnregisteredVaults(o.admin, o.slug)
	o.team = o.freshTeam()
	o.app, o.binding = o.freshRotatedBinding()
	o.vaultURI = o.binding.VaultUri
	secret := "mail-client-secret-of-" + o.slug
	o.mail = api.SetMailConnectionRequest{
		TenantId: uuid.New(), ClientId: uuid.New(), SenderMailbox: "lookout@" + o.slug + ".example", ClientSecret: &secret,
	}
	wantStatus(h.t, h.call(o.admin, http.MethodPut, o.path("/mail-connection"), o.mail), http.StatusOK)
	o.mail.ClientSecret = nil
	o.memberSubscriptionID = o.freshSubscription(o.s.browserFor(o.memberID)).Id
	// The plain member receives the Organization digest, so an
	// Organization admin has someone to send it to.
	wantStatus(h.t, h.call(o.s.browserFor(o.memberID), http.MethodPut, o.path("/organization-digest"),
		api.SetOrganizationDigestRequest{Cadence: api.Weekly, Time: "08:00", Weekday: api.Monday, MonthDay: 1, TimeZone: "UTC"}), http.StatusOK)
}

// account adds an Account, as if it had signed in, and returns its ID.
func (s *matrixScene) account(name string, entraTenantID, entraObjectID uuid.UUID) uuid.UUID {
	s.h.t.Helper()
	s.n++
	upn := fmt.Sprintf("account-%d@contoso.example", s.n)
	var id uuid.UUID
	if err := s.h.pool.QueryRow(s.h.t.Context(), `INSERT INTO accounts (entra_tenant_id, entra_object_id, display_name, email, username, upn)
		VALUES ($1, $2, $3, $4, $4, $4) RETURNING id`, entraTenantID, entraObjectID, name, upn).Scan(&id); err != nil {
		s.h.t.Fatal(err)
	}
	return id
}

func (s *matrixScene) addMember(o *matrixOrg, accountID uuid.UUID, role api.Role) {
	s.h.exec(`INSERT INTO organization_members (organization_id, account_id, role) VALUES ($1, $2, $3)`, o.id, accountID, string(role))
}

// browserFor starts a session for the Account; see sessionFor.
func (s *matrixScene) browserFor(accountID uuid.UUID) *browser { return s.h.sessionFor(accountID) }

// sessionFor starts a session for an Account, as signing in does, and
// returns a browser that holds it. The authorization layer reads the
// Account's roles afresh for every request, so this is how tests give a
// seeded Account a role without the sign-in flow.
func (h *harness) sessionFor(accountID uuid.UUID) *browser {
	h.t.Helper()
	n, err := h.sessions.Create(h.t.Context(), accountID)
	if err != nil {
		h.t.Fatal(err)
	}
	c := newBrowser(h.t, h.srv)
	c.Jar.SetCookies(mustURL(h.t, h.base), []*http.Cookie{session.Cookie(session.CookieName, n.Token, time.Hour)})
	return &browser{Client: c, csrf: n.CSRFToken, accountID: accountID}
}

func (o *matrixOrg) path(rest string) string { return "/api/v1/orgs/" + o.slug + rest }

func (o *matrixOrg) unique(prefix string) string {
	o.s.n++
	return fmt.Sprintf("%s %d", prefix, o.s.n)
}

// The fresh objects that requests consume. Each fails the test if it
// can't be made.

// freshMember is a new plain member, on no Team.
func (o *matrixOrg) freshMember() uuid.UUID {
	id := o.s.account(o.unique("Fresh member"), uuid.New(), uuid.New())
	o.s.addMember(o, id, api.RoleMember)
	return id
}

// freshTeam is a new Team: the Team owner persona creates it, so owns it,
// and the Team member persona joins it. The Organization admin isn't on
// it, so acts on it only as an Organization admin.
func (o *matrixOrg) freshTeam() api.Team {
	h := o.s.h
	h.t.Helper()
	creator := o.teamOwner
	if creator == nil {
		creator = o.admin
	}
	team := h.createTeam(creator, o.slug, o.unique(o.name+" Team"))
	if o.teamMember != nil {
		wantStatus(h.t, h.addTeamMember(o.admin, o.slug, team.Id, o.teamMember.accountID, api.TeamRoleMember), http.StatusCreated)
	}
	return team
}

// freshExtraAddressName is an address no Team has, in the domain of the
// Organization's Mail connection's sender mailbox, so a Team may add it.
func (o *matrixOrg) freshExtraAddressName() string {
	o.s.n++
	return fmt.Sprintf("list-%d@%s.example", o.s.n, o.slug)
}

// freshExtraAddress is a new extra address on team, with the Team digest
// only, as a new one starts. It's written straight to the database, so it
// counts towards no one's additions.
func (o *matrixOrg) freshExtraAddress() uuid.UUID {
	h := o.s.h
	h.t.Helper()
	address := o.freshExtraAddressName()
	var id uuid.UUID
	if err := h.pool.QueryRow(h.t.Context(), `INSERT INTO team_extra_addresses (organization_id, team_id, address, address_key)
		VALUES ($1, $2, $3, lower($3)) RETURNING id`, o.id, o.team.Id, address).Scan(&id); err != nil {
		h.t.Fatal(err)
	}
	return id
}

// freshOrganizationExtraAddress is a new extra address on the Organization
// digest, with the Member version. It's written straight to the database,
// as freshExtraAddress is.
func (o *matrixOrg) freshOrganizationExtraAddress() uuid.UUID {
	h := o.s.h
	h.t.Helper()
	address := o.freshExtraAddressName()
	var id uuid.UUID
	if err := h.pool.QueryRow(h.t.Context(), `INSERT INTO organization_digest_extra_addresses (organization_id, address, address_key)
		VALUES ($1, $2, lower($2)) RETURNING id`, o.id, address).Scan(&id); err != nil {
		h.t.Fatal(err)
	}
	return id
}

// freshOrganizationAdminExtraAddress is a new one of Organization admin
// email's extra addresses, getting only Needs attention.
func (o *matrixOrg) freshOrganizationAdminExtraAddress() uuid.UUID {
	h := o.s.h
	h.t.Helper()
	address := o.freshExtraAddressName()
	var id uuid.UUID
	if err := h.pool.QueryRow(h.t.Context(), `INSERT INTO organization_admin_extra_addresses (organization_id, address, address_key)
		VALUES ($1, $2, lower($2)) RETURNING id`, o.id, address).Scan(&id); err != nil {
		h.t.Fatal(err)
	}
	return id
}

// freshTeamMember is a new member who is a Team member of team.
func (o *matrixOrg) freshTeamMember() uuid.UUID {
	h := o.s.h
	h.t.Helper()
	id := o.freshMember()
	wantStatus(h.t, h.addTeamMember(o.admin, o.slug, o.team.Id, id, api.TeamRoleMember), http.StatusCreated)
	return id
}

// freshTeamOwner is a new member who owns a new Team of their own.
func (o *matrixOrg) freshTeamOwner() (uuid.UUID, api.Team) {
	h := o.s.h
	h.t.Helper()
	id := o.freshMember()
	team := h.createTeam(o.s.browserFor(id), o.slug, o.unique(o.name+" Owned Team"))
	return id, team
}

func (o *matrixOrg) freshInvitation() api.Invitation {
	o.s.h.t.Helper()
	o.s.n++
	return o.s.h.invite(o.admin, o.slug, fmt.Sprintf("invitee-%d@%s.example", o.s.n, o.slug))
}

// unregisteredTenant is a new fake Entra tenant that no Organization has.
func (o *matrixOrg) unregisteredTenant() azure.FakeTenantSeed {
	seed := azure.FakeTenantSeed{
		TenantID: uuid.New(), DisplayName: o.unique("Fresh tenant"), ClientID: uuid.New(),
		ClientSecret: "fake-" + o.slug + "-fresh-connection-secret", WriteMode: azure.WriteModeTenantWide,
	}
	o.s.h.graph.AddTenant(seed)
	return seed
}

// freshTenant is a new fake Entra tenant registered to the Organization.
func (o *matrixOrg) freshTenant() api.EntraTenant {
	o.s.h.t.Helper()
	seed := o.unregisteredTenant()
	return o.s.h.registerFakeTenant(o.admin, o.slug, seed, seed.DisplayName)
}

// freshVault is a new Registered vault, reached with the Organization's
// Entra connection and shared with teams.
func (o *matrixOrg) freshVault(teams ...uuid.UUID) api.RegisteredVault {
	h := o.s.h
	h.t.Helper()
	res := h.call(o.admin, http.MethodPost, o.path("/key-vaults"), o.vaultRequest(teams...))
	wantStatus(h.t, res, http.StatusCreated)
	return decode[api.RegisteredVault](h.t, res)
}

// vaultRequest registers a new vault.
func (o *matrixOrg) vaultRequest(teams ...uuid.UUID) api.RegisterKeyVaultRequest {
	name := o.unique("Vault")
	if teams == nil {
		teams = []uuid.UUID{}
	}
	return api.RegisterKeyVaultRequest{
		Name: name, VaultUri: "https://kv-" + strings.ToLower(strings.ReplaceAll(name, " ", "-")) + ".vault.azure.net/",
		Connection: *entraRef(o.tenant.TenantID), Sharing: api.SetRegisteredVaultSharing{TeamIds: &teams},
	}
}

func vaultPathOf(v api.RegisteredVault) string { return "/key-vaults/" + v.Id.String() }

// vaultFor is a fresh Registered vault, shared with the Team or with no
// Team.
func (o *matrixOrg) vaultFor(shared bool) uuid.UUID {
	if shared {
		return o.freshVault(o.team.Id).Id
	}
	return o.freshVault().Id
}

// createBindingOn creates a binding on a Registered vault that is, or isn't,
// shared with the Team that claims the app registration.
func createBindingOn(shared bool) requestBuilder {
	return func(tg target) opRequest {
		app := tg.o.freshClaimedApp()
		return tg.at(http.MethodPost, appPathOf(app)+"/bindings", api.CreateRotationBindingRequest{
			ClientSecretId: new(secretID(tg.o.s.h.t, app, "first")), RegisteredVaultId: new(tg.o.vaultFor(shared)),
			KeyVaultSecretName: strings.ReplaceAll(tg.o.unique("new-secret"), " ", "-"), Schedule: builtinSchedule(),
		})
	}
}

// moveBindingTo moves a binding to a Registered vault that is, or isn't,
// shared with the Team that claims its app registration.
func moveBindingTo(shared bool) requestBuilder {
	return func(tg target) opRequest {
		app, b := tg.o.freshBinding()
		return tg.at(http.MethodPut, bindingPathOf(app, b), api.UpdateRotationBindingRequest{
			RegisteredVaultId: new(tg.o.vaultFor(shared)), KeyVaultSecretName: b.KeyVaultSecretName, Schedule: b.Schedule,
		})
	}
}

// patchVault changes a fresh Registered vault, shared with no Team.
func patchVault(change func(o *matrixOrg) api.UpdateRegisteredVaultRequest) requestBuilder {
	return func(tg target) opRequest {
		v, req := tg.o.freshVault(), change(tg.o)
		req.Version = v.Version
		return tg.at(http.MethodPatch, vaultPathOf(v), req)
	}
}

// freshKeyVaultConnection is a new Key Vault connection.
func (o *matrixOrg) freshKeyVaultConnection() api.KeyVaultConnection {
	h := o.s.h
	h.t.Helper()
	res := h.call(o.admin, http.MethodPost, o.path("/key-vault-connections"), o.keyVaultConnectionRequest())
	wantStatus(h.t, res, http.StatusCreated)
	return decode[api.KeyVaultConnection](h.t, res)
}

// keyVaultConnectionRequest adds a new Key Vault connection.
func (o *matrixOrg) keyVaultConnectionRequest() api.CreateKeyVaultConnectionRequest {
	return api.CreateKeyVaultConnectionRequest{
		DisplayName: o.unique("Vault writer"), TenantId: o.tenant.TenantID, ClientId: uuid.New(), ClientSecret: new("vault-writer-secret"),
	}
}

func keyVaultConnectionPathOf(c api.KeyVaultConnection) string {
	return "/key-vault-connections/" + c.Id.String()
}

// patchKeyVaultConnection changes a fresh Key Vault connection.
func patchKeyVaultConnection(req api.UpdateKeyVaultConnectionRequest) requestBuilder {
	return func(tg target) opRequest {
		c := tg.o.freshKeyVaultConnection()
		req.Version = c.Version
		return tg.at(http.MethodPatch, keyVaultConnectionPathOf(c), req)
	}
}

// freshApp is a new, unclaimed app registration in the Organization's
// Entra tenant, synced, with two client secrets. The Team owner persona, and
// the owner of another Team, are Entra owners of it.
func (o *matrixOrg) freshApp() api.AppRegistration { return o.freshAppOwnedBy(o.entraOwners) }

// freshAppOwnedBy is a fresh app registration whose Entra owners are
// owners.
func (o *matrixOrg) freshAppOwnedBy(owners []uuid.UUID) api.AppRegistration {
	h := o.s.h
	h.t.Helper()
	added := h.graph.AddApplication(o.tenant.TenantID, azure.FakeApp{
		DisplayName: o.unique(o.name + " App"), Owners: owners,
		ClientSecrets: []azure.FakeCredential{{DisplayName: "first", Lifetime: 90 * 24 * time.Hour}, {DisplayName: "second", Lifetime: 120 * 24 * time.Hour}},
	})
	h.sync(o.tenant.TenantID)
	var id uuid.UUID
	if err := h.pool.QueryRow(h.t.Context(), `SELECT id FROM app_registrations WHERE organization_id = $1 AND object_id = $2`,
		o.id, added.ObjectID).Scan(&id); err != nil {
		h.t.Fatalf("the sync didn't mirror %s: %v", added.DisplayName, err)
	}
	return h.appRegistration(o.admin, o.slug, id).AppRegistration
}

// freshClaimedApp is a fresh app registration that team claims.
func (o *matrixOrg) freshClaimedApp() api.AppRegistration {
	h := o.s.h
	h.t.Helper()
	app := o.freshApp()
	wantStatus(h.t, h.call(o.admin, http.MethodPost, o.path("/app-registrations/"+app.Id.String()+"/claim"),
		api.ClaimAppRegistrationRequest{TeamId: o.team.Id}), http.StatusOK)
	return app
}

// freshExpiredApp is a fresh app registration that team claims, with an
// unmanaged client secret that expired a day ago, and that client secret's
// key ID.
func (o *matrixOrg) freshExpiredApp() (api.AppRegistration, uuid.UUID) {
	h := o.s.h
	h.t.Helper()
	app := o.freshClaimedApp()
	expired := h.graph.AddClientSecret(o.tenant.TenantID, app.ObjectId, azure.FakeCredential{DisplayName: "expired", Lifetime: -24 * time.Hour})
	h.sync(o.tenant.TenantID)
	return h.appRegistration(o.admin, o.slug, app.Id).AppRegistration, expired.KeyID
}

// freshExemptApp is a fresh app registration that team claims, exempt as
// a whole, with its first client secret exempt by itself too, which it
// returns.
func (o *matrixOrg) freshExemptApp() (api.AppRegistration, uuid.UUID) {
	h := o.s.h
	h.t.Helper()
	app := o.freshClaimedApp()
	secret := secretID(h.t, app, "first")
	wantStatus(h.t, h.call(o.admin, http.MethodPut, o.path("/app-registrations/"+app.Id.String()+"/exemption"),
		api.SetExemptionRequest{Reason: "Retiring it", ExpiryWarnings: true}), http.StatusOK)
	wantStatus(h.t, h.call(o.admin, http.MethodPut, o.path("/app-registrations/"+app.Id.String()+"/client-secrets/"+secret.String()+"/exemption"),
		api.SetExemptionRequest{Reason: "Rotated by hand", ExpiryWarnings: true}), http.StatusOK)
	return app, secret
}

// freshBinding is a Rotation binding of the first client secret of a fresh
// claimed app registration, not yet rotated.
func (o *matrixOrg) freshBinding() (api.AppRegistration, api.RotationBinding) {
	h := o.s.h
	h.t.Helper()
	app := o.freshClaimedApp()
	res := h.call(o.admin, http.MethodPost, o.path("/app-registrations/"+app.Id.String()+"/bindings"), api.CreateRotationBindingRequest{
		ClientSecretId: new(secretID(h.t, app, "first")), VaultUri: new("https://" + o.slug + "-matrix.vault.azure.net/"),
		KeyVaultSecretName: strings.ReplaceAll(strings.ToLower(app.DisplayName), " ", "-"), Schedule: builtinSchedule(),
	})
	wantStatus(h.t, res, http.StatusCreated)
	return app, decode[api.RotationBinding](h.t, res)
}

// freshWaitingBinding is a fresh binding with a rotation that's waiting to
// write to Key Vault, as the worker's would be.
func (o *matrixOrg) freshWaitingBinding() (api.AppRegistration, api.RotationBinding) {
	app, b := o.freshBinding()
	o.s.h.exec(`UPDATE rotation_bindings SET rotation_lease = gen_random_uuid(), rotation_started_at = now(), rotation_attempt_name = 'waiting',
		rotation_attempt_end = now() + interval '180 days', rotation_created_at = now(), rotation_writes_at = now() + interval '10 minutes' WHERE id = $1`, b.Id)
	return app, b
}

// freshRotatedBinding is a fresh binding, rotated once, so it has a
// superseded client secret to clean up.
func (o *matrixOrg) freshRotatedBinding() (api.AppRegistration, api.RotationBinding) {
	h := o.s.h
	h.t.Helper()
	app, b := o.freshBinding()
	for id, err := range h.rotateAll() {
		if id == b.Id && err != nil {
			h.t.Fatalf("rotate binding %s: %v", id, err)
		}
	}
	return app, o.bindingOf(app.Id, b.Id)
}

// freshBrokenBinding is a fresh rotated binding whose current client
// secret has gone from Entra, past the grace period, so it's Broken.
func (o *matrixOrg) freshBrokenBinding() (api.AppRegistration, api.RotationBinding) {
	h := o.s.h
	h.t.Helper()
	app, b := o.freshRotatedBinding()
	h.graph.RemoveClientSecret(o.tenant.TenantID, app.ObjectId, b.CurrentClientSecret.KeyId)
	h.exec(`UPDATE binding_client_secrets SET added_at = now() - make_interval(secs => $2) WHERE binding_id = $1`,
		b.Id, int((bindings.BrokenGrace + time.Minute).Seconds()))
	h.sync(o.tenant.TenantID)
	b = o.bindingOf(app.Id, b.Id)
	if b.State != api.Broken {
		h.t.Fatalf("binding %s is %s, want broken", b.Id, b.State)
	}
	return app, b
}

func (o *matrixOrg) bindingOf(appID, bindingID uuid.UUID) api.RotationBinding {
	h := o.s.h
	h.t.Helper()
	for _, b := range h.appRegistration(o.admin, o.slug, appID).Bindings {
		if b.Id == bindingID {
			return b
		}
	}
	h.t.Fatalf("binding %s is gone", bindingID)
	return api.RotationBinding{}
}

// freshRequestBudgets moves every claim request and Membership request out
// of the window that each Account's Request budget counts, so the requests
// one row makes can't spend a budget that later rows need.
func (s *matrixScene) freshRequestBudgets() {
	s.h.t.Helper()
	age := int((tenancy.RequestWindow + time.Minute).Seconds())
	s.h.exec(`UPDATE claim_requests SET created_at = created_at - make_interval(secs => $1)`, age)
	s.h.exec(`UPDATE membership_requests SET created_at = created_at - make_interval(secs => $1)`, age)
	s.h.exec(`UPDATE transfer_requests SET created_at = created_at - make_interval(secs => $1)`, age)
}

// freshClaimRequest is a pending claim request by b, a Team owner of
// team, of a fresh app registration.
func (o *matrixOrg) freshClaimRequest(by *browser) api.ClaimRequest {
	h := o.s.h
	h.t.Helper()
	app := o.freshApp()
	res := h.call(by, http.MethodPost, o.path("/app-registrations/"+app.Id.String()+"/claim-requests"),
		api.CreateClaimRequestRequest{TeamId: o.team.Id, Justification: "The Team runs it"})
	wantStatus(h.t, res, http.StatusCreated)
	return decode[api.ClaimRequest](h.t, res)
}

// freshTransferRequest is a pending Transfer request to team, sent by a
// fresh member who owns a fresh Team of their own, for a fresh app
// registration that Team claims: none of the personas is on that Team.
func (o *matrixOrg) freshTransferRequest() api.TransferRequest {
	h := o.s.h
	h.t.Helper()
	sender, from := o.freshTeamOwner()
	app := o.freshApp()
	wantStatus(h.t, h.call(o.admin, http.MethodPost, o.path("/app-registrations/"+app.Id.String()+"/claim"),
		api.ClaimAppRegistrationRequest{TeamId: from.Id}), http.StatusOK)
	b := o.s.browserFor(sender)
	res := h.get(b.Client, o.path("/app-registrations/"+app.Id.String()+"/transfer-preview?teamId="+o.team.Id.String()))
	wantStatus(h.t, res, http.StatusOK)
	p := decode[api.TransferPreview](h.t, res)
	res = h.call(b, http.MethodPost, o.path("/app-registrations/"+app.Id.String()+"/transfer"),
		api.TransferAppRegistrationRequest{TeamId: o.team.Id, Fingerprint: p.Fingerprint})
	wantStatus(h.t, res, http.StatusOK)
	r := decode[api.TransferResult](h.t, res).TransferRequest
	if r == nil {
		h.t.Fatal("the transfer wasn't a Transfer request")
	}
	return *r
}

// freshTeamOwnerOfTeam is a new member who is a Team owner of team. Each
// Account may submit only so many claim requests an hour, so claim
// requests that any Team owner could have submitted come from one of
// these.
func (o *matrixOrg) freshTeamOwnerOfTeam() *browser {
	h := o.s.h
	h.t.Helper()
	id := o.freshMember()
	wantStatus(h.t, h.addTeamMember(o.admin, o.slug, o.team.Id, id, api.TeamRoleOwner), http.StatusCreated)
	return o.s.browserFor(id)
}

// freshMembershipRequest is a pending Membership request by b to join a
// fresh Team, which the Team owner and Team member personas are on.
func (o *matrixOrg) freshMembershipRequest(by *browser) api.MembershipRequest {
	h := o.s.h
	h.t.Helper()
	team := o.freshTeam()
	res := h.call(by, http.MethodPost, o.path("/teams/"+team.Id.String()+"/membership-requests"),
		api.CreateMembershipRequestRequest{Message: new("I run its on-call rota")})
	wantStatus(h.t, res, http.StatusCreated)
	return decode[api.MembershipRequest](h.t, res)
}

// membersRequest is a pending Membership request by a fresh member, who
// is none of the personas.
func (o *matrixOrg) membersRequest() api.MembershipRequest {
	return o.freshMembershipRequest(o.s.browserFor(o.freshMember()))
}

// ownRequest is a pending Membership request by the persona, if it may
// ask to join a Team here (a plain member); otherwise by a fresh member.
func (tg target) ownRequest() api.MembershipRequest {
	if tg.o.mayAsk[tg.as] {
		return tg.o.freshMembershipRequest(tg.o.members[tg.as])
	}
	return tg.o.membersRequest()
}

// subscriptionRequest subscribes to Expired on the Organization's claimed
// app registration.
func (o *matrixOrg) subscriptionRequest() api.SubscriptionRequest {
	return api.SubscriptionRequest{
		EventKinds: []api.SubscriptionEventKind{api.SubscriptionEventKind(notify.KindExpired)},
		Rule:       api.SubscriptionRule{AppRegistrationIds: &[]uuid.UUID{o.app.Id}},
	}
}

// freshSubscription is a new Subscription of b's own.
func (o *matrixOrg) freshSubscription(b *browser) api.Subscription {
	h := o.s.h
	h.t.Helper()
	res := h.call(b, http.MethodPost, o.path("/subscriptions"), o.subscriptionRequest())
	wantStatus(h.t, res, http.StatusCreated)
	return decode[api.Subscription](h.t, res)
}

// freshOperator is a new Account granted the Platform operator role.
func (s *matrixScene) freshOperator() uuid.UUID {
	h := s.h
	h.t.Helper()
	id := s.account("Fresh operator", uuid.New(), uuid.New())
	var upn string
	if err := h.pool.QueryRow(h.t.Context(), `SELECT upn FROM accounts WHERE id = $1`, id).Scan(&upn); err != nil {
		h.t.Fatal(err)
	}
	wantStatus(h.t, h.call(s.as[asOperator], http.MethodPost, "/api/v1/platform/operators", api.GrantPlatformOperatorRequest{Upn: upn}), http.StatusCreated)
	return id
}

// opRequest is one request: a method, a path with any query string, and
// a JSON body.
type opRequest struct {
	method, path string
	body         any
	// unscoped says the request names no Organization's objects, though it
	// may hold IDs: a fresh Entra tenant to register, say.
	unscoped bool
}

// target is who a request is built for: the Organization whose slug it
// uses, the Organization whose objects it names (the same one, except in
// the slug-confusion test), and the persona sending it.
type target struct {
	slug string
	o    *matrixOrg
	as   persona
}

// at is a request under the target's Organization slug.
func (tg target) at(method, rest string, body any) opRequest {
	return opRequest{method: method, path: "/api/v1/orgs/" + tg.slug + rest, body: body}
}

// requestBuilder makes a valid request for one operation.
type requestBuilder func(tg target) opRequest

// requestFor returns a valid request for op, as "METHOD /path/template",
// sent as persona as to the scene's Organization under test. It fails
// the test if op has no builder.
func (s *matrixScene) requestFor(op string, as persona) opRequest {
	return s.build(op, requestBuilders[op], target{slug: s.alpha.slug, o: s.alpha, as: as})
}

// build runs a builder and checks its request is for op.
func (s *matrixScene) build(op string, b requestBuilder, tg target) opRequest {
	s.h.t.Helper()
	if b == nil {
		s.h.t.Fatalf("requestBuilders has no request for %s: add one", op)
	}
	req := b(tg)
	method, tmpl, _ := strings.Cut(op, " ")
	path, _, _ := strings.Cut(req.path, "?")
	if req.method != method || !templatePattern(tmpl).MatchString(path) {
		s.h.t.Fatalf("the request for %s is %s %s", op, req.method, req.path)
	}
	return req
}

var placeholder = regexp.MustCompile(`\{[^/]+\}`)

// templatePattern matches the paths a path template stands for.
func templatePattern(tmpl string) *regexp.Regexp {
	parts := placeholder.Split(tmpl, -1)
	for i, p := range parts {
		parts[i] = regexp.QuoteMeta(p)
	}
	return regexp.MustCompile("^" + strings.Join(parts, "[^/]+") + "$")
}

// namesObjects reports whether a request names objects by ID, in its path,
// query or body.
func (r opRequest) namesObjects() bool {
	if r.unscoped {
		return false
	}
	raw, _ := json.Marshal(r.body)
	return uuidPattern.MatchString(r.path) || uuidPattern.Match(raw)
}

var uuidPattern = regexp.MustCompile(`[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`)

func static(method, path string) requestBuilder {
	return func(target) opRequest { return opRequest{method: method, path: path} }
}

func orgStatic(method, rest string, body func(o *matrixOrg) any) requestBuilder {
	return func(tg target) opRequest {
		var b any
		if body != nil {
			b = body(tg.o)
		}
		return tg.at(method, rest, b)
	}
}

func appPathOf(app api.AppRegistration) string { return "/app-registrations/" + app.Id.String() }

func bindingPathOf(app api.AppRegistration, b api.RotationBinding) string {
	return appPathOf(app) + "/bindings/" + b.Id.String()
}

func matrixDefaults() api.OrganizationDefaults {
	// Valid, and within the fake Entra tenants' passwordLifetime policy.
	d := builtinDefaults()
	d.Lifetime.MaxDays = 365
	d.RotationThreshold = api.DaysDefault{Days: 21}
	return d
}

// requestBuilders has a request for every operation in openapi.yaml but
// those in signInFlow. TestRoleMatrixCoversEveryOperation fails if one is
// missing.
var requestBuilders = map[string]requestBuilder{
	"GET /api/v1/meta": static(http.MethodGet, "/api/v1/meta"),

	"GET /api/v1/me": static(http.MethodGet, "/api/v1/me"),
	"PUT /api/v1/me/default-organization": func(tg target) opRequest {
		return opRequest{method: http.MethodPut, path: "/api/v1/me/default-organization", body: api.SetDefaultOrganizationRequest{Slug: tg.o.slug}}
	},
	"GET /api/v1/me/invitations": static(http.MethodGet, "/api/v1/me/invitations"),
	"GET /api/v1/me/teams":       static(http.MethodGet, "/api/v1/me/teams"),
	// An Invitation to someone else: no persona's UPN is invited.
	"POST /api/v1/me/invitations/{invitationId}/accept": func(tg target) opRequest {
		return opRequest{method: http.MethodPost, path: "/api/v1/me/invitations/" + tg.o.freshInvitation().Id.String() + "/accept"}
	},
	"POST /api/v1/me/invitations/{invitationId}/decline": func(tg target) opRequest {
		return opRequest{method: http.MethodPost, path: "/api/v1/me/invitations/" + tg.o.freshInvitation().Id.String() + "/decline"}
	},

	"GET /api/v1/orgs/{orgSlug}":               orgStatic(http.MethodGet, "", nil),
	"GET /api/v1/orgs/{orgSlug}/members":       orgStatic(http.MethodGet, "/members", nil),
	"GET /api/v1/orgs/{orgSlug}/member-search": orgStatic(http.MethodGet, "/member-search?q=Member", nil),
	"GET /api/v1/orgs/{orgSlug}/members/{accountId}": func(tg target) opRequest {
		return tg.at(http.MethodGet, "/members/"+tg.o.memberID.String(), nil)
	},
	"DELETE /api/v1/orgs/{orgSlug}/members/{accountId}": func(tg target) opRequest {
		return tg.at(http.MethodDelete, "/members/"+tg.o.freshMember().String(), nil)
	},
	"PUT /api/v1/orgs/{orgSlug}/members/{accountId}/role": func(tg target) opRequest {
		return tg.at(http.MethodPut, "/members/"+tg.o.freshMember().String()+"/role", api.SetMemberRoleRequest{Role: api.RoleAdmin})
	},
	"GET /api/v1/orgs/{orgSlug}/members/{accountId}/ownership-transfer": func(tg target) opRequest {
		from, _ := tg.o.freshTeamOwner()
		return tg.at(http.MethodGet, "/members/"+from.String()+"/ownership-transfer?targetAccountId="+tg.o.freshMember().String(), nil)
	},
	"POST /api/v1/orgs/{orgSlug}/members/{accountId}/ownership-transfer": func(tg target) opRequest {
		from, team := tg.o.freshTeamOwner()
		return tg.at(http.MethodPost, "/members/"+from.String()+"/ownership-transfer",
			api.TransferOwnershipRequest{TargetAccountId: tg.o.freshMember(), TeamIds: []uuid.UUID{team.Id}})
	},

	"GET /api/v1/orgs/{orgSlug}/teams": orgStatic(http.MethodGet, "/teams", nil),
	"POST /api/v1/orgs/{orgSlug}/teams": func(tg target) opRequest {
		return tg.at(http.MethodPost, "/teams", api.CreateTeamRequest{Name: tg.o.unique("New Team")})
	},
	"GET /api/v1/orgs/{orgSlug}/teams/{teamId}": func(tg target) opRequest {
		return tg.at(http.MethodGet, "/teams/"+tg.o.team.Id.String(), nil)
	},
	"POST /api/v1/orgs/{orgSlug}/teams/{teamId}/delete": func(tg target) opRequest {
		team := tg.o.freshTeam()
		return tg.at(http.MethodPost, "/teams/"+team.Id.String()+"/delete", api.DeleteTeamRequest{ConfirmName: team.Name})
	},
	"GET /api/v1/orgs/{orgSlug}/teams/{teamId}/members": func(tg target) opRequest {
		return tg.at(http.MethodGet, "/teams/"+tg.o.team.Id.String()+"/members", nil)
	},
	"POST /api/v1/orgs/{orgSlug}/teams/{teamId}/members": func(tg target) opRequest {
		return tg.at(http.MethodPost, "/teams/"+tg.o.team.Id.String()+"/members",
			api.AddTeamMemberRequest{AccountId: tg.o.freshMember(), Role: api.TeamRoleMember})
	},
	"DELETE /api/v1/orgs/{orgSlug}/teams/{teamId}/members/{accountId}": func(tg target) opRequest {
		return tg.at(http.MethodDelete, "/teams/"+tg.o.team.Id.String()+"/members/"+tg.o.freshTeamMember().String(), nil)
	},
	"PUT /api/v1/orgs/{orgSlug}/teams/{teamId}/members/{accountId}/role": func(tg target) opRequest {
		return tg.at(http.MethodPut, "/teams/"+tg.o.team.Id.String()+"/members/"+tg.o.freshTeamMember().String()+"/role",
			api.SetTeamMemberRoleRequest{Role: api.TeamRoleOwner})
	},
	"GET /api/v1/orgs/{orgSlug}/teams/{teamId}/activity": func(tg target) opRequest {
		return tg.at(http.MethodGet, "/teams/"+tg.o.team.Id.String()+"/activity", nil)
	},
	"GET /api/v1/orgs/{orgSlug}/teams/{teamId}/digest": func(tg target) opRequest {
		return tg.at(http.MethodGet, "/teams/"+tg.o.team.Id.String()+"/digest", nil)
	},
	"PUT /api/v1/orgs/{orgSlug}/teams/{teamId}/digest": func(tg target) opRequest {
		return tg.at(http.MethodPut, "/teams/"+tg.o.team.Id.String()+"/digest",
			api.SetTeamDigestRequest{Cadence: api.Daily, Time: "06:15", Weekday: api.Friday, MonthDay: 1})
	},
	"GET /api/v1/orgs/{orgSlug}/team-email": orgStatic(http.MethodGet, "/team-email", nil),
	"GET /api/v1/orgs/{orgSlug}/teams/{teamId}/email": func(tg target) opRequest {
		return tg.at(http.MethodGet, "/teams/"+tg.o.team.Id.String()+"/email", nil)
	},
	"GET /api/v1/orgs/{orgSlug}/teams/{teamId}/key-vaults": func(tg target) opRequest {
		return tg.at(http.MethodGet, "/teams/"+tg.o.team.Id.String()+"/key-vaults", nil)
	},
	"GET /api/v1/orgs/{orgSlug}/teams/{teamId}/rotation-defaults": func(tg target) opRequest {
		return tg.at(http.MethodGet, "/teams/"+tg.o.team.Id.String()+"/rotation-defaults", nil)
	},
	// Each request sets another rotation threshold, over the version there
	// is, so each one allowed is a change.
	"PUT /api/v1/orgs/{orgSlug}/teams/{teamId}/rotation-defaults": func(tg target) opRequest {
		tg.o.s.n++
		return tg.at(http.MethodPut, "/teams/"+tg.o.team.Id.String()+"/rotation-defaults", api.SetTeamRotationDefaultsRequest{
			Own: api.TeamDefaultValues{RotationThresholdDays: new(16 + tg.o.s.n%20)}, Version: tg.o.s.h.teamDefaultsVersion(tg.o.team.Id),
		})
	},
	"PUT /api/v1/orgs/{orgSlug}/teams/{teamId}/email/me": setMyTeamEmail(api.TeamEmailReceives{Digest: false, Routine: true, Attention: true}),
	"POST /api/v1/orgs/{orgSlug}/teams/{teamId}/email/addresses": func(tg target) opRequest {
		return tg.at(http.MethodPost, "/teams/"+tg.o.team.Id.String()+"/email/addresses",
			api.AddTeamExtraAddressRequest{Address: tg.o.freshExtraAddressName()})
	},
	"PATCH /api/v1/orgs/{orgSlug}/teams/{teamId}/email/addresses/{addressId}": func(tg target) opRequest {
		return tg.at(http.MethodPatch, "/teams/"+tg.o.team.Id.String()+"/email/addresses/"+tg.o.freshExtraAddress().String(),
			api.TeamEmailReceives{Digest: false, Routine: true, Attention: true})
	},
	"DELETE /api/v1/orgs/{orgSlug}/teams/{teamId}/email/addresses/{addressId}": func(tg target) opRequest {
		return tg.at(http.MethodDelete, "/teams/"+tg.o.team.Id.String()+"/email/addresses/"+tg.o.freshExtraAddress().String(), nil)
	},

	"GET /api/v1/orgs/{orgSlug}/invitations": orgStatic(http.MethodGet, "/invitations", nil),
	"POST /api/v1/orgs/{orgSlug}/invitations": func(tg target) opRequest {
		tg.o.s.n++
		return tg.at(http.MethodPost, "/invitations", api.CreateInvitationRequest{Email: fmt.Sprintf("new-%d@contoso.example", tg.o.s.n)})
	},
	"POST /api/v1/orgs/{orgSlug}/invitations/{invitationId}/resend": func(tg target) opRequest {
		return tg.at(http.MethodPost, "/invitations/"+tg.o.freshInvitation().Id.String()+"/resend", nil)
	},
	"PUT /api/v1/orgs/{orgSlug}/invitations/{invitationId}/role": func(tg target) opRequest {
		return tg.at(http.MethodPut, "/invitations/"+tg.o.freshInvitation().Id.String()+"/role", api.SetInvitationRoleRequest{Role: api.RoleAdmin})
	},
	"POST /api/v1/orgs/{orgSlug}/invitations/{invitationId}/revoke": func(tg target) opRequest {
		return tg.at(http.MethodPost, "/invitations/"+tg.o.freshInvitation().Id.String()+"/revoke", nil)
	},

	"GET /api/v1/orgs/{orgSlug}/audit":              orgStatic(http.MethodGet, "/audit", nil),
	"GET /api/v1/orgs/{orgSlug}/audit/export":       orgStatic(http.MethodGet, "/audit/export?format=csv", nil),
	"GET /api/v1/orgs/{orgSlug}/audit/actions":      orgStatic(http.MethodGet, "/audit/actions", nil),
	"GET /api/v1/orgs/{orgSlug}/defaults":           orgStatic(http.MethodGet, "/defaults", nil),
	"PUT /api/v1/orgs/{orgSlug}/defaults":           orgStatic(http.MethodPut, "/defaults", func(*matrixOrg) any { return matrixDefaults() }),
	"GET /api/v1/orgs/{orgSlug}/defaults/overrides": orgStatic(http.MethodGet, "/defaults/overrides", nil),
	"GET /api/v1/orgs/{orgSlug}/time-zone":          orgStatic(http.MethodGet, "/time-zone", nil),
	"PUT /api/v1/orgs/{orgSlug}/time-zone": orgStatic(http.MethodPut, "/time-zone", func(*matrixOrg) any {
		return api.OrganizationTimeZone{TimeZone: "Asia/Tokyo"}
	}),
	"GET /api/v1/orgs/{orgSlug}/orphan-handling": orgStatic(http.MethodGet, "/orphan-handling", nil),
	"PUT /api/v1/orgs/{orgSlug}/orphan-handling": orgStatic(http.MethodPut, "/orphan-handling", func(*matrixOrg) any {
		return api.OrphanHandling{Handling: api.ReportOnly}
	}),
	"POST /api/v1/orgs/{orgSlug}/teams/{teamId}/digest/send": sendTeamDigestTo(api.Self),
	"POST /api/v1/orgs/{orgSlug}/organization-digest/send": orgStatic(http.MethodPost, "/organization-digest/send", func(*matrixOrg) any {
		return api.SendDigestRequest{To: api.Self}
	}),
	"GET /api/v1/orgs/{orgSlug}/organization-digest":       orgStatic(http.MethodGet, "/organization-digest", nil),
	"GET /api/v1/orgs/{orgSlug}/organization-digest/extra": orgStatic(http.MethodGet, "/organization-digest/extra", nil),
	"GET /api/v1/orgs/{orgSlug}/extra-address-settings":    orgStatic(http.MethodGet, "/extra-address-settings", nil),
	"PUT /api/v1/orgs/{orgSlug}/extra-address-settings": func(tg target) opRequest {
		// Keeps the sender's domain, which the other requests add extra
		// addresses in, and adds a new one, so each request changes
		// something, from the version they're at now.
		tg.o.s.n++
		return tg.at(http.MethodPut, "/extra-address-settings", api.SetExtraAddressSettingsRequest{
			Domains: []string{tg.o.slug + ".example", fmt.Sprintf("partner-%d.example", tg.o.s.n)},
			Version: tg.o.s.h.count(`SELECT extra_address_settings_version FROM organizations WHERE id = $1`, tg.o.id),
		})
	},
	"PUT /api/v1/orgs/{orgSlug}/organization-digest/extra/schedule": orgStatic(http.MethodPut, "/organization-digest/extra/schedule", func(*matrixOrg) any {
		return api.SetTeamDigestRequest{Cadence: api.Daily, Time: "06:15", Weekday: api.Friday, MonthDay: 1}
	}),
	"POST /api/v1/orgs/{orgSlug}/organization-digest/extra/addresses": func(tg target) opRequest {
		return tg.at(http.MethodPost, "/organization-digest/extra/addresses",
			api.AddOrganizationDigestExtraAddressRequest{Address: tg.o.freshExtraAddressName(), Version: api.OrganizationDigestExtraVersionMember})
	},
	"PATCH /api/v1/orgs/{orgSlug}/organization-digest/extra/addresses/{addressId}": func(tg target) opRequest {
		return tg.at(http.MethodPatch, "/organization-digest/extra/addresses/"+tg.o.freshOrganizationExtraAddress().String(),
			api.SetOrganizationDigestExtraAddressRequest{Version: api.OrganizationDigestExtraVersionAdmin})
	},
	"DELETE /api/v1/orgs/{orgSlug}/organization-digest/extra/addresses/{addressId}": func(tg target) opRequest {
		return tg.at(http.MethodDelete, "/organization-digest/extra/addresses/"+tg.o.freshOrganizationExtraAddress().String(), nil)
	},
	"GET /api/v1/orgs/{orgSlug}/organization-admin-email":         orgStatic(http.MethodGet, "/organization-admin-email", nil),
	"GET /api/v1/orgs/{orgSlug}/organization-admin-email/choices": orgStatic(http.MethodGet, "/organization-admin-email/choices", nil),
	"GET /api/v1/orgs/{orgSlug}/organization-admin-email/me":      orgStatic(http.MethodGet, "/organization-admin-email/me", nil),
	"PUT /api/v1/orgs/{orgSlug}/organization-admin-email/me": orgStatic(http.MethodPut, "/organization-admin-email/me", func(*matrixOrg) any {
		return api.OrganizationAdminEmailReceives{Routine: false, Attention: true, ClaimRequests: true}
	}),
	"POST /api/v1/orgs/{orgSlug}/organization-admin-email/addresses": func(tg target) opRequest {
		return tg.at(http.MethodPost, "/organization-admin-email/addresses",
			api.AddOrganizationAdminExtraAddressRequest{Address: tg.o.freshExtraAddressName()})
	},
	"PATCH /api/v1/orgs/{orgSlug}/organization-admin-email/addresses/{addressId}": func(tg target) opRequest {
		return tg.at(http.MethodPatch, "/organization-admin-email/addresses/"+tg.o.freshOrganizationAdminExtraAddress().String(),
			api.OrganizationAdminEmailReceives{Routine: true, Attention: true, ClaimRequests: true})
	},
	"DELETE /api/v1/orgs/{orgSlug}/organization-admin-email/addresses/{addressId}": func(tg target) opRequest {
		return tg.at(http.MethodDelete, "/organization-admin-email/addresses/"+tg.o.freshOrganizationAdminExtraAddress().String(), nil)
	},
	"PUT /api/v1/orgs/{orgSlug}/organization-digest": orgStatic(http.MethodPut, "/organization-digest", func(*matrixOrg) any {
		return api.SetOrganizationDigestRequest{Cadence: api.Daily, Time: "06:15", Weekday: api.Friday, MonthDay: 1, TimeZone: "Asia/Tokyo"}
	}),

	"GET /api/v1/orgs/{orgSlug}/entra-tenants": orgStatic(http.MethodGet, "/entra-tenants", nil),
	"POST /api/v1/orgs/{orgSlug}/entra-tenants": func(tg target) opRequest {
		seed := tg.o.unregisteredTenant()
		r := tg.at(http.MethodPost, "/entra-tenants", register(seed, seed.DisplayName))
		r.unscoped = true
		return r
	},
	"GET /api/v1/orgs/{orgSlug}/entra-tenants/{tenantId}": func(tg target) opRequest {
		return tg.at(http.MethodGet, "/entra-tenants/"+tg.o.tenant.TenantID.String(), nil)
	},
	"PATCH /api/v1/orgs/{orgSlug}/entra-tenants/{tenantId}": func(tg target) opRequest {
		return tg.at(http.MethodPatch, "/entra-tenants/"+tg.o.tenant.TenantID.String(), api.UpdateEntraTenantRequest{DisplayName: &tg.o.tenantName})
	},
	"DELETE /api/v1/orgs/{orgSlug}/entra-tenants/{tenantId}": func(tg target) opRequest {
		tenant := tg.o.freshTenant()
		return tg.at(http.MethodDelete, "/entra-tenants/"+tenant.TenantId.String()+"?confirm="+url.QueryEscape(tenant.DisplayName), nil)
	},
	"POST /api/v1/orgs/{orgSlug}/entra-tenants/{tenantId}/test": func(tg target) opRequest {
		// A fresh one, since a test is rate-limited per Entra tenant.
		return tg.at(http.MethodPost, "/entra-tenants/"+tg.o.freshTenant().TenantId.String()+"/test", nil)
	},
	"PUT /api/v1/orgs/{orgSlug}/entra-tenants/{tenantId}/self-rotation": func(tg target) opRequest {
		return tg.at(http.MethodPut, "/entra-tenants/"+tg.o.tenant.TenantID.String()+"/self-rotation", api.SetSelfRotationRequest{Enabled: true})
	},

	"GET /api/v1/orgs/{orgSlug}/key-vault-connections": orgStatic(http.MethodGet, "/key-vault-connections", nil),
	"POST /api/v1/orgs/{orgSlug}/key-vault-connections": func(tg target) opRequest {
		r := tg.at(http.MethodPost, "/key-vault-connections", tg.o.keyVaultConnectionRequest())
		r.unscoped = true // its IDs are Entra's, not the Organization's
		return r
	},
	"GET /api/v1/orgs/{orgSlug}/key-vault-connections/{connectionId}": func(tg target) opRequest {
		return tg.at(http.MethodGet, keyVaultConnectionPathOf(tg.o.freshKeyVaultConnection()), nil)
	},
	"PATCH /api/v1/orgs/{orgSlug}/key-vault-connections/{connectionId}": func(tg target) opRequest {
		return patchKeyVaultConnection(api.UpdateKeyVaultConnectionRequest{DisplayName: new(tg.o.unique("Renamed writer"))})(tg)
	},
	"DELETE /api/v1/orgs/{orgSlug}/key-vault-connections/{connectionId}": func(tg target) opRequest {
		c := tg.o.freshKeyVaultConnection()
		return tg.at(http.MethodDelete, keyVaultConnectionPathOf(c)+"?confirm="+url.QueryEscape(c.DisplayName), nil)
	},
	"POST /api/v1/orgs/{orgSlug}/key-vault-connections/{connectionId}/test": func(tg target) opRequest {
		// A fresh one, since a test is rate-limited per connection.
		return tg.at(http.MethodPost, keyVaultConnectionPathOf(tg.o.freshKeyVaultConnection())+"/test", nil)
	},
	"PUT /api/v1/orgs/{orgSlug}/key-vault-connections/{connectionId}/self-rotation": func(tg target) opRequest {
		return tg.at(http.MethodPut, keyVaultConnectionPathOf(tg.o.freshKeyVaultConnection())+"/self-rotation", api.SetSelfRotationRequest{Enabled: false})
	},
	"GET /api/v1/orgs/{orgSlug}/key-vaults":          orgStatic(http.MethodGet, "/key-vaults", nil),
	"POST /api/v1/orgs/{orgSlug}/key-vaults":         orgStatic(http.MethodPost, "/key-vaults", func(o *matrixOrg) any { return o.vaultRequest() }),
	"GET /api/v1/orgs/{orgSlug}/key-vault-settings":  orgStatic(http.MethodGet, "/key-vault-settings", nil),
	"GET /api/v1/orgs/{orgSlug}/unregistered-vaults": orgStatic(http.MethodGet, "/unregistered-vaults", nil),
	"PATCH /api/v1/orgs/{orgSlug}/key-vault-settings": func(tg target) opRequest {
		// Another connection each time, so each is a change. The matrix's
		// bindings by URI still need unregistered vaults allowed.
		o := tg.o
		return tg.at(http.MethodPatch, "/key-vault-settings", api.UpdateKeyVaultSettingsRequest{
			UnregisteredVaults:          api.UnregisteredVaultsAllowed,
			UnregisteredVaultConnection: &api.VaultConnectionRef{Kind: api.VaultConnectionKindEntra, Id: o.freshTenant().TenantId},
			Version:                     o.s.h.keyVaultSettings(o.admin, o.slug).Version,
		})
	},
	"GET /api/v1/orgs/{orgSlug}/key-vaults/{vaultId}": func(tg target) opRequest {
		return tg.at(http.MethodGet, vaultPathOf(tg.o.freshVault()), nil)
	},
	"GET /api/v1/orgs/{orgSlug}/key-vaults/{vaultId}/bindings": func(tg target) opRequest {
		return tg.at(http.MethodGet, vaultPathOf(tg.o.freshVault())+"/bindings", nil)
	},
	"PATCH /api/v1/orgs/{orgSlug}/key-vaults/{vaultId}": patchVault(func(o *matrixOrg) api.UpdateRegisteredVaultRequest {
		return api.UpdateRegisteredVaultRequest{Name: new(o.unique("Renamed vault"))}
	}),
	"DELETE /api/v1/orgs/{orgSlug}/key-vaults/{vaultId}": func(tg target) opRequest {
		v := tg.o.freshVault()
		return tg.at(http.MethodDelete, vaultPathOf(v)+"?confirm="+url.QueryEscape(v.Name), nil)
	},
	"POST /api/v1/orgs/{orgSlug}/key-vaults/{vaultId}/test": func(tg target) opRequest {
		// A fresh one, since a test is rate-limited per vault.
		return tg.at(http.MethodPost, vaultPathOf(tg.o.freshVault())+"/test", nil)
	},

	"GET /api/v1/orgs/{orgSlug}/app-registrations": orgStatic(http.MethodGet, "/app-registrations", nil),
	"GET /api/v1/orgs/{orgSlug}/app-registration-summary": func(tg target) opRequest {
		return tg.at(http.MethodGet, "/app-registration-summary?teamId="+tg.o.team.Id.String(), nil)
	},
	"GET /api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}": func(tg target) opRequest {
		return tg.at(http.MethodGet, appPathOf(tg.o.app), nil)
	},
	"GET /api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/activity": func(tg target) opRequest {
		return tg.at(http.MethodGet, appPathOf(tg.o.app)+"/activity", nil)
	},
	"POST /api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/refresh": func(tg target) opRequest {
		// A fresh one, since a refresh is rate-limited per app registration.
		return tg.at(http.MethodPost, appPathOf(tg.o.freshApp())+"/refresh", nil)
	},
	"PUT /api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/note": func(tg target) opRequest {
		return tg.at(http.MethodPut, appPathOf(tg.o.freshClaimedApp())+"/note", api.SetNoteRequest{Body: "Runs payroll", Version: 0})
	},
	"PUT /api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/client-secrets/{clientSecretId}/note": func(tg target) opRequest {
		app := tg.o.freshClaimedApp()
		return tg.at(http.MethodPut, appPathOf(app)+"/client-secrets/"+secretID(tg.o.s.h.t, app, "first").String()+"/note",
			api.SetNoteRequest{Body: "For production", Version: 0})
	},
	"POST /api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/claim": func(tg target) opRequest {
		return tg.at(http.MethodPost, appPathOf(tg.o.freshApp())+"/claim", api.ClaimAppRegistrationRequest{TeamId: tg.o.team.Id})
	},
	"POST /api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/release": func(tg target) opRequest {
		return tg.at(http.MethodPost, appPathOf(tg.o.freshClaimedApp())+"/release", nil)
	},
	"GET /api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/transfer-preview": func(tg target) opRequest {
		return tg.at(http.MethodGet, appPathOf(tg.o.freshClaimedApp())+"/transfer-preview?teamId="+tg.o.freshTeam().Id.String(), nil)
	},
	"POST /api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/transfer": func(tg target) opRequest {
		app, to := tg.o.freshClaimedApp(), tg.o.freshTeam()
		h := tg.o.s.h
		res := h.get(tg.o.admin.Client, tg.o.path("/app-registrations/"+app.Id.String()+"/transfer-preview?teamId="+to.Id.String()))
		wantStatus(h.t, res, http.StatusOK)
		p := decode[api.TransferPreview](h.t, res)
		return tg.at(http.MethodPost, appPathOf(app)+"/transfer", api.TransferAppRegistrationRequest{TeamId: to.Id, Fingerprint: p.Fingerprint})
	},
	"PUT /api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/exemption": func(tg target) opRequest {
		return tg.at(http.MethodPut, appPathOf(tg.o.freshClaimedApp())+"/exemption", api.SetExemptionRequest{Reason: "Rotated by the vendor's portal", ExpiryWarnings: true})
	},
	"DELETE /api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/exemption": func(tg target) opRequest {
		app, _ := tg.o.freshExemptApp()
		return tg.at(http.MethodDelete, appPathOf(app)+"/exemption", nil)
	},
	"PUT /api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/client-secrets/{clientSecretId}/exemption": func(tg target) opRequest {
		app := tg.o.freshClaimedApp()
		return tg.at(http.MethodPut, appPathOf(app)+"/client-secrets/"+secretID(tg.o.s.h.t, app, "first").String()+"/exemption",
			api.SetExemptionRequest{Reason: "Pasted into the vendor's portal", ExpiryWarnings: true})
	},
	"DELETE /api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/client-secrets/{clientSecretId}/exemption": func(tg target) opRequest {
		app, secret := tg.o.freshExemptApp()
		return tg.at(http.MethodDelete, appPathOf(app)+"/client-secrets/"+secret.String()+"/exemption", nil)
	},
	"POST /api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/claim-requests": func(tg target) opRequest {
		return tg.at(http.MethodPost, appPathOf(tg.o.freshApp())+"/claim-requests",
			api.CreateClaimRequestRequest{TeamId: tg.o.team.Id, Justification: "The Team runs it"})
	},
	"POST /api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/bindings": func(tg target) opRequest {
		app := tg.o.freshClaimedApp()
		return tg.at(http.MethodPost, appPathOf(app)+"/bindings", api.CreateRotationBindingRequest{
			ClientSecretId: new(secretID(tg.o.s.h.t, app, "first")), VaultUri: new(tg.o.vaultURI), KeyVaultSecretName: strings.ReplaceAll(tg.o.unique("new-secret"), " ", "-"),
			Schedule: builtinSchedule(),
		})
	},
	"GET /api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/bindings/{bindingId}": func(tg target) opRequest {
		return tg.at(http.MethodGet, bindingPathOf(tg.o.app, tg.o.binding), nil)
	},
	"PUT /api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/bindings/{bindingId}": func(tg target) opRequest {
		app, b := tg.o.freshBinding()
		return tg.at(http.MethodPut, bindingPathOf(app, b), api.UpdateRotationBindingRequest{VaultUri: new(b.VaultUri), KeyVaultSecretName: b.KeyVaultSecretName + "-moved", Schedule: b.Schedule})
	},
	"DELETE /api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/bindings/{bindingId}": func(tg target) opRequest {
		app, b := tg.o.freshBinding()
		return tg.at(http.MethodDelete, bindingPathOf(app, b), nil)
	},
	"POST /api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/bindings/{bindingId}/rotate": func(tg target) opRequest {
		return tg.at(http.MethodPost, bindingPathOf(tg.o.app, tg.o.binding)+"/rotate", nil)
	},
	"POST /api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/bindings/{bindingId}/write-now": func(tg target) opRequest {
		app, b := tg.o.freshWaitingBinding()
		return tg.at(http.MethodPost, bindingPathOf(app, b)+"/write-now", nil)
	},
	"POST /api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/bindings/{bindingId}/client-secrets/{keyId}/cleanup": func(tg target) opRequest {
		app, b := tg.o.freshRotatedBinding()
		return tg.at(http.MethodPost, bindingPathOf(app, b)+"/client-secrets/"+b.SupersededClientSecrets[0].KeyId.String()+"/cleanup",
			api.ForceCleanupRequest{ConfirmAppRegistrationName: app.DisplayName})
	},
	"POST /api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/client-secrets/clean-up-expired": func(tg target) opRequest {
		app, key := tg.o.freshExpiredApp()
		return tg.at(http.MethodPost, "/app-registrations/"+app.Id.String()+"/client-secrets/clean-up-expired",
			api.CleanUpExpiredRequest{KeyIds: []uuid.UUID{key}})
	},
	"POST /api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/bindings/{bindingId}/repair": func(tg target) opRequest {
		app, b := tg.o.freshBrokenBinding()
		return tg.at(http.MethodPost, bindingPathOf(app, b)+"/repair", api.RepairRotationBindingRequest{ClientSecretId: secretID(tg.o.s.h.t, app, "second")})
	},
	"PUT /api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/bindings/{bindingId}/note": func(tg target) opRequest {
		app, b := tg.o.freshBinding()
		return tg.at(http.MethodPut, bindingPathOf(app, b)+"/note", api.SetNoteRequest{Body: "Read by the payroll job", Version: 0})
	},

	"GET /api/v1/orgs/{orgSlug}/bulk-actions": orgStatic(http.MethodGet, "/bulk-actions", nil),
	"POST /api/v1/orgs/{orgSlug}/bulk-actions": func(tg target) opRequest {
		app, _ := tg.o.freshExpiredApp()
		return tg.at(http.MethodPost, "/bulk-actions", api.PrepareBulkActionRequest{
			Action: api.BulkActionName(bulk.CleanUpExpired), Selection: api.BulkSelection{Ids: &[]uuid.UUID{app.Id}},
		})
	},

	"GET /api/v1/orgs/{orgSlug}/bulk-actions/{bulkActionId}":        ownBulkAction(""),
	"GET /api/v1/orgs/{orgSlug}/bulk-actions/{bulkActionId}/items":  ownBulkAction("/items"),
	"POST /api/v1/orgs/{orgSlug}/bulk-actions/{bulkActionId}/start": startOwnBulkAction,
	"POST /api/v1/orgs/{orgSlug}/bulk-actions/{bulkActionId}/stop":  stopTeamOwnersBulkAction,

	"GET /api/v1/orgs/{orgSlug}/claim-requests": orgStatic(http.MethodGet, "/claim-requests", nil),
	"POST /api/v1/orgs/{orgSlug}/claim-requests/{claimRequestId}/approve": func(tg target) opRequest {
		return tg.at(http.MethodPost, "/claim-requests/"+tg.o.freshClaimRequest(tg.o.freshTeamOwnerOfTeam()).Id.String()+"/approve", api.DecideClaimRequestRequest{})
	},
	"POST /api/v1/orgs/{orgSlug}/claim-requests/{claimRequestId}/deny": func(tg target) opRequest {
		return tg.at(http.MethodPost, "/claim-requests/"+tg.o.freshClaimRequest(tg.o.freshTeamOwnerOfTeam()).Id.String()+"/deny", api.DecideClaimRequestRequest{Reason: new("Not this one")})
	},
	// The Team owner persona submitted it, or in an Organization without
	// one, the Organization admin.
	"POST /api/v1/orgs/{orgSlug}/claim-requests/{claimRequestId}/cancel": func(tg target) opRequest {
		by := tg.o.teamOwner
		if by == nil {
			by = tg.o.admin
		}
		return tg.at(http.MethodPost, "/claim-requests/"+tg.o.freshClaimRequest(by).Id.String()+"/cancel", nil)
	},

	// A Transfer request to the Team, from a fresh Team owner of their own
	// Team, whose app registration it is.
	"GET /api/v1/orgs/{orgSlug}/transfer-requests/{transferRequestId}/preview": func(tg target) opRequest {
		return tg.at(http.MethodGet, "/transfer-requests/"+tg.o.freshTransferRequest().Id.String()+"/preview", nil)
	},
	"POST /api/v1/orgs/{orgSlug}/transfer-requests/{transferRequestId}/accept": func(tg target) opRequest {
		r := tg.o.freshTransferRequest()
		h := tg.o.s.h
		res := h.get(tg.o.admin.Client, tg.o.path("/transfer-requests/"+r.Id.String()+"/preview"))
		wantStatus(h.t, res, http.StatusOK)
		p := decode[api.TransferPreview](h.t, res)
		return tg.at(http.MethodPost, "/transfer-requests/"+r.Id.String()+"/accept", api.AcceptTransferRequestRequest{Fingerprint: p.Fingerprint})
	},
	"POST /api/v1/orgs/{orgSlug}/transfer-requests/{transferRequestId}/decline": func(tg target) opRequest {
		return tg.at(http.MethodPost, "/transfer-requests/"+tg.o.freshTransferRequest().Id.String()+"/decline",
			api.DeclineTransferRequestRequest{Reason: new("We don't run it")})
	},
	"POST /api/v1/orgs/{orgSlug}/transfer-requests/{transferRequestId}/cancel": func(tg target) opRequest {
		return tg.at(http.MethodPost, "/transfer-requests/"+tg.o.freshTransferRequest().Id.String()+"/cancel", nil)
	},

	// To join a fresh Team, so nobody is already on it or asking.
	"POST /api/v1/orgs/{orgSlug}/teams/{teamId}/membership-requests": func(tg target) opRequest {
		return tg.at(http.MethodPost, "/teams/"+tg.o.freshTeam().Id.String()+"/membership-requests",
			api.CreateMembershipRequestRequest{Message: new("I run its on-call rota")})
	},
	"GET /api/v1/orgs/{orgSlug}/membership-requests": orgStatic(http.MethodGet, "/membership-requests", nil),
	"GET /api/v1/orgs/{orgSlug}/requests":            orgStatic(http.MethodGet, "/requests?tab=decided", nil),
	"GET /api/v1/orgs/{orgSlug}/requests/counts":     orgStatic(http.MethodGet, "/requests/counts", nil),

	"GET /api/v1/orgs/{orgSlug}/rotation-bindings":        orgStatic(http.MethodGet, "/rotation-bindings", nil),
	"GET /api/v1/orgs/{orgSlug}/rotation-bindings/counts": orgStatic(http.MethodGet, "/rotation-bindings/counts", nil),

	"POST /api/v1/orgs/{orgSlug}/membership-requests/{membershipRequestId}/approve": func(tg target) opRequest {
		return tg.at(http.MethodPost, "/membership-requests/"+tg.o.membersRequest().Id.String()+"/approve", api.DecideMembershipRequestRequest{})
	},
	"POST /api/v1/orgs/{orgSlug}/membership-requests/{membershipRequestId}/deny": func(tg target) opRequest {
		return tg.at(http.MethodPost, "/membership-requests/"+tg.o.membersRequest().Id.String()+"/deny",
			api.DecideMembershipRequestRequest{Reason: new("The Team is full")})
	},
	"POST /api/v1/orgs/{orgSlug}/membership-requests/{membershipRequestId}/cancel": func(tg target) opRequest {
		return tg.at(http.MethodPost, "/membership-requests/"+tg.ownRequest().Id.String()+"/cancel", nil)
	},

	"GET /api/v1/orgs/{orgSlug}/mail-connection": orgStatic(http.MethodGet, "/mail-connection", nil),
	"PUT /api/v1/orgs/{orgSlug}/mail-connection": func(tg target) opRequest {
		r := tg.at(http.MethodPut, "/mail-connection", tg.o.mail)
		r.unscoped = true // its IDs are Entra's, not the Organization's
		return r
	},
	"PUT /api/v1/orgs/{orgSlug}/mail-connection/self-rotation": orgStatic(http.MethodPut, "/mail-connection/self-rotation", func(*matrixOrg) any {
		return api.SetSelfRotationRequest{Enabled: true}
	}),
	"POST /api/v1/orgs/{orgSlug}/mail-connection/test": orgStatic(http.MethodPost, "/mail-connection/test", func(*matrixOrg) any {
		return api.SendTestEmailRequest{To: "mail-test@contoso.example"}
	}),
	"GET /api/v1/orgs/{orgSlug}/notification-deliveries": orgStatic(http.MethodGet, "/notification-deliveries", nil),

	"GET /api/v1/orgs/{orgSlug}/subscriptions": orgStatic(http.MethodGet, "/subscriptions", nil),
	"POST /api/v1/orgs/{orgSlug}/subscriptions": func(tg target) opRequest {
		return tg.at(http.MethodPost, "/subscriptions", tg.o.subscriptionRequest())
	},
	// The persona's own Subscription; another member's for a persona who
	// isn't a member.
	"PUT /api/v1/orgs/{orgSlug}/subscriptions/{subscriptionId}": func(tg target) opRequest {
		return tg.at(http.MethodPut, "/subscriptions/"+tg.ownSubscription().String(), tg.o.subscriptionRequest())
	},
	"DELETE /api/v1/orgs/{orgSlug}/subscriptions/{subscriptionId}": func(tg target) opRequest {
		return tg.at(http.MethodDelete, "/subscriptions/"+tg.ownSubscription().String(), nil)
	},
	"POST /api/v1/orgs/{orgSlug}/subscription-preview": func(tg target) opRequest {
		return tg.at(http.MethodPost, "/subscription-preview", tg.o.subscriptionRequest().Rule)
	},

	"GET /api/v1/platform/organizations": static(http.MethodGet, "/api/v1/platform/organizations"),
	"POST /api/v1/platform/organizations": func(tg target) opRequest {
		tg.o.s.n++
		return opRequest{method: http.MethodPost, path: "/api/v1/platform/organizations",
			body: api.CreateOrganizationRequest{Name: fmt.Sprintf("Tailspin %d", tg.o.s.n), Slug: fmt.Sprintf("tailspin-%d", tg.o.s.n)}}
	},
	"GET /api/v1/platform/operators": static(http.MethodGet, "/api/v1/platform/operators"),
	"POST /api/v1/platform/operators": func(tg target) opRequest {
		id := tg.o.s.account("Operator to be", uuid.New(), uuid.New())
		var upn string
		if err := tg.o.s.h.pool.QueryRow(tg.o.s.h.t.Context(), `SELECT upn FROM accounts WHERE id = $1`, id).Scan(&upn); err != nil {
			tg.o.s.h.t.Fatal(err)
		}
		return opRequest{method: http.MethodPost, path: "/api/v1/platform/operators", body: api.GrantPlatformOperatorRequest{Upn: upn}}
	},
	"DELETE /api/v1/platform/operators/{accountId}": func(tg target) opRequest {
		return opRequest{method: http.MethodDelete, path: "/api/v1/platform/operators/" + tg.o.s.freshOperator().String()}
	},
	"GET /api/v1/platform/audit": static(http.MethodGet, "/api/v1/platform/audit"),
}

// prepareBulkAs prepares, as b, Clean up expired on a fresh claimed app
// registration with an Expired client secret, which only the Team's owners
// and Organization admins may clean up.
func (o *matrixOrg) prepareBulkAs(b *browser) api.BulkAction {
	h := o.s.h
	h.t.Helper()
	app, _ := o.freshExpiredApp()
	res := h.call(b, http.MethodPost, o.path("/bulk-actions"), api.PrepareBulkActionRequest{
		Action: api.BulkActionName(bulk.CleanUpExpired), Selection: api.BulkSelection{Ids: &[]uuid.UUID{app.Id}},
	})
	wantStatus(h.t, res, http.StatusCreated)
	return decode[api.BulkAction](h.t, res)
}

// ownBulkAction is a request under a fresh bulk action of the persona's
// own, or of the Organization's plain member if the persona isn't a member.
func ownBulkAction(rest string) requestBuilder {
	return func(tg target) opRequest {
		b, ok := tg.o.members[tg.as]
		if !ok {
			b = tg.o.s.browserFor(tg.o.memberID)
		}
		return tg.at(http.MethodGet, "/bulk-actions/"+tg.o.prepareBulkAs(b).Id.String()+rest, nil)
	}
}

// othersBulkAction is a request under a fresh bulk action the
// Organization's plain member prepared: GET, or POST for /start.
func othersBulkAction(rest string) requestBuilder {
	return func(tg target) opRequest {
		a := tg.o.prepareBulkAs(tg.o.s.browserFor(tg.o.memberID))
		if rest == "/start" {
			return tg.at(http.MethodPost, "/bulk-actions/"+a.Id.String()+rest, api.StartBulkActionRequest{})
		}
		return tg.at(http.MethodGet, "/bulk-actions/"+a.Id.String()+rest, nil)
	}
}

// startOwnBulkAction starts a fresh bulk action of the persona's own, of
// one row, so it needs no phrase. The persona's earlier ones are ended
// first, so the most an Account may have running refuses no request.
func startOwnBulkAction(tg target) opRequest {
	b, ok := tg.o.members[tg.as]
	if !ok {
		b = tg.o.s.browserFor(tg.o.memberID)
	}
	tg.o.s.h.exec(`UPDATE bulk_actions SET status = 'finished', ended_at = now() WHERE account_id = $1 AND status = 'running'`, b.accountID)
	return tg.at(http.MethodPost, "/bulk-actions/"+tg.o.prepareBulkAs(b).Id.String()+"/start", api.StartBulkActionRequest{})
}

// startOwnBulkClaim starts, for the Team, a fresh bulk Claim of the
// persona's own, of one fresh app registration the Team owner is an Entra
// owner of, so it needs no phrase. Starting it needs a Team the persona may
// claim for. The persona's earlier ones are ended first, as for
// startOwnBulkAction.
func startOwnBulkClaim(tg target) opRequest {
	b, ok := tg.o.members[tg.as]
	if !ok {
		b = tg.o.s.browserFor(tg.o.memberID)
	}
	h := tg.o.s.h
	h.exec(`UPDATE bulk_actions SET status = 'finished', ended_at = now() WHERE account_id = $1 AND status = 'running'`, b.accountID)
	res := h.call(b, http.MethodPost, tg.o.path("/bulk-actions"), api.PrepareBulkActionRequest{
		Action: api.BulkActionName(bulk.Claim), Selection: api.BulkSelection{Ids: &[]uuid.UUID{tg.o.freshApp().Id}},
	})
	wantStatus(h.t, res, http.StatusCreated)
	a := decode[api.BulkAction](h.t, res)
	return tg.at(http.MethodPost, "/bulk-actions/"+a.Id.String()+"/start", api.StartBulkActionRequest{TeamId: &tg.o.team.Id})
}

// startOwnBulkRequest starts, for the Team, a fresh bulk Request of the
// persona's own, of one fresh app registration, so it needs no phrase.
// Starting it needs a Team the persona may request for, and a
// justification. The persona's earlier ones are ended first, as for
// startOwnBulkAction.
func startOwnBulkRequest(tg target) opRequest {
	b, ok := tg.o.members[tg.as]
	if !ok {
		b = tg.o.s.browserFor(tg.o.memberID)
	}
	h := tg.o.s.h
	h.exec(`UPDATE bulk_actions SET status = 'finished', ended_at = now() WHERE account_id = $1 AND status = 'running'`, b.accountID)
	res := h.call(b, http.MethodPost, tg.o.path("/bulk-actions"), api.PrepareBulkActionRequest{
		Action: api.BulkActionName(bulk.Request), Selection: api.BulkSelection{Ids: &[]uuid.UUID{tg.o.freshApp().Id}},
	})
	wantStatus(h.t, res, http.StatusCreated)
	a := decode[api.BulkAction](h.t, res)
	return tg.at(http.MethodPost, "/bulk-actions/"+a.Id.String()+"/start", api.StartBulkActionRequest{
		TeamId: &tg.o.team.Id, Justification: new("The Team runs it."),
	})
}

// stopTeamOwnersBulkAction stops a fresh bulk action the Team owner
// prepared, running: as it would be once started, without the job.
func stopTeamOwnersBulkAction(tg target) opRequest {
	by := tg.o.teamOwner
	if by == nil {
		by = tg.o.admin
	}
	a := tg.o.prepareBulkAs(by)
	tg.o.s.h.exec(`UPDATE bulk_actions SET status = 'running', started_at = now() WHERE id = $1`, a.Id)
	return tg.at(http.MethodPost, "/bulk-actions/"+a.Id.String()+"/stop", nil)
}

// ownSubscription is a fresh Subscription of the persona's own, or of the
// Organization's plain member if the persona isn't a member.
func (tg target) ownSubscription() uuid.UUID {
	b, ok := tg.o.members[tg.as]
	if !ok {
		b = tg.o.s.browserFor(tg.o.memberID)
	}
	return tg.o.freshSubscription(b).Id
}

// signInFlow are the operations of signing in and out, which every
// visitor may use and which the role matrix doesn't send: signin_test.go
// and session_test.go cover them.
var signInFlow = map[string]string{
	"GET /api/v1/auth/login":          "starts sign-in",
	"GET /api/v1/auth/callback":       "finishes sign-in",
	"GET /api/v1/auth/fake/authorize": "the fake identity provider's page",
	"POST /api/v1/auth/logout":        "ends the caller's own session, so it would end the persona's",
}
