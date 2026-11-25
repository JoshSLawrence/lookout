package vaulthealth

import (
	"fmt"
	"time"

	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
)

// Emails to Organization admins about what's checked: one when it becomes
// failing, and one when it works again, if the first was sent. They're about a
// change of state, however long it lasts and whatever is found meanwhile:
// nothing that may pass within RetryAfterFailure, and nothing that decides
// nothing (Next), is one.

// QuietAfterRecovery is how long after an email that something works again
// the next one that it's failing waits: so one that flaps sends a pair a day.
// It's delayed, never dropped, as what's failing is checked again every
// RecheckFailingEvery.
const QuietAfterRecovery = 24 * time.Hour

// TokenLife is longer than a token that Entra gives Lookout works for: an Entra
// connection that syncs this long after one of its vaults got no token has got
// another since.
const TokenLife = 2 * time.Hour

// Emailed is what Organization admins were last emailed about something.
type Emailed struct {
	// FailingAt is when the email that it's failing was recorded, if none that
	// it works again was since, and Since since when that said it was.
	FailingAt, Since *time.Time
	// RecoveredAt is when the last email that it works again was recorded.
	RecoveredAt *time.Time
}

// Email is which email a check sends.
type Email int

// The emails.
const (
	NoEmail Email = iota
	EmailFailing
	EmailRecovered
)

// Decide is which email s, which a check has just stored, sends, after e. folded
// means that it's failing for another's cause, whose own email covers it.
//
// Something works again once a check of it passes: one that decides nothing,
// and so clears since when it's failing, says nothing of that.
func Decide(s State, e Emailed, folded bool) Email {
	switch {
	case s.TestedAt == nil:
	case s.FailingSince() != nil:
		quiet := e.RecoveredAt != nil && s.TestedAt.Before(e.RecoveredAt.Add(QuietAfterRecovery))
		if e.FailingAt == nil && !folded && !quiet {
			return EmailFailing
		}
	case s.Problem == nil && e.FailingAt != nil:
		return EmailRecovered
	}
	return NoEmail
}

// After is e once email was recorded for s.
func (e Emailed) After(email Email, s State) Emailed {
	switch email {
	case EmailFailing:
		e.FailingAt, e.Since = s.TestedAt, s.FailingSince()
	case EmailRecovered:
		e = Emailed{RecoveredAt: s.TestedAt}
	}
	return e
}

// HeldBack is when the last email that it works again was recorded, if since is
// in the QuietAfterRecovery that followed, so that the one that it's failing
// says so, and nil otherwise.
func (e Emailed) HeldBack(since time.Time) *time.Time {
	if e.RecoveredAt == nil || !since.Before(e.RecoveredAt.Add(QuietAfterRecovery)) {
		return nil
	}
	return e.RecoveredAt
}

// RecoveredAt is when what s says passed came to work again, as far as is known,
// after prev: s's check, or, if one that passed before it sent no email, as an
// older Lookout's, that one.
func RecoveredAt(prev, s State) time.Time {
	if prev.TestedAt != nil && prev.Problem == nil {
		return *prev.TestedAt
	}
	return *s.TestedAt
}

// Cause is what a problem is, as emails say it: a sentence in the present, as
// it's found, and one in the past, once it's over. Neither names the vault or
// connection, which the email has just done.
type Cause struct {
	Is, Was string
	// Stops means that rotations fail for it too. If not, they may.
	Stops bool
}

var vaultCauses = map[azure.KeyVaultProblem]Cause{
	azure.KeyVaultUnreachable: {
		"Lookout can’t reach the vault: check DNS and the private endpoint, or the vault was deleted.", "Lookout couldn’t reach the vault.", true,
	},
	azure.KeyVaultFirewall:    {"The vault’s firewall blocks Lookout.", "The vault’s firewall was blocking Lookout.", true},
	azure.KeyVaultForbidden:   {"Lookout’s connection lacks permissions on this vault.", "Lookout’s connection lacked permissions on this vault.", true},
	azure.KeyVaultWrongTenant: {"The vault isn’t in its connection’s Entra tenant.", "The vault wasn’t in its connection’s Entra tenant.", true},
	// Its connection gets no token, or the vault doesn't accept the one it gets.
	azure.KeyVaultConnection: {"Key Vault accepts no token of Lookout’s connection.", "Key Vault accepted no token of Lookout’s connection.", true},
	ProblemClientSecretUnreadable: {
		"Lookout can’t decrypt the client secret of the vault’s connection.", "Lookout couldn’t decrypt the client secret of the vault’s connection.", true,
	},
	ProblemNotAllowed: {"Lookout no longer allows the vault’s URI.", "Lookout didn’t allow the vault’s URI.", true},
}

// CauseOfVault is why a Registered vault is failing.
func CauseOfVault(problem string) Cause {
	if c, ok := vaultCauses[azure.KeyVaultProblem(problem)]; ok {
		return c
	}
	return Cause{"Lookout’s checks of the vault are failing.", "Lookout’s checks of the vault were failing.", false}
}

var connectionCauses = map[azure.ConnectionProblem]Cause{
	azure.ProblemInvalidSecret: {
		"Entra refuses the connection’s client secret, so Lookout gets no Key Vault token with it.", "Entra was refusing the connection’s client secret.", true,
	},
	azure.ProblemSecretExpired: {
		"The connection’s client secret has expired, so Lookout gets no Key Vault token with it.", "The connection’s client secret had expired.", true,
	},
	azure.ProblemClientSecretUnreadable: {
		"Lookout can’t decrypt the connection’s client secret.", "Lookout couldn’t decrypt the connection’s client secret.", true,
	},
	azure.ProblemTenantNotFound: {"Entra doesn’t know the connection’s tenant ID.", "Entra didn’t know the connection’s tenant ID.", true},
	azure.ProblemAppNotFound: {
		"Entra has no app registration with the connection’s client ID in its tenant.", "Entra had no app registration with the connection’s client ID in its tenant.", true,
	},
	azure.ProblemConsentMissing: {"Entra gives the connection no Key Vault token.", "Entra gave the connection no Key Vault token.", true},
	azure.ProblemUnreachable: {
		"Lookout can’t reach Entra to get a Key Vault token with the connection.", "Lookout couldn’t reach Entra to get a Key Vault token with the connection.", true,
	},
}

// CauseOfConnection is why a Key Vault connection is failing.
func CauseOfConnection(problem string) Cause {
	if c, ok := connectionCauses[azure.ConnectionProblem(problem)]; ok {
		return c
	}
	return Cause{"Lookout gets no Key Vault token with the connection.", "Lookout got no Key Vault token with the connection.", true}
}

// Effect is what a vault or connection that's failing stops, and what it means
// that it works again.
type Effect struct {
	// Verdict is the first words of the email's preview.
	Verdict string
	// Stops is what it stops.
	Stops string
	// Writes counts the Rotation bindings that write there, or is "".
	Writes string
	// Recovered is Verdict once it works again, and Resume what happens then to
	// rotations that failed, if any could have.
	Recovered, Resume string
}

const (
	rotationsResume = "Rotations resume"
	checksPass      = "Checks pass again"
)

// EffectOnVault is the effect of c on a Registered vault with so many Rotation
// bindings.
func EffectOnVault(c Cause, bindings int) Effect {
	var e Effect
	fail, would := "fail", "would fail"
	if !c.Stops {
		fail, would = "may fail", "may fail"
	}
	if bindings == 0 {
		e.Verdict = "Fix it: rotations into it " + would
		e.Stops = fmt.Sprintf("No Rotation binding is on the vault now; a rotation into it %s until this is fixed.", would)
		e.Recovered = checksPass
		return e
	}
	e.Verdict = "Fix it: rotations into it " + fail
	e.Stops = fmt.Sprintf("Rotations into the vault %s until this is fixed.", fail)
	e.Writes = writes(bindings, "it")
	e.Recovered = rotationsResume
	if !c.Stops {
		e.Recovered = checksPass
	}
	e.Resume = "If a rotation into the vault failed meanwhile, Lookout retries it on its own. " +
		"That writes a new value, so anything that reads the Key Vault secret only when it starts may need a restart."
	return e
}

// EffectOnConnection is the effect on a Key Vault connection that reaches so
// many Registered vaults, for so many Rotation bindings, some of which are on
// unregistered vaults.
func EffectOnConnection(vaults, bindings, unregistered int) Effect {
	var e Effect
	onVaults := bindings - unregistered
	switch {
	case vaults == 1:
		e.Verdict = "Fix it: its vault is out of reach"
		e.Stops = "The connection’s Registered vault is out of reach, so " + into("it", onVaults)
	case vaults > 1:
		e.Verdict = fmt.Sprintf("Fix it: its %d vaults are out of reach", vaults)
		e.Stops = fmt.Sprintf("The connection’s %d Registered vaults are out of reach, so %s", vaults, into("them", onVaults))
	case unregistered > 0:
		e.Verdict = "Fix it: rotations that use it fail"
	default:
		e.Verdict = "Fix it before you need it"
		e.Stops = "Lookout reaches no vault with the connection now, so no rotation fails for this."
	}
	if unregistered > 0 {
		if e.Stops != "" {
			e.Stops += " "
		}
		e.Stops += "Rotations into unregistered vaults that Lookout reaches with the connection fail too."
		if vaults == 0 {
			e.Stops = "Rotations into the unregistered vaults that Lookout reaches with the connection fail until this is fixed."
		}
	}
	e.Recovered = checksPass
	if bindings > 0 {
		e.Writes = writes(bindings, "its vaults")
		e.Recovered = rotationsResume
		e.Resume = "If rotations into the connection’s vaults failed meanwhile, Lookout retries them on its own. " +
			"Each writes a new value, so anything that reads a Key Vault secret only when it starts may need a restart."
	}
	return e
}

// into is what becomes of rotations into what's out of reach.
func into(them string, bindings int) string {
	if bindings == 0 {
		return "a rotation into " + them + " would fail until this is fixed."
	}
	return "rotations into " + them + " fail until this is fixed."
}

func writes(bindings int, to string) string {
	if bindings == 1 {
		return "1 Rotation binding writes to " + to + "."
	}
	return fmt.Sprintf("%d Rotation bindings write to %s.", bindings, to)
}
