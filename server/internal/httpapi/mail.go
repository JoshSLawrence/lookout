package httpapi

import (
	"context"
	"errors"
	"time"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/logging"
	"github.com/JoshSLawrence/lookout-v3/server/internal/mailconn"
	"github.com/JoshSLawrence/lookout-v3/server/internal/notify"
	"github.com/JoshSLawrence/lookout-v3/server/internal/selfrotation"
)

// The Mail connection and delivery log handlers. Every one is for
// Organization admins only; authorize has checked that.

// GetMailConnection implements GET /api/v1/orgs/{orgSlug}/mail-connection.
func (s *Server) GetMailConnection(ctx context.Context, _ api.GetMailConnectionRequestObject) (api.GetMailConnectionResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	row, err := s.MailConnections.Get(ctx, m)
	if err != nil {
		return failure(err, orgNotFoundMessage)
	}
	v, err := s.SelfRotation.ForMail(ctx, m)
	if err != nil {
		return failure(err, orgNotFoundMessage)
	}
	return api.GetMailConnection200JSONResponse(mailConnectionJSON(row, v)), nil
}

// SetMailConnection implements PUT /api/v1/orgs/{orgSlug}/mail-connection.
func (s *Server) SetMailConnection(ctx context.Context, req api.SetMailConnectionRequestObject) (api.SetMailConnectionResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	in := mailconn.Settings{
		TenantID:      req.Body.TenantId,
		ClientID:      req.Body.ClientId,
		SenderMailbox: req.Body.SenderMailbox,
	}
	if req.Body.ClientSecret != nil {
		in.ClientSecret = logging.Secret(*req.Body.ClientSecret)
	}
	row, err := s.MailConnections.Set(ctx, m, in)
	if err != nil {
		return failure(err, orgNotFoundMessage)
	}
	v, err := s.SelfRotation.ForMail(ctx, m)
	if err != nil {
		return failure(err, orgNotFoundMessage)
	}
	return api.SetMailConnection200JSONResponse(mailConnectionJSON(row, v)), nil
}

// SendTestEmail implements POST /api/v1/orgs/{orgSlug}/mail-connection/test.
func (s *Server) SendTestEmail(ctx context.Context, req api.SendTestEmailRequestObject) (api.SendTestEmailResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	row, err := s.Notifications.SendTestEmail(ctx, m, accountName(ctx), req.Body.To)
	if err != nil {
		return failure(err, orgNotFoundMessage)
	}
	return api.SendTestEmail200JSONResponse(deliveryJSON(dbq.ListDeliveriesRow(row))), nil
}

// ListNotificationDeliveries implements GET /api/v1/orgs/{orgSlug}/notification-deliveries.
func (s *Server) ListNotificationDeliveries(ctx context.Context, req api.ListNotificationDeliveriesRequestObject) (api.ListNotificationDeliveriesResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	f := notify.DeliveryFilter{Limit: notify.DefaultDeliveryLimit}
	if req.Params.Limit != nil {
		f.Limit = *req.Params.Limit
	}
	if req.Params.Cursor != nil {
		f.After = *req.Params.Cursor
	}
	list, err := s.Notifications.ListDeliveries(ctx, m, f)
	if errors.Is(err, notify.ErrInvalidDeliveryLimit) {
		return badRequest(err.Error() + "."), nil
	}
	if err != nil {
		return failure(err, orgNotFoundMessage)
	}
	out := api.NotificationDeliveryList{Deliveries: make([]api.NotificationDelivery, len(list.Deliveries)), Total: list.Total}
	if list.Next != "" {
		out.NextCursor = &list.Next
	}
	for i, r := range list.Deliveries {
		out.Deliveries[i] = deliveryJSON(r)
	}
	return api.ListNotificationDeliveries200JSONResponse(out), nil
}

// mailConnectionJSON never includes the client secret, only when it was
// set, and how Lookout rotates it.
func mailConnectionJSON(r dbq.GetMailConnectionRow, v selfrotation.View) api.MailConnection {
	return api.MailConnection{
		TenantId:          r.TenantID,
		ClientId:          r.ClientID,
		SenderMailbox:     r.SenderMailbox,
		ClientSecretSetAt: r.ClientSecretSetAt,
		ClientSecretUnreadable: clientSecretUnreadableJSON(r.ClientSecretUnreadableAt, r.ClientSecretUnreadableReason,
			r.ClientSecretKeyVersion),
		UpdatedAt:    r.UpdatedAt,
		UpdatedBy:    api.AccountName{Id: r.UpdatedBy, DisplayName: r.UpdatedByName},
		SelfRotation: selfRotationJSON(v),
	}
}

// clientSecretUnreadableJSON is a connection's unreadable mark, or nil if
// Lookout can decrypt its client secret.
func clientSecretUnreadableJSON(since *time.Time, reason *string, keyVersion int32) *api.ClientSecretUnreadable {
	if since == nil || reason == nil {
		return nil
	}
	return &api.ClientSecretUnreadable{Since: *since, KeyVersion: int(keyVersion), Message: *reason}
}

func deliveryJSON(r dbq.ListDeliveriesRow) api.NotificationDelivery {
	return api.NotificationDelivery{
		Id:        r.ID,
		EventKind: api.NotificationDeliveryEventKind(r.EventKind),
		Recipient: r.Recipient,
		// Only the reason's kind: its Team is for the recipient's footer.
		Reason:    (*api.NotificationDeliveryReason)(r.Reason),
		Subject:   r.Subject,
		Status:    api.NotificationDeliveryStatus(r.Status),
		Attempts:  int(r.Attempts),
		LastError: r.LastError,
		CreatedAt: r.CreatedAt,
		UpdatedAt: r.UpdatedAt,
		SentAt:    r.SentAt,
	}
}
