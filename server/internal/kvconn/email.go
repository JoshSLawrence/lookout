package kvconn

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/notify"
	"github.com/JoshSLawrence/lookout-v3/server/internal/rotationpolicy"
	"github.com/JoshSLawrence/lookout-v3/server/internal/vaulthealth"
)

// Recorder records notification events in a transaction. *notify.Recorder
// implements it.
type Recorder interface {
	Record(ctx context.Context, tx pgx.Tx, orgID uuid.UUID, e notify.Event) (uuid.UUID, error)
}

var _ Recorder = (*notify.Recorder)(nil)

// Emailer records the emails about health. PublicBaseURL is
// LOOKOUT_PUBLIC_BASE_URL, which they link to. With no Recorder, it records
// nothing.
type Emailer struct {
	Recorder      Recorder
	PublicBaseURL string
}

// How a connection came to work again, as its email says it.
const (
	HowSaved   = "An Organization admin saved a new client secret."
	HowRotated = "Lookout rotated the connection’s client secret."
)

// maxVaultNames is how many of a connection's vaults an email names.
const maxVaultNames = 5

// Connection records, in tx, the email that a Key Vault connection's health is
// due, if it's due one (vaulthealth.Decide): it's called wherever a check of
// it, or what counts as one, has just been stored, after prev, with the
// connection locked. how is how it was made to work, if it's known.
func (e Emailer) Connection(ctx context.Context, tx pgx.Tx, q *dbq.Queries, org, id uuid.UUID, prev vaulthealth.State, how string) error {
	if e.Recorder == nil {
		return nil
	}
	row, err := q.GetKeyVaultConnectionForEmail(ctx, dbq.GetKeyVaultConnectionForEmailParams{OrganizationID: org, ID: id})
	if err != nil {
		return fmt.Errorf("read the Key Vault connection's health: %w", err)
	}
	s := vaulthealth.State{TestedAt: row.LastCheckedAt, Problem: row.LastCheckProblem, FirstFailure: row.FirstFailureAt, Since: row.FailingSince}
	emailed := vaulthealth.Emailed{FailingAt: row.FailingNotifiedAt, Since: row.NotifiedFailingSince, RecoveredAt: row.RecoveredNotifiedAt}
	email := vaulthealth.Decide(s, emailed, false)
	if email == vaulthealth.NoEmail {
		return nil
	}
	vaults, err := q.ListRegisteredVaultsUsingKeyVaultConnection(ctx, dbq.ListRegisteredVaultsUsingKeyVaultConnectionParams{OrganizationID: org, KeyVaultConnectionID: id})
	if err != nil {
		return fmt.Errorf("list the Registered vaults that use the Key Vault connection: %w", err)
	}
	rotations, err := CountRotations(ctx, q, org, nil, &id)
	if err != nil {
		return err
	}
	effect := vaulthealth.EffectOnConnection(len(vaults), rotations.Bindings, rotations.Unregistered)
	data := notify.CheckData{
		OrganizationName: row.OrganizationName, Kind: "Key Vault connection", Label: "Connection",
		Name: row.DisplayName, Object: "the Key Vault connection " + row.DisplayName, Noun: "the connection", Open: "Open the connection’s settings",
		URL: e.URL(row.OrganizationSlug, "/key-vaults/connections#"+id.String()),
	}
	if email == vaulthealth.EmailFailing {
		p := azure.ConnectionProblem(*s.Problem)
		data.ClientID, data.Summary, data.Verdict = row.ClientID.String(), vaulthealth.CauseOfConnection(*s.Problem).Is, effect.Verdict
		failing := rotations.Failing(notify.CheckFailingData{
			CheckData: data, Stops: effect.Stops, Writes: effect.Writes, Advice: p.KeyVaultAdvice(),
			FailingSince: *s.FailingSince(), LastRecoveredAt: emailed.HeldBack(*s.FailingSince()), Vaults: someOf(vaults),
		}, *s.TestedAt)
		err = e.Failing(ctx, tx, org, failing)
	} else {
		if prev.Problem != nil {
			data.Summary = vaulthealth.CauseOfConnection(*prev.Problem).Was
		} else {
			// It worked before this.
			how = ""
		}
		data.Verdict = effect.Recovered
		err = e.Recovered(ctx, tx, org, notify.CheckRecoveredData{
			CheckData: data, FailingSince: *emailed.Since, RecoveredAt: vaulthealth.RecoveredAt(prev, s), How: how, Resume: effect.Resume,
		})
	}
	if err != nil {
		return err
	}
	after := emailed.After(email, s)
	if err := q.SetKeyVaultConnectionEmailed(ctx, dbq.SetKeyVaultConnectionEmailedParams{
		OrganizationID: org, ID: id, FailingNotifiedAt: after.FailingAt, NotifiedFailingSince: after.Since, RecoveredNotifiedAt: after.RecoveredAt,
	}); err != nil {
		return fmt.Errorf("store that the Key Vault connection's health was emailed: %w", err)
	}
	return nil
}

// URL is the address of a page of the Organization with this slug, or "" if
// Lookout doesn't know its own.
func (e Emailer) URL(slug, page string) string {
	if e.PublicBaseURL == "" {
		return ""
	}
	return e.PublicBaseURL + "/o/" + slug + page
}

func (e Emailer) record(ctx context.Context, tx pgx.Tx, org uuid.UUID, kind notify.Kind, data any) error {
	_, err := e.Recorder.Record(ctx, tx, org, notify.Event{Kind: kind, OrganizationAdmins: true, Data: data})
	return err
}

// Failing records the email that something is failing, and Recovered that it
// works again, to every Organization admin.
func (e Emailer) Failing(ctx context.Context, tx pgx.Tx, org uuid.UUID, data notify.CheckFailingData) error {
	return e.record(ctx, tx, org, notify.KindCheckFailing, data)
}

// Recovered is as Failing.
func (e Emailer) Recovered(ctx context.Context, tx pgx.Tx, org uuid.UUID, data notify.CheckRecoveredData) error {
	return e.record(ctx, tx, org, notify.KindCheckRecovered, data)
}

// Rotations are the Rotation bindings that write to a vault, or to those that a
// connection reaches.
type Rotations struct {
	// Bindings counts them, and Unregistered those of them on unregistered
	// vaults.
	Bindings, Unregistered int
	// NextAt is when the first of them is due to rotate, or nil if none is.
	NextAt *time.Time
}

// CountRotations counts the Rotation bindings on a Registered vault, or those
// that reach one, or an unregistered vault, with a Key Vault connection.
func CountRotations(ctx context.Context, q *dbq.Queries, org uuid.UUID, vault, connection *uuid.UUID) (Rotations, error) {
	row, err := q.CountRotationsReaching(ctx, dbq.CountRotationsReachingParams{
		OrganizationID: org, RegisteredVaultID: vault, KeyVaultConnectionID: connection, BuiltinThresholdDays: builtinThresholdDays,
	})
	if err != nil {
		return Rotations{}, fmt.Errorf("count the Rotation bindings: %w", err)
	}
	r := Rotations{Bindings: int(row.Bindings), Unregistered: int(row.Unregistered)}
	if !row.NextRotationAt.IsZero() {
		r.NextAt = &row.NextRotationAt
	}
	return r, nil
}

// builtinThresholdDays is the built-in Rotation threshold, for Organizations
// that never saved their own, as queries take it.
var builtinThresholdDays = int32(rotationpolicy.Builtin().RotationThreshold.Days)

// Failing is d, with the Rotation bindings as they are at at.
func (r Rotations) Failing(d notify.CheckFailingData, at time.Time) notify.CheckFailingData {
	d.Bindings = r.Bindings
	if r.NextAt != nil {
		d.RotationDue = !r.NextAt.After(at)
		if !d.RotationDue {
			d.NextRotationAt = r.NextAt
		}
	}
	return d
}

// someOf is the first few of some vaults' names.
func someOf(names []string) string {
	if len(names) <= maxVaultNames {
		return strings.Join(names, ", ")
	}
	return fmt.Sprintf("%s and %d more", strings.Join(names[:maxVaultNames], ", "), len(names)-maxVaultNames)
}
