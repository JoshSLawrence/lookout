package httpapi_test

import (
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/mail"
)

// mailSecret stands in for the Mail connection's client secret. No
// response or log line may contain it.
const mailSecret = "canary-8e41-mail-connection-client-secret"

func mailSettings(secret *string) api.SetMailConnectionRequest {
	return api.SetMailConnectionRequest{
		TenantId:      uuid.MustParse("11111111-1111-4111-8111-111111111111"),
		ClientId:      uuid.MustParse("22222222-2222-4222-8222-222222222222"),
		SenderMailbox: "lookout@contoso.example",
		ClientSecret:  secret,
	}
}

// noSecretIn fails the test if the client secret is in any of texts.
func noSecretIn(t *testing.T, what string, texts ...string) {
	t.Helper()
	for _, s := range texts {
		if strings.Contains(s, mailSecret) {
			t.Errorf("%s contains the client secret:\n%s", what, s)
		}
	}
}

func (h *harness) deliveries(b *browser, slug string) []api.NotificationDelivery {
	h.t.Helper()
	res := h.get(b.Client, "/api/v1/orgs/"+slug+"/notification-deliveries")
	wantStatus(h.t, res, http.StatusOK)
	noSecretIn(h.t, "the delivery log", string(res.Body))
	return decode[api.NotificationDeliveryList](h.t, res).Deliveries
}

func TestMailConnection(t *testing.T) {
	parallel(t)
	h := newHarness(t, harnessOptions{})
	avery := h.signedIn("operator")
	org := h.createOrg(avery, "Contoso", "contoso")
	const path = "/api/v1/orgs/contoso/mail-connection"

	wantError(t, h.get(avery.Client, path), http.StatusNotFound, "mail_connection_not_configured")
	wantError(t, h.call(avery, http.MethodPost, path+"/test", api.SendTestEmailRequest{To: "avery@contoso.example"}),
		http.StatusNotFound, "mail_connection_not_configured")
	wantError(t, h.call(avery, http.MethodPut, path, mailSettings(nil)), http.StatusBadRequest, "client_secret_required")
	bad := mailSettings(ptr(mailSecret))
	bad.SenderMailbox = "Lookout <lookout@contoso.example>"
	wantError(t, h.call(avery, http.MethodPut, path, bad), http.StatusBadRequest, "invalid_sender_mailbox")

	res := h.call(avery, http.MethodPut, path, mailSettings(ptr(mailSecret)))
	wantStatus(t, res, http.StatusOK)
	noSecretIn(t, "the PUT response", string(res.Body))
	created := decode[api.MailConnection](t, res)
	if created.SenderMailbox != "lookout@contoso.example" || created.UpdatedBy.Id != avery.accountID {
		t.Errorf("created %+v", created)
	}

	res = h.get(avery.Client, path)
	wantStatus(t, res, http.StatusOK)
	noSecretIn(t, "the GET response", string(res.Body))
	if strings.Contains(string(res.Body), "clientSecret\"") {
		t.Errorf("GET returns a clientSecret field: %s", res.Body)
	}

	// Changing the sender without a client secret keeps the stored one.
	changed := mailSettings(nil)
	changed.SenderMailbox = "alerts@contoso.example"
	res = h.call(avery, http.MethodPut, path, changed)
	wantStatus(t, res, http.StatusOK)
	if got := decode[api.MailConnection](t, res); got.SenderMailbox != "alerts@contoso.example" || !got.ClientSecretSetAt.Equal(created.ClientSecretSetAt) {
		t.Errorf("after changing the sender: %+v", got)
	}

	res = h.call(avery, http.MethodPost, path+"/test", api.SendTestEmailRequest{To: "avery@contoso.example"})
	wantStatus(t, res, http.StatusOK)
	dl := decode[api.NotificationDelivery](t, res)
	if dl.Status != api.NotificationDeliveryStatusSent || dl.EventKind != api.NotificationDeliveryEventKindMailConnectionTest || dl.Recipient != "avery@contoso.example" || dl.SentAt == nil {
		t.Errorf("test delivery = %+v", dl)
	}
	if dl.Reason == nil || *dl.Reason != api.NotificationDeliveryReasonTest {
		t.Errorf("test delivery's reason = %v, want test", dl.Reason)
	}
	sent := h.mail.Sent()
	if len(sent) != 1 || sent[0].Message.To != "avery@contoso.example" || sent[0].Connection.Sender != "alerts@contoso.example" {
		t.Fatalf("sent %+v", sent)
	}
	if sent[0].Connection.ClientSecret.Reveal() != mailSecret {
		t.Error("the Mailer didn't get the stored client secret")
	}
	if !strings.Contains(flatText(sent[0].Message.Text), "Avery Operator sent it") {
		t.Errorf("test email text = %q", sent[0].Message.Text)
	}

	// A failed test email answers 200 with the reason, and is logged.
	h.mail.SetFail(func(mail.Connection, mail.Message) error {
		return mail.Permanent(errors.New("sendMail as alerts@contoso.example answered HTTP 403 (ErrorAccessDenied: Access is denied.)"))
	})
	res = h.call(avery, http.MethodPost, path+"/test", api.SendTestEmailRequest{To: "avery@contoso.example"})
	wantStatus(t, res, http.StatusOK)
	if dl := decode[api.NotificationDelivery](t, res); dl.Status != api.NotificationDeliveryStatusFailed || dl.LastError == nil || !strings.Contains(*dl.LastError, "ErrorAccessDenied") {
		t.Errorf("failed test delivery = %+v", dl)
	}
	wantError(t, h.call(avery, http.MethodPost, path+"/test", api.SendTestEmailRequest{To: "not an address"}), http.StatusBadRequest, "invalid_email")

	log := h.deliveries(avery, "contoso")
	if len(log) != 2 || log[0].Status != api.NotificationDeliveryStatusFailed || log[1].Status != api.NotificationDeliveryStatusSent {
		t.Errorf("delivery log = %+v", log)
	}

	// Each Organization can send 5 test emails a minute.
	h.mail.SetFail(nil)
	for range 3 {
		wantStatus(t, h.call(avery, http.MethodPost, path+"/test", api.SendTestEmailRequest{To: "avery@contoso.example"}), http.StatusOK)
	}
	limited := h.call(avery, http.MethodPost, path+"/test", api.SendTestEmailRequest{To: "avery@contoso.example"})
	wantError(t, limited, http.StatusTooManyRequests, "test_email_rate_limited")
	if limited.Header.Get("Retry-After") != "60" {
		t.Errorf("Retry-After = %q, want 60", limited.Header.Get("Retry-After"))
	}

	if got, want := h.auditActions(org.Id), []string{"organization.created", "mail_connection.created", "mail_connection.updated"}; !slices.Equal(got, want) {
		t.Errorf("audit = %v, want %v", got, want)
	}
	audit := h.get(avery.Client, "/api/v1/orgs/contoso/audit")
	wantStatus(t, audit, http.StatusOK)
	noSecretIn(t, "the audit log", string(audit.Body))
	noSecretIn(t, "the API's log", h.logs.String())
}

func TestOnlyOrganizationAdminsUseTheMailConnection(t *testing.T) {
	parallel(t)
	h := newHarness(t, harnessOptions{})
	avery := h.signedIn("operator")
	h.createOrg(avery, "Contoso", "contoso")
	wantStatus(t, h.call(avery, http.MethodPut, "/api/v1/orgs/contoso/mail-connection", mailSettings(ptr(mailSecret))), http.StatusOK)
	blake := h.join(avery, "contoso", "member")

	for _, c := range []struct {
		method, path string
		body         any
	}{
		{http.MethodGet, "/api/v1/orgs/contoso/mail-connection", nil},
		{http.MethodPut, "/api/v1/orgs/contoso/mail-connection", mailSettings(ptr("another-value"))},
		{http.MethodPost, "/api/v1/orgs/contoso/mail-connection/test", api.SendTestEmailRequest{To: "blake@contoso.example"}},
		{http.MethodGet, "/api/v1/orgs/contoso/notification-deliveries", nil},
	} {
		res := h.call(blake, c.method, c.path, c.body)
		wantError(t, res, http.StatusForbidden, "organization_admin_required")
		noSecretIn(t, c.method+" "+c.path, string(res.Body))
	}
}

func TestInvitationsAreEmailed(t *testing.T) {
	parallel(t)
	h := newHarness(t, harnessOptions{})
	avery := h.signedIn("operator")
	h.createOrg(avery, "Contoso", "contoso")

	// Without a Mail connection, the email fails and the log says why.
	h.invite(avery, "contoso", "erin@contoso.example")
	h.deliverAll()
	log := h.deliveries(avery, "contoso")
	if len(log) != 1 || log[0].EventKind != api.NotificationDeliveryEventKindInvitation || log[0].Status != api.NotificationDeliveryStatusFailed ||
		log[0].LastError == nil || !strings.Contains(*log[0].LastError, "no Mail connection") {
		t.Errorf("delivery log = %+v", log)
	}

	wantStatus(t, h.call(avery, http.MethodPut, "/api/v1/orgs/contoso/mail-connection", mailSettings(ptr(mailSecret))), http.StatusOK)
	inv := h.invite(avery, "contoso", "Dana@Fabrikam.example")
	h.deliverAll()
	sent := h.mail.Sent()
	if len(sent) != 1 {
		t.Fatalf("sent %d emails, want the Invitation", len(sent))
	}
	m := sent[0].Message
	if m.To != "Dana@Fabrikam.example" || m.Subject != "You're invited to join Contoso on Lookout" {
		t.Errorf("To %q, Subject %q", m.To, m.Subject)
	}
	for _, body := range []string{m.Text, m.HTML} {
		if !strings.Contains(body, h.base+"/account") || !strings.Contains(body, "Avery Operator") {
			t.Errorf("the email lacks the Account page link or the inviter:\n%s", body)
		}
	}

	// Resending emails it again; delivering again sends nothing new.
	wantStatus(t, h.call(avery, http.MethodPost, "/api/v1/orgs/contoso/invitations/"+inv.Id.String()+"/resend", nil), http.StatusOK)
	h.deliverAll()
	h.deliverAll()
	if n := len(h.mail.Sent()); n != 2 {
		t.Errorf("sent %d emails after a resend, want 2", n)
	}
	log = h.deliveries(avery, "contoso")
	if len(log) != 3 || log[0].Status != api.NotificationDeliveryStatusSent || log[0].Recipient != "Dana@Fabrikam.example" {
		t.Errorf("delivery log = %+v", log)
	}
	noSecretIn(t, "the API's log", h.logs.String())
}
