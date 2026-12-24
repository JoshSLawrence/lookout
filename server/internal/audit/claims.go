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
	// AppRegistrationTransferred is a claim moving from one Team to
	// another, with the app registration's Rotation bindings, exemptions
	// and Notes (#408). Its Team is the receiving Team and its other Team
	// the giving one (Related.OtherTeam), so it's in both Teams' Activity;
	// details.teamId and details.team are from and to pairs.
	// details.bindings lists each binding that moved. In an entry from when
	// bindings followed their Team's defaults (ADR-0015), each may say what
	// changed under the receiving Team's (changes), and
	// details.ownValuesCleared how many of their own values its Locks cleared.
	AppRegistrationTransferred Action = "app_registration.transferred"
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
	// TransferRequestSubmitted is a Team owner of the Team that claims an
	// app registration, who can't manage the receiving Team, asking it to
	// take the app registration (#408). Like every Transfer request's
	// entry, its Team is the receiving Team and its other Team the giving
	// one (Related.OtherTeam), so it's in both Teams' Activity;
	// details.teamId and details.team are from and to pairs.
	TransferRequestSubmitted Action = "transfer_request.submitted"
	// TransferRequestAccepted is a Team owner of the receiving Team, or an
	// Organization admin, accepting one. The transfer it makes has its own
	// entry (AppRegistrationTransferred), as an approved claim request's
	// claim does.
	TransferRequestAccepted Action = "transfer_request.accepted"
	// TransferRequestDeclined is a Team owner of the receiving Team, or an
	// Organization admin, declining one, with an optional reason.
	TransferRequestDeclined Action = "transfer_request.declined"
	// TransferRequestCancelled is its sender, a Team owner of the giving
	// Team or an Organization admin withdrawing one, or Lookout cancelling
	// it, automatic, with why: the app registration was released or
	// dropped, or either Team was deleted.
	TransferRequestCancelled Action = "transfer_request.cancelled"
	// ExemptionSet is a Team exempting a client secret, or a whole app
	// registration, from management (#339), with a reason.
	// details.scope is app_registration or client_secret. It targets the
	// app registration, or the client secret by Lookout's ID.
	ExemptionSet Action = "exemption.set"
	// ExemptionChanged is an exemption's reason or expiry warnings
	// changing: details.from and details.to say what they were and are.
	ExemptionChanged Action = "exemption.changed"
	// ExemptionRemoved is an exemption being removed. A release ends the
	// app registration's exemptions too, and its entry lists them
	// (details.exemptionsEnded), as a Rotation binding's creation or repair
	// does the one it ends (details.exemptionEnded).
	ExemptionRemoved Action = "exemption.removed"
)

// ClaimRequestActions are the actions on claim requests. A member who
// isn't an Organization admin sees only some claim requests (package
// claims), and so only some of their entries (Filter.ClaimRequestsSeenBy).
var ClaimRequestActions = []Action{ClaimRequestSubmitted, ClaimRequestApproved, ClaimRequestDenied, ClaimRequestCancelled}

// TargetClaimRequest is a claim request, identified by its ID.
const TargetClaimRequest = "claim_request"

// TransferRequestActions are the actions on Transfer requests. A member
// who isn't an Organization admin sees only the Transfer requests of their
// own Teams, from or to them, and their own, and so only those entries
// (Filter.ClaimRequestsSeenBy).
var TransferRequestActions = []Action{TransferRequestSubmitted, TransferRequestAccepted, TransferRequestDeclined, TransferRequestCancelled}

// TargetTransferRequest is a Transfer request, identified by its ID.
const TargetTransferRequest = "transfer_request"
