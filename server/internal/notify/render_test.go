package notify

import (
	"encoding/json"
	"fmt"
	"html"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/JoshSLawrence/lookout-v3/server/internal/mail"
)

// TestLifecycleTemplates renders each scheduled event's email: each names
// the app registration and the client secret by display name, key ID and
// hint, says when it expires and what happens next, links to the app
// registration's page, and escapes what Entra or people chose in HTML. The
// HTML's eyebrow pill says the status in its tone, from render's clock, and
// its lede puts the app registration's name and the date in bold.
func TestLifecycleTemplates(t *testing.T) {
	expires := time.Date(2026, 12, 2, 9, 30, 0, 0, time.UTC)
	rotates := expires.Add(-9 * 24 * time.Hour)
	const url = "https://lookout.contoso.example/o/contoso/app-registrations/0b7c6d4e-2f1a-4c3b-9d8e-7f6a5b4c3d2e"
	managed := ManagedClientSecretData{
		OrganizationName: "Contoso", TeamName: "Payments", AppRegistrationName: "Payroll <API>",
		VaultURI: "https://contoso-payments.vault.azure.net/", KeyVaultSecretName: "payroll-client-secret",
		KeyID: "5f0c1d2e-3a4b-4c5d-8e9f-0a1b2c3d4e5f", DisplayName: "payroll-prod", Hint: "Ab1",
		ExpiresAt: expires, AppRegistrationURL: url,
	}
	headsUp := managed
	headsUp.RotatesAt = &rotates
	unmanaged := UnmanagedClientSecretData{
		OrganizationName: "Contoso", AppRegistrationName: "Payroll <API>", TeamName: "Payments",
		KeyID: "5f0c1d2e-3a4b-4c5d-8e9f-0a1b2c3d4e5f", DisplayName: "payroll-prod", Hint: "Ab1",
		ExpiresAt: expires, AppRegistrationURL: url,
	}
	unclaimed := unmanaged
	unclaimed.TeamName = ""
	expiringSoon := unmanaged
	expiringSoon.ExpiresAt = sampleNow.Add(5 * 24 * time.Hour)
	expired := unmanaged
	expired.ExpiresAt = sampleNow.Add(-2 * time.Hour)

	for _, c := range []struct {
		name    string
		kind    Kind
		data    any
		subject string
		// says are what both parts say. A value in <strong> is bold in
		// the HTML only.
		says []string
		// pill is the eyebrow pill's tone and text.
		pill [2]string
	}{
		{"heads-up", KindHeadsUp, headsUp, "Heads-up: a client secret of Payroll <API> rotates on 23 Nov 2026",
			[]string{"2 Dec 2026, 09:30 UTC", "<strong>23 Nov 2026, 09:30 UTC</strong>", "payroll-client-secret", "superseded"},
			[2]string{"info", "Rotates on 23 Nov 2026"}},
		{"heads-up soon", KindHeadsUp, managed, "Heads-up: a client secret of Payroll <API> rotates soon",
			[]string{"2 Dec 2026, 09:30 UTC", "payroll-client-secret", "superseded"},
			[2]string{"info", "Rotates soon"}},
		{"deletion warning", KindDeletionWarning, managed, "Deletion warning: a superseded client secret of Payroll <API> is deleted on 2 Dec 2026",
			[]string{"<strong>2 Dec 2026, 09:30 UTC</strong>", "cleanup deletes it", "payroll-client-secret"},
			[2]string{"warning", "Deletes on 2 Dec 2026"}},
		{"expiry warning", KindExpiryWarning, unmanaged, "Expiry warning: a client secret of Payroll <API> expires on 2 Dec 2026",
			[]string{"<strong>2 Dec 2026, 09:30 UTC</strong>", "unmanaged", "A Team owner of"},
			[2]string{"warning", "Expires in 16 days"}},
		{"expiry warning unclaimed", KindExpiryWarning, unclaimed, "Expiry warning: a client secret of Payroll <API> expires on 2 Dec 2026",
			[]string{"<strong>2 Dec 2026, 09:30 UTC</strong>", "unmanaged", "is unclaimed"},
			[2]string{"warning", "Expires in 16 days"}},
		{"expiry warning under 7 days", KindExpiryWarning, expiringSoon, "Expiry warning: a client secret of Payroll <API> expires on 21 Nov 2026",
			[]string{"<strong>21 Nov 2026, 09:46 UTC</strong>", "unmanaged", "A Team owner of"},
			[2]string{"danger", "Expires in 5 days"}},
		{"expired", KindExpired, expired, "Expired: a client secret of Payroll <API>",
			[]string{"<strong>16 Nov 2026, 07:46 UTC</strong>", "never deletes unmanaged client secrets"},
			[2]string{"danger", "Expired"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			raw, err := json.Marshal(c.data)
			if err != nil {
				t.Fatal(err)
			}
			msg, err := render(c.kind, raw, "blake@contoso.example", Reason{}, sendContext{}, sampleNow)
			if err != nil {
				t.Fatal(err)
			}
			if msg.Subject != c.subject {
				t.Errorf("subject = %q, want %q", msg.Subject, c.subject)
			}
			for _, want := range append([]string{"payroll-prod", "5f0c1d2e-3a4b-4c5d-8e9f-0a1b2c3d4e5f", "Ab1", url}, c.says...) {
				if text := strings.TrimSuffix(strings.TrimPrefix(want, "<strong>"), "</strong>"); !strings.Contains(flatText(msg.Text), text) {
					t.Errorf("text doesn't say %q:\n%s", text, msg.Text)
				}
				if !strings.Contains(msg.HTML, want) {
					t.Errorf("HTML doesn't say %q:\n%s", want, msg.HTML)
				}
			}
			tone, text := c.pill[0], c.pill[1]
			if !strings.Contains(msg.HTML, `<td class="lo-pill-`+tone+`"`) || !strings.Contains(msg.HTML, `>`+text+`</td>`) {
				t.Errorf("HTML has no %s pill %q:\n%s", tone, text, msg.HTML)
			}
			// The title names the app registration, and the lede doesn't
			// again (TestLedesDontRepeatTheEyebrow).
			if !strings.Contains(msg.Text, "Payroll <API>") || strings.Contains(msg.HTML, "Payroll <API>") || !regexp.MustCompile(`<h1[^>]*>[^<]*Payroll &lt;API&gt;[^<]*</h1>`).MatchString(msg.HTML) {
				t.Errorf("the app registration's name isn't escaped, in the title, in HTML only:\n%s", msg.HTML)
			}
			if strings.Contains(msg.HTML, "<code") {
				t.Errorf("HTML has a <code> element: IDs belong in the definition table:\n%s", msg.HTML)
			}
		})
	}
}

// TestSelfRotationFailedPreheader: Self-rotation failed's subject names the
// connection, and its preheader gives a short verdict, then the connection
// as its eyebrow frames it, then what the deadline means and what
// happened, so the verdict and the name fit a desktop list's preview.
func TestSelfRotationFailedPreheader(t *testing.T) {
	const (
		then    = " · Then the connection stops working: "
		failed  = "Lookout couldn’t rotate its client secret and still uses the one it has."
		stuck   = "Lookout couldn’t finish rotating its client secret or remove the new one, and still uses the one it has."
		stopped = " · The connection stopped working on %s: its client secret expired and Lookout couldn’t "
	)
	later, today, past := sampleNow.Add(16*24*time.Hour), sampleNow.Add(6*time.Hour), sampleNow.Add(-2*24*time.Hour)
	for _, c := range []struct {
		name    string
		expires *time.Time
		stuck   bool
		// verdict comes before the connection, and rest after it.
		verdict, rest string
	}{
		{"expires", &later, false, "Fix before 2 Dec 2026", then + failed},
		{"expires today", &today, false, "Fix before 16 Nov 2026, 15:46 UTC", then + failed},
		{"expiry unknown", nil, false, "Fix it; Lookout keeps trying", " · " + failed},
		{"expired", &past, false, "Fix now", fmt.Sprintf(stopped, "14 Nov 2026") + "rotate it."},
		{"expires this instant", &sampleNow, false, "Fix now", fmt.Sprintf(stopped, "16 Nov 2026") + "rotate it."},
		{"stuck", &later, true, "Fix before 2 Dec 2026", then + stuck},
		{"stuck, expiry unknown", nil, true, "Fix it; Lookout can’t rotate until you do", " · " + stuck},
		{"stuck, expired", &past, true, "Fix now", fmt.Sprintf(stopped, "14 Nov 2026") + "finish rotating it or remove the new one."},
	} {
		t.Run(c.name, func(t *testing.T) {
			for connection, context := range map[string]string{
				"the Key Vault connection Vault writer": "Key Vault connection · Vault writer",
				"the Entra connection of Contoso":       "Entra connection · Contoso",
				"the Mail connection":                   "Mail connection",
			} {
				raw, err := json.Marshal(ConnectionRotationFailedData{
					ConnectionData: ConnectionData{OrganizationName: "Contoso", Connection: connection},
					Failures:       2, Error: "x", CurrentExpiresAt: c.expires, Stuck: c.stuck,
				})
				if err != nil {
					t.Fatal(err)
				}
				msg, err := render(KindConnectionRotationFailed, raw, "blake@contoso.example", Reason{}, sendContext{}, sampleNow)
				if err != nil {
					t.Fatal(err)
				}
				if want := "Self-rotation failed: " + connection; msg.Subject != want {
					t.Errorf("subject %q, want %q", msg.Subject, want)
				}
				pre := c.verdict + " · " + context + c.rest
				if want := `line-height:1px;">` + pre + string(preheaderFill); !strings.Contains(msg.HTML, want) {
					t.Errorf("no preheader %q:\n%s", pre, msg.HTML)
				}
			}
		})
	}
}

// TestConnectionFamilyFrame: every email about a connection frames it the
// same way, as an eyebrow's context: "Entra connection · Contoso", "Key
// Vault connection · Vault writer" or "Mail connection", as a Team's email
// says "Payments Team · Payroll API".
func TestConnectionFamilyFrame(t *testing.T) {
	families := []Kind{KindConnectionRotated, KindConnectionRotationFailed, KindConnectionExpiryWarning, KindConnectionExpiryUnknown, KindCheckFailing, KindCheckRecovered}
	frame := regexp.MustCompile(`^(Entra connection · Contoso|Key Vault connection · Vault writer|Mail connection|Registered vault · .+)$`)
	seen := map[Kind]bool{}
	for _, s := range samples() {
		if !slices.Contains(families, s.kind) {
			continue
		}
		seen[s.kind] = true
		msg := renderSample(t, s)
		eb := eyebrowPattern.FindStringSubmatch(msg.HTML)
		if eb == nil {
			t.Fatalf("%s has no eyebrow", s.name)
		}
		if context := html.UnescapeString(eb[2]); !frame.MatchString(context) {
			t.Errorf("%s frames its connection as %q", s.name, context)
		}
	}
	for _, k := range families {
		if !seen[k] {
			t.Errorf("no sample of %s", k)
		}
	}
	// One recorded with another name still says it in two parts.
	for connection, want := range map[string]string{
		"the Key Vault connection of Payments": "Key Vault connection · of Payments",
		"the Entra connection of Fabrikam":     "Entra connection · Fabrikam",
		"the Mail connection":                  "Mail connection",
		"something else":                       "something else",
	} {
		if got := (ConnectionData{Connection: connection}).Context(); got != want {
			t.Errorf("%q: context %q, want %q", connection, got, want)
		}
	}
}

// TestSelfRotationFailedLede: Self-rotation failed's lede says what's true
// now: until when the client secret keeps working and to fix it before
// then; that the connection has stopped working once it has expired,
// whose table then says Expired; and that a stuck rotation couldn’t
// finish, and counts no attempts, since it makes none. Its only closing
// line is that Lookout keeps trying, or, stuck, that it finishes the
// rotation once it can write to the app registration again.
func TestSelfRotationFailedLede(t *testing.T) {
	for _, c := range []struct {
		sample    string
		says, not []string
	}{
		{"connection_rotation_failed", []string{
			"Lookout couldn’t rotate its client secret: 2 attempts in a row have failed. The client secret it uses keeps working until <strong>18 Nov 2026, 09:46 UTC</strong>; fix this before then.",
			">Current client secret expires</th>",
		}, []string{"Fix this before", ">Expired</th>"}},
		{"connection_rotation_failed_expired", []string{
			"Lookout couldn’t rotate its client secret, and the one it uses expired on <strong>16 Nov 2026, 07:46 UTC</strong>, so the connection has stopped working. Fix this now.",
			">Expired</th>",
		}, []string{"keeps working", "Fix this before", ">Current client secret expires</th>"}},
		{"connection_rotation_failed_expiry_unknown", []string{
			"Lookout couldn’t rotate its client secret: 5 attempts in a row have failed. Lookout still uses the client secret it has.",
		}, []string{"Fix this before", "keeps working until"}},
		{"connection_rotation_failed_once", []string{
			"Lookout couldn’t rotate its client secret. The client secret it uses keeps working until <strong>",
		}, []string{"attempts in a row", "Fix this before"}},
		{"connection_rotation_failed_stuck", []string{
			"Lookout couldn’t finish rotating its client secret or remove the new one. The client secret it uses keeps working until <strong>",
			"; fix this before then.",
			">Failing</td>",
		}, []string{"Fix this before", "attempt", "keeps trying", "can’t rotate it until you do"}},
	} {
		var msg mail.Message
		for _, s := range samples() {
			if s.name == c.sample {
				msg = renderSample(t, s)
			}
		}
		if msg.HTML == "" {
			t.Fatalf("no sample %s", c.sample)
		}
		for _, want := range c.says {
			if !strings.Contains(msg.HTML, want) {
				t.Errorf("%s doesn't say %q", c.sample, want)
			}
			if plain := tagPattern.ReplaceAllString(want, ""); !strings.HasPrefix(plain, ">") && !strings.Contains(flatText(msg.Text), plain) {
				t.Errorf("%s's text doesn't say %q", c.sample, plain)
			}
		}
		for _, never := range c.not {
			if strings.Contains(msg.HTML, never) || strings.Contains(msg.Text, never) {
				t.Errorf("%s says %q", c.sample, never)
			}
		}
		// Stuck, Lookout makes no attempts until it may write to the app
		// registration again, then finishes the rotation on its next run.
		closing := "Lookout keeps trying."
		if strings.HasSuffix(c.sample, "_stuck") {
			closing = "Once it can write there again, Lookout finishes the rotation on its own."
		}
		if !strings.Contains(msg.HTML, `<p class="lo-fg" style="margin:0 0 16px;font-size:15px;line-height:22px;color:`+lightHex("fg")+`;">`+closing+`</p>`) {
			t.Errorf("%s doesn't close with %q alone", c.sample, closing)
		}
		if !strings.Contains(msg.Text, "\n\n"+closing+"\n") {
			t.Errorf("%s's text doesn't close with %q", c.sample, closing)
		}
	}
}

// TestRotationFailedSaysWhy: Rotation failed says which rule made the
// binding failing: FailingAfter failures in a row, or a failure once its
// current client secret expires within three days.
func TestRotationFailedSaysWhy(t *testing.T) {
	soon, later, past := sampleNow.Add(2*24*time.Hour), sampleNow.Add(20*24*time.Hour), sampleNow.Add(-2*24*time.Hour)
	const byExpiry = "and the current client secret expires within"
	for _, c := range []struct {
		name     string
		failures int
		expires  *time.Time
		says     string
		byExpiry bool
	}{
		{"once, near expiry", 1, &soon, "it has failed once, " + byExpiry, true},
		{"three times, near expiry", 3, &soon, "3 attempts in a row have failed, " + byExpiry, true},
		{"five times", FailingAfter, &later, "5 attempts in a row have failed, so the Rotation binding is now failing.", false},
		{"five times, near expiry", FailingAfter, &soon, "5 attempts in a row have failed, so the Rotation binding is now failing.", false},
		{"five times, expiry unknown", FailingAfter, nil, "5 attempts in a row have failed, so the Rotation binding is now failing.", false},
		// Once the current client secret has expired, it's no longer about to.
		{"once, expired", 1, &past, "it has failed once, so the Rotation binding is now failing. The current client secret expired on", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			raw, err := json.Marshal(RotationFailedData{
				OrganizationName: "Contoso", TeamName: "Payments", AppRegistrationName: "Payroll API",
				VaultURI: "https://contoso-payments.vault.azure.net/", KeyVaultSecretName: "payroll-client-secret",
				Failures: c.failures, Error: "x", CurrentExpiresAt: c.expires,
			})
			if err != nil {
				t.Fatal(err)
			}
			msg, err := render(KindRotationFailed, raw, "blake@contoso.example", Reason{}, sendContext{}, sampleNow)
			if err != nil {
				t.Fatal(err)
			}
			text := strings.Join(strings.Fields(msg.Text), " ")
			for part, s := range map[string]string{"text": text, "HTML": msg.HTML} {
				if !strings.Contains(s, c.says) {
					t.Errorf("%s doesn't say %q:\n%s", part, c.says, s)
				}
				if strings.Contains(s, byExpiry) != c.byExpiry {
					t.Errorf("%s says %q: %v, want %v", part, byExpiry, !c.byExpiry, c.byExpiry)
				}
				// An expired one says so, in the lede and the table, and to fix it now.
				gone := c.expires != nil && !c.expires.After(sampleNow)
				for _, w := range []string{"Fix this now.", "Current client secret expired"} {
					if strings.Contains(s, w) != gone {
						t.Errorf("%s says %q: %v, want %v", part, w, !gone, gone)
					}
				}
			}
		})
	}
}

// TestHealthTemplates renders the emails about a Rotation binding or a
// connection that needs someone: each says its status in a pill of its
// tone, puts the error or the reason in a callout that keeps its line
// breaks, labels its link in the text part, and escapes what Entra or
// people chose in HTML.
func TestHealthTemplates(t *testing.T) {
	const appURL = "https://lookout.contoso.example/o/contoso/app-registrations/0b7c6d4e-2f1a-4c3b-9d8e-7f6a5b4c3d2e"
	const settingsURL = "https://lookout.contoso.example/o/contoso/mail"
	const vaultURI = "https://contoso-payments.vault.azure.net/"
	soon := sampleNow.Add(2 * 24 * time.Hour)
	const multiline = "First <line>\n\nThird line & more"
	failed := RotationFailedData{
		OrganizationName: "Contoso", TeamName: "Payments", AppRegistrationName: "Payroll <API>",
		VaultURI: vaultURI, KeyVaultSecretName: "payroll-client-secret",
		Failures: 3, Error: multiline, CurrentExpiresAt: &soon, AppRegistrationURL: appURL,
	}
	// Failing at its first failure, as a binding is once its current
	// client secret expires within three days.
	once := failed
	once.Failures, once.CurrentExpiresAt = 1, &soon
	conn := ConnectionData{
		OrganizationName: "Contoso", Connection: "the Mail connection", AppRegistrationName: "Payroll <API>", SettingsURL: settingsURL,
	}
	expired := ConnectionExpiryWarningData{ConnectionData: conn, ExpiresAt: sampleNow.Add(-time.Hour), Expired: true, Reason: multiline}
	appLink := "Open the app registration:\n" + appURL
	settingsLink := "Open the connection’s settings:\n" + settingsURL

	for _, c := range []struct {
		name string
		kind Kind
		data any
		// says are what both parts say.
		says []string
		// pill is the eyebrow pill's tone and text.
		pill [2]string
		// callout is the callout's tone, or "" for none.
		callout string
		// link is the text part's labelled link.
		link string
	}{
		{"rotation failed", KindRotationFailed, failed, []string{"3 attempts in a row", "payroll-client-secret", "18 Nov 2026, 09:46 UTC"},
			[2]string{"danger", "Failing · 3 attempts"}, "danger", appLink},
		{"rotation failed once", KindRotationFailed, once, []string{"failed once"},
			[2]string{"danger", "Failing · 1 attempt"}, "danger", appLink},
		{"broken binding", KindBrokenBinding, BrokenBindingData{
			OrganizationName: "Contoso", TeamName: "Payments", AppRegistrationName: "Payroll <API>",
			VaultURI: vaultURI, KeyVaultSecretName: "payroll-client-secret", MissingKeyID: sampleKeyID, AppRegistrationURL: appURL,
		}, []string{sampleKeyID, "repairs it"}, [2]string{"danger", "Broken"}, "", appLink},
		{"deleted in Entra", KindDeletedInEntra, DeletedInEntraData{
			OrganizationName: "Contoso", TeamName: "Payments", AppRegistrationName: "Payroll <API>",
			Bindings:  []string{"payroll-client-secret in " + vaultURI},
			RestoreBy: sampleNow.Add(30 * 24 * time.Hour), AppRegistrationURL: appURL,
		}, []string{"payroll-client-secret", vaultURI, "16 Dec 2026, 09:46 UTC"},
			[2]string{"danger", "Deleted in Entra · bindings paused"}, "", appLink},
		{"connection rotated", KindConnectionRotated, ConnectionRotatedData{
			ConnectionData: conn, NewKeyID: sampleKeyID, ExpiresAt: sampleNow.Add(180 * 24 * time.Hour),
		}, []string{sampleKeyID, "the Mail connection"}, [2]string{"success", "Rotated"}, "", settingsLink},
		{"connection rotation failed", KindConnectionRotationFailed, ConnectionRotationFailedData{
			ConnectionData: conn, Failures: 2, Error: multiline, CurrentExpiresAt: &soon,
		}, []string{"2 attempts in a row", "18 Nov 2026, 09:46 UTC"}, [2]string{"danger", "Failing · 2 attempts"}, "danger", settingsLink},
		{"connection expiry warning", KindConnectionExpiryWarning, ConnectionExpiryWarningData{
			ConnectionData: conn, ExpiresAt: soon, Reason: multiline,
		}, []string{"18 Nov 2026, 09:46 UTC"}, [2]string{"danger", "Expires in 2 days"}, "danger", settingsLink},
		{"connection expired", KindConnectionExpiryWarning, expired, []string{"expired"},
			[2]string{"danger", "Expired"}, "danger", settingsLink},
		{"connection expiry unknown", KindConnectionExpiryUnknown, ConnectionExpiryUnknownData{ConnectionData: conn, Reason: multiline},
			[]string{"the Mail connection"}, [2]string{"warning", "Expiry unknown"}, "warning", settingsLink},
	} {
		t.Run(c.name, func(t *testing.T) {
			raw, err := json.Marshal(c.data)
			if err != nil {
				t.Fatal(err)
			}
			msg, err := render(c.kind, raw, "blake@contoso.example", Reason{}, sendContext{}, sampleNow)
			if err != nil {
				t.Fatal(err)
			}
			for _, want := range c.says {
				if !strings.Contains(flatText(msg.Text), want) {
					t.Errorf("text doesn't say %q:\n%s", want, msg.Text)
				}
				if !strings.Contains(msg.HTML, want) {
					t.Errorf("HTML doesn't say %q:\n%s", want, msg.HTML)
				}
			}
			tone, text := c.pill[0], c.pill[1]
			if !strings.Contains(msg.HTML, `<td class="lo-pill-`+tone+`"`) || !strings.Contains(msg.HTML, `>`+text+`</td>`) {
				t.Errorf("HTML has no %s pill %q:\n%s", tone, text, msg.HTML)
			}
			if c.callout != "" {
				if !strings.Contains(msg.HTML, `<td class="lo-callout-`+c.callout+`"`) ||
					!strings.Contains(msg.HTML, "First &lt;line&gt;<br><br>Third line &amp; more") {
					t.Errorf("HTML has no %s callout that keeps the line breaks:\n%s", c.callout, msg.HTML)
				}
				if !strings.Contains(msg.Text, multiline) {
					t.Errorf("text doesn't keep the line breaks:\n%s", msg.Text)
				}
			}
			if !strings.Contains(msg.Text, c.link) {
				t.Errorf("text doesn't label its link %q:\n%s", c.link, msg.Text)
			}
			// A lede doesn't repeat what the eyebrow and table say
			// (TestLedesDontRepeatTheEyebrow), so a binding's app
			// registration is in its title, and a connection's in its table.
			named := regexp.MustCompile(`<h1[^>]*>[^<]*Payroll &lt;API&gt;[^<]*</h1>`)
			if strings.HasPrefix(string(c.kind), "connection_") {
				named = regexp.MustCompile(`>Payroll &lt;API&gt;</td>`)
			}
			if !strings.Contains(msg.Text, "Payroll <API>") || strings.Contains(msg.HTML, "Payroll <API>") || !named.MatchString(msg.HTML) {
				t.Errorf("the app registration's name isn't escaped, as %s, in HTML only:\n%s", named, msg.HTML)
			}
			if strings.Contains(msg.HTML, "<code") || strings.Contains(msg.HTML, "border-left:3px") {
				t.Errorf("HTML has a <code> element or a quote bar: use the definition table and callouts:\n%s", msg.HTML)
			}
		})
	}
}

// TestRequestTemplates renders the Invitation and the request emails: each
// text part starts with a title line, the HTML's eyebrow pill says the
// status in its tone, and what people typed is in a neutral callout that
// keeps its line breaks, escaped.
func TestRequestTemplates(t *testing.T) {
	const multiline = "First <b>line</b>\n\nThird line & more"
	const escaped = "First &lt;b&gt;line&lt;/b&gt;<br><br>Third line &amp; more"
	submitted := ClaimRequestSubmittedData{
		OrganizationName: "Contoso", TeamName: "Payments", AppRegistrationName: "Fabrikam <Connector>",
		RequestedBy: "Sam Rivera", Justification: multiline, RequestsURL: "https://lookout.contoso.example/o/contoso/requests",
	}
	approved := ClaimRequestDecidedData{
		OrganizationName: "Contoso", TeamName: "Payments", AppRegistrationName: "Fabrikam <Connector>",
		Approved: true, DecidedBy: "Alex Morgan", AppRegistrationURL: "https://lookout.contoso.example/o/contoso/app-registrations/1",
	}
	denied := approved
	denied.Approved, denied.Reason = false, multiline
	auto := approved
	auto.Approved, auto.Automatic, auto.DecidedBy, auto.Reason = false, true, "Lookout", "The Ledger Team claimed this app registration."
	membership := MembershipRequestSubmittedData{
		OrganizationName: "Contoso", TeamName: "Payments", RequestedBy: "Sam Rivera", Message: multiline,
		RequestsURL: "https://lookout.contoso.example/o/contoso/requests?kind=membership",
	}
	membershipDenied := MembershipRequestDecidedData{
		OrganizationName: "Contoso", TeamName: "Payments", DecidedBy: "Alex Morgan", Reason: multiline,
		TeamURL: "https://lookout.contoso.example/o/contoso/teams/1",
	}

	for _, c := range []struct {
		name string
		kind Kind
		data any
		// title is the text part's title, the HTML's.
		title string
		// pill is the eyebrow pill's tone and text.
		pill [2]string
		// callout is the neutral callout's title, or "" for none.
		callout string
	}{
		{"invitation", KindInvitation, InvitationData{
			OrganizationName: "Contoso", InvitedBy: "Alex Morgan", ExpiresAt: sampleNow.Add(7 * 24 * time.Hour),
			AccountURL: "https://lookout.contoso.example/account",
		}, "You’re invited to join Contoso", [2]string{"accent", "Invitation"}, ""},
		{"claim request submitted", KindClaimRequestSubmitted, submitted, "The Payments Team wants to claim Fabrikam <Connector>",
			[2]string{"accent", "Request pending"}, "Justification"},
		{"claim request approved", KindClaimRequestDecided, approved, "The Payments Team’s claim request for Fabrikam <Connector> was approved",
			[2]string{"success", "Approved"}, ""},
		{"claim request denied", KindClaimRequestDecided, denied, "The Payments Team’s claim request for Fabrikam <Connector> was denied",
			[2]string{"neutral", "Denied"}, "Reason"},
		{"claim request denied automatically", KindClaimRequestDecided, auto, "The Payments Team’s claim request for Fabrikam <Connector> was denied",
			[2]string{"neutral", "Denied"}, "Reason"},
		{"membership request submitted", KindMembershipRequestSubmitted, membership, "Sam Rivera asks to join the Payments Team",
			[2]string{"accent", "Request pending"}, "Message"},
		{"membership request denied", KindMembershipRequestDecided, membershipDenied, "Your request to join the Payments Team was denied",
			[2]string{"neutral", "Denied"}, "Reason"},
	} {
		t.Run(c.name, func(t *testing.T) {
			raw, err := json.Marshal(c.data)
			if err != nil {
				t.Fatal(err)
			}
			msg, err := render(c.kind, raw, "dana@fabrikam.example", Reason{}, sendContext{}, sampleNow)
			if err != nil {
				t.Fatal(err)
			}
			if got := textTitle(msg.Text); got != c.title {
				t.Errorf("the text's title is %q, want %q", got, c.title)
			}
			tone, text := c.pill[0], c.pill[1]
			if !strings.Contains(msg.HTML, `<td class="lo-pill-`+tone+`"`) || !strings.Contains(msg.HTML, `>`+text+`</td>`) {
				t.Errorf("HTML has no %s pill %q:\n%s", tone, text, msg.HTML)
			}
			hasCallout := strings.Contains(msg.HTML, `<td class="lo-callout-neutral"`)
			if hasCallout != (c.callout != "") || (c.callout != "" && !strings.Contains(msg.HTML, `font-weight:600;">`+c.callout+`</p>`)) {
				t.Errorf("HTML's neutral callout: %v, want %q:\n%s", hasCallout, c.callout, msg.HTML)
			}
			if strings.Contains(msg.HTML, "<b>") || strings.Contains(msg.HTML, "<Connector>") {
				t.Errorf("what people or Entra chose isn't escaped in HTML:\n%s", msg.HTML)
			}
			if c.callout != "" && c.name != "claim request denied automatically" && !strings.Contains(msg.HTML, escaped) {
				t.Errorf("the callout doesn't keep the line breaks, escaped:\n%s", msg.HTML)
			}
			if strings.Contains(msg.HTML, "border-left:3px") {
				t.Errorf("HTML has a quote bar: use a callout:\n%s", msg.HTML)
			}
		})
	}
}

// TestOrphanReportedTemplate renders the one-time email about an orphaned
// client secret left in Entra: it names it by display name, key ID and
// hint, says how to delete it and that Lookout won't email again, and
// escapes what Entra or people chose in HTML.
func TestOrphanReportedTemplate(t *testing.T) {
	created := time.Date(2026, 11, 14, 8, 0, 0, 0, time.UTC)
	expires := created.AddDate(0, 6, 0)
	const url = "https://lookout.contoso.example/o/contoso/app-registrations/0b7c6d4e-2f1a-4c3b-9d8e-7f6a5b4c3d2e"
	for _, connection := range []bool{false, true} {
		raw, err := json.Marshal(OrphanData{
			OrganizationName: "Contoso", AppRegistrationName: "Payroll <API>", AppID: "9a8b7c6d-5e4f-4a3b-8c2d-1e0f9a8b7c6d",
			TeamName: "Payments", KeyID: "5f0c1d2e-3a4b-4c5d-8e9f-0a1b2c3d4e5f", DisplayName: "Lookout: payroll 2026-11-14", Hint: "Ab1",
			CreatedAt: &created, ExpiresAt: &expires, Connection: connection, AppRegistrationURL: url,
		})
		if err != nil {
			t.Fatal(err)
		}
		msg, err := render(KindOrphanReported, raw, "blake@contoso.example", Reason{}, sendContext{}, sampleNow)
		if err != nil {
			t.Fatal(err)
		}
		if msg.Subject != "Orphaned client secret: Payroll <API>" {
			t.Errorf("subject = %q", msg.Subject)
		}
		// The text part is wrapped at 72 columns, and the command continued
		// over lines with a backslash, as a shell reads it.
		text := strings.Join(strings.Fields(strings.ReplaceAll(msg.Text, " \\\n", " ")), " ")
		if !strings.Contains(msg.Text, "  az ad app credential delete \\\n") {
			t.Errorf("connection %v: the text part doesn't continue the command over lines:\n%s", connection, msg.Text)
		}
		for _, want := range []string{
			"Lookout: payroll 2026-11-14", "5f0c1d2e-3a4b-4c5d-8e9f-0a1b2c3d4e5f", "Ab1", "14 Nov 2026, 08:00 UTC", url,
			"az ad app credential delete --id 9a8b7c6d-5e4f-4a3b-8c2d-1e0f9a8b7c6d --key-id 5f0c1d2e-3a4b-4c5d-8e9f-0a1b2c3d4e5f",
			"Report only", "email about this client secret again", "Payments",
		} {
			if !strings.Contains(text, want) || !strings.Contains(msg.HTML, want) {
				t.Errorf("connection %v: the email doesn't say %q:\n%s", connection, want, msg.Text)
			}
		}
		if got := strings.Contains(text, "Lookout connection"); got != connection {
			t.Errorf("connection %v: mentions a Lookout connection: %v", connection, got)
		}
		if strings.Contains(msg.HTML, "Payroll <API>") || !strings.Contains(msg.HTML, "Payroll &lt;API&gt;") {
			t.Errorf("the app registration's name isn't escaped in HTML:\n%s", msg.HTML)
		}
	}
}

// TestManageNotificationsPath: the footer links a recipient reached as a
// member to the Notifications page of the email's Organization, and anyone
// who may not be a member (an invitee, a test email's recipient), or an
// email whose Organization isn't known, to the Account page's list of
// Notifications pages. An extra address, which can't sign in, gets no
// link.
func TestManageNotificationsPath(t *testing.T) {
	for _, tc := range []struct {
		kind   Kind
		reason ReasonKind
		slug   string
		want   string
	}{
		{KindRotated, ReasonTeamMember, "contoso", "/o/contoso/notifications"},
		{KindRotated, ReasonSubscription, "contoso", "/o/contoso/notifications"},
		{KindRotationFailed, ReasonOrganizationAdmin, "contoso", "/o/contoso/notifications"},
		{KindOrganizationDigest, ReasonOrganizationDigest, "fabrikam-labs", "/o/fabrikam-labs/notifications"},
		{KindMembershipRequestDecided, ReasonRequester, "contoso", "/o/contoso/notifications"},
		{KindTeamDigest, ReasonNone, "contoso", "/o/contoso/notifications"},
		// Extra addresses, and their first notices, can't sign in.
		{KindRotated, ReasonTeamRecipient, "contoso", ""},
		{KindTeamDigest, ReasonTeamAddress, "contoso", ""},
		{KindExtraAddressAdded, ReasonTeamAddress, "contoso", ""},
		{KindOrganizationDigest, ReasonOrganizationDigestAddress, "contoso", ""},
		{KindExtraAddressAdded, ReasonOrganizationDigestAddress, "contoso", ""},
		{KindOrganizationDigest, ReasonOrganizationDigestAddress, "", ""},
		{KindMailConnectionTest, ReasonTest, "contoso", "/account#notifications"},
		{KindInvitation, ReasonInvitee, "contoso", "/account#notifications"},
		{KindInvitation, ReasonNone, "contoso", "/account#notifications"},
		{KindRotated, ReasonTeamMember, "", "/account#notifications"},
	} {
		if got := ManageNotificationsPath(tc.kind, tc.reason, tc.slug); got != tc.want {
			t.Errorf("ManageNotificationsPath(%s, %q, %q) = %q, want %q", tc.kind, tc.reason, tc.slug, got, tc.want)
		}
	}
}

// TestCheckTemplates renders the emails about health checks, with what's optional
// in them and without it.
func TestCheckTemplates(t *testing.T) {
	later := sampleNow.Add(2 * 24 * time.Hour)
	says := func(k Kind, d any, want, never []string) {
		t.Helper()
		msg := renderSample(t, sample{"check", k, d})
		for _, s := range want {
			if !strings.Contains(flatText(msg.Text), s) || !strings.Contains(msg.HTML, s) {
				t.Errorf("%s doesn't say %q:\n%s", k, s, msg.Text)
			}
		}
		for _, s := range never {
			if strings.Contains(flatText(msg.Text), s) || strings.Contains(msg.HTML, s) {
				t.Errorf("%s says %q:\n%s", k, s, msg.Text)
			}
		}
	}
	data := CheckData{
		OrganizationName: "Contoso", Kind: "Registered vault", Label: "Vault", Name: "Payments", Object: "the Registered vault Payments", Noun: "the vault",
		Summary: "The summary.", Verdict: "Fix it", Open: "Open the vault’s page",
	}
	failing := CheckFailingData{CheckData: data, Stops: "What stops.", Advice: "What to do about it.", FailingSince: sampleNow}
	never := []string{"Vault URI", "Client ID", "Registered vaults", "Rotation bindings", "Last worked", "last reported", "<no value>", "every"}
	// The lede is what's wrong and what it stops; that Lookout keeps
	// checking is the closing line, after what to do.
	says(KindCheckFailing, failing, []string{"The Registered vault Payments is failing", "The summary. What stops.", "What to do about it.", "16 Nov 2026, 09:46 UTC"}, never)
	if msg := renderSample(t, sample{"check", KindCheckFailing, failing}); !regexp.MustCompile(`(?s)What to do about it\.</p>\s*</td>.*Lookout keeps checking, and emails you once the vault works again\.</p>`).MatchString(msg.HTML) ||
		!strings.Contains(flatText(msg.Text), "What to do about it. Lookout keeps checking, and emails you once the vault works again.") {
		t.Errorf("that Lookout keeps checking isn't the closing line, after what to do:\n%s", msg.Text)
	}
	failing.LastRecoveredAt, failing.Bindings, failing.RotationDue = &later, 1, true
	says(KindCheckFailing, failing, []string{"1 · a rotation is due now", "Last worked", "18 Nov 2026, 09:46 UTC"}, []string{"last reported"})
	recovered := CheckRecoveredData{CheckData: data, FailingSince: sampleNow, RecoveredAt: later}
	recovered.Summary = ""
	// The lede says when, in bold in the HTML, and after how long.
	lede := func(rest string) {
		t.Helper()
		msg := renderSample(t, sample{"check", KindCheckRecovered, recovered})
		const text = "Lookout’s check passed at 18 Nov 2026, 09:46 UTC, after 2 days of failing."
		const html = "Lookout’s check passed at <strong>18 Nov 2026, 09:46 UTC</strong>, after 2 days of failing."
		if !strings.Contains(flatText(msg.Text), text+rest) || !strings.Contains(msg.HTML, html+rest) {
			t.Errorf("the lede isn't %q:\n%s", text+rest, msg.Text)
		}
	}
	lede("")
	says(KindCheckRecovered, recovered, []string{"The Registered vault Payments works again", "Failing from", "Working since"}, []string{"restart", "Was failing for", "What happens next", "<no value>"})
	// What was wrong is a row, as the Failing email's lede said it, and
	// what happens to rotations meanwhile is What happens next.
	recovered.Summary, recovered.How, recovered.Resume = "What was.", "How.", "What resumes."
	lede(" How.")
	says(KindCheckRecovered, recovered, []string{"Was failing for", "What was", "What happens next", "What resumes."}, []string{"What was."})
}

// TestHealthEmailsEscape covers a vault whose name is markup, and Lookout not
// knowing its own address.
func TestHealthEmailsEscape(t *testing.T) {
	data := CheckData{
		OrganizationName: hostileText, Kind: "Registered vault", Label: "Vault", Name: hostileText, Object: "the Registered vault " + hostileText, Noun: "the vault",
		VaultURI: hostileText, Connection: "the Key Vault connection " + hostileText, Summary: hostileText, Verdict: "Fix it", Open: "Open the vault’s page",
	}
	for k, d := range map[Kind]any{
		KindCheckFailing:   CheckFailingData{CheckData: data, Stops: hostileText, Advice: hostileText, Vaults: hostileText, Writes: hostileText, Bindings: 2},
		KindCheckRecovered: CheckRecoveredData{CheckData: data, How: hostileText, Resume: hostileText},
	} {
		msg := renderSample(t, sample{"hostile_check", k, d})
		if strings.Contains(msg.HTML, "<script") || !strings.Contains(msg.HTML, "&lt;script&gt;") {
			t.Errorf("%s: not escaped:\n%s", k, msg.HTML)
		}
		if strings.Contains(msg.HTML, "If the button doesn’t open") || strings.Contains(msg.Text, "Open the vault’s page") {
			t.Errorf("%s: a button that opens nothing", k)
		}
	}
}

// TestElapsed covers how long something took, as emails say it.
func TestElapsed(t *testing.T) {
	for d, want := range map[time.Duration]string{
		-time.Second: "less than a minute", 59 * time.Second: "less than a minute", time.Minute: "1 minute", 49 * time.Minute: "49 minutes",
		50 * time.Minute: "about an hour", 89 * time.Minute: "about an hour", 90 * time.Minute: "about 2 hours", 35 * time.Hour: "about 35 hours",
		36 * time.Hour: "2 days", 64 * time.Hour: "3 days", 30 * 24 * time.Hour: "30 days",
	} {
		if got := elapsed(sampleNow, sampleNow.Add(d)); got != want {
			t.Errorf("%s: %q, want %q", d, got, want)
		}
	}
}

// TestRotationBindings covers the Rotation bindings behind what's failing.
func TestRotationBindings(t *testing.T) {
	at := sampleNow
	for want, d := range map[string]CheckFailingData{
		"": {}, "2": {Bindings: 2}, "1 · a rotation is due now": {Bindings: 1, RotationDue: true},
		"3 · next rotation due 16 Nov 2026, 09:46 UTC": {Bindings: 3, NextRotationAt: &at},
	} {
		if got := d.RotationBindings(); got != want {
			t.Errorf("%q, want %q", got, want)
		}
	}
}

// TestBindingEmailsOpenTheRotationBinding: an email about one Rotation
// binding has one button, "Open the Rotation binding", to that binding's
// page, in both parts, as the event's rotationBindingUrl says. An event
// recorded before events carried it still opens the app registration's
// page. A Rotation failed email whose error is withheld says why is on the
// Rotation binding's page.
func TestBindingEmailsOpenTheRotationBinding(t *testing.T) {
	const appURL = "https://lookout.contoso.example/o/contoso/app-registrations/0b7c6d4e-2f1a-4c3b-9d8e-7f6a5b4c3d2e"
	const bindingURL = appURL + "/bindings/3c2d0000-0000-4000-8000-000000000003"
	expires := sampleNow.Add(10 * 24 * time.Hour)
	managed := ManagedClientSecretData{
		OrganizationName: "Contoso", TeamName: "Payments", AppRegistrationName: "Payroll API",
		VaultURI: sampleVaultURI, KeyVaultSecretName: sampleSecretName, KeyID: sampleKeyID,
		ExpiresAt: expires, AppRegistrationURL: appURL,
	}
	for _, c := range []struct {
		kind Kind
		data any
	}{
		{KindHeadsUp, managed},
		{KindDeletionWarning, managed},
		{KindRotated, RotatedData{
			OrganizationName: "Contoso", TeamName: "Payments", AppRegistrationName: "Payroll API",
			VaultURI: sampleVaultURI, KeyVaultSecretName: sampleSecretName, NewKeyID: sampleKeyID, ExpiresAt: expires,
			AppRegistrationURL: appURL,
		}},
		{KindDeleted, DeletedData{
			OrganizationName: "Contoso", TeamName: "Payments", AppRegistrationName: "Payroll API",
			VaultURI: sampleVaultURI, KeyVaultSecretName: sampleSecretName, KeyID: sampleOldKeyID,
			AppRegistrationURL: appURL,
		}},
		{KindRotationFailed, RotationFailedData{
			OrganizationName: "Contoso", TeamName: "Payments", AppRegistrationName: "Payroll API",
			VaultURI: sampleVaultURI, KeyVaultSecretName: sampleSecretName, Failures: 3, Error: "x",
			AppRegistrationURL: appURL,
		}},
		{KindBrokenBinding, BrokenBindingData{
			OrganizationName: "Contoso", TeamName: "Payments", AppRegistrationName: "Payroll API",
			VaultURI: sampleVaultURI, KeyVaultSecretName: sampleSecretName, MissingKeyID: sampleKeyID,
			AppRegistrationURL: appURL,
		}},
	} {
		t.Run(string(c.kind), func(t *testing.T) {
			// What the event says, with and without the binding's page, as
			// JSON: an event's data is stored, and read back to send it.
			before, err := json.Marshal(c.data)
			if err != nil {
				t.Fatal(err)
			}
			var fields map[string]any
			if err := json.Unmarshal(before, &fields); err != nil {
				t.Fatal(err)
			}
			fields["rotationBindingUrl"] = bindingURL
			now, err := json.Marshal(fields)
			if err != nil {
				t.Fatal(err)
			}
			for _, w := range []struct {
				name, label, url string
				raw              []byte
			}{
				{"with the binding's page", "Open the Rotation binding", bindingURL, now},
				{"recorded before events had it", "Open the app registration", appURL, before},
			} {
				msg, err := render(c.kind, w.raw, sampleTo, Reason{}, sendContext{}, sampleNow)
				if err != nil {
					t.Fatal(err)
				}
				if !strings.Contains(msg.HTML, `href="`+w.url+`"`) || !strings.Contains(msg.HTML, ">"+w.label+"</a>") {
					t.Errorf("%s: HTML has no button %q to %s:\n%s", w.name, w.label, w.url, msg.HTML)
				}
				if !strings.Contains(msg.Text, w.label+":\n"+w.url+"\n") {
					t.Errorf("%s: text has no link %q to %s:\n%s", w.name, w.label, w.url, msg.Text)
				}
				if n := strings.Count(msg.HTML, `class="lo-btn-label"`); n != 1 {
					t.Errorf("%s: %d buttons, want 1", w.name, n)
				}
			}
		})
	}

	t.Run("withheld error", func(t *testing.T) {
		raw, err := json.Marshal(RotationFailedData{
			OrganizationName: "Contoso", TeamName: "Payments", AppRegistrationName: "Payroll API",
			VaultURI: sampleVaultURI, KeyVaultSecretName: sampleSecretName, RegisteredVault: sampleRegisteredVault,
			Failures: 3, Error: "x", AppRegistrationURL: appURL,
		})
		if err != nil {
			t.Fatal(err)
		}
		msg, err := render(KindRotationFailed, raw, sampleTo, Reason{}, sendContext{WithholdError: true}, sampleNow)
		if err != nil {
			t.Fatal(err)
		}
		const want = "can see why on the Rotation binding’s page."
		if !strings.Contains(flatText(msg.Text), want) || !strings.Contains(msg.HTML, want) {
			t.Errorf("the withheld error doesn't say %q:\n%s", want, msg.Text)
		}
		// Nor does its subject name the Registered vault: its host instead.
		if want := "Rotation failed: Payroll API → contoso-payments.vault.azure.net / " + sampleSecretName; msg.Subject != want ||
			strings.Contains(msg.HTML+msg.Text, sampleRegisteredVault) {
			t.Errorf("withheld, the subject is %q, want %q, and the vault's name is nowhere", msg.Subject, want)
		}
	})
}

// TestStatusWordsMatchTheApp: an email's pill says what the web app says
// for the same state, in its tone, and its sentences use the Glossary's
// terms: Deleted in Entra is danger, as the app registration's pill is,
// in the email and in a digest's count; a Forced rotation and a Forced
// cleanup are called that, not "on request" or "as someone asked".
func TestStatusWordsMatchTheApp(t *testing.T) {
	for _, c := range []struct {
		sample, tone, pill, says string
	}{
		{"rotated_forced", "success", "Forced rotation", "Someone forced a rotation"},
		{"deleted_forced", "neutral", "Forced cleanup", "Someone forced a cleanup"},
		{"deleted_in_entra", "danger", "Deleted in Entra · bindings paused", "was deleted in Entra"},
	} {
		var msg mail.Message
		for _, s := range samples() {
			if s.name == c.sample {
				msg = renderSample(t, s)
			}
		}
		if msg.HTML == "" {
			t.Fatalf("no sample %s", c.sample)
		}
		if !regexp.MustCompile(`<td class="lo-pill-` + c.tone + `"[^>]*>` + regexp.QuoteMeta(c.pill) + `</td>`).MatchString(msg.HTML) {
			t.Errorf("%s has no %s pill %q", c.sample, c.tone, c.pill)
		}
		if !strings.Contains(msg.HTML, c.says) || !strings.Contains(flatText(msg.Text), c.says) {
			t.Errorf("%s doesn't say %q:\n%s", c.sample, c.says, msg.Text)
		}
		for _, never := range []string{"on request", "as someone asked", "As someone asked"} {
			if strings.Contains(msg.HTML, never) || strings.Contains(msg.Text, never) {
				t.Errorf("%s says %q", c.sample, never)
			}
		}
	}
	if tone, _ := DigestCountTone("Deleted in Entra"); tone != "danger" {
		t.Errorf("a digest's Deleted in Entra count is %s, want danger", tone)
	}
}

// TestSubjectsNameTheTeam: a subject that's a sentence names a Team as a
// sentence does, "the Payments Team" (direction.md §9); a digest's "for
// Payments" is data, and stays.
func TestSubjectsNameTheTeam(t *testing.T) {
	want := map[string]string{
		"claim_request_submitted":      "Claim request: the Payments Team wants Fabrikam Connector",
		"membership_request_submitted": "Sam Rivera asks to join the Payments Team",
		"membership_request_approved":  "You've joined the Payments Team",
		"membership_request_denied":    "Your request to join the Payments Team was denied",
		"team_digest":                  "Weekly Team digest for Payments: 2 need attention",
	}
	for _, s := range samples() {
		w, ok := want[s.name]
		if !ok {
			continue
		}
		delete(want, s.name)
		if got := renderSample(t, s).Subject; got != w {
			t.Errorf("%s: subject %q, want %q", s.name, got, w)
		}
	}
	for name := range want {
		t.Errorf("no sample %s", name)
	}
}

// The parts of an email's card that its first lines are: the preheader,
// the title and the lede, the paragraph under the title.
var (
	preheaderPattern = regexp.MustCompile(`(?s)mso-hide:all;font-size:1px;line-height:1px;">(.*?)` + regexp.QuoteMeta(string(preheaderFill)) + `</div>`)
	titlePattern     = regexp.MustCompile(`(?s)<h1[^>]*>(.*?)</h1>`)
	ledePattern      = regexp.MustCompile(`(?s)</h1>\s*<p class="lo-fg" style="margin:0 0 16px;[^"]*">(.*?)</p>`)
)

// cardText is a part of an email's HTML as text: no tags, nothing escaped.
func cardText(t *testing.T, p *regexp.Regexp, name, html_ string) string {
	t.Helper()
	m := p.FindStringSubmatch(html_)
	if m == nil {
		t.Fatalf("%s: no match for %s", name, p)
	}
	return html.UnescapeString(tagPattern.ReplaceAllString(m[1], ""))
}

// sampleNamed is the sample of that name.
func sampleNamed(t *testing.T, name string) sample {
	t.Helper()
	for _, s := range samples() {
		if s.name == name {
			return s
		}
	}
	t.Fatalf("no sample %s", name)
	return sample{}
}

// TestPreheaderVerdicts: the inbox line's preview starts with a verdict
// that's true for every reader, the deadline or the effect in a few words,
// then the Team, or the connection as its eyebrow frames it, or the app
// registration when no Team claims it, then a sentence of detail.
func TestPreheaderVerdicts(t *testing.T) {
	for name, want := range map[string]string{
		"heads_up":                           "Rotates on 23 Nov 2026 · Payments Team. ",
		"heads_up_soon":                      "Rotates soon · Payments Team. ",
		"deletion_warning":                   "Old value deleted on 2 Dec 2026 · Payments Team. ",
		"deletion_warning_grace_period":      "Old value expires on 2 Dec 2026 · Payments Team. ",
		"rotated":                            "Restart apps by 2 Dec 2026 · Payments Team. ",
		"rotated_undated":                    "Restart apps before the old value expires · Payments Team. ",
		"rotated_late":                       "Restart apps now · Payments Team. ",
		"rotated_late_grace_period":          "Restart apps now · Payments Team. ",
		"rotated_forced":                     "New value in Key Vault · Payments Team. ",
		"deleted":                            "Old value no longer works · Payments Team. ",
		"deleted_grace_period":               "Old value no longer works · Payments Team. ",
		"deleted_forced":                     "Old value no longer works · Payments Team. ",
		"deleted_already_gone":               "Old value no longer works · Payments Team. ",
		"rotation_failed":                    "Fix before 18 Nov 2026 · Payments Team. ",
		"rotation_failed_once":               "Fix before 17 Nov 2026 · Payments Team. ",
		"rotation_failed_five_times":         "Fix before 2 Dec 2026 · Payments Team. ",
		"rotation_failed_expired":            "Fix now · Payments Team. ",
		"rotation_failed_expiry_unknown":     "Fix it; Lookout keeps trying · Payments Team. ",
		"broken_binding":                     "Repair it now · Payments Team. ",
		"deleted_in_entra":                   "Restore by 16 Dec 2026 · Payments Team. ",
		"expiry_warning":                     "Act before 2 Dec 2026 · Payments Team. ",
		"expiry_warning_soon":                "Act before 21 Nov 2026 · Payments Team. ",
		"expiry_warning_unclaimed":           "Act before 2 Dec 2026 · Fabrikam Connector. ",
		"expired":                            "Remove it in Entra · Payments Team. ",
		"orphan_reported":                    "Delete it in Entra · Payments Team. ",
		"orphan_reported_connection":         "Delete it in Entra · Lookout mail sender. ",
		"connection_rotated":                 "Nothing to do · Entra connection · Contoso · ",
		"connection_rotated_mail":            "Nothing to do · Mail connection · ",
		"connection_expiry_warning":          "Act before 2 Dec 2026 · Entra connection · Contoso · ",
		"connection_expired":                 "Enter a new client secret · Entra connection · Contoso · ",
		"connection_expiry_unknown":          "Fix it; Lookout can’t rotate it · Mail connection · ",
		"claim_request_submitted":            "Decide on the Requests page · Payments Team · Fabrikam Connector. ",
		"claim_request_submitted_long":       "Decide on the Requests page · Payments Team · Fabrikam Connector. ",
		"membership_request_submitted":       "Decide on the Requests page · Payments Team · ",
		"membership_request_submitted_quiet": "Decide on the Requests page · Payments Team · ",
	} {
		msg := renderSample(t, sampleNamed(t, name))
		if got := cardText(t, preheaderPattern, name, msg.HTML); !strings.HasPrefix(got, want) || len(got) == len(want) {
			t.Errorf("%s: preheader %q, want it to start %q, then say more", name, got, want)
		}
	}
}

// TestTitlesSayTheDate: a title says the date its subject and pill give,
// never "soon" when the date is known, in both parts.
func TestTitlesSayTheDate(t *testing.T) {
	for name, want := range map[string]string{
		"heads_up":                      "A client secret of Payroll API rotates on 23 Nov 2026",
		"heads_up_soon":                 "A client secret of Payroll API rotates soon",
		"deletion_warning":              "A superseded client secret of Payroll API is deleted on 2 Dec 2026",
		"deletion_warning_grace_period": "A superseded client secret of Payroll API expires on 2 Dec 2026",
		"expiry_warning":                "An unmanaged client secret of Fabrikam Connector expires on 2 Dec 2026",
		"expiry_warning_soon":           "An unmanaged client secret of Fabrikam Connector expires on 21 Nov 2026",
		"connection_expiry_warning":     "The client secret of the Entra connection of Contoso expires on 2 Dec 2026",
	} {
		msg := renderSample(t, sampleNamed(t, name))
		if got := cardText(t, titlePattern, name, msg.HTML); got != want {
			t.Errorf("%s: title %q, want %q", name, got, want)
		}
		// TestTextFrame checks that the text part's title is the <h1>.
		if !strings.Contains(flatText(msg.Text), want) {
			t.Errorf("%s: the text part doesn't say %q:\n%s", name, want, msg.Text)
		}
	}
}

// TestLedesDontRepeatTheEyebrow: the eyebrow says the Team and the app
// registration, or the connection, and the table its app registration, so
// a lede says what it means for the reader without naming them again.
func TestLedesDontRepeatTheEyebrow(t *testing.T) {
	kinds := []Kind{
		KindHeadsUp, KindRotated, KindDeletionWarning, KindDeleted, KindRotationFailed, KindBrokenBinding,
		KindDeletedInEntra, KindExpiryWarning, KindExpired, KindOrphanReported,
		KindConnectionRotated, KindConnectionExpiryWarning, KindConnectionExpiryUnknown,
	}
	seen := map[Kind]bool{}
	for _, s := range samples() {
		if !slices.Contains(kinds, s.kind) {
			continue
		}
		seen[s.kind] = true
		raw, err := json.Marshal(s.data)
		if err != nil {
			t.Fatal(err)
		}
		var names struct {
			AppRegistrationName string `json:"appRegistrationName"`
		}
		if err := json.Unmarshal(raw, &names); err != nil {
			t.Fatal(err)
		}
		msg := renderSample(t, s)
		lede := cardText(t, ledePattern, s.name, msg.HTML)
		for _, never := range []string{names.AppRegistrationName, "claimed by", "Team claims", "the app registration "} {
			if never != "" && strings.Contains(lede, never) {
				t.Errorf("%s: the lede says %q: %s", s.name, never, lede)
			}
		}
		for _, never := range []string{"claimed by the", "Team claims", ", on the app registration "} {
			if strings.Contains(flatText(msg.Text), never) {
				t.Errorf("%s: the text part says %q:\n%s", s.name, never, msg.Text)
			}
		}
	}
	for _, k := range kinds {
		if !seen[k] {
			t.Errorf("no sample of %s", k)
		}
	}
}

// calloutPattern is a callout: its tone, and its title.
var calloutPattern = regexp.MustCompile(`(?s)<td class="lo-callout-([a-z]+)"[^>]*>\s*(?:<p style="margin:0 0 4px;[^"]*">([^<]*)</p>)?`)

// TestNeedsAttentionSaysWhatToDo: a Needs attention email says what to do
// in one callout, titled What to do, in its pill's tone, after the facts,
// with no other heading; the text part says the same under "What to do:".
// The orphan's title is a sentence, and its command a line of its own in
// the mono stack. A binding's emails point at the Rotation binding, which
// their button opens, for Force rotation and Repair.
func TestNeedsAttentionSaysWhatToDo(t *testing.T) {
	kinds := []Kind{
		KindRotationFailed, KindConnectionRotationFailed, KindBrokenBinding, KindExpiryWarning, KindExpired,
		KindDeletedInEntra, KindOrphanReported, KindConnectionExpiryWarning, KindConnectionExpiryUnknown,
	}
	seen := map[Kind]bool{}
	for _, s := range samples() {
		if !slices.Contains(kinds, s.kind) {
			continue
		}
		seen[s.kind] = true
		msg := renderSample(t, s)
		pill := regexp.MustCompile(`<td class="lo-pill-([a-z]+)"`).FindStringSubmatch(msg.HTML)
		callouts := calloutPattern.FindAllStringSubmatch(msg.HTML, -1)
		if len(callouts) != 1 {
			t.Errorf("%s: %d callouts, want 1", s.name, len(callouts))
			continue
		}
		if tone, title := callouts[0][1], callouts[0][2]; title != "What to do" || pill == nil || tone != pill[1] {
			t.Errorf("%s: a %s callout titled %q, want What to do in the pill's tone, %v", s.name, tone, title, pill)
		}
		if strings.Contains(msg.HTML, "<h2") {
			t.Errorf("%s: a heading besides the title:\n%s", s.name, msg.HTML)
		}
		if !strings.Contains(msg.Text, "\nWhat to do:\n") {
			t.Errorf("%s: the text part doesn't say What to do:\n%s", s.name, msg.Text)
		}
		for _, never := range []string{"What went wrong", "How to repair", "Why:", "Why Lookout", "app registration’s page", "app registration's page"} {
			if strings.Contains(msg.HTML, never) || strings.Contains(msg.Text, never) {
				t.Errorf("%s says %q", s.name, never)
			}
		}
	}
	for _, k := range kinds {
		if !seen[k] {
			t.Errorf("no sample of %s", k)
		}
	}

	orphan := renderSample(t, sampleNamed(t, "orphan_reported"))
	if got := cardText(t, titlePattern, "orphan_reported", orphan.HTML); got != "An orphaned client secret was left on Payroll API" {
		t.Errorf("orphan_reported: title %q", got)
	}
	if !regexp.MustCompile(`<p style="margin:8px 0;font-family:'SF Mono',[^"]*">az ad app credential delete --id [0-9a-f-]+ --key-id [0-9a-f-]+</p>`).MatchString(orphan.HTML) {
		t.Errorf("orphan_reported: the command isn't a mono line in the callout:\n%s", orphan.HTML)
	}
	for name, want := range map[string]string{
		"rotation_failed": "force a rotation from the Rotation binding",
		"broken_binding":  "From the Rotation binding, either force a rotation",
	} {
		msg := renderSample(t, sampleNamed(t, name))
		if !strings.Contains(msg.HTML, want) || !strings.Contains(flatText(msg.Text), want) {
			t.Errorf("%s doesn't say %q", name, want)
		}
	}
}

// TestHealthEmailsShape: a health email takes its group's shape. Failing
// is Needs attention: a lede of what's wrong and what it stops, the
// facts, What to do, then the one closing line that Lookout keeps
// checking. Working again is a Routine update: when and after how long it
// passed, and how, then the facts, with what was wrong as a row, then
// What happens next. Both name what reaches a vault as its eyebrow would.
func TestHealthEmailsShape(t *testing.T) {
	for _, s := range samples() {
		if s.kind != KindCheckFailing && s.kind != KindCheckRecovered {
			continue
		}
		msg := renderSample(t, s)
		lede := cardText(t, ledePattern, s.name, msg.HTML)
		if strings.Contains(msg.HTML, "Key Vault connection Vault writer</td>") {
			t.Errorf("%s: a Connection row not framed as Kind · Name", s.name)
		}
		d := s.data
		switch s.kind {
		case KindCheckFailing:
			if f := d.(CheckFailingData); lede != f.Summary+" "+f.Stops {
				t.Errorf("%s: the lede %q, want what's wrong and what it stops", s.name, lede)
			}
			if !regexp.MustCompile(`(?s)</td>\s*</tr>\s*</table>\s*<p class="lo-fg"[^>]*>Lookout keeps checking, and emails you once [^<]+ works again\.</p>`).MatchString(msg.HTML) {
				t.Errorf("%s: no closing line after What to do:\n%s", s.name, msg.HTML)
			}
			if f := d.(CheckFailingData); (f.LastRecoveredAt != nil) != strings.Contains(msg.HTML, ">Last worked</th>") {
				t.Errorf("%s: a Last worked row isn't there exactly when the email was held back", s.name)
			}
		case KindCheckRecovered:
			r := d.(CheckRecoveredData)
			want := "Lookout’s check passed at " + formatDate(r.RecoveredAt) + ", after " + elapsed(r.FailingSince, r.RecoveredAt) + " of failing."
			if r.NoVaults {
				want = "Lookout found no vault reached with the connection at " + formatDate(r.RecoveredAt) + ", so its Key Vault token no longer counts."
			} else if r.How != "" {
				want += " " + r.How
			}
			if lede != want {
				t.Errorf("%s: the lede %q, want %q", s.name, lede, want)
			}
			if (r.Summary != "") != strings.Contains(msg.HTML, ">Was failing for</th>") {
				t.Errorf("%s: a Was failing for row isn't there exactly when there's a summary", s.name)
			}
			if (r.Resume != "") != strings.Contains(msg.HTML, ">What happens next</h2>") {
				t.Errorf("%s: What happens next isn't there exactly when rotations resume", s.name)
			}
		}
	}
	held := renderSample(t, sampleNamed(t, "check_failing_vault_held_back"))
	if !strings.Contains(held.HTML, ">Key Vault connection · Vault writer</td>") || !strings.Contains(flatText(held.Text), "Connection Key Vault connection · Vault writer") {
		t.Errorf("a vault's Connection row isn't Kind · Name:\n%s", held.Text)
	}
}

// TestRoutineEmailsSayWhatCleanupDoes: Rotated says what becomes of the
// superseded client secret as cleanup treats it: deleted once it expires
// if Lookout knows when, and otherwise left until someone cleans it up,
// since cleanup deletes only what has expired or what someone forced, and
// a Deletion warning needs an expiry. It never promises a Deletion warning,
// which a superseded client secret that expires sooner than the offset
// never gets. Deleted says nothing it can't know of the binding: a forced
// cleanup may be of a Broken binding's.
func TestRoutineEmailsSayWhatCleanupDoes(t *testing.T) {
	for name, want := range map[string]string{
		"rotated":              "Lookout deletes the superseded client secret once it expires.",
		"rotated_forced":       "",
		"rotated_late":         "Lookout deletes the client secret it replaced.",
		"rotated_undated":      "Lookout doesn’t know when the superseded client secret expires, so it doesn’t delete it on its own: once nothing uses it, clean it up from the Rotation binding. Anything given its value directly, rather than reading the Key Vault secret, must switch to the new value.",
		"deleted":              "Lookout changed nothing else: the Rotation binding and its other client secrets are as they were.",
		"deleted_forced":       "Lookout changed nothing else: the Rotation binding and its other client secrets are as they were.",
		"deleted_already_gone": "Lookout changed nothing else: the Rotation binding and its other client secrets are as they were.",
	} {
		msg := renderSample(t, sampleNamed(t, name))
		if want != "" && (!strings.Contains(msg.HTML, want) || !strings.Contains(flatText(msg.Text), want)) {
			t.Errorf("%s doesn't say %q:\n%s", name, want, msg.Text)
		}
		for _, never := range []string{"emails before it does", "keeps rotating"} {
			if strings.Contains(msg.HTML, never) || strings.Contains(flatText(msg.Text), never) {
				t.Errorf("%s says %q", name, never)
			}
		}
	}
}

// TestEmailsWithAGracePeriod: with a Grace period, each email that says when
// a superseded client secret is deleted says its own day for that, apart
// from the day it expires and stops working. The other tests and the
// golden files hold the same emails with none to what they said before
// there was one.
func TestEmailsWithAGracePeriod(t *testing.T) {
	deletesAt := sampleNamed(t, "deletion_warning_grace_period").data.(ManagedClientSecretData).DeletesAt
	headsUp := sampleNamed(t, "heads_up").data.(ManagedClientSecretData)
	headsUp.DeletesAt = deletesAt
	rotated := sampleNamed(t, "rotated").data.(RotatedData)
	rotated.SupersededDeletesAt = deletesAt
	forced := sampleNamed(t, "deleted_grace_period").data.(DeletedData)
	forced.Forced = true
	for _, tc := range []struct {
		sample sample
		want   string
	}{
		{sampleNamed(t, "deletion_warning_grace_period"), "and Lookout deletes it on 5 Dec 2026"},
		{sampleNamed(t, "deleted_grace_period"), "and Lookout deleted it now that its grace period has passed."},
		{sample{"forced", KindDeleted, forced}, "and someone forced a cleanup: Lookout deleted it without waiting for its grace period."},
		{sample{"heads_up", KindHeadsUp, headsUp}, "it stays valid until it expires, on 2 Dec 2026, and Lookout deletes it on 5 Dec 2026."},
		{sample{"rotated", KindRotated, rotated}, "Lookout deletes the superseded client secret on 5 Dec 2026, after it expires."},
	} {
		msg := renderSample(t, tc.sample)
		if text := flatText(msg.Text); !strings.Contains(text, tc.want) {
			t.Errorf("%s doesn't say %q:\n%s", tc.sample.name, tc.want, msg.Text)
		}
		if html := flatText(tagPattern.ReplaceAllString(msg.HTML, "")); !strings.Contains(html, tc.want) {
			t.Errorf("%s's HTML part doesn't say %q", tc.sample.name, tc.want)
		}
		if strings.Contains(msg.Text, "Would have expired") {
			t.Errorf("%s says it would have expired, though it had:\n%s", tc.sample.name, msg.Text)
		}
	}
}
