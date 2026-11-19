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
	// Rotation binding, and the first notice that tells it so.
	ReasonTeamRecipient ReasonKind = "team_recipient"
	// ReasonTeamAddress is one of the extra addresses a Team owner, or an
	// Organization admin, added to the Team's email (TeamExtraAddresses),
	// and the first notice that tells it so.
	ReasonTeamAddress ReasonKind = "team_address"
	// ReasonSubscription is one of the recipient's own Subscriptions. It
	// never names a Team.
	ReasonSubscription ReasonKind = "subscription"
	// ReasonOrganizationAdmin is an Organization admin.
	ReasonOrganizationAdmin ReasonKind = "organization_admin"
	// ReasonOrganizationDigest is an Organization member who chose to
	// receive the Organization digest.
	ReasonOrganizationDigest ReasonKind = "organization_digest"
	// ReasonOrganizationDigestAddress is one of the extra addresses an
	// Organization admin added to the Organization digest, and the first
	// notice that tells it so.
	ReasonOrganizationDigestAddress ReasonKind = "organization_digest_address"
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
	ReasonTeamMember, ReasonTeamOwner, ReasonTeamRecipient, ReasonTeamAddress, ReasonSubscription, ReasonOrganizationAdmin,
	ReasonOrganizationDigest, ReasonOrganizationDigestAddress, ReasonInvitee, ReasonRequester, ReasonTest,
}

// Reason is why an email went to its recipient, as its footer says.
//
// It says only what the recipient may know already. TeamName is the Team
// the path names, which the recipient is a member or Team owner of, or
// which listed their address. A Reason never names or describes a
// Subscription: its rules belong to its Account alone, so the footer says
// only that one matched.
type Reason struct {
	Kind     ReasonKind
	TeamName string
}

// explicitReason is why the addresses an event of kind k, with data raw,
// names (Event.Addresses) receive it. An Organization digest, and a first
// notice, go to the Organization digest's extra addresses when its data
// says so (DigestData.ToExtraAddresses, ExtraAddressAddedData.List).
func explicitReason(k Kind, raw []byte) ReasonKind {
	switch k {
	case KindInvitation:
		return ReasonInvitee
	case KindMembershipRequestDecided:
		return ReasonRequester
	case KindMailConnectionTest:
		return ReasonTest
	case KindOrganizationDigest:
		if explicitData(raw).ToExtraAddresses {
			return ReasonOrganizationDigestAddress
		}
		return ReasonOrganizationDigest
	case KindExtraAddressAdded:
		switch explicitData(raw).List {
		case ExtraAddressListOrganizationDigest:
			return ReasonOrganizationDigestAddress
		case ExtraAddressListRotationBinding:
			return ReasonTeamRecipient
		}
		return ReasonTeamAddress
	case KindRotated, KindRotationFailed, KindDeleted, KindBrokenBinding, KindDeletedInEntra,
		KindHeadsUp, KindDeletionWarning, KindOrphanReported:
		// Rotation bindings' extra addresses.
		return ReasonTeamRecipient
	default:
		return ReasonNone
	}
}

// explicitTeamName is the Team an event's data names, for its explicit
// addresses' reason: the Team that claims a Rotation binding's app
// registration, whose Team owners added its Recipients, the Team a
// Membership request asked to join, or the Team whose extra addresses a
// first notice's address joined.
func explicitTeamName(raw []byte) string {
	return explicitData(raw).TeamName
}

// explicitFields are what an event's data says about its explicit
// addresses' reason.
type explicitFields struct {
	TeamName string `json:"teamName"`
	// ToExtraAddresses marks an Organization digest to its extra
	// addresses.
	ToExtraAddresses bool `json:"toExtraAddresses"`
	// List is which extra addresses a first notice's address joined.
	List string `json:"list"`
}

// explicitData reads an event's explicitFields. Data it can't read says
// nothing.
func explicitData(raw []byte) explicitFields {
	var d explicitFields
	if json.Unmarshal(raw, &d) != nil {
		return explicitFields{}
	}
	return d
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
	case ReasonTeamAddress:
		// It can't sign in, so it's told who can remove it, by role: anyone
		// on a distribution list may read it.
		if team == "" {
			return reasonView{
				Because: "because this address is one of a Team’s extra addresses",
				Advice:  fmt.Sprintf("To stop these emails, ask an Organization admin of %s to remove it.", organization),
			}
		}
		return reasonView{
			Because: fmt.Sprintf("because this address is one of the %s Team’s extra addresses", team),
			Advice:  fmt.Sprintf("To stop these emails, ask a Team owner of the %s Team or an Organization admin of %s to remove it.", team, organization),
		}
	case ReasonSubscription:
		return reasonView{Because: "because one of your Subscriptions matched it"}
	case ReasonOrganizationAdmin:
		return reasonView{Because: fmt.Sprintf("because you’re an Organization admin of %s", organization)}
	case ReasonOrganizationDigest:
		return reasonView{Because: "because you chose to receive the Organization digest"}
	case ReasonOrganizationDigestAddress:
		// As for a Team's extra address: it can't sign in, so it's told
		// who can remove it, by role.
		return reasonView{
			Because: fmt.Sprintf("because this address is one of the extra addresses of %s’s Organization digest", organization),
			Advice:  fmt.Sprintf("To stop these emails, ask an Organization admin of %s to remove it.", organization),
		}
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
