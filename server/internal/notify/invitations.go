package notify

import (
	"context"

	"github.com/jackc/pgx/v5"

	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
)

// InvitationMailer implements tenancy.InvitationMailer: it records an
// Invitation event, addressed to the invited address, in the transaction
// that sends or resends the Invitation, to be sent once it commits. A bulk
// Resend's is too, as its row commits: an Invitation is to one address and
// never merges, so it isn't held to go with the bulk action's others
// (§8.7), and one revoked or accepted after its row is never sent a stale
// one at the end.
type InvitationMailer struct {
	Recorder *Recorder
	// PublicBaseURL is LOOKOUT_PUBLIC_BASE_URL. The email links to the
	// Account page under it.
	PublicBaseURL string
}

var _ tenancy.InvitationMailer = InvitationMailer{}

// SendInvitation implements tenancy.InvitationMailer.
func (im InvitationMailer) SendInvitation(ctx context.Context, tx pgx.Tx, e tenancy.InvitationEmail) error {
	_, err := im.Recorder.Record(ctx, tx, e.OrganizationID, Event{
		Kind:      KindInvitation,
		Addresses: []string{e.To},
		Data: InvitationData{
			OrganizationName: e.OrganizationName,
			Role:             string(e.Role),
			InvitedBy:        e.InvitedBy,
			ExpiresAt:        e.ExpiresAt,
			AccountURL:       im.PublicBaseURL + "/account",
		},
	})
	return err
}
