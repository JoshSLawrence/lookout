package audit

// Actions on Registered vaults. Registering one and changing its connection
// name the connection, so they're never related to a Team. Sharing is, so a
// Team's Activity shows it, and its details must never name the connection,
// its Entra tenant or its client ID: a Team may not know them (ADR-0013).
const (
	// KeyVaultRegistered names the connection that reaches the vault: its
	// name, kind and client ID, and its ID, an Entra connection's as the
	// entry's Entra tenant, and a Key Vault connection's as
	// details.keyVaultConnectionId. Entries from before #294 don't have a
	// Key Vault connection's ID.
	KeyVaultRegistered Action = "key_vault.registered"
	// KeyVaultUpdated is a new name.
	KeyVaultUpdated Action = "key_vault.updated"
	// KeyVaultConnectionChanged names the old and new connections, each as
	// a from and to pair in details.changes: connection, connectionKind and
	// clientId, and their IDs by kind, keyVaultConnectionId and
	// entraTenantId, null on the side that isn't that kind. Entries from
	// before #294 don't have the IDs.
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
