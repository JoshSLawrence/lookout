package notify

// Group is a group of a Team's email that a Team member can opt out of,
// for each Team they're on (an Opt-out, GLOSSARY.md).
type Group string

// The groups.
const (
	// GroupNone is a kind no Team member can opt out of: it isn't Team
	// email, or it waits for a decision, as Membership requests and claim
	// request decisions to Team owners do.
	GroupNone Group = ""
	// GroupDigest is the Team digest, scheduled or sent now to everyone
	// who receives it. Sent now to yourself, it goes by address, so no
	// Opt-out stops it.
	GroupDigest Group = "digest"
	// GroupRoutine is Routine updates: what Lookout did, or is about to
	// do, itself, which nobody needs to act on.
	GroupRoutine Group = "routine"
	// GroupAttention is Needs attention: what someone has to act on.
	GroupAttention Group = "attention"
)

// Groups are every Group but GroupNone, in the order people see them.
var Groups = []Group{GroupDigest, GroupRoutine, GroupAttention}

// groups maps each kind a Team's members receive (Event.TeamMembersOf) to
// its Group. A kind that isn't here is GroupNone.
var groups = map[Kind]Group{
	KindTeamDigest: GroupDigest,

	KindHeadsUp:         GroupRoutine,
	KindRotated:         GroupRoutine,
	KindDeletionWarning: GroupRoutine,
	KindDeleted:         GroupRoutine,

	KindRotationFailed: GroupAttention,
	KindBrokenBinding:  GroupAttention,
	KindDeletedInEntra: GroupAttention,
	KindOrphanReported: GroupAttention,
	KindExpiryWarning:  GroupAttention,
	KindExpired:        GroupAttention,
}

// GroupOf is the Group of a kind, which a Team member's Opt-out of it
// stops on the Team's paths (Deliverer), or GroupNone if no Opt-out does.
func GroupOf(k Kind) Group {
	return groups[k]
}

// GroupClaimRequests is Claim requests, a group of Organization admin
// email only: a Team asks to claim an app registration, and waits for an
// Organization admin.
const GroupClaimRequests Group = "claim_requests"

// AdminGroups are the groups of Organization admin email (GLOSSARY.md),
// the email Lookout sends to every Organization admin because they're one
// (Event.OrganizationAdmins), in the order people see them. Routine updates
// and Needs attention mean what they mean for a Team.
var AdminGroups = []Group{GroupRoutine, GroupAttention, GroupClaimRequests}

// adminGroups maps each kind recorded for Organization admins to its group
// of Organization admin email (docs/design/proposals/admin-email.md §3). A
// check that works again is in the group of the check that failed, so no
// one gets the one without the other. Every kind recorded with
// Event.OrganizationAdmins must be here: Record refuses one that isn't, so
// no Organization admin email is one that nobody can choose to get.
var adminGroups = map[Kind]Group{
	KindConnectionRotated: GroupRoutine,

	KindCheckFailing:             GroupAttention,
	KindCheckRecovered:           GroupAttention,
	KindConnectionRotationFailed: GroupAttention,
	KindConnectionExpiryWarning:  GroupAttention,
	KindConnectionExpiryUnknown:  GroupAttention,
	KindRotationFailed:           GroupAttention,
	KindOrphanReported:           GroupAttention,

	KindClaimRequestSubmitted: GroupClaimRequests,
}

// AdminGroupOf is the group of Organization admin email a kind is in, or
// GroupNone if Lookout never sends it to Organization admins because
// they're one. Organization admin email's extra addresses get the kinds of
// the groups switched on for them (OrganizationAdminExtraAddresses).
func AdminGroupOf(k Kind) Group {
	return adminGroups[k]
}
