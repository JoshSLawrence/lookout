package httpapi

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/JoshSLawrence/lookout-v3/server/internal/claims"
	"github.com/JoshSLawrence/lookout-v3/server/internal/config"
	"github.com/JoshSLawrence/lookout-v3/server/internal/entra"
	"github.com/JoshSLawrence/lookout-v3/server/internal/mailconn"
	"github.com/JoshSLawrence/lookout-v3/server/internal/notify"
	"github.com/JoshSLawrence/lookout-v3/server/internal/optout"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
)

// apiError is an error response: an api.Error body with a status. It
// stands in for any operation's generated error response types, and
// apitest still checks that the operation documents the status.
type apiError struct {
	status  int
	code    string
	message string
	// retryAfter, if positive, is the Retry-After header of a 429: the
	// whole seconds to wait.
	retryAfter int
}

func (e apiError) visit(w http.ResponseWriter) error {
	if e.retryAfter > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(e.retryAfter))
	}
	writeError(w, e.status, e.code, e.message)
	return nil
}

func badRequest(message string) apiError {
	return apiError{status: http.StatusBadRequest, code: "bad_request", message: message}
}

func unauthorized() apiError {
	return apiError{status: http.StatusUnauthorized, code: notSignedIn.Code, message: notSignedIn.Message}
}

// failure turns an error from package tenancy, entra, mailconn or notify
// into its error response. notFound explains a tenancy.ErrNotFound. Any other error is returned for
// the generic 500.
func failure(err error, notFound string) (apiError, error) {
	if teams, ok := errors.AsType[*tenancy.TeamsNeedOwnerError](err); ok {
		return apiError{status: http.StatusConflict, code: "last_team_owner", message: fmt.Sprintf(
			"This member is the last Team owner of %s. Every Team keeps at least one Team owner, so name a replacement Team owner for each of them.",
			strings.Join(teams.Teams, ", "))}, nil
	}
	if rejected, ok := errors.AsType[*entra.ConnectionRejectedError](err); ok {
		return apiError{status: http.StatusBadRequest, code: "connection_failed",
			message: "Entra wouldn't issue a token for this connection in this Entra tenant, so Lookout can't confirm it belongs there. " + rejected.Problem.Advice()}, nil
	}
	if inUse, ok := errors.AsType[*entra.ConnectionInUseError](err); ok {
		return apiError{status: http.StatusConflict, code: "connection_in_use", message: connectionInUseMessage(inUse)}, nil
	}
	if used, ok := errors.AsType[*entra.KeyVaultConnectionError](err); ok {
		return keyVaultConnectionApp("Entra connection", used.DisplayName), nil
	}
	if used, ok := errors.AsType[*mailconn.KeyVaultConnectionError](err); ok {
		return keyVaultConnectionApp("Mail connection", used.DisplayName), nil
	}
	if limited, ok := errors.AsType[*entra.RateLimitedError](err); ok {
		wait := int(limited.RetryAfter.Seconds()) + 1
		return apiError{status: http.StatusTooManyRequests, code: "rate_limited",
			message: fmt.Sprintf("Test connection runs at most once every %d seconds per Entra tenant. Try again in %d seconds.",
				int(entra.TestInterval.Seconds()), wait),
			retryAfter: wait}, nil
	}
	if claimed, ok := errors.AsType[*mailconn.ClaimedAppError](err); ok {
		return claimedConnectionApp("Mail connection", claimed.AppRegistration, claimed.Team), nil
	}
	if claimed, ok := errors.AsType[*entra.ClaimedAppError](err); ok {
		return claimedConnectionApp("Entra connection", claimed.AppRegistration, claimed.Team), nil
	}
	if errors.Is(err, notify.ErrTestEmailRateLimited) {
		return apiError{status: http.StatusTooManyRequests, code: "test_email_rate_limited",
			message:    "This Organization has sent 5 test emails in the last minute. Wait a minute, then try again.",
			retryAfter: 60}, nil
	}
	type known struct {
		err     error
		status  int
		code    string
		message string
	}
	for _, k := range []known{
		{tenancy.ErrNotFound, http.StatusNotFound, "not_found", notFound},
		{tenancy.ErrForbidden, http.StatusForbidden, "forbidden", "Your role doesn't allow this. Ask a Team owner or an Organization admin, or a Platform operator for platform actions."},
		{tenancy.ErrInvalidName, http.StatusBadRequest, "invalid_name", "Give the Organization a name of 1 to 100 characters."},
		{tenancy.ErrInvalidSlug, http.StatusBadRequest, "invalid_slug", "Use a slug of up to 40 lowercase letters and digits, in words joined by single hyphens, such as contoso-test."},
		{tenancy.ErrSlugTaken, http.StatusConflict, "slug_taken", "Another Organization already uses this slug. Choose a different one."},
		{tenancy.ErrLastAdmin, http.StatusConflict, "last_organization_admin", "An Organization must keep at least one Organization admin. Promote another member to Organization admin first."},
		{tenancy.ErrInvalidEmail, http.StatusBadRequest, "invalid_email", "Enter one email address, such as someone@contoso.example."},
		{tenancy.ErrInvitationExists, http.StatusConflict, "invitation_exists", "An Invitation to this address is already pending or has expired. Resend it from the list of Invitations instead."},
		{tenancy.ErrAlreadyMember, http.StatusConflict, "already_member", "Someone with this UPN is already a member of this Organization."},
		{tenancy.ErrInvitationExpired, http.StatusConflict, "invitation_expired", "This Invitation has expired. Ask an Organization admin to resend it."},
		{tenancy.ErrInvitationAnswered, http.StatusConflict, "invitation_answered", "This Invitation was already accepted, declined or revoked. Send a new one if it's still needed."},
		{tenancy.ErrAlreadyOperator, http.StatusConflict, "already_platform_operator", "This Account is already a Platform operator."},
		{tenancy.ErrOperatorFromConfig, http.StatusConflict, "platform_operator_from_config", "This Platform operator is listed in " + config.EnvPlatformOperators + ", so only deployment config can take the role away. Remove them there and restart Lookout."},
		{tenancy.ErrRevokeSelf, http.StatusConflict, "cannot_revoke_self", "You can't revoke your own Platform operator role. Ask another Platform operator to."},
		{tenancy.ErrTeamNotFound, http.StatusNotFound, "team_not_found", "This Organization has no Team with this ID. Reload the list of Teams."},
		{tenancy.ErrInvalidTeamName, http.StatusBadRequest, "invalid_team_name", "Give the Team a name of 1 to 100 characters."},
		{tenancy.ErrTeamNameTaken, http.StatusConflict, "team_name_taken", "Another Team in this Organization already has this name, ignoring case. Choose a different one."},
		{tenancy.ErrTeamNameMismatch, http.StatusBadRequest, "team_name_mismatch", "Type the Team's name exactly as it's shown to confirm deleting it."},
		{tenancy.ErrAlreadyTeamMember, http.StatusConflict, "already_team_member", "This member is already on the Team. Change their Team role instead."},
		{tenancy.ErrTeamMemberRequired, http.StatusForbidden, "team_member_required", "Only this Team's members and Organization admins can see who's on it. Its Team owners are listed on the Team: ask one of them to add you."},
		{tenancy.ErrInvalidMemberSearch, http.StatusBadRequest, "invalid_member_search", fmt.Sprintf(
			"Search with %d to %d characters of a member's name, email or username, and a limit of 1 to %d.",
			tenancy.MinMemberSearchLength, tenancy.MaxMemberSearchLength, tenancy.MaxMemberSearchLimit)},
		{tenancy.ErrLastTeamOwner, http.StatusConflict, "last_team_owner", "Every Team keeps at least one Team owner. Name a replacement Team owner, or make someone else a Team owner first."},
		{tenancy.ErrReplacementIsSame, http.StatusConflict, "replacement_is_same", "The Account taking over as Team owner must be someone other than the one handing over. Choose another member."},
		{tenancy.ErrReplacementNotMember, http.StatusConflict, "replacement_not_member", "The Account you named to take over as Team owner isn't a member of this Organization. Reload the list of members and choose another."},
		{tenancy.ErrReplacementNotNeeded, http.StatusConflict, "replacement_not_needed", "Name a replacement Team owner only when demoting or removing a Team owner, and only for Teams they're a Team owner of. Reload the page and try again."},
		{tenancy.ErrTransferPlanChanged, http.StatusConflict, "transfer_plan_changed", "Team ownership changed since the preview, so nothing was transferred. Preview the transfer again and check it before applying it."},
		{tenancy.ErrInvalidSyncInterval, http.StatusBadRequest, "invalid_sync_interval", fmt.Sprintf(
			"Set a sync interval of %d to %d seconds.", tenancy.MinSyncIntervalSeconds, tenancy.MaxSyncIntervalSeconds)},
		{tenancy.ErrInvalidListSyncInterval, http.StatusBadRequest, "invalid_list_sync_interval", fmt.Sprintf(
			"Set a list sync interval of %d to %d seconds (5 minutes to an hour). It's apart from the sync interval, which doesn't limit it.",
			tenancy.MinListSyncIntervalSeconds, tenancy.MaxListSyncIntervalSeconds)},
		{tenancy.ErrAmbiguousAddress, http.StatusConflict, "ambiguous_address", "More than one Account has this UPN, so Lookout can't tell which one you mean. Ask whoever runs Lookout to check its Accounts."},
		{mailconn.ErrNotConfigured, http.StatusNotFound, "mail_connection_not_configured", "This Organization has no Mail connection yet. Set one up on the Email page's Mail connection tab first."},
		{mailconn.ErrClientSecretRequired, http.StatusBadRequest, "client_secret_required", "Enter a client secret of the app registration: a new Mail connection needs one."},
		{mailconn.ErrInvalidClientSecret, http.StatusBadRequest, "invalid_client_secret", "Paste the client secret's value, on one line, as Entra showed it when you created it."},
		{mailconn.ErrInvalidSender, http.StatusBadRequest, "invalid_sender_mailbox", "Enter the shared mailbox's address, such as lookout@contoso.example."},
		{mailconn.ErrConflict, http.StatusConflict, "mail_connection_conflict", "Another Organization admin saved the Mail connection at the same time. Reload the page and try again."},
		{notify.ErrInvalidAddress, http.StatusBadRequest, "invalid_email", "Enter one email address, such as someone@contoso.example."},
		{entra.ErrAlreadyRegistered, http.StatusConflict, "entra_tenant_registered", "This Organization already has this Entra tenant. Edit it in the list instead."},
		{entra.ErrCannotRegister, http.StatusConflict, "entra_tenant_unavailable", "Lookout can't register this Entra tenant. Check the tenant ID; if it's right, ask whoever runs Lookout."},
		{entra.ErrConnectionNotConsented, http.StatusBadRequest, "connection_not_consented", "A tenant admin hasn't granted this connection a Microsoft Graph application permission that reads app registrations, so Lookout can't confirm it was set up by this tenant. Grant Application.ReadWrite.All (Tenant-wide), or Application.Read.All and Application.ReadWrite.OwnedBy (Owned-only), as application permissions with admin consent, then save again."},
		{entra.ErrConnectionNotInTenant, http.StatusBadRequest, "connection_not_in_tenant", "This connection's app registration belongs to another Entra tenant. Create a single-tenant app registration in this tenant for the connection, as docs/setup/entra-connection.md describes, and enter its client ID and client secret."},
		{entra.ErrConnectionChanged, http.StatusConflict, "connection_changed", "Someone changed this Entra connection while you were saving yours. Reload, check it, and save again."},
		{entra.ErrInvalidDisplayName, http.StatusBadRequest, "invalid_display_name", "Give the Entra tenant a display name of 1 to 100 characters."},
		{entra.ErrInvalidTenantID, http.StatusBadRequest, "invalid_tenant_id", "Enter the Entra tenant's ID, the GUID on its Overview page in the Entra admin center."},
		{entra.ErrInvalidClientID, http.StatusBadRequest, "invalid_client_id", "Enter the client (application) ID of the connection's app registration, from its Overview page."},
		{entra.ErrInvalidClientSecret, http.StatusBadRequest, "invalid_client_secret", "Enter the value of a client secret of the connection's app registration, not its ID."},
		{entra.ErrClientSecretRequired, http.StatusBadRequest, "client_secret_required", "A new client ID needs a client secret of that app registration too. Enter both."},
		{entra.ErrConfirmationMismatch, http.StatusBadRequest, "confirmation_mismatch", "To remove the Entra tenant, type its display name exactly as shown."},
		{entra.ErrInvalidCursor, http.StatusBadRequest, "invalid_cursor", "cursor isn't one Lookout gave out. Use the nextCursor of the previous page, or leave it out."},
		{tenancy.ErrInvalidTeamCursor, http.StatusBadRequest, "invalid_cursor", "cursor isn't one Lookout gave out for this list. Use the nextCursor of the previous page, asked for with the same q, match and mine, or leave it out."},
		{tenancy.ErrInvalidMemberCursor, http.StatusBadRequest, "invalid_cursor", "cursor isn't one Lookout gave out for this list. Use the nextCursor of the previous page, asked for with the same q, or leave it out."},
		{tenancy.ErrInvalidTeamMemberCursor, http.StatusBadRequest, "invalid_cursor", "cursor isn't one Lookout gave out for this list. Use the nextCursor of the previous page, asked for the same Team with the same q, or leave it out."},
		{notify.ErrInvalidDeliveryCursor, http.StatusBadRequest, "invalid_cursor", "cursor isn't one Lookout gave out for this list. Use the nextCursor of the previous page, or leave it out."},
		{optout.ErrInvalidAdminChoiceCursor, http.StatusBadRequest, "invalid_cursor", "cursor isn't one Lookout gave out for this list. Use the nextCursor of the previous page, or leave it out."},
		{tenancy.ErrInvalidInvitationCursor, http.StatusBadRequest, "invalid_cursor", "cursor isn't one Lookout gave out for this list. Use the nextCursor of the previous page, asked for with the same q, or leave it out."},
		{tenancy.ErrInvalidDifferingCursor, http.StatusBadRequest, "invalid_cursor", "cursor isn't one Lookout gave out for this list. Use the nextCursor of the previous page, asked for with the same q, teamId and differs, or leave it out."},
		{tenancy.ErrInvalidRequestCursor, http.StatusBadRequest, "invalid_cursor", "cursor isn't one Lookout gave out for this list. Use the nextCursor of the previous page, asked for with the same tab, kind, teamId and q, or leave it out."},
		{claims.ErrRotationInProgress, http.StatusConflict, "rotation_in_progress", "Lookout is rotating the client secret of a Rotation binding this would delete, right now. Releasing mid-rotation would leave the new client secret unmanaged, so nothing changed: try again once the rotation is done. It can take several minutes, as Lookout waits for Entra before it writes to Key Vault; Write now, on the binding, ends the wait."},
	} {
		if errors.Is(err, k.err) {
			return apiError{status: k.status, code: k.code, message: k.message}, nil
		}
	}
	return apiError{}, err
}

// connectionInUseMessage refuses to remove an Entra tenant whose Entra
// connection Lookout reaches vaults with, saying each way and what to do
// about it.
func connectionInUseMessage(e *entra.ConnectionInUseError) string {
	on := " on app registrations in other Entra tenants, "
	if e.Bindings.Bindings == 1 {
		on = " on an app registration in another Entra tenant, "
	}
	return inUseMessage("this Entra tenant's Entra connection", on, "the Entra tenant", e.Vaults, e.Setting, e.Bindings)
}

// inUseMessage refuses to remove what, a connection that Lookout reaches these
// vaults with, saying each way and what to do about it. on comes before the
// names of the bindings' app registrations.
func inUseMessage(connection, on, what string, vaults []string, setting bool, b entra.BindingsInUse) string {
	const under = " under Administration › Key Vaults."
	var out []string
	switch len(vaults) {
	case 0:
	case 1:
		out = append(out, "The Registered vault "+vaults[0]+" uses "+connection+". Give it another connection, or remove it,"+under)
	default:
		out = append(out, "Registered vaults use "+connection+": "+strings.Join(vaults, ", ")+". Give each another connection, or remove it,"+under)
	}
	if setting {
		out = append(out, "The setting for unregistered vaults names "+connection+". Choose another connection for it"+under)
	}
	if b.Bindings > 0 {
		apps := named(b.AppNames, b.AppRegistrations)
		teams := make([]string, len(b.PerTeam))
		for i, t := range b.PerTeam {
			teams[i] = fmt.Sprintf("%s %d", t.TeamName, t.Bindings)
		}
		if b.Bindings == 1 {
			out = append(out, fmt.Sprintf("1 Rotation binding%s%s, reaches an unregistered vault with %s. "+
				"Move it to a Registered vault with another connection, or release its app registration, which deletes it.", on, apps, connection))
		} else {
			out = append(out, fmt.Sprintf("%d Rotation bindings%s%s, reach unregistered vaults with %s. By Team: %s. "+
				"Move each to a Registered vault with another connection, or release its app registration, which deletes it.", b.Bindings, on, apps, connection, named(teams, b.Teams)))
		}
	}
	if len(out) == 0 {
		out = append(out, "Lookout now reaches a vault with "+connection+". Reload the page and see which"+under)
	}
	return strings.Join(append(out, "Then remove "+what+"."), " ")
}

// named lists the names there are of total things, and how many more there
// are.
func named(names []string, total int64) string {
	list := strings.Join(names, ", ")
	if more := total - int64(len(names)); more > 0 {
		list += fmt.Sprintf(" and %d more", more)
	}
	return list
}

// claimedConnectionApp refuses a connection whose client ID is that of an
// app registration a Team claims.
func claimedConnectionApp(connection, app, team string) apiError {
	return apiError{status: http.StatusConflict, code: "app_registration_claimed", message: fmt.Sprintf(
		"The app registration %s, whose client ID this is, is claimed by the %s Team, and a connection's app registration can't be claimed. Ask its Team owners or an Organization admin to release it first, or use another app registration for the %s.",
		app, team, connection)}
}

// keyVaultConnectionApp refuses a connection whose client ID is that of one of
// the Organization's Key Vault connections.
func keyVaultConnectionApp(connection, keyVaultConnection string) apiError {
	return apiError{status: http.StatusConflict, code: "client_id_in_use", message: fmt.Sprintf(
		"The Key Vault connection %s has this client ID, and its app registration only reaches vaults. Use another app registration for the %s, or remove the Key Vault connection under Administration › Key Vaults first.",
		keyVaultConnection, connection)}
}

// Each operation that returns an apiError needs its visitor.

func (e apiError) VisitSetDefaultOrganizationResponse(w http.ResponseWriter) error { return e.visit(w) }
func (e apiError) VisitListMyInvitationsResponse(w http.ResponseWriter) error      { return e.visit(w) }
func (e apiError) VisitAcceptInvitationResponse(w http.ResponseWriter) error       { return e.visit(w) }
func (e apiError) VisitDeclineInvitationResponse(w http.ResponseWriter) error      { return e.visit(w) }
func (e apiError) VisitGetOrganizationResponse(w http.ResponseWriter) error        { return e.visit(w) }
func (e apiError) VisitListMembersResponse(w http.ResponseWriter) error            { return e.visit(w) }
func (e apiError) VisitSearchMembersResponse(w http.ResponseWriter) error          { return e.visit(w) }
func (e apiError) VisitSetMemberRoleResponse(w http.ResponseWriter) error          { return e.visit(w) }
func (e apiError) VisitRemoveMemberResponse(w http.ResponseWriter) error           { return e.visit(w) }
func (e apiError) VisitListInvitationsResponse(w http.ResponseWriter) error        { return e.visit(w) }
func (e apiError) VisitCreateInvitationResponse(w http.ResponseWriter) error       { return e.visit(w) }
func (e apiError) VisitResendInvitationResponse(w http.ResponseWriter) error       { return e.visit(w) }
func (e apiError) VisitSetInvitationRoleResponse(w http.ResponseWriter) error      { return e.visit(w) }
func (e apiError) VisitRevokeInvitationResponse(w http.ResponseWriter) error       { return e.visit(w) }
func (e apiError) VisitListOrganizationAuditResponse(w http.ResponseWriter) error  { return e.visit(w) }
func (e apiError) VisitListOrganizationAuditActionsResponse(w http.ResponseWriter) error {
	return e.visit(w)
}
func (e apiError) VisitListAllOrganizationsResponse(w http.ResponseWriter) error   { return e.visit(w) }
func (e apiError) VisitCreateOrganizationResponse(w http.ResponseWriter) error     { return e.visit(w) }
func (e apiError) VisitListPlatformOperatorsResponse(w http.ResponseWriter) error  { return e.visit(w) }
func (e apiError) VisitGrantPlatformOperatorResponse(w http.ResponseWriter) error  { return e.visit(w) }
func (e apiError) VisitRevokePlatformOperatorResponse(w http.ResponseWriter) error { return e.visit(w) }
func (e apiError) VisitListPlatformAuditResponse(w http.ResponseWriter) error      { return e.visit(w) }
func (e apiError) VisitGetMailConnectionResponse(w http.ResponseWriter) error      { return e.visit(w) }
func (e apiError) VisitSetMailConnectionResponse(w http.ResponseWriter) error      { return e.visit(w) }
func (e apiError) VisitSendTestEmailResponse(w http.ResponseWriter) error          { return e.visit(w) }
func (e apiError) VisitListNotificationDeliveriesResponse(w http.ResponseWriter) error {
	return e.visit(w)
}
func (e apiError) VisitListEntraTenantsResponse(w http.ResponseWriter) error     { return e.visit(w) }
func (e apiError) VisitRegisterEntraTenantResponse(w http.ResponseWriter) error  { return e.visit(w) }
func (e apiError) VisitGetEntraTenantResponse(w http.ResponseWriter) error       { return e.visit(w) }
func (e apiError) VisitUpdateEntraTenantResponse(w http.ResponseWriter) error    { return e.visit(w) }
func (e apiError) VisitRemoveEntraTenantResponse(w http.ResponseWriter) error    { return e.visit(w) }
func (e apiError) VisitTestEntraConnectionResponse(w http.ResponseWriter) error  { return e.visit(w) }
func (e apiError) VisitListAppRegistrationsResponse(w http.ResponseWriter) error { return e.visit(w) }
func (e apiError) VisitGetMemberResponse(w http.ResponseWriter) error            { return e.visit(w) }
func (e apiError) VisitPreviewOwnershipTransferResponse(w http.ResponseWriter) error {
	return e.visit(w)
}
func (e apiError) VisitGetAppRegistrationSummaryResponse(w http.ResponseWriter) error {
	return e.visit(w)
}
func (e apiError) VisitTransferOwnershipResponse(w http.ResponseWriter) error { return e.visit(w) }
func (e apiError) VisitListTeamsResponse(w http.ResponseWriter) error         { return e.visit(w) }
func (e apiError) VisitCreateTeamResponse(w http.ResponseWriter) error        { return e.visit(w) }
func (e apiError) VisitGetTeamResponse(w http.ResponseWriter) error           { return e.visit(w) }
func (e apiError) VisitDeleteTeamResponse(w http.ResponseWriter) error        { return e.visit(w) }
func (e apiError) VisitListTeamMembersResponse(w http.ResponseWriter) error   { return e.visit(w) }
func (e apiError) VisitAddTeamMemberResponse(w http.ResponseWriter) error     { return e.visit(w) }
func (e apiError) VisitSetTeamMemberRoleResponse(w http.ResponseWriter) error { return e.visit(w) }
func (e apiError) VisitRemoveTeamMemberResponse(w http.ResponseWriter) error  { return e.visit(w) }
func (e apiError) VisitGetOrganizationDefaultsResponse(w http.ResponseWriter) error {
	return e.visit(w)
}
func (e apiError) VisitSetOrganizationDefaultsResponse(w http.ResponseWriter) error {
	return e.visit(w)
}
func (e apiError) VisitListRotationOverridesResponse(w http.ResponseWriter) error {
	return e.visit(w)
}
func (e apiError) VisitGetAppRegistrationResponse(w http.ResponseWriter) error { return e.visit(w) }
func (e apiError) VisitRefreshAppRegistrationResponse(w http.ResponseWriter) error {
	return e.visit(w)
}
func (e apiError) VisitSetAppRegistrationNoteResponse(w http.ResponseWriter) error {
	return e.visit(w)
}
func (e apiError) VisitSetClientSecretNoteResponse(w http.ResponseWriter) error { return e.visit(w) }
func (e apiError) VisitSetAppRegistrationExemptionResponse(w http.ResponseWriter) error {
	return e.visit(w)
}
func (e apiError) VisitRemoveAppRegistrationExemptionResponse(w http.ResponseWriter) error {
	return e.visit(w)
}
func (e apiError) VisitSetClientSecretExemptionResponse(w http.ResponseWriter) error {
	return e.visit(w)
}
func (e apiError) VisitRemoveClientSecretExemptionResponse(w http.ResponseWriter) error {
	return e.visit(w)
}
