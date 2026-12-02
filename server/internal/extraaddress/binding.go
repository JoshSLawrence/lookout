package extraaddress

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/JoshSLawrence/lookout-v3/server/internal/audit"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/notify"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
)

// A Rotation binding's extra addresses: mailboxes a Team owner, or an
// Organization admin, lists on one Rotation binding, which get every email
// about that binding (package bindings saves them). They're under the same
// guardrails as a Team's, checked when the binding is created or changed:
// each address is one bare address (Clean), in one of the Allowed domains,
// not an Organization member's email or UPN, ignoring a +tag; the
// additions count towards AdditionsPerWindow; and each new address gets a
// first notice, unless the Organization sent it one in the last
// NoticeWindow from any list. Only the addresses being added are checked:
// one already on the binding stays, and while it's outside the Allowed
// domains it's marked Blocked and gets nothing (package notify).

// MaxPerBinding is how many extra addresses a Rotation binding, or an app
// registration default, may have.
const MaxPerBinding = 20

// NewOnes returns the addresses in after that aren't in before, ignoring
// case, in after's order.
func NewOnes(before, after []string) []string {
	var out []string
	for _, a := range after {
		if !slices.ContainsFunc(before, func(b string) bool { return strings.EqualFold(a, b) }) {
			out = append(out, a)
		}
	}
	return out
}

// CheckBindingAdditions checks addresses, already Clean, that m's Account
// is adding to a Rotation binding. It fails with *RateLimitedError if they
// would take the Account past AdditionsPerWindow, then as Add does with
// ErrNoAllowedDomains, *DomainNotAllowedError or *OrganizationMemberError
// for the first that isn't allowed. The caller holds the Organization's
// lock, as tenancy.LockTeam takes it, and calls RecordBindingAdditions
// once the binding is saved.
func CheckBindingAdditions(ctx context.Context, q *dbq.Queries, m tenancy.Membership, added []string) error {
	if len(added) == 0 {
		return nil
	}
	recent, err := q.GetRecentExtraAddressAdditions(ctx, dbq.GetRecentExtraAddressAdditionsParams{
		OrganizationID: m.OrgID, AccountID: m.AccountID, Actions: additionActions, WindowSecs: int32(AdditionWindow / time.Second),
		Slots: int64(len(added)), Allowed: AdditionsPerWindow,
	})
	if err != nil {
		return fmt.Errorf("count the extra addresses you added recently: %w", err)
	}
	if int(recent.Added)+len(added) > AdditionsPerWindow {
		return &RateLimitedError{RetryAfter: time.Duration(recent.RetryAfterSeconds) * time.Second}
	}
	return CheckAddresses(ctx, q, m.OrgID, added)
}

// CheckAddresses checks addresses, already Clean, being added to a
// Rotation binding: each must be in one
// of the Allowed domains and not an Organization member's, as for Add.
func CheckAddresses(ctx context.Context, q *dbq.Queries, orgID uuid.UUID, added []string) error {
	for _, a := range added {
		if err := checkDomainAndMember(ctx, q, orgID, a, strings.ToLower(a)); err != nil {
			return err
		}
	}
	return nil
}

// Binding is the Rotation binding extra addresses were added to, as their
// first notices and the audit log name it.
type Binding struct {
	ID                  uuid.UUID
	AppRegistrationID   uuid.UUID
	EntraTenantID       uuid.UUID
	AppRegistrationName string
	KeyVaultSecretName  string
	// VaultURI is its vault, and RegisteredVaultID and RegisteredVault its
	// Registered vault, if it's on one, which name the binding in the audit
	// log, before its Key Vault secret's name.
	VaultURI          string
	RegisteredVaultID *uuid.UUID
	RegisteredVault   *string
}

// RecordBindingAdditions sends each address added to Rotation binding b
// its first notice, through recorder in tx, unless the Organization sent it
// one in the last NoticeWindow, and audits each addition, as access's
// Account. It's for addresses CheckBindingAdditions passed, in the same
// transaction.
func RecordBindingAdditions(ctx context.Context, tx pgx.Tx, q *dbq.Queries, recorder *notify.Recorder,
	m tenancy.Membership, access tenancy.TeamAccess, b Binding, added []string,
) error {
	teamID := access.TeamID()
	for _, address := range added {
		sent, err := noticeDue(ctx, q, m.OrgID, strings.ToLower(address))
		if err != nil {
			return err
		}
		if sent {
			if _, err := recorder.Record(ctx, tx, m.OrgID, notify.Event{
				Kind: notify.KindExtraAddressAdded, Addresses: []string{address},
				Data: notify.ExtraAddressAddedData{
					List: notify.ExtraAddressListRotationBinding, OrganizationName: m.Name, TeamName: access.TeamName(),
					Address: address, ByOrganizationAdmin: access.TeamRole() != tenancy.TeamRoleOwner,
					AppRegistrationName: b.AppRegistrationName, KeyVaultSecretName: b.KeyVaultSecretName,
				},
			}); err != nil {
				return fmt.Errorf("send the extra address its first notice: %w", err)
			}
		}
		if err := audit.Record(ctx, q, audit.Entry{
			Organization: &m.OrgID,
			Actor:        access.ManagerActor(),
			Action:       audit.BindingExtraAddressAdded,
			TargetType:   audit.TargetRotationBinding,
			TargetID:     b.ID.String(),
			Related:      audit.ForAppRegistration(b.AppRegistrationID, b.EntraTenantID, &teamID),
			Details:      b.details(address, sent),
		}); err != nil {
			return err
		}
	}
	return nil
}

// details are an audit entry's for address, added to b: the binding, its
// vault as the audit log names it, and whether the address got its notice.
// Only the binding's Team and Organization admins see its Registered vault
// (audit.TeamDetails).
func (b Binding) details(address string, sent bool) map[string]any {
	d := map[string]any{
		"appRegistrationId": b.AppRegistrationID.String(), "appRegistration": b.AppRegistrationName,
		"vaultUri": b.VaultURI, "keyVaultSecretName": b.KeyVaultSecretName, "address": address, "noticeSent": sent,
		"registeredVaultId": nil, "registeredVault": nil,
	}
	if b.RegisteredVaultID != nil && b.RegisteredVault != nil {
		d["registeredVaultId"], d["registeredVault"] = b.RegisteredVaultID.String(), *b.RegisteredVault
	}
	return d
}
