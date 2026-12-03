// Package extraaddress manages Extra addresses (GLOSSARY.md): email
// addresses added so that a mailbox with no Account, such as a
// distribution list or a shared mailbox, gets email. A Team's Team owners,
// or Organization admins, add them to a Team's email; Organization admins
// add them to the Organization digest (organization.go) and to
// Organization admin email (organization_admins.go).
//
// Each address has the three switches a Team member has, one for each
// group of the Team's email (notify.GroupOf), set by a Team owner because
// the address can't sign in. A new one gets only the Team digest, and any
// of them may be off, Needs attention included. Package notify sends to
// them (notify.TeamExtraAddresses).
//
// Lookout sends through the Organization's own Mail connection, in its
// name, so the addresses are guarded:
//
//   - Only the Team's Team owners and Organization admins see them, add
//     them, switch them and remove them, checked here under the
//     Organization's lock.
//   - An address is one bare email address, of at most 254 characters,
//     stored as typed and compared ignoring case, at most once on a Team.
//   - It's printable ASCII, so no zero-width or right-to-left character
//     can make it read as another address, and its domain is matched as
//     it's delivered: Unicode case-folding and IDNA disagree on letters
//     such as İ, so fabrİkam.example would pass as fabrikam.example and
//     deliver elsewhere. A domain in another script is in its ASCII form,
//     xn--….
//   - It's in one of the Organization's Allowed domains
//     (notify.AllowedDomains), which package notify checks again when it
//     sends, and which Organization admins choose (settings.go).
//   - It isn't an Organization member's email or UPN, ignoring a +tag:
//     anyone who can sign in joins the Team, or sets up their own
//     Subscription, and controls their own email. One whose owner joins
//     the Organization later keeps getting the email until a Team owner
//     removes it, unless they join the Team: then their own choices
//     apply.
//   - A Team has at most MaxPerTeam, and each Account adds at most
//     AdditionsPerWindow in an Organization per AdditionWindow, counted
//     from the audit log.
//   - Each new address gets one first notice (notify.KindExtraAddressAdded)
//     saying who added it, by role, what it will get and who can remove it,
//     unless the Organization sent it one in the last NoticeWindow.
//   - Each add, change and removal is audited, in the Team's Activity.
package extraaddress

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/JoshSLawrence/lookout-v3/server/internal/audit"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/mail"
	"github.com/JoshSLawrence/lookout-v3/server/internal/notify"
	"github.com/JoshSLawrence/lookout-v3/server/internal/optout"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
)

// The guardrails' numbers.
const (
	// MaxPerTeam is how many extra addresses a Team may have: a few lists,
	// not a hundred people one by one.
	MaxPerTeam = 20
	// MaxAddressLength is the longest address, in characters.
	MaxAddressLength = 254
	// AdditionsPerWindow is how many extra addresses an Account may add in
	// an Organization per AdditionWindow, across its Teams, its
	// Organization digest, Organization admin email and its Rotation
	// bindings.
	AdditionsPerWindow = 20
	AdditionWindow     = time.Hour
	// NoticeWindow is how long after a first notice to an address the
	// Organization sends it no other.
	NoticeWindow = 24 * time.Hour
)

// additionActions are the audit actions AdditionsPerWindow counts: an
// Account's additions to Teams, to the Organization digest, to Organization
// admin email and to Rotation bindings, together.
var additionActions = []string{
	string(audit.TeamExtraAddressAdded), string(audit.OrganizationDigestExtraAddressAdded),
	string(audit.OrganizationAdminExtraAddressAdded), string(audit.BindingExtraAddressAdded),
}

// Errors.
var (
	// ErrInvalidAddress means the address isn't one bare email address of
	// at most MaxAddressLength characters.
	ErrInvalidAddress = errors.New("not one email address")
	// ErrUnprintableAddress means the part before the @ has a character
	// other than printable ASCII, such as a zero-width space or a
	// right-to-left mark, which could make it read as another address, or
	// that it has no @ but another character, such as a full-width ＠.
	ErrUnprintableAddress = errors.New("not printable ASCII before the @")
	// ErrNonASCIIDomain means the part after the @ has a character other
	// than printable ASCII: its ASCII form, xn--…, will do.
	ErrNonASCIIDomain = errors.New("the domain isn't in ASCII")
	// ErrLimitReached means the Team has MaxPerTeam extra addresses, the
	// Organization digest MaxPerOrganizationDigest, or Organization admin
	// email MaxPerOrganizationAdmins.
	ErrLimitReached = errors.New("as many extra addresses as there may be")
	// ErrNoAllowedDomains means the Organization has no Allowed domains
	// yet, and doesn't allow any domain, so no extra address may be added.
	ErrNoAllowedDomains = errors.New("the Organization has no Allowed domains")
	// ErrNotFound means the Team has no such extra address.
	ErrNotFound = errors.New("no such extra address")
)

// AlreadyListedError means the Team, or the Organization digest, already
// has the address, ignoring case, as Address.
type AlreadyListedError struct{ Address string }

func (e *AlreadyListedError) Error() string {
	return e.Address + " is already one of the extra addresses"
}

// OrganizationMemberError means the address is an Organization member's
// email or UPN.
type OrganizationMemberError struct{ Address string }

func (e *OrganizationMemberError) Error() string {
	return e.Address + " is an Organization member's address"
}

// DomainNotAllowedError means the address's domain, Domain, isn't one of
// the Organization's Allowed domains.
type DomainNotAllowedError struct{ Domain string }

func (e *DomainNotAllowedError) Error() string {
	return e.Domain + " isn't one of the Organization's Allowed domains"
}

// RateLimitedError means the Account has added AdditionsPerWindow extra
// addresses in the Organization in the last AdditionWindow. It may add
// another after RetryAfter.
type RateLimitedError struct{ RetryAfter time.Duration }

func (e *RateLimitedError) Error() string {
	return fmt.Sprintf("added %d extra addresses in %s", AdditionsPerWindow, AdditionWindow)
}

// Blocked is why an extra address gets nothing, if it doesn't.
type Blocked string

// The reasons.
const (
	// BlockedNone is an address that gets what its switches say.
	BlockedNone Blocked = ""
	// BlockedDomain is an address outside the Organization's Allowed
	// domains.
	BlockedDomain Blocked = "domain"
	// BlockedMember is an address that is now one of the Team's members'
	// email or UPN: the member's own choices apply.
	BlockedMember Blocked = "member"
	// BlockedOrganizationAdmin is one of Organization admin email's
	// addresses that is now an Organization admin's email or UPN: the
	// admin's own choices apply.
	BlockedOrganizationAdmin Blocked = "organization_admin"
)

// Delivery is the last email Lookout sent, or tried to send, to an
// address as one of the Team's extra addresses.
type Delivery struct {
	// Status is a notify delivery status, such as notify.StatusSent.
	Status string
	// At is when it was sent, or last tried.
	At time.Time
}

// Address is one of a Team's extra addresses.
type Address struct {
	ID       uuid.UUID
	Address  string
	Receives optout.Receives
	AddedAt  time.Time
	// LastDelivery is nil until Lookout has emailed it.
	LastDelivery *Delivery
	Blocked      Blocked
}

// Team is a Team's extra addresses, as its Team owners and Organization
// admins see them.
type Team struct {
	Addresses []Address
	// Allowed are the domains they may be in.
	Allowed notify.AllowedDomains
}

// Service reads and changes Teams' extra addresses for the HTTP API.
type Service struct {
	pool     *pgxpool.Pool
	q        *dbq.Queries
	recorder *notify.Recorder
	// Now is the clock, which starts the Organization digest's extra
	// addresses' schedule; tests replace it.
	Now func() time.Time
}

// New returns a Service that records first notices through recorder.
func New(pool *pgxpool.Pool, recorder *notify.Recorder) *Service {
	return &Service{pool: pool, q: dbq.New(pool), recorder: recorder, Now: time.Now}
}

// List returns a Team's extra addresses, by address. Only the Team's Team
// owners and Organization admins may: anyone else gets
// tenancy.ErrForbidden.
func (s *Service) List(ctx context.Context, m tenancy.Membership, teamID uuid.UUID) (Team, error) {
	team, err := s.q.GetTeam(ctx, dbq.GetTeamParams{OrganizationID: m.OrgID, AccountID: m.AccountID, TeamID: teamID})
	if errors.Is(err, pgx.ErrNoRows) {
		return Team{}, tenancy.ErrTeamNotFound
	}
	if err != nil {
		return Team{}, fmt.Errorf("read Team: %w", err)
	}
	if !m.IsAdmin() && (team.MyRole == nil || tenancy.TeamRole(*team.MyRole) != tenancy.TeamRoleOwner) {
		return Team{}, tenancy.ErrForbidden
	}
	allowed, err := notify.ReadAllowedDomains(ctx, s.q, m.OrgID)
	if err != nil {
		return Team{}, err
	}
	rows, err := s.q.ListTeamExtraAddresses(ctx, dbq.ListTeamExtraAddressesParams{OrganizationID: m.OrgID, TeamID: teamID})
	if err != nil {
		return Team{}, fmt.Errorf("list the Team's extra addresses: %w", err)
	}
	out := Team{Addresses: make([]Address, len(rows)), Allowed: allowed}
	for i, r := range rows {
		a := Address{
			ID: r.ID, Address: r.Address, AddedAt: r.CreatedAt,
			Receives: optout.Receives{Digest: r.ReceivesDigest, Routine: r.ReceivesRoutine, Attention: r.ReceivesAttention},
		}
		if r.LastStatus != nil {
			at := r.LastUpdatedAt
			if r.LastSentAt != nil {
				at = r.LastSentAt
			}
			a.LastDelivery = &Delivery{Status: *r.LastStatus, At: *at}
		}
		switch {
		case r.IsTeamMember:
			a.Blocked = BlockedMember
		case !allowed.Allows(r.Address):
			a.Blocked = BlockedDomain
		}
		out.Addresses[i] = a
	}
	return out, nil
}

// Clean checks that raw is one bare email address of at most
// MaxAddressLength characters, all printable ASCII, and returns it
// trimmed. It fails with ErrNonASCIIDomain for a domain that isn't in
// ASCII, ErrUnprintableAddress for anything else that isn't, and
// ErrInvalidAddress for what isn't one address.
func Clean(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	at := strings.LastIndex(s, "@")
	switch {
	case at < 0 && !notify.PrintableASCII(s):
		return "", ErrUnprintableAddress
	case at >= 0 && !notify.PrintableASCII(s[at+1:]):
		return "", ErrNonASCIIDomain
	}
	a, err := mail.ParseAddress(raw)
	if err != nil || utf8.RuneCountInString(a) > MaxAddressLength || !strings.Contains(a, "@") {
		return "", ErrInvalidAddress
	}
	if !notify.PrintableASCII(a) {
		return "", ErrUnprintableAddress
	}
	return a, nil
}

// Added is what adding an extra address did.
type Added struct {
	Address Address
	// NoticeSent is whether Lookout is sending it the first notice: it
	// doesn't when the Organization sent it one in the last NoticeWindow.
	NoticeSent bool
}

// Add adds an extra address to a Team's email, getting the groups in
// receives, and sends it the first notice. Only the Team's Team owners and
// Organization admins may (tenancy.ErrForbidden). It fails, changing
// nothing, with ErrInvalidAddress or ErrUnprintableAddress,
// *RateLimitedError, *AlreadyListedError, ErrLimitReached,
// ErrNoAllowedDomains or *DomainNotAllowedError, or
// *OrganizationMemberError, in that order: the domain first, so the
// member check can't tell anyone whether an address outside the domain is
// a member's. A member's address matches ignoring a +tag: dana+x@ is
// Dana's.
func (s *Service) Add(ctx context.Context, m tenancy.Membership, teamID uuid.UUID, raw string, receives optout.Receives) (Added, error) {
	address, err := Clean(raw)
	if err != nil {
		return Added{}, err
	}
	key := strings.ToLower(address)
	var out Added
	err = s.inTx(ctx, func(tx pgx.Tx, q *dbq.Queries) error {
		access, err := tenancy.LockTeamManager(ctx, q, m, teamID)
		if err != nil {
			return err
		}
		if err := checkAdditions(ctx, q, m); err != nil {
			return err
		}
		listed, err := q.GetTeamExtraAddressByKey(ctx, dbq.GetTeamExtraAddressByKeyParams{OrganizationID: m.OrgID, TeamID: teamID, AddressKey: key})
		if err == nil {
			return &AlreadyListedError{Address: listed.Address}
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("read the Team's extra addresses: %w", err)
		}
		n, err := q.CountTeamExtraAddresses(ctx, dbq.CountTeamExtraAddressesParams{OrganizationID: m.OrgID, TeamID: teamID})
		if err != nil {
			return fmt.Errorf("count the Team's extra addresses: %w", err)
		}
		if n >= MaxPerTeam {
			return ErrLimitReached
		}
		if err := checkDomainAndMember(ctx, q, m.OrgID, address, key); err != nil {
			return err
		}

		row, err := q.InsertTeamExtraAddress(ctx, dbq.InsertTeamExtraAddressParams{
			OrganizationID: m.OrgID, TeamID: teamID, Address: address, AddressKey: key,
			ReceivesDigest: receives.Digest, ReceivesRoutine: receives.Routine, ReceivesAttention: receives.Attention,
			AddedBy: &m.AccountID,
		})
		if err != nil {
			return fmt.Errorf("add the extra address: %w", err)
		}
		if out.NoticeSent, err = noticeDue(ctx, q, m.OrgID, key); err != nil {
			return err
		}
		if out.NoticeSent {
			data, err := s.notice(ctx, q, m, access, address, receives)
			if err != nil {
				return err
			}
			if _, err := s.recorder.Record(ctx, tx, m.OrgID, notify.Event{
				Kind: notify.KindExtraAddressAdded, Addresses: []string{address}, Data: data,
			}); err != nil {
				return fmt.Errorf("send the extra address its first notice: %w", err)
			}
		}
		if err := audit.Record(ctx, q, audit.Entry{
			Organization: &m.OrgID,
			Actor:        access.ManagerActor(),
			Action:       audit.TeamExtraAddressAdded,
			TargetType:   audit.TargetTeam,
			TargetID:     teamID.String(),
			Related:      audit.ForTeam(teamID),
			Details: map[string]any{
				"team": access.TeamName(), "extraAddressId": row.ID, "address": address, "receives": receivesDetails(receives),
				"noticeSent": out.NoticeSent,
			},
		}); err != nil {
			return err
		}
		out.Address = Address{ID: row.ID, Address: row.Address, Receives: receives, AddedAt: row.CreatedAt}
		return nil
	})
	if err != nil {
		return Added{}, err
	}
	return out, nil
}

// notice is the first notice's data, for address, which access's Account
// added to its Team, getting receives.
func (s *Service) notice(ctx context.Context, q *dbq.Queries, m tenancy.Membership, access tenancy.TeamAccess,
	address string, receives optout.Receives,
) (notify.ExtraAddressAddedData, error) {
	data := notify.ExtraAddressAddedData{
		OrganizationName: m.Name, TeamName: access.TeamName(), TeamID: access.TeamID().String(), Address: address,
		ByOrganizationAdmin: access.TeamRole() != tenancy.TeamRoleOwner,
		Digest:              receives.Digest, Routine: receives.Routine, Attention: receives.Attention,
	}
	if !receives.Digest {
		return data, nil
	}
	st, err := q.GetTeamDigestSettings(ctx, dbq.GetTeamDigestSettingsParams{OrganizationID: m.OrgID, TeamID: access.TeamID()})
	if err != nil {
		return data, fmt.Errorf("read the Team digest settings: %w", err)
	}
	tz, err := q.GetOrganizationTimeZone(ctx, m.OrgID)
	if err != nil {
		return data, fmt.Errorf("read the Organization's time zone: %w", err)
	}
	data.DigestSchedule = describeSchedule(st.Cadence, int(st.SendMinute), time.Weekday(st.Weekday), int(st.MonthDay), tz,
		"Only when a Team owner sends it: its schedule is off")
	return data, nil
}

// describeSchedule says when a digest goes out, for the first notice:
// "Weekly, on Mondays at 08:00 (Europe/London)", "Monthly, on the 15th at
// 08:00 (Europe/London)", or off, if it's off. A monthly digest on the
// 29th to the 31st, which some months don't have, says it goes out on the
// month's last day then.
func describeSchedule(cadence string, minute int, weekday time.Weekday, monthDay int, tz, off string) string {
	at := fmt.Sprintf("%02d:%02d (%s)", minute/60, minute%60, tz)
	switch cadence {
	case "daily":
		return "Daily, at " + at
	case "weekly":
		return fmt.Sprintf("Weekly, on %ss at %s", weekday, at)
	case "monthly":
		if monthDay > 28 {
			return fmt.Sprintf("Monthly, on the %s, or the month’s last day, at %s", ordinal(monthDay), at)
		}
		return fmt.Sprintf("Monthly, on the %s at %s", ordinal(monthDay), at)
	}
	return off
}

// ordinal is a day of the month as an English ordinal: 1st, 2nd, 11th,
// 23rd.
func ordinal(n int) string {
	suffix := "th"
	if n%100 < 11 || n%100 > 13 {
		switch n % 10 {
		case 1:
			suffix = "st"
		case 2:
			suffix = "nd"
		case 3:
			suffix = "rd"
		}
	}
	return fmt.Sprintf("%d%s", n, suffix)
}

// checkAdditions fails with *RateLimitedError if m's Account has added
// AdditionsPerWindow extra addresses in the Organization in the last
// AdditionWindow, to its Teams and its Organization digest together. The
// caller holds the Organization's lock.
func checkAdditions(ctx context.Context, q *dbq.Queries, m tenancy.Membership) error {
	recent, err := q.GetRecentExtraAddressAdditions(ctx, dbq.GetRecentExtraAddressAdditionsParams{
		OrganizationID: m.OrgID, AccountID: m.AccountID, Actions: additionActions, WindowSecs: int32(AdditionWindow / time.Second),
		Slots: 1, Allowed: AdditionsPerWindow,
	})
	if err != nil {
		return fmt.Errorf("count the extra addresses you added recently: %w", err)
	}
	if recent.Added >= AdditionsPerWindow {
		return &RateLimitedError{RetryAfter: time.Duration(recent.RetryAfterSeconds) * time.Second}
	}
	return nil
}

// checkDomainAndMember fails with ErrNoAllowedDomains or
// *DomainNotAllowedError unless address is in one of the Organization's
// Allowed domains, and then with *OrganizationMemberError if it, as key
// compares it, is an Organization member's, ignoring a +tag. The domain
// comes first, so the member check can't tell anyone whether an address
// outside the domains is a member's.
func checkDomainAndMember(ctx context.Context, q *dbq.Queries, orgID uuid.UUID, address, key string) error {
	allowed, err := notify.ReadAllowedDomains(ctx, q, orgID)
	if err != nil {
		return err
	}
	if allowed.None() {
		return ErrNoAllowedDomains
	}
	if !allowed.Allows(address) {
		return &DomainNotAllowedError{Domain: notify.AddressDomain(address)}
	}
	member, err := q.IsOrganizationMemberAddress(ctx, dbq.IsOrganizationMemberAddressParams{OrganizationID: orgID, AddressKey: key})
	if err != nil {
		return fmt.Errorf("check the Organization's members' addresses: %w", err)
	}
	if member {
		return &OrganizationMemberError{Address: address}
	}
	return nil
}

// noticeDue reports whether an address, as key compares it, is due a first
// notice: whether the Organization sent it none in the last NoticeWindow,
// from any list.
func noticeDue(ctx context.Context, q *dbq.Queries, orgID uuid.UUID, key string) (bool, error) {
	notices, err := q.CountRecentExtraAddressNotices(ctx, dbq.CountRecentExtraAddressNoticesParams{
		OrganizationID: orgID, AddressKey: key, WindowSecs: int32(NoticeWindow / time.Second),
	})
	if err != nil {
		return false, fmt.Errorf("check for a recent notice to the extra address: %w", err)
	}
	return notices == 0, nil
}

// Change sets which groups of a Team's email one of its extra addresses
// gets. Only the Team's Team owners and Organization admins may
// (tenancy.ErrForbidden); ErrNotFound means the Team has no such address.
// A change is audited; saving the same again records nothing.
func (s *Service) Change(ctx context.Context, m tenancy.Membership, teamID, id uuid.UUID, receives optout.Receives) (Address, error) {
	var out Address
	err := s.inTx(ctx, func(_ pgx.Tx, q *dbq.Queries) error {
		access, err := tenancy.LockTeamManager(ctx, q, m, teamID)
		if err != nil {
			return err
		}
		old, err := q.GetTeamExtraAddress(ctx, dbq.GetTeamExtraAddressParams{OrganizationID: m.OrgID, TeamID: teamID, ID: id})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("read the extra address: %w", err)
		}
		before := receivesOf(old)
		row := old
		if before != receives {
			if row, err = q.UpdateTeamExtraAddress(ctx, dbq.UpdateTeamExtraAddressParams{
				OrganizationID: m.OrgID, TeamID: teamID, ID: id,
				ReceivesDigest: receives.Digest, ReceivesRoutine: receives.Routine, ReceivesAttention: receives.Attention,
			}); err != nil {
				return fmt.Errorf("change the extra address: %w", err)
			}
			if err := audit.Record(ctx, q, audit.Entry{
				Organization: &m.OrgID,
				Actor:        access.ManagerActor(),
				Action:       audit.TeamExtraAddressChanged,
				TargetType:   audit.TargetTeam,
				TargetID:     teamID.String(),
				Related:      audit.ForTeam(teamID),
				Details: map[string]any{
					"team": access.TeamName(), "extraAddressId": id, "address": old.Address,
					"from": receivesDetails(before), "to": receivesDetails(receives),
				},
			}); err != nil {
				return err
			}
		}
		out = Address{ID: row.ID, Address: row.Address, Receives: receivesOf(row), AddedAt: row.CreatedAt}
		return nil
	})
	return out, err
}

// Remove removes one of a Team's extra addresses, which gets nothing more
// from it at once. Only the Team's Team owners and Organization admins may
// (tenancy.ErrForbidden); ErrNotFound means the Team has no such address.
// It's audited.
func (s *Service) Remove(ctx context.Context, m tenancy.Membership, teamID, id uuid.UUID) error {
	return s.inTx(ctx, func(_ pgx.Tx, q *dbq.Queries) error {
		access, err := tenancy.LockTeamManager(ctx, q, m, teamID)
		if err != nil {
			return err
		}
		row, err := q.DeleteTeamExtraAddress(ctx, dbq.DeleteTeamExtraAddressParams{OrganizationID: m.OrgID, TeamID: teamID, ID: id})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("remove the extra address: %w", err)
		}
		return audit.Record(ctx, q, audit.Entry{
			Organization: &m.OrgID,
			Actor:        access.ManagerActor(),
			Action:       audit.TeamExtraAddressRemoved,
			TargetType:   audit.TargetTeam,
			TargetID:     teamID.String(),
			Related:      audit.ForTeam(teamID),
			Details: map[string]any{
				"team": access.TeamName(), "extraAddressId": id, "address": row.Address, "receives": receivesDetails(receivesOf(row)),
			},
		})
	})
}

func receivesOf(r dbq.TeamExtraAddress) optout.Receives {
	return optout.Receives{Digest: r.ReceivesDigest, Routine: r.ReceivesRoutine, Attention: r.ReceivesAttention}
}

// receivesDetails is r as the audit log records it.
func receivesDetails(r optout.Receives) map[string]bool {
	return map[string]bool{"digest": r.Digest, "routine": r.Routine, "attention": r.Attention}
}

func (s *Service) inTx(ctx context.Context, fn func(tx pgx.Tx, q *dbq.Queries) error) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin transaction: %w", err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	if err := fn(tx, s.q.WithTx(tx)); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	return nil
}
