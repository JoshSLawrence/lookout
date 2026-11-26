package keyvaults

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/kvconn"
	"github.com/JoshSLawrence/lookout-v3/server/internal/notify"
	"github.com/JoshSLawrence/lookout-v3/server/internal/vaultcreds"
	"github.com/JoshSLawrence/lookout-v3/server/internal/vaulthealth"
)

// email records, in tx, the email that a Registered vault's health is due, if
// it's due one (vaulthealth.Decide): it's called wherever a check of it, or what
// counts as one, has just been stored, after prev, with the vault locked. how is
// how it was made to work, if it's known.
func (s *Service) email(ctx context.Context, tx pgx.Tx, q *dbq.Queries, org, id uuid.UUID, prev vaulthealth.State, how string) error {
	if s.Email.Recorder == nil {
		return nil
	}
	row, err := q.GetRegisteredVaultForEmail(ctx, dbq.GetRegisteredVaultForEmailParams{OrganizationID: org, ID: id})
	if err != nil {
		return fmt.Errorf("read the Registered vault's health: %w", err)
	}
	st := vaulthealth.OfRow(row.LastTestedAt, row.LastTestedClientID, row.ClientID, row.LastTestProblem, row.FirstFailureAt, row.FailingSince)
	emailed := vaulthealth.Emailed{Since: row.NotifiedFailingSince, RecoveredAt: row.RecoveredNotifiedAt}
	// One stored by a Lookout from before which knew, if it got no token, is taken
	// to have got none from Entra.
	vault := vaulthealth.Vault{State: st, NoToken: row.LastTestNoToken == nil || *row.LastTestNoToken}
	email := vaulthealth.Decide(st, emailed, !vault.Emails())
	if email == vaulthealth.NoEmail {
		return nil
	}
	rotations, err := kvconn.CountRotations(ctx, q, org, &id, nil)
	if err != nil {
		return err
	}
	conn := vaultcreds.Connection{TenantID: row.ConnectionTenantID, DisplayName: row.ConnectionName, ClientID: row.ClientID}
	if ref := vaultcreds.RefOf(row.EntraTenantID, row.KeyVaultConnectionID); ref != nil {
		conn.Ref = *ref
	}
	data := notify.CheckData{
		OrganizationName: row.OrganizationName, Kind: "Registered vault", Label: "Vault",
		Name: row.Name, Object: "the Registered vault " + row.Name, Noun: "the vault", VaultURI: row.VaultUri, Connection: emailName(conn),
		Open: "Open the vault’s page", URL: s.Email.URL(row.OrganizationSlug, "/key-vaults/"+id.String()),
	}
	if email == vaulthealth.EmailFailing {
		cause := vaulthealth.CauseOfVault(*st.Problem)
		effect := vaulthealth.EffectOnVault(cause, rotations.Bindings)
		data.Summary, data.Verdict = cause.Is, effect.Verdict
		err = s.Email.Failing(ctx, tx, org, rotations.Failing(notify.CheckFailingData{
			CheckData: data, Stops: effect.Stops, Writes: effect.Writes, Advice: cause.Advice(conn.Name()),
			FailingSince: *st.FailingSince(), LastRecoveredAt: emailed.HeldBack(*st.FailingSince()),
		}, *st.TestedAt))
	} else {
		var cause vaulthealth.Cause
		if prev.Problem != nil {
			cause = vaulthealth.CauseOfVault(*prev.Problem)
		} else {
			// It worked before this.
			how = ""
		}
		effect := vaulthealth.EffectOnVault(cause, rotations.Bindings)
		data.Summary, data.Verdict = cause.Was, effect.Recovered
		err = s.Email.Recovered(ctx, tx, org, notify.CheckRecoveredData{
			CheckData: data, FailingSince: *emailed.Since, RecoveredAt: vaulthealth.RecoveredAt(prev, st), How: how, Resume: effect.Resume,
		})
	}
	if err != nil {
		return err
	}
	after := emailed.After(email, st)
	if err := q.SetRegisteredVaultEmailed(ctx, dbq.SetRegisteredVaultEmailedParams{
		OrganizationID: org, ID: id, NotifiedFailingSince: after.Since, RecoveredNotifiedAt: after.RecoveredAt,
	}); err != nil {
		return fmt.Errorf("store that the Registered vault's health was emailed: %w", err)
	}
	return nil
}

// emailName is how an email names a vault's connection, without its client ID.
func emailName(c vaultcreds.Connection) string {
	if c.Kind == vaultcreds.KindKeyVault {
		return "the Key Vault connection " + c.DisplayName
	}
	return "the Entra connection of " + c.DisplayName
}
