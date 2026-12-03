package extraaddress

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode"

	"github.com/jackc/pgx/v5"

	"github.com/JoshSLawrence/lookout-v3/server/internal/audit"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/notify"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
)

// The Organization's settings for its extra addresses, which only its
// Organization admins see and change: its Allowed domains, and its
// Notification contact. The Allowed domains start as the domain of the
// Mail connection's sender mailbox (package mailconn, and migration
// 00040). Lookout suggests the domains its members' email addresses and
// UPNs are in, but never adds one by itself: a guest's personal domain
// would open the door to every address there.

// MaxAllowedDomains is how many Allowed domains an Organization may have.
const MaxAllowedDomains = 50

// maxDomainLength is the longest domain, in characters, as DNS allows.
const maxDomainLength = 253

// Errors.
var (
	// ErrTooManyDomains means more than MaxAllowedDomains Allowed domains.
	ErrTooManyDomains = errors.New("too many Allowed domains")
	// ErrInvalidContact means the Notification contact isn't one email
	// address, as Clean checks it.
	ErrInvalidContact = errors.New("the Notification contact isn't one email address")
	// ErrSettingsChanged means the settings changed since the version a
	// change was made from: another Organization admin's change would be
	// undone.
	ErrSettingsChanged = errors.New("the extra address settings changed meanwhile")
)

// InvalidDomainError means Domain, as typed, isn't a domain. NonASCII
// means it has a character other than ASCII, so its ASCII form, xn--…,
// will do.
type InvalidDomainError struct {
	Domain   string
	NonASCII bool
}

func (e *InvalidDomainError) Error() string { return fmt.Sprintf("%q isn't a domain", e.Domain) }

// Settings are an Organization's settings for its extra addresses.
type Settings struct {
	// Allowed are the Allowed domains.
	Allowed notify.AllowedDomains
	// NotificationContact is the address readers of an extra address may
	// write to, such as a shared admin mailbox, or "" for none.
	NotificationContact string
	// Version counts the changes to them. A change names the version it
	// was made from, and is refused if they've changed since.
	Version int
}

// Suggestion is a domain the Organization's members' email addresses or
// UPNs are in, and how many members use it.
type Suggestion struct {
	Domain  string
	Members int
}

// SettingsView is the Settings as Organization admins see them.
type SettingsView struct {
	Settings
	// Suggestions are the domains members use, most used first, Allowed
	// ones included.
	Suggestions []Suggestion
	// SenderDomain is the domain of the Mail connection's sender mailbox,
	// or "" while the Organization has none.
	SenderDomain string
}

// CleanDomain checks that raw is one domain, such as contoso.example, and
// returns it trimmed and lower-cased, without a leading @: ASCII letters,
// digits and hyphens in dot-separated labels of up to 63 characters, none
// starting or ending with a hyphen, and at most maxDomainLength in all. A
// domain in another script is refused (InvalidDomainError.NonASCII): its
// ASCII form, xn--…, is how it's matched as it's delivered.
func CleanDomain(raw string) (string, error) {
	t := strings.TrimPrefix(strings.TrimSpace(raw), "@")
	for _, r := range t {
		if r > unicode.MaxASCII {
			return "", &InvalidDomainError{Domain: raw, NonASCII: true}
		}
	}
	d := strings.ToLower(t)
	if d == "" || len(d) > maxDomainLength {
		return "", &InvalidDomainError{Domain: raw}
	}
	for label := range strings.SplitSeq(d, ".") {
		if label == "" || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return "", &InvalidDomainError{Domain: raw}
		}
		for _, r := range label {
			if r != '-' && (r < 'a' || r > 'z') && (r < '0' || r > '9') {
				return "", &InvalidDomainError{Domain: raw}
			}
		}
	}
	return d, nil
}

// clean checks set: each domain with CleanDomain, repeats dropped, at most
// MaxAllowedDomains, and the Notification contact, if any, with Clean. The
// contact need not be in an Allowed domain: Lookout never emails it, and
// readers write to it themselves.
func (set Settings) clean() (Settings, error) {
	out := Settings{Allowed: notify.AllowedDomains{Any: set.Allowed.Any, Domains: []string{}}, Version: set.Version}
	for _, raw := range set.Allowed.Domains {
		d, err := CleanDomain(raw)
		if err != nil {
			return Settings{}, err
		}
		if !slices.Contains(out.Allowed.Domains, d) {
			out.Allowed.Domains = append(out.Allowed.Domains, d)
		}
	}
	if len(out.Allowed.Domains) > MaxAllowedDomains {
		return Settings{}, ErrTooManyDomains
	}
	if c := strings.TrimSpace(set.NotificationContact); c != "" {
		contact, err := Clean(c)
		if err != nil {
			return Settings{}, fmt.Errorf("%w: %w", ErrInvalidContact, err)
		}
		out.NotificationContact = contact
	}
	return out, nil
}

// readSettings reads the Organization's Settings.
func readSettings(ctx context.Context, q *dbq.Queries, m tenancy.Membership) (Settings, error) {
	row, err := q.GetExtraAddressSettings(ctx, m.OrgID)
	if err != nil {
		return Settings{}, fmt.Errorf("read the Organization's extra address settings: %w", err)
	}
	out := Settings{
		Allowed: notify.AllowedDomains{Any: row.ExtraAddressAnyDomain, Domains: row.ExtraAddressDomains},
		Version: int(row.ExtraAddressSettingsVersion),
	}
	if out.Allowed.Domains == nil {
		out.Allowed.Domains = []string{}
	}
	if row.NotificationContact != nil {
		out.NotificationContact = *row.NotificationContact
	}
	return out, nil
}

// Settings returns the Organization's settings for its extra addresses,
// with suggestions. Only Organization admins may: anyone else gets
// tenancy.ErrForbidden.
func (s *Service) Settings(ctx context.Context, m tenancy.Membership) (SettingsView, error) {
	if !m.IsAdmin() {
		return SettingsView{}, tenancy.ErrForbidden
	}
	set, err := readSettings(ctx, s.q, m)
	if err != nil {
		return SettingsView{}, err
	}
	out := SettingsView{Settings: set, Suggestions: []Suggestion{}}
	rows, err := s.q.ListMemberAddressDomains(ctx, m.OrgID)
	if err != nil {
		return SettingsView{}, fmt.Errorf("list the domains the Organization's members use: %w", err)
	}
	for _, r := range rows {
		out.Suggestions = append(out.Suggestions, Suggestion{Domain: r.Domain, Members: int(r.Members)})
	}
	sender, err := s.q.GetMailConnectionSender(ctx, m.OrgID)
	switch {
	case err == nil:
		out.SenderDomain = notify.AddressDomain(sender)
	case !errors.Is(err, pgx.ErrNoRows):
		return SettingsView{}, fmt.Errorf("read the Mail connection's sender mailbox: %w", err)
	}
	return out, nil
}

// SettingsChange is what changing the settings did, or, on a dry run,
// would do.
type SettingsChange struct {
	// Settings are as saved, or as they would be.
	Settings Settings
	// WouldBlock is how many of the Organization's extra addresses, on
	// its Teams, its Organization digest, Organization admin email and its
	// Rotation bindings, the Allowed domains let through until now and
	// not after: an address on two lists counts twice.
	WouldBlock int
}

// SetSettings replaces the Organization's settings for its extra
// addresses. Only Organization admins may (tenancy.ErrForbidden). It
// fails, changing nothing, with *InvalidDomainError, ErrTooManyDomains or
// ErrInvalidContact, or with ErrSettingsChanged unless set.Version is the
// version they're at, so a change from a stale copy can't undo another
// admin's; a dry run checks it too. With dryRun it saves nothing, and says what it would
// block. A change is audited; saving the same again records nothing. Extra
// addresses outside the new Allowed domains stay where they are, and get
// nothing from now.
func (s *Service) SetSettings(ctx context.Context, m tenancy.Membership, set Settings, dryRun bool) (SettingsChange, error) {
	if !m.IsAdmin() {
		return SettingsChange{}, tenancy.ErrForbidden
	}
	after, err := set.clean()
	if err != nil {
		return SettingsChange{}, err
	}
	out := SettingsChange{Settings: after}
	err = s.inTx(ctx, func(_ pgx.Tx, q *dbq.Queries) error {
		if err := tenancy.LockAsAdmin(ctx, q, m); err != nil {
			return err
		}
		before, err := readSettings(ctx, q, m)
		if err != nil {
			return err
		}
		if before.Version != after.Version {
			return ErrSettingsChanged
		}
		addresses, err := q.ListOrganizationExtraAddresses(ctx, m.OrgID)
		if err != nil {
			return fmt.Errorf("list the Organization's extra addresses: %w", err)
		}
		for _, a := range addresses {
			if before.Allowed.Allows(a) && !after.Allowed.Allows(a) {
				out.WouldBlock++
			}
		}
		if dryRun || sameSettings(before, after) {
			return nil
		}
		out.Settings.Version++
		var contact *string
		if after.NotificationContact != "" {
			contact = &after.NotificationContact
		}
		if err := q.SetExtraAddressSettings(ctx, dbq.SetExtraAddressSettingsParams{
			OrganizationID: m.OrgID, AnyDomain: after.Allowed.Any, Domains: after.Allowed.Domains, NotificationContact: contact,
		}); err != nil {
			return fmt.Errorf("save the extra address settings: %w", err)
		}
		return audit.Record(ctx, q, audit.Entry{
			Organization: &m.OrgID,
			Actor:        m.Actor(),
			Action:       audit.OrganizationExtraAddressSettingsChanged,
			TargetType:   audit.TargetOrganization,
			TargetID:     m.OrgID.String(),
			Details:      map[string]any{"from": settingsDetails(before), "to": settingsDetails(after), "blocked": out.WouldBlock},
		})
	})
	if err != nil {
		return SettingsChange{}, err
	}
	return out, nil
}

// sameSettings reports whether a and b are the same settings, with the
// domains in the same order.
func sameSettings(a, b Settings) bool {
	return a.Allowed.Any == b.Allowed.Any && slices.Equal(a.Allowed.Domains, b.Allowed.Domains) &&
		a.NotificationContact == b.NotificationContact
}

// settingsDetails is set as the audit log records it.
func settingsDetails(set Settings) map[string]any {
	var contact any
	if set.NotificationContact != "" {
		contact = set.NotificationContact
	}
	return map[string]any{"anyDomain": set.Allowed.Any, "domains": set.Allowed.Domains, "notificationContact": contact}
}
