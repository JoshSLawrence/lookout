package audit

// Actions on Registered vaults. Registering one and changing its connection
// name the connection, so they're never related to a Team. Sharing is, so a
// Team's Activity shows it, and its details must never name the connection,
// its Entra tenant or its client ID: a Team may not know them (ADR-0013).
const (
	KeyVaultRegistered Action = "key_vault.registered"
	// KeyVaultUpdated is a new name.
	KeyVaultUpdated           Action = "key_vault.updated"
	KeyVaultConnectionChanged Action = "key_vault.connection_changed"
	// KeyVaultShared and KeyVaultUnshared are one Team each, or All Teams
	// turned on or off, with allTeams in their details and no Team.
	KeyVaultShared   Action = "key_vault.shared"
	KeyVaultUnshared Action = "key_vault.unshared"
	KeyVaultRemoved  Action = "key_vault.removed"
	// KeyVaultSettingsUpdated is the Organization's setting for unregistered
	// vaults, which names the connection it's for, so it's never related to
	// a Team.
	KeyVaultSettingsUpdated Action = "key_vault_settings.updated"
)

// TargetKeyVault is a Registered vault, identified by Lookout's ID for it.
const TargetKeyVault = "key_vault"
