package audit

// Actions on Entra tenants and their Entra connections. Their details never
// hold a client secret, only whether it changed.
const (
	EntraTenantRegistered Action = "entra_tenant.registered"
	EntraTenantUpdated    Action = "entra_tenant.updated"
	EntraTenantRemoved    Action = "entra_tenant.removed"
	// EntraTenantSwitchedToListSync is the system finding that an Entra
	// tenant has no delta queries, as Microsoft Graph refused one as
	// unsupported, so it has list syncs from now on. Saving its connection
	// makes Lookout try a delta query again, and find it so again.
	EntraTenantSwitchedToListSync Action = "entra_tenant.switched_to_list_sync"
)

// TargetEntraTenant is an Entra tenant, identified by its tenant ID.
const TargetEntraTenant = "entra_tenant"
