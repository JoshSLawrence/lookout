package vaulthealth

import (
	"fmt"
	"strings"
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

// NoTokenFor is how long Entra has given a vault's connection no token before
// that's taken to be the vault's own cause, though its connection gets one: as
// when they're of different clouds. Until then, it's the connection's.
const NoTokenFor = 24 * time.Hour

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
	// do is what to do about it, for someone reading it in an email: unlike the
	// advice on a page, it says where. It may hold %[1]s, the vault's connection.
	do string
}

// Advice is what to do about it. connection names what reaches a vault.
func (c Cause) Advice(connection string) string {
	if !strings.Contains(c.do, "%[1]s") {
		return c.do
	}
	return fmt.Sprintf(c.do, connection)
}

// checkLogs is what to do about what Lookout can't tell the cause of.
const checkLogs = "If this goes on, ask whoever runs Lookout to check its logs."

var vaultCauses = map[azure.KeyVaultProblem]Cause{
	azure.KeyVaultUnreachable: {
		"Lookout can’t reach the vault: check DNS and the private endpoint, or the vault was deleted.", "Lookout couldn’t reach the vault.", true,
		"Check DNS and private endpoint line-of-sight from Lookout to the vault, and whether the vault still exists: a deleted vault’s name no longer resolves.",
	},
	azure.KeyVaultFirewall: {
		"The vault’s firewall blocks Lookout.", "The vault’s firewall was blocking Lookout.", true,
		"Allow Lookout’s network in the vault’s networking settings, or have Lookout reach the vault through a private endpoint.",
	},
	azure.KeyVaultForbidden: {
		"Lookout’s connection lacks permissions on this vault.", "Lookout’s connection lacked permissions on this vault.", true,
		"Grant %[1]s Key Vault Secrets Officer on this vault (scoped to the vault only), or, if the vault uses access policies, an access policy with the Get, List and Set secret permissions.",
	},
	azure.KeyVaultWrongTenant: {
		"The vault isn’t in its connection’s Entra tenant.", "The vault wasn’t in its connection’s Entra tenant.", true,
		"The vault accepts only connections of its own Entra tenant, which %[1]s isn’t. Choose one that is, on the vault’s page in Lookout.",
	},
	// Its connection gets no token, or the vault doesn't accept the one it gets.
	azure.KeyVaultConnection: {
		"Lookout can’t sign in to the vault with its connection.", "Lookout couldn’t sign in to the vault with its connection.", true,
		"Press Test vault on the vault’s page in Lookout to see why. Its connection is %[1]s.",
	},
	ProblemClientSecretUnreadable: {
		"Lookout can’t decrypt the client secret of the vault’s connection.", "Lookout couldn’t decrypt the client secret of the vault’s connection.", true,
		"Enter the client secret of %[1]s again in Lookout, or ask whoever runs Lookout to check its master keys.",
	},
	ProblemNotAllowed: {
		"Lookout no longer allows the vault’s URI.", "Lookout didn’t allow the vault’s URI.", true,
		"Ask whoever runs Lookout to check LOOKOUT_KEY_VAULT_EXTRA_SUFFIXES.",
	},
}

// CauseOfVault is why a Registered vault is failing.
func CauseOfVault(problem string) Cause {
	if c, ok := vaultCauses[azure.KeyVaultProblem(problem)]; ok {
		return c
	}
	return Cause{"Lookout’s checks of the vault are failing.", "Lookout’s checks of the vault were failing.", false, checkLogs}
}

var connectionCauses = map[azure.ConnectionProblem]Cause{
	azure.ProblemInvalidSecret: {
		"Entra refuses the connection’s client secret, so Lookout gets no Key Vault token with it.", "Entra was refusing the connection’s client secret.", true,
		"Check that what was saved is the client secret’s value, not its ID, that it belongs to the connection’s client ID, and that it wasn’t removed in Entra. " +
			"If it isn’t right, save a new one in the connection’s settings in Lookout.",
	},
	azure.ProblemSecretExpired: {
		"The connection’s client secret has expired, so Lookout gets no Key Vault token with it.", "The connection’s client secret had expired.", true,
		"Create a new client secret on the connection’s app registration in Entra, and save it in the connection’s settings in Lookout.",
	},
	azure.ProblemClientSecretUnreadable: {
		"Lookout can’t decrypt the connection’s client secret.", "Lookout couldn’t decrypt the connection’s client secret.", true,
		"Enter the client secret again in the connection’s settings in Lookout, or ask whoever runs Lookout to check its master keys.",
	},
	azure.ProblemTenantNotFound: {
		"Entra doesn’t know the connection’s tenant ID.", "Entra didn’t know the connection’s tenant ID.", true,
		"Check in Entra that the connection’s tenant still exists. If its tenant ID is wrong, add another Key Vault connection: a connection’s own can’t be changed.",
	},
	azure.ProblemAppNotFound: {
		"Entra has no app registration with the connection’s client ID in its tenant.", "Entra had no app registration with the connection’s client ID in its tenant.", true,
		"Check in Entra that the connection’s app registration still exists. Restore it if it was deleted, or add a Key Vault connection with another.",
	},
	azure.ProblemConsentMissing: {
		"Entra gives the connection no Key Vault token.", "Entra gave the connection no Key Vault token.", true,
		"Check that Azure Key Vault’s own enterprise application is enabled in the connection’s Entra tenant, that the app registration may use it, and that the vaults are in that tenant.",
	},
	azure.ProblemUnreachable: {
		"Lookout can’t reach Entra to get a Key Vault token with the connection.", "Lookout couldn’t reach Entra to get a Key Vault token with the connection.", true,
		"Check the network path and DNS from Lookout to login.microsoftonline.com.",
	},
}

// CauseOfConnection is why a Key Vault connection is failing.
func CauseOfConnection(problem string) Cause {
	if c, ok := connectionCauses[azure.ConnectionProblem(problem)]; ok {
		return c
	}
	return Cause{"Lookout gets no Key Vault token with the connection.", "Lookout got no Key Vault token with the connection.", true, checkLogs}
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
	e.Writes = writes(bindings, "write", "to it")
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
		switch {
		case unregistered > 0:
			// How many vaults those are isn't counted.
			e.Writes = writes(bindings, "use", "the connection")
		case vaults == 1:
			e.Writes = writes(bindings, "write", "to its vault")
		default:
			e.Writes = writes(bindings, "write", "to its vaults")
		}
		e.Recovered = rotationsResume
		e.Resume = "If rotations that use the connection failed meanwhile, Lookout retries them on its own. " +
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

func writes(bindings int, verb, what string) string {
	if bindings == 1 {
		return fmt.Sprintf("1 Rotation binding %ss %s.", verb, what)
	}
	return fmt.Sprintf("%d Rotation bindings %s %s.", bindings, verb, what)
}
