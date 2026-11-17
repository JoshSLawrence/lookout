package notify

import (
	"encoding/json"
	"fmt"
)

// ReasonKind is why an email went to its recipient: the recipient path
// that reached them.
type ReasonKind string

// The reasons. A person reached by several paths gets one email, with the
// first path's reason (Dedupe), in the order Resolvers lists them.
const (
	// ReasonNone is no reason Lookout knows, such as a delivery recorded
	// before deliveries had reasons. The footer then says only who the
	// email went to.
	ReasonNone ReasonKind = ""
	// ReasonTeamMember is a Team member of the Team the event names
	// (Event.TeamMembersOf).
	ReasonTeamMember ReasonKind = "team_member"
	// ReasonTeamOwner is a Team owner of the Team the event names
	// (Event.TeamOwnersOf), such as for a Membership request.
	ReasonTeamOwner ReasonKind = "team_owner"
	// ReasonTeamRecipient is an extra address a Team owner added to a
	// Rotation binding's Recipients.
	ReasonTeamRecipient ReasonKind = "team_recipient"
	// ReasonSubscription is a matching Subscription: the recipient's own,
	// or, if the Reason names a Team, one of a Team they're a member of.
	ReasonSubscription ReasonKind = "subscription"
	// ReasonOrganizationAdmin is an Organization admin.
	ReasonOrganizationAdmin ReasonKind = "organization_admin"
	// ReasonOrganizationDigest is an Organization member who chose to
	// receive the Organization digest.
	ReasonOrganizationDigest ReasonKind = "organization_digest"
	// ReasonInvitee is the address an Invitation invites.
	ReasonInvitee ReasonKind = "invitee"
	// ReasonRequester is the Account that made a Membership request.
	ReasonRequester ReasonKind = "requester"
	// ReasonTest is the address an Organization admin sent a test email
	// to.
	ReasonTest ReasonKind = "test"
)

// Reasons are every reason but ReasonNone, as the database allows them.
var Reasons = []ReasonKind{
	ReasonTeamMember, ReasonTeamOwner, ReasonTeamRecipient, ReasonSubscription, ReasonOrganizationAdmin,
	ReasonOrganizationDigest, ReasonInvitee, ReasonRequester, ReasonTest,
}

// Reason is why an email went to its recipient, as its footer says.
//
// It says only what the recipient may know already. TeamName is the Team
// the path names, which the recipient is a member or Team owner of, or
// which listed their address. A Reason never names or describes an
// Account Subscription: its rules belong to its Account alone, and a Team
// Subscription's to the Team's owners, so the footer says only that one
// matched.
type Reason struct {
	Kind     ReasonKind
	TeamName string
}

// explicitReason is why the addresses an event of kind k names
// (Event.Addresses) receive it.
func explicitReason(k Kind) ReasonKind {
	switch k {
	case KindInvitation:
		return ReasonInvitee
	case KindMembershipRequestDecided:
		return ReasonRequester
	case KindMailConnectionTest:
		return ReasonTest
	case KindOrganizationDigest:
		return ReasonOrganizationDigest
	case KindRotated, KindRotationFailed, KindDeleted, KindBrokenBinding, KindDeletedInEntra,
		KindHeadsUp, KindDeletionWarning:
		// Rotation bindings' extra recipients.
		return ReasonTeamRecipient
	default:
		return ReasonNone
	}
}

// explicitTeamName is the Team an event's data names, for its explicit
// addresses' reason: the Team that claims a Rotation binding's app
// registration, whose Team owners added its Recipients, or the Team a
// Membership request asked to join.
func explicitTeamName(raw []byte) string {
	var d struct {
		TeamName string `json:"teamName"`
	}
	if json.Unmarshal(raw, &d) != nil {
		return ""
	}
	return d.TeamName
}

// reasonView is what the footers say about a Reason: Because finishes the
// sentence "Lookout sent this to … through …’s Mail connection", and
// Advice, if set, says how to stop it.
type reasonView struct {
	Because, Advice string
}

// view is what the footers say about r, in organization.
func (r Reason) view(organization string) reasonView {
	team := r.TeamName
	switch r.Kind {
	case ReasonTeamMember:
		if team == "" {
			return reasonView{Because: "because you’re a member of the Team"}
		}
		return reasonView{
			Because: fmt.Sprintf("because you’re a member of the %s Team", team),
			Advice:  fmt.Sprintf("Ask a Team owner to change the %s Team’s Recipients.", team),
		}
	case ReasonTeamOwner:
		if team == "" {
			return reasonView{Because: "because you’re a Team owner of the Team"}
		}
		return reasonView{Because: fmt.Sprintf("because you’re a Team owner of the %s Team", team)}
	case ReasonTeamRecipient:
		if team == "" {
			return reasonView{Because: "because a Team owner added this address to a Rotation binding’s Recipients"}
		}
		return reasonView{
			Because: fmt.Sprintf("because a Team owner of the %s Team added this address to its Recipients", team),
			Advice:  fmt.Sprintf("Ask a Team owner to change the %s Team’s Recipients.", team),
		}
	case ReasonSubscription:
		if team == "" {
			return reasonView{Because: "because one of your Subscriptions matched it"}
		}
		return reasonView{
			Because: fmt.Sprintf("because a Subscription of the %s Team, which you’re a member of, matched it", team),
			Advice:  fmt.Sprintf("Ask a Team owner to change the %s Team’s Subscriptions.", team),
		}
	case ReasonOrganizationAdmin:
		return reasonView{Because: fmt.Sprintf("because you’re an Organization admin of %s", organization)}
	case ReasonOrganizationDigest:
		return reasonView{Because: "because you chose to receive the Organization digest"}
	case ReasonInvitee:
		return reasonView{Because: fmt.Sprintf("because this address was invited to join %s", organization)}
	case ReasonRequester:
		if team == "" {
			return reasonView{Because: "because you asked to join the Team"}
		}
		return reasonView{Because: fmt.Sprintf("because you asked to join the %s Team", team)}
	case ReasonTest:
		return reasonView{Because: "because an Organization admin sent a test email to this address"}
	default:
		return reasonView{}
	}
}
