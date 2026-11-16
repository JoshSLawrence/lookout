package notify

import (
	"bytes"
	"embed"
	"encoding/json"
	"fmt"
	htmltemplate "html/template"
	"strings"
	texttemplate "text/template"
	"time"

	"github.com/JoshSLawrence/lookout-v3/server/internal/mail"
)

// InvitationData is what an Invitation email says.
type InvitationData struct {
	OrganizationName string    `json:"organizationName"`
	InvitedBy        string    `json:"invitedBy"`
	ExpiresAt        time.Time `json:"expiresAt"`
	// AccountURL is the Account page, where the invitee accepts it:
	// LOOKOUT_PUBLIC_BASE_URL + "/account".
	AccountURL string `json:"accountUrl"`
}

// TestData is what a Mail connection's test email says.
type TestData struct {
	OrganizationName string `json:"organizationName"`
	SentBy           string `json:"sentBy"`
}

// ClaimRequestSubmittedData is what the email to Organization admins about
// a new claim request says.
type ClaimRequestSubmittedData struct {
	OrganizationName    string `json:"organizationName"`
	TeamName            string `json:"teamName"`
	AppRegistrationName string `json:"appRegistrationName"`
	RequestedBy         string `json:"requestedBy"`
	Justification       string `json:"justification"`
	// RequestsURL is the Organization's Requests page.
	RequestsURL string `json:"requestsUrl"`
}

// ClaimRequestDecidedData is what the email to the requesting Team's Team
// owners about a decided claim request says.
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
	// AppRegistrationURL is the app registration's page.
	AppRegistrationURL string `json:"appRegistrationUrl"`
}

// RotatedData is what the email about a rotated client secret says. It
// names the client secrets by key ID; their values never reach an event.
type RotatedData struct {
	OrganizationName    string `json:"organizationName"`
	TeamName            string `json:"teamName"`
	AppRegistrationName string `json:"appRegistrationName"`
	VaultURI            string `json:"vaultUri"`
	KeyVaultSecretName  string `json:"keyVaultSecretName"`
	// NewKeyID is the new current client secret's, which expires at
	// ExpiresAt.
	NewKeyID  string    `json:"newKeyId"`
	ExpiresAt time.Time `json:"expiresAt"`
	// SupersededKeyID is the client secret it replaced, which stays valid
	// until it expires, if there was one.
	SupersededKeyID string `json:"supersededKeyId,omitempty"`
	// Forced is whether someone asked for it, rather than the rotation
	// threshold.
	Forced bool `json:"forced"`
	// AppRegistrationURL is the app registration's page.
	AppRegistrationURL string `json:"appRegistrationUrl"`
}

// RotationFailedData is what the email about a failing Rotation binding
// says.
type RotationFailedData struct {
	OrganizationName    string `json:"organizationName"`
	TeamName            string `json:"teamName"`
	AppRegistrationName string `json:"appRegistrationName"`
	VaultURI            string `json:"vaultUri"`
	KeyVaultSecretName  string `json:"keyVaultSecretName"`
	// Failures is how many rotations in a row have failed.
	Failures int `json:"failures"`
	// Error says what failed and what to do about it.
	Error string `json:"error"`
	// CurrentExpiresAt is when the current client secret expires, if
	// Lookout knows.
	CurrentExpiresAt *time.Time `json:"currentExpiresAt,omitempty"`
	// AppRegistrationURL is the app registration's page.
	AppRegistrationURL string `json:"appRegistrationUrl"`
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
	// Forced is whether someone asked for it, before it expired.
	Forced bool `json:"forced"`
	// AlreadyGone is whether something outside Lookout had already removed
	// it from Entra.
	AlreadyGone bool `json:"alreadyGone"`
	// AppRegistrationURL is the app registration's page.
	AppRegistrationURL string `json:"appRegistrationUrl"`
}

// BrokenBindingData is what the email about a Broken binding says.
type BrokenBindingData struct {
	OrganizationName    string `json:"organizationName"`
	TeamName            string `json:"teamName"`
	AppRegistrationName string `json:"appRegistrationName"`
	VaultURI            string `json:"vaultUri"`
	KeyVaultSecretName  string `json:"keyVaultSecretName"`
	// MissingKeyID is the current client secret's, which has gone from
	// Entra.
	MissingKeyID string `json:"missingKeyId"`
	// AppRegistrationURL is the app registration's page.
	AppRegistrationURL string `json:"appRegistrationUrl"`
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
	// RotatesAt is when the rotation threshold trips and Lookout rotates
	// it: set for a Heads-up only.
	RotatesAt *time.Time `json:"rotatesAt,omitempty"`
	// AppRegistrationURL is the app registration's page.
	AppRegistrationURL string `json:"appRegistrationUrl"`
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
}

//go:embed templates/*.tmpl
var templateFS embed.FS

// kind is how one Kind of event is rendered. Each has three templates in
// templates/: <kind>.subject.tmpl and <kind>.txt.tmpl (text/template) and
// <kind>.html.tmpl (html/template, inside layout.html.tmpl).
type kind struct {
	// data returns a pointer to a new value of the Kind's data type.
	data    func() any
	subject *texttemplate.Template
	text    *texttemplate.Template
	html    *htmltemplate.Template
}

var funcs = map[string]any{
	"date": func(t time.Time) string { return t.UTC().Format("2 January 2006 at 15:04 UTC") },
	"day":  func(t time.Time) string { return t.UTC().Format("2 January 2006") },
}

func parse(name string, data func() any) kind {
	return kind{
		data:    data,
		subject: texttemplate.Must(texttemplate.New(name+".subject.tmpl").Funcs(funcs).ParseFS(templateFS, "templates/"+name+".subject.tmpl")),
		text:    texttemplate.Must(texttemplate.New(name+".txt.tmpl").Funcs(funcs).ParseFS(templateFS, "templates/"+name+".txt.tmpl")),
		html: htmltemplate.Must(htmltemplate.New(name+".html.tmpl").Funcs(funcs).
			ParseFS(templateFS, "templates/layout.html.tmpl", "templates/"+name+".html.tmpl")),
	}
}

var kinds = map[Kind]kind{
	KindInvitation:            parse("invitation", func() any { return &InvitationData{} }),
	KindMailConnectionTest:    parse("mail_connection_test", func() any { return &TestData{} }),
	KindClaimRequestSubmitted: parse("claim_request_submitted", func() any { return &ClaimRequestSubmittedData{} }),
	KindClaimRequestDecided:   parse("claim_request_decided", func() any { return &ClaimRequestDecidedData{} }),
	KindRotated:               parse("rotated", func() any { return &RotatedData{} }),
	KindRotationFailed:        parse("rotation_failed", func() any { return &RotationFailedData{} }),
	KindDeleted:               parse("deleted", func() any { return &DeletedData{} }),
	KindBrokenBinding:         parse("broken_binding", func() any { return &BrokenBindingData{} }),
	KindDeletedInEntra:        parse("deleted_in_entra", func() any { return &DeletedInEntraData{} }),
	KindHeadsUp:               parse("heads_up", func() any { return &ManagedClientSecretData{} }),
	KindDeletionWarning:       parse("deletion_warning", func() any { return &ManagedClientSecretData{} }),
	KindExpiryWarning:         parse("expiry_warning", func() any { return &UnmanagedClientSecretData{} }),
	KindExpired:               parse("expired", func() any { return &UnmanagedClientSecretData{} }),
}

// render renders an event of kind k, whose data is raw, for one recipient.
func render(k Kind, raw []byte, to string) (mail.Message, error) {
	spec, ok := kinds[k]
	if !ok {
		return mail.Message{}, fmt.Errorf("notification kind %q has no templates", k)
	}
	data := spec.data()
	if err := json.Unmarshal(raw, data); err != nil {
		return mail.Message{}, fmt.Errorf("decode the %s notification: %w", k, err)
	}
	var subject, text, html bytes.Buffer
	if err := spec.subject.Execute(&subject, data); err != nil {
		return mail.Message{}, fmt.Errorf("render the %s subject: %w", k, err)
	}
	if err := spec.text.Execute(&text, data); err != nil {
		return mail.Message{}, fmt.Errorf("render the %s text: %w", k, err)
	}
	if err := spec.html.Execute(&html, data); err != nil {
		return mail.Message{}, fmt.Errorf("render the %s HTML: %w", k, err)
	}
	return mail.Message{
		To:      to,
		Subject: strings.Join(strings.Fields(subject.String()), " "),
		Text:    text.String(),
		HTML:    html.String(),
	}, nil
}
