package audit

// Actions on Key Vault connections. They name the connection and its Entra
// tenant, so they're never related to a Team (ADR-0013), and they never hold
// its client secret.
const (
	KeyVaultConnectionCreated Action = "key_vault_connection.created"
	// KeyVaultConnectionUpdated is a new display name, and
	// KeyVaultConnectionRenewed a new client secret.
	KeyVaultConnectionUpdated Action = "key_vault_connection.updated"
	KeyVaultConnectionRenewed Action = "key_vault_connection.client_secret_replaced"
	KeyVaultConnectionRemoved Action = "key_vault_connection.removed"
)

// TargetKeyVaultConnection is a Key Vault connection, identified by Lookout's
// ID for it.
const TargetKeyVaultConnection = "key_vault_connection"
