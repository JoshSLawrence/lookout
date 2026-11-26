package httpapi_test

import (
	"errors"
	"flag"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/kvconn"
	"github.com/JoshSLawrence/lookout-v3/server/internal/notify"
	"github.com/JoshSLawrence/lookout-v3/server/internal/vaulthealth"
)

// simNone is a vault's own problem that Entra gives its connection no token for
// it, though it gives it one.
const simNone = azure.KeyVaultProblem("none")

// simObject is a vault or connection as it truly is.
type simObject struct {
	id   uuid.UUID
	name string
	uri  string
	// own is a vault's own problem, or "". problem is a connection's.
	own     azure.KeyVaultProblem
	problem azure.ConnectionProblem
	// since is since when it's been so, undisturbed by its connection's, and via a
	// vault's connection.
	since time.Duration
	via   *simObject

	emailed     bool
	recoveredAt time.Duration
	// found is when the first of the checks in a row that found a vault's own
	// problem did, but for those that got no token, or -1.
	found time.Duration
	// wasCertain means that one of them found one that a person has to fix.
	wasCertain bool
	// ownSince is since when a vault's own problem has been what it is, whatever
	// its connection's, and revived when a connection last stopped getting no token
	// for more than a moment's reason.
	ownSince, revived time.Duration
	// dead is whether a vault's last check was while its connection got no token,
	// so found nothing of the vault.
	dead bool
	// worked is when a check last found a vault working, or -1.
	worked time.Duration
}

// simulation plays the worker, Organization admins, Entra and Key Vault for days,
// at random, and holds every email to what's true as it's recorded.
type simulation struct {
	*entraScene
	t   *testing.T
	rng simRand
	now time.Duration
	// objects are the vaults and the Key Vault connection, and entra the Entra
	// connection, whose problem is that Entra gives it no Key Vault token for it,
	// and, once that has lasted 50 minutes, as its token for Microsoft Graph runs
	// out, that its syncs fail for it, but for consent_missing, which is Key
	// Vault's, and secret_propagating.
	objects       []*simObject
	writer, entra *simObject
	emails        int
	// gap is how long after a sync that fails, though Entra works, the next passes.
	gap time.Duration
	// flaky makes the Key Vault connection, and the Entra connection, come and go
	// every few minutes, as Entra might, while what's wrong with a vault lasts.
	flaky bool
	// tests counts what's rate-limited, each past the last.
	tests int
	log   []string
	// lastSync and lastToken are what the Entra connection's last sync, and last
	// check of its Key Vault token, found, or "", and syncFound and tokenFound
	// when the first of those in a row that failed did, or -1: Lookout can't know
	// that it worked when no sync or check found it working.
	lastSync, lastToken   string
	syncFound, tokenFound time.Duration
	// tokenAt is when its Key Vault token was last checked, and failingAt when it
	// was last emailed as failing.
	tokenAt, failingAt time.Duration
}

// found records what a sync of the Entra connection, or a check of its Key Vault
// token, found.
func found(last *string, first *time.Duration, p string, now time.Duration) {
	*last = p
	switch {
	case p == "", p == string(azure.ProblemSecretPropagating):
		// Which decides nothing, and isn't the first of two.
		*first = -1
	case *first < 0:
		*first = now
	}
}

func (s *simulation) note(format string, args ...any) {
	s.log = append(s.log, fmt.Sprintf("%s: ", s.now)+fmt.Sprintf(format, args...))
}

func (s *simulation) fail(format string, args ...any) {
	s.t.Helper()
	s.t.Errorf("%s: %s\n%s", s.now, fmt.Sprintf(format, args...), strings.Join(s.log[max(0, len(s.log)-40):], "\n"))
}

// simRand is a sequence of numbers that looks random, the same for each seed: a
// linear congruential generator, without its low bits, which repeat soon.
type simRand int

// intN is the next, from 0 to n-1.
func (r *simRand) intN(n int) int {
	*r = (*r*25214903917 + 11) & (1<<48 - 1)
	return int(*r>>17) % n
}

func (s *simulation) chance(p float64) bool { return float64(s.rng.intN(1_000_000)) < p*1_000_000 }

func pick[T any](s *simulation, of ...T) T { return of[s.rng.intN(len(of))] }

// ownIs makes a vault's own problem p. What checks found of the one before goes
// on counting, as a vault failing for one reason is failing since then, though
// it's failing for another now, until a check finds it working (found, worked):
// Lookout can't know it worked when no check did.
func (s *simulation) ownIs(o *simObject, p azure.KeyVaultProblem) {
	if p != o.own {
		o.ownSince = s.now
	}
	o.own, o.since = p, s.now
}

// change makes something break, or work again.
func (s *simulation) change() {
	s.t.Helper()
	o := pick(s, append(slices.Clone(s.objects), s.entra)...)
	if o.via == nil {
		p := azure.ConnectionProblem("")
		if o.problem == "" || s.chance(0.3) {
			p = pick(s, azure.ProblemInvalidSecret, azure.ProblemSecretExpired, azure.ProblemAppNotFound, azure.ProblemConsentMissing,
				azure.ProblemUnreachable, azure.ProblemFailed, azure.ProblemSecretPropagating)
		}
		s.setConnection(o, p)
		return
	}
	// Entra gives no token for the vault alone, as when it's of another cloud.
	if s.chance(0.2) {
		s.ownIs(o, simNone)
		s.h.keyVault.RefuseTokens(vaultURI(s.t, o.uri).Name, false)
		s.failURI(o.uri, azure.KeyVaultConnection)
		s.note("%s gets no token", o.name)
		return
	}
	p := azure.KeyVaultProblem("")
	if o.own == "" || s.chance(0.3) {
		p = pick(s, azure.KeyVaultForbidden, azure.KeyVaultFirewall, azure.KeyVaultUnreachable, azure.KeyVaultFailed, azure.KeyVaultConnection)
	}
	s.ownIs(o, p)
	s.h.keyVault.RefuseTokens(vaultURI(s.t, o.uri).Name, p == azure.KeyVaultConnection)
	if p == azure.KeyVaultConnection {
		p = ""
	}
	s.failURI(o.uri, p)
	s.note("%s is %q", o.name, o.own)
}

// flap makes a connection that works get no token, which may pass, or one that
// gets none for that work again, leaving what its vaults' own problems are, and
// since when, so that what holds for those is still held to.
func (s *simulation) flap(c *simObject) {
	p := azure.ProblemUnreachable
	if c.problem != "" {
		p = ""
	}
	since := map[*simObject]time.Duration{}
	for _, v := range s.objects {
		since[v] = v.since
	}
	s.setConnection(c, p)
	for _, v := range s.objects {
		if v.via == c {
			v.since = since[v]
		}
	}
}

// dbNow is now by the database's clock, which what's recorded is by: the host's
// may step apart from it, as a virtual machine's does.
func (s *simulation) dbNow() time.Time {
	s.t.Helper()
	var at time.Time
	if err := s.h.pool.QueryRow(s.t.Context(), `SELECT clock_timestamp()`).Scan(&at); err != nil {
		s.t.Fatal(err)
	}
	return at
}

func (s *simulation) setConnection(o *simObject, p azure.ConnectionProblem) {
	if o.problem != "" && o.problem != azure.ProblemUnreachable {
		o.revived = s.now
	}
	o.problem, o.since = p, s.now
	client := s.sc().writer.ClientId
	if o == s.entra {
		client = contosoSeed.ClientID
	}
	s.h.keyVault.RejectConnection(client, p)
	// Its vaults' own problems are hidden, or aren't any more.
	for _, v := range s.objects {
		if v.via == o {
			v.since = s.now
		}
	}
	s.note("%s is %q", o.name, p)
}

func (s *simulation) sc() *emailScene { return s.emailScene }

// syncFails is what the Entra connection's syncs fail for, if they do.
func (s *simulation) syncFails() azure.ConnectionProblem {
	switch p := s.entra.problem; {
	case p == "", p == azure.ProblemSecretPropagating, p == azure.ProblemConsentMissing:
		return ""
	case s.now-s.entra.since > 50*time.Minute:
		return p
	}
	return ""
}

// limited runs a test or a save past its rate limit: each is a minute after the
// last, by the clock that rate limits go by, which is put back after it, so that
// nothing else goes by it.
func (s *simulation) limited(do func()) {
	s.tests++
	at := time.Now().Add(time.Duration(s.tests) * time.Minute)
	s.h.keyVaults.Now = func() time.Time { return at }
	s.h.keyVaultConnections.Now = s.h.keyVaults.Now
	defer func() { s.h.keyVaults.Now, s.h.keyVaultConnections.Now = time.Now, time.Now }()
	do()
}

// check checks something, by the worker or an Organization admin's test, and
// holds the emails it sends, if any, to what's true.
func (s *simulation) check(o *simObject) {
	s.t.Helper()
	o.dead = o.via != nil && o.via.problem != ""
	if o.via != nil && o.via.problem == "" {
		if o.own == "" {
			o.found, o.wasCertain, o.worked = -1, false, s.now
		} else if o.found < 0 {
			o.found = s.now
		}
		o.wasCertain = o.wasCertain || o.own == azure.KeyVaultForbidden || o.own == azure.KeyVaultFirewall
	}
	switch {
	case o == s.entra:
		s.checkEntra()
		found(&s.lastToken, &s.tokenFound, string(o.problem), s.now)
		s.tokenAt = s.now
	case o == s.writer && s.chance(0.2):
		s.limited(func() { s.testWriter() })
	case o == s.writer:
		s.checkWriter()
	case s.chance(0.2):
		s.limited(func() { s.test(o.id) })
	default:
		s.emailScene.check(o.id)
	}
	s.read(o, true)
}

// read holds the emails recorded since the last time to what's true of o, whose
// check, if it was one, they're of.
func (s *simulation) read(o *simObject, checked bool) {
	s.t.Helper()
	for _, e := range s.emailScene.emails() {
		s.emails++
		s.note("%s", e)
		if o == nil || e.Name != o.name {
			s.fail("%s, as something else was checked", e)
			continue
		}
		dead := o.via != nil && o.via.problem != ""
		switch e.kind {
		case notify.KindCheckFailing:
			if o.emailed {
				s.fail("failing twice in a row: %s", o.name)
			}
			if o.recoveredAt >= 0 && s.now-o.recoveredAt < vaulthealth.QuietAfterRecovery-time.Minute {
				s.fail("%s is failing %s after it worked again", o.name, s.now-o.recoveredAt)
			}
			if o == s.entra {
				s.entraFailing(e)
				o.emailed, s.failingAt = true, s.now
				continue
			}
			switch {
			case o.via == nil && o.problem == "":
				s.fail("%s works, and is emailed as failing", o.name)
			// Getting no token is its connection's, never the vault's email.
			case o.via != nil && (dead || o.own == simNone):
				s.fail("%s is emailed though it gets no token (its connection's: %q): %s", o.name, o.via.problem, e.Summary)
			case o.via != nil && o.own == "":
				s.fail("%s works, and is emailed as failing: %s", o.name, e.Summary)
			case o.via != nil && e.Summary != vaulthealth.CauseOfVault(string(o.own)).Is:
				s.fail("%s is %s, and is emailed as: %s", o.name, o.own, e.Summary)
			case o.via == nil && (e.Summary != vaulthealth.CauseOfConnection(string(o.problem)).Is || o.problem == azure.ProblemSecretPropagating):
				s.fail("%s is %s, and is emailed as: %s", o.name, o.problem, e.Summary)
			}
			if o.via != nil && !dead && o.own != "" {
				// The times of a run of checks are a moment apart.
				found := o.found
				if since := s.dbNow().Sub(e.FailingSince); found >= 0 && since > s.now-found+time.Minute {
					s.fail("%s is emailed as failing since %s ago, and was first found to %s ago", o.name, since, s.now-found)
				}
				certain := o.own == azure.KeyVaultForbidden || o.own == azure.KeyVaultFirewall
				if !certain && !o.wasCertain && s.now-o.found < vaulthealth.RetryAfterFailure {
					s.fail("%s is emailed for %s, %s after it was first found, which may pass", o.name, o.own, s.now-o.found)
				}
			}
			o.emailed = true
		case notify.KindCheckRecovered:
			if !o.emailed {
				s.fail("%s works again, and wasn't emailed as failing", o.name)
			}
			switch {
			case o == s.entra:
				// As far as its syncs and checks found: a sync passed, and so did a
				// check of its Key Vault token, after it was emailed as failing.
				if s.lastSync != "" || s.lastToken != "" || s.tokenAt < s.failingAt {
					s.fail("%s's last sync found %q, and its last check, %s ago, %q, and it's emailed as working again", o.name, s.lastSync, s.now-s.tokenAt, s.lastToken)
				}
				if len(s.listed()) > 0 {
					s.fail("%s is emailed as working again, and the Overview lists it as %q", o.name, s.listed())
				}
			case o.problem != "" || (checked && o.via != nil && (dead || o.own != "")):
				s.fail("%s is %q, %q, its connection's %t, and is emailed as working again", o.name, o.problem, o.own, dead)
			}
			o.emailed, o.recoveredAt = false, s.now
		}
	}
}

// worker makes the checks that are due, and those they ask for, in any order, as
// things go on changing; one that's asked for may be lost, as its worker stops.
func (s *simulation) worker() {
	s.t.Helper()
	ctx := s.t.Context()
	s.h.keyVaults.Now, s.h.keyVaultConnections.Now = time.Now, time.Now
	due, err := s.h.keyVaultConnections.Due(ctx)
	if err != nil {
		s.t.Fatal(err)
	}
	vaults, err := s.h.keyVaults.DueVaults(ctx)
	if err != nil {
		s.t.Fatal(err)
	}
	due = append(due, vaults...)
	tenants, err := s.h.keyVaultConnections.DueEntra(ctx)
	if err != nil {
		s.t.Fatal(err)
	}
	due = append(due, tenants...)
	for round := 0; len(due) > 0; round++ {
		if round == 20 {
			s.fail("checks ask for each other for ever: %v", due)
			return
		}
		for i := len(due) - 1; i > 0; i-- {
			j := s.rng.intN(i + 1)
			due[i], due[j] = due[j], due[i]
		}
		for _, id := range due {
			if s.chance(0.02) {
				s.change()
			}
			if s.chance(0.02) {
				continue
			}
			for _, o := range append(slices.Clone(s.objects), s.entra) {
				if o.id == id {
					s.check(o)
				}
			}
		}
		due = nil
		for _, id := range s.queued() {
			due = append(due, uuid.MustParse(id))
		}
		if s.entraQueued() > 0 {
			due = append(due, s.contoso)
		}
	}
}

// sync is the Entra connection's, through the syncer, which goes on with the
// token it has for Microsoft Graph for a while.
func (s *simulation) sync() {
	s.t.Helper()
	// A sync that fails once, though Entra works: throttled, or its worker stopped,
	// as at a deploy.
	if s.entra.problem == "" && s.chance(0.05) {
		s.note("a sync fails")
		if s.chance(0.5) {
			s.entraScene.sync(errThrottled)
			found(&s.lastSync, &s.syncFound, string(azure.ProblemFailed), s.now)
		} else {
			s.stop()
			found(&s.lastSync, &s.syncFound, vaulthealth.ProblemSyncStopped, s.now)
		}
		s.read(s.entra, true)
		// The next passes, after a while.
		s.now += s.gap
		s.pass(s.gap)
	}
	var err error
	p := s.syncFails()
	if p != "" {
		err = &azure.ConnectionError{Problem: p, Err: errors.New("sim")}
	}
	s.entraScene.sync(err)
	found(&s.lastSync, &s.syncFound, string(p), s.now)
	s.read(s.entra, true)
}

// entraFailing holds the email that the Entra connection is failing to what's
// true, as far as its syncs and checks of its Key Vault token found: that the
// last of one of them failed, for what it says, since when it says, for 10
// minutes for what may pass, and that the Overview lists it.
func (s *simulation) entraFailing(e checkEmail) {
	s.t.Helper()
	o := s.entra
	if o.emailed {
		s.fail("failing twice in a row: %s", o.name)
	}
	if o.recoveredAt >= 0 && s.now-o.recoveredAt < vaulthealth.QuietAfterRecovery-time.Minute {
		s.fail("%s is failing %s after it worked again", o.name, s.now-o.recoveredAt)
	}
	var p string
	var first time.Duration
	switch {
	case s.lastSync != "" && e.Summary == vaulthealth.CauseOfEntra(vaulthealth.PartSync, s.lastSync).Is:
		p, first = s.lastSync, s.syncFound
	case s.lastToken != "" && e.Summary == vaulthealth.CauseOfEntra(vaulthealth.PartKeyVault, s.lastToken).Is:
		p, first = s.lastToken, s.tokenFound
	default:
		s.fail("%s's last sync found %q, and its last check %q (it's %q), and it's emailed as: %s", o.name, s.lastSync, s.lastToken, o.problem, e.Summary)
		return
	}
	if first < 0 {
		s.fail("%s is emailed for %s, which decides nothing", o.name, p)
		return
	}
	// The times of a run of checks are a moment apart.
	if since := s.dbNow().Sub(e.FailingSince); since > s.now-first+time.Minute {
		s.fail("%s is emailed as failing since %s ago, and was first found to be %s ago", o.name, since, s.now-first)
	}
	if vaulthealth.OfSync(p).Class == vaulthealth.MayPass && s.now-first < vaulthealth.RetryAfterFailure {
		s.fail("%s is emailed for %s, %s after it was first found, which may pass", o.name, p, s.now-first)
	}
	if len(s.listed()) == 0 {
		s.fail("%s is emailed as failing, and the Overview doesn't list it", o.name)
	}
}

// fix makes the Key Vault connection work, as an Organization admin saving a
// client secret does, or a self-rotation switching to one.
func (s *simulation) fix() {
	s.t.Helper()
	s.setConnection(s.writer, "")
	if s.chance(0.5) {
		s.note("saved")
		s.limited(func() { s.saveWriter(uuid.NewString()) })
	} else {
		s.note("switched")
		ctx := s.t.Context()
		row, _ := s.h.keyVaultCredentials(s.writer.id)
		err := pgx.BeginFunc(ctx, s.h.pool, func(tx pgx.Tx) error {
			q := dbq.New(tx)
			if _, err := q.SwitchKeyVaultConnectionSecret(ctx, dbq.SwitchKeyVaultConnectionSecretParams{
				OrganizationID: s.orgID, ID: s.writer.id, SavedAt: row.ClientSecretSetAt, KeyVersion: row.ClientSecretKeyVersion, Ciphertext: row.ClientSecretCiphertext,
			}); err != nil {
				return err
			}
			if err := kvconn.Lift(ctx, s.h.jobs, tx, q, s.orgID, s.writer.id); err != nil {
				return err
			}
			e := kvconn.Emailer{Recorder: s.h.recorder, PublicBaseURL: s.h.base}
			return e.Connection(ctx, tx, q, s.orgID, s.writer.id, kvconn.StateOf(row), kvconn.HowRotated)
		})
		if err != nil {
			s.t.Fatal(err)
		}
	}
	s.read(s.writer, true)
	// Entra may refuse it at random, or Key Vault be out of reach, as its vaults
	// are lifted.
	if s.chance(0.3) {
		s.setConnection(s.writer, pick(s, azure.ProblemSecretPropagating, azure.ProblemInvalidSecret, azure.ProblemUnreachable))
	} else if s.chance(0.3) {
		s.change()
	}
}

// overdue holds what's been certainly wrong for long to having been emailed.
func (s *simulation) overdue() {
	s.t.Helper()
	// A day's quiet, and an hour until the next check.
	const long = vaulthealth.QuietAfterRecovery + vaulthealth.RecheckFailingEvery + vaulthealth.CheckEvery
	// The Entra connection: what a person has to fix is emailed, and what the
	// Overview lists, unless it's held back for a day; and once it works, it's
	// listed no more.
	if e := s.entra; e.problem != "" {
		certain := slices.Contains([]azure.ConnectionProblem{azure.ProblemInvalidSecret, azure.ProblemSecretExpired, azure.ProblemAppNotFound, azure.ProblemConsentMissing}, e.problem)
		if certain && s.now-e.since > long && !e.emailed {
			s.fail("%s has been %s for %s, and wasn't emailed", e.name, e.problem, s.now-e.since)
			e.since = s.now
		}
	}
	if listed := s.listed(); len(listed) > 0 && !s.entra.emailed && (s.entra.recoveredAt < 0 || s.now-s.entra.recoveredAt > vaulthealth.QuietAfterRecovery+3*time.Hour) {
		s.fail("%s is listed as %q, and wasn't emailed", s.entra.name, listed)
	} else if len(listed) > 0 && s.entra.problem == "" && s.now-s.entra.since > 8*time.Hour {
		s.fail("%s has worked for %s, and is listed as %q", s.entra.name, s.now-s.entra.since, listed)
	}
	for _, o := range s.objects {
		// Its own problem, through a connection that comes and goes, by the day after
		// a quiet period, and the hours that checks that met no token may take.
		if s.flaky && o.via != nil && o.own != "" && o.own != simNone && !o.emailed && o.via.problem == "" &&
			s.now-max(o.ownSince, o.via.revived) > long+6*time.Hour {
			s.fail("%s has been %s for %s, through a connection that comes and goes, and wasn't emailed", o.name, o.own, s.now-max(o.ownSince, o.via.revived))
			o.ownSince = s.now
		}
		certain := o.own == azure.KeyVaultForbidden || o.own == azure.KeyVaultFirewall
		if o.via == nil {
			certain = slices.Contains([]azure.ConnectionProblem{azure.ProblemInvalidSecret, azure.ProblemSecretExpired, azure.ProblemAppNotFound, azure.ProblemConsentMissing}, o.problem)
		} else if o.via.problem != "" {
			continue
		}
		// Every cause of its own, but getting no token, which its connection's
		// email covers.
		if !s.flaky && o.via != nil && o.own != "" && o.own != simNone && !o.emailed && s.now-o.since > long+time.Hour {
			s.fail("%s has been %s for %s, and wasn't emailed", o.name, o.own, s.now-o.since)
			o.since = s.now
		}
		works := o.own == "" && o.problem == "" && (o.via == nil || o.via.problem == "")
		if works && o.emailed && !o.dead && s.now-o.since > 16*time.Hour {
			s.fail("%s has worked for %s, and was last emailed as failing", o.name, s.now-o.since)
		}
		// The pages, too. Through a connection that comes and goes, as long as checks
		// that got a token have found it, from the first: the others found nothing.
		span := s.now - o.since
		if s.flaky && !works {
			span = min(span, s.now-o.found)
			if o.found < 0 {
				span = 0
			}
		}
		if o.via != nil && o.via.problem == "" && !o.dead && span > 16*time.Hour {
			v := s.vaultDetail(o.id).Vault
			var ago time.Duration
			if v.FailingSince != nil {
				ago = s.dbNow().Sub(*v.FailingSince)
			}
			switch {
			case works && v.Health != api.VaultHealthHealthy:
				s.fail("%s has worked for %s, and is %s", o.name, span, v.Health)
			case !works && v.Health != api.VaultHealthFailing:
				s.fail("%s has been %s for %s, and is %s", o.name, o.own, span, v.Health)
			case v.FailingSince != nil && !works && span-ago > 16*time.Hour:
				s.fail("%s has been %s for %s, and is failing since %s ago", o.name, o.own, span, ago)
			}
		}
		if !s.flaky && certain && s.now-o.since > long && !o.emailed {
			s.fail("%s has been %s%s for %s, and wasn't emailed", o.name, o.own, o.problem, s.now-o.since)
			o.since = s.now
		}
	}
}

// simSeeds is how many seeds TestHealthEmailSimulation plays: more with
// `-args -sim-seeds=500`.
var simSeeds = flag.Int("sim-seeds", 6, "how many seeds TestHealthEmailSimulation plays")

// TestHealthEmailSimulation plays days at random, each from its own seed: how it
// goes is the same every time.
func TestHealthEmailSimulation(t *testing.T) {
	t.Parallel()
	for seed := range *simSeeds {
		t.Run(fmt.Sprintf("seed %d", seed), func(t *testing.T) {
			parallel(t)
			sc := newEntraScene(t)
			s := &simulation{entraScene: sc, t: t, syncFound: -1, tokenFound: -1, rng: simRand(seed * 1_000_003), gap: []time.Duration{time.Minute, 15 * time.Minute, time.Hour}[seed%3], flaky: seed%2 == 1}
			s.writer = &simObject{id: sc.writer.Id, name: "Vault writer", recoveredAt: -1, found: -1, worked: -1, ownSince: -1}
			s.entra = &simObject{id: sc.contoso, name: sc.name, recoveredAt: -1, found: -1, worked: -1, ownSince: -1}
			s.objects = []*simObject{
				s.writer,
				{id: sc.first.Id, name: "First", uri: firstVault, via: s.writer, recoveredAt: -1, found: -1, worked: -1, ownSince: -1},
				{id: sc.second.Id, name: "Second", uri: secondVault, via: s.writer, recoveredAt: -1, found: -1, worked: -1, ownSince: -1},
				{id: sc.vault.Id, name: "Payments production", uri: testVault, via: s.entra, recoveredAt: -1, found: -1, worked: -1, ownSince: -1},
			}
			for s.now < 12*24*time.Hour && !t.Failed() {
				step := pick(s, time.Minute, time.Minute, 5*time.Minute, 10*time.Minute, 20*time.Minute, time.Hour, 3*time.Hour)
				s.now += step
				s.pass(step)
				// Entra refuses a new client secret for an hour at most.
				for _, o := range []*simObject{s.writer, s.entra} {
					if o.problem == azure.ProblemSecretPropagating && s.now-o.since >= time.Hour {
						s.setConnection(o, pick(s, "", "", azure.ProblemInvalidSecret))
					}
				}
				s.sync()
				// Entra comes and goes, though nothing else changes.
				if s.flaky && s.chance(0.5) {
					for _, c := range []*simObject{s.writer, s.entra} {
						if c.problem == "" || c.problem == azure.ProblemUnreachable {
							s.flap(c)
						}
					}
				}
				if s.chance(0.12) {
					s.change()
				}
				if s.chance(0.05) && s.writer.problem != "" {
					s.fix()
				}
				if s.chance(0.1) {
					s.check(pick(s, s.objects...))
				}
				s.worker()
				s.overdue()
			}
			if s.emails < 10 && !t.Failed() {
				t.Errorf("only %d emails, so it shows little", s.emails)
			}
			t.Logf("%d emails", s.emails)
		})
	}
}
