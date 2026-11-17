package notify

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestMembershipRequestTemplates renders the Membership request emails:
// each names the Team and who asked or decided, gives the message or
// reason, links where to act, and escapes what people typed in HTML.
func TestMembershipRequestTemplates(t *testing.T) {
	const requests = "https://lookout.contoso.example/o/contoso/requests?kind=membership&teamId=0b7c6d4e-2f1a-4c3b-9d8e-7f6a5b4c3d2e"
	const team = "https://lookout.contoso.example/o/contoso/teams/0b7c6d4e-2f1a-4c3b-9d8e-7f6a5b4c3d2e"
	submitted := MembershipRequestSubmittedData{
		OrganizationName: "Contoso", TeamName: "Pay <ments>", RequestedBy: "Dana Invitee",
		Message: "I run <b>payroll</b>", RequestsURL: requests,
	}
	noOwners := submitted
	noOwners.ToOrganizationAdmins = true
	noMessage := submitted
	noMessage.Message = ""
	decided := MembershipRequestDecidedData{
		OrganizationName: "Contoso", TeamName: "Pay <ments>", Approved: true, DecidedBy: "Blake Member",
		Reason: "Welcome <aboard>", TeamURL: team,
	}
	automatic := decided
	automatic.Automatic, automatic.Reason = true, "Added to the Team by Blake Member."
	denied := decided
	denied.Approved = false

	for _, c := range []struct {
		name    string
		kind    Kind
		data    any
		subject string
		says    []string
		not     []string
	}{
		{"submitted", KindMembershipRequestSubmitted, submitted, "Dana Invitee asks to join Pay <ments>",
			[]string{"Dana Invitee asked to join", "One of its Team owners", "I run", requests}, nil},
		{"submitted to admins", KindMembershipRequestSubmitted, noOwners, "Dana Invitee asks to join Pay <ments>",
			[]string{"has no Team owner", "an Organization admin must approve"}, []string{"One of its Team owners"}},
		{"submitted without a message", KindMembershipRequestSubmitted, noMessage, "Dana Invitee asks to join Pay <ments>",
			[]string{requests}, []string{"Message"}},
		{"approved", KindMembershipRequestDecided, decided, "You've joined Pay <ments>",
			[]string{"Blake Member approved", "Team member", "Welcome", team}, nil},
		{"approved automatically", KindMembershipRequestDecided, automatic, "You've joined Pay <ments>",
			[]string{"Blake Member added you", "Added to the Team by Blake Member.", team}, nil},
		{"denied", KindMembershipRequestDecided, denied, "Your request to join Pay <ments> was denied",
			[]string{"Blake Member denied", "Welcome", team}, []string{"Team member now"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			raw, err := json.Marshal(c.data)
			if err != nil {
				t.Fatal(err)
			}
			msg, err := render(c.kind, raw, "dana@fabrikam.example")
			if err != nil {
				t.Fatal(err)
			}
			if msg.Subject != c.subject {
				t.Errorf("subject = %q, want %q", msg.Subject, c.subject)
			}
			for _, want := range c.says {
				if !strings.Contains(msg.Text, want) {
					t.Errorf("text doesn't say %q:\n%s", want, msg.Text)
				}
				if !strings.Contains(msg.HTML, strings.ReplaceAll(want, "&", "&amp;")) {
					t.Errorf("HTML doesn't say %q:\n%s", want, msg.HTML)
				}
			}
			for _, unwanted := range c.not {
				if strings.Contains(msg.Text, unwanted) || strings.Contains(msg.HTML, unwanted) {
					t.Errorf("says %q:\n%s\n%s", unwanted, msg.Text, msg.HTML)
				}
			}
			if !strings.Contains(msg.Text, "Pay <ments>") || strings.Contains(msg.HTML, "Pay <ments>") || !strings.Contains(msg.HTML, "Pay &lt;ments&gt;") {
				t.Errorf("the Team's name isn't escaped in HTML only:\n%s", msg.HTML)
			}
			if strings.Contains(msg.HTML, "<b>payroll</b>") || strings.Contains(msg.HTML, "<aboard>") {
				t.Errorf("what people typed isn't escaped in HTML:\n%s", msg.HTML)
			}
		})
	}
}
