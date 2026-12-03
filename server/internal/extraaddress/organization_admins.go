package extraaddress

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/JoshSLawrence/lookout-v3/server/internal/audit"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/notify"
	"github.com/JoshSLawrence/lookout-v3/server/internal/optout"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
)

// Organization admin email's extra addresses: mailboxes with no Account
// that an Organization admin added to Organization admin email
// (GLOSSARY.md), the email Lookout sends to every Organization admin
// because they're one. Each gets the groups of it switched on for it
// (notify.AdminGroups): a new one gets only Needs attention unless the
// admin who adds it chooses otherwise. They're under the same guardrails as
// a Team's, with these differences:
//
//   - Only Organization admins see, add, change and remove them: nobody
//     else learns they exist.
//   - There are at most MaxPerOrganizationAdmins.
//   - An address that is now an Organization admin's email or UPN gets
//     nothing as an extra address, and is marked BlockedOrganizationAdmin:
//     the Organization admin path reaches them, under their own choices.
//     One that is now a plain member's keeps getting the email until an
//     Organization admin removes it, as the Organization digest's does.
//
// Additions count towards AdditionsPerWindow together with the Account's
// additions to every other list, and an address that got a first notice
// from any list in the last NoticeWindow gets none from this one, nor the
// other way round.

// MaxPerOrganizationAdmins is how many extra addresses Organization admin
// email may have.
const MaxPerOrganizationAdmins = 20

// OrganizationAdminAddress is one of Organization admin email's extra
// addresses.
type OrganizationAdminAddress struct {
	ID       uuid.UUID
	Address  string
	Receives optout.AdminReceives
	AddedAt  time.Time
	// LastDelivery is nil until Lookout has emailed it as one of them.
	LastDelivery *Delivery
	// Blocked is BlockedDomain, BlockedOrganizationAdmin or BlockedNone.
	Blocked Blocked
}

// OrganizationAdminAdded is what adding an extra address to Organization
// admin email did, as Added is for a Team's.
type OrganizationAdminAdded struct {
	Address    OrganizationAdminAddress
	NoticeSent bool
}

// OrganizationAdminEmail is Organization admin email's extra addresses, as
// Organization admins see them.
type OrganizationAdminEmail struct {
	Addresses []OrganizationAdminAddress
	// Allowed are the domains they may be in.
	Allowed notify.AllowedDomains
}

// OrganizationAdminEmail returns Organization admin email's extra
// addresses, by address. Only Organization admins may: anyone else gets
// tenancy.ErrForbidden.
func (s *Service) OrganizationAdminEmail(ctx context.Context, m tenancy.Membership) (OrganizationAdminEmail, error) {
	if !m.IsAdmin() {
		return OrganizationAdminEmail{}, tenancy.ErrForbidden
	}
	allowed, err := notify.ReadAllowedDomains(ctx, s.q, m.OrgID)
	if err != nil {
		return OrganizationAdminEmail{}, err
	}
	rows, err := s.q.ListOrganizationAdminExtraAddresses(ctx, m.OrgID)
	if err != nil {
		return OrganizationAdminEmail{}, fmt.Errorf("list Organization admin email's extra addresses: %w", err)
	}
	out := OrganizationAdminEmail{Addresses: make([]OrganizationAdminAddress, len(rows)), Allowed: allowed}
	for i, r := range rows {
		a := OrganizationAdminAddress{
			ID: r.ID, Address: r.Address, AddedAt: r.CreatedAt,
			Receives: optout.AdminReceives{Routine: r.ReceivesRoutine, Attention: r.ReceivesAttention, ClaimRequests: r.ReceivesClaimRequests},
		}
		if r.LastStatus != nil {
			at := r.LastUpdatedAt
			if r.LastSentAt != nil {
				at = r.LastSentAt
			}
			a.LastDelivery = &Delivery{Status: *r.LastStatus, At: *at}
		}
		switch {
		case r.IsOrganizationAdmin:
			a.Blocked = BlockedOrganizationAdmin
		case !allowed.Allows(r.Address):
			a.Blocked = BlockedDomain
		}
		out.Addresses[i] = a
	}
	return out, nil
}

// AddToOrganizationAdminEmail adds an extra address to Organization admin
// email, getting the groups in receives, and sends it the first notice.
// Only Organization admins may (tenancy.ErrForbidden). It fails as Add
// does, changing nothing, and in the same order, with ErrLimitReached at
// MaxPerOrganizationAdmins.
func (s *Service) AddToOrganizationAdminEmail(ctx context.Context, m tenancy.Membership, raw string, receives optout.AdminReceives) (OrganizationAdminAdded, error) {
	if !m.IsAdmin() {
		return OrganizationAdminAdded{}, tenancy.ErrForbidden
	}
	address, err := Clean(raw)
	if err != nil {
		return OrganizationAdminAdded{}, err
	}
	key := strings.ToLower(address)
	var out OrganizationAdminAdded
	err = s.inTx(ctx, func(tx pgx.Tx, q *dbq.Queries) error {
		if err := tenancy.LockAsAdmin(ctx, q, m); err != nil {
			return err
		}
		if err := checkAdditions(ctx, q, m); err != nil {
			return err
		}
		listed, err := q.GetOrganizationAdminExtraAddressByKey(ctx, dbq.GetOrganizationAdminExtraAddressByKeyParams{OrganizationID: m.OrgID, AddressKey: key})
		if err == nil {
			return &AlreadyListedError{Address: listed.Address}
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("read Organization admin email's extra addresses: %w", err)
		}
		n, err := q.CountOrganizationAdminExtraAddresses(ctx, m.OrgID)
		if err != nil {
			return fmt.Errorf("count Organization admin email's extra addresses: %w", err)
		}
		if n >= MaxPerOrganizationAdmins {
			return ErrLimitReached
		}
		if err := checkDomainAndMember(ctx, q, m.OrgID, address, key); err != nil {
			return err
		}

		row, err := q.InsertOrganizationAdminExtraAddress(ctx, dbq.InsertOrganizationAdminExtraAddressParams{
			OrganizationID: m.OrgID, Address: address, AddressKey: key,
			ReceivesRoutine: receives.Routine, ReceivesAttention: receives.Attention, ReceivesClaimRequests: receives.ClaimRequests,
			AddedBy: &m.AccountID,
		})
		if err != nil {
			return fmt.Errorf("add the extra address: %w", err)
		}
		if out.NoticeSent, err = noticeDue(ctx, q, m.OrgID, key); err != nil {
			return err
		}
		if out.NoticeSent {
			data := notify.ExtraAddressAddedData{
				List: notify.ExtraAddressListOrganizationAdmins, OrganizationName: m.Name, Address: address,
				ByOrganizationAdmin: true, Routine: receives.Routine, Attention: receives.Attention, ClaimRequests: receives.ClaimRequests,
			}
			if _, err := s.recorder.Record(ctx, tx, m.OrgID, notify.Event{
				Kind: notify.KindExtraAddressAdded, Addresses: []string{address}, Data: data,
			}); err != nil {
				return fmt.Errorf("send the extra address its first notice: %w", err)
			}
		}
		if err := audit.Record(ctx, q, audit.Entry{
			Organization: &m.OrgID,
			Actor:        m.Actor(),
			Action:       audit.OrganizationAdminExtraAddressAdded,
			TargetType:   audit.TargetOrganization,
			TargetID:     m.OrgID.String(),
			Details: map[string]any{
				"extraAddressId": row.ID, "address": address, "receives": adminReceivesDetails(receives), "noticeSent": out.NoticeSent,
			},
		}); err != nil {
			return err
		}
		out.Address = organizationAdminAddressOf(row)
		return nil
	})
	if err != nil {
		return OrganizationAdminAdded{}, err
	}
	return out, nil
}

// ChangeOrganizationAdminAddress sets which groups of Organization admin
// email one of its extra addresses gets. Only Organization admins may
// (tenancy.ErrForbidden); ErrNotFound means there's no such address. A
// change is audited; saving the same again records nothing.
func (s *Service) ChangeOrganizationAdminAddress(ctx context.Context, m tenancy.Membership, id uuid.UUID, receives optout.AdminReceives) (OrganizationAdminAddress, error) {
	if !m.IsAdmin() {
		return OrganizationAdminAddress{}, tenancy.ErrForbidden
	}
	var out OrganizationAdminAddress
	err := s.inTx(ctx, func(_ pgx.Tx, q *dbq.Queries) error {
		if err := tenancy.LockAsAdmin(ctx, q, m); err != nil {
			return err
		}
		row, err := q.GetOrganizationAdminExtraAddress(ctx, dbq.GetOrganizationAdminExtraAddressParams{OrganizationID: m.OrgID, ID: id})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("read the extra address: %w", err)
		}
		if before := adminReceivesOf(row); before != receives {
			if row, err = q.UpdateOrganizationAdminExtraAddress(ctx, dbq.UpdateOrganizationAdminExtraAddressParams{
				OrganizationID: m.OrgID, ID: id,
				ReceivesRoutine: receives.Routine, ReceivesAttention: receives.Attention, ReceivesClaimRequests: receives.ClaimRequests,
			}); err != nil {
				return fmt.Errorf("change the extra address: %w", err)
			}
			if err := audit.Record(ctx, q, audit.Entry{
				Organization: &m.OrgID,
				Actor:        m.Actor(),
				Action:       audit.OrganizationAdminExtraAddressChanged,
				TargetType:   audit.TargetOrganization,
				TargetID:     m.OrgID.String(),
				Details: map[string]any{
					"extraAddressId": id, "address": row.Address,
					"from": adminReceivesDetails(before), "to": adminReceivesDetails(receives),
				},
			}); err != nil {
				return err
			}
		}
		out = organizationAdminAddressOf(row)
		return nil
	})
	return out, err
}

// RemoveFromOrganizationAdminEmail removes one of Organization admin email's
// extra addresses, which gets nothing more from it at once. Only
// Organization admins may (tenancy.ErrForbidden); ErrNotFound means there's
// no such address. It's audited.
func (s *Service) RemoveFromOrganizationAdminEmail(ctx context.Context, m tenancy.Membership, id uuid.UUID) error {
	if !m.IsAdmin() {
		return tenancy.ErrForbidden
	}
	return s.inTx(ctx, func(_ pgx.Tx, q *dbq.Queries) error {
		if err := tenancy.LockAsAdmin(ctx, q, m); err != nil {
			return err
		}
		row, err := q.DeleteOrganizationAdminExtraAddress(ctx, dbq.DeleteOrganizationAdminExtraAddressParams{OrganizationID: m.OrgID, ID: id})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("remove the extra address: %w", err)
		}
		return audit.Record(ctx, q, audit.Entry{
			Organization: &m.OrgID,
			Actor:        m.Actor(),
			Action:       audit.OrganizationAdminExtraAddressRemoved,
			TargetType:   audit.TargetOrganization,
			TargetID:     m.OrgID.String(),
			Details: map[string]any{
				"extraAddressId": id, "address": row.Address, "receives": adminReceivesDetails(adminReceivesOf(row)),
			},
		})
	})
}

func adminReceivesOf(r dbq.OrganizationAdminExtraAddress) optout.AdminReceives {
	return optout.AdminReceives{Routine: r.ReceivesRoutine, Attention: r.ReceivesAttention, ClaimRequests: r.ReceivesClaimRequests}
}

func organizationAdminAddressOf(r dbq.OrganizationAdminExtraAddress) OrganizationAdminAddress {
	return OrganizationAdminAddress{ID: r.ID, Address: r.Address, Receives: adminReceivesOf(r), AddedAt: r.CreatedAt}
}

// adminReceivesDetails is r as the audit log records it.
func adminReceivesDetails(r optout.AdminReceives) map[string]bool {
	return map[string]bool{"routine": r.Routine, "attention": r.Attention, "claimRequests": r.ClaimRequests}
}
