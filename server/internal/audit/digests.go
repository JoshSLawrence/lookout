package audit

// Actions on digests and the Organization's time zone.
const (
	// OrganizationTimeZoneChanged is an Organization admin changing the
	// Organization's time zone, which Team digests are scheduled in.
	// details.from and details.to are the old and new IANA names.
	OrganizationTimeZoneChanged Action = "organization.time_zone_changed"
	// TeamDigestChanged is a Team owner, or an Organization admin, changing
	// the Team's Team digest settings. details.from and details.to are the
	// old and new settings.
	TeamDigestChanged Action = "team.digest_changed"
	// OrganizationDigestChanged is an Organization member changing their
	// own Organization digest settings, opting in or out included. It
	// targets their Account. details.from and details.to are the old and new
	// settings; from is null when they had never opted in.
	OrganizationDigestChanged Action = "organization_digest.changed"
)
