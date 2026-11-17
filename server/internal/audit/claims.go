package audit

// Actions on claims and claim requests (ADR-0004). A claim's entries
// target its app registration; a claim request's target the request.
const (
	// AppRegistrationClaimed is a Team claiming an app registration:
	// directly as one of its Entra owners, by an Organization admin, or by
	// an approved claim request. details.method says which.
	AppRegistrationClaimed Action = "app_registration.claimed"
	// AppRegistrationReleased is a Team's claim on an app registration
	// ending, and its Rotation bindings being deleted.
	AppRegistrationReleased Action = "app_registration.released"
	// ClaimRequestSubmitted is a Team asking to claim an app registration.
	ClaimRequestSubmitted Action = "claim_request.submitted"
	// ClaimRequestApproved is an Organization admin approving one.
	ClaimRequestApproved Action = "claim_request.approved"
	// ClaimRequestDenied is an Organization admin denying one, or Lookout
	// denying it automatically because the app registration was claimed.
	ClaimRequestDenied Action = "claim_request.denied"
	// ClaimRequestCancelled is the requester withdrawing one, or Lookout
	// cancelling it because its Team claimed the app registration directly
	// or was deleted.
	ClaimRequestCancelled Action = "claim_request.cancelled"
)

// ClaimRequestActions are the actions on claim requests. A member who
// isn't an Organization admin sees only some claim requests (package
// claims), and so only some of their entries (Filter.ClaimRequestsSeenBy).
var ClaimRequestActions = []Action{ClaimRequestSubmitted, ClaimRequestApproved, ClaimRequestDenied, ClaimRequestCancelled}

// TargetClaimRequest is a claim request, identified by its ID.
const TargetClaimRequest = "claim_request"
