package tenancy_test

import (
	"context"
	"errors"
	"log/slog"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"

	"github.com/JoshSLawrence/lookout-v3/server/internal/notify"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
)

// failingMailer records the Invitation email through the real pipeline,
// so its event and River job are written, and then fails.
type failingMailer struct{ inner tenancy.InvitationMailer }

var errMailer = errors.New("recording the email failed")

func (m failingMailer) SendInvitation(ctx context.Context, tx pgx.Tx, e tenancy.InvitationEmail) error {
	if err := m.inner.SendInvitation(ctx, tx, e); err != nil {
		return err
	}
	return errMailer
}

// If the Invitation email can't be recorded, the Invitation, its audit
// entry and the email's event and job all roll back together.
func TestInvitationRollsBackWhenItsEmailCantBeRecorded(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	jobs, err := river.NewClient(riverpgxv5.New(f.pool), &river.Config{})
	if err != nil {
		t.Fatal(err)
	}
	svc := tenancy.New(f.pool, failingMailer{notify.InvitationMailer{Recorder: notify.NewRecorder(jobs), PublicBaseURL: "https://lookout.contoso.example"}},
		slog.New(slog.DiscardHandler))
	m := f.membership(t, f.a)

	type state struct{ invitations, audit, events, jobs int }
	read := func() state {
		var s state
		err := f.pool.QueryRow(ctx, `SELECT
			(SELECT count(*) FROM invitations),
			(SELECT count(*) FROM audit_entries),
			(SELECT count(*) FROM notification_events),
			(SELECT count(*) FROM river_job WHERE kind = 'deliver_notification')`).Scan(&s.invitations, &s.audit, &s.events, &s.jobs)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	before := read()

	if _, err := svc.Invite(ctx, m, "A", "new@contoso.example", tenancy.RoleMember); !errors.Is(err, errMailer) {
		t.Errorf("Invite = %v, want the mailer's error", err)
	}
	if after := read(); after != before {
		t.Errorf("Invite left %+v behind, want %+v", after, before)
	}

	var expiresBefore string
	if err := f.pool.QueryRow(ctx, `SELECT expires_at::text FROM invitations WHERE id = $1`, f.invitationID).Scan(&expiresBefore); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.ResendInvitation(ctx, m, "A", f.invitationID); !errors.Is(err, errMailer) {
		t.Errorf("ResendInvitation = %v, want the mailer's error", err)
	}
	if after := read(); after != before {
		t.Errorf("ResendInvitation left %+v behind, want %+v", after, before)
	}
	var expiresAfter string
	if err := f.pool.QueryRow(ctx, `SELECT expires_at::text FROM invitations WHERE id = $1`, f.invitationID).Scan(&expiresAfter); err != nil {
		t.Fatal(err)
	}
	if expiresAfter != expiresBefore {
		t.Errorf("the failed resend changed the expiry from %s to %s", expiresBefore, expiresAfter)
	}
}
