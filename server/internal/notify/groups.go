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
	// GroupAttention is Needs attention: what someone has to act on. A
	// Team owner always gets it.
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
