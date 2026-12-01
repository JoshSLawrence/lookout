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
