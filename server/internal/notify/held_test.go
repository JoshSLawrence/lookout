package notify

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
)

// TestGroupHeld covers which of a bulk action's held events go out as one
// email (bulk-actions.md §8.7): those of one kind, for the same recipients,
// saying the same but for the app registration. Events for another Team's
// owners, saying something else, about an app registration Subscriptions
// match on, or of a kind that doesn't merge, each go on their own.
func TestGroupHeld(t *testing.T) {
	ops, payments := uuid.New(), uuid.New()
	app := uuid.New()
	decided := func(team string, app string, reason string) []byte {
		b, err := json.Marshal(ClaimRequestDecidedData{
			OrganizationName: "Contoso", TeamName: team, AppRegistrationName: app, Automatic: true, DecidedBy: "Avery",
			Reason: reason, ClaimedBy: "Platform", AppRegistrationURL: "https://lookout.example/a/" + app, RequestsURL: "https://lookout.example/r",
		})
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	claimed := "The Platform Team claimed this app registration."
	held := []dbq.NotificationEvent{
		{ID: uuid.New(), Kind: string(KindClaimRequestDecided), ToTeamOwnersOf: &ops, Data: decided("Operations", "payroll", claimed)},
		{ID: uuid.New(), Kind: string(KindClaimRequestDecided), ToTeamOwnersOf: &payments, Data: decided("Payments", "hr", claimed)},
		{ID: uuid.New(), Kind: string(KindClaimRequestDecided), ToTeamOwnersOf: &ops, Data: decided("Operations", "export", claimed)},
		// Says something else: a reason of its own.
		{ID: uuid.New(), Kind: string(KindClaimRequestDecided), ToTeamOwnersOf: &ops, Data: decided("Operations", "crm", "Another reason.")},
		// About one app registration, which Subscriptions match on.
		{ID: uuid.New(), Kind: string(KindClaimRequestDecided), ToTeamOwnersOf: &ops, AppRegistrationID: &app, Data: decided("Operations", "web", claimed)},
		// A kind that doesn't merge.
		{ID: uuid.New(), Kind: string(KindRotated), ToTeamMembersOf: &ops, Data: []byte(`{}`)},
		{ID: uuid.New(), Kind: string(KindClaimRequestDecided), ToTeamOwnersOf: &ops, Data: decided("Operations", "website", claimed)},
	}
	groups, err := groupHeld(held)
	if err != nil {
		t.Fatal(err)
	}
	var sizes []int
	for _, g := range groups {
		sizes = append(sizes, len(g.events))
	}
	if !slices.Equal(sizes, []int{3, 1, 1, 1, 1}) {
		t.Fatalf("groups of %v, want Operations' three alike as one, and the rest each on its own", sizes)
	}
	data, err := groups[0].merge.merge([][]byte{held[0].Data, held[2].Data, held[6].Data})
	if err != nil {
		t.Fatal(err)
	}
	d := data.(*ClaimRequestDecidedData)
	if d.Count != 3 || !slices.Equal(d.AppRegistrations, []string{"payroll", "export", "website"}) || d.AppRegistrationName != "" ||
		d.AppRegistrationURL != "" || d.TeamName != "Operations" || d.ClaimedBy != "Platform" || d.RequestsURL == "" {
		t.Errorf("merged %+v", d)
	}
}

// TestMergeNamesTheFirstTwenty covers an email about many app registrations
// naming the first MaxListedAppRegistrations and counting the rest.
func TestMergeNamesTheFirstTwenty(t *testing.T) {
	raws := make([][]byte, 0, 26)
	for range 26 {
		b, err := json.Marshal(ClaimRequestSubmittedData{TeamName: "Payments", AppRegistrationName: uuid.NewString(), RequestedBy: "Blake"})
		if err != nil {
			t.Fatal(err)
		}
		raws = append(raws, b)
	}
	data, err := mergers[KindClaimRequestSubmitted].merge(raws)
	if err != nil {
		t.Fatal(err)
	}
	d := data.(*ClaimRequestSubmittedData)
	if d.Count != 26 || len(d.AppRegistrations) != MaxListedAppRegistrations || d.More() != 6 {
		t.Errorf("merged %d, naming %d, %d more; want 26, naming 20, 6 more", d.Count, len(d.AppRegistrations), d.More())
	}
}

// TestGroupHeldOfABulkApprove covers a bulk Approve's emails (bulk-actions.md
// slice 6): a Team's approvals, with the one reason, go as one; another
// Team's requests that an approval denied go as one for each Team approved,
// as each names it; and approvals and denials to one Team, which say
// different things, each go as their own.
func TestGroupHeldOfABulkApprove(t *testing.T) {
	ops, payments := uuid.New(), uuid.New()
	event := func(to *uuid.UUID, d ClaimRequestDecidedData) dbq.NotificationEvent {
		d.OrganizationName, d.DecidedBy, d.RequestsURL = "Contoso", "Avery", "https://lookout.example/r"
		d.AppRegistrationURL = "https://lookout.example/a/" + d.AppRegistrationName
		b, err := json.Marshal(d)
		if err != nil {
			t.Fatal(err)
		}
		return dbq.NotificationEvent{ID: uuid.New(), Kind: string(KindClaimRequestDecided), ToTeamOwnersOf: to, Data: b}
	}
	approved := func(team, app string) ClaimRequestDecidedData {
		return ClaimRequestDecidedData{TeamName: team, AppRegistrationName: app, Approved: true, Reason: "Reviewed."}
	}
	deniedFor := func(team, app, winner string) ClaimRequestDecidedData {
		return ClaimRequestDecidedData{TeamName: team, AppRegistrationName: app, Automatic: true, ApprovedFor: winner,
			Reason: "An Organization admin approved the " + winner + " Team's claim request for this app registration."}
	}
	held := []dbq.NotificationEvent{
		event(&payments, approved("Payments", "payroll")),
		event(&ops, deniedFor("Operations", "payroll", "Payments")),
		event(&payments, approved("Payments", "hr")),
		event(&ops, deniedFor("Operations", "hr", "Payments")),
		event(&ops, approved("Operations", "export")),
		event(&ops, deniedFor("Operations", "crm", "Platform")),
	}
	groups, err := groupHeld(held)
	if err != nil {
		t.Fatal(err)
	}
	var sizes []int
	for _, g := range groups {
		sizes = append(sizes, len(g.events))
	}
	if !slices.Equal(sizes, []int{2, 2, 1, 1}) {
		t.Fatalf("groups of %v, want Payments' approvals as one, Operations' denials for Payments as one, then each other", sizes)
	}
	data, err := groups[1].merge.merge([][]byte{held[1].Data, held[3].Data})
	if err != nil {
		t.Fatal(err)
	}
	if d := data.(*ClaimRequestDecidedData); d.ApprovedFor != "Payments" || d.Count != 2 || d.TeamName != "Operations" {
		t.Errorf("merged %+v", d)
	}
}
