package notify

import (
	"context"

	"github.com/jackc/pgx/v5"

	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
)

// InvitationMailer implements tenancy.InvitationMailer: it records an
// Invitation event, addressed to the invited address, in the transaction
// that sends or resends the Invitation. A bulk Resend's is held, and sent
// once the bulk action ends (§8.7).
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
		// A bulk Resend's are held until it ends, then sent each on its
		// own: an Invitation is to one address, and never merges.
		BulkActionID: e.BulkActionID,
	})
	return err
}
