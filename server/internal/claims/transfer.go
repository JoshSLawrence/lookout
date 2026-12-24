package claims

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/JoshSLawrence/lookout-v3/server/internal/audit"
	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/entra"
	"github.com/JoshSLawrence/lookout-v3/server/internal/notify"
	"github.com/JoshSLawrence/lookout-v3/server/internal/rotationpolicy"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
	"github.com/JoshSLawrence/lookout-v3/server/internal/vaultcreds"
)

// Transfers (#408, docs/design/proposals/transfer-app-registration.md): a
// claimed app registration moves from the Team that claims it, the giving
// Team, to another, the receiving Team. The claim changes Team and nothing
// else is rebuilt: its Rotation bindings, with their client secrets and
// history, its exemptions and its Notes stay as they are, and nothing
// changes in Entra or Key Vault. A transfer isn't a claim, so the
// receiving Team needs none of the app registration's Entra owners
// (ADR-0004, as amended).
//
// Someone who can manage both Teams, a Team owner of each or an
// Organization admin, transfers at once. A Team owner of the claiming Team
// who can't manage the receiving Team sends a Transfer request instead,
// which a Team owner of the receiving Team, or an Organization admin,
// accepts or declines (transferrequests.go).
//
// A binding has no Team of its own; it follows its app registration's
// claim, so the receiving Team's defaults apply to it from the transfer on
// (ADR-0015). The preview lists, for each binding, every value that
// changes. An own value of one the receiving Team Locks is cleared, as
// locking it does. A binding whose values wouldn't resolve under the
// receiving Team stops the transfer (TransferBlockedError), as it couldn't
// rotate after it. A binding on a Registered vault that isn't shared with
// the receiving Team keeps rotating into it (ADR-0013): sharing is checked
// when a binding is created or moved, and a transfer does neither. A
// rotation in progress finishes with the values it started with.
//
// Transfer works the preview out again under the Organization's lock and
// compares its fingerprint with the one the person confirmed, so what they
// read is what happens (ErrTransferChanged).

// Errors of a transfer, besides tenancy.ErrNotFound, tenancy.ErrForbidden
// (the giving Team's), tenancy.ErrTeamNotFound (the receiving Team),
// ErrNotClaimed, ErrConnectionApp and entra.ErrDeletedInEntra.
var (
	// ErrSameTeam means the receiving Team is the one that claims the app
	// registration already.
	ErrSameTeam = errors.New("the Team already claims the app registration")
	// ErrTransferChanged means what the transfer would do changed since the
	// preview the person confirmed.
	ErrTransferChanged = errors.New("what the transfer does changed since its preview")
	// ErrInvalidNote means a Transfer request's note is too long, or
	// isn't valid text.
	ErrInvalidNote = errors.New("invalid note")
)

// TransferPendingError means the app registration has a pending Transfer
// request, to the Team named Team, which must be decided or cancelled
// before it can be transferred another way.
type TransferPendingError struct {
	Team string
}

func (e *TransferPendingError) Error() string {
	return fmt.Sprintf("a transfer to the %s Team is pending", e.Team)
}

// noPendingTransfer fails with *TransferPendingError if the app
// registration has a pending Transfer request.
func noPendingTransfer(ctx context.Context, q *dbq.Queries, orgID, appID uuid.UUID) error {
	r, err := q.GetPendingTransferRequestOfApp(ctx, dbq.GetPendingTransferRequestOfAppParams{OrganizationID: orgID, AppRegistrationID: appID})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read the app registration's pending Transfer request: %w", err)
	}
	return &TransferPendingError{Team: r.ToTeamName}
}

// TransferBlockedError means some Rotation bindings' values wouldn't
// resolve under the receiving Team's defaults, so they couldn't rotate
// after the transfer. Nothing changed.
type TransferBlockedError struct {
	Team     string
	Bindings []TransferBlock
}

func (e *TransferBlockedError) Error() string {
	return fmt.Sprintf("%d Rotation bindings wouldn't be able to rotate under the %s Team's defaults", len(e.Bindings), e.Team)
}

// TransferValue names one of a Rotation binding's five values.
type TransferValue string

// The values.
const (
	ValueLifetime              TransferValue = "lifetime"
	ValueRotationThreshold     TransferValue = "rotation_threshold"
	ValueHeadsUpOffset         TransferValue = "heads_up_offset"
	ValueDeletionWarningOffset TransferValue = "deletion_warning_offset"
	ValueGracePeriod           TransferValue = "grace_period"
)

// TransferChange is one of a binding's values that a transfer changes: as
// it is, under the giving Team, and as it will be, under the receiving
// Team. OwnValueCleared is whether the binding's own value goes, because
// the receiving Team Locks it.
type TransferChange struct {
	Value           TransferValue        `json:"value"`
	From            rotationpolicy.Value `json:"from"`
	To              rotationpolicy.Value `json:"to"`
	OwnValueCleared bool                 `json:"ownValueCleared"`
}

// VaultRef names a Registered vault.
type VaultRef struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
}

// TransferBinding is a Rotation binding that moves with its app
// registration.
type TransferBinding struct {
	ID                 uuid.UUID `json:"id"`
	VaultURI           string    `json:"vaultUri"`
	KeyVaultSecretName string    `json:"keyVaultSecretName"`
	// RegisteredVault is the Registered vault it's on, or nil for an
	// unregistered vault.
	RegisteredVault *VaultRef `json:"registeredVault"`
	// State is its state: active, failing, broken or paused.
	State string `json:"-"`
	// VaultShared is whether its Registered vault is shared with the
	// receiving Team, or nil on an unregistered vault.
	VaultShared *bool `json:"vaultShared"`
	// Changes are the values that change, in the order pages list them.
	Changes []TransferChange `json:"changes"`
}

// TransferBlock is a Rotation binding whose values wouldn't resolve under
// the receiving Team's defaults, and why.
type TransferBlock struct {
	BindingID uuid.UUID `json:"bindingId"`
	Message   string    `json:"message"`
}

// TeamRef names a Team.
type TeamRef struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
}

// TransferPreview is what transferring an app registration to a Team
// would do, as of now.
type TransferPreview struct {
	FromTeam, ToTeam TeamRef
	// Immediate is whether the acting Account may transfer it at once: it
	// can manage both Teams. Accepting a Transfer request previews it as
	// immediate too.
	Immediate bool
	// SettingsShown is whether the preview shows what the receiving Team's
	// defaults, Locks and vault sharing do to each binding: its Changes,
	// VaultShared and Blocked. A Transfer request's sender sees none of
	// them (forSender).
	SettingsShown bool
	// Fingerprint is what Transfer compares, to refuse a transfer whose
	// preview changed.
	Fingerprint string
	// Exemptions is how many exemptions move: the app registration's own
	// and its client secrets'.
	Exemptions int
	Bindings   []TransferBinding
	// Blocked are the bindings that stop the transfer; it can go ahead
	// only if there are none.
	Blocked []TransferBlock
}

// ChangedBindings is how many bindings have a value that changes.
func (p TransferPreview) ChangedBindings() int {
	n := 0
	for _, b := range p.Bindings {
		if len(b.Changes) > 0 {
			n++
		}
	}
	return n
}

// PreviewTransfer works out what transferring an app registration to the
// Team toTeamID would do. A Team owner of the claiming Team, or an
// Organization admin, may ask: anyone else is refused with
// tenancy.ErrForbidden. Someone who can manage the receiving Team too may
// transfer at once (Immediate), and sees everything. Anyone else would
// send a Transfer request, and sees it as its sender does (forSender):
// the bindings that would move, but not what changes under the receiving
// Team's defaults, its Locks or its vault sharing, which a Team's own page
// shows only to its members (owner's decision, 3 Dec 2026). The receiving
// Team sees them when it accepts (PreviewTransferRequest). A pending
// Transfer request of the app registration is a *TransferPendingError.
func (s *Service) PreviewTransfer(ctx context.Context, m tenancy.Membership, appRegistrationID, toTeamID uuid.UUID) (TransferPreview, error) {
	var out TransferPreview
	err := s.inTx(ctx, func(_ pgx.Tx, q *dbq.Queries) error {
		app, err := s.appRegistration(ctx, q, m, appRegistrationID)
		if err != nil {
			return err
		}
		if err := transferable(app, toTeamID); err != nil {
			return err
		}
		from, err := s.teamOf(ctx, q, m, *app.TeamID)
		if errors.Is(err, tenancy.ErrTeamNotFound) {
			return ErrNotClaimed
		}
		if err != nil {
			return err
		}
		if !canManage(m, from) {
			return tenancy.ErrForbidden
		}
		to, err := s.teamOf(ctx, q, m, toTeamID)
		if err != nil {
			return err
		}
		if err := noPendingTransfer(ctx, q, m.OrgID, app.ID); err != nil {
			return err
		}
		out, err = previewTransfer(ctx, q, m.OrgID, app, TeamRef{from.ID, from.Name}, TeamRef{to.ID, to.Name})
		if err != nil {
			return err
		}
		if canManage(m, to) {
			out.Immediate = true
			return nil
		}
		out, err = out.forSender()
		return err
	})
	return out, err
}

// TransferOutcome is what Transfer did.
type TransferOutcome string

// Outcomes.
const (
	// OutcomeTransferred is a transfer made at once.
	OutcomeTransferred TransferOutcome = "transferred"
	// OutcomeRequested is a Transfer request sent, for the receiving Team
	// to accept or decline.
	OutcomeRequested TransferOutcome = "requested"
)

// Transferred is what a transfer, or the Transfer request it became, did.
type Transferred struct {
	TransferPreview
	Outcome TransferOutcome
	// RequestID is the Transfer request's, for OutcomeRequested.
	RequestID uuid.UUID
}

// Transfer transfers an app registration to the Team toTeamID, as the
// preview whose fingerprint the person confirmed says. The acting Account
// must manage the claiming Team (tenancy.ErrForbidden). If it can manage
// the receiving Team too, it transfers at once; otherwise it sends a
// Transfer request, with note, for a Team owner of the receiving Team or
// an Organization admin to accept or decline, which counts against the
// sender's Request budget (*tenancy.RequestRateLimitedError). Everything is
// checked again under the Organization's lock: a changed preview fails
// with ErrTransferChanged; a transfer at once with blocked bindings with
// *TransferBlockedError; and either, while a Transfer request of the app
// registration is pending, with *TransferPendingError.
//
// At once, in one transaction, it clears the bindings' own values of those
// the receiving Team Locks; moves the claim, and with it the exemptions;
// and records the audit entry, in both Teams' Activity, and an email to
// each Team's Team owners. A Transfer request changes nothing until it's
// accepted: it records its own audit entry and emails the receiving
// Team's Team owners.
func (s *Service) Transfer(ctx context.Context, m tenancy.Membership, appRegistrationID, toTeamID uuid.UUID, fingerprint, note string) (Transferred, error) {
	note, err := cleanText(note, ErrInvalidNote)
	if err != nil {
		return Transferred{}, err
	}
	app, err := s.appRegistration(ctx, s.q, m, appRegistrationID)
	if err != nil {
		return Transferred{}, err
	}
	if err := transferable(app, toTeamID); err != nil {
		return Transferred{}, err
	}
	fromID := *app.TeamID
	var out Transferred
	err = s.inTx(ctx, func(tx pgx.Tx, q *dbq.Queries) error {
		from, err := tenancy.LockTeamManager(ctx, q, m, fromID)
		if errors.Is(err, tenancy.ErrTeamNotFound) {
			// Deleted meanwhile, releasing its claims.
			return ErrNotClaimed
		}
		if err != nil {
			return err
		}
		to, err := tenancy.LockTeam(ctx, q, m, toTeamID)
		if err != nil {
			return err
		}
		app, err := s.lockAppRegistration(ctx, q, m, appRegistrationID)
		if err != nil {
			return err
		}
		claim, err := q.GetClaimForUpdate(ctx, dbq.GetClaimForUpdateParams{OrganizationID: m.OrgID, AppRegistrationID: appRegistrationID})
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && claim.TeamID != fromID) {
			// Released, and maybe claimed again, meanwhile.
			return ErrNotClaimed
		}
		if err != nil {
			return fmt.Errorf("read the claim: %w", err)
		}
		if err := transferable(app, toTeamID); err != nil {
			return err
		}
		if err := noPendingTransfer(ctx, q, m.OrgID, app.ID); err != nil {
			return err
		}
		p, err := previewTransfer(ctx, q, m.OrgID, app, TeamRef{from.TeamID(), from.TeamName()}, TeamRef{to.TeamID(), to.TeamName()})
		if err != nil {
			return err
		}
		if !to.CanManage() {
			if p, err = p.forSender(); err != nil {
				return err
			}
			if p.Fingerprint != fingerprint {
				return ErrTransferChanged
			}
			id, err := s.submitTransfer(ctx, tx, q, m, from, app, p, note)
			out = Transferred{TransferPreview: p, Outcome: OutcomeRequested, RequestID: id}
			return err
		}
		p.Immediate = true
		if p.Fingerprint != fingerprint {
			return ErrTransferChanged
		}
		actor := audit.Account(m.AccountID, audit.RoleOrganizationAdmin)
		if from.TeamRole() == tenancy.TeamRoleOwner && to.TeamRole() == tenancy.TeamRoleOwner {
			actor = audit.Account(m.AccountID, audit.RoleTeamOwner)
		}
		if err := s.moveClaim(ctx, tx, q, m, app, p, actor, nil); err != nil {
			return err
		}
		out = Transferred{TransferPreview: p, Outcome: OutcomeTransferred}
		return nil
	})
	if err != nil {
		return Transferred{}, err
	}
	s.log.InfoContext(ctx, "transferred an app registration", "organization_id", m.OrgID, "app_registration_id", appRegistrationID,
		"from_team_id", fromID, "to_team_id", toTeamID, "bindings", len(out.Bindings), "outcome", out.Outcome)
	return out, nil
}

// moveClaim makes the transfer that p, worked out under the
// Organization's lock in q's transaction tx, previews: unless a binding
// blocks it (*TransferBlockedError), it clears the bindings' own values
// the receiving Team Locks, moves the claim to the receiving Team, as the
// acting Account's, and records the audit entry and both Teams' emails.
// request is the Transfer request it accepts, or nil for a transfer at
// once.
func (s *Service) moveClaim(ctx context.Context, tx pgx.Tx, q *dbq.Queries, m tenancy.Membership, app dbq.AppRegistrationView,
	p TransferPreview, actor audit.Actor, request *uuid.UUID,
) error {
	if len(p.Blocked) > 0 {
		return &TransferBlockedError{Team: p.ToTeam.Name, Bindings: p.Blocked}
	}
	cleared, err := s.clearLockedOwnValues(ctx, q, m.OrgID, app.ID, p)
	if err != nil {
		return err
	}
	n, err := q.TransferClaim(ctx, dbq.TransferClaimParams{
		OrganizationID: m.OrgID, AppRegistrationID: app.ID, FromTeamID: p.FromTeam.ID, ToTeamID: p.ToTeam.ID, ClaimedBy: &m.AccountID,
	})
	if err != nil {
		return fmt.Errorf("move the claim: %w", err)
	}
	if n == 0 {
		return ErrNotClaimed
	}
	if err := s.auditTransfer(ctx, q, m.OrgID, app, p, cleared, actor, request); err != nil {
		return err
	}
	return s.emailTransfer(ctx, tx, q, m, app, p)
}

// transferable fails unless app may be transferred to the Team toTeamID,
// as far as app alone says.
func transferable(app dbq.AppRegistrationView, toTeamID uuid.UUID) error {
	switch {
	case app.IsEntraConnection || app.IsMailConnection || app.IsKeyVaultConnection:
		return ErrConnectionApp
	case app.TeamID == nil:
		return ErrNotClaimed
	case *app.TeamID == toTeamID:
		return ErrSameTeam
	case app.DeletedInEntraAt != nil:
		return entra.ErrDeletedInEntra
	}
	return nil
}

// teamOf reads one of the Organization's Teams, with the acting Account's
// role in it.
func (s *Service) teamOf(ctx context.Context, q *dbq.Queries, m tenancy.Membership, teamID uuid.UUID) (dbq.GetTeamRow, error) {
	team, err := q.GetTeam(ctx, dbq.GetTeamParams{OrganizationID: m.OrgID, AccountID: m.AccountID, TeamID: teamID})
	if errors.Is(err, pgx.ErrNoRows) {
		return dbq.GetTeamRow{}, tenancy.ErrTeamNotFound
	}
	if err != nil {
		return dbq.GetTeamRow{}, fmt.Errorf("read Team: %w", err)
	}
	return team, nil
}

// canManage reports whether the member is a Team owner of team or an
// Organization admin, as read outside a lock: Transfer checks again under
// it.
func canManage(m tenancy.Membership, team dbq.GetTeamRow) bool {
	return m.IsAdmin() || (team.MyRole != nil && tenancy.TeamRole(*team.MyRole) == tenancy.TeamRoleOwner)
}

// previewTransfer works out, through q, what transferring app from the Team
// from to the Team to does, with its fingerprint. Immediate is left for the
// caller.
func previewTransfer(ctx context.Context, q *dbq.Queries, orgID uuid.UUID, app dbq.AppRegistrationView, from, to TeamRef) (TransferPreview, error) {
	d, err := tenancy.LoadDefaults(ctx, q, orgID)
	if err != nil {
		return TransferPreview{}, err
	}
	fromDefaults, err := tenancy.LoadTeamDefaults(ctx, q, orgID, &from.ID)
	if err != nil {
		return TransferPreview{}, err
	}
	toDefaults, err := tenancy.LoadTeamDefaults(ctx, q, orgID, &to.ID)
	if err != nil {
		return TransferPreview{}, err
	}
	pol, err := q.GetEntraTenantPolicy(ctx, dbq.GetEntraTenantPolicyParams{OrganizationID: orgID, TenantID: app.EntraTenantID})
	if err != nil {
		return TransferPreview{}, fmt.Errorf("read the Entra tenant's policy: %w", err)
	}
	rows, err := q.ListTransferBindings(ctx, dbq.ListTransferBindingsParams{OrganizationID: orgID, AppRegistrationID: app.ID, ToTeamID: to.ID})
	if err != nil {
		return TransferPreview{}, fmt.Errorf("list the app registration's Rotation bindings: %w", err)
	}
	exemptions, err := q.CountExemptionsOfApp(ctx, dbq.CountExemptionsOfAppParams{OrganizationID: orgID, AppRegistrationID: app.ID})
	if err != nil {
		return TransferPreview{}, fmt.Errorf("count the app registration's exemptions: %w", err)
	}
	p := TransferPreview{FromTeam: from, ToTeam: to, Exemptions: int(exemptions), SettingsShown: true}
	p.Bindings, p.Blocked = planBindings(d.Defaults, fromDefaults, toDefaults, tenantPolicy(pol), rows)
	p.Fingerprint, err = p.fingerprint()
	return p, err
}

// planBindings works out, for each binding, the values that change when its
// Team's defaults go from from to to, under the Organization defaults d and
// the Entra tenant's policy, and which bindings' values wouldn't resolve
// under to. rotationpolicy's layering is the one rule: this only compares
// its answers.
func planBindings(d rotationpolicy.Defaults, from, to rotationpolicy.TeamDefaults, policy rotationpolicy.TenantPolicy,
	rows []dbq.ListTransferBindingsRow,
) ([]TransferBinding, []TransferBlock) {
	bindings := make([]TransferBinding, len(rows))
	var blocked []TransferBlock
	for i, r := range rows {
		own := rotationpolicy.Overrides{
			LifetimeDays: intOf(r.LifetimeDays), RotationThresholdDays: intOf(r.RotationThresholdDays),
			HeadsUpOffsetDays: intOf(r.HeadsUpOffsetDays), DeletionWarningOffsetDays: intOf(r.DeletionWarningOffsetDays),
			GracePeriodDays: intOf(r.GracePeriodDays),
		}
		kept := own.WithoutLockedBy(d, to)
		was, will := rotationpolicy.Layer(d, from, own), rotationpolicy.Layer(d, to, kept)
		b := TransferBinding{ID: r.ID, VaultURI: r.VaultUri, KeyVaultSecretName: r.KeyVaultSecretName, State: r.State, Changes: []TransferChange{}}
		if r.RegisteredVaultID != nil && r.RegisteredVaultName != nil {
			shared := r.VaultShared
			b.RegisteredVault, b.VaultShared = &VaultRef{ID: *r.RegisteredVaultID, Name: *r.RegisteredVaultName}, &shared
		}
		for _, x := range []struct {
			value      TransferValue
			from, to   rotationpolicy.Value
			own, after *int
		}{
			{ValueLifetime, was.Lifetime, will.Lifetime, own.LifetimeDays, kept.LifetimeDays},
			{ValueRotationThreshold, was.RotationThreshold, will.RotationThreshold, own.RotationThresholdDays, kept.RotationThresholdDays},
			{ValueHeadsUpOffset, was.HeadsUpOffset, will.HeadsUpOffset, own.HeadsUpOffsetDays, kept.HeadsUpOffsetDays},
			{ValueDeletionWarningOffset, was.DeletionWarningOffset, will.DeletionWarningOffset, own.DeletionWarningOffsetDays, kept.DeletionWarningOffsetDays},
			{ValueGracePeriod, was.GracePeriod, will.GracePeriod, own.GracePeriodDays, kept.GracePeriodDays},
		} {
			cleared := x.own != nil && x.after == nil
			if x.from.Days != x.to.Days || cleared {
				b.Changes = append(b.Changes, TransferChange{Value: x.value, From: x.from, To: x.to, OwnValueCleared: cleared})
			}
		}
		if _, err := rotationpolicy.ResolveTeam(d, to, kept, policy); err != nil {
			blocked = append(blocked, TransferBlock{BindingID: r.ID, Message: err.Error()})
		}
		bindings[i] = b
	}
	return bindings, blocked
}

// fingerprint is a hash of everything the preview shows that the transfer
// acts on: the Teams, the exemptions, and each binding's changes and
// whether it blocks. A binding's state isn't part of it, as a rotation
// changes it without changing what the transfer does.
func (p TransferPreview) fingerprint() (string, error) {
	raw, err := json.Marshal(struct {
		From, To   uuid.UUID
		Exemptions int
		Bindings   []TransferBinding
		Blocked    []TransferBlock
	}{p.FromTeam.ID, p.ToTeam.ID, p.Exemptions, p.Bindings, p.Blocked})
	if err != nil {
		return "", fmt.Errorf("fingerprint the transfer: %w", err)
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:16]), nil
}

// forSender is the preview as a Transfer request's sender sees it, who
// can't manage the receiving Team: the bindings that would move, with no
// Changes, VaultShared or Blocked, which would tell the receiving Team's
// defaults, Locks and vault sharing, and a fingerprint of only what's
// left, so it changes with nothing the sender can't see.
func (p TransferPreview) forSender() (TransferPreview, error) {
	out := p
	out.Immediate, out.SettingsShown = false, false
	out.Bindings = make([]TransferBinding, len(p.Bindings))
	for i, b := range p.Bindings {
		b.Changes, b.VaultShared = []TransferChange{}, nil
		out.Bindings[i] = b
	}
	out.Blocked = []TransferBlock{}
	var err error
	out.Fingerprint, err = out.fingerprint()
	return out, err
}

// clearLockedOwnValues clears the bindings' own values that the preview p
// says go, which are those the receiving Team, or the Organization, Locks,
// and returns how many.
func (s *Service) clearLockedOwnValues(ctx context.Context, q *dbq.Queries, orgID, appID uuid.UUID, p TransferPreview) (int, error) {
	var clear dbq.ClearAppBindingOverridesParams
	n := 0
	for _, b := range p.Bindings {
		for _, c := range b.Changes {
			if !c.OwnValueCleared {
				continue
			}
			n++
			switch c.Value {
			case ValueLifetime:
				clear.Lifetime = true
			case ValueRotationThreshold:
				clear.RotationThreshold = true
			case ValueHeadsUpOffset:
				clear.HeadsUpOffset = true
			case ValueDeletionWarningOffset:
				clear.DeletionWarningOffset = true
			case ValueGracePeriod:
				clear.GracePeriod = true
			}
		}
	}
	if n == 0 {
		return 0, nil
	}
	// A value Locked for one binding is Locked for all of them, so clearing
	// it from every binding clears no more than the preview says.
	clear.OrganizationID, clear.AppRegistrationID = orgID, appID
	if _, err := q.ClearAppBindingOverrides(ctx, clear); err != nil {
		return 0, fmt.Errorf("clear the Rotation bindings' own values the receiving Team Locks: %w", err)
	}
	return n, nil
}

// auditTransfer records the transfer, at once or of the Transfer request
// request accepts: related to the receiving Team, and to
// the giving Team as its other Team, so it's in both Teams' Activity. Each
// binding names its Registered vault and, for Organization admins, its
// vault's connection, as other binding entries do.
func (s *Service) auditTransfer(ctx context.Context, q *dbq.Queries, orgID uuid.UUID, app dbq.AppRegistrationView, p TransferPreview,
	cleared int, actor audit.Actor, request *uuid.UUID,
) error {
	bindings := make([]map[string]any, len(p.Bindings))
	for i, b := range p.Bindings {
		d := map[string]any{
			"bindingId": b.ID.String(), "vaultUri": b.VaultURI, "keyVaultSecretName": b.KeyVaultSecretName,
			"vaultShared": b.VaultShared, "changes": b.Changes,
		}
		if v := b.RegisteredVault; v != nil {
			audit.BindingVaultDetails(d, &v.ID, &v.Name)
		} else {
			audit.BindingVaultDetails(d, nil, nil)
		}
		c, err := q.GetBindingVaultConnection(ctx, b.ID)
		if err != nil {
			return fmt.Errorf("read the connection of the binding's vault: %w", err)
		}
		ref := vaultcreds.EntraRef(c.TenantID)
		if c.KeyVaultConnectionID != nil {
			ref = vaultcreds.KeyVaultRef(*c.KeyVaultConnectionID)
		}
		d["vaultConnectionKind"], d["vaultConnectionId"] = string(ref.Kind), ref.ID.String()
		d["vaultConnectionEntraTenantId"], d["vaultConnection"] = c.TenantID.String(), c.DisplayName
		bindings[i] = d
	}
	details := appDetails(app)
	details["teamId"] = map[string]any{"from": p.FromTeam.ID.String(), "to": p.ToTeam.ID.String()}
	details["team"] = map[string]any{"from": p.FromTeam.Name, "to": p.ToTeam.Name}
	details["method"] = "direct"
	if request != nil {
		details["method"], details["transferRequestId"] = "transfer_request", request.String()
	}
	details["bindings"] = bindings
	details["ownValuesCleared"] = cleared
	details["exemptions"] = p.Exemptions
	related := audit.ForAppRegistration(app.ID, app.EntraTenantID, &p.ToTeam.ID)
	related.OtherTeam = &p.FromTeam.ID
	return audit.Record(ctx, q, audit.Entry{
		Organization: &orgID, Actor: actor, Action: audit.AppRegistrationTransferred,
		TargetType: audit.TargetAppRegistration, TargetID: app.ID.String(), Related: related, Details: details,
	})
}

// emailTransfer emails each Team's Team owners that the app registration
// moved, the receiving Team's with how many bindings' settings changed.
func (s *Service) emailTransfer(ctx context.Context, tx pgx.Tx, q *dbq.Queries, m tenancy.Membership, app dbq.AppRegistrationView, p TransferPreview) error {
	by, err := displayName(ctx, q, m.AccountID)
	if err != nil {
		return err
	}
	for _, team := range []TeamRef{p.FromTeam, p.ToTeam} {
		receiving := team.ID == p.ToTeam.ID
		data := notify.AppRegistrationTransferredData{
			OrganizationName: m.Name, AppRegistrationName: app.DisplayName, FromTeam: p.FromTeam.Name, ToTeam: p.ToTeam.Name,
			Receiving: receiving, TransferredBy: by, Bindings: len(p.Bindings), Exemptions: p.Exemptions,
			AppRegistrationURL: s.appRegistrationURL(m, app.ID),
		}
		if receiving {
			data.ChangedBindings = p.ChangedBindings()
		}
		if _, err := s.recorder.Record(ctx, tx, m.OrgID, notify.Event{
			Kind: notify.KindAppRegistrationTransferred, TeamOwnersOf: &team.ID, Data: data,
		}); err != nil {
			return err
		}
	}
	return nil
}

// tenantPolicy is the Entra tenant's passwordLifetime policy, as
// rotationpolicy takes it, if Lookout knows one.
func tenantPolicy(pol dbq.GetEntraTenantPolicyRow) rotationpolicy.TenantPolicy {
	p := rotationpolicy.TenantPolicy{EntraTenant: pol.DisplayName}
	if pol.PasswordLifetimeStatus == string(azure.PasswordLifetimeSet) && pol.PasswordLifetimeDays != nil {
		d := int(*pol.PasswordLifetimeDays)
		p.MaxPasswordLifetimeDays = &d
	}
	return p
}

func intOf(x *int32) *int {
	if x == nil {
		return nil
	}
	v := int(*x)
	return &v
}
