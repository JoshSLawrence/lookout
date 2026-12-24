package notify

import (
	"strconv"
	"time"

	"github.com/JoshSLawrence/lookout-v3/server/internal/vaulthealth"
)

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
	sampleBaseURL = "https://lookout.contoso.example"
	// sampleOrgSlug is the slug of every sample's Organization, whose
	// Notifications page is sampleManagePath.
	sampleOrgSlug    = "contoso"
	sampleManagePath = "/o/contoso/notifications"
	sampleAppRegURL  = sampleBaseURL + "/o/contoso/app-registrations/0b7c6d4e-2f1a-4c3b-9d8e-7f6a5b4c3d2e"
	// sampleBindingURL is a Rotation binding's page, which a binding's
	// email opens, and sampleBindingRowURL the app registration's page on
	// that binding, which a digest's row about it opens.
	sampleBindingID     = "3c2d0000-0000-4000-8000-000000000003"
	sampleBindingURL    = sampleAppRegURL + "/bindings/" + sampleBindingID
	sampleBindingRowURL = sampleAppRegURL + "?binding=" + sampleBindingID
	// Key IDs that look made up, so secret scanning doesn't take
	// "Key ID: <random-looking UUID>" in a golden file for a credential.
	sampleKeyID      = "5f0c0000-0000-4000-8000-000000000001"
	sampleOldKeyID   = "9a8b0000-0000-4000-8000-000000000002"
	sampleVaultURI   = "https://contoso-payments.vault.azure.net/"
	sampleSecretName = "payroll-client-secret"
	// sampleRegisteredVault is the Registered vault at sampleVaultURI, which
	// a binding's subject names first.
	sampleRegisteredVault = "contoso-payments-prod"
	sampleEntraConn       = "the Entra connection of Contoso"
	sampleEntraConnURL    = sampleBaseURL + "/o/contoso/entra-tenants/1e2d0000-0000-4000-8000-000000000005"
	sampleMailConnURL     = sampleBaseURL + "/o/contoso/email"
	sampleVaultConnURL    = sampleBaseURL + "/o/contoso/key-vaults/connections/7c1d0000-0000-4000-8000-000000000004"
	sampleTeamListURL     = sampleBaseURL + "/o/contoso/app-registrations?teamId=1"
	// sampleGraphRefused is the last error of a rotation that Microsoft
	// Graph refused, which ends with what Graph said, as it said it.
	sampleGraphRefused = "Microsoft Graph didn't create the client secret. Lookout tries again. " +
		"Graph said: 400 Request_BadRequest: Invalid value specified for property 'endDateTime' of resource 'PasswordCredential'."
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
		ExpiresAt: expiry, AppRegistrationURL: sampleAppRegURL, RotationBindingURL: sampleBindingURL,
	}
	// The Rotation binding has a Grace period of 3 days.
	deletedOn := expiry.Add(3 * 24 * time.Hour)
	managedGrace := managed
	managedGrace.DeletesAt = &deletedOn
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
	// exempt is exempt from management, keeping its expiry warnings.
	exempt := unmanaged
	exempt.Exemption = &ExemptionNote{
		Reason: "Pasted into the vendor’s portal by hand. Lookout can’t write there.", SetAt: at(-16, 0),
	}
	exemptExpired := exempt
	exemptExpired.ExpiresAt = justExpired

	rotated := RotatedData{
		OrganizationName: "Contoso", TeamName: "Payments", AppRegistrationName: "Payroll API",
		VaultURI: sampleVaultURI, KeyVaultSecretName: sampleSecretName, RegisteredVault: sampleRegisteredVault,
		NewKeyID: sampleKeyID, ExpiresAt: renewed, SupersededKeyID: sampleOldKeyID, SupersededExpiresAt: &expiry,
		AppRegistrationURL: sampleAppRegURL, RotationBindingURL: sampleBindingURL,
	}
	// rotatedUndated was recorded before events said when the superseded
	// client secret expires.
	rotatedUndated := rotated
	rotatedUndated.SupersededExpiresAt = nil
	rotatedLate := rotated
	rotatedLate.SupersededExpiresAt, rotatedLate.SupersededExpired = &justExpired, true
	// rotatedLateGrace replaced one that waits out its Grace period of 3 days.
	rotatedLateGrace := rotatedLate
	lateDeletesAt := justExpired.AddDate(0, 0, 3)
	rotatedLateGrace.SupersededDeletesAt = &lateDeletesAt
	rotatedForced := rotated
	rotatedForced.Forced, rotatedForced.SupersededKeyID, rotatedForced.SupersededExpiresAt = true, "", nil
	// rotatedFirst wrote the first client secret of a binding created with a
	// new one: nothing was superseded. Its rotation was asked for on
	// creation, so it's forced too, which First says instead.
	rotatedFirst := rotatedForced
	rotatedFirst.First = true

	deleted := DeletedData{
		OrganizationName: "Contoso", TeamName: "Payments", AppRegistrationName: "Payroll API",
		VaultURI: sampleVaultURI, KeyVaultSecretName: sampleSecretName,
		KeyID: sampleOldKeyID, DisplayName: "payroll-prod", Hint: "Ab1", ExpiresAt: &justExpired,
		AppRegistrationURL: sampleAppRegURL, RotationBindingURL: sampleBindingURL,
	}
	deletedForced := deleted
	deletedForced.Forced, deletedForced.ExpiresAt = true, &expiry
	expiredEarlier := at(-3, -2)
	deletedGrace := deleted
	deletedGrace.ExpiresAt, deletedGrace.AfterExpiry = &expiredEarlier, true
	alreadyGone := deleted
	alreadyGone.DisplayName, alreadyGone.Hint, alreadyGone.ExpiresAt, alreadyGone.AlreadyGone = "", "", nil, true

	// As packages keyvaults and kvconn word them (vaulthealth's email.go).
	checkedVault := CheckData{
		OrganizationName: "Contoso", Kind: "Registered vault", Label: "Vault", Name: "Payments prod",
		Object: "the Registered vault Payments prod", Noun: "the vault",
		VaultURI: sampleVaultURI, Connection: "the Key Vault connection Vault writer",
		Open: "Open the Registered vault", URL: sampleBaseURL + "/o/contoso/key-vaults/3f2a0000-0000-4000-8000-000000000003",
	}
	rotatesNext := time.Date(2026, 11, 17, 2, 0, 0, 0, time.UTC)
	vaultFailing := CheckFailingData{
		CheckData: checkedVault, Stops: "Rotations into the vault fail until this is fixed.",
		Advice:       "Check DNS and private endpoint line-of-sight from Lookout to the vault, and whether the vault still exists: a deleted vault’s name no longer resolves.",
		FailingSince: time.Date(2026, 11, 16, 8, 40, 0, 0, time.UTC),
		Bindings:     3, Writes: "3 Rotation bindings write to it.", NextRotationAt: &rotatesNext,
	}
	vaultFailing.Summary = "Lookout can’t reach the vault: check DNS and the private endpoint, or the vault was deleted."
	vaultFailing.Verdict = "Fix it: rotations into it fail"
	vaultHeldBack := vaultFailing
	vaultHeldBack.Name, vaultHeldBack.Object = "HR archive", "the Registered vault HR archive"
	vaultHeldBack.VaultURI = "https://contoso-hr-archive.vault.azure.net/"
	vaultHeldBack.Summary = "Lookout’s connection lacks permissions on this vault."
	vaultHeldBack.Advice = "Grant the Key Vault connection Vault writer (client ID 2b9e0000-0000-4000-8000-000000000005) Key Vault Secrets Officer on this vault (scoped to the vault only), " +
		"or, if the vault uses access policies, an access policy with the Get, List and Set secret permissions."
	vaultHeldBack.FailingSince = at(0, -3)
	vaultHeldBack.LastRecoveredAt = new(at(-1, 0))
	vaultHeldBack.Bindings, vaultHeldBack.Writes = 1, "1 Rotation binding writes to it."
	vaultHeldBack.NextRotationAt, vaultHeldBack.RotationDue = nil, true
	vaultUnused := vaultHeldBack
	vaultUnused.Verdict = "Fix it: rotations into it would fail"
	vaultUnused.Stops = "No Rotation binding is on the vault now; a rotation into it would fail until this is fixed."
	vaultUnused.LastRecoveredAt, vaultUnused.Bindings, vaultUnused.Writes, vaultUnused.RotationDue = nil, 0, "", false

	checkedConn := CheckData{
		OrganizationName: "Contoso", Kind: "Key Vault connection", Label: "Connection", Name: "Vault writer",
		Object: "the Key Vault connection Vault writer", Noun: "the connection",
		Open: "Open the Key Vault connection", URL: sampleVaultConnURL,
	}
	connFailing := CheckFailingData{
		CheckData: checkedConn, Stops: "The connection’s 3 Registered vaults are out of reach, so rotations into them fail until this is fixed.",
		Advice: "Check that what was saved is the client secret’s value, not its ID, that it belongs to the connection’s client ID, and that it wasn’t removed in Entra. " +
			"If it isn’t right, save a new one in the connection’s settings in Lookout.",
		FailingSince: time.Date(2026, 11, 13, 17, 5, 0, 0, time.UTC),
		Vaults:       "Payments prod, Payroll, HR archive", Bindings: 7, Writes: "7 Rotation bindings write to its vaults.", NextRotationAt: &rotatesNext,
	}
	connFailing.ClientID = "2b9e0000-0000-4000-8000-000000000005"
	connFailing.Summary = "Entra refuses the connection’s client secret, so Lookout gets no Key Vault token with it."
	connFailing.Verdict = "Fix it: its 3 vaults are out of reach"
	connUnused := connFailing
	connUnused.Verdict, connUnused.Stops = "Fix it before you need it", "Lookout reaches no vault with the connection now, so no rotation fails for this."
	connUnused.Summary = "The connection’s client secret has expired, so Lookout gets no Key Vault token with it."
	connUnused.Advice = "Create a new client secret on the connection’s app registration in Entra, and save it in the connection’s settings in Lookout."
	connUnused.Vaults, connUnused.Bindings, connUnused.Writes, connUnused.NextRotationAt = "", 0, "", nil

	workedAt := time.Date(2026, 11, 16, 9, 40, 0, 0, time.UTC)
	vaultRecovered := CheckRecoveredData{
		CheckData: checkedVault, FailingSince: vaultFailing.FailingSince, RecoveredAt: workedAt,
		Resume: "If a rotation into the vault failed meanwhile, Lookout retries it on its own. " +
			"That writes a new value, so anything that reads the Key Vault secret only when it starts may need a restart.",
	}
	vaultRecovered.Verdict, vaultRecovered.Summary = "Rotations resume", "Lookout couldn’t reach the vault."
	vaultChanged := vaultRecovered
	vaultChanged.Connection = sampleEntraConn
	vaultChanged.Summary = "Lookout’s connection lacked permissions on this vault."
	vaultChanged.How = "An Organization admin changed the vault’s connection to the Entra connection of Contoso."
	connRecovered := CheckRecoveredData{
		CheckData: checkedConn, FailingSince: connFailing.FailingSince, RecoveredAt: workedAt,
		How: "An Organization admin saved a new client secret.",
		Resume: "If rotations that use the connection failed meanwhile, Lookout retries them on its own. " +
			"Each writes a new value, so anything that reads a Key Vault secret only when it starts may need a restart.",
	}
	connRecovered.Verdict, connRecovered.Summary = "Rotations resume", "Entra was refusing the connection’s client secret."
	connRotatedAgain := connRecovered
	connRotatedAgain.How, connRotatedAgain.Resume = "Lookout rotated the connection’s client secret.", ""
	connRotatedAgain.Verdict, connRotatedAgain.Summary = "Checks pass again", "The connection’s client secret had expired."

	// An Entra connection's, in the words package vaulthealth chooses, so that
	// these are what's sent.
	checkedEntra := CheckData{
		OrganizationName: "Contoso", Kind: "Entra connection", Label: "Entra tenant", Name: "Contoso",
		Object: sampleEntraConn, Noun: "the connection", Open: "Open the Entra connection", URL: sampleEntraConnURL,
	}
	entraUse := vaulthealth.EntraUse{Vaults: 2, Bindings: 12, VaultBindings: 3}
	entraFailing := func(part vaulthealth.EntraPart, problem string, use vaulthealth.EntraUse, bindings int) CheckFailingData {
		c := vaulthealth.CauseOfEntra(part, problem)
		e := vaulthealth.EffectOnEntra(part, c, problem, use, true)
		d := CheckFailingData{
			CheckData: checkedEntra, Stops: e.Stops, Writes: e.Writes, Advice: vaulthealth.EntraAdvice(part, c, use.Vaults),
			FailingSince: time.Date(2026, 11, 16, 8, 40, 0, 0, time.UTC), Bindings: bindings, NextRotationAt: &rotatesNext,
		}
		if use.Vaults > 0 {
			d.Vaults = "Payroll, Payments prod"
		}
		d.ClientID, d.Summary, d.Verdict = "9d4f0000-0000-4000-8000-000000000006", c.Is, e.Verdict
		return d
	}
	entraFailingSync := entraFailing(vaulthealth.PartSync, "invalid_secret", entraUse, entraUse.Bindings)
	entraNoToken := entraFailing(vaulthealth.PartKeyVault, "consent_missing", entraUse, entraUse.VaultBindings)
	// The Entra tenant's page doesn't show its Key Vault token (package entra).
	entraNoToken.Open, entraNoToken.URL = "Open the Key Vaults page", sampleBaseURL+"/o/contoso/key-vaults"
	entraUnreachable := entraFailing(vaulthealth.PartSync, "unreachable", vaulthealth.EntraUse{Bindings: 4}, 4)
	entraUnreachable.LastRecoveredAt = new(at(-1, 0))
	entraInsufficient := entraFailing(vaulthealth.PartPermissions, vaulthealth.ProblemWriteInsufficient, entraUse, entraUse.Bindings)
	entraWas := vaulthealth.CauseOfEntra(vaulthealth.PartSync, "invalid_secret")
	entraAgain := vaulthealth.EffectOnEntra(vaulthealth.PartSync, entraWas, "invalid_secret", entraUse, true)
	entraRecovered := CheckRecoveredData{
		CheckData: checkedEntra, FailingSince: entraFailingSync.FailingSince, RecoveredAt: workedAt,
		How: "An Organization admin saved a new client secret.", Resume: entraAgain.Resume,
	}
	entraRecovered.Verdict, entraRecovered.Summary = entraAgain.Recovered, entraWas.Was
	// Its vaults were removed as Entra gave it no Key Vault token.
	entraNoVaults := CheckRecoveredData{
		CheckData: checkedEntra, FailingSince: entraFailingSync.FailingSince, RecoveredAt: workedAt, NoVaults: true,
	}
	entraNoVaults.Verdict = "No vault needs its token"
	entraNoVaults.Open, entraNoVaults.URL = entraNoToken.Open, entraNoToken.URL
	entraNoVaults.Summary = vaulthealth.CauseOfEntra(vaulthealth.PartKeyVault, "consent_missing").Was

	entraConn := ConnectionData{
		OrganizationName: "Contoso", Connection: sampleEntraConn,
		AppRegistrationName: "Lookout (Contoso)", SettingsURL: sampleEntraConnURL, Open: "Open the Entra connection",
	}
	mailConn := ConnectionData{
		OrganizationName: "Contoso", Connection: "the Mail connection",
		AppRegistrationName: "Lookout Mail", SettingsURL: sampleMailConnURL, Open: "Open the Mail connection",
	}
	vaultConn := ConnectionData{
		OrganizationName: "Contoso", Connection: "the Key Vault connection Vault writer",
		AppRegistrationName: "Lookout vault writer", SettingsURL: sampleVaultConnURL, Open: "Open the Key Vault connection",
	}
	mailConnUnnamed := mailConn
	mailConnUnnamed.AppRegistrationName = ""

	// A Rotation binding is failing after five failed rotations in a row,
	// or one once its current client secret is within three days of
	// expiry; so is a self-rotation.
	failingSoon, failingNow := at(2, 0), at(1, 0)
	rotationFailed := RotationFailedData{
		OrganizationName: "Contoso", TeamName: "Payments", AppRegistrationName: "Payroll API",
		VaultURI: sampleVaultURI, KeyVaultSecretName: sampleSecretName, RegisteredVault: sampleRegisteredVault, Failures: 3,
		Error: "Key Vault answered HTTP 403 (Forbidden): " + sampleEntraConn + " can't set secrets in contoso-payments.\n" +
			"Grant it the Key Vault Secrets Officer role on the vault, or add it to an access policy with Set on secrets, then force a rotation.",
		CurrentExpiresAt: &failingSoon, AppRegistrationURL: sampleAppRegURL, RotationBindingURL: sampleBindingURL,
	}
	rotationFailedOnce := rotationFailed
	rotationFailedOnce.Failures, rotationFailedOnce.CurrentExpiresAt = 1, &failingNow
	rotationFailedOnce.Error = "Key Vault couldn't be reached at " + sampleVaultURI + ": the connection timed out.\n\n" +
		"Check that the vault exists and that its firewall lets Lookout's worker in.\n" +
		"Then force a rotation from the Rotation binding's page."
	// Failing by the count, with its expiry weeks away, as Microsoft Graph
	// refused: the error ends with what Graph said.
	rotationFailedFive := rotationFailed
	rotationFailedFive.Failures, rotationFailedFive.CurrentExpiresAt = FailingAfter, &expiry
	rotationFailedFive.Error = sampleGraphRefused
	// Failing once the current client secret has expired, so nothing that
	// uses it signs in now, and when Lookout doesn't know when it expires.
	rotationFailedExpired := rotationFailed
	rotationFailedExpired.Failures, rotationFailedExpired.CurrentExpiresAt = FailingAfter, &justExpired
	rotationFailedUnknown := rotationFailed
	rotationFailedUnknown.Failures, rotationFailedUnknown.CurrentExpiresAt = FailingAfter, nil
	connRotatedMail := ConnectionRotatedData{ConnectionData: mailConn, NewKeyID: sampleKeyID, ExpiresAt: renewed}

	// A transfer, as each Team's Team owners read it, and one that took
	// nothing with it.
	transferredTo := AppRegistrationTransferredData{
		OrganizationName: "Contoso", AppRegistrationName: "Fabrikam Connector", FromTeam: "Platform Engineering", ToTeam: "Payments",
		Receiving: true, TransferredBy: "Alex Morgan", Bindings: 3, Exemptions: 1, ChangedBindings: 2,
		AppRegistrationURL: sampleAppRegURL,
	}
	transferredFrom := transferredTo
	transferredFrom.Receiving = false
	transferredBare := transferredTo
	transferredBare.Bindings, transferredBare.Exemptions, transferredBare.ChangedBindings = 0, 0, 0

	// A Transfer request, with a note and without one, and how it ends
	// without a transfer: declined with a reason, or cancelled by Lookout.
	transferAsked := TransferRequestSubmittedData{
		OrganizationName: "Contoso", AppRegistrationName: "Fabrikam Connector", FromTeam: "Platform Engineering", ToTeam: "Payments",
		RequestedBy: "Sam Rivera", Bindings: 3, Exemptions: 1,
		Note:        "Payments runs the reconciliation job now; the platform team handed it over in October.",
		RequestsURL: sampleBaseURL + "/o/contoso/requests",
	}
	transferAskedBare := transferAsked
	transferAskedBare.Bindings, transferAskedBare.Exemptions, transferAskedBare.Note = 0, 0, ""
	transferDeclined := TransferRequestDecidedData{
		OrganizationName: "Contoso", AppRegistrationName: "Fabrikam Connector", FromTeam: "Platform Engineering", ToTeam: "Payments",
		DecidedBy: "Alex Morgan", Reason: "We don't run this service.", AppRegistrationURL: sampleAppRegURL,
	}
	transferCancelled := transferDeclined
	transferCancelled.Automatic, transferCancelled.DecidedBy = true, ""
	transferCancelled.Reason = "The Payments Team was deleted."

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

	// A bulk Request's one email (bulk-actions.md §8.7): 26 app
	// registrations, of which it names the first 20.
	bulkNames := make([]string, 0, 26)
	for i := range 26 {
		bulkNames = append(bulkNames, "payments-batch-"+strconv.Itoa(i + 101)[1:])
	}
	claimsSubmitted := claimSubmitted
	claimsSubmitted.AppRegistrationName = ""
	claimsSubmitted.setAppRegistrations(bulkNames)
	// A bulk Claim by the Ledger Team, which decided three of the Payments
	// Team's pending requests: one email to Payments for the three.
	claimsDeniedClaimed := claimDeniedAuto
	claimsDeniedClaimed.AppRegistrationName, claimsDeniedClaimed.AppRegistrationURL = "", ""
	claimsDeniedClaimed.DecidedBy, claimsDeniedClaimed.ClaimedBy = "Alex Morgan", "Ledger"
	claimsDeniedClaimed.RequestsURL = sampleBaseURL + "/o/contoso/requests"
	claimsDeniedClaimed.setAppRegistrations([]string{"Fabrikam Connector", "ledger-sync", "ledger-reports"})
	claimsApproved := claimDecided
	claimsApproved.AppRegistrationName, claimsApproved.AppRegistrationURL = "", ""
	claimsApproved.RequestsURL = sampleBaseURL + "/o/contoso/requests"
	claimsApproved.setAppRegistrations([]string{"Fabrikam Connector", "payments-batch-01"})
	// Denied by an admin, as a bulk Deny will (slice 6): 26, of which it
	// names the first 20.
	claimsDenied := claimsApproved
	claimsDenied.Approved, claimsDenied.Reason = false, claimDenied.Reason
	claimsDenied.setAppRegistrations(bulkNames)
	// A bulk Approve of the Ledger Team's requests, which denied two of the
	// Payments Team's for the same app registrations: one email to
	// Payments for the two, naming the Team approved.
	claimsDeniedApproved := claimDeniedAuto
	claimsDeniedApproved.AppRegistrationName, claimsDeniedApproved.AppRegistrationURL = "", ""
	claimsDeniedApproved.DecidedBy, claimsDeniedApproved.ApprovedFor = "Alex Morgan", "Ledger"
	claimsDeniedApproved.Reason = "An Organization admin approved the Ledger Team's claim request for this app registration."
	claimsDeniedApproved.RequestsURL = sampleBaseURL + "/o/contoso/requests"
	claimsDeniedApproved.setAppRegistrations([]string{"Fabrikam Connector", "ledger-sync"})

	membershipSubmitted := MembershipRequestSubmittedData{
		OrganizationName: "Contoso", TeamName: "Payments", RequestedBy: "Sam Rivera",
		Message:     "I'm on call for the payroll export from next month.",
		RequestsURL: sampleBaseURL + "/o/contoso/requests?kind=membership&teamId=1",
	}
	membershipSubmittedQuiet := membershipSubmitted
	membershipSubmittedQuiet.Message = ""

	invitation := InvitationData{
		OrganizationName: "Contoso", Role: "member", InvitedBy: "Alex Morgan", ExpiresAt: at(7, 0),
		AccountURL: sampleBaseURL + "/account",
	}
	// An Organization name that wraps in the header, the title and the
	// definition table on a phone, with the longer role.
	invitationLongName := invitation
	invitationLongName.Role = "admin"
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
		{"deletion_warning_grace_period", KindDeletionWarning, managedGrace},
		{"rotated", KindRotated, rotated},
		{"rotated_undated", KindRotated, rotatedUndated},
		{"rotated_late", KindRotated, rotatedLate},
		{"rotated_late_grace_period", KindRotated, rotatedLateGrace},
		{"rotated_forced", KindRotated, rotatedForced},
		{"rotated_first", KindRotated, rotatedFirst},
		{"rotation_failed", KindRotationFailed, rotationFailed},
		{"rotation_failed_once", KindRotationFailed, rotationFailedOnce},
		{"rotation_failed_five_times", KindRotationFailed, rotationFailedFive},
		{"rotation_failed_expired", KindRotationFailed, rotationFailedExpired},
		{"rotation_failed_expiry_unknown", KindRotationFailed, rotationFailedUnknown},
		// On an unregistered vault, its subject names the vault by its host.
		{"broken_binding", KindBrokenBinding, BrokenBindingData{
			OrganizationName: "Contoso", TeamName: "Payments", AppRegistrationName: "Payroll API",
			VaultURI: sampleVaultURI, KeyVaultSecretName: sampleSecretName, MissingKeyID: sampleKeyID,
			AppRegistrationURL: sampleAppRegURL, RotationBindingURL: sampleBindingURL,
		}},
		{"deleted", KindDeleted, deleted},
		{"deleted_grace_period", KindDeleted, deletedGrace},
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
		{"expiry_warning_exempt", KindExpiryWarning, exempt},
		{"expired_exempt", KindExpired, exemptExpired},
		{"expired", KindExpired, expired},
		{"orphan_reported", KindOrphanReported, orphanReported},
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
			ConnectionData: entraConn, Failures: 1, Error: sampleGraphRefused, CurrentExpiresAt: &failingNow,
		}},
		{"connection_rotation_failed_expired", KindConnectionRotationFailed, ConnectionRotationFailedData{
			ConnectionData: vaultConn, Failures: 5,
			Error:            "Microsoft Graph didn't create the client secret. Lookout tries again; if it keeps failing, check Lookout's logs.",
			CurrentExpiresAt: &connExpired,
		}},
		{"connection_rotation_failed_expiry_unknown", KindConnectionRotationFailed, ConnectionRotationFailedData{
			ConnectionData: vaultConn, Failures: 5,
			Error: "Microsoft Graph didn't create the client secret. Lookout tries again; if it keeps failing, check Lookout's logs.",
		}},
		// Stuck after a failed attempt, as an interrupted rotation leaves
		// it: the email counts no attempts.
		{"connection_rotation_failed_stuck", KindConnectionRotationFailed, ConnectionRotationFailedData{
			ConnectionData: vaultConn, Failures: 2,
			Error: "The Entra connection only has Application.Read.All, so Lookout can't create client secrets. An interrupted rotation left a new client secret (key ID " +
				sampleKeyID + ") on the app registration, and Lookout can't finish or remove it until it may write there again.",
			CurrentExpiresAt: &expiry, Stuck: true,
		}},
		{"connection_expiry_warning", KindConnectionExpiryWarning, ConnectionExpiryWarningData{
			ConnectionData: entraConn, ExpiresAt: expiry, SelfRotationOff: true,
			Reason: "Self-rotation is off for this connection, so Lookout won't replace the client secret on its own.",
		}},
		// Lookout may not rotate it, rather than an admin turning it off.
		{"connection_expiry_warning_blocked", KindConnectionExpiryWarning, ConnectionExpiryWarningData{
			ConnectionData: vaultConn, ExpiresAt: expiry,
			Reason: "The Entra connection is Owned-only, and isn't an Entra owner of the Key Vault connection's app registration (client ID 2b9e0000-0000-4000-8000-000000000005), " +
				"so Lookout can't create a client secret on it. Add the Entra connection's service principal as an owner of that app registration in Entra, " +
				"then refresh the app registration in Lookout. Until then, Lookout emails Organization admins Expiry warnings before the client secret expires, " +
				"or, while it can't see when it expires, a weekly reminder.",
		}},
		{"connection_expired", KindConnectionExpiryWarning, ConnectionExpiryWarningData{
			ConnectionData: entraConn, ExpiresAt: connExpired, Expired: true, SelfRotationOff: true,
			Reason: "Self-rotation is off for this connection, so Lookout won't replace the client secret on its own.",
		}},
		{"connection_expiry_unknown", KindConnectionExpiryUnknown, ConnectionExpiryUnknownData{
			ConnectionData: mailConnUnnamed,
			Reason: "The Entra connection of Contoso is Read-only, so Lookout can't list the Mail connection's client secrets and doesn't know which one it uses. " +
				"Grant the Entra connection Application.ReadWrite.OwnedBy, or enter the client secret's expiry by hand.",
		}},
		{"check_failing_vault", KindCheckFailing, vaultFailing},
		{"check_failing_vault_held_back", KindCheckFailing, vaultHeldBack},
		{"check_failing_vault_no_bindings", KindCheckFailing, vaultUnused},
		{"check_failing_connection", KindCheckFailing, connFailing},
		{"check_failing_connection_unused", KindCheckFailing, connUnused},
		{"check_failing_entra", KindCheckFailing, entraFailingSync},
		{"check_failing_entra_no_token", KindCheckFailing, entraNoToken},
		{"check_failing_entra_unreachable", KindCheckFailing, entraUnreachable},
		{"check_failing_entra_insufficient", KindCheckFailing, entraInsufficient},
		{"check_recovered_vault", KindCheckRecovered, vaultRecovered},
		{"check_recovered_vault_changed", KindCheckRecovered, vaultChanged},
		{"check_recovered_connection", KindCheckRecovered, connRecovered},
		{"check_recovered_connection_rotated", KindCheckRecovered, connRotatedAgain},
		{"check_recovered_entra", KindCheckRecovered, entraRecovered},
		{"check_recovered_entra_no_vaults", KindCheckRecovered, entraNoVaults},
		{"claim_request_submitted", KindClaimRequestSubmitted, claimSubmitted},
		{"claim_request_submitted_long", KindClaimRequestSubmitted, claimSubmittedLong},
		{"claim_request_approved", KindClaimRequestDecided, claimDecided},
		{"claim_request_denied", KindClaimRequestDecided, claimDenied},
		{"claim_request_denied_auto", KindClaimRequestDecided, claimDeniedAuto},
		{"claim_requests_submitted_bulk", KindClaimRequestSubmitted, claimsSubmitted},
		{"claim_requests_denied_claimed_bulk", KindClaimRequestDecided, claimsDeniedClaimed},
		{"claim_requests_approved_bulk", KindClaimRequestDecided, claimsApproved},
		{"claim_requests_denied_bulk", KindClaimRequestDecided, claimsDenied},
		{"claim_requests_denied_approved_bulk", KindClaimRequestDecided, claimsDeniedApproved},
		{"app_registration_transferred_to", KindAppRegistrationTransferred, transferredTo},
		{"app_registration_transferred_from", KindAppRegistrationTransferred, transferredFrom},
		{"app_registration_transferred_bare", KindAppRegistrationTransferred, transferredBare},
		{"transfer_request_submitted", KindTransferRequestSubmitted, transferAsked},
		{"transfer_request_submitted_bare", KindTransferRequestSubmitted, transferAskedBare},
		{"transfer_request_declined", KindTransferRequestDecided, transferDeclined},
		{"transfer_request_cancelled", KindTransferRequestDecided, transferCancelled},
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
		{"team_digest_busy", KindTeamDigest, busyDigest()},
		{"team_digest_all_clear", KindTeamDigest, allClearDigest()},
		{"team_digest_exempt", KindTeamDigest, exemptDigest()},
		{"team_digest_empty", KindTeamDigest, emptyDigest()},
		{"team_digest_unreadable", KindTeamDigest, unreadableDigest()},
		{"team_digest_monthly", KindTeamDigest, monthlyDigest()},
		{"organization_digest", KindOrganizationDigest, organizationDigest()},
		{"organization_digest_vault_checks", KindOrganizationDigest, vaultChecksDigest()},
		// A Team owner sent the Team digest to its Recipients on demand.
		{"team_digest_on_demand", KindTeamDigest, onDemandDigest()},
		// A Team owner sent a Team digest whose schedule is off to
		// themselves: no cadence, and no next digest.
		{"team_digest_on_demand_off", KindTeamDigest, offScheduleDigest()},
		// The first notice to a Team's new extra address: as it starts,
		// with only the Team digest; with every group, added by an
		// Organization admin; and with nothing on.
		{"extra_address_added", KindExtraAddressAdded, extraAddressAdded},
		{"extra_address_added_everything", KindExtraAddressAdded, extraAddressEverything},
		{"extra_address_added_nothing", KindExtraAddressAdded, extraAddressNothing},
		// The first notice to an extra address an Organization admin added
		// to the Organization digest, with the Admin version, and that
		// Admin version as an Organization admin sent it to it on demand:
		// the admin's digest, which says its links need a sign-in, and
		// names who sent it by role alone.
		{"extra_address_added_organization_digest", KindExtraAddressAdded, extraAddressOrganizationDigest},
		{"organization_digest_extra_address", KindOrganizationDigest, extraAddressDigest()},
		// The first notice to an extra address a Team owner added to a
		// Rotation binding.
		{"extra_address_added_rotation_binding", KindExtraAddressAdded, extraAddressRotationBinding},
		// Footers (docs/design/email.md §3.8). A Team owner's Needs
		// attention email, which says they're a Team owner, with its stop
		// link as every Team member's sample has. Every Organization
		// admin's sample, such as check_failing_connection, has their
		// footer, with its stop link for the email's group.
		{"rotation_failed_team_owner", KindRotationFailed, rotationFailed},
		// Each kind of extra address, which gets only "Open Lookout": a
		// Team's, with and without the Organization's Notification
		// contact, on the Team digest, which leaves out its settings link;
		// a Rotation binding's with the contact, as rotated_forced is
		// without it, and its orphaned client secret; the Organization
		// digest's with the contact; and a first notice with the contact.
		{"team_digest_extra_address", KindTeamDigest, sampleDigest()},
		{"team_digest_extra_address_contact", KindTeamDigest, sampleDigest()},
		{"rotated_extra_address_contact", KindRotated, rotated},
		{"orphan_reported_extra_address", KindOrphanReported, orphanReported},
		{"organization_digest_extra_address_contact", KindOrganizationDigest, extraAddressDigest()},
		{"extra_address_added_contact", KindExtraAddressAdded, extraAddressAdded},
		// Organization admin email's extra address: a failing connection,
		// without the Notification contact (the other _contact samples show
		// its clause), and the first notice, with the contact.
		{"check_failing_admin_address", KindCheckFailing, connFailing},
		{"extra_address_added_organization_admins", KindExtraAddressAdded, extraAddressOrganizationAdmins},
		// A claim request to one, which names the requester by role and
		// leaves the justification to the Requests page.
		{"claim_request_submitted_admin_address", KindClaimRequestSubmitted, claimSubmitted},
	}
}

// sampleContact is the Notification contact of the samples' Organization,
// in the samples that have one (sampleWithContact).
const sampleContact = "lookout-admins@contoso.example"

// sampleTeamID is the Team every Team member's sample went to, for its stop
// link.
const sampleTeamID = "00000000-0000-4000-8000-000000000001"

// sampleContext is every sample's sendContext, before sampleSendContext adds
// a sample's own.
var sampleContext = sendContext{BaseURL: sampleBaseURL, OrgSlug: sampleOrgSlug}

// sampleWithContact are the samples whose Organization has a Notification
// contact.
var sampleWithContact = map[string]bool{
	"team_digest_extra_address_contact":         true,
	"rotated_extra_address_contact":             true,
	"orphan_reported_extra_address":             true,
	"organization_digest_extra_address_contact": true,
	"extra_address_added_contact":               true,
	"extra_address_added_organization_admins":   true,
}

// sampleTeamOwners are the samples whose Team member is a Team owner.
var sampleTeamOwners = map[string]bool{"rotation_failed_team_owner": true}

// sampleSendContext is the sendContext s renders with: sampleContext, the
// Team for a Team member's, and the contact and Team owner flag it has.
func sampleSendContext(s sample) sendContext {
	sc := sampleContext
	if sampleReason(s).Kind == ReasonTeamMember {
		sc.TeamID = sampleTeamID
	}
	if sampleWithContact[s.name] {
		sc.Contact = sampleContact
	}
	sc.TeamOwner = sampleTeamOwners[s.name]
	return sc
}

// orphanReported is the sample orphaned client secret, of a Team's app
// registration.
var orphanReported = OrphanData{
	OrganizationName: "Contoso", TeamName: "Payments", AppRegistrationName: "Payroll API",
	AppID: "9a8b7c6d-5e4f-4a3b-8c2d-1e0f9a8b7c6d", KeyID: sampleKeyID,
	DisplayName: "Lookout: " + sampleSecretName + " 2026-11-14", Hint: "Ab1",
	CreatedAt: new(at(-2, 0)), ExpiresAt: new(at(178, 0)), AppRegistrationURL: sampleAppRegURL,
}

// extraAddressRotationBinding is the first notice to an extra address a
// Team owner added to a Rotation binding.
var extraAddressRotationBinding = ExtraAddressAddedData{
	List: ExtraAddressListRotationBinding, OrganizationName: "Contoso", TeamName: "Payments", Address: "vendor-ops@contoso.example",
	AppRegistrationName: "payroll-api", KeyVaultSecretName: "payroll-client-secret",
}

// extraAddressOrganizationDigest is the first notice to an extra address
// added to the Organization digest, with the Admin version.
var extraAddressOrganizationDigest = ExtraAddressAddedData{
	List: ExtraAddressListOrganizationDigest, OrganizationName: "Contoso", Address: sampleExtraAddress,
	ByOrganizationAdmin: true, Digest: true, DigestSchedule: "Weekly, on Mondays at 08:00 (Europe/London)",
	Version: ExtraAddressAdmin,
}

// extraAddressOrganizationAdmins is the first notice to an extra address
// added to Organization admin email, as it starts: Needs attention only.
var extraAddressOrganizationAdmins = ExtraAddressAddedData{
	List: ExtraAddressListOrganizationAdmins, OrganizationName: "Contoso", Address: sampleAdminAddress,
	ByOrganizationAdmin: true, Attention: true,
}

// sampleAdminAddress is the Organization admin email extra address the
// samples with that reason go to.
const sampleAdminAddress = "it-admins@contoso.example"

// extraAddressDigest is the Admin version of the Organization digest as an
// Organization admin sent it on demand to the Organization digest's extra
// addresses.
func extraAddressDigest() DigestData {
	d := organizationDigest()
	d.ToExtraAddresses, d.SettingsURL = true, ""
	d.OnDemand = &DigestOnDemand{SentBy: "Avery Operator", SentAs: SentAsOrganizationAdmin, To: DigestToRecipients}
	return d
}

// The first notice to a Team's extra address, sent to sampleExtraAddress.
var (
	extraAddressAdded = ExtraAddressAddedData{
		OrganizationName: "Contoso", TeamName: "Payments", TeamID: "00000000-0000-4000-8000-000000000001",
		Address: sampleExtraAddress, Digest: true, DigestSchedule: "Weekly, on Mondays at 08:00 (Europe/London)",
	}
	extraAddressEverything = ExtraAddressAddedData{
		OrganizationName: "Contoso", TeamName: "Payments", TeamID: "00000000-0000-4000-8000-000000000001",
		Address: sampleExtraAddress, ByOrganizationAdmin: true, Digest: true, Routine: true, Attention: true,
		DigestSchedule: "Only when a Team owner sends it: its schedule is off",
	}
	extraAddressNothing = ExtraAddressAddedData{
		OrganizationName: "Contoso", TeamName: "Payments", TeamID: "00000000-0000-4000-8000-000000000001",
		Address: sampleExtraAddress,
	}
)

// sampleExtraAddress is the extra address the first notices go to.
const sampleExtraAddress = "it-stakeholders@contoso.example"

// sampleBindingAddress is the Rotation binding extra address the samples
// with that reason go to.
const sampleBindingAddress = "vendor-ops@contoso.example"

// sampleRecipient is who s is addressed to: sampleTo, or the extra address
// a first notice names, so its footer and its body agree, or an extra
// address for an extra address's reason.
func sampleRecipient(s sample) string {
	if d, ok := s.data.(ExtraAddressAddedData); ok {
		return d.Address
	}
	switch sampleReason(s).Kind {
	case ReasonTeamAddress, ReasonOrganizationDigestAddress:
		return sampleExtraAddress
	case ReasonTeamRecipient:
		return sampleBindingAddress
	case ReasonOrganizationAdminAddress:
		return sampleAdminAddress
	}
	return sampleTo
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
	// A transfer's email to the giving Team's Team owners.
	"app_registration_transferred_from": {Kind: ReasonTeamOwner, TeamName: "Platform Engineering"},
	// A Transfer request's outcome goes to the giving Team's Team owners.
	"transfer_request_declined":  {Kind: ReasonTeamOwner, TeamName: "Platform Engineering"},
	"transfer_request_cancelled": {Kind: ReasonTeamOwner, TeamName: "Platform Engineering"},
	// Sent to its sender alone, which records no reason.
	"team_digest_on_demand_off": {},
	// A Rotation binding's extra address.
	"rotated_forced": {Kind: ReasonTeamRecipient, TeamName: "Payments"},
	// Rotation failed goes to Organization admins too.
	"rotation_failed_once": {Kind: ReasonOrganizationAdmin},
	// The recipient's own Subscription.
	"expiry_warning_unclaimed": {Kind: ReasonSubscription},
	// The Organization digest's extra address.
	"extra_address_added_organization_digest": {Kind: ReasonOrganizationDigestAddress},
	"organization_digest_extra_address":       {Kind: ReasonOrganizationDigestAddress},
	// A Rotation binding's extra address.
	"extra_address_added_rotation_binding": {Kind: ReasonTeamRecipient, TeamName: "Payments"},
	// Extra addresses, for their footers.
	"team_digest_extra_address":                 {Kind: ReasonTeamAddress, TeamName: "Payments"},
	"team_digest_extra_address_contact":         {Kind: ReasonTeamAddress, TeamName: "Payments"},
	"rotated_extra_address_contact":             {Kind: ReasonTeamRecipient, TeamName: "Payments"},
	"orphan_reported_extra_address":             {Kind: ReasonTeamRecipient, TeamName: "Payments"},
	"organization_digest_extra_address_contact": {Kind: ReasonOrganizationDigestAddress},
	// Organization admin email's extra address.
	"check_failing_admin_address":             {Kind: ReasonOrganizationAdminAddress},
	"extra_address_added_organization_admins": {Kind: ReasonOrganizationAdminAddress},
	"claim_request_submitted_admin_address":   {Kind: ReasonOrganizationAdminAddress},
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
		KindConnectionExpiryWarning, KindConnectionExpiryUnknown, KindCheckFailing, KindCheckRecovered:
		return Reason{Kind: ReasonOrganizationAdmin}
	case KindClaimRequestDecided, KindMembershipRequestSubmitted, KindAppRegistrationTransferred, KindTransferRequestSubmitted:
		return Reason{Kind: ReasonTeamOwner, TeamName: "Payments"}
	case KindMembershipRequestDecided:
		return Reason{Kind: ReasonRequester, TeamName: "Payments"}
	case KindExtraAddressAdded:
		return Reason{Kind: ReasonTeamAddress, TeamName: "Payments"}
	default:
		return Reason{Kind: ReasonTeamMember, TeamName: "Payments"}
	}
}

// Sample digest links: the Payments Team's page and its Activity, the
// audit log, and the master list.
const (
	sampleTeamURL         = sampleBaseURL + "/o/contoso/teams/1"
	sampleTeamActivityURL = sampleTeamURL + "?tab=activity"
	sampleAuditURL        = sampleBaseURL + "/o/contoso/audit"
	sampleMasterListURL   = sampleBaseURL + "/o/contoso/app-registrations"
)

// sampleTeamCountURL is where a sample Team digest's count of action
// links: the Team's Activity, filtered to the action and exactly the
// digest's period.
func sampleTeamCountURL(action string) string {
	return sampleTeamActivityURL + "&action=" + action + "&since=2026-11-09T09%3A46%3A00.000Z&until=2026-11-16T09%3A46%3A00.000Z"
}

// attentionItem is a line of a sample digest's Needs attention, about an
// app registration claimed by team, which only an Organization digest
// names.
func attentionItem(what, app, team, detail string, at time.Time, atIs string, danger bool) DigestAttentionItem {
	link := sampleAppRegURL
	switch what {
	case "Broken binding", "Rotation failing", "Deleted in Entra":
		// About a Rotation binding.
		link = sampleBindingRowURL
	}
	return DigestAttentionItem{What: what, Name: app, TeamName: team, Detail: detail, At: at, AtIs: atIs, URL: link, Danger: danger}
}

// sampleAttention is what needs attention in the sample Team digest: a
// failing Rotation binding and an unmanaged client secret expiring before
// the next digest.
func sampleAttention() *DigestAttention {
	return &DigestAttention{Items: []DigestAttentionItem{
		attentionItem("Rotation failing", "Ledger Export", "", "Key Vault secret ledger-export", at(-1, -2), AttentionSince, true),
		attentionItem("Client secret expiring", "Fabrikam Connector", "", "fabrikam-sync, unmanaged", at(4, 0), AttentionExpires, false),
	}}
}

// sampleDigest is a weekly Team digest with something in each section, as
// package digest words and links it.
func sampleDigest() DigestData {
	d := emptyDigest()
	d.Attention = sampleAttention()
	d.Since = DigestSection{
		Total: 5,
		Counts: []DigestCount{
			{Label: "Rotations", Count: 3, URL: sampleTeamCountURL("rotation_binding.rotated")},
			{Label: "Cleanups", Count: 1, URL: sampleTeamCountURL("rotation_binding.cleaned_up")},
			{Label: "Rotation failures", Count: 1, URL: sampleTeamCountURL("rotation_binding.rotation_failed")},
		},
		ListURL: sampleTeamActivityURL, ListLabel: "See the Payments Team’s Activity",
	}
	d.Upcoming = DigestSection{
		Total: 2,
		Counts: []DigestCount{
			{Label: "Scheduled rotations", Count: 1, URL: sampleTeamListURL + "&claimed=true&expiringWithinDays=17&sort=nextExpiry"},
			{Label: "Unmanaged client secrets expiring", Count: 1, URL: sampleTeamListURL + "&sort=nextExpiry&unmanagedExpiringWithinDays=5"},
		},
		ListURL: sampleTeamListURL + "&expiringWithinDays=17&sort=nextExpiry", ListLabel: "Open the master list",
	}
	return d
}

// monthlyDigest is the sample Team digest, monthly on the 16th at 09:46
// in Europe/London: its period is the month since 16 October, when the
// clocks showed summer time, and the next one is due on 16 December.
func monthlyDigest() DigestData {
	d := sampleDigest()
	d.Cadence = "monthly"
	d.PeriodStart = sampleNow.AddDate(0, -1, 0).Add(-time.Hour)
	d.NextDigestAt = sampleNow.AddDate(0, 1, 0)
	return d
}

// allClearDigest is the sample Team digest when nothing needs attention.
func allClearDigest() DigestData {
	d := sampleDigest()
	d.Attention = &DigestAttention{Items: []DigestAttentionItem{}}
	return d
}

// exemptDigest is a Team digest that lists an exempt client secret, which
// keeps its expiry warnings, and leaves out another, whose exemption
// turns them off (#339, D10).
func exemptDigest() DigestData {
	d := sampleDigest()
	d.Attention = &DigestAttention{
		Items: []DigestAttentionItem{
			attentionItem("Client secret expiring", "Billing API", "", "vendor-portal, exempt", at(14, 0), AttentionExpires, false),
		},
		Silenced: 1, SilencedURL: sampleTeamListURL + "&hasClientSecretsWithoutExpiryWarnings=true",
	}
	return d
}

// unreadableDigest is a Team digest whose only news is an event it
// couldn't read: it's sent, so the count isn't lost.
func unreadableDigest() DigestData {
	d := emptyDigest()
	d.Since.Skipped, d.Since.SkippedURL = 1, sampleTeamActivityURL
	return d
}

// busyDigest is a Team digest of a busy week: more needs attention than
// it lists, every count is large, and it left out events it couldn't
// read.
func busyDigest() DigestData {
	d := sampleDigest()
	d.Attention = &DigestAttention{
		Items: []DigestAttentionItem{
			attentionItem("Broken binding", "HR Portal", "", "Key Vault secret hr-portal-client-secret", at(-2, 0), AttentionSince, true),
			attentionItem("Rotation failing", "Ledger Export", "", "Key Vault secret ledger-export", at(-1, -2), AttentionSince, true),
			attentionItem("Client secret expired", "Legacy Reporting", "", "reporting-2025, unmanaged", at(-3, 0), AttentionExpired, true),
			attentionItem("Deleted in Entra", "Fabrikam Connector", "", "Key Vault secret fabrikam-sync, paused", at(-1, 0), AttentionSince, true),
			attentionItem("Orphaned client secret", "Payroll API", "", "Lookout: payroll 2026-11-14, still in Entra", at(-4, 0), AttentionSince, false),
		},
		More:    3,
		MoreURL: sampleTeamListURL + "&sort=nextExpiry", MoreLabel: "Open the Payments Team’s app registrations",
	}
	d.Since.Total, d.Since.Skipped, d.Since.SkippedURL = 512, 2, sampleTeamActivityURL
	d.Since.Counts = []DigestCount{
		{Label: "Rotations", Count: 480, URL: sampleTeamCountURL("rotation_binding.rotated")},
		{Label: "Cleanups", Count: 21, URL: sampleTeamCountURL("rotation_binding.cleaned_up")},
		{Label: "Rotation failures", Count: 4, URL: sampleTeamCountURL("rotation_binding.rotation_failed")},
		{Label: "Expired client secrets", Count: 3, URL: sampleTeamListURL + "&hasExpiredUnmanagedClientSecrets=true&sort=nextExpiry"},
		{Label: "Broken bindings", Count: 1, URL: sampleTeamCountURL("rotation_binding.broken")},
		{Label: "Deleted in Entra", Count: 1, URL: sampleTeamCountURL("rotation_binding.paused")},
		{Label: "Orphaned client secrets found", Count: 2, URL: sampleTeamCountURL("client_secret.orphan_reported")},
	}
	d.Upcoming.Total = 86
	d.Upcoming.Counts = []DigestCount{
		{Label: "Scheduled rotations", Count: 60, URL: sampleTeamListURL + "&claimed=true&expiringWithinDays=17&sort=nextExpiry"},
		{Label: "Cleanups", Count: 20, URL: sampleTeamListURL + "&claimed=true&expiringWithinDays=7&sort=nextExpiry"},
		{Label: "Unmanaged client secrets expiring", Count: 6, URL: sampleTeamListURL + "&sort=nextExpiry&unmanagedExpiringWithinDays=7"},
	}
	return d
}

// organizationDigest is a daily Organization digest for an Organization
// admin, whose lines name their Teams, with a connection problem, in a
// time zone other than UTC, and which links to the audit log, filtered,
// and points there for an event it couldn't read.
func organizationDigest() DigestData {
	d := emptyDigest()
	d.TeamName, d.Cadence, d.TimeZone = "", "daily", "America/New_York"
	d.PeriodStart, d.NextDigestAt = at(-1, 0), at(1, 0)
	d.SettingsURL = sampleBaseURL + sampleManagePath
	conn := DigestAttentionItem{What: "Sync failing", Name: "Contoso", Detail: "Entra connection", At: at(0, -5), AtIs: AttentionSince,
		URL: sampleEntraConnURL, Danger: true}
	d.Attention = &DigestAttention{Items: []DigestAttentionItem{
		conn,
		attentionItem("Broken binding", "Ledger Export", "Finance", "Key Vault secret ledger-export", at(0, -4), AttentionSince, true),
		attentionItem("Client secret expired", "Legacy Reporting", "", "reporting-2025, unmanaged", at(0, -9), AttentionExpired, true),
	}}
	audit := func(action string) string {
		return sampleAuditURL + "?action=" + action + "&since=2026-11-15T09%3A46%3A00.000Z&until=2026-11-16T09%3A46%3A00.000Z"
	}
	d.Since = DigestSection{
		Total: 4,
		Counts: []DigestCount{
			{Label: "Rotations", Count: 1, URL: audit("rotation_binding.rotated")},
			{Label: "Expired client secrets", Count: 1, URL: sampleMasterListURL + "?hasExpiredUnmanagedClientSecrets=true&sort=nextExpiry"},
			{Label: "Broken bindings", Count: 1, URL: audit("rotation_binding.broken")},
			{Label: "Deleted in Entra", Count: 1, URL: audit("rotation_binding.paused")},
		},
		ListURL: sampleAuditURL + "?since=2026-11-15T09%3A46%3A00.000Z&until=2026-11-16T09%3A46%3A00.000Z", ListLabel: "See the audit log",
		Skipped:    1,
		SkippedURL: sampleAuditURL,
	}
	d.Upcoming = DigestSection{
		Total:   1,
		Counts:  []DigestCount{{Label: "Cleanups", Count: 1, URL: sampleMasterListURL + "?claimed=true&expiringWithinDays=1&sort=nextExpiry"}},
		ListURL: sampleMasterListURL + "?expiringWithinDays=1&sort=nextExpiry", ListLabel: "Open the master list",
	}
	return d
}

// vaultChecksDigest is organizationDigest with a Registered vault and a Key
// Vault connection whose checks are failing.
func vaultChecksDigest() DigestData {
	d := organizationDigest()
	url := sampleBaseURL + "/o/contoso/key-vaults"
	d.Attention.Items = append([]DigestAttentionItem{
		{What: "Failing (unreachable)", Name: "Payments production", Detail: "Registered vault", At: at(0, -12), AtIs: AttentionSince,
			URL: url + "/7a1c0f52-4e0b-4c5d-9d2e-000000000001", Danger: true},
		{What: "Failing", Name: "Vault writer", Detail: "Key Vault connection", At: at(0, -6), AtIs: AttentionSince,
			URL: url + "/connections/7a1c0f52-4e0b-4c5d-9d2e-000000000002", Danger: true},
	}, d.Attention.Items...)
	return d
}

// emptyDigest is a weekly Team digest with nothing in any section.
func emptyDigest() DigestData {
	return DigestData{
		OrganizationName: "Contoso", TeamName: "Payments", Cadence: "weekly", TimeZone: "Europe/London",
		PeriodStart: at(-7, 0), PeriodEnd: sampleNow, NextDigestAt: at(7, 0), BuiltAt: new(sampleNow.Add(2 * time.Minute)),
		Attention:   &DigestAttention{Items: []DigestAttentionItem{}},
		Since:       DigestSection{Counts: []DigestCount{}},
		Upcoming:    DigestSection{Counts: []DigestCount{}},
		SettingsURL: sampleTeamURL + "?tab=notifications",
	}
}
