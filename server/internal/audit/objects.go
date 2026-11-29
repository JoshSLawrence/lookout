package audit

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
)

// Object is an object an audit entry names that has a page in the web app:
// its type, one of ObjectTypes, and its ID as entries name it. An Entra
// tenant's ID is its tenant ID, and the Mail connection's the
// Organization's, as for their entries' target.
type Object struct {
	Type string
	ID   string
}

// ObjectTypes are the kinds of object an audit entry can name that have a
// page, which an Organization admin may open every one of.
var ObjectTypes = []string{
	TargetAppRegistration, TargetRotationBinding, TargetTeam, TargetAccount,
	TargetEntraTenant, TargetKeyVaultConnection, TargetKeyVault, TargetMailConnection,
}

// MemberObjectTypes are the kinds whose pages any member may open: an
// Organization member who isn't an Organization admin opens only these.
// The rest are Organization admins' pages: a member's (ADR-0012), an Entra
// tenant's, a Key Vault connection's, a Registered vault's (ADR-0013) and
// the Mail connection's.
var MemberObjectTypes = []string{TargetAppRegistration, TargetRotationBinding, TargetTeam}

// ObjectIDKeys are the keys in an entry's details that hold the ID of an
// object with a page, at any depth, and its type. The value is the ID, or a
// from and to pair of them. A new action's details that name an object
// under one of these keys get its link without more work.
var ObjectIDKeys = map[string]string{
	"accountId":            TargetAccount,
	"teamId":               TargetTeam,
	"appRegistrationId":    TargetAppRegistration,
	"bindingId":            TargetRotationBinding,
	"registeredVaultId":    TargetKeyVault,
	"keyVaultConnectionId": TargetKeyVaultConnection,
	"entraTenantId":        TargetEntraTenant,
	"tenantId":             TargetEntraTenant,
}

// NotObjectIDKeys are the keys in an entry's details that end in "Id" but
// that a page's objects don't resolve, because they don't hold the ID of an
// object with a page, or hold one that no sentence links yet, and why.
// Every details key ending in "Id" is in ObjectIDKeys or here, as package
// httpapi's tests check of every entry they write, so a new one is placed
// on purpose.
var NotObjectIDKeys = map[string]string{
	"keyId":             "a client secret's key ID in Entra: no page",
	"clientSecretKeyId": "a client secret's key ID in Entra: no page",
	"currentKeyId":      "a client secret's key ID in Entra: no page",
	"newKeyId":          "a client secret's key ID in Entra: no page",
	"supersededKeyId":   "a client secret's key ID in Entra: no page",
	"missingKeyId":      "a client secret's key ID in Entra: no page",
	"clientSecretId":    "a client secret: no page",
	"clientId":          "an Entra application's client ID, not Lookout's",
	"appId":             "an Entra application ID, not Lookout's",
	"keyVaultSecretAppId": "the application ID a Key Vault secret's tag names: " +
		"Entra's, with no name in the sentence",
	"objectId":            "an Entra object ID, not Lookout's",
	"extraAddressId":      "an extra address: no page",
	"claimRequestId":      "a claim request: no page",
	"membershipRequestId": "a Membership request: no page",
	// A binding's vault's connection, for Organization admins only
	// (AdminDetails): a Key Vault connection's ID or an Entra tenant's, as
	// vaultConnectionKind says, so no one kind. No sentence names it: a
	// binding's entry names its Registered vault, which links to its
	// connection (#294, D3).
	"vaultConnectionId":            "a connection of either kind, as vaultConnectionKind says, which no sentence names",
	"vaultConnectionEntraTenantId": "the Entra tenant of a binding's vault's connection, which no sentence names",
	// What Graph said of a failed rotation (GraphDetails), for a support
	// case with Microsoft.
	"graphRequestId":       "Microsoft Graph's ID for a request it answered: no page",
	"graphClientRequestId": "Microsoft Graph's client request ID for a request it answered: no page",
}

// objectsOf returns the objects that entries name, as they'll be sent,
// that exist now in the Organization and that the reader may open: every
// kind for an Organization admin (admin), and MemberObjectTypes for anyone
// else. It reads them in one query of a primary-key lookup per kind, so a
// page costs the same whatever it holds, and none if it names nothing.
//
// It reads only entries as they'll be sent, with what the reader may not
// see already left out (ListOrganization), so a detail they don't get is
// never resolved.
func objectsOf(ctx context.Context, db dbq.DBTX, orgID uuid.UUID, entries []Row, admin bool) ([]Object, error) {
	types := ObjectTypes
	if !admin {
		types = MemberObjectTypes
	}
	named := map[string]map[uuid.UUID]bool{}
	add := func(typ, id string) {
		if !slices.Contains(types, typ) {
			return
		}
		u, err := uuid.Parse(id)
		if err != nil {
			return
		}
		if named[typ] == nil {
			named[typ] = map[uuid.UUID]bool{}
		}
		named[typ][u] = true
	}
	for _, e := range entries {
		add(e.TargetType, e.TargetID)
		for typ, id := range map[string]*uuid.UUID{
			TargetAppRegistration: e.AppRegistrationID, TargetTeam: e.TeamID, TargetEntraTenant: e.EntraTenantID,
		} {
			if id != nil {
				add(typ, id.String())
			}
		}
		var details any
		if err := json.Unmarshal(e.Details, &details); err != nil {
			return nil, fmt.Errorf("read audit entry %d: %w", e.ID, err)
		}
		namedIn(details, add)
	}
	if len(named) == 0 {
		return []Object{}, nil
	}
	ids := func(typ string) []uuid.UUID {
		out := make([]uuid.UUID, 0, len(named[typ]))
		for id := range named[typ] {
			out = append(out, id)
		}
		return out
	}
	rows, err := dbq.New(db).ListAuditObjects(ctx, dbq.ListAuditObjectsParams{
		OrganizationID:        orgID,
		AppRegistrationIds:    ids(TargetAppRegistration),
		RotationBindingIds:    ids(TargetRotationBinding),
		TeamIds:               ids(TargetTeam),
		AccountIds:            ids(TargetAccount),
		EntraTenantIds:        ids(TargetEntraTenant),
		KeyVaultConnectionIds: ids(TargetKeyVaultConnection),
		KeyVaultIds:           ids(TargetKeyVault),
		// The Mail connection's ID is the Organization's.
		MailConnection: named[TargetMailConnection][orgID],
	})
	if err != nil {
		return nil, fmt.Errorf("read which objects the audit log names exist: %w", err)
	}
	out := make([]Object, len(rows))
	for i, r := range rows {
		out[i] = Object{Type: r.Type, ID: r.ID}
	}
	slices.SortFunc(out, func(a, b Object) int {
		return cmp.Or(cmp.Compare(a.Type, b.Type), cmp.Compare(a.ID, b.ID))
	})
	return out, nil
}

// namedIn calls add with each object ID that details, decoded from JSON,
// holds under one of ObjectIDKeys, at any depth.
func namedIn(details any, add func(typ, id string)) {
	switch v := details.(type) {
	case map[string]any:
		for k, x := range v {
			if typ, ok := ObjectIDKeys[k]; ok {
				switch id := x.(type) {
				case string:
					add(typ, id)
				case map[string]any:
					// A change, from one to another.
					for _, side := range []string{"from", "to"} {
						if s, ok := id[side].(string); ok {
							add(typ, s)
						}
					}
				}
			}
			namedIn(x, add)
		}
	case []any:
		for _, x := range v {
			namedIn(x, add)
		}
	}
}
