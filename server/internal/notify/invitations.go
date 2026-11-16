package notify

import (
	"context"

	"github.com/jackc/pgx/v5"

	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
)

// InvitationMailer implements tenancy.InvitationMailer: it records an
// Invitation event, addressed to the invited address, in the transaction
// that sends or resends the Invitation.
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
			InvitedBy:        e.InvitedBy,
			ExpiresAt:        e.ExpiresAt,
			AccountURL:       im.PublicBaseURL + "/account",
		},
	})
	return err
}
