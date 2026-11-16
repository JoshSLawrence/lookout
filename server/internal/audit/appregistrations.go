package audit

// Actions on app registrations and their Notes. A Note's entry records the
// lengths and SHA-256 hashes of its old and new text, never the text.
const (
	// AppRegistrationDropped is the system dropping an app registration
	// that was deleted in Entra more than 30 days ago.
	AppRegistrationDropped Action = "app_registration.dropped"
	// NoteEdited is someone editing the Note on an app registration or a
	// client secret.
	NoteEdited Action = "note.edited"
)

// Target types for app registrations and client secrets, each identified
// by Lookout's ID for it.
const (
	TargetAppRegistration = "app_registration"
	TargetClientSecret    = "client_secret"
)
