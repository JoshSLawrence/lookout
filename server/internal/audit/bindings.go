package audit

// Actions on Rotation bindings and app registration defaults. A binding's
// entries target the binding; an app registration default's target its
// app registration. None records a client secret's value: Lookout never
// has one to record but in memory, during a rotation.
const (
	// BindingCreated is a Team owner or Organization admin creating a
	// Rotation binding. details.adopted says whether it adopted the
	// selected client secret as current, rather than rotating it.
	BindingCreated Action = "rotation_binding.created"
	// BindingUpdated is someone changing a Rotation binding's settings.
	BindingUpdated Action = "rotation_binding.updated"
	// RotationForced is someone asking for a rotation now.
	RotationForced Action = "rotation_binding.rotation_forced"
	// BindingRotated is the system rotating a binding's client secret.
	BindingRotated Action = "rotation_binding.rotated"
	// RotationFailed is a rotation failing. details.failing says whether
	// the binding is now failing.
	RotationFailed Action = "rotation_binding.rotation_failed"
	// AppRegistrationDefaultChanged is someone changing an app
	// registration default.
	AppRegistrationDefaultChanged Action = "app_registration.rotation_default_changed"
)

// TargetRotationBinding is a Rotation binding, identified by Lookout's ID
// for it.
const TargetRotationBinding = "rotation_binding"
