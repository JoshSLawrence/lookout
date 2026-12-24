package notify

import (
	"bytes"
	"embed"
	"encoding/json"
	"fmt"
	htmltemplate "html/template"
	"maps"
	"net/url"
	"slices"
	"strings"
	texttemplate "text/template"
	"time"

	"github.com/JoshSLawrence/lookout-v3/server/internal/mail"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
)

// InvitationData is what an Invitation email says.
type InvitationData struct {
	OrganizationName string `json:"organizationName"`
	// Role is what accepting it makes the invitee: member or admin. An event
	// recorded before Invitations had roles has none, and gave the member
	// role.
	Role      string    `json:"role"`
	InvitedBy string    `json:"invitedBy"`
	ExpiresAt time.Time `json:"expiresAt"`
	// AccountURL is the Account page, where the invitee accepts it:
	// LOOKOUT_PUBLIC_BASE_URL + "/account".
	AccountURL string `json:"accountUrl"`
}

// RoleName is Role as the email says it.
func (d InvitationData) RoleName() string {
	if d.Role == string(tenancy.RoleAdmin) {
		return "Organization admin"
	}
	return "Organization member"
}

// TestData is what a Mail connection's test email says.
type TestData struct {
	OrganizationName string `json:"organizationName"`
	SentBy           string `json:"sentBy"`
	// SettingsURL is the Mail connection's page, if Lookout knows its
	// LOOKOUT_PUBLIC_BASE_URL.
	SettingsURL string `json:"settingsUrl,omitempty"`
}

// ClaimRequestSubmittedData is what the email to Organization admins about
// a new claim request says, or, with Count, about a bulk Request's claim
// requests, all for one Team with one justification (bulk-actions.md §8.7).
type ClaimRequestSubmittedData struct {
	OrganizationName    string `json:"organizationName"`
	TeamName            string `json:"teamName"`
	AppRegistrationName string `json:"appRegistrationName"`
	RequestedBy         string `json:"requestedBy"`
	Justification       string `json:"justification"`
	// RequestsURL is the Organization's Requests page.
	RequestsURL string `json:"requestsUrl"`
	appRegistrations
	// ToExtraAddress is set as it's rendered for one of Organization admin
	// email's extra addresses, which anyone on a distribution list may
	// read: it then names the requester by role, never by name, and leaves
	// the justification, which they typed for Organization admins, to the
	// Requests page, as RequestedBy and Justification are cleared.
	ToExtraAddress bool `json:"-"`
}

// ClaimRequestDecidedData is what the email to the requesting Team's Team
// owners about a decided claim request says, or, with Count, about several
// of the Team's decided alike in one bulk action, such as a bulk Claim
// (bulk-actions.md §8.7).
type ClaimRequestDecidedData struct {
	OrganizationName    string `json:"organizationName"`
	TeamName            string `json:"teamName"`
	AppRegistrationName string `json:"appRegistrationName"`
	Approved            bool   `json:"approved"`
	// Automatic is whether Lookout decided it, because the app
	// registration was claimed otherwise.
	Automatic bool `json:"automatic"`
	// DecidedBy is the Organization admin who decided it.
	DecidedBy string `json:"decidedBy"`
	Reason    string `json:"reason,omitempty"`
	// ClaimedBy, for one denied automatically because another Team claimed
	// the app registration directly, is that Team, which Reason names too:
	// several such say it once, for them all.
	ClaimedBy string `json:"claimedBy,omitempty"`
	// ApprovedFor, for one denied automatically because an Organization
	// admin approved another Team's request for the app registration, is
	// that Team, which Reason names too: several such say it once, for
	// them all.
	ApprovedFor string `json:"approvedFor,omitempty"`
	// AppRegistrationURL is the app registration's page, for one.
	AppRegistrationURL string `json:"appRegistrationUrl"`
	// RequestsURL is the Organization's Requests page, which an email about
	// several links to.
	RequestsURL string `json:"requestsUrl,omitempty"`
	appRegistrations
}

// AppRegistrationTransferredData is what the email to one Team's Team
// owners about an app registration moving from the Team FromTeam to the
// Team ToTeam says (#408): each Team gets its own, Receiving saying which.
type AppRegistrationTransferredData struct {
	OrganizationName    string `json:"organizationName"`
	AppRegistrationName string `json:"appRegistrationName"`
	FromTeam            string `json:"fromTeam"`
	ToTeam              string `json:"toTeam"`
	// Receiving is whether it's the email to the receiving Team's Team
	// owners.
	Receiving bool `json:"receiving"`
	// TransferredBy is who transferred it.
	TransferredBy string `json:"transferredBy"`
	// Bindings and Exemptions are how many Rotation bindings and
	// exemptions moved with it.
	Bindings   int `json:"bindings"`
	Exemptions int `json:"exemptions"`
	// ChangedBindings is how many of the bindings now rotate with other
	// settings, under the receiving Team's defaults, which only its email
	// says.
	ChangedBindings int `json:"changedBindings,omitempty"`
	// AppRegistrationURL is the app registration's page.
	AppRegistrationURL string `json:"appRegistrationUrl"`
}

// Moved says what moved with the app registration: "with 3 Rotation
// bindings and 1 exemption", or "with no Rotation bindings".
func (d AppRegistrationTransferredData) Moved() string {
	bindings := "no Rotation bindings"
	if d.Bindings > 0 {
		bindings = many(d.Bindings, "Rotation binding")
	}
	if d.Exemptions == 0 {
		return "with " + bindings
	}
	return "with " + bindings + " and " + many(d.Exemptions, "exemption")
}

// Manages says who manages it now, as each Team's email puts it.
func (d AppRegistrationTransferredData) Manages() string {
	if d.Receiving {
		return "The " + d.ToTeam + " Team manages it from now on, and gets its email."
	}
	return "The " + d.FromTeam + " Team no longer manages it or gets its email."
}

// Changed says how many bindings now use the receiving Team's defaults:
// "2 Rotation bindings now use the Payments Team’s defaults", or "" if
// none does.
func (d AppRegistrationTransferredData) Changed() string {
	switch {
	case !d.Receiving || d.ChangedBindings == 0:
		return ""
	case d.ChangedBindings == 1:
		return "1 Rotation binding now uses the " + d.ToTeam + " Team’s defaults."
	}
	return many(d.ChangedBindings, "Rotation binding") + " now use the " + d.ToTeam + " Team’s defaults."
}

// TransferRequestSubmittedData is what the email to the receiving Team's
// Team owners about a Transfer request says (#408).
type TransferRequestSubmittedData struct {
	OrganizationName    string `json:"organizationName"`
	AppRegistrationName string `json:"appRegistrationName"`
	FromTeam            string `json:"fromTeam"`
	ToTeam              string `json:"toTeam"`
	RequestedBy         string `json:"requestedBy"`
	// Bindings and Exemptions are how many Rotation bindings and
	// exemptions would move with it.
	Bindings   int `json:"bindings"`
	Exemptions int `json:"exemptions"`
	// Note is the sender's note, or "".
	Note string `json:"note,omitempty"`
	// RequestsURL is the Organization's Requests page.
	RequestsURL string `json:"requestsUrl"`
}

// Moved says what would move with the app registration: "with 3 Rotation
// bindings and 1 exemption", or "with no Rotation bindings".
func (d TransferRequestSubmittedData) Moved() string {
	return AppRegistrationTransferredData{Bindings: d.Bindings, Exemptions: d.Exemptions}.Moved()
}

// TransferRequestDecidedData is what the email to the giving Team's Team
// owners about a declined Transfer request, or one Lookout cancelled,
// says (#408).
type TransferRequestDecidedData struct {
	OrganizationName    string `json:"organizationName"`
	AppRegistrationName string `json:"appRegistrationName"`
	FromTeam            string `json:"fromTeam"`
	ToTeam              string `json:"toTeam"`
	// Automatic is whether Lookout cancelled it; otherwise DecidedBy
	// declined it.
	Automatic bool   `json:"automatic"`
	DecidedBy string `json:"decidedBy,omitempty"`
	// Reason is the decliner's reason, or why Lookout cancelled it, or "".
	Reason string `json:"reason,omitempty"`
	// AppRegistrationURL is the app registration's page.
	AppRegistrationURL string `json:"appRegistrationUrl"`
}

// MaxListedAppRegistrations is the most app registrations an email about
// several lists by name; it counts the rest (bulk-actions.md §8.7).
const MaxListedAppRegistrations = 20

// appRegistrations are the app registrations an email about several of
// them is about: the first MaxListedAppRegistrations of their names, and
// how many in all. Count is 0 in an email about one.
type appRegistrations struct {
	AppRegistrations []string `json:"appRegistrations,omitempty"`
	Count            int      `json:"count,omitempty"`
}

// More is how many of them the email doesn't name.
func (a appRegistrations) More() int { return max(a.Count-len(a.AppRegistrations), 0) }

// MembershipRequestSubmittedData is what the email to a Team's owners about
// a new Membership request says.
type MembershipRequestSubmittedData struct {
	OrganizationName string `json:"organizationName"`
	TeamName         string `json:"teamName"`
	RequestedBy      string `json:"requestedBy"`
	// Message is the requester's message, if they wrote one.
	Message string `json:"message,omitempty"`
	// RequestsURL is the Requests page, showing the Team's Membership
	// requests.
	RequestsURL string `json:"requestsUrl"`
}

// MembershipRequestDecidedData is what the email to the requester about
// their decided Membership request says.
type MembershipRequestDecidedData struct {
	OrganizationName string `json:"organizationName"`
	TeamName         string `json:"teamName"`
	Approved         bool   `json:"approved"`
	// Automatic is whether Lookout approved it, because someone added the
	// requester to the Team directly.
	Automatic bool `json:"automatic"`
	// DecidedBy is who decided it, or added the requester.
	DecidedBy string `json:"decidedBy"`
	Reason    string `json:"reason,omitempty"`
	// TeamURL is the Team's page.
	TeamURL string `json:"teamUrl"`
}

// RotatedData is what the email about a rotated client secret says. It
// names the client secrets by key ID; their values never reach an event.
type RotatedData struct {
	OrganizationName    string `json:"organizationName"`
	TeamName            string `json:"teamName"`
	AppRegistrationName string `json:"appRegistrationName"`
	VaultURI            string `json:"vaultUri"`
	KeyVaultSecretName  string `json:"keyVaultSecretName"`
	// RegisteredVault is the name of the Registered vault the binding is
	// on, if it's on one, which its subject names it by (binding). Empty
	// in an event recorded before events had it.
	RegisteredVault string `json:"registeredVault,omitempty"`
	// NewKeyID is the new current client secret's, which expires at
	// ExpiresAt.
	NewKeyID  string    `json:"newKeyId"`
	ExpiresAt time.Time `json:"expiresAt"`
	// SupersededKeyID is the client secret it replaced, which stays valid
	// until it expires, if there was one.
	SupersededKeyID string `json:"supersededKeyId,omitempty"`
	// SupersededExpiresAt is when that one expires, so when anything still
	// using it stops working. Nil if it never does, or if the event was
	// recorded before events said.
	SupersededExpiresAt *time.Time `json:"supersededExpiresAt,omitempty"`
	// SupersededExpired is whether it had expired when it was replaced, as a
	// Failing binding's may have.
	SupersededExpired bool `json:"supersededExpired,omitempty"`
	// SupersededDeletesAt is when Lookout deletes that one, if a Grace
	// period makes that later than SupersededExpiresAt. Nil if it's then.
	SupersededDeletesAt *time.Time `json:"supersededDeletesAt,omitempty"`
	// Forced is whether someone asked for it, rather than the rotation
	// threshold.
	Forced bool `json:"forced"`
	// First is whether it wrote the binding's first client secret: the
	// binding was created with a new one, so nothing was superseded, and
	// nobody forced it. It's said instead of Forced.
	First bool `json:"first,omitempty"`
	// AppRegistrationURL is the app registration's page.
	AppRegistrationURL string `json:"appRegistrationUrl"`
	// RotationBindingURL is the Rotation binding's page, which the button
	// opens. Empty in an event recorded before events had it, whose button
	// opens the app registration's page.
	RotationBindingURL string `json:"rotationBindingUrl,omitempty"`
}

// RotationFailedData is what the email about a failing Rotation binding
// says.
type RotationFailedData struct {
	OrganizationName    string `json:"organizationName"`
	TeamName            string `json:"teamName"`
	AppRegistrationName string `json:"appRegistrationName"`
	VaultURI            string `json:"vaultUri"`
	KeyVaultSecretName  string `json:"keyVaultSecretName"`
	// RegisteredVault is the name of the Registered vault the binding is
	// on, if it's on one, which its subject names it by (binding). Empty
	// in an event recorded before events had it.
	RegisteredVault string `json:"registeredVault,omitempty"`
	// Failures is how many rotations in a row have failed.
	Failures int `json:"failures"`
	// Error says what failed and what to do about it.
	Error string `json:"error"`
	// CurrentExpiresAt is when the current client secret expires, if
	// Lookout knows.
	CurrentExpiresAt *time.Time `json:"currentExpiresAt,omitempty"`
	// AppRegistrationURL is the app registration's page.
	AppRegistrationURL string `json:"appRegistrationUrl"`
	// RotationBindingURL is the Rotation binding's page, which the button
	// opens. Empty in an event recorded before events had it, whose button
	// opens the app registration's page.
	RotationBindingURL string `json:"rotationBindingUrl,omitempty"`
}

// ConnectionData names the connection an email about self-rotation is
// about. The connection's own client secrets are named by key ID; their
// values never reach an event.
type ConnectionData struct {
	OrganizationName string `json:"organizationName"`
	// Connection is how the email names the connection, such as "the Entra
	// connection of Contoso", "the Mail connection" or "the Key Vault
	// connection Vault writer".
	Connection string `json:"connection"`
	// AppRegistrationName is the connection's app registration's display
	// name, if Lookout mirrors it.
	AppRegistrationName string `json:"appRegistrationName,omitempty"`
	// SettingsURL is the page where Organization admins manage the
	// connection: an Entra connection's Entra tenant's page, a Key Vault
	// connection's own page, or the Email page, the Mail connection's.
	SettingsURL string `json:"settingsUrl"`
	// Open is the button's label, which names that page: "Open the Entra
	// connection", "Open the Key Vault connection" or "Open the Mail
	// connection" (OpenLabel).
	Open string `json:"open,omitempty"`
}

// OpenLabel is the button's label. An event recorded before connections had
// pages of their own has none: its SettingsURL opens the list, or the
// settings, it was on then (an old link to a Key Vault connection on the
// list opens its page), so it says so.
func (d ConnectionData) OpenLabel() string {
	if d.Open == "" {
		return "Open the connection’s settings"
	}
	return d.Open
}

// Context is the connection as an email's eyebrow and preheader frame it,
// its kind then its name, as a Team's email frames "Payments Team ·
// Payroll API": "Entra connection · Contoso", "Key Vault connection ·
// Vault writer", or "Mail connection", which has no name of its own. It's
// read from Connection, so an event recorded before emails framed it says
// it the same way.
func (d ConnectionData) Context() string {
	c := strings.TrimPrefix(d.Connection, "the ")
	for _, kind := range []string{"Entra connection of ", "Key Vault connection "} {
		if name, ok := strings.CutPrefix(c, kind); ok && name != "" {
			return strings.TrimSuffix(strings.TrimSuffix(kind, " "), " of") + " · " + name
		}
	}
	return c
}

// ConnectionRotatedData is what the email about a self-rotated connection
// client secret says.
type ConnectionRotatedData struct {
	ConnectionData
	NewKeyID  string    `json:"newKeyId"`
	ExpiresAt time.Time `json:"expiresAt"`
	// SupersededKeyID is the client secret it replaced, which stays valid
	// until it expires, if Lookout knew it.
	SupersededKeyID string `json:"supersededKeyId,omitempty"`
}

// ConnectionRotationFailedData is what the email about a connection whose
// self-rotation keeps failing says.
type ConnectionRotationFailedData struct {
	ConnectionData
	Failures int    `json:"failures"`
	Error    string `json:"error"`
	// CurrentExpiresAt is when the stored client secret expires, if Lookout
	// knows.
	CurrentExpiresAt *time.Time `json:"currentExpiresAt,omitempty"`
	// Stuck is whether a rotation left a new client secret that Lookout can
	// neither switch to nor remove until it may write to the app
	// registration again.
	Stuck bool `json:"stuck,omitempty"`
}

// ConnectionExpiryWarningData is what an Expiry warning about a connection
// client secret Lookout won't rotate says.
type ConnectionExpiryWarningData struct {
	ConnectionData
	ExpiresAt time.Time `json:"expiresAt"`
	// Expired is whether it has expired already.
	Expired bool `json:"expired"`
	// Reason says why Lookout isn't rotating it, and what to do.
	Reason string `json:"reason"`
	// SelfRotationOff is whether that's because an Organization admin
	// turned self-rotation off, so the email can say to turn it on.
	SelfRotationOff bool `json:"selfRotationOff,omitempty"`
}

// ConnectionExpiryUnknownData is what the email telling Organization admins
// that Lookout can't tell when a connection's client secret expires says.
type ConnectionExpiryUnknownData struct {
	ConnectionData
	// Reason says why, and what to do.
	Reason string `json:"reason"`
}

// CheckData names the vault or connection that an email about its health checks
// is about, and says what was found, in words that whoever records the event
// chooses for its kind of thing (package vaulthealth), from what the check's
// problem is: never from what an endpoint answered.
type CheckData struct {
	OrganizationName string `json:"organizationName"`
	// Kind is what it is, such as "Registered vault" or "Key Vault
	// connection", and Label what its row in the email is called: "Vault" or
	// "Connection".
	Kind  string `json:"kind"`
	Label string `json:"label"`
	// Name is its name, and Object how the email names it, such as "the
	// Registered vault Payments prod".
	Name   string `json:"name"`
	Object string `json:"object"`
	// Noun is it in a sentence that follows, such as "the vault".
	Noun string `json:"noun"`
	// VaultURI is a vault's, and Connection what reaches it, such as "the Key
	// Vault connection Vault writer"; ClientID is a connection's.
	VaultURI   string `json:"vaultUri,omitempty"`
	Connection string `json:"connection,omitempty"`
	ClientID   string `json:"clientId,omitempty"`
	// Summary is what's wrong, or was, in a sentence. It may be empty once it's
	// over.
	Summary string `json:"summary,omitempty"`
	// Verdict is the first words of the preview.
	Verdict string `json:"verdict"`
	// URL is the page of it, which the button, labelled Open, opens.
	Open string `json:"open"`
	URL  string `json:"url,omitempty"`
}

// CheckFailingData is what the email about a vault or connection whose health
// checks are failing says.
type CheckFailingData struct {
	CheckData
	// Stops is what that stops, and Advice what to do about it.
	Stops  string `json:"stops"`
	Advice string `json:"advice"`
	// FailingSince is since when.
	FailingSince time.Time `json:"failingSince"`
	// LastRecoveredAt is when Lookout last reported it working again, if the
	// email was held back for that.
	LastRecoveredAt *time.Time `json:"lastRecoveredAt,omitempty"`
	// Vaults are the names of the Registered vaults a connection reaches, the
	// first few.
	Vaults string `json:"vaults,omitempty"`
	// Bindings counts the Rotation bindings that write there, Writes says so in
	// a sentence, if there are any, and NextRotationAt is when the first of them
	// is due to rotate, if one is, or RotationDue that it's due now.
	Bindings       int        `json:"bindings,omitempty"`
	Writes         string     `json:"writes,omitempty"`
	NextRotationAt *time.Time `json:"nextRotationAt,omitempty"`
	RotationDue    bool       `json:"rotationDue,omitempty"`
}

// RotationBindings is Bindings, as the email says them: "3 · next rotation due
// 17 Nov 2026, 02:00 UTC".
func (d CheckFailingData) RotationBindings() string {
	switch n := fmt.Sprintf("%d", d.Bindings); {
	case d.Bindings == 0:
		return ""
	case d.RotationDue:
		return n + " · a rotation is due now"
	case d.NextRotationAt != nil:
		return n + " · next rotation due " + formatDate(*d.NextRotationAt)
	default:
		return n
	}
}

// CheckRecoveredData is what the email about a vault or connection that works
// again says.
type CheckRecoveredData struct {
	CheckData
	FailingSince time.Time `json:"failingSince"`
	RecoveredAt  time.Time `json:"recoveredAt"`
	// How is what made it work, in a sentence, if Lookout knows.
	How string `json:"how,omitempty"`
	// Resume is what happens to rotations that failed meanwhile, if any could
	// have.
	Resume string `json:"resume,omitempty"`
	// NoVaults means it isn't that a check passed: an Entra connection that was
	// failing for want of a Key Vault token reaches no vault any more, so its
	// token is no part of its health.
	NoVaults bool `json:"noVaults,omitempty"`
}

// DeletedData is what the email about a superseded client secret deleted
// from Entra says. It names the client secret by display name, key ID and
// hint; its value never reaches an event.
type DeletedData struct {
	OrganizationName    string `json:"organizationName"`
	TeamName            string `json:"teamName"`
	AppRegistrationName string `json:"appRegistrationName"`
	VaultURI            string `json:"vaultUri"`
	KeyVaultSecretName  string `json:"keyVaultSecretName"`
	KeyID               string `json:"keyId"`
	DisplayName         string `json:"displayName,omitempty"`
	Hint                string `json:"hint,omitempty"`
	// ExpiresAt is when it expired, or would have, if Entra set an expiry.
	ExpiresAt *time.Time `json:"expiresAt,omitempty"`
	// Forced is whether someone asked for it, before it was due.
	Forced bool `json:"forced"`
	// AfterExpiry is whether it had expired by then, and its Rotation
	// binding has a Grace period, which kept it in Entra since. False in an
	// event recorded before there was one.
	AfterExpiry bool `json:"afterExpiry,omitempty"`
	// AlreadyGone is whether something outside Lookout had already removed
	// it from Entra.
	AlreadyGone bool `json:"alreadyGone"`
	// AppRegistrationURL is the app registration's page.
	AppRegistrationURL string `json:"appRegistrationUrl"`
	// RotationBindingURL is the Rotation binding's page, which the button
	// opens. Empty in an event recorded before events had it, whose button
	// opens the app registration's page.
	RotationBindingURL string `json:"rotationBindingUrl,omitempty"`
}

// BrokenBindingData is what the email about a Broken binding says.
type BrokenBindingData struct {
	OrganizationName    string `json:"organizationName"`
	TeamName            string `json:"teamName"`
	AppRegistrationName string `json:"appRegistrationName"`
	VaultURI            string `json:"vaultUri"`
	KeyVaultSecretName  string `json:"keyVaultSecretName"`
	// RegisteredVault is the name of the Registered vault the binding is
	// on, if it's on one, which its subject names it by (binding). Empty
	// in an event recorded before events had it.
	RegisteredVault string `json:"registeredVault,omitempty"`
	// MissingKeyID is the current client secret's, which has gone from
	// Entra.
	MissingKeyID string `json:"missingKeyId"`
	// AppRegistrationURL is the app registration's page.
	AppRegistrationURL string `json:"appRegistrationUrl"`
	// RotationBindingURL is the Rotation binding's page, which the button
	// opens. Empty in an event recorded before events had it, whose button
	// opens the app registration's page.
	RotationBindingURL string `json:"rotationBindingUrl,omitempty"`
}

// DeletedInEntraData is what the email about an app registration deleted
// in Entra, whose Rotation bindings are paused, says.
type DeletedInEntraData struct {
	OrganizationName    string `json:"organizationName"`
	TeamName            string `json:"teamName"`
	AppRegistrationName string `json:"appRegistrationName"`
	// Bindings are the paused bindings, each as "<Key Vault secret name>
	// in <vault URI>".
	Bindings []string `json:"bindings"`
	// RestoreBy is when Lookout drops the app registration, with its
	// bindings, unless it's restored in Entra first.
	RestoreBy time.Time `json:"restoreBy"`
	// AppRegistrationURL is the app registration's page.
	AppRegistrationURL string `json:"appRegistrationUrl"`
}

// ManagedClientSecretData is what the Heads-up and Deletion warning emails
// about one of a Rotation binding's client secrets say. They name it by
// display name, key ID and hint; its value never reaches an event.
type ManagedClientSecretData struct {
	OrganizationName    string    `json:"organizationName"`
	TeamName            string    `json:"teamName"`
	AppRegistrationName string    `json:"appRegistrationName"`
	VaultURI            string    `json:"vaultUri"`
	KeyVaultSecretName  string    `json:"keyVaultSecretName"`
	KeyID               string    `json:"keyId"`
	DisplayName         string    `json:"displayName,omitempty"`
	Hint                string    `json:"hint,omitempty"`
	ExpiresAt           time.Time `json:"expiresAt"`
	// DeletesAt is when Lookout deletes it once it's superseded, if a Grace
	// period makes that later than ExpiresAt. Nil if it's then.
	DeletesAt *time.Time `json:"deletesAt,omitempty"`
	// RotatesAt is when the rotation threshold trips and Lookout rotates
	// it: set for a Heads-up only.
	RotatesAt *time.Time `json:"rotatesAt,omitempty"`
	// AppRegistrationURL is the app registration's page.
	AppRegistrationURL string `json:"appRegistrationUrl"`
	// RotationBindingURL is the Rotation binding's page, which the button
	// opens. Empty in an event recorded before events had it, whose button
	// opens the app registration's page.
	RotationBindingURL string `json:"rotationBindingUrl,omitempty"`
}

// UnmanagedClientSecretData is what the Expiry warning and Expired emails
// about an unmanaged client secret say. They name it by display name, key
// ID and hint; its value never reaches an event.
type UnmanagedClientSecretData struct {
	OrganizationName    string `json:"organizationName"`
	AppRegistrationName string `json:"appRegistrationName"`
	// TeamName is the Team that claims the app registration, if one does.
	TeamName    string    `json:"teamName,omitempty"`
	KeyID       string    `json:"keyId"`
	DisplayName string    `json:"displayName,omitempty"`
	Hint        string    `json:"hint,omitempty"`
	ExpiresAt   time.Time `json:"expiresAt"`
	// AppRegistrationURL is the app registration's page.
	AppRegistrationURL string `json:"appRegistrationUrl"`
	// Exemption, if set, is the exemption in force on it, which keeps
	// expiry warnings: one that doesn't sends none.
	Exemption *ExemptionNote `json:"exemption,omitempty"`
}

// ExemptionNote is what an email says of an exempt client secret's
// exemption: why, and since when. Not who set it: an Expiry warning can
// reach a Team's extra addresses, which never see a person's name.
type ExemptionNote struct {
	Reason string    `json:"reason"`
	SetAt  time.Time `json:"setAt"`
}

// OrphanData is what the email about an orphaned client secret Lookout
// found and left in Entra says, and what a digest says of one it found or
// deleted. It names the client secret by display name, key ID and hint;
// Lookout no longer has its value.
type OrphanData struct {
	OrganizationName    string `json:"organizationName"`
	AppRegistrationName string `json:"appRegistrationName"`
	// AppID is the app registration's application (client) ID.
	AppID string `json:"appId"`
	// TeamName is the Team that claims the app registration, if one does.
	TeamName    string `json:"teamName,omitempty"`
	KeyID       string `json:"keyId"`
	DisplayName string `json:"displayName,omitempty"`
	Hint        string `json:"hint,omitempty"`
	// CreatedAt is when it started, as Entra says, and ExpiresAt when it
	// expires, if Entra set an expiry.
	CreatedAt *time.Time `json:"createdAt,omitempty"`
	ExpiresAt *time.Time `json:"expiresAt,omitempty"`
	// Connection is whether the app registration is a connection's own:
	// an Entra connection's, the Mail connection's or a Key Vault
	// connection's.
	Connection bool `json:"connection"`
	// AppRegistrationURL is the app registration's page.
	AppRegistrationURL string `json:"appRegistrationUrl"`
}

// ExtraAddressAddedData is what the first notice to a new extra address
// says: that it was added, to a Team's email, the Organization digest, a
// Rotation binding or Organization admin email (List), what it will get,
// and, in its footer, who can remove it.
// Its text is fixed: it names who added it by role, never by name, since
// anyone on a distribution list may read it, and the only text anyone
// typed is the Team's and the Organization's names.
type ExtraAddressAddedData struct {
	// List is which extra addresses it joined: a Team's (empty, as every
	// notice before the Organization digest had them), the Organization
	// digest's (ExtraAddressListOrganizationDigest), a Rotation binding's
	// (ExtraAddressListRotationBinding) or Organization admin email's
	// (ExtraAddressListOrganizationAdmins).
	List             string `json:"list,omitempty"`
	OrganizationName string `json:"organizationName"`
	// TeamName and TeamID are the Team's, for a Team's extra address, so
	// the Team page can find the notice's delivery as the address's last
	// one. Both are empty for the Organization digest's.
	TeamName string `json:"teamName"`
	TeamID   string `json:"teamId"`
	Address  string `json:"address"`
	// ByOrganizationAdmin is whether an Organization admin who isn't one of
	// the Team's Team owners added it. The Organization digest's are only
	// ever added by Organization admins.
	ByOrganizationAdmin bool `json:"byOrganizationAdmin"`
	// Digest, Routine and Attention are the groups of the Team's email it
	// will get. For the Organization digest, Digest is set and the others
	// aren't. For Organization admin email, Routine, Attention and
	// ClaimRequests are the groups of it that it will get, and Digest isn't
	// set.
	Digest        bool `json:"digest"`
	Routine       bool `json:"routine"`
	Attention     bool `json:"attention"`
	ClaimRequests bool `json:"claimRequests,omitempty"`
	// DigestSchedule says when the digest goes out, such as "Weekly, on
	// Mondays at 08:00 (Europe/London)", or that its schedule is off.
	DigestSchedule string `json:"digestSchedule,omitempty"`
	// Version is which Organization digest it gets: ExtraAddressMember or
	// ExtraAddressAdmin. Empty for a Team's.
	Version string `json:"version,omitempty"`
	// AppRegistrationName and KeyVaultSecretName are the Rotation
	// binding's, for a Rotation binding's extra address, which gets that
	// binding's emails only. TeamName is then the Team that claims its app
	// registration.
	AppRegistrationName string `json:"appRegistrationName,omitempty"`
	KeyVaultSecretName  string `json:"keyVaultSecretName,omitempty"`
}

// ExtraAddressAddedData.List for the Organization digest's extra
// addresses, a Rotation binding's, and Organization admin email's.
const (
	ExtraAddressListOrganizationDigest = "organization_digest"
	ExtraAddressListRotationBinding    = "rotation_binding"
	ExtraAddressListOrganizationAdmins = "organization_admins"
)

// The versions of the Organization digest an extra address may get: what an
// Organization member's says, or what an Organization admin's says, which
// adds the problems with the Organization's connections and links that only
// Organization admins can open.
const (
	ExtraAddressMember = "member"
	ExtraAddressAdmin  = "admin"
)

// OrganizationDigest reports whether the notice is for the Organization
// digest's extra addresses, rather than a Team's.
func (d ExtraAddressAddedData) OrganizationDigest() bool {
	return d.List == ExtraAddressListOrganizationDigest
}

// RotationBinding reports whether the notice is for a Rotation binding's
// extra addresses.
func (d ExtraAddressAddedData) RotationBinding() bool {
	return d.List == ExtraAddressListRotationBinding
}

// OrganizationAdmins reports whether the notice is for Organization admin
// email's extra addresses.
func (d ExtraAddressAddedData) OrganizationAdmins() bool {
	return d.List == ExtraAddressListOrganizationAdmins
}

// AdminVersion reports whether it gets the Organization digest's Admin
// version.
func (d ExtraAddressAddedData) AdminVersion() bool { return d.Version == ExtraAddressAdmin }

// reason implements reasoner: a first notice that an Organization admin
// added a Team's or a Rotation binding's extra address says so, as its
// body does, where the footer would otherwise say a Team owner did.
func (d ExtraAddressAddedData) reason(base reasonView, kind ReasonKind) reasonView {
	if !d.ByOrganizationAdmin || d.TeamName == "" {
		return base
	}
	switch kind {
	case ReasonTeamAddress:
		base.Because = fmt.Sprintf("because an Organization admin of %s added this address to the %s Team’s notifications", d.OrganizationName, d.TeamName)
	case ReasonTeamRecipient:
		base.Because = fmt.Sprintf("because an Organization admin of %s added this address to this app registration’s Rotation binding", d.OrganizationName)
	}
	return base
}

//go:embed templates/*.tmpl
var templateFS embed.FS

// markPNG is the brand mark the layout's header shows, a 56 px (2x) render
// of assets/icon.svg made by `mise run icons`. Every email carries it as an
// inline part (docs/design/email.md §3.4).
//
//go:embed templates/mark-56.png
var markPNG []byte

// markContentID is the mark's Content-ID: layout.html.tmpl shows it as
// cid:lookout-mark.
const markContentID = "lookout-mark"

// markPart is the mark as an inline part of an email.
func markPart() mail.InlinePart {
	return mail.InlinePart{ContentID: markContentID, ContentType: "image/png", Filename: "lookout.png", Data: markPNG}
}

// kind is how one Kind of event is rendered. Each has three templates in
// templates/: <kind>.subject.tmpl and <kind>.txt.tmpl (text/template),
// which defines "title" and "body" for layout.txt.tmpl's frame, and
// <kind>.html.tmpl (html/template), which defines "content", and may define
// "preheader", for layout.html.tmpl's frame, using the partials in
// components.html.tmpl.
//
// The templates are never executed themselves: render executes a clone,
// bound to its clock (clockFuncs), and html/template can't clone a
// template once it has executed.
type kind struct {
	// data returns a pointer to a new value of the Kind's data type.
	data    func() any
	subject *texttemplate.Template
	text    *texttemplate.Template
	html    *htmltemplate.Template
}

// htmlFiles are the templates every kind's HTML is parsed with, before its
// own: the layout and the components, so that a kind's "preheader"
// replaces the components' empty one.
var htmlFiles = []string{"templates/layout.html.tmpl", "templates/components.html.tmpl"}

// textLayout is the template every kind's text is parsed with, before its
// own: the frame around its "title" and "body".
const textLayout = "templates/layout.txt.tmpl"

// textFuncs are the funcs of every template: funcs, and clockFuncs, which
// render binds to its clock.
func textFuncs() map[string]any {
	m := clockFuncs(time.Time{})
	maps.Copy(m, funcs)
	return m
}

var funcs = map[string]any{
	// date is a moment: 2 Dec 2026, 09:30 UTC.
	"date": formatDate,
	// day is a day, for subjects and deadlines: 2 Dec 2026.
	"day": formatDay,
	// digest is what a digest's templates show, built from its data.
	"digest": newDigestView,
	// failingAfter is FailingAfter, so that Rotation failed can say which
	// rule made the binding failing.
	"failingAfter": func() int { return FailingAfter },
	// exemption is an exempt client secret's line: “Rotated by hand.”,
	// since 12 Nov 2026.
	"exemption": formatExemption,
	// many counts as plural does, with a comma between each group of three
	// digits: (many .Count "app registration") is "2,000 app
	// registrations".
	"many": many,
	// digits writes a number with a comma between each group of three
	// digits: "1,980".
	"digits": groupDigits,
	// binding names a Rotation binding as the app does, vault first:
	// (binding .RegisteredVault .VaultURI .KeyVaultSecretName) is
	// "contoso-prod / test-secret".
	"binding": bindingName,
}

// bindingName is a Rotation binding's name, as the app's bindingLabel has
// it (#398): its vault, then its Key Vault secret's name, as
// "contoso-prod / test-secret". The vault is its Registered vault's name,
// or else its vault URI's host; with neither, the secret's name is alone.
func bindingName(registeredVault, vaultURI, keyVaultSecretName string) string {
	vault := registeredVault
	if vault == "" {
		vault = strings.TrimSuffix(strings.TrimPrefix(vaultURI, "https://"), "/")
	}
	if vault == "" {
		return keyVaultSecretName
	}
	return vault + " / " + keyVaultSecretName
}

func formatExemption(e *ExemptionNote) string {
	if e == nil {
		return ""
	}
	return fmt.Sprintf("“%s”, since %s", e.Reason, formatDay(e.SetAt))
}

func formatDate(t time.Time) string { return t.UTC().Format("2 Jan 2006, 15:04 UTC") }

func formatDay(t time.Time) string { return t.UTC().Format("2 Jan 2006") }

// ManageNotificationsPath is where an email's footer links to as "Manage
// your notifications", under LOOKOUT_PUBLIC_BASE_URL: the Notifications
// page of the Organization whose email it is, orgSlug, for a recipient
// reached as one of its members. Someone who may not be a member (an
// invitee, a test email's recipient), and any email whose Organization
// isn't known, gets the Account page's list of every Organization's
// Notifications page instead, rather than a page they may not be able to
// open. An extra address, a Team's, a Rotation binding's, the Organization
// digest's or Organization admin email's, gets none, "": it can't sign in,
// so the link would lead it to a sign-in it doesn't have.
func ManageNotificationsPath(k Kind, reason ReasonKind, orgSlug string) string {
	switch reason {
	case ReasonTeamRecipient, ReasonTeamAddress, ReasonOrganizationDigestAddress, ReasonOrganizationAdminAddress:
		return ""
	}
	if orgSlug == "" || k == KindInvitation {
		return accountNotificationsPath
	}
	switch reason {
	case ReasonInvitee, ReasonTest:
		return accountNotificationsPath
	}
	return "/o/" + url.PathEscape(orgSlug) + "/notifications"
}

// accountNotificationsPath is the Account page's list of every
// Organization's Notifications page.
const accountNotificationsPath = "/account#notifications"

// FailingAfter is how many rotations of a Rotation binding may fail in a
// row before it's failing, as bindings.MaxFailures is. A binding is also
// failing at its first failure once its current client secret expires
// within three days (bindings.FailingWithin), so Rotation failed with
// fewer failures is that rule's.
const FailingAfter = 5

func parse(name string, data func() any) kind {
	return kind{
		data:    data,
		subject: texttemplate.Must(texttemplate.New(name+".subject.tmpl").Funcs(textFuncs()).ParseFS(templateFS, "templates/"+name+".subject.tmpl")),
		text: texttemplate.Must(texttemplate.New(name+".txt.tmpl").Funcs(textTemplateFuncs()).
			ParseFS(templateFS, textLayout, "templates/"+name+".txt.tmpl")),
		html: htmltemplate.Must(htmltemplate.New(name+".html.tmpl").Funcs(htmlFuncs()).
			ParseFS(templateFS, append(slices.Clone(htmlFiles), "templates/"+name+".html.tmpl")...)),
	}
}

// executeText executes a clone of t, bound to now.
func executeText(t *texttemplate.Template, now time.Time, data any) (string, error) {
	c, err := t.Clone()
	if err != nil {
		return "", err
	}
	var b bytes.Buffer
	if err := c.Funcs(clockFuncs(now)).Execute(&b, data); err != nil {
		return "", err
	}
	return b.String(), nil
}

// executeHTML executes the "layout" of a clone of t, bound to now: the
// kind's "preheader", then the frame around its "content". It returns the
// HTML and the first eyebrow the content made, as a line of text, which
// the text part prints under its title, so both say the same status and
// context from one source.
func executeHTML(t *htmltemplate.Template, now time.Time, view emailView) (html, eyebrow string, err error) {
	c, err := t.Clone()
	if err != nil {
		return "", "", err
	}
	var first *eyebrowView
	c.Funcs(clockFuncs(now)).Funcs(map[string]any{"eyebrow": func(p pillView, context string) eyebrowView {
		e := newEyebrow(p, context)
		if first == nil {
			first = &e
		}
		return e
	}})
	var pre, b bytes.Buffer
	if err := c.ExecuteTemplate(&pre, "preheader", view.Data); err != nil {
		return "", "", err
	}
	view.HasPreheader = strings.TrimSpace(pre.String()) != ""
	if err := c.ExecuteTemplate(&b, "layout", view); err != nil {
		return "", "", err
	}
	if first != nil {
		eyebrow = first.line()
	}
	return b.String(), eyebrow, nil
}

var kinds = map[Kind]kind{
	KindInvitation:            parse("invitation", func() any { return &InvitationData{} }),
	KindMailConnectionTest:    parse("mail_connection_test", func() any { return &TestData{} }),
	KindClaimRequestSubmitted: parse("claim_request_submitted", func() any { return &ClaimRequestSubmittedData{} }),
	KindClaimRequestDecided:   parse("claim_request_decided", func() any { return &ClaimRequestDecidedData{} }),
	KindMembershipRequestSubmitted: parse("membership_request_submitted", func() any {
		return &MembershipRequestSubmittedData{}
	}),
	KindMembershipRequestDecided: parse("membership_request_decided", func() any { return &MembershipRequestDecidedData{} }),
	KindAppRegistrationTransferred: parse("app_registration_transferred", func() any {
		return &AppRegistrationTransferredData{}
	}),
	KindTransferRequestSubmitted: parse("transfer_request_submitted", func() any {
		return &TransferRequestSubmittedData{}
	}),
	KindTransferRequestDecided: parse("transfer_request_decided", func() any {
		return &TransferRequestDecidedData{}
	}),
	KindRotated:           parse("rotated", func() any { return &RotatedData{} }),
	KindRotationFailed:    parse("rotation_failed", func() any { return &RotationFailedData{} }),
	KindConnectionRotated: parse("connection_rotated", func() any { return &ConnectionRotatedData{} }),
	KindConnectionRotationFailed: parse("connection_rotation_failed", func() any {
		return &ConnectionRotationFailedData{}
	}),
	KindConnectionExpiryWarning: parse("connection_expiry_warning", func() any { return &ConnectionExpiryWarningData{} }),
	KindConnectionExpiryUnknown: parse("connection_expiry_unknown", func() any { return &ConnectionExpiryUnknownData{} }),
	KindCheckFailing:            parse("check_failing", func() any { return &CheckFailingData{} }),
	KindCheckRecovered:          parse("check_recovered", func() any { return &CheckRecoveredData{} }),
	KindDeleted:                 parse("deleted", func() any { return &DeletedData{} }),
	KindBrokenBinding:           parse("broken_binding", func() any { return &BrokenBindingData{} }),
	KindDeletedInEntra:          parse("deleted_in_entra", func() any { return &DeletedInEntraData{} }),
	KindHeadsUp:                 parse("heads_up", func() any { return &ManagedClientSecretData{} }),
	KindDeletionWarning:         parse("deletion_warning", func() any { return &ManagedClientSecretData{} }),
	KindExpiryWarning:           parse("expiry_warning", func() any { return &UnmanagedClientSecretData{} }),
	KindExpired:                 parse("expired", func() any { return &UnmanagedClientSecretData{} }),
	KindOrphanReported:          parse("orphan_reported", func() any { return &OrphanData{} }),
	KindTeamDigest:              parse("digest", func() any { return &DigestData{} }),
	KindOrganizationDigest:      parse("digest", func() any { return &DigestData{} }),
	KindExtraAddressAdded:       parse("extra_address_added", func() any { return &ExtraAddressAddedData{} }),
}

// maxHTMLBytes is the most HTML an email that lists items may have: under
// the 102 KB at which Gmail clips a message, hiding its footer, with room
// to spare for what a client adds.
const maxHTMLBytes = 90 * 1024

// itemLimiter is a kind's data that lists items, such as a digest's, and
// can list fewer to fit maxHTMLBytes, counting the rest as more.
type itemLimiter interface {
	// listed is the most items any of its lists has.
	listed() int
	// withItems is a copy that lists at most n items in each list.
	withItems(n int) any
}

// fitItems renders l with as many items as fit maxHTMLBytes, the most n
// for which the HTML does, found by bisection; with none if even that
// doesn't fit.
func fitItems(l itemLimiter, body func(data any) (text, html string, err error)) (text, html string, err error) {
	lo, hi := 0, l.listed()-1
	for lo <= hi {
		n := (lo + hi) / 2
		t, h, err := body(l.withItems(n))
		if err != nil {
			return "", "", err
		}
		if len(h) <= maxHTMLBytes {
			text, html, lo = t, h, n+1
		} else {
			hi = n - 1
		}
	}
	if html == "" {
		return body(l.withItems(0))
	}
	return text, html, nil
}

// sendContext is what render needs to know, besides the event and its
// recipient's reason, for the footer and the headers.
type sendContext struct {
	// BaseURL is LOOKOUT_PUBLIC_BASE_URL, which the footer links to;
	// without it, the footer has no links of Lookout's own.
	BaseURL string
	// OrgSlug is the slug of the event's Organization, whose Notifications
	// page the footer links to (ManageNotificationsPath, StopPath,
	// AdminStopPath).
	OrgSlug string
	// Contact is the Organization's Notification contact, if an
	// Organization admin set one, which an extra address's footer and
	// List-Unsubscribe header name.
	Contact string
	// TeamID is the Team whose members the event went to
	// (Event.TeamMembersOf), for a Team member's stop link, and TeamOwner
	// whether the recipient is one of its Team owners.
	TeamID    string
	TeamOwner bool
	// WithholdError leaves out why a rotation failed (RotationFailedData),
	// and the name of a binding's Registered vault, which names it by its
	// vault URI's host instead, for a recipient who may not know which vault
	// it's on (mayKnowVault; ADR-0013).
	WithholdError bool
}

// withheldError is a Rotation failed email's error, for a recipient who may
// not know it. It's the same whatever the error is.
const withheldError = "Its Team members and Organization admins can see why on the Rotation binding’s page. Ask one of them."

// render renders an event of kind k, whose data is raw, for one recipient,
// to, whose footer says why they got it (reason), and links where sc
// says. now is the clock the templates read, such as an expiry pill's
// "Expires in 12 days". Every email carries the brand mark as an inline
// part, which the layout's header shows. An email to an extra address
// carries a List-Unsubscribe header when the Organization has a
// Notification contact.
func render(k Kind, raw []byte, to string, reason Reason, sc sendContext, now time.Time) (mail.Message, error) {
	spec, ok := kinds[k]
	if !ok {
		return mail.Message{}, fmt.Errorf("notification kind %q has no templates", k)
	}
	data := spec.data()
	if err := json.Unmarshal(raw, data); err != nil {
		return mail.Message{}, fmt.Errorf("decode the %s notification: %w", k, err)
	}
	if sc.WithholdError {
		switch d := data.(type) {
		case *RotationFailedData:
			d.Error, d.RegisteredVault = withheldError, ""
		case *RotatedData:
			d.RegisteredVault = ""
		case *BrokenBindingData:
			d.RegisteredVault = ""
		}
	}
	// Every kind's data names its Organization, which the frame shows, and
	// a Rotation binding's kinds its app registration, which an extra
	// address's List-Unsubscribe subject names.
	var org struct {
		OrganizationName    string `json:"organizationName"`
		AppRegistrationName string `json:"appRegistrationName"`
	}
	if err := json.Unmarshal(raw, &org); err != nil {
		return mail.Message{}, fmt.Errorf("decode the %s notification: %w", k, err)
	}
	subject, err := executeText(spec.subject, now, data)
	if err != nil {
		return mail.Message{}, fmt.Errorf("render the %s subject: %w", k, err)
	}
	subj := strings.Join(strings.Fields(subject), " ")
	fc := footerContext{
		Organization: org.OrganizationName, OrgSlug: sc.OrgSlug, Contact: sc.Contact,
		Group: GroupOf(k), AdminGroup: AdminGroupOf(k), TeamID: sc.TeamID, TeamOwner: sc.TeamOwner,
	}
	why := reason.view(fc)
	if r, ok := data.(reasoner); ok {
		why = r.reason(why, reason.Kind)
	}
	// An extra address names no person: anyone on a distribution list may
	// read it.
	if d, ok := data.(*ClaimRequestSubmittedData); ok && why.ExtraAddress {
		d.RequestedBy, d.Justification, d.ToExtraAddress = "", "", true
	}
	body := func(data any) (text, html string, err error) {
		var own buttonView
		if f, ok := data.(footerLinker); ok {
			own = f.footerLink()
		}
		links := footerLinks(k, reason.Kind, why, own, sc)
		view := emailView{
			Subject: subj, To: to, Reason: why, OrganizationName: org.OrganizationName, Links: links, Data: data,
		}
		html, eyebrow, err := executeHTML(spec.html, now, view)
		if err != nil {
			return "", "", fmt.Errorf("render the %s HTML: %w", k, err)
		}
		if text, err = executeTextEmail(spec.text, now, textView{
			Eyebrow: eyebrow, To: to, Reason: why, OrganizationName: org.OrganizationName, Links: links,
		}, data); err != nil {
			return "", "", fmt.Errorf("render the %s text: %w", k, err)
		}
		return text, html, nil
	}
	text, html, err := body(data)
	if err != nil {
		return mail.Message{}, err
	}
	if l, ok := data.(itemLimiter); ok && len(html) > maxHTMLBytes {
		if text, html, err = fitItems(l, body); err != nil {
			return mail.Message{}, err
		}
	}
	return mail.Message{
		To:              to,
		Subject:         subj,
		Text:            text,
		HTML:            html,
		Inline:          []mail.InlinePart{markPart()},
		ListUnsubscribe: reason.listUnsubscribe(fc, to, org.AppRegistrationName),
	}, nil
}

// footerLinks are the links under the footer's sentence, in order: a Team
// member's or an Organization admin's stop link (reasonView.Stop); the kind's own link, own, such as
// a digest's settings; "Manage your notifications"
// (ManageNotificationsPath); and "Open Lookout". All but the kind's own,
// whose URL is whole, need LOOKOUT_PUBLIC_BASE_URL. An extra address
// can't sign in, so it gets only "Open Lookout".
func footerLinks(k Kind, reason ReasonKind, why reasonView, own buttonView, sc sendContext) []buttonView {
	var links []buttonView
	if why.Stop.URL != "" && sc.BaseURL != "" {
		links = append(links, buttonView{Label: why.Stop.Label, URL: sc.BaseURL + why.Stop.URL})
	}
	if own.URL != "" && !why.ExtraAddress {
		links = append(links, own)
	}
	if sc.BaseURL == "" {
		return links
	}
	if manage := ManageNotificationsPath(k, reason, sc.OrgSlug); manage != "" {
		links = append(links, buttonView{Label: "Manage your notifications", URL: sc.BaseURL + manage})
	}
	return append(links, buttonView{Label: "Open Lookout", URL: sc.BaseURL})
}
