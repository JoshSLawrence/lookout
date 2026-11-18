package notify

import "time"

// The email sample set: one sample per Kind, plus the variants a Kind's
// templates branch on. TestGolden renders each into testdata/golden, and
// `mise run email:samples` into a directory for review. Add a sample for
// each new Kind or variant, then run `go test ./internal/notify -update`.

// sampleNow is the fixed clock the samples are relative to: Mon 16 Nov
// 2026, 09:46 UTC.
var sampleNow = time.Date(2026, 11, 16, 9, 46, 0, 0, time.UTC)

const (
	// sampleTo is who every sample is addressed to.
	sampleTo = "blake@contoso.example"
	// sampleBaseURL is LOOKOUT_PUBLIC_BASE_URL for every sample.
	sampleBaseURL   = "https://lookout.contoso.example"
	sampleAppRegURL = sampleBaseURL + "/o/contoso/app-registrations/0b7c6d4e-2f1a-4c3b-9d8e-7f6a5b4c3d2e"
	// Key IDs that look made up, so secret scanning doesn't take
	// "Key ID: <random-looking UUID>" in a golden file for a credential.
	sampleKeyID        = "5f0c0000-0000-4000-8000-000000000001"
	sampleOldKeyID     = "9a8b0000-0000-4000-8000-000000000002"
	sampleVaultURI     = "https://contoso-payments.vault.azure.net/"
	sampleSecretName   = "payroll-client-secret"
	sampleEntraConn    = "the Entra connection of Contoso"
	sampleEntraConnURL = sampleBaseURL + "/o/contoso/settings/entra-tenants"
	sampleMailConnURL  = sampleBaseURL + "/o/contoso/mail"
	sampleTeamListURL  = sampleBaseURL + "/o/contoso/app-registrations?teamId=1"
	// hostileOrg is an Organization name with characters HTML must escape.
	hostileOrg = `Contoso <R&D> "Labs"`
)

// sample is one email of the sample set.
type sample struct {
	// name names its golden files: testdata/golden/<name>.{subject.txt,txt,html}.
	name string
	kind Kind
	data any
}

// at is sampleNow moved by days and hours.
func at(days, hours int) time.Time {
	return sampleNow.Add(time.Duration(days)*24*time.Hour + time.Duration(hours)*time.Hour)
}

// expiry is when the samples' client secrets expire: 2 Dec 2026, 09:30 UTC.
var expiry = time.Date(2026, 12, 2, 9, 30, 0, 0, time.UTC)

func samples() []sample {
	rotatesAt := time.Date(2026, 11, 23, 9, 30, 0, 0, time.UTC)
	renewed := time.Date(2027, 5, 31, 9, 30, 0, 0, time.UTC)
	connExpired := at(0, -2)
	// justExpired is when the expired samples' client secrets expired.
	justExpired := at(0, -2)

	managed := ManagedClientSecretData{
		OrganizationName: "Contoso", TeamName: "Payments", AppRegistrationName: "Payroll API",
		VaultURI: sampleVaultURI, KeyVaultSecretName: sampleSecretName,
		KeyID: sampleKeyID, DisplayName: "payroll-prod", Hint: "Ab1",
		ExpiresAt: expiry, AppRegistrationURL: sampleAppRegURL,
	}
	headsUp := managed
	headsUp.RotatesAt = &rotatesAt
	headsUpSoon := managed
	headsUpSoon.Hint = ""

	unmanaged := UnmanagedClientSecretData{
		OrganizationName: "Contoso", AppRegistrationName: "Fabrikam Connector", TeamName: "Payments",
		KeyID: sampleKeyID, DisplayName: "fabrikam-sync", Hint: "Qz9",
		ExpiresAt: expiry, AppRegistrationURL: sampleAppRegURL,
	}
	unclaimed := unmanaged
	unclaimed.TeamName, unclaimed.DisplayName = "", ""
	// expiringSoon is under 7 days away, so its pill is danger.
	expiringSoon := unmanaged
	expiringSoon.ExpiresAt = at(5, 0)
	expired := unmanaged
	expired.ExpiresAt = justExpired

	rotated := RotatedData{
		OrganizationName: "Contoso", TeamName: "Payments", AppRegistrationName: "Payroll API",
		VaultURI: sampleVaultURI, KeyVaultSecretName: sampleSecretName,
		NewKeyID: sampleKeyID, ExpiresAt: renewed, SupersededKeyID: sampleOldKeyID,
		AppRegistrationURL: sampleAppRegURL,
	}
	rotatedForced := rotated
	rotatedForced.Forced, rotatedForced.SupersededKeyID = true, ""

	deleted := DeletedData{
		OrganizationName: "Contoso", TeamName: "Payments", AppRegistrationName: "Payroll API",
		VaultURI: sampleVaultURI, KeyVaultSecretName: sampleSecretName,
		KeyID: sampleOldKeyID, DisplayName: "payroll-prod", Hint: "Ab1", ExpiresAt: &justExpired,
		AppRegistrationURL: sampleAppRegURL,
	}
	deletedForced := deleted
	deletedForced.Forced, deletedForced.ExpiresAt = true, &expiry
	alreadyGone := deleted
	alreadyGone.DisplayName, alreadyGone.Hint, alreadyGone.ExpiresAt, alreadyGone.AlreadyGone = "", "", nil, true

	entraConn := ConnectionData{
		OrganizationName: "Contoso", Connection: sampleEntraConn,
		AppRegistrationName: "Lookout (Contoso)", SettingsURL: sampleEntraConnURL,
	}
	mailConn := ConnectionData{
		OrganizationName: "Contoso", Connection: "the Mail connection",
		AppRegistrationName: "Lookout Mail", SettingsURL: sampleMailConnURL,
	}
	mailConnUnnamed := mailConn
	mailConnUnnamed.AppRegistrationName = ""

	// A Rotation binding is failing after five failed rotations in a row,
	// or one once its current client secret is within three days of
	// expiry; so is a self-rotation.
	failingSoon, failingNow := at(2, 0), at(1, 0)
	rotationFailed := RotationFailedData{
		OrganizationName: "Contoso", TeamName: "Payments", AppRegistrationName: "Payroll API",
		VaultURI: sampleVaultURI, KeyVaultSecretName: sampleSecretName, Failures: 3,
		Error: "Key Vault answered HTTP 403 (Forbidden): " + sampleEntraConn + " can't set secrets in contoso-payments.\n" +
			"Grant it the Key Vault Secrets Officer role on the vault, or add it to an access policy with Set on secrets, then force a rotation.",
		CurrentExpiresAt: &failingSoon, AppRegistrationURL: sampleAppRegURL,
	}
	rotationFailedOnce := rotationFailed
	rotationFailedOnce.Failures, rotationFailedOnce.CurrentExpiresAt = 1, &failingNow
	rotationFailedOnce.Error = "Key Vault couldn't be reached at " + sampleVaultURI + ": the connection timed out.\n\n" +
		"Check that the vault exists and that its firewall lets Lookout's worker in.\n" +
		"Then force a rotation from the app registration's page."
	// Failing by the count, with its expiry weeks away.
	rotationFailedFive := rotationFailed
	rotationFailedFive.Failures, rotationFailedFive.CurrentExpiresAt = FailingAfter, &expiry
	connRotatedMail := ConnectionRotatedData{ConnectionData: mailConn, NewKeyID: sampleKeyID, ExpiresAt: renewed}

	claimDecided := ClaimRequestDecidedData{
		OrganizationName: "Contoso", TeamName: "Payments", AppRegistrationName: "Fabrikam Connector",
		Approved: true, DecidedBy: "Alex Morgan", AppRegistrationURL: sampleAppRegURL,
	}
	claimDenied := claimDecided
	claimDenied.Approved = false
	claimDenied.Reason = "Platform owns this one; ask them to add you as an Entra owner instead."
	// Lookout denies a Team's claim request when another Team claims the
	// app registration, and says so as the reason.
	claimDeniedAuto := claimDecided
	claimDeniedAuto.Approved, claimDeniedAuto.Automatic, claimDeniedAuto.DecidedBy = false, true, "Lookout"
	claimDeniedAuto.Reason = "The Ledger Team claimed this app registration."

	claimSubmitted := ClaimRequestSubmittedData{
		OrganizationName: "Contoso", TeamName: "Payments", AppRegistrationName: "Fabrikam Connector",
		RequestedBy: "Sam Rivera",
		Justification: "Payments runs the nightly Fabrikam reconciliation job that signs in with this app registration.\n" +
			"We need its client secret rotated into our vault before the January audit.",
		RequestsURL: sampleBaseURL + "/o/contoso/requests",
	}
	// A justification of five paragraphs.
	claimSubmittedLong := claimSubmitted
	claimSubmittedLong.Justification = "Payments runs the nightly Fabrikam reconciliation job that signs in with this app registration, " +
		"and has done since the Fabrikam migration last spring.\n\n" +
		"No Team claims it today, so no Team hears about it before its client secret expires on 2 December.\n\n" +
		"We'd create a Rotation binding that writes to payments-fabrikam in contoso-payments, which the job already reads.\n\n" +
		"Our Team owners are Sam Rivera and Blake Chen, and the on-call rota covers it out of hours.\n\n" +
		"We need it rotated into our vault before the January audit."

	membershipSubmitted := MembershipRequestSubmittedData{
		OrganizationName: "Contoso", TeamName: "Payments", RequestedBy: "Sam Rivera",
		Message:     "I'm on call for the payroll export from next month.",
		RequestsURL: sampleBaseURL + "/o/contoso/requests?kind=membership&teamId=1",
	}
	membershipSubmittedQuiet := membershipSubmitted
	membershipSubmittedQuiet.Message = ""

	invitation := InvitationData{
		OrganizationName: "Contoso", InvitedBy: "Alex Morgan", ExpiresAt: at(7, 0),
		AccountURL: sampleBaseURL + "/account",
	}
	// An Organization name that wraps in the header, the title and the
	// definition table on a phone.
	invitationLongName := invitation
	invitationLongName.OrganizationName = "Contoso Pharmaceuticals Research and Development International"

	membershipDecided := MembershipRequestDecidedData{
		OrganizationName: "Contoso", TeamName: "Payments", Approved: true, DecidedBy: "Alex Morgan",
		TeamURL: sampleBaseURL + "/o/contoso/teams/1",
	}
	membershipAuto := membershipDecided
	membershipAuto.Automatic, membershipAuto.Reason = true, "Added to the Team by Alex Morgan."
	membershipDenied := membershipDecided
	membershipDenied.Approved = false
	membershipDenied.Reason = "The Payments Team is full for this quarter; ask again in January."

	return []sample{
		{"heads_up", KindHeadsUp, headsUp},
		{"heads_up_soon", KindHeadsUp, headsUpSoon},
		{"deletion_warning", KindDeletionWarning, managed},
		{"rotated", KindRotated, rotated},
		{"rotated_forced", KindRotated, rotatedForced},
		{"rotation_failed", KindRotationFailed, rotationFailed},
		{"rotation_failed_once", KindRotationFailed, rotationFailedOnce},
		{"rotation_failed_five_times", KindRotationFailed, rotationFailedFive},
		{"broken_binding", KindBrokenBinding, BrokenBindingData{
			OrganizationName: "Contoso", TeamName: "Payments", AppRegistrationName: "Payroll API",
			VaultURI: sampleVaultURI, KeyVaultSecretName: sampleSecretName, MissingKeyID: sampleKeyID,
			AppRegistrationURL: sampleAppRegURL,
		}},
		{"deleted", KindDeleted, deleted},
		{"deleted_forced", KindDeleted, deletedForced},
		{"deleted_already_gone", KindDeleted, alreadyGone},
		{"deleted_in_entra", KindDeletedInEntra, DeletedInEntraData{
			OrganizationName: "Contoso", TeamName: "Payments", AppRegistrationName: "Payroll API",
			Bindings: []string{
				sampleSecretName + " in " + sampleVaultURI,
				"payroll-reporting in https://contoso-reporting.vault.azure.net/",
			},
			RestoreBy: at(30, 0), AppRegistrationURL: sampleAppRegURL,
		}},
		{"expiry_warning", KindExpiryWarning, unmanaged},
		{"expiry_warning_unclaimed", KindExpiryWarning, unclaimed},
		{"expiry_warning_soon", KindExpiryWarning, expiringSoon},
		{"expired", KindExpired, expired},
		{"orphan_reported", KindOrphanReported, OrphanData{
			OrganizationName: "Contoso", TeamName: "Payments", AppRegistrationName: "Payroll API",
			AppID: "9a8b7c6d-5e4f-4a3b-8c2d-1e0f9a8b7c6d", KeyID: sampleKeyID,
			DisplayName: "Lookout: " + sampleSecretName + " 2026-11-14", Hint: "Ab1",
			CreatedAt: new(at(-2, 0)), ExpiresAt: new(at(178, 0)), AppRegistrationURL: sampleAppRegURL,
		}},
		{"orphan_reported_connection", KindOrphanReported, OrphanData{
			OrganizationName: "Contoso", AppRegistrationName: "Lookout mail sender",
			AppID: "1c2d3e4f-5a6b-4c7d-8e9f-0a1b2c3d4e5f", KeyID: sampleOldKeyID,
			DisplayName: "Lookout: mail connection 2026-11-14", Connection: true,
			CreatedAt: new(at(-2, 0)), AppRegistrationURL: sampleAppRegURL,
		}},
		{"connection_rotated", KindConnectionRotated, ConnectionRotatedData{
			ConnectionData: entraConn, NewKeyID: sampleKeyID, ExpiresAt: renewed, SupersededKeyID: sampleOldKeyID,
		}},
		{"connection_rotated_mail", KindConnectionRotated, connRotatedMail},
		{"connection_rotation_failed", KindConnectionRotationFailed, ConnectionRotationFailedData{
			ConnectionData: mailConn, Failures: 2,
			Error: "Graph answered HTTP 403 (Forbidden) to addPassword: " + sampleEntraConn + " isn't an owner of the Mail connection's app registration.\n" +
				"Add it as an owner in Entra, then force a rotation.",
			CurrentExpiresAt: &failingSoon,
		}},
		{"connection_rotation_failed_once", KindConnectionRotationFailed, ConnectionRotationFailedData{
			ConnectionData: entraConn, Failures: 1,
			Error:            "Microsoft Graph didn't create the client secret. Lookout tries again; if it keeps failing, check Lookout's logs.",
			CurrentExpiresAt: &failingNow,
		}},
		{"connection_expiry_warning", KindConnectionExpiryWarning, ConnectionExpiryWarningData{
			ConnectionData: entraConn, ExpiresAt: expiry,
			Reason: "Self-rotation is off for this connection. Turn it on, or enter a new client secret before it expires.",
		}},
		{"connection_expired", KindConnectionExpiryWarning, ConnectionExpiryWarningData{
			ConnectionData: entraConn, ExpiresAt: connExpired, Expired: true,
			Reason: "Self-rotation is off for this connection. Enter a new client secret.",
		}},
		{"connection_expiry_unknown", KindConnectionExpiryUnknown, ConnectionExpiryUnknownData{
			ConnectionData: mailConnUnnamed,
			Reason: "The Entra connection of Contoso is Read-only, so Lookout can't list the Mail connection's client secrets and doesn't know which one it uses. " +
				"Grant the Entra connection Application.ReadWrite.OwnedBy, or enter the client secret's expiry by hand.",
		}},
		{"claim_request_submitted", KindClaimRequestSubmitted, claimSubmitted},
		{"claim_request_submitted_long", KindClaimRequestSubmitted, claimSubmittedLong},
		{"claim_request_approved", KindClaimRequestDecided, claimDecided},
		{"claim_request_denied", KindClaimRequestDecided, claimDenied},
		{"claim_request_denied_auto", KindClaimRequestDecided, claimDeniedAuto},
		{"membership_request_submitted", KindMembershipRequestSubmitted, membershipSubmitted},
		{"membership_request_submitted_quiet", KindMembershipRequestSubmitted, membershipSubmittedQuiet},
		{"membership_request_approved", KindMembershipRequestDecided, membershipDecided},
		{"membership_request_approved_auto", KindMembershipRequestDecided, membershipAuto},
		{"membership_request_denied", KindMembershipRequestDecided, membershipDenied},
		{"invitation", KindInvitation, invitation},
		{"invitation_long_name", KindInvitation, invitationLongName},
		{"mail_connection_test", KindMailConnectionTest, TestData{OrganizationName: "Contoso", SentBy: "Alex Morgan", SettingsURL: sampleMailConnURL}},
		// An Organization name, and so a subject, that HTML must escape: in
		// the <title>, the article's label, the header and the footer.
		{"hostile_names", KindMailConnectionTest, TestData{OrganizationName: hostileOrg, SentBy: `Alex "Al" <Morgan> & co`}},
		{"team_digest", KindTeamDigest, sampleDigest()},
		{"team_digest_more", KindTeamDigest, moreDigest()},
		{"team_digest_empty", KindTeamDigest, emptyDigest()},
		{"team_digest_unreadable", KindTeamDigest, unreadableDigest()},
		{"organization_digest", KindOrganizationDigest, organizationDigest()},
		// A Team owner sent the Team digest to its Recipients on demand.
		{"team_digest_on_demand", KindTeamDigest, onDemandDigest()},
		// A Team owner sent a Team digest whose schedule is off to
		// themselves: no cadence, and no next digest.
		{"team_digest_on_demand_off", KindTeamDigest, offScheduleDigest()},
	}
}

// offScheduleDigest is the sample Team digest with its schedule off, as
// Blake sent it to himself on demand.
func offScheduleDigest() DigestData {
	d := sampleDigest()
	d.Cadence, d.NextDigestAt = "off", sampleNow.Add(OffScheduleHorizon)
	d.OnDemand = &DigestOnDemand{SentBy: "Blake Chen", To: DigestToSelf}
	return d
}

// onDemandDigest is the sample Team digest as Alex Morgan sent it to the
// Team's members on demand, mid-period.
func onDemandDigest() DigestData {
	d := sampleDigest()
	d.PeriodStart, d.PeriodEnd = at(-3, 0), sampleNow
	d.OnDemand = &DigestOnDemand{SentBy: "Alex Morgan", To: DigestToRecipients}
	return d
}

// sampleReasons are the samples whose footer gives another reason than
// their kind's usual one, so that the set shows every reason.
var sampleReasons = map[string]Reason{
	// Sent to its sender alone, which records no reason.
	"team_digest_on_demand_off": {},
	// A Rotation binding's extra address.
	"rotated_forced": {Kind: ReasonTeamRecipient, TeamName: "Payments"},
	// Rotation failed goes to Organization admins too.
	"rotation_failed_once": {Kind: ReasonOrganizationAdmin},
	// The recipient's own Subscription, and a Team's.
	"expiry_warning_unclaimed": {Kind: ReasonSubscription},
	"deleted_already_gone":     {Kind: ReasonSubscription, TeamName: "Ledger"},
}

// sampleReason is why s went to sampleTo: sampleReasons', or the usual
// reason for its kind, as Resolvers find it.
func sampleReason(s sample) Reason {
	if r, ok := sampleReasons[s.name]; ok {
		return r
	}
	switch s.kind {
	case KindInvitation:
		return Reason{Kind: ReasonInvitee}
	case KindMailConnectionTest:
		return Reason{Kind: ReasonTest}
	case KindOrganizationDigest:
		return Reason{Kind: ReasonOrganizationDigest}
	case KindClaimRequestSubmitted, KindConnectionRotated, KindConnectionRotationFailed,
		KindConnectionExpiryWarning, KindConnectionExpiryUnknown:
		return Reason{Kind: ReasonOrganizationAdmin}
	case KindClaimRequestDecided, KindMembershipRequestSubmitted:
		return Reason{Kind: ReasonTeamOwner, TeamName: "Payments"}
	case KindMembershipRequestDecided:
		return Reason{Kind: ReasonRequester, TeamName: "Payments"}
	default:
		return Reason{Kind: ReasonTeamMember, TeamName: "Payments"}
	}
}

// digestItem is an item of a sample digest, about an app registration
// claimed by team, which only an Organization digest names.
func digestItem(what string, when time.Time, app, team, detail string) DigestItem {
	return DigestItem{What: what, At: when, AppRegistrationName: app, TeamName: team, Detail: detail, URL: sampleAppRegURL}
}

// sampleDigest is a weekly Team digest with something in each section,
// listing all of it, as package digest words it.
func sampleDigest() DigestData {
	d := emptyDigest()
	d.Since = DigestSection{
		Total:  5,
		Counts: []DigestCount{{Label: "Rotations", Count: 3}, {Label: "Cleanups", Count: 1}, {Label: "Rotation failures", Count: 1}},
		Items: []DigestItem{
			digestItem("Rotated", at(0, -2), "Ledger Export", "",
				"Rotated into the Key Vault secret ledger-export in "+sampleVaultURI+". The new client secret has key ID "+sampleKeyID+"."),
			digestItem("Rotation failed", at(-1, -2), "Ledger Export", "",
				"Rotation into the Key Vault secret ledger-export in "+sampleVaultURI+" has failed 3 times in a row, so the Rotation binding is failing: "+
					"Key Vault answered 403 Forbidden: the Entra connection can't set secrets in this vault."),
			digestItem("Cleaned up", at(-3, 0), "Payroll API", "",
				"Deleted the superseded client secret payroll-prod (key ID "+sampleOldKeyID+") of the Key Vault secret payroll-client-secret from Entra once it expired."),
			digestItem("Rotated", at(-5, 0), "Fabrikam Connector", "",
				"Rotated into the Key Vault secret fabrikam-sync in "+sampleVaultURI+". The new client secret has key ID "+sampleKeyID+"."),
			digestItem("Rotated", at(-6, 0), "Payroll API", "",
				"Rotated into the Key Vault secret payroll-client-secret in "+sampleVaultURI+". The new client secret has key ID "+sampleKeyID+"."),
		},
		ListURL: sampleTeamListURL + "&managed=true&sort=nextExpiry", ListLabel: "Open the master list",
	}
	d.Upcoming = DigestSection{
		Total:  2,
		Counts: []DigestCount{{Label: "Scheduled rotations", Count: 1}, {Label: "Unmanaged client secrets expiring", Count: 1}},
		Items: []DigestItem{
			digestItem("Rotation", at(2, 0), "Payroll API", "",
				"Lookout rotates the Key Vault secret payroll-client-secret in "+sampleVaultURI+": its current client secret payroll-prod (key ID "+
					sampleKeyID+") expires on 2 Dec 2026."),
			digestItem("Expiry", at(4, 0), "Fabrikam Connector", "",
				"The unmanaged client secret fabrikam-sync (key ID "+sampleOldKeyID+") expires. No Rotation binding manages it."),
		},
		ListURL: sampleTeamListURL + "&expiringWithinDays=5&sort=nextExpiry", ListLabel: "Open the master list",
	}
	return d
}

// sampleTeamActivityURL is the Payments Team's Activity, where a Team
// digest points for the events it couldn't read.
const sampleTeamActivityURL = sampleBaseURL + "/o/contoso/teams/1?tab=activity"

// unreadableDigest is a Team digest whose only news is an event it
// couldn't read: it's sent, so the count isn't lost.
func unreadableDigest() DigestData {
	d := emptyDigest()
	d.Since.Skipped, d.Since.SkippedURL = 1, sampleTeamActivityURL
	return d
}

// moreDigest is a Team digest with more in each section than it lists,
// and events it couldn't read.
func moreDigest() DigestData {
	d := sampleDigest()
	d.Since.Total, d.Since.More, d.Since.Skipped, d.Since.SkippedURL = 31, 26, 2, sampleTeamActivityURL
	d.Since.Counts = []DigestCount{{Label: "Rotations", Count: 29}, {Label: "Cleanups", Count: 1}, {Label: "Rotation failures", Count: 1}}
	d.Upcoming.Total, d.Upcoming.More = 28, 26
	d.Upcoming.Counts = []DigestCount{{Label: "Scheduled rotations", Count: 2}, {Label: "Unmanaged client secrets expiring", Count: 26}}
	return d
}

// organizationDigest is a daily Organization digest for an Organization
// admin, whose items name their Teams, in a time zone other than UTC, and
// which points to the audit log for an event it couldn't read.
func organizationDigest() DigestData {
	d := emptyDigest()
	d.TeamName, d.Cadence, d.TimeZone = "", "daily", "America/New_York"
	d.PeriodStart, d.NextDigestAt = at(-1, 0), at(1, 0)
	d.SettingsURL = sampleBaseURL + "/account"
	d.Since = DigestSection{
		Total: 4,
		Counts: []DigestCount{{Label: "Rotations", Count: 1}, {Label: "Expired client secrets", Count: 1},
			{Label: "Broken bindings", Count: 1}, {Label: "Deleted in Entra", Count: 1}},
		Items: []DigestItem{
			digestItem("Rotated", at(0, -1), "Payroll API", "Payments",
				"Rotated into the Key Vault secret payroll-client-secret in "+sampleVaultURI+". The new client secret has key ID "+sampleKeyID+"."),
			digestItem("Broken binding", at(0, -4), "Ledger Export", "Finance",
				"The current client secret (key ID "+sampleOldKeyID+") of the Key Vault secret ledger-export is gone from Entra, so the Rotation binding is broken."),
			digestItem("Expired", at(0, -9), "Legacy Reporting", "",
				"The unmanaged client secret reporting-2025 (key ID "+sampleOldKeyID+") expired."),
			digestItem("Deleted in Entra", at(0, -20), "Fabrikam Connector", "Payments",
				"Deleted in Entra, so its Rotation bindings are paused: fabrikam-sync in "+sampleVaultURI+". Unless it's restored, Lookout drops it on 16 Dec 2026."),
		},
		ListURL: sampleBaseURL + "/o/contoso/audit", ListLabel: "Open the audit log",
		Skipped:    1,
		SkippedURL: sampleBaseURL + "/o/contoso/audit",
	}
	d.Upcoming = DigestSection{
		Total:  1,
		Counts: []DigestCount{{Label: "Cleanups", Count: 1}},
		Items: []DigestItem{
			digestItem("Cleanup", at(0, 6), "Payroll API", "Payments",
				"Cleanup deletes the superseded client secret payroll-prod (key ID "+sampleOldKeyID+") of the Key Vault secret payroll-client-secret from Entra when it expires."),
		},
		ListURL: sampleBaseURL + "/o/contoso/app-registrations?expiringWithinDays=1&sort=nextExpiry", ListLabel: "Open the master list",
	}
	return d
}

// emptyDigest is a weekly Team digest with nothing in either section.
func emptyDigest() DigestData {
	return DigestData{
		OrganizationName: "Contoso", TeamName: "Payments", Cadence: "weekly", TimeZone: "Europe/London",
		PeriodStart: at(-7, 0), PeriodEnd: sampleNow, NextDigestAt: at(7, 0),
		Since:       DigestSection{Counts: []DigestCount{}, Items: []DigestItem{}},
		Upcoming:    DigestSection{Counts: []DigestCount{}, Items: []DigestItem{}},
		SettingsURL: sampleBaseURL + "/o/contoso/teams/1",
	}
}
