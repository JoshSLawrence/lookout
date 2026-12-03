package notify

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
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
	// ReasonOrganizationAdminAddress is one of the extra addresses an
	// Organization admin added to Organization admin email
	// (OrganizationAdminExtraAddresses), and the first notice that tells it
	// so.
	ReasonOrganizationAdminAddress ReasonKind = "organization_admin_address"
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
	ReasonOrganizationDigest, ReasonOrganizationDigestAddress, ReasonOrganizationAdminAddress, ReasonInvitee, ReasonRequester,
	ReasonTest,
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
		case ExtraAddressListOrganizationAdmins:
			return ReasonOrganizationAdminAddress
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
	// Stop, if its URL is set, is a Team member's link to stop this group of
	// the Team's email (StopPath), or an Organization admin's to stop this
	// group of Organization admin email (AdminStopPath), first among the
	// footer's links. Its URL is a path under LOOKOUT_PUBLIC_BASE_URL.
	Stop buttonView
	// ExtraAddress is whether the recipient is an extra address: a Team's,
	// a Rotation binding's, the Organization digest's or Organization admin
	// email's. It can't sign in,
	// so its footer links only to Open Lookout: no "Manage your
	// notifications", and no link of the kind's own, such as a digest's
	// settings.
	ExtraAddress bool
}

// footerContext is what a footer says besides the reason itself.
type footerContext struct {
	// Organization is the email's Organization's name, and OrgSlug its
	// slug, for a Team member's or an Organization admin's stop link.
	Organization, OrgSlug string
	// Contact is the Organization's Notification contact, if an
	// Organization admin set one: an extra address's footer says to write
	// to it.
	Contact string
	// Group is the Group of the email's kind (GroupOf), and AdminGroup its
	// group of Organization admin email (AdminGroupOf).
	Group, AdminGroup Group
	// TeamID is the Team whose members the email went to
	// (Event.TeamMembersOf), for a Team member's stop link.
	TeamID string
	// TeamOwner is whether a Team member is also one of that Team's Team
	// owners, which their Needs attention emails say.
	TeamOwner bool
}

// stopLabels name each group in a Team member's stop link: "Stop Routine
// updates from the Payments Team".
var stopLabels = map[Group]string{
	GroupDigest:    "the Team digest",
	GroupRoutine:   "Routine updates",
	GroupAttention: "Needs attention emails",
}

// adminStopLabels name each group of Organization admin email in an
// Organization admin's stop link: "Stop Needs attention emails as an
// Organization admin". It doesn't name the Organization, which the footer's
// sentence does.
var adminStopLabels = map[Group]string{
	GroupRoutine:       "Routine updates",
	GroupAttention:     "Needs attention emails",
	GroupClaimRequests: "Claim requests",
}

// AdminStopPath is where an Organization admin's footer link to stop one
// group of Organization admin email goes, under LOOKOUT_PUBLIC_BASE_URL: the
// Notifications page of the Organization whose slug is orgSlug, which needs
// a sign-in and asks them to confirm before it turns anything off, as
// StopPath's does.
func AdminStopPath(orgSlug string, g Group) string {
	return "/o/" + url.PathEscape(orgSlug) + "/notifications?as=organization-admin&stop=" + url.QueryEscape(string(g))
}

// StopPath is where a Team member's footer link to stop one group of a
// Team's email goes, under LOOKOUT_PUBLIC_BASE_URL: the Notifications page
// of the Organization whose slug is orgSlug, which needs a sign-in and
// asks them to confirm before it turns anything off.
func StopPath(orgSlug, teamID string, g Group) string {
	return "/o/" + url.PathEscape(orgSlug) + "/notifications?team=" + url.QueryEscape(teamID) + "&stop=" + url.QueryEscape(string(g))
}

// view is what the footers say about r, in the Organization c names.
//
// A Team member reached through the Team gets a link to stop that group of
// its email; a Needs attention email to one of its Team owners says they're
// one. An Organization admin reached as one gets a link to stop that group
// of Organization admin email. An extra address can't sign in, so it's
// told which role can remove it, never by name, since anyone on a
// distribution list may read it, and to write to the Notification contact,
// if there is one.
func (r Reason) view(c footerContext) reasonView {
	team := r.TeamName
	org := c.Organization
	switch r.Kind {
	case ReasonTeamMember:
		role := "a member"
		if c.TeamOwner && c.Group == GroupAttention {
			role = "a Team owner"
		}
		v := reasonView{Because: fmt.Sprintf("because you’re %s of the Team", role)}
		from := "the Team"
		if team != "" {
			v.Because = fmt.Sprintf("because you’re %s of the %s Team", role, team)
			from = fmt.Sprintf("the %s Team", team)
		}
		if label, ok := stopLabels[c.Group]; ok && c.TeamID != "" && c.OrgSlug != "" {
			v.Stop = buttonView{Label: fmt.Sprintf("Stop %s from %s", label, from), URL: StopPath(c.OrgSlug, c.TeamID, c.Group)}
		}
		return v
	case ReasonTeamOwner:
		if team == "" {
			return reasonView{Because: "because you’re a Team owner of the Team"}
		}
		return reasonView{Because: fmt.Sprintf("because you’re a Team owner of the %s Team", team)}
	case ReasonTeamRecipient:
		v := reasonView{Because: "because a Team owner added this address to a Rotation binding", Advice: c.stopAdvice(team), ExtraAddress: true}
		if team != "" {
			v.Because = fmt.Sprintf("because a Team owner of the %s Team added this address to this app registration’s Rotation binding", team)
		}
		return v
	case ReasonTeamAddress:
		v := reasonView{Because: "because a Team owner added this address to a Team’s notifications", Advice: c.stopAdvice(team), ExtraAddress: true}
		if team != "" {
			v.Because = fmt.Sprintf("because a Team owner of the %s Team added this address to the Team’s notifications", team)
		}
		return v
	case ReasonSubscription:
		return reasonView{Because: "because one of your Subscriptions matched it"}
	case ReasonOrganizationAdmin:
		v := reasonView{Because: fmt.Sprintf("because you’re an Organization admin of %s", org)}
		if label, ok := adminStopLabels[c.AdminGroup]; ok && c.OrgSlug != "" {
			v.Stop = buttonView{Label: fmt.Sprintf("Stop %s as an Organization admin", label), URL: AdminStopPath(c.OrgSlug, c.AdminGroup)}
		}
		return v
	case ReasonOrganizationDigest:
		return reasonView{Because: "because you chose to receive the Organization digest"}
	case ReasonOrganizationDigestAddress:
		return reasonView{
			Because:      fmt.Sprintf("because an Organization admin of %s added this address to the Organization digest", org),
			Advice:       c.stopAdvice(""),
			ExtraAddress: true,
		}
	case ReasonOrganizationAdminAddress:
		return reasonView{
			Because:      fmt.Sprintf("because an Organization admin of %s added this address to %s’s Organization admin email", org, org),
			Advice:       c.stopAdvice(""),
			ExtraAddress: true,
		}
	case ReasonInvitee:
		return reasonView{Because: fmt.Sprintf("because this address was invited to join %s", org)}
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

// stopAdvice tells an extra address whom to ask to remove it: a Team owner
// of team, for a Team's or a Rotation binding's, or an Organization admin;
// and, if the Organization has a Notification contact, to write to it.
func (c footerContext) stopAdvice(team string) string {
	switch {
	case team != "" && c.Contact != "":
		return fmt.Sprintf("To stop these emails, ask a Team owner of the %s Team to remove it, or write to %s.", team, c.Contact)
	case team != "":
		return fmt.Sprintf("To stop these emails, ask a Team owner of the %s Team or an Organization admin of %s to remove it.", team, c.Organization)
	case c.Contact != "":
		return fmt.Sprintf("To stop these emails, ask an Organization admin of %s to remove it, or write to %s.", c.Organization, c.Contact)
	default:
		return fmt.Sprintf("To stop these emails, ask an Organization admin of %s to remove it.", c.Organization)
	}
}

// maxListUnsubscribe is the longest List-Unsubscribe URI listUnsubscribe
// makes, well inside a header line's 998 characters (RFC 5322). One that
// would be longer, such as with a long Team name percent-encoded, has no
// subject, and one too long even without a subject isn't sent.
const maxListUnsubscribe = 900

// listUnsubscribe is the List-Unsubscribe URI of an email to an extra
// address, to: a mailto: of the Organization's Notification contact, with a
// subject asking to remove the address from where r says it was added
// (docs/design/email.md §3.13). A mail client's Unsubscribe then drafts
// that request to a person, who acts on it. There's no one-click
// unsubscribe (RFC 8058): any reader of a distribution list could use it.
// It's empty for anyone but an extra address, and when there's no
// contact. appRegistration names a Rotation binding's app registration, if
// the email's data does.
func (r Reason) listUnsubscribe(c footerContext, to, appRegistration string) string {
	if c.Contact == "" {
		return ""
	}
	team := r.TeamName
	var from string
	switch r.Kind {
	case ReasonTeamAddress:
		from = "a Team's notifications"
		if team != "" {
			from = fmt.Sprintf("the %s Team's notifications", team)
		}
	case ReasonTeamRecipient:
		switch {
		case appRegistration != "":
			from = "a Rotation binding of " + appRegistration
		case team != "":
			from = fmt.Sprintf("a Rotation binding of the %s Team", team)
		default:
			from = "a Rotation binding"
		}
	case ReasonOrganizationDigestAddress:
		from = fmt.Sprintf("%s's Organization digest", c.Organization)
	case ReasonOrganizationAdminAddress:
		from = fmt.Sprintf("%s's Organization admin email", c.Organization)
	default:
		return ""
	}
	uri := "mailto:" + mailtoEscape(c.Contact, "@")
	withSubject := uri + "?subject=" + mailtoEscape(fmt.Sprintf("Remove %s from %s", strings.TrimSpace(to), from), "")
	switch {
	case len(withSubject) <= maxListUnsubscribe:
		return withSubject
	case len(uri) <= maxListUnsubscribe:
		return uri
	}
	// Too long even bare, which Compose would refuse, failing the email:
	// the footer already names the contact.
	return ""
}

// mailtoEscape percent-encodes s for a mailto: URI (RFC 6068): every byte
// but an unreserved character (RFC 3986) or one in keep. So control
// characters, CR and LF among them, spaces, and the delimiters of a
// mailto: URI or of the header ('?', '&', '<', '>', ',') come out as %XX,
// and nothing in a name or an address can end the URI or the header line.
func mailtoEscape(s, keep string) string {
	const hex = "0123456789ABCDEF"
	var b strings.Builder
	for i := range len(s) {
		c := s[i]
		switch {
		case 'a' <= c && c <= 'z', 'A' <= c && c <= 'Z', '0' <= c && c <= '9',
			c == '-', c == '.', c == '_', c == '~', strings.IndexByte(keep, c) >= 0:
			b.WriteByte(c)
		default:
			b.WriteByte('%')
			b.WriteByte(hex[c>>4])
			b.WriteByte(hex[c&15])
		}
	}
	return b.String()
}
