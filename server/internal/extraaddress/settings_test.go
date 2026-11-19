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
		"bücher.example":          "bücher.example",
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
