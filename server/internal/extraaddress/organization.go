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
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
)

// The Organization digest's extra addresses: mailboxes with no Account
// that an Organization admin added to the Organization digest. Each gets
// the Member or the Admin version (Version), on the one schedule they
// share (package digest). They're under the same guardrails as a Team's,
// with these differences:
//
//   - Only Organization admins see, add, change and remove them: nobody
//     else learns they exist.
//   - The Organization digest has at most MaxPerOrganizationDigest.
//   - An address whose owner is now an Organization member isn't blocked:
//     it keeps getting the digest until an Organization admin removes it.
//
// Additions count towards AdditionsPerWindow together with the Account's
// additions to Teams, and an address that got a first notice from a Team
// in the last NoticeWindow gets none from the Organization digest, nor
// the other way round.

// MaxPerOrganizationDigest is how many extra addresses the Organization
// digest may have.
const MaxPerOrganizationDigest = 20

// Version is which Organization digest an extra address gets.
type Version string

// The versions.
const (
	// VersionMember is what an Organization member's digest says.
	VersionMember Version = notify.ExtraAddressMember
	// VersionAdmin is what an Organization admin's digest says: it adds
	// the problems with the Organization's connections, and links that
	// only Organization admins can open.
	VersionAdmin Version = notify.ExtraAddressAdmin
)

// ErrInvalidVersion means a version that isn't VersionMember or
// VersionAdmin.
var ErrInvalidVersion = errors.New("not a version of the Organization digest")

func (v Version) valid() bool { return v == VersionMember || v == VersionAdmin }

// OrganizationDigestAddress is one of the Organization digest's extra
// addresses.
type OrganizationDigestAddress struct {
	ID      uuid.UUID
	Address string
	Version Version
	AddedAt time.Time
	// LastDelivery is nil until Lookout has emailed it as one of them.
	LastDelivery *Delivery
	// Blocked is BlockedDomain or BlockedNone.
	Blocked Blocked
}

// OrganizationDigestAdded is what adding an extra address to the
// Organization digest did, as Added is for a Team's.
type OrganizationDigestAdded struct {
	Address    OrganizationDigestAddress
	NoticeSent bool
}

// OrganizationDigest is the Organization digest's extra addresses, as
// Organization admins see them.
type OrganizationDigest struct {
	Addresses []OrganizationDigestAddress
	// Domain is the only domain they may be in, as for Team.Domain.
	Domain string
}

// OrganizationDigest returns the Organization digest's extra addresses, by
// address. Only Organization admins may: anyone else gets
// tenancy.ErrForbidden.
func (s *Service) OrganizationDigest(ctx context.Context, m tenancy.Membership) (OrganizationDigest, error) {
	if !m.IsAdmin() {
		return OrganizationDigest{}, tenancy.ErrForbidden
	}
	domain, err := allowedDomain(ctx, s.q, m.OrgID)
	if err != nil {
		return OrganizationDigest{}, err
	}
	rows, err := s.q.ListOrganizationDigestExtraAddresses(ctx, m.OrgID)
	if err != nil {
		return OrganizationDigest{}, fmt.Errorf("list the Organization digest's extra addresses: %w", err)
	}
	out := OrganizationDigest{Addresses: make([]OrganizationDigestAddress, len(rows)), Domain: domain}
	for i, r := range rows {
		a := OrganizationDigestAddress{ID: r.ID, Address: r.Address, Version: Version(r.Version), AddedAt: r.CreatedAt}
		if r.LastStatus != nil {
			at := r.LastUpdatedAt
			if r.LastSentAt != nil {
				at = r.LastSentAt
			}
			a.LastDelivery = &Delivery{Status: *r.LastStatus, At: *at}
		}
		if domain == "" || notify.AddressDomain(r.Address) != domain {
			a.Blocked = BlockedDomain
		}
		out.Addresses[i] = a
	}
	return out, nil
}

// AddToOrganizationDigest adds an extra address to the Organization
// digest, getting version, and sends it the first notice. Only
// Organization admins may (tenancy.ErrForbidden). It fails as Add does,
// changing nothing, and in the same order, with ErrInvalidVersion first
// and ErrLimitReached at MaxPerOrganizationDigest. The first address added,
// or the first after the last was removed, starts the extra addresses'
// schedule now.
func (s *Service) AddToOrganizationDigest(ctx context.Context, m tenancy.Membership, raw string, version Version) (OrganizationDigestAdded, error) {
	if !m.IsAdmin() {
		return OrganizationDigestAdded{}, tenancy.ErrForbidden
	}
	if !version.valid() {
		return OrganizationDigestAdded{}, ErrInvalidVersion
	}
	address, err := Clean(raw)
	if err != nil {
		return OrganizationDigestAdded{}, err
	}
	key := strings.ToLower(address)
	var out OrganizationDigestAdded
	err = s.inTx(ctx, func(tx pgx.Tx, q *dbq.Queries) error {
		if err := tenancy.LockAsAdmin(ctx, q, m); err != nil {
			return err
		}
		if err := checkAdditions(ctx, q, m); err != nil {
			return err
		}
		listed, err := q.GetOrganizationDigestExtraAddressByKey(ctx, dbq.GetOrganizationDigestExtraAddressByKeyParams{OrganizationID: m.OrgID, AddressKey: key})
		if err == nil {
			return &AlreadyListedError{Address: listed.Address}
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("read the Organization digest's extra addresses: %w", err)
		}
		n, err := q.CountOrganizationDigestExtraAddresses(ctx, m.OrgID)
		if err != nil {
			return fmt.Errorf("count the Organization digest's extra addresses: %w", err)
		}
		if n >= MaxPerOrganizationDigest {
			return ErrLimitReached
		}
		if err := checkDomainAndMember(ctx, q, m.OrgID, address, key); err != nil {
			return err
		}

		row, err := q.InsertOrganizationDigestExtraAddress(ctx, dbq.InsertOrganizationDigestExtraAddressParams{
			OrganizationID: m.OrgID, Address: address, AddressKey: key, Version: string(version), AddedBy: &m.AccountID,
		})
		if err != nil {
			return fmt.Errorf("add the extra address: %w", err)
		}
		if n == 0 {
			// Nobody got it until now, so its first digest covers from now.
			if err := q.StartOrganizationDigestExtraSchedule(ctx, dbq.StartOrganizationDigestExtraScheduleParams{
				OrganizationID: m.OrgID, EnabledAt: s.Now(),
			}); err != nil {
				return fmt.Errorf("start the extra addresses' schedule: %w", err)
			}
		}
		if out.NoticeSent, err = noticeDue(ctx, q, m.OrgID, key); err != nil {
			return err
		}
		if out.NoticeSent {
			st, err := q.GetOrganizationDigestExtraSchedule(ctx, m.OrgID)
			if err != nil {
				return fmt.Errorf("read the extra addresses' schedule: %w", err)
			}
			data := notify.ExtraAddressAddedData{
				List: notify.ExtraAddressListOrganizationDigest, OrganizationName: m.Name, Address: address,
				ByOrganizationAdmin: true, Digest: true, Version: string(version),
				DigestSchedule: describeSchedule(st.Cadence, int(st.SendMinute), time.Weekday(st.Weekday), st.TimeZone,
					"Only when an Organization admin sends it: its schedule is off"),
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
			Action:       audit.OrganizationDigestExtraAddressAdded,
			TargetType:   audit.TargetOrganization,
			TargetID:     m.OrgID.String(),
			Details: map[string]any{
				"extraAddressId": row.ID, "address": address, "version": version, "noticeSent": out.NoticeSent,
			},
		}); err != nil {
			return err
		}
		out.Address = organizationDigestAddressOf(row)
		return nil
	})
	if err != nil {
		return OrganizationDigestAdded{}, err
	}
	return out, nil
}

// ChangeOrganizationDigestVersion sets which version of the Organization
// digest one of its extra addresses gets, from its next digest. Only
// Organization admins may (tenancy.ErrForbidden); ErrNotFound means there's
// no such address. A change is audited; saving the same again records
// nothing.
func (s *Service) ChangeOrganizationDigestVersion(ctx context.Context, m tenancy.Membership, id uuid.UUID, version Version) (OrganizationDigestAddress, error) {
	if !m.IsAdmin() {
		return OrganizationDigestAddress{}, tenancy.ErrForbidden
	}
	if !version.valid() {
		return OrganizationDigestAddress{}, ErrInvalidVersion
	}
	var out OrganizationDigestAddress
	err := s.inTx(ctx, func(_ pgx.Tx, q *dbq.Queries) error {
		if err := tenancy.LockAsAdmin(ctx, q, m); err != nil {
			return err
		}
		row, err := q.GetOrganizationDigestExtraAddress(ctx, dbq.GetOrganizationDigestExtraAddressParams{OrganizationID: m.OrgID, ID: id})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("read the extra address: %w", err)
		}
		if before := Version(row.Version); before != version {
			if row, err = q.UpdateOrganizationDigestExtraAddress(ctx, dbq.UpdateOrganizationDigestExtraAddressParams{
				OrganizationID: m.OrgID, ID: id, Version: string(version),
			}); err != nil {
				return fmt.Errorf("change the extra address: %w", err)
			}
			if err := audit.Record(ctx, q, audit.Entry{
				Organization: &m.OrgID,
				Actor:        m.Actor(),
				Action:       audit.OrganizationDigestExtraAddressChanged,
				TargetType:   audit.TargetOrganization,
				TargetID:     m.OrgID.String(),
				Details:      map[string]any{"extraAddressId": id, "address": row.Address, "from": before, "to": version},
			}); err != nil {
				return err
			}
		}
		out = organizationDigestAddressOf(row)
		return nil
	})
	return out, err
}

// RemoveFromOrganizationDigest removes one of the Organization digest's
// extra addresses, which gets nothing more from it at once. Only
// Organization admins may (tenancy.ErrForbidden); ErrNotFound means there's
// no such address. It's audited.
func (s *Service) RemoveFromOrganizationDigest(ctx context.Context, m tenancy.Membership, id uuid.UUID) error {
	if !m.IsAdmin() {
		return tenancy.ErrForbidden
	}
	return s.inTx(ctx, func(_ pgx.Tx, q *dbq.Queries) error {
		if err := tenancy.LockAsAdmin(ctx, q, m); err != nil {
			return err
		}
		row, err := q.DeleteOrganizationDigestExtraAddress(ctx, dbq.DeleteOrganizationDigestExtraAddressParams{OrganizationID: m.OrgID, ID: id})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("remove the extra address: %w", err)
		}
		return audit.Record(ctx, q, audit.Entry{
			Organization: &m.OrgID,
			Actor:        m.Actor(),
			Action:       audit.OrganizationDigestExtraAddressRemoved,
			TargetType:   audit.TargetOrganization,
			TargetID:     m.OrgID.String(),
			Details:      map[string]any{"extraAddressId": id, "address": row.Address, "version": row.Version},
		})
	})
}

func organizationDigestAddressOf(r dbq.OrganizationDigestExtraAddress) OrganizationDigestAddress {
	return OrganizationDigestAddress{ID: r.ID, Address: r.Address, Version: Version(r.Version), AddedAt: r.CreatedAt}
}
