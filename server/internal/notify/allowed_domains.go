package notify

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
)

// AllowedDomains are an Organization's Allowed domains (GLOSSARY.md): the
// email domains its extra addresses may be in, on its Teams, its
// Organization digest and its Rotation bindings. Package extraaddress
// refuses an address outside them when it's added, and the Deliverer skips
// one when it sends.
type AllowedDomains struct {
	// Any lets every domain through.
	Any bool
	// Domains are bare domains, lower-case, such as contoso.example.
	Domains []string
}

// Allows reports whether an extra address may be emailed: whether the part
// after its last @ is printable ASCII and, ignoring case, exactly one of
// the domains, or any domain is allowed. There are no wildcards: a
// subdomain is a domain of its own. A domain in another script never
// passes, even with Any domain: Unicode case-folding and IDNA disagree on
// letters such as İ, so it could match an allowed domain and deliver to
// another.
func (a AllowedDomains) Allows(address string) bool {
	s := strings.TrimSpace(address)
	if !PrintableASCII(s[strings.LastIndex(s, "@")+1:]) {
		return false
	}
	if a.Any {
		return true
	}
	return slices.Contains(a.Domains, AddressDomain(address))
}

// PrintableASCII reports whether s is all printable ASCII, '!' to '~'.
func PrintableASCII(s string) bool {
	for _, r := range s {
		if r < '!' || r > '~' {
			return false
		}
	}
	return true
}

// None reports whether no extra address may be added: there are no
// domains, and not any domain is allowed.
func (a AllowedDomains) None() bool { return !a.Any && len(a.Domains) == 0 }

// ReadAllowedDomains reads an Organization's Allowed domains.
func ReadAllowedDomains(ctx context.Context, q *dbq.Queries, orgID uuid.UUID) (AllowedDomains, error) {
	row, err := q.GetExtraAddressSettings(ctx, orgID)
	if err != nil {
		return AllowedDomains{}, fmt.Errorf("read the Organization's Allowed domains: %w", err)
	}
	return AllowedDomains{Any: row.ExtraAddressAnyDomain, Domains: row.ExtraAddressDomains}, nil
}
