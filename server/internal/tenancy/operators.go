package tenancy

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/JoshSLawrence/lookout-v3/server/internal/audit"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
)

// Operator is a Platform operator. The role comes from
// LOOKOUT_PLATFORM_OPERATORS (FromConfig), a grant made in the app (Grant),
// or both.
type Operator struct {
	AccountID    uuid.UUID
	DisplayName  string
	Email        *string
	Username     *string
	LastSignInAt time.Time
	FromConfig   bool
	Grant        *Grant
}

// Grant is a grant of the Platform operator role made in the app.
type Grant struct {
	GrantedAt     time.Time
	GrantedByID   uuid.UUID
	GrantedByName string
}

// requireOperator fails with ErrForbidden unless the Account is a Platform
// operator. The HTTP API checks this too; this keeps the service safe to
// call from anywhere.
func (s *Service) requireOperator(ctx context.Context, accountID uuid.UUID) error {
	acct, err := s.q.GetAccountOperatorStatus(ctx, accountID)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrForbidden
	}
	if err != nil {
		return fmt.Errorf("check the Platform operator role: %w", err)
	}
	if !acct.IsConfigPlatformOperator && !acct.HasPlatformOperatorGrant {
		return ErrForbidden
	}
	return nil
}

// Operators lists every Platform operator.
func (s *Service) Operators(ctx context.Context, operatorID uuid.UUID) ([]Operator, error) {
	if err := s.requireOperator(ctx, operatorID); err != nil {
		return nil, err
	}
	rows, err := s.q.ListPlatformOperators(ctx)
	if err != nil {
		return nil, fmt.Errorf("list Platform operators: %w", err)
	}
	grants, err := s.q.ListPlatformOperatorGrants(ctx)
	if err != nil {
		return nil, fmt.Errorf("list Platform operator grants: %w", err)
	}
	byAccount := make(map[uuid.UUID]*Grant, len(grants))
	for _, g := range grants {
		byAccount[g.AccountID] = &Grant{GrantedAt: g.GrantedAt, GrantedByID: g.GrantedBy, GrantedByName: g.GrantedByName}
	}
	ops := make([]Operator, len(rows))
	for i, r := range rows {
		ops[i] = Operator{
			AccountID:    r.ID,
			DisplayName:  r.DisplayName,
			Email:        r.Email,
			Username:     r.Username,
			LastSignInAt: r.LastSignInAt,
			FromConfig:   r.IsConfigPlatformOperator,
			Grant:        byAccount[r.ID],
		}
	}
	return ops, nil
}

// GrantOperator grants the Platform operator role to the Account whose
// email or username is address, ignoring case. The Account must have signed
// in at least once.
func (s *Service) GrantOperator(ctx context.Context, operatorID uuid.UUID, address string) (Operator, error) {
	if err := s.requireOperator(ctx, operatorID); err != nil {
		return Operator{}, err
	}
	address = strings.TrimSpace(address)
	if address == "" {
		return Operator{}, ErrNotFound
	}
	found, err := s.q.FindAccountsByAddress(ctx, address)
	if err != nil {
		return Operator{}, fmt.Errorf("find Account: %w", err)
	}
	switch {
	case len(found) == 0:
		return Operator{}, ErrNotFound
	case len(found) > 1:
		return Operator{}, ErrAmbiguousAddress
	case found[0].IsConfigPlatformOperator || found[0].HasPlatformOperatorGrant:
		return Operator{}, ErrAlreadyOperator
	}
	target := found[0]

	err = s.inTx(ctx, func(q *dbq.Queries) error {
		err := q.GrantPlatformOperator(ctx, dbq.GrantPlatformOperatorParams{AccountID: target.ID, GrantedBy: operatorID})
		if isUniqueViolation(err, "platform_operator_grants_pkey") {
			return ErrAlreadyOperator
		}
		if err != nil {
			return fmt.Errorf("grant the Platform operator role: %w", err)
		}
		return audit.Record(ctx, q, audit.Entry{
			Actor:      audit.Account(operatorID, audit.RolePlatformOperator),
			Action:     audit.PlatformOperatorGranted,
			TargetType: audit.TargetAccount,
			TargetID:   target.ID.String(),
			Details:    map[string]any{"displayName": target.DisplayName, "address": address},
		})
	})
	if err != nil {
		return Operator{}, err
	}
	ops, err := s.Operators(ctx, operatorID)
	if err != nil {
		return Operator{}, err
	}
	for _, op := range ops {
		if op.AccountID == target.ID {
			return op, nil
		}
	}
	return Operator{}, fmt.Errorf("granted the Platform operator role to Account %s, but it isn't listed", target.ID)
}

// RevokeOperator revokes a Platform operator grant made in the app. It
// can't revoke a Platform operator listed in LOOKOUT_PLATFORM_OPERATORS
// (ErrOperatorFromConfig), or the operator's own role (ErrRevokeSelf).
// Roles are checked on every request, so it takes effect at once.
func (s *Service) RevokeOperator(ctx context.Context, operatorID, accountID uuid.UUID) error {
	if err := s.requireOperator(ctx, operatorID); err != nil {
		return err
	}
	if operatorID == accountID {
		return ErrRevokeSelf
	}
	target, err := s.q.GetAccountOperatorStatus(ctx, accountID)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("read Account: %w", err)
	}
	if target.IsConfigPlatformOperator {
		return ErrOperatorFromConfig
	}
	return s.inTx(ctx, func(q *dbq.Queries) error {
		n, err := q.DeletePlatformOperatorGrant(ctx, accountID)
		if err != nil {
			return fmt.Errorf("revoke the Platform operator role: %w", err)
		}
		if n == 0 {
			return ErrNotFound
		}
		return audit.Record(ctx, q, audit.Entry{
			Actor:      audit.Account(operatorID, audit.RolePlatformOperator),
			Action:     audit.PlatformOperatorRevoked,
			TargetType: audit.TargetAccount,
			TargetID:   accountID.String(),
			Details:    map[string]any{"displayName": target.DisplayName},
		})
	})
}

// PlatformAudit returns a page of the platform audit log.
func (s *Service) PlatformAudit(ctx context.Context, operatorID uuid.UUID, before int64, size int32) (audit.Page, error) {
	if err := s.requireOperator(ctx, operatorID); err != nil {
		return audit.Page{}, err
	}
	return audit.ListPlatform(ctx, s.q, before, size)
}
