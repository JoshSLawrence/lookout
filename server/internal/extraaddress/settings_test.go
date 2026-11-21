package extraaddress_test

import (
	"errors"
	"slices"
	"testing"

	"github.com/JoshSLawrence/lookout-v3/server/internal/extraaddress"
	"github.com/JoshSLawrence/lookout-v3/server/internal/notify"
)

// TestCleanDomain: a domain is trimmed, lower-cased and loses a leading @;
// anything that isn't one bare domain is refused, wildcards included.
func TestCleanDomain(t *testing.T) {
	for raw, want := range map[string]string{
		"contoso.example":         "contoso.example",
		" Contoso.Example ":       "contoso.example",
		"@fabrikam.example":       "fabrikam.example",
		"eu-west.contoso.example": "eu-west.contoso.example",
		"xn--bcher-kva.example":   "xn--bcher-kva.example",
		"localhost":               "localhost",
	} {
		if got, err := extraaddress.CleanDomain(raw); err != nil || got != want {
			t.Errorf("CleanDomain(%q) = %q, %v, want %q", raw, got, err, want)
		}
	}
	long := ""
	for range 64 {
		long += "a"
	}
	for _, raw := range []string{
		"", "@", "ops@contoso.example", "*.contoso.example", "contoso..example", ".contoso.example", "contoso.example.",
		"-contoso.example", "contoso-.example", "contoso example", "contoso.example/x", "contoso_example", long + ".example",
	} {
		_, err := extraaddress.CleanDomain(raw)
		if _, ok := errors.AsType[*extraaddress.InvalidDomainError](err); !ok {
			t.Errorf("CleanDomain(%q) = %v, want an InvalidDomainError", raw, err)
		}
	}
	// Only ASCII: Go folds İ to i, IDNA doesn't, so fabrİkam.example could
	// pass as fabrikam.example and deliver elsewhere. The ASCII form will do.
	for _, raw := range []string{"fabrİkam.example", "bücher.example", "＠contoso.example", "contoso．example"} {
		_, err := extraaddress.CleanDomain(raw)
		if e, ok := errors.AsType[*extraaddress.InvalidDomainError](err); !ok || !e.NonASCII {
			t.Errorf("CleanDomain(%q) = %v, want a NonASCII InvalidDomainError", raw, err)
		}
	}
}

// TestCleanASCII: an extra address, or the Notification contact, is all
// printable ASCII: a domain that isn't is refused, saying so, and so is a
// full-width @.
func TestCleanASCII(t *testing.T) {
	for raw, want := range map[string]error{
		"it@fabrİkam.example":       extraaddress.ErrNonASCIIDomain,
		"it@bücher.example":         extraaddress.ErrNonASCIIDomain,
		"it＠fabrikam.example":       extraaddress.ErrUnprintableAddress,
		"İt@fabrikam.example":       extraaddress.ErrUnprintableAddress,
		"it@xn--bcher-kva.example":  nil,
		" It@Fabrikam.example ":     nil,
		"it@fabrikam.example\u200b": extraaddress.ErrNonASCIIDomain,
	} {
		if _, err := extraaddress.Clean(raw); !errors.Is(err, want) || (want == nil && err != nil) {
			t.Errorf("Clean(%q) = %v, want %v", raw, err, want)
		}
	}
}

// TestAllowedDomains: an address is allowed if the part after its last @,
// ignoring case, is exactly one of the domains, or any domain is.
func TestAllowedDomains(t *testing.T) {
	a := notify.AllowedDomains{Domains: []string{"contoso.example", "eu.fabrikam.example"}}
	for address, want := range map[string]bool{
		"it@contoso.example":               true,
		"IT@CONTOSO.Example":               true,
		" it@contoso.example ":             true,
		"it@eu.fabrikam.example":           true,
		"it@fabrikam.example":              false,
		"it@west.eu.fabrikam.example":      false,
		"it@eu.contoso.example":            false,
		"it@contoso.example.evil":          false,
		`"a@contoso.example"@evil.example`: false,
	} {
		if got := a.Allows(address); got != want {
			t.Errorf("Allows(%q) = %v, want %v", address, got, want)
		}
	}
	if !(notify.AllowedDomains{Any: true}).Allows("ops@anywhere.example") {
		t.Error("Any domain doesn't allow every domain")
	}
	// A domain not in ASCII never passes, even one that folds to an allowed
	// one, even with Any domain.
	for _, address := range []string{"it@fabrİkam.example", "it@bücher.example"} {
		if (notify.AllowedDomains{Domains: []string{"fabrikam.example", "bucher.example"}}).Allows(address) ||
			(notify.AllowedDomains{Any: true}).Allows(address) {
			t.Errorf("%q is allowed", address)
		}
	}
	if !(notify.AllowedDomains{}).None() || (notify.AllowedDomains{Any: true}).None() || a.None() {
		t.Error("None is wrong")
	}
}

// TestNewOnes: the addresses a save adds are those it didn't have,
// ignoring case.
func TestNewOnes(t *testing.T) {
	got := extraaddress.NewOnes([]string{"a@contoso.example", "B@contoso.example"}, []string{"A@contoso.example", "c@contoso.example", "b@contoso.example"})
	if !slices.Equal(got, []string{"c@contoso.example"}) {
		t.Errorf("NewOnes = %v", got)
	}
	if got := extraaddress.NewOnes(nil, nil); len(got) != 0 {
		t.Errorf("NewOnes of nothing = %v", got)
	}
}
