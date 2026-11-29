package audit

// Actions on the self-rotation of connection client secrets. An Entra
// connection's entries target its Entra tenant (TargetEntraTenant); a Mail
// connection's target the Mail connection (TargetMailConnection); a Key Vault
// connection's target it (TargetKeyVaultConnection), and never relate to its
// app registration, as they name it. details.connection is "entra", "mail" or
// "key_vault". None records a client secret's value, only key IDs.
const (
	// SelfRotationChanged is an Organization admin turning a connection's
	// self-rotation on or off. details.enabled is the new setting.
	SelfRotationChanged Action = "connection.self_rotation_changed"
	// ConnectionRotated is the system rotating a connection's client
	// secret.
	ConnectionRotated Action = "connection.rotated"
	// ConnectionRotationFailed is a self-rotation failing. details.failing
	// says whether it has now failed repeatedly. If Microsoft Graph refused
	// it, details has what Graph said (GraphDetails).
	ConnectionRotationFailed Action = "connection.rotation_failed"
	// ConnectionCleanedUp is the system removing a connection client
	// secret that a self-rotation superseded, once it expired.
	ConnectionCleanedUp Action = "connection.cleaned_up"
)
