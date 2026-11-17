package audit

// Actions on Membership requests. Each targets the request and relates to
// its Team. Approving one also writes TeamMemberAdded, with details.via
// "membership_request", so the Team's membership history is complete in
// one action.
const (
	// MembershipRequestSubmitted is an Organization member asking to join a
	// Team.
	MembershipRequestSubmitted Action = "membership_request.submitted"
	// MembershipRequestApproved is a Team owner or Organization admin
	// approving one, or Lookout approving it automatically because someone
	// added the requester to the Team directly.
	MembershipRequestApproved Action = "membership_request.approved"
	// MembershipRequestDenied is a Team owner or Organization admin denying
	// one.
	MembershipRequestDenied Action = "membership_request.denied"
	// MembershipRequestCancelled is the requester withdrawing one, or
	// Lookout cancelling it because the Team was deleted or the requester
	// left the Organization.
	MembershipRequestCancelled Action = "membership_request.cancelled"
)

// TargetMembershipRequest is a Membership request, identified by its ID.
const TargetMembershipRequest = "membership_request"
