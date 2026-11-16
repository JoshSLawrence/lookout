package entra

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
)

// Page sizes for the mirror's list endpoints.
const (
	DefaultPageSize = 100
	MaxPageSize     = 500
)

// AppRegistration is a mirrored app registration with its client secrets
// and certificates.
type AppRegistration struct {
	dbq.ListAppRegistrationsRow
	ClientSecrets []dbq.ClientSecret
	Certificates  []dbq.Certificate
}

// AppRegistrationPage is one page of app registrations, by display name.
type AppRegistrationPage struct {
	Items []AppRegistration
	// Next is the cursor for the next page, or "" on the last one.
	Next string
}

type cursor struct {
	Name string    `json:"n"`
	ID   uuid.UUID `json:"i"`
}

func encodeCursor(c cursor) string {
	raw, _ := json.Marshal(c)
	return base64.RawURLEncoding.EncodeToString(raw)
}

func decodeCursor(s string) (cursor, error) {
	raw, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return cursor{}, ErrInvalidCursor
	}
	var c cursor
	if err := json.Unmarshal(raw, &c); err != nil || c.ID == uuid.Nil {
		return cursor{}, ErrInvalidCursor
	}
	return c, nil
}

// AppRegistrations returns a page of the Organization's mirrored app
// registrations, including those deleted in Entra, optionally in one of its
// Entra tenants. after is the previous page's Next, or "" for the first.
// Any Organization member can read them.
func (s *Service) AppRegistrations(ctx context.Context, m tenancy.Membership, tenantID *uuid.UUID, after string, size int) (AppRegistrationPage, error) {
	if size < 1 || size > MaxPageSize {
		return AppRegistrationPage{}, fmt.Errorf("page size %d is outside 1 to %d", size, MaxPageSize)
	}
	params := dbq.ListAppRegistrationsParams{OrganizationID: m.OrgID, EntraTenantID: tenantID, PageSize: int32(size) + 1}
	if after != "" {
		c, err := decodeCursor(after)
		if err != nil {
			return AppRegistrationPage{}, err
		}
		params.AfterName, params.AfterID = &c.Name, &c.ID
	}
	rows, err := s.q.ListAppRegistrations(ctx, params)
	if err != nil {
		return AppRegistrationPage{}, fmt.Errorf("list app registrations: %w", err)
	}
	var page AppRegistrationPage
	if len(rows) > size {
		rows = rows[:size]
		last := rows[len(rows)-1]
		page.Next = encodeCursor(cursor{Name: last.SortName, ID: last.ID})
	}
	if len(rows) == 0 {
		return page, nil
	}

	ids := make([]uuid.UUID, len(rows))
	for i, r := range rows {
		ids[i] = r.ID
	}
	secrets, err := s.q.ListClientSecretsOf(ctx, ids)
	if err != nil {
		return AppRegistrationPage{}, fmt.Errorf("list client secrets: %w", err)
	}
	certs, err := s.q.ListCertificatesOf(ctx, ids)
	if err != nil {
		return AppRegistrationPage{}, fmt.Errorf("list certificates: %w", err)
	}
	bySecret := map[uuid.UUID][]dbq.ClientSecret{}
	for _, cs := range secrets {
		bySecret[cs.AppRegistrationID] = append(bySecret[cs.AppRegistrationID], cs)
	}
	byCert := map[uuid.UUID][]dbq.Certificate{}
	for _, c := range certs {
		byCert[c.AppRegistrationID] = append(byCert[c.AppRegistrationID], c)
	}
	page.Items = make([]AppRegistration, len(rows))
	for i, r := range rows {
		page.Items[i] = AppRegistration{ListAppRegistrationsRow: r, ClientSecrets: bySecret[r.ID], Certificates: byCert[r.ID]}
	}
	return page, nil
}
