package notify

import (
	"bytes"
	"encoding/json"
	"html"
	netmail "net/mail"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/JoshSLawrence/lookout-v3/server/internal/mail"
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

// textFooter is the text footer's first sentence: its lines up to the
// first link, which is a label and a URL, on one line or two.
func textFooter(t *testing.T, text string) string {
	t.Helper()
	_, footer, ok := strings.Cut(text, "\n-- \n")
	if !ok {
		t.Fatalf("the text has no footer:\n%s", text)
	}
	lines := strings.Split(footer, "\n")
	var sentence []string
	for i, l := range lines {
		next := ""
		if i+1 < len(lines) {
			next = lines[i+1]
		}
		if strings.Contains(l, ": http") || (strings.HasSuffix(l, ":") && strings.HasPrefix(next, "http")) {
			break
		}
		sentence = append(sentence, l)
	}
	return flatText(strings.Join(sentence, "\n"))
}

// footerLinkPattern is a link in the HTML footer.
var footerLinkPattern = regexp.MustCompile(`<a class="lo-link" href="([^"]*)"[^>]*>([^<]*)</a>`)

// htmlFooterLinks are the HTML footer's links, as "label <url>".
func htmlFooterLinks(t *testing.T, h string) []string {
	t.Helper()
	i := strings.LastIndex(h, "Lookout sent this to ")
	if i < 0 {
		t.Fatalf("the HTML has no footer:\n%s", h)
	}
	var out []string
	for _, m := range footerLinkPattern.FindAllStringSubmatch(h[i:], -1) {
		out = append(out, html.UnescapeString(m[2])+" <"+html.UnescapeString(m[1])+">")
	}
	return out
}

// textFooterLinks are the text footer's links, as "label <url>".
func textFooterLinks(t *testing.T, text string) []string {
	t.Helper()
	_, footer, ok := strings.Cut(text, "\n-- \n")
	if !ok {
		t.Fatalf("the text has no footer:\n%s", text)
	}
	var out []string
	lines := strings.Split(footer, "\n")
	for i, l := range lines {
		if label, url, ok := strings.Cut(l, ": http"); ok {
			out = append(out, label+" <http"+url+">")
		} else if strings.HasSuffix(l, ":") && i+1 < len(lines) && strings.HasPrefix(lines[i+1], "http") {
			out = append(out, strings.TrimSuffix(l, ":")+" <"+lines[i+1]+">")
		}
	}
	return out
}

// contoso is the footerContext of an email of Contoso's.
var contoso = footerContext{Organization: "Contoso"}

// TestFootersSayWhy: for every reason, both footers say the same sentence,
// which names the Team the reason names, escaped in HTML only.
func TestFootersSayWhy(t *testing.T) {
	const team = `Pay <ments> & "Co"`
	raw := []byte(`{"organizationName":"Contoso","sentBy":"Alex Morgan"}`)
	for _, kind := range Reasons {
		for _, contact := range []string{"", sampleContact} {
			t.Run(string(kind)+"/"+contact, func(t *testing.T) {
				sc := sampleContext
				sc.Contact = contact
				msg, err := render(KindMailConnectionTest, raw, sampleTo, Reason{Kind: kind, TeamName: team}, sc, sampleNow)
				if err != nil {
					t.Fatal(err)
				}
				c := contoso
				c.Contact = contact
				v := Reason{Kind: kind, TeamName: team}.view(c)
				if v.Because == "" {
					t.Fatalf("reason %s says nothing", kind)
				}
				h, txt := htmlFooter(t, msg.HTML), textFooter(t, msg.Text)
				if h != txt {
					t.Errorf("the footers differ:\n  HTML: %s\n  text: %s", h, txt)
				}
				if !strings.Contains(txt, "Mail connection "+v.Because+".") || !strings.HasSuffix(txt, "."+strings.TrimSuffix(" "+v.Advice, " ")) {
					t.Errorf("the footer = %q, want it to say %q and %q", txt, v.Because, v.Advice)
				}
				if strings.Contains(msg.HTML, team) {
					t.Errorf("the HTML has the Team's name unescaped")
				}
			})
		}
	}
}

// TestFooterChoice: what the footer says, and whether it links to stop the
// email, for every reason, for a Team member and a Team owner, for each
// group of a Team's email and none, with and without a Notification
// contact. A Team member reached through the Team gets a link to stop that
// group, a Team owner too, whose Needs attention says they're one; an
// extra address is told which role can remove it, and to write to the
// contact when there is one, and links nowhere it would have to sign in.
func TestFooterChoice(t *testing.T) {
	extra := []ReasonKind{ReasonTeamRecipient, ReasonTeamAddress, ReasonOrganizationDigestAddress, ReasonOrganizationAdminAddress}
	for _, kind := range Reasons {
		for _, g := range append([]Group{GroupNone}, Groups...) {
			for _, owner := range []bool{false, true} {
				for _, contact := range []string{"", sampleContact} {
					c := footerContext{Organization: "Contoso", OrgSlug: "contoso", Contact: contact, Group: g, TeamID: sampleTeamID, TeamOwner: owner}
					v := Reason{Kind: kind, TeamName: "Payments"}.view(c)
					isExtra := slices.Contains(extra, kind)
					if v.ExtraAddress != isExtra {
						t.Errorf("%s: ExtraAddress = %v, want %v", kind, v.ExtraAddress, isExtra)
					}
					wantStop := kind == ReasonTeamMember && g != GroupNone
					if (v.Stop.URL != "") != wantStop {
						t.Errorf("%s, %q, owner %v: stop link %+v, want one: %v", kind, g, owner, v.Stop, wantStop)
					}
					if wantStop && v.Stop.URL != StopPath("contoso", sampleTeamID, g) {
						t.Errorf("%s, %q: stop link to %s", kind, g, v.Stop.URL)
					}
					if got := strings.Contains(v.Advice, "write to "+sampleContact); got != (isExtra && contact != "") {
						t.Errorf("%s, contact %q: advice %q names the contact: %v", kind, contact, v.Advice, got)
					}
					if isExtra && !strings.HasPrefix(v.Advice, "To stop these emails, ask ") {
						t.Errorf("%s: an extra address isn't told whom to ask: %q", kind, v.Advice)
					}
					if kind == ReasonTeamMember && v.Advice != "" {
						t.Errorf("a Team member's footer, owner %v, %q, advises %q", owner, g, v.Advice)
					}
				}
			}
		}
	}

	for _, tc := range []struct {
		name    string
		reason  Reason
		c       footerContext
		because string
		advice  string
		stop    string
	}{
		{"Team member, Routine updates", Reason{Kind: ReasonTeamMember, TeamName: "Payments"},
			footerContext{Organization: "Contoso", OrgSlug: "contoso", Group: GroupRoutine, TeamID: sampleTeamID},
			"because you’re a member of the Payments Team", "", "Stop Routine updates from the Payments Team"},
		{"Team member, Team digest", Reason{Kind: ReasonTeamMember, TeamName: "Payments"},
			footerContext{Organization: "Contoso", OrgSlug: "contoso", Group: GroupDigest, TeamID: sampleTeamID},
			"because you’re a member of the Payments Team", "", "Stop the Team digest from the Payments Team"},
		{"Team member, Needs attention", Reason{Kind: ReasonTeamMember, TeamName: "Payments"},
			footerContext{Organization: "Contoso", OrgSlug: "contoso", Group: GroupAttention, TeamID: sampleTeamID},
			"because you’re a member of the Payments Team", "", "Stop Needs attention emails from the Payments Team"},
		{"Team owner, Routine updates", Reason{Kind: ReasonTeamMember, TeamName: "Payments"},
			footerContext{Organization: "Contoso", OrgSlug: "contoso", Group: GroupRoutine, TeamID: sampleTeamID, TeamOwner: true},
			"because you’re a member of the Payments Team", "", "Stop Routine updates from the Payments Team"},
		{"Team owner, Needs attention", Reason{Kind: ReasonTeamMember, TeamName: "Payments"},
			footerContext{Organization: "Contoso", OrgSlug: "contoso", Group: GroupAttention, TeamID: sampleTeamID, TeamOwner: true},
			"because you’re a Team owner of the Payments Team", "", "Stop Needs attention emails from the Payments Team"},
		{"Team member, without the Team's ID", Reason{Kind: ReasonTeamMember, TeamName: "Payments"},
			footerContext{Organization: "Contoso", OrgSlug: "contoso", Group: GroupRoutine},
			"because you’re a member of the Payments Team", "", ""},
		{"Team's extra address", Reason{Kind: ReasonTeamAddress, TeamName: "Payments"}, contoso,
			"because a Team owner of the Payments Team added this address to the Team’s notifications",
			"To stop these emails, ask a Team owner of the Payments Team or an Organization admin of Contoso to remove it.", ""},
		{"Team's extra address, with a contact", Reason{Kind: ReasonTeamAddress, TeamName: "Payments"},
			footerContext{Organization: "Contoso", Contact: sampleContact},
			"because a Team owner of the Payments Team added this address to the Team’s notifications",
			"To stop these emails, ask a Team owner of the Payments Team to remove it, or write to lookout-admins@contoso.example.", ""},
		{"Rotation binding's extra address", Reason{Kind: ReasonTeamRecipient, TeamName: "Payments"}, contoso,
			"because a Team owner of the Payments Team added this address to this app registration’s Rotation binding",
			"To stop these emails, ask a Team owner of the Payments Team or an Organization admin of Contoso to remove it.", ""},
		{"Rotation binding's extra address, with a contact", Reason{Kind: ReasonTeamRecipient, TeamName: "Payments"},
			footerContext{Organization: "Contoso", Contact: sampleContact},
			"because a Team owner of the Payments Team added this address to this app registration’s Rotation binding",
			"To stop these emails, ask a Team owner of the Payments Team to remove it, or write to lookout-admins@contoso.example.", ""},
		{"Organization digest's extra address", Reason{Kind: ReasonOrganizationDigestAddress}, contoso,
			"because an Organization admin of Contoso added this address to the Organization digest",
			"To stop these emails, ask an Organization admin of Contoso to remove it.", ""},
		{"Organization digest's extra address, with a contact", Reason{Kind: ReasonOrganizationDigestAddress},
			footerContext{Organization: "Contoso", Contact: sampleContact},
			"because an Organization admin of Contoso added this address to the Organization digest",
			"To stop these emails, ask an Organization admin of Contoso to remove it, or write to lookout-admins@contoso.example.", ""},
		{"Organization admin email's extra address", Reason{Kind: ReasonOrganizationAdminAddress}, contoso,
			"because an Organization admin of Contoso added this address to Contoso’s Organization admin email",
			"To stop these emails, ask an Organization admin of Contoso to remove it.", ""},
		{"Organization admin email's extra address, with a contact", Reason{Kind: ReasonOrganizationAdminAddress},
			footerContext{Organization: "Contoso", Contact: sampleContact},
			"because an Organization admin of Contoso added this address to Contoso’s Organization admin email",
			"To stop these emails, ask an Organization admin of Contoso to remove it, or write to lookout-admins@contoso.example.", ""},
		{"extra address of no Team Lookout knows", Reason{Kind: ReasonTeamAddress}, contoso,
			"because a Team owner added this address to a Team’s notifications",
			"To stop these emails, ask an Organization admin of Contoso to remove it.", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v := tc.reason.view(tc.c)
			if v.Because != tc.because || v.Advice != tc.advice || v.Stop.Label != tc.stop {
				t.Errorf("view = %+v\nwant because %q, advice %q, stop %q", v, tc.because, tc.advice, tc.stop)
			}
		})
	}
}

// TestStopPath: a stop link opens the Organization's Notifications page
// with the Team and the group, escaped.
func TestStopPath(t *testing.T) {
	if got, want := StopPath("contoso", sampleTeamID, GroupRoutine), "/o/contoso/notifications?team="+sampleTeamID+"&stop=routine"; got != want {
		t.Errorf("StopPath = %q, want %q", got, want)
	}
	if got, want := StopPath("a b", "x&y", GroupDigest), "/o/a%20b/notifications?team=x%26y&stop=digest"; got != want {
		t.Errorf("StopPath = %q, want %q", got, want)
	}
}

// TestAdminStopPath: an Organization admin's stop link opens the
// Organization's Notifications page, as one, with the group, escaped.
func TestAdminStopPath(t *testing.T) {
	if got, want := AdminStopPath("contoso", GroupClaimRequests), "/o/contoso/notifications?as=organization-admin&stop=claim_requests"; got != want {
		t.Errorf("AdminStopPath = %q, want %q", got, want)
	}
	if got, want := AdminStopPath("a b", "x&y"), "/o/a%20b/notifications?as=organization-admin&stop=x%26y"; got != want {
		t.Errorf("AdminStopPath = %q, want %q", got, want)
	}
}

// TestAdminStopLink: an Organization admin reached as one gets a link to
// stop the email's group of Organization admin email, first among the
// footer's links, labelled by the group, whatever the email's Team group;
// only an Organization admin does; and without LOOKOUT_PUBLIC_BASE_URL
// there's none.
func TestAdminStopLink(t *testing.T) {
	const manage = "Manage your notifications <" + sampleBaseURL + sampleManagePath + ">"
	const open = "Open Lookout <" + sampleBaseURL + ">"
	admin := Reason{Kind: ReasonOrganizationAdmin}
	for _, tc := range []struct {
		kind  Kind
		data  any
		label string
		group Group
	}{
		{KindConnectionRotated, ConnectionRotatedData{OrganizationName: "Contoso"}, "Routine updates", GroupRoutine},
		{KindCheckFailing, CheckFailingData{CheckData: CheckData{OrganizationName: "Contoso"}}, "Needs attention emails", GroupAttention},
		{KindRotationFailed, RotationFailedData{OrganizationName: "Contoso", TeamName: "Payments"}, "Needs attention emails", GroupAttention},
		{KindClaimRequestSubmitted, ClaimRequestSubmittedData{OrganizationName: "Contoso", TeamName: "Payments"}, "Claim requests", GroupClaimRequests},
	} {
		t.Run(string(tc.kind), func(t *testing.T) {
			raw, err := json.Marshal(tc.data)
			if err != nil {
				t.Fatal(err)
			}
			msg, err := render(tc.kind, raw, sampleTo, admin, sampleContext, sampleNow)
			if err != nil {
				t.Fatal(err)
			}
			want := []string{
				"Stop " + tc.label + " as an Organization admin <" + sampleBaseURL + AdminStopPath("contoso", tc.group) + ">", manage, open,
			}
			if got := htmlFooterLinks(t, msg.HTML); !slices.Equal(got, want) {
				t.Errorf("HTML footer links:\n  %s\nwant\n  %s", strings.Join(got, "\n  "), strings.Join(want, "\n  "))
			}
			if got := textFooterLinks(t, msg.Text); !slices.Equal(got, want) {
				t.Errorf("text footer links:\n  %s\nwant\n  %s", strings.Join(got, "\n  "), strings.Join(want, "\n  "))
			}
			msg, err = render(tc.kind, raw, sampleTo, admin, sendContext{OrgSlug: "contoso"}, sampleNow)
			if err != nil {
				t.Fatal(err)
			}
			if got := textFooterLinks(t, msg.Text); len(got) != 0 {
				t.Errorf("without a base URL, links %q", got)
			}
		})
	}
	for _, kind := range Reasons {
		for _, g := range append([]Group{GroupNone}, AdminGroups...) {
			v := Reason{Kind: kind, TeamName: "Payments"}.view(footerContext{Organization: "Contoso", OrgSlug: "contoso", AdminGroup: g})
			if want := kind == ReasonOrganizationAdmin && g != GroupNone; (v.Stop.URL != "") != want {
				t.Errorf("%s, %q: stop link %+v, want one: %v", kind, g, v.Stop, want)
			}
		}
	}
	if v := admin.view(footerContext{Organization: "Contoso", AdminGroup: GroupAttention}); v.Stop.URL != "" {
		t.Errorf("without the Organization's slug: %+v", v.Stop)
	}
}

// TestFooterLinks: both footers link, in order, to a Team member's stop
// link, the kind's own link, "Manage your notifications" and "Open
// Lookout"; a Team owner's Needs attention has its stop link too; an extra
// address gets only "Open Lookout", not even a digest's settings; and
// without LOOKOUT_PUBLIC_BASE_URL only the kind's own link is left.
func TestFooterLinks(t *testing.T) {
	const stop = "Stop Routine updates from the Payments Team <" + sampleBaseURL + "/o/contoso/notifications?team=" + sampleTeamID + "&stop=routine>"
	const manage = "Manage your notifications <" + sampleBaseURL + sampleManagePath + ">"
	const open = "Open Lookout <" + sampleBaseURL + ">"
	const settings = "Change this digest’s settings <" + sampleBaseURL + "/o/contoso/teams/1?tab=notifications>"
	member := Reason{Kind: ReasonTeamMember, TeamName: "Payments"}
	withTeam := sampleContext
	withTeam.TeamID = sampleTeamID
	owner := withTeam
	owner.TeamOwner = true
	contact := sampleContext
	contact.Contact = sampleContact
	digest := sampleDigest()
	digest.SettingsURL = sampleBaseURL + "/o/contoso/teams/1?tab=notifications"
	for _, tc := range []struct {
		name   string
		kind   Kind
		data   any
		reason Reason
		sc     sendContext
		want   []string
	}{
		{"Team member", KindRotated, RotatedData{OrganizationName: "Contoso", TeamName: "Payments"}, member, withTeam,
			[]string{stop, manage, open}},
		{"Team owner, Routine updates", KindRotated, RotatedData{OrganizationName: "Contoso", TeamName: "Payments"}, member, owner,
			[]string{stop, manage, open}},
		{"Team owner, Needs attention", KindRotationFailed, RotationFailedData{OrganizationName: "Contoso", TeamName: "Payments"}, member, owner, []string{
			"Stop Needs attention emails from the Payments Team <" + sampleBaseURL + "/o/contoso/notifications?team=" + sampleTeamID + "&stop=attention>",
			manage, open,
		}},
		{"Team member, Team digest", KindTeamDigest, digest, member, withTeam, []string{
			"Stop the Team digest from the Payments Team <" + sampleBaseURL + "/o/contoso/notifications?team=" + sampleTeamID + "&stop=digest>",
			settings, manage, open,
		}},
		{"Team's extra address, Team digest", KindTeamDigest, digest, Reason{Kind: ReasonTeamAddress, TeamName: "Payments"}, contact,
			[]string{open}},
		{"Rotation binding's extra address", KindRotated, RotatedData{OrganizationName: "Contoso", TeamName: "Payments"},
			Reason{Kind: ReasonTeamRecipient, TeamName: "Payments"}, sampleContext, []string{open}},
		{"Organization digest's extra address", KindOrganizationDigest, extraAddressDigest(),
			Reason{Kind: ReasonOrganizationDigestAddress}, contact, []string{open}},
		{"Organization admin email's extra address", KindCheckFailing, CheckFailingData{CheckData: CheckData{OrganizationName: "Contoso"}},
			Reason{Kind: ReasonOrganizationAdminAddress}, contact, []string{open}},
		{"first notice", KindExtraAddressAdded, extraAddressAdded, Reason{Kind: ReasonTeamAddress, TeamName: "Payments"}, sampleContext,
			[]string{open}},
		{"Team member, without a base URL", KindTeamDigest, digest, member, sendContext{OrgSlug: "contoso", TeamID: sampleTeamID},
			[]string{settings}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := json.Marshal(tc.data)
			if err != nil {
				t.Fatal(err)
			}
			msg, err := render(tc.kind, raw, sampleTo, tc.reason, tc.sc, sampleNow)
			if err != nil {
				t.Fatal(err)
			}
			if got := htmlFooterLinks(t, msg.HTML); !slices.Equal(got, tc.want) {
				t.Errorf("HTML footer links:\n  %s\nwant\n  %s", strings.Join(got, "\n  "), strings.Join(tc.want, "\n  "))
			}
			if got := textFooterLinks(t, msg.Text); !slices.Equal(got, tc.want) {
				t.Errorf("text footer links:\n  %s\nwant\n  %s", strings.Join(got, "\n  "), strings.Join(tc.want, "\n  "))
			}
		})
	}
}

// extraAddressReasons are the reasons an email reaches an extra address
// for, and the kinds that can reach one for each: a Team's gets the Team's
// email (GroupOf) and its first notice; a Rotation binding's the binding's
// events (explicitReason) and its first notice; the Organization digest's
// the digest and its first notice; and Organization admin email's its
// kinds (AdminGroupOf) and its first notice.
func extraAddressReasons(k Kind) []ReasonKind {
	var out []ReasonKind
	if GroupOf(k) != GroupNone || k == KindExtraAddressAdded {
		out = append(out, ReasonTeamAddress)
	}
	if explicitReason(k, nil) == ReasonTeamRecipient || k == KindExtraAddressAdded {
		out = append(out, ReasonTeamRecipient)
	}
	if k == KindOrganizationDigest || k == KindExtraAddressAdded {
		out = append(out, ReasonOrganizationDigestAddress)
	}
	if AdminGroupOf(k) != GroupNone || k == KindExtraAddressAdded {
		out = append(out, ReasonOrganizationAdminAddress)
	}
	return out
}

// peopleNamedIn are the names of people a sample's data holds, in any
// field that names who did something, such as SentBy or DecidedBy, at any
// depth.
func peopleNamedIn(v reflect.Value) []string {
	return stringsIn(v, func(field string) bool { return strings.HasSuffix(field, "By") })
}

// stringsIn are the strings a sample's data holds, but empty ones, in any
// field whose name matches, at any depth.
func stringsIn(v reflect.Value, match func(field string) bool) []string {
	var out []string
	switch v.Kind() {
	case reflect.Pointer, reflect.Interface:
		if !v.IsNil() {
			out = append(out, stringsIn(v.Elem(), match)...)
		}
	case reflect.Struct:
		for i := range v.NumField() {
			f := v.Type().Field(i)
			if f.Type.Kind() == reflect.String && match(f.Name) && v.Field(i).String() != "" {
				out = append(out, v.Field(i).String())
			}
			out = append(out, stringsIn(v.Field(i), match)...)
		}
	}
	return out
}

// TestExtraAddressesGetNoPersonOrManageLink: every email that can reach an
// extra address, a Team's, a Rotation binding's, the Organization digest's
// or Organization admin email's, the first notices included, sent to one, with and without a
// Notification contact, names no person, as the sample people and whoever
// its data says did something, quotes no justification, and links nowhere
// that needs a sign-in it may not have: no "Manage your notifications", no
// settings, no stop link. It carries a List-Unsubscribe header exactly
// when there's a contact.
func TestExtraAddressesGetNoPersonOrManageLink(t *testing.T) {
	people := []string{"Alex Morgan", "Blake Chen", "Avery Operator", "Dana"}
	// As a reader sees it: the HTML's entities and line breaks, and the
	// text's wrapping, undone.
	flat := func(part string) string {
		return strings.Join(strings.Fields(html.UnescapeString(strings.ReplaceAll(part, "<br>", " "))), " ")
	}
	checked := map[ReasonKind]int{}
	for _, s := range samples() {
		for _, r := range extraAddressReasons(s.kind) {
			for _, contact := range []string{"", sampleContact} {
				names := append(slices.Clone(people), peopleNamedIn(reflect.ValueOf(s.data))...)
				justifications := stringsIn(reflect.ValueOf(s.data), func(field string) bool { return field == "Justification" })
				raw, err := json.Marshal(s.data)
				if err != nil {
					t.Fatal(err)
				}
				reason := Reason{Kind: r, TeamName: "Payments"}
				if r == ReasonOrganizationDigestAddress || r == ReasonOrganizationAdminAddress {
					reason.TeamName = ""
				}
				sc := sampleContext
				sc.Contact, sc.TeamID = contact, sampleTeamID
				msg, err := render(s.kind, raw, sampleExtraAddress, reason, sc, sampleNow)
				if err != nil {
					t.Fatalf("%s as %s: %v", s.name, r, err)
				}
				checked[r]++
				for _, part := range []string{msg.Subject, msg.Text, msg.HTML} {
					read := flat(part)
					for _, name := range names {
						if strings.Contains(read, name) {
							t.Errorf("%s to a %s, contact %q, names %s", s.name, r, contact, name)
						}
					}
					for _, j := range justifications {
						// Its opening words, which a quote of it would have.
						opening := strings.Fields(j)
						if quote := strings.Join(opening[:min(len(opening), 8)], " "); strings.Contains(read, quote) {
							t.Errorf("%s to a %s, contact %q, quotes its justification: %q", s.name, r, contact, quote)
						}
					}
					for _, link := range []string{"Manage your notifications", "notifications?team=", "Change this digest", "/account#"} {
						if strings.Contains(part, link) {
							t.Errorf("%s to a %s, contact %q, links to %q", s.name, r, contact, link)
						}
					}
				}
				if got := htmlFooterLinks(t, msg.HTML); !slices.Equal(got, []string{"Open Lookout <" + sampleBaseURL + ">"}) {
					t.Errorf("%s to a %s: footer links %v, want only Open Lookout", s.name, r, got)
				}
				if (msg.ListUnsubscribe != "") != (contact != "") {
					t.Errorf("%s to a %s, contact %q: List-Unsubscribe %q", s.name, r, contact, msg.ListUnsubscribe)
				}
			}
		}
	}
	for _, r := range []ReasonKind{ReasonTeamAddress, ReasonTeamRecipient, ReasonOrganizationDigestAddress, ReasonOrganizationAdminAddress} {
		if checked[r] == 0 {
			t.Errorf("no sample can reach a %s", r)
		}
	}
}

// TestListUnsubscribe: an extra address's email asks the Notification
// contact, by mailto:, to remove it from where it was added, every byte
// but an unreserved one percent-encoded, so no CR or LF, from the address,
// the Team's name or the Organization's, can reach the header. Nobody else
// gets one, and nor does anyone without a contact. One too long for a
// header loses its subject.
func TestListUnsubscribe(t *testing.T) {
	const to = "it-stakeholders@contoso.example"
	withContact := footerContext{Organization: "Contoso", Contact: sampleContact}
	for _, tc := range []struct {
		name   string
		reason Reason
		c      footerContext
		to     string
		app    string
		want   string
	}{
		{"Team's extra address", Reason{Kind: ReasonTeamAddress, TeamName: "Payments"}, withContact, to, "",
			"mailto:lookout-admins@contoso.example?subject=Remove%20it-stakeholders%40contoso.example%20from%20the%20Payments%20Team%27s%20notifications"},
		{"Organization digest's", Reason{Kind: ReasonOrganizationDigestAddress}, withContact, to, "",
			"mailto:lookout-admins@contoso.example?subject=Remove%20it-stakeholders%40contoso.example%20from%20Contoso%27s%20Organization%20digest"},
		{"Organization admin email's", Reason{Kind: ReasonOrganizationAdminAddress}, withContact, "it-admins@contoso.example", "",
			"mailto:lookout-admins@contoso.example?subject=Remove%20it-admins%40contoso.example%20from%20Contoso%27s%20Organization%20admin%20email"},
		{"Organization admin email's, without a contact", Reason{Kind: ReasonOrganizationAdminAddress}, contoso, to, "", ""},
		{"Rotation binding's", Reason{Kind: ReasonTeamRecipient, TeamName: "Payments"}, withContact, "vendor-ops@contoso.example", "Payroll API",
			"mailto:lookout-admins@contoso.example?subject=Remove%20vendor-ops%40contoso.example%20from%20a%20Rotation%20binding%20of%20Payroll%20API"},
		{"Rotation binding's, its app registration unknown", Reason{Kind: ReasonTeamRecipient, TeamName: "Payments"}, withContact, to, "",
			"mailto:lookout-admins@contoso.example?subject=Remove%20it-stakeholders%40contoso.example%20from%20a%20Rotation%20binding%20of%20the%20Payments%20Team"},
		{"names with CR, LF and delimiters", Reason{Kind: ReasonTeamAddress, TeamName: "Pay\r\nBcc: evil@fabrikam.example\r\n<x>, ’"},
			footerContext{Organization: "Contoso", Contact: "lookout+admins?&@contoso.example"}, " it@contoso.example\r\n", "",
			"mailto:lookout%2Badmins%3F%26@contoso.example?subject=Remove%20it%40contoso.example%20from%20the%20Pay%0D%0ABcc%3A%20evil%40fabrikam.example%0D%0A%3Cx%3E%2C%20%E2%80%99%20Team%27s%20notifications"},
		{"without a contact", Reason{Kind: ReasonTeamAddress, TeamName: "Payments"}, contoso, to, "", ""},
		{"Team member", Reason{Kind: ReasonTeamMember, TeamName: "Payments"}, withContact, to, "", ""},
		{"Organization admin", Reason{Kind: ReasonOrganizationAdmin}, withContact, to, "", ""},
		{"a long Team name", Reason{Kind: ReasonTeamAddress, TeamName: strings.Repeat("ü", 200)}, withContact, to, "",
			"mailto:lookout-admins@contoso.example"},
		{"a contact too long even bare", Reason{Kind: ReasonTeamAddress, TeamName: "Payments"},
			footerContext{Organization: "Contoso", Contact: strings.Repeat("ü", 200) + "@contoso.example"}, to, "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := tc.reason.listUnsubscribe(tc.c, tc.to, tc.app)
			if got != tc.want {
				t.Errorf("listUnsubscribe =\n  %s\nwant\n  %s", got, tc.want)
			}
			if strings.ContainsAny(got, "\r\n <>, ") {
				t.Errorf("listUnsubscribe %q has a character that could end it", got)
			}
		})
	}
}

// TestListUnsubscribeSurvivesCompose: an extra address's email, whose
// Team, Organization and app registration names hold CR LF and a header,
// composes with one List-Unsubscribe header and no header of theirs.
func TestListUnsubscribeSurvivesCompose(t *testing.T) {
	const evil = "Pay\r\nBcc: evil@fabrikam.example\r\n"
	raw, err := json.Marshal(RotatedData{OrganizationName: "Contoso" + evil, TeamName: evil, AppRegistrationName: evil})
	if err != nil {
		t.Fatal(err)
	}
	sc := sampleContext
	sc.Contact = sampleContact
	for _, r := range []ReasonKind{ReasonTeamAddress, ReasonTeamRecipient, ReasonOrganizationDigestAddress, ReasonOrganizationAdminAddress} {
		msg, err := render(KindRotated, raw, "vendor-ops@contoso.example", Reason{Kind: r, TeamName: evil}, sc, sampleNow)
		if err != nil {
			t.Fatal(err)
		}
		composed, err := mail.Compose(mail.Connection{Sender: "lookout@contoso.example"}, msg, sampleNow)
		if err != nil {
			t.Fatalf("%s: Compose: %v", r, err)
		}
		m, err := netmail.ReadMessage(bytes.NewReader(composed))
		if err != nil {
			t.Fatal(err)
		}
		if m.Header.Get("Bcc") != "" {
			t.Errorf("%s: a name added a Bcc header", r)
		}
		if got := m.Header["List-Unsubscribe"]; len(got) != 1 || !strings.HasPrefix(got[0], "<mailto:"+sampleContact+"?subject=Remove%20") {
			t.Errorf("%s: List-Unsubscribe = %q", r, got)
		}
	}
}

// TestReasonsNameNoSubscription: a Subscription reason says only that one
// of the recipient's own matched, never its rules, and never names a Team:
// Teams have no Subscriptions.
func TestReasonsNameNoSubscription(t *testing.T) {
	own := Reason{Kind: ReasonSubscription}.view(contoso)
	if own.Because != "because one of your Subscriptions matched it" || own.Advice != "" {
		t.Errorf("own Subscription: %+v", own)
	}
	if named := (Reason{Kind: ReasonSubscription, TeamName: "Ledger"}).view(contoso); named != own {
		t.Errorf("a Subscription reason with a Team: %+v, want %+v", named, own)
	}
	if none := (Reason{}).view(contoso); none != (reasonView{}) {
		t.Errorf("no reason: %+v, want nothing", none)
	}
}

// TestFooterWithoutReason: a delivery with no reason, recorded before
// deliveries had them, says only who the email went to.
func TestFooterWithoutReason(t *testing.T) {
	msg, err := render(KindMailConnectionTest, []byte(`{"organizationName":"Contoso","sentBy":"Alex Morgan"}`), sampleTo, Reason{}, sampleContext, sampleNow)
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
			via + "because you’re a member of the Payments Team."},
		{"Team digest to its recipients", KindTeamDigest, Reason{Kind: ReasonTeamMember, TeamName: "Payments"},
			&DigestOnDemand{SentBy: sender, To: DigestToRecipients},
			via + "because you’re a member of the Payments Team, and " + sender + " sent this digest on demand."},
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
			msg, err := render(tc.kind, raw, sampleTo, tc.reason, sampleContext, sampleNow)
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

// TestOnDemandDigestNamesNoPersonToExtraAddresses: a digest sent on demand
// to an extra address, a Team's or the Organization digest's, names who
// sent it by role, never by name, anywhere in the email: anyone on a
// distribution list may read it.
func TestOnDemandDigestNamesNoPersonToExtraAddresses(t *testing.T) {
	const sender = "Alex Morgan"
	const team = "because a Team owner of the Payments Team added this address to the Team’s notifications, and "
	for _, tc := range []struct {
		name   string
		kind   Kind
		reason Reason
		sentAs string
		want   string
	}{
		{"a Team's, sent by a Team owner", KindTeamDigest, Reason{Kind: ReasonTeamAddress, TeamName: "Payments"}, SentAsTeamOwner,
			team + "a Team owner sent this digest on demand."},
		{"a Team's, sent by an Organization admin", KindTeamDigest, Reason{Kind: ReasonTeamAddress, TeamName: "Payments"},
			SentAsOrganizationAdmin, team + "an Organization admin sent this digest on demand."},
		{"a Team's, recorded before digests had the role", KindTeamDigest, Reason{Kind: ReasonTeamAddress, TeamName: "Payments"}, "",
			team + "a Team owner or an Organization admin sent this digest on demand."},
		{"the Organization digest's", KindOrganizationDigest, Reason{Kind: ReasonOrganizationDigestAddress}, SentAsOrganizationAdmin,
			"because an Organization admin of Contoso added this address to the Organization digest, and an Organization admin sent this digest on demand."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := emptyDigest()
			if tc.kind == KindOrganizationDigest {
				d.TeamName, d.ToExtraAddresses = "", true
			}
			d.OnDemand = &DigestOnDemand{SentBy: sender, SentAs: tc.sentAs, To: DigestToRecipients}
			raw, err := json.Marshal(d)
			if err != nil {
				t.Fatal(err)
			}
			msg, err := render(tc.kind, raw, sampleExtraAddress, tc.reason, sampleContext, sampleNow)
			if err != nil {
				t.Fatal(err)
			}
			for _, part := range []string{msg.Subject, msg.Text, msg.HTML} {
				if strings.Contains(part, "Alex") || strings.Contains(part, "Morgan") {
					t.Errorf("the email names who sent it:\n%s", part)
				}
			}
			if txt := textFooter(t, msg.Text); !strings.Contains(txt, tc.want) {
				t.Errorf("footer: %s\nwant it to say: %s", txt, tc.want)
			}
		})
	}
}

// TestFirstNoticeByOrganizationAdmin: a first notice an Organization admin
// added says so in its footer, as in its body, for a Team's and a Rotation
// binding's extra address, and is otherwise the address's usual footer.
func TestFirstNoticeByOrganizationAdmin(t *testing.T) {
	byAdmin := extraAddressAdded
	byAdmin.ByOrganizationAdmin = true
	binding := extraAddressRotationBinding
	binding.ByOrganizationAdmin = true
	for _, tc := range []struct {
		data   ExtraAddressAddedData
		reason Reason
		want   string
	}{
		{extraAddressAdded, Reason{Kind: ReasonTeamAddress, TeamName: "Payments"},
			"because a Team owner of the Payments Team added this address to the Team’s notifications."},
		{byAdmin, Reason{Kind: ReasonTeamAddress, TeamName: "Payments"},
			"because an Organization admin of Contoso added this address to the Payments Team’s notifications."},
		{binding, Reason{Kind: ReasonTeamRecipient, TeamName: "Payments"},
			"because an Organization admin of Contoso added this address to this app registration’s Rotation binding."},
	} {
		raw, err := json.Marshal(tc.data)
		if err != nil {
			t.Fatal(err)
		}
		msg, err := render(KindExtraAddressAdded, raw, tc.data.Address, tc.reason, sampleContext, sampleNow)
		if err != nil {
			t.Fatal(err)
		}
		if txt := textFooter(t, msg.Text); !strings.Contains(txt, tc.want) {
			t.Errorf("footer: %s\nwant it to say: %s", txt, tc.want)
		}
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
		KindOrphanReported:           ReasonTeamRecipient,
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
		{KindExtraAddressAdded, ExtraAddressAddedData{List: ExtraAddressListOrganizationAdmins}, ReasonOrganizationAdminAddress},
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
// same, and link to the same places.
func TestSampleFootersMatch(t *testing.T) {
	for _, s := range samples() {
		t.Run(s.name, func(t *testing.T) {
			msg := renderSample(t, s)
			if h, txt := htmlFooter(t, msg.HTML), textFooter(t, msg.Text); h != txt {
				t.Errorf("the footers differ:\n  HTML: %s\n  text: %s", h, txt)
			}
			if h, txt := htmlFooterLinks(t, msg.HTML), textFooterLinks(t, msg.Text); !slices.Equal(h, txt) {
				t.Errorf("the footers' links differ:\n  HTML: %v\n  text: %v", h, txt)
			}
		})
	}
}

// TestClaimRequestToAdminAddressNamesNoOne: a claim request, one or a bulk
// Request's, to an Organization admin email extra address leaves out who
// asked and their justification, which they typed for Organization admins
// (owner decision, 2026-12-03), and says where to find them; to an
// Organization admin, it says both.
func TestClaimRequestToAdminAddressNamesNoOne(t *testing.T) {
	checked := 0
	for _, s := range samples() {
		d, ok := s.data.(ClaimRequestSubmittedData)
		if !ok {
			continue
		}
		checked++
		raw, err := json.Marshal(d)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range []ReasonKind{ReasonOrganizationAdminAddress, ReasonOrganizationAdmin} {
			sc := sampleContext
			sc.Contact = sampleContact
			msg, err := render(KindClaimRequestSubmitted, raw, sampleAdminAddress, Reason{Kind: r}, sc, sampleNow)
			if err != nil {
				t.Fatalf("%s as %s: %v", s.name, r, err)
			}
			toAddress := r == ReasonOrganizationAdminAddress
			for _, part := range []string{msg.Text, msg.HTML} {
				flat := strings.Join(strings.Fields(html.UnescapeString(part)), " ")
				for what, text := range map[string]string{"the requester": d.RequestedBy, "the justification": d.Justification} {
					for line := range strings.SplitSeq(text, "\n") {
						line = strings.Join(strings.Fields(line), " ")
						if line != "" && strings.Contains(flat, line) == toAddress {
							t.Errorf("%s as %s: names %s (%q): %v", s.name, r, what, line, !toAddress)
						}
					}
				}
				for _, want := range []string{"A member of the " + d.TeamName + " Team asked for the Team to claim",
					"Who asked, and why, is on the Requests page, which only Organization admins can open."} {
					if strings.Contains(flat, want) != toAddress {
						t.Errorf("%s as %s: says %q: %v", s.name, r, want, !toAddress)
					}
				}
			}
		}
	}
	if checked < 3 {
		t.Errorf("checked %d claim request samples, want the one, the long and the bulk", checked)
	}
}
