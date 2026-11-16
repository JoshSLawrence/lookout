package audit

// Actions on Entra tenants and their Entra connections. Their details never
// hold a client secret, only whether it changed.
const (
	EntraTenantRegistered Action = "entra_tenant.registered"
	EntraTenantUpdated    Action = "entra_tenant.updated"
	EntraTenantRemoved    Action = "entra_tenant.removed"
)

// TargetEntraTenant is an Entra tenant, identified by its tenant ID.
const TargetEntraTenant = "entra_tenant"
