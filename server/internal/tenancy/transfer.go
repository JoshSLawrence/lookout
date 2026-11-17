package tenancy

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/JoshSLawrence/lookout-v3/server/internal/audit"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
)

// Transfer Team ownership: an Organization admin action on an Organization
// member, the source. It makes another member, the target, a Team owner of
// every Team the source is a Team owner of, adding the target to a Team if
// they aren't on it, then demotes the source to Team member there, or
// removes them. Teams where the source is only a Team member are left
// alone. Once the source owns no Teams, a transfer changes nothing, so
// applying one twice is safe.
//
// The preview and the transfer share planTransfer, so a preview shows
// exactly what a transfer made straight after it does.

// SourceChange is what a transfer does to the source on one Team.
type SourceChange string

// Source changes.
const (
	SourceDemoted SourceChange = "demoted"
	SourceRemoved SourceChange = "removed"
)

// Transfer is a Team ownership transfer, planned or done.
type Transfer struct {
	Source, Target AccountName
	RemoveSource   bool
	// Teams are the Teams the source is a Team owner of, by name.
	Teams []TransferTeam
}

// TransferTeam is one Team's part of a Transfer.
type TransferTeam struct {
	ID     uuid.UUID
	Name   string
	Target OwnerChange
	Source SourceChange
}

// PreviewTransfer returns what TransferOwnership would do now, changing
// nothing. Only Organization admins can.
func (s *Service) PreviewTransfer(ctx context.Context, m Membership, sourceID, targetID uuid.UUID, removeSource bool) (Transfer, error) {
	if !m.IsAdmin() {
		return Transfer{}, ErrForbidden
	}
	return planTransfer(ctx, s.q, m.OrgID, sourceID, targetID, removeSource)
}

// ErrTransferPlanChanged means the Teams a transfer would change aren't the
// ones its preview showed.
var ErrTransferPlanChanged = errors.New("team ownership changed since the preview")

// TransferOwnership transfers the source's Team ownership to the target.
// Only Organization admins can. teamIDs are the Teams the preview showed:
// if the transfer would now change any others, or not all of them, it
// fails with ErrTransferPlanChanged and changes nothing. Each Team it
// changes gets one audit entry, in the same transaction.
func (s *Service) TransferOwnership(ctx context.Context, m Membership, sourceID, targetID uuid.UUID, removeSource bool, teamIDs []uuid.UUID) (Transfer, error) {
	if !m.IsAdmin() {
		return Transfer{}, ErrForbidden
	}
	var t Transfer
	err := s.inTxWith(ctx, func(tx pgx.Tx, q *dbq.Queries) error {
		if err := lockAsAdmin(ctx, q, m); err != nil {
			return err
		}
		var err error
		if t, err = planTransfer(ctx, q, m.OrgID, sourceID, targetID, removeSource); err != nil {
			return err
		}
		if !samePlan(t, teamIDs) {
			return ErrTransferPlanChanged
		}
		for _, team := range t.Teams {
			if err := applyTransfer(ctx, q, m, t, team); err != nil {
				return err
			}
		}
		// The target may have joined Teams to take them over.
		return s.approveJoined(ctx, tx, q, m, m.actor())
	})
	if err != nil {
		return Transfer{}, err
	}
	return t, nil
}

// samePlan reports whether t changes exactly the Teams in teamIDs, in any
// order.
func samePlan(t Transfer, teamIDs []uuid.UUID) bool {
	want := make(map[uuid.UUID]bool, len(teamIDs))
	for _, id := range teamIDs {
		want[id] = true
	}
	if len(want) != len(t.Teams) {
		return false
	}
	for _, team := range t.Teams {
		if !want[team.ID] {
			return false
		}
	}
	return true
}

func planTransfer(ctx context.Context, q *dbq.Queries, orgID, sourceID, targetID uuid.UUID, removeSource bool) (Transfer, error) {
	source, err := q.GetMember(ctx, dbq.GetMemberParams{OrganizationID: orgID, AccountID: sourceID})
	if errors.Is(err, pgx.ErrNoRows) {
		return Transfer{}, ErrNotFound
	}
	if err != nil {
		return Transfer{}, fmt.Errorf("read member: %w", err)
	}
	if targetID == sourceID {
		return Transfer{}, ErrReplacementIsSame
	}
	target, err := q.GetMember(ctx, dbq.GetMemberParams{OrganizationID: orgID, AccountID: targetID})
	if errors.Is(err, pgx.ErrNoRows) {
		return Transfer{}, ErrReplacementNotMember
	}
	if err != nil {
		return Transfer{}, fmt.Errorf("read the target member: %w", err)
	}
	teams, err := accountTeams(ctx, q, orgID, sourceID)
	if err != nil {
		return Transfer{}, err
	}
	t := Transfer{
		Source:       AccountName{ID: source.ID, DisplayName: source.DisplayName},
		Target:       AccountName{ID: target.ID, DisplayName: target.DisplayName},
		RemoveSource: removeSource,
		Teams:        []TransferTeam{},
	}
	sourceChange := SourceDemoted
	if removeSource {
		sourceChange = SourceRemoved
	}
	for _, team := range teams {
		if team.Role != TeamRoleOwner {
			continue
		}
		change, _, err := ownerChange(ctx, q, orgID, team.ID, targetID)
		if err != nil {
			return Transfer{}, err
		}
		t.Teams = append(t.Teams, TransferTeam{ID: team.ID, Name: team.Name, Target: change, Source: sourceChange})
	}
	return t, nil
}

func applyTransfer(ctx context.Context, q *dbq.Queries, m Membership, t Transfer, team TransferTeam) error {
	if _, _, err := makeOwner(ctx, q, m.OrgID, team.ID, t.Target.ID); err != nil {
		return err
	}
	var err error
	switch team.Source {
	case SourceRemoved:
		_, err = q.RemoveTeamMember(ctx, dbq.RemoveTeamMemberParams{OrganizationID: m.OrgID, TeamID: team.ID, AccountID: t.Source.ID})
	case SourceDemoted:
		_, err = q.SetTeamMemberRole(ctx, dbq.SetTeamMemberRoleParams{OrganizationID: m.OrgID, TeamID: team.ID, AccountID: t.Source.ID, Role: string(TeamRoleMember)})
	}
	if err != nil {
		return fmt.Errorf("hand over %s: %w", team.Name, err)
	}
	return recordTeam(ctx, q, m.OrgID, audit.Account(m.AccountID, audit.RoleOrganizationAdmin), audit.TeamOwnershipTransferred, team.ID, map[string]any{
		"team":   team.Name,
		"from":   map[string]any{"accountId": t.Source.ID, "displayName": t.Source.DisplayName},
		"to":     map[string]any{"accountId": t.Target.ID, "displayName": t.Target.DisplayName},
		"target": string(team.Target),
		"source": string(team.Source),
	})
}
