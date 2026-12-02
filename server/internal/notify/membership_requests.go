package notify

import (
	"context"
	"net/url"

	"github.com/jackc/pgx/v5"

	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
)

// MembershipRequestMailer implements tenancy.MembershipRequestMailer: it
// records the Membership request events in the transaction that submits or
// decides the request.
type MembershipRequestMailer struct {
	Recorder *Recorder
	// PublicBaseURL is LOOKOUT_PUBLIC_BASE_URL, which the emails link
	// under.
	PublicBaseURL string
}

var _ tenancy.MembershipRequestMailer = MembershipRequestMailer{}

// MembershipRequestSubmitted implements tenancy.MembershipRequestMailer. It
// goes to the Team's Team owners, each once, as they are when it's
// delivered. (Every Team keeps at least one.)
func (mm MembershipRequestMailer) MembershipRequestSubmitted(ctx context.Context, tx pgx.Tx, e tenancy.MembershipRequestSubmittedEmail) error {
	_, err := mm.Recorder.Record(ctx, tx, e.OrganizationID, Event{
		Kind:         KindMembershipRequestSubmitted,
		TeamOwnersOf: &e.TeamID,
		Data: MembershipRequestSubmittedData{
			OrganizationName: e.OrganizationName,
			TeamName:         e.TeamName,
			RequestedBy:      e.RequestedBy,
			Message:          e.Message,
			RequestsURL: mm.PublicBaseURL + "/o/" + e.OrganizationSlug + "/requests?" +
				url.Values{"kind": {"membership"}, "teamId": {e.TeamID.String()}}.Encode(),
		},
	})
	return err
}

// MembershipRequestDecided implements tenancy.MembershipRequestMailer. It
// goes to the requester's address: for a bulk action's row, once the bulk
// action ends.
func (mm MembershipRequestMailer) MembershipRequestDecided(ctx context.Context, tx pgx.Tx, e tenancy.MembershipRequestDecidedEmail) error {
	_, err := mm.Recorder.Record(ctx, tx, e.OrganizationID, Event{
		Kind:      KindMembershipRequestDecided,
		Addresses: []string{e.To},
		Data: MembershipRequestDecidedData{
			OrganizationName: e.OrganizationName,
			TeamName:         e.TeamName,
			Approved:         e.Approved,
			Automatic:        e.Automatic,
			DecidedBy:        e.DecidedBy,
			Reason:           e.Reason,
			TeamURL:          mm.PublicBaseURL + "/o/" + e.OrganizationSlug + "/teams/" + e.TeamID.String(),
		},
		BulkActionID: e.BulkActionID,
	})
	return err
}
