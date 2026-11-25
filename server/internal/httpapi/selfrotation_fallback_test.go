package httpapi_test

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/riverqueue/river/rivertest"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/bindings"
	"github.com/JoshSLawrence/lookout-v3/server/internal/crypto/secretbox"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/entra"
	"github.com/JoshSLawrence/lookout-v3/server/internal/kvconn"
	"github.com/JoshSLawrence/lookout-v3/server/internal/logging"
	"github.com/JoshSLawrence/lookout-v3/server/internal/mailconn"
	"github.com/JoshSLawrence/lookout-v3/server/internal/reseal"
	"github.com/JoshSLawrence/lookout-v3/server/internal/selfrotation"
)

// The previous client secret a self-rotation leaves, which Lookout falls back
// to for an hour (#228, ADR-0014).

// switchable is a connection that can rotate itself, of one of the kinds.
type switchable struct {
	h    *harness
	o    *bindingsOrg
	kind string
	// rotation is its self-rotation.
	rotation uuid.UUID
	// old is the client secret it starts with.
	old logging.Secret
	// current is the client secret it has now, and its fallback, as whatever
	// uses the connection gets them.
	current func() (logging.Secret, *azure.Fallback)
	// read is the query alone that finds its previous one.
	read func(q *dbq.Queries) error
	// save saves a client secret for it, as an Organization admin does, and
	// toggle turns its self-rotation off or on.
	save   func(secret string) *response
	toggle string
}

// eachConnection runs fn for a connection of each kind, alongside each other.
func eachConnection(t *testing.T, fn func(t *testing.T, s *switchable)) {
	t.Helper()
	for kind, set := range map[string]func(s *switchable){
		azure.ConnectionEntra: func(s *switchable) {
			o, h := s.o, s.h
			s.rotation = h.entraSelfRotationID(o.contoso)
			s.current = func() (logging.Secret, *azure.Fallback) {
				_, creds := h.entraConnection(o.contoso)
				return creds.ClientSecret, creds.Fallback
			}
			s.read = func(q *dbq.Queries) error {
				_, err := q.GetPreviousEntraClientSecret(h.t.Context(), o.contoso)
				return err
			}
			s.save = func(secret string) *response {
				return h.call(o.avery, http.MethodPatch, "/api/v1/orgs/contoso/entra-tenants/"+o.contoso.String(), api.UpdateEntraTenantRequest{ClientSecret: &secret})
			}
			s.toggle = "/api/v1/orgs/contoso/entra-tenants/" + o.contoso.String() + "/self-rotation"
		},
		azure.ConnectionMail: func(s *switchable) {
			o, h := s.o, s.h
			so := &selfRotationOrg{masterListOrg: o.masterListOrg, orgID: o.orgID}
			app, _ := so.mailApp(90, true)
			s.rotation = h.mailSelfRotationID(o.orgID)
			s.current = func() (logging.Secret, *azure.Fallback) {
				h.t.Helper()
				conn, err := mailconn.New(h.pool, h.keys).Credentials(h.t.Context(), o.orgID)
				if err != nil {
					h.t.Fatal(err)
				}
				return conn.ClientSecret, conn.Fallback
			}
			s.read = func(q *dbq.Queries) error {
				_, err := q.GetPreviousMailClientSecret(h.t.Context(), o.orgID)
				return err
			}
			s.save = func(secret string) *response {
				return h.call(o.avery, http.MethodPut, "/api/v1/orgs/contoso/mail-connection", api.SetMailConnectionRequest{
					TenantId: o.contoso, ClientId: app.AppID, SenderMailbox: "lookout@contoso.example", ClientSecret: &secret,
				})
			}
			s.toggle = "/api/v1/orgs/contoso/mail-connection/self-rotation"
		},
		azure.ConnectionKeyVault: func(s *switchable) {
			o, h := s.o, s.h
			h.spaceKeyVaultChecks()
			k := o.addKeyVaultApp(o.contoso, "Vault writer", 90)
			s.rotation = k.rotation
			s.current = func() (logging.Secret, *azure.Fallback) {
				_, creds := h.keyVaultCredentials(k.Id)
				return creds.ClientSecret, creds.Fallback
			}
			s.read = func(q *dbq.Queries) error {
				_, err := q.GetPreviousKeyVaultClientSecret(h.t.Context(), k.Id)
				return err
			}
			s.save = func(secret string) *response {
				return o.patchKeyVaultConnection(k.Id, api.UpdateKeyVaultConnectionRequest{Version: o.keyVaultConnectionOf(k.Id).Version, ClientSecret: &secret})
			}
			s.toggle = keyVaultConnectionPath(k.Id) + "/self-rotation"
		},
	} {
		t.Run(kind, func(t *testing.T) {
			parallel(t)
			o := newBindingsOrg(t)
			s := &switchable{h: o.h, o: o, kind: kind}
			set(s)
			s.h.mustSelfRotate(s.rotation, false, selfrotation.OutcomeChecked)
			s.old, _ = s.current()
			fn(t, s)
		})
	}
}

// rotate rotates it, and returns its new client secret.
func (s *switchable) rotate() logging.Secret {
	s.h.t.Helper()
	before, _ := s.current()
	s.h.mustSelfRotate(s.rotation, true, selfrotation.OutcomeRotated)
	after, _ := s.current()
	if after == before {
		s.h.t.Fatal("it didn't switch")
	}
	return after
}

// previous is the client secret that whatever uses the connection now may fall
// back to, or nil.
func (s *switchable) previous() *azure.PreviousSecret {
	s.h.t.Helper()
	_, f := s.current()
	if f == nil || f.Connection != s.kind {
		s.h.t.Fatalf("fallback = %+v", f)
	}
	p, err := f.Find(s.h.t.Context())
	if err != nil {
		s.h.t.Fatal(err)
	}
	return p
}

func (s *switchable) rows() int {
	s.h.t.Helper()
	return s.h.count(`SELECT count(*) FROM connection_previous_client_secrets WHERE self_rotation_id = $1`, s.rotation)
}

// wantNone fails the test unless there's none to fall back to, and rows rows.
func (s *switchable) wantNone(what string, rows int) {
	s.h.t.Helper()
	if p := s.previous(); p != nil {
		s.h.t.Errorf("%s: it may still fall back, for %s", what, p.UsableFor)
	}
	// The query returns nothing, rather than something that's then left unused.
	if err := s.read(dbqOf(s.h)); !errors.Is(err, pgx.ErrNoRows) {
		s.h.t.Errorf("%s: the query returns it: %v", what, err)
	}
	if n := s.rows(); n != rows {
		s.h.t.Errorf("%s: %d rows, want %d", what, n, rows)
	}
}

// age makes the switch have been that long ago.
func (s *switchable) age(d time.Duration) {
	s.h.t.Helper()
	s.h.exec(`UPDATE connection_previous_client_secrets SET switched_at = switched_at - make_interval(secs => $2), usable_until = usable_until - make_interval(secs => $2)
		WHERE self_rotation_id = $1`, s.rotation, d.Seconds())
}

// A self-rotation keeps the client secret it replaced, sealed, for an hour, by
// the database's clock. Whatever uses the connection, in api or in worker, finds
// it at once, and until then finds none.
func TestSelfRotationKeepsThePreviousClientSecret(t *testing.T) {
	t.Parallel()
	eachConnection(t, func(t *testing.T, s *switchable) {
		s.wantNone("before rotating", 0)
		s.rotate()
		p := s.previous()
		if p == nil || p.ClientSecret != s.old || p.UsableFor > azure.FallbackFor || p.UsableFor < azure.FallbackFor-time.Minute {
			t.Fatal("it isn't the replaced client secret, for an hour")
		}
		if n := s.h.count(`SELECT count(*) FROM connection_previous_client_secrets WHERE usable_until = switched_at + interval '1 hour'`); n != 1 {
			t.Error("not for exactly an hour")
		}
		var ciphertext []byte
		if err := s.h.pool.QueryRow(t.Context(), `SELECT ciphertext FROM connection_previous_client_secrets`).Scan(&ciphertext); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(ciphertext), s.old.Reveal()) {
			t.Error("it isn't sealed")
		}
		// The database refuses more than an hour, whoever asks.
		if _, err := s.h.pool.Exec(t.Context(), `UPDATE connection_previous_client_secrets SET usable_until = usable_until + interval '1 second'`); err == nil {
			t.Error("the database let it last longer than an hour")
		}
	})
}

// The hour ends with the worker stopped, its clearing job too: the row stays,
// and nothing can use it. The job then deletes it, and only it.
func TestPreviousClientSecretEndsWithoutTheWorker(t *testing.T) {
	t.Parallel()
	eachConnection(t, func(t *testing.T, s *switchable) {
		s.rotate()
		s.age(azure.FallbackFor - 30*time.Second)
		if p := s.previous(); p == nil || p.UsableFor > 30*time.Second {
			t.Fatalf("just before the hour: %+v", p)
		}
		s.h.exec(`UPDATE connection_self_rotations SET last_checked_at = now()`)
		w := &selfrotation.ScheduleWorker{Queries: dbqOf(s.h), Log: slog.New(slog.DiscardHandler)}
		if err := w.Work(t.Context(), nil); err != nil || s.rows() != 1 {
			t.Fatalf("the job deleted it before the hour, or failed: %v", err)
		}
		s.age(30 * time.Second)
		s.wantNone("after the hour, with the job stopped", 1)
		// Nor if the database's clock is set back past the switch.
		s.age(-25 * time.Hour)
		s.wantNone("with the clock set back", 1)
		s.age(25 * time.Hour)
		if err := w.Work(t.Context(), nil); err != nil {
			t.Fatal(err)
		}
		s.wantNone("after the job", 0)
	})
}

// Saving a client secret, and turning self-rotation off, end it at once. So do
// those through an api from before it was kept, which deletes nothing.
func TestPreviousClientSecretEndsWithAChange(t *testing.T) {
	t.Parallel()
	eachConnection(t, func(t *testing.T, s *switchable) {
		h := s.h
		s.rotate()
		h.exec(`UPDATE connection_self_rotations SET enabled = false WHERE id = $1`, s.rotation)
		s.wantNone("turned off by an old api", 1)
		h.exec(`UPDATE connection_self_rotations SET enabled = true WHERE id = $1`, s.rotation)
		h.exec(`UPDATE connection_self_rotations SET generation = generation + 1 WHERE id = $1`, s.rotation)
		s.wantNone("reset by an old api", 1)
		h.exec(`UPDATE connection_self_rotations SET generation = generation - 1 WHERE id = $1`, s.rotation)
		if s.kind == azure.ConnectionKeyVault {
			h.exec(`UPDATE key_vault_connections SET client_secret_set_at = client_secret_set_at + interval '1 second'`)
			s.wantNone("saved by an api from before Key Vault connections' self-rotation", 1)
			h.exec(`UPDATE key_vault_connections SET client_secret_set_at = client_secret_set_at - interval '1 second'`)
		}
		if s.previous() == nil {
			t.Fatal("put back, it's gone")
		}

		wantStatus(t, h.call(s.o.avery, http.MethodPut, s.toggle, api.SetSelfRotationRequest{Enabled: false}), http.StatusOK)
		s.wantNone("turned off", 0)
		wantStatus(t, h.call(s.o.avery, http.MethodPut, s.toggle, api.SetSelfRotationRequest{Enabled: true}), http.StatusOK)
		s.wantNone("turned on again", 0)

		s.rotate()
		if s.previous() == nil {
			t.Fatal("rotated again, there's none")
		}
		wantStatus(t, h.call(s.o.avery, http.MethodPut, s.toggle, api.SetSelfRotationRequest{Enabled: true}), http.StatusOK)
		if s.previous() == nil {
			t.Error("leaving self-rotation on ended it")
		}
		// An Organization admin saves the one from before, so it works.
		wantStatus(t, s.save(s.old.Reveal()), http.StatusOK)
		s.wantNone("saved", 0)
		if now, _ := s.current(); now != s.old {
			t.Error("the one saved isn't the connection's")
		}
	})
}

// A client secret that Entra refuses as it's saved is refused as ever, though
// the connection's current one is refused too and falls back: it's never checked
// with another. It changes nothing.
func TestSavingAWrongClientSecretNeverFallsBack(t *testing.T) {
	t.Parallel()
	eachConnection(t, func(t *testing.T, s *switchable) {
		if s.kind == azure.ConnectionMail {
			// Saved unchecked, so it ends the fallback, and Entra's refusal of
			// it shows (TestPreviousClientSecretEndsWithAChange, and package
			// mail's tests).
			s.rotate()
			wantStatus(t, s.save("not-a-client-secret"), http.StatusOK)
			s.wantNone("saved", 0)
			return
		}
		current := s.rotate()
		s.h.graph.RefuseSecret(s.o.contoso, current, true)
		wrong := "not-a-client-secret"
		if s.kind == azure.ConnectionKeyVault {
			s.h.keyVault.RefuseSecret(logging.Secret(wrong), true)
		}
		res := s.save(wrong)
		if res.StatusCode/100 == 2 || !strings.Contains(string(res.Body), "save it again") && !strings.Contains(string(res.Body), "rejected the client secret") ||
			strings.Contains(string(res.Body), "less than an hour ago") {
			t.Fatalf("%d %s", res.StatusCode, res.Body)
		}
		if now, _ := s.current(); now != current || s.previous() == nil {
			t.Error("a refused save changed the connection, or ended its fallback")
		}
	})
}

// Each self-rotation's own credentials have no fallback, so a new client secret
// that Entra refuses never passes its check thanks to the old one. Failing, it
// leaves the connection as it was: on its client secret, and the fallback that
// one has.
func TestSelfRotationNeverPassesThanksToTheFallback(t *testing.T) {
	t.Parallel()
	eachConnection(t, func(t *testing.T, s *switchable) {
		h := s.h
		checked := 0
		h.hooks.afterAddPassword = nil
		r := h.selfRotatorWith(&tokenHookGraph{Graph: h.graph, onToken: func(c azure.Credentials) error {
			checked++
			if c.Fallback != nil {
				t.Error("a new client secret is checked with credentials that fall back")
			}
			return nil
		}})
		current := s.rotate()
		h.graph.RejectNewClientSecrets(s.o.contoso, true)
		if s.kind == azure.ConnectionKeyVault {
			var kv *entraKeyVault
			r, kv = h.keyVaultSelfRotator()
			kv.onToken = func(c azure.Credentials) error {
				checked++
				if c.Fallback != nil {
					t.Error("a new client secret is checked with credentials that fall back")
				}
				return nil
			}
		}
		h.exec(`UPDATE connection_previous_client_secrets SET switched_at = switched_at - interval '30 minutes', usable_until = usable_until - interval '30 minutes'`)
		out, err := r.Check(t.Context(), s.rotation, true)
		if out != selfrotation.OutcomeFailed || err == nil || checked == 0 {
			t.Fatalf("%s, %v after %d checks; want a failed rotation", out, err, checked)
		}
		if now, _ := s.current(); now != current {
			t.Error("it switched to a client secret Entra refuses")
		}
		if p := s.previous(); p == nil || p.ClientSecret != s.old || p.UsableFor > 30*time.Minute {
			t.Errorf("the fallback changed: %+v", p)
		}
	})
}

// Two rotations within the hour: the fallback is the one replaced last, for an
// hour from then, and there's only ever one.
func TestSelfRotationTwiceInTheHour(t *testing.T) {
	t.Parallel()
	eachConnection(t, func(t *testing.T, s *switchable) {
		second := s.rotate()
		s.age(20 * time.Minute)
		// The Entra connection that creates it falls back to do so.
		_, writer := s.h.entraConnection(s.o.contoso)
		if s.kind == azure.ConnectionEntra {
			s.h.graph.RefuseSecret(s.o.contoso, writer.ClientSecret, true)
		}
		s.rotate()
		p := s.previous()
		if p == nil || p.ClientSecret != second || p.UsableFor < azure.FallbackFor-time.Minute || s.rows() != 1 {
			t.Errorf("the fallback isn't the last one replaced, for an hour: %d rows", s.rows())
		}
	})
}

// A previous client secret belongs to its own connection: no other connection's
// fallback finds it, in the Organization or another, and moved onto another's
// row it doesn't open, and isn't used.
func TestPreviousClientSecretIsItsConnectionsOwn(t *testing.T) {
	t.Parallel()
	eachConnection(t, func(t *testing.T, s *switchable) {
		h, o := s.h, s.o
		h.graph.Log = logging.New(h.logs, slog.LevelDebug)
		s.rotate()
		q := dbqOf(h)
		others := map[string]*azure.Fallback{}
		if _, creds := h.entraConnection(o.fabr); true {
			others["Fabrikam's Entra connection"] = creds.Fallback
		}
		if s.kind != azure.ConnectionEntra {
			_, creds := h.entraConnection(o.contoso)
			others["Contoso's Entra connection"] = creds.Fallback
		}
		other := o.addKeyVaultApp(o.contoso, "Other writer", 90)
		_, creds := h.keyVaultCredentials(other.Id)
		others["another Key Vault connection"] = creds.Fallback
		for what, f := range others {
			if p, err := f.Find(t.Context()); p != nil || err != nil {
				t.Errorf("%s finds it: %v", what, err)
			}
		}
		if _, err := q.GetPreviousMailClientSecret(t.Context(), uuid.New()); err == nil {
			t.Error("another Organization's Mail connection finds it")
		}

		// Onto Fabrikam's row, as someone who can write to the database might.
		fabrikam := h.entraSelfRotationID(o.fabr)
		h.mustSelfRotate(fabrikam, false, selfrotation.OutcomeChecked)
		h.exec(`INSERT INTO connection_previous_client_secrets (self_rotation_id, generation, key_version, ciphertext, switched_at, usable_until)
			SELECT f.id, f.generation, p.key_version, p.ciphertext, p.switched_at, p.usable_until
			FROM connection_previous_client_secrets p, connection_self_rotations f WHERE f.id = $1`, fabrikam)
		_, creds = h.entraConnection(o.fabr)
		p, err := creds.Fallback.Find(t.Context())
		if !errors.Is(err, secretbox.ErrOpen) || p == nil || p.ClientSecret != "" {
			t.Fatalf("on another row it opened, or isn't found: %v", err)
		}
		h.graph.RefuseSecret(o.fabr, creds.ClientSecret, true)
		if _, err := h.syncer.Sync(t.Context(), o.fabr); azure.ProblemOf(err) != azure.ProblemSecretPropagating {
			t.Errorf("a sync with it: %v", err)
		}
		if strings.Contains(h.logs.String(), s.old.Reveal()) || !strings.Contains(h.logs.String(), "couldn't open a connection's previous client secret") {
			t.Error("the log holds it, or doesn't say it didn't open")
		}
	})
}

// An Entra connection whose new client secret Entra refuses keeps working: its
// syncs, its reads for the API, and its rotations. Test connection tests the
// new one, and says it's propagating rather than to save it again. Refused
// with the previous one too, syncs say the same, and after the hour they say
// what they always did.
func TestRefusedEntraConnectionKeepsWorking(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	reg := prometheus.NewRegistry()
	metrics, err := azure.NewMetrics(reg)
	if err != nil {
		t.Fatal(err)
	}
	log := logging.New(h.logs, slog.LevelDebug)
	h.graph.Metrics, h.graph.Log, h.keyVault.Log, h.keyVault.Metrics = metrics, log, log, metrics
	binding := o.rotatedBinding(o.hr, "hr-portal", api.CreateRotationBindingRequest{})
	id := h.entraSelfRotationID(o.contoso)
	h.mustSelfRotate(id, false, selfrotation.OutcomeChecked)
	_, before := h.entraConnection(o.contoso)
	h.mustSelfRotate(id, true, selfrotation.OutcomeRotated)
	_, after := h.entraConnection(o.contoso)

	h.graph.RefuseSecret(o.contoso, after.ClientSecret, true)
	h.keyVault.RefuseSecret(after.ClientSecret, true)
	h.sync(o.contoso)
	wantStatus(t, h.call(o.blake, http.MethodPost, bindingPath(o.hr.Id, binding.Id)+"/rotate", nil), http.StatusAccepted)
	o.mustRotate()
	if h.entraTenant(o.avery, "contoso", o.contoso).Sync.LastError != nil {
		t.Error("the Entra tenant shows a problem")
	}
	if n := testutil.CollectAndCount(reg); n != 1 {
		t.Errorf("%d series, want the Entra connection's fallbacks", n)
	}

	res := h.testConnection(o.avery, "contoso", o.contoso)
	if res.Ok || res.Problem == nil || *res.Problem != api.ConnectionProblemSecretPropagating || res.Message != azure.ProblemSecretPropagating.Advice() {
		t.Errorf("Test connection: %+v", res)
	}

	h.graph.RefuseSecret(o.contoso, before.ClientSecret, true)
	sync := func() string {
		t.Helper()
		if _, err := h.syncer.Sync(t.Context(), o.contoso); err == nil {
			t.Fatal("a sync with both refused worked")
		}
		e := h.entraTenant(o.avery, "contoso", o.contoso).Sync.LastError
		if e == nil {
			t.Fatal("no sync error")
		}
		return *e
	}
	if got := sync(); got != azure.ProblemSecretPropagating.Advice() {
		t.Errorf("both refused: %q", got)
	}
	h.graph.RefuseSecret(o.contoso, before.ClientSecret, false)
	h.sync(o.contoso)
	(&switchable{h: h, rotation: id}).age(azure.FallbackFor)
	if got := sync(); got != azure.ProblemInvalidSecret.Advice() {
		t.Errorf("after the hour: %q", got)
	}
	// Accepted, it works, with nothing to save.
	h.graph.RefuseSecret(o.contoso, after.ClientSecret, false)
	h.sync(o.contoso)

	if !strings.Contains(h.logs.String(), "got a token with the previous one") {
		t.Error("falling back isn't logged")
	}
	var audited string
	if err := h.pool.QueryRow(t.Context(), `SELECT jsonb_agg(details)::text FROM audit_entries`).Scan(&audited); err != nil {
		t.Fatal(err)
	}
	page := string(h.get(o.avery.Client, "/api/v1/orgs/contoso/entra-tenants/"+o.contoso.String()).Body)
	for _, secret := range []logging.Secret{before.ClientSecret, after.ClientSecret} {
		for what, text := range map[string]string{"the log": h.logs.String(), "the audit log": audited, "the API": page} {
			if strings.Contains(text, secret.Reveal()) {
				t.Errorf("a client secret is in %s", what)
			}
		}
	}
	if strings.Contains(strings.ToLower(page), "previous") {
		t.Error("the API shows the previous client secret")
	}
}

// A binding's rotation moments after its vault's Key Vault connection switched
// works while Entra refuses the new client secret (the live incident in #228).
// Test connection says it's propagating. With both refused, the binding says
// so, and neither says to save the client secret again nor tells the Team of the
// connection's self-rotation.
func TestRefusedKeyVaultConnectionKeepsRotatingBindings(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	h.spaceKeyVaultChecks()
	k := o.addKeyVaultApp(o.contoso, "Vault writer", 90)
	vault := o.registerOn("Payments production", otherVault, keyVaultRef(k.Id))
	binding := o.rotatedBinding(o.hr, "hr-portal", api.CreateRotationBindingRequest{RegisteredVaultId: &vault.Id})
	h.mustSelfRotate(k.rotation, false, selfrotation.OutcomeChecked)
	h.mustSelfRotate(k.rotation, true, selfrotation.OutcomeRotated)
	_, after := h.keyVaultCredentials(k.Id)
	h.keyVault.RefuseSecret(after.ClientSecret, true)

	rotate := func() (bindings.Outcome, error) {
		h.exec(`UPDATE rotation_bindings SET rotation_requested_at = now() WHERE id = $1`, binding.Id)
		return h.rotator.Rotate(t.Context(), binding.Id)
	}
	versions := func() int { return len(h.keyVault.Versions(vaultURI(t, otherVault), binding.KeyVaultSecretName)) }
	before := versions()
	if out, err := rotate(); err != nil || out != bindings.OutcomeRotated || before == 0 || versions() != before+1 {
		t.Fatalf("the rotation: %s, %v", out, err)
	}
	res := h.call(o.avery, http.MethodPost, keyVaultConnectionPath(k.Id)+"/test", nil)
	wantStatus(t, res, http.StatusOK)
	if got := decode[api.KeyVaultConnectionTest](t, res); got.Ok || got.Problem == nil || *got.Problem != api.ConnectionProblemSecretPropagating {
		t.Errorf("Test connection: %+v", got)
	}

	h.keyVault.RefuseSecret(k.first.Value, true)
	if out, _ := rotate(); out == bindings.OutcomeRotated {
		t.Fatal("it rotated with both refused")
	}
	b := o.hrBinding()
	if b.LastError == nil || !strings.Contains(*b.LastError, "doesn't accept the connection's client secret everywhere yet") || strings.Contains(*b.LastError, "save it again") ||
		strings.Contains(strings.ToLower(*b.LastError), "rotated") {
		t.Errorf("the binding tells its Team %v", b.LastError)
	}
}

// A test email uses the client secret the Mail connection has now; every other
// email may fall back.
func TestTestEmailUsesTheCurrentClientSecretOnly(t *testing.T) {
	parallel(t)
	o := newSelfRotationOrg(t)
	h := o.h
	wantStatus(t, h.call(o.avery, http.MethodPost, "/api/v1/orgs/contoso/mail-connection/test", api.SendTestEmailRequest{To: "avery@contoso.example"}), http.StatusOK)
	sent := h.mail.Sent()
	if c := sent[len(sent)-1].Connection; !c.CurrentSecretOnly || c.Fallback == nil {
		t.Errorf("the test email's connection: %+v", c)
	}
	h.mustSelfRotate(h.entraSelfRotationID(o.contoso), true, selfrotation.OutcomeRotated)
	h.deliverAll()
	sent = h.mail.Sent()
	if c := sent[len(sent)-1].Connection; c.CurrentSecretOnly || c.Fallback == nil {
		t.Errorf("the Rotated email's connection: %+v", c)
	}
}

// openPrevious opens every previous client secret with keys, by its connection.
func (h *harness) openPrevious(keys *secretbox.Keyring) map[string]logging.Secret {
	h.t.Helper()
	rows, err := dbq.New(h.pool).ListPreviousClientSecretsToReseal(h.t.Context(), 0)
	if err != nil {
		h.t.Fatal(err)
	}
	out := map[string]logging.Secret{}
	for _, r := range rows {
		s := r.ConnectionSelfRotation
		var value logging.Secret
		switch selfrotation.Connection(s.Connection) {
		case selfrotation.ConnectionMail:
			value, err = mailconn.OpenClientSecret(keys, s.OrganizationID, r.KeyVersion, r.Ciphertext)
		case selfrotation.ConnectionKeyVault:
			value, err = kvconn.OpenClientSecret(keys, *s.KeyVaultConnectionID, r.KeyVersion, r.Ciphertext)
		case selfrotation.ConnectionEntra:
			value, err = entra.OpenClientSecret(keys, *s.EntraTenantID, r.KeyVersion, r.Ciphertext)
		}
		if err != nil {
			h.t.Fatalf("the previous client secret of %s doesn't open: %v", s.Connection, err)
		}
		out["connection_previous_client_secrets "+s.ID.String()] = value
	}
	return out
}

// A master key rotated within the hour: the worker's start-up reseal reseals the
// previous client secret, so with the old master key dropped it still works.
func TestMasterKeyRotatedWithinTheHour(t *testing.T) {
	t.Parallel()
	eachConnection(t, func(t *testing.T, s *switchable) {
		s.rotate()
		rotated, onlyNew := masterKeys(s.h)
		if err := reseal.Secrets(t.Context(), s.h.pool, rotated, slog.New(slog.DiscardHandler)); err != nil {
			t.Fatal(err)
		}
		if n := s.h.count(`SELECT count(*) FROM connection_previous_client_secrets WHERE key_version = 2`); n != 1 {
			t.Error("not resealed")
		}
		for _, v := range s.h.openPrevious(onlyNew) {
			if v != s.old {
				t.Error("resealed, it's another value")
			}
		}
	})
}

// A worker with a newer master key than the one that sealed the connection keeps
// the previous client secret under the newer one, as it does the new one.
func TestPreviousClientSecretIsKeptUnderTheCurrentKey(t *testing.T) {
	t.Parallel()
	eachConnection(t, func(t *testing.T, s *switchable) {
		rotated, onlyNew := masterKeys(s.h)
		if out, err := s.h.selfRotatorWithKeys(rotated).Check(t.Context(), s.rotation, true); err != nil || out != selfrotation.OutcomeRotated {
			t.Fatalf("%s, %v", out, err)
		}
		if got := s.h.openPrevious(onlyNew); len(got) != 1 {
			t.Fatalf("%d previous client secrets", len(got))
		}
	})
}

// One that can't be resealed, because it was tampered with, or its master key
// is gone, costs only the fallback: the worker starts, the connection works, and
// it's deleted, with a warning.
func TestUnreadablePreviousClientSecretIsDropped(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		what, spoil string
		left        int
	}{
		{"tampered with", `UPDATE connection_previous_client_secrets SET ciphertext = '\x00'::bytea`, 0},
		{"its master key gone", `UPDATE connection_previous_client_secrets SET key_version = 99`, 0},
		// The reseal opens only what another key sealed. It's never used either,
		// and goes with its hour.
		{"tampered with, under the current key", `UPDATE connection_previous_client_secrets SET ciphertext = '\x00'::bytea, key_version = 2`, 1},
	} {
		t.Run(tc.what, func(t *testing.T) {
			parallel(t)
			o := newSelfRotationOrg(t)
			h := o.h
			rotated, _ := masterKeys(h)
			h.mustSelfRotate(h.entraSelfRotationID(o.contoso), true, selfrotation.OutcomeRotated)
			h.exec(tc.spoil)
			if err := reseal.Secrets(t.Context(), h.pool, rotated, logging.New(h.logs, slog.LevelDebug)); err != nil {
				t.Fatalf("the worker doesn't start: %v", err)
			}
			if n := h.count(`SELECT count(*) FROM connection_previous_client_secrets`); n != tc.left {
				t.Errorf("%d rows, want %d", n, tc.left)
			}
			if n := h.count(`SELECT count(*) FROM entra_tenants WHERE client_secret_unreadable_at IS NOT NULL`); n != 0 {
				t.Error("the connection is marked unreadable")
			}
			if logged := strings.Contains(h.logs.String(), "can't decrypt a connection's previous client secret: deleted it"); logged != (tc.left == 0) {
				t.Errorf("logged: %t", logged)
			}
			if tc.left == 0 {
				return
			}
			h.keys = rotated
			_, creds := h.entraConnection(o.contoso)
			if p, err := creds.Fallback.Find(t.Context()); !errors.Is(err, secretbox.ErrOpen) || p == nil || p.ClientSecret != "" {
				t.Errorf("it's used, or isn't found: %v", err)
			}
		})
	}
}

// failingDelete is a database whose deletes of previous client secrets fail.
type failingDelete struct{ dbq.DBTX }

func (d failingDelete) Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	if strings.Contains(sql, "DELETE FROM connection_previous_client_secrets") {
		return pgconn.CommandTag{}, errors.New("the delete failed")
	}
	return d.DBTX.Exec(ctx, sql, args...)
}

// The scheduler queues its looks though deleting previous client secrets fails,
// and reports the failure.
func TestSchedulerCarriesOnWhenForgettingFails(t *testing.T) {
	parallel(t)
	o := newSelfRotationOrg(t)
	h := o.h
	h.exec(`DELETE FROM connection_self_rotations`)
	h.exec(`DELETE FROM river_job`)
	w := &selfrotation.ScheduleWorker{Queries: dbq.New(failingDelete{h.pool}), Log: slog.New(slog.DiscardHandler)}
	if err := w.Work(rivertest.WorkContext(t.Context(), h.jobs), nil); err == nil || !strings.Contains(err.Error(), "the delete failed") {
		t.Errorf("err = %v", err)
	}
	// Contoso's, Fabrikam's and the Mail connection's.
	if n := h.count(`SELECT count(*) FROM river_job WHERE kind = 'self_rotate_connection'`); n != 3 {
		t.Errorf("queued %d looks, want 3", n)
	}
}

// The database's copy of a connection that isn't sealed with a key Lookout has,
// as after tampering, isn't kept as the previous one: the switch fixes the
// connection.
func TestUnreadableClientSecretIsntKept(t *testing.T) {
	parallel(t)
	o := newSelfRotationOrg(t)
	h := o.h
	k := o.addKeyVaultApp(o.contoso, "Vault writer", 90)
	h.mustSelfRotate(k.rotation, false, selfrotation.OutcomeChecked)
	h.exec(`UPDATE key_vault_connections SET client_secret_ciphertext = '\x00'::bytea WHERE id = $1`, k.Id)
	h.mustSelfRotate(k.rotation, true, selfrotation.OutcomeRotated)
	if n := h.count(`SELECT count(*) FROM connection_previous_client_secrets`); n != 0 {
		t.Error("a client secret that doesn't open was kept")
	}
	if _, creds := h.keyVaultCredentials(k.Id); creds.ClientSecret == "" {
		t.Error("the connection wasn't fixed")
	}
}

// Removing a connection removes it.
func TestRemovedConnectionsPreviousClientSecretGoes(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	k := o.addKeyVaultApp(o.contoso, "Vault writer", 90)
	h.mustSelfRotate(k.rotation, false, selfrotation.OutcomeChecked)
	h.mustSelfRotate(k.rotation, true, selfrotation.OutcomeRotated)
	if n := h.count(`SELECT count(*) FROM connection_previous_client_secrets`); n != 1 {
		t.Fatal("not kept")
	}
	wantStatus(t, o.removeKeyVaultConnection(o.keyVaultConnectionOf(k.Id)), http.StatusNoContent)
	if n := h.count(`SELECT count(*) FROM connection_previous_client_secrets`); n != 0 {
		t.Error("it outlived its connection")
	}
}

// While it may be used, the previous client secret's credential in Entra is
// left alone, as the superseded client secret it is; once that expires, cleanup
// removes it, whatever the fallback, which then fails as expired.
func TestSupersededClientSecretOutlivesTheFallback(t *testing.T) {
	parallel(t)
	o := newSelfRotationOrg(t)
	h := o.h
	id := h.entraSelfRotationID(o.contoso)
	h.mustSelfRotate(id, false, selfrotation.OutcomeChecked)
	seeded := h.fakeApp(o.contoso, connectionAppID(o.contoso)).ClientSecrets[0].KeyID
	h.mustSelfRotate(id, true, selfrotation.OutcomeRotated)
	h.mustSelfRotate(id, false, selfrotation.OutcomeChecked)
	if !slices.Contains(clientSecretKeyIDs(h.fakeApp(o.contoso, connectionAppID(o.contoso))), seeded) {
		t.Fatal("the superseded client secret was removed within the hour")
	}
	h.shiftClock(200)
	h.mustSelfRotate(id, false, selfrotation.OutcomeRotated)
	if slices.Contains(clientSecretKeyIDs(h.fakeApp(o.contoso, connectionAppID(o.contoso))), seeded) {
		t.Error("the expired client secret wasn't removed")
	}
}
