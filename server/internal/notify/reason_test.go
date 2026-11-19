package notify

import (
	"encoding/json"
	"html"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// footerPattern is the HTML footer's first sentence, up to its links.
var footerPattern = regexp.MustCompile(`(?s)(Lookout sent this to .*?)(?:<br>|</td>)`)

// htmlFooter is the HTML footer's first sentence, as text.
func htmlFooter(t *testing.T, h string) string {
	t.Helper()
	m := footerPattern.FindStringSubmatch(h)
	if m == nil {
		t.Fatalf("the HTML has no footer:\n%s", h)
	}
	return flatText(html.UnescapeString(m[1]))
}

// textFooter is the text footer's first sentence.
func textFooter(t *testing.T, text string) string {
	t.Helper()
	_, footer, ok := strings.Cut(text, "\n-- \n")
	if !ok {
		t.Fatalf("the text has no footer:\n%s", text)
	}
	footer = flatText(footer)
	if i := strings.Index(footer, " Manage your notifications"); i >= 0 {
		footer = footer[:i]
	}
	if i := strings.Index(footer, " Change this digest"); i >= 0 {
		footer = footer[:i]
	}
	return footer
}

// TestFootersSayWhy: for every reason, both footers say the same sentence,
// which names the Team the reason names, escaped in HTML only.
func TestFootersSayWhy(t *testing.T) {
	const team = `Pay <ments> & "Co"`
	raw := []byte(`{"organizationName":"Contoso","sentBy":"Alex Morgan"}`)
	for _, kind := range Reasons {
		t.Run(string(kind), func(t *testing.T) {
			msg, err := render(KindMailConnectionTest, raw, sampleTo, Reason{Kind: kind, TeamName: team}, sampleBaseURL, sampleOrgSlug, sampleNow)
			if err != nil {
				t.Fatal(err)
			}
			v := Reason{Kind: kind, TeamName: team}.view("Contoso")
			if v.Because == "" {
				t.Fatalf("reason %s says nothing", kind)
			}
			h, txt := htmlFooter(t, msg.HTML), textFooter(t, msg.Text)
			if h != txt {
				t.Errorf("the footers differ:\n  HTML: %s\n  text: %s", h, txt)
			}
			if !strings.Contains(txt, "Mail connection "+v.Because+".") {
				t.Errorf("the footer = %q, want it to say %q", txt, v.Because)
			}
			if strings.Contains(msg.HTML, team) {
				t.Errorf("the HTML has the Team's name unescaped")
			}
		})
	}
}

// TestReasonsNameNoSubscription: a Subscription reason says only that one
// of the recipient's own matched, never its rules, and never names a Team:
// Teams have no Subscriptions.
func TestReasonsNameNoSubscription(t *testing.T) {
	own := Reason{Kind: ReasonSubscription}.view("Contoso")
	if own.Because != "because one of your Subscriptions matched it" || own.Advice != "" {
		t.Errorf("own Subscription: %+v", own)
	}
	if named := (Reason{Kind: ReasonSubscription, TeamName: "Ledger"}).view("Contoso"); named != own {
		t.Errorf("a Subscription reason with a Team: %+v, want %+v", named, own)
	}
	if none := (Reason{}).view("Contoso"); none != (reasonView{}) {
		t.Errorf("no reason: %+v, want nothing", none)
	}
}

// TestFooterWithoutReason: a delivery with no reason, recorded before
// deliveries had them, says only who the email went to.
func TestFooterWithoutReason(t *testing.T) {
	msg, err := render(KindMailConnectionTest, []byte(`{"organizationName":"Contoso","sentBy":"Alex Morgan"}`), sampleTo, Reason{}, sampleBaseURL, sampleOrgSlug, sampleNow)
	if err != nil {
		t.Fatal(err)
	}
	const want = "Lookout sent this to " + sampleTo + " through Contoso’s Mail connection."
	if h, txt := htmlFooter(t, msg.HTML), textFooter(t, msg.Text); h != want || txt != want {
		t.Errorf("footers = %q and %q, want %q", h, txt, want)
	}
}

// TestOnDemandDigestFooters: a digest sent on demand says so in both
// footers, and who sent it: after the recipient's own reason when it went
// to all its recipients, and only that they sent it themselves when it
// went to them alone. A digest on its schedule says only the reason.
func TestOnDemandDigestFooters(t *testing.T) {
	const sender = `Alex <Morgan> & co`
	const via = "Lookout sent this to " + sampleTo + " through Contoso’s Mail connection "
	for _, tc := range []struct {
		name     string
		kind     Kind
		reason   Reason
		onDemand *DigestOnDemand
		want     string
	}{
		{"scheduled Team digest", KindTeamDigest, Reason{Kind: ReasonTeamMember, TeamName: "Payments"}, nil,
			via + "because you’re a member of the Payments Team. Ask a Team owner to change the Payments Team’s Recipients."},
		{"Team digest to its recipients", KindTeamDigest, Reason{Kind: ReasonTeamMember, TeamName: "Payments"},
			&DigestOnDemand{SentBy: sender, To: DigestToRecipients},
			via + "because you’re a member of the Payments Team, and " + sender + " sent this digest on demand. " +
				"Ask a Team owner to change the Payments Team’s Recipients."},
		{"Team digest to its sender", KindTeamDigest, Reason{}, &DigestOnDemand{SentBy: sender, To: DigestToSelf},
			via + "because you sent this digest to yourself on demand."},
		{"Organization digest to its recipients", KindOrganizationDigest, Reason{Kind: ReasonOrganizationDigest},
			&DigestOnDemand{SentBy: sender, To: DigestToRecipients},
			via + "because you chose to receive the Organization digest, and " + sender + " sent this digest on demand."},
		{"Organization digest to its sender", KindOrganizationDigest, Reason{Kind: ReasonOrganizationDigest},
			&DigestOnDemand{SentBy: sender, To: DigestToSelf},
			via + "because you sent this digest to yourself on demand."},
		{"with no reason recorded", KindTeamDigest, Reason{}, &DigestOnDemand{SentBy: sender, To: DigestToRecipients},
			via + "because " + sender + " sent this digest on demand."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := emptyDigest()
			if tc.kind == KindOrganizationDigest {
				d.TeamName = ""
			}
			d.OnDemand = tc.onDemand
			raw, err := json.Marshal(d)
			if err != nil {
				t.Fatal(err)
			}
			msg, err := render(tc.kind, raw, sampleTo, tc.reason, sampleBaseURL, sampleOrgSlug, sampleNow)
			if err != nil {
				t.Fatal(err)
			}
			h, txt := htmlFooter(t, msg.HTML), textFooter(t, msg.Text)
			if h != tc.want || txt != tc.want {
				t.Errorf("footers:\n  HTML: %s\n  text: %s\nwant:   %s", h, txt, tc.want)
			}
			if strings.Contains(msg.HTML, sender) {
				t.Errorf("the HTML has the sender's name unescaped")
			}
		})
	}
}

// TestExplicitReasons: every kind an event names addresses for has a
// reason for them.
func TestExplicitReasons(t *testing.T) {
	for k, want := range map[Kind]ReasonKind{
		KindInvitation:               ReasonInvitee,
		KindMembershipRequestDecided: ReasonRequester,
		KindMailConnectionTest:       ReasonTest,
		KindOrganizationDigest:       ReasonOrganizationDigest,
		KindExtraAddressAdded:        ReasonTeamAddress,
		KindRotated:                  ReasonTeamRecipient,
		KindRotationFailed:           ReasonTeamRecipient,
		KindDeleted:                  ReasonTeamRecipient,
		KindBrokenBinding:            ReasonTeamRecipient,
		KindDeletedInEntra:           ReasonTeamRecipient,
		KindHeadsUp:                  ReasonTeamRecipient,
		KindDeletionWarning:          ReasonTeamRecipient,
	} {
		if got := explicitReason(k, nil); got != want {
			t.Errorf("explicitReason(%s) = %q, want %q", k, got, want)
		}
	}
	// The Organization digest's extra addresses: the digest and the first
	// notice say so in their data, and nothing else does.
	for _, c := range []struct {
		kind Kind
		data any
		want ReasonKind
	}{
		{KindOrganizationDigest, DigestData{ToExtraAddresses: true}, ReasonOrganizationDigestAddress},
		{KindOrganizationDigest, DigestData{}, ReasonOrganizationDigest},
		{KindExtraAddressAdded, ExtraAddressAddedData{List: ExtraAddressListOrganizationDigest}, ReasonOrganizationDigestAddress},
		{KindExtraAddressAdded, ExtraAddressAddedData{TeamName: "Payments"}, ReasonTeamAddress},
		{KindRotated, DigestData{ToExtraAddresses: true}, ReasonTeamRecipient},
	} {
		raw, err := json.Marshal(c.data)
		if err != nil {
			t.Fatal(err)
		}
		if got := explicitReason(c.kind, raw); got != c.want {
			t.Errorf("explicitReason(%s, %s) = %q, want %q", c.kind, raw, got, c.want)
		}
	}
}

// TestSamplesCoverEveryReason: the sample set's footers show every reason,
// so each has golden files.
func TestSamplesCoverEveryReason(t *testing.T) {
	var shown []ReasonKind
	for _, s := range samples() {
		shown = append(shown, sampleReason(s).Kind)
	}
	for _, r := range Reasons {
		if !slices.Contains(shown, r) {
			t.Errorf("no sample's footer gives the reason %s: add one to sampleReasons, then run `go test ./internal/notify -update`", r)
		}
	}
}

// TestSampleFootersMatch: every sample's HTML and text footers say the
// same.
func TestSampleFootersMatch(t *testing.T) {
	for _, s := range samples() {
		t.Run(s.name, func(t *testing.T) {
			msg := renderSample(t, s)
			if h, txt := htmlFooter(t, msg.HTML), textFooter(t, msg.Text); h != txt {
				t.Errorf("the footers differ:\n  HTML: %s\n  text: %s", h, txt)
			}
		})
	}
}
