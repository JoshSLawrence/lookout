package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/JoshSLawrence/lookout-v3/server/internal/session"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
)

// The authorization layer. Every route under OrgPrefix is scoped to the
// Organization its {orgSlug} names, and every route under PlatformPrefix
// is for Platform operators. authorize runs in front of each of them, after
// routing, and before the handler:
//
//   - Under OrgPrefix it resolves the signed-in Account's membership of the
//     Organization. A non-member gets the same 404 as for an Organization
//     that doesn't exist, so an Organization's existence never leaks; being
//     a Platform operator changes nothing. A member gets 403 from routes
//     that need an Organization admin. Handlers read the membership with
//     membershipFrom, and pass its Organization ID to every query. Routes
//     that change Teams are open to every member here, and package tenancy
//     checks the Team role (TeamRoutes), as it does for reading a Team's
//     member list (in OrgMemberRoutes); likewise routes that edit Notes,
//     which package notes authorizes (NoteRoutes), and those that claim,
//     release and request app registrations, which package claims
//     authorizes (ClaimRoutes), those for Membership requests, which
//     package tenancy authorizes (MembershipRequestRoutes), and those
//     that configure rotation, which
//     package bindings authorizes (BindingRoutes), those for
//     Subscriptions, which package subscriptions scopes to the Account's
//     own (SubscriptionRoutes), and those of a
//     member's own Organization digest, which package digest scopes to
//     them (DigestRoutes), and those of a Team's or app registration's
//     Activity, which package tenancy authorizes (ActivityRoutes), and
//     those of Team members' Opt-outs, which package optout authorizes
//     (TeamEmailRoutes), and those of bulk actions, which package bulk
//     authorizes (BulkActionRoutes).
//   - Under PlatformPrefix it requires the Platform operator role.
const (
	OrgPrefix      = "/api/v1/orgs/"
	PlatformPrefix = "/api/v1/platform/"
)

// OrgMemberRoutes are the Organization-scoped routes, as ServeMux patterns,
// that any Organization member may use. Every other route under OrgPrefix
// needs an Organization admin, so a new route is admin-only until it's
// listed here.
//
// The member directory, GET members and GET members/{accountId}, is
// deliberately not here: every member with their role, sign-ins and Teams
// is for Organization admins (ADR-0012).
var OrgMemberRoutes = map[string]bool{
	"GET " + OrgPrefix + "{orgSlug}": true,
	// Members find people by name, such as to add them to a Team, without
	// browsing the member directory: at most 20, and only who they are.
	"GET " + OrgPrefix + "{orgSlug}/member-search": true,
	// Every member sees every Team, with its Team owners.
	"GET " + OrgPrefix + "{orgSlug}/teams":          true,
	"GET " + OrgPrefix + "{orgSlug}/teams/{teamId}": true,
	// A Team's member list is for its own Team members and Organization
	// admins: package tenancy answers anyone else ErrTeamMemberRequired
	// (ListTeamMembers there).
	"GET " + OrgPrefix + "{orgSlug}/teams/{teamId}/members": true,
	// So are the Registered vaults shared with a Team, without their
	// connections (package keyvaults, SharedWith).
	"GET " + OrgPrefix + "{orgSlug}/teams/{teamId}/key-vaults": true,
	// And a Team's defaults for its Rotation bindings (package tenancy,
	// TeamRotationDefaults).
	"GET " + OrgPrefix + "{orgSlug}/teams/{teamId}/rotation-defaults": true,
	// Members browse the master list, which names each app registration's
	// Entra tenant, and its counts, for any Team as its Team filter is.
	// Changing Entra tenants is for admins.
	"GET " + OrgPrefix + "{orgSlug}/entra-tenants":                         true,
	"GET " + OrgPrefix + "{orgSlug}/entra-tenants/{tenantId}":              true,
	"GET " + OrgPrefix + "{orgSlug}/app-registrations":                     true,
	"GET " + OrgPrefix + "{orgSlug}/app-registration-summary":              true,
	"GET " + OrgPrefix + "{orgSlug}/app-registrations/{appRegistrationId}": true,
	// A Rotation binding is as its app registration lists it: package
	// bindings leaves out what the Account may not see (Binding.SeesVault).
	"GET " + OrgPrefix + "{orgSlug}/app-registrations/{appRegistrationId}/bindings/{bindingId}": true,
	// Any member may refresh an app registration from Entra, rate-limited.
	"POST " + OrgPrefix + "{orgSlug}/app-registrations/{appRegistrationId}/refresh": true,
	// Team owners need the Organization defaults to create Rotation
	// bindings. Only Organization admins change them.
	"GET " + OrgPrefix + "{orgSlug}/defaults": true,
	// Members see their own Teams' claim requests; package claims filters
	// them. Organization admins see every one.
	"GET " + OrgPrefix + "{orgSlug}/claim-requests": true,
	// The Requests view's list and counts: package tenancy scopes both to
	// what the lists by kind let the Account see (ListRequests there).
	"GET " + OrgPrefix + "{orgSlug}/requests":        true,
	"GET " + OrgPrefix + "{orgSlug}/requests/counts": true,
	// The Rotation bindings that differ from the current defaults, and how
	// many: package tenancy gives a Team owner their own Teams', and answers
	// a member who owns none ErrForbidden (ListDifferingBindings there).
	"GET " + OrgPrefix + "{orgSlug}/rotation-bindings":        true,
	"GET " + OrgPrefix + "{orgSlug}/rotation-bindings/counts": true,
	// Members see when Team digests go out, and in which time zone. Only
	// Organization admins change the time zone.
	"GET " + OrgPrefix + "{orgSlug}/time-zone":             true,
	"GET " + OrgPrefix + "{orgSlug}/teams/{teamId}/digest": true,
	// Members see what Lookout does with orphaned client secrets. Only
	// Organization admins change it.
	"GET " + OrgPrefix + "{orgSlug}/orphan-handling": true,
	// The audit log's action groups are the same for everyone, and Team
	// activity filters by them too. Only Organization admins read the
	// Organization's audit log.
	"GET " + OrgPrefix + "{orgSlug}/audit/actions": true,
}

// TeamRoutes are the Organization-scoped routes, as ServeMux patterns, that
// change Teams. Any Organization member may reach them, because Team owners
// needn't be Organization admins: package tenancy authorizes each one,
// reading the Account's Team role, or that it's an Organization admin,
// inside the transaction that makes the change, under the Organization's
// lock.
var TeamRoutes = map[string]bool{
	"POST " + OrgPrefix + "{orgSlug}/teams":                                  true,
	"POST " + OrgPrefix + "{orgSlug}/teams/{teamId}/delete":                  true,
	"POST " + OrgPrefix + "{orgSlug}/teams/{teamId}/members":                 true,
	"PUT " + OrgPrefix + "{orgSlug}/teams/{teamId}/members/{accountId}/role": true,
	"DELETE " + OrgPrefix + "{orgSlug}/teams/{teamId}/members/{accountId}":   true,
	// Package digest authorizes these the same way, through
	// tenancy.LockTeam.
	"PUT " + OrgPrefix + "{orgSlug}/teams/{teamId}/digest":       true,
	"POST " + OrgPrefix + "{orgSlug}/teams/{teamId}/digest/send": true,
	// Package tenancy authorizes changing a Team's defaults for its
	// Rotation bindings itself, through lockTeamToManage.
	"PUT " + OrgPrefix + "{orgSlug}/teams/{teamId}/rotation-defaults": true,
	// And package extraaddress these: a Team's extra addresses.
	"POST " + OrgPrefix + "{orgSlug}/teams/{teamId}/email/addresses":               true,
	"PATCH " + OrgPrefix + "{orgSlug}/teams/{teamId}/email/addresses/{addressId}":  true,
	"DELETE " + OrgPrefix + "{orgSlug}/teams/{teamId}/email/addresses/{addressId}": true,
}

// NoteRoutes are the Organization-scoped routes, as ServeMux patterns, that
// edit Notes. Any Organization member may reach them, because Team members
// will edit the Notes on their Team's app registrations without being
// Organization admins: package notes decides who may edit each Note
// (authorizeEdit there), inside the transaction that saves it.
var NoteRoutes = map[string]bool{
	"PUT " + OrgPrefix + "{orgSlug}/app-registrations/{appRegistrationId}/note":                                 true,
	"PUT " + OrgPrefix + "{orgSlug}/app-registrations/{appRegistrationId}/client-secrets/{clientSecretId}/note": true,
	"PUT " + OrgPrefix + "{orgSlug}/app-registrations/{appRegistrationId}/bindings/{bindingId}/note":            true,
}

// BindingRoutes are the Organization-scoped routes, as ServeMux patterns,
// that create, edit and delete Rotation bindings, force rotations and cleanups, hurry a rotation that's waiting, and repair
// Broken bindings. Any Organization member may reach them, because Team
// owners needn't be Organization admins: package bindings authorizes each
// one, reading the Account's Organization role and Team role inside the
// transaction that makes the change, under the Organization's lock.
var BindingRoutes = map[string]bool{
	"POST " + OrgPrefix + "{orgSlug}/app-registrations/{appRegistrationId}/bindings":                                            true,
	"PUT " + OrgPrefix + "{orgSlug}/app-registrations/{appRegistrationId}/bindings/{bindingId}":                                 true,
	"DELETE " + OrgPrefix + "{orgSlug}/app-registrations/{appRegistrationId}/bindings/{bindingId}":                              true,
	"POST " + OrgPrefix + "{orgSlug}/app-registrations/{appRegistrationId}/bindings/{bindingId}/rotate":                         true,
	"POST " + OrgPrefix + "{orgSlug}/app-registrations/{appRegistrationId}/bindings/{bindingId}/write-now":                      true,
	"POST " + OrgPrefix + "{orgSlug}/app-registrations/{appRegistrationId}/bindings/{bindingId}/repair":                         true,
	"POST " + OrgPrefix + "{orgSlug}/app-registrations/{appRegistrationId}/bindings/{bindingId}/client-secrets/{keyId}/cleanup": true,
	"POST " + OrgPrefix + "{orgSlug}/app-registrations/{appRegistrationId}/client-secrets/clean-up-expired":                     true,
}

// ClaimRoutes are the Organization-scoped routes, as ServeMux patterns,
// that claim, release and transfer app registrations, submit and cancel claim
// requests, decide and cancel Transfer requests, and set and remove
// exemptions. Any Organization member may
// reach them, because Team owners needn't be Organization admins: package
// claims, or package exemptions, authorizes each one,
// reading the Account's Organization role and Team role inside the
// transaction that makes the change, under the Organization's lock.
// Approving and denying claim requests stay with Organization admins.
var ClaimRoutes = map[string]bool{
	"POST " + OrgPrefix + "{orgSlug}/app-registrations/{appRegistrationId}/claim":           true,
	"POST " + OrgPrefix + "{orgSlug}/app-registrations/{appRegistrationId}/release":         true,
	"GET " + OrgPrefix + "{orgSlug}/app-registrations/{appRegistrationId}/transfer-preview": true,
	"POST " + OrgPrefix + "{orgSlug}/app-registrations/{appRegistrationId}/transfer":        true,
	"POST " + OrgPrefix + "{orgSlug}/app-registrations/{appRegistrationId}/claim-requests":  true,
	"POST " + OrgPrefix + "{orgSlug}/claim-requests/{claimRequestId}/cancel":                true,
	// Transfer requests are accepted and declined by the receiving Team's
	// owners, and cancelled by their sender or the giving Team's owners
	// (package claims).
	"GET " + OrgPrefix + "{orgSlug}/transfer-requests/{transferRequestId}/preview":  true,
	"POST " + OrgPrefix + "{orgSlug}/transfer-requests/{transferRequestId}/accept":  true,
	"POST " + OrgPrefix + "{orgSlug}/transfer-requests/{transferRequestId}/decline": true,
	"POST " + OrgPrefix + "{orgSlug}/transfer-requests/{transferRequestId}/cancel":  true,
	// Exemptions are made under a claim, by the claiming Team's owners
	// (package exemptions).
	"PUT " + OrgPrefix + "{orgSlug}/app-registrations/{appRegistrationId}/exemption":                                    true,
	"DELETE " + OrgPrefix + "{orgSlug}/app-registrations/{appRegistrationId}/exemption":                                 true,
	"PUT " + OrgPrefix + "{orgSlug}/app-registrations/{appRegistrationId}/client-secrets/{clientSecretId}/exemption":    true,
	"DELETE " + OrgPrefix + "{orgSlug}/app-registrations/{appRegistrationId}/client-secrets/{clientSecretId}/exemption": true,
}

// MembershipRequestRoutes are the Organization-scoped routes, as ServeMux
// patterns, for Membership requests. Any Organization member may reach
// them: any member who isn't on a Team may ask to join it, Team owners
// needn't be Organization admins to decide requests to join their Team,
// and only the requester cancels one. Package tenancy authorizes each,
// reading the Account's Organization role and Team role inside the
// transaction that makes the change, under the Organization's lock, and
// scopes the list to what the Account may see.
var MembershipRequestRoutes = map[string]bool{
	"POST " + OrgPrefix + "{orgSlug}/teams/{teamId}/membership-requests":                true,
	"GET " + OrgPrefix + "{orgSlug}/membership-requests":                                true,
	"POST " + OrgPrefix + "{orgSlug}/membership-requests/{membershipRequestId}/approve": true,
	"POST " + OrgPrefix + "{orgSlug}/membership-requests/{membershipRequestId}/deny":    true,
	"POST " + OrgPrefix + "{orgSlug}/membership-requests/{membershipRequestId}/cancel":  true,
}

// DigestRoutes are the Organization-scoped routes, as ServeMux patterns,
// of a member's own Organization digest. Any Organization member may reach
// them: package digest reads and changes only the acting member's own, and
// sends the Organization digest to the member alone, or, for an
// Organization admin only, which it checks under the Organization's lock,
// to everyone who receives it. (A Team digest changes through
// TeamRoutes.)
var DigestRoutes = map[string]bool{
	"GET " + OrgPrefix + "{orgSlug}/organization-digest":       true,
	"PUT " + OrgPrefix + "{orgSlug}/organization-digest":       true,
	"POST " + OrgPrefix + "{orgSlug}/organization-digest/send": true,
}

// SubscriptionRoutes are the Organization-scoped routes, as ServeMux
// patterns, for Subscriptions. Any Organization member may reach them:
// every member manages their own Account's Subscriptions, which package
// subscriptions scopes each request to.
var SubscriptionRoutes = map[string]bool{
	"GET " + OrgPrefix + "{orgSlug}/subscriptions":                     true,
	"POST " + OrgPrefix + "{orgSlug}/subscriptions":                    true,
	"PUT " + OrgPrefix + "{orgSlug}/subscriptions/{subscriptionId}":    true,
	"DELETE " + OrgPrefix + "{orgSlug}/subscriptions/{subscriptionId}": true,
	"POST " + OrgPrefix + "{orgSlug}/subscription-preview":             true,
}

// TeamEmailRoutes are the Organization-scoped routes, as ServeMux patterns,
// of Team members' Opt-outs. Any Organization member may reach them:
// package optout lists and changes only the acting member's own choices,
// on Teams they're on, checking the Team role under the Organization's
// lock, and lets only a Team's members and Organization admins read who
// gets its email, and only its Team owners and Organization admins see
// each member's choices.
var TeamEmailRoutes = map[string]bool{
	"GET " + OrgPrefix + "{orgSlug}/team-email":              true,
	"GET " + OrgPrefix + "{orgSlug}/teams/{teamId}/email":    true,
	"PUT " + OrgPrefix + "{orgSlug}/teams/{teamId}/email/me": true,
}

// BulkActionRoutes are the Organization-scoped routes, as ServeMux
// patterns, of bulk actions. Any Organization member may reach them: package
// bulk lets a member prepare one, checking each row as them, start only one
// they prepared, and read and stop only their own, and an Organization admin
// read and stop anyone's, and list everyone's.
var BulkActionRoutes = map[string]bool{
	"GET " + OrgPrefix + "{orgSlug}/bulk-actions":                       true,
	"POST " + OrgPrefix + "{orgSlug}/bulk-actions":                      true,
	"GET " + OrgPrefix + "{orgSlug}/bulk-actions/{bulkActionId}":        true,
	"GET " + OrgPrefix + "{orgSlug}/bulk-actions/{bulkActionId}/items":  true,
	"POST " + OrgPrefix + "{orgSlug}/bulk-actions/{bulkActionId}/start": true,
	"POST " + OrgPrefix + "{orgSlug}/bulk-actions/{bulkActionId}/stop":  true,
}

// ActivityRoutes are the Organization-scoped routes, as ServeMux patterns,
// of a Team's and an app registration's Activity: the part of the audit log
// related to it. Any Organization member may reach them, because Team
// members needn't be Organization admins: package tenancy lets through the
// Team's members, or those of the Team that claims the app registration
// now, and Organization admins, and answers everyone else 404. The
// Organization's whole audit log stays with Organization admins.
var ActivityRoutes = map[string]bool{
	"GET " + OrgPrefix + "{orgSlug}/teams/{teamId}/activity":                        true,
	"GET " + OrgPrefix + "{orgSlug}/app-registrations/{appRegistrationId}/activity": true,
}

// MemberRouteLists are the route lists above, by name: every route any
// Organization member may reach, each of which the package its list names
// authorizes past here. A list opens its routes only once it's here, and
// the role matrix test fails while a list is missing (memberRouteLists).
var MemberRouteLists = map[string]map[string]bool{
	"OrgMemberRoutes": OrgMemberRoutes, "TeamRoutes": TeamRoutes, "NoteRoutes": NoteRoutes,
	"BindingRoutes": BindingRoutes, "ClaimRoutes": ClaimRoutes, "MembershipRequestRoutes": MembershipRequestRoutes,
	"DigestRoutes": DigestRoutes, "SubscriptionRoutes": SubscriptionRoutes, "TeamEmailRoutes": TeamEmailRoutes,
	"BulkActionRoutes": BulkActionRoutes, "ActivityRoutes": ActivityRoutes,
}

// MemberReachable reports whether any Organization member may reach route,
// a ServeMux pattern: whether one of MemberRouteLists has it. Every other
// route under OrgPrefix needs an Organization admin.
func MemberReachable(route string) bool {
	for _, routes := range MemberRouteLists {
		if routes[route] {
			return true
		}
	}
	return false
}

func (s *Server) authorize(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.Pattern
		if _, p, ok := strings.Cut(path, " "); ok {
			path = p
		}
		org := strings.HasPrefix(path, OrgPrefix)
		platform := strings.HasPrefix(path, PlatformPrefix)
		if !org && !platform {
			next.ServeHTTP(w, r)
			return
		}

		ctx := r.Context()
		sess, ok := session.FromContext(ctx)
		if !ok {
			writeError(w, http.StatusUnauthorized, notSignedIn.Code, notSignedIn.Message)
			return
		}

		if platform {
			if !sess.IsPlatformOperator {
				writeError(w, http.StatusForbidden, "platform_operator_required",
					"Only Platform operators can use the operator console. Ask a Platform operator to grant you the role.")
				return
			}
			next.ServeHTTP(w, r)
			return
		}

		m, err := s.Tenancy.Membership(ctx, sess.Account.ID, r.PathValue("orgSlug"))
		if errors.Is(err, tenancy.ErrNotFound) {
			writeError(w, http.StatusNotFound, "organization_not_found", orgNotFoundMessage)
			return
		}
		if err != nil {
			s.internalError(w, r, err)
			return
		}
		if !MemberReachable(r.Pattern) && !m.IsAdmin() {
			writeError(w, http.StatusForbidden, "organization_admin_required",
				"Only Organization admins can do this. Ask one of this Organization's admins.")
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(ctx, membershipKey{}, m)))
	})
}

const orgNotFoundMessage = "There's no Organization with this slug that you're a member of. Check the address, or ask an Organization admin to invite you."

type membershipKey struct{}

// membershipFrom returns the membership that authorize resolved for an
// Organization-scoped request.
func membershipFrom(ctx context.Context) (tenancy.Membership, error) {
	m, ok := ctx.Value(membershipKey{}).(tenancy.Membership)
	if !ok {
		return tenancy.Membership{}, fmt.Errorf("no Organization membership in the request context: is the route under %s?", OrgPrefix)
	}
	return m, nil
}
