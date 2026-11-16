package httpapi

import (
	"errors"
	"net/http"

	"github.com/JoshSLawrence/lookout-v3/server/internal/config"
	"github.com/JoshSLawrence/lookout-v3/server/internal/mailconn"
	"github.com/JoshSLawrence/lookout-v3/server/internal/notify"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
)

// apiError is an error response: an api.Error body with a status. It
// stands in for any operation's generated error response types, and
// apitest still checks that the operation documents the status.
type apiError struct {
	status  int
	code    string
	message string
}

func (e apiError) visit(w http.ResponseWriter) error {
	if e.status == http.StatusTooManyRequests {
		w.Header().Set("Retry-After", "60")
	}
	writeError(w, e.status, e.code, e.message)
	return nil
}

func badRequest(message string) apiError {
	return apiError{http.StatusBadRequest, "bad_request", message}
}

func unauthorized() apiError {
	return apiError{http.StatusUnauthorized, notSignedIn.Code, notSignedIn.Message}
}

// failure turns an error from package tenancy, mailconn or notify into its
// error response.
// notFound explains a tenancy.ErrNotFound. Any other error is returned for
// the generic 500.
func failure(err error, notFound string) (apiError, error) {
	type known struct {
		err     error
		status  int
		code    string
		message string
	}
	for _, k := range []known{
		{tenancy.ErrNotFound, http.StatusNotFound, "not_found", notFound},
		{tenancy.ErrForbidden, http.StatusForbidden, "forbidden", "Your role doesn't allow this. Ask an Organization admin, or a Platform operator for platform actions."},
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
		{tenancy.ErrAmbiguousAddress, http.StatusConflict, "ambiguous_address", "More than one Account has this UPN, so Lookout can't tell which one you mean. Ask whoever runs Lookout to check its Accounts."},
		{mailconn.ErrNotConfigured, http.StatusNotFound, "mail_connection_not_configured", "This Organization has no Mail connection yet. Set one up on the Mail connection page first."},
		{mailconn.ErrClientSecretRequired, http.StatusBadRequest, "client_secret_required", "Enter a client secret of the app registration: a new Mail connection needs one."},
		{mailconn.ErrInvalidClientSecret, http.StatusBadRequest, "invalid_client_secret", "Paste the client secret's value, on one line, as Entra showed it when you created it."},
		{mailconn.ErrInvalidSender, http.StatusBadRequest, "invalid_sender_mailbox", "Enter the shared mailbox's address, such as lookout@contoso.example."},
		{mailconn.ErrConflict, http.StatusConflict, "mail_connection_conflict", "Another Organization admin saved the Mail connection at the same time. Reload the page and try again."},
		{notify.ErrInvalidAddress, http.StatusBadRequest, "invalid_email", "Enter one email address, such as someone@contoso.example."},
		{notify.ErrTestEmailRateLimited, http.StatusTooManyRequests, "test_email_rate_limited", "This Organization has sent 5 test emails in the last minute. Wait a minute, then try again."},
	} {
		if errors.Is(err, k.err) {
			return apiError{k.status, k.code, k.message}, nil
		}
	}
	return apiError{}, err
}

// Each operation that returns an apiError needs its visitor.

func (e apiError) VisitSetDefaultOrganizationResponse(w http.ResponseWriter) error { return e.visit(w) }
func (e apiError) VisitListMyInvitationsResponse(w http.ResponseWriter) error      { return e.visit(w) }
func (e apiError) VisitAcceptInvitationResponse(w http.ResponseWriter) error       { return e.visit(w) }
func (e apiError) VisitDeclineInvitationResponse(w http.ResponseWriter) error      { return e.visit(w) }
func (e apiError) VisitGetOrganizationResponse(w http.ResponseWriter) error        { return e.visit(w) }
func (e apiError) VisitListMembersResponse(w http.ResponseWriter) error            { return e.visit(w) }
func (e apiError) VisitSetMemberRoleResponse(w http.ResponseWriter) error          { return e.visit(w) }
func (e apiError) VisitRemoveMemberResponse(w http.ResponseWriter) error           { return e.visit(w) }
func (e apiError) VisitListInvitationsResponse(w http.ResponseWriter) error        { return e.visit(w) }
func (e apiError) VisitCreateInvitationResponse(w http.ResponseWriter) error       { return e.visit(w) }
func (e apiError) VisitResendInvitationResponse(w http.ResponseWriter) error       { return e.visit(w) }
func (e apiError) VisitRevokeInvitationResponse(w http.ResponseWriter) error       { return e.visit(w) }
func (e apiError) VisitListOrganizationAuditResponse(w http.ResponseWriter) error  { return e.visit(w) }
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
