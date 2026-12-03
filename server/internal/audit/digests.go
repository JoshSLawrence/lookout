package audit

// Actions on digests and the Organization's time zone.
const (
	// OrganizationTimeZoneChanged is an Organization admin changing the
	// Organization's time zone, which Team digests are scheduled in.
	// details.from and details.to are the old and new IANA names.
	OrganizationTimeZoneChanged Action = "organization.time_zone_changed"
	// TeamDigestChanged is a Team owner, or an Organization admin, changing
	// the Team's Team digest settings. details.from and details.to are the
	// old and new settings, as digest.Settings records them.
	TeamDigestChanged Action = "team.digest_changed"
	// OrganizationDigestChanged is an Organization member changing their
	// own Organization digest settings, opting in or out included. It
	// targets their Account. details.from and details.to are the old and new
	// settings; from is null when they had never opted in.
	OrganizationDigestChanged Action = "organization_digest.changed"
	// TeamDigestSent is a Team owner, or an Organization admin, sending
	// the Team's Team digest on demand, or a Team member sending it to
	// themselves. details.to is "recipients", everyone who receives it, or
	// "self", the sender alone;
	// details.recipients is how many Team members that is (1 for self),
	// and details.extraAddresses how many of the Team's extra addresses,
	// which only its Team owners and Organization admins see
	// (TeamManagerDetails).
	TeamDigestSent Action = "team.digest_sent"
	// OrganizationDigestSent is an Organization member sending the
	// Organization digest on demand to themselves (details.to "self"), or
	// an Organization admin sending it to everyone who receives it
	// ("recipients"). It targets the Organization; details.recipients is
	// how many members it went to (1 for self), and, sent to everyone,
	// details.extraAddresses how many of its extra addresses.
	OrganizationDigestSent Action = "organization_digest.sent"
)

// Actions on the Organization digest's extra addresses (package
// extraaddress) and the schedule they share (package digest), by
// Organization admins only. Each targets the Organization and names no
// Team, so only Organization admins, who read the audit log, see them.
// details.extraAddressId is the extra address's ID and details.address the
// address, as it was added.
const (
	// OrganizationDigestExtraAddressAdded is an extra address added to the
	// Organization digest. details.version is which it gets, "member" or
	// "admin", and details.noticeSent whether Lookout sent it the first
	// notice: it doesn't when it sent the address one in the last day.
	OrganizationDigestExtraAddressAdded Action = "organization.digest_extra_address_added"
	// OrganizationDigestExtraAddressChanged is a change of the version an
	// extra address gets: details.from and details.to.
	OrganizationDigestExtraAddressChanged Action = "organization.digest_extra_address_changed"
	// OrganizationDigestExtraAddressRemoved is an extra address removed
	// from the Organization digest. details.version is what it got until
	// then.
	OrganizationDigestExtraAddressRemoved Action = "organization.digest_extra_address_removed"
	// OrganizationDigestExtraScheduleChanged is a change to the schedule
	// the extra addresses share: details.from and details.to, each
	// {cadence, minute, weekday, monthDay}; entries recorded before
	// digests could be monthly have no monthDay.
	OrganizationDigestExtraScheduleChanged Action = "organization.digest_extra_schedule_changed"
	// OrganizationExtraAddressSettingsChanged is an Organization admin
	// changing the Organization's Allowed domains or its Notification
	// contact: details.from and details.to, each {anyDomain, domains,
	// notificationContact}, and details.blocked how many extra addresses
	// the change stopped emailing.
	OrganizationExtraAddressSettingsChanged Action = "organization.extra_address_settings_changed"
)

// Actions on Organization admin email's extra addresses (package
// extraaddress), by Organization admins only. Each targets the Organization
// and names no Team, so only Organization admins, who read the audit log,
// see them. details.extraAddressId is the extra address's ID and
// details.address the address, as it was added.
const (
	// OrganizationAdminExtraAddressAdded is an extra address added to
	// Organization admin email. details.receives is which of its groups it
	// gets ({routine, attention, claimRequests}), and details.noticeSent
	// whether Lookout sent it the first notice: it doesn't when it sent the
	// address one in the last day.
	OrganizationAdminExtraAddressAdded Action = "organization.admin_extra_address_added"
	// OrganizationAdminExtraAddressChanged is a change to which groups of
	// Organization admin email an extra address gets: details.from and
	// details.to.
	OrganizationAdminExtraAddressChanged Action = "organization.admin_extra_address_changed"
	// OrganizationAdminExtraAddressRemoved is an extra address removed from
	// Organization admin email. details.receives is what it got until then.
	OrganizationAdminExtraAddressRemoved Action = "organization.admin_extra_address_removed"
)

// Actions on Organization admins' choices about Organization admin email.
const (
	// OrganizationAdminEmailOptOutChanged is an Organization admin turning
	// one group of Organization admin email off, or on again, for
	// themselves (an Opt-out). It targets the Organization and names no
	// Team, so only Organization admins, who read the audit log, see it.
	// details.group is "routine", "attention" or "claim_requests", and
	// details.receiving whether they receive it now. Saving the same choice
	// again records nothing. A role change that ends an admin's Opt-outs
	// says so in its own entry (MemberRoleChanged's
	// details.adminEmailOptOutsEnded).
	OrganizationAdminEmailOptOutChanged Action = "organization.admin_email_opt_out_changed"
)

// Actions on Team members' choices about their Teams' email.
const (
	// TeamEmailOptOutChanged is a Team member, or Team owner, turning one
	// group of a Team's email off, or on again, for themselves (an
	// Opt-out). It targets the Team, so it's in the Team's Activity.
	// details.group is "digest", "routine" or "attention", and
	// details.receiving whether they receive it now. Saving the same
	// choice again records nothing.
	TeamEmailOptOutChanged Action = "team.email_opt_out_changed"
)

// Actions on a Team's extra addresses (package extraaddress). Each targets
// the Team, so it's in the Team's Activity, and is recorded as a Team
// owner, or as an Organization admin acting as one. details.team is the
// Team's name, details.extraAddressId the extra address's ID, and
// details.address the address, as it was added.
const (
	// TeamExtraAddressAdded is an extra address added to a Team's email.
	// details.receives is which groups it gets ({digest, routine,
	// attention}), and details.noticeSent whether Lookout sent it the first
	// notice: it doesn't when it sent the address one in the last day.
	TeamExtraAddressAdded Action = "team.extra_address_added"
	// TeamExtraAddressChanged is a change to which groups of a Team's email
	// an extra address gets: details.from and details.to.
	TeamExtraAddressChanged Action = "team.extra_address_changed"
	// TeamExtraAddressRemoved is an extra address removed from a Team's
	// email. details.receives is what it got until then.
	TeamExtraAddressRemoved Action = "team.extra_address_removed"
)

// TeamManagerActions are the actions in a Team's Activity that only its
// Team owners and Organization admins see: they name its extra addresses,
// which nobody else may (Filter.Without).
var TeamManagerActions = []Action{TeamExtraAddressAdded, TeamExtraAddressChanged, TeamExtraAddressRemoved}

// TeamManagerDetails are the details of entries in a Team's Activity that
// only its Team owners and Organization admins see, by action: how many of
// its extra addresses a Team digest sent now went to
// (Filter.WithoutDetails).
var TeamManagerDetails = map[Action][]string{TeamDigestSent: {"extraAddresses"}}
