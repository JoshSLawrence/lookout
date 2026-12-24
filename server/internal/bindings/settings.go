package bindings

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/extraaddress"
	"github.com/JoshSLawrence/lookout-v3/server/internal/rotationpolicy"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
)

// Limits on what people enter.
const (
	// MaxExtraRecipients is how many extra addresses a binding or app
	// registration default may name.
	MaxExtraRecipients = extraaddress.MaxPerBinding
)

// Validation errors. Each is wrapped with what's wrong.
var (
	// ErrInvalidVault means both a Registered vault and a vault URI, or
	// neither.
	ErrInvalidVault           = errors.New("name either a Registered vault or a vault URI")
	ErrInvalidVaultURI        = errors.New("invalid vault URI")
	ErrInvalidSecretName      = errors.New("invalid Key Vault secret name")
	ErrInvalidExtraRecipients = errors.New("invalid extra addresses")
)

// Settings are what a Team owner sets on a Rotation binding.
type Settings struct {
	// RegisteredVaultID or VaultURI names the vault: exactly one of them.
	RegisteredVaultID  *uuid.UUID
	VaultURI           *string
	KeyVaultSecretName string
	// Overrides are the binding's own values; nil takes the Organization
	// default.
	Overrides       rotationpolicy.Overrides
	ExtraRecipients []string
	// OverwriteExisting confirms that a Key Vault secret that already
	// exists, which Lookout didn't write, may be overwritten. It's needed
	// only when the pre-check finds one, and isn't kept.
	OverwriteExisting bool
}

// cleaned are Settings that passed validation, normalized.
type cleaned struct {
	vault      vaultChoice
	name       string
	overrides  rotationpolicy.Overrides
	recipients []string
	overwrite  bool
}

func (s Settings) clean(suffixes []string) (cleaned, error) {
	if (s.RegisteredVaultID == nil) == (s.VaultURI == nil) {
		return cleaned{}, ErrInvalidVault
	}
	vault := vaultChoice{registered: s.RegisteredVaultID}
	if s.VaultURI != nil {
		var err error
		if vault.uri, err = azure.ParseVaultURI(*s.VaultURI, suffixes); err != nil {
			return cleaned{}, fmt.Errorf("%w: %w", ErrInvalidVaultURI, err)
		}
	}
	name := strings.TrimSpace(s.KeyVaultSecretName)
	if !azure.ValidKeyVaultSecretName(name) {
		return cleaned{}, fmt.Errorf("%w: use 1 to 127 letters, digits and hyphens", ErrInvalidSecretName)
	}
	recipients, err := cleanRecipients(s.ExtraRecipients)
	if err != nil {
		return cleaned{}, err
	}
	return cleaned{vault: vault, name: name, overrides: s.Overrides, recipients: recipients, overwrite: s.OverwriteExisting}, nil
}

// cleanRecipients checks that each extra address is one bare email
// address, as extraaddress.Clean checks a Team's, trims them, and drops
// repeats, ignoring case. Whether each may be added, by its domain and
// whose it is, is checked under the Organization's lock
// (extraaddress.CheckBindingAdditions).
func cleanRecipients(in []string) ([]string, error) {
	out := []string{}
	for _, raw := range in {
		a := strings.TrimSpace(raw)
		if a == "" {
			continue
		}
		_, err := extraaddress.Clean(a)
		switch {
		case errors.Is(err, extraaddress.ErrNonASCIIDomain):
			return nil, fmt.Errorf("%w: %q's domain isn't in ASCII. Use the domain's ASCII form, such as xn--bcher-kva.example: Lookout takes only plain letters, digits, hyphens and dots after the @", ErrInvalidExtraRecipients, a)
		case errors.Is(err, extraaddress.ErrUnprintableAddress):
			return nil, fmt.Errorf("%w: %q has a character that isn't plain letters, digits or punctuation, "+
				"such as a full-width @, a zero-width space or an accented letter, which can make it look like another address", ErrInvalidExtraRecipients, a)
		case err != nil:
			return nil, fmt.Errorf("%w: %q isn't one email address of at most %d characters, such as someone@contoso.example",
				ErrInvalidExtraRecipients, a, extraaddress.MaxAddressLength)
		}
		if !slices.ContainsFunc(out, func(o string) bool { return strings.EqualFold(o, a) }) {
			out = append(out, a)
		}
	}
	if len(out) > MaxExtraRecipients {
		return nil, fmt.Errorf("%w: name at most %d", ErrInvalidExtraRecipients, MaxExtraRecipients)
	}
	return out, nil
}

// overridesOf reads a binding's overrides from its columns.
func overridesOf(lifetime, threshold, headsUp, deletion, gracePeriod *int32) rotationpolicy.Overrides {
	return rotationpolicy.Overrides{
		LifetimeDays:              intPtr(lifetime),
		RotationThresholdDays:     intPtr(threshold),
		HeadsUpOffsetDays:         intPtr(headsUp),
		DeletionWarningOffsetDays: intPtr(deletion),
		GracePeriodDays:           intPtr(gracePeriod),
	}
}

func intPtr(x *int32) *int {
	if x == nil {
		return nil
	}
	v := int(*x)
	return &v
}

// int32Ptr converts an override for the database. Resolve has already
// checked it's a number of days, far inside int32.
func int32Ptr(x *int) *int32 {
	if x == nil || *x < math.MinInt32 || *x > math.MaxInt32 {
		return nil
	}
	v := int32(*x)
	return &v
}

// tenantPolicy is the Entra tenant's passwordLifetime policy, as Resolve
// takes it, if Lookout knows one.
func tenantPolicy(name, status string, days *int32) rotationpolicy.TenantPolicy {
	p := rotationpolicy.TenantPolicy{EntraTenant: name}
	if status == string(azure.PasswordLifetimeSet) && days != nil {
		d := int(*days)
		p.MaxPasswordLifetimeDays = &d
	}
	return p
}

// WriteModeError means the Entra tenant's write mode doesn't let Lookout
// create client secrets on the app registration.
type WriteModeError struct {
	// Mode is the Entra tenant's write mode, or "" if Lookout hasn't
	// detected it yet.
	Mode azure.WriteMode
}

func (e *WriteModeError) Error() string {
	if e.Mode == azure.WriteModeOwnedOnly {
		return "the Entra connection is Owned-only and isn't one of the app registration's Entra owners"
	}
	return fmt.Sprintf("the Entra connection's write mode %q can't create client secrets", e.Mode)
}

// Rotatable fails unless Lookout may rotate the client secrets of app: a
// claimed app registration that isn't a connection's, that exists in
// Entra, and that its Entra tenant's write mode lets Lookout write to.
func Rotatable(app dbq.AppRegistrationView, writeMode *string) error {
	switch {
	case app.IsEntraConnection || app.IsMailConnection || app.IsKeyVaultConnection:
		return ErrConnectionApp
	case app.TeamID == nil:
		return ErrNotClaimed
	case app.DeletedInEntraAt != nil:
		return ErrDeletedInEntra
	}
	return writable(writeMode, app.LookoutIsOwner)
}

// writable fails unless the write mode lets Lookout write to an app
// registration it is, or isn't, an Entra owner of.
func writable(writeMode *string, lookoutIsOwner bool) error {
	mode := azure.WriteMode("")
	if writeMode != nil {
		mode = azure.WriteMode(*writeMode)
	}
	switch {
	case mode == azure.WriteModeTenantWide:
		return nil
	case mode == azure.WriteModeOwnedOnly && lookoutIsOwner:
		return nil
	}
	return &WriteModeError{Mode: mode}
}

// canManage reports whether m manages a Team, given m's role in it: an
// Organization admin, or one of its Team owners. It's a quick check before
// work that costs something, such as a Key Vault pre-check; the change
// itself checks again under the Organization's lock.
func canManage(m tenancy.Membership, myRole *string) bool {
	return m.IsAdmin() || (myRole != nil && tenancy.TeamRole(*myRole) == tenancy.TeamRoleOwner)
}
