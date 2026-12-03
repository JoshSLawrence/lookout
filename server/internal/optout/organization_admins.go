package optout

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/JoshSLawrence/lookout-v3/server/internal/audit"
	"github.com/JoshSLawrence/lookout-v3/server/internal/cursor"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/notify"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
)

// An Organization admin's Opt-outs (GLOSSARY.md): each one's choice not to
// receive one group of Organization admin email (notify.AdminGroups), the
// email Lookout sends to every Organization admin because they're one. As
// for a Team's, every group starts on, and on is the absence of a row.
//
// An Opt-out removes the admin from the Organization admin path only.
// Package notify applies it before it deduplicates recipients, so a Team
// they're on, or their own Subscription, still reaches them. Nothing keeps
// a group from reaching nobody: every admin can turn every group off.
//
// Each Organization admin reads and changes only their own; every
// Organization admin sees everyone's, by name, read-only, a page at a time
// (AdminChoices). Each change is audited, in the Organization's audit log.
// They end when the admin stops being one: leaving the Organization
// deletes them (the table's foreign key), and so does being made a member
// (tenancy.SetMemberRole).

// AdminMine returns which groups of Organization admin email the
// Organization admin in m gets. Only Organization admins have any: anyone
// else gets tenancy.ErrForbidden.
func (s *Service) AdminMine(ctx context.Context, m tenancy.Membership) (AdminReceives, error) {
	if !m.IsAdmin() {
		return AdminReceives{}, tenancy.ErrForbidden
	}
	return adminMineIn(ctx, s.q, m)
}

// SetAdminMine changes which groups of Organization admin email the
// Organization admin in m gets, and returns what they get now. Only
// Organization admins can, each for themselves: anyone else gets
// tenancy.ErrForbidden, checked again under the Organization's lock. Each
// group that changes is audited; saving the same choices again records
// nothing.
func (s *Service) SetAdminMine(ctx context.Context, m tenancy.Membership, want AdminReceives) (AdminReceives, error) {
	if !m.IsAdmin() {
		return AdminReceives{}, tenancy.ErrForbidden
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return AdminReceives{}, fmt.Errorf("begin transaction: %w", err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	q := s.q.WithTx(tx)

	// Under the lock, a role change can't end their Opt-outs as they're
	// saved, or leave a row for someone who is no longer an admin.
	if err := tenancy.LockAsAdmin(ctx, q, m); err != nil {
		return AdminReceives{}, err
	}
	stored, err := adminMineIn(ctx, q, m)
	if err != nil {
		return AdminReceives{}, err
	}
	for _, g := range notify.AdminGroups {
		receiving := want.Of(g)
		if stored.Of(g) == receiving {
			continue
		}
		if receiving {
			err = q.DeleteOrganizationAdminEmailOptOut(ctx, dbq.DeleteOrganizationAdminEmailOptOutParams{
				OrganizationID: m.OrgID, AccountID: m.AccountID, EmailGroup: string(g),
			})
		} else {
			err = q.AddOrganizationAdminEmailOptOut(ctx, dbq.AddOrganizationAdminEmailOptOutParams{
				OrganizationID: m.OrgID, AccountID: m.AccountID, EmailGroup: string(g),
			})
		}
		if err != nil {
			return AdminReceives{}, fmt.Errorf("save your choice for Organization admin email: %w", err)
		}
		if err := audit.Record(ctx, q, audit.Entry{
			Organization: &m.OrgID,
			Actor:        m.Actor(),
			Action:       audit.OrganizationAdminEmailOptOutChanged,
			TargetType:   audit.TargetOrganization,
			TargetID:     m.OrgID.String(),
			Details:      map[string]any{"group": string(g), "receiving": receiving},
		}); err != nil {
			return AdminReceives{}, err
		}
	}
	after, err := adminMineIn(ctx, q, m)
	if err != nil {
		return AdminReceives{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return AdminReceives{}, fmt.Errorf("commit: %w", err)
	}
	return after, nil
}

// adminMineIn is what the Account in m gets of Organization admin email,
// read through q.
func adminMineIn(ctx context.Context, q *dbq.Queries, m tenancy.Membership) (AdminReceives, error) {
	r, err := q.GetMyOrganizationAdminEmail(ctx, dbq.GetMyOrganizationAdminEmailParams{OrganizationID: m.OrgID, AccountID: m.AccountID})
	if err != nil {
		return AdminReceives{}, fmt.Errorf("read your choices for Organization admin email: %w", err)
	}
	return AdminReceives{Routine: !r.RoutineOff, Attention: !r.AttentionOff, ClaimRequests: !r.ClaimRequestsOff}, nil
}

// AdminCounts are a number for each group of Organization admin email.
type AdminCounts struct {
	Routine, Attention, ClaimRequests int
}

// AdminReceiving is how many Organization admins get Organization admin
// email.
type AdminReceiving struct {
	// Admins counts the Organization admins Lookout can email: those with
	// an email address or UPN.
	Admins int
	// Receiving counts, for each group, those of them who get it.
	Receiving AdminCounts
}

// AdminReceiving returns how many Organization admins get each group of
// Organization admin email. Only Organization admins may read it: anyone
// else gets tenancy.ErrForbidden.
func (s *Service) AdminReceiving(ctx context.Context, m tenancy.Membership) (AdminReceiving, error) {
	if !m.IsAdmin() {
		return AdminReceiving{}, tenancy.ErrForbidden
	}
	r, err := s.q.CountOrganizationAdminEmailReceiving(ctx, m.OrgID)
	if err != nil {
		return AdminReceiving{}, fmt.Errorf("count who gets Organization admin email: %w", err)
	}
	return AdminReceiving{
		Admins:    int(r.Admins),
		Receiving: AdminCounts{Routine: int(r.Routine), Attention: int(r.Attention), ClaimRequests: int(r.ClaimRequests)},
	}, nil
}

// Bounds on listing Organization admins' choices, as every paged list has
// them (lists-at-scale.md §4.2).
const (
	// DefaultAdminChoiceLimit is how many choices the API lists when the
	// request doesn't say.
	DefaultAdminChoiceLimit = 25
	// MaxAdminChoiceLimit is the most choices AdminChoices returns at once.
	MaxAdminChoiceLimit = 100
)

// maxAdminChoiceCursorName is the longest folded name a choices cursor may
// hold, in bytes, as for the member directory's.
const maxAdminChoiceCursorName = 4096

// ErrInvalidAdminChoiceLimit means an AdminChoiceFilter's Limit is out of
// bounds.
var ErrInvalidAdminChoiceLimit = fmt.Errorf("limit must be between 1 and %d", MaxAdminChoiceLimit)

// ErrInvalidAdminChoiceCursor means an AdminChoiceFilter's After isn't a
// cursor AdminChoices gave out.
var ErrInvalidAdminChoiceCursor = errors.New("invalid Organization admin choices cursor")

// AdminChoiceFilter is which page of the Organization admins' choices
// AdminChoices returns.
type AdminChoiceFilter struct {
	// Limit is the most choices to return, from 1 to MaxAdminChoiceLimit.
	Limit int
	// After is the Next of the page before, or "" for the first page.
	After string
}

// AdminChoice is one Organization admin's choices about Organization admin
// email, as every Organization admin sees them.
type AdminChoice struct {
	AccountID   uuid.UUID
	DisplayName string
	Receives    AdminReceives
}

// AdminChoiceList is one page of the Organization admins' choices.
type AdminChoiceList struct {
	Choices []AdminChoice
	// Total is how many Organization admins there are, with or without an
	// address, on every page.
	Total int
	// Next is the cursor for the next page, or "" on the last one.
	Next string
}

// adminChoiceCursor is where a page of the choices ends: the last admin's
// folded display name and Account ID.
type adminChoiceCursor struct {
	Name string    `json:"n"`
	ID   uuid.UUID `json:"i"`
}

// AdminChoices returns a page of every Organization admin's choices about
// Organization admin email, by name, with or without an address, as every
// Organization admin may see them (admin-email.md D8). Only Organization
// admins may: anyone else gets tenancy.ErrForbidden, before f is looked at.
// It returns ErrInvalidAdminChoiceLimit for a limit out of bounds, and
// ErrInvalidAdminChoiceCursor for an After it didn't give out.
func (s *Service) AdminChoices(ctx context.Context, m tenancy.Membership, f AdminChoiceFilter) (AdminChoiceList, error) {
	if !m.IsAdmin() {
		return AdminChoiceList{}, tenancy.ErrForbidden
	}
	if f.Limit < 1 || f.Limit > MaxAdminChoiceLimit {
		return AdminChoiceList{}, ErrInvalidAdminChoiceLimit
	}
	var after *adminChoiceCursor
	if f.After != "" {
		c, ok := cursor.Decode(f.After, func(c adminChoiceCursor) bool {
			return c.ID != uuid.Nil && cursor.Text(c.Name, maxAdminChoiceCursorName)
		})
		if !ok {
			return AdminChoiceList{}, ErrInvalidAdminChoiceCursor
		}
		after = &c
	}
	// The page, and one more, which says whether there's a next page.
	size := int32(f.Limit) + 1
	var out AdminChoiceList
	var rows []dbq.ListOrganizationAdminEmailChoicesRow
	// One snapshot, so the total and the page agree.
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		total, err := q.CountAdmins(ctx, m.OrgID)
		if err != nil {
			return fmt.Errorf("count Organization admins: %w", err)
		}
		out.Total = int(total)
		if after == nil {
			rows, err = q.ListOrganizationAdminEmailChoices(ctx, dbq.ListOrganizationAdminEmailChoicesParams{OrganizationID: m.OrgID, PageSize: size})
		} else {
			var later []dbq.ListOrganizationAdminEmailChoicesAfterRow
			later, err = q.ListOrganizationAdminEmailChoicesAfter(ctx, dbq.ListOrganizationAdminEmailChoicesAfterParams{
				OrganizationID: m.OrgID, AfterName: after.Name, AfterID: after.ID, PageSize: size,
			})
			rows = make([]dbq.ListOrganizationAdminEmailChoicesRow, len(later))
			for i, r := range later {
				rows[i] = dbq.ListOrganizationAdminEmailChoicesRow(r)
			}
		}
		if err != nil {
			return fmt.Errorf("list Organization admins' choices: %w", err)
		}
		return nil
	})
	if err != nil {
		return AdminChoiceList{}, err
	}
	if len(rows) > f.Limit {
		rows = rows[:f.Limit]
		last := rows[len(rows)-1]
		out.Next = cursor.Encode(adminChoiceCursor{Name: last.SortName, ID: last.ID})
	}
	out.Choices = make([]AdminChoice, len(rows))
	for i, r := range rows {
		out.Choices[i] = AdminChoice{
			AccountID: r.ID, DisplayName: r.DisplayName,
			Receives: AdminReceives{Routine: !r.RoutineOff, Attention: !r.AttentionOff, ClaimRequests: !r.ClaimRequestsOff},
		}
	}
	return out, nil
}
