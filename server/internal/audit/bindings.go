package audit

import "github.com/google/uuid"

// Actions on Rotation bindings, and on the app registration defaults there
// were until migration 00062. A binding's entries target the binding; an
// app registration default's target its app registration. None records a client secret's value: Lookout never
// has one to record but in memory, during a rotation.
const (
	// BindingCreated is a Team owner or Organization admin creating a
	// Rotation binding. details.adopted says whether it adopted the
	// selected client secret as current, rather than rotating it.
	BindingCreated Action = "rotation_binding.created"
	// BindingUpdated is someone changing a Rotation binding's settings.
	BindingUpdated Action = "rotation_binding.updated"
	// BindingDeleted is a Team owner or Organization admin deleting a
	// Rotation binding (#377). Nothing changed in Entra or Key Vault:
	// details.kept lists the client secrets it tracked, which stay there,
	// unmanaged, by how it tracked them (current, superseded and pending),
	// each with inEntra, whether it was in Entra when Lookout last saw it
	// (bindings.KeptClientSecret): a Broken binding's current one was gone
	// already;
	// details.settings are its Rotation schedule and extra addresses, as
	// BindingUpdated records them, so it can be set up again; details.state
	// is the state it was in, details.keyVaultSecretWritten whether a
	// rotation had written its Key Vault secret, and details.noteDeleted
	// whether its Note went with it.
	BindingDeleted Action = "rotation_binding.deleted"
	// BindingExtraAddressAdded is a Team owner or Organization admin adding
	// an extra address to a Rotation binding, as they create or change it:
	// one entry for each address, next to the binding's own entry, which
	// counts towards the extra addresses an Account may add in an hour
	// (package extraaddress). details.address is the address, as it was
	// added, and details.noticeSent whether Lookout sent it the first
	// notice: it doesn't when it sent the address one in the last day.
	BindingExtraAddressAdded Action = "rotation_binding.extra_address_added"
	// RotationForced is someone asking for a rotation now.
	RotationForced Action = "rotation_binding.rotation_forced"
	// WriteNowRequested is someone asking for a rotation to write its new
	// client secret's value to Key Vault without waiting for Entra to accept
	// it everywhere. details.waiting says whether the rotation was waiting, or
	// is the one they forced with it.
	WriteNowRequested Action = "rotation_binding.write_now_requested"
	// BindingRotated is the system rotating a binding's client secret.
	// details.waited says whether it waited before it wrote the value to Key
	// Vault; if someone's request kept it from waiting, or cut the wait short,
	// details.writeNowAt says when, and details.writeNowBy is their Account.
	// With details.interrupted, and no details.waited, the rotation that wrote
	// it was interrupted before it was recorded, and a later one recorded it.
	BindingRotated Action = "rotation_binding.rotated"
	// RotationFailed is a rotation failing. details.failing says whether
	// the binding is now failing. If Microsoft Graph refused a call the
	// rotation made, details has what Graph said (GraphDetails).
	RotationFailed Action = "rotation_binding.rotation_failed"
	// RotationRefused is the system refusing to rotate a binding because
	// something else wrote its Key Vault secret's latest version, which
	// makes the binding failing at once. Either that version's
	// lookout-app-id tag names another app registration, whose application
	// ID details.keyVaultSecretAppId is; or the tag isn't an application ID,
	// and details has neither keyVaultSecretAppId nor a true untagged; or
	// details.untagged, it has no lookout-app-id tag though the binding has
	// written to it before. Nothing was written to Key Vault.
	RotationRefused Action = "rotation_binding.rotation_refused"
	// CleanupForced is someone asking for a superseded client secret to be
	// deleted from Entra now, before it expires.
	CleanupForced Action = "rotation_binding.cleanup_forced"
	// ClientSecretCleanedUp is the system deleting a superseded client
	// secret from Entra, on schedule or forced, or finding it already
	// gone. details.forced and details.alreadyGone say which.
	ClientSecretCleanedUp Action = "rotation_binding.cleaned_up"
	// CleanupFailed is the system failing to delete a superseded client
	// secret from Entra. details.error says why.
	CleanupFailed Action = "rotation_binding.cleanup_failed"
	// BindingBroken is the system finding a binding's current client
	// secret gone from Entra.
	BindingBroken Action = "rotation_binding.broken"
	// BindingRecovered is the system finding a Broken binding's current
	// client secret in Entra after all, so it's no longer broken.
	BindingRecovered Action = "rotation_binding.recovered"
	// BindingRepaired is someone repairing a Broken binding by adopting
	// another client secret as current. A rotation that repairs one is
	// BindingRotated, with details.repaired.
	BindingRepaired Action = "rotation_binding.repaired"
	// BindingPaused is the system pausing a binding because its app
	// registration was deleted in Entra.
	BindingPaused Action = "rotation_binding.paused"
	// BindingResumed is the system resuming a paused binding because its
	// app registration was restored in Entra.
	BindingResumed Action = "rotation_binding.resumed"
	// AppRegistrationDefaultChanged is someone changing an app
	// registration default. App registration defaults are gone (migration
	// 00062), so nothing writes it now, but the audit log keeps the
	// entries.
	AppRegistrationDefaultChanged Action = "app_registration.rotation_default_changed"
	// AppRegistrationDefaultRemoved is migration 00062 removing an app
	// registration default, as the system: details holds everything it
	// held, and vaultBecameTeamDefault whether its vault became its Team's
	// default Key Vault.
	AppRegistrationDefaultRemoved Action = "app_registration.rotation_default_removed"
	// AppRegistrationOverridesCleared is a Lock clearing the overrides of
	// a value that an app registration's Rotation bindings kept: locking an
	// Organization default, or, with details.lockedBy team, a Team default.
	// details.cleared lists each, with its old value. No Lock changes a
	// binding any more (ADR-0016), so nothing writes it now, but the audit
	// log keeps the entries.
	AppRegistrationOverridesCleared Action = "app_registration.overrides_cleared"
	// TeamRotationDefaultsChanged is a Team owner, or an Organization admin,
	// changing a Team's defaults for its Rotation bindings: details.from and
	// details.to are the Team's own values before and after. With
	// details.reason vault_registered, it's an Organization admin
	// registering the vault at the Team's default vault URI, which made the
	// default that Registered vault. With longest_lifetime_lowered, it's one
	// lowering the longest Lifetime allowed, which lowered the Team's own, and
	// from and to have only the Lifetime.
	TeamRotationDefaultsChanged Action = "team.rotation_defaults_changed"
	// TeamRotationDefaultsCleared is a change elsewhere clearing part of a
	// Team's defaults: details.reason says which. organization_lock is an
	// Organization admin locking an Organization default, and
	// details.cleared lists each value cleared, with its old value and
	// whether the Team Locked it. vault_unshared, vault_removed,
	// vault_registered and unregistered_vaults_not_allowed are a change to
	// the vaults clearing the Team's default Key Vault, details.clearedVault,
	// and details.vaultLocked whether the Team Locked it.
	TeamRotationDefaultsCleared Action = "team.rotation_defaults_cleared"
)

// TargetRotationBinding is a Rotation binding, identified by Lookout's ID
// for it.
const TargetRotationBinding = "rotation_binding"

// BindingRef is a Rotation binding as an audit entry's details name it.
type BindingRef struct {
	AppRegistrationID  uuid.UUID
	AppRegistration    string
	VaultURI           string
	KeyVaultSecretName string
	// Team is the name of the Team that claims its app registration, if one
	// does.
	Team *string
	// RegisteredVaultID and RegisteredVault are the Registered vault it's
	// on, if it's on one.
	RegisteredVaultID *uuid.UUID
	RegisteredVault   *string
}

// BindingDetails are the details every entry that names a Rotation binding
// starts with, for an action to add its own to: its app registration, its
// vault URI and Key Vault secret's name, the Team that claims it, as team,
// and the Registered vault it's on, as registeredVaultId and
// registeredVault, or nil for both on an unregistered vault. A Key Vault
// secret's name is unique only within its vault, so its sentence names the
// binding vault first (#398), by this name or else by its vaultUri's host.
// Only the binding's Team and Organization admins see its Registered vault
// (TeamDetails); entries written before #398 have neither.
func BindingDetails(b BindingRef) map[string]any {
	d := map[string]any{
		"appRegistrationId": b.AppRegistrationID.String(), "appRegistration": b.AppRegistration,
		"vaultUri": b.VaultURI, "keyVaultSecretName": b.KeyVaultSecretName,
	}
	if b.Team != nil {
		d["team"] = *b.Team
	}
	BindingVaultDetails(d, b.RegisteredVaultID, b.RegisteredVault)
	return d
}

// BindingVaultDetails adds the Registered vault a binding is on, id and
// name, to d, as BindingDetails does: registeredVaultId and
// registeredVault, or nil for both on an unregistered vault. A change's
// from and to record it so too.
func BindingVaultDetails(d map[string]any, id *uuid.UUID, name *string) {
	d["registeredVaultId"], d["registeredVault"] = nil, nil
	if id != nil && name != nil {
		d["registeredVaultId"], d["registeredVault"] = id.String(), *name
	}
}

// TeamDetails are the details of entries that only the members of the Team
// each is related to, and Organization admins, see, by action: which
// Registered vault a Rotation binding is on, and what would tell that it's
// on one at all (ADR-0013). An app registration's Activity goes back over
// the Teams that claimed it before (Filter.TeamDetailsSeenBy).
//
// A rotation's error names the vault, and so is left out whatever the vault
// is. rotationQueued would show a move onto, or off, a Registered vault at
// the vault URI the binding had, where nothing else differs.
//
// Every entry that names a binding records its Registered vault, as its
// sentence names the binding vault first (#398), with BindingDetails: those
// outside its Team get its vault URI's host instead. A Lock's entry on an
// app registration records each override it cleared, with its binding's.
var TeamDetails = map[Action][]string{
	BindingCreated: vaultKeys,
	// Whether it wrote its Key Vault secret since it was created or moved,
	// as a move clears it: so would a move onto a Registered vault at the
	// vault URI it had, as rotationQueued does.
	BindingDeleted: {"registeredVaultId", "registeredVault", "keyVaultSecretWritten"},
	BindingUpdated: {
		"registeredVaultId", "registeredVault",
		"from.registeredVaultId", "from.registeredVault", "to.registeredVaultId", "to.registeredVault", "rotationQueued",
	},
	RotationFailed:                  {"registeredVaultId", "registeredVault", "error"},
	RotationRefused:                 vaultKeys,
	BindingRotated:                  vaultKeys,
	RotationForced:                  vaultKeys,
	WriteNowRequested:               vaultKeys,
	BindingExtraAddressAdded:        vaultKeys,
	BindingBroken:                   vaultKeys,
	BindingRecovered:                vaultKeys,
	BindingRepaired:                 vaultKeys,
	BindingPaused:                   vaultKeys,
	BindingResumed:                  vaultKeys,
	CleanupForced:                   vaultKeys,
	ClientSecretCleanedUp:           vaultKeys,
	CleanupFailed:                   vaultKeys,
	NoteEdited:                      vaultKeys,
	AppRegistrationOverridesCleared: {"cleared.registeredVaultId", "cleared.registeredVault"},
	// A transfer's entry is its two Teams': each binding's Registered
	// vault, and whether it's shared with the receiving Team, which would
	// tell that it's on one.
	AppRegistrationTransferred: {"bindings.registeredVaultId", "bindings.registeredVault", "bindings.vaultShared"},
}

// vaultKeys are the details that name the Registered vault a binding is on.
var vaultKeys = []string{"registeredVaultId", "registeredVault"}

// AdminDetails are the details of entries that only Organization admins see,
// by action: the connection that reaches a Rotation binding's vault, of either
// kind (ADR-0013): its name, kind and ID, and its Entra tenant. Not even the members of the Team an entry is related to do, so
// they're left out unless Filter.AdminDetails says the reader is one.
var AdminDetails = map[Action][]string{
	BindingCreated: {"vaultConnectionKind", "vaultConnectionId", "vaultConnectionEntraTenantId", "vaultConnection"},
	BindingDeleted: {"vaultConnectionKind", "vaultConnectionId", "vaultConnectionEntraTenantId", "vaultConnection"},
	BindingUpdated: {
		"from.vaultConnectionKind", "from.vaultConnectionId", "from.vaultConnectionEntraTenantId", "from.vaultConnection",
		"to.vaultConnectionKind", "to.vaultConnectionId", "to.vaultConnectionEntraTenantId", "to.vaultConnection",
	},
	AppRegistrationTransferred: {
		"bindings.vaultConnectionKind", "bindings.vaultConnectionId", "bindings.vaultConnectionEntraTenantId", "bindings.vaultConnection",
	},
}
